// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/admit"
	"github.com/alesierraalta/tsp/internal/base"
	"github.com/alesierraalta/tsp/internal/feedback"
	"github.com/alesierraalta/tsp/internal/plan"
	"github.com/alesierraalta/tsp/internal/telemetry"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

type planOptions struct {
	path          string
	run           string
	all           bool
	force         bool
	micro         bool
	spec          string
	id            string
	location      string
	severity      string
	dataSafe      string
	evidence      string
	test          string
	status        string
	verdictBy     string
	reason        string
	fingerprint   string
	causality     string
	claim         string
	executed      string
	admitCommand  string
	inputs        string
	observedText  string
	report        string
	hitlog        string
	write         bool
	jsonOut       bool
	baseRef       string
	replay        bool
	replayTimeout time.Duration
	pins          bool
	normalize     string
	mutate        string
	expect        string
	control       string
	reproduction  string
	label         string
	execute       bool
	timeout       time.Duration
	only          string
	record        string
	sandbox       bool
	sandboxImage  string
	commit        string
}

func newPlanFlagSet() (*flag.FlagSet, *planOptions) {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	opts := &planOptions{}
	fs.StringVar(&opts.path, "path", "", "plan file")
	fs.StringVar(&opts.run, "run", "", "active run slug (gaps and upgrade)")
	fs.BoolVar(&opts.all, "all", false, "count every row (gaps only)")
	fs.BoolVar(&opts.force, "force", false, "replace an existing plan (init only)")
	fs.BoolVar(&opts.micro, "micro", false, "write the micro plan skeleton for one small function (init only)")
	fs.StringVar(&opts.spec, "spec", "", "request file or - for stdin (init only); issue URLs are not fetched: gh issue view 123 | tsp plan init --spec -")
	fs.StringVar(&opts.id, "id", "", "row id for add-finding, add-evidence and settle; omitted, a new F/E id takes the next number plus a random 4-character suffix")
	fs.StringVar(&opts.location, "location", "", "the `path:line` the finding cites (add-finding)")
	fs.StringVar(&opts.severity, "severity", "", "consequence class (add-finding)")
	fs.StringVar(&opts.dataSafe, "data-safe", "", "whether data is safe (add-finding)")
	fs.StringVar(&opts.evidence, "evidence", "", "Evidence ledger ids the finding cites (add-finding)")
	fs.StringVar(&opts.test, "test", "", "pinning test, required when the status is confirmed or fixed (add-finding, settle)")
	fs.StringVar(&opts.status, "status", "", "one of "+plan.FindingsStatusList+" (add-finding, settle)")
	fs.StringVar(&opts.verdictBy, "verdict-by", "", "who settled it and when (add-finding, settle)")
	fs.StringVar(&opts.reason, "reason", "", "why the verdict stands (add-finding, settle)")
	fs.StringVar(&opts.fingerprint, "fingerprint", "", "cited-files fingerprint at verdict, default - (add-finding)")
	fs.StringVar(&opts.causality, "causality", "", "whether the defect came with the change: introduced, pre-existing, or unknown, the default (add-finding)")
	fs.StringVar(&opts.claim, "claim", "", "what the observation establishes (add-evidence)")
	fs.StringVar(&opts.executed, "executed", "", "what was executed, as prose a human reads (add-evidence)")
	fs.StringVar(&opts.admitCommand, "admit", "", "the one bare command plan admit runs for this row (add-evidence)")
	fs.StringVar(&opts.inputs, "inputs", "", "inputs and parameters (add-evidence)")
	fs.StringVar(&opts.observedText, "observed", "", "what was observed (add-evidence)")
	fs.StringVar(&opts.report, "report", "", "a final report to compare with the Findings table, or - for stdin (check); or a garak report.jsonl file (import-garak)")
	fs.StringVar(&opts.hitlog, "hitlog", "", "garak hitlog.jsonl file matching --report (import-garak only)")
	fs.BoolVar(&opts.write, "write", false, "write proposed Evidence and Security coverage rows into the plan; default is a dry run (import-garak only)")
	fs.BoolVar(&opts.jsonOut, "json", false, "machine-readable output (count, import-garak)")
	fs.StringVar(&opts.baseRef, "base", "", "check only: a finding that says introduced must cite a file this change against <ref> touches")
	fs.BoolVar(&opts.replay, "replay", false, "run finding reproductions (check only)")
	fs.DurationVar(&opts.replayTimeout, "replay-timeout", 60*time.Second, "timeout for each reproduction (check only)")
	fs.BoolVar(&opts.pins, "pins", false, "run the test each settled Findings row names as its witness (check only): a witness that passes on this code pins nothing and is refused")
	fs.StringVar(&opts.normalize, "normalize", "", "Go regexp for the part of the output that moves, such as a time (add-evidence)")
	fs.StringVar(&opts.mutate, "mutate", "", "falsifiability claim: '<old> => <new> @ <path>:<line>' (add-evidence)")
	fs.StringVar(&opts.expect, "expect", "", "pass (default) or fail for a test observed red (add-evidence)")
	fs.StringVar(&opts.control, "control", "", "mutation or negative control and its result, as prose (add-evidence)")
	fs.StringVar(&opts.reproduction, "reproduction", "", "reproduction command (add-finding) or how to reproduce the observation (add-evidence)")
	fs.StringVar(&opts.label, "label", "observado", "the row's label; the ledger holds only observado rows (add-evidence)")
	fs.BoolVar(&opts.execute, "execute", false, "run each admitted command; the default is a dry run (admit only)")
	fs.DurationVar(&opts.timeout, "timeout", 120*time.Second, "bound one command; 0 leaves it unbounded (admit only)")
	fs.StringVar(&opts.only, "only", "", "comma-separated evidence ids to admit; empty means every row (admit only)")
	fs.StringVar(&opts.record, "record", "", "comma-separated evidence ids whose freshly observed digest is written into the plan (admit only; requires --execute)")
	fs.BoolVar(&opts.sandbox, "sandbox", false, "observe each command inside a container instead of on this machine, with memory, cpu, process, storage and output bounds the container must confirm (admit only; requires --execute, docker and cgroup v2)")
	fs.StringVar(&opts.sandboxImage, "sandbox-image", sandboxImageDefault, "image the sandbox runs in (admit only; see --sandbox); sandboxImage in the repository declaration overrides this default, which is pulled on first use")
	fs.StringVar(&opts.commit, "commit", "", "commit the export covers; the default is the short HEAD of the repository (export only)")
	return fs, opts
}

