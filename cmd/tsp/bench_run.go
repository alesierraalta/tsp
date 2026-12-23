package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/findings"
)

type benchRunOptions struct {
	cases         string
	runner        string
	model         string
	escalateModel string
	runs          int
	families      string
	emptyBase     bool
	recordNudge   bool
	asChange      bool
	rounds        int
	sessions      int
	fixLoop       bool
	pinFrom       string
	prompt        string
	maxTurns      int
	timeout       time.Duration
	suiteTimeout  time.Duration
	maxCost       float64
	out           string
	benchDir      string
	dryRun        bool
	keep          bool
	retries       int
	retryDelay    time.Duration
	workers       int
	agentConfig   string
	resume        string
	durations     string
}

type benchConfigResult struct {
	cfgDir      string
	skillFile   string
	ownedCfgDir string
}

func newBenchRunFlagSet() (*flag.FlagSet, *benchRunOptions) {
	fs := flag.NewFlagSet("bench run", flag.ContinueOnError)
	opts := &benchRunOptions{}
	fs.StringVar(&opts.cases, "cases", "bench/cases/*", "glob of case directories (each with fixture/ and KEY.json)")
	fs.StringVar(&opts.runner, "runner", bench.RunnerPi, "agent runner: pi (default), codex (bare baseline only), agy, claude (last resort), or gentle-review (Gentle AI native review of the change; needs --as-change)")
	fs.StringVar(&opts.model, "model", "", "model for the agent runs; empty uses the runner's default ("+
		bench.DefaultModel(bench.RunnerPi)+" for pi, "+bench.DefaultModel(bench.RunnerAgy)+" for agy, "+bench.DefaultModel(bench.RunnerClaude)+" for claude)")
	fs.StringVar(&opts.escalateModel, "escalate-model", "", "rerun a case with this model, from a fresh workspace, when the first run left no new test failing on the unmodified code (tsp redcheck found no witness); cost and turns count both attempts; recorded in the provenance")
	fs.IntVar(&opts.runs, "runs", 1, "runs per case")
	fs.StringVar(&opts.families, "families", "", "comma-separated failure families to run, aiming the budget at the kinds earlier readings missed (boundary, concurrency, contract, input-domain, numeric, performance, resilience-io, security, state-logic, time, ui); empty runs every case")
	fs.BoolVar(&opts.emptyBase, "empty-base", false, "with --as-change, commit an empty base so the whole fixture is the change and a defect is found in the code rather than read off its own diff; a clean control always gets an empty base")
	fs.BoolVar(&opts.recordNudge, "record-nudge", false, "ask a run once to record what it found when it changed a test and the plan holds no finding: the plan is what every later reader sees (#398)")
	fs.BoolVar(&opts.asChange, "as-change", false, "present every case as a change: a base commit with the fixed code (fixture plus fix/all) and a candidate commit with the fixture, so a review arm and a test arm read the same repository; required by --runner gentle-review")
	fs.IntVar(&opts.rounds, "rounds", 1, "rounds per run: the agent runs again in the same workspace up to N times, every later round told the tests earlier rounds left failing on the unmodified code and asked for defects they do not cover; each round is recorded, and the provenance records the rounds")
	fs.IntVar(&opts.sessions, "sessions", 1, "independent review sessions per run; apply reference fixes for caught defects between sessions, retaining tests")
	fs.BoolVar(&opts.fixLoop, "fix-loop", false, "measure the loop a user runs: round 1, then the agent fixes what round 1's tests pinned (test files it touches restored, source committed), then round 2 runs twice from the same fixed workspace, once plain and once told what `tsp findings check` reports")
	fs.StringVar(&opts.pinFrom, "pin-from", "", "chain arm: hand the agent another review's findings file (a reviewer arm's reviewers.jsonl, or a Findings table) and ask it to pin every finding with a test instead of hunting for its own; recorded in the case's pin_chain, beside detection, never inside it")
	fs.StringVar(&opts.prompt, "prompt", "", "instruction every arm receives instead of the bench prompt (\""+bench.Prompt+"\"); recorded in the provenance")
	fs.IntVar(&opts.maxTurns, "max-turns", 70, "agent turn cap per run")
	fs.DurationVar(&opts.timeout, "timeout", 30*time.Minute, "agent wall-clock cap per run")
	fs.DurationVar(&opts.suiteTimeout, "suite-timeout", 10*time.Minute, "fixture suite cap")
	fs.Float64Var(&opts.maxCost, "max-cost-usd", 0, "stop when the cumulative cost reaches this (0 = no ceiling)")
	fs.StringVar(&opts.out, "out", "", "results directory (default: unique directory under <bench-dir>/results/<timestamp>; must be empty or non-existent if given)")
	fs.StringVar(&opts.benchDir, "bench-dir", "bench", "benchmark directory holding history.jsonl and history.md")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "scaffold and check fixtures, spawn no agent, write no history")
	fs.BoolVar(&opts.keep, "keep", false, "keep workspaces after scoring")
	fs.IntVar(&opts.retries, "retries", 1, "retries per case on infrastructure failures (exit status, error result)")
	fs.DurationVar(&opts.retryDelay, "retry-delay", 60*time.Second, "pause before a retry")
	fs.IntVar(&opts.workers, "concurrency", 1, "cases to run side by side; the wall clock shortens, the cost does not")
	fs.StringVar(&opts.agentConfig, "agent-config", "", "agent config directory; \"bench\" builds a throwaway one holding only the skill under test (test-strategy) (the default for --runner pi or agy); \"bench-all\" builds the same with every embedded skill, so the skill under test can load the siblings it routes to (pi only); \"product\" builds the bench config plus the tsp Pi extension installed as tsp sync --hosts pi installs it, so the arm runs the product a user runs (pi only); \"none\" builds one with no skill at all, the bare-agent baseline (pi, agy, claude and codex; the only mode for codex)")
	fs.StringVar(&opts.resume, "resume", "", "resume the reading stored in this directory: valid finished runs are kept, missing, failed or half-written ones run again, and the aggregate covers every run; a changed model, runner, corpus, skill, agent configuration, rounds, sessions, fix loop, prompt or case selection is refused before anything is written and before any agent starts (raising --runs is allowed, lowering is refused)")
	fs.StringVar(&opts.durations, "durations", "", "start the longest cases first, using the per-run totals (else seconds) recorded in this earlier reading's result files or, when there are none, its aggregate.json; a case rebuilt under a new cache digest still matches its earlier duration; cases with no known duration start first")
	return fs, opts
}

