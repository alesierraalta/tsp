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

// stagedRecorder is a fake agent that records every call in start order. It writes a plan so the
// run scores as valid.
type stagedRecorder struct {
	mu    sync.Mutex
	calls []string // "arm/case" in start order
	cost  float64
}

func (r *stagedRecorder) Agent(t *testing.T) Agent {
	t.Helper()
	return func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		parts := strings.Split(ws, string(filepath.Separator))
		arm, name := "?", "?"
		for i, p := range parts {
			if p == "before" || p == "after" {
				arm = p
				if i+1 < len(parts) {
					name = parts[i+1]
				}
			}
		}
		r.mu.Lock()
		r.calls = append(r.calls, fmt.Sprintf("%s/%s", arm, name))
		r.mu.Unlock()
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "nothing found", CostUSD: r.cost, Turns: 1}, nil
	}
}

func (r *stagedRecorder) Calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// stagedDefectCase creates a complete node case with numDefects defects, each with fix/all and
// fix/keep-<id> variants. Each defect is an overflow bug in a JavaScript function: the fixture
// has no overflow check, fix/all throws on overflow, and fix/keep-<id> leaves only that defect
// unfixed. The agent can catch defect d<i> by writing a test that fn<i> throws on overflow.
func stagedDefectCase(t *testing.T, root, name string, numDefects int) string {
	t.Helper()
	caseDir := filepath.Join(root, name)

	var srcLines, fixAllLines []string
	for i := 1; i <= numDefects; i++ {
		fn := fmt.Sprintf("fn%d", i)
		srcLines = append(srcLines, fmt.Sprintf("export function %s(x) { return x * 2; }", fn))
		fixAllLines = append(fixAllLines, fmt.Sprintf("export function %s(x) { if (Math.abs(x) > Number.MAX_SAFE_INTEGER / 2) throw new Error('overflow'); return x * 2; }", fn))
	}

	files := map[string]string{
		"fixture/package.json":        `{"name":"fx","type":"module","scripts":{"test":"node --test"}}`,
		"fixture/src/calc.mjs":        strings.Join(srcLines, "\n") + "\n",
		"fixture/tests/calc.test.mjs": "import { test } from 'node:test';\nimport assert from 'node:assert/strict';\nimport { fn1 } from '../src/calc.mjs';\ntest('adds', () => assert.equal(fn1(1), 2));\n",
		"fix/all/src/calc.mjs":        strings.Join(fixAllLines, "\n") + "\n",
	}

	// Each fix/keep-<id> variant fixes every defect except <id>.
	for i := 1; i <= numDefects; i++ {
		keepID := fmt.Sprintf("d%d", i)
		var keepLines []string
		for j := 1; j <= numDefects; j++ {
			fn := fmt.Sprintf("fn%d", j)
			if i == j {
				keepLines = append(keepLines, fmt.Sprintf("export function %s(x) { return x * 2; }", fn))
			} else {
				keepLines = append(keepLines, fmt.Sprintf("export function %s(x) { if (Math.abs(x) > Number.MAX_SAFE_INTEGER / 2) throw new Error('overflow'); return x * 2; }", fn))
			}
		}
		files[fmt.Sprintf("fix/keep-%s/src/calc.mjs", keepID)] = strings.Join(keepLines, "\n") + "\n"
	}

	for p, c := range files {
		full := filepath.Join(caseDir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var defects []map[string]any
	for i := 1; i <= numDefects; i++ {
		defects = append(defects, map[string]any{
			"id": fmt.Sprintf("d%d", i), "file": "src/calc.mjs", "line": i,
			"class": "arith", "keywords": []string{"overflow"},
			"description": "overflow not checked",
			"trigger":     map[string]any{"input": "i", "expected": "e", "actual": "a"},
			"why_missed":  "w",
		})
	}
	key := map[string]any{
		"id": name, "language": "node", "suite": "node --test",
		"surface": "lib", "defects": defects,
	}
	keyData, _ := json.Marshal(key)
	if err := os.WriteFile(filepath.Join(caseDir, KeyFile), keyData, 0o644); err != nil {
		t.Fatal(err)
	}
	return caseDir
}

// stagedCatchingAgent is a fake agent that writes test files to catch specific defects.
// It decides per arm, case and run how many defects to catch: catchPlan["arm/case/run"]
// names the number of defects (0..numDefects) to catch; missing keys catch nothing.
type stagedCatchingAgent struct {
	mu         sync.Mutex
	calls      []string // "arm/case/run" in start order
	cost       float64
	catchPlan  map[string]int
	numDefects int
	delay      time.Duration
}

func (a *stagedCatchingAgent) Agent(t *testing.T) Agent {
	t.Helper()
	return func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		parts := strings.Split(ws, string(filepath.Separator))
		arm, name, run := "?", "?", "?"
		for i, p := range parts {
			if p == "before" || p == "after" {
				arm = p
				if i+1 < len(parts) {
					name = parts[i+1]
				}
				if i+2 < len(parts) {
					run = parts[i+2]
				}
			}
		}
		a.mu.Lock()
		a.calls = append(a.calls, fmt.Sprintf("%s/%s/%s", arm, name, run))
		a.mu.Unlock()
		if a.delay > 0 {
			time.Sleep(a.delay)
		}

		planKey := fmt.Sprintf("%s/%s/%s", arm, name, run)
		catchCount := a.catchPlan[planKey]
		if catchCount < 0 {
			catchCount = 0
		}
		if catchCount > a.numDefects {
			catchCount = a.numDefects
		}

		// Write a test file that catches the first catchCount defects.
		var b strings.Builder
		b.WriteString("import { test } from 'node:test';\n")
		b.WriteString("import assert from 'node:assert/strict';\n")
		for i := 1; i <= catchCount; i++ {
			b.WriteString(fmt.Sprintf("import { fn%d } from '../src/calc.mjs';\n", i))
		}
		b.WriteString("\n")
		for i := 1; i <= catchCount; i++ {
			b.WriteString(fmt.Sprintf("test('fn%d catches overflow', () => {\n", i))
			b.WriteString(fmt.Sprintf("  assert.throws(() => fn%d(Number.MAX_SAFE_INTEGER));\n", i))
			b.WriteString("});\n\n")
		}
		testPath := filepath.Join(ws, "tests", "caught.test.mjs")
		if err := os.MkdirAll(filepath.Dir(testPath), 0o755); err != nil {
			return AgentResult{}, err
		}
		if err := os.WriteFile(testPath, []byte(b.String()), 0o644); err != nil {
			return AgentResult{}, err
		}

		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "done", CostUSD: a.cost, Turns: 1}, nil
	}
}

