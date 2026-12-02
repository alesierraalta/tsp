package plan

import (
	"fmt"
	"strings"
)

// The router decides, promise by promise, which verification technique applies, instead of running every technique
// everywhere or running none where one is needed. The plan is where that decision is recorded, because the plan is
// what a later reviewer and `tsp plan gaps` read: a technique nobody decided about is indistinguishable from one
// nobody thought of.
//
// A promise whose expected result the written requirement never states is recorded as an open question, and nothing
// is asserted about it. A guessed value in a test is a rule nobody wrote, enforced against the code.

// TechniqueDecisionsSection names the section that holds one row per promise and technique.
const TechniqueDecisionsSection = "Technique decisions"

// The decision vocabulary. Applied means the technique runs for that promise; not-applicable means it does not and
// the row says why; open-question means the promise has no stated expected result, so no technique can be chosen
// until the operator answers.
const (
	TechniqueApplied       = "applied"
	TechniqueNotApplicable = "not-applicable"
	TechniqueOpenQuestion  = "open-question"
)

// noTechnique is the Technique cell of an open question: a promise with no stated expected result has nothing to
// check yet, so naming a technique there would claim a decision the answer has not been given for.
const noTechnique = "-"

// TechniqueNames is the vocabulary the table decides in. Every promise decides every one of them, applied or not
// applicable with its reason, because a technique nobody wrote about and a technique somebody judged inapplicable
// read the same to a later reviewer. Change-impact ordering and mutation controls are not here: the first ranks
// what to check, the second is part of every pin, and neither is a technique a promise chooses between.
var TechniqueNames = []string{
	"real-run-validation",
	"integration-rehearsal",
	"model-based",
	"record-replay",
	"environment-matrix",
	"metamorphic",
}

// isTechnique reports whether a name is one the table may decide.
func isTechnique(name string) bool {
	for _, known := range TechniqueNames {
		if name == known {
			return true
		}
	}
	return false
}

// TechniqueDecision is one row of the Technique decisions table.
type TechniqueDecision struct {
	Promise   string `json:"promise"`
	Technique string `json:"technique"`
	Decision  string `json:"decision"`
	Reason    string `json:"reason"`
	Line      int    `json:"line"`
}

// OpenQuestion reports whether the row asks the operator for an expected result instead of deciding a technique.
func (d TechniqueDecision) OpenQuestion() bool { return d.Decision == TechniqueOpenQuestion }

// TechniqueDecisionsFor reads the decisions a plan records, with every way the table breaks its own contract. A plan
// that carries no such section owes nothing here: the section became part of the contract before every plan that
// exists had been written, so demanding it would refuse somebody else's older plan for a decision nobody asked it
// for. What it does demand is that a section somebody wrote is readable and says something.
func TechniqueDecisionsFor(doc string) ([]TechniqueDecision, []string) {
	return techniqueDecisions(strings.Split(doc, "\n"))
}

