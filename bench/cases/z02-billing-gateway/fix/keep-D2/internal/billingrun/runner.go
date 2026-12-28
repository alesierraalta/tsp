// Package billingrun orchestrates cycle invoice generation, account credit application, and the
// draft-to-open and void transitions for invoices.
package billingrun

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"example.com/billing/internal/clock"
	"example.com/billing/internal/invoicing"
	"example.com/billing/internal/money"
	"example.com/billing/internal/store"
	"example.com/billing/internal/tax"
)

// DefaultDueDays is the payment window applied when due_days is omitted.
const DefaultDueDays = 14

var (
	ErrAlreadyBilled = errors.New("billingrun: subscription is already billed for this cycle")
	ErrCanceled      = errors.New("billingrun: subscription is canceled")
	ErrNothingToBill = errors.New("billingrun: subscription has no billable charges for this cycle")
	ErrInvalidState  = errors.New("billingrun: invalid invoice status transition")
	ErrHasPayments   = errors.New("billingrun: cannot void an invoice with recorded payments")
	ErrBadRequest    = errors.New("billingrun: invalid billing request")
)

// Runner executes cycle billing and invoice lifecycle operations against a store and tax table.
type Runner struct {
	mu    sync.Mutex
	store *store.Store
	tax   *tax.Table
	now   clock.Clock
}

// New returns a Runner backed by st, table and now.
func New(st *store.Store, table *tax.Table, now clock.Clock) *Runner {
	if now == nil {
		now = clock.System()
	}
	return &Runner{store: st, tax: table, now: now}
}

// SetClock updates the clock used to resolve default cycles and invoice timestamps.
func (r *Runner) SetClock(now clock.Clock) {
	if now != nil {
		r.mu.Lock()
		r.now = now
		r.mu.Unlock()
	}
}

// BillRequest specifies how to bill one subscription (or a tenant run when Subscription is empty).
type BillRequest struct {
	Tenant, Subscription, Period, TaxRegion string
	ApplyCredits, Issue                     bool
	DueDays                                 int
}

// RunRequest specifies a tenant-wide billing run across active subscriptions.
type RunRequest = BillRequest

// BillResult describes the invoice produced for one cycle.
type BillResult struct {
	Invoice        store.Invoice
	Period         clock.Period
	CreditsApplied money.Amount
	EventsBilled   int
}

// Skipped records a subscription left unbilled by a tenant run.
type Skipped struct{ Subscription, Reason string }

// RunResult summarizes a tenant billing run.
type RunResult struct {
	Period  string
	Billed  []BillResult
	Skipped []Skipped
}

// VoidResult describes the outcome of voiding an invoice.
type VoidResult struct {
	Invoice         store.Invoice
	CreditsRestored money.Amount
	EventsReleased  int
	Reason          string
}

// BillSubscription generates the cycle invoice for one subscription. Voided invoices and mid-cycle
// seat-change invoices do not block billing the cycle. Available account credits are applied after
// tax up to the full invoice total when ApplyCredits is true.
func (r *Runner) BillSubscription(req BillRequest) (BillResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.billLocked(req)
}

