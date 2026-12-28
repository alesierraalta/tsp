package webhook

import (
	"context"
	"fmt"

	"example.com/relay/internal/notify"
)

// Replay re-sends one unresolved, retryable dead-letter delivery using the subscription's current
// configuration and signing secret (including X-Relay-Signature-Previous during a rotation grace
// period). Non-retryable entries are refused with ErrNotRetryable without contacting the endpoint.
func (d *Dispatcher) Replay(ctx context.Context, id string) (Attempt, error) {
	d.mu.Lock()
	dl, ok := d.inbox.get(id)
	d.mu.Unlock()
	if !ok {
		return Attempt{}, fmt.Errorf("%w: dead letter %q", ErrNotFound, id)
	}
	return d.replayEntry(ctx, dl)
}

// ReplayAll attempts to replay every unresolved, retryable dead-letter delivery for tenant (or all
// tenants when tenant is empty), leaving non-retryable and inactive entries in the inbox.
func (d *Dispatcher) ReplayAll(ctx context.Context, tenant string) (ReplayReport, error) {
	d.mu.Lock()
	entries := d.inbox.list(tenant)
	d.mu.Unlock()

	var report ReplayReport
	var firstErr error
	for _, dl := range entries {
		if dl.Resolved || !dl.Retryable {
			report.Skipped++
			continue
		}
		if sub, ok := d.currentSub(dl.SubscriptionID); !ok || !sub.Active {
			report.Skipped++
			continue
		}
		report.Attempted++
		att, err := d.replayEntry(ctx, dl)
		if err != nil {
			report.Failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if att.Delivered {
			report.Delivered++
		}
	}
	return report, firstErr
}

func (d *Dispatcher) replayEntry(ctx context.Context, dl DeadLetter) (Attempt, error) {
	if dl.Resolved {
		return Attempt{}, fmt.Errorf("%w: dead letter %q", ErrAlreadyResolved, dl.ID)
	}
	if !dl.Retryable {
		return Attempt{}, fmt.Errorf("%w: dead letter %q", ErrNotRetryable, dl.ID)
	}
	sub, ok := d.currentSub(dl.SubscriptionID)
	if !ok {
		return Attempt{}, fmt.Errorf("%w: subscription %q", ErrNotFound, dl.SubscriptionID)
	}
	if !sub.Active {
		return Attempt{}, fmt.Errorf("%w: subscription %q", ErrInactive, sub.ID)
	}
	d.mu.Lock()
	sendCtx, signedSub := d.rotations.prepare(ctx, sub, d.now())
	d.mu.Unlock()
	delivery, err := d.notifier.Deliver(sendCtx, signedSub, dl.Event)
	attempt := Attempt{
		Subscription: sub.ID, Event: dl.Event.ID, Kind: dl.Event.Kind, Tenant: dl.Tenant,
		Host: delivery.Host, Status: delivery.Status, Attempts: delivery.Attempts,
		Delivered: err == nil && delivery.Delivered, Replayed: true, At: d.clockNow(),
	}
	if err != nil {
		attempt.Error = err.Error()
	}
	d.recordOutcome(deliveryKey{subID: sub.ID, eventID: dl.Event.ID}, sub, dl.Event, attempt, err, true)
	if attempt.Delivered {
		return attempt, nil
	}
	if err == nil {
		err = fmt.Errorf("%w: status %d", notify.ErrFailed, delivery.Status)
	}
	return attempt, err
}
