package api

import (
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"example.com/archive/internal/audit"
	"example.com/archive/internal/auth"
	"example.com/archive/internal/hold"
	"example.com/archive/internal/httpx"
	"example.com/archive/internal/store"
)

const maxHoldBody = 64 << 10

type holdRequest struct {
	Matter    string   `json:"matter"`
	Documents []string `json:"documents"`
	Batches   []string `json:"batches"`
	Until     string   `json:"until"`
}

type holdView struct {
	hold.Hold
	InForce bool `json:"in_force"`
}

// handleHoldCreate places a hold on documents and batches of the caller's tenant.
func (a *API) handleHoldCreate(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.principal(w, r, auth.ActionAdmin)
	if !ok {
		return
	}
	var body holdRequest
	if err := httpx.DecodeJSON(r, maxHoldBody, &body); err != nil {
		a.refuse(w, r, principal, auth.ActionAdmin, err.Error())
		return
	}
	for _, id := range body.Documents {
		record, err := a.store.Get(id)
		if err != nil || !auth.InTenant(principal, record.Tenant) {
			a.notFound(w, r, principal, auth.ActionAdmin, "no such document")
			return
		}
	}
	for _, batch := range body.Batches {
		if !ownsBatch(principal, a.runner.RecordsOf(batch)) {
			a.notFound(w, r, principal, auth.ActionAdmin, "no such batch")
			return
		}
	}
	now := a.clock()
	placed, err := a.holds.Place(hold.Hold{
		Tenant:    principal.Tenant,
		Matter:    strings.TrimSpace(body.Matter),
		Documents: body.Documents,
		Batches:   body.Batches,
		Until:     body.Until,
		PlacedBy:  principal.Subject,
	}, now)
	if err != nil {
		a.failHold(w, r, principal, auth.ActionAdmin, err)
		return
	}
	a.record(principal, auth.ActionAdmin, placed.ID, audit.OutcomeOK, "hold placed: "+placed.Matter)
	httpx.JSON(w, http.StatusCreated, viewHold(placed, now))
}

// handleHoldList lists the holds of the caller's tenant.
func (a *API) handleHoldList(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.principal(w, r, auth.ActionAdmin)
	if !ok {
		return
	}
	now := a.clock()
	views := []holdView{}
	for _, h := range a.holds.List(principal.Tenant) {
		views = append(views, viewHold(h, now))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"holds": views, "count": len(views)})
}

// handleHoldRelease ends one hold. The record stays, with the instant it was released.
func (a *API) handleHoldRelease(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.principal(w, r, auth.ActionAdmin)
	if !ok {
		return
	}
	now := a.clock()
	released, err := a.holds.Release(principal.Tenant, httpx.Param(r, "id"), now)
	if err != nil {
		a.failHold(w, r, principal, auth.ActionAdmin, err)
		return
	}
	a.record(principal, auth.ActionAdmin, released.ID, audit.OutcomeOK, "hold released: "+released.Matter)
	httpx.JSON(w, http.StatusOK, viewHold(released, now))
}

func viewHold(h hold.Hold, now time.Time) holdView {
	return holdView{Hold: h, InForce: h.Active(now)}
}

// ownsBatch reports whether a batch has committed objects and all of them are the principal's.
func ownsBatch(p auth.Principal, records []store.Record) bool {
	for _, record := range records {
		if !auth.InTenant(p, record.Tenant) {
			return false
		}
	}
	return len(records) > 0
}

// recordKeys are the keys under which a hold can cover one object.
func recordKeys(record store.Record) []string {
	return []string{hold.DocumentKey(record.ID), hold.BatchKey(record.Batch)}
}

// batchKeys are the keys under which a hold can cover a batch or anything it committed.
func (a *API) batchKeys(batch string) []string {
	keys := []string{hold.BatchKey(batch)}
	for _, record := range a.runner.RecordsOf(batch) {
		keys = append(keys, hold.DocumentKey(record.ID))
	}
	return keys
}

// heldBatches lists the batches with something a hold in force covers.
func (a *API) heldBatches(now time.Time) map[string]bool {
	held := map[string]bool{}
	for _, record := range a.store.All() {
		if a.holds.Covered(now, recordKeys(record)...) {
			held[record.Batch] = true
		}
	}
	return held
}

func heldNames(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func (a *API) failHold(w http.ResponseWriter, r *http.Request, p auth.Principal, action string, err error) {
	switch {
	case errors.Is(err, hold.ErrInvalid):
		a.refuse(w, r, p, action, err.Error())
	case errors.Is(err, hold.ErrNotFound):
		a.notFound(w, r, p, action, "no such hold")
	case errors.Is(err, hold.ErrHeld), errors.Is(err, hold.ErrReleased):
		a.record(p, action, r.URL.Path, audit.OutcomeRefused, err.Error())
		httpx.Fail(w, http.StatusConflict, err.Error())
	default:
		a.fail(w, r, p, action, err)
	}
}
