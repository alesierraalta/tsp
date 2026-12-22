package bench

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The stopping rule of a staged comparison is fixed in code as named constants and written to
// <dir>/staged.json before the first agent starts. A resume that finds a different rule is refused,
// because the rule is the experiment: changing it after seeing results would be peeking.
const (
	// stagedFirstLookRuns is how many runs per case in both arms the first look uses.
	stagedFirstLookRuns = 1
	// stagedFirstLookLevel is the confidence of the first look: 99%, so a false difference has a 1% chance.
	stagedFirstLookLevel = 0.99
	// stagedFinalLookLevel is the confidence of the final look: 96%, so 1% + 4% = 5% is the total chance of
	// a false difference over the two looks, by splitting it, which holds however the looks are correlated.
	stagedFinalLookLevel = 0.96
	// stagedTotalRuns is the default number of runs per case in both arms when the first look does not decide.
	stagedTotalRuns = 3
	// stagedNoChangeBand is the half-width of the interval inside which the difference is "no important change".
	stagedNoChangeBand = 0.05
	// stagedMinPairedShare is the minimum share of cases that can be paired at a look. Under this, the look
	// does not decide and the comparison stops with a clear message instead of spending more.
	stagedMinPairedShare = 0.90
	// stagedPrimaryMetric is the only metric that decides stopping.
	stagedPrimaryMetric = "caught rate"
)

// stagedRuleName is the file a staged comparison writes at its start so a later resume can verify
// the rule is the same one.
const stagedRuleName = "staged.json"

// StagedRule is the stopping rule fixed in code and written to staged.json before the first agent
// starts. A resume that finds a different rule is refused.
type StagedRule struct {
	FirstLookRuns  int     `json:"first_look_runs"`
	FirstLookLevel float64 `json:"first_look_level"`
	FinalLookLevel float64 `json:"final_look_level"`
	TotalRuns      int     `json:"total_runs"`
	NoChangeBand   float64 `json:"no_change_band"`
	MinPairedShare float64 `json:"min_paired_share"`
	PrimaryMetric  string  `json:"primary_metric"`
}

// defaultStagedRule returns the rule fixed in code.
func defaultStagedRule() StagedRule {
	return StagedRule{
		FirstLookRuns:  stagedFirstLookRuns,
		FirstLookLevel: stagedFirstLookLevel,
		FinalLookLevel: stagedFinalLookLevel,
		TotalRuns:      stagedTotalRuns,
		NoChangeBand:   stagedNoChangeBand,
		MinPairedShare: stagedMinPairedShare,
		PrimaryMetric:  stagedPrimaryMetric,
	}
}