func validateBenchRunnerConfig(opts *benchRunOptions) int {
	if !bench.KnownRunner(opts.runner) {
		fmt.Fprintf(os.Stderr, "bench run: unknown runner %q: use %s, %s, %s or %s\n", opts.runner, bench.RunnerPi, bench.RunnerCodex, bench.RunnerAgy, bench.RunnerClaude)
		return 2
	}
	if opts.runner == bench.RunnerCodex && opts.agentConfig != "" && opts.agentConfig != "none" {
		fmt.Fprintf(os.Stderr, "bench run: --runner codex runs only bare; use --agent-config none or omit it\n")
		return 2
	}
	if opts.agentConfig == bench.ConfigBenchAll && opts.runner != bench.RunnerPi {
		fmt.Fprintf(os.Stderr, "bench run: --agent-config bench-all needs --runner pi\n")
		return 2
	}
	if opts.agentConfig == bench.ConfigProduct && opts.runner != bench.RunnerPi {
		fmt.Fprintf(os.Stderr, "bench run: --agent-config product needs --runner pi: the tsp extension is the Pi host adapter\n")
		return 2
	}
	if opts.runner == bench.RunnerAgy && opts.agentConfig != "" && opts.agentConfig != "bench" && opts.agentConfig != "none" {
		fmt.Fprintln(os.Stderr, "bench run: --runner agy takes --agent-config bench or none")
		return 2
	}
	return 0
}

func validateBenchFixLoopFlags(opts *benchRunOptions) int {
	// The fix loop already runs round 2 and already fixes with the agent: the modes that do either would mix their
	// costs and their rounds with the loop's, and the pair would no longer say what the loop measured.
	if opts.fixLoop && opts.rounds > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --rounds above 1: the loop already runs a second round, twice")
		return 2
	}
	if opts.fixLoop && opts.sessions > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --sessions above 1: the loop fixes with the agent, not with a reference fix")
		return 2
	}
	if opts.fixLoop && opts.escalateModel != "" {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --escalate-model: both rerun the agent and their costs would mix")
		return 2
	}
	// The chain answers one review's findings in the plan its run writes. Independent sessions run one workspace
	// several times over, and the pin step is scored once, after them: the pair would measure neither.
	if opts.pinFrom != "" && opts.sessions > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --pin-from cannot be combined with --sessions above 1: the chain answers one review's findings in the plan of one run")
		return 2
	}
	return 0
}

