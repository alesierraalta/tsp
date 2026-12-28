package api

import (
	"errors"
	"fmt"
	"net/http"

	"example.com/shiptrack/internal/claim"
	"example.com/shiptrack/internal/clock"
	"example.com/shiptrack/internal/httpx"
	"example.com/shiptrack/internal/idgen"
	"example.com/shiptrack/internal/money"
	"example.com/shiptrack/internal/render"
)

type claimRequest struct {
	Shipment string `json:"shipment"`
	Reason   string `json:"reason"`
	Amount   string `json:"amount"`
	Note     string `json:"note"`
}

type claimDecisionRequest struct {
	Decision       string `json:"decision"`
	ApprovedAmount string `json:"approved_amount"`
	Note           string `json:"note"`
}

// submitClaim files a pending claim against a shipment owned by the token's partner. The claim is
// assigned to the shipment's UTC accounting month so closing that month applies approved credits to
// the same statement that billed the shipment.
func (a *API) submitClaim(w http.ResponseWriter, r *http.Request) {
	p, ok := principalOf(r)
	if !ok {
		httpx.JSONError(w, http.StatusUnauthorized, "unauthorized", "a bearer token is required")
		return
	}
	var req claimRequest
	if !a.decodeClaimBody(w, r, &req, "the body is not a claim") {
		return
	}
	if !idgen.Valid(req.Shipment) || len(req.Note) > a.deps.Config.Caps.MaxNote {
		httpx.BadRequest(w, "invalid shipment id or note length")
		return
	}
	reason, err := claim.ParseReason(req.Reason)
	if err != nil {
		httpx.BadRequest(w, "the claim reason is not accepted")
		return
	}
	amount, err := money.Parse(req.Amount)
	if err != nil || !amount.Positive() {
		httpx.BadRequest(w, "the claim amount must be a positive decimal")
		return
	}
	shipment, err := a.deps.Store.Shipment(req.Shipment)
	if err != nil || !ownedBy(shipment.Tenant, shipment.Partner, p) {
		missingShipment(w)
		return
	}
	quote, err := a.deps.Book.Rate(shipment.Service, shipment.Grams)
	if err != nil {
		httpx.BadRequest(w, "the shipment service has no rate")
		return
	}
	local := shipment.Created.In(a.deps.Config.ZoneOrDefault())
	period := clock.Period{Year: local.Year(), Month: local.Month()}
	created, err := a.deps.Claims.Submit(claim.SubmitInput{
		Tenant: p.partner.Tenant, Partner: p.partner.ID, Shipment: shipment.ID,
		Period: period, Reason: reason, Requested: amount, QuoteTotal: quote.Total,
		Note: req.Note, At: a.now(),
	})
	if err != nil {
		claimError(w, err)
		return
	}
	if err := a.auditWrite(p, "claim.submit", fmt.Sprintf("%s %s %s %s", created.ID, shipment.ID, reason, amount)); err != nil {
		httpx.Error(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"claim": claimView(created), "quote_total": quote.Total.String()})
}

func (a *API) listClaims(w http.ResponseWriter, r *http.Request) {
	p, ok := principalOf(r)
	if !ok {
		httpx.JSONError(w, http.StatusUnauthorized, "unauthorized", "a bearer token is required")
		return
	}
	limit, err := httpx.IntParam(r, "limit", a.deps.Config.Caps.PageSize, 1, a.deps.Config.Caps.PageSize)
	if err != nil {
		httpx.BadRequest(w, "the limit is not accepted")
		return
	}
	rawStatus, err := httpx.Param(r, "status")
	if err != nil {
		httpx.BadRequest(w, "the status filter is not accepted")
		return
	}
	var status claim.Status
	if rawStatus != "" {
		if status, err = claim.ParseStatus(rawStatus); err != nil {
			httpx.BadRequest(w, "the status filter is not accepted")
			return
		}
	}
	all := a.deps.Claims.List(p.partner.Tenant, p.partner.ID, status)
	if len(all) > limit {
		all = all[:limit]
	}
	if httpx.AcceptsJSON(r) {
		views := make([]map[string]any, len(all))
		for i, c := range all {
			views[i] = claimView(c)
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"claims": views, "count": len(views), "limit": limit})
		return
	}
	rows := make([][]string, len(all))
	for i, c := range all {
		rows[i] = []string{c.ID, c.Shipment, c.Period.String(), string(c.Reason), string(c.Status), c.Requested.String(), c.Approved.String(), c.Note}
	}
	httpx.HTML(w, http.StatusOK, render.Page("Claims", p.partner.ID, render.Table{
		Caption: "Shipment claims",
		Headers: []string{"ID", "Shipment", "Period", "Reason", "Status", "Requested", "Approved", "Note"},
		Rows:    rows, Numeric: []bool{false, false, false, false, false, true, true, false},
	}.HTML()))
}

