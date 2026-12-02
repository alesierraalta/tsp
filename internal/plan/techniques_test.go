package plan

import (
	"fmt"
	"strings"
	"testing"
)

// routerPlan is a plan whose breadth is done, so any gap it reports comes from the technique decisions added to it
// and nothing else. Without it a test could pass on an unrelated omission and prove nothing about the router.
func routerPlan(decisions string) string {
	swept := fmt.Sprintf(layerMatrix, "done", "done", "done", "done", "done")
	targets := fmt.Sprintf(ranked, "done", "done")
	return targets + swept + decisions
}

const applicableDecisions = `## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| reject a negative amount | src/pay.js:12 | real-run-validation | applied | the refusal is visible at the public CLI |
| reject a negative amount | src/pay.js:12 | integration-rehearsal | not-applicable | the change is committed alone on a single-commit repository |
| reject a negative amount | src/pay.js:12 | model-based | not-applicable | a refusal is one operation, with no state that changes across a sequence |
| reject a negative amount | src/pay.js:12 | record-replay | not-applicable | there is no recorded baseline whose differences would mean anything |
| reject a negative amount | src/pay.js:12 | environment-matrix | not-applicable | the promise does not depend on the platform it runs on |
| reject a negative amount | src/pay.js:12 | metamorphic | not-applicable | the expected result is stated, so no relation stands in for it |
| retry the upload | src/upload.js:40 | real-run-validation | applied | the retry budget is observable through the public upload command |
| retry the upload | src/upload.js:40 | integration-rehearsal | not-applicable | the change is committed alone on a single-commit repository |
| retry the upload | src/upload.js:40 | model-based | applied | the retry budget is state that changes across attempts |
| retry the upload | src/upload.js:40 | record-replay | not-applicable | there is no recorded baseline whose differences would mean anything |
| retry the upload | src/upload.js:40 | environment-matrix | not-applicable | the promise does not depend on the platform it runs on |
| retry the upload | src/upload.js:40 | metamorphic | not-applicable | the expected result is stated, so no relation stands in for it |
`

// A promise that decided one technique and said nothing about the others has not routed it: an omitted technique
// and one judged inapplicable read the same, and the omission is where a needed check disappears.
func TestEveryPromiseDecidesEveryTechnique(t *testing.T) {
	partial := routerPlan(`## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| reject a negative amount | src/pay.js:12 | real-run-validation | applied | the refusal is visible at the public CLI |
`)
	_, problems := TechniqueDecisionsFor(partial)
	if len(problems) != 1 {
		t.Fatalf("problems = %v, want one naming the techniques the promise never decided", problems)
	}
	for _, want := range []string{"says nothing about", "integration-rehearsal", "model-based", "record-replay", "environment-matrix", "metamorphic"} {
		if !strings.Contains(problems[0], want) {
			t.Errorf("problem %q does not name %q", problems[0], want)
		}
	}
	if strings.Contains(problems[0], "real-run-validation") {
		t.Errorf("problem %q blames the technique that was decided", problems[0])
	}

	// The control: the same promise deciding all six owes nothing, so the failure above is the omission.
	if _, problems := TechniqueDecisionsFor(routerPlan(applicableDecisions)); len(problems) != 0 {
		t.Fatalf("problems = %v, want a promise that decided every technique to owe nothing", problems)
	}
}

// The table's vocabulary is closed: a name nobody routes to would sit in the plan looking like a decision while the
// technique it was meant to be stays undecided.
func TestUnknownTechniqueIsRefused(t *testing.T) {
	doc := routerPlan(strings.Replace(applicableDecisions, "| record-replay |", "| record-and-replay |", 1))
	_, problems := TechniqueDecisionsFor(doc)
	if len(problems) != 1 || !strings.Contains(problems[0], "is not a technique") || !strings.Contains(problems[0], "record-replay") {
		t.Fatalf("problems = %v, want one refusing the unknown name and listing the vocabulary", problems)
	}
}

// Two rows for one decision make the reader pick which one counts, and the plan stops being the record it claims to
// be.
func TestDuplicateDecisionIsRefused(t *testing.T) {
	doc := routerPlan(applicableDecisions + "| reject a negative amount | src/pay.js:12 | model-based | applied | it may apply after all |\n")
	_, problems := TechniqueDecisionsFor(doc)
	if len(problems) != 1 || !strings.Contains(problems[0], "more than once") || !strings.Contains(problems[0], "model-based") {
		t.Fatalf("problems = %v, want one refusing the repeated decision", problems)
	}
}

// An open question means the expected result is unknown, so a technique decision beside it claims the answer the
// question is waiting for.
func TestOpenQuestionCannotAlsoDecideATechnique(t *testing.T) {
	doc := routerPlan(`## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| rounding of a partial refund | docs/refunds.md | - | open-question | the requirement never states which side rounds |
| rounding of a partial refund | docs/refunds.md | metamorphic | applied | a relation would compare both sides |
`)
	_, problems := TechniqueDecisionsFor(doc)
	if len(problems) != 1 || !strings.Contains(problems[0], "also decides") {
		t.Fatalf("problems = %v, want one refusing a decision beside an open question", problems)
	}
}

