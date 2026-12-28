package shiptrack_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/shiptrack/internal/identity"
)

func claimToken(d *deployment, tenant, subject string, scopes ...string) string {
	return d.service.Issue(subject, tenant, scopes)
}

func TestClaimLifecycleAndStatementClose(t *testing.T) {
	d := openDeployment(t, "")
	shipment := d.createShipment(t)
	d.ingestScan(t, shipment)

	tok := claimToken(d, "acme", "partner:shop",
		"claims:write", "claims:read", "claims:approve", "statements:close", "statements:read")

	status, body := d.callAs(t, tok, http.MethodPost, "/api/claims", map[string]any{
		"shipment": shipment,
		"reason":   "damaged",
		"amount":   "3.00",
		"note":     "<b>box bent</b>",
	}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("submit claim: status %d: %s", status, body)
	}
	var submitted struct {
		Claim struct {
			ID     string `json:"id"`
			Period string `json:"period"`
			Status string `json:"status"`
		} `json:"claim"`
		QuoteTotal string `json:"quote_total"`
	}
	if err := json.Unmarshal(body, &submitted); err != nil {
		t.Fatalf("decode claim: %v", err)
	}
	if submitted.Claim.Period != "2024-05" || submitted.Claim.Status != "pending" {
		t.Fatalf("unexpected claim: %+v", submitted.Claim)
	}
	if submitted.QuoteTotal != "7.57" {
		t.Fatalf("quote_total = %q, want 7.57", submitted.QuoteTotal)
	}

	status, htmlList := d.callAs(t, tok, http.MethodGet, "/api/claims", nil, "text/html")
	if status != http.StatusOK {
		t.Fatalf("list claims html: status %d: %s", status, htmlList)
	}
	if strings.Contains(string(htmlList), "<b>box bent</b>") || !strings.Contains(string(htmlList), "&lt;b&gt;box bent&lt;/b&gt;") {
		t.Fatalf("claim note was not escaped: %s", htmlList)
	}

	status, body = d.callAs(t, tok, http.MethodPost, "/api/claims/"+submitted.Claim.ID+"/decision", map[string]any{
		"decision": "approve",
		"note":     "verified",
	}, "application/json")
	if status != http.StatusOK {
		t.Fatalf("approve claim: status %d: %s", status, body)
	}

	d.service.SetClock(func() time.Time {
		return time.Date(2024, 6, 10, 9, 0, 0, 0, time.UTC)
	})
	status, body = d.callAs(t, tok, http.MethodPost, "/api/close", map[string]any{"period": "2024-05"}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("close: status %d: %s", status, body)
	}
	var closed struct {
		Credit  string `json:"credit"`
		Balance string `json:"balance"`
	}
	if err := json.Unmarshal(body, &closed); err != nil {
		t.Fatalf("decode close: %v", err)
	}
	if closed.Credit != "3.00" || closed.Balance != "6.01" {
		t.Fatalf("close credit=%q balance=%q, want 3.00 and 6.01", closed.Credit, closed.Balance)
	}

	status, page := d.callAs(t, tok, http.MethodGet, "/api/statements/2024-05", nil, "text/html")
	if status != http.StatusOK {
		t.Fatalf("statement html: status %d: %s", status, page)
	}
	if !strings.Contains(string(page), "Approved credits") || !strings.Contains(string(page), "6.01") {
		t.Fatalf("statement html missing credits: %s", page)
	}

	status, body = d.callAs(t, tok, http.MethodGet, "/api/claims/"+submitted.Claim.ID, nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("show claim: status %d: %s", status, body)
	}
	var shown struct {
		Claim struct {
			Status        string `json:"status"`
			AppliedPeriod string `json:"applied_period"`
		} `json:"claim"`
	}
	if err := json.Unmarshal(body, &shown); err != nil {
		t.Fatalf("decode shown claim: %v", err)
	}
	if shown.Claim.Status != "applied" || shown.Claim.AppliedPeriod != "2024-05" {
		t.Fatalf("claim after close = %+v", shown.Claim)
	}

	// Re-closing preserves the same applied credit.
	status, body = d.callAs(t, tok, http.MethodPost, "/api/close", map[string]any{"period": "2024-05"}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("re-close: status %d: %s", status, body)
	}
	if err := json.Unmarshal(body, &closed); err != nil {
		t.Fatalf("decode re-close: %v", err)
	}
	if closed.Credit != "3.00" || closed.Balance != "6.01" {
		t.Fatalf("re-close credit=%q balance=%q, want 3.00 and 6.01", closed.Credit, closed.Balance)
	}
}

func TestClaimPartialApprovalAndScopeRules(t *testing.T) {
	d := openDeployment(t, "")
	if _, err := d.service.RegisterPartner(identity.Partner{Tenant: "acme", ID: "other", Name: "Other"}); err != nil {
		t.Fatalf("register other: %v", err)
	}
	shipment := d.createShipment(t)

	otherTok := claimToken(d, "acme", "partner:other", "claims:write", "claims:read")
	status, _ := d.callAs(t, otherTok, http.MethodPost, "/api/claims", map[string]any{
		"shipment": shipment,
		"reason":   "lost",
		"amount":   "2.00",
	}, "application/json")
	if status != http.StatusNotFound {
		t.Fatalf("foreign shipment claim: status %d, want 404", status)
	}

	approveOnly := claimToken(d, "acme", "partner:shop", "claims:approve")
	status, _ = d.callAs(t, approveOnly, http.MethodPost, "/api/claims/clm_0123456789abcdef0123456789abcdef/decision", map[string]any{
		"decision": "approve",
	}, "application/json")
	if status != http.StatusForbidden {
		t.Fatalf("approve without claims:read: status %d, want 403", status)
	}

	tok := claimToken(d, "acme", "partner:shop", "claims:write", "claims:read", "claims:approve")
	status, body := d.callAs(t, tok, http.MethodPost, "/api/claims", map[string]any{
		"shipment": shipment,
		"reason":   "late",
		"amount":   "7.57",
	}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("submit claim: status %d: %s", status, body)
	}
	var created struct {
		Claim struct {
			ID string `json:"id"`
		} `json:"claim"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode claim: %v", err)
	}
	status, body = d.callAs(t, tok, http.MethodPost, "/api/claims/"+created.Claim.ID+"/decision", map[string]any{
		"decision":        "approve",
		"approved_amount": "3.00",
	}, "application/json")
	if status != http.StatusOK {
		t.Fatalf("partial approve: status %d: %s", status, body)
	}
	var decided struct {
		Claim struct {
			Status   string `json:"status"`
			Approved string `json:"approved"`
		} `json:"claim"`
	}
	if err := json.Unmarshal(body, &decided); err != nil {
		t.Fatalf("decode decision: %v", err)
	}
	if decided.Claim.Status != "approved" || decided.Claim.Approved != "3.00" {
		t.Fatalf("decided = %+v", decided.Claim)
	}
	status, _ = d.callAs(t, tok, http.MethodPost, "/api/claims", map[string]any{
		"shipment": shipment,
		"reason":   "damaged",
		"amount":   "8.00",
	}, "application/json")
	if status != http.StatusConflict {
		t.Fatalf("over-quote claim: status %d, want 409", status)
	}
}
