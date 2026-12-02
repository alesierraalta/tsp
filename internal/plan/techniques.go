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
			Technique: strings.TrimSpace(cell(r.cells, iTechnique)),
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
	return out, problems
}
