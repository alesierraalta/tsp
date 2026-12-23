package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Comparison sets two runs of the same corpus side by side, per case and in total.
type Comparison struct {
	Before, After Aggregate
	Rows          []CompareRow
	// SkillVersions is set when the operator asked to compare two skill versions on one instrument.
	SkillVersions bool
	// Metrics compares every declared metric between the two readings, with intervals.
	Metrics []MetricComparison
	// Families compares caught over defects per declared family, with paired intervals.
	Families []FamilyComparison
	// Movers lists the cases whose caught rate moved most between the two readings.
	Movers []CaseMover
	// SkillFiles compares which skill files each arm's runs opened.
	SkillFiles SkillFilesComparison
}

// CompareOptions widens what a comparison accepts.
type CompareOptions struct {
	// SkillVersions accepts two different skill versions; every other provenance field still has to match.
	SkillVersions bool
}

// CompareRow is one case in both runs.
type CompareRow struct {
	Case           string
	Before, After  Result
	OnlyAfterValid bool // before failed or was invalid, after is valid: not a like-for-like delta
}

// Compare reads aggregate.json from two result directories of the same corpus.
func Compare(beforeDir, afterDir string) (Comparison, error) {
	return CompareWith(beforeDir, afterDir, CompareOptions{})
}

// CompareWith is Compare with the options the operator chose.
func CompareWith(beforeDir, afterDir string, opts CompareOptions) (Comparison, error) {
	cmp := Comparison{SkillVersions: opts.SkillVersions}
	var err error
	if cmp.Before, err = readAggregate(beforeDir); err != nil {
		return cmp, err
	}
	if cmp.After, err = readAggregate(afterDir); err != nil {
		return cmp, err
	}
	if err := refuseLikeForLike(cmp.Before, cmp.After, opts.SkillVersions); err != nil {
		return cmp, err
	}
	before, after := caseResults(cmp.Before), caseResults(cmp.After)
	names := make([]string, 0, len(before))
	for name := range before {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := refuseDefectCountMismatch(name, before[name], after[name]); err != nil {
			return cmp, err
		}
		row := CompareRow{Case: name, Before: before[name], After: after[name]}
		row.OnlyAfterValid = (row.Before.Failed || row.Before.Invalid) && !(row.After.Failed || row.After.Invalid)
		cmp.Rows = append(cmp.Rows, row)
	}
	cmp.Metrics = compareMetrics(cmp.Before, cmp.After)
	cmp.Families = compareFamilies(cmp.Before, cmp.After)
	cmp.Movers = compareMovers(cmp.Before, cmp.After)
	cmp.SkillFiles = compareSkillFiles(cmp.Before, cmp.After)
	return cmp, nil
}

// refuseLikeForLike refuses two readings that did not measure the same thing on the same instrument: the
// provenance both runs recorded, the corpus they drew from, and the cases they scored. compare uses it to set
// two runs side by side; gate uses it so the number it subtracts is this reading's own past and not a second
// experiment wearing a baseline's name.
func refuseLikeForLike(before, after Aggregate, skillVersions bool) error {
	if err := refuseProvenanceMismatch(before, after, CompareOptions{SkillVersions: skillVersions}); err != nil {
		return err
	}
	if err := refuseCorpusMismatch(before, after); err != nil {
		return err
	}
	return refuseCaseSetMismatch(caseResults(before), caseResults(after))
}

func refuseProvenanceMismatch(before, after Aggregate, opts CompareOptions) error {
	beforeProvenance, afterProvenance := aggregateProvenance(before), aggregateProvenance(after)
	if opts.SkillVersions {
		afterProvenance.SkillVersion = beforeProvenance.SkillVersion
	}
	checks := []func(Provenance, Provenance) error{
		refuseMetricsVersion,
		refuseModel,
		refuseRunner,
		refuseSkillVersion,
		refuseRuns,
		refuseRounds,
		refuseSessions,
		refuseFixLoop,
		refuseHeadlessLoop,
		refuseAgentConfig,
		refuseEnvironment,
	}
	for _, check := range checks {
		if err := check(beforeProvenance, afterProvenance); err != nil {
			return err
		}
	}
	return nil
}

