package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"example.com/billing/internal/audit"
	"example.com/billing/internal/auth"
	"example.com/billing/internal/billingrun"
	"example.com/billing/internal/clock"
	"example.com/billing/internal/httpx"
	"example.com/billing/internal/money"
	"example.com/billing/internal/store"
)

type billRequest struct {
	Period       string `json:"period,omitempty"`
	TaxRegion    string `json:"tax_region,omitempty"`
	ApplyCredits *bool  `json:"apply_credits,omitempty"`
	DueDays      int    `json:"due_days,omitempty"`
	Issue        bool   `json:"issue,omitempty"`
}

func (r billRequest) toBilling(tenant, sub string) billingrun.BillRequest {
	return billingrun.BillRequest{
		Tenant: tenant, Subscription: sub, Period: r.Period, TaxRegion: r.TaxRegion,
		ApplyCredits: r.ApplyCredits == nil || *r.ApplyCredits, DueDays: r.DueDays, Issue: r.Issue,
	}
}

type billResponse struct {
	Invoice        invoiceView `json:"invoice"`
	Period         string      `json:"period"`
	CreditsApplied amountView  `json:"credits_applied"`
	EventsBilled   int         `json:"events_billed"`
}

type creditDetailView struct {
	ID        string     `json:"id"`
	Amount    amountView `json:"amount"`
	Remaining amountView `json:"remaining"`
	Reason    string     `json:"reason"`
	At        string     `json:"at"`
	AppliedTo []string   `json:"applied_to"`
}

func requireTenant(w http.ResponseWriter, p auth.Principal) (string, bool) {
	tenant, err := tenantOf(p)
	if err != nil {
		httpx.FailError(w, err)
		return "", false
	}
	return tenant, true
}

// billSubscription answers `POST /api/subscriptions/{id}/bill`, generating a cycle invoice.
// Voided and mid-cycle seat-change invoices do not block billing the cycle.
func (a *API) billSubscription(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenant, ok := requireTenant(w, p)
	if !ok {
		return
	}
	target, req := httpx.Param(r, "id"), billRequest{}
	if err := decodeOptional(r, a.lim.BodyBytes, &req); err != nil {
		a.record(p, auth.ActionWriteInvoices, target, audit.OutcomeRefused, err.Error())
		httpx.FailError(w, err)
		return
	}
	res, err := a.billing.BillSubscription(req.toBilling(tenant, target))
	if err != nil {
		a.record(p, auth.ActionWriteInvoices, target, audit.OutcomeRefused, err.Error())
		httpx.FailError(w, billingError(err))
		return
	}
	a.record(p, auth.ActionWriteInvoices, target, audit.OutcomeAccepted, "billed "+res.Invoice.ID+" for "+res.Period.String())
	httpx.Write(w, http.StatusCreated, newBillResponse(res))
}

// runBilling answers `POST /api/billing/run`, billing every active subscription of the tenant.
func (a *API) runBilling(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenant, ok := requireTenant(w, p)
	if !ok {
		return
	}
	var req billRequest
	if err := decodeOptional(r, a.lim.BodyBytes, &req); err != nil {
		a.record(p, auth.ActionWriteInvoices, "", audit.OutcomeRefused, err.Error())
		httpx.FailError(w, err)
		return
	}
	res, err := a.billing.RunTenant(req.toBilling(tenant, ""))
	if err != nil {
		a.record(p, auth.ActionWriteInvoices, "", audit.OutcomeRefused, err.Error())
		httpx.FailError(w, billingError(err))
		return
	}
	billed, skipped := make([]billResponse, 0, len(res.Billed)), make([]map[string]string, 0, len(res.Skipped))
	for _, item := range res.Billed {
		billed = append(billed, newBillResponse(item))
	}
	for _, item := range res.Skipped {
		skipped = append(skipped, map[string]string{"subscription": item.Subscription, "reason": item.Reason})
	}
	a.record(p, auth.ActionWriteInvoices, "", audit.OutcomeAccepted, "billed "+itoa(len(billed))+", skipped "+itoa(len(skipped)))
	httpx.Write(w, http.StatusOK, map[string]any{"tenant": tenant, "period": res.Period, "billed": billed, "skipped": skipped, "count": len(billed)})
}

