package bench

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Phases add up to the total: whatever the total holds that no named phase covers is Other, so
// scaffold + agent + retry wait + catch check + scoring + other = total. Queue wait is before the
// unit started and is not part of the total.
func TestPhasesAddUpToTotal(t *testing.T) {
	var p Phases
	p.addQueueWait(2.0)
	p.addScaffold(5.0)
	p.addAgent(10.0)
	p.addRetryWait(3.0)
	p.addCatchCheck(1.0)
	p.addScoring(1.0)
	p.setTotal(22.0)
	// Named phases: 5 + 10 + 3 + 1 + 1 = 20; total 22; other = 2.
	if got := p.Other(); got != 2.0 {
		t.Fatalf("other = %v, want 2 (22 - 5 - 10 - 3 - 1 - 1)", got)
	}
	sum := 5.0 + 10.0 + 3.0 + 1.0 + 1.0 + p.Other()
	if sum != 22.0 {
		t.Fatalf("phases + other = %v, want total 22", sum)
	}
	// Rounds and sessions add into the same phases: a second agent pass adds to Agent.
	p.addAgent(4.0)
	p.setTotal(26.0)
	if *p.Agent != 14.0 {
		t.Fatalf("agent = %v, want 14 (10 + 4 from the second round)", *p.Agent)
	}
	if got := p.Other(); got != 2.0 {
		t.Fatalf("other = %v, want 2 (26 - 5 - 14 - 3 - 1 - 1)", got)
	}
}

// A zero Phases is not recorded; any recorded field makes it recorded.
func TestPhasesRecorded(t *testing.T) {
	var p Phases
	if p.Recorded() {
		t.Fatal("zero Phases must not be recorded")
	}
	p.addScaffold(0.0)
	if !p.Recorded() {
		t.Fatal("a recorded zero scaffold is still recorded")
	}
}

// Retry causes are classified from the agent result and error: timeout, error result, exit status,
// provider or connection error when the text says so, otherwise a bare error.
func TestClassifyRetryCause(t *testing.T) {
	// A real exit error for the exit-status case.
	exitErr := exec.Command("false").Run()
	if exitErr == nil {
		t.Fatal("expected an exit error from false")
	}
	cases := []struct {
		name string
		ar   AgentResult
		err  error
		want RetryCause
	}{
		{"timeout", AgentResult{TimedOut: true}, nil, RetryTimeout},
		{"error result", AgentResult{IsError: true}, nil, RetryErrorResult},
		{"exit status", AgentResult{}, exitErr, RetryExitStatus},
		{"connection refused", AgentResult{}, errText("dial tcp: connection refused"), RetryConnection},
		{"connection reset", AgentResult{}, errText("read: connection reset by peer"), RetryConnection},
		{"provider rate limit", AgentResult{}, errText("429 rate limit exceeded"), RetryProvider},
		{"provider overloaded", AgentResult{}, errText("529 overloaded"), RetryProvider},
		{"bare error", AgentResult{}, errText("something broke"), RetryError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyRetryCause(tc.ar, tc.err); got != tc.want {
				t.Fatalf("cause = %q, want %q", got, tc.want)
			}
		})
	}
}

// errText is an error with the given text.
type errText string

func (e errText) Error() string { return string(e) }

