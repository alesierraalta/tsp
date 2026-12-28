// Package claim tracks merchant claims against shipments and the billing credits approved for them.
// Closing a shipment's accounting month applies every approved claim for that partner and period,
// transitions it to applied, and records the period it settled on.
package claim

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"example.com/shiptrack/internal/clock"
	"example.com/shiptrack/internal/idgen"
	"example.com/shiptrack/internal/money"
)

var (
	ErrInvalid      = errors.New("claim: invalid claim")
	ErrNotFound     = errors.New("claim: not found")
	ErrConflict     = errors.New("claim: state conflict")
	ErrExceedsQuote = errors.New("claim: exceeds shipment quote")
	ErrForeign      = errors.New("claim: belongs to another partner")
	ErrFull         = errors.New("claim: capacity reached")
)

type Reason string

const (
	ReasonDamaged Reason = "damaged"
	ReasonLost    Reason = "lost"
	ReasonLate    Reason = "late"
)

// ParseReason reads a reason exactly, with no case folding or trimming.
func ParseReason(raw string) (Reason, error) {
	switch Reason(raw) {
	case ReasonDamaged, ReasonLost, ReasonLate:
		return Reason(raw), nil
	}
	return "", fmt.Errorf("%w: reason %q", ErrInvalid, raw)
}

type Status string

const (
	StatusPending  Status = "pending"
	StatusApproved Status = "approved"
	StatusRejected Status = "rejected"
	StatusApplied  Status = "applied"
)

// ParseStatus reads a status exactly, with no case folding or trimming.
func ParseStatus(raw string) (Status, error) {
	switch Status(raw) {
	case StatusPending, StatusApproved, StatusRejected, StatusApplied:
		return Status(raw), nil
	}
	return "", fmt.Errorf("%w: status %q", ErrInvalid, raw)
}

// Claim is one credit request filed for a shipment.
type Claim struct {
	ID, Tenant, Partner, Shipment string
	Period, AppliedPeriod         clock.Period
	Reason                        Reason
	Status                        Status
	Requested, Approved           money.Amount
	Note, DecisionNote            string
	Created, DecidedAt, AppliedAt time.Time
}

// SubmitInput carries the attributes needed to record a new claim.
type SubmitInput struct {
	Tenant, Partner, Shipment string
	Period                    clock.Period
	Reason                    Reason
	Requested, QuoteTotal     money.Amount
	Note                      string
	At                        time.Time
}

// DecisionInput carries an approval or rejection for a pending claim.
type DecisionInput struct {
	Approve   bool
	Amount    money.Amount
	AmountSet bool
	Note      string
	At        time.Time
}

// Ledger holds claims in memory behind a read-write lock.
type Ledger struct {
	mu         sync.RWMutex
	claims     map[string]Claim
	byShipment map[string][]string
	order      []string
	max        int
}

// New returns an empty ledger bounded at max claims.
func New(max int) (*Ledger, error) {
	if max < 1 || max > 1000000 {
		return nil, fmt.Errorf("%w: cap %d", ErrInvalid, max)
	}
	return &Ledger{claims: map[string]Claim{}, byShipment: map[string][]string{}, max: max}, nil
}