func (a *stagedCatchingAgent) Calls() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.calls...)
}

// stagedTestOpts builds the StagedOptions a staged test runs with.
func stagedTestOpts(caseGlob, out, benchDir string, agent Agent) StagedOptions {
	return StagedOptions{
		Options: Options{
			CasesGlob: caseGlob, Runs: 3, Out: out, BenchDir: benchDir, Agent: agent,
			Timeout: time.Minute, SuiteTimeout: time.Minute, Workers: 1,
		},
		BeforeConfig: ConfigBench,
		AfterConfig:  ConfigNone,
		TotalRuns:    3,
	}
}

// stagedCaseGlob builds a comma-separated glob of the named cases under root.
func stagedCaseGlob(t *testing.T, root string, names []string) string {
	t.Helper()
	var globs []string
	for _, name := range names {
		globs = append(globs, stagedDefectCase(t, root, name, 2))
	}
	return strings.Join(globs, ",")
}

// TestStagedFirstLookDecidesWorse verifies that when the first look decides "worse" (after catches
// fewer than before), no second-stage agent starts: exactly cases x 2 agent calls (run 1 of both
// arms), none for runs 2 or 3.
func TestStagedFirstLookDecidesWorse(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseNames := []string{"case-a", "case-b", "case-c", "case-d", "case-e", "case-f", "case-g", "case-h"}
	glob := stagedCaseGlob(t, root, caseNames)
	out, benchDir := t.TempDir(), t.TempDir()

	// Before catches all 2 defects per case; after catches none.
	// Difference: 0 - 1 = -1 (after is worse). The 99% interval excludes zero.
	catchPlan := map[string]int{}
	for _, name := range caseNames {
		catchPlan[fmt.Sprintf("before/%s/1", name)] = 2
		catchPlan[fmt.Sprintf("after/%s/1", name)] = 0
	}
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: catchPlan, numDefects: 2}
	opts := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts.TotalRuns = 3

	result, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}

	calls := agent.Calls()
	wantCalls := len(caseNames) * 2 // 8 cases x 2 arms = 16 calls (run 1 only)
	if len(calls) != wantCalls {
		t.Fatalf("agent calls = %d, want %d (run 1 of both arms only, no runs 2 or 3): %v", len(calls), wantCalls, calls)
	}
	// No run 2 or run 3 calls.
	for _, c := range calls {
		if !strings.HasSuffix(c, "/1") {
			t.Fatalf("unexpected run 2 or 3 call: %s", c)
		}
	}
	if result.Decision != "worse" {
		t.Fatalf("decision = %s, want \"worse\"", result.Decision)
	}
	// Runs avoided are the agent runs never started: 8 cases x 2 arms x the 2 remaining repetitions.
	if result.RunsAvoided != 32 {
		t.Fatalf("runs avoided = %d, want 32 (8 cases x 2 arms x runs 2 and 3)", result.RunsAvoided)
	}
}

// TestStagedFirstLookDecidesNoImportantChange verifies that when the first look decides
// "no important change" (interval inside ±0.05), no second-stage agent starts.
func TestStagedFirstLookDecidesNoImportantChange(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseNames := []string{"case-a", "case-b", "case-c", "case-d", "case-e", "case-f"}
	glob := stagedCaseGlob(t, root, caseNames)
	out, benchDir := t.TempDir(), t.TempDir()

	// Both arms catch the same number (1 of 2 defects per case).
	// Difference: 0.5 - 0.5 = 0, interval inside ±0.05.
	catchPlan := map[string]int{}
	for _, name := range caseNames {
		catchPlan[fmt.Sprintf("before/%s/1", name)] = 1
		catchPlan[fmt.Sprintf("after/%s/1", name)] = 1
	}
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: catchPlan, numDefects: 2}
	opts := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts.TotalRuns = 3

	result, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}

	calls := agent.Calls()
	wantCalls := len(caseNames) * 2
	if len(calls) != wantCalls {
		t.Fatalf("agent calls = %d, want %d (run 1 of both arms only): %v", len(calls), wantCalls, calls)
	}
	for _, c := range calls {
		if !strings.HasSuffix(c, "/1") {
			t.Fatalf("unexpected run 2 or 3 call: %s", c)
		}
	}
	if result.Decision != "no important change" {
		t.Fatalf("decision = %s, want \"no important change\"", result.Decision)
	}
}

