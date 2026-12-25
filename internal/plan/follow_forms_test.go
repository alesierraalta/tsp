package plan

import (
	"strings"
	"testing"
)

const followHead = "## Findings\n\n| Id | Finding | Pinning test | Status |\n|---|---|---|---|\n"

func followOne(t *testing.T, pin, status string, proven ...Proven) (string, []Unfollowed) {
	t.Helper()
	p := write(t, t.TempDir(), "plan.md", followHead+"| F1 | a.go:3 | "+pin+" | "+status+" |\n")
	_, left := Follow(p, proven)
	cells := strings.Split(strings.TrimSpace(strings.TrimPrefix(readPlan(t, p), followHead)), "|")
	return strings.TrimSpace(cells[len(cells)-2]), left
}

func TestFollowMovesOnlyAWholeMachineStatus(t *testing.T) {
	test := Proven{File: "a_test.go", Test: "TestA", Status: "fixed"}
	for _, status := range []string{
		"open", "Open", "red", "confirmed", "Open (red)", "Open (RED)", "open (failing)", "Open (pinned, failing)",
		"Open (red on HEAD)", "open (red on current code)", "Red (open)", "Red (pinned)", "Red (fails on current code)",
		"Red (fails on today's code)", "Failing (RED)", "**Open**", "_open (red)_", "`Open`", "**Open** (red)",
	} {
		if got, _ := followOne(t, "a_test.go :: TestA", status, test); got != "fixed" {
			t.Errorf("%q stayed %q", status, got)
		}
	}
	for _, status := range []string{
		"Open (red; accepted by Ana, do not fix)", "Open (red, waiting for product)", "Red (failure output not in tail)",
		"open (fails only on Windows, keep)", "open - ask Ana", "**Open** (Ana owns it)",
	} {
		got, left := followOne(t, "a_test.go :: TestA", status, test)
		if got != status || len(left) != 1 || left[0].Status != "fixed" {
			t.Errorf("%q became %q, left %v", status, got, left)
		}
	}
}

func TestFollowReopensOnlyAWholeMachineStatus(t *testing.T) {
	test := Proven{File: "a_test.go", Test: "TestA", Status: "open"}
	for _, status := range []string{"fixed", "**Fixed**"} {
		if got, _ := followOne(t, "a_test.go :: TestA", status, test); got != "open" {
			t.Errorf("%q stayed %q", status, got)
		}
	}
	for _, status := range []string{"Fixed (commit 1ef4b6c)", "fixed, but watch it", "**fixed** by Ana"} {
		got, left := followOne(t, "a_test.go :: TestA", status, test)
		if got != status || len(left) != 1 || left[0].Status != "open" {
			t.Errorf("%q became %q, left %v", status, got, left)
		}
	}
}

func TestFollowComparesBackticksInsideANameExactly(t *testing.T) {
	quoted := Proven{File: "a.test.js", Test: "keeps `quote`", Status: "open"}
	bare := Proven{File: "a.test.js", Test: "keeps quote", Status: "fixed"}
	for pin, want := range map[string]string{
		"a.test.js :: keeps `quote`":   "open",
		"`a.test.js :: keeps `quote``": "open",
		"a.test.js :: `keeps `quote``": "open",
		"a.test.js :: keeps quote":     "fixed",
		"`a.test.js :: keeps quote`":   "fixed",
		"`a.test.js` :: `keeps quote`": "fixed",
	} {
		if got, _ := followOne(t, pin, "open", quoted, bare); got != want {
			t.Errorf("%s: %q, want %q", pin, got, want)
		}
	}
}

// A cell that reads two ways, each naming a different recorded test, moves nothing.
func TestFollowLeavesACellThatReadsTwoWays(t *testing.T) {
	for pin, names := range map[string][]string{
		"a.test.js :: `x`":                    {"`x`", "x"},
		"`a.test.js :: x`":                    {"x`", "x"},
		"a.test.js :: one; a.test.js :: two":  {"one", "two", "one; a.test.js :: two"},
		"a.test.js :: esc <br> a.test.js::up": {"esc", "up", "esc <br> a.test.js::up"},
	} {
		var proven []Proven
		for _, name := range names {
			proven = append(proven, Proven{File: "a.test.js", Test: name, Status: "fixed"})
		}
		if pin == "`a.test.js :: x`" {
			proven[0] = Proven{File: "`a.test.js", Test: "x`", Status: "fixed"}
		}
		if got, _ := followOne(t, pin, "open", proven...); got != "open" {
			t.Errorf("%s moved to %q", pin, got)
		}
	}
}

func TestSettleRefusalNamesOnlyWhatItsEditAdds(t *testing.T) {
	doc := "## Evidence ledger\n\n| id | Admit | Digest |\n|---|---|---|\n| E1 | - | - |\n\n## Findings\n\n| Id | Finding | Evidence id | Pinning test | Status |\n|---|---|---|---|---|\n" +
		"| F1 | no path | E7 | - | Red |\n| F9 | a.go:3 | E1 | a_test.go :: TestA | open |\n"
	_, err := Settle(write(t, t.TempDir(), "plan.md", doc), SettleEdit{ID: "F9", Status: "fixed"})
	if err == nil || !strings.Contains(err.Error(), "F9") || strings.Contains(err.Error(), "F1 ") {
		t.Fatalf("Settle = %v", err)
	}
}
