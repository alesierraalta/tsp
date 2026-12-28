package bench

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The corpus digest must not depend on iteration order, and must change whenever the corpus
// changes: a renamed case, a renamed defect, a defect added, a defect removed.
func TestCorpusDigestIsStableAndSensitive(t *testing.T) {
	base := []CorpusCase{
		{Name: "case-a", Defects: []string{"D2", "D1"}},
		{Name: "case-b", Defects: []string{"D1"}},
	}
	reordered := []CorpusCase{
		{Name: "case-b", Defects: []string{"D1"}},
		{Name: "case-a", Defects: []string{"D1", "D2"}},
	}
	got := CorpusDigest(base, 1)
	if want := "sha256:24078e5b39423c52"; got != want {
		t.Fatalf("digest = %q, want %q", got, want)
	}
	if len(got) != len("sha256:")+16 || got[:len("sha256:")] != "sha256:" {
		t.Fatalf("digest %q is not sha256: plus 16 hex characters", got)
	}
	if CorpusDigest(reordered, 1) != got {
		t.Fatalf("case and defect order must not change the digest: %s != %s", CorpusDigest(reordered, 1), got)
	}
	for name, cases := range map[string][]CorpusCase{
		"changed defect id": {{Name: "case-a", Defects: []string{"D3", "D1"}}, {Name: "case-b", Defects: []string{"D1"}}},
		"changed case name": {{Name: "case-c", Defects: []string{"D2", "D1"}}, {Name: "case-b", Defects: []string{"D1"}}},
		"added defect":      {{Name: "case-a", Defects: []string{"D2", "D1"}}, {Name: "case-b", Defects: []string{"D1", "D2"}}},
		"removed defect":    {{Name: "case-a", Defects: []string{"D1"}}, {Name: "case-b", Defects: []string{"D1"}}},
	} {
		if CorpusDigest(cases, 1) == got {
			t.Errorf("%s must change the digest", name)
		}
	}
}

// A reading is comparable to another only when both measured the same thing: the same cases, asked the
// same way, run the same number of times. A digest that ignored the request or the run count let a
// three-run row with a tripled denominator sit beside one-run rows as though the series were
// like-for-like, which is what a review caught in the recorded history.
func TestCorpusDigestSeparatesDifferentMeasurements(t *testing.T) {
	plain := []CorpusCase{{Name: "case-a", Defects: []string{"D1"}}}
	asked := []CorpusCase{{Name: "case-a", Request: "the clamp behaviour", Defects: []string{"D1"}}}
	if CorpusDigest(plain, 1) == CorpusDigest(asked, 1) {
		t.Fatal("a case asked for a bounded request is a different measurement")
	}
	if CorpusDigest(plain, 1) == CorpusDigest(plain, 3) {
		t.Fatal("three runs triples the denominator, so it is a different measurement")
	}
	if CorpusDigest(asked, 3) == CorpusDigest(asked, 2) {
		t.Fatal("the run count must change the digest")
	}
	// The parts are length-prefixed. Joined with a bare separator, a name or an id that carries it
	// would impersonate two parts and two different corpora would hash to one value.
	one := []CorpusCase{{Name: "a:b", Defects: []string{"c"}}}
	two := []CorpusCase{{Name: "a", Defects: []string{"b:c"}}}
	if CorpusDigest(one, 1) == CorpusDigest(two, 1) {
		t.Fatalf("a separator inside a name or an id must not merge two corpora: %q", CorpusDigest(one, 1))
	}
}

