package bench

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/buildinfo"
)

// The runs column was added to the aggregate after readings had already been recorded, so an older
// aggregate.json carries no runs field at all and unmarshals to the zero value. Rescore copies the field
// through rather than guessing one: a recorded 3 stays 3, and an absent count stays 0, which is the
// honest "this aggregate never recorded a run count" that no reading can be compared on. This test pins
// behavior that already held before the doc comments named it.
func TestRescoreKeepsRounds(t *testing.T) {
	caseDir, key := shellCase(t)
	name := filepath.Base(caseDir)
	key.Language = "node"
	for i := range key.Defects {
		key.Defects[i].Keywords = []string{key.Defects[i].ID}
	}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	results := t.TempDir()
	rounds := []RoundResult{{Round: 1, Caught: 1, BrokenTests: 2, Witnesses: []string{"witness"}}, {Round: 2, Caught: 2, BrokenTests: 3}}
	original := Aggregate{Cases: []Result{{Case: name, Run: 1, Total: len(key.Defects), Rounds: rounds}, {Case: "invalid", Invalid: true, Rounds: rounds}, {Case: "failed", Failed: true, Rounds: rounds}}}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), original); err != nil {
		t.Fatal(err)
	}
	got, err := Rescore(results, func(string) (string, error) { return caseDir, nil }, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got.CaughtByRound) != "[1 2]" || fmt.Sprint(got.BrokenByRound) != "[2 3]" {
		t.Fatalf("rescored round totals = %v / %v", got.CaughtByRound, got.BrokenByRound)
	}
	for i, c := range got.Cases {
		if fmt.Sprintf("%#v", c.Rounds) != fmt.Sprintf("%#v", original.Cases[i].Rounds) {
			t.Fatalf("case %d rounds changed: %+v", i, c.Rounds)
		}
	}
}

