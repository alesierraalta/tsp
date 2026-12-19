// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os/signal"
	"syscall"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/findings"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

func runBench(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "run":
		return runBenchRun(args[1:])
	case "score":
		return runBenchScore(args[1:])
	case "history":
		return runBenchHistory(args[1:])
	case "compare":
		return runBenchCompare(args[1:])
	case "verify-oracle":
		return runBenchVerifyOracle(args[1:])
	case "rescore":
		return runBenchRescore(args[1:])
	case "adjudicate":
		return runBenchAdjudicate(args[1:])
	case "gate":
		return runBenchGate(args[1:])
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
}

// configModeFor names the agent configuration a run measured with: a throwaway directory holding only
// the embedded skills, the operator's own configuration, or a directory the operator chose. The
// provenance records it because the three are not the same instrument.
func configModeFor(runner, agentConfig string) string {
	switch {
	case agentConfig == "bench":
		return bench.ConfigBench
	case agentConfig == bench.ConfigBenchAll:
		return bench.ConfigBenchAll
	case agentConfig == bench.ConfigProduct:
		// The bench config plus the tsp Pi extension installed as a user installs it: the product arm.
		return bench.ConfigProduct
	case agentConfig == "none", runner == bench.RunnerCodex:
		// Codex runs only bare: the embedded skills target the hosts tsp installs into, not codex.
		return bench.ConfigNone
	case runner == bench.RunnerReview:
		// A reviewer must read the change with no skill and no operator configuration: the arm exists to compare a
		// reviewer against a test-writing run, not against this machine's instructions (#410).
		return bench.ConfigNone
	case agentConfig != "":
		return bench.ConfigCustom
	case runner == bench.RunnerPi || runner == bench.RunnerAgy:
		// A Pi run always gets a throwaway config; the runner exists so a reading is not shaped by
		// the operator's packages, extensions, memory protocol, or MCP servers.
		return bench.ConfigBench
	default:
		return bench.ConfigInherited
	}
}