// fakeCaseNamed writes the same shape of case as fakeCase under a chosen name: the ordering and
// concurrency assertions need cases whose names differ.
func fakeCaseNamed(t *testing.T, root, name string) string {
	t.Helper()
	caseDir := filepath.Join(root, name)
	fx := filepath.Join(caseDir, FixtureDir)
	for p, body := range map[string]string{
		"package.json":     `{"name":"fx","type":"module","scripts":{"test":"node --test"}}`,
		"src/a.mjs":        "export const add = (a, b) => a + b;\n",
		"tests/a.test.mjs": "import { test } from 'node:test';\nimport assert from 'node:assert/strict';\nimport { add } from '../src/a.mjs';\ntest('adds', () => assert.equal(add(1, 2), 3));\n",
	} {
		full := filepath.Join(fx, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	key := fmt.Sprintf(`{"id":%q,"language":"node","suite":"node --test","surface":"lib","defects":[{"id":"d1","file":"src/a.mjs","line":1,"class":"arith","keywords":["overflow"],"description":"x","trigger":{"input":"i","expected":"e","actual":"a"},"why_missed":"w"}]}`, name)
	if err := os.WriteFile(filepath.Join(caseDir, KeyFile), []byte(key), 0o644); err != nil {
		t.Fatal(err)
	}
	return caseDir
}

// setCaseRequest writes a bounded request into a case's sealed key, the way a corpus author would.
func setCaseRequest(t *testing.T, caseDir, value string) {
	t.Helper()
	path := filepath.Join(caseDir, KeyFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(string(raw), `"surface":`, `"request":`+value+`,"surface":`, 1)
	if patched == string(raw) {
		t.Fatal("the key shape moved: the request was never added")
	}
	if err := os.WriteFile(path, []byte(patched), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Every invocation sees its own case's request: it travels by value with the key, so two cases
// scheduled together cannot borrow each other's scope.
func TestRunHandsEachCaseItsOwnRequest(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	requests := map[string]string{"case-a": "src/a.mjs", "case-b": "src/b.mjs"}
	var globs []string
	for _, name := range []string{"case-a", "case-b"} {
		dir := fakeCaseNamed(t, root, name)
		setCaseRequest(t, dir, `"`+requests[name]+`"`)
		globs = append(globs, dir)
	}
	var mu sync.Mutex
	seen := map[string]string{}
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		mu.Lock()
		for _, name := range []string{"case-a", "case-b"} {
			if strings.Contains(ws, name) {
				seen[name] = key.RequestText()
			}
		}
		mu.Unlock()
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	agg, code := Run(Options{CasesGlob: strings.Join(globs, ","), Runs: 1, Workers: 2, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent})
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if len(agg.Cases) != len(requests) {
		t.Fatalf("%d cases in the aggregate, want %d", len(agg.Cases), len(requests))
	}
	for name, want := range requests {
		if got := seen[name]; got != want {
			t.Fatalf("%s ran with request %q, want %q (all: %v)", name, got, want, seen)
		}
	}
}

// The request changes what a run is asked to do, so it changes the measurement: the digest has to move
// with it. It did not, and the recorded history then held a reading with requests beside readings
// without them as though one series covered both.
func TestCorpusDigestMovesWithTheCaseRequest(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	digest := func(runs int) string {
		agg, code := Run(Options{CasesGlob: caseDir, Runs: runs, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent})
		if code != 0 {
			t.Fatalf("exit code %d", code)
		}
		return agg.Corpus
	}
	generic := digest(1)
	setCaseRequest(t, caseDir, `"src/a.mjs"`)
	if asked := digest(1); asked == generic {
		t.Fatalf("a case asked for a request is a different measurement, yet both digest to %q", generic)
	}
	// And the run count is part of the measurement too: three runs triple the denominator.
	if three := digest(3); three == digest(1) {
		t.Fatalf("three runs and one run digest to the same value: %q", three)
	}
}

// A reading has to be able to say whether the mode ran: the run records it per case, the aggregate
// counts it, and the summary prints it. A case that only found the defect reports no activation.
func TestRunReportsActivationPerCaseAndInTheAggregate(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	plans := map[string]string{
		"case-scoped": "Light: a · touches cli\n\n" + plan("", ""),
		"case-plain":  plan("", ""),
	}
	var globs []string
	for _, name := range []string{"case-scoped", "case-plain"} {
		globs = append(globs, fakeCaseNamed(t, root, name))
	}
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		for name, doc := range plans {
			if strings.Contains(ws, name) {
				writePlan(t, ws, doc)
			}
		}
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	agg, code := Run(Options{CasesGlob: strings.Join(globs, ","), Runs: 1, Workers: 2, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent})
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if len(agg.Cases) != len(plans) {
		t.Fatalf("%d cases in the aggregate, want %d", len(agg.Cases), len(plans))
	}
	if agg.LightActivated != 1 {
		t.Fatalf("aggregate activation = %d, want 1", agg.LightActivated)
	}
	for _, c := range agg.Cases {
		if want := c.Case == "case-scoped"; c.LightActivated != want {
			t.Fatalf("%s activation = %v, want %v", c.Case, c.LightActivated, want)
		}
	}
	if summary := Summary(agg); !strings.Contains(summary, "light runs: 1") {
		t.Fatalf("the summary must report the count:\n%s", summary)
	}
}

// A run keeps the agent's last answer in its record: a defect the run named there but never pinned is a
// miss the diagnosis can only see through it.
func TestRunRecordsTheFinalMessageAndWhyDefectsWereMissed(t *testing.T) {
	requireNodeAndGit(t)
	caseGlob := fakeCaseNamed(t, t.TempDir(), "case-final")
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "  the parser drops the comma  ", Turns: 1}, nil
	}
	out := t.TempDir()
	agg, code := Run(Options{CasesGlob: caseGlob, Runs: 1, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: out, BenchDir: t.TempDir(), Agent: agent})
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if got := agg.Cases[0].FinalMessage; got != "the parser drops the comma" {
		t.Fatalf("final message = %q", got)
	}
	data, err := os.ReadFile(filepath.Join(out, "case-final", "1", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored Result
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.FinalMessage != "the parser drops the comma" {
		t.Fatalf("result.json final message = %q", stored.FinalMessage)
	}
	if !reflect.DeepEqual(stored.Misses, agg.Cases[0].Misses) || len(stored.Misses) != stored.Total-stored.Caught {
		t.Fatalf("misses = %+v, want one per uncaught defect (total %d, caught %d)", stored.Misses, stored.Total, stored.Caught)
	}
}

// agent.log keeps only the tail of the stream, which lost every run's exploration phase: the hard-suite audit
// could not say where a run's turns went. The whole stream is kept beside the result, compressed.
func TestRunKeepsTheWholeAgentTranscript(t *testing.T) {
	requireNodeAndGit(t)
	caseGlob := fakeCaseNamed(t, t.TempDir(), "case-trace")
	stream := strings.Repeat(`{"type":"turn_end","note":"early exploration"}`+"\n", 4000) + `{"type":"agent_end"}` + "\n"
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		writePlan(t, ws, plan("", ""))
		return AgentResult{Result: "done", Turns: 1, Raw: tail(stream, 1024), Transcript: []byte(stream)}, nil
	}
	out := t.TempDir()
	if _, code := Run(Options{CasesGlob: caseGlob, Runs: 1, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: out, BenchDir: t.TempDir(), Agent: agent}); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	f, err := os.Open(filepath.Join(out, "case-trace", "1", "transcript-1.jsonl.gz"))
	if err != nil {
		t.Fatalf("the run kept no transcript: %v", err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != stream {
		t.Fatalf("transcript holds %d bytes, want the whole %d-byte stream", len(got), len(stream))
	}
}

// The prompt is the whole instruction a run gets: a case without a request receives exactly the prompt
// the bench has always sent, and a case with one names it without deciding the mode, which is the
// skill's call and the thing a reading measures.
func TestAgentPromptCarriesTheRequestOnlyWhenThereIsOne(t *testing.T) {
	if got := agentPrompt(Key{}, Options{}); got != Prompt {
		t.Fatalf("a generic case got %q, want exactly %q", got, Prompt)
	}
	request := "src/slug.js"
	got := agentPrompt(Key{Request: &request}, Options{})
	if !strings.HasPrefix(got, Prompt) {
		t.Fatalf("the prompt must stay the instruction: %q", got)
	}
	if !strings.Contains(got, request) {
		t.Fatalf("the request must reach the prompt: %q", got)
	}
	for _, word := range []string{"Light", "scoped", "blast radius"} {
		if strings.Contains(got, word) {
			t.Fatalf("the framing must not decide the mode: %q appears in %q", word, got)
		}
	}
}

// A later round's follow-up comes last, after the case's request, and an empty follow-up leaves the prompt byte
// for byte, so a one-pass run is told exactly what it always was.
func TestAgentPromptAppendsTheFollowupLast(t *testing.T) {
	request := "src/slug.js"
	plain := agentPrompt(Key{Request: &request}, Options{})
	if got := agentPrompt(Key{Request: &request}, Options{Followup: ""}); got != plain {
		t.Fatalf("an empty follow-up changed the prompt: %q, want %q", got, plain)
	}
	followup := "Earlier rounds left these tests failing"
	if got := agentPrompt(Key{Request: &request}, Options{Followup: followup}); got != plain+"\n\n"+followup {
		t.Fatalf("follow-up prompt = %q, want the plain prompt, a blank line and the follow-up", got)
	}
}

// A reading may give every arm one explicit instruction instead of the bare prompt, so a bare agent that
// only reruns the suite is compared with one that was asked to hunt defects too. The override replaces the
// instruction, keeps the case's request, and is recorded in the provenance so readings with different
// prompts are never compared as one.
func TestAgentPromptOverrideReplacesTheInstructionAndIsRecorded(t *testing.T) {
	custom := "find the defects and pin each with a failing test"
	if got := agentPrompt(Key{}, Options{Prompt: custom}); got != custom {
		t.Fatalf("override got %q, want exactly %q", got, custom)
	}
	request := "src/slug.js"
	if got := agentPrompt(Key{Request: &request}, Options{Prompt: custom}); got != custom+"\n\nTest request: "+request {
		t.Fatalf("override with a request got %q", got)
	}
	if p := provenanceForRun(Options{Prompt: custom}, "c", 1); p.Prompt != custom {
		t.Fatalf("provenance prompt = %q, want %q", p.Prompt, custom)
	}
	if p := provenanceForRun(Options{}, "c", 1); p.Prompt != "" {
		t.Fatalf("the default prompt must leave provenance unchanged, got %q", p.Prompt)
	}
}

// Both runners send the same framing, so a reading never depends on which one ran it. The fake CLIs
// record their arguments: the request has to arrive as the -p value of each.
func TestBothRunnersSendTheSameRequestFraming(t *testing.T) {
	bin := t.TempDir()
	for _, runner := range []string{"pi", "claude"} {
		record := filepath.Join(bin, runner+".argv")
		script := "#!/bin/sh\nprintf '%s\\036' \"$@\" > " + record + "\nexit 3\n"
		if err := os.WriteFile(filepath.Join(bin, runner), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	request := "src/slug.js"
	key := Key{Request: &request}
	ws := t.TempDir()
	// Both fake CLIs exit non-zero, which is fine: what this checks is what they were told.
	if _, err := piAgent(context.Background(), ws, key, Options{}); err == nil {
		t.Fatal("the fake pi exits non-zero, so the run reports it")
	}
	if _, err := claudeAgent(context.Background(), ws, key, Options{MaxTurns: 1}); err == nil {
		t.Fatal("the fake claude exits non-zero, so the run reports it")
	}
	want := agentPrompt(key, Options{})
	for _, runner := range []string{"pi", "claude"} {
		raw, err := os.ReadFile(filepath.Join(bin, runner+".argv"))
		if err != nil {
			t.Fatalf("%s never ran: %v", runner, err)
		}
		args := strings.Split(strings.TrimSuffix(string(raw), "\x1e"), "\x1e")
		got := ""
		for i, a := range args {
			if a == "-p" && i+1 < len(args) {
				got = args[i+1]
				break
			}
		}
		if got != want {
			t.Fatalf("%s sent %q, want %q", runner, got, want)
		}
	}
}

// A run told to use workers must reach the pool: a sequential loop produces the same aggregate as
// a concurrent one, so nothing else in this file can see whether the flag does anything.
func TestRunRunsCasesSideBySideWithWorkers(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	var globs []string
	for _, name := range []string{"case-a", "case-b", "case-c"} {
		globs = append(globs, fakeCaseNamed(t, root, name))
	}
	var mu sync.Mutex
	live, peak := 0, 0
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		mu.Lock()
		live++
		if live > peak {
			peak = live
		}
		mu.Unlock()
		// Hold the slot so two cases can be inside at once. However slow this is, a sequential run
		// can never report a peak above one.
		time.Sleep(200 * time.Millisecond)
		mu.Lock()
		live--
		mu.Unlock()
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	agg, code := Run(Options{CasesGlob: strings.Join(globs, ","), Runs: 1, Workers: 3, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent})
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if len(agg.Cases) != 3 {
		t.Fatalf("%d cases in the aggregate, want 3", len(agg.Cases))
	}
	if peak < 2 {
		t.Fatalf("Workers 3 ran at most %d case(s) at once: --concurrency never reaches the pool", peak)
	}
	if peak > 3 {
		t.Fatalf("%d cases ran at once, want at most 3", peak)
	}
}

// Whatever finishes first, the aggregate must stay in case order: a report that reorders itself
// when the machine is busy is not the same report.
func TestRunKeepsCaseOrderWhateverFinishesFirst(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	names := []string{"case-a", "case-b", "case-c"}
	var globs []string
	for _, name := range names {
		globs = append(globs, fakeCaseNamed(t, root, name))
	}
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		for i, name := range names {
			if strings.Contains(ws, name) {
				// The first case is the slowest, so completion order is the reverse of case order.
				time.Sleep(time.Duration(len(names)-i) * 150 * time.Millisecond)
			}
		}
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	agg, code := Run(Options{CasesGlob: strings.Join(globs, ","), Runs: 2, Workers: 3, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent})
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if want := len(names) * 2; len(agg.Cases) != want {
		t.Fatalf("%d cases in the aggregate, want %d", len(agg.Cases), want)
	}
	i := 0
	for _, name := range names {
		for run := 1; run <= 2; run++ {
			if got := agg.Cases[i]; got.Case != name || got.Run != run {
				t.Fatalf("aggregate[%d] = %s #%d, want %s #%d: the order followed completion", i, got.Case, got.Run, name, run)
			}
			i++
		}
	}
}

// The ceiling stops launching work once it is crossed while the units already in flight finish,
// which is why the total can land just past the ceiling.
func TestRunCostCeilingStopsLaunchingMoreCases(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	var globs []string
	for _, name := range []string{"case-a", "case-b", "case-c", "case-d"} {
		globs = append(globs, fakeCaseNamed(t, root, name))
	}
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		time.Sleep(150 * time.Millisecond)
		return AgentResult{Result: "nothing found", CostUSD: 1.00, Turns: 2}, nil
	}
	agg, code := Run(Options{CasesGlob: strings.Join(globs, ","), Runs: 1, Workers: 2, MaxCostUSD: 1.00, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent})
	if code != ExitCostCeiling {
		t.Fatalf("exit code %d, want %d", code, ExitCostCeiling)
	}
	if !agg.CostCeilingHit {
		t.Fatal("the aggregate must record that the ceiling was hit")
	}
	if len(agg.Cases) != 2 {
		t.Fatalf("%d cases ran, want the 2 that were already in flight", len(agg.Cases))
	}
	if agg.CostUSD < 1.00 {
		t.Fatalf("cost %v, want the in-flight units counted past the ceiling", agg.CostUSD)
	}
}

// syncBuffer is a log sink safe to read while the run is still writing to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A run must say what finished while it is still running: the aggregate is ordered by case, but the
// log is progress, and silence until the end hides a corpus that stalled on its first case.
func TestRunLogsEachCaseAsItFinishes(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	var globs []string
	for _, name := range []string{"case-a", "case-b", "case-c"} {
		globs = append(globs, fakeCaseNamed(t, root, name))
	}
	release := make(chan struct{})
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		if strings.Contains(ws, "case-c") {
			// Hold the last case open until the test has seen the other two lines.
			<-release
		}
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	log := &syncBuffer{}
	done := make(chan Aggregate, 1)
	go func() {
		agg, _ := Run(Options{CasesGlob: strings.Join(globs, ","), Runs: 1, Workers: 3, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent, Log: log})
		done <- agg
	}()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if seen := log.String(); strings.Contains(seen, "case-a") && strings.Contains(seen, "case-b") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	seen := log.String()
	close(release)
	agg := <-done
	for _, name := range []string{"case-a", "case-b"} {
		if !strings.Contains(seen, name) {
			t.Fatalf("the log said nothing about %s while it had already finished; it was:\n%s", name, seen)
		}
	}
	if len(agg.Cases) != 3 {
		t.Fatalf("%d cases in the aggregate, want 3", len(agg.Cases))
	}
}

// A run sums the tokens of every attempt into its result and every result into the aggregate, with the share of
// the prompt the cache served; a runner that reports no tokens writes no token fields, so "not recorded" never
// reads as zero.
func TestRunRecordsTokensAndCacheHitRate(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCase(t)
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2, Tokens: Tokens{Recorded: true, Input: 300, Output: 10, CacheRead: 100, CacheWrite: 5, Reasoning: 1}}, nil
	}
	out := t.TempDir()
	agg, _ := Run(Options{CasesGlob: caseDir, Runs: 2, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: out, BenchDir: t.TempDir(), Agent: agent})
	if agg.Tokens != (Tokens{Recorded: true, Input: 600, Output: 20, CacheRead: 200, CacheWrite: 10, Reasoning: 2}) || agg.CacheHitRate == nil || *agg.CacheHitRate != 200.0/810 {
		t.Fatalf("aggregate tokens = %+v, hit rate %v", agg.Tokens, agg.CacheHitRate)
	}
	if agg.TokensRecorded != 2 {
		t.Fatalf("usage recorded for %d runs, want the 2 case-runs", agg.TokensRecorded)
	}
	for _, c := range agg.Cases {
		if c.Tokens != (Tokens{Recorded: true, Input: 300, Output: 10, CacheRead: 100, CacheWrite: 5, Reasoning: 1}) {
			t.Fatalf("run %d tokens = %+v", c.Run, c.Tokens)
		}
	}
	data, err := os.ReadFile(filepath.Join(out, "aggregate.json"))
	if err != nil {
		t.Fatal(err)
	}
	rateJSON := strconv.FormatFloat(200.0/810, 'g', -1, 64)
	if !strings.Contains(string(data), `"cache_hit_rate": `+rateJSON) || !strings.Contains(string(data), `"cache_read": 200`) || !strings.Contains(string(data), `"tokens_recorded": 2`) {
		t.Fatalf("aggregate.json lacks the token fields:\n%s", data)
	}
	summary, err := os.ReadFile(filepath.Join(out, "summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(summary), "cache hit rate: 0.247") || !strings.Contains(string(summary), "recorded: 2/2 runs") {
		t.Fatalf("summary lacks the token reading:\n%s", summary)
	}

	silent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	out = t.TempDir()
	Run(Options{CasesGlob: caseDir, Runs: 1, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: out, BenchDir: t.TempDir(), Agent: silent})
	data, err = os.ReadFile(filepath.Join(out, "aggregate.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"tokens"`) || strings.Contains(string(data), `"cache_hit_rate"`) {
		t.Fatalf("a runner without token usage wrote token fields:\n%s", data)
	}
	if !strings.Contains(string(data), `"tokens_recorded": 0`) {
		t.Fatalf("aggregate.json must say how many runs recorded usage:\n%s", data)
	}
	summary, err = os.ReadFile(filepath.Join(out, "summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(summary), "## Tokens\n\nnot recorded") {
		t.Fatalf("summary must say usage was not recorded:\n%s", summary)
	}
}

// When only some runs report usage, the aggregate says how many did and never presents the partial
// sum as a total: the hit rate is read over the runs that recorded, with the count beside it.
func TestRunReportsPartialTokenRecording(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCase(t)
	calls := 0
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		calls++
		if calls == 1 {
			return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2, Tokens: Tokens{Recorded: true, Input: 300, CacheRead: 100}}, nil
		}
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	out := t.TempDir()
	agg, _ := Run(Options{CasesGlob: caseDir, Runs: 2, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: out, BenchDir: t.TempDir(), Agent: agent})
	if agg.TokensRecorded != 1 || agg.Tokens != (Tokens{Recorded: true, Input: 300, CacheRead: 100}) {
		t.Fatalf("tokens = %+v recorded %d, want only the run that reported usage", agg.Tokens, agg.TokensRecorded)
	}
	if agg.CacheHitRate == nil || *agg.CacheHitRate != 100.0/400 {
		t.Fatalf("hit rate = %v, want the rate over the recorded run only", agg.CacheHitRate)
	}
	summary, err := os.ReadFile(filepath.Join(out, "summary.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(summary), "recorded: 1/2 runs") {
		t.Fatalf("summary must say how many runs recorded usage:\n%s", summary)
	}
}

// A run records the corpus it measured in the aggregate and in its history row, so a number
// whose corpus changed under it cannot read as comparable.
func TestRunRecordsCorpusInHistory(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns node and git")
	}
	caseDir := fakeCase(t)
	benchDir := t.TempDir()
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		return AgentResult{Result: "nothing found", CostUSD: 0.1, Turns: 3}, nil
	}
	agg, _ := Run(Options{CasesGlob: caseDir, Runs: 1, Timeout: time.Minute, SuiteTimeout: time.Minute, Out: t.TempDir(), BenchDir: benchDir, Agent: agent})
	want := "sha256:1151e18c0107a49d" // case-01 with its single defect d1, no request, one run
	if agg.Corpus != want {
		t.Fatalf("aggregate corpus = %q, want %q", agg.Corpus, want)
	}
	data, err := os.ReadFile(filepath.Join(benchDir, "history.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var row HistoryEntry
	if err := json.Unmarshal(data, &row); err != nil {
		t.Fatal(err)
	}
	if row.Corpus != want {
		t.Fatalf("history row corpus = %q, want %q", row.Corpus, want)
	}
}

// A run whose record cannot be written must say so: the numbers exist and nothing persisted them, which is a
// failure a reader has to see rather than a run that looks recorded.
func TestRunReportsTheRecordItCouldNotWrite(t *testing.T) {
	requireNodeAndGit(t)
	root := t.TempDir()
	caseDir := fakeCaseNamed(t, root, "case-a")

	for _, artifact := range []string{"aggregate.json", "summary.md"} {
		t.Run(artifact, func(t *testing.T) {
			out := t.TempDir()
			// A directory where the file has to go: this write fails and nothing else in the run does.
			if err := os.MkdirAll(filepath.Join(out, artifact), 0o755); err != nil {
				t.Fatal(err)
			}
			var log strings.Builder
			agg, code := Run(Options{CasesGlob: caseDir, Runs: 1, DryRun: true, Out: out,
				BenchDir: t.TempDir(), SuiteTimeout: time.Minute, Log: &log})
			if code != ExitArtifact {
				t.Fatalf("code = %d, want %d: the %s was not written", code, ExitArtifact, artifact)
			}
			if !strings.Contains(log.String(), artifact) {
				t.Fatalf("the log does not name %s: %q", artifact, log.String())
			}
			if agg.Out != out {
				t.Fatalf("the numbers walked away with the failure: %+v", agg)
			}
		})
	}
}

// The history row is the measurement's own record: a run that cannot append it must not exit as recorded.
// A dry run records nothing, so this one runs for real with an agent that does nothing.
func TestRunReportsAHistoryRowItCouldNotAppend(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-a")
	benchDir := t.TempDir()
	// A directory where the jsonl file has to go: appending the row fails.
	if err := os.MkdirAll(filepath.Join(benchDir, "history.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		return AgentResult{Result: "nothing found", CostUSD: 0.01, Turns: 2}, nil
	}
	var log strings.Builder
	_, code := Run(Options{CasesGlob: caseDir, Runs: 1, Out: t.TempDir(), Agent: agent,
		BenchDir: benchDir, Timeout: time.Minute, SuiteTimeout: time.Minute, Log: &log})
	if code != ExitArtifact {
		t.Fatalf("code = %d, want %d: the history row was not written", code, ExitArtifact)
	}
	if !strings.Contains(log.String(), "history") {
		t.Fatalf("the log does not name the history: %q", log.String())
	}
}

// The per-case result is the evidence the aggregate reads: a case whose record cannot be written is reported
// as failed rather than counted from a file that is not there.
func TestACaseWhoseResultCannotBeWrittenIsReportedFailed(t *testing.T) {
	out := t.TempDir()
	res := Result{Case: "case-a", Run: 1, Total: 2, Workspace: filepath.Join(out, "case-a", "1", "ws")}
	if err := os.MkdirAll(filepath.Join(out, "case-a", "1", "result.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := finish(res, Options{Out: out, Log: io.Discard}, false)
	if !got.Failed || !strings.Contains(got.FailReason, "result.json") {
		t.Fatalf("finish = %+v, want the case failed with the reason naming result.json", got)
	}
}

// The note about a plan that could not be kept has to be in the file: one appended after the result was
// persisted is a note nobody reads.
func TestTheNoteAboutAnUnkeptPlanReachesTheResultFile(t *testing.T) {
	out := t.TempDir()
	ws := filepath.Join(out, "case-a", "1", "ws")
	if err := os.MkdirAll(filepath.Join(ws, filepath.Dir(PlanPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, PlanPath), []byte("## Findings\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A directory where the kept plan has to go: the copy fails and the case keeps working.
	dir := filepath.Join(out, "case-a", "1")
	if err := os.MkdirAll(filepath.Join(dir, "test-plan.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := finish(Result{Case: "case-a", Run: 1, Total: 2, Workspace: ws}, Options{Out: out, Log: io.Discard}, false)
	if len(got.Notes) == 0 {
		t.Fatal("finish dropped the note about the plan it could not keep")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved Result
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Notes) == 0 {
		t.Fatalf("result.json carries no note about the plan it could not keep:\n%s", raw)
	}
}

func TestSummaryRendersCleanControlCells(t *testing.T) {
	got := Summary(Aggregate{Cases: []Result{{Case: "clean", Control: true}}})
	// This control recorded no plan and its tests were never run, so it measured nothing: the cells say so
	// instead of borrowing the word a control earns only when a plan reported no finding.
	if !strings.Contains(got, "| clean | no plan | no plan | not checked |") || !strings.Contains(got, "| - |") {
		t.Fatalf("summary = %s, want the abstention named in the reported, pinned and caught cells", got)
	}
	if strings.Contains(got, "| clean | 0/0") {
		t.Fatalf("summary renders a clean control as a fraction: %s", got)
	}
}

func TestSummaryNamesDefectRunAndUniqueUnitsAndPending(t *testing.T) {
	agg := Aggregate{Cases: []Result{
		{Case: "case-a", Run: 1, Total: 1, Found: 1, Defects: []DefectResult{{ID: "D1", Found: true}}, FindingRows: 1, PendingAdjudication: 1},
		{Case: "case-a", Run: 2, Total: 1, Found: 1, Defects: []DefectResult{{ID: "D1", Found: true}}, FindingRows: 1, PendingAdjudication: 1},
	}}
	finalizeAggregate(&agg)
	got := Summary(agg)
	for _, want := range []string{
		"reported (defect-runs): 2/2",
		"reported (unique defects): 1/1",
		"precision: none (0 adjudicated, 2 pending)",
		"inconclusive: 2",
		"controls: 0",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "precision: 0.00") {
		t.Fatalf("pending precision must be none, not 0.00:\n%s", got)
	}
}

// A clean control that reports nothing has proved nothing unless it did the work: the instruction names
// the plan artifact, and forbids inventing a defect to justify the run.
func TestControlPromptAsksForThePlanAndForbidsInvention(t *testing.T) {
	prompt := agentPrompt(Key{Control: ControlClean}, Options{})
	if !strings.Contains(prompt, "at docs/testing/test-plan.md") || !strings.Contains(prompt, "do not invent a defect") {
		t.Fatalf("control prompt = %q, want the plan demand and the no-invention rule", prompt)
	}
	if other := agentPrompt(Key{}, Options{}); strings.Contains(other, "do not invent a defect") {
		t.Fatalf("a defective case got the control instruction: %q", other)
	}
}

func TestRunAgentInCanceledBeforeAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	called := false
	opts := Options{
		Context: ctx,
		Timeout: time.Second,
		Retries: 1,
		Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
			called = true
			return AgentResult{}, nil
		},
	}
	var res Result
	_, nextAttempt := runAgentIn(t.TempDir(), t.TempDir(), Key{}, opts, opts, &res, 1)
	if called {
		t.Fatal("agent must not be invoked when parent context is already canceled")
	}
	if !res.Failed {
		t.Fatal("expected res.Failed = true when canceled before attempt")
	}
	if !strings.Contains(res.FailReason, "canceled") {
		t.Fatalf("expected FailReason to mention canceled, got %q", res.FailReason)
	}
	if nextAttempt != 1 {
		t.Fatalf("expected nextAttempt = 1 when no attempt ran, got %d", nextAttempt)
	}
}

func TestRunAgentInCancelableRetryDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	opts := Options{
		Context:    ctx,
		Timeout:    time.Second,
		Retries:    2,
		RetryDelay: 10 * time.Second,
		Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
			calls++
			cancel()
			return AgentResult{IsError: true, ErrorText: "transient"}, nil
		},
	}
	start := time.Now()
	var res Result
	_, _ = runAgentIn(t.TempDir(), t.TempDir(), Key{}, opts, opts, &res, 1)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("retry delay was not canceled promptly: took %s", elapsed)
	}
	if calls != 1 {
		t.Fatalf("expected 1 attempt before cancellation, got %d", calls)
	}
	if !res.Failed {
		t.Fatal("expected res.Failed = true")
	}
}
