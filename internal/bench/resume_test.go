package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// countingAgent is a fake agent that counts its calls and charges a fixed cost per call, so a test can
// tell which case-runs actually ran and what they cost.
type countingAgent struct {
	mu    sync.Mutex
	calls int
	cost  float64
}

func (a *countingAgent) Agent(t *testing.T) Agent {
	t.Helper()
	return func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		a.mu.Lock()
		a.calls++
		a.mu.Unlock()
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "nothing found", CostUSD: a.cost, Turns: 1}, nil
	}
}

func (a *countingAgent) Calls() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

// benchRunOpts is the Options a resume test runs with, minus the fields the test varies.
func benchRunOpts(caseGlob, out, benchDir string, runs int, agent Agent) Options {
	return Options{
		CasesGlob: caseGlob, Runs: runs, Out: out, BenchDir: benchDir, Agent: agent,
		Timeout: time.Minute, SuiteTimeout: time.Minute,
	}
}

func readRunResult(t *testing.T, out, caseName string, run int) Result {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(out, caseName, fmt.Sprint(run), "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var res Result
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// TestResumeRerunsIntoCleanLeftoverWorkspace verifies that a unit whose earlier attempt was
// interrupted before the agent wrote anything leaves a clean workspace behind (a failed run keeps
// its workspace), and that the re-run scaffolds from an empty workspace instead of tripping over
// the leftover's "git commit: nothing to commit" and marking the case invalid.
func TestResumeRerunsIntoCleanLeftoverWorkspace(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out, benchDir := t.TempDir(), t.TempDir()

	// The first session is interrupted inside the only agent call, before it writes anything: the
	// run fails, keeps its clean workspace, and never scores.
	ctx, cancel := context.WithCancel(context.Background())
	interruptAgent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		cancel()
		return AgentResult{}, fmt.Errorf("interrupted before writing anything")
	}
	opts := benchRunOpts(caseDir, out, benchDir, 1, interruptAgent)
	opts.Context = ctx
	_, code := Run(opts)
	if code != ExitPartial {
		t.Fatalf("interrupted run exit %d, want %d", code, ExitPartial)
	}
	first := readRunResult(t, out, "case-a", 1)
	if !first.Failed {
		t.Fatalf("first run failed = false, want the interrupted run recorded as failed")
	}

	// The resume re-runs the failed unit. The leftover workspace is clean (the fixture commit is
	// the only commit and nothing is uncommitted), so a scaffold that reuses it fails at
	// "git commit: nothing to commit" and marks the case invalid instead of re-running it.
	resumed := &countingAgent{cost: 0.1}
	opts2 := benchRunOpts(caseDir, out, benchDir, 1, resumed.Agent(t))
	opts2.Resume = out
	agg, code2 := Run(opts2)
	if code2 != 0 {
		t.Fatalf("resume exit %d, want 0", code2)
	}
	if agg.Invalid != 0 || agg.Failed != 0 {
		t.Fatalf("resume left %d failed and %d invalid cases, want a clean re-run: the leftover workspace must not break the scaffold", agg.Failed, agg.Invalid)
	}
	if resumed.Calls() != 1 {
		t.Fatalf("resume agent calls = %d, want 1 (the failed unit runs again)", resumed.Calls())
	}
	second := readRunResult(t, out, "case-a", 1)
	if second.Invalid || second.Failed {
		t.Fatalf("re-run result invalid=%v failed=%v (%s), want a valid re-run", second.Invalid, second.Failed, second.InvalidReason)
	}
}

// An interrupted reading resumes in its own directory: the run that finished valid is kept, the
// failed and the missing one run again, and the aggregate covers every run exactly like an
// uninterrupted reading of the same corpus.
func TestResumeRunsOnlyWhatIsMissing(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out, benchDir := t.TempDir(), t.TempDir()

	// The first session runs three runs of the case and is interrupted inside the second agent
	// call: run 1 finished valid, run 2 is recorded failed ("run canceled"), run 3 never started.
	ctx, cancel := context.WithCancel(context.Background())
	interrupted := &countingAgent{cost: 0.1}
	interruptAgent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		interrupted.mu.Lock()
		interrupted.calls++
		n := interrupted.calls
		interrupted.mu.Unlock()
		if n == 2 {
			cancel()
		}
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "nothing found", CostUSD: 0.1, Turns: 1}, nil
	}
	opts := benchRunOpts(caseDir, out, benchDir, 3, interruptAgent)
	opts.Context = ctx
	_, code := Run(opts)
	if code != ExitPartial {
		t.Fatalf("interrupted run exit %d, want %d", code, ExitPartial)
	}
	if interrupted.Calls() != 2 {
		t.Fatalf("interrupted run made %d agent calls, want 2", interrupted.Calls())
	}
	if r := readRunResult(t, out, "case-a", 1); r.Failed || r.Invalid {
		t.Fatalf("run 1 must have finished valid: %+v", r)
	}
	if r := readRunResult(t, out, "case-a", 2); !r.Failed {
		t.Fatalf("run 2 must be recorded failed: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(out, "case-a", "3", "result.json")); !os.IsNotExist(err) {
		t.Fatal("run 3 must not have run")
	}
	if _, err := os.Stat(filepath.Join(out, manifestName)); err != nil {
		t.Fatal("the reading must record its manifest at start:", err)
	}

	resumed := &countingAgent{cost: 0.1}
	opts2 := benchRunOpts(caseDir, out, benchDir, 3, resumed.Agent(t))
	opts2.Resume = out
	agg2, code2 := Run(opts2)
	if code2 != 0 {
		t.Fatalf("resume exit %d", code2)
	}
	if resumed.Calls() != 2 {
		t.Fatalf("resume ran %d agents, want 2 (the failed and the missing run)", resumed.Calls())
	}
	if agg2.KeptRuns != 1 || agg2.NewRuns != 2 || len(agg2.Cases) != 3 {
		t.Fatalf("resumed aggregate: kept %d, ran %d, cases %d; want kept 1, ran 2, cases 3",
			agg2.KeptRuns, agg2.NewRuns, len(agg2.Cases))
	}

	// The same aggregate an uninterrupted reading of the same corpus gives.
	full := &countingAgent{cost: 0.1}
	out2, benchDir2 := t.TempDir(), t.TempDir()
	agg3, code3 := Run(benchRunOpts(caseDir, out2, benchDir2, 3, full.Agent(t)))
	if code3 != 0 {
		t.Fatalf("uninterrupted run exit %d", code3)
	}
	if agg2.Defects != agg3.Defects || agg2.Found != agg3.Found || agg2.Caught != agg3.Caught ||
		agg2.Invalid != agg3.Invalid || agg2.Failed != agg3.Failed || agg2.CostUSD != agg3.CostUSD ||
		len(agg2.Cases) != len(agg3.Cases) {
		t.Fatalf("resumed aggregate differs from uninterrupted: kept %d ran %d cases %d cost %.3f vs cases %d cost %.3f",
			agg2.KeptRuns, agg2.NewRuns, len(agg2.Cases), agg2.CostUSD, len(agg3.Cases), agg3.CostUSD)
	}
}