func validatePlanFlags(sub string, fs *flag.FlagSet, opts *planOptions) int {
	if flagSet(fs, "spec") && sub != "init" {
		fmt.Fprintln(os.Stderr, "plan: --spec is only valid with init")
		return 2
	}
	if opts.all && flagSet(fs, "run") {
		fmt.Fprintln(os.Stderr, "plan gaps: --run and --all cannot combine")
		return 2
	}
	if opts.all && sub != "gaps" {
		fmt.Fprintln(os.Stderr, "plan: --all is only valid with gaps")
		return 2
	}
	if flagSet(fs, "hitlog") && sub != "import-garak" {
		fmt.Fprintln(os.Stderr, "plan: --hitlog is only valid with import-garak")
		return 2
	}
	if opts.write && sub != "import-garak" {
		fmt.Fprintln(os.Stderr, "plan: --write is only valid with import-garak")
		return 2
	}
	if flagSet(fs, "run") {
		if err := plan.ValidateRun("--run", opts.run); err != nil {
			fmt.Fprintln(os.Stderr, "plan:", err)
			return 2
		}
	}
	return 0
}

func resolvePlanPath(root string, fs *flag.FlagSet, path string) (string, string, error) {
	if flagSet(fs, "path") {
		effectivePath, err := plan.ResolveFromRoot(root, "--path", path)
		if err != nil {
			return "", "", err
		}
		declaredRun, err := plan.DeclaredRun(root, nil)
		return effectivePath, declaredRun, err
	}
	return plan.Resolve(root, nil)
}

func runPlan(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	sub := args[0]
	fs, opts := newPlanFlagSet()
	if code, ok := parseFlags(fs, args[1:]); !ok {
		return code
	}
	if code := validatePlanFlags(sub, fs, opts); code != 0 {
		return code
	}
	root := feedback.RepoRoot(".")
	effectivePath, declaredRun, err := resolvePlanPath(root, fs, opts.path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan:", err)
		return 1
	}
	return dispatchPlan(sub, root, effectivePath, declaredRun, fs, opts)
}