// Submit records a new pending claim for a shipment. Multiple claims may be filed against the same
// shipment as long as the sum of pending claims (at their requested amount) and approved or applied
// claims (at their approved amount) does not exceed the shipment's quoted total; rejected claims do
// not count toward the cap.
func (l *Ledger) Submit(in SubmitInput) (Claim, error) {
	if in.Tenant == "" || in.Partner == "" || !idgen.Valid(in.Shipment) || !in.Period.Valid() {
		return Claim{}, fmt.Errorf("%w: missing owner, shipment or period", ErrInvalid)
	}
	if _, err := ParseReason(string(in.Reason)); err != nil {
		return Claim{}, err
	}
	if !in.Requested.Positive() || !in.QuoteTotal.Positive() {
		return Claim{}, fmt.Errorf("%w: amounts must be positive", ErrInvalid)
	}
	if err := checkNote(in.Note); err != nil {
		return Claim{}, err
	}
	id, err := idgen.New("clm")
	if err != nil {
		return Claim{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.claims) >= l.max {
		return Claim{}, fmt.Errorf("%w: %d claims", ErrFull, l.max)
	}
	reserved, err := l.reservedLocked(in.Shipment)
	if err != nil {
		return Claim{}, err
	}
	if next, err := money.Add(reserved, in.Requested); err != nil || next > in.QuoteTotal {
		return Claim{}, fmt.Errorf("%w: %s + %s exceeds %s", ErrExceedsQuote, reserved, in.Requested, in.QuoteTotal)
	}
	c := Claim{ID: id, Tenant: in.Tenant, Partner: in.Partner, Shipment: in.Shipment, Period: in.Period, Reason: in.Reason, Status: StatusPending, Requested: in.Requested, Note: in.Note, Created: utcOrNow(in.At)}
	l.claims[id], l.byShipment[in.Shipment], l.order = c, append(l.byShipment[in.Shipment], id), append(l.order, id)
	return c, nil
}

func (l *Ledger) reservedLocked(shipment string) (money.Amount, error) {
	var total money.Amount
	for _, id := range l.byShipment[shipment] {
		c := l.claims[id]
		if c.Status == StatusRejected {
			continue
		}
		amount := c.Requested
		if c.Status == StatusApproved || c.Status == StatusApplied {
			amount = c.Approved
		}
		sum, err := money.Add(total, amount)
		if err != nil {
			return 0, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		total = sum
	}
	return total, nil
}

// Get resolves a claim by id. Callers must verify tenant and partner ownership.
func (l *Ledger) Get(id string) (Claim, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	c, ok := l.claims[id]
	if !ok {
		return Claim{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	return c, nil
}

// List returns a partner's claims, newest first, optionally filtered by status.
func (l *Ledger) List(tenant, partner string, status Status) []Claim {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := l.matchingLocked(tenant, partner, func(c Claim) bool { return status == "" || c.Status == status })
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (l *Ledger) matchingLocked(tenant, partner string, keep func(Claim) bool) []Claim {
	out := make([]Claim, 0)
	for _, id := range l.order {
		if c := l.claims[id]; c.Tenant == tenant && c.Partner == partner && keep(c) {
			out = append(out, c)
		}
	}
	return out
}

// Decide approves or rejects a pending claim belonging to tenant and partner.
func (l *Ledger) Decide(tenant, partner, id string, in DecisionInput) (Claim, error) {
	if err := checkNote(in.Note); err != nil {
		return Claim{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.claims[id]
	if !ok {
		return Claim{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if c.Tenant != tenant || c.Partner != partner {
		return Claim{}, fmt.Errorf("%w: %q", ErrForeign, id)
	}
	if c.Status != StatusPending {
		return Claim{}, fmt.Errorf("%w: claim %q is %s", ErrConflict, id, c.Status)
	}
	if in.Approve {
		amount := c.Requested
		if in.AmountSet {
			amount = in.Amount
		}
		if !amount.Positive() || amount > c.Requested {
			return Claim{}, fmt.Errorf("%w: approved amount %s must be in (0, %s]", ErrInvalid, amount, c.Requested)
		}
		c.Status, c.Approved = StatusApproved, amount
	} else {
		if in.AmountSet {
			return Claim{}, fmt.Errorf("%w: rejected claim cannot carry an approved amount", ErrInvalid)
		}
		c.Status, c.Approved = StatusRejected, 0
	}
	c.DecisionNote, c.DecidedAt = in.Note, utcOrNow(in.At)
	l.claims[id] = c
	return c, nil
}

// ForPeriod returns claims approved for period or already applied to period, ordered stably.
func (l *Ledger) ForPeriod(tenant, partner string, period clock.Period) []Claim {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := l.matchingLocked(tenant, partner, func(c Claim) bool {
		return (c.Status == StatusApproved && c.Period == period) || (c.Status == StatusApplied && c.AppliedPeriod == period)
	})
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.Before(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// MarkApplied transitions approved claims for tenant and partner to applied for period.
func (l *Ledger) MarkApplied(tenant, partner string, period clock.Period, ids []string, at time.Time) error {
	if !period.Valid() {
		return fmt.Errorf("%w: period %q", ErrInvalid, period)
	}
	stamp := utcOrNow(at)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range ids {
		c, ok := l.claims[id]
		if !ok {
			return fmt.Errorf("%w: %q", ErrNotFound, id)
		}
		if c.Tenant != tenant || c.Partner != partner {
			return fmt.Errorf("%w: %q", ErrForeign, id)
		}
		if c.Status == StatusApplied && c.AppliedPeriod == period {
			continue
		}
		if c.Status != StatusApproved || c.Period != period {
			return fmt.Errorf("%w: claim %q is %s for %s", ErrConflict, id, c.Status, c.Period)
		}
	}
	for _, id := range ids {
		c := l.claims[id]
		if c.Status == StatusApplied && c.AppliedPeriod == period {
			continue
		}
		c.Status, c.AppliedPeriod, c.AppliedAt = StatusApplied, period, stamp
		l.claims[id] = c
	}
	return nil
}

// AppliedTotal sums approved amounts for claims already applied to period.
func (l *Ledger) AppliedTotal(tenant, partner string, period clock.Period) money.Amount {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var total money.Amount
	for _, c := range l.matchingLocked(tenant, partner, func(c Claim) bool { return c.Status == StatusApplied && c.AppliedPeriod == period }) {
		if next, err := money.Add(total, c.Approved); err == nil {
			total = next
		}
	}
	return total
}

func utcOrNow(at time.Time) time.Time {
	if at.IsZero() {
		return time.Now().UTC()
	}
	return at.UTC()
}

func checkNote(note string) error {
	for _, r := range note {
		if r < 0x20 && r != '\t' || r == 0x7f {
			return fmt.Errorf("%w: note carries a control character", ErrInvalid)
		}
	}
	return nil
}
