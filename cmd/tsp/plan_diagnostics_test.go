package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupChangeRepo(t *testing.T) (string, string) {
	t.Helper()
	bin := buildCLI(t)
	dir := pinRepo(t)
	if out, err := exec.Command("git", "-C", dir, "branch", "-m", "main").CombinedOutput(); err != nil {
		t.Fatalf("branch main: %v %s", err, out)
	}
	if out, err := exec.Command("git", "-C", dir, "checkout", "-q", "-b", "change").CombinedOutput(); err != nil {
		t.Fatalf("checkout change: %v %s", err, out)
	}
	return bin, dir
}

func TestPlanAddDiagnosticWorkflowAndBaseGate(t *testing.T) {
	bin, dir := setupChangeRepo(t)
	planPath := filepath.Join(dir, "plan.md")
	if out, code := runCLI(t, bin, "plan", "add-evidence", "--path", planPath,
		"--claim", "fails on base main", "--executed", "go test ./calc on main",
		"--admit", "go test ./calc", "--inputs", "main HEAD", "--observed", "TestAddFails fails", "--label", "observado"); code != 0 {
		t.Fatalf("add-evidence = %d %s", code, out)
	}
	if out, code := runCLI(t, bin, "plan", "add-finding", "--path", planPath,
		"--location", "calc/calc.go:3", "--severity", "silently wrong answer",
		"--data-safe", "yes", "--evidence", "E1", "--status", "open",
		"--verdict-by", "t / 2026-12-21", "--reason", "pre-existing defect on base",
		"--causality", "pre-existing"); code != 0 {
		t.Fatalf("add-finding pre-existing = %d %s", code, out)
	}

	// Without a diagnostic row, both `plan check --base` and `plan gaps` fail closed.
	out, code := runCLI(t, bin, "plan", "check", "--path", planPath, "--base", "main")
	if code != 1 || !strings.Contains(out, "Pre-existing diagnostics") {
		t.Fatalf("plan check --base without diagnostic = %d %s", code, out)
	}
	out, code = runCLI(t, bin, "plan", "gaps", "--path", planPath)
	if code != 1 || !strings.Contains(out, "pre-existing diagnostic owed") {
		t.Fatalf("plan gaps without diagnostic = %d %s", code, out)
	}

	// Recording the diagnostic clears both gates.
	out, code = runCLI(t, bin, "plan", "add-diagnostic", "--path", planPath,
		"--finding", "F1",
		"--root-cause", "Add subtracts instead of adding since initial commit",
		"--prior-tsp", "no-prior-run",
		"--prior-tsp-evidence", "no prior test-plan.md or ~/.config/tsp/reviews entry",
		"--issue-decision", "create-issue",
		"--issue-evidence", "gh issue list --state all --search Add returned 0 matches",
		"--evidence", "E1",
		"--backing", "git blame calc/calc.go:3 -> initial commit; fails on main")
	if code != 0 || !strings.Contains(out, "F1") {
		t.Fatalf("add-diagnostic = %d %s", code, out)
	}

	if out, code := runCLI(t, bin, "plan", "check", "--path", planPath, "--base", "main"); code != 0 || !strings.Contains(out, "well formed") {
		t.Fatalf("plan check --base after add-diagnostic = %d %s", code, out)
	}
	out, _ = runCLI(t, bin, "plan", "gaps", "--path", planPath)
	if strings.Contains(out, "pre-existing diagnostic owed") {
		t.Fatalf("plan gaps still reported pre-existing diagnostic owed:\n%s", out)
	}
}

