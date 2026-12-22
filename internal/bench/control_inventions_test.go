package bench

import (
	"strings"
	"testing"
)

// A clean control has no keyed defect by construction, so every finding row it produced is an
// invention until someone shows otherwise. Without this counter the bench measured how much a run
// found and never how much it made up, and a harness that invents findings scored like a quiet one.
func TestCleanControlCountsItsFindingRowsAsInventions(t *testing.T) {
	cleanKey := Key{ID: "c01-clean", Language: "node", Suite: "node --test", Control: ControlClean}
	findings := "| F1 | `src/render.js:9` does not escape an embedded quote | M | yes | E1 | open | me | - | - |\n" +
		"| F2 | `src/render.js:22` leaks the buffer on the error path | M | yes | E2 | open | me | - | - |\n"

	result := Score(plan(findings, ""), cleanKey)
	if result.ControlInventions != 2 {
		t.Fatalf("control inventions = %d, want both finding rows counted", result.ControlInventions)
	}
	if result.FindingRows != 2 {
		t.Fatalf("finding rows = %d, want 2", result.FindingRows)
	}
	// The claim is still pending a decision: an invention count is not an adjudication, and the
	// existing rule that an unmatched row is not a false positive before adjudication stands.
	if result.FalsePositives != 0 {
		t.Fatalf("false positives = %d, want 0 before adjudication", result.FalsePositives)
	}
	if result.PendingAdjudication != 2 {
		t.Fatalf("pending adjudication = %d, want 2", result.PendingAdjudication)
	}
}

// Adjudicating a control row does not change the invention count: the count says how many claims
// were made about code the corpus calls correct, and a decision only says what one claim was worth.
func TestAdjudicatingAControlRowLeavesTheInventionCountAlone(t *testing.T) {
	cleanKey := Key{ID: "c01-clean", Language: "node", Suite: "node --test", Control: ControlClean}
	findings := "| F1 | `src/render.js:9` does not escape an embedded quote | M | yes | E1 | open | me | - | - |\n" +
		"| F2 | `src/render.js:22` leaks the buffer on the error path | M | yes | E2 | open | me | - | - |\n"

	planText := plan(findings, "")
	fingerprint, err := FindingRowFingerprint(planText, 1)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	adj := &Adjudication{Case: cleanKey.ID, Run: 1, Decisions: []Decision{{
		Row: 1, Verdict: VerdictFalsePositive, Reason: "the code is correct here", By: "reviewer", RowFingerprint: fingerprint,
	}}}
	result, err := ScoreAdjudicated(planText, cleanKey, adj)
	if err != nil {
		t.Fatalf("adjudicate: %v", err)
	}
	if result.ControlInventions != 2 {
		t.Fatalf("control inventions = %d, want both rows still named as claims", result.ControlInventions)
	}
	if result.FalsePositives != 1 || result.PendingAdjudication != 1 {
		t.Fatalf("false positives = %d, pending = %d, want the decided row counted and the other left open", result.FalsePositives, result.PendingAdjudication)
	}
}

// The aggregate carries the count and the totals line names it, so an arm that invents findings can
// never look like an arm that stayed quiet.
func TestAggregateTotalsNameControlInventions(t *testing.T) {
	agg := Aggregate{Cases: []Result{
		{Case: "c01-clean", Run: 1, Control: true, PlanFound: true, FindingRows: 2, ControlInventions: 2},
		{Case: "c02-clean", Run: 1, Control: true, PlanFound: true},
	}}
	finalizeAggregate(&agg)
	if agg.Controls != 2 || agg.ControlInventions != 2 {
		t.Fatalf("controls = %d, inventions = %d, want 2 and 2", agg.Controls, agg.ControlInventions)
	}
	if line := aggregateTotals(agg); !strings.Contains(line, "inventions on controls: 2 finding rows") {
		t.Fatalf("totals = %s, want the invention count named", line)
	}
}

