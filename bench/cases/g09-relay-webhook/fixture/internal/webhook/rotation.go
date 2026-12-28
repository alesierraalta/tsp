package webhook

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"example.com/relay/internal/fetch"
	"example.com/relay/internal/notify"
)

// PreviousSignatureHeader carries the HMAC-SHA256 signature computed with the previous secret
// while a secret rotation grace period is active.
const PreviousSignatureHeader = "X-Relay-Signature-Previous"

type prevSecretContextKey struct{}

type secretState struct {
	current, previous string
	graceUntil        time.Time
}

type secretRing struct{ states map[string]secretState }

func (r *secretRing) rotate(subID, newSecret string, grace time.Duration, now time.Time) {
	prev := r.states[subID]
	next := secretState{current: newSecret}
	if grace > 0 && prev.current != "" {
		next.previous, next.graceUntil = prev.current, now.Add(grace)
	}
	r.states[subID] = next
}

func (r *secretRing) prepare(ctx context.Context, sub notify.Subscription, now time.Time) (context.Context, notify.Subscription) {
	state, ok := r.states[sub.ID]
	if !ok {
		return ctx, sub
	}
	sub.Secret = state.current
	if state.previous != "" && now.Before(state.graceUntil) {
		ctx = context.WithValue(ctx, prevSecretContextKey{}, state.previous)
	}
	return ctx, sub
}

func (r *secretRing) previousWindow(subID string, now time.Time) (bool, time.Time) {
	state, ok := r.states[subID]
	if !ok || state.previous == "" || !now.Before(state.graceUntil) {
		return false, time.Time{}
	}
	return true, state.graceUntil
}

// RotateSecret replaces a subscription's signing secret. The replaced secret remains valid while
// now is before rotation time plus grace; at most one previous secret is retained at a time. A zero
// grace period retires the previous secret immediately.
func (d *Dispatcher) RotateSecret(subID, newSecret string, grace time.Duration) error {
	if _, ok := d.registry.Get(subID); !ok {
		return fmt.Errorf("%w: subscription %q", ErrNotFound, subID)
	}
	if len(newSecret) < 16 {
		return fmt.Errorf("%w: subscription %q secret shorter than 16 bytes", ErrInvalidSecret, subID)
	}
	if grace < 0 {
		return fmt.Errorf("%w: negative grace period %v", notify.ErrInvalid, grace)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rotations.rotate(subID, newSecret, grace, d.now())
	return nil
}

// VerifySignature checks a signature against a subscription's current secret, or against its
// previous secret while the rotation grace period is still active.
func (d *Dispatcher) VerifySignature(subID string, body []byte, signature string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	state, ok := d.rotations.states[subID]
	if !ok {
		return false
	}
	if notify.Verify(state.current, body, signature) {
		return true
	}
	return state.previous != "" && d.now().Before(state.graceUntil) && notify.Verify(state.previous, body, signature)
}

type signingDoer struct{ base fetch.Doer }

func (s *signingDoer) Do(req *http.Request) (*http.Response, error) {
	prevSecret, _ := req.Context().Value(prevSecretContextKey{}).(string)
	if prevSecret == "" || req.GetBody == nil {
		return s.base.Do(req)
	}
	rc, err := req.GetBody()
	if err != nil {
		return nil, fmt.Errorf("webhook: read request body for previous signature: %w", err)
	}
	body, err := io.ReadAll(rc)
	rc.Close()
	if err != nil {
		return nil, fmt.Errorf("webhook: read request body for previous signature: %w", err)
	}
	cloned := req.Clone(req.Context())
	cloned.Header.Set(PreviousSignatureHeader, notify.Sign(prevSecret, body))
	return s.base.Do(cloned)
}
