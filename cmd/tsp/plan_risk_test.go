package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The mechanical half of the risk rule needs nothing in the plan: a change that reaches a path
// .tsp-contracts.json publishes owes the two sections whether or not the author wrote a `Risk:` line. An
// unreadable --base is named rather than skipped, because "no reviewed path" is what the rule would read next.
func TestPlanCheckRiskContractTriggerAndUnreadableBase(t *testing.T) {
	bin := buildCLI(t)
	dir := pinRepo(t)
	plan := filepath.Join(dir, "plan.md")
	addRow(t, bin, dir, "calc/red_test.go :: TestAddFails")

	// The plan cites calc/calc.go, so it reviews a path the declaration does not cover yet: unaffected.
	if out, code := runCLI(t, bin, "plan", "check", "--path", plan); code != 0 || !strings.Contains(out, "well formed") {
		t.Fatalf("a plan outside every declared contract must pass: %d %s", code, out)
	}
	declaration := filepath.Join(dir, ".tsp-contracts.json")
	if err := os.WriteFile(declaration, []byte(`{"contracts":[{"paths":["calc/"],"publishes":"the calc API"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runCLI(t, bin, "plan", "check", "--path", plan)
	if code != 1 || !strings.Contains(out, "Risk: contract: the plan owes a Revert section that says how this change is undone") {
		t.Fatalf("the mechanical contract trigger must fire without a Risk line: %d %s", code, out)
	}
	if !strings.Contains(out, "Risk: contract: the plan owes a Signal section") {
		t.Fatalf("the same plan owes both sections: %d %s", code, out)
	}

	// A base git cannot resolve names no reviewed path: the rule says so instead of reading it as none.
	out, code = runCLI(t, bin, "plan", "check", "--path", plan, "--base", "no-such-ref")
	if code != 1 || !strings.Contains(out, "--base no-such-ref: the change could not be read") || !strings.Contains(out, "held to a declared contract") {
		t.Fatalf("an unreadable base must be named: %d %s", code, out)
	}
}