func validateBenchModeFlags(fs *flag.FlagSet, opts *benchRunOptions) int {
	if opts.sessions < 1 {
		fmt.Fprintf(os.Stderr, "bench run: --sessions must be at least 1, got %d\n", opts.sessions)
		return 2
	}
	roundsSet := flagSet(fs, "rounds")
	if opts.sessions > 1 && (roundsSet || opts.escalateModel != "") {
		fmt.Fprintln(os.Stderr, "bench run: --sessions above 1 cannot be combined with --rounds or --escalate-model")
		return 2
	}
	if opts.rounds < 1 {
		fmt.Fprintf(os.Stderr, "bench run: --rounds must be at least 1, got %d\n", opts.rounds)
		return 2
	}
	if opts.rounds > 1 && opts.escalateModel != "" {
		fmt.Fprintln(os.Stderr, "bench run: --rounds above 1 cannot be combined with --escalate-model: both rerun the agent and their costs would mix")
		return 2
	}
	if opts.escalateModel != "" && opts.escalateModel == opts.model {
		fmt.Fprintf(os.Stderr, "bench run: --escalate-model must differ from --model (%s): the rerun would pay twice for one model\n", opts.model)
		return 2
	}
	return validateBenchFixLoopFlags(opts)
}

func validateBenchRunFlags(fs *flag.FlagSet, opts *benchRunOptions) int {
	if code := validateBenchRunnerConfig(opts); code != 0 {
		return code
	}
	if opts.model == "" {
		opts.model = bench.DefaultModel(opts.runner)
	}
	return validateBenchModeFlags(fs, opts)
}

func prepareBenchOutDir(opts *benchRunOptions) int {
	if opts.resume != "" {
		// A resume runs in the reading's own directory, which already holds its results: the
		// emptiness check that protects a fresh --out does not apply, and nothing legacy is
		// cleared inside a reading.
		if st, err := os.Stat(opts.out); err != nil || !st.IsDir() {
			fmt.Fprintf(os.Stderr, "bench run: --resume: no reading directory at %q\n", opts.out)
			return 2
		}
		return 0
	}
	// A config directory an earlier agy run built under a fixed name holds a copy of the login and nothing removed
	// it. Clearing it before the emptiness check is what lets a rerun into that directory proceed.
	if err := removeLegacyBenchConfig(opts.out); err != nil {
		fmt.Fprintln(os.Stderr, "bench config:", err)
		return 1
	}
	resolvedOut, err := resolveBenchOutDir(opts.benchDir, opts.out, time.Now())
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench run: %v\n", err)
		return 2
	}
	opts.out = resolvedOut
	return 0
}

func noneConfigSource(runner string) string {
	switch runner {
	case bench.RunnerCodex:
		return bench.DefaultCodexConfigDir()
	case bench.RunnerAgy:
		return bench.DefaultAgyConfigDir()
	case bench.RunnerClaude:
		return defaultConfigDir()
	default:
		return bench.DefaultPiConfigDir()
	}
}

func allocBenchOwnedDir(opts *benchRunOptions, res benchConfigResult, name string) (benchConfigResult, int) {
	cfgDir, err := allocOwnedBenchConfig(opts.out, name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench config:", err)
		return res, 1
	}
	res.cfgDir = cfgDir
	res.ownedCfgDir = cfgDir
	return res, 0
}

