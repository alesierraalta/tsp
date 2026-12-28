// Package webhook manages webhook subscriptions with secret rotation, idempotent event fan-out,
// and a dead-letter inbox that supports manual replay.
package webhook

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"example.com/relay/internal/fetch"
	"example.com/relay/internal/netguard"
	"example.com/relay/internal/notify"
)

// Sentinel errors returned by the dispatcher.
var (
	ErrNotFound        = errors.New("webhook: not found")
	ErrInactive        = errors.New("webhook: subscription is inactive")
	ErrInvalidEvent    = errors.New("webhook: invalid event")
	ErrInvalidSecret   = errors.New("webhook: invalid secret")
	ErrNotRetryable    = errors.New("webhook: dead letter is not retryable")
	ErrAlreadyResolved = errors.New("webhook: dead letter is already resolved")
)

// Options configures a Dispatcher.
type Options struct {
	Attempts int
	Backoff  time.Duration
}

// SubscriptionView describes a registered subscription without exposing signing secrets.
type SubscriptionView struct {
	ID                string    `json:"id"`
	Tenant            string    `json:"tenant"`
	Endpoint          string    `json:"endpoint"`
	Kinds             []string  `json:"kinds"`
	Active            bool      `json:"active"`
	HasPreviousSecret bool      `json:"has_previous_secret"`
	PreviousUntil     time.Time `json:"previous_until,omitempty"`
}

// Attempt records the outcome of one delivery attempt sequence for a subscription and event.
type Attempt struct {
	Subscription string    `json:"subscription"`
	Event        string    `json:"event"`
	Kind         string    `json:"kind"`
	Tenant       string    `json:"tenant"`
	Host         string    `json:"host"`
	Status       int       `json:"status"`
	Attempts     int       `json:"attempts"`
	Delivered    bool      `json:"delivered"`
	Replayed     bool      `json:"replayed"`
	Error        string    `json:"error,omitempty"`
	At           time.Time `json:"at"`
}

// DispatchReport summarizes one fan-out dispatch.
type DispatchReport struct {
	Event     string `json:"event"`
	Matched   int    `json:"matched"`
	Delivered int    `json:"delivered"`
	Skipped   int    `json:"skipped"`
	Failed    int    `json:"failed"`
}

