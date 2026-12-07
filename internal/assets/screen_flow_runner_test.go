package assets

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func copyRunnerToTemp(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	src, err := fs.ReadFile(Skills(), "test-strategy/assets/screen-flow-run.mjs")
	if err != nil {
		t.Fatalf("read screen-flow-run.mjs: %v", err)
	}
	runnerPath := filepath.Join(dir, "screen-flow-run.mjs")
	if err := os.WriteFile(runnerPath, src, 0o644); err != nil {
		t.Fatal(err)
	}
	helperSrc, err := fs.ReadFile(Skills(), "test-strategy/assets/playwright-helper.mjs")
	if err != nil {
		t.Fatalf("read playwright-helper.mjs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "playwright-helper.mjs"), helperSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	return runnerPath
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// screenFlowBrowserUnavailableReason runs the runner once with a recipe that has
// no steps, so the fixtures below run only where the runner itself can resolve
// Playwright, and returns the runner's own unavailable text when it cannot.
func screenFlowBrowserUnavailableReason(t *testing.T, runner, targetPath string) string {
	t.Helper()
	dir := filepath.Dir(runner)
	probePath := filepath.Join(dir, "browser-probe.json")
	writeJSON(t, probePath, map[string]any{"id": "browser-probe", "steps": []any{}})

	cmd := exec.Command("node", runner, "--target", targetPath, "--recipe", probePath, "--out", filepath.Join(dir, "out-probe"))
	out, _ := cmd.CombinedOutput()
	text := string(out)
	if strings.Contains(strings.ToLower(text), "unavailable") {
		return strings.TrimSpace(text)
	}
	return ""
}

func TestScreenFlowRunner_MissingTargetRefused(t *testing.T) {
	runner := copyRunnerToTemp(t)
	dir := filepath.Dir(runner)
	recipePath := filepath.Join(dir, "recipe.json")
	outDir := filepath.Join(dir, "out")
	writeJSON(t, recipePath, map[string]any{"id": "r1", "steps": []any{}})

	cmd := exec.Command("node", runner, "--target", filepath.Join(dir, "missing-target.json"), "--recipe", recipePath, "--out", outDir)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit when target is missing, got 0\n%s", out)
	}
	text := string(out)
	if !strings.Contains(text, "screen-target.json") || !strings.Contains(text, "url") {
		t.Errorf("expected refusal naming screen-target.json and url field, got:\n%s", text)
	}
}

func TestScreenFlowRunner_SharedWritesWithoutAccountRefused(t *testing.T) {
	runner := copyRunnerToTemp(t)
	dir := filepath.Dir(runner)
	targetPath := filepath.Join(dir, "screen-target.json")
	recipePath := filepath.Join(dir, "recipe.json")
	outDir := filepath.Join(dir, "out")

	writeJSON(t, targetPath, map[string]any{
		"url":     "http://127.0.0.1:9999",
		"shared":  true,
		"account": nil,
	})
	writeJSON(t, recipePath, map[string]any{
		"id":     "write-test",
		"writes": []string{"test-user-profile"},
		"steps":  []any{},
	})

	cmd := exec.Command("node", runner, "--target", targetPath, "--recipe", recipePath, "--out", outDir)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit for shared target + writes + no account, got 0\n%s", out)
	}
	text := strings.ToLower(string(out))
	if !strings.Contains(text, "account") || !strings.Contains(text, "shared") {
		t.Errorf("expected refusal naming account and shared environment, got:\n%s", out)
	}
}

func TestScreenFlowRunner_PlaywrightUnavailable(t *testing.T) {
	runner := copyRunnerToTemp(t)
	dir := filepath.Dir(runner)
	targetPath := filepath.Join(dir, "screen-target.json")
	recipePath := filepath.Join(dir, "recipe.json")
	outDir := filepath.Join(dir, "out")

	writeJSON(t, targetPath, map[string]any{
		"url":    "http://127.0.0.1:9999",
		"shared": false,
	})
	writeJSON(t, recipePath, map[string]any{
		"id":    "pw-check",
		"steps": []any{},
	})

	cmd := exec.Command("node", runner, "--target", targetPath, "--recipe", recipePath, "--out", outDir)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "SCREEN_FLOW_PLAYWRIGHT_DIR="+filepath.Join(dir, "empty-node-modules"), "SCREEN_FLOW_NO_GLOBAL_PLAYWRIGHT=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit when playwright is unavailable, got 0\n%s", out)
	}
	text := strings.ToLower(string(out))
	if !strings.Contains(text, "unavailable") || !strings.Contains(text, "unmeasured") {
		t.Errorf("expected unavailable and unmeasured in output, got:\n%s", out)
	}
}