// issueInvoice answers `POST /api/invoices/{id}/issue`, moving a draft invoice to open or paid.
func (a *API) issueInvoice(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenant, ok := requireTenant(w, p)
	if !ok {
		return
	}
	target := httpx.Param(r, "id")
	inv, err := a.billing.IssueInvoice(tenant, target)
	if err != nil {
		a.record(p, auth.ActionWriteInvoices, target, audit.OutcomeRefused, err.Error())
		httpx.FailError(w, billingError(err))
		return
	}
	a.record(p, auth.ActionWriteInvoices, target, audit.OutcomeAccepted, "issued "+inv.ID+" as "+string(inv.Status))
	httpx.Write(w, http.StatusOK, newInvoiceView(inv))
}

// voidInvoice answers `POST /api/invoices/{id}/void`, voiding an unpaid draft or open invoice.
func (a *API) voidInvoice(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenant, ok := requireTenant(w, p)
	if !ok {
		return
	}
	target := httpx.Param(r, "id")
	var req struct {
		Reason string `json:"reason,omitempty"`
	}
	if err := decodeOptional(r, a.lim.BodyBytes, &req); err != nil {
		a.record(p, auth.ActionWriteInvoices, target, audit.OutcomeRefused, err.Error())
		httpx.FailError(w, err)
		return
	}
	res, err := a.billing.VoidInvoice(tenant, target, req.Reason)
	if err != nil {
		a.record(p, auth.ActionWriteInvoices, target, audit.OutcomeRefused, err.Error())
		httpx.FailError(w, billingError(err))
		return
	}
	a.record(p, auth.ActionWriteInvoices, target, audit.OutcomeAccepted, "voided "+res.Invoice.ID)
	httpx.Write(w, http.StatusOK, map[string]any{
		"invoice": newInvoiceView(res.Invoice), "credits_restored": newAmountView(res.CreditsRestored),
		"events_released": res.EventsReleased, "reason": res.Reason,
	})
}

// listCredits answers `GET /api/accounts/{id}/credits` with the account's credits and its remaining
// unapplied balance.
func (a *API) listCredits(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	tenant, ok := requireTenant(w, p)
	if !ok {
		return
	}
	account, err := a.store.AccountInTenant(tenant, httpx.Param(r, "id"))
	if err != nil {
		httpx.FailError(w, httpx.NotFoundError("no such account"))
		return
	}
	details, err := a.store.AvailableCredits(tenant, account.ID)
	if err != nil {
		httpx.FailError(w, httpx.Unprocessable(err.Error()))
		return
	}
	balance, err := a.store.AvailableCreditBalance(tenant, account.ID, a.cfg.Currency)
	if err != nil {
		httpx.FailError(w, httpx.Unprocessable(err.Error()))
		return
	}
	views := make([]creditDetailView, 0, len(details))
	for _, d := range details {
		views = append(views, creditDetailView{
			ID: d.Credit.ID, Amount: newAmountView(d.Credit.Amount), Remaining: newAmountView(d.Remaining),
			Reason: d.Credit.Reason, At: clock.Format(d.Credit.At), AppliedTo: d.AppliedTo,
		})
	}
	httpx.Write(w, http.StatusOK, map[string]any{"tenant": tenant, "account": account.ID, "balance": newAmountView(balance), "credits": views, "count": len(views)})
}

func newBillResponse(res billingrun.BillResult) billResponse {
	return billResponse{Invoice: newInvoiceView(res.Invoice), Period: res.Period.String(), CreditsApplied: newAmountView(res.CreditsApplied), EventsBilled: res.EventsBilled}
}

func billingError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return httpx.NotFoundError(err.Error())
	case errors.Is(err, billingrun.ErrAlreadyBilled), errors.Is(err, billingrun.ErrInvalidState):
		return httpx.Conflict(err.Error())
	case errors.Is(err, billingrun.ErrBadRequest):
		return httpx.BadRequest(err.Error())
	case errors.Is(err, billingrun.ErrCanceled), errors.Is(err, billingrun.ErrNothingToBill),
		errors.Is(err, billingrun.ErrHasPayments), errors.Is(err, money.ErrMismatch),
		errors.Is(err, store.ErrInvalid), errors.Is(err, store.ErrCap):
		return httpx.Unprocessable(err.Error())
	default:
		return err
	}
}

func decodeOptional(req *http.Request, limit int64, target interface{}) error {
	if req.Body == nil || req.Body == http.NoBody {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, limit+1))
	if err != nil {
		return fmt.Errorf("%w: %v", httpx.ErrBadRequest, err)
	}
	if int64(len(body)) > limit {
		return fmt.Errorf("%w: the body is above %d bytes", httpx.ErrTooLarge, limit)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return fmt.Errorf("%w: %v", httpx.ErrBadRequest, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("%w: the body carries more than one object", httpx.ErrBadRequest)
	}
	return nil
}