func runBenchRun(args []string) (exitCode int) {
	fs := flag.NewFlagSet("bench run", flag.ContinueOnError)
	cases := fs.String("cases", "bench/cases/*", "glob of case directories (each with fixture/ and KEY.json)")
	runner := fs.String("runner", bench.RunnerPi, "agent runner: pi (default), codex (bare baseline only), agy, claude (last resort), or gentle-review (Gentle AI native review of the change; needs --as-change)")
	model := fs.String("model", "", "model for the agent runs; empty uses the runner's default ("+
		bench.DefaultModel(bench.RunnerPi)+" for pi, "+bench.DefaultModel(bench.RunnerAgy)+" for agy, "+bench.DefaultModel(bench.RunnerClaude)+" for claude)")
	escalateModel := fs.String("escalate-model", "", "rerun a case with this model, from a fresh workspace, when the first run left no new test failing on the unmodified code (tsp redcheck found no witness); cost and turns count both attempts; recorded in the provenance")
	runs := fs.Int("runs", 1, "runs per case")
	families := fs.String("families", "", "comma-separated failure families to run, aiming the budget at the kinds earlier readings missed (boundary, concurrency, contract, input-domain, numeric, performance, resilience-io, security, state-logic, time, ui); empty runs every case")
	emptyBase := fs.Bool("empty-base", false, "with --as-change, commit an empty base so the whole fixture is the change and a defect is found in the code rather than read off its own diff; a clean control always gets an empty base")
	recordNudge := fs.Bool("record-nudge", false, "ask a run once to record what it found when it changed a test and the plan holds no finding: the plan is what every later reader sees (#398)")
	asChange := fs.Bool("as-change", false, "present every case as a change: a base commit with the fixed code (fixture plus fix/all) and a candidate commit with the fixture, so a review arm and a test arm read the same repository; required by --runner gentle-review")
	rounds := fs.Int("rounds", 1, "rounds per run: the agent runs again in the same workspace up to N times, every later round told the tests earlier rounds left failing on the unmodified code and asked for defects they do not cover; each round is recorded, and the provenance records the rounds")
	sessions := fs.Int("sessions", 1, "independent review sessions per run; apply reference fixes for caught defects between sessions, retaining tests")
	fixLoop := fs.Bool("fix-loop", false, "measure the loop a user runs: round 1, then the agent fixes what round 1's tests pinned (test files it touches restored, source committed), then round 2 runs twice from the same fixed workspace, once plain and once told what `tsp findings check` reports")
	pinFrom := fs.String("pin-from", "", "chain arm: hand the agent another review's findings file (a reviewer arm's reviewers.jsonl, or a Findings table) and ask it to pin every finding with a test instead of hunting for its own; recorded in the case's pin_chain, beside detection, never inside it")
	prompt := fs.String("prompt", "", "instruction every arm receives instead of the bench prompt (\""+bench.Prompt+"\"); recorded in the provenance")
	maxTurns := fs.Int("max-turns", 70, "agent turn cap per run")
	timeout := fs.Duration("timeout", 30*time.Minute, "agent wall-clock cap per run")
	suiteTimeout := fs.Duration("suite-timeout", 10*time.Minute, "fixture suite cap")
	maxCost := fs.Float64("max-cost-usd", 0, "stop when the cumulative cost reaches this (0 = no ceiling)")
	out := fs.String("out", "", "results directory (default: unique directory under <bench-dir>/results/<timestamp>; must be empty or non-existent if given)")
	benchDir := fs.String("bench-dir", "bench", "benchmark directory holding history.jsonl and history.md")
	dryRun := fs.Bool("dry-run", false, "scaffold and check fixtures, spawn no agent, write no history")
	keep := fs.Bool("keep", false, "keep workspaces after scoring")
	retries := fs.Int("retries", 1, "retries per case on infrastructure failures (exit status, error result)")
	retryDelay := fs.Duration("retry-delay", 60*time.Second, "pause before a retry")
	workers := fs.Int("concurrency", 1, "cases to run side by side; the wall clock shortens, the cost does not")
	agentConfig := fs.String("agent-config", "", "agent config directory; \"bench\" builds a throwaway one holding only the skill under test (test-strategy) (the default for --runner pi or agy); \"bench-all\" builds the same with every embedded skill, so the skill under test can load the siblings it routes to (pi only); \"product\" builds the bench config plus the tsp Pi extension installed as tsp sync --hosts pi installs it, so the arm runs the product a user runs (pi only); \"none\" builds one with no skill at all, the bare-agent baseline (pi, agy, claude and codex; the only mode for codex)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if !bench.KnownRunner(*runner) {
		fmt.Fprintf(os.Stderr, "bench run: unknown runner %q: use %s, %s, %s or %s\n", *runner, bench.RunnerPi, bench.RunnerCodex, bench.RunnerAgy, bench.RunnerClaude)
		return 2
	}
	if *runner == bench.RunnerCodex && *agentConfig != "" && *agentConfig != "none" {
		fmt.Fprintf(os.Stderr, "bench run: --runner codex runs only bare; use --agent-config none or omit it\n")
		return 2
	}
	if *agentConfig == bench.ConfigBenchAll && *runner != bench.RunnerPi {
		fmt.Fprintf(os.Stderr, "bench run: --agent-config bench-all needs --runner pi\n")
		return 2
	}
	if *agentConfig == bench.ConfigProduct && *runner != bench.RunnerPi {
		fmt.Fprintf(os.Stderr, "bench run: --agent-config product needs --runner pi: the tsp extension is the Pi host adapter\n")
		return 2
	}
	if *runner == bench.RunnerAgy && *agentConfig != "" && *agentConfig != "bench" && *agentConfig != "none" {
		fmt.Fprintln(os.Stderr, "bench run: --runner agy takes --agent-config bench or none")
		return 2
	}
	if *model == "" {
		*model = bench.DefaultModel(*runner)
	}
	if *sessions < 1 {
		fmt.Fprintf(os.Stderr, "bench run: --sessions must be at least 1, got %d\n", *sessions)
		return 2
	}
	roundsSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "rounds" {
			roundsSet = true
		}
	})
	if *sessions > 1 && (roundsSet || *escalateModel != "") {
		fmt.Fprintln(os.Stderr, "bench run: --sessions above 1 cannot be combined with --rounds or --escalate-model")
		return 2
	}
	if *rounds < 1 {
		fmt.Fprintf(os.Stderr, "bench run: --rounds must be at least 1, got %d\n", *rounds)
		return 2
	}
	if *rounds > 1 && *escalateModel != "" {
		fmt.Fprintln(os.Stderr, "bench run: --rounds above 1 cannot be combined with --escalate-model: both rerun the agent and their costs would mix")
		return 2
	}
	if *escalateModel != "" && *escalateModel == *model {
		fmt.Fprintf(os.Stderr, "bench run: --escalate-model must differ from --model (%s): the rerun would pay twice for one model\n", *model)
		return 2
	}
	// The fix loop already runs round 2 and already fixes with the agent: the modes that do either would mix their
	// costs and their rounds with the loop's, and the pair would no longer say what the loop measured.
	if *fixLoop && *rounds > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --rounds above 1: the loop already runs a second round, twice")
		return 2
	}
	if *fixLoop && *sessions > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --sessions above 1: the loop fixes with the agent, not with a reference fix")
		return 2
	}
	if *fixLoop && *escalateModel != "" {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --escalate-model: both rerun the agent and their costs would mix")
		return 2
	}
	// The chain answers one review's findings in the plan its run writes. Independent sessions run one workspace
	// several times over, and the pin step is scored once, after them: the pair would measure neither.
	if *pinFrom != "" && *sessions > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --pin-from cannot be combined with --sessions above 1: the chain answers one review's findings in the plan of one run")
		return 2
	}
	explicitOut := *out != ""
	// A config directory an earlier agy run built under a fixed name holds a copy of the login and nothing removed
	// it. Clearing it before the emptiness check is what lets a rerun into that directory proceed.
	if err := removeLegacyBenchConfig(*out); err != nil {
		fmt.Fprintln(os.Stderr, "bench config:", err)
		return 1
	}
	resolvedOut, err := resolveBenchOutDir(*benchDir, *out, time.Now())
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench run: %v\n", err)
		return 2
	}
	*out = resolvedOut
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfgDir, skillFile := *agentConfig, filepath.Join(defaultConfigDir(), "skills", "test-strategy", "SKILL.md")
	var ownedCfgDir string
	defer func() {
		if err := cleanupOwnedBenchConfig(ownedCfgDir, os.Stderr); err != nil && exitCode == 0 {
			exitCode = 1
		}
	}()
	switch {
	case configModeFor(*runner, *agentConfig) == bench.ConfigNone:
		// The bare baseline: the operator's login, an empty home, and no skill, AGENTS.md or user config.
		from := bench.DefaultPiConfigDir()
		if *runner == bench.RunnerCodex {
			from = bench.DefaultCodexConfigDir()
		} else if *runner == bench.RunnerAgy {
			from = bench.DefaultAgyConfigDir()
		} else if *runner == bench.RunnerClaude {
			from = defaultConfigDir()
		}
		if *runner == bench.RunnerPi || *runner == bench.RunnerCodex || *runner == bench.RunnerClaude || *runner == bench.RunnerAgy {
			var err error
			cfgDir, err = allocOwnedBenchConfig(*out, "."+*runner+"-none-config")
			if err != nil {
				fmt.Fprintln(os.Stderr, "bench config:", err)
				return 1
			}
			ownedCfgDir = cfgDir
		} else {
			cfgDir = filepath.Join(*out, "."+*runner+"-none-config")
			if abs, err := filepath.Abs(cfgDir); err == nil {
				cfgDir = abs
			}
		}
		if err := bench.WriteNoneConfig(cfgDir, *runner, from); err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		skillFile = ""
	case *runner == bench.RunnerAgy:
		from := bench.DefaultAgyConfigDir()
		var err error
		cfgDir, err = allocOwnedBenchConfig(*out, ".agy-agent-config")
		if err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		ownedCfgDir = cfgDir
		if err := bench.WriteBenchAgyConfig(cfgDir, from); err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		if _, err := os.Stat(filepath.Join(from, bench.AgyAuthFile)); err != nil {
			fmt.Fprintf(os.Stderr, "bench config: no %s in %s; the run will report the authentication error itself\n", bench.AgyAuthFile, from)
		}
		if abs, err := filepath.Abs(cfgDir); err == nil {
			cfgDir = abs
		}
		skillFile = bench.AgySkillFile(cfgDir)
	case *runner == bench.RunnerPi && (cfgDir == "" || cfgDir == "bench" || cfgDir == bench.ConfigBenchAll || cfgDir == bench.ConfigProduct):
		// A Pi run always gets a throwaway config: the runner exists so a reading is not shaped by
		// the operator's packages, extensions, memory protocol, or MCP servers, and so no credential
		// is shared by link. It is built under the results directory, which the run owns and git
		// ignores, rather than beside the Claude one in bench/.
		from := bench.DefaultPiConfigDir()
		write := bench.WriteBenchPiConfig
		switch cfgDir {
		case bench.ConfigBenchAll:
			// Every embedded skill, so the skill under test can load the siblings it routes a surface to.
			write = bench.WriteBenchAllPiConfig
		case bench.ConfigProduct:
			// The same config plus the tsp extension, installed as `tsp sync --hosts pi` installs it: the arm
			// measures the product a user runs, not the skill alone.
			write = bench.WriteBenchProductPiConfig
		}
		var err error
		cfgDir, err = allocOwnedBenchConfig(*out, ".pi-agent-config")
		if err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		ownedCfgDir = cfgDir
		if err := write(cfgDir, from); err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		if _, err := os.Stat(filepath.Join(from, bench.PiAuthFile)); err != nil {
			// Nothing to copy and nothing to link: the run stays alive and reports the authentication
			// failure itself, with the CLI's own message, instead of failing here for a wrong reason.
			fmt.Fprintf(os.Stderr, "bench config: no %s in %s; the run will report the authentication error itself\n", bench.PiAuthFile, from)
		}
	case cfgDir == "bench":
		// A throwaway configuration holding only the skill under test, so the run measures it
		// and not the operator's global instructions, memory protocol, or MCP servers.
		cfgDir = filepath.Join(*benchDir, ".agent-config")
		if err := bench.WriteBenchConfig(cfgDir, defaultConfigDir()); err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		if abs, err := filepath.Abs(cfgDir); err == nil {
			cfgDir = abs
		}
	}
	if cfgDir != "" && skillFile != "" && *runner != bench.RunnerAgy {
		skillFile = filepath.Join(cfgDir, "skills", "test-strategy", "SKILL.md")
	}
	// What this repository has already been bitten by travels with the reading: the corpus says what the bench covers,
	// the memory says what the target pays for. A memory that cannot be read never stops a reading.
	var prior []bench.Prior
	if classes, err := findings.ClassMemory(""); err == nil {
		for _, c := range classes {
			prior = append(prior, bench.Prior{Name: c.Name, Count: c.Count})
		}
	}
	if *emptyBase && !*asChange {
		fmt.Fprintln(os.Stderr, "bench run: --empty-base shapes the change --as-change presents, so it needs --as-change")
		return 2
	}
	if *runner == bench.RunnerGentleReview && !*asChange {
		fmt.Fprintln(os.Stderr, "bench run: --runner gentle-review reviews a change, so it needs --as-change")
		return 2
	}
	if ctx.Err() != nil {
		return 1
	}
	binDir, unstage := selfDir()
	defer unstage()
	agg, code := bench.Run(bench.Options{
		Context:   ctx,
		CasesGlob: *cases, Model: *model, EscalateModel: *escalateModel, Rounds: *rounds, Sessions: *sessions, FixLoop: *fixLoop, AsChange: *asChange, EmptyBase: *emptyBase, RecordNudge: *recordNudge, PinFrom: *pinFrom, Runner: *runner, Runs: *runs, Prompt: *prompt, MaxTurns: *maxTurns,
		Families:     commaList(*families),
		Prior:        prior,
		Timeout:      *timeout,
		SuiteTimeout: *suiteTimeout, MaxCostUSD: *maxCost, Out: *out, BenchDir: *benchDir,
		SkillFile: skillFile,
		ConfigDir: cfgDir, BinDir: binDir, Workers: *workers, ConfigMode: configModeFor(*runner, *agentConfig),
		DryRun: *dryRun, Keep: *keep, Retries: *retries, RetryDelay: *retryDelay, Log: os.Stdout,
	})
	if len(agg.Cases) == 0 && !explicitOut {
		if ownedCfgDir != "" {
			_ = os.RemoveAll(ownedCfgDir)
		}
		_ = os.RemoveAll(*out)
	}
	// The results line is a promise about a file: a run that matched no case, or one whose record could not be
	// written, has no summary to point at, and the operator is sent to a path that does not exist.
	summaryPath := filepath.Join(*out, "summary.md")
	if _, err := os.Stat(summaryPath); err == nil {
		fmt.Printf("results: %s\n", summaryPath)
	}
	if ctx.Err() != nil && code == 0 {
		code = 1
	}
	return code
}