// A half-written result.json is not a kept run: the case runs again and its record is rewritten.
func TestResumeRunsAgainATruncatedResult(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out, benchDir := t.TempDir(), t.TempDir()
	first := &countingAgent{cost: 0.1}
	if _, code := Run(benchRunOpts(caseDir, out, benchDir, 1, first.Agent(t))); code != 0 {
		t.Fatalf("first run exit %d", code)
	}
	path := filepath.Join(out, "case-a", "1", "result.json")
	if err := os.WriteFile(path, []byte(`{"case":"case-a","run":1,`), 0o644); err != nil {
		t.Fatal(err)
	}
	second := &countingAgent{cost: 0.1}
	opts := benchRunOpts(caseDir, out, benchDir, 1, second.Agent(t))
	opts.Resume = out
	agg, code := Run(opts)
	if code != 0 {
		t.Fatalf("resume exit %d", code)
	}
	if second.Calls() != 1 {
		t.Fatalf("the truncated result must run again, agent calls = %d", second.Calls())
	}
	if agg.KeptRuns != 0 || agg.NewRuns != 1 {
		t.Fatalf("kept %d ran %d, want kept 0 ran 1", agg.KeptRuns, agg.NewRuns)
	}
	readRunResult(t, out, "case-a", 1) // the rewritten record parses
}

