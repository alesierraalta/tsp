package webhook_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/relay/internal/netguard"
	"example.com/relay/internal/notify"
	"example.com/relay/internal/webhook"
)

type stubDoer struct {
	status int
	calls  int
	last   *http.Request
	body   []byte
}

func (s *stubDoer) Do(req *http.Request) (*http.Response, error) {
	s.calls++
	s.last = req
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		s.body = b
	}
	return &http.Response{
		StatusCode: s.status,
		Body:       io.NopCloser(strings.NewReader("ok")),
		Header:     http.Header{},
	}, nil
}

func newDispatcher(t *testing.T) (*webhook.Dispatcher, *stubDoer, *time.Time) {
	t.Helper()
	now := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	rec := &stubDoer{status: http.StatusOK}
	d := webhook.New(netguard.New([]string{"hooks.example.com"}), rec, webhook.Options{
		Attempts: 1,
		Backoff:  time.Millisecond,
	})
	d.SetClock(func() time.Time { return now })
	d.SetSleep(func(time.Duration) {})
	return d, rec, &now
}

func sampleSub(id string) notify.Subscription {
	return notify.Subscription{
		ID:       id,
		Tenant:   "acme",
		Endpoint: "https://hooks.example.com/events",
		Secret:   "initial-secret-0123456789abcdef",
		Kinds:    []string{"usage.booked"},
		Active:   true,
	}
}

func sampleEvent(id, kind string) notify.Event {
	return notify.Event{
		ID:      id,
		Kind:    kind,
		Tenant:  "acme",
		Payload: []byte(`{"amount":250}`),
	}
}

func TestDispatchFansOutAndSkipsDuplicates(t *testing.T) {
	d, rec, _ := newDispatcher(t)
	if err := d.Register(sampleSub("sub-1")); err != nil {
		t.Fatalf("register sub-1: %v", err)
	}
	other := sampleSub("sub-2")
	other.Kinds = []string{"usage.archived"}
	if err := d.Register(other); err != nil {
		t.Fatalf("register sub-2: %v", err)
	}

	report, err := d.Dispatch(context.Background(), sampleEvent("ev-1", "usage.booked"))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if report.Matched != 1 || report.Delivered != 1 || report.Skipped != 0 || report.Failed != 0 {
		t.Fatalf("report = %+v", report)
	}
	sig := rec.last.Header.Get(notify.SignatureHeader)
	if !notify.Verify(sampleSub("sub-1").Secret, rec.body, sig) {
		t.Fatalf("invalid signature %q", sig)
	}

	again, err := d.Dispatch(context.Background(), sampleEvent("ev-1", "usage.booked"))
	if err != nil {
		t.Fatalf("second dispatch: %v", err)
	}
	if again.Matched != 1 || again.Skipped != 1 || again.Delivered != 0 || rec.calls != 1 {
		t.Fatalf("second report = %+v, calls = %d", again, rec.calls)
	}
}