func refuseMetricsVersion(before, after Provenance) error {
	if before.MetricsVersion == after.MetricsVersion {
		return nil
	}
	return fmt.Errorf("different metrics version: before %d, after %d; the older reading has to be rescored before it can be compared, so this pair is not a delta", before.MetricsVersion, after.MetricsVersion)
}

func refuseModel(before, after Provenance) error {
	return refuseProvenanceString("model", before.Model, after.Model)
}

func refuseRunner(before, after Provenance) error {
	return refuseProvenanceString("runner", before.Runner, after.Runner)
}

func refuseSkillVersion(before, after Provenance) error {
	if err := refuseProvenanceString("skill version", before.SkillVersion, after.SkillVersion); err != nil {
		return fmt.Errorf("%w; pass --skill-versions to compare two skill versions on the same instrument", err)
	}
	return nil
}

func refuseRuns(before, after Provenance) error {
	if before.Runs == after.Runs {
		return nil
	}
	return fmt.Errorf("different runs per case: before %d, after %d", before.Runs, after.Runs)
}

// refuseRounds keeps a reading whose runs made several passes apart from one whose runs made one: its rates are
// paid with more rounds per run.
func refuseRounds(before, after Provenance) error {
	b, a := passes(before.Rounds), passes(after.Rounds)
	if b == a {
		return nil
	}
	return fmt.Errorf("different rounds per run: before %d, after %d", b, a)
}

func refuseSessions(before, after Provenance) error {
	b, a := passes(before.Sessions), passes(after.Sessions)
	if b == a {
		return nil
	}
	return fmt.Errorf("different sessions per run: before %d, after %d", b, a)
}

// refuseFixLoop keeps a reading that measured the loop the user runs apart from one whose runs made one pass: the
// second reading's numbers cover a workspace an agent fixed between rounds, and comparing them with a one-pass
// reading's would read the loop's work as a difference in the instrument.
func refuseFixLoop(before, after Provenance) error {
	if before.FixLoop == after.FixLoop {
		return nil
	}
	return errors.New("different fix-loop mode: one reading measured round 1, an agent fix and two round-2 arms, the other did not")
}

// refuseHeadlessLoop keeps a product reading that drove the opt-in loop apart from one that never did: the loop's
// extra turns are work the second reading never paid for, so comparing them would read the loop as cost noise.
func refuseHeadlessLoop(before, after Provenance) error {
	if before.HeadlessLoop == after.HeadlessLoop {
		return nil
	}
	return errors.New("different headless loop: one reading enabled the headless TSP loop, the other did not")
}

func refuseAgentConfig(before, after Provenance) error {
	// Two unknown readings can still be shown side by side, but unknown is never silently treated as a real mode.
	if before.AgentConfig == after.AgentConfig {
		return nil
	}
	return fmt.Errorf("different agent-config mode: before %s, after %s; an unspecified mode is unknown, not equivalent to a real mode", before.AgentConfig, after.AgentConfig)
}

func refuseEnvironment(before, after Provenance) error {
	return refuseProvenanceString("environment", before.Environment, after.Environment)
}

func refuseProvenanceString(field, before, after string) error {
	if before == after {
		return nil
	}
	return fmt.Errorf("different %s: before %s, after %s", field, before, after)
}

func refuseCorpusMismatch(before, after Aggregate) error {
	beforeCorpus, afterCorpus := aggregateProvenance(before).Corpus, aggregateProvenance(after).Corpus
	if beforeCorpus == "" || afterCorpus == "" || beforeCorpus == afterCorpus {
		return nil
	}
	return fmt.Errorf("different corpora: before %s, after %s", beforeCorpus, afterCorpus)
}

func caseResults(agg Aggregate) map[string]Result {
	results := map[string]Result{}
	for _, result := range agg.Cases {
		results[result.Case] = result // the last run of a case stands for it
	}
	return results
}