func TestRescoreCarriesTheRunCountItWasGiven(t *testing.T) {
	results := t.TempDir()
	// No cases: the aggregate's own fields are what this test reads, and a lookup that must never run
	// fails loudly if rescoring starts reaching for a case directory it was not given.
	noLookup := func(name string) (string, error) { return "", fmt.Errorf("unexpected case lookup: %s", name) }

	writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 3})
	agg, err := Rescore(results, noLookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if agg.Runs != 3 {
		t.Fatalf("rescored runs = %d, want the 3 the source aggregate recorded", agg.Runs)
	}

	// The same measurement written before the column existed: no runs field, so the count is unknown.
	legacy := `{"ts":"t1","model":"m","cases":[],"defects":0,"found":0,"caught":0}`
	if err := os.WriteFile(filepath.Join(results, "aggregate.json"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	agg, err = Rescore(results, noLookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if agg.Runs != 0 {
		t.Fatalf("rescored runs = %d, want 0 rather than a guessed 1: the aggregate never recorded one", agg.Runs)
	}
}

func TestRescoreRebuildsCurrentProvenanceFromTheOriginal(t *testing.T) {
	results := t.TempDir()
	original := Provenance{
		MetricsVersion: 1, Scorer: "old-scorer", Model: "model", Runner: RunnerPi,
		SkillVersion: "skill", Corpus: "sha256:corpus", Cases: 2, Runs: 3,
		AgentConfig: ConfigBench, Environment: "linux/amd64",
	}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{
		TS: "t0", Model: original.Model, SkillVersion: original.SkillVersion, Corpus: original.Corpus,
		Runs: original.Runs, Provenance: original,
	}); err != nil {
		t.Fatal(err)
	}
	agg, err := Rescore(results, func(name string) (string, error) {
		return "", fmt.Errorf("unexpected case lookup: %s", name)
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	p := agg.Provenance
	if p.Model != original.Model || p.Runner != original.Runner || p.SkillVersion != original.SkillVersion || p.Corpus != original.Corpus || p.Cases != original.Cases || p.Runs != original.Runs {
		t.Fatalf("rescore changed original provenance fields: %+v", p)
	}
	if p.Scorer != buildinfo.Revision() || p.MetricsVersion != MetricsVersion {
		t.Fatalf("rescore current provenance = %+v", p)
	}
	modern := agg
	modern.TS = "t1"
	modern.Out = filepath.Join(t.TempDir(), "modern")
	if _, err := Compare(
		writeAggregate(t, filepath.Join(t.TempDir(), "rescored"), agg),
		writeAggregate(t, filepath.Join(t.TempDir(), "modern"), modern),
	); err != nil {
		t.Fatalf("a version 1 aggregate rescored under current rules must compare with version 2: %v", err)
	}
}

func TestRescoreFinalizesTheSameUniqueAndAdjudicationMetrics(t *testing.T) {
	if testing.Short() {
		t.Skip("runs sh")
	}
	caseDir, key := shellCase(t)
	caseName := filepath.Base(caseDir)
	key.Language = "node"
	key.Defects[0].Keywords = []string{"D1"}
	key.Defects[1].Keywords = []string{"D2"}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	results := t.TempDir()
	findings := "| F1 | src.txt:1 D1 | M | yes | E1 | open | me | - | - |\n"
	ledger := "| E1 | c | cmd | i | o | m | r | observado |\n"
	for run := 1; run <= 2; run++ {
		dir := filepath.Join(results, caseName, fmt.Sprint(run))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "test-plan.md"), []byte(plan(findings, ledger)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catch := CatchResult{Checked: true, Caught: map[string]bool{"D1": true, "D2": false}}
	cases := []Result{
		{Case: caseName, Run: 1, Total: len(key.Defects), Found: 1, Caught: 1, Defects: []DefectResult{{ID: "D1", Found: true}, {ID: "D2"}}, FindingRows: 1, PendingAdjudication: 1, Catch: catch, CostUSD: 0.1},
		{Case: caseName, Run: 2, Total: len(key.Defects), Found: 1, Caught: 1, Defects: []DefectResult{{ID: "D1", Found: true}, {ID: "D2"}}, FindingRows: 1, PendingAdjudication: 1, Catch: catch, CostUSD: 0.2},
	}
	want := Aggregate{Cases: cases, Runs: 2}
	finalizeAggregate(&want)
	if err := writeJSON(filepath.Join(results, "aggregate.json"), want); err != nil {
		t.Fatal(err)
	}
	got, err := Rescore(results, func(name string) (string, error) {
		if name != caseName {
			t.Fatalf("lookup case = %q, want %q", name, caseName)
		}
		return caseDir, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got.UniqueDefects != want.UniqueDefects || got.UniqueFound != want.UniqueFound || got.UniqueConfirmed != want.UniqueConfirmed || got.UniqueCaught != want.UniqueCaught || got.DefectRuns != want.DefectRuns || got.PendingAdjudication != want.PendingAdjudication {
		t.Fatalf("rescored unique metrics = %+v, want %+v", got, want)
	}
	if got.Precision != nil || want.Precision != nil || got.AdjudicationComplete != want.AdjudicationComplete || got.Inconclusive != want.Inconclusive {
		t.Fatalf("rescored adjudication metrics = precision %v/%v complete %v/%v pending %d/%d inconclusive %d/%d", got.Precision, want.Precision, got.AdjudicationComplete, want.AdjudicationComplete, got.PendingAdjudication, want.PendingAdjudication, got.Inconclusive, want.Inconclusive)
	}
}

// Rescore re-reads each case's kept plan and workspace with the current rules; a case whose
// workspace was removed keeps the catch it had.
func TestRescore(t *testing.T) {
	if testing.Short() {
		t.Skip("runs sh")
	}
	caseDir, key := shellCase(t)
	casesRoot := filepath.Dir(caseDir)
	results := t.TempDir()
	// Case with a kept workspace: the old aggregate said nothing was caught; the tests catch D1.
	ws := filepath.Join(results, filepath.Base(caseDir), "1", "ws")
	if err := copyTree(filepath.Join(caseDir, FixtureDir), ws); err != nil {
		t.Fatal(err)
	}
	initWorkspace(t, ws)
	_ = os.MkdirAll(filepath.Join(ws, "tests"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, "tests", "d1.sh"), []byte("grep -q D1=ok src.txt\n"), 0o644)
	writePlan(t, ws, plan("| F1 | src.txt:1 x | M | yes | E1 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observado |\n"))
	_ = os.WriteFile(filepath.Join(results, filepath.Base(caseDir), "1", "test-plan.md"), []byte("stale"), 0o644)
	old := Result{Case: filepath.Base(caseDir), Run: 1, Total: 2, Found: 0, Caught: 0, CostUSD: 0.5, Turns: 7, Tokens: Tokens{Input: 40, CacheRead: 10}, Workspace: ws}
	// Case without a workspace: only its kept plan remains; the catch is carried over.
	gone := Result{Case: "gone", Run: 1, Total: 1, Found: 1, Caught: 1, PlanFound: true, CostUSD: 0.2, Tokens: Tokens{Input: 20}, Catch: CatchResult{Checked: true, Caught: map[string]bool{"D1": true}}}
	_ = os.MkdirAll(filepath.Join(results, "gone", "1"), 0o755)
	// The gone case's retained plan declares a scoped run, so rescoring has to recalculate activation
	// from the plan alone, exactly as it recalculates the rest of the score.
	_ = os.WriteFile(filepath.Join(results, "gone", "1", "test-plan.md"), []byte("Light: a · touches cli\n\n"+plan("| F1 | src.txt:1 x | M | yes | E1 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observado |\n")), 0o644)
	writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Cases: []Result{old, gone}, Defects: 3, Found: 1, Caught: 1, CostUSD: 0.7})
	goneDir := filepath.Join(t.TempDir(), "gone")
	_ = os.MkdirAll(filepath.Join(goneDir, FixtureDir), 0o755)
	_ = os.WriteFile(filepath.Join(goneDir, KeyFile), []byte(`{"id":"gone","language":"node","suite":"sh run-tests.sh","defects":[{"id":"D1","file":"src.txt","line":1,"keywords":["x"]}]}`), 0o644)
	_ = os.WriteFile(filepath.Join(caseDir, KeyFile), []byte(`{"id":"fake","language":"node","suite":"sh run-tests.sh","defects":[{"id":"D1","file":"src.txt","line":1,"keywords":["x"]},{"id":"D2","file":"src.txt","line":40,"keywords":["yyy"]}]}`), 0o644)
	dirs := map[string]string{filepath.Base(caseDir): caseDir, "gone": goneDir}
	lookup := func(name string) (string, error) { return dirs[name], nil }
	_ = key

	agg, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if agg.Found != 2 || agg.Caught != 2 || agg.Defects != 3 || agg.CostUSD != 0.7 {
		t.Fatalf("aggregate: found %d caught %d defects %d cost %.2f", agg.Found, agg.Caught, agg.Defects, agg.CostUSD)
	}
	// A rescore re-reads the tests, not the agent: the tokens the runs spent carry over as they were recorded.
	if agg.Tokens != (Tokens{Input: 60, CacheRead: 10}) || agg.CacheHitRate == nil || *agg.CacheHitRate != 10.0/70 || agg.Cases[0].Tokens != (Tokens{Input: 40, CacheRead: 10}) || agg.TokensRecorded != 2 {
		t.Fatalf("rescored tokens = %+v (hit rate %v, recorded %d), case 0 = %+v", agg.Tokens, agg.CacheHitRate, agg.TokensRecorded, agg.Cases[0].Tokens)
	}
	if agg.Cases[0].Caught != 1 || !agg.Cases[0].Catch.Caught["D1"] || agg.Cases[0].Turns != 7 {
		t.Fatalf("kept workspace case: %+v", agg.Cases[0])
	}
	if agg.Cases[1].Caught != 1 || agg.Cases[1].Found != 1 {
		t.Fatalf("removed workspace case: %+v", agg.Cases[1])
	}
	if !agg.Cases[1].LightActivated || agg.Cases[0].LightActivated {
		t.Fatalf("activation must come from each case's own plan: %+v", agg.Cases)
	}
	if agg.LightActivated != 1 {
		t.Fatalf("rescored activation = %d, want 1", agg.LightActivated)
	}
	data, err := os.ReadFile(filepath.Join(results, "rescored", "aggregate.json"))
	if err != nil || !strings.Contains(string(data), `"rescored_from"`) {
		t.Fatalf("rescored aggregate: %v %s", err, data)
	}
	if _, err := os.Stat(filepath.Join(results, "rescored", "summary.md")); err != nil {
		t.Fatal("no rescored summary")
	}
	_ = casesRoot
}

// A rescore whose record cannot be written must not return as if it had recorded one: the aggregate is
// written first and the summary after it, so the blocked summary is what this pins.
func TestRescoreReportsTheRecordItCouldNotWrite(t *testing.T) {
	results := t.TempDir()
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 1}); err != nil {
		t.Fatal(err)
	}
	// A directory where the rescored summary has to go: reading the source works, writing fails.
	if err := os.MkdirAll(filepath.Join(results, "rescored", "summary.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	noLookup := func(name string) (string, error) { return "", fmt.Errorf("unexpected case lookup: %s", name) }
	if _, err := Rescore(results, noLookup, time.Minute); err == nil {
		t.Fatal("Rescore returned as if it had recorded the rescored aggregate")
	}
}

// A kept plan is re-read with the decisions recorded beside it: that is the whole point of keeping
// the plan, and a rescore that ignored the sidecar would silently re-open every finding it decided.
func TestRescoreAppliesTheSiblingAdjudication(t *testing.T) {
	caseDir, key := shellCase(t)
	caseName := filepath.Base(caseDir)
	key.Language = "node"
	key.Defects[0].Keywords = []string{"unused"}
	key.Defects[1].Keywords = []string{"unused"}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	results := t.TempDir()
	runDir := filepath.Join(results, caseName, "1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	planText := plan("| F1 | src/elsewhere.txt:9 a claim about nothing in the key | M | yes | | open | me | - | - |\n", "")
	if err := os.WriteFile(filepath.Join(runDir, "test-plan.md"), []byte(planText), 0o644); err != nil {
		t.Fatal(err)
	}
	fingerprint, err := FindingRowFingerprint(planText, 1)
	if err != nil {
		t.Fatal(err)
	}
	record := Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{{
		Row: 1, RowFingerprint: fingerprint, Verdict: VerdictFalsePositive, By: "reviewer", TS: "2025-01-01T00:00:00Z", Reason: "not a defect",
	}}}
	if err := writeJSON(filepath.Join(runDir, AdjudicationFile), record); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 1,
		Cases: []Result{{Case: caseName, Run: 1, Total: len(key.Defects), FindingRows: 1, PendingAdjudication: 1}}}); err != nil {
		t.Fatal(err)
	}

	got, err := Rescore(results, func(name string) (string, error) { return caseDir, nil }, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got.FalsePositives != 1 || got.PendingAdjudication != 0 || got.AdjudicatedFalse != 1 || !got.AdjudicationComplete {
		t.Fatalf("rescored aggregate = %+v, want the recorded false positive and nothing pending", got)
	}
	if got.Precision == nil || *got.Precision != 0 {
		t.Fatalf("rescored precision = %v, want 0", got.Precision)
	}
}

// A record decides one run. Applying it to another run of the same case is the misattribution the
// record exists to prevent, so the run number is checked rather than trusted.
func TestRescoreRefusesARecordFromAnotherRun(t *testing.T) {
	caseDir, key := shellCase(t)
	caseName := filepath.Base(caseDir)
	key.Language = "node"
	key.Defects[0].Keywords = []string{"unused"}
	key.Defects[1].Keywords = []string{"unused"}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	results := t.TempDir()
	runDir := filepath.Join(results, caseName, "1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	planText := plan("| F1 | src/elsewhere.txt:9 a claim | M | yes | | open | me | - | - |\n", "")
	if err := os.WriteFile(filepath.Join(runDir, "test-plan.md"), []byte(planText), 0o644); err != nil {
		t.Fatal(err)
	}
	fingerprint, err := FindingRowFingerprint(planText, 1)
	if err != nil {
		t.Fatal(err)
	}
	record := Adjudication{Case: key.ID, Run: 2, Decisions: []Decision{{
		Row: 1, RowFingerprint: fingerprint, Verdict: VerdictFalsePositive, By: "reviewer", TS: "2025-01-01T00:00:00Z", Reason: "not a defect",
	}}}
	if err := writeJSON(filepath.Join(runDir, AdjudicationFile), record); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 1,
		Cases: []Result{{Case: caseName, Run: 1, Total: len(key.Defects), FindingRows: 1}}}); err != nil {
		t.Fatal(err)
	}

	_, err = Rescore(results, func(name string) (string, error) { return caseDir, nil }, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "run 2") || !strings.Contains(err.Error(), "run 1") {
		t.Fatalf("error = %v, want a refusal naming both run numbers", err)
	}
}

// A case shipped by reference runs from its cache copy, named <id>-<hash>, so its result directory
// and the record written beside it carry that name. The record still decides that case.
func TestRescoreAppliesTheAdjudicationOfASourceCase(t *testing.T) {
	caseDir, key := shellCase(t)
	key.Language = "node"
	key.Defects[0].Keywords = []string{"unused"}
	key.Defects[1].Keywords = []string{"unused"}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	cached := key.ID + "-0123456789ab"
	results := t.TempDir()
	runDir := filepath.Join(results, cached, "1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	planText := plan("| F1 | src/elsewhere.txt:9 a claim about nothing in the key | M | yes | | open | me | - | - |\n", "")
	if err := os.WriteFile(filepath.Join(runDir, "test-plan.md"), []byte(planText), 0o644); err != nil {
		t.Fatal(err)
	}
	fingerprint, err := FindingRowFingerprint(planText, 1)
	if err != nil {
		t.Fatal(err)
	}
	record := Adjudication{Case: cached, Run: 1, Decisions: []Decision{{
		Row: 1, RowFingerprint: fingerprint, Verdict: VerdictFalsePositive, By: "reviewer", TS: "2025-01-01T00:00:00Z", Reason: "not a defect",
	}}}
	if err := writeJSON(filepath.Join(runDir, AdjudicationFile), record); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 1,
		Cases: []Result{{Case: cached, Run: 1, Total: len(key.Defects), FindingRows: 1, PendingAdjudication: 1}}}); err != nil {
		t.Fatal(err)
	}

	got, err := Rescore(results, func(name string) (string, error) { return caseDir, nil }, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got.FalsePositives != 1 || got.PendingAdjudication != 0 || !got.AdjudicationComplete {
		t.Fatalf("rescored aggregate = %+v, want the recorded false positive and nothing pending", got)
	}
}

// Rescore re-reads a finished run with today's rules, so it credits the same rows the run's own scoring did: a
// plan committed before the run and left untouched detects nothing, and the row the run adds is credited.
func TestRescoreCreditsOnlyAddedRows(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the fixture suite")
	}
	caseDir, key := shellCase(t)
	key.Language = "node"
	for i := range key.Defects {
		key.Defects[i].Keywords = []string{key.Defects[i].ID}
	}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(caseDir)
	preExisting := "| F1 | src.txt:1 D1 pre-existing | M | yes | E1 | open | me | - | - |\n"
	added := "| F2 | src.txt:1 D1 added by the run | M | yes | E1 | open | me | - | - |\n"
	ledger := "| E1 | c | cmd | i | o | m | r | observado |\n"
	doc := plan(preExisting, ledger)

	results := t.TempDir()
	ws := filepath.Join(results, name, "1", "ws")
	if err := copyTree(filepath.Join(caseDir, FixtureDir), ws); err != nil {
		t.Fatal(err)
	}
	writePlan(t, ws, doc)
	commitTree(t, ws, PlanPath)
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 1, Cases: []Result{{Case: name, Run: 1, Total: len(key.Defects)}}}); err != nil {
		t.Fatal(err)
	}
	lookup := func(string) (string, error) { return caseDir, nil }

	agg, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatalf("Rescore: %v", err)
	}
	if got := agg.Cases[0]; got.Detected != 0 || got.Found != 0 || got.Recall != 0 {
		t.Fatalf("rescored unchanged plan = detected %d found %d recall %v, want no credit for the plan's own row", got.Detected, got.Found, got.Recall)
	}

	writePlan(t, ws, strings.Replace(doc, preExisting, preExisting+added, 1))
	agg, err = Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatalf("Rescore after the added row: %v", err)
	}
	if got := agg.Cases[0]; got.Detected != 1 || got.Found != 1 {
		t.Fatalf("rescored added row = detected %d found %d, want 1 and 1", got.Detected, got.Found)
	}
}

