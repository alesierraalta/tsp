package bench

import (
	"fmt"
	"path/filepath"
)

// tallyUnits folds the results into the aggregate and returns the corpus the run covered and the exit code the
// ceiling earned. A case whose run later fails or is invalid is still part of the corpus.
func tallyUnits(agg Aggregate, units []unit, results []Result, skipped []bool, opts Options) (Aggregate, []CorpusCase, int) {
	code := 0
	var live []unit
	for i, u := range units {
		if skipped[i] {
			continue
		}
		live = append(live, u)
		foldResult(&agg, u, results[i])
		if opts.MaxCostUSD > 0 && agg.CostUSD >= opts.MaxCostUSD {
			agg.CostCeilingHit = true
			code = ExitCostCeiling
		}
	}
	return agg, corpusOfUnits(live), code
}

// corpusOfUnits lists the corpus the units cover, in unit order, deduplicated by case name the way
// the tally folds it.
func corpusOfUnits(units []unit) []CorpusCase {
	var corpus []CorpusCase
	seen := map[string]bool{}
	for _, u := range units {
		name := filepath.Base(u.caseDir)
		if seen[name] {
			continue
		}
		seen[name] = true
		corpus = append(corpus, CorpusCase{Name: name, Request: u.key.RequestText(), Defects: defectIDs(u.key)})
	}
	return corpus
}

// keptRanCounts says how many case-runs the reading kept from earlier sessions and how many this
// session ran.
func keptRanCounts(units []unit, kept map[int]Result, skipped []bool) (int, int) {
	keptCount, ran := 0, 0
	for i := range units {
		if _, ok := kept[i]; ok {
			keptCount++
			continue
		}
		if !skipped[i] {
			ran++
		}
	}
	return keptCount, ran
}

// durationsFor picks the source of the expected durations for the start order: a resumed reading
// orders by its own kept runs; otherwise --durations names an earlier reading. With no source the
// order stays as today.
func durationsFor(opts Options, kept map[int]Result, units []unit) map[string]float64 {
	if opts.Resume != "" {
		return keptDurations(kept, units)
	}
	if opts.Durations == "" {
		return nil
	}
	durations, err := durationsOf(opts.Durations)
	if err != nil {
		fmt.Fprintln(opts.Log, "durations:", err)
		return nil
	}
	reportDurationCoverage(opts.Log, durations, units)
	return durations
}

// foldResult adds one result to the aggregate: an invalid or failed case is counted as one, and a valid one
// contributes what it found.
func foldResult(agg *Aggregate, u unit, res Result) {
	agg.Cases = append(agg.Cases, res)
	agg.CostUSD += res.CostUSD
	if res.Escalated {
		agg.Escalated++
	}
	switch {
	case u.invalid, res.Invalid:
		agg.Invalid++
	case res.Failed:
		agg.Failed++
	default:
		agg.Defects += res.Total
		agg.Found += res.Found
		agg.Caught += res.Caught
		agg.ClaimedPinned += res.ClaimedPinned
		if res.PinChain != nil {
			agg.Pinned += res.PinChain.Pinned
			agg.Refuted += res.PinChain.Refuted
			agg.Blocked += res.PinChain.Blocked
		}
		agg.FalsePositives += res.FalsePositives
		agg.ControlInventions += res.ControlInventions
		if !res.PlanFound {
			agg.NoPlan++
		}
		if res.LightActivated {
			agg.LightActivated++
		}
		if res.MicroActivated {
			agg.MicroActivated++
		}
	}
}