func refuseCaseSetMismatch(before, after map[string]Result) error {
	if len(before) != len(after) {
		return fmt.Errorf("different case sets: %d before, %d after", len(before), len(after))
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			return fmt.Errorf("case %s is only in the before run", name)
		}
	}
	return nil
}

func refuseDefectCountMismatch(name string, before, after Result) error {
	// A case's defect count belongs to the corpus, not to the score: a case that failed in
	// either run still carries the count read from its key, and a change there is a change of
	// ground, not a change of result.
	if before.Total == after.Total {
		return nil
	}
	return fmt.Errorf("case %s: %d defects before, %d after", name, before.Total, after.Total)
}

func readAggregate(dir string) (Aggregate, error) {
	var agg Aggregate
	data, err := os.ReadFile(filepath.Join(dir, "aggregate.json"))
	if err != nil {
		return agg, err
	}
	return agg, json.Unmarshal(data, &agg)
}

// mdCell escapes a value for a Markdown table cell: a raw pipe would split the cell in two and a
// raw newline would end the row, so a case, family or file name that carries either would break
// the printed table.
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}

// Markdown renders the comparison as a table plus the totals line.
func (c Comparison) Markdown() string {
	var w strings.Builder
	beforeProvenance, afterProvenance := aggregateProvenance(c.Before), aggregateProvenance(c.After)
	fmt.Fprintf(&w, "# Compare %s → %s\n\n", c.Before.TS, c.After.TS)
	writeProvenanceHeader(&w, beforeProvenance, afterProvenance)
	if beforeProvenance.AgentConfig == unspecifiedConfig && afterProvenance.AgentConfig == unspecifiedConfig {
		w.WriteString("note: agent-config mode was not recorded in either reading; it is treated as unknown.\n")
	}
	if beforeProvenance.SuiteTools != afterProvenance.SuiteTools {
		fmt.Fprintf(&w, "note: suite runtimes differed (%s → %s); weigh this when interpreting the comparison.\n", beforeProvenance.SuiteTools, afterProvenance.SuiteTools)
	}
	// The cache hit rate changed formula with usage metrics version 2. The metrics that did not change
	// still compare; the rate itself is disclosed as not comparable rather than compared silently.
	if bu, au := beforeProvenance.UsageMetricsVersion, afterProvenance.UsageMetricsVersion; bu != au {
		fmt.Fprintf(&w, "note: usage metrics version differs (%d → %d); cache_hit_rate is computed under different formulas and is not comparable across these readings.\n", bu, au)
	}
	w.WriteString(c.metricsMarkdown())
	w.WriteString(c.familiesMarkdown())
	w.WriteString(c.moversMarkdown())
	w.WriteString(c.skillFilesMarkdown())
	if hasPlans(c.Before) && hasPlans(c.After) {
		fmt.Fprintf(&w, "reported (defect-runs): %d/%d → %d/%d · reported (unique defects): %d/%d → %d/%d · pinned (defect-runs): %d → %d · caught (defect-runs): %d/%d → %d/%d · caught (unique defects): %d/%d → %d/%d · precision: %s → %s · pending count: %d → %d · inconclusive: %d runs → %d runs · false positives: %d finding rows → %d finding rows · light runs: %d → %d · micro runs: %d → %d · turns: %d → %d · cost (USD): $%.3f → $%.3f\n\n",
			c.Before.Found, c.Before.Defects, c.After.Found, c.After.Defects,
			c.Before.UniqueFound, c.Before.UniqueDefects, c.After.UniqueFound, c.After.UniqueDefects,
			c.Before.ClaimedPinned, c.After.ClaimedPinned,
			c.Before.Caught, c.Before.Defects, c.After.Caught, c.After.Defects,
			c.Before.UniqueCaught, c.Before.UniqueDefects, c.After.UniqueCaught, c.After.UniqueDefects,
			precisionSummary(c.Before.Precision, c.Before.PrecisionLower, c.Before.PrecisionUpper, c.Before.AdjudicatedTrue, c.Before.AdjudicatedFalse, c.Before.PendingAdjudication),
			precisionSummary(c.After.Precision, c.After.PrecisionLower, c.After.PrecisionUpper, c.After.AdjudicatedTrue, c.After.AdjudicatedFalse, c.After.PendingAdjudication),
			c.Before.PendingAdjudication, c.After.PendingAdjudication,
			c.Before.Inconclusive, c.After.Inconclusive, c.Before.FalsePositives, c.After.FalsePositives,
			c.Before.LightActivated, c.After.LightActivated, c.Before.MicroActivated, c.After.MicroActivated,
			totalTurns(c.Before), totalTurns(c.After), c.Before.CostUSD, c.After.CostUSD)
	} else {
		fmt.Fprintf(&w, "before: %s\nafter: %s\n%s\n", planlessTotals(c.Before), planlessTotals(c.After), planlessNote)
	}
	if c.SkillVersions && aggregateProvenance(c.Before).SkillVersion != aggregateProvenance(c.After).SkillVersion {
		fmt.Fprintf(&w, "skill versions differ on purpose (%s → %s): every other provenance field matches.\n", aggregateProvenance(c.Before).SkillVersion, aggregateProvenance(c.After).SkillVersion)
	}
	fmt.Fprintln(&w, c.CaughtDifference())
	w.WriteString("| case | reported before | reported after | pinned before | pinned after | caught before | caught after | note |\n|---|---|---|---|---|---|---|---|\n")
	beforePlanCell, afterPlanCell := cell, cell
	if !hasPlans(c.Before) {
		beforePlanCell = planCell
	}
	if !hasPlans(c.After) {
		afterPlanCell = planCell
	}
	for _, r := range c.Rows {
		var notes []string
		if r.OnlyAfterValid {
			notes = append(notes, "before did not run to completion")
		}
		if !r.After.Failed && !r.After.Invalid && !r.After.PlanFound {
			notes = append(notes, "NO PLAN after")
		}
		notes = append(notes, r.After.Catch.Notes...)
		fmt.Fprintf(&w, "| %s | %s | %s | %s | %s | %s | %s | %s |\n", mdCell(r.Case),
			beforePlanCell(r.Before, r.Before.Found), afterPlanCell(r.After, r.After.Found),
			beforePlanCell(r.Before, r.Before.ClaimedPinned), afterPlanCell(r.After, r.After.ClaimedPinned),
			cell(r.Before, r.Before.Caught), cell(r.After, r.After.Caught), mdCell(strings.Join(notes, "; ")))
	}
	return w.String()
}