func dispatchPlan(sub, root, effectivePath, declaredRun string, fs *flag.FlagSet, opts *planOptions) int {
	switch sub {
	case "admit":
		return runPlanAdmitCmd(root, effectivePath, fs, opts)
	case "gaps":
		return runPlanGaps(effectivePath, declaredRun, fs, opts)
	case "upgrade":
		return runPlanUpgrade(root, effectivePath, fs, opts)
	case "init":
		return runPlanInit(root, effectivePath, fs, opts)
	case "export":
		return runPlanExport(root, effectivePath, fs, opts)
	case "check":
		return runPlanCheck(effectivePath, opts)
	case "count":
		return runPlanCount(effectivePath, opts.jsonOut)
	case "add-finding":
		return runPlanAddFinding(root, effectivePath, opts)
	case "settle":
		return runPlanSettle(root, effectivePath, opts)
	case "add-evidence":
		return runPlanAddEvidence(root, effectivePath, opts)
	case "import-garak":
		return runPlanImportGarak(root, effectivePath, fs, opts)
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
}

func runPlanAdmitCmd(root, effectivePath string, fs *flag.FlagSet, opts *planOptions) int {
	// The image is the flag when it was asked for, else the repository's sandboxImage declaration,
	// else nothing: resolveSandboxImage only reads the declaration on this path, so an admit that
	// runs on this machine cannot be refused by a declaration it does not use.
	image, err := resolveSandboxImage(root, opts.sandbox, flagSet(fs, "sandbox-image"), opts.sandboxImage)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan:", err)
		return 1
	}
	// Only --record rewrites the plan, and only an executed run records: that pair is the write this
	// refusal guards. A --record without --execute stays runPlanAdmit's usage error (exit 2).
	if opts.execute && opts.record != "" && refuseIgnoredPlanWrite(root, "admit", effectivePath) {
		return 1
	}
	return runPlanAdmit(effectivePath, opts.execute, opts.timeout, opts.only, opts.record, opts.sandbox, image)
}

func runPlanGaps(effectivePath, declaredRun string, fs *flag.FlagSet, opts *planOptions) int {
	selectedRun := declaredRun
	if opts.all {
		selectedRun = ""
	} else if flagSet(fs, "run") {
		selectedRun = opts.run
	}
	g, err := plan.GapsInFileForRun(effectivePath, selectedRun)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan gaps:", err)
		return 1
	}
	fmt.Print(g.Report())
	if g.Any() {
		return 1
	}
	return 0
}

func runPlanUpgrade(root, effectivePath string, fs *flag.FlagSet, opts *planOptions) int {
	if refuseIgnoredPlanWrite(root, "upgrade", effectivePath) {
		return 1
	}
	selectedRun := ""
	if flagSet(fs, "run") {
		selectedRun = opts.run
	}
	changed, err := plan.Upgrade(effectivePath, selectedRun)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan upgrade:", err)
		return 1
	}
	fmt.Printf("upgraded %s: %d table(s) changed\n", effectivePath, changed)
	return 0
}

func readPlanSpec(spec string) ([]byte, error) {
	var data []byte
	var err error
	if spec == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(spec)
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("--spec names a request file, or - for stdin; %q is not a file (pass text through stdin: printf '%%s\\n' '<request>' | tsp plan init --spec -)", spec)
		}
	}
	if err != nil {
		return nil, err
	}
	if data == nil {
		return []byte{}, nil
	}
	return data, nil
}

func runPlanInit(root, effectivePath string, fs *flag.FlagSet, opts *planOptions) int {
	if refuseIgnoredPlanWrite(root, "init", effectivePath) {
		return 1
	}
	shown := effectivePath
	if rel, err := filepath.Rel(root, effectivePath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		shown = filepath.ToSlash(rel)
	}
	var initErr error
	if flagSet(fs, "spec") {
		data, err := readPlanSpec(opts.spec)
		if err != nil {
			initErr = err
		} else {
			initErr = plan.InitRequest(effectivePath, shown, opts.force, opts.micro, data)
		}
	} else {
		initPlan := plan.Init
		if opts.micro {
			initPlan = plan.InitMicro
		}
		initErr = initPlan(effectivePath, shown, opts.force)
	}
	if initErr != nil {
		fmt.Fprintln(os.Stderr, "plan init:", initErr)
		return 1
	}
	action := "init"
	if opts.micro {
		action = "micro"
	}
	notePlan(action, effectivePath, nil)
	fmt.Printf("wrote %s\n", effectivePath)
	return 0
}

