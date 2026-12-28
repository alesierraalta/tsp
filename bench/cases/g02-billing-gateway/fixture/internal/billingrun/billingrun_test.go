package billingrun_test

import (
	"errors"
	"testing"
	"time"

	"example.com/billing/internal/billingrun"
	"example.com/billing/internal/clock"
	"example.com/billing/internal/config"
	"example.com/billing/internal/ids"
	"example.com/billing/internal/money"
	"example.com/billing/internal/store"
	"example.com/billing/internal/tax"
)

func newTestRunner(t *testing.T) (*store.Store, *billingrun.Runner, store.Subscription) {
	t.Helper()
	now := time.Date(2024, 4, 15, 10, 0, 0, 0, time.UTC)
	clk := clock.Fixed(now)
	st, err := store.Open(config.Default().Limits(), clk)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.PutTenant(store.Tenant{ID: "acme", Name: "Acme", Created: now.AddDate(0, -2, 0)}); err != nil {
		t.Fatalf("put tenant: %v", err)
	}
	plan := store.Plan{
		ID:               "pln-000000000000000000000010",
		Tenant:           "acme",
		Code:             "pro",
		Name:             "Pro",
		BasePrice:        eur(t, 5000),
		SeatPrice:        eur(t, 1000),
		UnitPrice:        eur(t, 2),
		IncludedSeats:    2,
		IncludedQuantity: 1000,
		Metric:           "requests",
		Active:           true,
	}
	if err := st.PutPlan(plan); err != nil {
		t.Fatalf("put plan: %v", err)
	}
	account := store.Account{
		ID:      "acc-000000000000000000000010",
		Tenant:  "acme",
		Email:   "billing@acme.example",
		Name:    "Acme Billing",
		Created: now.AddDate(0, -2, 0),
	}
	if err := st.PutAccount(account); err != nil {
		t.Fatalf("put account: %v", err)
	}
	sub := store.Subscription{
		ID:        "sub-000000000000000000000010",
		Tenant:    "acme",
		Account:   account.ID,
		Plan:      plan.ID,
		Seats:     4,
		Anchor:    time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC),
		Status:    store.StatusActive,
		UpdatedAt: now,
	}
	if err := st.PutSubscription(sub); err != nil {
		t.Fatalf("put subscription: %v", err)
	}
	table, err := tax.DefaultTable(10000)
	if err != nil {
		t.Fatalf("tax table: %v", err)
	}
	return st, billingrun.New(st, table, clk), sub
}

func eur(t *testing.T, minor int64) money.Amount {
	t.Helper()
	amt, err := money.New(minor, "EUR")
	if err != nil {
		t.Fatalf("money: %v", err)
	}
	return amt
}

func TestBillSubscriptionWithUsageTaxAndCredits(t *testing.T) {
	st, runner, sub := newTestRunner(t)
	now := time.Date(2024, 4, 15, 10, 0, 0, 0, time.UTC)
	if err := st.AddEvent(store.UsageEvent{
		ID:           ids.New(ids.UsageEvent),
		Tenant:       sub.Tenant,
		Account:      sub.Account,
		Subscription: sub.ID,
		Metric:       "requests",
		Quantity:     1500,
		At:           now.AddDate(0, 0, -2),
		Status:       store.EventRecorded,
	}); err != nil {
		t.Fatalf("add event: %v", err)
	}
	if err := st.AddCredit(store.Credit{
		ID:      ids.New(ids.Credit),
		Tenant:  sub.Tenant,
		Account: sub.Account,
		Amount:  eur(t, 2000),
		Reason:  "welcome credit",
		At:      now,
	}); err != nil {
		t.Fatalf("add credit: %v", err)
	}

	res, err := runner.BillSubscription(billingrun.BillRequest{
		Tenant:       sub.Tenant,
		Subscription: sub.ID,
		TaxRegion:    "ES",
		ApplyCredits: true,
	})
	if err != nil {
		t.Fatalf("bill: %v", err)
	}
	// base 5000 + seats 2000 + usage overage (500 * 2) 1000 = 8000; tax 21% = 1680; credit 2000 -> 7680
	if res.Invoice.Total.Minor != 7680 {
		t.Fatalf("total = %d, want 7680", res.Invoice.Total.Minor)
	}
	if res.Invoice.Status != store.InvoiceDraft {
		t.Fatalf("status = %s, want draft", res.Invoice.Status)
	}
	if res.CreditsApplied.Minor != 2000 {
		t.Fatalf("credits applied = %d, want 2000", res.CreditsApplied.Minor)
	}
	if res.EventsBilled != 1 {
		t.Fatalf("events billed = %d, want 1", res.EventsBilled)
	}

	_, err = runner.BillSubscription(billingrun.BillRequest{
		Tenant:       sub.Tenant,
		Subscription: sub.ID,
	})
	if !errors.Is(err, billingrun.ErrAlreadyBilled) {
		t.Fatalf("second bill err = %v, want ErrAlreadyBilled", err)
	}
}

