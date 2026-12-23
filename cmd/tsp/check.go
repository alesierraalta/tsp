// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"encoding/json"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/check"
	"github.com/alesierraalta/tsp/internal/findings"
	"github.com/alesierraalta/tsp/internal/plan"
	"github.com/alesierraalta/tsp/internal/telemetry"
	"os"
	"strings"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

func runCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	cwd := fs.String("cwd", ".", "directory inside the repository to check")
	path := fs.String("path", "", "plan file relative to the repository root")
	suite := fs.String("suite", "", "command that runs the changed tests when there is no plan (default: their Go packages, pytest on changed .py tests, or node --test on them)")
	suiteRunner := fs.String("suite-runner", "", "runner a --suite wrapper executes, so its output is read test by test instead of as one whole-suite result ("+strings.Join(bench.SuiteRunners(), ", ")+"); a wrapper's report must name each test's file, so only go test and pytest can read one, and the other names apply when the --suite command already is that runner")
	waive := fs.String("no-test-needed", "", "record in "+check.WaiverName+" that the change needs no new test, with this reason; with --base it covers the range's files, otherwise the tree; editing the code again voids it")
	base := fs.String("base", "", "check the commit range <base>...HEAD instead of the working tree: what CI does, where the tree holds HEAD and nothing looks changed; the plan document is not consulted for a range")
	since := fs.String("since", "", "count the paths this commit range changed as part of this change, so a work unit already committed still owes what it owes; the ref must resolve to a commit")
	asJSON := fs.Bool("json", false, "print the verdict as one JSON object {decision, reason, exit} instead of text: the decision is none, ask or required, and error when the check could not answer")
	// One path per occurrence, never a comma-split list: a changed file may itself carry a comma in
	// its name, and folding it into a joined value would name paths that do not exist — the check
	// would then answer "nothing to check" while the change really owes a test.
	var named []string
	fs.Func("paths", "answer only for these paths, one --paths per path (never a comma-separated list), relative to --cwd: whether they owe a test, or a TSP run while none is on record for the branch, ignoring the plan's remaining targets", func(v string) error {
		if p := strings.TrimSpace(v); p != "" {
			named = append(named, p)
		}
		return nil
	})
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if flagSet(fs, "no-test-needed") && strings.TrimSpace(*waive) == "" {
		return refuseCheck(*asJSON, "check: --no-test-needed needs a reason")
	}
	if flagSet(fs, "paths") && flagSet(fs, "no-test-needed") {
		return refuseCheck(*asJSON, "check: --paths answers for one change; --no-test-needed records a waiver for the whole change")
	}
	if flagSet(fs, "paths") && flagSet(fs, "suite") {
		return refuseCheck(*asJSON, "check: --paths answers for one change; --suite runs the changed tests for the whole change")
	}
	if flagSet(fs, "suite-runner") {
		if !flagSet(fs, "suite") {
			return refuseCheck(*asJSON, "check: --suite-runner declares how to read the --suite wrapper's output: pass --suite too")
		}
		if err := bench.ValidateSuiteRunner(*suite, *suiteRunner); err != nil {
			return refuseCheck(*asJSON, "check: "+err.Error())
		}
	}
	if flagSet(fs, "since") && flagSet(fs, "no-test-needed") {
		return refuseCheck(*asJSON, "check: --since reads a commit range; --no-test-needed records a waiver for the change in the tree")
	}
	if flagSet(fs, "json") && flagSet(fs, "no-test-needed") {
		return refuseCheck(*asJSON, "check: --json reports a verdict; --no-test-needed records a waiver and reports none")
	}
	if flagSet(fs, "since") && strings.TrimSpace(*since) == "" {
		return refuseCheck(*asJSON, "check: --since names no ref: pass the commit this work unit started from")
	}
	if flagSet(fs, "paths") && len(named) == 0 {
		return refuseCheck(*asJSON, "check: --paths names no path: pass one --paths per path")
	}
	if flagSet(fs, "path") {
		if err := plan.ValidatePlanPath("--path", *path); err != nil {
			return refuseCheck(*asJSON, err.Error())
		}
	}
	// A --cwd that cannot be read hands git a directory it cannot stand in, and git's failure is
	// answered "not a git repository: nothing to check" at exit 0 — a false diagnosis and, worse, the
	// exit the verifier reads as "this change owes no test" for a tree that may well be changed. So
	// the directory is validated here, before git is asked about a tree it never stood in. A directory
	// that exists but is not a repository keeps its answer: there, git was read and found nothing.
	if info, err := os.Stat(*cwd); err != nil || !info.IsDir() {
		return refuseCheck(*asJSON, fmt.Sprintf("check: --cwd %s is not a directory: name an existing directory inside the repository", *cwd))
	}
	res := check.Run(*cwd, check.Deps{PlanPath: *path, Suite: *suite, SuiteRunner: strings.TrimSpace(*suiteRunner), Waive: strings.TrimSpace(*waive), Paths: named, Base: strings.TrimSpace(*base), Since: strings.TrimSpace(*since), TSPRun: func(root string) (bool, error) {
		ran, err := findings.HasRound(root)
		if err != nil && findings.NoRecord(err) {
			return false, fmt.Errorf("%w: %v", check.ErrNoRecord, err)
		}
		return ran, err
	}})
	noteCheck(res)
	if *asJSON {
		return printCheckVerdict(res)
	}
	fmt.Println(strings.TrimRight(res.Text, "\n"))
	return res.Exit
}