// writeStagedRule writes the rule atomically: JSON to a temp file in the same directory, renamed
// over staged.json, so an interrupted write never leaves a half-written rule a resume would trust.
func writeStagedRule(out string, rule StagedRule) error {
	path := filepath.Join(out, stagedRuleName)
	tmp := path + ".tmp"
	if err := writeJSON(tmp, rule); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readStagedRule reads the rule a staged comparison wrote at its start.
func readStagedRule(out string) (StagedRule, error) {
	data, err := os.ReadFile(filepath.Join(out, stagedRuleName))
	if err != nil {
		return StagedRule{}, err
	}
	var rule StagedRule
	if err := json.Unmarshal(data, &rule); err != nil {
		return StagedRule{}, err
	}
	return rule, nil
}

// checkStagedRuleRefuse refuses a resume that finds a different rule than the one fixed in code.
// The rule is the experiment: changing it after seeing results would be peeking.
func checkStagedRuleRefuse(out string) error {
	stored, err := readStagedRule(out)
	if err != nil {
		return fmt.Errorf("no readable %s at %s; a staged comparison without its rule cannot be resumed safely", stagedRuleName, out)
	}
	want := defaultStagedRule()
	if stored != want {
		return fmt.Errorf("different stopping rule: the comparison started with %+v, this run would use %+v", stored, want)
	}
	return nil
}

// stagedArm names one arm of a staged comparison.
type stagedArm int

const (
	armBefore stagedArm = iota
	armAfter
)

func (a stagedArm) String() string {
	if a == armBefore {
		return "before"
	}
	return "after"
}

// stagedUnit is one case at one run in one arm of a staged comparison. It carries the arm's own
// Options (output directory and agent configuration) beside the unit.
type stagedUnit struct {
	unit unit
	arm  stagedArm
	opts Options
}

// stagedPair is one case at one run in both arms: the two units sit next to each other in the
// schedule, and which arm goes first alternates from pair to pair so a drift between windows
// reaches both.
type stagedPair struct {
	caseName string
	run      int
	before   stagedUnit
	after    stagedUnit
}

// StagedOptions configures a staged comparison. It embeds the options both arms share and adds the
// two arm configurations and the total runs per case.
type StagedOptions struct {
	Options
	// BeforeConfig and AfterConfig are the values --agent-config accepts: bench, none, product or a
	// directory. Each arm runs with its own configuration; one scorer and one build score both arms.
	BeforeConfig string
	AfterConfig  string
	// TotalRuns is the number of runs per case in both arms when the first look does not decide.
	TotalRuns int
}

// StagedLook is one look at the paired difference: the difference after minus before, its interval,
// the cases it paired, the cost and wall clock spent so far, and the decision the rule makes.
type StagedLook struct {
	Name       string  `json:"name"`
	Runs       int     `json:"runs"`
	Level      float64 `json:"level"`
	Difference float64 `json:"difference"`
	Low        float64 `json:"low"`
	High       float64 `json:"high"`
	Paired     int     `json:"paired"`
	Total      int     `json:"total"`
	CostUSD    float64 `json:"cost_usd"`
	WallClock  float64 `json:"wall_clock_seconds"`
	Decision   string  `json:"decision"`
}

// StagedResult is the outcome of a staged comparison.
type StagedResult struct {
	Rule        StagedRule   `json:"rule"`
	Looks       []StagedLook `json:"looks"`
	Decision    string       `json:"decision"`
	RunsAvoided int          `json:"runs_avoided"`
	Before      Aggregate    `json:"before"`
	After       Aggregate    `json:"after"`
	// Interrupted and CeilingStopped say why the comparison did not reach a decision: an interrupted
	// or ceiling-stopped stage never yields a decision, the page says "not decided: interrupted"
	// or "not decided: cost ceiling" instead.
	Interrupted    bool `json:"interrupted"`
	CeilingStopped bool `json:"ceiling_stopped"`
	// WallClock is the whole staged reading's wall clock, recorded once: both arms run in one
	// window, so an arm's own effective parallelism is not measured.
	WallClock float64 `json:"wall_clock_seconds"`
	// BeforeConfig and AfterConfig are the two arm configurations, printed on the page because
	// the comparison deliberately skips the agent-config refusal.
	BeforeConfig string `json:"before_config"`
	AfterConfig  string `json:"after_config"`
}

// stagedInterleavedOrder builds the start order for a staged comparison: for each case and run, the
// two arms sit next to each other, and which arm goes first alternates from pair to pair. With
// durations, pairs are ordered longest first.
//
// The units list is flat: [before 0, after0, before1, after1, ...] where pair i occupies indices
// 2*i (before) and 2*i+1 (after). Each pair contributes two adjacent slots in the order, alternating
// which arm goes first: even pairs go before-then-after, odd pairs go after-then-before.
func stagedInterleavedOrder(pairs []stagedPair, durations map[string]float64) []int {
	pairOrder := make([]int, len(pairs))
	for i := range pairOrder {
		pairOrder[i] = i
	}
	if len(durations) > 0 {
		sort.SliceStable(pairOrder, func(i, j int) bool {
			di, okI := durations[pairs[pairOrder[i]].caseName]
			dj, okJ := durations[pairs[pairOrder[j]].caseName]
			switch {
			case !okI && !okJ:
				return false
			case !okI:
				return true
			case !okJ:
				return false
			case di != dj:
				return di > dj
			default:
				return false
			}
		})
	}
	order := make([]int, 0, len(pairs)*2)
	for k, pi := range pairOrder {
		if k%2 == 0 {
			order = append(order, 2*pi, 2*pi+1) // before, after
		} else {
			order = append(order, 2*pi+1, 2*pi) // after, before
		}
	}
	return order
}

// stagedUnits flattens the pairs into a list of stagedUnits in pair order (before, after per pair).
// The interleaved order indexes into this list.
func stagedUnits(pairs []stagedPair) []stagedUnit {
	units := make([]stagedUnit, 0, len(pairs)*2)
	for _, p := range pairs {
		units = append(units, p.before, p.after)
	}
	return units
}

// runStagedUnits schedules every staged unit through ONE worker pool and returns the results in
// unit order, plus which units the cost ceiling kept from starting, and whether the shared ceiling
// was crossed. The ceiling is shared: it is a ceiling for both arms together.
//
// A cancelled context does NOT set ceilingHit: only the cost ceiling does. A unit skipped because
// the context was cancelled is marked skipped but the comparison reports "not decided: interrupted".
func runStagedUnits(units []stagedUnit, order []int, opts StagedOptions, keptBefore, keptAfter map[int]Result, supersededBefore, supersededAfter float64) ([]Result, []Result, []bool, []bool, bool) {
	var spentMu sync.Mutex
	spent := supersededBefore + supersededAfter
	for _, res := range keptBefore {
		spent += res.CostUSD
	}
	for _, res := range keptAfter {
		spent += res.CostUSD
	}
	underCeiling := func() bool {
		if opts.MaxCostUSD <= 0 {
			return true
		}
		spentMu.Lock()
		defer spentMu.Unlock()
		return spent < opts.MaxCostUSD
	}
	skippedBefore := make([]bool, len(units))
	skippedAfter := make([]bool, len(units))
	var logMu sync.Mutex
	logf := func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(opts.Log, format, args...)
	}
	scheduled := make([]stagedUnit, len(order))
	for k, i := range order {
		scheduled[k] = units[i]
	}
	var ceilingHit atomic.Bool
	scheduledResults := schedule(scheduled, opts.Workers, func(k int, u stagedUnit, queueWait float64) Result {
		i := order[k]
		name := filepath.Base(u.unit.caseDir)
		armLabel := u.arm.String()
		// Kept runs from an earlier session.
		if u.arm == armBefore {
			if res, ok := keptBefore[i]; ok {
				logf("[%s/%s #%d] kept from an earlier session\n", armLabel, name, u.unit.run)
				return res
			}
		} else {
			if res, ok := keptAfter[i]; ok {
				logf("[%s/%s #%d] kept from an earlier session\n", armLabel, name, u.unit.run)
				return res
			}
		}
		if u.unit.invalid {
			logf("[%s/%s] skipped: %v\n", armLabel, name, u.unit.reason)
			return Result{Case: name, Invalid: true, InvalidReason: u.unit.reason}
		}
		if !underCeiling() {
			ceilingHit.Store(true)
			if u.arm == armBefore {
				skippedBefore[i] = true
			} else {
				skippedAfter[i] = true
			}
			return Result{}
		}
		if opts.Context != nil && opts.Context.Err() != nil {
			// A cancelled context is not a cost ceiling: the unit is skipped but ceilingHit stays false.
			if u.arm == armBefore {
				skippedBefore[i] = true
			} else {
				skippedAfter[i] = true
			}
			return Result{}
		}
		res := runOnce(u.unit.caseDir, u.unit.key, u.unit.run, u.opts, queueWait)
		logf("[%s/%s #%d] reported %d/%d detected %d pinned %d caught %d/%d fp %d cost $%.3f turns %d%s%s\n",
			armLabel, name, u.unit.run, res.Found, res.Total, res.Detected, res.ClaimedPinned, res.Caught, res.Total, res.FalsePositives, res.CostUSD, res.Turns, invalidTag(res), noPlanTag(res))
		spentMu.Lock()
		spent += res.CostUSD
		spentMu.Unlock()
		return res
	})
	resultsBefore := make([]Result, len(units))
	resultsAfter := make([]Result, len(units))
	for k, i := range order {
		if units[i].arm == armBefore {
			resultsBefore[i] = scheduledResults[k]
		} else {
			resultsAfter[i] = scheduledResults[k]
		}
	}
	return resultsBefore, resultsAfter, skippedBefore, skippedAfter, ceilingHit.Load()
}