func TestIssueAndVoidRestoreCreditsAndEvents(t *testing.T) {
	st, runner, sub := newTestRunner(t)
	now := time.Date(2024, 4, 15, 10, 0, 0, 0, time.UTC)
	eventID := ids.New(ids.UsageEvent)
	if err := st.AddEvent(store.UsageEvent{
		ID:           eventID,
		Tenant:       sub.Tenant,
		Account:      sub.Account,
		Subscription: sub.ID,
		Metric:       "requests",
		Quantity:     1200,
		At:           now.AddDate(0, 0, -1),
		Status:       store.EventRecorded,
	}); err != nil {
		t.Fatalf("add event: %v", err)
	}
	if err := st.AddCredit(store.Credit{
		ID:      ids.New(ids.Credit),
		Tenant:  sub.Tenant,
		Account: sub.Account,
		Amount:  eur(t, 10000),
		Reason:  "prepayment",
		At:      now,
	}); err != nil {
		t.Fatalf("add credit: %v", err)
	}

	res, err := runner.BillSubscription(billingrun.BillRequest{
		Tenant:       sub.Tenant,
		Subscription: sub.ID,
		ApplyCredits: true,
	})
	if err != nil {
		t.Fatalf("bill: %v", err)
	}
	if res.Invoice.Total.Minor != 0 {
		t.Fatalf("total = %d, want 0", res.Invoice.Total.Minor)
	}

	voidRes, err := runner.VoidInvoice(sub.Tenant, res.Invoice.ID, "issued in error")
	if err != nil {
		t.Fatalf("void: %v", err)
	}
	if voidRes.Invoice.Status != store.InvoiceVoid {
		t.Fatalf("status = %s, want void", voidRes.Invoice.Status)
	}
	if voidRes.CreditsRestored.Minor != 7400 {
		t.Fatalf("credits restored = %d, want 7400", voidRes.CreditsRestored.Minor)
	}
	if voidRes.EventsReleased != 1 {
		t.Fatalf("events released = %d, want 1", voidRes.EventsReleased)
	}
	event, err := st.Event(eventID)
	if err != nil {
		t.Fatalf("event: %v", err)
	}
	if event.Status != store.EventRecorded {
		t.Fatalf("event status = %s, want recorded", event.Status)
	}

	rebilled, err := runner.BillSubscription(billingrun.BillRequest{
		Tenant:       sub.Tenant,
		Subscription: sub.ID,
		ApplyCredits: true,
		Issue:        true,
	})
	if err != nil {
		t.Fatalf("rebill: %v", err)
	}
	if rebilled.Invoice.Status != store.InvoicePaid {
		t.Fatalf("status = %s, want paid", rebilled.Invoice.Status)
	}
}

func TestValidationRefusesInvalidInputsAndPaidVoid(t *testing.T) {
	st, runner, sub := newTestRunner(t)
	if _, err := runner.BillSubscription(billingrun.BillRequest{
		Tenant:       sub.Tenant,
		Subscription: sub.ID,
		TaxRegion:    "ZZ",
	}); !errors.Is(err, billingrun.ErrBadRequest) {
		t.Fatalf("unknown tax region err = %v", err)
	}
	if _, err := runner.BillSubscription(billingrun.BillRequest{
		Tenant:       sub.Tenant,
		Subscription: sub.ID,
		DueDays:      -1,
	}); !errors.Is(err, billingrun.ErrBadRequest) {
		t.Fatalf("negative due_days err = %v", err)
	}
	res, err := runner.BillSubscription(billingrun.BillRequest{
		Tenant:       sub.Tenant,
		Subscription: sub.ID,
		Issue:        true,
	})
	if err != nil {
		t.Fatalf("bill: %v", err)
	}
	if err := st.AddPayment(store.Payment{
		ID:      ids.New(ids.Payment),
		Tenant:  sub.Tenant,
		Invoice: res.Invoice.ID,
		Amount:  eur(t, 1000),
		At:      time.Date(2024, 4, 15, 11, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("payment: %v", err)
	}
	if _, err := runner.VoidInvoice(sub.Tenant, res.Invoice.ID, "nope"); !errors.Is(err, billingrun.ErrHasPayments) {
		t.Fatalf("void paid invoice err = %v, want ErrHasPayments", err)
	}
}

func TestRunTenantBillsActiveAndSkipsExisting(t *testing.T) {
	_, runner, sub := newTestRunner(t)
	first, err := runner.RunTenant(billingrun.RunRequest{Tenant: sub.Tenant})
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if len(first.Billed) != 1 || len(first.Skipped) != 0 {
		t.Fatalf("first run = %d billed, %d skipped", len(first.Billed), len(first.Skipped))
	}
	second, err := runner.RunTenant(billingrun.RunRequest{Tenant: sub.Tenant})
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if len(second.Billed) != 0 || len(second.Skipped) != 1 {
		t.Fatalf("second run = %d billed, %d skipped", len(second.Billed), len(second.Skipped))
	}
}
