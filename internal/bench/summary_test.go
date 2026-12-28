package bench

import (
	"strings"
	"testing"
)

func TestSummaryCaughtCellOfAControl(t *testing.T) {
	control := func(name string, catch CatchResult) Result {
		return Result{Case: name, Control: true, PlanFound: true, Catch: catch}
	}
	got := Summary(Aggregate{Cases: []Result{
		control("quiet", CatchResult{Checked: true}),
		control("noisy", CatchResult{Checked: true, BrokenTests: 2}),
		control("unrun", CatchResult{Notes: []string{"clean project: no runner"}}),
	}})
	for _, want := range []string{
		"| quiet | clean | clean | clean |",
		"| noisy | clean | clean | clean, 2 red tests |",
		"| unrun | clean | clean | not checked |",
		"clean project: no runner",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary = %s, want %q", got, want)
		}
	}
}

// A bare arm writes no plan, so its reading takes the other table: the count has to be there too.
func TestSummaryCaughtCellOfAControlWithoutPlans(t *testing.T) {
	got := Summary(Aggregate{Cases: []Result{
		{Case: "noisy", Control: true, Catch: CatchResult{Checked: true, BrokenTests: 2, Notes: []string{"2 test(s) red on the clean project"}}},
		{Case: "unrun", Control: true, Catch: CatchResult{Notes: []string{"clean project: no runner"}}},
	}})
	for _, want := range []string{
		"| noisy | no plan | no plan | clean, 2 red tests |",
		"2 test(s) red on the clean project",
		"| unrun | no plan | no plan | not checked |",
		"clean project: no runner",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary = %s, want %q", got, want)
		}
	}
}
