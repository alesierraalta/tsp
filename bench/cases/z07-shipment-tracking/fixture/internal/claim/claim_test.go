package claim_test

import (
	"errors"
	"testing"
	"time"

	"example.com/shiptrack/internal/claim"
	"example.com/shiptrack/internal/clock"
	"example.com/shiptrack/internal/money"
)

const testShipment = "shp_0123456789abcdef0123456789abcdef"

func submitInput(amount money.Amount) claim.SubmitInput {
	return claim.SubmitInput{
		Tenant:     "acme",
		Partner:    "shop",
		Shipment:   testShipment,
		Period:     clock.Period{Year: 2024, Month: 5},
		Reason:     claim.ReasonDamaged,
		Requested:  amount,
		QuoteTotal: 757,
		Note:       "corner crushed",
		At:         time.Date(2024, 5, 20, 10, 0, 0, 0, time.UTC),
	}
}

func TestSubmitGetAndListClaims(t *testing.T) {
	ledger, err := claim.New(10)
	if err != nil {
		t.Fatalf("new ledger: %v", err)
	}
	created, err := ledger.Submit(submitInput(300))
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if created.Status != claim.StatusPending {
		t.Fatalf("status = %s, want pending", created.Status)
	}
	got, err := ledger.Get(created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Requested != 300 {
		t.Fatalf("requested = %s, want 3.00", got.Requested)
	}
	list := ledger.List("acme", "shop", claim.StatusPending)
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("list = %+v", list)
	}
	if other := ledger.List("globex", "shop", ""); len(other) != 0 {
		t.Fatalf("expected no claims for globex, got %d", len(other))
	}
}

func TestExceedsQuoteAndRejectedClaim(t *testing.T) {
	ledger, err := claim.New(10)
	if err != nil {
		t.Fatalf("new ledger: %v", err)
	}
	if _, err := ledger.Submit(submitInput(800)); !errors.Is(err, claim.ErrExceedsQuote) {
		t.Fatalf("over-quote claim: got %v, want ErrExceedsQuote", err)
	}
	first, err := ledger.Submit(submitInput(757))
	if err != nil {
		t.Fatalf("submit full quote: %v", err)
	}
	rejected, err := ledger.Decide("acme", "shop", first.ID, claim.DecisionInput{
		Approve: false,
		Note:    "insufficient photo",
		At:      time.Date(2024, 5, 21, 9, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if rejected.Status != claim.StatusRejected {
		t.Fatalf("status = %s, want rejected", rejected.Status)
	}
	if _, err := ledger.Submit(submitInput(757)); err != nil {
		t.Fatalf("replacement claim after rejection failed: %v", err)
	}
}

func TestDecidePartialApprovalAndConflict(t *testing.T) {
	ledger, err := claim.New(10)
	if err != nil {
		t.Fatalf("new ledger: %v", err)
	}
	c, err := ledger.Submit(submitInput(757))
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	approved, err := ledger.Decide("acme", "shop", c.ID, claim.DecisionInput{
		Approve:   true,
		Amount:    300,
		AmountSet: true,
		Note:      "partial damage",
		At:        time.Date(2024, 5, 21, 10, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if approved.Status != claim.StatusApproved || approved.Approved != 300 {
		t.Fatalf("approved = %+v", approved)
	}
	if _, err := ledger.Decide("acme", "shop", c.ID, claim.DecisionInput{Approve: false}); !errors.Is(err, claim.ErrConflict) {
		t.Fatalf("second decision: got %v, want ErrConflict", err)
	}
}

func TestForPeriodAndMarkAppliedIdempotent(t *testing.T) {
	ledger, err := claim.New(10)
	if err != nil {
		t.Fatalf("new ledger: %v", err)
	}
	c, err := ledger.Submit(submitInput(250))
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, err := ledger.Decide("acme", "shop", c.ID, claim.DecisionInput{Approve: true}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	period := clock.Period{Year: 2024, Month: 5}
	due := ledger.ForPeriod("acme", "shop", period)
	if len(due) != 1 || due[0].ID != c.ID {
		t.Fatalf("ForPeriod = %+v", due)
	}
	at := time.Date(2024, 6, 2, 10, 0, 0, 0, time.UTC)
	if err := ledger.MarkApplied("acme", "shop", period, []string{c.ID}, at); err != nil {
		t.Fatalf("MarkApplied: %v", err)
	}
	if err := ledger.MarkApplied("acme", "shop", period, []string{c.ID}, at.Add(time.Hour)); err != nil {
		t.Fatalf("second MarkApplied: %v", err)
	}
	if total := ledger.AppliedTotal("acme", "shop", period); total != 250 {
		t.Fatalf("AppliedTotal = %s, want 2.50", total)
	}
	again := ledger.ForPeriod("acme", "shop", period)
	if len(again) != 1 || again[0].Status != claim.StatusApplied || !again[0].AppliedAt.Equal(at) {
		t.Fatalf("re-close ForPeriod = %+v", again)
	}
}
