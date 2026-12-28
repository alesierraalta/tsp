package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"example.com/relay"
	"example.com/relay/internal/netguard"
	"example.com/relay/internal/notify"
	"example.com/relay/internal/webhook"
)

type probeDoer struct {
	status int
	calls  int
	req    *http.Request
	body   []byte
}

func (p *probeDoer) Do(req *http.Request) (*http.Response, error) {
	p.calls++
	p.req = req
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		p.body = b
	}
	return &http.Response{
		StatusCode: p.status,
		Body:       io.NopCloser(strings.NewReader("ok")),
		Header:     http.Header{},
	}, nil
}

func openService(doer *probeDoer) *relay.Service {
	svc, err := relay.Open(relay.Options{
		Allowlist: []string{"hooks.example.com"},
		Doer:      doer,
		Attempts:  1,
		Backoff:   time.Millisecond,
	})
	if err != nil {
		panic(err)
	}
	svc.SetClock(func() time.Time { return time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC) })
	svc.Webhooks().SetSleep(func(time.Duration) {})
	return svc
}

func main() {
	ctx := context.Background()
	oldSecret := "initial-secret-0123456789abcdef"
	newSecret := "rotated-secret-fedcba9876543210"
	ev := relay.Event{
		ID:      "ev-1",
		Kind:    "usage.booked",
		Tenant:  "acme",
		Payload: []byte(`{"amount":250}`),
	}

	switch os.Args[1] {
	case "D1":
		doer := &probeDoer{status: http.StatusServiceUnavailable}
		svc := openService(doer)
		if err := svc.RegisterWebhook(relay.Subscription{
			ID:       "sub-1",
			Tenant:   "acme",
			Endpoint: "https://hooks.example.com/events",
			Secret:   oldSecret,
			Kinds:    []string{"usage.booked"},
			Active:   true,
		}); err != nil {
			panic(err)
		}
		_, _ = svc.DispatchWebhook(ctx, ev)
		doer.status = http.StatusOK
		report, _ := svc.DispatchWebhook(ctx, ev)
		openDL := 0
		for _, dl := range svc.DeadLetters("acme") {
			if !dl.Resolved {
				openDL++
			}
		}
		fmt.Printf("D1 redispatch after 503: delivered=%d skipped=%d calls=%d open_dl=%d\n",
			report.Delivered, report.Skipped, doer.calls, openDL)

	case "D2":
		doer := &probeDoer{status: http.StatusServiceUnavailable}
		svc := openService(doer)
		if err := svc.RegisterWebhook(relay.Subscription{
			ID:       "sub-1",
			Tenant:   "acme",
			Endpoint: "https://hooks.example.com/events",
			Secret:   oldSecret,
			Kinds:    []string{"usage.booked"},
			Active:   true,
		}); err != nil {
			panic(err)
		}
		_, _ = svc.DispatchWebhook(ctx, ev)
		dls := svc.DeadLetters("acme")
		if len(dls) != 1 {
			panic(fmt.Sprintf("dead letters = %d", len(dls)))
		}
		if err := svc.RotateWebhookSecret("sub-1", newSecret, time.Hour); err != nil {
			panic(err)
		}
		doer.status = http.StatusOK
		if _, err := svc.ReplayDeadLetter(ctx, dls[0].ID); err != nil {
			panic(err)
		}
		sig := doer.req.Header.Get(notify.SignatureHeader)
		prev := doer.req.Header.Get(webhook.PreviousSignatureHeader)
		fmt.Printf("D2 replay after rotation: new=%t old=%t prev=%t\n",
			notify.Verify(newSecret, doer.body, sig),
			notify.Verify(oldSecret, doer.body, sig),
			notify.Verify(oldSecret, doer.body, prev))

	case "D3":
		doer := &probeDoer{status: http.StatusOK}
		svc := openService(doer)
		if err := svc.RegisterWebhook(relay.Subscription{
			ID:       "sub-1",
			Tenant:   "acme",
			Endpoint: "https://blocked.example.com/events",
			Secret:   oldSecret,
			Kinds:    []string{"usage.booked"},
			Active:   true,
		}); err != nil {
			panic(err)
		}
		_, _ = svc.DispatchWebhook(ctx, ev)
		dls := svc.DeadLetters("acme")
		if len(dls) != 1 {
			panic(fmt.Sprintf("dead letters = %d", len(dls)))
		}
		_, err := svc.ReplayDeadLetter(ctx, dls[0].ID)
		errKind := "other"
		switch {
		case errors.Is(err, webhook.ErrNotRetryable):
			errKind = "not_retryable"
		case errors.Is(err, netguard.ErrBlocked):
			errKind = "blocked"
		}
		after, _ := svc.Webhooks().DeadLetter(dls[0].ID)
		fmt.Printf("D3 replay blocked endpoint: retryable=%t err=%s replays=%d\n",
			dls[0].Retryable, errKind, after.ReplayCount)
	}
}