// A changed model is refused before any agent starts and before anything is written, and the
// refusal names the field that changed.
func TestResumeRefusesChangedModel(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out, benchDir := t.TempDir(), t.TempDir()
	first := &countingAgent{cost: 0.1}
	opts := benchRunOpts(caseDir, out, benchDir, 1, first.Agent(t))
	opts.Model = "model-a"
	if _, code := Run(opts); code != 0 {
		t.Fatalf("first run exit %d", code)
	}
	manifestBefore, err := os.ReadFile(filepath.Join(out, manifestName))
	if err != nil {
		t.Fatal(err)
	}

	second := &countingAgent{cost: 0.1}
	opts2 := benchRunOpts(caseDir, out, benchDir, 1, second.Agent(t))
	opts2.Resume = out
	opts2.Model = "model-b"
	var log bytes.Buffer
	opts2.Log = &log
	_, code := Run(opts2)
	if code != 1 {
		t.Fatalf("refused resume exit %d, want 1", code)
	}
	if !strings.Contains(log.String(), "model") {
		t.Fatalf("the refusal must name the model: %q", log.String())
	}
	if second.Calls() != 0 {
		t.Fatal("no agent may start on a refused resume")
	}
	manifestAfter, _ := os.ReadFile(filepath.Join(out, manifestName))
	if !bytes.Equal(manifestBefore, manifestAfter) {
		t.Fatal("a refused resume must not write anything: the manifest changed")
	}
}