func TestPlanAddDiagnosticRefusalsAndExitCodeSplit(t *testing.T) {
	bin := buildCLI(t)
	dir := pinRepo(t)
	planPath := filepath.Join(dir, "plan.md")
	if out, code := runCLI(t, bin, "plan", "add-evidence", "--path", planPath,
		"--claim", "fails on base", "--executed", "go test ./calc",
		"--admit", "go test ./calc", "--inputs", "main", "--observed", "fails", "--label", "observado"); code != 0 {
		t.Fatalf("add-evidence = %d %s", code, out)
	}
	if out, code := runCLI(t, bin, "plan", "add-finding", "--path", planPath,
		"--location", "calc/calc.go:3", "--severity", "visible error",
		"--data-safe", "yes", "--evidence", "E1", "--status", "open",
		"--verdict-by", "t / 2026-12-21", "--reason", "fails on base",
		"--causality", "pre-existing"); code != 0 {
		t.Fatalf("add-finding F1 = %d %s", code, out)
	}
	if out, code := runCLI(t, bin, "plan", "add-finding", "--path", planPath,
		"--location", "calc/calc.go:3", "--severity", "visible error",
		"--data-safe", "yes", "--evidence", "E1", "--status", "open",
		"--verdict-by", "t / 2026-12-21", "--reason", "introduced here",
		"--causality", "introduced"); code != 0 {
		t.Fatalf("add-finding F2 = %d %s", code, out)
	}

	before, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}

	baseArgs := func(overrides map[string]string) []string {
		vals := map[string]string{
			"--finding":            "F1",
			"--root-cause":         "Add subtracts instead of adding",
			"--prior-tsp":          "unseen-change",
			"--prior-tsp-evidence": "commit abc landed after last TSP run",
			"--issue-decision":     "already-tracked",
			"--issue-evidence":     "tracked in issue #42",
			"--evidence":           "E1",
			"--backing":            "git blame calc/calc.go:3",
		}
		for k, v := range overrides {
			if v == "<OMIT>" {
				delete(vals, k)
			} else {
				vals[k] = v
			}
		}
		args := []string{"plan", "add-diagnostic", "--path", planPath}
		for k, v := range vals {
			args = append(args, k, v)
		}
		return args
	}

	cases := []struct {
		name      string
		overrides map[string]string
		wantCode  int
		wantOut   string
	}{
		{"missing required flag", map[string]string{"--backing": "<OMIT>"}, 2, "--backing"},
		{"bare pre-existing root cause", map[string]string{"--root-cause": "pre-existing"}, 2, "pre-existing"},
		{"placeholder issue evidence", map[string]string{"--issue-evidence": "TBD"}, 2, "--issue-evidence"},
		{"invalid prior-tsp value", map[string]string{"--prior-tsp": "unknown"}, 2, "unseen-change"},
		{"invalid issue-decision value", map[string]string{"--issue-decision": "ignore"}, 2, "create-issue"},
		{"missing finding id", map[string]string{"--finding": "F9"}, 1, "F9"},
		{"non-pre-existing finding", map[string]string{"--finding": "F2"}, 1, "pre-existing"},
		{"unknown evidence id", map[string]string{"--evidence": "E9"}, 1, "E9"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runCLI(t, bin, baseArgs(tc.overrides)...)
			if code != tc.wantCode || !strings.Contains(out, tc.wantOut) {
				t.Fatalf("code = %d (want %d), want %q in:\n%s", code, tc.wantCode, tc.wantOut, out)
			}
			after, err := os.ReadFile(planPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatal("refused add-diagnostic changed the plan")
			}
		})
	}
}