// Rescore recovers the usage a run's stream reported but its result never recorded, from the kept
// transcripts: one gzip per attempt, summed the way the run summed its attempts. A run whose
// transcripts are missing or unreadable keeps its usage not recorded, the source aggregate is never
// rewritten, and recovery reaches a valid case through the merge that carries the run's bookkeeping.
func TestRescoreRecoversTokensFromKeptTranscripts(t *testing.T) {
	results := t.TempDir()
	caseDir := t.TempDir()
	keyJSON := `{"id":"c5","language":"node","suite":"sh true","defects":[{"id":"D1","file":"src.txt","line":1,"keywords":["x"]}]}`
	if err := os.WriteFile(filepath.Join(caseDir, KeyFile), []byte(keyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	usage := func(input, read, write int) string {
		return fmt.Sprintf(`{"type":"result","subtype":"success","result":"done","num_turns":1,"usage":{"input_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d,"output_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":%d}}}`, input, read, write, write)
	}
	writeTranscript := func(caseName string, attempt int, stream string) {
		t.Helper()
		dir := filepath.Join(results, caseName, "1")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("transcript-%d.jsonl.gz", attempt)))
		if err != nil {
			t.Fatal(err)
		}
		zw := gzip.NewWriter(f)
		if _, err := zw.Write([]byte(stream)); err != nil {
			t.Fatal(err)
		}
		_ = zw.Close()
		_ = f.Close()
	}
	writeTranscript("c1", 1, usage(10, 100, 5))
	writeTranscript("c2", 1, usage(10, 100, 5))
	writeTranscript("c2", 2, usage(20, 200, 10)) // a retry: both attempts' usage counts
	// c3 keeps no transcript; c4 keeps one that is not a gzip stream at all.
	dir4 := filepath.Join(results, "c4", "1")
	if err := os.MkdirAll(dir4, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir4, "transcript-1.jsonl.gz"), []byte("not a gzip stream"), 0o644); err != nil {
		t.Fatal(err)
	}
	// c5 is a valid case with a kept plan: recovery has to survive the merge that re-scores it.
	dir5 := filepath.Join(results, "c5", "1")
	if err := os.MkdirAll(dir5, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir5, "test-plan.md"), []byte(plan("| F1 | src.txt:1 x | M | yes | | open | me | - | - |\n", "")), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTranscript("c5", 1, usage(30, 300, 15))
	original := Aggregate{TS: "t0", Model: "m", Provenance: Provenance{Runner: RunnerClaude}, Cases: []Result{
		{Case: "c1", Run: 1, Invalid: true},
		{Case: "c2", Run: 1, Invalid: true},
		{Case: "c3", Run: 1, Invalid: true},
		{Case: "c4", Run: 1, Invalid: true},
		{Case: "c5", Run: 1, Total: 1, PlanFound: true},
	}}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), original); err != nil {
		t.Fatal(err)
	}
	lookup := func(name string) (string, error) {
		if name != "c5" {
			t.Fatalf("lookup called for %s: invalid cases need no case directory", name)
		}
		return caseDir, nil
	}
	got, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Tokens{Recorded: true, Input: 10, CacheRead: 100, CacheWrite: 5, CacheWrite1h: 5, Output: 5}); got.Cases[0].Tokens != want {
		t.Fatalf("c1 tokens = %+v, want recovered %+v", got.Cases[0].Tokens, want)
	}
	if want := (Tokens{Recorded: true, Input: 30, CacheRead: 300, CacheWrite: 15, CacheWrite1h: 15, Output: 10}); got.Cases[1].Tokens != want {
		t.Fatalf("c2 tokens = %+v, want both attempts summed %+v", got.Cases[1].Tokens, want)
	}
	for i, name := range []string{"c3", "c4"} {
		if got.Cases[2+i].Tokens.HasUsage() {
			t.Fatalf("%s tokens = %+v, want not recorded (no readable transcript)", name, got.Cases[2+i].Tokens)
		}
	}
	if want := (Tokens{Recorded: true, Input: 30, CacheRead: 300, CacheWrite: 15, CacheWrite1h: 15, Output: 5}); got.Cases[4].Tokens != want {
		t.Fatalf("c5 tokens = %+v, want recovery to survive the merge %+v", got.Cases[4].Tokens, want)
	}
	if got.TokensRecorded != 3 || got.Tokens != (Tokens{Recorded: true, Input: 70, CacheRead: 700, CacheWrite: 35, CacheWrite1h: 35, Output: 20}) {
		t.Fatalf("aggregate tokens = %+v recorded %d", got.Tokens, got.TokensRecorded)
	}
	if got.CacheHitRate == nil || *got.CacheHitRate != 700.0/(70+700+35) {
		t.Fatalf("hit rate = %v, want cache_read over the whole prompt", got.CacheHitRate)
	}
	// The source aggregate is never rewritten: its cases still carry no usage.
	data, err := os.ReadFile(filepath.Join(results, "aggregate.json"))
	if err != nil {
		t.Fatal(err)
	}
	var src Aggregate
	if err := json.Unmarshal(data, &src); err != nil {
		t.Fatal(err)
	}
	for _, c := range src.Cases {
		if c.Tokens.HasUsage() {
			t.Fatalf("source case %s was rewritten with tokens %+v", c.Case, c.Tokens)
		}
	}
	if _, err := os.Stat(filepath.Join(results, "rescored", "aggregate.json")); err != nil {
		t.Fatalf("rescored aggregate missing: %v", err)
	}
}

