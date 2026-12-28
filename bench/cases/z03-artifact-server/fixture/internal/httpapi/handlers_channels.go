package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"example.com/artifacts/internal/artifacts"
	"example.com/artifacts/internal/audit"
	"example.com/artifacts/internal/auth"
	"example.com/artifacts/internal/httpx"
	"example.com/artifacts/internal/releases"
	"example.com/artifacts/internal/storage"
)

type promoteRequest struct {
	ArtifactID  string `json:"artifact_id"`
	Note        string `json:"note,omitempty"`
	ExpectedSeq *int   `json:"expected_seq,omitempty"`
}

type rollbackRequest struct {
	Seq  int    `json:"seq,omitempty"`
	Note string `json:"note,omitempty"`
}

func (a *API) listChannels(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
	project, err := projectOf(principal)
	if err != nil {
		httpx.FailError(w, err)
		return
	}
	views := a.releases.List(project)
	httpx.Write(w, http.StatusOK, map[string]any{"project": project, "channels": views, "count": len(views)})
}

func (a *API) getChannel(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
	project, err := projectOf(principal)
	if err != nil {
		httpx.FailError(w, err)
		return
	}
	current, err := a.releases.Current(project, httpx.Param(r, "channel"))
	if err != nil {
		httpx.FailError(w, releaseError(err))
		return
	}
	httpx.Write(w, http.StatusOK, current)
}

func (a *API) channelHistory(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
	project, err := projectOf(principal)
	if err != nil {
		httpx.FailError(w, err)
		return
	}
	limit := a.cfg.PageSize
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		limit, err = strconv.Atoi(raw)
	}
	if err != nil || limit < 1 || limit > a.cfg.PageSize {
		httpx.FailError(w, httpx.BadRequest("limit must be between 1 and the deployment page size"))
		return
	}
	entries, total, err := a.releases.History(project, httpx.Param(r, "channel"), limit)
	if err != nil {
		httpx.FailError(w, releaseError(err))
		return
	}
	channel, _ := releases.NormalizeChannel(httpx.Param(r, "channel"))
	httpx.Write(w, http.StatusOK, map[string]any{"project": project, "channel": channel, "history": entries, "total": total, "limit": limit})
}

func (a *API) downloadChannel(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
	project, err := projectOf(principal)
	if err != nil {
		httpx.FailError(w, err)
		return
	}
	current, err := a.releases.Current(project, httpx.Param(r, "channel"))
	if err != nil {
		httpx.FailError(w, releaseError(err))
		return
	}
	record, err := a.store.InProject(project, current.ArtifactID)
	if err != nil {
		httpx.FailError(w, httpx.NotFoundError("the active artifact is not stored"))
		return
	}
	body, err := storage.ReadBlob(a.layout.Root(), current.Digest)
	if err != nil {
		httpx.FailError(w, httpx.NotFoundError("the active artifact's content is not stored"))
		return
	}
	contentType := "application/octet-stream"
	if strings.HasSuffix(current.Name, ".csv") || record.Kind == "report" {
		contentType = "text/csv"
	}
	w.Header().Set("X-Release-Channel", current.Channel)
	w.Header().Set("X-Release-Seq", strconv.Itoa(current.Seq))
	w.Header().Set("X-Artifact-ID", current.ArtifactID)
	w.Header().Set("X-Artifact-Digest", current.Digest)
	w.Header().Set("ETag", `"`+current.Digest+`"`)
	httpx.Attachment(w, contentType, current.Name, string(body))
}

func (a *API) promoteChannel(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
	project, channel, ok := a.releaseTarget(w, r, principal)
	if !ok {
		return
	}
	var req promoteRequest
	if err := httpx.Decode(r, a.cfg.MaxBody, &req); err != nil {
		a.refuse(w, principal, channel, err)
		return
	}
	record, err := a.store.InProject(project, req.ArtifactID)
	if err != nil {
		a.refuse(w, principal, channel, httpx.NotFoundError("no such artifact"))
		return
	}
	if record.Status == artifacts.Expired {
		a.refuse(w, principal, channel, httpx.Unprocessable("expired artifacts cannot be promoted"))
		return
	}
	if err := a.markPublished(&record, a.nowUTC()); err != nil {
		a.record(principal, "artifacts.write", record.ID, audit.OutcomeFailed, err.Error())
		httpx.FailError(w, err)
		return
	}
	entry, err := a.releases.Promote(releases.PromoteRequest{
		Project: project, Channel: channel, ArtifactID: record.ID, Name: record.Name,
		Digest: record.Digest, Bytes: record.Bytes, PromotedBy: principal.Subject, Note: req.Note, ExpectedSeq: req.ExpectedSeq,
	})
	if err != nil {
		a.refuse(w, principal, channel, releaseError(err))
		return
	}
	resp := a.notifyRelease(r, project, releases.KindPromoted, entry, map[string]any{"release": entry, "artifact": newArtifactView(record)})
	a.record(principal, "artifacts.write", channel, audit.OutcomeAccepted, "promoted "+record.ID)
	httpx.Write(w, http.StatusCreated, resp)
}