func (r *Runner) billLocked(req BillRequest) (BillResult, error) {
	dueDays, at, rate, err := r.validateCommon(req.Tenant, req.Period, req.TaxRegion, req.DueDays)
	if err != nil {
		return BillResult{}, err
	}
	sub, err := r.store.SubscriptionInTenant(req.Tenant, req.Subscription)
	if err != nil {
		return BillResult{}, err
	}
	if sub.Status == store.StatusCanceled {
		return BillResult{}, ErrCanceled
	}
	plan, err := r.store.Plan(sub.Plan)
	if err != nil {
		return BillResult{}, err
	}
	period, err := sub.Cycle(at)
	if err != nil {
		return BillResult{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	if _, exists := r.existingCycleInvoice(req.Tenant, sub.ID, period); exists {
		return BillResult{}, fmt.Errorf("%w: %s for %s", ErrAlreadyBilled, sub.ID, period)
	}
	currency, issued := plan.BasePrice.Currency, r.now().UTC()
	base := invoicing.Assembly{
		Tenant: req.Tenant, Account: sub.Account, Subscription: sub.ID, Plan: plan,
		Seats: sub.Seats, Period: period, Issued: issued, Due: issued.AddDate(0, 0, dueDays),
		Currency: currency, Usage: r.store.CycleUsage(req.Tenant, sub.ID, plan.Metric, period),
		TaxRate: rate, TaxBasis: r.tax.Basis(), Credits: money.Zero(currency),
	}
	final, err := invoicing.Assemble(base)
	if err != nil {
		return BillResult{}, fmt.Errorf("%w: %v", ErrNothingToBill, err)
	}
	applied := money.Zero(currency)
	if req.ApplyCredits && final.Total.Minor > 0 {
		avail, err := r.store.AvailableCreditBalance(req.Tenant, sub.Account, currency)
		if err != nil {
			return BillResult{}, err
		}
		if avail.Minor > 0 {
			toApply := money.Amount{Minor: min(avail.Minor, final.Total.Minor), Currency: currency}
			base.Credits = toApply
			if final, err = invoicing.Assemble(base); err != nil {
				return BillResult{}, err
			}
			applied = toApply
		}
	}
	if req.Issue {
		final.Status = issueStatus(final.Total)
	}
	if err := r.store.PutInvoice(final); err != nil {
		return BillResult{}, err
	}
	if applied.Minor > 0 {
		if _, err := r.store.AllocateCredits(req.Tenant, sub.Account, final.ID, applied); err != nil {
			return BillResult{}, err
		}
	}
	billedCount, err := r.store.MarkEventsBilledFor(req.Tenant, sub.ID, final.ID, period)
	if err != nil {
		return BillResult{}, err
	}
	return BillResult{Invoice: final, Period: period, CreditsApplied: applied, EventsBilled: billedCount}, nil
}

// RunTenant bills every active subscription of a tenant for the requested cycle.
func (r *Runner) RunTenant(req RunRequest) (RunResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, at, _, err := r.validateCommon(req.Tenant, req.Period, req.TaxRegion, req.DueDays)
	if err != nil {
		return RunResult{}, err
	}
	res := RunResult{Period: clock.Day(at).Format(time.DateOnly), Billed: []BillResult{}, Skipped: []Skipped{}}
	for _, sub := range r.store.Subscriptions(req.Tenant) {
		if sub.Status != store.StatusActive {
			continue
		}
		subReq := req
		subReq.Subscription = sub.ID
		billed, err := r.billLocked(subReq)
		if errors.Is(err, ErrAlreadyBilled) || errors.Is(err, ErrNothingToBill) {
			res.Skipped = append(res.Skipped, Skipped{Subscription: sub.ID, Reason: err.Error()})
			continue
		}
		if err != nil {
			return RunResult{}, err
		}
		res.Billed = append(res.Billed, billed)
	}
	return res, nil
}

// IssueInvoice transitions a draft invoice to open, or to paid when its total is zero.
func (r *Runner) IssueInvoice(tenant, invoiceID string) (store.Invoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	inv, err := r.store.InvoiceInTenant(tenant, invoiceID)
	if err != nil {
		return store.Invoice{}, err
	}
	if inv.Status != store.InvoiceDraft {
		return store.Invoice{}, fmt.Errorf("%w: invoice %q is %s", ErrInvalidState, inv.ID, inv.Status)
	}
	inv.Status = issueStatus(inv.Total)
	return inv, r.store.UpdateInvoice(inv)
}

// VoidInvoice voids an unpaid draft or open invoice, restoring credits and releasing billed events.
func (r *Runner) VoidInvoice(tenant, invoiceID, reason string) (VoidResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	inv, err := r.store.InvoiceInTenant(tenant, invoiceID)
	if err != nil {
		return VoidResult{}, err
	}
	if inv.Status == store.InvoiceVoid || inv.Status == store.InvoicePaid {
		return VoidResult{}, fmt.Errorf("%w: invoice %q is %s", ErrInvalidState, inv.ID, inv.Status)
	}
	if inv.Paid.Minor > 0 || len(r.store.PaymentsOf(tenant, inv.ID)) > 0 {
		return VoidResult{}, fmt.Errorf("%w: invoice %q", ErrHasPayments, inv.ID)
	}
	inv.Status = store.InvoiceVoid
	if err := r.store.UpdateInvoice(inv); err != nil {
		return VoidResult{}, err
	}
	restored, err := r.store.RestoreCredits(tenant, inv.ID, inv.Currency)
	if err != nil {
		return VoidResult{}, err
	}
	released, err := r.store.ReleaseEventsFor(tenant, inv.ID)
	if err != nil {
		return VoidResult{}, err
	}
	return VoidResult{Invoice: inv, CreditsRestored: restored, EventsReleased: released, Reason: reason}, nil
}

func (r *Runner) existingCycleInvoice(tenant, subscription string, period clock.Period) (store.Invoice, bool) {
	startDay := clock.DayNumber(period.Start)
	for _, inv := range r.store.Invoices(tenant) {
		if inv.Subscription == subscription && inv.Status != store.InvoiceVoid && !isProrationOnly(inv) && clock.DayNumber(inv.Period.Start) == startDay {
			return inv, true
		}
	}
	return store.Invoice{}, false
}

func isProrationOnly(inv store.Invoice) bool {
	if len(inv.Lines) == 0 {
		return false
	}
	for _, line := range inv.Lines {
		if line.Kind != invoicing.KindProration {
			return false
		}
	}
	return true
}

func (r *Runner) validateCommon(tenant, period, taxRegion string, dueDays int) (int, time.Time, tax.Rate, error) {
	if tenant == "" {
		return 0, time.Time{}, tax.Rate{}, fmt.Errorf("%w: tenant is required", ErrBadRequest)
	}
	if dueDays == 0 {
		dueDays = DefaultDueDays
	} else if dueDays < 0 || dueDays > 365 {
		return 0, time.Time{}, tax.Rate{}, fmt.Errorf("%w: due_days %d is outside 1..365", ErrBadRequest, dueDays)
	}
	at := r.now().UTC()
	if period != "" {
		parsed, err := time.Parse(time.DateOnly, period)
		if err != nil {
			return 0, time.Time{}, tax.Rate{}, fmt.Errorf("%w: period %q must be YYYY-MM-DD", ErrBadRequest, period)
		}
		at = parsed.UTC()
	}
	rate := tax.Rate{Region: "EXEMPT", Percent: 0}
	if taxRegion != "" {
		var err error
		if rate, err = r.tax.Rate(taxRegion); err != nil {
			return 0, time.Time{}, tax.Rate{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
	}
	return dueDays, at, rate, nil
}

func issueStatus(total money.Amount) store.InvoiceStatus {
	if total.Minor == 0 {
		return store.InvoicePaid
	}
	return store.InvoiceOpen
}