// buildStagedPairs expands the cases into pairs: for each case and each run up to the total runs,
// one unit for the before arm and one for the after arm. Each unit carries its arm's own Options.
func buildStagedPairs(caseDirs []string, totalRuns int, beforeOpts, afterOpts Options) ([]stagedPair, error) {
	var pairs []stagedPair
	for _, caseDir := range caseDirs {
		key, err := LoadKey(caseDir)
		if err != nil {
			u := unit{caseDir: caseDir, invalid: true, reason: err.Error()}
			pairs = append(pairs, stagedPair{
				caseName: filepath.Base(caseDir),
				run:      1,
				before:   stagedUnit{unit: u, arm: armBefore, opts: beforeOpts},
				after:    stagedUnit{unit: u, arm: armAfter, opts: afterOpts},
			})
			continue
		}
		for run := 1; run <= totalRuns; run++ {
			u := unit{caseDir: caseDir, key: key, run: run}
			pairs = append(pairs, stagedPair{
				caseName: filepath.Base(caseDir),
				run:      run,
				before:   stagedUnit{unit: u, arm: armBefore, opts: beforeOpts},
				after:    stagedUnit{unit: u, arm: armAfter, opts: afterOpts},
			})
		}
	}
	return pairs, nil
}

// filterStagedPairsByRun keeps only pairs with the given run number.
func filterStagedPairsByRun(pairs []stagedPair, run int) []stagedPair {
	var out []stagedPair
	for _, p := range pairs {
		if p.run == run {
			out = append(out, p)
		}
	}
	return out
}

// filterStagedPairsByRunRange keeps only pairs with run numbers in [minRun, maxRun].
func filterStagedPairsByRunRange(pairs []stagedPair, minRun, maxRun int) []stagedPair {
	var out []stagedPair
	for _, p := range pairs {
		if p.run >= minRun && p.run <= maxRun {
			out = append(out, p)
		}
	}
	return out
}

// scanKeptStaged scans both arms' directories for kept results and superseded costs. The returned
// maps are keyed by the flat unit index: pair i occupies indices 2*i (before) and 2*i+1 (after),
// matching the units list that runStagedUnits schedules.
func scanKeptStaged(beforeDir, afterDir string, pairs []stagedPair, log io.Writer) (keptBefore, keptAfter map[int]Result, supersededBefore, supersededAfter float64) {
	var beforeUnits, afterUnits []unit
	for _, p := range pairs {
		beforeUnits = append(beforeUnits, p.before.unit)
		afterUnits = append(afterUnits, p.after.unit)
	}
	keptBeforeArm, supersededBefore := scanKept(beforeDir, beforeUnits, log)
	keptAfterArm, supersededAfter := scanKept(afterDir, afterUnits, log)
	keptBefore = map[int]Result{}
	keptAfter = map[int]Result{}
	for i, res := range keptBeforeArm {
		keptBefore[2*i] = res
	}
	for i, res := range keptAfterArm {
		keptAfter[2*i+1] = res
	}
	return keptBefore, keptAfter, supersededBefore, supersededAfter
}

// buildStagedAggregates builds the per-arm aggregates from the results of one stage. It folds the
// results through tallyUnits and finalizeRun, the same way a normal Run does, so each arm is a
// normal reading.
func buildStagedAggregates(
	pairs []stagedPair,
	resultsBefore, resultsAfter []Result,
	skippedBefore, skippedAfter []bool,
	beforeOpts, afterOpts Options,
	supersededBefore, supersededAfter float64,
	runs int,
) (Aggregate, Aggregate, []CorpusCase, []CorpusCase, int, int) {
	aggBefore := Aggregate{TS: time.Now().UTC().Format(time.RFC3339), Out: beforeOpts.Out, Model: beforeOpts.Model, DryRun: beforeOpts.DryRun, Runs: runs, Prior: beforeOpts.Prior}
	aggAfter := Aggregate{TS: time.Now().UTC().Format(time.RFC3339), Out: afterOpts.Out, Model: afterOpts.Model, DryRun: afterOpts.DryRun, Runs: runs, Prior: afterOpts.Prior}
	aggBefore.SupersededCostUSD = supersededBefore
	aggAfter.SupersededCostUSD = supersededAfter

	// Build flat unit lists for tallying.
	var beforeUnits, afterUnits []unit
	var beforeSkipped, afterSkipped []bool
	var beforeResults, afterResults []Result
	for i, p := range pairs {
		beforeUnits = append(beforeUnits, p.before.unit)
		afterUnits = append(afterUnits, p.after.unit)
		beforeSkipped = append(beforeSkipped, skippedBefore[2*i])
		afterSkipped = append(afterSkipped, skippedAfter[2*i+1])
		beforeResults = append(beforeResults, resultsBefore[2*i])
		afterResults = append(afterResults, resultsAfter[2*i+1])
	}

	aggBefore, corpusBefore, codeBefore := tallyUnits(aggBefore, beforeUnits, beforeResults, beforeSkipped, beforeOpts)
	aggAfter, corpusAfter, codeAfter := tallyUnits(aggAfter, afterUnits, afterResults, afterSkipped, afterOpts)
	aggBefore, codeBefore = finalizeRun(aggBefore, corpusBefore, codeBefore, beforeOpts)
	aggAfter, codeAfter = finalizeRun(aggAfter, corpusAfter, codeAfter, afterOpts)
	return aggBefore, aggAfter, corpusBefore, corpusAfter, codeBefore, codeAfter
}

