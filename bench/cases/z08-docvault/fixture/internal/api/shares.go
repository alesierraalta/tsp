package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"example.com/docvault/internal/audit"
	"example.com/docvault/internal/auth"
	"example.com/docvault/internal/httpx"
	"example.com/docvault/internal/report"
	"example.com/docvault/internal/share"
	"example.com/docvault/internal/vault"
)

type shareRequest struct {
	Label         string `json:"label"`
	TTLSeconds    int64  `json:"ttl_seconds"`
	MaxUses       int    `json:"max_uses"`
	AllowDownload bool   `json:"allow_download"`
}

// handleShareCreate mints an expiring share link for one document in the caller's tenant.
func (a *API) handleShareCreate(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.principal(w, r, auth.ActionShare)
	if !ok {
		return
	}
	doc, err := a.docOf(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !auth.InTenant(pr, doc.Tenant) {
		httpx.Fail(w, http.StatusNotFound, "no such document")
		return
	}
	var req shareRequest
	if err := httpx.DecodeJSON(w, r, a.limits.MaxBody, &req); err != nil {
		httpx.Fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.TTLSeconds < 0 || req.TTLSeconds > int64(share.MaxTTL/time.Second) {
		a.trail.Record(pr.Subject, pr.Tenant, auth.ActionShare, doc.Key, audit.OutcomeRefused, "ttl out of range")
		httpx.Fail(w, http.StatusBadRequest, fmt.Sprintf("ttl_seconds must be between 0 and %d", int64(share.MaxTTL/time.Second)))
		return
	}
	sh, err := a.shares.Create(share.CreateInput{
		DocID: doc.ID, DocKey: doc.Key, Tenant: pr.Tenant, CreatedBy: pr.Subject,
		Label: req.Label, TTL: time.Duration(req.TTLSeconds) * time.Second,
		MaxUses: req.MaxUses, AllowDownload: req.AllowDownload,
	})
	if err != nil {
		a.trail.Record(pr.Subject, pr.Tenant, auth.ActionShare, doc.Key, audit.OutcomeRefused, err.Error())
		a.failShare(w, err)
		return
	}
	a.trail.Record(pr.Subject, pr.Tenant, auth.ActionShare, doc.Key, audit.OutcomeOK, fmt.Sprintf("created share %s", sh.ID))
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"share": sh, "url": share.PublicURL(sh.Token)})
}

// handleDocShares lists the share links of one document in the caller's tenant.
func (a *API) handleDocShares(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.principal(w, r, auth.ActionRead)
	if !ok {
		return
	}
	doc, err := a.docOf(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !auth.InTenant(pr, doc.Tenant) {
		httpx.Fail(w, http.StatusNotFound, "no such document")
		return
	}
	a.writeShareList(w, r, pr, doc.ID, doc.Key)
}

// handleShares lists all share links in the caller's tenant.
func (a *API) handleShares(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.principal(w, r, auth.ActionRead)
	if !ok {
		return
	}
	a.writeShareList(w, r, pr, strings.TrimSpace(r.URL.Query().Get("doc_id")), "")
}

func (a *API) writeShareList(w http.ResponseWriter, r *http.Request, pr auth.Principal, docID, object string) {
	limit := a.limits.ClampPage(queryInt(r, "limit", 0))
	items := a.shares.List(pr.Tenant, docID, limit)
	a.trail.Record(pr.Subject, pr.Tenant, auth.ActionRead, object, audit.OutcomeOK, fmt.Sprintf("listed %d shares", len(items)))
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"shares": items, "limit": limit})
}

// handleSharesExport exports the caller's tenant share links as CSV.
func (a *API) handleSharesExport(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.principal(w, r, auth.ActionExport)
	if !ok {
		return
	}
	items := a.shares.List(pr.Tenant, "", 0)
	body, err := report.SharesCSV(items)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.trail.Record(pr.Subject, pr.Tenant, auth.ActionExport, "shares.csv", audit.OutcomeOK, fmt.Sprintf("exported %d shares", len(items)))
	w.Header().Set("Content-Disposition", "attachment; filename=\"shares.csv\"")
	httpx.WriteText(w, http.StatusOK, body)
}

