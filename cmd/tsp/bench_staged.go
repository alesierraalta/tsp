package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alesierraalta/tsp/internal/bench"
)

// benchStagedOptions holds the flags for `bench staged`.
type benchStagedOptions struct {
	// Shared run flags (those that apply to both arms).
	cases        string
	runner       string
	model        string
	runs         int
	families     string
	prompt       string
	maxTurns     int
	timeout      time.Duration
	suiteTimeout time.Duration
	maxCost      float64
	benchDir     string
	dryRun       bool
	keep         bool
	retries      int
	retryDelay   time.Duration
	workers      int
	durations    string
	resume       string
	// Staged-specific flags.
	beforeConfig string
	afterConfig  string
	out          string
	replay       bool
}

func newBenchStagedFlagSet() (*flag.FlagSet, *benchStagedOptions) {
	fs := flag.NewFlagSet("bench staged", flag.ContinueOnError)
	opts := &benchStagedOptions{}
	fs.StringVar(&opts.cases, "cases", "bench/cases/*", "glob of case directories (each with fixture/ and KEY.json)")
	fs.StringVar(&opts.runner, "runner", bench.RunnerPi, "agent runner: pi (default), codex, agy, claude")
	fs.StringVar(&opts.model, "model", "", "model for the agent runs; empty uses the runner's default")
	fs.IntVar(&opts.runs, "runs", 3, "total runs per case in both arms when the first look does not decide")
	fs.StringVar(&opts.families, "families", "", "comma-separated failure families to run; empty runs every case")
	fs.StringVar(&opts.prompt, "prompt", "", "instruction every arm receives instead of the bench prompt")
	fs.IntVar(&opts.maxTurns, "max-turns", 70, "agent turn cap per run")
	fs.DurationVar(&opts.timeout, "timeout", 30*time.Minute, "agent wall-clock cap per run")
	fs.DurationVar(&opts.suiteTimeout, "suite-timeout", 10*time.Minute, "fixture suite cap")
	fs.Float64Var(&opts.maxCost, "max-cost-usd", 0, "ceiling for both arms together (0 = no ceiling)")
	fs.StringVar(&opts.benchDir, "bench-dir", "bench", "benchmark directory holding history.jsonl and history.md")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "scaffold and check fixtures, spawn no agent, write no artifacts")
	fs.BoolVar(&opts.keep, "keep", false, "keep workspaces after scoring")
	fs.IntVar(&opts.retries, "retries", 1, "retries per case on infrastructure failures")
	fs.DurationVar(&opts.retryDelay, "retry-delay", 60*time.Second, "pause before a retry")
	fs.IntVar(&opts.workers, "concurrency", 1, "units to run side by side across both arms")
	fs.StringVar(&opts.durations, "durations", "", "start the longest cases first, using an earlier reading's result files or aggregate; a case rebuilt under a new cache digest still matches its earlier duration")
	fs.StringVar(&opts.resume, "resume", "", "resume a staged comparison stored in this directory")
	fs.StringVar(&opts.beforeConfig, "before-config", "bench", "agent config for the before arm: bench, none, product or a directory")
	fs.StringVar(&opts.afterConfig, "after-config", "none", "agent config for the after arm: bench, none, product or a directory")
	fs.StringVar(&opts.out, "out", "", "results directory for the staged comparison (default: unique under <bench-dir>/results/<timestamp>)")
	fs.BoolVar(&opts.replay, "replay", false, "apply the stopping rule to two finished readings without running agents; takes two directory arguments")
	return fs, opts
}

// validateBenchStagedRunner refuses a runner or an arm configuration the runner cannot run,
// before anything is written and before any agent starts: the same restrictions bench run applies
// to --agent-config.
func validateBenchStagedRunner(runner, beforeConfig, afterConfig string) int {
	if !bench.KnownRunner(runner) {
		fmt.Fprintf(os.Stderr, "bench staged: unknown runner %q: use %s, %s, %s or %s\n", runner, bench.RunnerPi, bench.RunnerCodex, bench.RunnerAgy, bench.RunnerClaude)
		return 2
	}
	for _, arm := range []struct{ flag, value string }{{"--before-config", beforeConfig}, {"--after-config", afterConfig}} {
		switch {
		case arm.value == bench.ConfigProduct && runner != bench.RunnerPi:
			fmt.Fprintf(os.Stderr, "bench staged: %s product needs --runner pi: the tsp extension is the Pi host adapter\n", arm.flag)
			return 2
		case runner == bench.RunnerCodex && arm.value != "" && arm.value != "none":
			fmt.Fprintf(os.Stderr, "bench staged: --runner codex runs only bare; use %s none or omit it\n", arm.flag)
			return 2
		case runner == bench.RunnerAgy && arm.value != "" && arm.value != "bench" && arm.value != "none":
			fmt.Fprintf(os.Stderr, "bench staged: --runner agy takes %s bench or none\n", arm.flag)
			return 2
		}
	}
	return 0
}

