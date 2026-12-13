package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/sanitize"
)

// feedbackReport is the smallest report the --file path accepts, with the reason under test.
func feedbackReport(configDir, reason string) string {
	return "ts: 2026-09-10T12:00:00Z\n" +
		"repo: " + configDir + "\n" +
		"plan: docs/testing/test-plan.md\n" +
		"skill: tsp 1.0.1\n" +
		"build: test\n" +
		"paid: it found the defect\n" +
		"cost: one hour\n" +
		"reason: " + reason + "\n" +
		"verdict: paid\n"
}

func feedbackLedger(t *testing.T, configDir string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(sanitize.TelemetryDir(configDir), "run-feedback.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var reasons []string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row struct {
			Reason string `json:"reason"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("ledger row %q: %v", line, err)
		}
		reasons = append(reasons, row.Reason)
	}
	return reasons
}

// A real review names the route it is about ("the /logout route answered instead of refusing"). That is
// prose about a route, not a home directory, so the report must be recorded rather than refused.
func TestFeedbackRecordsAReportThatNamesARoute(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	configDir := t.TempDir()
	if out, code := runCLIWithHomeEnv(t, home, bin, "feature", "enable", "feedback"); code != 0 {
		t.Fatalf("enable feedback = %d\n%s", code, out)
	}

	report := filepath.Join(t.TempDir(), "report.md")
	reason := "the /logout route answered instead of refusing"
	if err := os.WriteFile(report, []byte(feedbackReport(configDir, reason)), 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := runCLIWithHomeEnv(t, home, bin, "feedback", "--config-dir", configDir, "--file", report)
	if code != 0 {
		t.Fatalf("a report naming a route = %d, want it recorded\n%s", code, out)
	}
	if ledger := feedbackLedger(t, configDir); len(ledger) != 1 || !strings.Contains(ledger[0], "/logout") {
		t.Fatalf("the route a report is about must reach the ledger, got %q", ledger)
	}
}

// The absolute-path guard is a privacy guard: a personal file path must never reach the ledger, whether
// the sanitizer refuses the report or replaces the path with a placeholder.
func TestFeedbackNeverLetsAPersonalPathReachTheLedger(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	configDir := t.TempDir()
	if out, code := runCLIWithHomeEnv(t, home, bin, "feature", "enable", "feedback"); code != 0 {
		t.Fatalf("enable feedback = %d\n%s", code, out)
	}

	report := filepath.Join(t.TempDir(), "report.md")
	for _, value := range []string{
		"/home/u/x", "/Users/u/x", "/etc/passwd", "/tmp/x", "/var/lib/x", "/root", "~/x", `C:\Users\x`,
	} {
		body := feedbackReport(configDir, "opened "+value+" and it failed")
		if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		out, _ := runCLIWithHomeEnv(t, home, bin, "feedback", "--config-dir", configDir, "--file", report)
		for _, reason := range feedbackLedger(t, configDir) {
			if strings.Contains(reason, value) {
				t.Fatalf("personal path %q reached the ledger in %q after %q", value, reason, out)
			}
		}
	}
}