func (a *API) showClaim(w http.ResponseWriter, r *http.Request) {
	p, ok := principalOf(r)
	if !ok {
		httpx.JSONError(w, http.StatusUnauthorized, "unauthorized", "a bearer token is required")
		return
	}
	c, err := a.deps.Claims.Get(httpx.Path(r, "id"))
	if err != nil || !ownedBy(c.Tenant, c.Partner, p) {
		missingClaim(w)
		return
	}
	if httpx.AcceptsJSON(r) {
		httpx.JSON(w, http.StatusOK, map[string]any{"claim": claimView(c)})
		return
	}
	body := render.DefinitionList([][2]string{
		{"ID", c.ID}, {"Shipment", c.Shipment}, {"Period", c.Period.String()},
		{"Reason", string(c.Reason)}, {"Status", string(c.Status)},
		{"Requested", c.Requested.String()}, {"Approved", c.Approved.String()},
		{"Note", c.Note}, {"Decision note", c.DecisionNote}, {"Applied period", formatPeriod(c.AppliedPeriod)},
	})
	httpx.HTML(w, http.StatusOK, render.Page("Claim "+c.ID, p.partner.ID, body))
}

func (a *API) decideClaim(w http.ResponseWriter, r *http.Request) {
	p, ok := principalOf(r)
	if !ok {
		httpx.JSONError(w, http.StatusUnauthorized, "unauthorized", "a bearer token is required")
		return
	}
	var req claimDecisionRequest
	if !a.decodeClaimBody(w, r, &req, "the body is not a claim decision") {
		return
	}
	if len(req.Note) > a.deps.Config.Caps.MaxNote {
		httpx.BadRequest(w, "the decision note is over the cap")
		return
	}
	if req.Decision != "approve" && req.Decision != "reject" {
		httpx.BadRequest(w, "decision must be approve or reject")
		return
	}
	approve := req.Decision == "approve"
	in := claim.DecisionInput{Approve: approve, Note: req.Note, At: a.now()}
	if req.ApprovedAmount != "" {
		parsed, err := money.Parse(req.ApprovedAmount)
		if err != nil {
			httpx.BadRequest(w, "approved_amount must be a decimal amount")
			return
		}
		in.Amount, in.AmountSet = parsed, true
	}
	updated, err := a.deps.Claims.Decide(p.partner.Tenant, p.partner.ID, httpx.Path(r, "id"), in)
	if err != nil {
		claimError(w, err)
		return
	}
	kind := "claim.reject"
	if approve {
		kind = "claim.approve"
	}
	if err := a.auditWrite(p, kind, fmt.Sprintf("%s %s", updated.ID, updated.Approved)); err != nil {
		httpx.Error(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"claim": claimView(updated)})
}

func (a *API) decodeClaimBody(w http.ResponseWriter, r *http.Request, dst any, badMsg string) bool {
	body, err := httpx.ReadBody(r, a.deps.Config.Caps.MaxBody)
	if err != nil {
		httpx.BadRequest(w, "the request body is over the cap")
		return false
	}
	if err := httpx.DecodeJSON(body, dst); err != nil {
		httpx.BadRequest(w, badMsg)
		return false
	}
	return true
}

func formatPeriod(p clock.Period) string {
	if p.Valid() {
		return p.String()
	}
	return ""
}

func claimView(c claim.Claim) map[string]any {
	decidedAt, appliedAt := "", ""
	if !c.DecidedAt.IsZero() {
		decidedAt = clock.FormatInstant(c.DecidedAt)
	}
	if !c.AppliedAt.IsZero() {
		appliedAt = clock.FormatInstant(c.AppliedAt)
	}
	return map[string]any{
		"id": c.ID, "shipment": c.Shipment, "period": c.Period.String(),
		"reason": string(c.Reason), "status": string(c.Status),
		"requested": c.Requested.String(), "approved": c.Approved.String(),
		"note": c.Note, "decision_note": c.DecisionNote,
		"created": clock.FormatInstant(c.Created), "decided_at": decidedAt,
		"applied_period": formatPeriod(c.AppliedPeriod), "applied_at": appliedAt,
	}
}

func missingClaim(w http.ResponseWriter) {
	httpx.JSONError(w, http.StatusNotFound, "not found", "no such claim")
}

func claimError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, claim.ErrNotFound), errors.Is(err, claim.ErrForeign):
		missingClaim(w)
	case errors.Is(err, claim.ErrExceedsQuote):
		httpx.JSONError(w, http.StatusConflict, "exceeds quote", err.Error())
	case errors.Is(err, claim.ErrConflict):
		httpx.JSONError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, claim.ErrFull):
		httpx.JSONError(w, http.StatusInsufficientStorage, "capacity reached", "the claim ledger holds its maximum number of records")
	case errors.Is(err, claim.ErrInvalid):
		httpx.BadRequest(w, err.Error())
	default:
		httpx.Error(w, err)
	}
}