func TestRotateSecretSignsWithBothDuringGrace(t *testing.T) {
	d, rec, now := newDispatcher(t)
	oldSecret := sampleSub("sub-1").Secret
	newSecret := "rotated-secret-fedcba9876543210"
	if err := d.Register(sampleSub("sub-1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := d.RotateSecret("sub-1", newSecret, time.Hour); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	view, ok := d.Get("sub-1")
	if !ok || !view.HasPreviousSecret {
		t.Fatalf("view = %+v, ok = %v", view, ok)
	}

	if _, err := d.Dispatch(context.Background(), sampleEvent("ev-1", "usage.booked")); err != nil {
		t.Fatalf("dispatch during grace: %v", err)
	}
	if !notify.Verify(newSecret, rec.body, rec.last.Header.Get(notify.SignatureHeader)) {
		t.Fatalf("current signature did not verify with new secret")
	}
	if !notify.Verify(oldSecret, rec.body, rec.last.Header.Get(webhook.PreviousSignatureHeader)) {
		t.Fatalf("previous signature did not verify with old secret")
	}
	if !d.VerifySignature("sub-1", rec.body, notify.Sign(oldSecret, rec.body)) {
		t.Fatalf("VerifySignature rejected old secret during grace")
	}

	*now = now.Add(time.Hour)
	if _, err := d.Dispatch(context.Background(), sampleEvent("ev-2", "usage.booked")); err != nil {
		t.Fatalf("dispatch after grace: %v", err)
	}
	if got := rec.last.Header.Get(webhook.PreviousSignatureHeader); got != "" {
		t.Fatalf("expected no previous signature after grace, got %q", got)
	}
	if d.VerifySignature("sub-1", rec.body, notify.Sign(oldSecret, rec.body)) {
		t.Fatalf("VerifySignature accepted old secret after grace")
	}
}

func TestRotateSecretValidation(t *testing.T) {
	d, _, _ := newDispatcher(t)
	if err := d.RotateSecret("missing", "rotated-secret-fedcba9876543210", time.Minute); !errors.Is(err, webhook.ErrNotFound) {
		t.Fatalf("missing sub: err = %v", err)
	}
	if err := d.Register(sampleSub("sub-1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := d.RotateSecret("sub-1", "short", time.Minute); !errors.Is(err, webhook.ErrInvalidSecret) {
		t.Fatalf("short secret: err = %v", err)
	}
	if err := d.RotateSecret("sub-1", "rotated-secret-fedcba9876543210", -time.Second); !errors.Is(err, notify.ErrInvalid) {
		t.Fatalf("negative grace: err = %v", err)
	}
}

func TestDeadLetterAndReplay(t *testing.T) {
	d, rec, _ := newDispatcher(t)
	rec.status = http.StatusServiceUnavailable
	if err := d.Register(sampleSub("sub-1")); err != nil {
		t.Fatalf("register: %v", err)
	}

	report, err := d.Dispatch(context.Background(), sampleEvent("ev-fail", "usage.booked"))
	if !errors.Is(err, notify.ErrFailed) || report.Failed != 1 {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	dls := d.DeadLetters("acme")
	if len(dls) != 1 || dls[0].Resolved || !dls[0].Retryable {
		t.Fatalf("dead letters = %+v", dls)
	}
	if att, ok := d.LookupDelivery("sub-1", "ev-fail"); !ok || att.Delivered {
		t.Fatalf("lookup = %+v, ok = %v", att, ok)
	}

	rec.status = http.StatusOK
	att, err := d.Replay(context.Background(), dls[0].ID)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !att.Delivered || !att.Replayed {
		t.Fatalf("attempt = %+v", att)
	}
	updated, ok := d.DeadLetter(dls[0].ID)
	if !ok || !updated.Resolved {
		t.Fatalf("dead letter after replay = %+v", updated)
	}
	if got, ok := d.LookupDelivery("sub-1", "ev-fail"); !ok || !got.Delivered {
		t.Fatalf("lookup after replay = %+v, ok = %v", got, ok)
	}
}

func TestDispatchBlockedEndpointRecorded(t *testing.T) {
	d, rec, _ := newDispatcher(t)
	sub := sampleSub("sub-blocked")
	sub.Endpoint = "https://unlisted.example.com/events"
	if err := d.Register(sub); err != nil {
		t.Fatalf("register: %v", err)
	}
	report, err := d.Dispatch(context.Background(), sampleEvent("ev-blocked", "usage.booked"))
	if !errors.Is(err, netguard.ErrBlocked) || report.Failed != 1 || rec.calls != 0 {
		t.Fatalf("report = %+v, err = %v, calls = %d", report, err, rec.calls)
	}
	if dls := d.DeadLetters("acme"); len(dls) != 1 {
		t.Fatalf("dead letters = %+v", dls)
	}
}

func TestPauseResumeAndUpdateEndpoint(t *testing.T) {
	d, rec, _ := newDispatcher(t)
	if err := d.Register(sampleSub("sub-1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := d.Pause("sub-1"); err != nil {
		t.Fatalf("pause: %v", err)
	}
	report, err := d.Dispatch(context.Background(), sampleEvent("ev-paused", "usage.booked"))
	if err != nil || report.Matched != 0 || rec.calls != 0 {
		t.Fatalf("paused report = %+v, err = %v, calls = %d", report, err, rec.calls)
	}
	if err := d.Resume("sub-1"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if err := d.UpdateEndpoint("sub-1", "https://hooks.example.com/v2"); err != nil {
		t.Fatalf("update endpoint: %v", err)
	}
	report, err = d.Dispatch(context.Background(), sampleEvent("ev-resumed", "usage.booked"))
	if err != nil || report.Delivered != 1 || rec.last.URL.Path != "/v2" {
		t.Fatalf("resumed report = %+v, err = %v, path = %q", report, err, rec.last.URL.Path)
	}
}

func TestInvalidEventRefused(t *testing.T) {
	d, _, _ := newDispatcher(t)
	for _, ev := range []notify.Event{
		{Kind: "usage.booked", Tenant: "acme"},
		{ID: "ev-1", Tenant: "acme"},
		{ID: "ev-1", Kind: "usage.booked"},
	} {
		if _, err := d.Dispatch(context.Background(), ev); !errors.Is(err, webhook.ErrInvalidEvent) {
			t.Fatalf("event %+v: err = %v", ev, err)
		}
	}
}

func TestListAndDeliveriesScopedByTenant(t *testing.T) {
	d, _, _ := newDispatcher(t)
	if err := d.Register(sampleSub("sub-a")); err != nil {
		t.Fatalf("register sub-a: %v", err)
	}
	other := sampleSub("sub-b")
	other.Tenant = "globex"
	if err := d.Register(other); err != nil {
		t.Fatalf("register sub-b: %v", err)
	}
	if _, err := d.Dispatch(context.Background(), sampleEvent("ev-1", "usage.booked")); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if views := d.List("acme"); len(views) != 1 || views[0].ID != "sub-a" {
		t.Fatalf("acme views = %+v", views)
	}
	if got := d.Deliveries("globex"); len(got) != 0 {
		t.Fatalf("globex deliveries = %+v", got)
	}
	if got := d.Deliveries("acme"); len(got) != 1 {
		t.Fatalf("acme deliveries = %+v", got)
	}
}
