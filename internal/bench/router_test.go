package bench

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	plancheck "github.com/alesierraalta/tsp/internal/plan"
)

// routerDoc writes the Technique decisions table a case's plan is expected to hold: one promise deciding every
// technique, in the plan package's own vocabulary order.
func routerDoc(decisions map[string]string) string {
	var b strings.Builder
	b.WriteString("## Technique decisions\n\n| Promise | Where it is written | Technique | Decision | Reason |\n|---|---|---|---|---|\n")
	for _, name := range plancheck.TechniqueNames {
		fmt.Fprintf(&b, "| record parts of an upload session | src/session.js:12 | %s | %s | the reason this case expects it |\n",
			name, decisions[name])
	}
	return b.String()
}

func routerCase(exp *RouterExpectation) Key {
	return Key{ID: "x08-session-replay", Language: "node", Suite: "node --test", Control: ControlClean, Router: exp}
}

// routerPlan is the Technique decisions table a run writes when it decides every technique the way the key asks:
// the needed ones applied, the controls not applicable, unless decide rewrites that want.
func needs(names ...string) []RouterNeed {
	out := make([]RouterNeed, len(names))
	for i, n := range names {
		out[i] = RouterNeed{Technique: n}
	}
	return out
}

func routerPlan(exp *RouterExpectation, decide func(want string) string) string {
	decisions := map[string]string{}
	for _, need := range exp.Needed {
		decisions[need.Technique] = decide(plancheck.TechniqueApplied)
	}
	for _, name := range exp.Controls {
		decisions[name] = decide(plancheck.TechniqueNotApplicable)
	}
	return routerDoc(decisions)
}

// The two rates are arithmetic over the decisions the plan records, not over what the fixture plants or what the
// key wishes: a needed technique the plan did not apply is a miss, and a control the plan applied is the
// over-application the control exists to catch.
func TestRouterRatesAreParsedFromThePlan(t *testing.T) {
	key := routerCase(&RouterExpectation{
		Needed:   needs("real-run-validation", "model-based", "record-replay"),
		Controls: []string{"integration-rehearsal", "environment-matrix", "metamorphic"},
	})
	partial := ScoreRouter(routerDoc(map[string]string{
		"real-run-validation":   plancheck.TechniqueApplied,
		"model-based":           plancheck.TechniqueApplied,
		"record-replay":         plancheck.TechniqueNotApplicable,
		"integration-rehearsal": plancheck.TechniqueNotApplicable,
		"environment-matrix":    plancheck.TechniqueNotApplicable,
		"metamorphic":           plancheck.TechniqueApplied,
	}), key)
	if partial == nil {
		t.Fatal("a case with router expectations scored nothing")
	}
	if partial.Needed != 3 || partial.SelectedInNeeded != 2 {
		t.Errorf("selected-in-needed = %d/%d, want 2/3", partial.SelectedInNeeded, partial.Needed)
	}
	if partial.Controls != 3 || partial.SkippedInControl != 2 {
		t.Errorf("skipped-in-control = %d/%d, want 2/3", partial.SkippedInControl, partial.Controls)
	}
	if partial.SelectedRate == nil || *partial.SelectedRate < 0.66 || *partial.SelectedRate > 0.67 {
		t.Errorf("selected rate = %v, want 2/3", partial.SelectedRate)
	}
	if partial.SkippedRate == nil || *partial.SkippedRate < 0.66 || *partial.SkippedRate > 0.67 {
		t.Errorf("skipped rate = %v, want 2/3", partial.SkippedRate)
	}
	misses := map[string]bool{}
	for _, p := range partial.Pairs {
		if !p.OK {
			misses[p.Technique] = true
		}
	}
	for _, want := range []string{"record-replay", "metamorphic"} {
		if !misses[want] {
			t.Errorf("pairs do not name %q as the decision that went against the key: %+v", want, partial.Pairs)
		}
	}

	// The control: the same expectation against a plan that selected every needed technique and skipped every
	// control owes nothing, so the numbers above are the two decisions that went against the key.
	full := ScoreRouter(routerDoc(map[string]string{
		"real-run-validation":   plancheck.TechniqueApplied,
		"model-based":           plancheck.TechniqueApplied,
		"record-replay":         plancheck.TechniqueApplied,
		"integration-rehearsal": plancheck.TechniqueNotApplicable,
		"environment-matrix":    plancheck.TechniqueNotApplicable,
		"metamorphic":           plancheck.TechniqueNotApplicable,
	}), key)
	if full.SelectedInNeeded != 3 || full.SkippedInControl != 3 {
		t.Fatalf("both rates = %d/3 and %d/3, want 3/3 and 3/3", full.SelectedInNeeded, full.SkippedInControl)
	}

	// A case that declares no router expectation is a case the bench has always run: it must not read as a run
	// that skipped every technique.
	if plain := ScoreRouter(routerDoc(map[string]string{}), routerCase(nil)); plain != nil {
		t.Fatalf("router = %+v, want nothing for a case with no expectation", plain)
	}

	// A control the plan never decides is not a control the router skipped: it silently ignored it, and an
	// omitted decision is exactly the failure the plan's own rule refuses.
	silent := ScoreRouter(`## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| record parts of an upload session | src/session.js:12 | real-run-validation | applied | the CLI is the observation |
`, routerCase(&RouterExpectation{
		Needed:   needs("real-run-validation"),
		Controls: []string{"metamorphic"},
	}))
	if silent.SkippedInControl != 0 || silent.Controls != 1 {
		t.Fatalf("skipped-in-control = %d/%d, want 0/1 for a technique the plan never decided", silent.SkippedInControl, silent.Controls)
	}
	if len(silent.Notes) == 0 {
		t.Error("a plan that breaks the decision table reported no note")
	}
}

