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

func runPlan(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	path := fs.String("path", "", "plan file")
	run := fs.String("run", "", "active run slug (gaps and upgrade)")
	all := fs.Bool("all", false, "count every row (gaps only)")
	force := fs.Bool("force", false, "replace an existing plan (init only)")
	micro := fs.Bool("micro", false, "write the micro plan skeleton for one small function (init only)")
	spec := fs.String("spec", "", "request file or - for stdin (init only); issue URLs are not fetched: gh issue view 123 | tsp plan init --spec -")
	id := fs.String("id", "", "row id for add-finding, add-evidence and settle; omitted, the next free F or E number is taken")
	location := fs.String("location", "", "the `path:line` the finding cites (add-finding)")
	severity := fs.String("severity", "", "consequence class (add-finding)")
	dataSafe := fs.String("data-safe", "", "whether data is safe (add-finding)")
	evidence := fs.String("evidence", "", "Evidence ledger ids the finding or diagnostic cites (add-finding, add-diagnostic)")
	test := fs.String("test", "", "pinning test, required when the status is confirmed or fixed (add-finding, settle)")
	status := fs.String("status", "", "one of "+plan.FindingsStatusList+" (add-finding, settle)")
	verdictBy := fs.String("verdict-by", "", "who settled it and when (add-finding, settle)")
	reason := fs.String("reason", "", "why the verdict stands (add-finding, settle)")
	fingerprint := fs.String("fingerprint", "", "cited-files fingerprint at verdict, default - (add-finding)")
	causality := fs.String("causality", "", "whether the defect came with the change: introduced, pre-existing, or unknown, the default (add-finding)")
	finding := fs.String("finding", "", "finding id in ## Findings with causality pre-existing (add-diagnostic)")
	rootCause := fs.String("root-cause", "", "why the unrelated failure exists; refuses placeholders or bare pre-existing (add-diagnostic)")
	priorTSP := fs.String("prior-tsp", "", "one of "+plan.PriorTSPStatusList+" (add-diagnostic)")
	priorTSPEvidence := fs.String("prior-tsp-evidence", "", "backing detail for the prior-TSP unseen-change check (add-diagnostic)")
	issueDecision := fs.String("issue-decision", "", "one of "+plan.IssueDecisionList+" (add-diagnostic)")
	issueEvidence := fs.String("issue-evidence", "", "duplicate-check search, issue reference, or rationale (add-diagnostic)")
	backing := fs.String("backing", "", "concrete backing detail such as git blame, base reproduction, or search output (add-diagnostic)")
	claim := fs.String("claim", "", "what the observation establishes (add-evidence)")
	executed := fs.String("executed", "", "what was executed, as prose a human reads (add-evidence)")
	admitCommand := fs.String("admit", "", "the one bare command plan admit runs for this row (add-evidence)")
	inputs := fs.String("inputs", "", "inputs and parameters (add-evidence)")
	observedText := fs.String("observed", "", "what was observed (add-evidence)")
	report := fs.String("report", "", "a final report to compare with the Findings table, or - for stdin (check only): every production path:line it cites must be a Findings row")
	jsonOut := fs.Bool("json", false, "machine-readable output (count only)")
	baseRef := fs.String("base", "", "check only: a finding that says introduced must cite a file this change against <ref> touches")
	replay := fs.Bool("replay", false, "run finding reproductions (check only)")
	replayTimeout := fs.Duration("replay-timeout", 60*time.Second, "timeout for each reproduction (check only)")
	pins := fs.Bool("pins", false, "run the test each settled Findings row names as its witness (check only): a witness that passes on this code pins nothing and is refused")
	normalize := fs.String("normalize", "", "Go regexp for the part of the output that moves, such as a time (add-evidence)")
	mutate := fs.String("mutate", "", "falsifiability claim: '<old> => <new> @ <path>:<line>' (add-evidence)")
	expect := fs.String("expect", "", "pass (default) or fail for a test observed red (add-evidence)")
	control := fs.String("control", "", "mutation or negative control and its result, as prose (add-evidence)")
	reproduction := fs.String("reproduction", "", "reproduction command (add-finding) or how to reproduce the observation (add-evidence)")
	label := fs.String("label", "observado", "the row's label; the ledger holds only observado rows (add-evidence)")
	execute := fs.Bool("execute", false, "run each admitted command; the default is a dry run (admit only)")
	timeout := fs.Duration("timeout", 120*time.Second, "bound one command; 0 leaves it unbounded (admit only)")
	only := fs.String("only", "", "comma-separated evidence ids to admit; empty means every row (admit only)")
	record := fs.String("record", "", "comma-separated evidence ids whose freshly observed digest is written into the plan (admit only; requires --execute)")
	sandbox := fs.Bool("sandbox", false, "observe each command inside a container instead of on this machine, with memory, cpu, process, storage and output bounds the container must confirm (admit only; requires --execute, docker and cgroup v2)")
	sandboxImage := fs.String("sandbox-image", sandboxImageDefault, "image the sandbox runs in (admit only; see --sandbox); sandboxImage in the repository declaration overrides this default, which is pulled on first use")
	commit := fs.String("commit", "", "commit the export covers; the default is the short HEAD of the repository (export only)")
	if code, ok := parseFlags(fs, args[1:]); !ok {
		return code
	}
	if flagSet(fs, "spec") && args[0] != "init" {
		fmt.Fprintln(os.Stderr, "plan: --spec is only valid with init")
		return 2
	}
	if *all && flagSet(fs, "run") {
		fmt.Fprintln(os.Stderr, "plan gaps: --run and --all cannot combine")
		return 2
	}
	if *all && args[0] != "gaps" {
		fmt.Fprintln(os.Stderr, "plan: --all is only valid with gaps")
		return 2
	}
	if flagSet(fs, "run") {
		if err := plan.ValidateRun("--run", *run); err != nil {
			fmt.Fprintln(os.Stderr, "plan:", err)
			return 2
		}
	}
	root := feedback.RepoRoot(".")
	var err error
	var declaredRun string
	effectivePath := *path
	if flagSet(fs, "path") {
		effectivePath, err = plan.ResolveFromRoot(root, "--path", *path)
		if err == nil {
			declaredRun, err = plan.DeclaredRun(root, nil)
		}
	} else {
		effectivePath, declaredRun, err = plan.Resolve(root, nil)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan:", err)
		return 1
	}
	switch args[0] {
	case "admit":
		// The image is the flag when it was asked for, else the repository's sandboxImage declaration,
		// else nothing: resolveSandboxImage only reads the declaration on this path, so an admit that
		// runs on this machine cannot be refused by a declaration it does not use.
		image, err := resolveSandboxImage(root, *sandbox, flagSet(fs, "sandbox-image"), *sandboxImage)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan:", err)
			return 1
		}
		// Only --record rewrites the plan, and only an executed run records: that pair is the write this
		// refusal guards. A --record without --execute stays runPlanAdmit's usage error (exit 2).
		if *execute && *record != "" && refuseIgnoredPlanWrite(root, "admit", effectivePath) {
			return 1
		}
		return runPlanAdmit(effectivePath, *execute, *timeout, *only, *record, *sandbox, image)
	case "gaps":
		selectedRun := declaredRun
		if *all {
			selectedRun = ""
		} else if flagSet(fs, "run") {
			selectedRun = *run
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
	case "upgrade":
		if refuseIgnoredPlanWrite(root, "upgrade", effectivePath) {
			return 1
		}
		selectedRun := ""
		if flagSet(fs, "run") {
			selectedRun = *run
		}
		changed, err := plan.Upgrade(effectivePath, selectedRun)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan upgrade:", err)
			return 1
		}
		fmt.Printf("upgraded %s: %d table(s) changed\n", effectivePath, changed)
		return 0
	case "init":
		if refuseIgnoredPlanWrite(root, "init", effectivePath) {
			return 1
		}
		initPlan := plan.Init
		if *micro {
			initPlan = plan.InitMicro
		}
		shown := effectivePath
		if rel, err := filepath.Rel(root, effectivePath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			shown = filepath.ToSlash(rel)
		}
		var initErr error
		if flagSet(fs, "spec") {
			var data []byte
			if *spec == "-" {
				data, initErr = io.ReadAll(os.Stdin)
			} else if data, initErr = os.ReadFile(*spec); errors.Is(initErr, os.ErrNotExist) {
				initErr = fmt.Errorf("--spec names a request file, or - for stdin; %q is not a file (pass text through stdin: printf '%%s\\n' '<request>' | tsp plan init --spec -)", *spec)
			}
			if initErr == nil {
				if data == nil {
					data = []byte{}
				}
				initErr = plan.InitRequest(effectivePath, shown, *force, *micro, data)
			}
		} else {
			initErr = initPlan(effectivePath, shown, *force)
		}
		if err := initErr; err != nil {
			fmt.Fprintln(os.Stderr, "plan init:", err)
			return 1
		}
		action := "init"
		if *micro {
			action = "micro"
		}
		notePlan(action, effectivePath, nil)
		fmt.Printf("wrote %s\n", effectivePath)
		return 0
	case "export":
		covered := *commit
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
	case "check":
		problems, err := plan.CheckChange(effectivePath, *baseRef)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan check:", err)
			return 1
		}
		if *report != "" {
			unrecorded, err := unrecordedReportCitations(effectivePath, *report)
			if err != nil {
				fmt.Fprintln(os.Stderr, "plan check:", err)
				return 1
			}
			problems = append(problems, unrecorded...)
		}
		if *pins {
			problems = append(problems, pinProblems(effectivePath)...)
		}
		if *baseRef != "" {
			problems = append(problems, causalityProblems(effectivePath, *baseRef)...)
		}
		var unproven []string
		if *replay {
			if *replayTimeout <= 0 {
				fmt.Fprintln(os.Stderr, "plan check: --replay-timeout must be positive")
				return 2
			}
			replayProblems, reports := replayFindings(effectivePath, *replayTimeout)
			problems = append(problems, replayProblems...)
			unproven = reports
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
	case "count":
		// A machine-readable count of the plan's rows, for the hosts that ask whether a run recorded anything
		// (#398): the plan is what every later reader sees.
		data, err := os.ReadFile(effectivePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan count:", err)
			return 1
		}
		_, findingsRows := plan.Table(string(data), "Findings")
		_, evidenceRows := plan.Table(string(data), "Evidence ledger")
		if *jsonOut {
			out, _ := json.Marshal(map[string]int{"findings": len(findingsRows), "evidence": len(evidenceRows)})
			return writeJSONDocument("plan count", os.Stdout, out)
		}
		fmt.Printf("%d finding(s), %d evidence row(s)\n", len(findingsRows), len(evidenceRows))
		return 0
	case "add-finding":
		// A flag the row cannot be built without is a usage error, not a plan-side refusal: nothing has
		// been read yet, and the operator still holds the whole command on the line. --test is conditional
		// on the status and is answered by the plan package, which also knows whether the table carries
		// the column at all.
		for _, req := range []struct{ flag, value string }{
			{"location", *location}, {"severity", *severity}, {"data-safe", *dataSafe},
			{"evidence", *evidence}, {"status", *status}, {"verdict-by", *verdictBy}, {"reason", *reason},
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
			ID: *id, Location: *location, Severity: *severity, DataSafe: *dataSafe,
			Evidence: *evidence, Test: *test, Status: *status, VerdictBy: *verdictBy,
			Reason: *reason, Fingerprint: *fingerprint, Causality: *causality, Reproduction: *reproduction,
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
	case "settle":
		// The row is named, not discovered. A value the vocabulary does not carry is a malformed invocation
		// (2); an id the plan does not hold is the plan's refusal (1), and the plan is left byte-identical.
		if strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "plan settle: --id is required")
			return 2
		}
		if strings.TrimSpace(*status) == "" {
			fmt.Fprintln(os.Stderr, "plan settle: --status is required")
			return 2
		}
		if refuseIgnoredPlanWrite(root, "settle", effectivePath) {
			return 1
		}
		line, err := plan.Settle(effectivePath, plan.SettleEdit{
			ID: *id, Status: *status, Test: *test, Reason: *reason, VerdictBy: *verdictBy,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan settle:", err)
			if errors.Is(err, plan.ErrUsage) {
				return 2
			}
			return 1
		}
		notePlan("settle", effectivePath, nil)
		fmt.Printf("settled %s in %s at line %d\n", *id, effectivePath, line)
		return 0
	case "add-evidence":
		for _, req := range []struct{ flag, value string }{
			{"claim", *claim}, {"executed", *executed}, {"observed", *observedText},
		} {
			if strings.TrimSpace(req.value) == "" {
				fmt.Fprintf(os.Stderr, "plan add-evidence: --%s is required\n", req.flag)
				return 2
			}
		}
		// The Admit cell is held to the checks plan admit runs before spawning anything, so a row this writes is
		// never one admit refuses for its command. A row without --admit is still an observation, recorded for a
		// human to read; admit reports it as no-admit-command.
		if strings.TrimSpace(*admitCommand) != "" {
			if reason, detail := admitCommandProblem(*id, *admitCommand); reason != "" {
				fmt.Fprintf(os.Stderr, "plan add-evidence: --admit: %s [%s]\n", detail, reason)
				return 2
			}
		}
		if refuseIgnoredPlanWrite(root, "add-evidence", effectivePath) {
			return 1
		}
		line, rowID, err := plan.AddEvidenceID(effectivePath, plan.Evidence{
			ID: *id, Claim: *claim, Executed: *executed, Admit: *admitCommand, Inputs: *inputs,
			Observed: *observedText, Normalize: *normalize, Mutate: *mutate, Expect: *expect,
			Control: *control, Reproduction: *reproduction, Label: *label,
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
	case "add-diagnostic":
		return runPlanAddDiagnostic(root, effectivePath, plan.Diagnostic{
			Finding:          *finding,
			RootCause:        *rootCause,
			PriorTSP:         *priorTSP,
			PriorTSPEvidence: *priorTSPEvidence,
			IssueDecision:    *issueDecision,
			IssueEvidence:    *issueEvidence,
			Evidence:         *evidence,
			Backing:          *backing,
		})
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
}

func runPlanAddDiagnostic(root, effectivePath string, d plan.Diagnostic) int {
	for _, req := range []struct{ flag, value string }{
		{"finding", d.Finding}, {"root-cause", d.RootCause}, {"prior-tsp", d.PriorTSP},
		{"prior-tsp-evidence", d.PriorTSPEvidence}, {"issue-decision", d.IssueDecision},
		{"issue-evidence", d.IssueEvidence}, {"evidence", d.Evidence}, {"backing", d.Backing},
	} {
		if strings.TrimSpace(req.value) == "" {
			fmt.Fprintf(os.Stderr, "plan add-diagnostic: --%s is required\n", req.flag)
			return 2
		}
	}
	if refuseIgnoredPlanWrite(root, "add-diagnostic", effectivePath) {
		return 1
	}
	line, err := plan.AddDiagnostic(effectivePath, d)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan add-diagnostic:", err)
		if errors.Is(err, plan.ErrUsage) {
			return 2
		}
		return 1
	}
	notePlan("add-diagnostic", effectivePath, nil)
	fmt.Printf("added diagnostic for %s to %s at line %d\n", strings.TrimSpace(d.Finding), effectivePath, line)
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
	code := admit.Run(admit.Request{
		Path:    path,
		Execute: execute,
		Timeout: timeout,
		Only:    strings.Split(only, ","),
		Record:  strings.Split(record, ","),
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
