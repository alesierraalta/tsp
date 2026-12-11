package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// planWithFindings is a plan that owes one layer sweep and holds one open finding beside a settled one: the
// rows `tsp check --json` names as `open_findings`, and the ones it leaves out.
const planWithFindings = "## Layer matrix\n\n| Layer | Skill | Scope | Status | Run |\n|---|---|---|---|---|\n" +
	"| Security | `appsec-adversarial-auditor` | input | pending | run-t1 |\n\n" +
	"## Ranked targets\n\n| Target | Verdict | Status | Run |\n|---|---|---|---|\n" +
	"| 1. auth | probe | pending | run-t1 |\n\n" +
	"## Findings\n\n" +
	"| Id | Finding | Severity | Data safe? | Evidence id | Pinning test | Status | Verdict by / date | Reason |\n" +
	"|---|---|---|---|---|---|---|---|---|\n" +
	"| F1 | `src/a.go:5` drops a quoted comma | data loss | yes | E1 | a_test.go :: keeps a comma | open | - | - |\n" +
	"| F2 | `src/a.go:9` rounds a negative | wrong value | yes | E1 | a_test.go :: keeps a sign | fixed | me / 2026-09-10 | - |\n"

// planRepo commits a repository whose plan holds plan, then leaves a production source change in the tree:
// the plan is consulted only when the change has something to answer for.
func planRepo(t *testing.T, plan string) string {
	t.Helper()
	dir := pathsRepo(t, "a.go")
	if err := os.MkdirAll(filepath.Join(dir, "docs", "testing"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, filepath.Join("docs", "testing", "test-plan.md"), plan)
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "plan")
	writeIn(t, dir, "a.go", "package sample\n\nfunc F() int { return 1 }\n")
	return dir
}

// openVerdict is the verdict object plus the one field the TSP summary reads: the plan's open findings, which the
// host shows instead of inventing them from the debt line.
type openVerdict struct {
	Decision     string   `json:"decision"`
	Debt         string   `json:"debt"`
	Reason       string   `json:"reason"`
	OpenFindings []string `json:"open_findings"`
	Exit         int      `json:"exit"`
}

func checkJSON(t *testing.T, out string) openVerdict {
	t.Helper()
	var v openVerdict
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &v); err != nil {
		t.Fatalf("the verdict must be one JSON object: %v in %q", err, out)
	}
	return v
}

// The host that hands the parent a summary reads the plan's open findings from the verdict, so the verdict
// carries them: only the rows still open, with the id that a reader can settle.
func TestCheckJSONNamesThePlansOpenFindings(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	dir := planRepo(t, planWithFindings)

	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--json")
	if code != 1 {
		t.Fatalf("a plan that owes a sweep is a debt: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	v := checkJSON(t, out)
	if v.Decision != "ask" || v.Exit != 1 {
		t.Fatalf("the debt stands and asks: %+v", v)
	}
	if len(v.OpenFindings) != 1 || v.OpenFindings[0] != "F1: `src/a.go:5` drops a quoted comma" {
		t.Fatalf("open_findings = %q, want exactly the open row F1", v.OpenFindings)
	}

	// The text the human reads is decided without the new field: it never names it.
	tcode, text, _ := runCheckCapturing(t, "--cwd", dir)
	if tcode != 1 || strings.Contains(text, "open_findings") {
		t.Fatalf("the text answer is unchanged by the JSON field: code=%d stdout=%q", tcode, text)
	}
}

// A plan whose Findings table settles every row names none, and a verdict with nothing to name carries no
// field at all: an empty list and an absent one would read differently to a caller that counts.
func TestCheckJSONOmitsOpenFindingsWhenThePlanHoldsNone(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	dir := planRepo(t, owedPlan)

	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--json")
	if code != 1 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if strings.Contains(out, "open_findings") {
		t.Fatalf("a plan with no open finding must not name the field: %q", out)
	}
	if v := checkJSON(t, out); len(v.OpenFindings) != 0 {
		t.Fatalf("open_findings = %q, want none", v.OpenFindings)
	}
}

// A settled Findings row is not owed: the summary shows what a human still has to answer for.
func TestCheckJSONLeavesSettledFindingsOut(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	settled := strings.Replace(planWithFindings, "| open |", "| fixed |", 1)
	dir := planRepo(t, settled)

	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--json")
	if code != 1 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if v := checkJSON(t, out); len(v.OpenFindings) != 0 {
		t.Fatalf("open_findings = %q, want none: every row is settled", v.OpenFindings)
	}
}