func (a *API) rollbackChannel(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
	project, channel, ok := a.releaseTarget(w, r, principal)
	if !ok {
		return
	}
	var req rollbackRequest
	if err := decodeOptionalJSON(r, a.cfg.MaxBody, &req); err != nil {
		a.refuse(w, principal, channel, err)
		return
	}
	rbReq := releases.RollbackRequest{Project: project, Channel: channel, TargetSeq: req.Seq, PromotedBy: principal.Subject, Note: req.Note}
	target, err := a.releases.PreviewRollback(rbReq)
	if err != nil {
		a.refuse(w, principal, channel, releaseError(err))
		return
	}
	if rec, err := a.store.InProject(project, target.ArtifactID); err != nil || rec.Status == artifacts.Expired {
		a.refuse(w, principal, channel, httpx.Conflict("the target release artifact is no longer stored"))
		return
	}
	if blobName, err := storage.BlobName(target.Digest); err != nil || !storage.Exists(a.layout.Root(), blobName) {
		a.refuse(w, principal, channel, httpx.Conflict("the target release artifact content is no longer stored"))
		return
	}
	entry, err := a.releases.Rollback(rbReq)
	if err != nil {
		a.refuse(w, principal, channel, releaseError(err))
		return
	}
	resp := a.notifyRelease(r, project, releases.KindRolledBack, entry, map[string]any{"release": entry})
	a.record(principal, "artifacts.write", channel, audit.OutcomeAccepted, "rolled back to "+entry.ArtifactID)
	httpx.Write(w, http.StatusOK, resp)
}

func (a *API) releaseTarget(w http.ResponseWriter, r *http.Request, principal auth.Principal) (string, string, bool) {
	project, err := projectOf(principal)
	if err != nil {
		httpx.FailError(w, err)
		return "", "", false
	}
	raw := httpx.Param(r, "channel")
	channel, err := releases.NormalizeChannel(raw)
	if err != nil {
		a.refuse(w, principal, raw, releaseError(err))
		return "", "", false
	}
	return project, channel, true
}

func (a *API) notifyRelease(r *http.Request, project, kind string, entry releases.Release, resp map[string]any) map[string]any {
	notified, notifyErr := releases.Notify(r.Context(), a.relay, a.subs(project), kind, entry)
	resp["notified"] = notified
	if notifyErr != nil {
		resp["notification_error"] = notifyErr.Error()
	}
	return resp
}

func (a *API) markPublished(record *artifacts.Record, now time.Time) error {
	record.Status = artifacts.Published
	if record.Published.IsZero() {
		record.Published = now
	}
	record.Updated = now
	return a.store.Update(*record)
}

func (a *API) refuse(w http.ResponseWriter, principal auth.Principal, target string, err error) {
	a.record(principal, "artifacts.write", target, audit.OutcomeRefused, err.Error())
	httpx.FailError(w, err)
}

func releaseError(err error) error {
	switch {
	case errors.Is(err, releases.ErrInvalid):
		return httpx.BadRequest(err.Error())
	case errors.Is(err, releases.ErrNotFound):
		return httpx.NotFoundError(err.Error())
	case errors.Is(err, releases.ErrConflict), errors.Is(err, releases.ErrNoPrevious):
		return httpx.Conflict(err.Error())
	default:
		return err
	}
}

func decodeOptionalJSON(r *http.Request, limit int64, target any) error {
	if r.Body == nil {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	if int64(len(body)) > limit {
		return httpx.ErrTooLarge
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return httpx.BadRequest(err.Error())
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return httpx.BadRequest("the body carries more than one object")
	}
	return nil
}