func setupNoneBenchConfig(opts *benchRunOptions, res benchConfigResult) (benchConfigResult, int) {
	// The bare baseline: the operator's login, an empty home, and no skill, AGENTS.md or user config.
	from := noneConfigSource(opts.runner)
	if opts.runner == bench.RunnerPi || opts.runner == bench.RunnerCodex || opts.runner == bench.RunnerClaude || opts.runner == bench.RunnerAgy {
		var code int
		res, code = allocBenchOwnedDir(opts, res, "."+opts.runner+"-none-config")
		if code != 0 {
			return res, code
		}
	} else {
		res.cfgDir = filepath.Join(opts.out, "."+opts.runner+"-none-config")
		if abs, err := filepath.Abs(res.cfgDir); err == nil {
			res.cfgDir = abs
		}
	}
	if err := bench.WriteNoneConfig(res.cfgDir, opts.runner, from); err != nil {
		fmt.Fprintln(os.Stderr, "bench config:", err)
		return res, 1
	}
	res.skillFile = ""
	return res, 0
}

func setupAgyBenchConfig(opts *benchRunOptions, res benchConfigResult) (benchConfigResult, int) {
	from := bench.DefaultAgyConfigDir()
	var code int
	res, code = allocBenchOwnedDir(opts, res, ".agy-agent-config")
	if code != 0 {
		return res, code
	}
	if err := bench.WriteBenchAgyConfig(res.cfgDir, from); err != nil {
		fmt.Fprintln(os.Stderr, "bench config:", err)
		return res, 1
	}
	if _, err := os.Stat(filepath.Join(from, bench.AgyAuthFile)); err != nil {
		fmt.Fprintf(os.Stderr, "bench config: no %s in %s; the run will report the authentication error itself\n", bench.AgyAuthFile, from)
	}
	if abs, err := filepath.Abs(res.cfgDir); err == nil {
		res.cfgDir = abs
	}
	res.skillFile = bench.AgySkillFile(res.cfgDir)
	return res, 0
}

func setupPiBenchConfig(opts *benchRunOptions, res benchConfigResult) (benchConfigResult, int) {
	// A Pi run always gets a throwaway config: the runner exists so a reading is not shaped by
	// the operator's packages, extensions, memory protocol, or MCP servers, and so no credential
	// is shared by link. It is built under the results directory, which the run owns and git
	// ignores, rather than beside the Claude one in bench/.
	from := bench.DefaultPiConfigDir()
	write := bench.WriteBenchPiConfig
	switch res.cfgDir {
	case bench.ConfigBenchAll:
		// Every embedded skill, so the skill under test can load the siblings it routes a surface to.
		write = bench.WriteBenchAllPiConfig
	case bench.ConfigProduct:
		// The same config plus the tsp extension, installed as `tsp sync --hosts pi` installs it: the arm
		// measures the product a user runs, not the skill alone.
		write = bench.WriteBenchProductPiConfig
	}
	var code int
	res, code = allocBenchOwnedDir(opts, res, ".pi-agent-config")
	if code != 0 {
		return res, code
	}
	if err := write(res.cfgDir, from); err != nil {
		fmt.Fprintln(os.Stderr, "bench config:", err)
		return res, 1
	}
	if _, err := os.Stat(filepath.Join(from, bench.PiAuthFile)); err != nil {
		// Nothing to copy and nothing to link: the run stays alive and reports the authentication
		// failure itself, with the CLI's own message, instead of failing here for a wrong reason.
		fmt.Fprintf(os.Stderr, "bench config: no %s in %s; the run will report the authentication error itself\n", bench.PiAuthFile, from)
	}
	return res, 0
}

func isPiBenchConfig(cfgDir string) bool {
	return cfgDir == "" || cfgDir == "bench" || cfgDir == bench.ConfigBenchAll || cfgDir == bench.ConfigProduct
}

func setupLocalBenchConfig(opts *benchRunOptions, res benchConfigResult) (benchConfigResult, int) {
	// A throwaway configuration holding only the skill under test, so the run measures it
	// and not the operator's global instructions, memory protocol, or MCP servers.
	res.cfgDir = filepath.Join(opts.benchDir, ".agent-config")
	if err := bench.WriteBenchConfig(res.cfgDir, defaultConfigDir()); err != nil {
		fmt.Fprintln(os.Stderr, "bench config:", err)
		return res, 1
	}
	if abs, err := filepath.Abs(res.cfgDir); err == nil {
		res.cfgDir = abs
	}
	return res, 0
}

