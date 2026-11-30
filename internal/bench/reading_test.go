package bench

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestPlanlessHistoryRendering(t *testing.T) {
	input := "| cases | found | recall | caught | no plan | failed | invalid |\n| 9 | 0 | 0.00 | 17 | 9 | 0 | 0 |\n"
	want := "| cases | found | recall | caught | no plan | failed | invalid |\n| 9 | - | - | 17 | - | 0 | 0 |\n" + planlessNote + "\n"
	if got := RenderHistory(input); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestPlanlessRepeatedHistoryRendering(t *testing.T) {
	input := "| cases | runs | reported | caught | no plan |\n| 3 | 3 | 0 | 17 | 9 |\n"
	want := "| cases | runs | reported | caught | no plan |\n| 3 | 3 | - | 17 | - |\n" + planlessNote + "\n"
	if got := RenderHistory(input); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

// caseAggregate builds the reading a comparison reads: one Result per case, totals summed the way
// a run sums them. Each entry is {caught, defects}.
func caseAggregate(t *testing.T, byCase map[string][2]int) Aggregate {
	t.Helper()
	names := make([]string, 0, len(byCase))
	for name := range byCase {
		names = append(names, name)
	}
	sort.Strings(names)
	var agg Aggregate
	for _, name := range names {
		caught, defects := byCase[name][0], byCase[name][1]
		agg.Cases = append(agg.Cases, Result{Case: name, Caught: caught, Total: defects})
		agg.Caught += caught
		agg.Defects += defects
	}
	return agg
}

// defectsOnePerCase names n single-defect cases and marks which of them each arm caught.
func defectsOnePerCase(t *testing.T, n int, caughtBefore, caughtAfter int) (Aggregate, Aggregate) {
	t.Helper()
	before, after := map[string][2]int{}, map[string][2]int{}
	for i := 0; i < n; i++ {
		name := "case-" + strings.Repeat("0", 2-len(string(rune('a'+i/26)))) + string(rune('a'+i%26))
		before[name] = [2]int{0, 1}
		after[name] = [2]int{0, 1}
		if i < caughtBefore {
			before[name] = [2]int{1, 1}
		}
		if i < caughtAfter {
			after[name] = [2]int{1, 1}
		}
	}
	return caseAggregate(t, before), caseAggregate(t, after)
}

func TestCaughtDifferenceWithinNoise(t *testing.T) {
	before, after := defectsOnePerCase(t, 18, 16, 15)
	got := Comparison{Before: before, After: after}.CaughtDifference()
	for _, want := range []string{
		"caught difference 16/18 vs 15/18 is within noise",
		"95% case-clustered bootstrap interval",
		"over 18 cases",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if !strings.Contains(Comparison{Before: before, After: after}.Markdown(), got) {
		t.Fatal("comparison missing verdict line in its markdown")
	}
}

func TestCaughtDifferenceOutsideNoise(t *testing.T) {
	before, after := defectsOnePerCase(t, 12, 0, 12)
	if got := (Comparison{Before: before, After: after}).CaughtDifference(); !strings.Contains(got, "is outside noise") {
		t.Fatalf("an arm that caught nothing against one that caught everything must be outside noise: %q", got)
	}
}

// TestCaughtDifferenceClustersByCase pins the defect this instrument existed with: repeated runs of
// one case are repetitions of the same ground, not new evidence. Doubling every case's runs (the
// shape a reading takes with --runs 2) must leave the bounds unchanged, while the defect-run
// interval the comparison used before narrowed and turned a repetition into significance.
func TestCaughtDifferenceClustersByCase(t *testing.T) {
	before := caseAggregate(t, map[string][2]int{
		"a": {2, 2}, "b": {1, 2}, "c": {0, 1}, "d": {2, 3}, "e": {1, 1}, "f": {0, 2}, "g": {3, 3},
	})
	after := caseAggregate(t, map[string][2]int{
		"a": {2, 2}, "b": {2, 2}, "c": {0, 1}, "d": {3, 3}, "e": {1, 1}, "f": {1, 2}, "g": {2, 3},
	})
	doubledBefore, doubledAfter := twiceTheRuns(before), twiceTheRuns(after)

	clusters := clusterCases(before, after)
	if len(clusters.cases) != 7 || clusters.excluded != 0 {
		t.Fatalf("cases=%d excluded=%d, want a reading over the 7 shared cases", len(clusters.cases), clusters.excluded)
	}
	low, high := clusters.bounds()
	doubled := clusterCases(doubledBefore, doubledAfter)
	if len(doubled.cases) != len(clusters.cases) || doubled.excluded != clusters.excluded {
		t.Fatalf("doubling the runs changed the cluster set: cases=%d excluded=%d", len(doubled.cases), doubled.excluded)
	}
	low2, high2 := doubled.bounds()
	if low != low2 || high != high2 {
		t.Fatalf("doubling the runs changed the interval: %.6f..%.6f vs %.6f..%.6f", low, high, low2, high2)
	}

	// The counterfactual this replaces: the same one-run and two-run readings under a bound computed
	// over defect-runs, which is what the comparison reported before the case became its unit.
	oneRun := defectRunWidth(before.Caught, before.Defects, after.Caught, after.Defects)
	twoRuns := defectRunWidth(doubledBefore.Caught, doubledBefore.Defects, doubledAfter.Caught, doubledAfter.Defects)
	if !(twoRuns < oneRun) {
		t.Fatalf("the defect-run instrument was supposed to narrow when the runs doubled: one run %.6f, two runs %.6f", oneRun, twoRuns)
	}
}

// twiceTheRuns is one reading's second repetition with the same per-case outcome: every case carries
// twice the defect-runs and twice the catches, and no new case appears.
func twiceTheRuns(agg Aggregate) Aggregate {
	agg.Cases = append([]Result(nil), agg.Cases...)
	for i := range agg.Cases {
		agg.Cases[i].Caught *= 2
		agg.Cases[i].Total *= 2
	}
	agg.Caught *= 2
	agg.Defects *= 2
	return agg
}

// defectRunWidth is the interval half-width the comparison used to report: Wilson bounds over
// defect-runs combined by Newcombe's unpaired method. It stays in the test as the counterfactual the
// clustered interval is measured against, never as production behaviour.
func defectRunWidth(caughtBefore, defectsBefore, caughtAfter, defectsAfter int) float64 {
	bl, bu := wilsonTest(caughtBefore, defectsBefore)
	al, au := wilsonTest(caughtAfter, defectsAfter)
	p, q := float64(caughtBefore)/float64(defectsBefore), float64(caughtAfter)/float64(defectsAfter)
	return math.Hypot(q-bl, au-p) + math.Hypot(bu-q, p-al)
}

func wilsonTest(k, n int) (float64, float64) {
	const z = 1.959963984540054
	p := float64(k) / float64(n)
	den := 1 + z*z/float64(n)
	center := (p + z*z/(2*float64(n))) / den
	half := z / den * math.Sqrt(p*(1-p)/float64(n)+z*z/(4*float64(n)*float64(n)))
	return math.Max(0, center-half), math.Min(1, center+half)
}

// TestCaughtDifferenceKeepsEveryRunOfACase pins the unit's second half: a reading with three runs
// stores three results for one case (run.go appends per run), and dropping all but the last would
// make the estimate depend on which run happened to be scored last.
func TestCaughtDifferenceKeepsEveryRunOfACase(t *testing.T) {
	before := Aggregate{Cases: []Result{
		{Case: "a", Caught: 2, Total: 2},
		{Case: "a", Caught: 0, Total: 2},
		{Case: "b", Caught: 1, Total: 1},
		{Case: "b", Caught: 1, Total: 1},
	}}
	after := Aggregate{Cases: []Result{
		{Case: "a", Caught: 2, Total: 2},
		{Case: "a", Caught: 2, Total: 2},
		{Case: "b", Caught: 1, Total: 1},
		{Case: "b", Caught: 1, Total: 1},
	}}
	got := Comparison{Before: before, After: after}.CaughtDifference()
	if !strings.Contains(got, "caught difference 4/6 vs 6/6") {
		t.Fatalf("both runs of the case must count: %q", got)
	}
}

// TestCaughtDifferenceNeedsTwoCases pins the boundary the instrument cannot answer: with one
// cluster every resample is that same case, the interval collapses onto the point estimate, and
// "outside noise" would be a claim the reading cannot support.
func TestCaughtDifferenceNeedsTwoCases(t *testing.T) {
	missed := Aggregate{Cases: []Result{{Case: "a", Caught: 0, Total: 2}}}
	caught := Aggregate{Cases: []Result{{Case: "a", Caught: 2, Total: 2}}}
	got := Comparison{Before: missed, After: caught}.CaughtDifference()
	if !strings.Contains(got, "unavailable") || !strings.Contains(got, "at least 2 cases") {
		t.Fatalf("one case cannot separate an arm difference from its own luck: %q", got)
	}
}

func TestCaughtDifferenceExcludesCasesOneReadingCouldNotScore(t *testing.T) {
	before := caseAggregate(t, map[string][2]int{"kept": {1, 1}, "kept2": {1, 1}, "lost": {1, 1}})
	after := caseAggregate(t, map[string][2]int{"kept": {0, 1}, "kept2": {0, 1}, "lost": {0, 1}})
	for i := range after.Cases {
		if after.Cases[i].Case == "lost" {
			after.Cases[i].Failed = true
		}
	}
	got := Comparison{Before: before, After: after}.CaughtDifference()
	if !strings.Contains(got, "over 2 cases") || !strings.Contains(got, "1 excluded") {
		t.Fatalf("a case one reading could not score must be excluded and counted: %q", got)
	}
	if !strings.Contains(got, "caught difference 2/2 vs 0/2") {
		t.Fatalf("the estimate must cover the shared valid cases only: %q", got)
	}
}

func TestCaughtDifferenceUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first Aggregate
		want  string
	}{
		{"no per-case observations", Aggregate{Caught: 16, Defects: 18}, "no per-case observations to cluster"},
		{"no defect-run denominator", caseAggregate(t, map[string][2]int{"empty": {0, 0}}), "no defect-run denominator"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Comparison{Before: tc.first, After: tc.first}.CaughtDifference()
			if !strings.Contains(got, "unavailable") || !strings.Contains(got, tc.want) {
				t.Fatalf("got %q, want unavailable and %q", got, tc.want)
			}
		})
	}
}