// finalizeAggregate derives all count and ratio fields from the cases, so a run and a rescore cannot
// disagree about the measurement represented by the same case results.
func finalizeAggregate(agg *Aggregate) {
	counts := CountUnique(agg.Cases)
	agg.Defects, agg.Found, agg.Caught = 0, 0, 0
	agg.ClaimedPinned, agg.FalsePositives, agg.ControlInventions = 0, 0, 0
	agg.Pinned, agg.Refuted, agg.Blocked = 0, 0, 0
	agg.Invalid, agg.Failed, agg.NoPlan, agg.LightActivated, agg.MicroActivated = 0, 0, 0, 0, 0
	agg.RouterNeeded, agg.RouterSelected, agg.RouterControls, agg.RouterSkipped = 0, 0, 0, 0
	agg.AdjudicatedTrue, agg.AdjudicatedFalse, agg.OutOfScope = 0, 0, 0
	agg.PendingAdjudication = 0
	agg.ControlRunsWithPlan, agg.DefectRunsWithPlan, agg.UnmatchedFindings, agg.SettledRows = 0, 0, 0, 0
	agg.ControlInventionRate, agg.UnmatchedRowRate = nil, nil
	agg.CaughtByRound, agg.BrokenByRound = nil, nil
	agg.CaughtBySession, agg.RemainingBySession, agg.BrokenBySession, agg.CompletedBySession = nil, nil, nil, nil
	agg.TurnsBySession, agg.CostBySession, agg.SecondsBySession = nil, nil, nil
	agg.FixLoop = nil
	complete := true
	for _, r := range agg.Cases {
		if r.Invalid {
			agg.Invalid++
			continue
		}
		if r.Failed {
			agg.Failed++
			continue
		}
		addRounds(agg, r.Rounds)
		addSessions(agg, r.Sessions)
		addFixLoop(agg, r.FixLoop)
		agg.AdjudicatedTrue += r.AdjudicatedTrue
		agg.AdjudicatedFalse += r.AdjudicatedFalse
		agg.OutOfScope += r.OutOfScope
		agg.PendingAdjudication += r.PendingAdjudication
		if !r.AdjudicationComplete {
			complete = false
		}
		agg.FalsePositives += r.FalsePositives
		agg.ControlInventions += r.ControlInventions
		if r.PinChain != nil {
			agg.Pinned += r.PinChain.Pinned
			agg.Refuted += r.PinChain.Refuted
			agg.Blocked += r.PinChain.Blocked
		}
		if !r.PlanFound {
			agg.NoPlan++
		}
		if r.LightActivated {
			agg.LightActivated++
		}
		if r.MicroActivated {
			agg.MicroActivated++
		}
		// The router's numbers are summed before the control skip below: a clean control can carry router
		// expectations, and its decisions are the other half of what the benchmark measures here.
		if r.Router != nil {
			agg.RouterNeeded += r.Router.Needed
			agg.RouterSelected += r.Router.SelectedInNeeded
			agg.RouterControls += r.Router.Controls
			agg.RouterSkipped += r.Router.SkippedInControl
		}
		if len(r.Settled) > 0 {
			settled := map[int]bool{}
			for _, s := range r.Settled {
				settled[s.Row] = true
			}
			agg.SettledRows += len(settled)
		}
		if r.Control {
			if r.PlanFound {
				agg.ControlRunsWithPlan++
			}
			continue
		}
		agg.UnmatchedFindings += r.UnmatchedFindings
		if r.PlanFound {
			agg.DefectRunsWithPlan++
		}
		agg.Defects += r.Total
		agg.Found += r.Found
		agg.Caught += r.Caught
		agg.ClaimedPinned += r.ClaimedPinned
	}
	agg.UniqueDefects, agg.UniqueFound, agg.UniqueConfirmed, agg.UniqueCaught = counts.Defects, counts.Found, counts.Confirmed, counts.Caught
	agg.DefectRuns, agg.Controls, agg.Inconclusive = counts.DefectRuns, counts.Controls, counts.Inconclusive
	agg.UnstableCases = counts.Unstable
	agg.AdjudicationComplete = complete
	agg.Misses = countMisses(agg.Cases)
	agg.MetricsVersion = MetricsVersion
	agg.Tokens = Tokens{}
	agg.TokensRecorded = 0
	for _, c := range agg.Cases {
		if c.Tokens.HasUsage() {
			agg.TokensRecorded++
		}
		agg.Tokens.Add(c.Tokens)
	}
	agg.CacheHitRate = nil
	if agg.TokensRecorded > 0 {
		rate := agg.Tokens.CacheHitRate()
		agg.CacheHitRate = &rate
	}
	agg.SkillReadsRecorded, agg.SkillReads = tallySkillReads(agg.Cases)
	agg.Profile = tallyRunProfile(agg.Cases)
	agg.Resources = tallyResources(agg.Cases)
	agg.Recall, agg.RecallCaught = 0, 0
	if agg.Defects > 0 {
		agg.Recall = float64(agg.Found) / float64(agg.Defects)
		agg.RecallCaught = float64(agg.Caught) / float64(agg.Defects)
	}
	agg.RecallUnique, agg.RecallUniqueCaught = 0, 0
	if counts.Defects > 0 {
		agg.RecallUnique = float64(counts.Found) / float64(counts.Defects)
		agg.RecallUniqueCaught = float64(counts.Caught) / float64(counts.Defects)
	}
	denominator := agg.AdjudicatedTrue + agg.AdjudicatedFalse
	agg.Precision, agg.PrecisionLower, agg.PrecisionUpper = nil, nil, nil
	switch {
	case agg.SettledRows > 0 && agg.PendingAdjudication > 0:
		// Evidence can only settle a row as true, so while settled and pending rows coexist a ratio
		// over the decided rows always reads 1.00 and means nothing: report bounds instead, the same
		// rule the case result applies.
		if all := denominator + agg.PendingAdjudication; all > 0 {
			lower := float64(agg.AdjudicatedTrue) / float64(all)
			upper := float64(agg.AdjudicatedTrue+agg.PendingAdjudication) / float64(all)
			agg.PrecisionLower, agg.PrecisionUpper = &lower, &upper
		}
	default:
		if denominator > 0 {
			precision := float64(agg.AdjudicatedTrue) / float64(denominator)
			agg.Precision = &precision
		}
	}
	agg.ControlInventionRate = perRunRate(agg.ControlInventions, agg.ControlRunsWithPlan)
	agg.UnmatchedRowRate = perRunRate(agg.UnmatchedFindings, agg.DefectRunsWithPlan)
}

// perRunRate divides a finding-row count by the runs that could have produced one. A zero denominator means the
// rate was not measured, and nil says so instead of reporting zero.
func perRunRate(numerator, denominator int) *float64 {
	if denominator == 0 {
		return nil
	}
	rate := float64(numerator) / float64(denominator)
	return &rate
}
