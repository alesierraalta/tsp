package bench

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
	// BeforeConfig and AfterConfig are the normalized agent-config modes the arms run with (the
	// values configModeFor returns for what --before-config and --after-config accept: bench, none,
	// product, custom or inherited). Each arm runs with its own configuration; one scorer and one
	// build score both arms.
	BeforeConfig string
	AfterConfig  string
	// TotalRuns is the number of runs per case in both arms when the first look does not decide.
	TotalRuns int
	// BeforeConfigDir and AfterConfigDir are the agent configuration directories the arms run
	// with, resolved by the caller from BeforeConfig and AfterConfig. Empty inherits the
	// operator's configuration, and the recorded agent_config mode then does not describe what
	// ran: a reading whose arms share the operator's config is not the A/B the flags name.
	BeforeConfigDir string
	AfterConfigDir  string
	// BeforeSkillFile and AfterSkillFile name the skill whose version each arm's reading
	// records; empty records "unknown".
	BeforeSkillFile string
	AfterSkillFile  string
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
			di, okI := durationFor(durations, pairs[pairOrder[i]].caseName)
			dj, okJ := durationFor(durations, pairs[pairOrder[j]].caseName)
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
// The arms flatten into the one scheduler Run uses: pair i occupies indices 2*i (before) and 2*i+1
// (after), each unit carries its arm's own options, and each unit is named by arm in the log. A
// cancelled context does NOT set ceilingHit: only the cost ceiling does. A unit skipped because
// the context was cancelled is marked skipped but the comparison reports "not decided: interrupted".
func runStagedUnits(units []stagedUnit, order []int, opts StagedOptions, keptBefore, keptAfter map[int]Result, supersededBefore, supersededAfter float64) ([]Result, []Result, []bool, []bool, bool) {
	flat := make([]unit, len(units))
	flatOpts := make([]Options, len(units))
	labels := make([]string, len(units))
	kept := map[int]Result{}
	for i, u := range units {
		flat[i] = u.unit
		flatOpts[i] = u.opts
		labels[i] = u.arm.String() + "/" + filepath.Base(u.unit.caseDir)
		if u.arm == armBefore {
			if res, ok := keptBefore[i]; ok {
				kept[i] = res
			}
		} else {
			if res, ok := keptAfter[i]; ok {
				kept[i] = res
			}
		}
	}
	results, skipped, ceilingHit := scheduleUnits(flat, order, opts.Options, kept, supersededBefore+supersededAfter,
		unitHooks{
			label: func(i int, u unit) string { return labels[i] },
			opts:  func(i int, u unit) Options { return flatOpts[i] },
		})
	resultsBefore := make([]Result, len(units))
	resultsAfter := make([]Result, len(units))
	skippedBefore := make([]bool, len(units))
	skippedAfter := make([]bool, len(units))
	for i, u := range units {
		if u.arm == armBefore {
			resultsBefore[i] = results[i]
			skippedBefore[i] = skipped[i]
		} else {
			resultsAfter[i] = results[i]
			skippedAfter[i] = skipped[i]
		}
	}
	return resultsBefore, resultsAfter, skippedBefore, skippedAfter, ceilingHit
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

// stagedRun threads one staged comparison pass through its steps: prepare, resume, rule, reading,
// kept scan, stage 1, the first look, stage 2 when the first look is undecided, the final look,
// and the write.
type stagedRun struct {
	opts        StagedOptions
	result      StagedResult
	wallStarted time.Time

	caseDirs  []string
	allPairs  []stagedPair
	selection []CorpusCase

	beforeDir, afterDir   string
	beforeOpts, afterOpts Options
	resuming              bool

	keptBefore, keptAfter             map[int]Result
	supersededBefore, supersededAfter float64
	durations                         map[string]float64
}

// stagedStage is one stage of the comparison: the pairs it ran and the results and skips they
// produced, in the stage's own flat order (pair i at indices 2*i before, 2*i+1 after).
type stagedStage struct {
	pairs                       []stagedPair
	resultsBefore, resultsAfter []Result
	skippedBefore, skippedAfter []bool
	ceilingHit                  bool
	wallClock                   float64
}

// foldAll maps a stage's results back onto the all-pairs flat indices, so the final aggregate
// covers every run of every case in the units' own order.
func (st stagedStage) foldAll(allPairs []stagedPair, resultsBefore, resultsAfter []Result, skippedBefore, skippedAfter []bool) {
	for i, p := range st.pairs {
		for j, ap := range allPairs {
			if ap.caseName == p.caseName && ap.run == p.run {
				resultsBefore[2*j] = st.resultsBefore[2*i]
				resultsAfter[2*j+1] = st.resultsAfter[2*i+1]
				skippedBefore[2*j] = st.skippedBefore[2*i]
				skippedAfter[2*j+1] = st.skippedAfter[2*i+1]
				break
			}
		}
	}
}

// stagedKeptForPairs builds a stage's kept maps (indices into the stage's own flat list) from the
// kept maps of all pairs: stage pair i sits at all-pairs index j when the case and run match.
func stagedKeptForPairs(pairs, allPairs []stagedPair, keptBefore, keptAfter map[int]Result) (map[int]Result, map[int]Result) {
	stageKeptBefore := map[int]Result{}
	stageKeptAfter := map[int]Result{}
	for i, p := range pairs {
		for j, ap := range allPairs {
			if ap.caseName == p.caseName && ap.run == p.run {
				if res, ok := keptBefore[2*j]; ok {
					stageKeptBefore[2*i] = res
				}
				if res, ok := keptAfter[2*j+1]; ok {
					stageKeptAfter[2*i+1] = res
				}
				break
			}
		}
	}
	return stageKeptBefore, stageKeptAfter
}

// prepare resolves the cases and builds the pairs, the per-arm options and the selection digest.
func (s *stagedRun) prepare() bool {
	caseDirs, found := resolveCaseDirs(s.opts.Options)
	if !found {
		return false
	}
	var err error
	if caseDirs, err = selectCases(caseDirs, s.opts.Families); err != nil {
		fmt.Fprintln(s.opts.Log, "families:", err)
		return false
	}
	s.caseDirs = caseDirs

	// Each arm gets its own output directory and agent configuration.
	s.beforeDir = filepath.Join(s.opts.Out, "before")
	s.afterDir = filepath.Join(s.opts.Out, "after")
	s.beforeOpts = s.opts.Options
	s.beforeOpts.Out = s.beforeDir
	s.beforeOpts.ConfigMode = s.opts.BeforeConfig
	s.beforeOpts.ConfigDir = s.opts.BeforeConfigDir
	s.beforeOpts.SkillFile = s.opts.BeforeSkillFile
	s.afterOpts = s.opts.Options
	s.afterOpts.Out = s.afterDir
	s.afterOpts.ConfigMode = s.opts.AfterConfig
	s.afterOpts.ConfigDir = s.opts.AfterConfigDir
	s.afterOpts.SkillFile = s.opts.AfterSkillFile

	// All pairs for the total runs, for resume scanning and for both stages.
	s.allPairs, err = buildStagedPairs(caseDirs, s.opts.TotalRuns, s.beforeOpts, s.afterOpts)
	if err != nil {
		fmt.Fprintln(s.opts.Log, "staged:", err)
		return false
	}

	// Selection digest for the manifest.
	var units []unit
	for _, p := range s.allPairs {
		units = append(units, p.before.unit)
	}
	s.selection = corpusOfUnits(units)
	return true
}

// resume refuses a resume whose rule or either arm's manifest no longer matches, before anything
// is written and before any agent starts, and moves the comparison into the resumed directory.
func (s *stagedRun) resume() bool {
	if s.opts.Resume == "" {
		return true
	}
	s.resuming = true
	if err := checkStagedRuleRefuse(s.opts.Resume); err != nil {
		fmt.Fprintln(s.opts.Log, "staged resume refused:", err)
		return false
	}
	// Each arm is a normal reading: check its manifest with the full checkResume.
	beforeResumeOpts := s.beforeOpts
	beforeResumeOpts.Resume = filepath.Join(s.opts.Resume, "before")
	beforeResumeOpts.Out = filepath.Join(s.opts.Resume, "before")
	if err := checkResume(beforeResumeOpts, s.selection); err != nil {
		fmt.Fprintln(s.opts.Log, "staged resume refused (before arm):", err)
		return false
	}
	afterResumeOpts := s.afterOpts
	afterResumeOpts.Resume = filepath.Join(s.opts.Resume, "after")
	afterResumeOpts.Out = filepath.Join(s.opts.Resume, "after")
	if err := checkResume(afterResumeOpts, s.selection); err != nil {
		fmt.Fprintln(s.opts.Log, "staged resume refused (after arm):", err)
		return false
	}
	// The staged comparison runs in its own directory.
	s.opts.Out = s.opts.Resume
	s.beforeDir = filepath.Join(s.opts.Out, "before")
	s.afterDir = filepath.Join(s.opts.Out, "after")
	s.beforeOpts.Out = s.beforeDir
	s.afterOpts.Out = s.afterDir
	return true
}

// writeRule writes the stopping rule before the first agent starts, or verifies on a resume that
// it is the same one.
func (s *stagedRun) writeRule() bool {
	if s.opts.DryRun {
		return true
	}
	if s.resuming {
		if err := checkStagedRuleRefuse(s.opts.Out); err != nil {
			fmt.Fprintln(s.opts.Log, "staged resume refused:", err)
			return false
		}
		return true
	}
	if err := writeStagedRule(s.opts.Out, s.result.Rule); err != nil {
		fmt.Fprintln(s.opts.Log, "staged rule:", err)
	}
	return true
}

// startReading prepares both arms' output directories and writes their manifests.
func (s *stagedRun) startReading() bool {
	if !prepareOutput(s.beforeOpts) || !prepareOutput(s.afterOpts) {
		return false
	}
	if !s.opts.DryRun {
		if err := startManifest(s.beforeOpts, s.selection, s.resuming); err != nil {
			fmt.Fprintln(s.opts.Log, "manifest (before):", err)
		}
		if err := startManifest(s.afterOpts, s.selection, s.resuming); err != nil {
			fmt.Fprintln(s.opts.Log, "manifest (after):", err)
		}
	}
	return true
}

// scanKept scans both arms for the results an earlier session left and builds the start order's
// durations: a resumed reading orders by its own kept runs, otherwise --durations names an
// earlier reading.
func (s *stagedRun) scanKept() {
	s.keptBefore = map[int]Result{}
	s.keptAfter = map[int]Result{}
	if s.resuming {
		s.keptBefore, s.keptAfter, s.supersededBefore, s.supersededAfter = scanKeptStaged(s.beforeDir, s.afterDir, s.allPairs, s.opts.Log)
		fmt.Fprintf(s.opts.Log, "staged resume: kept %d before, %d after case-runs\n", len(s.keptBefore), len(s.keptAfter))
	}
	s.durations = map[string]float64{}
	if s.opts.Durations != "" {
		if d, err := durationsOf(s.opts.Durations); err == nil {
			s.durations = d
			if !s.resuming {
				// A resumed reading orders by its own kept runs instead, so the earlier reading's
				// source is not used and gets no coverage line.
				var units []unit
				for _, p := range s.allPairs {
					units = append(units, p.before.unit)
				}
				reportDurationCoverage(s.opts.Log, d, units)
			}
		} else {
			fmt.Fprintln(s.opts.Log, "durations:", err)
		}
	}
	if s.resuming {
		s.durations = map[string]float64{}
		for i, res := range s.keptBefore {
			name := filepath.Base(s.allPairs[i/2].before.unit.caseDir)
			if t := unitDuration(res); t > s.durations[name] {
				s.durations[name] = t
			}
		}
		for i, res := range s.keptAfter {
			name := filepath.Base(s.allPairs[i/2].after.unit.caseDir)
			if t := unitDuration(res); t > s.durations[name] {
				s.durations[name] = t
			}
		}
	}
}

// runStage schedules one stage's pairs through the shared worker pool and returns their results.
// extraSpent counts agent cost already paid in an earlier stage, so the shared ceiling accounts
// for it from the start.
func (s *stagedRun) runStage(pairs []stagedPair, extraSpentBefore, extraSpentAfter float64) stagedStage {
	order := stagedInterleavedOrder(pairs, s.durations)
	units := stagedUnits(pairs)
	keptBefore, keptAfter := stagedKeptForPairs(pairs, s.allPairs, s.keptBefore, s.keptAfter)
	resultsBefore, resultsAfter, skippedBefore, skippedAfter, ceilingHit := runStagedUnits(
		units, order, s.opts, keptBefore, keptAfter,
		s.supersededBefore+extraSpentBefore, s.supersededAfter+extraSpentAfter)
	return stagedStage{
		pairs:         pairs,
		resultsBefore: resultsBefore,
		resultsAfter:  resultsAfter,
		skippedBefore: skippedBefore,
		skippedAfter:  skippedAfter,
		ceilingHit:    ceilingHit,
		wallClock:     phaseNow().Sub(s.wallStarted).Seconds(),
	}
}

// StagedRun runs a staged comparison: both arms interleaved through one worker pool, with the
// stopping rule fixed in code and written to staged.json before the first agent starts.
//
// Stage 1 runs run 1 of every case in both arms, applies the first look, and stops if it decides
// (or too few cases pair). Only when unclear does stage 2 run repetitions 2..N, keeping stage 1's
// results, and the final look decides. A cancelled or ceiling-stopped stage never yields a decision:
// the result says "not decided: interrupted" or "not decided: cost ceiling".
func StagedRun(opts StagedOptions) (StagedResult, int) {
	s := &stagedRun{
		opts:        normalizeStagedOptions(opts),
		result:      StagedResult{Rule: defaultStagedRule()},
		wallStarted: phaseNow(),
	}
	if !s.prepare() || !s.resume() || !s.writeRule() || !s.startReading() {
		return s.result, 1
	}
	s.scanKept()

	// --- Stage 1: run 1 of every case in both arms ---
	stage1 := s.runStage(filterStagedPairsByRun(s.allPairs, stagedFirstLookRuns), 0, 0)
	aggBefore1, aggAfter1, corpusBefore1, corpusAfter1, codeBefore1, codeAfter1 := buildStagedAggregates(
		stage1.pairs, stage1.resultsBefore, stage1.resultsAfter, stage1.skippedBefore, stage1.skippedAfter,
		s.beforeOpts, s.afterOpts, s.supersededBefore, s.supersededAfter, stagedFirstLookRuns)

	// Check if the stage was interrupted or hit the ceiling.
	interrupted := s.opts.Context != nil && s.opts.Context.Err() != nil
	ceilingStopped := stage1.ceilingHit

	// Apply the first look.
	totalCases := countDistinctCases(aggBefore1.Cases)
	if totalCases == 0 {
		totalCases = countDistinctCases(aggAfter1.Cases)
	}
	firstLook := stagedLookAt(s.result.Rule, aggBefore1, aggAfter1, s.result.Rule.FirstLookRuns, s.result.Rule.FirstLookLevel, "first look", totalCases, stage1.wallClock)

	// Runs avoided are the planned stage-2 agent runs that never started: both arms of every
	// remaining repetition (controls included), minus the runs an earlier session already paid
	// for and kept. Stage 2 runs only when the first look is undecided, so whenever it does not
	// run, every planned stage-2 run that was not kept is one not started.
	stage2Pairs := filterStagedPairsByRunRange(s.allPairs, stagedFirstLookRuns+1, s.opts.TotalRuns)
	plannedStage2 := 2 * len(stage2Pairs)
	keptStage2 := 0
	for j, ap := range s.allPairs {
		if ap.run <= stagedFirstLookRuns {
			continue
		}
		if _, ok := s.keptBefore[2*j]; ok {
			keptStage2++
		}
		if _, ok := s.keptAfter[2*j+1]; ok {
			keptStage2++
		}
	}

	// Check the paired share: under the minimum, the look does not decide.
	var decision string
	var looks []StagedLook
	runsAvoided := plannedStage2 - keptStage2
	if firstLook.Paired < int(float64(totalCases)*s.result.Rule.MinPairedShare) {
		msg := fmt.Sprintf("staged: only %d of %d cases can be paired at the first look (minimum %.0f%%); the look does not decide and the comparison stops", firstLook.Paired, totalCases, s.result.Rule.MinPairedShare*100)
		fmt.Fprintln(s.opts.Log, msg)
		firstLook.Decision = "too few paired cases"
		decision = "too few paired cases"
		looks = []StagedLook{firstLook}
	} else {
		firstLook.Decision = stagedDecision(firstLook, s.result.Rule)
		looks = []StagedLook{firstLook}
		decision = firstLook.Decision
	}

	// If the stage was interrupted or hit the ceiling, no decision is yielded.
	if interrupted {
		decision = "not decided: interrupted"
	} else if ceilingStopped {
		decision = "not decided: cost ceiling"
	}

	// If the first look decided (or the stage was stopped), write results and return.
	if decision != "undecided" {
		return finishStagedRun(s.result, aggBefore1, aggAfter1, corpusBefore1, corpusAfter1,
			codeBefore1, codeAfter1, s.beforeOpts, s.afterOpts, s.caseDirs, s.opts, decision, looks, runsAvoided,
			interrupted, ceilingStopped, stage1.wallClock)
	}

	// --- Stage 2: runs 2..N ---
	if len(stage2Pairs) == 0 {
		// TotalRuns is 1: the first look was undecided and there are no more runs.
		return finishStagedRun(s.result, aggBefore1, aggAfter1, corpusBefore1, corpusAfter1,
			codeBefore1, codeAfter1, s.beforeOpts, s.afterOpts, s.caseDirs, s.opts, "undecided", looks, runsAvoided,
			interrupted, ceilingStopped, stage1.wallClock)
	}

	// The shared cost ceiling must account for stage 1's spending: the stage-2 runner starts with
	// the stage-1 cost already spent, passed through the superseded cost.
	stage1SpentBefore, stage1SpentAfter := 0.0, 0.0
	for _, r := range stage1.resultsBefore {
		stage1SpentBefore += r.CostUSD
	}
	for _, r := range stage1.resultsAfter {
		stage1SpentAfter += r.CostUSD
	}
	stage2 := s.runStage(stage2Pairs, stage1SpentBefore, stage1SpentAfter)
	wallClock2 := stage2.wallClock

	interrupted = s.opts.Context != nil && s.opts.Context.Err() != nil
	ceilingStopped = stage2.ceilingHit

	// Build the full aggregates from all results (stage 1 + stage 2), mapped back onto the
	// all-pairs indices so every run of every case is covered in the units' own order.
	allResultsBefore := make([]Result, len(s.allPairs)*2)
	allResultsAfter := make([]Result, len(s.allPairs)*2)
	allSkippedBefore := make([]bool, len(s.allPairs)*2)
	allSkippedAfter := make([]bool, len(s.allPairs)*2)
	stage1.foldAll(s.allPairs, allResultsBefore, allResultsAfter, allSkippedBefore, allSkippedAfter)
	stage2.foldAll(s.allPairs, allResultsBefore, allResultsAfter, allSkippedBefore, allSkippedAfter)

	aggBefore, aggAfter, corpusBefore, corpusAfter, codeBefore, codeAfter := buildStagedAggregates(
		s.allPairs, allResultsBefore, allResultsAfter, allSkippedBefore, allSkippedAfter,
		s.beforeOpts, s.afterOpts, s.supersededBefore, s.supersededAfter, s.opts.TotalRuns)

	// Apply the final look.
	finalLook := stagedLookAt(s.result.Rule, aggBefore, aggAfter, s.opts.TotalRuns, s.result.Rule.FinalLookLevel, "final look", totalCases, wallClock2)
	finalLook.Decision = stagedDecision(finalLook, s.result.Rule)
	looks = append(looks, finalLook)
	decision = finalLook.Decision

	if interrupted {
		decision = "not decided: interrupted"
	} else if ceilingStopped {
		decision = "not decided: cost ceiling"
	}

	// Stage 2 ran: the runs not started are the stage-2 units the ceiling or a cancellation kept
	// from starting. Kept and finished runs were started and paid for, so they are not avoided.
	runsAvoided = 0
	for i := range stage2Pairs {
		if stage2.skippedBefore[2*i] {
			runsAvoided++
		}
		if stage2.skippedAfter[2*i+1] {
			runsAvoided++
		}
	}

	return finishStagedRun(s.result, aggBefore, aggAfter, corpusBefore, corpusAfter,
		codeBefore, codeAfter, s.beforeOpts, s.afterOpts, s.caseDirs, s.opts, decision, looks, runsAvoided,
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
	// Record sessions for both arms. Both arms share one window, so each arm's session records
	// this session's real wall clock: the whole staged reading. An arm's aggregate leaves wall
	// clock and effective parallelism unrecorded, because an arm's own parallelism is not
	// measured in a shared window; the staged page holds the reading's own.
	if !opts.DryRun {
		recordSession(beforeOpts.Out, wallClock)
		recordSession(afterOpts.Out, wallClock)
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

// refuseStagedComparison applies every CompareWith refusal except the ones the two arms
// deliberately differ on: the agent configuration (the A/B the flags named) and the skill version
// (the bare arm runs no skill, so it records "unknown" beside the bench arm's own version). Each
// arm's manifest records its own skill digest, so the difference is on the record rather than
// silently widening the comparison.
func refuseStagedComparison(before, after Aggregate) error {
	bp, ap := aggregateProvenance(before), aggregateProvenance(after)
	checks := []func(Provenance, Provenance) error{
		refuseMetricsVersion,
		refuseModel,
		refuseRunner,
		refuseRuns,
		refuseRounds,
		refuseSessions,
		refuseFixLoop,
		refuseHeadlessLoop,
		refuseEnvironment,
		// refuseAgentConfig and refuseSkillVersion are deliberately skipped: the two arms have
		// different configurations by design, and the bare arm runs no skill at all.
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
