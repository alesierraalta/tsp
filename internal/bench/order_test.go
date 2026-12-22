package bench

import (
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