// StagedRun runs a staged comparison: both arms interleaved through one worker pool, with the
// stopping rule fixed in code and written to staged.json before the first agent starts.
//
// Stage 1 runs run 1 of every case in both arms, applies the first look, and stops if it decides
// (or too few cases pair). Only when unclear does stage 2 run repetitions 2..N, keeping stage 1's
// results, and the final look decides. A cancelled or ceiling-stopped stage never yields a decision:
// the result says "not decided: interrupted" or "not decided: cost ceiling".
func StagedRun(opts StagedOptions) (StagedResult, int) {
	wallStarted := phaseNow()
	opts = normalizeStagedOptions(opts)
	result := StagedResult{Rule: defaultStagedRule()}

	// Resolve cases and build pairs for the total runs.
	caseDirs, found := resolveCaseDirs(opts.Options)
	if !found {
		return result, 1
	}
	var err error
	if caseDirs, err = selectCases(caseDirs, opts.Families); err != nil {
		fmt.Fprintln(opts.Log, "families:", err)
		return result, 1
	}

	// Build the per-arm options: each arm gets its own output directory and agent configuration.
	beforeDir := filepath.Join(opts.Out, "before")
	afterDir := filepath.Join(opts.Out, "after")
	beforeOpts := opts.Options
	beforeOpts.Out = beforeDir
	afterOpts := opts.Options
	afterOpts.Out = afterDir
	beforeOpts.ConfigMode = opts.BeforeConfig
	afterOpts.ConfigMode = opts.AfterConfig

	// Build all pairs for the total runs (for resume scanning and potential stage 2).
	allPairs, err := buildStagedPairs(caseDirs, opts.TotalRuns, beforeOpts, afterOpts)
	if err != nil {
		fmt.Fprintln(opts.Log, "staged:", err)
		return result, 1
	}

	// Selection digest for the manifest.
	selection := corpusOfUnits(func() []unit {
		var units []unit
		for _, p := range allPairs {
			units = append(units, p.before.unit)
		}
		return units
	}())

	// If resuming, check the rule and both manifests before anything is written.
	resuming := false
	if opts.Resume != "" {
		resuming = true
		if err := checkStagedRuleRefuse(opts.Resume); err != nil {
			fmt.Fprintln(opts.Log, "staged resume refused:", err)
			return result, 1
		}
		// Each arm is a normal reading: check its manifest with the full checkResume.
		beforeResumeOpts := beforeOpts
		beforeResumeOpts.Resume = filepath.Join(opts.Resume, "before")
		beforeResumeOpts.Out = filepath.Join(opts.Resume, "before")
		if err := checkResume(beforeResumeOpts, selection); err != nil {
			fmt.Fprintln(opts.Log, "staged resume refused (before arm):", err)
			return result, 1
		}
		afterResumeOpts := afterOpts
		afterResumeOpts.Resume = filepath.Join(opts.Resume, "after")
		afterResumeOpts.Out = filepath.Join(opts.Resume, "after")
		if err := checkResume(afterResumeOpts, selection); err != nil {
			fmt.Fprintln(opts.Log, "staged resume refused (after arm):", err)
			return result, 1
		}
		// The staged comparison runs in its own directory.
		opts.Out = opts.Resume
		beforeDir = filepath.Join(opts.Out, "before")
		afterDir = filepath.Join(opts.Out, "after")
		beforeOpts.Out = beforeDir
		afterOpts.Out = afterDir
	}

	// Write the rule before the first agent starts (or verify it on resume).
	if !opts.DryRun {
		if resuming {
			if err := checkStagedRuleRefuse(opts.Out); err != nil {
				fmt.Fprintln(opts.Log, "staged resume refused:", err)
				return result, 1
			}
		} else {
			if err := writeStagedRule(opts.Out, result.Rule); err != nil {
				fmt.Fprintln(opts.Log, "staged rule:", err)
			}
		}
	}

	// Prepare output directories for both arms.
	if !prepareOutput(beforeOpts) || !prepareOutput(afterOpts) {
		return result, 1
	}

	// Write manifests for both arms.
	if !opts.DryRun {
		if err := startManifest(beforeOpts, selection, resuming); err != nil {
			fmt.Fprintln(opts.Log, "manifest (before):", err)
		}
		if err := startManifest(afterOpts, selection, resuming); err != nil {
			fmt.Fprintln(opts.Log, "manifest (after):", err)
		}
	}

	// Scan for kept results in both arms across all runs.
	var keptBefore, keptAfter map[int]Result
	var supersededBefore, supersededAfter float64
	if resuming {
		keptBefore, keptAfter, supersededBefore, supersededAfter = scanKeptStaged(beforeDir, afterDir, allPairs, opts.Log)
		fmt.Fprintf(opts.Log, "staged resume: kept %d before, %d after case-runs\n", len(keptBefore), len(keptAfter))
	} else {
		keptBefore = map[int]Result{}
		keptAfter = map[int]Result{}
	}

	// Build durations for ordering.
	durations := map[string]float64{}
	if opts.Durations != "" {
		if d, err := durationsOf(opts.Durations); err == nil {
			durations = d
		} else {
			fmt.Fprintln(opts.Log, "durations:", err)
		}
	}
	if resuming {
		durations = map[string]float64{}
		for i, res := range keptBefore {
			name := filepath.Base(allPairs[i/2].before.unit.caseDir)
			if t := unitDuration(res); t > durations[name] {
				durations[name] = t
			}
		}
		for i, res := range keptAfter {
			name := filepath.Base(allPairs[i/2].after.unit.caseDir)
			if t := unitDuration(res); t > durations[name] {
				durations[name] = t
			}
		}
	}

	// --- Stage 1: run 1 of every case in both arms ---
	stage1Pairs := filterStagedPairsByRun(allPairs, stagedFirstLookRuns)
	stage1Order := stagedInterleavedOrder(stage1Pairs, durations)
	stage1Units := stagedUnits(stage1Pairs)

	// Build the kept maps for stage 1 (indices into the stage-1 flat list).
	stage1KeptBefore := map[int]Result{}
	stage1KeptAfter := map[int]Result{}
	for i, p := range stage1Pairs {
		// Find the corresponding index in allPairs
		for j, ap := range allPairs {
			if ap.caseName == p.caseName && ap.run == p.run {
				if res, ok := keptBefore[2*j]; ok {
					stage1KeptBefore[2*i] = res
				}
				if res, ok := keptAfter[2*j+1]; ok {
					stage1KeptAfter[2*i+1] = res
				}
				break
			}
		}
	}

	resultsBefore1, resultsAfter1, skippedBefore1, skippedAfter1, ceilingHit1 := runStagedUnits(
		stage1Units, stage1Order, opts, stage1KeptBefore, stage1KeptAfter, supersededBefore, supersededAfter)
	wallClock1 := phaseNow().Sub(wallStarted).Seconds()

	// Build stage-1 aggregates.
	aggBefore1, aggAfter1, corpusBefore1, corpusAfter1, codeBefore1, codeAfter1 := buildStagedAggregates(
		stage1Pairs, resultsBefore1, resultsAfter1, skippedBefore1, skippedAfter1,
		beforeOpts, afterOpts, supersededBefore, supersededAfter, opts.TotalRuns)

	// Check if the stage was interrupted or hit the ceiling.
	interrupted := opts.Context != nil && opts.Context.Err() != nil
	ceilingStopped := ceilingHit1

	// Apply the first look.
	totalCases := countDistinctCases(aggBefore1.Cases)
	if totalCases == 0 {
		totalCases = countDistinctCases(aggAfter1.Cases)
	}
	firstLook := stagedLookAt(result.Rule, aggBefore1, aggAfter1, result.Rule.FirstLookRuns, result.Rule.FirstLookLevel, "first look", totalCases, wallClock1)

	// Check the paired share: under the minimum, the look does not decide.
	var decision string
	var looks []StagedLook
	var runsAvoided int
	if firstLook.Paired < int(float64(totalCases)*result.Rule.MinPairedShare) {
		msg := fmt.Sprintf("staged: only %d of %d cases can be paired at the first look (minimum %.0f%%); the look does not decide and the comparison stops", firstLook.Paired, totalCases, result.Rule.MinPairedShare*100)
		fmt.Fprintln(opts.Log, msg)
		firstLook.Decision = "too few paired cases"
		decision = "too few paired cases"
		looks = []StagedLook{firstLook}
		runsAvoided = opts.TotalRuns - result.Rule.FirstLookRuns
	} else {
		firstLook.Decision = stagedDecision(firstLook, result.Rule)
		looks = []StagedLook{firstLook}
		decision = firstLook.Decision
		if decision != "undecided" {
			runsAvoided = opts.TotalRuns - result.Rule.FirstLookRuns
		}
	}

	// If the stage was interrupted or hit the ceiling, no decision is yielded.
	if interrupted {
		decision = "not decided: interrupted"
	} else if ceilingStopped {
		decision = "not decided: cost ceiling"
	}

	// If the first look decided (or the stage was stopped), write results and return.
	if decision != "undecided" {
		return finishStagedRun(result, aggBefore1, aggAfter1, corpusBefore1, corpusAfter1,
			codeBefore1, codeAfter1, beforeOpts, afterOpts, caseDirs, opts, decision, looks, runsAvoided,
			interrupted, ceilingStopped, wallClock1)
	}

	// --- Stage 2: runs 2..N ---
	stage2Pairs := filterStagedPairsByRunRange(allPairs, stagedFirstLookRuns+1, opts.TotalRuns)
	if len(stage2Pairs) == 0 {
		// TotalRuns is 1: the first look was undecided and there are no more runs.
		return finishStagedRun(result, aggBefore1, aggAfter1, corpusBefore1, corpusAfter1,
			codeBefore1, codeAfter1, beforeOpts, afterOpts, caseDirs, opts, "undecided", looks, 0,
			interrupted, ceilingStopped, wallClock1)
	}

	stage2Order := stagedInterleavedOrder(stage2Pairs, durations)
	stage2Units := stagedUnits(stage2Pairs)

	// Build the kept maps for stage 2.
	stage2KeptBefore := map[int]Result{}
	stage2KeptAfter := map[int]Result{}
	for i, p := range stage2Pairs {
		for j, ap := range allPairs {
			if ap.caseName == p.caseName && ap.run == p.run {
				if res, ok := keptBefore[2*j]; ok {
					stage2KeptBefore[2*i] = res
				}
				if res, ok := keptAfter[2*j+1]; ok {
					stage2KeptAfter[2*i+1] = res
				}
				break
			}
		}
	}

	// The shared cost ceiling must account for stage 1's spending. We pass the stage-1 results'
	// cost by adjusting the superseded cost: the stage-2 runner starts with the stage-1 cost
	// already spent.
	stage1SpentBefore := 0.0
	stage1SpentAfter := 0.0
	for _, r := range resultsBefore1 {
		stage1SpentBefore += r.CostUSD
	}
	for _, r := range resultsAfter1 {
		stage1SpentAfter += r.CostUSD
	}

	resultsBefore2, resultsAfter2, skippedBefore2, skippedAfter2, ceilingHit2 := runStagedUnits(
		stage2Units, stage2Order, opts, stage2KeptBefore, stage2KeptAfter,
		supersededBefore+stage1SpentBefore, supersededAfter+stage1SpentAfter)
	wallClock2 := phaseNow().Sub(wallStarted).Seconds()

	interrupted = opts.Context != nil && opts.Context.Err() != nil
	ceilingStopped = ceilingHit2

	// Build full aggregates from all results (stage 1 + stage 2).
	// We need to combine the results. The simplest way: build pairs for all runs and use all results.
	allResultsBefore := make([]Result, len(allPairs)*2)
	allResultsAfter := make([]Result, len(allPairs)*2)
	allSkippedBefore := make([]bool, len(allPairs)*2)
	allSkippedAfter := make([]bool, len(allPairs)*2)

	// Map stage-1 results back to allPairs indices.
	for i, p := range stage1Pairs {
		for j, ap := range allPairs {
			if ap.caseName == p.caseName && ap.run == p.run {
				allResultsBefore[2*j] = resultsBefore1[2*i]
				allResultsAfter[2*j+1] = resultsAfter1[2*i+1]
				allSkippedBefore[2*j] = skippedBefore1[2*i]
				allSkippedAfter[2*j+1] = skippedAfter1[2*i+1]
				break
			}
		}
	}
	// Map stage-2 results back to allPairs indices.
	for i, p := range stage2Pairs {
		for j, ap := range allPairs {
			if ap.caseName == p.caseName && ap.run == p.run {
				allResultsBefore[2*j] = resultsBefore2[2*i]
				allResultsAfter[2*j+1] = resultsAfter2[2*i+1]
				allSkippedBefore[2*j] = skippedBefore2[2*i]
				allSkippedAfter[2*j+1] = skippedAfter2[2*i+1]
				break
			}
		}
	}

	// Build full aggregates from all results.
	aggBefore, aggAfter, corpusBefore, corpusAfter, codeBefore, codeAfter := buildStagedAggregates(
		allPairs, allResultsBefore, allResultsAfter, allSkippedBefore, allSkippedAfter,
		beforeOpts, afterOpts, supersededBefore, supersededAfter, opts.TotalRuns)

	// Apply the final look.
	finalLook := stagedLookAt(result.Rule, aggBefore, aggAfter, opts.TotalRuns, result.Rule.FinalLookLevel, "final look", totalCases, wallClock2)
	finalLook.Decision = stagedDecision(finalLook, result.Rule)
	looks = append(looks, finalLook)
	decision = finalLook.Decision

	if interrupted {
		decision = "not decided: interrupted"
	} else if ceilingStopped {
		decision = "not decided: cost ceiling"
	}

	return finishStagedRun(result, aggBefore, aggAfter, corpusBefore, corpusAfter,
		codeBefore, codeAfter, beforeOpts, afterOpts, caseDirs, opts, decision, looks, 0,
		interrupted, ceilingStopped, wallClock2)
}