func runPlanExport(root, effectivePath string, fs *flag.FlagSet, opts *planOptions) int {
	covered := opts.commit
	if !flagSet(fs, "commit") {
		out, err := exec.Command("git", "-C", root, "rev-parse", "--short", "HEAD").Output()
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan export: no commit to name: pass --commit <sha>")
			return 1
		}
		covered = strings.TrimSpace(string(out))
	}
	out, err := plan.ExportFile(effectivePath, covered)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan export:", err)
		return 1
	}
	fmt.Print(out)
	return 0
}

func collectPlanCheckProblems(effectivePath string, opts *planOptions) ([]string, []string, int) {
	problems, err := plan.CheckChange(effectivePath, opts.baseRef)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan check:", err)
		return nil, nil, 1
	}
	if opts.report != "" {
		unrecorded, err := unrecordedReportCitations(effectivePath, opts.report)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan check:", err)
			return nil, nil, 1
		}
		problems = append(problems, unrecorded...)
	}
	if opts.pins {
		problems = append(problems, pinProblems(effectivePath)...)
	}
	if opts.baseRef != "" {
		problems = append(problems, causalityProblems(effectivePath, opts.baseRef)...)
	}
	var unproven []string
	if opts.replay {
		if opts.replayTimeout <= 0 {
			fmt.Fprintln(os.Stderr, "plan check: --replay-timeout must be positive")
			return nil, nil, 2
		}
		replayProblems, reports := replayFindings(effectivePath, opts.replayTimeout)
		problems = append(problems, replayProblems...)
		unproven = reports
	}
	return problems, unproven, 0
}

func runPlanCheck(effectivePath string, opts *planOptions) int {
	problems, unproven, code := collectPlanCheckProblems(effectivePath, opts)
	if code != 0 {
		return code
	}
	notice := ""
	if data, readErr := os.ReadFile(effectivePath); readErr == nil {
		notice = plan.RequestNotice(string(data))
	}
	for _, p := range problems {
		fmt.Fprintf(os.Stderr, "%s: %s\n", effectivePath, p)
	}
	for _, p := range unproven {
		fmt.Printf("%s: %s\n", effectivePath, p)
	}
	if notice != "" {
		fmt.Println(notice)
	}
	problemCount := len(problems)
	notePlan("check", effectivePath, &problemCount)
	if len(problems) != 0 {
		return 1
	}
	fmt.Printf("%s: well formed\n", effectivePath)
	return 0
}

func runPlanCount(effectivePath string, jsonOut bool) int {
	// A machine-readable count of the plan's rows, for the hosts that ask whether a run recorded anything
	// (#398): the plan is what every later reader sees.
	data, err := os.ReadFile(effectivePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan count:", err)
		return 1
	}
	_, findingsRows := plan.Table(string(data), "Findings")
	_, evidenceRows := plan.Table(string(data), "Evidence ledger")
	if jsonOut {
		out, _ := json.Marshal(map[string]int{"findings": len(findingsRows), "evidence": len(evidenceRows)})
		return writeJSONDocument("plan count", os.Stdout, out)
	}
	fmt.Printf("%d finding(s), %d evidence row(s)\n", len(findingsRows), len(evidenceRows))
	return 0
}

