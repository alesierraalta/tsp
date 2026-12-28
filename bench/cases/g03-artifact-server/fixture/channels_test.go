package artifacts_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	artifacts "example.com/artifacts"
)

func openTestService(t *testing.T, start time.Time, doer artifacts.Doer) *artifacts.Service {
	t.Helper()
	svc, err := artifacts.Open(artifacts.Options{
		Root:             t.TempDir(),
		Projects:         []string{"ci", "release"},
		Allowlist:        []string{"hooks.example.com"},
		TokenSecret:      "test-secret-0123456789",
		Now:              start,
		Doer:             doer,
		RetentionDays:    10,
		KeepLast:         1,
		OperatorSubjects: []string{"ops"},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return svc
}

func doJSON(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestChannelPromoteDownloadRollbackAndSweep(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	svc := openTestService(t, start, nil)
	h := svc.Handler(nil)

	writer, err := svc.Issue("alice", "ci", []string{"artifacts:read", "artifacts:write"}, time.Hour)
	if err != nil {
		t.Fatalf("issue writer: %v", err)
	}
	other, err := svc.Issue("bob", "release", []string{"artifacts:read", "artifacts:write"}, time.Hour)
	if err != nil {
		t.Fatalf("issue other: %v", err)
	}
	ops, err := svc.Issue("ops", "ci", []string{"admin:operate", "artifacts:read", "artifacts:write"}, time.Hour)
	if err != nil {
		t.Fatalf("issue ops: %v", err)
	}

	art1, err := svc.Ingest("ci", "report-v1.csv", "report", []byte("id,val\n1,a\n"))
	if err != nil {
		t.Fatalf("ingest art1: %v", err)
	}
	art2, err := svc.Ingest("ci", "report-v2.csv", "report", []byte("id,val\n2,b\n"))
	if err != nil {
		t.Fatalf("ingest art2: %v", err)
	}
	art3, err := svc.Ingest("ci", "candidate.txt", "bundle", []byte("candidate"))
	if err != nil {
		t.Fatalf("ingest art3: %v", err)
	}
	scratch, err := svc.Ingest("ci", "scratch.txt", "bundle", []byte("temp"))
	if err != nil {
		t.Fatalf("ingest scratch: %v", err)
	}

	// Promote art1 to prod.
	rec := doJSON(t, h, http.MethodPost, "/api/channels/Prod/promote", writer, map[string]any{
		"artifact_id": art1,
		"note":        "initial release",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("promote art1 status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Active artifact cannot be deleted.
	if del := doJSON(t, h, http.MethodDelete, "/api/artifacts/"+art1, writer, nil); del.Code != http.StatusConflict {
		t.Fatalf("delete active artifact status = %d, want 409", del.Code)
	}

	// Other project cannot read ci's channel.
	if get := doJSON(t, h, http.MethodGet, "/api/channels/prod", other, nil); get.Code != http.StatusNotFound {
		t.Fatalf("cross-project channel status = %d, want 404", get.Code)
	}

	// Download content from channel.
	dl := doJSON(t, h, http.MethodGet, "/api/channels/prod/content", writer, nil)
	if dl.Code != http.StatusOK || dl.Body.String() != "id,val\n1,a\n" {
		t.Fatalf("download status=%d body=%q", dl.Code, dl.Body.String())
	}
	if dl.Header().Get("X-Release-Seq") != "1" || dl.Header().Get("X-Artifact-ID") != art1 {
		t.Fatalf("unexpected headers: %v", dl.Header())
	}

	// Promote art2 with expected_seq=1, then stale expected_seq=1 is refused.
	if rec := doJSON(t, h, http.MethodPost, "/api/channels/prod/promote", writer, map[string]any{
		"artifact_id":  art2,
		"expected_seq": 1,
	}); rec.Code != http.StatusCreated {
		t.Fatalf("promote art2 status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/channels/prod/promote", writer, map[string]any{
		"artifact_id":  art3,
		"expected_seq": 1,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("stale promote status = %d, want 409", rec.Code)
	}

	// Channel still serves art2.
	var chResp struct {
		OK   bool `json:"ok"`
		Data struct {
			Seq        int    `json:"seq"`
			ArtifactID string `json:"artifact_id"`
		} `json:"data"`
	}
	get := doJSON(t, h, http.MethodGet, "/api/channels/prod", writer, nil)
	if err := json.Unmarshal(get.Body.Bytes(), &chResp); err != nil {
		t.Fatalf("decode channel: %v", err)
	}
	if chResp.Data.Seq != 2 || chResp.Data.ArtifactID != art2 {
		t.Fatalf("unexpected channel state: %+v", chResp.Data)
	}

	// Roll back to art1 with empty body.
	rb := doJSON(t, h, http.MethodPost, "/api/channels/prod/rollback", writer, nil)
	if rb.Code != http.StatusOK {
		t.Fatalf("rollback status = %d body=%s", rb.Code, rb.Body.String())
	}

	// Advance clock past retention window, re-issue tokens, add a newest artifact, and sweep.
	// Active channel artifact art1 must survive; expired unpromoted scratch artifact is swept.
	svc.SetClock(start.AddDate(0, 0, 30))
	writer, err = svc.Issue("alice", "ci", []string{"artifacts:read", "artifacts:write"}, time.Hour)
	if err != nil {
		t.Fatalf("reissue writer: %v", err)
	}
	ops, err = svc.Issue("ops", "ci", []string{"admin:operate", "artifacts:read", "artifacts:write"}, time.Hour)
	if err != nil {
		t.Fatalf("reissue ops: %v", err)
	}
	if _, err := svc.Ingest("ci", "latest.txt", "bundle", []byte("newest")); err != nil {
		t.Fatalf("ingest latest: %v", err)
	}
	sw := doJSON(t, h, http.MethodPost, "/api/admin/sweep", ops, nil)
	if sw.Code != http.StatusOK {
		t.Fatalf("sweep status = %d body=%s", sw.Code, sw.Body.String())
	}
	if get := doJSON(t, h, http.MethodGet, "/api/artifacts/"+art1, writer, nil); get.Code != http.StatusOK {
		t.Fatalf("active art1 was swept: status=%d", get.Code)
	}
	if get := doJSON(t, h, http.MethodGet, "/api/artifacts/"+scratch, writer, nil); get.Code != http.StatusNotFound {
		t.Fatalf("expired scratch artifact was not swept: status=%d", get.Code)
	}
}
