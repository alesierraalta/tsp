package bench

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alesierraalta/tsp/internal/buildinfo"
)

// Prompt is the whole instruction the agent receives: the skill must infer everything else.
const Prompt = "haz el testing"

// controlPrompt is appended to a clean control's instruction. Both readings are traps this removes:
// inventing a defect to look useful, and reporting nothing without ever writing the plan.
const controlPrompt = "This change may be correct: do not invent a defect to justify the work. Write the plan artifact anyway, at docs/testing/test-plan.md, plan every layer the change touches, and report how many findings you raised. Zero findings with a plan is the expected answer here; zero findings with no plan proves nothing."

// agentPrompt is what a run is actually told. A case with no request gets the bare prompt the bench has
// always sent, byte for byte; a case with one names it and nothing more. Choosing the mode stays the
// skill's decision, because that is the thing a reading measures. A step whose whole instruction is the
// bench's own — the fix between rounds — gets exactly that instruction and nothing else.
func agentPrompt(key Key, opts Options) string {
	if opts.Task != "" {
		return opts.Task
	}
	prompt := Prompt
	if opts.Prompt != "" {
		prompt = opts.Prompt
	}
	if key.Control == ControlClean {
		prompt += "\n\n" + controlPrompt
	}
	if request := key.RequestText(); request != "" {
		prompt += "\n\nTest request: " + request
	}
	if opts.Followup != "" {
		prompt += "\n\n" + opts.Followup
	}
	return prompt
}

// Runners the bench can spawn. An empty Runner is the default: claude, so a run recorded before
// the flag existed still names the runner it used.
const (
	RunnerClaude = "claude"
	RunnerPi     = "pi"
	RunnerCodex  = "codex"
	RunnerAgy    = "agy"
)

// KnownRunner reports whether name selects a runner the bench can spawn; empty means the default.
func KnownRunner(name string) bool {
	return name == "" || name == RunnerClaude || name == RunnerPi || name == RunnerCodex || name == RunnerAgy || name == RunnerGentleReview || name == RunnerReview
}

// DefaultModel is the model a runner uses when the operator does not name one: the free Pi model the
// readings run on, and the cheapest Claude model for the last-resort alternative.
func DefaultModel(runner string) string {
	switch runner {
	case RunnerClaude, RunnerGentleReview:
		return "haiku"
	case RunnerReview:
		return DefaultModel(RunnerPi)
	case RunnerAgy:
		return "gemini-3.8-flash-low"
	case RunnerCodex:
		return "gpt-6-luna"
	}
	return "opencode/muse-spark-1.3-contributor-free"
}

// runnerAgent is the constructor a runner name selects. A test that sets Options.Agent bypasses
// this entirely, so the bench suite never spawns either CLI.
func runnerAgent(runner string) Agent {
	switch runner {
	case RunnerPi:
		return piAgent
	case RunnerAgy:
		return agyAgent
	case RunnerCodex:
		return codexAgent
	case RunnerGentleReview:
		return gentleReviewAgent
	case RunnerReview:
		return reviewAgent
	}
	return claudeAgent
}

// Options configures a benchmark run.
type Options struct {
	CasesGlob string
	Model     string
	// EscalateModel, when set, reruns a case with this model in a fresh workspace whenever the first run left
	// no new test failing on the unmodified code (RedCheck found no witness). Empty never escalates.
	EscalateModel string
	// Families selects the cases whose key declares one of these failure kinds, so a reading can be aimed at the
	// families earlier readings missed instead of spending its budget on the whole corpus. Empty selects every
	// case; a name outside Families, or a selection no case declares, is refused rather than run over nothing.
	Families []string
	// Prior is what the target repository has already been bitten by, read by the caller. A reading names it beside
	// its own family split, so coverage and cost are read together. Empty holds nothing and changes no output.
	Prior []Prior
	// Rounds, above 1, runs the agent again in the same workspace until it has run this many times. Every later
	// round is told the tests earlier rounds left failing on the unmodified code, so it looks for other defects.
	// Below 2 is one pass.
	Rounds   int
	Sessions int
	Runner   string // which CLI spawns the agent: RunnerClaude (default), RunnerPi, RunnerCodex, or RunnerAgy
	// AsChange presents every case as a change: a base commit with the fixed code and a candidate commit with the
	// fixture, so an arm that reviews a diff and an arm that writes tests read the same repository.
	AsChange bool
	// RecordNudge, when set, asks a run once to record what it found when it changed a test and the plan holds no
	// finding: the plan is what every later reader sees, so a finding that lives only in the chat is lost (#398).
	RecordNudge bool
	// EmptyBase, with AsChange, commits a base with no files, so the whole fixture is the change and a defect has to be
	// found in the code rather than read off a diff of its own.
	EmptyBase bool
	Runs      int
	// Prompt replaces the bare instruction for every arm of a reading, so a bare agent can be asked to hunt
	// defects instead of rerunning the suite; empty keeps the bench prompt.
	Prompt string
	// Task, when set, replaces the whole prompt: the fix step between rounds tells the agent which witnesses to
	// fix and nothing about the case, so neither the bench prompt nor the case request reaches it. Empty keeps
	// every prompt byte for byte what it was.
	Task string
	// Followup is appended to the prompt of a later round: what earlier rounds pinned. Empty for a first pass.
	Followup     string
	MaxTurns     int
	Timeout      time.Duration
	SuiteTimeout time.Duration
	ConfigDir    string          // agent config directory (Claude config dir, or Pi agent dir); empty inherits the operator's
	Context      context.Context // optional parent context for cancellation (e.g., SIGINT/SIGTERM)
	ConfigMode   string          // agent config mode: ConfigBench, ConfigNone, ConfigInherited, or ConfigCustom
	BinDir       string          // put first on the agent's PATH, so `tpp plan init` is the build under test
	Workers      int             // cases run side by side; below 1 means one at a time
	MaxCostUSD   float64         // 0 means no ceiling
	Out          string
	BenchDir     string
	CaseCache    string // where cases shipped by reference are built; empty uses DefaultCaseCache
	SkillFile    string // for the history's skill_version
	DryRun       bool
	Keep         bool
	Retries      int           // agent retries on infrastructure failures (exit status, error result)
	RetryDelay   time.Duration // pause before a retry, so a rate limit has time to lift
	Agent        Agent         // nil means the selected runner's CLI
	Log          io.Writer
	// FixLoop measures the loop a user runs: round 1, then the agent fixes what round 1 pinned, then round 2 runs
	// twice from the same fixed workspace, once plain and once told what the findings registry reports. Refused
	// with the modes that already rerun the agent, whose costs the loop would mix with its own.
	FixLoop bool
	// TspPath is the tsp binary the loop runs `findings record` and `findings check` with. Empty uses the running
	// executable, which for a bench run is tsp itself; a test names one so the registry is exercised for real.
	TspPath string
	// PinFrom names another review's findings — the reviewers.jsonl a reviewer arm already wrote, unmodified — and
	// turns the run into the chain arm: the agent is handed that file and asked to pin each finding with a test,
	// instead of hunting for its own defects. It is scored in Result.PinChain, beside detection, never inside it
	// (S1, S2, S4). Empty leaves every prompt byte for byte what it was.
	PinFrom string
	// Resume names a reading directory to resume in its own: valid finished runs are kept, missing,
	// failed or half-written ones run again, and a changed provenance is refused before anything is
	// written and before any agent starts. Empty runs a fresh reading.
	Resume string
	// Durations names an earlier reading whose per-run totals (else seconds) order the units
	// longest-first when they start: the reading's result files or, when there are none, its
	// aggregate.json provide them, and a case rebuilt under a new cache digest still matches its
	// earlier duration by name. Cases with no known duration start first. Empty keeps the present
	// order. A resumed reading orders by its own kept runs instead.
	Durations string
}