func runPlanAddFinding(root, effectivePath string, opts *planOptions) int {
	// A flag the row cannot be built without is a usage error, not a plan-side refusal: nothing has
	// been read yet, and the operator still holds the whole command on the line. --test is conditional
	// on the status and is answered by the plan package, which also knows whether the table carries
	// the column at all.
	for _, req := range []struct{ flag, value string }{
		{"location", opts.location}, {"severity", opts.severity}, {"data-safe", opts.dataSafe},
		{"evidence", opts.evidence}, {"status", opts.status}, {"verdict-by", opts.verdictBy}, {"reason", opts.reason},
	} {
		if strings.TrimSpace(req.value) == "" {
			fmt.Fprintf(os.Stderr, "plan add-finding: --%s is required\n", req.flag)
			return 2
		}
	}
	if refuseIgnoredPlanWrite(root, "add-finding", effectivePath) {
		return 1
	}
	line, rowID, err := plan.AddFindingID(effectivePath, plan.Finding{
		ID: opts.id, Location: opts.location, Severity: opts.severity, DataSafe: opts.dataSafe,
		Evidence: opts.evidence, Test: opts.test, Status: opts.status, VerdictBy: opts.verdictBy,
		Reason: opts.reason, Fingerprint: opts.fingerprint, Causality: opts.causality, Reproduction: opts.reproduction,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan add-finding:", err)
		// The package owns the vocabulary, so it owns the split: a value it refuses is a malformed
		// invocation (2), anything else is the plan refusing the row (1).
		if errors.Is(err, plan.ErrUsage) {
			return 2
		}
		return 1
	}
	notePlan("add-finding", effectivePath, nil)
	fmt.Printf("added %s to %s at line %d\n", rowID, effectivePath, line)
	return 0
}

func runPlanSettle(root, effectivePath string, opts *planOptions) int {
	// The row is named, not discovered. A value the vocabulary does not carry is a malformed invocation
	// (2); an id the plan does not hold is the plan's refusal (1), and the plan is left byte-identical.
	if strings.TrimSpace(opts.id) == "" {
		fmt.Fprintln(os.Stderr, "plan settle: --id is required")
		return 2
	}
	if strings.TrimSpace(opts.status) == "" {
		fmt.Fprintln(os.Stderr, "plan settle: --status is required")
		return 2
	}
	if refuseIgnoredPlanWrite(root, "settle", effectivePath) {
		return 1
	}
	line, err := plan.Settle(effectivePath, plan.SettleEdit{
		ID: opts.id, Status: opts.status, Test: opts.test, Reason: opts.reason, VerdictBy: opts.verdictBy,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan settle:", err)
		if errors.Is(err, plan.ErrUsage) {
			return 2
		}
		return 1
	}
	notePlan("settle", effectivePath, nil)
	fmt.Printf("settled %s in %s at line %d\n", opts.id, effectivePath, line)
	if reason := strings.TrimSpace(opts.reason); reason != "" && !plan.HasReasonColumn(effectivePath) {
		fmt.Printf("the Findings table has no Reason column, so the plan does not hold the reason: %s\n", reason)
	}
	return 0
}

func runPlanAddEvidence(root, effectivePath string, opts *planOptions) int {
	for _, req := range []struct{ flag, value string }{
		{"claim", opts.claim}, {"executed", opts.executed}, {"observed", opts.observedText},
	} {
		if strings.TrimSpace(req.value) == "" {
			fmt.Fprintf(os.Stderr, "plan add-evidence: --%s is required\n", req.flag)
			return 2
		}
	}
	// The Admit cell is held to the checks plan admit runs before spawning anything, so a row this writes is
	// never one admit refuses for its command. A row without --admit is still an observation, recorded for a
	// human to read; admit reports it as no-admit-command.
	if strings.TrimSpace(opts.admitCommand) != "" {
		if reason, detail := admitCommandProblem(opts.id, opts.admitCommand); reason != "" {
			fmt.Fprintf(os.Stderr, "plan add-evidence: --admit: %s [%s]\n", detail, reason)
			return 2
		}
	}
	if refuseIgnoredPlanWrite(root, "add-evidence", effectivePath) {
		return 1
	}
	line, rowID, err := plan.AddEvidenceID(effectivePath, plan.Evidence{
		ID: opts.id, Claim: opts.claim, Executed: opts.executed, Admit: opts.admitCommand, Inputs: opts.inputs,
		Observed: opts.observedText, Normalize: opts.normalize, Mutate: opts.mutate, Expect: opts.expect,
		Control: opts.control, Reproduction: opts.reproduction, Label: opts.label,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan add-evidence:", err)
		if errors.Is(err, plan.ErrUsage) {
			return 2
		}
		return 1
	}
	notePlan("add-evidence", effectivePath, nil)
	fmt.Printf("added %s to %s at line %d\n", rowID, effectivePath, line)
	return 0
}

// runPlanAdmit decides every row of the plan's Evidence ledger. Without --record it reads the plan and
// writes nothing; with it, the freshness of the observation is pinned into the named rows by rewriting
// the plan file in one pass.
//
// Exit 0 when no row was refused, 1 when at least one was or a digest could not be written, 2 on a
// usage error. --record without --execute is a usage error because recording pins an observation this
// run made: a dry run makes none, and a pinned value nobody observed is the failure this flag exists
// to prevent.
// resolveSandboxImage answers the image --sandbox runs in: the flag when it was set, else the
// repository's sandboxImage declaration, else the flag's own default. The declaration is read only
// when the sandbox was asked for and the flag was not, so a broken declaration never refuses an admit
// that runs on this machine or one where the operator already chose the image.
func resolveSandboxImage(root string, sandbox, flagSet bool, value string) (string, error) {
	if flagSet || !sandbox {
		return value, nil
	}
	declared, err := plan.DeclaredSandboxImage(root, nil)
	if err != nil {
		return "", err
	}
	if declared == "" {
		return value, nil
	}
	return declared, nil
}

func runPlanAdmit(path string, execute bool, timeout time.Duration, only, record string, sandbox bool, sandboxImage string) int {
	root := feedback.RepoRoot(".")
	onlyIDs, err := plan.ResolveEvidenceIDRefs(path, strings.Split(only, ","))
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan admit:", err)
		return 2
	}
	recordIDs, err := plan.ResolveEvidenceIDRefs(path, strings.Split(record, ","))
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan admit:", err)
		return 2
	}
	code := admit.Run(admit.Request{
		Path:    path,
		Execute: execute,
		Timeout: timeout,
		Only:    onlyIDs,
		Record:  recordIDs,
		Sandbox: sandbox,
		Image:   sandboxImage,
		Dir:     root,
	}, admit.Deps{
		Run:           runShell,
		SandboxRunner: sandboxRunner,
		Replay:        admit.Replay,
		Out:           os.Stdout,
		Err:           os.Stderr,
	})
	// An admitted run is the moment a base is trustworthy: the evidence executed against this
	// checkout, so the upstream ref and commit it ran on are recorded for the stop gate's drift
	// check. A dry run executes nothing and a refused row admitted nothing — both record nothing —
	// and a record that cannot be resolved or written stays absent rather than guessed.
	if code == 0 && execute {
		if rec, ok := base.Capture(gitOutput, root); ok {
			_ = base.Save(root, rec)
		}
	}
	notePlan("admit", path, nil)
	return code
}

// notePlan records a plan command's content-free result: the action and the row/problem counts that
// can be read from the document. A count from a document that could not be read stays absent.
func notePlan(action, path string, problems *int) {
	body := &telemetry.Plan{Action: action}
	if problems != nil {
		body.Problems = telemetry.Count(*problems)
	}
	if data, err := os.ReadFile(path); err == nil {
		_, findingsRows := plan.Table(string(data), "Findings")
		_, evidenceRows := plan.Table(string(data), "Evidence ledger")
		body.Findings = telemetry.Count(len(findingsRows))
		body.Evidence = telemetry.Count(len(evidenceRows))
	}
	telemetry.Note(telemetry.Event{Kind: telemetry.KindPlan, Plan: body})
}

// refuseIgnoredPlanWrite stops a subcommand that would write the plan at a path git keeps out of version
// control, and reports whether it did. A plan git ignores can never reach a pull request, so a write there
// records evidence no reviewer will ever see; naming the path and refusing turns that silence into a
// refusal the operator can act on — unignore the path, or git add -f the plan the way the field had to
// discover alone. check-ignore answers yes only when a rule matches the path and nothing has staged it,
// so a force-added plan writes like any other; a tracked path, a path outside a repository, or a missing
// git answers no and leaves the write alone, the same fail-open rule check's ignoredPlanWarning uses. The
// check runs from the working directory, the base the plan path is resolved against; the message names the
// path the way plan init's header does — repository-relative inside the repository, absolute outside it.
func refuseIgnoredPlanWrite(root, sub, path string) bool {
	if err := exec.Command("git", "check-ignore", "-q", "--", path).Run(); err != nil {
		return false
	}
	shown := path
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		shown = filepath.ToSlash(rel)
	}
	fmt.Fprintf(os.Stderr, "plan %s: git ignores %s: the run's evidence cannot be versioned; unignore the path or git add -f %s\n", sub, shown, shown)
	return true
}