// finishStagedRun writes the artifacts for both arms, renders staged.md, and returns the result.
func finishStagedRun(
	result StagedResult,
	aggBefore, aggAfter Aggregate,
	corpusBefore, corpusAfter []CorpusCase,
	codeBefore, codeAfter int,
	beforeOpts, afterOpts Options,
	caseDirs []string,
	opts StagedOptions,
	decision string,
	looks []StagedLook,
	runsAvoided int,
	interrupted, ceilingStopped bool,
	wallClock float64,
) (StagedResult, int) {
	// Record sessions for both arms. Each arm gets this session's own wall clock share:
	// both arms run in one window, so we record the whole reading's wall clock on the
	// staged result, not per arm. Each arm's session gets a proportional share.
	if !opts.DryRun {
		// Split the wall clock evenly between the two arms' sessions.
		perArm := wallClock / 2
		recordSession(beforeOpts.Out, perArm)
		recordSession(afterOpts.Out, perArm)
	}

	result.Before = aggBefore
	result.After = aggAfter
	result.Decision = decision
	result.Looks = looks
	result.RunsAvoided = runsAvoided
	result.Interrupted = interrupted
	result.CeilingStopped = ceilingStopped
	result.WallClock = wallClock
	result.BeforeConfig = opts.BeforeConfig
	result.AfterConfig = opts.AfterConfig

	// Write artifacts for both arms.
	_, codeBefore = writeArtifacts(aggBefore, codeBefore, caseDirs, beforeOpts)
	_, codeAfter = writeArtifacts(aggAfter, codeAfter, caseDirs, afterOpts)

	// Write staged.md and print it.
	if !opts.DryRun {
		md := stagedMarkdown(result)
		if err := os.WriteFile(filepath.Join(opts.Out, "staged.md"), []byte(md), 0o644); err != nil {
			fmt.Fprintln(opts.Log, "staged.md:", err)
		}
		fmt.Print(md)
	}

	code := codeBefore
	if codeAfter != 0 && code == 0 {
		code = codeAfter
	}
	if (ceilingStopped || result.CeilingStopped) && code == 0 {
		code = ExitCostCeiling
	}
	if interrupted && code == 0 {
		code = 1
	}
	return result, code
}

