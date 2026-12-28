package ci_test

import (
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/ci"
)

var day = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

// history builds one run per element; each names the seconds of its jobs, which start together.
func history(runs ...map[string]int) []ci.Run {
	var out []ci.Run
	for i, jobs := range runs {
		at := day.Add(time.Duration(i) * time.Hour)
		r := ci.Run{ID: int64(100 + i), Created: at, Event: "push", Branch: "main", SHA: strings.Repeat("a", 8) + string(rune('A'+i))}
		for name, seconds := range jobs {
			end := at.Add(time.Duration(seconds) * time.Second)
			r.Jobs = append(r.Jobs, ci.Job{Name: name, Started: at, Completed: end, Steps: []ci.Step{{Name: "run " + name, Started: at, Completed: end}}})
		}
		out = append(out, r)
	}
	return out
}

func repeat(n int, seconds func(i int) map[string]int) []map[string]int {
	var out []map[string]int
	for i := range n {
		out = append(out, seconds(i))
	}
	return out
}

// noisy is a CI whose machines differ by 15 s from run to run.
func noisy(base, i int) int { return base + []int{0, 9, 4, 15, 2, 11, 6, 13}[i%8] }

func TestAJumpNamesTheRunWhereItBeganAndTheJobBehindIt(t *testing.T) {
	r := ci.Read(history(repeat(30, func(i int) map[string]int {
		unit := 180
		if i >= 17 {
			unit = 320
		}
		return map[string]int{"unit": noisy(unit, i), "lint": noisy(60, i)}
	})...))
	if len(r.Jumps) != 1 {
		t.Fatalf("jumps: %+v", r.Jumps)
	}
	if j := r.Jumps[0]; j.Run != 117 || j.Job != "unit" || j.After-j.Before < 120 {
		t.Fatalf("jump: %+v", j)
	}
	if text := ci.Text(r); !strings.Contains(text, "became slower on 2026-01-02 02:00") || !strings.Contains(text, "run 117") {
		t.Fatalf("text: %s", text)
	}
}

func TestAChangeInsideTheNoiseIsNotAJump(t *testing.T) {
	r := ci.Read(history(repeat(40, func(i int) map[string]int {
		return map[string]int{"unit": noisy(180+i/20*8, i)}
	})...))
	if len(r.Jumps) != 0 || !r.NothingSeen || !strings.Contains(ci.Text(r), "no jump, stall or repeated commit") {
		t.Fatalf("report: %+v\n%s", r, ci.Text(r))
	}
}

func TestAJumpNoJobExplainsNamesNone(t *testing.T) {
	r := ci.Read(history(repeat(24, func(i int) map[string]int {
		if i < 12 {
			return map[string]int{"all tests": noisy(300, i), "lint": noisy(70, i)}
		}
		return map[string]int{"tests 0": noisy(150, i), "tests 1": noisy(150, i), "lint": noisy(60, i)}
	})...))
	if len(r.Jumps) != 1 || r.Jumps[0].Job != "" || !strings.Contains(ci.Text(r), "became faster") {
		t.Fatalf("report: %+v\n%s", r.Jumps, ci.Text(r))
	}
}

func TestAStepThatStallsAtTimesIsNamedWithItsWorstRun(t *testing.T) {
	r := ci.Read(history(repeat(30, func(i int) map[string]int {
		install := noisy(18, i)
		if i%9 == 4 {
			install = 200 + i
		}
		return map[string]int{"install": install, "unit": noisy(300, i)}
	})...))
	if len(r.Stalls) != 1 {
		t.Fatalf("stalls: %+v", r.Stalls)
	}
	if s := r.Stalls[0]; s.Step != "run install" || s.Slow != 3 || s.WorstRun != 122 || s.Worst != 222 || s.Gone {
		t.Fatalf("stall: %+v", s)
	}
}

func TestAStallOfAStepThatNoLongerExistsSaysSo(t *testing.T) {
	r := ci.Read(history(repeat(30, func(i int) map[string]int {
		jobs := map[string]int{"unit": noisy(300, i)}
		if i < 27 {
			jobs["install"] = noisy(18, i)
			if i%9 == 4 {
				jobs["install"] = 200
			}
		}
		return jobs
	})...))
	if len(r.Stalls) != 1 || !r.Stalls[0].Gone || !strings.Contains(ci.Text(r), "last slow on 2026-01-02; the latest run no longer has this step") {
		t.Fatalf("stalls: %+v\n%s", r.Stalls, ci.Text(r))
	}
}

func TestTheJobThatOnlyGathersResultsDoesNotDecideTheWait(t *testing.T) {
	runs := history(repeat(20, func(i int) map[string]int { return map[string]int{"unit": noisy(200, i), "lint": 40} })...)
	for i := range runs {
		end := runs[i].Created.Add(300 * time.Second)
		runs[i].Jobs = append(runs[i].Jobs, ci.Job{Name: "all green", Started: end.Add(-3 * time.Second), Completed: end})
	}
	if d := ci.Read(runs).Decides; d == nil || d.Job != "unit" || d.Runs != 20 || d.Step != "run unit" {
		t.Fatalf("decides: %+v", d)
	}
}

func TestTooFewRunsSayItCannotBeTold(t *testing.T) {
	r := ci.Read(history(repeat(ci.MinRuns-1, func(i int) map[string]int { return map[string]int{"unit": 100 + 300*(i/10)} })...))
	if r.Enough || r.NothingSeen || len(r.Jumps) != 0 || !strings.Contains(ci.Text(r), "cannot tell") {
		t.Fatalf("report: %+v\n%s", r, ci.Text(r))
	}
}

func TestACommitRunByPushAndPullRequestIsCounted(t *testing.T) {
	runs := history(repeat(4, func(int) map[string]int { return map[string]int{"unit": 60} })...)
	runs[1].SHA, runs[1].Event = runs[0].SHA, "pull_request"
	runs[3].SHA = runs[2].SHA // a second push of the same commit is another matter
	if r := ci.Read(runs); r.TwiceRun != 1 || r.Commits != 2 || !strings.Contains(ci.Text(r), "1 of 2 commits") {
		t.Fatalf("report: %+v\n%s", r, ci.Text(r))
	}
}