// TestStagedUnclearFirstLookRunsStage2 verifies that when the first look is undecided, stage 2
// runs exactly the missing repetitions (runs 2 and 3), run 1 is never repeated, and the final
// look decides.
func TestStagedUnclearFirstLookRunsStage2(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseNames := []string{"case-a", "case-b", "case-c", "case-d", "case-e", "case-f", "case-g", "case-h", "case-i", "case-j"}
	glob := stagedCaseGlob(t, root, caseNames)
	out, benchDir := t.TempDir(), t.TempDir()

	// Run 1: mixed pattern so the first look is undecided.
	// 6 cases: before catches 2, after catches 1 (diff -0.5 each)
	// 4 cases: before catches 0, after catches 2 (diff +1.0 each)
	// Net: (6*(-0.5) + 4*(1.0)) / 10 = +0.1, outside ±0.05, interval crosses zero → undecided.
	//
	// Runs 2 and 3: before catches 2, after catches 0 in all cases (diff -1.0 each).
	// Final look over all runs: strongly negative → "worse".
	catchPlan := map[string]int{}
	for i, name := range caseNames {
		if i < 6 {
			catchPlan[fmt.Sprintf("before/%s/1", name)] = 2
			catchPlan[fmt.Sprintf("after/%s/1", name)] = 1
		} else {
			catchPlan[fmt.Sprintf("before/%s/1", name)] = 0
			catchPlan[fmt.Sprintf("after/%s/1", name)] = 2
		}
		// Runs 2 and 3: clear pattern
		catchPlan[fmt.Sprintf("before/%s/2", name)] = 2
		catchPlan[fmt.Sprintf("after/%s/2", name)] = 0
		catchPlan[fmt.Sprintf("before/%s/3", name)] = 2
		catchPlan[fmt.Sprintf("after/%s/3", name)] = 0
	}
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: catchPlan, numDefects: 2}
	opts := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts.TotalRuns = 3

	result, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}

	calls := agent.Calls()
	wantCalls := len(caseNames) * 2 * 3 // 10 cases x 2 arms x 3 runs = 60 calls
	if len(calls) != wantCalls {
		t.Fatalf("agent calls = %d, want %d (all 3 runs of both arms): %v", len(calls), wantCalls, calls)
	}
	// Run 1 must appear exactly once per case per arm (never repeated).
	run1Count := 0
	for _, c := range calls {
		if strings.HasSuffix(c, "/1") {
			run1Count++
		}
	}
	if run1Count != len(caseNames)*2 {
		t.Fatalf("run 1 calls = %d, want %d (never repeated)", run1Count, len(caseNames)*2)
	}
	if result.Decision != "worse" {
		t.Fatalf("decision = %s, want \"worse\" (decided by final look)", result.Decision)
	}
	if len(result.Looks) != 2 {
		t.Fatalf("looks = %d, want 2 (first look and final look)", len(result.Looks))
	}
	if result.Looks[0].Decision != "undecided" {
		t.Fatalf("first look decision = %s, want \"undecided\"", result.Looks[0].Decision)
	}
}

// TestStagedResumeAfterStage1Interruption verifies that an interruption in stage 1 resumes by
// running only the missing units, and the decision equals an uninterrupted one.
func TestStagedResumeAfterStage1Interruption(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseNames := []string{"case-a", "case-b", "case-c", "case-d"}
	glob := stagedCaseGlob(t, root, caseNames)
	out, benchDir := t.TempDir(), t.TempDir()

	// First session: interrupt after 3 full cases complete (6 calls). Call 7 (case-d before)
	// is cancelled. Call 8 (case-d after) never starts.
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	callCount := 0
	interruptAgent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		mu.Lock()
		callCount++
		n := callCount
		mu.Unlock()
		if n == 7 {
			cancel()
		}
		parts := strings.Split(ws, string(filepath.Separator))
		arm := "?"
		for _, p := range parts {
			if p == "before" || p == "after" {
				arm = p
			}
		}
		catchCount := 0
		if arm == "before" {
			catchCount = 2
		}
		var b strings.Builder
		b.WriteString("import { test } from 'node:test';\nimport assert from 'node:assert/strict';\n")
		for i := 1; i <= catchCount; i++ {
			b.WriteString(fmt.Sprintf("import { fn%d } from '../src/calc.mjs';\n", i))
		}
		b.WriteString("\n")
		for i := 1; i <= catchCount; i++ {
			b.WriteString(fmt.Sprintf("test('fn%d', () => assert.throws(() => fn%d(Number.MAX_SAFE_INTEGER)));\n", i, i))
		}
		testPath := filepath.Join(ws, "tests", "caught.test.mjs")
		os.MkdirAll(filepath.Dir(testPath), 0o755)
		os.WriteFile(testPath, []byte(b.String()), 0o644)
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "done", CostUSD: 0.1, Turns: 1}, nil
	}
	opts := stagedTestOpts(glob, out, benchDir, interruptAgent)
	opts.Context = ctx
	opts.TotalRuns = 3
	_, code := StagedRun(opts)
	if code != ExitPartial {
		t.Fatalf("interrupted run exit %d, want %d", code, ExitPartial)
	}

	// Resume: only the missing stage-1 units should run. The first session made 7 calls:
	// 6 valid (kept) + 1 failed (superseded). The remaining units: case-d before (superseded)
	// and case-d after (missing). So 2 calls. No stage 2 (first look decides "worse").
	catchPlan := map[string]int{}
	for _, name := range caseNames {
		catchPlan[fmt.Sprintf("before/%s/1", name)] = 2
		catchPlan[fmt.Sprintf("after/%s/1", name)] = 0
	}
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: catchPlan, numDefects: 2}
	opts2 := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts2.Resume = out
	opts2.TotalRuns = 3

	result, code2 := StagedRun(opts2)
	if code2 != 0 && code2 != ExitPartial {
		t.Fatalf("resume exit %d", code2)
	}

	calls := agent.Calls()
	wantCalls := 2 // case-d before (superseded) + case-d after (missing)
	if len(calls) != wantCalls {
		t.Fatalf("resume agent calls = %d, want %d (only missing stage-1 units): %v", len(calls), wantCalls, calls)
	}
	if result.Decision != "worse" {
		t.Fatalf("decision = %s, want \"worse\"", result.Decision)
	}
}

