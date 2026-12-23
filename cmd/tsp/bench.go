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
	case "staged":
		return runBenchStaged(args[1:])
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
	fs, opts := newBenchRunFlagSet()
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if code := validateBenchRunFlags(fs, opts); code != 0 {
		return code
	}
	if opts.resume != "" {
		if opts.out != "" && opts.out != opts.resume {
			fmt.Fprintln(os.Stderr, "bench run: --resume names the reading directory; --out must be empty or the same directory")
			return 2
		}
		if opts.durations != "" {
			fmt.Fprintln(os.Stderr, "bench run: --durations cannot be combined with --resume: a resumed reading orders by its own kept runs")
			return 2
		}
		opts.out = opts.resume
	}
	explicitOut := opts.out != ""
	if code := prepareBenchOutDir(opts); code != 0 {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var ownedCfgDir string
	defer func() {
		if err := cleanupOwnedBenchConfig(ownedCfgDir, os.Stderr); err != nil && exitCode == 0 {
			exitCode = 1
		}
	}()
	cfg, code := setupBenchConfig(opts)
	ownedCfgDir = cfg.ownedCfgDir
	if code != 0 {
		return code
	}
	prior := loadBenchPrior()
	if code := validateBenchAsChangeFlags(opts); code != 0 {
		return code
	}
	if ctx.Err() != nil {
		return 1
	}
	binDir, unstage := selfDir()
	defer unstage()
	agg, code := bench.Run(buildBenchOptions(ctx, opts, cfg, binDir, prior))
	return finishBenchRun(ctx, opts, ownedCfgDir, explicitOut, agg, code)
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
		UsageMetricsVersion: agg.Provenance.UsageMetricsVersion,
		Rounds:              max(1, agg.Provenance.Rounds), Sessions: max(1, agg.Provenance.Sessions),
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
