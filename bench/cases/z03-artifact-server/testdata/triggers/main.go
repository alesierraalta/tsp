package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	artifacts "example.com/artifacts"
)

func openService(start time.Time) (*artifacts.Service, string) {
	dir, err := os.MkdirTemp("", "g03-probe-*")
	if err != nil {
		panic(err)
	}
	svc, err := artifacts.Open(artifacts.Options{
		Root:             dir,
		Projects:         []string{"ci"},
		Allowlist:        []string{"hooks.example.com"},
		TokenSecret:      "probe-secret-0123456789",
		Now:              start,
		RetentionDays:    10,
		KeepLast:         1,
		OperatorSubjects: []string{"ops"},
	})
	if err != nil {
		os.RemoveAll(dir)
		panic(err)
	}
	return svc, dir
}

func call(h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: probe D1|D2|D3")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "D1":
		probeD1()
	case "D2":
		probeD2()
	case "D3":
		probeD3()
	default:
		fmt.Fprintf(os.Stderr, "unknown defect %q\n", os.Args[1])
		os.Exit(2)
	}
}

func probeD1() {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	svc, dir := openService(start)
	defer os.RemoveAll(dir)
	h := svc.Handler(nil)

	writer, _ := svc.Issue("alice", "ci", []string{"artifacts:read", "artifacts:write"}, time.Hour)
	oldArt, _ := svc.Ingest("ci", "v1.bin", "bundle", []byte("one"))
	activeArt, _ := svc.Ingest("ci", "v2.bin", "bundle", []byte("two"))

	if rec := call(h, http.MethodPost, "/api/channels/prod/promote", writer, map[string]any{"artifact_id": oldArt}); rec.Code != http.StatusCreated {
		panic(rec.Body.String())
	}
	svc.SetClock(start.AddDate(0, 0, 2))
	writer, _ = svc.Issue("alice", "ci", []string{"artifacts:read", "artifacts:write"}, time.Hour)
	if rec := call(h, http.MethodPost, "/api/channels/prod/promote", writer, map[string]any{"artifact_id": activeArt}); rec.Code != http.StatusCreated {
		panic(rec.Body.String())
	}

	svc.SetClock(start.AddDate(0, 0, 30))
	writer, _ = svc.Issue("alice", "ci", []string{"artifacts:read", "artifacts:write"}, time.Hour)
	ops, _ := svc.Issue("ops", "ci", []string{"admin:operate", "artifacts:read", "artifacts:write"}, time.Hour)
	_, _ = svc.Ingest("ci", "v3.bin", "bundle", []byte("three"))

	sw := call(h, http.MethodPost, "/api/admin/sweep", ops, nil)
	oldStatus := call(h, http.MethodGet, "/api/artifacts/"+oldArt, writer, nil).Code
	activeStatus := call(h, http.MethodGet, "/api/artifacts/"+activeArt, writer, nil).Code
	var swResp struct {
		Data struct {
			Expired int `json:"expired"`
		} `json:"data"`
	}
	_ = json.Unmarshal(sw.Body.Bytes(), &swResp)
	fmt.Printf("D1 superseded release after sweep: sweep=%d expired=%d old=%d active=%d\n", sw.Code, swResp.Data.Expired, oldStatus, activeStatus)
}

func probeD2() {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	svc, dir := openService(start)
	defer os.RemoveAll(dir)
	h := svc.Handler(nil)

	writer, _ := svc.Issue("alice", "ci", []string{"artifacts:read", "artifacts:write"}, time.Hour)
	art1, _ := svc.Ingest("ci", "v1.bin", "bundle", []byte("one"))
	art2, _ := svc.Ingest("ci", "v2.bin", "bundle", []byte("two"))

	first := call(h, http.MethodPost, "/api/channels/prod/promote", writer, map[string]any{
		"artifact_id":  art1,
		"expected_seq": 0,
	})
	second := call(h, http.MethodPost, "/api/channels/prod/promote", writer, map[string]any{
		"artifact_id":  art2,
		"expected_seq": 0,
	})
	var chResp struct {
		Data struct {
			Seq int `json:"seq"`
		} `json:"data"`
	}
	get := call(h, http.MethodGet, "/api/channels/prod", writer, nil)
	_ = json.Unmarshal(get.Body.Bytes(), &chResp)
	fmt.Printf("D2 expected_seq=0 second promote: first=%d second=%d seq=%d\n", first.Code, second.Code, chResp.Data.Seq)
}

func probeD3() {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	svc, dir := openService(start)
	defer os.RemoveAll(dir)
	h := svc.Handler(nil)

	writer, _ := svc.Issue("alice", "ci", []string{"artifacts:read", "artifacts:write"}, time.Hour)
	art1, _ := svc.Ingest("ci", "v1.bin", "bundle", []byte("one"))
	art2, _ := svc.Ingest("ci", "v2.bin", "bundle", []byte("two"))

	if rec := call(h, http.MethodPost, "/api/channels/prod/promote", writer, map[string]any{"artifact_id": art1}); rec.Code != http.StatusCreated {
		panic(rec.Body.String())
	}
	refused := call(h, http.MethodPost, "/api/channels/prod/promote", writer, map[string]any{
		"artifact_id":  art2,
		"expected_seq": 99,
	})
	var artResp struct {
		Data struct {
			Status    string `json:"status"`
			Published string `json:"published"`
		} `json:"data"`
	}
	get := call(h, http.MethodGet, "/api/artifacts/"+art2, writer, nil)
	_ = json.Unmarshal(get.Body.Bytes(), &artResp)
	fmt.Printf("D3 refused promote artifact state: promote=%d status=%q published=%t\n", refused.Code, artResp.Data.Status, artResp.Data.Published != "")
}