func TestPlanAddDiagnosticCreatesSectionOnLegacyPlanAndRefusesDuplicate(t *testing.T) {
	bin := buildCLI(t)
	dir := pinRepo(t)
	if out, err := exec.Command("git", "-C", dir, "branch", "-m", "main").CombinedOutput(); err != nil {
		t.Fatalf("branch main: %v %s", err, out)
	}
	planPath := filepath.Join(dir, "legacy-plan.md")
	legacy := "# Test plan\n\n" +
		"## Findings\n\n" +
		"| Id | Finding (path:line, one line) | Severity (consequence class) | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status | Verdict by / date | Reason | Cited-files fingerprint at verdict | Causality (`introduced` / `pre-existing` / `unknown`) | Reproduction |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|\n" +
		"| F1 | `calc/calc.go:3` subtracts instead of adds | silently wrong answer | yes | E1 | - | open | t / 2026-12-21 | fails on main | - | pre-existing | go test ./calc |\n\n" +
		"## Evidence ledger\n\n" +
		"| Id | Claim | Executed | Admit | Inputs and parameters | Observed | Digest | Normalize | Mode | Mutate | Expect | Mutation or negative control → result | Reproduction | Label (`observado` / `razonado`, literal) |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n" +
		"| E1 | fails on base | go test ./calc | go test ./calc | main | TestAddFails fails | sha256:7eada7a897497315d39d2541f5058a9631e80828245781b3c9c96205d9d759ed | | host | | | base fails | go test ./calc | observado |\n\n" +
		"## Layer matrix\n\n" +
		"| Layer | Skill | Scope | Status | Run |\n" +
		"|---|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | calc | done |  |\n"
	if err := os.WriteFile(planPath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}

	args := []string{"plan", "add-diagnostic", "--path", planPath,
		"--finding", "F1",
		"--root-cause", "Add returns a-b instead of a+b | verified in calc.go:3",
		"--prior-tsp", "not-in-prior-run",
		"--prior-tsp-evidence", "prior test-plan.md covered pkg/io only",
		"--issue-decision", "wontfix",
		"--issue-evidence", "recorded rationale: legacy fixture kept intentionally failing",
		"--evidence", "E1",
		"--backing", "git blame calc/calc.go:3 -> initial commit"}
	if out, code := runCLI(t, bin, args...); code != 0 {
		t.Fatalf("add-diagnostic on legacy plan = %d %s", code, out)
	}
	afterFirst, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterFirst), "## Pre-existing diagnostics") {
		t.Fatalf("legacy plan missing auto-created section:\n%s", afterFirst)
	}
	if out, code := runCLI(t, bin, "plan", "check", "--path", planPath, "--base", "main"); code != 0 {
		t.Fatalf("plan check --base after legacy add-diagnostic = %d %s", code, out)
	}
	if out, code := runCLI(t, bin, "plan", "gaps", "--path", planPath); code != 0 {
		t.Fatalf("plan gaps after legacy add-diagnostic = %d %s", code, out)
	}

	// Duplicate diagnostic for the same finding must exit 1 and leave the file byte-identical.
	out, code := runCLI(t, bin, args...)
	if code != 1 || !strings.Contains(out, "already") {
		t.Fatalf("duplicate add-diagnostic = %d %s", code, out)
	}
	afterDup, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterDup) != string(afterFirst) {
		t.Fatal("duplicate add-diagnostic modified the plan")
	}
}

func TestPlanNonPreExistingWorkflowStaysCompatible(t *testing.T) {
	bin, dir := setupChangeRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "calc/calc.go"), []byte("package calc\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qam", "touch calc").CombinedOutput(); err != nil {
		t.Fatalf("commit: %v %s", err, out)
	}
	planPath := filepath.Join(dir, "non-preexisting.md")
	doc := "# Test plan\n\n" +
		"## Findings\n\n" +
		"| Id | Finding (path:line, one line) | Severity (consequence class) | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status | Verdict by / date | Reason | Cited-files fingerprint at verdict | Causality (`introduced` / `pre-existing` / `unknown`) | Reproduction |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|\n\n" +
		"## Evidence ledger\n\n" +
		"| Id | Claim | Executed | Admit | Inputs and parameters | Observed | Digest | Normalize | Mode | Mutate | Expect | Mutation or negative control → result | Reproduction | Label (`observado` / `razonado`, literal) |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n\n" +
		"## Layer matrix\n\n" +
		"| Layer | Skill | Scope | Status | Run |\n" +
		"|---|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | calc | done |  |\n"
	if err := os.WriteFile(planPath, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := runCLI(t, bin, "plan", "add-evidence", "--path", planPath,
		"--claim", "c", "--executed", "e", "--admit", "go test ./calc",
		"--inputs", "i", "--observed", "o", "--label", "observado"); code != 0 {
		t.Fatalf("add-evidence = %d %s", code, out)
	}
	if out, code := runCLI(t, bin, "plan", "add-finding", "--path", planPath,
		"--location", "calc/calc.go:3", "--severity", "visible error",
		"--data-safe", "yes", "--evidence", "E1", "--status", "open",
		"--verdict-by", "t / 2026-12-21", "--reason", "introduced in branch",
		"--causality", "introduced"); code != 0 {
		t.Fatalf("add-finding = %d %s", code, out)
	}
	if out, code := runCLI(t, bin, "plan", "check", "--path", planPath, "--base", "main"); code != 0 {
		t.Fatalf("plan check --base on non-pre-existing plan = %d %s", code, out)
	}
	if out, code := runCLI(t, bin, "plan", "gaps", "--path", planPath); code != 0 {
		t.Fatalf("plan gaps on non-pre-existing plan = %d %s", code, out)
	}
}

func TestUsageDocumentsPlanAddDiagnostic(t *testing.T) {
	if !strings.Contains(usage, "plan add-diagnostic") {
		t.Fatal("usage does not document plan add-diagnostic")
	}
}