// applyStagedRule applies the stopping rule to two finished (or partially finished) aggregates.
// It returns the decision, the looks taken, and how many runs were avoided.
func applyStagedRule(rule StagedRule, before, after Aggregate, totalRuns int, wallClock float64, log io.Writer) (string, []StagedLook, int) {
	var looks []StagedLook
	totalCases := countDistinctCases(before.Cases)
	if totalCases == 0 {
		totalCases = countDistinctCases(after.Cases)
	}

	firstLook := stagedLookAt(rule, before, after, rule.FirstLookRuns, rule.FirstLookLevel, "first look", totalCases, wallClock)
	looks = append(looks, firstLook)

	if firstLook.Paired < int(float64(totalCases)*rule.MinPairedShare) {
		msg := fmt.Sprintf("staged: only %d of %d cases can be paired at the first look (minimum %.0f%%); the look does not decide and the comparison stops", firstLook.Paired, totalCases, rule.MinPairedShare*100)
		fmt.Fprintln(log, msg)
		firstLook.Decision = "too few paired cases"
		return "too few paired cases", looks, totalRuns - rule.FirstLookRuns
	}

	decision := stagedDecision(firstLook, rule)
	firstLook.Decision = decision
	if decision != "undecided" {
		return decision, looks, totalRuns - rule.FirstLookRuns
	}

	if totalRuns <= rule.FirstLookRuns {
		firstLook.Decision = "undecided"
		return "undecided", looks, 0
	}

	finalLook := stagedLookAt(rule, before, after, totalRuns, rule.FinalLookLevel, "final look", totalCases, wallClock)
	looks = append(looks, finalLook)
	finalDecision := stagedDecision(finalLook, rule)
	finalLook.Decision = finalDecision
	return finalDecision, looks, 0
}