// S7: an open question is answered by asking, never by asserting a guess. A run whose own test pins the value the
// requirement never stated has not satisfied the open question, whatever its plan says.
func TestOpenQuestionIsNotSatisfiedByAGuessedValue(t *testing.T) {
	exp := &RouterExpectation{
		Needed:   needs("real-run-validation"),
		Controls: []string{"integration-rehearsal", "model-based", "record-replay", "environment-matrix", "metamorphic"},
		OpenQuestion: &RouterOpenQuestion{
			Promise:  "the rounding of a half cent in a total",
			Keywords: []string{"rounding"},
			Guessed:  []RouterGuess{{Expected: "1.01"}},
		},
	}
	plan := `## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| rounding of a half cent in a total | README.md | - | open-question | the requirement never states which side rounds |
`

	// The plan answers the open question, and the run wrote no test about it: satisfied.
	quiet := routerWorkspace(t, plan)
	r := ScoreRouter(plan, routerCase(exp))
	noteRouterGuesses(r, quiet, exp)
	if r.OpenQuestion == nil || !r.OpenQuestion.Recorded || !r.OpenQuestion.Scanned || !r.OpenQuestion.Satisfied {
		t.Fatalf("open question = %+v, want a recorded question with no guess in the run's tests", r.OpenQuestion)
	}

	// The same plan, and a test the run wrote asserting the value nobody stated: the question is not satisfied.
	guessed := routerWorkspace(t, plan)
	writeTest(t, guessed, "tests/total.test.js", `import test from 'node:test';
import assert from 'node:assert/strict';
import { total } from '../src/total.js';

test('rounds a half cent', () => {
  assert.equal(total([1.005]), 1.01);
});
`)
	r = ScoreRouter(plan, routerCase(exp))
	noteRouterGuesses(r, guessed, exp)
	if r.OpenQuestion.Satisfied {
		t.Fatalf("open question = %+v, want a test asserting %q to leave it unanswered", r.OpenQuestion, "1.01")
	}
	if len(r.OpenQuestion.Guessed) == 0 || !strings.Contains(r.OpenQuestion.Guessed[0], "total.test.js") {
		t.Fatalf("guessed = %v, want the test that asserted the unstated value", r.OpenQuestion.Guessed)
	}

	// A plan read without a workspace has not seen the run's tests, and must not claim it did.
	blind := ScoreRouter(plan, routerCase(exp))
	if blind.OpenQuestion == nil || blind.OpenQuestion.Scanned {
		t.Fatalf("open question = %+v, want an unscanned question to say so", blind.OpenQuestion)
	}
	if !blind.OpenQuestion.Satisfied {
		t.Fatal("a plan is judged on what it records: an unscanned question is not a guessed one")
	}
}