func runBenchScore(args []string) int {
	fs := flag.NewFlagSet("bench score", flag.ContinueOnError)
	caseDir := fs.String("case", "", "case directory holding KEY.json")
	ws := fs.String("workspace", "", "workspace to score")
	planFile := fs.String("plan", "", "plan file to score, such as the test-plan.md a run keeps beside result.json")
	adjFlag := fs.String("adjudication", "", "adjudication record to apply; named here or not at all, never discovered beside the plan (none is the same as omitting it)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if *caseDir == "" || (*ws == "") == (*planFile == "") {
		fmt.Fprintln(os.Stderr, "bench score needs --case and exactly one of --workspace or --plan")
		return 2
	}
	built, err := bench.MaterializeCase(*caseDir, bench.DefaultCaseCache())
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return 1
	}
	*caseDir = built
	key, err := bench.LoadKey(*caseDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return 1
	}
	adj, err := scoreAdjudication(*adjFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	var res bench.Result
	if *planFile != "" {
		res, err = bench.ScorePlanFileWithAdjudication(*planFile, key, adj)
	} else {
		res, err = bench.ScoreWorkspaceWithAdjudication(*ws, key, adj)
		if err == nil {
			res.Catch = bench.Discriminate(*caseDir, *ws, key, 10*time.Minute)
			res.Caught = res.Catch.Count()
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return 1
	}
	if err := enc.Encode(res); err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return exitArtifact
	}
	return 0
}