// TestStagedResumeAfterStage2Interruption verifies that an interruption in stage 2 resumes by
// keeping stage 1 results and running only the missing stage-2 units; the first look is not
// taken again with different data.
func TestStagedResumeAfterStage2Interruption(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseNames := []string{"case-a", "case-b", "case-c", "case-d", "case-e", "case-f"}
	glob := stagedCaseGlob(t, root, caseNames)
	out, benchDir := t.TempDir(), t.TempDir()

	// Build a catch plan where the first look is undecided and stage 2 is needed.
	// Run 1: mixed pattern (undecided). Runs 2-3: clear pattern (worse).
	baseCatchPlan := map[string]int{}
	for i, name := range caseNames {
		if i < 4 {
			baseCatchPlan[fmt.Sprintf("before/%s/1", name)] = 2
			baseCatchPlan[fmt.Sprintf("after/%s/1", name)] = 1
		} else {
			baseCatchPlan[fmt.Sprintf("before/%s/1", name)] = 0
			baseCatchPlan[fmt.Sprintf("after/%s/1", name)] = 2
		}
		for run := 2; run <= 3; run++ {
			baseCatchPlan[fmt.Sprintf("before/%s/%d", name, run)] = 2
			baseCatchPlan[fmt.Sprintf("after/%s/%d", name, run)] = 0
		}
	}

	// First session: complete stage 1 (12 calls), then interrupt on the 3rd stage-2 call (call 15).
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	callCount := 0
	interruptAgent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		mu.Lock()
		callCount++
		n := callCount
		mu.Unlock()
		if n == 15 { // 12 stage-1 calls + 3 stage-2 calls
			cancel()
		}

		parts := strings.Split(ws, string(filepath.Separator))
		arm, name, run := "?", "?", "?"
		for i, p := range parts {
			if p == "before" || p == "after" {
				arm = p
				if i+1 < len(parts) {
					name = parts[i+1]
				}
				if i+2 < len(parts) {
					run = parts[i+2]
				}
			}
		}

		planKey := fmt.Sprintf("%s/%s/%s", arm, name, run)
		catchCount := baseCatchPlan[planKey]
		var b strings.Builder
		b.WriteString("import { test } from 'node:test';\nimport assert from 'node:assert/strict';\n")
		for i := 1; i <= catchCount; i++ {
			b.WriteString(fmt.Sprintf("import { fn%d } from '../src/calc.mjs';\n", i))
		}
		b.WriteString("\n")
		for i := 1; i <= catchCount; i++ {
			b.WriteString(fmt.Sprintf("test('fn%d', () => assert.throws(() => fn%d(Number.MAX_SAFE_INTEGER)));\n", i, i))
		}
		testPath := filepath.Join(ws, "tests", "caught.test.mjs")
		os.MkdirAll(filepath.Dir(testPath), 0o755)
		os.WriteFile(testPath, []byte(b.String()), 0o644)
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "done", CostUSD: 0.1, Turns: 1}, nil
	}
	opts := stagedTestOpts(glob, out, benchDir, interruptAgent)
	opts.Context = ctx
	opts.TotalRuns = 3
	_, code := StagedRun(opts)
	if code != ExitPartial {
		t.Fatalf("interrupted run exit %d, want %d", code, ExitPartial)
	}

	// Resume: stage 1 is kept, only missing stage-2 units run.
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: baseCatchPlan, numDefects: 2}
	opts2 := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts2.Resume = out
	opts2.TotalRuns = 3

	result, code2 := StagedRun(opts2)
	if code2 != 0 && code2 != ExitPartial {
		t.Fatalf("resume exit %d", code2)
	}

	// The resume should NOT re-run stage 1 (run 1). It should only run missing stage-2 units.
	calls := agent.Calls()
	for _, c := range calls {
		if strings.HasSuffix(c, "/1") {
			t.Fatalf("resume re-ran stage 1: %s (stage 1 must be kept)", c)
		}
	}
	if result.Decision != "worse" {
		t.Fatalf("decision = %s, want \"worse\"", result.Decision)
	}
}

// TestStagedResumeRefusesChangedProvenance verifies that a resume with a changed model, skill
// content, case selection, or either arm's config is refused: nothing written, no agent started.
func TestStagedResumeRefusesChangedProvenance(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseNames := []string{"case-a", "case-b"}
	glob := stagedCaseGlob(t, root, caseNames)
	out, benchDir := t.TempDir(), t.TempDir()

	// First run: write the rule and manifests.
	catchPlan := map[string]int{}
	for _, name := range caseNames {
		catchPlan[fmt.Sprintf("before/%s/1", name)] = 2
		catchPlan[fmt.Sprintf("after/%s/1", name)] = 0
	}
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: catchPlan, numDefects: 2}
	opts := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts.TotalRuns = 3
	opts.Model = "model-a"
	if _, code := StagedRun(opts); code != 0 && code != ExitPartial {
		t.Fatalf("first staged run exit %d", code)
	}

	// Record directory state before the refused resume.
	beforeEntries, _ := os.ReadDir(out)

	// Resume with a changed model.
	agent2 := &stagedCatchingAgent{cost: 0.1, catchPlan: catchPlan, numDefects: 2}
	opts2 := stagedTestOpts(glob, out, benchDir, agent2.Agent(t))
	opts2.Resume = out
	opts2.Model = "model-b"
	opts2.TotalRuns = 3
	var logBuf strings.Builder
	opts2.Log = &logBuf
	_, code := StagedRun(opts2)
	if code != 1 {
		t.Fatalf("refused resume exit %d, want 1", code)
	}
	if !strings.Contains(logBuf.String(), "model") {
		t.Fatalf("refusal must name the model: %q", logBuf.String())
	}
	if len(agent2.Calls()) != 0 {
		t.Fatal("no agent may start on a refused resume")
	}
	afterEntries, _ := os.ReadDir(out)
	if len(beforeEntries) != len(afterEntries) {
		t.Fatal("a refused resume must not write anything")
	}
}