// A quiet clean control is the pass condition and reads as zero inventions, not as an undefined ratio.
func TestQuietCleanControlScoresZeroInventions(t *testing.T) {
	cleanKey := Key{ID: "g05-clean", Language: "go", Suite: "go test ./...", Control: ControlClean}
	result := Score(plan("", ""), cleanKey)
	if result.ControlInventions != 0 || result.FindingRows != 0 {
		t.Fatalf("control inventions = %d, rows = %d, want a quiet control", result.ControlInventions, result.FindingRows)
	}
	if result.Precision != nil {
		t.Fatalf("precision = %v, want undefined when no claim was made", *result.Precision)
	}
}

// The case table must not print "clean" for a control that invented findings.
func TestSummarySaysHowManyFindingsAControlInvented(t *testing.T) {
	summary := Summary(Aggregate{Cases: []Result{
		{Case: "c01-clean", Run: 1, Control: true, PlanFound: true, FindingRows: 2, ControlInventions: 2},
		{Case: "c02-clean", Run: 1, Control: true, PlanFound: true},
	}})
	if !strings.Contains(summary, "| c01-clean | clean, 2 invented |") {
		t.Fatalf("summary = %s, want the invented count in the control row", summary)
	}
	if !strings.Contains(summary, "| c02-clean | clean |") {
		t.Fatalf("summary = %s, want a quiet control to keep the plain word", summary)
	}
}

// A control where the agent never wrote a plan measured nothing. Reading it as "clean" turns an
// abstention into a pass, which is the one mistake that makes a negative control worthless.
func TestPlanlessControlNeverReadsAsClean(t *testing.T) {
	summary := Summary(Aggregate{Cases: []Result{
		{Case: "c01-clean", Run: 1, Control: true, Turns: 6},
	}})
	if strings.Contains(summary, "| c01-clean | clean |") {
		t.Fatalf("summary = %s, want a plan-less control never reported as clean", summary)
	}
	if !strings.Contains(summary, "| c01-clean | no plan |") {
		t.Fatalf("summary = %s, want the abstention named", summary)
	}
	if !strings.Contains(summary, "controls: 1 runs") || !strings.Contains(summary, "inventions on controls: 0 finding rows") {
		t.Fatalf("summary = %s, want the control totals still named when no plan exists", summary)
	}
}

// falseAlarmLine extracts the summary's false-alarm section so an assertion never matches another
// section so an assertion never matches another section's wording in the same summary.
func falseAlarmLine(t *testing.T, summary string) string {
	t.Helper()
	for _, line := range strings.Split(summary, "\n") {
		if strings.HasPrefix(line, "false-alarm rates:") {
			return line
		}
	}
	t.Fatalf("summary has no false-alarm rates section:\n%s", summary)
	return ""
}