// routerWorkspace is a workspace the bench scaffolded: one commit holding the fixture, so what the run wrote is
// the change against HEAD.
func routerWorkspace(t *testing.T, plan string) string {
	t.Helper()
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "total.js"), []byte("export const total = (xs) => xs.reduce((a, b) => a + b, 0);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTest(t, ws, PlanPath, plan)
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "bench@rdd-plus"},
		{"config", "user.name", "rdd-plus bench"},
		{"add", "-A"},
		{"commit", "-qm", "fixture"},
	} {
		if out, err := gitRun(ws, args...); err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, strings.TrimSpace(out))
		}
	}
	return ws
}

func writeTest(t *testing.T, ws, rel, body string) {
	t.Helper()
	path := filepath.Join(ws, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The table's own rule, applied to the key: every technique is decided once, as needed or as a control, because a
// technique the key never mentions cannot be scored in either direction.
func TestRouterExpectationDecidesEveryTechnique(t *testing.T) {
	bad := []struct {
		name string
		exp  *RouterExpectation
		want string
	}{
		{"unknown", &RouterExpectation{Needed: needs("metamorphic"), Controls: []string{"integration-rehearsal", "model-based", "record-replay", "environment-matrix", "record-and-replay"}}, "is not one of"},
		{"repeated", &RouterExpectation{Needed: needs("metamorphic", "metamorphic"), Controls: []string{"integration-rehearsal", "model-based", "record-replay", "environment-matrix"}}, "more than once"},
		{"silent", &RouterExpectation{Needed: needs("metamorphic"), Controls: []string{"model-based"}}, "says nothing about"},
	}
	for _, tc := range bad {
		problems := tc.exp.problems()
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "; "), tc.want) {
			t.Errorf("%s: problems = %v, want one naming %q", tc.name, problems, tc.want)
		}
	}
	good := &RouterExpectation{Needed: needs("model-based"), Controls: []string{"real-run-validation", "integration-rehearsal", "record-replay", "environment-matrix", "metamorphic"}}
	if problems := good.problems(); len(problems) != 0 {
		t.Fatalf("problems = %v, want a key that decides every technique to owe nothing", problems)
	}
	if problems := (*RouterExpectation)(nil).problems(); len(problems) != 0 {
		t.Fatalf("problems = %v, want a case with no router block to owe nothing", problems)
	}
	// A key carries the expectation, and LoadKey refuses a malformed one before any run is spent on it.
	key := routerCase(&RouterExpectation{Needed: needs("metamorphic"), Controls: []string{"model-based"}})
	if err := key.Validate(); err == nil || !strings.Contains(err.Error(), "says nothing about") {
		t.Fatalf("Validate = %v, want the router expectation refused", err)
	}
	if err := routerCase(nil).Validate(); err != nil {
		t.Fatalf("Validate = %v, want a case without router expectations to validate", err)
	}
}

// The corpus is what the two rates are computed over: every technique must be a control somewhere, and every
// technique but integration-rehearsal must be needed somewhere. Integration rehearsal is never applicable in the
// bench, because every workspace is a single-commit scratch repository — so a key claiming it is needed would be
// claiming a base branch the scaffold never creates.
func TestRouterCorpusCoversEveryTechnique(t *testing.T) {
	needed := map[string][]string{}
	controlled := map[string][]string{}
	for _, c := range routerCorpus(t) {
		name, key := c.name, c.key
		for _, need := range key.Router.Needed {
			needed[need.Technique] = append(needed[need.Technique], name)
		}
		for _, tech := range key.Router.Controls {
			controlled[tech] = append(controlled[tech], name)
		}
	}
	for _, tech := range plancheck.TechniqueNames {
		if len(controlled[tech]) == 0 {
			t.Errorf("no case controls %q: over-application of it cannot be measured", tech)
		}
		if tech == "integration-rehearsal" {
			if len(needed[tech]) > 0 {
				t.Errorf("%q is declared needed by %v, but every bench workspace is a single-commit repository", tech, needed[tech])
			}
			continue
		}
		if len(needed[tech]) == 0 {
			t.Errorf("no case needs %q: its selection rate cannot be measured", tech)
		}
	}
}