// A run with several kept transcripts where one of them is unreadable stays not recorded:
// recovery never invents a number or profile, and a partial sum is never read as the run's usage
// (bench/README.md: "a run whose transcript is missing or unreadable stays not recorded"). A bad
// gzip header and a stream cut mid-block are both unreadable; a run whose transcripts all read
// still records every attempt summed.
func TestRescoreKeepsRunNotRecordedWhenATranscriptIsUnreadable(t *testing.T) {
	results := t.TempDir()
	usageLine := `{"type":"assistant","message":{"id":"m1","content":[],"usage":{"input_tokens":5,"cache_read_input_tokens":10,"output_tokens":1}}}` + "\n"
	resultLine := `{"type":"result","subtype":"success","result":"done","num_turns":1,"usage":{"input_tokens":5,"cache_read_input_tokens":10,"cache_creation_input_tokens":2,"output_tokens":1}}` + "\n"
	writeRaw := func(caseName string, attempt int, data []byte) {
		t.Helper()
		dir := filepath.Join(results, caseName, "1")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("transcript-%d.jsonl.gz", attempt)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gzipOf := func(stream string) []byte {
		t.Helper()
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if _, err := zw.Write([]byte(stream)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	// A gzip stream cut mid-block: a valid header and one stored (uncompressed, non-final) block,
	// so the reader yields the block's bytes and then fails with an unexpected EOF.
	n := len(usageLine)
	nlen := ^uint16(n)
	truncated := append([]byte{0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff},
		append([]byte{0x00, byte(n), byte(n >> 8), byte(nlen), byte(nlen >> 8)}, usageLine...)...)
	// c1: a valid first attempt and a second that is not a gzip stream at all.
	writeRaw("c1", 1, gzipOf(usageLine+resultLine))
	writeRaw("c1", 2, []byte("not a gzip stream"))
	// c2: a valid first attempt and a second cut mid-block.
	writeRaw("c2", 1, gzipOf(usageLine+resultLine))
	writeRaw("c2", 2, truncated)
	// c3: both attempts read: their usage is summed and recorded.
	writeRaw("c3", 1, gzipOf(usageLine+resultLine))
	writeRaw("c3", 2, gzipOf(usageLine+resultLine))
	// c4: the result already carries usage and a transcript exists beside it: the recorded usage
	// stands, recovery must not replace or double it.
	writeRaw("c4", 1, gzipOf(usageLine+resultLine))
	original := Aggregate{TS: "t0", Model: "m", Provenance: Provenance{Runner: RunnerClaude}, Cases: []Result{
		{Case: "c1", Run: 1, Invalid: true},
		{Case: "c2", Run: 1, Invalid: true},
		{Case: "c3", Run: 1, Invalid: true},
		{Case: "c4", Run: 1, Invalid: true, Tokens: Tokens{Recorded: true, Input: 99, CacheRead: 9}},
	}}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), original); err != nil {
		t.Fatal(err)
	}
	lookup := func(name string) (string, error) {
		t.Fatalf("lookup called for %s: invalid cases need no case directory", name)
		return "", nil
	}
	got, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"c1", "c2"} {
		if got.Cases[i].Tokens.HasUsage() {
			t.Errorf("%s tokens = %+v, want not recorded: one unreadable transcript must not yield a partial sum", name, got.Cases[i].Tokens)
		}
		if got.Cases[i].Profile.Recorded() {
			t.Errorf("%s profile = %+v, want not recorded: one unreadable transcript must not yield a partial profile", name, got.Cases[i].Profile)
		}
	}
	if want := (Tokens{Recorded: true, Input: 10, CacheRead: 20, CacheWrite: 4, Output: 2}); got.Cases[2].Tokens != want {
		t.Fatalf("c3 tokens = %+v, want both attempts summed %+v", got.Cases[2].Tokens, want)
	}
	// c3's attempts both read to the end, so its profile is recovered too, merged the way the run
	// merged its attempts: tool calls recorded (none made), peak context the largest prompt.
	p3 := got.Cases[2].Profile
	if !p3.Recorded() || p3.ToolCalls == nil || len(p3.ToolCalls) != 0 || p3.PeakContext == nil || *p3.PeakContext != 15 {
		t.Fatalf("c3 profile = %+v, want both attempts' profile recovered: tool calls recorded empty, peak context 15", p3)
	}
	c4 := got.Cases[3].Tokens
	if !c4.HasUsage() || c4.Input != 99 || c4.CacheRead != 9 || c4.CacheWrite != 0 || c4.Output != 0 {
		t.Fatalf("c4 tokens = %+v, want the result's own usage kept, not replaced or doubled", c4)
	}
	wantTotal := Tokens{Recorded: true, Input: 109, CacheRead: 29, CacheWrite: 4, Output: 2}
	if got.TokensRecorded != 2 || got.Tokens != wantTotal {
		t.Fatalf("aggregate tokens = %+v recorded %d, want c3 and c4 only: %+v recorded 2", got.Tokens, got.TokensRecorded, wantTotal)
	}
}