// Agent runs the model once in a workspace; injected so tests never spawn claude. The case's key
// travels with the call by value, so one case's request can never reach another's run.
type Agent func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error)

// Aggregate is the whole run's outcome. Recall and RecallCaught use defect-runs as their unit:
// repeated runs contribute repeated denominator entries; the Unique* and RecallUnique fields are
// the distinct-defect view.
type Aggregate struct {
	TS       string   `json:"ts"`
	Out      string   `json:"out"`
	Model    string   `json:"model"`
	DryRun   bool     `json:"dry_run"`
	Families []string `json:"families,omitempty"` // the families a reading was aimed at; empty means every case
	// Prior is the target repository's own defect-class memory, passed in through Options and never serialized: it
	// says what the target has already paid for, not what this reading measured.
	Prior         []Prior  `json:"-"`
	Cases         []Result `json:"cases"`
	Defects       int      `json:"defects"`
	Found         int      `json:"found"`
	Recall        float64  `json:"recall"`
	ClaimedPinned int      `json:"claimed_pinned"` // defects whose finding names a pinning test
	Caught        int      `json:"caught"`         // defects distinguished by an agent test
	RecallCaught  float64  `json:"recall_caught"`  // caught over defects of valid runs
	// Pinned, Refuted and Blocked sum the chain arm's own reading over valid runs: defects it pinned with a test,
	// claims it refuted, and findings it could not attempt. A reading with no chain arm carries zeros.
	Pinned         int     `json:"pinned,omitempty"`
	Refuted        int     `json:"refuted,omitempty"`
	Blocked        int     `json:"blocked,omitempty"`
	FalsePositives int     `json:"false_positives"`
	CostUSD        float64 `json:"cost_usd"`
	// Tokens sums every run's tokens and CacheHitRate is the share of their prompt served from cache.
	// Both are absent when no run recorded usage; TokensRecorded says how many did, so a partial sum
	// is never read as a total, and a recorded zero rate is written, not omitted.
	Tokens         Tokens   `json:"tokens,omitzero"`
	TokensRecorded int      `json:"tokens_recorded"`
	CacheHitRate   *float64 `json:"cache_hit_rate,omitempty"`
	Invalid        int      `json:"invalid"`
	Failed         int      `json:"failed"`    // agent did not run to completion; excluded from recall
	Escalated      int      `json:"escalated"` // runs rerun with Options.EscalateModel because the first pinned nothing
	// CaughtByRound and BrokenByRound sum, over valid runs, the defects caught and the tests red on the fully
	// fixed code once round k ended; empty when the runs made one pass.
	TurnsBySession     []int     `json:"turns_by_session,omitempty"`
	CostBySession      []float64 `json:"cost_by_session,omitempty"`
	SecondsBySession   []float64 `json:"seconds_by_session,omitempty"`
	CaughtBySession    []int     `json:"caught_by_session,omitempty"`
	RemainingBySession []int     `json:"remaining_by_session,omitempty"`
	BrokenBySession    []int     `json:"broken_by_session,omitempty"`
	CompletedBySession []int     `json:"completed_by_session,omitempty"`
	CaughtByRound      []int     `json:"caught_by_round,omitempty"`
	BrokenByRound      []int     `json:"broken_by_round,omitempty"`
	NoPlan             int       `json:"no_plan"` // valid runs whose selected plan file is absent; scored zero
	// LightActivated counts the valid runs whose own plan declares a validated scoped run: the reading's
	// answer to "did the mode run?", next to what it cost and what it caught.
	LightActivated int `json:"light_activated"`
	// MicroActivated counts the valid runs whose own plan is an activated micro plan, apart from
	// LightActivated, so a reading can say how often the micro path ran and what it cost.
	MicroActivated int `json:"micro_activated"`
	// RouterNeeded, RouterSelected, RouterControls and RouterSkipped sum the technique-routing reading over the
	// runs whose case declares router expectations (#552). Both rates are arithmetic over these four numbers;
	// they stay zero for a reading whose corpus declares none, so every reading taken before it reads the same.
	RouterNeeded   int `json:"router_needed,omitempty"`
	RouterSelected int `json:"router_selected,omitempty"`
	RouterControls int `json:"router_controls,omitempty"`
	RouterSkipped  int `json:"router_skipped,omitempty"`
	// FixLoop is the --fix-loop measurement: per-arm totals over the runs whose loop completed. A reading that
	// did not run one carries none, so its summary and its comparisons stay what they were.
	FixLoop        *FixLoopTotals `json:"fix_loop,omitempty"`
	CostCeilingHit bool           `json:"cost_ceiling_hit"`
	RescoredFrom   string         `json:"rescored_from,omitempty"` // set when this aggregate re-reads another run with newer rules
	RunTS          string         `json:"run_ts,omitempty"`        // rescore: when the run it re-reads happened
	SkillVersion   string         `json:"skill_version,omitempty"` // rescore: the version that produced the run
	Corpus         string         `json:"corpus,omitempty"`        // digest of the measurement this run made: cases, requests, runs
	// Runs is how many times each case ran: three runs triple the defect denominator, so a reader can
	// reconcile the counts without re-deriving them. A zero means the aggregate never recorded a run
	// count — it was written before the field existed, or read from a file without one — so no reading can
	// be compared on it. Rescore copies this field through rather than guessing a count.
	Runs int `json:"runs"`
	// KeptRuns and NewRuns say how many case-runs a resumed reading reused from its earlier sessions
	// and how many it ran in this session; a fresh run kept none.
	KeptRuns int `json:"kept_runs"`
	NewRuns  int `json:"new_runs"`
	// SupersededCostUSD is the cost of a failed or invalid run that a resume ran again. That cost was
	// already paid in an earlier session and is recorded here, counted towards --max-cost-usd, but
	// never added to the per-run cost metrics.
	SupersededCostUSD float64 `json:"superseded_cost_usd,omitempty"`
	UniqueDefects     int     `json:"unique_defects"`
	UniqueFound       int     `json:"unique_found"`
	UniqueConfirmed   int     `json:"unique_confirmed"`
	UniqueCaught      int     `json:"unique_caught"`
	DefectRuns        int     `json:"defect_runs"`
	Controls          int     `json:"controls"`
	ControlInventions int     `json:"control_inventions,omitempty"`
	// False-alarm rates per run, each with its denominator. Both stay nil when the denominator is zero: a reading
	// with no clean control run that wrote a plan cannot rate inventions on controls, and a reading whose defect
	// runs wrote no plan measured no rows to rate. Planless runs measured nothing, so they stay out of both
	// denominators.
	ControlInventionRate *float64 `json:"control_invention_rate,omitempty"` // control finding rows per clean control run with a plan
	UnmatchedRowRate     *float64 `json:"unmatched_row_rate,omitempty"`     // unmatched finding rows per defect-case run with a plan
	ControlRunsWithPlan  int      `json:"control_runs_with_plan,omitempty"` // denominator of ControlInventionRate
	DefectRunsWithPlan   int      `json:"defect_runs_with_plan,omitempty"`  // denominator of UnmatchedRowRate
	UnmatchedFindings    int      `json:"unmatched_findings"`               // finding rows on valid defect-case runs that matched no keyed defect
	SettledRows          int      `json:"settled_rows"`                     // finding rows the scorer settled by evidence, out of the adjudication queue
	Inconclusive         int      `json:"inconclusive"`
	UnstableCases        []string `json:"unstable_cases,omitempty"`
	AdjudicatedTrue      int      `json:"adjudicated_true"`
	AdjudicatedFalse     int      `json:"adjudicated_false"`
	OutOfScope           int      `json:"out_of_scope"`
	PendingAdjudication  int      `json:"pending_adjudication"`
	Precision            *float64 `json:"precision"`
	// PrecisionLower and PrecisionUpper bound the aggregate precision while evidence-settled rows
	// and pending rows coexist; see Result. Both stay nil unless precision is unavailable because
	// of that coexistence.
	PrecisionLower       *float64   `json:"precision_lower,omitempty"`
	PrecisionUpper       *float64   `json:"precision_upper,omitempty"`
	AdjudicationComplete bool       `json:"adjudication_complete"`
	MetricsVersion       int        `json:"metrics_version"`
	RecallUnique         float64    `json:"recall_unique"`
	RecallUniqueCaught   float64    `json:"recall_unique_caught"`
	Provenance           Provenance `json:"provenance"`
	// Misses counts uncaught defect-runs by reason (Diagnose), so a reading says where defects were lost.
	Misses             map[string]int `json:"misses,omitempty"`
	SkillReadsRecorded int            `json:"skill_reads_recorded"`
	SkillReads         map[string]int `json:"skill_reads"`
	// Profile rolls up the per-run stream profiles: tool call totals by tool, median and maximum
	// peak context, and median time to first token, each with how many runs recorded it.
	Profile ProfileTotals `json:"profile,omitzero"`
	// Time rolls up the per-run phases: wall clock, effective parallelism, concurrency, the
	// median/p90/maximum of unit total and agent seconds, and seconds by phase summed.
	Time TimeTotals `json:"time,omitzero"`
	// Resources rolls up the per-run process-tree readings: median and maximum peak RSS, total and
	// median CPU seconds, each with how many runs recorded it.
	Resources ResourceTotals `json:"resources,omitzero"`
	// Machine is the machine the reading ran on, recorded once at its start.
	Machine *MachineInfo `json:"machine,omitempty"`
}