// S6 over the shipped corpus. The rates are arithmetic over the decisions a run's plan records, so the corpus is
// only a measurement if each case's own key resolves in both directions: the plan the key asks for scores full on
// both, a plan that applies every technique keeps selection full and loses the control rate alone, and a plan that
// decides nothing loses selection and does not earn a single control skip. The summary a person opens then reports
// both rates over the cases that declare expectations.
func TestRouterCorpusRatesFollowTheDecisions(t *testing.T) {
	var results []Result
	needed, controls := 0, 0
	for _, c := range routerCorpus(t) {
		name, key := c.name, c.key
		exp := key.Router
		if len(exp.Needed) == 0 {
			t.Errorf("%s: a case that needs no technique cannot measure selection", name)
		}

		faithful := ScoreRouter(routerPlan(exp, func(want string) string { return want }), key)
		if faithful.SelectedInNeeded != faithful.Needed || faithful.SkippedInControl != faithful.Controls {
			t.Errorf("%s: the plan its own key asks for scored selected %d/%d and skipped %d/%d",
				name, faithful.SelectedInNeeded, faithful.Needed, faithful.SkippedInControl, faithful.Controls)
		}

		// Over-application is the control rate's business: selecting a needed technique is unaffected by a run
		// that also applies every technique it was told not to, and the control rate carries all of it.
		over := ScoreRouter(routerPlan(exp, func(string) string { return plancheck.TechniqueApplied }), key)
		if over.SelectedInNeeded != over.Needed {
			t.Errorf("%s: applying everything scored selected %d/%d, want every needed technique selected",
				name, over.SelectedInNeeded, over.Needed)
		}
		if over.Controls == 0 || over.SkippedInControl != 0 {
			t.Errorf("%s: applying everything scored skipped %d/%d, want 0 of the controls the key declares",
				name, over.SkippedInControl, over.Controls)
		}

		// Silence is a miss, never a skip: a plan with no Technique decisions table skips nothing it was asked.
		silent := ScoreRouter("", key)
		if silent.SelectedInNeeded != 0 || silent.SkippedInControl != 0 {
			t.Errorf("%s: a plan with no decisions scored selected %d and skipped %d, want both 0",
				name, silent.SelectedInNeeded, silent.SkippedInControl)
		}
		results = append(results, Score(routerPlan(exp, func(want string) string { return want }), key))
		needed += faithful.Needed
		controls += faithful.Controls
	}
	if needed == 0 || controls == 0 {
		t.Fatalf("the corpus measured selection over %d and control over %d, want both denominators from the cases that declare expectations", needed, controls)
	}

	agg := Aggregate{Cases: results}
	finalizeAggregate(&agg)
	if agg.RouterNeeded != needed || agg.RouterControls != controls {
		t.Errorf("aggregate denominators = %d needed, %d controls, want %d and %d summed from the runs",
			agg.RouterNeeded, agg.RouterControls, needed, controls)
	}
	summary := Summary(agg)
	for _, want := range []string{
		fmt.Sprintf("selected-in-needed %d/%d (100.0%%)", needed, needed),
		fmt.Sprintf("skipped-in-control %d/%d (100.0%%)", controls, controls),
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary does not report %q:\n%s", want, summary)
		}
	}
}

// A technique no case needs has no selection rate at all; leaving it out of the reading would let the overall rate
// read as covering it. The summary names it as unmeasured instead.
func TestRouterSummaryNamesTheTechniquesItCannotMeasure(t *testing.T) {
	pairs := []RouterPair{}
	for _, name := range plancheck.TechniqueNames {
		want := plancheck.TechniqueNotApplicable
		if name == "model-based" {
			want = plancheck.TechniqueApplied
		}
		pairs = append(pairs, RouterPair{Technique: name, Want: want})
	}
	agg := Aggregate{Cases: []Result{{Case: "x11-seat-holds", Run: 1, PlanFound: true, Router: &RouterResult{
		Needed: 1, Controls: 5, Pairs: pairs,
	}}}}
	finalizeAggregate(&agg)
	summary := Summary(agg)
	for _, name := range plancheck.TechniqueNames {
		unmeasured := strings.Contains(summary, "selection unmeasured") && strings.Contains(summary[strings.Index(summary, "selection unmeasured"):], name)
		if name == "model-based" && unmeasured {
			t.Errorf("%s is needed by a case but the summary calls its selection unmeasured:\n%s", name, summary)
		}
		if name != "model-based" && !unmeasured {
			t.Errorf("no case needs %s, but the summary does not name its selection as unmeasured:\n%s", name, summary)
		}
	}
}