// A rescore without a kept workspace re-reads the plan the run kept beside its result.json. When the
// case fixture ships its own plan at the same path — a source-referenced case materializes the
// project's own docs/testing/test-plan.md — scoring that whole document would credit the fixture's
// rows to the run, while the run's own workspace scoring credits only the rows it added (planCredit).
// The rescore must read the same way: only the rows the kept plan added over the fixture's plan are
// credited, with the adjudication renumbered onto them.
func TestRescoreWithoutWorkspaceCreditsOnlyRowsAddedOverTheFixturePlan(t *testing.T) {
	caseDir, key := shellCase(t)
	key.Language = "node"
	for i := range key.Defects {
		key.Defects[i].Keywords = []string{key.Defects[i].ID}
	}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(caseDir)
	// The fixture ships its own plan holding a row that names D1.
	fixtureRow := "| F1 | src.txt:1 D1 fixture row | M | yes | E1 | open | me | - | - |\n"
	fixturePlan := plan(fixtureRow, "| E1 | c | cmd | i | o | m | r | observado |\n")
	planDir := filepath.Join(caseDir, FixtureDir, "docs", "testing")
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(planDir, "test-plan.md"), []byte(fixturePlan), 0o644); err != nil {
		t.Fatal(err)
	}
	results := t.TempDir()
	runDir := filepath.Join(results, name, "1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The kept plan holds the fixture's rows plus one row the run added, naming D2.
	addedRow := "| F2 | src.txt:2 D2 added by the run | M | yes | E1 | open | me | - | - |\n"
	kept := strings.Replace(fixturePlan, fixtureRow, fixtureRow+addedRow, 1)
	if err := os.WriteFile(filepath.Join(runDir, "test-plan.md"), []byte(kept), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 1,
		Cases: []Result{{Case: name, Run: 1, Total: len(key.Defects), PlanFound: true, PlanPath: PlanPath,
			Catch: CatchResult{Checked: true, Caught: map[string]bool{"D1": true, "D2": true}}}}}); err != nil {
		t.Fatal(err)
	}
	got, err := Rescore(results, func(string) (string, error) { return caseDir, nil }, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c := got.Cases[0]
	if c.FindingRows != 1 || c.Found != 1 {
		t.Fatalf("rescored without workspace = finding rows %d found %d, want 1 and 1: only the row the run added over the fixture's plan is credited", c.FindingRows, c.Found)
	}
	if c.Defects[0].Found || !c.Defects[1].Found {
		t.Fatalf("defects = %+v, want D1 (the fixture's own row) uncredited and D2 (the added row) found", c.Defects)
	}
}