// CorpusCase is one case of a corpus: its name, the bounded request it is asked for, and the ids of
// the defects planted in it.
type CorpusCase struct {
	Name    string
	Request string
	Defects []string
}

// CorpusDigest identifies the measurement a run makes: the cases it covers, the request each one is
// asked for, and how many times each runs. It is stable under case and defect-id reordering, and moves
// when any of those changes, so two runs whose digests differ did not measure the same ground. The
// parts are length-prefixed: joined with a bare separator, a name or an id carrying that separator
// would impersonate two parts, and two different corpora would hash to one value.
func CorpusDigest(cases []CorpusCase, runs int) string {
	sum := sha256.Sum256([]byte(part(fmt.Sprint(runs)) + "\n" + strings.Join(caseLines(cases), "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])[:16]
}

// SelectionDigest is CorpusDigest without the run count: it identifies which cases a reading
// covers, so a resume may raise --runs without the case selection changing.
func SelectionDigest(cases []CorpusCase) string {
	sum := sha256.Sum256([]byte(strings.Join(caseLines(cases), "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])[:16]
}

// caseLines encodes the cases a digest covers, stable under case and defect-id reordering.
func caseLines(cases []CorpusCase) []string {
	lines := make([]string, 0, len(cases))
	for _, c := range cases {
		ids := append([]string(nil), c.Defects...)
		sort.Strings(ids)
		lines = append(lines, part(c.Name)+part(c.Request)+part(strings.Join(ids, ",")))
	}
	sort.Strings(lines)
	return lines
}

// part encodes one part of the digest so that no two different parts can produce the same text: the
// length comes first, so a value containing the separator cannot stand in for two values.
func part(s string) string {
	return fmt.Sprint(len(s)) + ":" + s
}

// defectIDs lists a key's defect ids in key order; the digest sorts them.
func defectIDs(k Key) []string {
	ids := make([]string, 0, len(k.Defects))
	for _, d := range k.Defects {
		ids = append(ids, d.ID)
	}
	return ids
}

// ExitCostCeiling is returned when the run stopped early because the cost ceiling was reached.
const ExitCostCeiling = 2

// ExitArtifact is returned when the run finished but its record could not be written: the numbers exist and
// nothing persisted them, which is a failure a reader has to see rather than a run that looks recorded.
const ExitArtifact = 4

// ExitPartial is returned when some case failed or was invalid: the numbers are incomplete
// evidence and must not be read as a measurement of the whole corpus.
const ExitPartial = 3

// unit is one case at one run: the smallest thing the pool schedules.
type unit struct {
	caseDir string
	key     Key
	run     int
	invalid bool
	reason  string
}

// Run scaffolds, runs, and scores every case; it returns the aggregate and a process exit code.
//
// Each case and each run of it is one unit. The pool runs them side by side and the tally stays in unit order, so
// the report does not depend on which unit happened to finish first.
func Run(opts Options) (Aggregate, int) {
	wallStarted := phaseNow()
	opts = normalizeOptions(opts)
	if opts.Resume != "" {
		// A resume runs in the reading's own directory: the runs it keeps and the ones it writes
		// live side by side, and the manifest beside them is what a later resume reads.
		opts.Out = opts.Resume
	}
	agg := Aggregate{TS: time.Now().UTC().Format(time.RFC3339), Out: opts.Out, Model: opts.Model, DryRun: opts.DryRun, Runs: opts.Runs, Prior: opts.Prior}
	agg.Machine = readMachineInfo()
	caseDirs, found := resolveCaseDirs(opts)
	if !found {
		return agg, 1
	}
	var err error
	if caseDirs, err = selectCases(caseDirs, opts.Families); err != nil {
		fmt.Fprintln(opts.Log, "families:", err)
		return agg, 1
	}
	agg.Families = opts.Families
	warnProvisionalScorer(opts)
	units := buildUnits(caseDirs, opts.Runs)
	selection := corpusOfUnits(units)
	var kept map[int]Result
	var supersededCost float64
	if opts.Resume != "" {
		// The refusal happens before anything is written and before any agent starts.
		if err := checkResume(opts, selection); err != nil {
			fmt.Fprintln(opts.Log, "resume refused:", err)
			return agg, 1
		}
		kept, supersededCost = scanKept(opts.Out, units, opts.Log)
		fmt.Fprintf(opts.Log, "resume: kept %d of %d case-runs from earlier sessions\n", len(kept), len(units))
	}
	agg.SupersededCostUSD = supersededCost
	if !prepareOutput(opts) {
		return agg, 1
	}
	if !opts.DryRun {
		// The manifest is what makes an interrupted reading resumable: an interrupted reading has
		// no aggregate, only its results and this file.
		if err := startManifest(opts, selection, opts.Resume != ""); err != nil {
			fmt.Fprintln(opts.Log, "manifest:", err)
		}
	}
	order := unitOrder(units, durationsFor(opts, kept, units))
	results, skipped := runUnits(units, opts, kept, order, supersededCost)
	wallClock := phaseNow().Sub(wallStarted).Seconds()
	if !opts.DryRun {
		if opts.Resume != "" {
			// A resumed reading's wall clock is the sum of its sessions, when every session was
			// recorded; otherwise it is not recorded at all.
			wallClock = recordSession(opts.Out, wallClock)
		} else {
			recordSession(opts.Out, wallClock)
		}
	}
	agg.KeptRuns, agg.NewRuns = keptRanCounts(units, kept, skipped)
	agg, corpus, code := tallyUnits(agg, units, results, skipped, opts)
	agg, code = finalizeRun(agg, corpus, code, opts)
	agg.Time = tallyTime(agg.Cases, wallClock, workersFor(opts.Workers))
	return writeArtifacts(agg, code, caseDirs, opts)
}

// normalizeOptions fills the defaults a run cannot start without: somewhere to log, at least one run of each case,
// and the agent its runner implies.
func normalizeOptions(opts Options) Options {
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	if opts.Runs <= 0 {
		opts.Runs = 1
	}
	if opts.Agent == nil {
		opts.Agent = runnerAgent(opts.Runner)
	}
	if opts.TspPath == "" {
		// The bench is tsp: a fix loop records and checks findings with the build under test, not with whatever
		// `tsp` happens to be on PATH.
		if exe, err := os.Executable(); err == nil {
			opts.TspPath = exe
		}
	}
	return opts
}

// resolveCaseDirs expands the glob and refuses a run that matches no case. The selection below only narrows what
// this found, so a reading always reports which cases it actually ran.
func resolveCaseDirs(opts Options) ([]string, bool) {
	var patterns []string
	for _, g := range strings.Split(opts.CasesGlob, ",") {
		patterns = append(patterns, resolveCasesGlob(opts.BenchDir, strings.TrimSpace(g)))
	}
	caseDirs, err := listCases(strings.Join(patterns, ","))
	if err != nil || len(caseDirs) == 0 {
		fmt.Fprintf(logOf(opts), "no cases match %q\n", opts.CasesGlob)
		return nil, false
	}
	cache := opts.CaseCache
	if cache == "" {
		cache = DefaultCaseCache()
	}
	// A case that cannot be built stops the run: a corpus that silently shrinks is a different measurement.
	for i, dir := range caseDirs {
		built, err := MaterializeCase(dir, cache)
		if err != nil {
			fmt.Fprintf(logOf(opts), "case %s cannot be built: %v\n", filepath.Base(dir), err)
			return nil, false
		}
		caseDirs[i] = built
	}
	return caseDirs, true
}

// warnProvisionalScorer says so when the scorer's numbers are not final: a reader comparing runs across versions
// needs to know which of them were scored by a provision.
func warnProvisionalScorer(opts Options) {
	if rev := buildinfo.Revision(); ScorerIsProvisional(rev) {
		fmt.Fprintln(opts.Log, ProvisionalScorerWarning(rev))
	}
}

// prepareOutput is where the run's numbers will be written. A directory it cannot create stops the run before any
// case is scaffolded, so nothing is spent on a run that could not be recorded.
func prepareOutput(opts Options) bool {
	if err := os.MkdirAll(opts.Out, 0o755); err != nil {
		fmt.Fprintln(opts.Log, "out:", err)
		return false
	}
	return true
}

// selectCases keeps the cases whose key declares one of the families a reading is aimed at, so a run spends its
// budget on the defect kinds earlier readings missed. It refuses a name outside Families and a selection no case
// declares: a misspelling would otherwise publish a green run that measured nothing. A case whose key will not load
// is kept, so the run still reports it as invalid instead of hiding a broken case.
func selectCases(caseDirs []string, families []string) ([]string, error) {
	if len(families) == 0 {
		return caseDirs, nil
	}
	want := make(map[string]bool, len(families))
	for _, name := range families {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !slices.Contains(Families, name) {
			return nil, fmt.Errorf("family %q is not one of %s", name, strings.Join(Families, ", "))
		}
		want[name] = true
	}
	if len(want) == 0 {
		return nil, fmt.Errorf("no family named; each case declares one of %s", strings.Join(Families, ", "))
	}
	kept := make([]string, 0, len(caseDirs))
	for _, dir := range caseDirs {
		key, err := LoadKey(dir)
		if err != nil {
			kept = append(kept, dir)
			continue
		}
		if want[key.Family] {
			kept = append(kept, dir)
		}
	}
	if len(kept) == 0 {
		return nil, fmt.Errorf("no case declares family %s", strings.Join(families, ", "))
	}
	return kept, nil
}

// buildUnits expands the cases into one unit per case and run. A case whose key will not load is one invalid unit
// carrying the reason, so the run reports it rather than dropping it silently.
func buildUnits(caseDirs []string, runs int) []unit {
	var units []unit
	for _, caseDir := range caseDirs {
		key, err := LoadKey(caseDir)
		if err != nil {
			units = append(units, unit{caseDir: caseDir, invalid: true, reason: err.Error()})
			continue
		}
		for run := 1; run <= runs; run++ {
			units = append(units, unit{caseDir: caseDir, key: key, run: run})
		}
	}
	return units
}

// unitHooks customizes how the shared scheduler names and options one unit. A plain run passes nil
// hooks; a staged comparison names each unit by arm and gives it its own options, because each arm
// writes to its own directory with its own agent configuration.
type unitHooks struct {
	// label names the unit in the log; nil uses the case name.
	label func(i int, u unit) string
	// opts gives the unit's own options; nil uses base.
	opts func(i int, u unit) Options
}

// runUnits schedules every unit and returns the results in unit order, plus which units the cost
// ceiling kept from starting.
func runUnits(units []unit, opts Options, kept map[int]Result, order []int, supersededCost float64) ([]Result, []bool) {
	results, skipped, _ := scheduleUnits(units, order, opts, kept, supersededCost, unitHooks{})
	return results, skipped
}

// scheduleUnits is the one scheduler Run and StagedRun both use: it schedules every unit through
// ONE worker pool in the given order and returns the results and skips in unit order, plus whether
// the shared cost ceiling kept a unit from starting.
//
// The ceiling is checked before a unit starts, so it stops launching work once it has been crossed while the units
// already in flight finish: a run can land just past it. A unit that never started leaves no hole, it is simply not
// part of the run. The kept runs' cost counts against the ceiling from the start. A cancelled context skips units
// without touching the ceiling flag: only the cost ceiling sets it.
//
// The units start in the order the schedule gives — longest first when a duration source exists — and their
// results land back at their own index, so the aggregate keeps the units' own order. The log is progress: a unit
// says what it found the moment it finishes, in completion order. The pass after this one is the opposite and stays
// in unit order, so the report cannot depend on who was first. The mutex keeps two workers from interleaving halves
// of a line.
func scheduleUnits(units []unit, order []int, base Options, kept map[int]Result, supersededCost float64, hooks unitHooks) (results []Result, skipped []bool, ceilingHit bool) {
	label := func(i int, u unit) string { return filepath.Base(u.caseDir) }
	if hooks.label != nil {
		label = hooks.label
	}
	optsOf := func(i int, u unit) Options { return base }
	if hooks.opts != nil {
		optsOf = hooks.opts
	}
	var spentMu sync.Mutex
	spent := supersededCost
	for _, res := range kept {
		spent += res.CostUSD
	}
	underCeiling := func() bool {
		if base.MaxCostUSD <= 0 {
			return true
		}
		spentMu.Lock()
		defer spentMu.Unlock()
		return spent < base.MaxCostUSD
	}
	skipped = make([]bool, len(units))
	var ceiling atomic.Bool
	var logMu sync.Mutex
	logf := func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(base.Log, format, args...)
	}
	scheduled := make([]unit, len(order))
	for k, i := range order {
		scheduled[k] = units[i]
	}
	scheduledResults := schedule(scheduled, base.Workers, func(k int, u unit, queueWait float64) Result {
		i := order[k]
		name := label(i, u)
		uOpts := optsOf(i, u)
		if res, ok := kept[i]; ok {
			logf("[%s #%d] kept from an earlier session\n", name, u.run)
			return res
		}
		caseName := filepath.Base(u.caseDir)
		if u.invalid {
			logf("[%s] skipped: %v\n", name, u.reason)
			return Result{Case: caseName, Invalid: true, InvalidReason: u.reason}
		}
		if !underCeiling() {
			ceiling.Store(true)
			skipped[i] = true
			return Result{}
		}
		if base.Context != nil && base.Context.Err() != nil {
			// A cancelled context is not a cost ceiling: the unit is skipped but the ceiling flag stays false.
			skipped[i] = true
			return Result{}
		}
		// A unit about to run again may have a leftover workspace from an earlier attempt.
		// Clean it so the scaffold starts fresh; a .git file is left for the scaffold's guard.
		ws := filepath.Join(uOpts.Out, caseName, fmt.Sprint(u.run), "ws")
		if err := cleanWorkspaceForRerun(ws); err != nil {
			return Result{Case: caseName, Run: u.run, Failed: true, FailReason: "workspace cleanup: " + err.Error()}
		}
		res := runOnce(u.caseDir, u.key, u.run, uOpts, queueWait)
		if base.Runner == RunnerReview {
			logf("[%s #%d] reviewer detected %d/%d unmatched %d cost $%.3f turns %d%s\n",
				name, u.run, res.Detected, res.Total, res.UnmatchedFindings, res.CostUSD, res.Turns, invalidTag(res))
		} else if base.Runner == RunnerGentleReview {
			logf("[%s #%d] review detected %d/%d unmatched %d cost $%.3f reviewers %d%s\n",
				name, u.run, res.Detected, res.Total, res.UnmatchedFindings, res.CostUSD, res.Turns, invalidTag(res))
		} else {
			logf("[%s #%d] reported %d/%d detected %d pinned %d caught %d/%d fp %d cost $%.3f turns %d%s%s\n",
				name, u.run, res.Found, res.Total, res.Detected, res.ClaimedPinned, res.Caught, res.Total, res.FalsePositives, res.CostUSD, res.Turns, invalidTag(res), noPlanTag(res))
		}
		spentMu.Lock()
		spent += res.CostUSD
		spentMu.Unlock()
		return res
	})
	results = make([]Result, len(units))
	for k, i := range order {
		results[i] = scheduledResults[k]
	}
	return results, skipped, ceiling.Load()
}

// finalizeRun closes the numbers: the ceiling it hit, the recall it earned, the exit code a partial run deserves,
// and the digest of the corpus those numbers cover.
func finalizeRun(agg Aggregate, corpus []CorpusCase, code int, opts Options) (Aggregate, int) {
	if agg.CostCeilingHit {
		fmt.Fprintf(opts.Log, "cost ceiling $%.2f reached; stopping\n", opts.MaxCostUSD)
	}
	finalizeAggregate(&agg)
	if code == 0 && (agg.Failed > 0 || agg.Invalid > 0) {
		code = ExitPartial
		fmt.Fprintf(opts.Log, "partial: %d failed, %d invalid; recall covers valid cases only\n", agg.Failed, agg.Invalid)
	}
	agg.Corpus = CorpusDigest(corpus, agg.Runs)
	provOpts := opts
	provOpts.Runs = agg.Runs
	agg.Provenance = provenanceForRun(provOpts, agg.Corpus, len(corpus))
	return agg, code
}

// writeArtifacts writes the three records a run leaves — the aggregate, its summary and the history row — and
// returns the aggregate plus the resulting exit code. A record that could not be written is ExitArtifact with the
// numbers still returned: the run happened, and nothing persisted it. A successful write preserves runCode, which
// may already describe a partial run or a cost ceiling.
func writeArtifacts(agg Aggregate, runCode int, caseDirs []string, opts Options) (Aggregate, int) {
	if err := writeJSON(filepath.Join(opts.Out, "aggregate.json"), agg); err != nil {
		return unwritten(agg, opts, "aggregate.json", err)
	}
	if err := os.WriteFile(filepath.Join(opts.Out, "summary.md"), []byte(Summary(agg)), 0o644); err != nil {
		return unwritten(agg, opts, "summary.md", err)
	}
	if !opts.DryRun && opts.BenchDir != "" {
		if err := AppendHistory(opts.BenchDir, historyEntry(agg, caseDirs, opts)); err != nil {
			return unwritten(agg, opts, "the history row", err)
		}
	}
	return agg, runCode
}

// historyEntry is the row a run appends to the history: what it measured, on which corpus, by which skill version,
// so a later run can be read against it.
func historyEntry(agg Aggregate, caseDirs []string, opts Options) HistoryEntry {
	return HistoryEntry{
		TS: agg.TS, Out: opts.Out, Model: opts.Model, Cases: len(caseDirs), Defects: agg.Defects,
		Found: agg.Found, Recall: agg.Recall, Caught: agg.Caught, RecallCaught: agg.RecallCaught,
		FalsePositives: agg.FalsePositives, CostUSD: agg.CostUSD,
		Failed: agg.Failed, Invalid: agg.Invalid, NoPlan: agg.NoPlan, Kind: KindRun,
		SkillVersion: SkillVersion(opts.SkillFile), Corpus: agg.Corpus, Families: agg.Families,
		LightActivated: agg.LightActivated, MicroActivated: agg.MicroActivated, Runs: agg.Runs,
		MetricsVersion: agg.MetricsVersion, UsageMetricsVersion: agg.Provenance.UsageMetricsVersion, UniqueDefects: agg.UniqueDefects, UniqueFound: agg.UniqueFound,
		UniqueConfirmed: agg.UniqueConfirmed, UniqueCaught: agg.UniqueCaught, DefectRuns: agg.DefectRuns,
		Controls: agg.Controls, Precision: agg.Precision, PendingAdjudication: agg.PendingAdjudication,
		OutOfScope: agg.OutOfScope, Inconclusive: agg.Inconclusive, UnstableCases: agg.UnstableCases,
		AgentConfig: agg.Provenance.AgentConfig, Environment: agg.Provenance.Environment,
		Rounds: passes(opts.Rounds), Sessions: passes(opts.Sessions), FixLoop: opts.FixLoop,
		Index: HistoryIndex(agg),
	}
}

// unwritten reports a record the run could not persist: the numbers are returned so a caller can still read
// them, and the code says the run did not finish as a recorded one.
func unwritten(agg Aggregate, opts Options, artifact string, err error) (Aggregate, int) {
	// The partial state belongs to the numbers that were not recorded, so it travels in the same line: an
	// artifact failure is not a reason to lose the fact that some cases failed on their own.
	partial := ""
	if agg.Failed > 0 || agg.Invalid > 0 {
		partial = fmt.Sprintf(" (the run had %d failed and %d invalid cases)", agg.Failed, agg.Invalid)
	}
	fmt.Fprintf(opts.Log, "%s could not be written: %v; the run's numbers are not recorded%s\n", artifact, err, partial)
	return agg, ExitArtifact
}

// runAgent runs the agent in ws, retrying infrastructure failures up to opts.Retries, adds every attempt's cost
// and turns to res, and marks res failed when the last attempt has no verdict. Attempts are numbered from first,
// so an escalated run's logs and transcripts follow the first run's instead of overwriting them.
func runAgent(ws string, key Key, runOpts, opts Options, res *Result, first int) (AgentResult, int) {
	return runAgentIn(filepath.Dir(ws), ws, key, runOpts, opts, res, first)
}

// runAgentIn is runAgent with the directory its log and transcript go to named explicitly: the fix loop runs more
// than one agent in the same run, and each one's raw stream belongs beside the run, not on top of round 1's.
func runAgentIn(logDir, ws string, key Key, runOpts, opts Options, res *Result, first int) (AgentResult, int) {
	var ar AgentResult
	var err error
	attempt := first
	ran := false
	for ; ; attempt++ {
		if opts.Context != nil && opts.Context.Err() != nil {
			break
		}
		ran = true
		baseCtx := opts.Context
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		ctx, cancel := context.WithTimeout(baseCtx, opts.Timeout)
		agentStarted := phaseNow()
		ar, err = opts.Agent(ctx, ws, key, runOpts)
		cancel()
		res.Phases.addAgent(phaseNow().Sub(agentStarted).Seconds())
		res.CostUSD += ar.CostUSD
		res.Turns += ar.Turns
		if len(ar.OutsideWorkspacePaths) > 0 {
			for _, p := range ar.OutsideWorkspacePaths {
				if !slices.Contains(res.OutsideWorkspacePaths, p) {
					res.OutsideWorkspacePaths = append(res.OutsideWorkspacePaths, p)
				}
			}
			res.OutsideWorkspace = true
		}
		res.Tokens.Add(ar.Tokens)
		res.Profile.Merge(ar.Profile)
		res.Resources.Merge(ar.Resources)
		res.SkillReads = mergeSkillReads(res.SkillReads, ar.SkillReads)
		writeAgentLog(logDir, attempt, ar, err)
		if (opts.Runner == "" || opts.Runner == RunnerClaude) && len(ar.Transcript) > 0 {
			if skill := unexpectedClaudeSkill(ar.Transcript, opts.ConfigMode); skill != "" {
				res.Invalid = true
				res.InvalidReason = fmt.Sprintf("loaded skill not given to this arm: %s", skill)
				res.Notes = append(res.Notes, res.InvalidReason)
				break
			}
		}
		// A timeout is an infrastructure failure like any other: the agent hung or the provider stalled,
		// so the run has no verdict for the case at all. Retrying it is bounded by --retries, and losing
		// a case to a stall costs more than the second attempt.
		infra := err != nil || ar.IsError || ar.TimedOut
		if !infra || attempt-first >= opts.Retries || (opts.Context != nil && opts.Context.Err() != nil) {
			break
		}
		res.Retries.record(classifyRetryCause(ar, err))
		res.Notes = append(res.Notes, fmt.Sprintf("attempt %d failed, retrying after %s", attempt+1, opts.RetryDelay))
		waitStarted := phaseNow()
		if opts.Context != nil {
			select {
			case <-time.After(opts.RetryDelay):
			case <-opts.Context.Done():
			}
			if opts.Context.Err() != nil {
				res.Phases.addRetryWait(phaseNow().Sub(waitStarted).Seconds())
				break
			}
		} else {
			time.Sleep(opts.RetryDelay)
		}
		res.Phases.addRetryWait(phaseNow().Sub(waitStarted).Seconds())
	}
	if !res.Invalid {
		switch {
		case ar.TimedOut:
			res.Failed, res.FailReason = true, "agent timed out"
		case err != nil:
			res.Failed, res.FailReason = true, "agent error: "+err.Error()
		case ar.IsError:
			res.Failed, res.FailReason = true, "agent result is an error: "+tail(ar.ErrorText, 200)
		case opts.Context != nil && opts.Context.Err() != nil:
			res.Failed, res.FailReason = true, "run canceled: "+opts.Context.Err().Error()
		}
	}
	if !ran {
		return ar, first
	}
	return ar, attempt + 1
}

// pinsADefect reports whether the agent left at least one new test that fails on the code the workspace's HEAD
// holds. A check that cannot judge the workspace counts as no witness: escalating costs a run, missing costs a
// defect.
func pinsADefect(ws string, timeout time.Duration) bool {
	rep, err := RedCheck(ws, "", timeout)
	return err == nil && len(rep.Red) > 0
}

// rescaffold puts the workspace and the run's config copy back to their state before the first attempt.
func rescaffold(caseDir, ws string, key Key, configClone string, opts Options) error {
	if err := removeTree(ws); err != nil {
		return err
	}
	suite, err := Scaffold(caseDir, ws, key, opts.SuiteTimeout)
	if err != nil {
		return err
	}
	if !suite.Green {
		return fmt.Errorf("fixture suite not green (exit %d)", suite.ExitCode)
	}
	if opts.ConfigDir == "" {
		return nil
	}
	if err := removeTree(configClone); err != nil {
		return err
	}
	return cloneAgentConfig(opts.ConfigDir, configClone, opts.ConfigMode)
}

// cloneAgentConfig copies a bench config into the run's own directory and, for the product arm, switches the opt-in
// headless loop on in the copy's state root — the `<agent dir>/home/.config/tsp` piProductEnv pins as TSP_HOME.
// Every clone goes through it (the first attempt and an escalation's rescaffold), so a re-clone can never drop the
// toggle while the reading still claims headless_loop.
func cloneAgentConfig(from, to, mode string) error {
	if err := copyTree(from, to); err != nil {
		return err
	}
	// The copy carries the login. copyTree follows the source's permissions, and a fixture's directories can be
	// 0755, so the tree holding the credential is made owner-only again before the agent is pointed at it.
	if err := filepath.WalkDir(to, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, 0o700)
		}
		return nil
	}); err != nil {
		return err
	}
	if mode == ConfigProduct {
		if err := EnableProductLoop(to); err != nil {
			return fmt.Errorf("enable the headless loop for the product arm: %w", err)
		}
	}
	return nil
}

// writeAgentLog keeps the tail of each attempt's raw stream beside result.json.
func writeAgentLog(dir string, attempt int, ar AgentResult, err error) {
	var b strings.Builder
	fmt.Fprintf(&b, "attempt %d exit_code=%d is_error=%v timed_out=%v err=%v\n", attempt+1, ar.ExitCode, ar.IsError, ar.TimedOut, err)
	b.WriteString(ar.Raw)
	b.WriteString("\n")
	// A diagnostic log is not a record: a case whose log cannot be written is not a case that failed.
	f, e := os.OpenFile(filepath.Join(dir, "agent.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if e == nil {
		_, _ = f.WriteString(b.String())
		_ = f.Close()
	}
	writeTranscript(filepath.Join(dir, fmt.Sprintf("transcript-%d.jsonl.gz", attempt+1)), ar.Transcript)
}

// writeTranscript keeps one attempt's whole stream, gzip-compressed. Like the log it is diagnosis, not a
// record: a transcript that cannot be written costs the trace, never the case.
func writeTranscript(path string, stream []byte) {
	if len(stream) == 0 {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		return
	}
	zw := gzip.NewWriter(f)
	_, _ = zw.Write(stream)
	_ = zw.Close()
	_ = f.Close()
}

// merge keeps the run's bookkeeping fields and takes the scorer's fields.
func merge(res, scored Result) Result {
	scored.Case, scored.Run, scored.Workspace = res.Case, res.Run, res.Workspace
	scored.CostUSD, scored.Turns, scored.Seconds, scored.Escalated = res.CostUSD, res.Turns, res.Seconds, res.Escalated
	scored.OutsideWorkspace, scored.OutsideWorkspacePaths = res.OutsideWorkspace, res.OutsideWorkspacePaths
	scored.SkillReads = res.SkillReads
	scored.Tokens = res.Tokens
	scored.Profile = res.Profile
	scored.Resources = res.Resources
	scored.Phases = res.Phases
	scored.Retries = res.Retries
	scored.Rounds = res.Rounds
	scored.Sessions = res.Sessions
	// The loop is the run's own account of work the scorer never sees: a rescore re-reads the plan and the tests,
	// and must not drop what the fix step and the two arms measured.
	scored.FixLoop = res.FixLoop
	// The chain's pins are read from the Pinning section when the run ends: a rescore re-reads findings, not pins,
	// so the arm's own reading travels with the case instead of disappearing from it.
	scored.PinChain = res.PinChain
	scored.Suite, scored.Invalid, scored.InvalidReason = res.Suite, res.Invalid, res.InvalidReason
	scored.Failed, scored.FailReason = res.Failed, res.FailReason
	scored.FinalMessage = res.FinalMessage
	scored.RecordNudgeAsked, scored.RecordedAfterNudge = res.RecordNudgeAsked, res.RecordedAfterNudge
	// A rescore re-reads the plan and the tests, so the notes it produces are the ones the run already
	// holds. Keeping a note once makes the reading independent of how often it was re-scored.
	notes := append([]string(nil), res.Notes...)
	for _, note := range scored.Notes {
		if !slices.Contains(notes, note) {
			notes = append(notes, note)
		}
	}
	scored.Notes = notes
	return scored
}

func finish(res Result, opts Options, keepWS bool) Result {
	dir := filepath.Dir(res.Workspace)
	// The per-run config copy carries the operator's copied login: it exists for the run and goes away
	// with it, whatever happens to the workspace. A Go run leaves a read-only module cache in it, so a
	// plain RemoveAll would fail and leave the whole cache on disk.
	if err := removeTree(filepath.Join(dir, agentConfigDir)); err != nil {
		res.Notes = append(res.Notes, "the per-run agent config could not be removed: "+err.Error())
	}
	// The run's own temporary tree goes with it for the same reason: whatever the agent left there is not a
	// record, and nothing else removes it.
	if err := removeTree(filepath.Join(dir, tmpDirName)); err != nil {
		res.Notes = append(res.Notes, "the run's temporary tree could not be removed: "+err.Error())
	}
	// The plan is the run's deliverable: keep it beside result.json so a later scorer can re-read it. A copy
	// that fails is a note on the case, not a failure — the case was scored, what is lost is rescoring it
	// later — and the note is computed here, before the result is persisted, because one added afterwards is
	// a note nobody reads.
	// The copy keeps its name (test-plan.md) whatever the workspace declared, so rescore reads it
	// unchanged. The refusal note, if any, was already added by ScoreWorkspace before this, and a refused
	// path is not read at all: copying it would put the file the guard refused beside the result.
	path, resolution := resolvePlanPath(res.Workspace)
	if !resolution.refused {
		if data, err := os.ReadFile(filepath.Join(res.Workspace, path)); err == nil {
			if err := os.WriteFile(filepath.Join(dir, "test-plan.md"), data, 0o644); err != nil {
				res.Notes = append(res.Notes, "the plan could not be kept beside the result: "+err.Error())
			}
		}
	}
	// The unit's total is closed here, before result.json is written, so the persisted result
	// carries the same phases as the aggregate's case. The work finish does after the write
	// (keeping or removing the workspace) stays outside the total.
	if !res.Phases.start.IsZero() {
		res.Phases.setTotal(phaseNow().Sub(res.Phases.start).Seconds())
		res.Phases.start = time.Time{}
	}
	if err := writeJSON(filepath.Join(dir, "result.json"), res); err != nil {
		// The case ran, and its record is its evidence: a case whose result cannot be written is reported as
		// failed rather than counted from a file that is not there. Marking it failed also keeps the
		// workspace, which is the only copy of what the case produced.
		res.Failed, res.FailReason = true, fmt.Sprintf("result.json could not be written: %v", err)
	}
	if !opts.Keep && !keepWS && !res.Invalid && !res.Failed {
		_ = os.RemoveAll(res.Workspace)
		res.Workspace = ""
	}
	return res
}

// A pattern without a path separator names cases under <benchDir>/cases, so `n0*` works from
// anywhere; a pattern with a separator is used as given.
func resolveCasesGlob(benchDir, glob string) string {
	if !strings.ContainsAny(glob, `/\`) {
		return filepath.Join(benchDir, "cases", glob)
	}
	return glob
}

func listCases(glob string) ([]string, error) {
	var matches []string
	for _, g := range strings.Split(glob, ",") {
		m, err := filepath.Glob(strings.TrimSpace(g))
		if err != nil {
			return nil, err
		}
		matches = append(matches, m...)
	}
	var dirs []string
	for _, m := range matches {
		if st, err := os.Stat(m); err == nil && st.IsDir() {
			if _, err := os.Stat(filepath.Join(m, KeyFile)); err == nil {
				dirs = append(dirs, m)
			}
		}
	}
	sort.Strings(dirs)
	return dirs, nil
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// claudeAgent spawns the real CLI with the run's prompt and reads its stream-json.
// claudeArgs is the claude command line for one run. A run with a config of its own reads settings and memory from
// that config alone (--setting-sources user): Claude Code also loads every ancestor's CLAUDE.md, so a workspace
// under the operator's home would otherwise receive the operator's ~/.claude/CLAUDE.md whatever HOME says (#392).
func claudeArgs(prompt string, opts Options) []string {
	args := []string{"-p", prompt, "--output-format", "stream-json", "--verbose",
		"--max-turns", fmt.Sprint(opts.MaxTurns), "--permission-mode", "bypassPermissions"}
	if opts.ConfigDir != "" {
		args = append(args, "--setting-sources", "user")
	}
	if opts.ConfigMode == ConfigNone {
		args = append(args, "--disable-slash-commands")
	}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	return args
}

func claudeAgent(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
	cmd := exec.CommandContext(ctx, "claude", claudeArgs(agentPrompt(key, opts), opts)...)
	cmd.Dir = ws
	cmd.Env = agentEnv(benchProcessEnv(ws, os.Environ()), opts.ConfigDir, opts.BinDir)
	boundProcessTree(cmd)
	cmd.Stdin = strings.NewReader("")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	resources, err := runBoundedMeasured(cmd)
	ar := parseStream(bytes.NewReader(out.Bytes()), runnerSkillScope(RunnerClaude, ws, opts.ConfigDir))
	ar.Resources = resources
	ar.Raw = tail(out.String(), 64*1024) + "\n--- stderr ---\n" + tail(errb.String(), 4*1024)
	ar.Transcript = out.Bytes()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		ar.TimedOut = true
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			ar.ExitCode = ee.ExitCode()
		}
		if !ar.TimedOut {
			return ar, fmt.Errorf("claude: %v: %s", err, tail(errb.String(), 500))
		}
	}
	return ar, nil
}