// A decision is what somebody can read later: applied and skipped both say why, so the table records a decision
// rather than a label.
func TestTechniqueDecisionNeedsAReason(t *testing.T) {
	doc := routerPlan(`## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| reject a negative amount | src/pay.js:12 | model-based | not-applicable | |
`)
	_, problems := TechniqueDecisionsFor(doc)
	if len(problems) != 1 || !strings.Contains(problems[0], "carries no reason") {
		t.Fatalf("problems = %v, want one naming the missing reason", problems)
	}
}

// An open question says the written requirement does not state the expected result. Naming a technique there would
// claim the answer that has not been given, so the row must leave it blank.
func TestOpenQuestionChoosesNoTechnique(t *testing.T) {
	withTechnique := routerPlan(`## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| rounding of a partial refund | docs/refunds.md | metamorphic | open-question | the requirement never states which side rounds |
`)
	if _, problems := TechniqueDecisionsFor(withTechnique); len(problems) != 1 || !strings.Contains(problems[0], "no technique can be chosen") {
		t.Fatalf("problems = %v, want one refusing a technique on an open question", problems)
	}

	declared := routerPlan(`## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| rounding of a partial refund | docs/refunds.md | - | open-question | the requirement never states which side rounds |
`)
	decisions, problems := TechniqueDecisionsFor(declared)
	if len(problems) != 0 || len(decisions) != 1 || !decisions[0].OpenQuestion() {
		t.Fatalf("decisions = %+v, problems = %v, want one open question and no problem", decisions, problems)
	}
}

// An open question is owed, and it is owed however the rest of the plan reads: the run cannot report coverage while
// a promise has no expected result to check.
func TestOpenQuestionIsOwedAndReported(t *testing.T) {
	doc := routerPlan(`## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| rounding of a partial refund | docs/refunds.md | - | open-question | the requirement never states which side rounds |
`)
	gaps, err := GapsIn(doc)
	if err != nil {
		t.Fatalf("GapsIn: %v", err)
	}
	if len(gaps.OpenQuestions) != 1 || !strings.Contains(gaps.OpenQuestions[0], "line") {
		t.Fatalf("open questions = %v, want the promise with its line", gaps.OpenQuestions)
	}
	if !gaps.Any() {
		t.Fatal("an open question left the run complete; a promise nobody can check is still owed")
	}
	if report := gaps.Report(); !strings.Contains(report, "open question, nothing asserted until it is answered") {
		t.Fatalf("report does not name the open question:\n%s", report)
	}

	// The control: the same plan with every promise decided owes nothing, so the verdict above is the open
	// question and not this fixture.
	decided, err := GapsIn(routerPlan(applicableDecisions))
	if err != nil {
		t.Fatalf("GapsIn: %v", err)
	}
	if len(decided.OpenQuestions) != 0 || len(decided.TechniqueProblems) != 0 || decided.Any() {
		t.Fatalf("gaps = %+v, want a decided plan to owe nothing", decided)
	}
}

// A decision outside the vocabulary decides nothing, and a table without the columns to hold a decision cannot be
// read: both fail closed instead of reading as a plan that decided.
func TestTechniqueTableMustDecideSomething(t *testing.T) {
	unknown := routerPlan(`## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| reject a negative amount | src/pay.js:12 | model-based | maybe | it may apply |
`)
	if _, problems := TechniqueDecisionsFor(unknown); len(problems) != 1 || !strings.Contains(problems[0], "is not a decision") {
		t.Fatalf("problems = %v, want one naming the unrecognized decision", problems)
	}

	short := routerPlan(`## Technique decisions

| Promise | Technique |
|---|---|
| reject a negative amount | model-based |
`)
	_, problems := TechniqueDecisionsFor(short)
	if len(problems) != 2 || !strings.Contains(problems[0], "no Decision column") && !strings.Contains(problems[0], "no Reason column") {
		t.Fatalf("problems = %v, want the two missing columns named", problems)
	}
}

// A plan written before the router existed carries no section, and that is not a table nobody could read: the
// package must not invent a problem for a decision it was never given the chance to record.
func TestPlanWithoutTechniqueSectionIsNotAProblem(t *testing.T) {
	gaps, err := GapsIn(routerPlan(""))
	if err != nil {
		t.Fatalf("GapsIn: %v", err)
	}
	if len(gaps.TechniqueProblems) != 0 || len(gaps.OpenQuestions) != 0 || gaps.Any() {
		t.Fatalf("gaps = %+v, want a plan without the section to owe nothing", gaps)
	}
}