// Effective parallelism is the sum of unit totals (each excluding its queue wait) divided by the
// wall clock; p90 is the nearest rank. On fixed numbers the assertions are exact.
func TestTallyTimeEffectiveParallelismAndP90(t *testing.T) {
	cases := []Result{
		{Case: "a", Run: 1, Phases: Phases{QueueWait: sptr(1.0), Agent: sptr(10.0), Total: sptr(20.0)}},
		{Case: "a", Run: 2, Phases: Phases{QueueWait: sptr(2.0), Agent: sptr(30.0), Total: sptr(40.0)}},
		{Case: "b", Run: 1, Phases: Phases{QueueWait: sptr(0.5), Agent: sptr(5.0), Total: sptr(10.0)}},
		{Case: "c", Run: 1}, // no phases: not recorded
	}
	// Wall clock 35 s, concurrency 2. Sum of totals without queue wait: 20 + 40 + 10 = 70.
	// Effective parallelism: 70 / 35 = 2.
	got := tallyTime(cases, 35.0, 2)
	if got.WallClock == nil || *got.WallClock != 35.0 {
		t.Fatalf("wall clock = %v, want 35", got.WallClock)
	}
	if got.EffectiveParallel == nil || *got.EffectiveParallel != 2.0 {
		t.Fatalf("effective parallelism = %v, want 2 (70/35)", got.EffectiveParallel)
	}
	if got.Concurrency == nil || *got.Concurrency != 2 {
		t.Fatalf("concurrency = %v, want 2", got.Concurrency)
	}
	if got.Recorded != 3 || got.Total != 4 {
		t.Fatalf("recorded %d/%d, want 3/4", got.Recorded, got.Total)
	}
	// Unit totals: 10, 20, 40. Median 20, p90 (nearest rank: ceil(0.9*3)=3) = 40, max 40.
	if got.UnitTotalMedian == nil || *got.UnitTotalMedian != 20.0 {
		t.Fatalf("unit total median = %v, want 20", got.UnitTotalMedian)
	}
	if got.UnitTotalP90 == nil || *got.UnitTotalP90 != 40.0 {
		t.Fatalf("unit total p90 = %v, want 40 (nearest rank of 10,20,40)", got.UnitTotalP90)
	}
	if got.UnitTotalMax == nil || *got.UnitTotalMax != 40.0 {
		t.Fatalf("unit total max = %v, want 40", got.UnitTotalMax)
	}
	// Agent seconds: 5, 10, 30. Median 10, p90 = 30, max 30.
	if got.AgentMedian == nil || *got.AgentMedian != 10.0 {
		t.Fatalf("agent median = %v, want 10", got.AgentMedian)
	}
	if got.AgentP90 == nil || *got.AgentP90 != 30.0 {
		t.Fatalf("agent p90 = %v, want 30", got.AgentP90)
	}
	if got.AgentMax == nil || *got.AgentMax != 30.0 {
		t.Fatalf("agent max = %v, want 30", got.AgentMax)
	}
	// Seconds by phase: queue_wait 3.5, agent 45, total 70.
	if got.SecondsByPhase["queue_wait"] != 3.5 {
		t.Fatalf("queue_wait sum = %v, want 3.5", got.SecondsByPhase["queue_wait"])
	}
	if got.SecondsByPhase["agent"] != 45.0 {
		t.Fatalf("agent sum = %v, want 45", got.SecondsByPhase["agent"])
	}
	if got.SecondsByPhase["total"] != 70.0 {
		t.Fatalf("total sum = %v, want 70", got.SecondsByPhase["total"])
	}
}

// p90 on fixed numbers: nearest rank, not interpolation.
func TestP90NearestRank(t *testing.T) {
	// 10 values: p90 is the 9th (ceil(0.9*10) = 9).
	values := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if got := p90Of(values); got != 9.0 {
		t.Fatalf("p90 of 1..10 = %v, want 9 (nearest rank ceil(0.9*10)=9)", got)
	}
	// 5 values: p90 is the 5th (ceil(0.9*5) = ceil(4.5) = 5).
	values = []float64{10, 20, 30, 40, 50}
	if got := p90Of(values); got != 50.0 {
		t.Fatalf("p90 of 10..50 = %v, want 50 (nearest rank ceil(0.9*5)=5)", got)
	}
	// 2 values: p90 is the 2nd (ceil(0.9*2) = ceil(1.8) = 2).
	if got := p90Of([]float64{1, 100}); got != 100.0 {
		t.Fatalf("p90 of [1,100] = %v, want 100", got)
	}
}