// A changed skill version is refused the same way.
func TestResumeRefusesChangedSkill(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	skillA := filepath.Join(t.TempDir(), "skill-a.md")
	skillB := filepath.Join(t.TempDir(), "skill-b.md")
	if err := os.WriteFile(skillA, []byte("---\nversion: \"1.0\"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillB, []byte("---\nversion: \"2.0\"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, benchDir := t.TempDir(), t.TempDir()
	first := &countingAgent{cost: 0.1}
	opts := benchRunOpts(caseDir, out, benchDir, 1, first.Agent(t))
	opts.SkillFile = skillA
	if _, code := Run(opts); code != 0 {
		t.Fatalf("first run exit %d", code)
	}

	second := &countingAgent{cost: 0.1}
	opts2 := benchRunOpts(caseDir, out, benchDir, 1, second.Agent(t))
	opts2.Resume = out
	opts2.SkillFile = skillB
	var log bytes.Buffer
	opts2.Log = &log
	_, code := Run(opts2)
	if code != 1 {
		t.Fatalf("refused resume exit %d, want 1", code)
	}
	if !strings.Contains(log.String(), "skill version") {
		t.Fatalf("the refusal must name the skill version: %q", log.String())
	}
	if second.Calls() != 0 {
		t.Fatal("no agent may start on a refused resume")
	}
}

// A directory that holds results but no manifest cannot be verified, so the resume is refused
// with a clear message instead of trusting the files.
func TestResumeRefusesDirectoryWithoutManifest(t *testing.T) {
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out := t.TempDir()
	dir := filepath.Join(out, "case-a", "1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "result.json"), []byte(`{"case":"case-a","run":1,"metrics_version":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	agent := &countingAgent{cost: 0.1}
	opts := benchRunOpts(caseDir, out, t.TempDir(), 1, agent.Agent(t))
	opts.Resume = out
	var log bytes.Buffer
	opts.Log = &log
	_, code := Run(opts)
	if code != 1 {
		t.Fatalf("refused resume exit %d, want 1", code)
	}
	if !strings.Contains(log.String(), "manifest") {
		t.Fatalf("the refusal must mention the missing manifest: %q", log.String())
	}
	if agent.Calls() != 0 {
		t.Fatal("no agent may start on a refused resume")
	}
}

// Raising --runs is allowed: the runs that already finished are kept and only the new ones run.
// Lowering it is refused.
func TestResumeRaisesRunsAndKeepsTheFirst(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out, benchDir := t.TempDir(), t.TempDir()
	first := &countingAgent{cost: 0.1}
	if _, code := Run(benchRunOpts(caseDir, out, benchDir, 1, first.Agent(t))); code != 0 {
		t.Fatalf("first run exit %d", code)
	}

	second := &countingAgent{cost: 0.1}
	opts := benchRunOpts(caseDir, out, benchDir, 3, second.Agent(t))
	opts.Resume = out
	agg, code := Run(opts)
	if code != 0 {
		t.Fatalf("resume exit %d", code)
	}
	if second.Calls() != 2 {
		t.Fatalf("raising runs must run only the new ones, agent calls = %d, want 2", second.Calls())
	}
	if agg.KeptRuns != 1 || agg.NewRuns != 2 || len(agg.Cases) != 3 {
		t.Fatalf("kept %d ran %d cases %d, want kept 1 ran 2 cases 3", agg.KeptRuns, agg.NewRuns, len(agg.Cases))
	}

	third := &countingAgent{cost: 0.1}
	opts3 := benchRunOpts(caseDir, out, benchDir, 1, third.Agent(t))
	opts3.Resume = out
	var log bytes.Buffer
	opts3.Log = &log
	_, code = Run(opts3)
	if code != 1 {
		t.Fatalf("lowering runs exit %d, want 1", code)
	}
	if !strings.Contains(log.String(), "runs") {
		t.Fatalf("the refusal must name the runs: %q", log.String())
	}
	if third.Calls() != 0 {
		t.Fatal("no agent may start on a refused resume")
	}
}

// The cost ceiling counts the kept runs' cost: a reading whose kept runs already cross the ceiling
// starts no new run.
func TestResumeCostCeilingCountsKeptRuns(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out, benchDir := t.TempDir(), t.TempDir()
	first := &countingAgent{cost: 0.6}
	if _, code := Run(benchRunOpts(caseDir, out, benchDir, 1, first.Agent(t))); code != 0 {
		t.Fatalf("first run exit %d", code)
	}
	second := &countingAgent{cost: 0.6}
	opts := benchRunOpts(caseDir, out, benchDir, 2, second.Agent(t))
	opts.Resume = out
	opts.MaxCostUSD = 0.5 // the kept run alone already crosses it
	agg, code := Run(opts)
	if second.Calls() != 0 {
		t.Fatal("the kept runs' cost counts against the ceiling: no new run may start")
	}
	if !agg.CostCeilingHit || code != ExitCostCeiling {
		t.Fatalf("ceiling hit %v, exit %d; want hit and %d", agg.CostCeilingHit, code, ExitCostCeiling)
	}
	if agg.CostUSD != 0.6 {
		t.Fatalf("cost = %.3f, want the kept run's 0.600", agg.CostUSD)
	}
}

// A rerun of a complete reading starts no agent and reproduces the same aggregate.
func TestRerunOfCompleteReadingStartsNoAgent(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out, benchDir := t.TempDir(), t.TempDir()
	first := &countingAgent{cost: 0.1}
	agg1, code := Run(benchRunOpts(caseDir, out, benchDir, 1, first.Agent(t)))
	if code != 0 {
		t.Fatalf("first run exit %d", code)
	}
	second := &countingAgent{cost: 0.1}
	opts := benchRunOpts(caseDir, out, benchDir, 1, second.Agent(t))
	opts.Resume = out
	agg2, code := Run(opts)
	if code != 0 {
		t.Fatalf("resume exit %d", code)
	}
	if second.Calls() != 0 {
		t.Fatalf("a complete reading resumes with no agent, calls = %d", second.Calls())
	}
	if agg2.KeptRuns != 1 || agg2.NewRuns != 0 {
		t.Fatalf("kept %d ran %d, want kept 1 ran 0", agg2.KeptRuns, agg2.NewRuns)
	}
	if agg2.Defects != agg1.Defects || agg2.Found != agg1.Found || len(agg2.Cases) != len(agg1.Cases) {
		t.Fatalf("resumed aggregate differs from the complete reading")
	}
}

// Every provenance field a resume compares is refused by name when it changed; raising --runs is
// the one change allowed, and the skill content digest is compared apart from the version.
func TestRefuseResumeMismatchNamesEachField(t *testing.T) {
	dir := t.TempDir()
	skillA := filepath.Join(dir, "skill-a.md")
	skillB := filepath.Join(dir, "skill-b.md")
	if err := os.WriteFile(skillA, []byte("---\nversion: \"1.0\"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillB, []byte("---\nversion: \"2.0\"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	corpus := []CorpusCase{{Name: "case-a", Defects: []string{"d1"}}}
	base := Options{Model: "m1", Runner: RunnerPi, Runs: 2, Rounds: 1, Sessions: 1, Prompt: "p", ConfigMode: ConfigBench, SkillFile: skillA}
	manifest := manifestForRun(base, corpus)
	if err := refuseResumeMismatch(manifest, base, corpus); err != nil {
		t.Fatalf("identical options must not be refused: %v", err)
	}
	cases := []struct {
		name   string
		change func(*Options)
		want   string
	}{
		{"model", func(o *Options) { o.Model = "m2" }, "model"},
		{"runner", func(o *Options) { o.Runner = RunnerClaude }, "runner"},
		{"skill version", func(o *Options) { o.SkillFile = skillB }, "skill version"},
		{"rounds", func(o *Options) { o.Rounds = 2 }, "rounds"},
		{"sessions", func(o *Options) { o.Sessions = 2 }, "sessions"},
		{"fix loop", func(o *Options) { o.FixLoop = true }, "fix-loop"},
		{"agent configuration", func(o *Options) { o.ConfigMode = ConfigNone }, "agent-config"},
		{"prompt", func(o *Options) { o.Prompt = "q" }, "prompt"},
		{"task", func(o *Options) { o.Task = "t" }, "task"},
		{"runs lowering", func(o *Options) { o.Runs = 1 }, "runs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := base
			tc.change(&o)
			err := refuseResumeMismatch(manifest, o, corpus)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to name %q", err, tc.want)
			}
		})
	}
	t.Run("corpus", func(t *testing.T) {
		err := refuseResumeMismatch(manifest, base, []CorpusCase{{Name: "case-b", Defects: []string{"d1"}}})
		if err == nil || !strings.Contains(err.Error(), "corpus") {
			t.Fatalf("err = %v, want it to name the corpus", err)
		}
	})
	t.Run("skill content", func(t *testing.T) {
		m := manifest
		m.SkillsDigest = "sha256:different"
		err := refuseResumeMismatch(m, base, corpus)
		if err == nil || !strings.Contains(err.Error(), "skill content") {
			t.Fatalf("err = %v, want it to name the skill content", err)
		}
	})
	t.Run("runs raising allowed", func(t *testing.T) {
		o := base
		o.Runs = 3
		if err := refuseResumeMismatch(manifest, o, corpus); err != nil {
			t.Fatalf("raising runs must be allowed: %v", err)
		}
	})
}
