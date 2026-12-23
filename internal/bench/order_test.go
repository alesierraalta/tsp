package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// unitOrder starts the cases with no known duration first (they may be long), then the known
// durations longest first; ties keep the present order, and with no source the order is unchanged.
func TestUnitOrderByExpectedDuration(t *testing.T) {
	units := []unit{
		{caseDir: "/cases/a", run: 1},
		{caseDir: "/cases/a", run: 2},
		{caseDir: "/cases/b", run: 1},
		{caseDir: "/cases/c", run: 1},
	}
	durations := map[string]float64{"a": 10, "b": 30}
	order := unitOrder(units, durations)
	got := make([]string, len(order))
	for k, i := range order {
		got[k] = fmt.Sprintf("%s/%d", filepath.Base(units[i].caseDir), units[i].run)
	}
	want := []string{"c/1", "b/1", "a/1", "a/2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if order := unitOrder(units, nil); !reflect.DeepEqual(order, []int{0, 1, 2, 3}) {
		t.Fatalf("with no duration source the order must stay as today: %v", order)
	}
}

// durationsOf reads the per-case expected duration from an earlier reading's results: each case's
// duration is the largest per-run total it recorded, falling back to its seconds when no total was
// recorded.
func TestDurationsOfReadsPerRunTotals(t *testing.T) {
	dir := t.TempDir()
	writeResult := func(caseName string, run int, total, seconds float64) {
		t.Helper()
		p := filepath.Join(dir, caseName, fmt.Sprint(run), "result.json")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		res := Result{Case: caseName, Run: run, Seconds: seconds}
		if total > 0 {
			res.Phases.Total = &total
		}
		data, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeResult("slow", 1, 30, 5)
	writeResult("slow", 2, 20, 5)
	writeResult("fast", 1, 0, 5) // no total recorded: falls back to seconds
	durations, err := durationsOf(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"slow": 30, "fast": 5}
	if !reflect.DeepEqual(durations, want) {
		t.Fatalf("durations = %v, want %v", durations, want)
	}
}

// writeDurationsResult writes one run's result.json into an earlier reading's directory, the way a
// finished run leaves it.
func writeDurationsResult(t *testing.T, dir, caseName string, total float64) {
	t.Helper()
	p := filepath.Join(dir, caseName, "1", "result.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	res := Result{Case: caseName, Run: 1, Seconds: total, Phases: Phases{Total: &total}}
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Through Run with --durations: the units start longest first. With one worker the start order is
// exact; with three workers the first wave is the first three units in start order and each freed
// worker takes the next one in list order. The assertion is on the order the agents start in, never
// on timing.
func TestRunStartsLongestFirst(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	var globs []string
	for _, name := range []string{"case-slow", "case-mid", "case-fast", "case-unknown"} {
		globs = append(globs, fakeCaseNamed(t, root, name))
	}
	// An earlier reading's results give the expected durations; case-unknown has none and starts
	// first because it may be long.
	durDir := t.TempDir()
	writeDurationsResult(t, durDir, "case-slow", 30)
	writeDurationsResult(t, durDir, "case-mid", 20)
	writeDurationsResult(t, durDir, "case-fast", 5)
	wantOrder := []string{"case-unknown", "case-slow", "case-mid", "case-fast"}

	for _, workers := range []int{1, 3} {
		t.Run(fmt.Sprintf("workers=%d", workers), func(t *testing.T) {
			out, benchDir := t.TempDir(), t.TempDir()
			var mu sync.Mutex
			var started []string
			release := make(chan struct{})
			agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
				name := filepath.Base(filepath.Dir(filepath.Dir(ws)))
				mu.Lock()
				started = append(started, name)
				mu.Unlock()
				<-release
				writePlan(t, ws, plan("", ""))
				return AgentResult{Result: "nothing found", Turns: 1}, nil
			}
			opts := Options{
				CasesGlob: strings.Join(globs, ","), Runs: 1, Workers: workers,
				Out: out, BenchDir: benchDir, Agent: agent, Durations: durDir,
				Timeout: time.Minute, SuiteTimeout: time.Minute,
			}
			done := make(chan int)
			go func() {
				_, code := Run(opts)
				done <- code
			}()
			firstWave := min(workers, len(wantOrder))
			waitForStarted(t, &mu, &started, firstWave)
			mu.Lock()
			wave := append([]string(nil), started...)
			mu.Unlock()
			if !sameStringSet(wave, wantOrder[:firstWave]) {
				t.Fatalf("workers %d: first wave %v, want the first %d units %v", workers, wave, firstWave, wantOrder[:firstWave])
			}
			for k := firstWave; k < len(wantOrder); k++ {
				release <- struct{}{}
				waitForStarted(t, &mu, &started, k+1)
				mu.Lock()
				next := started[k]
				mu.Unlock()
				if next != wantOrder[k] {
					t.Fatalf("workers %d: start %d = %s, want %s (start order %v)", workers, k, next, wantOrder[k], wantOrder)
				}
			}
			for range firstWave {
				release <- struct{}{}
			}
			if code := <-done; code != 0 {
				t.Fatalf("run exit %d", code)
			}
		})
	}
}

// durationResult is one run's result as a stored reading records it: a per-run total when one was
// recorded, else its seconds.
func durationResult(caseName string, run int, total, seconds float64) Result {
	res := Result{Case: caseName, Run: run, Seconds: seconds}
	if total > 0 {
		res.Phases.Total = &total
	}
	return res
}

// writeDurationsAggregate writes an aggregate.json holding only the given case results, the way a
// stored reading that keeps no per-run result files (a baseline, for example) leaves it.
func writeDurationsAggregate(t *testing.T, dir string, cases ...Result) {
	t.Helper()
	data, err := json.Marshal(Aggregate{Cases: cases})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "aggregate.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// unitNames renders a unit order as case/run names for comparison.
func unitNames(units []unit, order []int) []string {
	got := make([]string, len(order))
	for k, i := range order {
		got[k] = fmt.Sprintf("%s/%d", filepath.Base(units[i].caseDir), units[i].run)
	}
	return got
}

// A stored reading that keeps only its aggregate.json still yields durations: the aggregate's own
// cases carry the same per-run totals (else seconds), highest per case. Through unitOrder the
// selected cases then start longest first.
func TestDurationsOfReadsAggregateWhenNoResultFiles(t *testing.T) {
	t.Run("aggregate only", func(t *testing.T) {
		dir := t.TempDir()
		writeDurationsAggregate(t, dir,
			durationResult("slow", 1, 30, 5),
			durationResult("slow", 2, 20, 5),
			durationResult("fast", 1, 0, 5),
		)
		durations, err := durationsOf(dir)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]float64{"slow": 30, "fast": 5}
		if !reflect.DeepEqual(durations, want) {
			t.Fatalf("durations = %v, want %v", durations, want)
		}
		units := []unit{
			{caseDir: "/cases/slow", run: 1},
			{caseDir: "/cases/fast", run: 1},
			{caseDir: "/cases/unknown", run: 1},
		}
		got := unitNames(units, unitOrder(units, durations))
		wantOrder := []string{"unknown/1", "slow/1", "fast/1"}
		if !reflect.DeepEqual(got, wantOrder) {
			t.Fatalf("order = %v, want %v", got, wantOrder)
		}
	})
	t.Run("result files win when both exist", func(t *testing.T) {
		dir := t.TempDir()
		writeDurationsResult(t, dir, "slow", 30)
		writeDurationsAggregate(t, dir, durationResult("slow", 1, 5, 5))
		durations, err := durationsOf(dir)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]float64{"slow": 30}
		if !reflect.DeepEqual(durations, want) {
			t.Fatalf("durations = %v, want %v (the per-run result files win over the aggregate)", durations, want)
		}
	})
}

// A case shipped by reference is rebuilt under a new content digest when its source or patch
// changes; the earlier reading recorded the old one. The duration must still order the case.
func TestUnitOrderMatchesACaseUnderAnOlderDigest(t *testing.T) {
	units := []unit{
		{caseDir: "/cases/h12-gomicro-plan-delegate-notify-recovery-ba0a6b8f862e", run: 1},
		{caseDir: "/cases/case-b", run: 1},
	}
	durations := map[string]float64{
		"h12-gomicro-plan-delegate-notify-recovery-16db4c762979": 5, // the earlier reading's digest
		"case-b": 30,
	}
	got := unitNames(units, unitOrder(units, durations))
	want := []string{"case-b/1", "h12-gomicro-plan-delegate-notify-recovery-ba0a6b8f862e/1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v (the case matches its earlier reading under the older digest)", got, want)
	}
}