func TestPlanlessSummary(t *testing.T) {
	a := Aggregate{Cases: []Result{{Case: "x", Total: 2, Caught: 1}}, Defects: 2, Caught: 1}
	want := "| x | - | - | 1/2 | - | - | - | 0.000 | 0 | 0.0 | NO PLAN | - |"
	if !strings.Contains(Summary(a), want+"\n") {
		t.Fatalf("missing %q in %s", want, Summary(a))
	}
}

// history.md is one markdown table: a line that is not a row ends the table, and every row
// appended after it renders as loose text.
func TestPlanlessAppendKeepsHistoryOneTable(t *testing.T) {
	dir := t.TempDir()
	for _, e := range []HistoryEntry{
		{Out: "a", Cases: 2, Defects: 4, Caught: 3, NoPlan: 2, Runs: 1},
		{Out: "b", Cases: 2, Defects: 4, Caught: 3, NoPlan: 2, Runs: 1},
		{Out: "c", Cases: 2, Defects: 4, Caught: 3, Runs: 1},
	} {
		if err := AppendHistory(dir, e); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "history.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	table := body[strings.Index(body, "| ts |"):]
	for i, line := range strings.Split(strings.TrimRight(table, "\n"), "\n") {
		if !strings.HasPrefix(line, "|") {
			t.Fatalf("table line %d is not a row, so the rows after it fall out of the table: %q", i+1, line)
		}
	}
}