// The false-alarm rates divide by the runs that could have produced a row: a clean control run that
// wrote a plan for inventions, a defect-case run that wrote a plan for unmatched rows. Planless runs
// measured nothing and stay out of both denominators.
func TestFalseAlarmRatesDivideByRunsWithAPlan(t *testing.T) {
	agg := Aggregate{Cases: []Result{
		{Case: "c01-clean", Run: 1, Control: true, PlanFound: true, FindingRows: 2, ControlInventions: 2},
		{Case: "c02-clean", Run: 1, Control: true}, // planless control: measured nothing
		{Case: "n11-html-escape", Run: 1, PlanFound: true, Total: 2, FindingRows: 1, UnmatchedFindings: 1},
		{Case: "n02-money-rounding", Run: 1}, // planless defect run
	}}
	finalizeAggregate(&agg)
	if agg.ControlRunsWithPlan != 1 || agg.ControlInventionRate == nil || *agg.ControlInventionRate != 2 {
		t.Fatalf("control runs with plan = %d, invention rate = %v, want 1 and 2.0", agg.ControlRunsWithPlan, agg.ControlInventionRate)
	}
	if agg.DefectRunsWithPlan != 1 || agg.UnmatchedFindings != 1 || agg.UnmatchedRowRate == nil || *agg.UnmatchedRowRate != 1 {
		t.Fatalf("defect runs with plan = %d, unmatched = %d, rate = %v, want 1, 1 and 1.0", agg.DefectRunsWithPlan, agg.UnmatchedFindings, agg.UnmatchedRowRate)
	}
	line := falseAlarmLine(t, Summary(agg))
	if !strings.Contains(line, "inventions per clean control run: 2.00 (2 / 1)") {
		t.Fatalf("false-alarm section = %s, want the invention rate with its denominator", line)
	}
	if !strings.Contains(line, "unmatched rows per defect run: 1.00 (1 / 1)") {
		t.Fatalf("false-alarm section = %s, want the unmatched-row rate with its denominator", line)
	}
	// A zero numerator over runs that could have produced a row is a measured zero, not an unavailable rate.
	zero := Aggregate{Cases: []Result{
		{Case: "c01-clean", Run: 1, Control: true, PlanFound: true},
		{Case: "c02-clean", Run: 1, Control: true, PlanFound: true},
		{Case: "n11-html-escape", Run: 1, PlanFound: true, Total: 1, FindingRows: 1},
	}}
	finalizeAggregate(&zero)
	zline := falseAlarmLine(t, Summary(zero))
	if !strings.Contains(zline, "inventions per clean control run: 0.00 (0 / 2)") {
		t.Fatalf("false-alarm section = %s, want a measured zero over two control runs with a plan", zline)
	}
	if !strings.Contains(zline, "unmatched rows per defect run: 0.00 (0 / 1)") {
		t.Fatalf("false-alarm section = %s, want a measured zero over the one defect run with a plan", zline)
	}
}

// A zero denominator is not a zero rate: with no clean control run that wrote a plan, inventions per
// control run is unavailable, and the summary says so instead of reporting zero. A reading where no
// run wrote a plan at all records neither rate, and its planless summary names both as unavailable.
func TestFalseAlarmRatesAreNotRecordedWithoutARunWithAPlan(t *testing.T) {
	agg := Aggregate{Cases: []Result{
		{Case: "c01-clean", Run: 1, Control: true}, // planless control
		{Case: "n11-html-escape", Run: 1, PlanFound: true, Total: 1, FindingRows: 1, UnmatchedFindings: 1},
	}}
	finalizeAggregate(&agg)
	if agg.ControlInventionRate != nil {
		t.Fatalf("control invention rate = %v, want nil (not recorded) with no control run that wrote a plan", agg.ControlInventionRate)
	}
	if agg.UnmatchedRowRate == nil || *agg.UnmatchedRowRate != 1 {
		t.Fatalf("unmatched row rate = %v, want 1.0 over the one defect run with a plan", agg.UnmatchedRowRate)
	}
	line := falseAlarmLine(t, Summary(agg))
	if !strings.Contains(line, "inventions per clean control run: unavailable (no clean control run with a plan)") {
		t.Fatalf("false-alarm section = %s, want the rate named unavailable", line)
	}
	if !strings.Contains(line, "unmatched rows per defect run: 1.00 (1 / 1)") {
		t.Fatalf("false-alarm section = %s, want the measured rate with its denominator", line)
	}
	planless := Aggregate{Cases: []Result{{Case: "c01-clean", Run: 1, Control: true}, {Case: "n11-html-escape", Run: 1}}}
	finalizeAggregate(&planless)
	if planless.ControlInventionRate != nil || planless.UnmatchedRowRate != nil {
		t.Fatalf("planless rates = %v / %v, want both unrecorded", planless.ControlInventionRate, planless.UnmatchedRowRate)
	}
	pline := falseAlarmLine(t, Summary(planless))
	if !strings.Contains(pline, "inventions per clean control run: unavailable (no clean control run with a plan)") ||
		!strings.Contains(pline, "unmatched rows per defect run: unavailable (no defect-case run with a plan)") {
		t.Fatalf("planless false-alarm section = %s, want both rates named unavailable", pline)
	}
}