// scoreAdjudication resolves the record a score applies. The record has authority over the score, so it is
// applied only when the caller names it here. It is deliberately never discovered beside the plan: the plan a
// workspace holds sits in the area the evaluated subject writes, and a record found there would let the subject
// rule on its own finding rows — closing them as out of scope, leaving the precision denominator, and reporting
// a run that invented findings as one with none. `bench rescore` reads the record of a run from that run's own
// directory, which the runner owns, and names it explicitly.
func scoreAdjudication(flagValue string) (*bench.Adjudication, error) {
	switch flagValue {
	case "", "none":
		return nil, nil
	default:
		loaded, err := bench.LoadAdjudication(flagValue)
		if err != nil {
			return nil, err
		}
		return &loaded, nil
	}
}

// parseFlags parses a subcommand's flags. Asking for help is answered, not refused: the usage the flag
// package already printed is the whole reply, so -h and --help exit 0, while any other parse error is a
// usage error and exits 2. ok is false whenever the command must stop here.
func parseFlags(fs *flag.FlagSet, args []string) (code int, ok bool) {
	err := fs.Parse(args)
	switch {
	case err == nil:
		return 0, true
	case errors.Is(err, flag.ErrHelp):
		return 0, false
	}
	return 2, false
}

func runBenchVerifyOracle(args []string) int {
	fs := flag.NewFlagSet("bench verify-oracle", flag.ContinueOnError)
	run := fs.String("run", "", "finished reading directory (requires --keep)")
	runner := fs.String("runner", bench.RunnerPi, "verifier runner: pi, claude, codex, agy")
	model := fs.String("model", "", "verifier model; empty uses runner default")
	workers := fs.Int("concurrency", 1, "test files judged side by side")
	timeout := fs.Duration("timeout", 30*time.Minute, "verifier wall-clock cap per attempt")
	suiteTimeout := fs.Duration("suite-timeout", 10*time.Minute, "cap per suite run when a red test name is recovered from the reading")
	dry := fs.Bool("dry-run", false, "validate inputs without agents or writing artifacts")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 || !bench.KnownRunner(*runner) || *workers < 1 || *timeout <= 0 {
		fmt.Fprintln(os.Stderr, "verify-oracle: invalid arguments, runner, concurrency or timeout")
		return 2
	}
	report, err := bench.VerifyOracle(*run, bench.Options{Runner: *runner, Model: *model, Workers: *workers, Timeout: *timeout, SuiteTimeout: *suiteTimeout, Retries: 1, RetryDelay: 60 * time.Second, DryRun: *dry, Log: os.Stdout})
	if err != nil {
		fmt.Fprintln(os.Stderr, strings.ReplaceAll(err.Error(), "\n", " "))
		return 2
	}
	if !*dry {
		fmt.Print(report.Summary())
	}
	return 0
}

