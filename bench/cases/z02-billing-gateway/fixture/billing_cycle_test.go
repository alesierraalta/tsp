package billing_test

import (
	"net/http"
	"testing"

	"example.com/billing/internal/ids"
	"example.com/billing/internal/money"
	"example.com/billing/internal/store"
)

func TestCycleBillingEndpointAndDuplicateRefusal(t *testing.T) {
	service := open(t)
	bearer := token(t, service, "bruno", "globex", "invoices:read", "invoices:write")
	const subID = "sub-000000000000000000000003"

	rec := call(t, service, bearer, http.MethodPost, "/api/subscriptions/"+subID+"/bill", `{"tax_region":"DE"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	data := decode(t, rec)
	inv := data["invoice"].(map[string]any)
	if inv["status"] != "draft" {
		t.Fatalf("status = %v, want draft", inv["status"])
	}
	// Globex starter: base 3900 + 3 extra seats (900 * 3 = 2700) = 6600; 19% DE tax = 1254 -> 7854.
	total := inv["total"].(map[string]any)
	if minor := total["minor"].(float64); minor != 7854 {
		t.Fatalf("total minor = %v, want 7854", minor)
	}

	dup := call(t, service, bearer, http.MethodPost, "/api/subscriptions/"+subID+"/bill", `{}`)
	if dup.Code != http.StatusConflict {
		t.Fatalf("duplicate bill status = %d, body %s", dup.Code, dup.Body.String())
	}

	invID := inv["id"].(string)
	issued := call(t, service, bearer, http.MethodPost, "/api/invoices/"+invID+"/issue", "")
	if issued.Code != http.StatusOK {
		t.Fatalf("issue status = %d, body %s", issued.Code, issued.Body.String())
	}
	if decode(t, issued)["status"] != "open" {
		t.Fatalf("expected open status after issue")
	}

	voided := call(t, service, bearer, http.MethodPost, "/api/invoices/"+invID+"/void", `{"reason":"reissue"}`)
	if voided.Code != http.StatusOK {
		t.Fatalf("void status = %d, body %s", voided.Code, voided.Body.String())
	}
}

func TestCycleBillingValidationAndTenantIsolation(t *testing.T) {
	service := open(t)
	acme := token(t, service, "amara", "acme", "invoices:read", "invoices:write")
	const globexSub = "sub-000000000000000000000003"

	rec := call(t, service, acme, http.MethodPost, "/api/subscriptions/"+globexSub+"/bill", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant bill status = %d, body %s", rec.Code, rec.Body.String())
	}
	rec = call(t, service, acme, http.MethodPost, "/api/subscriptions/sub-000000000000000000000002/bill", `{"tax_region":"XX"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad tax region status = %d, body %s", rec.Code, rec.Body.String())
	}
	readonly := token(t, service, "amara", "acme", "invoices:read")
	rec = call(t, service, readonly, http.MethodPost, "/api/billing/run", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("readonly billing run status = %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestAccountCreditsListingAndTenantRun(t *testing.T) {
	service := open(t)
	amt, err := money.New(2500, "EUR")
	if err != nil {
		t.Fatalf("money: %v", err)
	}
	if err := service.Store().AddCredit(store.Credit{
		ID:      ids.New(ids.Credit),
		Tenant:  "acme",
		Account: "acc-000000000000000000000002",
		Amount:  amt,
		Reason:  "service credit",
		At:      seedNow,
	}); err != nil {
		t.Fatalf("add credit: %v", err)
	}
	bearer := token(t, service, "amara", "acme", "invoices:read", "invoices:write")
	data := decode(t, call(t, service, bearer, http.MethodGet, "/api/accounts/acc-000000000000000000000002/credits", ""))
	balance := data["balance"].(map[string]any)
	if minor := balance["minor"].(float64); minor != 2500 {
		t.Fatalf("balance minor = %v, want 2500", minor)
	}
	if count := data["count"].(float64); count != 1 {
		t.Fatalf("count = %v, want 1", count)
	}

	run := call(t, service, bearer, http.MethodPost, "/api/billing/run", `{"period":"2024-04-01"}`)
	if run.Code != http.StatusOK {
		t.Fatalf("billing run status = %d, body %s", run.Code, run.Body.String())
	}
	runData := decode(t, run)
	if count := runData["count"].(float64); count != 2 {
		t.Fatalf("billed count = %v, want 2", count)
	}
}