func setupBenchConfig(opts *benchRunOptions) (benchConfigResult, int) {
	res := benchConfigResult{
		cfgDir:    opts.agentConfig,
		skillFile: filepath.Join(defaultConfigDir(), "skills", "test-strategy", "SKILL.md"),
	}
	var code int
	switch {
	case configModeFor(opts.runner, opts.agentConfig) == bench.ConfigNone:
		res, code = setupNoneBenchConfig(opts, res)
	case opts.runner == bench.RunnerAgy:
		res, code = setupAgyBenchConfig(opts, res)
	case opts.runner == bench.RunnerPi && isPiBenchConfig(res.cfgDir):
		res, code = setupPiBenchConfig(opts, res)
	case res.cfgDir == "bench":
		res, code = setupLocalBenchConfig(opts, res)
	}
	if code != 0 {
		return res, code
	}
	if res.cfgDir != "" && res.skillFile != "" && opts.runner != bench.RunnerAgy {
		res.skillFile = filepath.Join(res.cfgDir, "skills", "test-strategy", "SKILL.md")
	}
	return res, 0
}

func finishBenchRun(ctx context.Context, opts *benchRunOptions, ownedCfgDir string, explicitOut bool, agg bench.Aggregate, code int) int {
	if len(agg.Cases) == 0 && !explicitOut {
		if ownedCfgDir != "" {
			_ = os.RemoveAll(ownedCfgDir)
		}
		_ = os.RemoveAll(opts.out)
	}
	// The results line is a promise about a file: a run that matched no case, or one whose record could not be
	// written, has no summary to point at, and the operator is sent to a path that does not exist.
	summaryPath := filepath.Join(opts.out, "summary.md")
	if _, err := os.Stat(summaryPath); err == nil {
		fmt.Printf("results: %s\n", summaryPath)
	}
	if ctx.Err() != nil && code == 0 {
		return 1
	}
	return code
}

func loadBenchPrior() []bench.Prior {
	// What this repository has already been bitten by travels with the reading: the corpus says what the bench covers,
	// the memory says what the target pays for. A memory that cannot be read never stops a reading.
	var prior []bench.Prior
	if classes, err := findings.ClassMemory(""); err == nil {
		for _, c := range classes {
			prior = append(prior, bench.Prior{Name: c.Name, Count: c.Count})
		}
	}
	return prior
}

func validateBenchAsChangeFlags(opts *benchRunOptions) int {
	if opts.emptyBase && !opts.asChange {
		fmt.Fprintln(os.Stderr, "bench run: --empty-base shapes the change --as-change presents, so it needs --as-change")
		return 2
	}
	if opts.runner == bench.RunnerGentleReview && !opts.asChange {
		fmt.Fprintln(os.Stderr, "bench run: --runner gentle-review reviews a change, so it needs --as-change")
		return 2
	}
	return 0
}

func buildBenchOptions(ctx context.Context, opts *benchRunOptions, cfg benchConfigResult, binDir string, prior []bench.Prior) bench.Options {
	return bench.Options{
		Context:       ctx,
		CasesGlob:     opts.cases,
		Model:         opts.model,
		EscalateModel: opts.escalateModel,
		Rounds:        opts.rounds,
		Sessions:      opts.sessions,
		FixLoop:       opts.fixLoop,
		AsChange:      opts.asChange,
		EmptyBase:     opts.emptyBase,
		RecordNudge:   opts.recordNudge,
		PinFrom:       opts.pinFrom,
		Runner:        opts.runner,
		Runs:          opts.runs,
		Prompt:        opts.prompt,
		MaxTurns:      opts.maxTurns,
		Families:      commaList(opts.families),
		Prior:         prior,
		Timeout:       opts.timeout,
		SuiteTimeout:  opts.suiteTimeout,
		MaxCostUSD:    opts.maxCost,
		Out:           opts.out,
		BenchDir:      opts.benchDir,
		SkillFile:     cfg.skillFile,
		ConfigDir:     cfg.cfgDir,
		BinDir:        binDir,
		Workers:       opts.workers,
		ConfigMode:    configModeFor(opts.runner, opts.agentConfig),
		DryRun:        opts.dryRun,
		Keep:          opts.keep,
		Retries:       opts.retries,
		RetryDelay:    opts.retryDelay,
		Resume:        opts.resume,
		Durations:     opts.durations,
		Log:           os.Stdout,
	}
}