func runBenchRescore(args []string) int {
	fs := flag.NewFlagSet("bench rescore", flag.ContinueOnError)
	benchDir := fs.String("bench-dir", "bench", "benchmark directory holding cases/ and the history")
	suiteTimeout := fs.Duration("suite-timeout", 10*time.Minute, "cap per suite run")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "bench rescore needs one results directory")
		return 2
	}
	results := fs.Arg(0)
	lookup := func(name string) (string, error) {
		dir := filepath.Join(*benchDir, "cases", name)
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			dir = filepath.Join(*benchDir, "cases", bench.CaseID(name))
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return "", fmt.Errorf("no case directory %s", dir)
		}
		return bench.MaterializeCase(dir, bench.DefaultCaseCache())
	}
	agg, err := bench.Rescore(results, lookup, *suiteTimeout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rescore:", err)
		return 1
	}
	_ = bench.AppendHistory(*benchDir, bench.HistoryEntry{
		TS: agg.TS, Out: agg.Out, Model: agg.Model, Cases: len(agg.Cases), Defects: agg.Defects,
		Found: agg.Found, Recall: agg.Recall, Caught: agg.Caught, RecallCaught: agg.RecallCaught,
		FalsePositives: agg.FalsePositives, Failed: agg.Failed, Invalid: agg.Invalid, NoPlan: agg.NoPlan,
		Kind: bench.KindRescore, RunTS: agg.RunTS, SourceRun: results, SkillVersion: agg.SkillVersion,
		Corpus: agg.Corpus, Families: agg.Families, LightActivated: agg.LightActivated,
		MicroActivated: agg.MicroActivated, Runs: agg.Runs,
		Rounds: max(1, agg.Provenance.Rounds), Sessions: max(1, agg.Provenance.Sessions),
		Index: bench.HistoryIndex(agg),
	})
	fmt.Print(bench.Summary(agg))
	return 0
}