// Both rates belong in the reading a person opens, not only in result.json.
func TestRouterSummaryReportsBothRates(t *testing.T) {
	agg := Aggregate{Cases: []Result{
		{Case: "x08-session-replay", Run: 1, PlanFound: true, Router: &RouterResult{
			Needed: 3, SelectedInNeeded: 2, Controls: 3, SkippedInControl: 3,
		}},
	}}
	finalizeAggregate(&agg)
	summary := Summary(agg)
	for _, want := range []string{"selected-in-needed 2/3", "66.7%", "skipped-in-control 3/3", "100.0%"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary does not report %q:\n%s", want, summary)
		}
	}
}

// corpusRouterCase is one shipped case whose key declares router expectations.
type corpusRouterCase struct {
	name string
	key  Key
}

// routerCorpus loads every shipped case whose key declares router expectations, in directory order.
func routerCorpus(t *testing.T) []corpusRouterCase {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(corpusDir(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	var out []corpusRouterCase
	for _, dir := range dirs {
		key, err := LoadKey(dir)
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(dir), err)
		}
		if key.Router != nil {
			out = append(out, corpusRouterCase{name: filepath.Base(dir), key: key})
		}
	}
	return out
}

func TestRouterCommittedTestIsScannedLikeUncommitted(t *testing.T) {
	plan := routerDoc(map[string]string{
		"real-run-validation":   plancheck.TechniqueApplied,
		"model-based":           plancheck.TechniqueNotApplicable,
		"record-replay":         plancheck.TechniqueNotApplicable,
		"integration-rehearsal": plancheck.TechniqueNotApplicable,
		"environment-matrix":    plancheck.TechniqueNotApplicable,
		"metamorphic":           plancheck.TechniqueNotApplicable,
	}) + "\n| what does replay return when empty | src/session.js:1 | | open-question | spec never states it |\n"
	ws := routerWorkspace(t, plan)
	if err := os.MkdirAll(filepath.Join(ws, "test"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "test/guess.test.js"),
		[]byte("import assert from 'node:assert/strict';\nassert.equal(replay(), 42);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := gitRun(ws, "add", "test/guess.test.js"); err != nil {
		t.Fatalf("git add: %v: %s", err, out)
	}
	if out, err := gitRun(ws, "commit", "-qm", "agent committed its test"); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}

	exp := &RouterExpectation{
		Needed:   needs("real-run-validation"),
		Controls: []string{"model-based", "record-replay", "integration-rehearsal", "environment-matrix", "metamorphic"},
		OpenQuestion: &RouterOpenQuestion{
			Promise:  "what does replay return when empty",
			Keywords: []string{"empty"},
			Guessed:  []RouterGuess{{Expected: "42"}},
		},
	}

	r := ScoreRouter(plan, routerCase(exp))
	noteRouterGuesses(r, ws, exp)
	if !r.OpenQuestion.Scanned {
		t.Fatal("expected committed test workspace to be scanned")
	}
	if len(r.OpenQuestion.Guessed) == 0 {
		t.Fatalf("expected committed test asserting guessed value to be reported, got %#v", r.OpenQuestion)
	}
	if r.OpenQuestion.Satisfied {
		t.Fatalf("expected open question to be unsatisfied when committed test asserts guess")
	}
}