// ReplayReport summarizes a batch replay over the dead-letter inbox.
type ReplayReport struct {
	Attempted int `json:"attempted"`
	Delivered int `json:"delivered"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
}

type deliveryKey struct{ subID, eventID string }
type subMeta struct {
	active   bool
	endpoint string
}

// Dispatcher coordinates webhook registration, secret rotation, fan-out delivery, and replay.
// Deliveries go through notify.Notifier and netguard.Guard so outbound policy and request signing
// match the rest of the service.
type Dispatcher struct {
	mu        sync.Mutex
	guard     *netguard.Guard
	notifier  *notify.Notifier
	registry  *notify.Registry
	meta      map[string]subMeta
	rotations *secretRing
	byKey     map[deliveryKey]Attempt
	attempts  []Attempt
	inbox     *deadLetterInbox
	now       func() time.Time
}

// New returns an empty Dispatcher backed by the given outbound guard and HTTP client.
func New(guard *netguard.Guard, doer fetch.Doer, opts Options) *Dispatcher {
	if guard == nil {
		guard = netguard.New(nil)
	}
	if doer == nil {
		doer = fetch.Default(guard)
	}
	notifier := notify.New(guard, &signingDoer{base: doer})
	if opts.Attempts > 0 || opts.Backoff > 0 {
		notifier.SetRetries(opts.Attempts, opts.Backoff)
	}
	return &Dispatcher{
		guard:     guard,
		notifier:  notifier,
		registry:  notify.NewRegistry(),
		meta:      map[string]subMeta{},
		rotations: &secretRing{states: map[string]secretState{}},
		byKey:     map[deliveryKey]Attempt{},
		inbox:     &deadLetterInbox{byID: map[string]*DeadLetter{}, open: map[deliveryKey]string{}},
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// SetClock replaces the clock used for rotation grace windows and delivery timestamps.
func (d *Dispatcher) SetClock(now func() time.Time) {
	if now == nil {
		return
	}
	d.mu.Lock()
	d.now = now
	d.mu.Unlock()
}

// SetSleep replaces the retry backoff wait function on the underlying notifier.
func (d *Dispatcher) SetSleep(sleep func(time.Duration)) { d.notifier.SetSleep(sleep) }

// Register adds a webhook subscription. Endpoints are checked by netguard at delivery time rather
// than at registration time, matching notify.Subscription.Validate.
func (d *Dispatcher) Register(sub notify.Subscription) error {
	sub.Kinds = append([]string(nil), sub.Kinds...)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.registry.Add(sub); err != nil {
		return err
	}
	d.meta[sub.ID] = subMeta{active: sub.Active, endpoint: sub.Endpoint}
	d.rotations.states[sub.ID] = secretState{current: sub.Secret}
	return nil
}

// Get returns a redacted view of one subscription.
func (d *Dispatcher) Get(id string) (SubscriptionView, bool) {
	sub, ok := d.registry.Get(id)
	if !ok {
		return SubscriptionView{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.viewLocked(sub, d.now()), true
}

// List returns redacted views of one tenant's subscriptions in id order.
func (d *Dispatcher) List(tenant string) []SubscriptionView {
	subs := d.registry.OfTenant(tenant)
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	out := make([]SubscriptionView, 0, len(subs))
	for _, sub := range subs {
		out = append(out, d.viewLocked(sub, now))
	}
	return out
}

// Pause marks a subscription inactive so future dispatches and replays skip it.
func (d *Dispatcher) Pause(subID string) error {
	return d.updateMeta(subID, func(m *subMeta) { m.active = false })
}

// Resume marks a subscription active again.
func (d *Dispatcher) Resume(subID string) error {
	return d.updateMeta(subID, func(m *subMeta) { m.active = true })
}

// UpdateEndpoint replaces a subscription's target URL. The new URL is checked by netguard at
// delivery time, matching registration.
func (d *Dispatcher) UpdateEndpoint(subID, endpoint string) error {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return fmt.Errorf("%w: empty endpoint for %q", notify.ErrInvalid, subID)
	}
	return d.updateMeta(subID, func(m *subMeta) { m.endpoint = endpoint })
}

func (d *Dispatcher) updateMeta(subID string, fn func(*subMeta)) error {
	if _, ok := d.registry.Get(subID); !ok {
		return fmt.Errorf("%w: subscription %q", ErrNotFound, subID)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	m := d.meta[subID]
	fn(&m)
	d.meta[subID] = m
	return nil
}

func (d *Dispatcher) applyMetaLocked(sub notify.Subscription) notify.Subscription {
	if m, ok := d.meta[sub.ID]; ok {
		sub.Active, sub.Endpoint = m.active, m.endpoint
	}
	sub.Kinds = append([]string(nil), sub.Kinds...)
	return sub
}

func (d *Dispatcher) currentSub(subID string) (notify.Subscription, bool) {
	sub, ok := d.registry.Get(subID)
	if !ok {
		return notify.Subscription{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.applyMetaLocked(sub), true
}

func (d *Dispatcher) viewLocked(sub notify.Subscription, now time.Time) SubscriptionView {
	sub = d.applyMetaLocked(sub)
	hasPrev, until := d.rotations.previousWindow(sub.ID, now)
	return SubscriptionView{
		ID: sub.ID, Tenant: sub.Tenant, Endpoint: sub.Endpoint, Kinds: sub.Kinds,
		Active: sub.Active, HasPreviousSecret: hasPrev, PreviousUntil: until,
	}
}