// handleShareRevoke revokes one share link in the caller's tenant.
func (a *API) handleShareRevoke(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.principal(w, r, auth.ActionShare)
	if !ok {
		return
	}
	id := httpx.Param(r, "id")
	sh, err := a.shares.Revoke(id, pr.Tenant)
	if err != nil {
		a.trail.Record(pr.Subject, pr.Tenant, auth.ActionShare, id, audit.OutcomeRefused, err.Error())
		a.failShare(w, err)
		return
	}
	a.trail.Record(pr.Subject, pr.Tenant, auth.ActionShare, sh.DocKey, audit.OutcomeOK, fmt.Sprintf("revoked share %s", sh.ID))
	httpx.WriteJSON(w, http.StatusOK, sh)
}

// handleShareView renders the escaped HTML page of a shared document.
func (a *API) handleShareView(w http.ResponseWriter, r *http.Request) {
	token := httpx.Param(r, "token")
	sh, doc, body, ok := a.resolveShareObject(w, token, share.AccessView)
	if !ok {
		return
	}
	a.trail.Record("share:"+sh.ID, sh.Tenant, auth.ActionRead, sh.DocKey, audit.OutcomeOK, "share view")
	httpx.WriteHTML(w, http.StatusOK, report.SharePageHTML(doc, body, sh, token, a.now()))
}

// handleShareDownload streams the shared document bytes as an attachment with byte-range support.
func (a *API) handleShareDownload(w http.ResponseWriter, r *http.Request) {
	token := httpx.Param(r, "token")
	sh, doc, body, ok := a.resolveShareObject(w, token, share.AccessDownload)
	if !ok {
		return
	}
	start, end, err := vault.ParseRange(r.Header.Get("Range"), int64(len(body)))
	if err != nil {
		a.shares.Release(sh.ID)
		httpx.Fail(w, http.StatusRequestedRangeNotSatisfiable, err.Error())
		return
	}
	slice := body[start:end]
	a.trail.Record("share:"+sh.ID, sh.Tenant, auth.ActionRead, sh.DocKey, audit.OutcomeOK, fmt.Sprintf("share download %d-%d", start, end))
	w.Header().Set("Content-Disposition", "attachment; filename=\""+safeFilename(doc.Key)+"\"")
	w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
	w.Header().Set("Content-Type", http.DetectContentType(slice))
	w.WriteHeader(http.StatusOK)
	w.Write(slice)
}

func (a *API) resolveShareObject(w http.ResponseWriter, token string, mode share.AccessMode) (share.Share, vault.Doc, []byte, bool) {
	sh, err := a.shares.Redeem(token, mode)
	if err != nil {
		a.trail.Record("share", "", auth.ActionRead, mode.String(), audit.OutcomeRefused, err.Error())
		a.failShare(w, err)
		return share.Share{}, vault.Doc{}, nil, false
	}
	doc, err := a.vault.Store().Get(sh.DocKey)
	if err != nil || doc.ID != sh.DocID || doc.Tenant != sh.Tenant {
		a.shares.Release(sh.ID)
		a.trail.Record("share:"+sh.ID, sh.Tenant, auth.ActionRead, sh.DocKey, audit.OutcomeRefused, "document unavailable")
		httpx.Fail(w, http.StatusNotFound, "no such document")
		return share.Share{}, vault.Doc{}, nil, false
	}
	body, err := a.vault.Read(doc.Key)
	if err != nil {
		a.shares.Release(sh.ID)
		a.trail.Record("share:"+sh.ID, sh.Tenant, auth.ActionRead, sh.DocKey, audit.OutcomeFailed, err.Error())
		a.fail(w, nil, err)
		return share.Share{}, vault.Doc{}, nil, false
	}
	return sh, doc, body, true
}

func (a *API) failShare(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, share.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, share.ErrDownloadDenied):
		status = http.StatusForbidden
	case errors.Is(err, share.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, share.ErrExpired), errors.Is(err, share.ErrRevoked), errors.Is(err, share.ErrExhausted):
		status = http.StatusGone
	case errors.Is(err, share.ErrLimit):
		status = http.StatusTooManyRequests
	}
	httpx.Fail(w, status, err.Error())
}