// An old result without phases loads from JSON and the summary says not recorded, never zero.
func TestPhasesOldResultLoadsAndPrintsNotRecorded(t *testing.T) {
	old := `{"case":"c","run":1,"seconds":12.5,"total":1,"found":0}`
	var r Result
	if err := json.Unmarshal([]byte(old), &r); err != nil {
		t.Fatal(err)
	}
	if r.Phases.Recorded() {
		t.Fatalf("old result must have no phases recorded: %+v", r.Phases)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"phases"`) {
		t.Fatalf("a result without phases must omit the field: %s", data)
	}
	// The summary of an aggregate with no recorded phases says not recorded.
	agg := Aggregate{Cases: []Result{r}}
	finalizeAggregate(&agg)
	got := Summary(agg)
	i := strings.Index(got, "## Time")
	if i < 0 || !strings.Contains(got[i:], "not recorded") {
		t.Fatalf("summary must say Time not recorded:\n%s", got)
	}
}

// A failed scaffold still records the phases it reached: scaffold is recorded, the rest are not.
func TestPhasesFailedScaffoldRecordsReached(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-broken")
	// Break the fixture suite so the scaffold reports not green.
	fx := caseDir + "/fixture"
	if err := os.WriteFile(fx+"/tests/a.test.mjs", []byte("import { test } from 'node:test';\ntest('fails', () => { throw new Error('boom'); });\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		t.Fatal("the agent must not run when the scaffold fails")
		return AgentResult{}, nil
	}
	agg, code := Run(Options{
		CasesGlob: caseDir, Runs: 1, Timeout: time.Minute, SuiteTimeout: time.Minute,
		Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent,
	})
	if code == 0 {
		t.Fatal("a failed scaffold must produce a partial exit code")
	}
	if len(agg.Cases) != 1 {
		t.Fatalf("%d cases, want 1", len(agg.Cases))
	}
	p := agg.Cases[0].Phases
	if p.Scaffold == nil {
		t.Fatal("scaffold phase must be recorded even when the scaffold fails")
	}
	if p.Agent != nil || p.Scoring != nil || p.CatchCheck != nil {
		t.Fatalf("agent, scoring and catch check must not be recorded: %+v", p)
	}
	if p.Total == nil {
		t.Fatal("total must be recorded")
	}
}

// The Time section prints the reading's numbers and the five slowest case-runs.
func TestTimeSectionPrintsNumbersAndSlowest(t *testing.T) {
	agg := Aggregate{
		Cases: []Result{
			{Case: "slow", Run: 1, Total: 1, PlanFound: true, Phases: Phases{Agent: sptr(30.0), Total: sptr(40.0)}},
			{Case: "fast", Run: 1, Total: 1, PlanFound: true, Phases: Phases{Agent: sptr(5.0), Total: sptr(10.0)}},
			{Case: "mid", Run: 1, Total: 1, PlanFound: true, Phases: Phases{Agent: sptr(15.0), Total: sptr(20.0)}},
		},
		Time: TimeTotals{
			WallClock: sptr(35.0), EffectiveParallel: sptr(2.0), Concurrency: sptr(2), Recorded: 3, Total: 3,
			UnitTotalMedian: sptr(20.0), UnitTotalP90: sptr(40.0), UnitTotalMax: sptr(40.0),
			AgentMedian: sptr(15.0), AgentP90: sptr(30.0), AgentMax: sptr(30.0),
			SecondsByPhase: map[string]float64{"queue_wait": 1.5, "agent": 50.0, "total": 70.0},
		},
	}
	got := timeSection(agg)
	for _, want := range []string{
		"wall clock: 35.0 s",
		"concurrency: 2",
		"effective parallelism: 2",
		"phases recorded: 3/3 case-runs",
		"| agent | 50.0 s |",
		"| total | 70.0 s |",
		"unit total: median 20.0 s · p90 40.0 s · max 40.0 s",
		"agent seconds: median 15.0 s · p90 30.0 s · max 30.0 s",
		"five slowest case-runs:",
		"| slow | 1 | 40.0 s | 30.0 s |",
		"| mid | 1 | 20.0 s | 15.0 s |",
		"| fast | 1 | 10.0 s | 5.0 s |",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("Time section missing %q:\n%s", want, got)
		}
	}
}

// A reading no run recorded phases says so, in both the full and the planless summary path.
func TestTimeSectionNotRecorded(t *testing.T) {
	for _, agg := range []Aggregate{
		{Cases: []Result{{Case: "a", Run: 1, Total: 1, PlanFound: true}}},
		{Cases: []Result{{Case: "a", Run: 1, Total: 1}}},
	} {
		finalizeAggregate(&agg)
		got := Summary(agg)
		i := strings.Index(got, "## Time")
		if i < 0 || !strings.Contains(got[i:], "not recorded") {
			t.Fatalf("summary must say Time not recorded:\n%s", got)
		}
	}
}

// The result.json a run persists must carry the same phases as the aggregate's case: finish writes
// the file, so the unit's total and the scheduler's queue wait have to be known before the write. A
// file on disk without them loses both to every reader of result.json. The persisted result also
// keeps the invariant: queue wait is outside the total, the named phases plus other add up to the
// total, and other is never negative.
func TestRunPersistsPhasesInResultJSON(t *testing.T) {
	requireNodeAndGit(t)
	stored := func(t *testing.T, out, name string) Result {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(out, name, "1", "result.json"))
		if err != nil {
			t.Fatal(err)
		}
		var r Result
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	samePhases := func(t *testing.T, got, want Result) {
		t.Helper()
		if !reflect.DeepEqual(got.Phases, want.Phases) {
			t.Fatalf("result.json phases = %+v, aggregate case phases = %+v", got.Phases, want.Phases)
		}
		p := got.Phases
		if p.Total == nil || p.QueueWait == nil {
			t.Fatalf("the persisted result must record total and queue wait: %+v", p)
		}
		if other := p.Other(); other < 0 {
			t.Fatalf("other must never be negative: %v", other)
		}
		sum := p.Other()
		for _, v := range []*float64{p.Scaffold, p.Agent, p.RetryWait, p.CatchCheck, p.Scoring} {
			if v != nil {
				sum += *v
			}
		}
		if math.Abs(sum-*p.Total) > 1e-9 {
			t.Fatalf("named phases + other = %v, want the total %v", sum, *p.Total)
		}
	}
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "nothing found", Turns: 1}, nil
	}
	t.Run("normal run", func(t *testing.T) {
		caseDir := fakeCaseNamed(t, t.TempDir(), "case-persist")
		out := t.TempDir()
		agg, code := Run(Options{CasesGlob: caseDir, Runs: 1, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: out, BenchDir: t.TempDir(), Agent: agent})
		if code != 0 || len(agg.Cases) != 1 {
			t.Fatalf("code %d, cases %d", code, len(agg.Cases))
		}
		samePhases(t, stored(t, out, "case-persist"), agg.Cases[0])
	})
	t.Run("failed scaffold", func(t *testing.T) {
		caseDir := fakeCaseNamed(t, t.TempDir(), "case-broken")
		if err := os.WriteFile(filepath.Join(caseDir, FixtureDir, "tests", "a.test.mjs"), []byte("import { test } from 'node:test';\ntest('fails', () => { throw new Error('boom'); });\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out := t.TempDir()
		agg, code := Run(Options{CasesGlob: caseDir, Runs: 1, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: out, BenchDir: t.TempDir(), Agent: agent})
		if code == 0 || len(agg.Cases) != 1 {
			t.Fatalf("code %d, cases %d", code, len(agg.Cases))
		}
		samePhases(t, stored(t, out, "case-broken"), agg.Cases[0])
	})
	t.Run("sessions run", func(t *testing.T) {
		caseDir := fakeCaseNamed(t, t.TempDir(), "case-sessions")
		out := t.TempDir()
		agg, code := Run(Options{CasesGlob: caseDir, Sessions: 2, Runs: 1, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: out, BenchDir: t.TempDir(), Agent: agent})
		if code != 0 || len(agg.Cases) != 1 {
			t.Fatalf("code %d, cases %d", code, len(agg.Cases))
		}
		samePhases(t, stored(t, out, "case-sessions"), agg.Cases[0])
	})
}

// A rescore takes no wall clock and runs no worker pool (bench/README.md: "wall clock and
// effective parallelism are absent because re-scoring takes no wall clock"). The summary must not
// print "concurrency: 0" as if measured: the rescore did not measure a concurrency, and zero is
// never a valid worker count. The reading-level fields stay absent.
func TestRescoreTimeSectionDoesNotPrintZeroConcurrency(t *testing.T) {
	results := t.TempDir()
	original := Aggregate{
		TS: "t0", Model: "m",
		Cases: []Result{
			{Case: "c1", Run: 1, Invalid: true, Phases: Phases{Agent: sptr(10.0), Total: sptr(20.0)}},
		},
		Time: TimeTotals{
			WallClock: sptr(100.0), EffectiveParallel: sptr(0.2), Concurrency: sptr(4),
			Recorded: 1, Total: 1,
		},
	}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), original); err != nil {
		t.Fatal(err)
	}
	lookup := func(string) (string, error) {
		t.Fatal("an invalid case needs no case directory")
		return "", nil
	}
	got, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	summary := Summary(got)
	if strings.Contains(summary, "concurrency: 0") {
		t.Fatalf("summary must not print concurrency: 0 after a rescore:\n%s", summary)
	}
	if strings.Contains(summary, "wall clock:") {
		t.Fatalf("summary must not print wall clock after a rescore:\n%s", summary)
	}
	if strings.Contains(summary, "effective parallelism:") {
		t.Fatalf("summary must not print effective parallelism after a rescore:\n%s", summary)
	}
	// The case-level aggregates are still recomputed from the cases' phases.
	if got.Time.Recorded != 1 || got.Time.Total != 1 {
		t.Fatalf("rescore time recorded = %d/%d, want 1/1", got.Time.Recorded, got.Time.Total)
	}
	if got.Time.UnitTotalMedian == nil || *got.Time.UnitTotalMedian != 20.0 {
		t.Fatalf("rescore unit total median = %v, want 20 from the case phases", got.Time.UnitTotalMedian)
	}
}