func runBenchStaged(args []string) (exitCode int) {
	fs, opts := newBenchStagedFlagSet()
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	// Replay mode: two directory arguments, no agent.
	if opts.replay {
		if fs.NArg() != 2 {
			fmt.Fprintln(os.Stderr, "bench staged --replay needs two reading directories: <before> <after>")
			return 2
		}
		_, err := bench.Replay(fs.Arg(0), fs.Arg(1), os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, "replay:", err)
			return 1
		}
		return 0
	}

	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "bench staged: unexpected arguments")
		return 2
	}

	if code := validateBenchStagedRunner(opts.runner, opts.beforeConfig, opts.afterConfig); code != 0 {
		return code
	}

	if opts.resume != "" {
		if opts.out != "" && opts.out != opts.resume {
			fmt.Fprintln(os.Stderr, "bench staged: --resume names the comparison directory; --out must be empty or the same directory")
			return 2
		}
		opts.out = opts.resume
	}

	if opts.model == "" {
		opts.model = bench.DefaultModel(opts.runner)
	}

	explicitOut := opts.out != ""
	if !explicitOut {
		resolvedOut, err := resolveBenchOutDir(opts.benchDir, "", time.Now())
		if err != nil {
			fmt.Fprintf(os.Stderr, "bench staged: %v\n", err)
			return 2
		}
		opts.out = resolvedOut
	} else {
		// A fresh --out must be empty or non-existent; a resume runs in its own directory.
		if opts.resume == "" {
			entries, err := os.ReadDir(opts.out)
			if err != nil && !os.IsNotExist(err) {
				fmt.Fprintf(os.Stderr, "bench staged: read results directory %q: %v\n", opts.out, err)
				return 2
			}
			if err == nil && len(entries) > 0 {
				fmt.Fprintf(os.Stderr, "bench staged: results directory %q is not empty; refusing to overwrite or share an existing comparison\n", opts.out)
				return 2
			}
		}
	}

	// Each arm runs with its own configuration, built the way bench run builds it: a throwaway
	// config the run owns under the results directory, or the directory the operator named. Without
	// them both arms would inherit the operator's configuration while the manifest records the two
	// modes the flags named.
	beforeCfg, code := setupBenchConfig(&benchRunOptions{runner: opts.runner, agentConfig: opts.beforeConfig, out: opts.out, benchDir: opts.benchDir})
	if code != 0 {
		return code
	}
	afterCfg, code := setupBenchConfig(&benchRunOptions{runner: opts.runner, agentConfig: opts.afterConfig, out: opts.out, benchDir: opts.benchDir})
	if code != 0 {
		_ = cleanupOwnedBenchConfig(beforeCfg.ownedCfgDir, os.Stderr)
		return code
	}
	var ownedCfgDirs []string
	for _, dir := range []string{beforeCfg.ownedCfgDir, afterCfg.ownedCfgDir} {
		if dir != "" {
			ownedCfgDirs = append(ownedCfgDirs, dir)
		}
	}
	defer func() {
		for _, dir := range ownedCfgDirs {
			if err := cleanupOwnedBenchConfig(dir, os.Stderr); err != nil && exitCode == 0 {
				exitCode = 1
			}
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	binDir, unstage := selfDir()
	defer unstage()

	// Build the shared options.
	shared := bench.Options{
		Context:      ctx,
		CasesGlob:    opts.cases,
		Model:        opts.model,
		Runner:       opts.runner,
		Runs:         opts.runs,
		Families:     commaList(opts.families),
		Prompt:       opts.prompt,
		MaxTurns:     opts.maxTurns,
		Timeout:      opts.timeout,
		SuiteTimeout: opts.suiteTimeout,
		MaxCostUSD:   opts.maxCost,
		Out:          opts.out,
		BenchDir:     opts.benchDir,
		Workers:      opts.workers,
		DryRun:       opts.dryRun,
		Keep:         opts.keep,
		Retries:      opts.retries,
		RetryDelay:   opts.retryDelay,
		Resume:       opts.resume,
		Durations:    opts.durations,
		BinDir:       binDir,
		Prior:        loadBenchPrior(),
		Log:          os.Stdout,
	}

	stagedOpts := bench.StagedOptions{
		Options:         shared,
		BeforeConfig:    configModeFor(opts.runner, opts.beforeConfig),
		AfterConfig:     configModeFor(opts.runner, opts.afterConfig),
		TotalRuns:       opts.runs,
		BeforeConfigDir: beforeCfg.cfgDir,
		AfterConfigDir:  afterCfg.cfgDir,
		BeforeSkillFile: beforeCfg.skillFile,
		AfterSkillFile:  afterCfg.skillFile,
	}

	_, exitCode = bench.StagedRun(stagedOpts)
	return exitCode
}
