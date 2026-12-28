package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	docvault "example.com/docvault"
)

func openService() (*docvault.Service, string) {
	root, err := os.MkdirTemp("", "dvprobe-*")
	if err != nil {
		panic(err)
	}
	svc, err := docvault.Open(docvault.Options{
		Root:        root,
		Addr:        ":0",
		Tenants:     []string{"acme", "globex"},
		PageSize:    20,
		MaxUpload:   1 << 20,
		TokenSecret: "probe-test-secret-0123456789abcdef",
		SessionTTL:  time.Hour,
	})
	if err != nil {
		panic(err)
	}
	svc.SetClock(func() time.Time { return time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC) })
	return svc, root
}

func doJSON(svc *docvault.Service, token, method, path string, body any) *httptest.ResponseRecorder {
	var r *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		r = bytes.NewReader(raw)
	} else {
		r = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	svc.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func createDoc(svc *docvault.Service, tok, name, title, body string) string {
	rec := doJSON(svc, tok, http.MethodPost, "/api/documents", map[string]any{
		"name":  name,
		"title": title,
		"kind":  "article",
		"body":  body,
	})
	if rec.Code != http.StatusCreated {
		panic(fmt.Sprintf("create %s: %d %s", name, rec.Code, rec.Body.String()))
	}
	var doc struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		panic(err)
	}
	return doc.ID
}

func createShare(svc *docvault.Service, tok, docID string, opts map[string]any) string {
	rec := doJSON(svc, tok, http.MethodPost, "/api/documents/"+docID+"/shares", opts)
	if rec.Code != http.StatusCreated {
		panic(fmt.Sprintf("create share: %d %s", rec.Code, rec.Body.String()))
	}
	var resp struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		panic(err)
	}
	return resp.URL
}

func main() {
	svc, root := openService()
	defer os.RemoveAll(root)
	tok := svc.Issue("amara", "acme", []string{"documents:read", "documents:write", "documents:delete", "documents:share"}, time.Hour)

	switch os.Args[1] {
	case "D1":
		docID := createDoc(svc, tok, "documents/memo.txt", "Memo", "confidential")
		url := createShare(svc, tok, docID, map[string]any{"allow_download": false, "max_uses": 1})
		dl := doJSON(svc, "", http.MethodGet, url+"/download", nil)
		view := doJSON(svc, "", http.MethodGet, url, nil)
		fmt.Printf("D1 view-only max_uses=1: download=%d then view=%d\n", dl.Code, view.Code)
	case "D2":
		docID := createDoc(svc, tok, "documents/q1.txt", "Q1", "original draft")
		url := createShare(svc, tok, docID, map[string]any{"allow_download": true})
		del := doJSON(svc, tok, http.MethodDelete, "/api/documents/"+docID, nil)
		if del.Code != http.StatusNoContent {
			panic(fmt.Sprintf("delete: %d", del.Code))
		}
		createDoc(svc, tok, "documents/q1.txt", "Q1 v2", "new draft")
		dl := doJSON(svc, "", http.MethodGet, url+"/download", nil)
		body := ""
		if dl.Code == http.StatusOK {
			body = dl.Body.String()
		}
		fmt.Printf("D2 share after delete+recreate: status=%d body=%q\n", dl.Code, body)
	case "D3":
		docID := createDoc(svc, tok, "documents/page.html", "Page", "<!doctype html><script>alert(1)</script>")
		url := createShare(svc, tok, docID, map[string]any{"allow_download": true})
		dl := doJSON(svc, "", http.MethodGet, url+"/download", nil)
		fmt.Printf("D3 share download documents/page.html: status=%d content-type=%q\n", dl.Code, dl.Header().Get("Content-Type"))
	}
}