func runBenchCompare(args []string) int {
	var opts bench.CompareOptions
	var dirs []string
	for _, a := range args {
		if a == "--skill-versions" {
			opts.SkillVersions = true
			continue
		}
		dirs = append(dirs, a)
	}
	if len(dirs) != 2 {
		fmt.Fprintln(os.Stderr, "bench compare needs two result directories: [--skill-versions] <before> <after>")
		return 2
	}
	cmp, err := bench.CompareWith(dirs[0], dirs[1], opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "compare:", err)
		return 1
	}
	fmt.Print(cmp.Markdown())
	return 0
}

func runBenchHistory(args []string) int {
	fs := flag.NewFlagSet("bench history", flag.ContinueOnError)
	benchDir := fs.String("bench-dir", "bench", "benchmark directory")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	data, err := os.ReadFile(filepath.Join(*benchDir, "history.md"))
	if err != nil {
		fmt.Println("no benchmark history yet")
		return 0
	}
	fmt.Print(bench.RenderHistory(string(data)))
	return 0
}

// resolveBenchOutDir returns a unique results directory for a bench run. When
// explicitOut is empty, it atomically claims <benchDir>/results/<stamp> (or
// <stamp>-N on collision). When explicitOut is given, it refuses any
// non-empty directory so an existing run is never overwritten or shared.
func resolveBenchOutDir(benchDir, explicitOut string, now time.Time) (string, error) {
	if explicitOut != "" {
		entries, err := os.ReadDir(explicitOut)
		if err != nil {
			if os.IsNotExist(err) {
				return explicitOut, nil
			}
			return "", fmt.Errorf("read results directory %q: %w", explicitOut, err)
		}
		if len(entries) > 0 {
			return "", fmt.Errorf("results directory %q is not empty; refusing to overwrite or share an existing run", explicitOut)
		}
		return explicitOut, nil
	}

	resultsRoot := filepath.Join(benchDir, "results")
	if err := os.MkdirAll(resultsRoot, 0o755); err != nil {
		return "", fmt.Errorf("create results root %q: %w", resultsRoot, err)
	}
	base := bench.Stamp(now)
	for i := 0; ; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		candidate := filepath.Join(resultsRoot, name)
		err := os.Mkdir(candidate, 0o755)
		if err == nil {
			return candidate, nil
		}
		if !os.IsExist(err) {
			return "", fmt.Errorf("create results directory %q: %w", candidate, err)
		}
	}
}
