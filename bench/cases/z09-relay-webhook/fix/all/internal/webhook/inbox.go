package webhook

import (
	"errors"
	"fmt"
	"time"

	"example.com/relay/internal/jobs"
	"example.com/relay/internal/notify"
)

// DeadLetter is a failed webhook delivery stored for inspection and optional replay.
type DeadLetter struct {
	ID             string       `json:"id"`
	SubscriptionID string       `json:"subscription_id"`
	Tenant         string       `json:"tenant"`
	Event          notify.Event `json:"event"`
	Attempts       int          `json:"attempts"`
	ReplayCount    int          `json:"replay_count"`
	Retryable      bool         `json:"retryable"`
	Resolved       bool         `json:"resolved"`
	LastError      string       `json:"last_error"`
	FirstAt        time.Time    `json:"first_at"`
	LastAt         time.Time    `json:"last_at"`
	ResolvedAt     time.Time    `json:"resolved_at,omitempty"`
}

type deadLetterInbox struct {
	nextID int
	order  []string
	byID   map[string]*DeadLetter
	open   map[deliveryKey]string
}

func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	return jobs.Retryable(err) &&
		!errors.Is(err, notify.ErrInvalid) &&
		!errors.Is(err, notify.ErrNotWanted)
}

func (in *deadLetterInbox) record(key deliveryKey, sub notify.Subscription, ev notify.Event, att Attempt, err error, fromReplay bool) {
	if id, ok := in.open[key]; ok {
		dl := in.byID[id]
		dl.Attempts += att.Attempts
		if fromReplay {
			dl.ReplayCount++
		}
		dl.Retryable, dl.LastError, dl.LastAt = isRetryable(err), att.Error, att.At
		return
	}
	in.nextID++
	id := fmt.Sprintf("dl-%d", in.nextID)
	ev.Payload = append([]byte(nil), ev.Payload...)
	dl := &DeadLetter{
		ID: id, SubscriptionID: sub.ID, Tenant: sub.Tenant, Event: ev,
		Attempts: att.Attempts, Retryable: isRetryable(err),
		LastError: att.Error, FirstAt: att.At, LastAt: att.At,
	}
	if fromReplay {
		dl.ReplayCount = 1
	}
	in.byID[id] = dl
	in.order = append(in.order, id)
	in.open[key] = id
}

func (in *deadLetterInbox) resolve(key deliveryKey, at time.Time) {
	id, ok := in.open[key]
	if !ok {
		return
	}
	dl := in.byID[id]
	dl.Resolved, dl.ResolvedAt, dl.LastError = true, at, ""
	delete(in.open, key)
}

func (in *deadLetterInbox) get(id string) (DeadLetter, bool) {
	dl, ok := in.byID[id]
	if !ok {
		return DeadLetter{}, false
	}
	out := *dl
	out.Event.Payload = append([]byte(nil), dl.Event.Payload...)
	return out, true
}

func (in *deadLetterInbox) list(tenant string) []DeadLetter {
	var out []DeadLetter
	for _, id := range in.order {
		if dl := in.byID[id]; tenant == "" || dl.Tenant == tenant {
			cp := *dl
			cp.Event.Payload = append([]byte(nil), dl.Event.Payload...)
			out = append(out, cp)
		}
	}
	return out
}

// DeadLetters returns dead-letter entries in creation order, optionally filtered by tenant.
func (d *Dispatcher) DeadLetters(tenant string) []DeadLetter {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inbox.list(tenant)
}

// DeadLetter returns a single dead-letter entry by id.
func (d *Dispatcher) DeadLetter(id string) (DeadLetter, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inbox.get(id)
}