// stagedLookAt computes one look at the paired difference using only the first `runs` runs per case.
func stagedLookAt(rule StagedRule, before, after Aggregate, runs int, level float64, name string, totalCases int, wallClock float64) StagedLook {
	beforeFiltered := filterRuns(before, runs)
	afterFiltered := filterRuns(after, runs)
	clusters := clusterCases(beforeFiltered, afterFiltered)
	look := StagedLook{
		Name:      name,
		Runs:      runs,
		Level:     level,
		Paired:    len(clusters.cases),
		Total:     totalCases,
		CostUSD:   before.CostUSD + after.CostUSD,
		WallClock: wallClock,
	}
	if len(clusters.cases) == 0 || clusters.before.defects == 0 || clusters.after.defects == 0 {
		look.Decision = "unavailable"
		return look
	}
	low, high := clusters.boundsAt(level)
	look.Low = low
	look.High = high
	look.Difference = (float64(clusters.after.caught) / float64(clusters.after.defects)) - (float64(clusters.before.caught) / float64(clusters.before.defects))
	return look
}

// stagedDecision applies the stopping rule's decision logic to one look.
func stagedDecision(look StagedLook, rule StagedRule) string {
	if look.Decision == "unavailable" {
		return "unavailable"
	}
	if look.Low > 0 {
		return "better"
	}
	if look.High < 0 {
		return "worse"
	}
	if look.Low >= -rule.NoChangeBand && look.High <= rule.NoChangeBand {
		return "no important change"
	}
	return "undecided"
}

// filterRuns keeps only the first `runs` runs per case in an aggregate.
func filterRuns(agg Aggregate, runs int) Aggregate {
	byCase := runsByCase(agg.Cases)
	var cases []Result
	for _, name := range unionCaseNames(byCase, map[string][]Result{}) {
		rlist := byCase[name]
		if len(rlist) > runs {
			rlist = rlist[:runs]
		}
		cases = append(cases, rlist...)
	}
	agg.Cases = cases
	return agg
}

// countDistinctCases counts the distinct case names in a list of results.
func countDistinctCases(results []Result) int {
	seen := map[string]bool{}
	for _, r := range results {
		seen[r.Case] = true
	}
	return len(seen)
}

// stagedMarkdown renders the staged comparison report.
func stagedMarkdown(result StagedResult) string {
	var w strings.Builder
	w.WriteString("# Staged comparison\n\n")
	w.WriteString("## The rule\n\n")
	w.WriteString(fmt.Sprintf("- Primary metric: %s, difference after minus before, paired by case over cases valid in both arms\n", result.Rule.PrimaryMetric))
	w.WriteString(fmt.Sprintf("- First look after %d run(s) per case in both arms, at %.0f%% confidence\n", result.Rule.FirstLookRuns, result.Rule.FirstLookLevel*100))
	w.WriteString("- Interval excludes 0: stop, \"better\" or \"worse\"\n")
	w.WriteString(fmt.Sprintf("- Interval inside ±%.2f: stop, \"no important change\"\n", result.Rule.NoChangeBand))
	w.WriteString(fmt.Sprintf("- Otherwise run the remaining repetitions (%d runs in total)\n", result.Rule.TotalRuns))
	w.WriteString(fmt.Sprintf("- Final look over all runs at %.0f%%, same rules, else \"undecided\"\n", result.Rule.FinalLookLevel*100))
	w.WriteString(fmt.Sprintf("- Total chance of a false difference over the two looks: %.0f%% + %.0f%% = %.0f%%, by splitting it\n", (1-result.Rule.FirstLookLevel)*100, (1-result.Rule.FinalLookLevel)*100, ((1-result.Rule.FirstLookLevel)+(1-result.Rule.FinalLookLevel))*100))
	w.WriteString("- Only the primary metric decides stopping. The other metrics print through the Metrics table for information.\n")
	w.WriteString("- Stopping early makes the printed difference slightly optimistic.\n")
	w.WriteString(fmt.Sprintf("- Too many failed or invalid runs: when under %.0f%% of the cases can be paired at a look, that look does not decide; the comparison stops with a clear message.\n", result.Rule.MinPairedShare*100))
	w.WriteString("\n## Arms\n\n")
	w.WriteString(fmt.Sprintf("- Before arm config: %s\n", result.BeforeConfig))
	w.WriteString(fmt.Sprintf("- After arm config: %s\n", result.AfterConfig))
	w.WriteString(fmt.Sprintf("- Wall clock (whole staged reading): %.1fs\n", result.WallClock))
	w.WriteString("\n## Looks\n\n")
	w.WriteString("| look | runs | level | difference | interval | cases | cost | wall clock | decision |\n")
	w.WriteString("|---|---|---|---|---|---|---|---|---|\n")
	for _, look := range result.Looks {
		interval := "-"
		if look.Low != 0 || look.High != 0 {
			interval = fmt.Sprintf("[%+.3f, %+.3f]", look.Low, look.High)
		}
		fmt.Fprintf(&w, "| %s | %d | %.0f%% | %+.3f | %s | %d/%d | $%.3f | %.1fs | %s |\n",
			look.Name, look.Runs, look.Level*100, look.Difference, interval, look.Paired, look.Total, look.CostUSD, look.WallClock, look.Decision)
	}
	w.WriteString("\n## Decision\n\n")
	if result.Interrupted {
		w.WriteString("**not decided: interrupted**\n\n")
	} else if result.CeilingStopped {
		w.WriteString("**not decided: cost ceiling**\n\n")
	} else {
		w.WriteString(fmt.Sprintf("**%s**\n\n", result.Decision))
	}
	w.WriteString(fmt.Sprintf("Runs avoided: %d\n\n", result.RunsAvoided))
	w.WriteString("## Comparison\n\n")
	// The two arms have different agent configurations by design (that is the A/B test).
	// We keep every other refusal from CompareWith (model, runner, corpus, cases, defect counts,
	// rounds, sessions) and only skip the agent-config refusal. Both configs are printed above.
	before := result.Before
	after := result.After
	// Build the comparison using the same metric engine, but check all refusals except agent-config.
	if err := refuseStagedComparison(before, after); err != nil {
		w.WriteString(fmt.Sprintf("Comparison refused: %v\n\n", err))
	} else {
		cmp := Comparison{Before: before, After: after}
		cmp.Metrics = compareMetrics(before, after)
		cmp.Families = compareFamilies(before, after)
		cmp.Movers = compareMovers(before, after)
		cmp.SkillFiles = compareSkillFiles(before, after)
		beforeResults := caseResults(before)
		afterResults := caseResults(after)
		names := make([]string, 0, len(beforeResults))
		for name := range beforeResults {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			row := CompareRow{Case: name, Before: beforeResults[name], After: afterResults[name]}
			row.OnlyAfterValid = (row.Before.Failed || row.Before.Invalid) && !(row.After.Failed || row.After.Invalid)
			cmp.Rows = append(cmp.Rows, row)
		}
		w.WriteString(cmp.Markdown())
	}
	return w.String()
}