// techniqueDecisions reads the section out of an already masked document.
func techniqueDecisions(lines []string) ([]TechniqueDecision, []string) {
	scan := scanSection(lines, TechniqueDecisionsSection)
	if scan.header == nil {
		return nil, nil
	}
	iPromise := columnIndex(scan.header, "promise")
	iTechnique := columnIndex(scan.header, "technique")
	iDecision := columnIndex(scan.header, "decision")
	iReason := columnIndex(scan.header, "reason")
	var problems []string
	for _, c := range []struct {
		index int
		name  string
	}{{iPromise, "Promise"}, {iTechnique, "Technique"}, {iDecision, "Decision"}, {iReason, "Reason"}} {
		if c.index < 0 {
			problems = append(problems, fmt.Sprintf("the %s table has no %s column, so its rows decide nothing", TechniqueDecisionsSection, c.name))
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	if _, message := interruptedTable(TechniqueDecisionsSection, scan); message != "" {
		problems = append(problems, message)
	}
	var out []TechniqueDecision
	for _, r := range scan.rows {
		d := TechniqueDecision{
			Promise:   strings.TrimSpace(cell(r.cells, iPromise)),
			Technique: strings.ToLower(strings.TrimSpace(cell(r.cells, iTechnique))),
			Decision:  strings.ToLower(strings.TrimSpace(cell(r.cells, iDecision))),
			Reason:    strings.TrimSpace(cell(r.cells, iReason)),
			Line:      r.line,
		}
		if d.Promise == "" {
			problems = append(problems, fmt.Sprintf("(line %d): a %s row names no promise, so it decides nothing", r.line, TechniqueDecisionsSection))
			continue
		}
		switch d.Decision {
		case TechniqueApplied, TechniqueNotApplicable:
			if d.Technique == "" || d.Technique == noTechnique {
				problems = append(problems, fmt.Sprintf("(line %d): %s on %q names no technique", r.line, d.Decision, quote(d.Promise)))
				continue
			}
			if !isTechnique(d.Technique) {
				problems = append(problems, fmt.Sprintf("(line %d): %q is not a technique on %q: use one of %s",
					r.line, quote(d.Technique), quote(d.Promise), strings.Join(TechniqueNames, ", ")))
				continue
			}
		case TechniqueOpenQuestion:
			// The decision the answer has not been given for: naming a technique here claims a choice nobody made.
			if d.Technique != noTechnique {
				problems = append(problems, fmt.Sprintf("(line %d): open question on %q names the technique %q, but no technique can be chosen before its expected result is stated: write %s",
					r.line, quote(d.Promise), quote(d.Technique), noTechnique))
				continue
			}
		default:
			problems = append(problems, fmt.Sprintf("(line %d): %q is not a decision on %q: use %s, %s or %s",
				r.line, quote(d.Decision), quote(d.Promise), TechniqueApplied, TechniqueNotApplicable, TechniqueOpenQuestion))
			continue
		}
		if d.Reason == "" {
			problems = append(problems, fmt.Sprintf("(line %d): %s on %q carries no reason: a technique applied and a technique skipped are decisions somebody has to be able to read",
				r.line, d.Decision, quote(d.Promise)))
		}
		out = append(out, d)
	}
	if len(problems) > 0 {
		return out, problems
	}
	return out, decideEveryTechnique(out)
}

// decideEveryTechnique refuses a promise that decided some techniques and stayed silent about the rest: an omitted
// technique and one somebody judged inapplicable read the same, and the omission is how a defect the promise needed
// a technique for ships. An open question is exempt, because no technique can be chosen before its expected result
// is stated; deciding one beside it would claim the answer the question is still waiting for.
func decideEveryTechnique(rows []TechniqueDecision) []string {
	var problems, order []string
	byPromise := map[string][]TechniqueDecision{}
	for _, r := range rows {
		if _, seen := byPromise[r.Promise]; !seen {
			order = append(order, r.Promise)
		}
		byPromise[r.Promise] = append(byPromise[r.Promise], r)
	}
	for _, promise := range order {
		group := byPromise[promise]
		var open bool
		var decided []string
		for _, r := range group {
			open = open || r.OpenQuestion()
			decided = append(decided, r.Technique)
		}
		if open {
			if len(group) > 1 {
				problems = append(problems, fmt.Sprintf("%q is recorded as an open question and also decides %s: until its expected result is stated no technique can be chosen",
					quote(promise), strings.Join(decided, ", ")))
			}
			continue
		}
		count := map[string]int{}
		for _, name := range decided {
			count[name]++
		}
		var missing []string
		for _, name := range TechniqueNames {
			switch count[name] {
			case 0:
				missing = append(missing, name)
			case 1:
			default:
				problems = append(problems, fmt.Sprintf("%q decides %s more than once: two rows for one decision leave the reader to guess which one counts",
					quote(promise), name))
			}
		}
		if len(missing) > 0 {
			problems = append(problems, fmt.Sprintf("%q says nothing about %s: every promise decides every technique, applied or not applicable with its reason",
				quote(promise), strings.Join(missing, ", ")))
		}
	}
	return problems
}
