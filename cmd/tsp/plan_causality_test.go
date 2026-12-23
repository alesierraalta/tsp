package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const causalityFindingHeader = "## Findings\n\n| Id | Finding | Severity | Data safe? | Evidence id | Pinning test | Status | Verdict by / date | Reason | Fingerprint | Causality |\n|---|---|---|---|---|---|---|---|---|---|---|\n"

const causalityLedger = "\n## Evidence ledger\n\n| Id | Claim | Executed | Inputs | Observed | Mutation | Reproduction | Label |\n|---|---|---|---|---|---|---|---|---|\n| E1 | c | cmd | i | o | m | r | observado |\n"

func causalityPlan(rows ...string) string {
	return causalityFindingHeader + strings.Join(rows, "") + causalityLedger
}

func causalityRow(id, location, causality string) string {
	return "| " + id + " | `" + location + "` | bug | yes | E1 |  | open | me / 2026-10-01 | r | - | " + causality + " |\n"
}

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)
	out, err := exec.Command("git", full...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeCausalityFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// causalityRepo creates a repository whose base commit carries basePlan at planRel and the given files,
// then checks out a change branch. The caller writes the current tree and commits it.
func causalityRepo(t *testing.T, planRel, basePlan string, files map[string]string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-q")
	for rel, body := range files {
		writeCausalityFile(t, dir, rel, body)
	}
	if basePlan != "" {
		writeCausalityFile(t, dir, planRel, basePlan)
	}
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-qm", "base")
	gitCmd(t, dir, "branch", "-M", "main")
	gitCmd(t, dir, "checkout", "-q", "-b", "change")
	return dir, filepath.Join(dir, filepath.FromSlash(planRel))
}

func commitCausalityChange(t *testing.T, dir string) {
	t.Helper()
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-qm", "change")
}

func TestCausalityBaseOnlyJudgesAddedOrEditedRows(t *testing.T) {
	planRel := "docs/testing/plan.md"
	t.Run("added introduced row on a touched file in a subdirectory plan passes", func(t *testing.T) {
		dir, plan := causalityRepo(t, planRel, causalityPlan(), map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		writeCausalityFile(t, dir, planRel, causalityPlan(causalityRow("F1", "calc/calc.go:3", "introduced")))
		commitCausalityChange(t, dir)
		if problems := causalityProblems(plan, "main"); len(problems) != 0 {
			t.Fatalf("introduced row on a touched file must pass with a subdirectory plan: %v", problems)
		}
	})

	t.Run("old merged introduced row passes", func(t *testing.T) {
		dir, plan := causalityRepo(t, planRel, causalityPlan(causalityRow("F1", "calc/other.go:3", "introduced")), map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		commitCausalityChange(t, dir)
		if problems := causalityProblems(plan, "main"); len(problems) != 0 {
			t.Fatalf("old merged row must not be judged: %v", problems)
		}
	})

	t.Run("status verdict test evidence changes alone pass", func(t *testing.T) {
		base := causalityPlan(causalityRow("F1", "calc/other.go:3", "introduced"))
		dir, plan := causalityRepo(t, planRel, base, map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		changed := "| F1 | `calc/other.go:3` | bug | yes | E1, E2 | x_test.go :: TestX | fixed | someone / 2026-10-02 | new reason | deadbee | introduced |\n"
		writeCausalityFile(t, dir, planRel, causalityPlan(changed))
		commitCausalityChange(t, dir)
		if problems := causalityProblems(plan, "main"); len(problems) != 0 {
			t.Fatalf("a row whose status, verdict, test or evidence changed alone must not be judged: %v", problems)
		}
	})

	t.Run("moved row passes", func(t *testing.T) {
		base := causalityPlan(
			causalityRow("F1", "calc/other.go:3", "introduced"),
			causalityRow("F2", "calc/calc.go:3", "pre-existing"),
		)
		dir, plan := causalityRepo(t, planRel, base, map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		writeCausalityFile(t, dir, planRel, causalityPlan(
			causalityRow("F2", "calc/calc.go:3", "pre-existing"),
			causalityRow("F1", "calc/other.go:3", "introduced"),
		))
		commitCausalityChange(t, dir)
		if problems := causalityProblems(plan, "main"); len(problems) != 0 {
			t.Fatalf("a moved row must not be judged: %v", problems)
		}
	})

	t.Run("added introduced row on untouched file fails", func(t *testing.T) {
		dir, plan := causalityRepo(t, planRel, causalityPlan(), map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		writeCausalityFile(t, dir, planRel, causalityPlan(causalityRow("F1", "calc/other.go:3", "introduced")))
		commitCausalityChange(t, dir)
		problems := causalityProblems(plan, "main")
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), "calc/other.go") {
			t.Fatalf("added introduced row on untouched file = %v, want a refusal naming calc/other.go", problems)
		}
	})

	t.Run("edited cited file fails", func(t *testing.T) {
		base := causalityPlan(causalityRow("F1", "calc/other.go:3", "introduced"))
		dir, plan := causalityRepo(t, planRel, base, map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
			"calc/third.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		writeCausalityFile(t, dir, planRel, causalityPlan(causalityRow("F1", "calc/third.go:3", "introduced")))
		commitCausalityChange(t, dir)
		problems := causalityProblems(plan, "main")
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), "calc/third.go") {
			t.Fatalf("edited cited file = %v, want a refusal naming calc/third.go", problems)
		}
	})

	t.Run("edited causality cell fails", func(t *testing.T) {
		base := causalityPlan(causalityRow("F1", "calc/other.go:3", "pre-existing"))
		dir, plan := causalityRepo(t, planRel, base, map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		writeCausalityFile(t, dir, planRel, causalityPlan(causalityRow("F1", "calc/other.go:3", "introduced")))
		commitCausalityChange(t, dir)
		problems := causalityProblems(plan, "main")
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), "calc/other.go") {
			t.Fatalf("edited causality cell = %v, want a refusal naming calc/other.go", problems)
		}
	})

	t.Run("plan absent at base counts every row as added", func(t *testing.T) {
		dir, plan := causalityRepo(t, planRel, "", map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		writeCausalityFile(t, dir, planRel, causalityPlan(causalityRow("F1", "calc/other.go:3", "introduced")))
		commitCausalityChange(t, dir)
		problems := causalityProblems(plan, "main")
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), "calc/other.go") {
			t.Fatalf("plan absent at base = %v, want added row refused", problems)
		}
	})

	t.Run("unreadable ref fails closed", func(t *testing.T) {
		dir, plan := causalityRepo(t, planRel, causalityPlan(causalityRow("F1", "calc/calc.go:3", "introduced")), map[string]string{
			"calc/calc.go": "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		commitCausalityChange(t, dir)
		problems := causalityProblems(plan, "no-such-ref")
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), "could not be read") {
			t.Fatalf("unreadable ref = %v, want fail-closed refusal", problems)
		}
	})

	t.Run("repeated ids in old plan fail closed", func(t *testing.T) {
		base := causalityPlan(
			causalityRow("F1", "calc/other.go:3", "introduced"),
			causalityRow("F1", "calc/other.go:5", "introduced"),
		)
		dir, plan := causalityRepo(t, planRel, base, map[string]string{
			"calc/calc.go":  "package calc\n\nfunc Add(a, b int) int { return a - b }\n",
			"calc/other.go": "package calc\n",
		})
		writeCausalityFile(t, dir, "calc/calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b }\n")
		writeCausalityFile(t, dir, planRel, causalityPlan(causalityRow("F1", "calc/calc.go:3", "introduced")))
		commitCausalityChange(t, dir)
		problems := causalityProblems(plan, "main")
		if len(problems) == 0 {
			t.Fatal("repeated old ids must fail closed, not silently pass")
		}
	})
}
