package webhook

import (
	"context"
	"fmt"
	"strings"
	"time"

	"example.com/relay/internal/notify"
)

// Dispatch delivers an event to every active subscription of ev.Tenant that asks for ev.Kind.
//
// An event is delivered at most once per subscription for a given event id: a repeat dispatch skips
// subscriptions that already accepted the event, while a subscription whose delivery failed remains
// eligible on a later dispatch. Failed deliveries are recorded in the dead-letter inbox.
func (d *Dispatcher) Dispatch(ctx context.Context, ev notify.Event) (DispatchReport, error) {
	if strings.TrimSpace(ev.ID) == "" || strings.TrimSpace(ev.Kind) == "" || strings.TrimSpace(ev.Tenant) == "" {
		return DispatchReport{}, fmt.Errorf("%w: id, kind, and tenant are required", ErrInvalidEvent)
	}
	report := DispatchReport{Event: ev.ID}
	if ev.At.IsZero() {
		ev.At = d.clockNow()
	}

	var firstErr error
	for _, raw := range d.registry.OfTenant(ev.Tenant) {
		key := deliveryKey{subID: raw.ID, eventID: ev.ID}
		d.mu.Lock()
		sub := d.applyMetaLocked(raw)
		if !sub.Active || !sub.Wants(ev.Kind) {
			d.mu.Unlock()
			continue
		}
		report.Matched++
		if prev, exists := d.byKey[key]; exists && prev.Delivered {
			d.mu.Unlock()
			report.Skipped++
			continue
		}
		sendCtx, signedSub := d.rotations.prepare(ctx, sub, d.now())
		d.mu.Unlock()

		delivery, err := d.notifier.Deliver(sendCtx, signedSub, ev)
		attempt := Attempt{
			Subscription: sub.ID, Event: ev.ID, Kind: ev.Kind, Tenant: ev.Tenant,
			Host: delivery.Host, Status: delivery.Status, Attempts: delivery.Attempts,
			Delivered: err == nil && delivery.Delivered, At: d.clockNow(),
		}
		if err != nil {
			attempt.Error = err.Error()
		}
		d.recordOutcome(key, sub, ev, attempt, err, false)
		if attempt.Delivered {
			report.Delivered++
		} else {
			report.Failed++
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return report, firstErr
}

// LookupDelivery returns the most recent delivery attempt for a subscription and event pair.
func (d *Dispatcher) LookupDelivery(subID, eventID string) (Attempt, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	att, ok := d.byKey[deliveryKey{subID: subID, eventID: eventID}]
	return att, ok
}

// Deliveries returns recorded delivery attempts in chronological order, optionally filtered by
// tenant (an empty tenant returns all attempts).
func (d *Dispatcher) Deliveries(tenant string) []Attempt {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []Attempt
	for _, att := range d.attempts {
		if tenant == "" || att.Tenant == tenant {
			out = append(out, att)
		}
	}
	return out
}

func (d *Dispatcher) recordOutcome(key deliveryKey, sub notify.Subscription, ev notify.Event, attempt Attempt, err error, fromReplay bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.byKey[key] = attempt
	d.attempts = append(d.attempts, attempt)
	if attempt.Delivered {
		d.inbox.resolve(key, attempt.At)
		return
	}
	d.inbox.record(key, sub, ev, attempt, err, fromReplay)
}

func (d *Dispatcher) clockNow() time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.now()
}
