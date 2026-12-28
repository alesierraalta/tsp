package store

import (
	"fmt"
	"sort"

	"example.com/billing/internal/clock"
	"example.com/billing/internal/money"
)

// CreditAllocation records part of an account credit applied to an invoice.
type CreditAllocation struct {
	Tenant, Credit, Invoice string
	Amount                  money.Amount
}

// CreditDetail pairs a stored credit with its unapplied remainder and allocated invoices.
type CreditDetail struct {
	Credit    Credit
	Remaining money.Amount
	AppliedTo []string
}

func (s *Store) creditsLocked(tenant, account string) []Credit {
	var out []Credit
	for _, c := range s.credits {
		if c.Tenant == tenant && c.Account == account {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) invoiceLocked(tenant, id string) (Invoice, error) {
	inv, ok := s.invoices[id]
	if !ok || inv.Tenant != tenant {
		return Invoice{}, fmt.Errorf("%w: invoice %q in tenant %q", ErrNotFound, id, tenant)
	}
	return inv, nil
}

func (s *Store) remainingLocked(tenant string, credit Credit) (money.Amount, []string, error) {
	rem, seen := credit.Amount, map[string]struct{}{}
	for _, a := range s.creditAllocs {
		if a.Tenant != tenant || a.Credit != credit.ID {
			continue
		}
		var err error
		if rem, err = rem.Sub(a.Amount); err != nil {
			return money.Amount{}, nil, err
		}
		seen[a.Invoice] = struct{}{}
	}
	if rem.Minor < 0 {
		rem = money.Zero(credit.Amount.Currency)
	}
	invs := make([]string, 0, len(seen))
	for id := range seen {
		invs = append(invs, id)
	}
	sort.Strings(invs)
	return rem, invs, nil
}

// AvailableCredits returns an account's credits in id order with each unapplied remainder.
func (s *Store) AvailableCredits(tenant, account string) ([]CreditDetail, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []CreditDetail
	for _, c := range s.creditsLocked(tenant, account) {
		rem, invs, err := s.remainingLocked(tenant, c)
		if err != nil {
			return nil, err
		}
		out = append(out, CreditDetail{Credit: c, Remaining: rem, AppliedTo: invs})
	}
	return out, nil
}

// AvailableCreditBalance returns the sum of unapplied credit remainders for an account in currency.
func (s *Store) AvailableCreditBalance(tenant, account, currency string) (money.Amount, error) {
	total, err := money.New(0, currency)
	if err != nil {
		return money.Amount{}, err
	}
	details, err := s.AvailableCredits(tenant, account)
	if err != nil {
		return money.Amount{}, err
	}
	for _, d := range details {
		if d.Remaining.Minor == 0 {
			continue
		}
		if total, err = total.Add(d.Remaining); err != nil {
			return money.Amount{}, err
		}
	}
	return total, nil
}

// AllocateCredits applies up to max of an account's unapplied credits to invoiceID in id order.
func (s *Store) AllocateCredits(tenant, account, invoiceID string, max money.Amount) (money.Amount, error) {
	if err := max.Validate(); err != nil {
		return money.Amount{}, err
	}
	if _, err := max.NonNegative(); err != nil || max.Minor == 0 {
		return money.Zero(max.Currency), err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, err := s.invoiceLocked(tenant, invoiceID)
	if err != nil {
		return money.Amount{}, err
	}
	if inv.Status == InvoiceVoid {
		return money.Amount{}, fmt.Errorf("%w: invoice %q is void", ErrInvalid, invoiceID)
	}
	if inv.Currency != max.Currency {
		return money.Amount{}, fmt.Errorf("%w: %s vs %s", money.ErrMismatch, max.Currency, inv.Currency)
	}
	needed, allocated, pending := max.Minor, int64(0), []CreditAllocation(nil)
	for _, c := range s.creditsLocked(tenant, account) {
		if needed == 0 {
			break
		}
		rem, _, err := s.remainingLocked(tenant, c)
		if err != nil {
			return money.Amount{}, err
		}
		if rem.Minor <= 0 {
			continue
		}
		if rem.Currency != max.Currency {
			return money.Amount{}, fmt.Errorf("%w: credit %q is in %s, invoice in %s", money.ErrMismatch, c.ID, rem.Currency, max.Currency)
		}
		take := min(rem.Minor, needed)
		pending = append(pending, CreditAllocation{Tenant: tenant, Credit: c.ID, Invoice: invoiceID, Amount: money.Amount{Minor: take, Currency: max.Currency}})
		needed, allocated = needed-take, allocated+take
	}
	s.creditAllocs = append(s.creditAllocs, pending...)
	return money.Amount{Minor: allocated, Currency: max.Currency}, nil
}

// RestoreCredits removes every credit allocation tied to invoiceID and returns the total restored.
func (s *Store) RestoreCredits(tenant, invoiceID, currency string) (money.Amount, error) {
	total, err := money.New(0, currency)
	if err != nil {
		return money.Amount{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]CreditAllocation, 0, len(s.creditAllocs))
	for _, a := range s.creditAllocs {
		if a.Tenant == tenant && a.Invoice == invoiceID {
			if total, err = total.Add(a.Amount); err != nil {
				return money.Amount{}, err
			}
			continue
		}
		kept = append(kept, a)
	}
	s.creditAllocs = kept
	return total, nil
}

// CycleUsage returns the unbilled (status "recorded") usage quantity for a subscription's metric
// inside period. Events that are already billed or archived are excluded.
func (s *Store) CycleUsage(tenant, subscription, metric string, period clock.Period) map[string]int64 {
	if metric == "" {
		return nil
	}
	s.mu.RLock()
	var total int64
	for _, e := range s.events {
		if e.Tenant == tenant && e.Subscription == subscription && e.Metric == metric && e.Status == EventRecorded && period.Contains(e.At) {
			total += e.Quantity
		}
	}
	s.mu.RUnlock()
	if total == 0 {
		return nil
	}
	return map[string]int64{metric: total}
}

// MarkEventsBilledFor marks recorded usage events of a subscription in period as billed by invoiceID.
func (s *Store) MarkEventsBilledFor(tenant, subscription, invoiceID string, period clock.Period) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.invoiceLocked(tenant, invoiceID); err != nil {
		return 0, err
	}
	var ids []string
	for id, e := range s.events {
		if e.Tenant == tenant && e.Subscription == subscription && period.Contains(e.At) && e.Status == EventRecorded {
			e.Status = EventBilled
			s.events[id] = e
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	sort.Strings(ids)
	s.billedEvents[invoiceID] = append(s.billedEvents[invoiceID], ids...)
	return len(ids), s.refreshUsage()
}

// ReleaseEventsFor returns usage events billed by invoiceID back to recorded status.
func (s *Store) ReleaseEventsFor(tenant, invoiceID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.invoiceLocked(tenant, invoiceID); err != nil {
		return 0, err
	}
	changed := 0
	for _, id := range s.billedEvents[invoiceID] {
		if e, ok := s.events[id]; ok && e.Tenant == tenant && e.Status == EventBilled {
			e.Status = EventRecorded
			s.events[id] = e
			changed++
		}
	}
	delete(s.billedEvents, invoiceID)
	if changed > 0 {
		return changed, s.refreshUsage()
	}
	return 0, nil
}
