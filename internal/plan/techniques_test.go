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
| retry the upload | src/upload.js:40 | model-based | not-applicable | the upload keeps no state across attempts |
`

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
