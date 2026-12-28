package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/docvault/internal/share"
)

type createdShare struct {
	Share share.Share `json:"share"`
	URL   string      `json:"url"`
}

func (s *service) createShare(t *testing.T, tenant, docID string, body map[string]any) createdShare {
	t.Helper()
	rec := s.do(t, s.token(t, tenant, "documents:share"), http.MethodPost, "/api/documents/"+docID+"/shares", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create share: status %d body %s", rec.Code, rec.Body.String())
	}
	var out createdShare
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode share: %v", err)
	}
	return out
}

func TestShareCreateViewAndDownload(t *testing.T) {
	s := newService(t)
	doc := s.create(t, "acme", "documents/handbook.txt", "Handbook", "article", "welcome to acme")
	cs := s.createShare(t, "acme", doc.ID, map[string]any{
		"label":          "Onboarding",
		"ttl_seconds":    3600,
		"max_uses":       3,
		"allow_download": true,
	})
	if cs.Share.Token == "" || !strings.HasPrefix(cs.URL, "/s/") {
		t.Fatalf("unexpected create share response: %+v", cs)
	}

	view := s.do(t, "", http.MethodGet, cs.URL, nil)
	if view.Code != http.StatusOK {
		t.Fatalf("share view: status %d body %s", view.Code, view.Body.String())
	}
	if !strings.Contains(view.Body.String(), "welcome to acme") || !strings.Contains(view.Body.String(), "Onboarding") {
		t.Fatalf("share view missing content: %s", view.Body.String())
	}

	dl := s.do(t, "", http.MethodGet, cs.URL+"/download", nil)
	if dl.Code != http.StatusOK || dl.Body.String() != "welcome to acme" {
		t.Fatalf("share download: status %d body %q", dl.Code, dl.Body.String())
	}
	if ct := dl.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("share download content-type = %q", ct)
	}
}

func TestShareRequiresScopeAndTenantMatch(t *testing.T) {
	s := newService(t)
	doc := s.create(t, "acme", "documents/private.txt", "Private", "article", "secret")

	rec := s.do(t, s.token(t, "acme", "documents:read"), http.MethodPost, "/api/documents/"+doc.ID+"/shares", map[string]any{})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("share without documents:share: status %d body %s", rec.Code, rec.Body.String())
	}

	rec = s.do(t, s.token(t, "globex", "documents:share"), http.MethodPost, "/api/documents/"+doc.ID+"/shares", map[string]any{})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant share create: status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestShareViewOnlyAndRevoke(t *testing.T) {
	s := newService(t)
	doc := s.create(t, "acme", "documents/memo.txt", "Memo", "note", "internal memo")
	cs := s.createShare(t, "acme", doc.ID, map[string]any{
		"allow_download": false,
		"max_uses":       2,
	})

	dl := s.do(t, "", http.MethodGet, cs.URL+"/download", nil)
	if dl.Code != http.StatusForbidden {
		t.Fatalf("view-only download: status %d body %s", dl.Code, dl.Body.String())
	}

	fresh := s.createShare(t, "acme", doc.ID, map[string]any{"allow_download": false})
	view := s.do(t, "", http.MethodGet, fresh.URL, nil)
	if view.Code != http.StatusOK {
		t.Fatalf("view-only view: status %d body %s", view.Code, view.Body.String())
	}

	rev := s.do(t, s.token(t, "acme", "documents:share"), http.MethodPost, "/api/shares/"+fresh.Share.ID+"/revoke", nil)
	if rev.Code != http.StatusOK {
		t.Fatalf("revoke: status %d body %s", rev.Code, rev.Body.String())
	}
	after := s.do(t, "", http.MethodGet, fresh.URL, nil)
	if after.Code != http.StatusGone {
		t.Fatalf("redeem revoked share: status %d body %s", after.Code, after.Body.String())
	}
}

func TestShareListOmitsTokensAndExportsCSV(t *testing.T) {
	s := newService(t)
	doc := s.create(t, "acme", "documents/notes.txt", "Notes", "note", "hello")
	cs := s.createShare(t, "acme", doc.ID, map[string]any{"label": "Team"})

	list := s.do(t, s.token(t, "acme", "documents:read"), http.MethodGet, "/api/documents/"+doc.ID+"/shares", nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list shares: status %d body %s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), cs.Share.Token) {
		t.Fatalf("share list exposed raw token: %s", list.Body.String())
	}

	exp := s.do(t, s.token(t, "acme", "documents:export", "documents:read"), http.MethodGet, "/api/shares.csv", nil)
	if exp.Code != http.StatusOK {
		t.Fatalf("export shares csv: status %d body %s", exp.Code, exp.Body.String())
	}
	if !strings.Contains(exp.Body.String(), "Team") {
		t.Fatalf("shares csv missing label: %s", exp.Body.String())
	}
}

func TestShareRejectsBadRangeAndDeleteRemovesDoc(t *testing.T) {
	s := newService(t)
	doc := s.create(t, "acme", "documents/range.txt", "Range", "article", "0123456789")
	cs := s.createShare(t, "acme", doc.ID, map[string]any{"allow_download": true, "max_uses": 1})

	req := httptest.NewRequest(http.MethodGet, cs.URL+"/download", nil)
	req.Header.Set("Range", "50-60")
	rec := httptest.NewRecorder()
	s.api.Handler(nil).ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("bad range: status %d body %s", rec.Code, rec.Body.String())
	}

	del := s.do(t, s.token(t, "acme", "documents:delete"), http.MethodDelete, "/api/documents/"+doc.ID, nil)
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete doc: status %d body %s", del.Code, del.Body.String())
	}
	get := s.do(t, s.token(t, "acme", "documents:read"), http.MethodGet, "/api/documents/"+doc.ID, nil)
	if get.Code != http.StatusNotFound {
		t.Fatalf("get deleted doc: status %d body %s", get.Code, get.Body.String())
	}
}
