package plan

import (
	"strings"
	"testing"
)

const brokenElsewhere = "## Findings\r\n\r\n| Id | Finding | Pinning test | Status |\r\n| --- | --- | --- | --- |\r\n" +
	"| F1 | no path | - | Open (red) |\r\n| F9 | a.go:3 | a_test.go :: TestA | Open (red) |\r\n"

func TestSettleIgnoresBreachesTheEditDidNotAdd(t *testing.T) {
	p := write(t, t.TempDir(), "plan.md", brokenElsewhere)
	if _, err := Settle(p, SettleEdit{ID: "F9", Status: "fixed"}); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want := strings.Replace(brokenElsewhere, "TestA | Open (red) |", "TestA | fixed |", 1)
	if got := readPlan(t, p); got != want {
		t.Fatalf("plan: %q", got)
	}
}

func TestSettleStillRefusesWhatItWouldBreak(t *testing.T) {
	for name, doc := range map[string]string{
		"unadmitted evidence":         "## Evidence ledger\n\n| id | Admit | Digest |\n|---|---|---|\n| E1 | - | - |\n\n## Findings\n\n| Id | Evidence id | Pinning test | Status |\n|---|---|---|---|\n| F9 | E1 | a_test.go :: TestA | open |\n",
		"a row that does not line up": "## Findings\n\n| Id | Finding | Pinning test | Status |\n|---|---|---|---|\n| F9 | a.go:3 | a_test.go :: TestA | open | a hand note |\n",
	} {
		t.Run(name, func(t *testing.T) {
			p := write(t, t.TempDir(), "plan.md", doc)
			if _, err := Settle(p, SettleEdit{ID: "F9", Status: "fixed"}); err == nil {
				t.Fatal("settled")
			}
			if got := readPlan(t, p); got != doc {
				t.Fatalf("a refusal moved the plan: %q", got)
			}
		})
	}
}