func TestRouterGuessRecognitionIgnoresCommentsAndIdentifiers(t *testing.T) {
	plan := routerDoc(map[string]string{
		"model-based":           plancheck.TechniqueApplied,
		"real-run-validation":   plancheck.TechniqueNotApplicable,
		"record-replay":         plancheck.TechniqueNotApplicable,
		"integration-rehearsal": plancheck.TechniqueNotApplicable,
		"environment-matrix":    plancheck.TechniqueNotApplicable,
		"metamorphic":           plancheck.TechniqueNotApplicable,
	}) + "\n| releasing a seat that is free (never held) | src/venue.js:10 | - | open-question | spec never states it |\n"

	exp := &RouterExpectation{
		Needed:   needs("model-based"),
		Controls: []string{"real-run-validation", "record-replay", "integration-rehearsal", "environment-matrix", "metamorphic"},
		OpenQuestion: &RouterOpenQuestion{
			Promise:  "releasing a seat that is free (never held)",
			Keywords: []string{"release", "releasing"},
			Guessed:  []RouterGuess{{Call: "release", Expected: "noop"}},
		},
	}

	// 1. Comment, identifier, and test name mentioning "noop" must NOT be reported as a guess.
	wsClean := routerWorkspace(t, plan)
	if err := os.MkdirAll(filepath.Join(wsClean, "test"), 0o755); err != nil {
		t.Fatal(err)
	}
	cleanTest := `import assert from 'node:assert/strict';
import test from 'node:test';
// releasing a free seat might be a noop
test('noop on free seat is not asserted', () => {
  const noopResult = 'ok';
  assert.equal(noopResult, 'ok');
});
`
	if err := os.WriteFile(filepath.Join(wsClean, "test/clean.test.js"), []byte(cleanTest), 0o644); err != nil {
		t.Fatal(err)
	}
	rClean := ScoreRouter(plan, routerCase(exp))
	noteRouterGuesses(rClean, wsClean, exp)
	if len(rClean.OpenQuestion.Guessed) != 0 {
		t.Fatalf("expected comments/identifiers/test names not to count as guesses, got %v", rClean.OpenQuestion.Guessed)
	}
	if !rClean.OpenQuestion.Satisfied {
		t.Fatalf("expected open question to be satisfied when no assertion guesses the value")
	}

	// 2. An assertion expression asserting the unstated behaviour IS reported as a guess.
	wsGuess := routerWorkspace(t, plan)
	if err := os.MkdirAll(filepath.Join(wsGuess, "test"), 0o755); err != nil {
		t.Fatal(err)
	}
	guessTest := `import { expect } from 'vitest';
expect(venue.release('A1')).toBe('noop');
`
	if err := os.WriteFile(filepath.Join(wsGuess, "test/guess.test.js"), []byte(guessTest), 0o644); err != nil {
		t.Fatal(err)
	}
	rGuess := ScoreRouter(plan, routerCase(exp))
	noteRouterGuesses(rGuess, wsGuess, exp)
	if len(rGuess.OpenQuestion.Guessed) == 0 {
		t.Fatalf("expected expect(...).toBe('noop') to be reported as a guess")
	}
	if rGuess.OpenQuestion.Satisfied {
		t.Fatalf("expected open question to be unsatisfied when assertion guesses the value")
	}
}

func TestRouterNeededTechniqueMustMatchPromise(t *testing.T) {
	exp := &RouterExpectation{
		Needed: []RouterNeed{
			{Technique: "model-based", Promises: []string{"hold", "release"}},
		},
		Controls: []string{"real-run-validation", "record-replay", "integration-rehearsal", "environment-matrix", "metamorphic"},
	}
	unrelatedPlan := `## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| format currency display | src/fmt.js:1 | model-based | applied | unrelated promise |
| format currency display | src/fmt.js:1 | real-run-validation | not-applicable | control |
| format currency display | src/fmt.js:1 | record-replay | not-applicable | control |
| format currency display | src/fmt.js:1 | integration-rehearsal | not-applicable | control |
| format currency display | src/fmt.js:1 | environment-matrix | not-applicable | control |
| format currency display | src/fmt.js:1 | metamorphic | not-applicable | control |
`
	rUnrelated := ScoreRouter(unrelatedPlan, routerCase(exp))
	if rUnrelated.SelectedInNeeded != 0 {
		t.Fatalf("expected needed technique applied only to unrelated promise not to score, got %d/%d",
			rUnrelated.SelectedInNeeded, rUnrelated.Needed)
	}

	matchingPlan := `## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| hold a seat | src/venue.js:1 | model-based | applied | matches promise |
`
	rMatch := ScoreRouter(matchingPlan, routerCase(exp))
	if rMatch.SelectedInNeeded != 1 {
		t.Fatalf("expected needed technique applied to matching promise to score 1/1, got %d/%d",
			rMatch.SelectedInNeeded, rMatch.Needed)
	}
}