// refuseStagedComparison applies every CompareWith refusal except the agent-config one, which is
// deliberately different between the two arms of a staged comparison.
func refuseStagedComparison(before, after Aggregate) error {
	bp, ap := aggregateProvenance(before), aggregateProvenance(after)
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
		refuseEnvironment,
		// refuseAgentConfig is deliberately skipped: the two arms have different configs by design.
	}
	for _, check := range checks {
		if err := check(bp, ap); err != nil {
			return err
		}
	}
	if err := refuseCorpusMismatch(before, after); err != nil {
		return err
	}
	return refuseCaseSetMismatch(caseResults(before), caseResults(after))
}

// Replay applies the same stopping rule to two finished readings without running any agent.
// It uses run 1 as the first look and also prints the decision with every other pairing of
// before run i with after run j as the first look. It writes nothing and allows different
// skill versions.
func Replay(beforeDir, afterDir string, log io.Writer) (string, error) {
	before, err := readAggregate(beforeDir)
	if err != nil {
		return "", fmt.Errorf("read before reading: %w", err)
	}
	after, err := readAggregate(afterDir)
	if err != nil {
		return "", fmt.Errorf("read after reading: %w", err)
	}
	rule := defaultStagedRule()

	maxBeforeRuns := maxRunsInAggregate(before)
	maxAfterRuns := maxRunsInAggregate(after)

	var w strings.Builder
	w.WriteString("# Staged replay\n\n")
	w.WriteString(fmt.Sprintf("Before: %s\n\nAfter: %s\n\n", beforeDir, afterDir))
	w.WriteString("## The rule\n\n")
	w.WriteString(fmt.Sprintf("- Primary metric: %s, difference after minus before, paired by case\n", rule.PrimaryMetric))
	w.WriteString(fmt.Sprintf("- First look after %d run(s) per case, at %.0f%% confidence\n", rule.FirstLookRuns, rule.FirstLookLevel*100))
	w.WriteString(fmt.Sprintf("- Interval inside ±%.2f: \"no important change\"\n", rule.NoChangeBand))
	w.WriteString(fmt.Sprintf("- Final look at %.0f%% confidence\n", rule.FinalLookLevel*100))
	w.WriteString("\n## First look (run 1 vs run 1)\n\n")

	firstLook := stagedLookAt(rule, before, after, 1, rule.FirstLookLevel, "first look", countDistinctCases(before.Cases), 0)
	decision := stagedDecision(firstLook, rule)
	firstLook.Decision = decision
	w.WriteString(fmt.Sprintf("Difference: %+.3f, interval [%+.3f, %+.3f], paired %d cases\n\n", firstLook.Difference, firstLook.Low, firstLook.High, firstLook.Paired))
	w.WriteString(fmt.Sprintf("**Decision: %s**\n\n", decision))

	w.WriteString("## All pairings (before run i vs after run j as first look)\n\n")
	w.WriteString("| before run | after run | difference | interval | paired | decision |\n")
	w.WriteString("|---|---|---|---|---|---|\n")
	for i := 1; i <= maxBeforeRuns; i++ {
		for j := 1; j <= maxAfterRuns; j++ {
			b := filterRunsToRun(before, i)
			a := filterRunsToRun(after, j)
			clusters := clusterCases(b, a)
			if len(clusters.cases) == 0 || clusters.before.defects == 0 || clusters.after.defects == 0 {
				fmt.Fprintf(&w, "| %d | %d | - | - | 0 | unavailable |\n", i, j)
				continue
			}
			low, high := clusters.boundsAt(rule.FirstLookLevel)
			diff := (float64(clusters.after.caught) / float64(clusters.after.defects)) - (float64(clusters.before.caught) / float64(clusters.before.defects))
			look := StagedLook{Difference: diff, Low: low, High: high, Paired: len(clusters.cases)}
			d := stagedDecision(look, rule)
			fmt.Fprintf(&w, "| %d | %d | %+.3f | [%+.3f, %+.3f] | %d | %s |\n", i, j, diff, low, high, len(clusters.cases), d)
		}
	}

	out := w.String()
	fmt.Fprint(log, out)
	return out, nil
}

// maxRunsInAggregate returns the maximum run number present in an aggregate.
func maxRunsInAggregate(agg Aggregate) int {
	max := 0
	for _, r := range agg.Cases {
		if r.Run > max {
			max = r.Run
		}
	}
	return max
}

// filterRunsToRun keeps only runs with the given run number in an aggregate.
func filterRunsToRun(agg Aggregate, run int) Aggregate {
	var cases []Result
	for _, r := range agg.Cases {
		if r.Run == run {
			cases = append(cases, r)
		}
	}
	agg.Cases = cases
	return agg
}

// normalizeStagedOptions fills the defaults a staged comparison cannot start without.
func normalizeStagedOptions(opts StagedOptions) StagedOptions {
	opts.Options = normalizeOptions(opts.Options)
	if opts.TotalRuns <= 0 {
		opts.TotalRuns = stagedTotalRuns
	}
	return opts
}
