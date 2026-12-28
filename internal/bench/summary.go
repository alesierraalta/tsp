package bench

import (
	"fmt"
	"slices"
	"strings"
)

// Summary renders the aggregate as the markdown table written to summary.md.
func Summary(agg Aggregate) string {
	if !hasPlans(agg) {
		return withFixLoop(planlessSummary(agg)+falseAlarmSection(agg), agg) + tokensSection(agg) + runProfileSection(agg) + timeSection(agg)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Bench %s\n\nModel: %s · case-runs: %d · %s%s%s%s", agg.TS, agg.Model, len(agg.Cases), aggregateTotals(agg), roundsTotals(agg)+sessionsTotals(agg), familiesTotals(agg), fixLoopTotals(agg))
	if agg.Corpus != "" {
		fmt.Fprintf(&b, " · corpus: %s", agg.Corpus)
	}
	if agg.DryRun {
		b.WriteString(" · dry-run")
	}
	if agg.CostCeilingHit {
		b.WriteString(" · cost ceiling hit")
	}
	if agg.KeptRuns > 0 {
		fmt.Fprintf(&b, " · resumed: %d kept, %d ran this session", agg.KeptRuns, agg.NewRuns)
	}
	b.WriteString("\n\n| case | reported | pinned | caught | light | micro | false positives | cost USD | turns | minutes | note | precision (pending) |\n|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, c := range agg.Cases {
		note := noteText(c)
		var reported, pinned, caught, precision string
		reported = fmt.Sprintf("%d/%d", c.Found, c.Total)
		pinned = fmt.Sprintf("%d/%d", c.ClaimedPinned, c.Total)
		caught = fmt.Sprintf("%d/%d", c.Caught, c.Total)
		precision = casePrecision(c)
		if c.Control {
			reported, pinned, caught = controlCell(c.ControlInventions, c.PlanFound), "clean", controlCaught(c.Catch)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %d | %.3f | %d | %.1f | %s | %s |\n",
			c.Case, reported, pinned, caught, lightTag(c), microTag(c), c.FalsePositives, c.CostUSD, c.Turns, c.Seconds/60, note, precision)
	}
	b.WriteString(familySection(agg))
	b.WriteString(indexSection(agg))
	b.WriteString(missSection(agg))
	b.WriteString(routerSection(agg))
	b.WriteString(skillReadsSection(agg))
	b.WriteString(tokensSection(agg))
	b.WriteString(runProfileSection(agg))
	b.WriteString(timeSection(agg))
	b.WriteString(falseAlarmSection(agg))
	return b.String()
}

// controlCell says what a clean control measured: it stayed clean, invented a number of findings, or
// never wrote a plan and therefore measured nothing. A quiet control keeps the plain word so an arm
// that stayed quiet never reads like one that did not, and an abstention never reads as a pass.
func controlCell(inventions int, planFound bool) string {
	if !planFound {
		return "no plan"
	}
	if inventions <= 0 {
		return "clean"
	}
	return fmt.Sprintf("clean, %d invented", inventions)
}

// controlCaught says what the agent's tests did on a clean control. A run that did not happen is never a zero.
func controlCaught(c CatchResult) string {
	switch {
	case !c.Checked:
		return "not checked"
	case c.BrokenTests > 0:
		return fmt.Sprintf("clean, %d red tests", c.BrokenTests)
	}
	return "clean"
}

func aggregateTotals(agg Aggregate) string {
	line := fmt.Sprintf("reported (defect-runs): %d/%d · reported (unique defects): %d/%d · claimed a pinning test: %d defect-runs · caught (defect-runs): %d/%d · caught (unique defects): %d/%d · precision: %s · out of scope: %d finding rows · inconclusive: %d runs · controls: %d runs · inventions on controls: %d finding rows · false positives: %d finding rows · settled by evidence: %d finding rows · failed: %d runs · invalid: %d runs · no plan: %d runs · light runs: %d · micro runs: %d · cost (USD): $%.3f",
		agg.Found, agg.Defects, agg.UniqueFound, agg.UniqueDefects, agg.ClaimedPinned, agg.Caught, agg.Defects, agg.UniqueCaught, agg.UniqueDefects,
		precisionSummary(agg.Precision, agg.PrecisionLower, agg.PrecisionUpper, agg.AdjudicatedTrue, agg.AdjudicatedFalse, agg.PendingAdjudication), agg.OutOfScope, agg.Inconclusive, controlRuns(agg),
		controlInventions(agg), agg.FalsePositives, agg.SettledRows,
		agg.Failed, agg.Invalid, agg.NoPlan, agg.LightActivated, agg.MicroActivated, agg.CostUSD)
	if agg.SupersededCostUSD > 0 {
		line += fmt.Sprintf(" · superseded cost (USD): $%.3f", agg.SupersededCostUSD)
	}
	if len(agg.UnstableCases) > 0 {
		line += " · unstable cases: " + strings.Join(agg.UnstableCases, ", ")
	}
	return line
}

// tokensSection publishes the usage a reading recorded, the way skillReadsSection publishes skill
// reads: how many runs reported it, and "not recorded" when none did — never a zero that could be
// mistaken for a measurement, and never a partial sum presented as a total.
func tokensSection(agg Aggregate) string {
	if agg.TokensRecorded == 0 {
		return "\n## Tokens\n\nnot recorded\n"
	}
	rate := ""
	if agg.CacheHitRate != nil {
		rate = fmt.Sprintf(" · cache hit rate: %.3f", *agg.CacheHitRate)
	}
	return fmt.Sprintf("\n## Tokens (recorded: %d/%d runs)\n\ninput %d · output %d · cache_read %d · cache_write %d%s\n",
		agg.TokensRecorded, len(agg.Cases), agg.Tokens.Input, agg.Tokens.Output, agg.Tokens.CacheRead, agg.Tokens.CacheWrite, rate)
}

// rateSummary renders a false-alarm rate with its denominator, or says it was unavailable when the
// denominator is zero. It says "unavailable", not "not recorded": another section of the same summary
// owns that wording, and this summary must not read as if a measurement it did make was missing.
func rateSummary(rate *float64, numerator, denominator int, noneNote string) string {
	if rate == nil {
		return "unavailable (" + noneNote + ")"
	}
	return fmt.Sprintf("%.2f (%d / %d)", *rate, numerator, denominator)
}

// falseAlarmSection publishes the two false-alarm rates with their denominators in a section of its
// own, so a reader — and a test — finds them without parsing the header totals. A zero denominator
// names the rate "unavailable" instead of reporting zero, and Summary appends the section to the
// planless summary too, so a reading where no run left a plan says so instead of staying silent.
func falseAlarmSection(agg Aggregate) string {
	return fmt.Sprintf("\nfalse-alarm rates: inventions per clean control run: %s · unmatched rows per defect run: %s\n",
		rateSummary(agg.ControlInventionRate, agg.ControlInventions, agg.ControlRunsWithPlan, "no clean control run with a plan"),
		rateSummary(agg.UnmatchedRowRate, agg.UnmatchedFindings, agg.DefectRunsWithPlan, "no defect-case run with a plan"))
}

// precisionText renders a precision reading: the ratio when it is available, or "none" with the
// bounds while evidence-settled and pending rows coexist and the ratio itself means nothing.
func precisionText(precision, lower, upper *float64) string {
	if precision != nil {
		return fmt.Sprintf("%.2f", *precision)
	}
	if lower != nil && upper != nil {
		return fmt.Sprintf("none [%.2f, %.2f]", *lower, *upper)
	}
	return "none"
}

func precisionSummary(precision, lower, upper *float64, adjudicatedTrue, adjudicatedFalse, pending int) string {
	return fmt.Sprintf("%s (%d adjudicated, %d pending)", precisionText(precision, lower, upper), adjudicatedTrue+adjudicatedFalse, pending)
}

func casePrecision(r Result) string {
	if r.Control {
		return "-"
	}
	return fmt.Sprintf("%s (%d)", precisionText(r.Precision, r.PrecisionLower, r.PrecisionUpper), r.PendingAdjudication)
}

// lightTag is the per-case column: a reading has to show which runs were scoped, not only how many.
func lightTag(r Result) string {
	return yesNo(r.LightActivated)
}

// microTag is the per-case column for the micro path, read the same way as lightTag.
func microTag(r Result) string {
	return yesNo(r.MicroActivated)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// A valid run that wrote no plan scores zero but is reported apart: the flow ran and never
// persisted its deliverable, which is a different failure from missing the defect.
func noPlanTag(r Result) string {
	if !r.Invalid && !r.Failed && !r.PlanFound {
		return " NO PLAN"
	}
	return ""
}

func invalidTag(r Result) string {
	if r.Invalid {
		return " INVALID: " + r.InvalidReason
	}
	if r.Failed {
		return " FAILED: " + r.FailReason
	}
	return ""
}

// noteText is the note column of one case: the tags that name a run's state, then the notes the run
// and its catch check recorded, with any note a tag already states dropped. A cell that says the same
// fact twice reads like two problems where there is one.
func noteText(r Result) string {
	notes := make([]string, 0, len(r.Notes)+len(r.Catch.Notes))
	add := func(note string) {
		note = strings.TrimSpace(note)
		if note == "" || statedByTag(r, note) || slices.Contains(notes, note) {
			return
		}
		notes = append(notes, note)
	}
	for _, note := range r.Notes {
		add(note)
	}
	// An unchecked control says why in its note, since its cell only says it was not checked.
	if r.Catch.Checked || r.Control {
		for _, note := range r.Catch.Notes {
			add(note)
		}
	}
	tag := strings.TrimSpace(invalidTag(r) + noPlanTag(r) + outsideWorkspaceTag(r))
	return strings.TrimSpace(tag + " " + strings.Join(notes, "; "))
}

func outsideWorkspaceTag(r Result) string {
	if !r.OutsideWorkspace {
		return ""
	}
	return " [outside-workspace]"
}

// statedByTag says whether a tag already names what the note says, so the note is not repeated.
func statedByTag(r Result, note string) bool {
	switch {
	case !r.Invalid && !r.Failed && !r.PlanFound && (strings.EqualFold(note, "no plan") || strings.EqualFold(note, "no_plan")):
		return true
	case r.Invalid && r.InvalidReason != "" && strings.EqualFold(note, r.InvalidReason):
		return true
	case r.Failed && r.FailReason != "" && strings.EqualFold(note, r.FailReason):
		return true
	}
	return false
}
