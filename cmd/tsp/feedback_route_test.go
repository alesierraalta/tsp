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

// The absolute-path guard is a privacy guard, not a route filter, and each case below states what the
// operator sees: a personal path with a second segment is recorded with the path replaced, a bare root is
// refused and writes nothing.
func TestFeedbackNeverLetsAPersonalPathReachTheLedger(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	configDir := t.TempDir()
	if out, code := runCLIWithHomeEnv(t, home, bin, "feature", "enable", "feedback"); code != 0 {
		t.Fatalf("enable feedback = %d\n%s", code, out)
	}

	report := filepath.Join(t.TempDir(), "report.md")
	cases := []struct {
		value    string
		recorded bool // a hierarchical path is generalized away instead of the report being refused
	}{
		{"/home/u/x", true}, {"/Users/u/x", true}, {"/etc/passwd", true}, {"/tmp/x", true}, {"/var/lib/x", true},
		{"/root", false}, {"/home", false}, {"/tmp", false}, {"~/x", false}, {`C:\Users\x`, false},
	}
	rows := 0
	for _, tc := range cases {
		body := feedbackReport(configDir, "opened "+tc.value+" and it failed")
		if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		out, code := runCLIWithHomeEnv(t, home, bin, "feedback", "--config-dir", configDir, "--file", report)
		reasons := feedbackLedger(t, configDir)

		if !tc.recorded {
			if code != 1 || !strings.Contains(out, "absolute path") {
				t.Fatalf("bare root %q = %d, want exit 1 with an absolute-path error\n%s", tc.value, code, out)
			}
			if len(reasons) != rows {
				t.Fatalf("a refusal for %q must write nothing, ledger went from %d to %d rows", tc.value, rows, len(reasons))
			}
			continue
		}

		if code != 0 {
			t.Fatalf("hierarchical path %q = %d, want the report recorded\n%s", tc.value, code, out)
		}
		rows++
		if len(reasons) != rows {
			t.Fatalf("ledger rows after %q = %d, want %d", tc.value, len(reasons), rows)
		}
		reason := reasons[len(reasons)-1]
		if !strings.Contains(reason, "a source file") || strings.Contains(reason, tc.value) {
			t.Fatalf("recorded reason for %q = %q, want the path generalized to a source file", tc.value, reason)
		}
	}
}