// totalTurns sums the agent turns of every case-run, failed ones included: a failed run still spent its
// turns, and a mode's cost has to be read in turns as well as dollars.
func totalTurns(agg Aggregate) int {
	turns := 0
	for _, r := range agg.Cases {
		turns += r.Turns
	}
	return turns
}

func writeProvenanceHeader(w *strings.Builder, before, after Provenance) {
	fmt.Fprintf(w, "provenance (before → after): model=%s → %s · runner=%s → %s · skill version=%s → %s · scorer=%s → %s · corpus digest=%s → %s · runs=%d → %d · cases=%d → %d · agent-config mode=%s → %s · environment=%s → %s\n",
		before.Model, after.Model, before.Runner, after.Runner, before.SkillVersion, after.SkillVersion,
		before.Scorer, after.Scorer, before.Corpus, after.Corpus, before.Runs, after.Runs, before.Cases, after.Cases,
		before.AgentConfig, after.AgentConfig, before.Environment, after.Environment)
}

func planCell(r Result, n int) string {
	if !r.PlanFound && !r.Failed && !r.Invalid {
		return "-"
	}
	return cell(r, n)
}

func cell(r Result, n int) string {
	if r.Failed {
		return "FAILED"
	}
	if r.Invalid {
		return "INVALID"
	}
	if r.Control {
		return "clean"
	}
	return fmt.Sprintf("%d/%d", n, r.Total)
}
