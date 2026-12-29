package ci_test

import (
	"math"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/ci"
)

func side(name string, seconds ...float64) ci.Side {
	s := ci.Side{Asked: name}
	for i, x := range seconds {
		s.Runs = append(s.Runs, ci.Timed{Run: int64(i + 1), Attempt: 1, Seconds: x})
	}
	return s
}

// The times are the readings of #930 and #921: what each change did to the wait is known.
func TestAComparisonAnswersWhatTheReadingsShowed(t *testing.T) {
	neither := side("neither", 337, 358, 360, 364, 372, 398)
	for _, c := range []struct {
		name          string
		before, after ci.Side
		want          ci.Verdict
		why           string
	}{
		{"both changes", neither, side("both", 163, 180, 181, 181, 198, 201), ci.Faster, "3 min 1 s shorter (50%)"},
		{"taking them away", side("both", 163, 180, 181, 181, 198, 201), neither, ci.Slower, "3 min 1 s longer (100%)"},
		{"a cache that changed nothing", side("without", 174, 200, 202, 189), side("with", 187, 182, 198, 195), ci.CannotTell, "inside what runs of the same CI differ by"},
		{"three against three, however far apart", side("before", 415, 352, 332), side("after", 174, 200, 202), ci.CannotTell, "too few runs: 3 before and 3 after"},
		{"surely different, by a second", side("before", 100, 100, 100, 100, 100), side("after", 99, 99, 99, 99, 99), ci.CannotTell, "too small to notice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := ci.Compare(c.before, c.after, nil)
			if got.Verdict != c.want || !strings.Contains(got.Why, c.why) {
				t.Fatalf("got %s: %s", got.Verdict, got.Why)
			}
			if tooFew := len(c.before.Runs) < ci.MinEach; (got.Chance == nil) != tooFew {
				t.Fatalf("chance: %v", got.Chance)
			}
		})
	}
}

// The values are those of the exact Wilcoxon rank-sum test, worked out by hand: 2 of the 70 deals of four and four
// separate them completely, and with one pair swapped 4 do.
func TestTheChanceIsExact(t *testing.T) {
	for _, c := range []struct {
		after []float64
		want  float64
	}{
		{[]float64{5, 6, 7, 8}, 2.0 / 70},
		{[]float64{3.5, 6, 7, 8}, 4.0 / 70},
		{[]float64{1, 2, 3, 4}, 1},
	} {
		got := ci.Compare(side("before", 1, 2, 3, 4), side("after", c.after...), nil)
		if got.Chance == nil || math.Abs(*got.Chance-c.want) > 1e-9 {
			t.Fatalf("after %v: chance %v, want %v", c.after, got.Chance, c.want)
		}
	}
}

func TestAGroupTakenFromTheSlowestDaysIsSaid(t *testing.T) {
	var history []float64
	for i := range 40 {
		history = append(history, float64(180+i))
	}
	after := side("after", 150, 151, 152, 153)
	slow := ci.Compare(side("before", 330, 340, 350, 360), after, history)
	if len(slow.Notes) != 1 || !strings.Contains(slow.Notes[0], "slower than three in four of the last 40") {
		t.Fatalf("notes: %q", slow.Notes)
	}
	if usual := ci.Compare(side("before", 190, 195, 200, 205), after, history); usual.Verdict != ci.Faster || len(usual.Notes) != 0 {
		t.Fatalf("a usual group: %s %q", usual.Verdict, usual.Notes)
	}
}

func TestABiasedBaselineWhereAfterMatchesHistoryCannotTell(t *testing.T) {
	history := []float64{178, 184, 191, 180, 188, 195, 176, 182, 189, 185, 192, 179, 186, 190, 183, 187, 194, 181, 185, 188}
	before := side("ci-old", 239, 242, 246, 248, 255)
	for _, c := range []struct {
		name  string
		after ci.Side
		want  ci.Verdict
		why   string
	}{
		{"after sits at normal history", side("ci-new", 186, 189, 190, 192, 194), ci.CannotTell, "do not beat normal history"},
		{"after barely below history median", side("ci-new", 181, 182, 183, 184, 185), ci.CannotTell, "do not beat normal history"},
		{"after genuinely beats normal history", side("ci-new", 156, 158, 160, 162, 164), ci.Faster, "shorter"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := ci.Compare(before, c.after, history)
			if got.Verdict != c.want || !strings.Contains(got.Why, c.why) {
				t.Fatalf("got %s: %s (notes: %q)", got.Verdict, got.Why, got.Notes)
			}
			if c.want == ci.Faster && len(got.Notes) == 0 {
				t.Fatalf("expected biased-baseline note when verdict stays faster")
			}
		})
	}
}

func TestTheTextShowsEveryTimeAndWhatWasLeftOut(t *testing.T) {
	before := side("main", 300, 280, 290, 310)
	before.LeftOut = []ci.Untimed{{Run: 9, Attempt: 2, Why: "ended in cancelled"}}
	text := ci.CompareText(ci.Compare(before, side("fix", 200, 190, 180, 210), nil))
	for _, want := range []string{
		"faster: the median wait is 1 min 40 s shorter",
		"before (main): median 4 min 55 s of 4 runs; seconds: 280, 290, 300, 310",
		"after (fix): median 3 min 15 s of 4 runs; seconds: 180, 190, 200, 210",
		"differ this much 2.9% of the time",
		"1 of the attempts before have no time: run 9 attempt 2 ended in cancelled",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if few := ci.CompareText(ci.Compare(side("a", 1), side("b", 2), nil)); !strings.HasPrefix(few, "cannot tell: ") {
		t.Fatalf("text: %s", few)
	}
}