// An exact recorded name wins over the older digest's duration for the same case.
func TestUnitOrderExactNameWinsOverAnOlderDigest(t *testing.T) {
	units := []unit{
		{caseDir: "/cases/h12-plan-ba0a6b8f862e", run: 1},
		{caseDir: "/cases/case-b", run: 1},
	}
	durations := map[string]float64{
		"h12-plan-16db4c762979": 30, // the older digest's duration
		"h12-plan-ba0a6b8f862e": 10, // the exact, current name
		"case-b":                20,
	}
	got := unitNames(units, unitOrder(units, durations))
	want := []string{"case-b/1", "h12-plan-ba0a6b8f862e/1"} // 20 > 10; the older digest's 30 must not win
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// An ordinary case name ending in hex-like text that is not the 12-char cache digest is not cut:
// it matches only its exact name.
func TestUnitOrderDoesNotCutAnOrdinaryName(t *testing.T) {
	if got := CaseID("case-abc123"); got != "case-abc123" {
		t.Fatalf("CaseID cut an ordinary name: %q", got)
	}
	units := []unit{
		{caseDir: "/cases/case-abc123", run: 1},
		{caseDir: "/cases/case-b", run: 1},
	}
	durations := map[string]float64{"case": 5, "case-b": 30}
	got := unitNames(units, unitOrder(units, durations))
	want := []string{"case-abc123/1", "case-b/1"} // case-abc123 has no duration of its own and starts first as unknown
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v (a loose suffix pattern would borrow case's duration and reorder)", got, want)
	}
}

// When --durations is given, the run says how many of the selected cases have a duration, and says
// so when none does: the order hint is never silent.
func TestDurationsForLogsCoverage(t *testing.T) {
	units := []unit{
		{caseDir: "/cases/case-a", run: 1},
		{caseDir: "/cases/case-b", run: 1},
		{caseDir: "/cases/case-c", run: 1},
	}
	t.Run("some", func(t *testing.T) {
		dir := t.TempDir()
		writeDurationsAggregate(t, dir, durationResult("case-a", 1, 30, 5), durationResult("case-b", 1, 0, 5))
		var buf bytes.Buffer
		durations := durationsFor(Options{Durations: dir, Log: &buf}, nil, units)
		if len(durations) != 2 {
			t.Fatalf("durations = %v, want 2 entries", durations)
		}
		want := "durations: 2 of 3 selected cases have a duration\n"
		if buf.String() != want {
			t.Fatalf("log = %q, want %q", buf.String(), want)
		}
	})
	t.Run("none", func(t *testing.T) {
		dir := t.TempDir()
		writeDurationsAggregate(t, dir, durationResult("other", 1, 30, 5))
		var buf bytes.Buffer
		durationsFor(Options{Durations: dir, Log: &buf}, nil, units)
		want := "durations: none of the 3 selected cases has a duration; the order stays as listed\n"
		if buf.String() != want {
			t.Fatalf("log = %q, want %q", buf.String(), want)
		}
	})
}