// A fixture plan that exists but cannot be read offers no baseline the rescore can trust: like
// planCredit does for a workspace with no baseline it can read, the rescore credits nothing and says
// why in a note, instead of crediting the whole kept document.
func TestRescoreWithoutWorkspaceCreditsNothingWhenTheFixturePlanCannotBeRead(t *testing.T) {
	caseDir, key := shellCase(t)
	key.Language = "node"
	for i := range key.Defects {
		key.Defects[i].Keywords = []string{key.Defects[i].ID}
	}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(caseDir)
	// The fixture's plan path is a directory: it exists and cannot be read as a plan.
	if err := os.MkdirAll(filepath.Join(caseDir, FixtureDir, "docs", "testing", "test-plan.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	results := t.TempDir()
	runDir := filepath.Join(results, name, "1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	kept := plan("| F1 | src.txt:1 D1 kept row | M | yes | E1 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observado |\n")
	if err := os.WriteFile(filepath.Join(runDir, "test-plan.md"), []byte(kept), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 1,
		Cases: []Result{{Case: name, Run: 1, Total: len(key.Defects), PlanFound: true, PlanPath: PlanPath,
			Catch: CatchResult{Checked: true, Caught: map[string]bool{"D1": true}}}}}); err != nil {
		t.Fatal(err)
	}
	got, err := Rescore(results, func(string) (string, error) { return caseDir, nil }, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c := got.Cases[0]
	if c.FindingRows != 0 || c.Found != 0 {
		t.Fatalf("finding rows = %d found = %d, want 0 and 0: a baseline that cannot be read credits nothing", c.FindingRows, c.Found)
	}
	if !strings.Contains(strings.Join(c.Notes, "; "), "no plan credit was counted") {
		t.Fatalf("notes = %v, want the note saying no plan credit was counted", c.Notes)
	}
}

// A rescore without a kept workspace reads the fixture's plan at the path the run declared (the
// result's PlanPath), not only the default one. Rescoring the same record twice re-reads the kept
// plan and the recorded catch and gives the same per-case answers: the rescore is deterministic.
func TestRescoreWithoutWorkspaceReadsTheDeclaredPlanPathAndRepeats(t *testing.T) {
	caseDir, key := shellCase(t)
	key.Language = "node"
	for i := range key.Defects {
		key.Defects[i].Keywords = []string{key.Defects[i].ID}
	}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(caseDir)
	const declared = "docs/custom-plan.md"
	// The fixture ships its own plan at the path the run declared.
	fixtureRow := "| F1 | src.txt:1 D1 fixture row | M | yes | E1 | open | me | - | - |\n"
	fixturePlan := plan(fixtureRow, "| E1 | c | cmd | i | o | m | r | observado |\n")
	planDir := filepath.Join(caseDir, FixtureDir, "docs")
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(planDir, "custom-plan.md"), []byte(fixturePlan), 0o644); err != nil {
		t.Fatal(err)
	}
	results := t.TempDir()
	runDir := filepath.Join(results, name, "1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The kept plan holds the fixture's rows plus one row the run added, naming D2.
	addedRow := "| F2 | src.txt:2 D2 added by the run | M | yes | E1 | open | me | - | - |\n"
	kept := strings.Replace(fixturePlan, fixtureRow, fixtureRow+addedRow, 1)
	if err := os.WriteFile(filepath.Join(runDir, "test-plan.md"), []byte(kept), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), Aggregate{TS: "t0", Model: "m", Runs: 1,
		Cases: []Result{{Case: name, Run: 1, Total: len(key.Defects), PlanFound: true, PlanPath: declared,
			Catch: CatchResult{Checked: true, Caught: map[string]bool{"D1": true, "D2": true}}}}}); err != nil {
		t.Fatal(err)
	}
	lookup := func(string) (string, error) { return caseDir, nil }
	first, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c := first.Cases[0]
	if c.FindingRows != 1 || c.Found != 1 {
		t.Fatalf("rescored at the declared path = finding rows %d found %d, want 1 and 1: only the row the run added over the fixture's plan at %s is credited", c.FindingRows, c.Found, declared)
	}
	if c.Defects[0].Found || !c.Defects[1].Found {
		t.Fatalf("defects = %+v, want D1 (the fixture's own row) uncredited and D2 (the added row) found", c.Defects)
	}
	// Rescoring twice re-reads the same record and kept plan and gives the same per-case answers
	// (the aggregate's own timestamp is the rescore time, not part of the answer).
	second, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Cases, second.Cases) {
		t.Fatalf("rescoring twice gave different per-case answers:\nfirst  = %+v\nsecond = %+v", first.Cases, second.Cases)
	}
}