// noteCheck records the check's content-free shape: the decision, the reason category and the counts
// it already computed. It never runs when the check never reached a verdict: a refused invocation
// has no result to describe.
func noteCheck(res check.Result) {
	telemetry.Note(telemetry.Event{Kind: telemetry.KindCheck, Check: &telemetry.Check{
		Decision:    res.Gate,
		Exit:        res.Exit,
		Reason:      res.ReasonCode,
		Suite:       res.Suite,
		Runners:     res.Runners,
		Languages:   res.Languages,
		Files:       res.Changed,
		Lines:       res.ChangedLines,
		TestFiles:   res.TestFiles,
		Red:         res.Red,
		PinsNothing: res.PinsNothing,
		NewCode:     res.NewCode,
		Waiver:      res.Waiver,
		OptOut:      res.OptOut,
	}})
}

// refuseCheck answers a run the flags made impossible. --json promised one object, so a caller that
// reads the check programmatically gets the refusal in that shape instead of prose it cannot parse:
// a rejected flag that reads as "no verdict" is exactly how a typo becomes silence.
func refuseCheck(asJSON bool, msg string) int {
	if asJSON {
		return printCheckVerdict(check.Result{Exit: 2, Reason: msg})
	}
	fmt.Fprintln(os.Stderr, msg)
	return 2
}

// printCheckVerdict answers a host that reads the decision instead of the prose: one object and the
// exit the decision implies, so the caller never parses a sentence to learn whether to ask, run or
// stay silent. A check that reached no verdict reports "error", which is outside the three levels a
// repository can declare.
func printCheckVerdict(res check.Result) int {
	verdict := struct {
		Decision string `json:"decision"`
		Debt     string `json:"debt"`
		Reason   string `json:"reason"`
		// Unjudgeable and Detail are additive: they name a suite that ran but yielded no per-test outcome, and
		// carry the failure text that says why. The fields above keep the values hosts already parse, so an
		// unjudgeable verdict is never confused with a plain ask while nothing a host reads today changes.
		Unjudgeable bool   `json:"unjudgeable,omitempty"`
		Detail      string `json:"detail,omitempty"`
		// OpenFindings is the plan's own open rows, so a host that reports "open findings" reads them from here
		// instead of re-parsing the plan; a verdict that consulted no plan carries no field at all.
		OpenFindings []string `json:"open_findings,omitempty"`
		Submodules   []string `json:"submodules,omitempty"`
		Exit         int      `json:"exit"`
	}{Decision: res.Gate, Reason: res.Reason, Exit: res.Exit, OpenFindings: res.OpenFindings, Submodules: res.Submodules, Unjudgeable: res.Unjudgeable}
	if res.Unjudgeable {
		// The cause alone, never the verdict text around it: a host reads why the suite could not be judged.
		verdict.Detail = strings.TrimSpace(res.Cause)
	}
	if verdict.Decision == "" {
		verdict.Decision = "error"
	}
	// Nothing owed means nothing to show a human: the quiet sentence the check prints when it found no
	// production source to answer for is its own words, not a debt.
	if line := check.DebtLine(res.Text); !strings.Contains(line, "nothing to check") {
		verdict.Debt = line
	}
	if verdict.Reason == "" {
		verdict.Reason = firstLine(res.Text)
	}
	body, err := json.Marshal(verdict)
	if err != nil {
		fmt.Fprintln(os.Stderr, "check: the verdict could not be encoded: "+err.Error())
		return 2
	}
	if code := writeJSONDocument("check", os.Stdout, body); code != 0 {
		return code
	}
	return res.Exit
}