// TestStagedInterleavedOrder asserts the start order alternates arms and keeps pairs adjacent.
// With one worker the start order is exact: it is the schedule order.
func TestStagedInterleavedOrder(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	var globs []string
	for _, name := range []string{"case-a", "case-b", "case-c"} {
		globs = append(globs, fakeCaseNamed(t, root, name))
	}
	out, benchDir := t.TempDir(), t.TempDir()

	recorder := &stagedRecorder{cost: 0.1}
	opts := stagedTestOpts(strings.Join(globs, ","), out, benchDir, recorder.Agent(t))
	opts.Workers = 1   // sequential: the start order is exactly the schedule order
	opts.TotalRuns = 1 // one run per case: 3 cases x 2 arms = 6 units
	_, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}

	all := recorder.Calls()
	if len(all) != 6 {
		t.Fatalf("total calls = %d, want 6 (3 cases x 2 arms): %v", len(all), all)
	}
	// Each consecutive pair must be the same case, different arms.
	for i := 0; i < len(all); i += 2 {
		arm1 := strings.Split(all[i], "/")[0]
		case1 := strings.Split(all[i], "/")[1]
		arm2 := strings.Split(all[i+1], "/")[0]
		case2 := strings.Split(all[i+1], "/")[1]
		if case1 != case2 {
			t.Fatalf("pair %d must be the same case: %v", i/2, all[i:i+2])
		}
		if arm1 == arm2 {
			t.Fatalf("pair %d must have different arms: %v", i/2, all[i:i+2])
		}
	}
	// The starting arm must alternate from pair to pair.
	firstArmOfPair0 := strings.Split(all[0], "/")[0]
	firstArmOfPair1 := strings.Split(all[2], "/")[0]
	firstArmOfPair2 := strings.Split(all[4], "/")[0]
	if firstArmOfPair0 == firstArmOfPair1 || firstArmOfPair1 == firstArmOfPair2 {
		t.Fatalf("start arm must alternate from pair to pair: pair0=%s, pair1=%s, pair2=%s",
			firstArmOfPair0, firstArmOfPair1, firstArmOfPair2)
	}
}

// TestStagedWritesRuleBeforeFirstAgent verifies staged.json is written before any agent starts.
func TestStagedWritesRuleBeforeFirstAgent(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseDir := fakeCaseNamed(t, root, "case-a")
	out, benchDir := t.TempDir(), t.TempDir()

	recorder := &stagedRecorder{cost: 0.1}
	opts := stagedTestOpts(caseDir, out, benchDir, recorder.Agent(t))
	_, _ = StagedRun(opts)

	// staged.json must exist.
	if _, err := os.Stat(filepath.Join(out, stagedRuleName)); err != nil {
		t.Fatal("staged.json must be written:", err)
	}
	// Both arms have their own reading directories with manifests.
	for _, arm := range []string{"before", "after"} {
		if _, err := os.Stat(filepath.Join(out, arm, manifestName)); err != nil {
			t.Fatalf("arm %s must have its own manifest: %v", arm, err)
		}
	}
	// staged.md must be written.
	if _, err := os.Stat(filepath.Join(out, "staged.md")); err != nil {
		t.Fatal("staged.md must be written:", err)
	}
}

// TestStagedRecordsFullWallClockInEachArmSession verifies that both arms share one window: each
// arm's session records this session's real wall clock (the whole staged reading), not a share of
// it, and the staged page holds the reading's own wall clock.
func TestStagedRecordsFullWallClockInEachArmSession(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	glob := stagedCaseGlob(t, root, []string{"case-a", "case-b"})
	out, benchDir := t.TempDir(), t.TempDir()

	// Both arms catch the same, so the first look decides "no important change" and no stage 2 runs.
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: map[string]int{}, numDefects: 2, delay: 25 * time.Millisecond}
	opts := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts.TotalRuns = 3

	result, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}
	if result.Decision != "no important change" {
		t.Fatalf("decision = %s, want \"no important change\"", result.Decision)
	}
	if result.WallClock <= 0 {
		t.Fatalf("wall clock = %v, want the reading's own positive wall clock", result.WallClock)
	}
	for _, arm := range []string{"before", "after"} {
		m, err := readManifest(filepath.Join(out, arm))
		if err != nil {
			t.Fatalf("read %s manifest: %v", arm, err)
		}
		if len(m.SessionLog) != 1 {
			t.Fatalf("arm %s sessions = %d, want 1", arm, len(m.SessionLog))
		}
		wc := m.SessionLog[0].WallClock
		if wc == nil {
			t.Fatalf("arm %s session wall clock not recorded", arm)
		}
		if *wc != result.WallClock {
			t.Fatalf("arm %s session wall clock = %v, want the reading's own %v: both arms share one window, so each arm's session records this session's real wall clock", arm, *wc, result.WallClock)
		}
	}
}