// screenFlowStep returns the status and actual text of the first assert step
// with the given check in a report.json.
func screenFlowStep(t *testing.T, reportPath, check string) (status, actual string) {
	t.Helper()
	raw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("read %s: %v", reportPath, err)
	}
	var report struct {
		Steps []struct {
			Check  string `json:"check"`
			Status string `json:"status"`
			Actual string `json:"actual"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("parse %s: %v", reportPath, err)
	}
	for _, s := range report.Steps {
		if s.Check == check {
			return s.Status, s.Actual
		}
	}
	t.Fatalf("%s has no %s step", reportPath, check)
	return "", ""
}

func TestScreenFlowRunner_GoodAndBadFixtures(t *testing.T) {
	runner := copyRunnerToTemp(t)
	dir := filepath.Dir(runner)

	goodHTML, err := os.ReadFile(filepath.Join("testdata", "screen-flow", "good.html"))
	if err != nil {
		t.Fatal(err)
	}
	badHTML, err := os.ReadFile(filepath.Join("testdata", "screen-flow", "bad.html"))
	if err != nil {
		t.Fatal(err)
	}

	var mode atomic.Value
	mode.Store("good")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/settings":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if mode.Load().(string) == "good" {
				_, _ = w.Write(goodHTML)
			} else {
				_, _ = w.Write(badHTML)
			}
		case "/api/save":
			time.Sleep(150 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	targetPath := filepath.Join(dir, "screen-target.json")
	writeJSON(t, targetPath, map[string]any{
		"url":    srv.URL,
		"shared": false,
	})

	// The runner reuses Playwright from the project or the machine and never
	// installs it, so a host without it makes this test meaningless: skip with
	// the runner's own reason instead of failing. A host with Playwright still
	// fails the test when the fixtures misbehave.
	if reason := screenFlowBrowserUnavailableReason(t, runner, targetPath); reason != "" {
		t.Skipf("the runner cannot drive a browser on this machine: %s", reason)
	}

	recipePath := filepath.Join(dir, "recipe.json")
	writeJSON(t, recipePath, map[string]any{
		"id": "save-rapid-clicks",
		"steps": []any{
			map[string]any{"type": "goto", "path": "/settings"},
			map[string]any{"type": "waitFor", "role": "button", "name": "Save", "exact": true, "timeout": 5000},
			// A normal save first, as assets/save-button.json does, so the rapid block after
			// it has a POST of its own to leave out of its count.
			map[string]any{"type": "fill", "role": "textbox", "name": "Display name", "value": "Ada Lovelace"},
			map[string]any{"type": "click", "role": "button", "name": "Save", "exact": true},
			map[string]any{"type": "waitFor", "text": "Saved", "exact": false, "timeout": 5000},
			map[string]any{"type": "assert", "check": "textVisible", "text": "Saved", "exact": false},
			map[string]any{"type": "screenshot", "name": "normal-after"},
			map[string]any{"type": "fill", "role": "textbox", "name": "Display name", "value": "Grace Hopper"},
			map[string]any{"type": "click", "role": "button", "name": "Save", "exact": true},
			map[string]any{"type": "click", "role": "button", "name": "Save", "exact": true},
			map[string]any{"type": "click", "role": "button", "name": "Save", "exact": true},
			map[string]any{"type": "waitFor", "text": "Saved", "exact": false, "timeout": 5000},
			map[string]any{"type": "wait", "ms": 400},
			map[string]any{"type": "assert", "check": "textVisible", "text": "Saved", "exact": false},
			map[string]any{"type": "assert", "check": "requestCount", "method": "POST", "path": "/api/save", "equals": 1, "since": "normal-after"},
			map[string]any{"type": "assert", "check": "disabledWhilePending", "since": "normal-after"},
		},
	})

	// 1. Good fixture: should pass
	goodOut := filepath.Join(dir, "out-good")
	cmdGood := exec.Command("node", runner, "--target", targetPath, "--recipe", recipePath, "--out", goodOut)
	outGood, errGood := cmdGood.CombinedOutput()
	if strings.Contains(strings.ToLower(string(outGood)), "executable doesn't exist") {
		t.Skipf("chromium is not installed: %s", outGood)
	}
	if errGood != nil {
		t.Fatalf("expected good fixture to pass, got %v\n%s", errGood, outGood)
	}

	reportBytes, err := os.ReadFile(filepath.Join(goodOut, "report.json"))
	if err != nil {
		t.Fatalf("read report.json: %v", err)
	}
	sum := sha256.Sum256(reportBytes)
	wantDigest := "sha256:" + hex.EncodeToString(sum[:])
	lines := strings.Split(strings.TrimSpace(string(outGood)), "\n")
	lastLine := lines[len(lines)-1]
	if lastLine != wantDigest {
		t.Errorf("last line digest = %q, want %q", lastLine, wantDigest)
	}

	// The good page saves once normally and swallows the rapid clicks: the rapid block
	// owns one POST, not the two the screen saw since it loaded.
	if status, actual := screenFlowStep(t, filepath.Join(goodOut, "report.json"), "requestCount"); status != "passed" || !strings.Contains(actual, "== 1") {
		t.Errorf("good fixture requestCount = %q (%s), want the rapid block's own 1 POST", actual, status)
	}
	if status, actual := screenFlowStep(t, filepath.Join(goodOut, "report.json"), "disabledWhilePending"); status != "passed" {
		t.Errorf("good fixture disabledWhilePending = %q (%s), want passed", actual, status)
	}

	// 2. Bad fixture: should fail naming requestCount and disabledWhilePending
	mode.Store("bad")
	badOut := filepath.Join(dir, "out-bad")
	cmdBad := exec.Command("node", runner, "--target", targetPath, "--recipe", recipePath, "--out", badOut)
	outBad, errBad := cmdBad.CombinedOutput()
	if errBad == nil {
		t.Fatalf("expected bad fixture to fail, got 0\n%s", outBad)
	}
	badText := string(outBad)
	if !strings.Contains(badText, "requestCount") || !strings.Contains(badText, "disabledWhilePending") {
		t.Errorf("expected bad report to name requestCount and disabledWhilePending, got:\n%s", badText)
	}
	// The bad page posts once per click: the rapid block's window holds its 3 clicks,
	// not the 3 plus the normal save.
	if status, actual := screenFlowStep(t, filepath.Join(badOut, "report.json"), "requestCount"); status != "failed" || !strings.Contains(actual, "== 3") {
		t.Errorf("bad fixture requestCount = %q (%s), want the rapid block's own 3 POSTs", actual, status)
	}
	if status, actual := screenFlowStep(t, filepath.Join(badOut, "report.json"), "disabledWhilePending"); status != "failed" {
		t.Errorf("bad fixture disabledWhilePending = %q (%s), want failed", actual, status)
	}
}