// TestStagedPageComparesArmsWithDifferentSkillVersions verifies that the staged page's Comparison
// section is not refused when the arms deliberately run different configurations: the bare arm
// records skill version "unknown" and the bench arm its own, and that difference is the A/B the
// flags named, not a reason to refuse the comparison.
func TestStagedPageComparesArmsWithDifferentSkillVersions(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	glob := stagedCaseGlob(t, root, []string{"case-a", "case-b"})
	out, benchDir := t.TempDir(), t.TempDir()
	skillFile := filepath.Join(t.TempDir(), "SKILL.md")
	if err := os.WriteFile(skillFile, []byte("---\nname: fake\nversion: \"9.9.9\"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: map[string]int{}, numDefects: 2}
	opts := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts.BeforeConfig = ConfigNone
	opts.AfterConfig = ConfigBench
	opts.AfterSkillFile = skillFile
	opts.TotalRuns = 1

	result, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}
	if result.Decision != "no important change" {
		t.Fatalf("decision = %s, want \"no important change\"", result.Decision)
	}
	md, err := os.ReadFile(filepath.Join(out, "staged.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(md), "Comparison refused") {
		t.Fatalf("the staged page refused its own comparison: %s", string(md))
	}
	if !strings.Contains(string(md), "## Comparison") {
		t.Fatalf("the staged page has no Comparison section: %s", string(md))
	}
}

// TestStagedRefusesChangedRule refuses a resume that finds a different stopping rule.
func TestStagedRefusesChangedRule(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseDir := fakeCaseNamed(t, root, "case-a")
	out, benchDir := t.TempDir(), t.TempDir()

	// First run: write the rule.
	recorder := &stagedRecorder{cost: 0.1}
	opts := stagedTestOpts(caseDir, out, benchDir, recorder.Agent(t))
	if _, code := StagedRun(opts); code != 0 && code != ExitPartial {
		t.Fatalf("first staged run exit %d", code)
	}

	// Corrupt the rule file.
	rulePath := filepath.Join(out, stagedRuleName)
	if err := os.WriteFile(rulePath, []byte(`{"first_look_runs":2}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Resume: must be refused.
	recorder2 := &stagedRecorder{cost: 0.1}
	opts2 := stagedTestOpts(caseDir, out, benchDir, recorder2.Agent(t))
	opts2.Resume = out
	var logBuf strings.Builder
	opts2.Log = &logBuf
	_, code := StagedRun(opts2)
	if code != 1 {
		t.Fatalf("refused resume exit %d, want 1", code)
	}
	if !strings.Contains(logBuf.String(), "rule") {
		t.Fatalf("the refusal must mention the rule: %q", logBuf.String())
	}
	if len(recorder2.Calls()) != 0 {
		t.Fatal("no agent may start on a refused resume")
	}
}

// TestStagedTooFewPairedCases stops when under 90% of the cases can be paired: the after arm fails
// 9 of 10 cases, so only 1 pairs, the look does not decide, no stage-2 agent starts, and the runs
// avoided are the agent runs never started.
func TestStagedTooFewPairedCases(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseNames := make([]string, 10)
	for i := range caseNames {
		caseNames[i] = fmt.Sprintf("case-%d", i)
	}
	glob := stagedCaseGlob(t, root, caseNames)
	out, benchDir := t.TempDir(), t.TempDir()

	// The after arm fails every case but case-0: only 1 of 10 cases can pair, under the 90% minimum.
	var mu sync.Mutex
	var calls []string
	failingAfter := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		parts := strings.Split(ws, string(filepath.Separator))
		arm, name := "?", "?"
		for i, p := range parts {
			if p == "before" || p == "after" {
				arm = p
				if i+1 < len(parts) {
					name = parts[i+1]
				}
			}
		}
		mu.Lock()
		calls = append(calls, ws)
		mu.Unlock()
		if arm == "after" && name != "case-0" {
			return AgentResult{}, fmt.Errorf("after arm failed on %s", name)
		}
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "done", CostUSD: 0.1, Turns: 1}, nil
	}
	opts := stagedTestOpts(glob, out, benchDir, failingAfter)
	opts.TotalRuns = 3

	result, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}
	if result.Decision != "too few paired cases" {
		t.Fatalf("decision = %s, want \"too few paired cases\"", result.Decision)
	}
	if len(result.Looks) != 1 {
		t.Fatalf("looks = %d, want 1 (the first look that failed the paired-share check)", len(result.Looks))
	}
	// No stage-2 agent starts: every call is a run-1 call of one arm (10 cases x 2 arms).
	if len(calls) != 20 {
		t.Fatalf("agent calls = %d, want 20 (run 1 of both arms only): %v", len(calls), calls)
	}
	for _, c := range calls {
		if !strings.HasSuffix(c, string(filepath.Separator)+"1"+string(filepath.Separator)+"ws") {
			t.Fatalf("unexpected run 2 or 3 call: %s", c)
		}
	}
	// Runs avoided: 10 cases x 2 arms x the 2 remaining repetitions.
	if result.RunsAvoided != 40 {
		t.Fatalf("runs avoided = %d, want 40 (10 cases x 2 arms x runs 2 and 3)", result.RunsAvoided)
	}
}

// TestStagedSharedCostCeiling verifies the cost ceiling is shared across both arms.
func TestStagedSharedCostCeiling(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	var globs []string
	for _, name := range []string{"case-a", "case-b", "case-c"} {
		globs = append(globs, fakeCaseNamed(t, root, name))
	}
	out, benchDir := t.TempDir(), t.TempDir()

	// Each agent call costs $0.30. The ceiling is $0.50, so only one pair can start.
	recorder := &stagedRecorder{cost: 0.30}
	opts := stagedTestOpts(strings.Join(globs, ","), out, benchDir, recorder.Agent(t))
	opts.MaxCostUSD = 0.50
	_, code := StagedRun(opts)
	calls := recorder.Calls()
	// The ceiling is checked before each unit starts:
	// spent=0 < 0.50 → start unit 1 ($0.30). spent=0.30 < 0.50 → start unit 2 ($0.30).
	// spent=0.60 >= 0.50 → skip the rest.
	if len(calls) > 2 {
		t.Fatalf("agent calls = %d, want at most 2 (shared ceiling $0.50, each call $0.30): %v", len(calls), calls)
	}
	if code != ExitCostCeiling {
		t.Fatalf("exit = %d, want %d (cost ceiling)", code, ExitCostCeiling)
	}
}

// TestReplayWritesNothing verifies replay reads two finished readings and writes nothing.
func TestReplayWritesNothing(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseDir := fakeCaseNamed(t, root, "case-a")
	beforeDir, afterDir := t.TempDir(), t.TempDir()
	benchDir := t.TempDir()

	// Run two separate readings to produce aggregates.
	agent1 := &countingAgent{cost: 0.1}
	opts1 := benchRunOpts(caseDir, beforeDir, benchDir, 1, agent1.Agent(t))
	if _, code := Run(opts1); code != 0 {
		t.Fatalf("before reading exit %d", code)
	}
	agent2 := &countingAgent{cost: 0.1}
	opts2 := benchRunOpts(caseDir, afterDir, benchDir, 1, agent2.Agent(t))
	if _, code := Run(opts2); code != 0 {
		t.Fatalf("after reading exit %d", code)
	}

	// Record the directory contents before replay.
	beforeEntries, _ := os.ReadDir(beforeDir)
	afterEntries, _ := os.ReadDir(afterDir)

	// Replay: must not write anything.
	var logBuf strings.Builder
	out, err := Replay(beforeDir, afterDir, &logBuf)
	if err != nil {
		t.Fatalf("replay error: %v", err)
	}
	if out == "" {
		t.Fatal("replay must produce output")
	}

	// Verify no new files were written.
	beforeEntriesAfter, _ := os.ReadDir(beforeDir)
	afterEntriesAfter, _ := os.ReadDir(afterDir)
	if len(beforeEntries) != len(beforeEntriesAfter) {
		t.Fatal("replay must not write to the before directory")
	}
	if len(afterEntries) != len(afterEntriesAfter) {
		t.Fatal("replay must not write to the after directory")
	}
}

// TestSupersededCostRecorded verifies a failed run that --resume runs again records its cost
// as superseded_cost_usd in the aggregate.
func TestSupersededCostRecorded(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	out, benchDir := t.TempDir(), t.TempDir()

	// First session: run 1 finishes valid, run 2 fails (cost $0.20), run 3 never starts.
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	var mu sync.Mutex
	interruptAgent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 2 {
			cancel()
		}
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "nothing found", CostUSD: 0.20, Turns: 1}, nil
	}
	opts := benchRunOpts(caseDir, out, benchDir, 3, interruptAgent)
	opts.Context = ctx
	_, code := Run(opts)
	if code != ExitPartial {
		t.Fatalf("interrupted run exit %d, want %d", code, ExitPartial)
	}

	// Resume: run 2 runs again. Its earlier cost ($0.20) is superseded.
	resumed := &countingAgent{cost: 0.20}
	opts2 := benchRunOpts(caseDir, out, benchDir, 3, resumed.Agent(t))
	opts2.Resume = out
	agg, code2 := Run(opts2)
	if code2 != 0 {
		t.Fatalf("resume exit %d", code2)
	}
	// The failed run 2 cost $0.20 and runs again: that $0.20 is superseded.
	if agg.SupersededCostUSD != 0.20 {
		t.Fatalf("superseded_cost_usd = %.3f, want 0.200", agg.SupersededCostUSD)
	}
}

// TestStagedRuleDecisionLogic tests the stopping rule's decision logic directly.
func TestStagedRuleDecisionLogic(t *testing.T) {
	rule := defaultStagedRule()

	cases := []struct {
		name string
		low  float64
		high float64
		want string
	}{
		{"interval excludes zero, positive", 0.1, 0.3, "better"},
		{"interval excludes zero, negative", -0.3, -0.1, "worse"},
		{"interval inside band", -0.02, 0.02, "no important change"},
		{"interval crosses zero but outside band", -0.1, 0.1, "undecided"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			look := StagedLook{Low: tc.low, High: tc.high}
			got := stagedDecision(look, rule)
			if got != tc.want {
				t.Fatalf("decision = %s, want %s (low=%.3f, high=%.3f)", got, tc.want, tc.low, tc.high)
			}
		})
	}
}

// TestStagedPairsUnreadableKeyByPlainCaseName verifies that a case with an unreadable KEY.json
// is recorded in both staged arms under the same plain case name as a bench run over the same
// cases. The arm label belongs in the log line only, not in the result's Case field.
func TestStagedPairsUnreadableKeyByPlainCaseName(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	// Create a case with an unreadable KEY.json.
	caseDir := stagedDefectCase(t, root, "case-unreadable", 2)
	keyPath := filepath.Join(caseDir, KeyFile)
	if err := os.Chmod(keyPath, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(keyPath, 0o644)

	glob := caseDir
	out, benchDir := t.TempDir(), t.TempDir()
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: map[string]int{}, numDefects: 2}
	opts := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts.TotalRuns = 1 // first look only

	_, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}

	// Both arms must record the same plain case name, not "before/case-unreadable" or "after/case-unreadable".
	for _, arm := range []string{"before", "after"} {
		data, err := os.ReadFile(filepath.Join(out, arm, "aggregate.json"))
		if err != nil {
			t.Fatalf("read %s aggregate: %v", arm, err)
		}
		var agg Aggregate
		if err := json.Unmarshal(data, &agg); err != nil {
			t.Fatalf("parse %s aggregate: %v", arm, err)
		}
		for _, c := range agg.Cases {
			if c.Case != "case-unreadable" {
				t.Fatalf("%s arm case name = %q, want %q (the arm label belongs in the log only)", arm, c.Case, "case-unreadable")
			}
		}
	}
}

// TestStagedFirstLookDecidesAggregateRecordsCompletedRuns verifies that when the first look
// decides, the arm aggregate, its provenance and the history row state the repetitions that were
// completed for the reading (1), while the manifest keeps the planned total (3) so a resume
// still works.
func TestStagedFirstLookDecidesAggregateRecordsCompletedRuns(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseNames := []string{"case-a", "case-b"}
	glob := stagedCaseGlob(t, root, caseNames)
	out, benchDir := t.TempDir(), t.TempDir()

	// Before catches all; after catches none. The first look decides "worse".
	catchPlan := map[string]int{}
	for _, name := range caseNames {
		catchPlan[fmt.Sprintf("before/%s/1", name)] = 2
		catchPlan[fmt.Sprintf("after/%s/1", name)] = 0
	}
	agent := &stagedCatchingAgent{cost: 0.1, catchPlan: catchPlan, numDefects: 2}
	opts := stagedTestOpts(glob, out, benchDir, agent.Agent(t))
	opts.TotalRuns = 3

	result, code := StagedRun(opts)
	if code != 0 && code != ExitPartial {
		t.Fatalf("staged run exit %d", code)
	}
	if result.Decision != "worse" {
		t.Fatalf("decision = %s, want \"worse\"", result.Decision)
	}

	// The aggregate must record the completed runs (1), not the planned total (3).
	for _, arm := range []string{"before", "after"} {
		data, err := os.ReadFile(filepath.Join(out, arm, "aggregate.json"))
		if err != nil {
			t.Fatalf("read %s aggregate: %v", arm, err)
		}
		var agg Aggregate
		if err := json.Unmarshal(data, &agg); err != nil {
			t.Fatalf("parse %s aggregate: %v", arm, err)
		}
		if agg.Runs != 1 {
			t.Fatalf("%s arm aggregate runs = %d, want 1 (completed repetitions, not planned total)", arm, agg.Runs)
		}
		if agg.Provenance.Runs != 1 {
			t.Fatalf("%s arm provenance runs = %d, want 1", arm, agg.Provenance.Runs)
		}

		// The manifest must keep the planned total (3) so a resume still works.
		mdata, err := os.ReadFile(filepath.Join(out, arm, "manifest.json"))
		if err != nil {
			t.Fatalf("read %s manifest: %v", arm, err)
		}
		var m Manifest
		if err := json.Unmarshal(mdata, &m); err != nil {
			t.Fatalf("parse %s manifest: %v", arm, err)
		}
		if m.Runs != 3 {
			t.Fatalf("%s arm manifest runs = %d, want 3 (planned total for resume)", arm, m.Runs)
		}
	}
}

// A staged comparison orders its pairs by the durations of an earlier reading even when the case
// was rebuilt under a new content digest since that reading.
func TestStagedInterleavedOrderMatchesAnOlderDigest(t *testing.T) {
	pairs := []stagedPair{
		{caseName: "h12-gomicro-plan-delegate-notify-recovery-ba0a6b8f862e", run: 1},
		{caseName: "case-b", run: 1},
	}
	durations := map[string]float64{
		"h12-gomicro-plan-delegate-notify-recovery-16db4c762979": 5, // the earlier reading's digest
		"case-b": 30,
	}
	order := stagedInterleavedOrder(pairs, durations)
	got := make([]string, 0, len(pairs))
	for k := 0; k < len(order); k += 2 {
		got = append(got, pairs[order[k]/2].caseName)
	}
	want := []string{"case-b", "h12-gomicro-plan-delegate-notify-recovery-ba0a6b8f862e"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pair order = %v, want %v (the case matches its earlier reading under the older digest)", got, want)
	}
}

// A staged comparison with --durations logs how many of the selected cases have a duration, and
// says so when none does: the order hint is never silent.
func TestStagedDurationsLogsCoverage(t *testing.T) {
	pairs := []stagedPair{
		{caseName: "case-a", run: 1, before: stagedUnit{unit: unit{caseDir: "/cases/case-a"}}},
		{caseName: "case-b", run: 1, before: stagedUnit{unit: unit{caseDir: "/cases/case-b"}}},
		{caseName: "case-c", run: 1, before: stagedUnit{unit: unit{caseDir: "/cases/case-c"}}},
	}
	t.Run("some", func(t *testing.T) {
		dir := t.TempDir()
		writeDurationsAggregate(t, dir, durationResult("case-a", 1, 30, 5), durationResult("case-b", 1, 0, 5))
		var buf bytes.Buffer
		s := &stagedRun{
			opts:     StagedOptions{Options: Options{Durations: dir, Log: &buf}},
			allPairs: pairs,
		}
		s.scanKept()
		want := "durations: 2 of 3 selected cases have a duration\n"
		if buf.String() != want {
			t.Fatalf("log = %q, want %q", buf.String(), want)
		}
	})
	t.Run("none", func(t *testing.T) {
		dir := t.TempDir()
		writeDurationsAggregate(t, dir, durationResult("other", 1, 30, 5))
		var buf bytes.Buffer
		s := &stagedRun{
			opts:     StagedOptions{Options: Options{Durations: dir, Log: &buf}},
			allPairs: pairs,
		}
		s.scanKept()
		want := "durations: none of the 3 selected cases has a duration; the order stays as listed\n"
		if buf.String() != want {
			t.Fatalf("log = %q, want %q", buf.String(), want)
		}
	})
}
