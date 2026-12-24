// Package check answers the testing questions from the repository alone: no hook payload, no
// transcript, no host. Claude Code, another agent, a Makefile and CI can all run it, because the
// only thing it needs is git, the tests, and a plan when one was written.
package check

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/gate"
	"github.com/alesierraalta/tsp/internal/mode"
	"github.com/alesierraalta/tsp/internal/plan"
)

// Deps are the process boundaries, injected so the decision is testable without a repository.
type Deps struct {
	Git      func(dir string, args ...string) (string, error)
	ReadFile func(path string) (string, error)
	PlanPath string
	// Suite is the command that runs the changed tests; empty lets the red check infer it.
	Suite string
	// SuiteRunner names the runner a --suite wrapper executes, so its output is read test by test. Empty
	// leaves the wrapper as one whole-suite result: tsp never guesses what a script runs.
	SuiteRunner string
	// RedCheck runs the tests changed since HEAD against HEAD's code.
	RedCheck func(root string) (Witness, error)
	// Waive, when not empty, records that the current change needs no new test, with this reason.
	Waive string
	// Base names a commit-ish to check the range against instead of the working tree: in CI the
	// candidate is `base...HEAD`, and the tree there holds HEAD, so a status reading would answer
	// "nothing is changed" for every pull request. Empty reads the working tree as always.
	Base string
	// Paths, when not empty, answers for those paths alone: whether the production source this work
	// touched still owes a test. The plan's remaining targets never reach that answer, because how much
	// of a run's agenda is open is progress, not this change's debt. One path per element, never split
	// on commas.
	Paths []string
	// Exists reports whether a --paths name is present in the working tree, resolved against the
	// repository root. Injected so the scoped guard is testable without a filesystem; Run defaults it
	// to an os.Lstat under the root, so a tracked symlink counts as present whatever it points at.
	Exists func(root, rel string) bool
	// Since names the commit the work unit started from. The paths that commit range changed count as
	// changed even when the working tree is clean, because a turn that commits before it ends leaves no
	// trace in git status: reading the tree alone answered "nothing is changed" for the very source the
	// commit changed, and a host that asks whether TSP is owed heard "nothing" after every commit.
	Since string
	// Gentle reports whether a verified Gentle session is running this check. Injected so the decision
	// is testable without a host; Run defaults it to mode.VerifiedGentleSignal, which is the only
	// signal it accepts.
	Gentle func() bool
	// TSPRun reports whether a TSP run is on record for the branch at root. A test changed with the source
	// was written by the same agent as the source, so it never stands for that run: with this set, a tested
	// change still owes one run per branch. Nil, or a branch no record can exist for, keeps the tree's answer.
	TSPRun func(root string) (bool, error)
}

// ErrNoRecord says no findings record can exist for the branch: a detached HEAD has no branch to key it by, so the
// tree's own answer stands. Any other reader error is a record that is there and cannot be read, and is reported.
var ErrNoRecord = errors.New("no findings record can exist for this branch")

// WaiverName is the file a no-test-needed waiver is recorded in, at the repository root.
const WaiverName = ".tsp-waiver.json"

// Witness is what the red check saw: the changed test files, the new tests that fail on HEAD's code
// (they pin a defect), and those that pass there (they pin nothing).
type Witness struct {
	TestFiles   []string
	Red         []string
	PinsNothing []string
	NewCode     []string
	Base        string
}

const optOutName = ".no-testing-gate"

// Result is what the caller prints and exits with.
type Result struct {
	Exit  int
	Text  string
	Files []string
	// Gate is the effective gate level this verdict carries: none, ask or required. It stays empty
	// when the check never reached a verdict, so a caller can tell "this change owes nothing" from
	// "the check could not answer".
	Gate string
	// Reason says where that level came from, for a host that reports it instead of parsing the text.
	Reason string

	// The fields below are the check's own content-free measurement, filled from what it already
	// computed. A count that was not measured stays nil so a telemetry reader reads it as absent, not
	// as zero. They change no behavior: Run's text and exit are decided without them.
	ReasonCode string
	// Unjudgeable says the suite ran but named no per-test outcome, so nothing is known about any single
	// test. Cause is the sentence that says why, on its own, so a host reads the reason without the verdict
	// text around it; it is a field of its own so a host can tell this apart from a verdict it reached.
	Unjudgeable  bool
	Cause        string
	Suite        string
	Runners      []string
	Languages    []string
	Changed      *int64
	ChangedLines *int64
	TestFiles    *int64
	Red          *int64
	PinsNothing  *int64
	NewCode      *int64
	Waiver       bool
	OptOut       bool
	// OpenFindings names the plan's Findings rows that are still open, in table order, as `<id>: <finding>`.
	// A host that reports "open findings" reads them here instead of re-parsing the plan, and it stays empty
	// whenever the plan was not what this verdict consulted.
	OpenFindings []string
	// Submodules names changed gitlinks: they owe nothing as source in this parent, but TSP must run inside
	// each one. It is additive and stays empty when no submodule changed.
	Submodules []string
}

// The closed reason categories a check event reports. They classify why the verdict is what it is;
// they never carry free text from the repository.
const (
	ReasonWitness     = "witness"
	ReasonPinsNothing = "pins_nothing"
	ReasonNoWitness   = "no_witness"
	ReasonNoRun       = "no_run"
	ReasonWaived      = "waived"
	ReasonOptOut      = "opt_out"
	ReasonNoSource    = "no_source"
	ReasonPlanOpen    = "plan_open"
	ReasonPlanDone    = "plan_done"
	ReasonPlanMicro   = "plan_micro"
	ReasonError       = "error"
)

// The gate levels a verdict can carry. None means this repository does not gate this change, ask
// means a human is consulted once before TSP runs, and required means TSP runs without asking.
const (
	DecisionNone     = "none"
	DecisionAsk      = "ask"
	DecisionRequired = "required"
)

// Decision is the gate level a change is held to, and why.
type Decision struct {
	Level  string
	Reason string
}

// decideGate answers whether this change's debt gates the run. A declared level is the repository's
// own answer and wins over the runtime; with none declared the verified Gentle signal decides, so a
// Gentle session runs the harness without asking and a standalone repository keeps asking. That is
// the whole two-flow rule: a repository used without Gentle keeps the behavior it already had.
func decideGate(declared string, gentle bool) Decision {
	switch declared {
	case plan.GateNever:
		return Decision{Level: DecisionNone, Reason: "gate never is declared in " + plan.ConfigName}
	case plan.GateAlways:
		return Decision{Level: DecisionRequired, Reason: "gate always is declared in " + plan.ConfigName}
	case plan.GateAsk:
		return Decision{Level: DecisionAsk, Reason: "gate ask is declared in " + plan.ConfigName}
	}
	if gentle {
		return Decision{Level: DecisionRequired, Reason: "the verified Gentle signal is active (" + mode.GentleObservationEnv + "): this session runs the harness"}
	}
	return Decision{Level: DecisionAsk, Reason: "no gate is declared in " + plan.ConfigName + " and no verified Gentle signal is active"}
}

// metaLine matches the check's own bookkeeping: a warning about its evidence, the count of files that moved, and
// the aside that labels plan data. They say why the check speaks, never what is owed.
var metaLine = regexp.MustCompile(`^(?:warning: |\d+ production source file\(s\) changed: |\(the names below are read from the plan file\b)`)

// DebtLine is the first line of the check's answer that names what this change owes: what a host shows a human,
// and what the TSP loop names as the check's debt.
func DebtLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !metaLine.MatchString(line) {
			return line
		}
	}
	return ""
}

// applyGate holds a verdict to the effective level. Only a debt (exit 1) is gated: a check that
// answered nothing, or that could not answer, keeps its exit and gains no level. A repository that
// declares never still sees the debt named; it simply does not gate on it. A debt the check reports
// before any level is resolved keeps its exit and its reason, so a caller's own mistake never reads
// as a policy decision.
func applyGate(res Result, dec Decision) Result {
	switch res.Exit {
	case 0:
		res.Gate = DecisionNone
		return res
	case 1:
		if dec.Level == "" {
			return res
		}
		res.Gate, res.Reason = dec.Level, dec.Reason
		if dec.Level == DecisionNone {
			res.Exit = 0
			res.Text += "\ngate: " + DecisionNone + " (" + dec.Reason + ")"
		}
		return res
	}
	return res
}

// MaxNamed is how many changed files the text names before counting the rest.
const MaxNamed = 6

// Run reports what the repository at cwd still owes. Exit 1 means there is something to do;
// exit 0 means there is not, and the text says which of the two it is either way.
func Run(cwd string, d Deps) (res Result) {
	if d.Git == nil {
		d.Git = gitAt
	}
	if d.ReadFile == nil {
		d.ReadFile = readFile
	}
	if d.Exists == nil {
		d.Exists = func(root, rel string) bool { _, err := os.Lstat(filepath.Join(root, rel)); return err == nil }
	}
	if d.Gentle == nil {
		d.Gentle = mode.VerifiedGentleSignal
	}
	// decision is resolved once the root is known, and the deferred reading is what holds every debt
	// this function reports to the level the repository and the runtime agree on. A declaration that
	// cannot be read fails closed with an error of its own, before any debt is computed.
	decision := Decision{}
	root := ""
	// The plan document, when this verdict is the plan's: the open findings a host reports are its rows.
	planBody := ""
	var changedSubmodules []string
	// The measurement rides the same deferred read as the gate: the verdict is final first, then its
	// content-free shape is derived from what Run already computed. It never changes Exit or Text.
	defer func() {
		res = applyGate(res, decision)
		res = measure(root, d, res)
		res.OpenFindings = openFindingRows(planBody)
		if len(changedSubmodules) > 0 {
			res.Submodules = append([]string(nil), changedSubmodules...)
			for _, sub := range changedSubmodules {
				line := "submodule " + sub + " changed and is not covered in this repository: TSP must run inside it"
				if strings.TrimSpace(res.Text) == "" {
					res.Text = line
				} else {
					res.Text = strings.TrimRight(res.Text, "\n") + "\n" + line
				}
			}
		}
	}()
	rootOut, err := d.Git(cwd, "rev-parse", "--show-toplevel")
	root = strings.TrimSpace(rootOut)
	if err != nil || root == "" {
		cause := gitCause(err)
		if root == "" && err == nil {
			cause = "git rev-parse --show-toplevel returned no repository root"
		}
		if isNotGitRepository(cause) {
			return Result{ReasonCode: ReasonError, Text: "not a git repository: nothing to check"}
		}
		if d.Base == "" && isNoWorkingTree(cause) {
			return Result{ReasonCode: ReasonError, Text: "not a git repository: nothing to check"}
		}
		return Result{Exit: 2, ReasonCode: ReasonError, Text: "git could not read this repository: " + cause}
	}
	planRelPath := d.PlanPath
	// declaredRun scopes the verdict to the run the declaration selected; it stays empty when the
	// caller named a path explicitly, and manual check keeps its legacy whole-plan reading then.
	declaredRun := ""
	if planRelPath != "" {
		if err := plan.ValidatePlanPath("--path", planRelPath); err != nil {
			return Result{Exit: 1, ReasonCode: ReasonError, Text: err.Error()}
		}
		planRelPath = filepath.Clean(planRelPath)
	} else {
		var cfgErr error
		planRelPath, declaredRun, cfgErr = plan.Resolve(root, d.ReadFile)
		if cfgErr != nil {
			// A declaration that cannot be read is not a debt: it is the check unable to say what this
			// repository requires, so it fails closed and never invites a run it cannot justify.
			return Result{Exit: 2, ReasonCode: ReasonError, Text: "the plan declaration could not be read: " + cfgErr.Error()}
		}
	}
	planFilePath := filepath.Join(root, planRelPath)
	declared, gateErr := plan.DeclaredGate(root, d.ReadFile)
	if gateErr != nil {
		return Result{Exit: 2, ReasonCode: ReasonError, Text: "the plan declaration could not be read: " + gateErr.Error()}
	}
	decision = decideGate(declared, d.Gentle())
	// A declared gate always and an opt-out answer the same question differently. Settling that by
	// silence would let a repository that asked to be held stop being held, which is the failure this
	// check exists to prevent; two answers have no answer, so it fails closed before any verdict.
	if decision.Level == DecisionRequired {
		if _, err := d.ReadFile(filepath.Join(root, optOutName)); err == nil {
			return Result{Exit: 2, ReasonCode: ReasonError, Text: "the repository declares gate " + plan.GateAlways + " in " + plan.ConfigName + " and carries " + optOutName + ": the two answers contradict, so the check cannot say whether to gate. Remove " + optOutName + " or declare gate " + plan.GateAsk + " or " + plan.GateNever}
		}
	}
	// The plan is read before the diff so the versioning caveat rides with every verdict, including
	// the quiet ones: a plan git will never version is a half persistence whatever the tree shows.
	body, planErr := d.ReadFile(planFilePath)
	warn := ""
	if planErr == nil {
		warn = ignoredPlanWarning(root, planRelPath, d)
	}
	if d.Base != "" && (len(d.Paths) > 0 || d.PlanPath != "") {
		return Result{Exit: 2, ReasonCode: ReasonError, Text: warn + "--base checks a commit range: --paths and a plan file answer for the working tree, so neither combines with it. --no-test-needed does, because a range can warrant no test too: it records the waiver the commit carries"}
	}
	changes, err := d.changedPaths(root)
	if err != nil {
		return Result{Exit: 2, ReasonCode: ReasonError, Text: warn + err.Error()}
	}
	all, deleted, touchedSubmodules := changes.Paths, changes.Deleted, changes.Submodules
	scope := ""
	if d.Base != "" {
		scope = "base " + d.Base + ": "
	}
	// A work unit that committed before the turn ended is gone from the tree, so the range the caller
	// names is read as part of the change: those paths are what this unit changed, whether or not they
	// still sit uncommitted. A ref that does not resolve, or a range git cannot read, is refused rather
	// than answered from the tree alone, because that answer reads as "owes nothing" for a change the
	// check never saw.
	if d.Since != "" {
		sha, err := d.Git(root, "rev-parse", "--verify", "--quiet", d.Since+"^{commit}")
		sha = strings.TrimSpace(sha)
		if err != nil || sha == "" {
			return Result{Exit: 2, ReasonCode: ReasonError, Text: warn + "--since " + d.Since + " is not a commit in this repository: name a ref that resolves"}
		}
		// The range is read raw with its modes: a deleted production file is changed, both sides of a
		// rename count, and a changed gitlink is classified before ordinary production source.
		out, err := d.Git(root, "diff", "--raw", "-z", "--no-renames", sha, "--")
		if err != nil {
			return Result{Exit: 2, ReasonCode: ReasonError, Text: warn + "--since " + d.Since + " could not be read: " + err.Error()}
		}
		sinceChanges := gate.ParseDiff(out)
		all = append(all, sinceChanges.Paths...)
		deleted = append(deleted, sinceChanges.Deleted...)
		touchedSubmodules = append(touchedSubmodules, sinceChanges.Submodules...)
	}
	deletedSet := map[string]bool{}
	for _, p := range deleted {
		deletedSet[filepath.ToSlash(filepath.Clean(p))] = true
	}
	subSet := map[string]bool{}
	for _, p := range touchedSubmodules {
		if p != "" && !subSet[p] {
			subSet[p] = true
			changedSubmodules = append(changedSubmodules, p)
		}
	}
	sort.Strings(changedSubmodules)
	candidate := make([]string, 0, len(all))
	for _, p := range all {
		if !deletedSet[filepath.ToSlash(filepath.Clean(p))] {
			candidate = append(candidate, p)
		}
	}
	var files []string
	seen := map[string]bool{}
	for _, p := range all {
		if gate.IsProductionSource(p) && !subSet[p] && !seen[p] {
			seen[p] = true
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return Result{ReasonCode: ReasonNoSource, Text: warn + scope + "no production source is changed: nothing to check"}
	}
	if d.Waive != "" && planErr == nil && d.Base == "" {
		return Result{Exit: 2, Files: files, ReasonCode: ReasonError, Text: warn + "--no-test-needed applies only without a plan: " + planRelPath + " is this change's record"}
	}
	if len(d.Paths) > 0 {
		res := scopedVerdict(cwd, root, files, all, deleted, d)
		res.Text = warn + res.Text
		return res
	}
	if planErr != nil && d.Waive != "" {
		res, recorded := recordWaiver(root, files, d)
		res.Files = files
		if recorded {
			res.ReasonCode = ReasonWaived
			res.Waiver = true
		} else {
			res.ReasonCode = ReasonError
		}
		res.Text = warn + scope + changedLine(files) + "\n" + res.Text
		return res
	}
	// A commit range is judged on its own tests, never on the plan document: a plan records the session
	// that wrote it, so an unfinished target in the repository's plan would otherwise block every
	// unrelated pull request. The witness question is the range's answer.
	if d.Base != "" {
		if reason, ok := rangeWaived(root, files, d); ok {
			res := Result{Files: files, ReasonCode: ReasonWaived, Waiver: true, Text: warn + scope + changedLine(files) + "\nno test is required for this range: " + WaiverName + " records why — " + reason}
			return res
		}
		if d.Waive != "" {
			res, recorded := recordWaiver(root, files, d)
			res.Files = files
			if recorded {
				res.ReasonCode = ReasonWaived
				res.Waiver = true
			} else {
				res.ReasonCode = ReasonError
			}
			res.Text = warn + scope + changedLine(files) + "\n" + res.Text
			return res
		}
		if d.RedCheck == nil {
			suite, runner, base, candidate := d.Suite, d.SuiteRunner, d.Base, candidate
			if base == "" {
				// A work unit's own start commit is the tree its test must fail against: judging the test
				// against HEAD would read the code and the test it already contains as never apart.
				base = d.Since
			}
			d.RedCheck = func(root string) (Witness, error) { return redCheck(root, suite, runner, base, candidate) }
		}
		res := witnessVerdict(root, files, d)
		res.Files = files
		res.Text = warn + scope + changedLine(files) + "\nthe plan document is not consulted for a commit range: it records a session, not a candidate\n" + res.Text
		return res
	}
	if planErr != nil {
		if d.RedCheck == nil {
			suite, runner, base, candidate := d.Suite, d.SuiteRunner, d.Base, candidate
			if base == "" {
				base = d.Since
			}
			d.RedCheck = func(root string) (Witness, error) { return redCheck(root, suite, runner, base, candidate) }
		}
		res := witnessVerdict(root, files, d)
		res.Files = files
		res.Text = warn + scope + changedLine(files) + "\n" + res.Text
		return res
	}
	// The verdict is scoped to the declared run when one is declared: GapsForRun counts only the
	// rows that run owns, so another run's pending rows are never this run's debt and another run's
	// finished rows are never this run's proof of completion. With no run declared the run is empty
	// and every row counts, the legacy whole-plan reading the manual command has always had.
	planBody = body // this verdict is the plan's, so its open findings are what the caller reads too
	gaps, err := plan.GapsForRun(body, declaredRun)
	if err != nil {
		return Result{Exit: 1, Files: files, ReasonCode: ReasonError, Text: warn + scope + changedLine(files) + "\nthe plan could not be read: " + err.Error()}
	}
	if !gaps.Any() && gaps.Micro != "" {
		return Result{Files: files, ReasonCode: ReasonPlanMicro, Text: warn + scope + changedLine(files) + "\n" + planRelPath + " owes nothing: it is a micro plan for one small function, which owes no layer sweep"}
	}
	if !gaps.Any() {
		owes := planRelPath + " owes nothing"
		if declaredRun != "" {
			owes += " for run " + declaredRun
		}
		return Result{Files: files, ReasonCode: ReasonPlanDone, Text: warn + scope + changedLine(files) + "\n" + owes + ": every assigned layer was swept and every ranked target is done"}
	}
	return Result{Exit: 1, Files: files, ReasonCode: ReasonPlanOpen, Text: warn + scope + changedLine(files) + "\n" + gaps.Report()}
}

// openFindingRows names the plan's Findings rows that are still open, in table order. The status cell is the
// Findings table's own closed vocabulary (`open, confirmed, fixed, gap-closed, rejected, wontfix`), so `open` is
// the one value that still owes a verdict; the row is reported as `<id>: <finding>` because the finding cell is
// what a human reads and the id is what settles it. A document with no Findings table, or one without the
// columns this reads, names nothing.
func openFindingRows(doc string) []string {
	if doc == "" {
		return nil
	}
	header, rows := plan.Table(doc, "Findings")
	column := func(name string) int {
		for i, h := range header {
			if strings.EqualFold(strings.TrimSpace(h), name) {
				return i
			}
		}
		return -1
	}
	idCol, findingCol, statusCol := column("Id"), column("Finding"), column("Status")
	if statusCol < 0 {
		return nil
	}
	cell := func(row []string, i int) string {
		if i < 0 || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}
	var open []string
	for _, row := range rows {
		if !strings.EqualFold(cell(row, statusCol), "open") {
			continue
		}
		finding, id := cell(row, findingCol), cell(row, idCol)
		switch {
		case id != "" && finding != "":
			open = append(open, id+": "+finding)
		case finding != "":
			open = append(open, finding)
		case id != "":
			open = append(open, id)
		}
	}
	return open
}

// changedPaths reads the candidate: the commit range when Base names one, the working tree otherwise.
// It returns every changed path, the deleted ones, and changed gitlinks, which are reported separately.
func (d Deps) changedPaths(root string) (gate.ChangeSet, error) {
	if d.Base != "" {
		out, diffErr := d.Git(root, "diff", "--raw", "-z", "--no-renames", d.Base+"...HEAD")
		if diffErr != nil {
			cause := gitCause(diffErr)
			msg := "git diff failed for --base " + d.Base + ": " + cause
			_, resolveErr := d.Git(root, "rev-parse", "--verify", "--quiet", d.Base+"^{commit}")
			lower := strings.ToLower(cause)
			if resolveErr != nil || strings.Contains(lower, "unknown revision") || strings.Contains(lower, "ambiguous argument") || strings.Contains(lower, "bad revision") {
				msg += "; --base " + d.Base + " does not resolve to a commit: name a ref that resolves"
			}
			return gate.ChangeSet{}, errors.New(msg)
		}
		return gate.ParseDiff(out), nil
	}
	statusOut, statusErr := d.Git(root, "status", "--porcelain=v2", "-z", "--untracked-files=all", "--no-renames")
	if statusErr != nil {
		return gate.ChangeSet{}, errors.New("git status failed: " + gitCause(statusErr))
	}
	return gate.ParsePorcelainChanges(statusOut), nil
}

// splitNUL reads a -z listing: git separates the names with NUL bytes and never quotes them.
func splitNUL(out string) []string {
	var names []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			names = append(names, p)
		}
	}
	return names
}

// noWitnessDebt is what a change owes when no test came with it: one sentence, because it reaches the
// model as an instruction and the human as the reason nothing was verified.
const noWitnessDebt = "no test was added or changed with it: run the testing discipline (\"haz el TSP\"), record tsp check --no-test-needed \"<reason>\" when this change warrants no test, or add " + optOutName + " when this repository does not warrant it"

// noRunDebt is what a tested change owes while no TSP run is on record for its branch.
const noRunDebt = "no TSP run is on record for this branch: run the testing discipline (\"haz el TSP\"), record tsp check --no-test-needed \"<reason>\" when this change warrants no run, or add " + optOutName + " when this repository does not warrant it"

// scopedVerdict answers for the named paths only: what they owe a test. It reads the tree, so a test
// file changed with the source settles the debt without re-running anything, and the plan is never
// consulted: how much of a run's agenda is still open is progress, not this change's debt. A caller
// names its paths from the directory it asked about, and a path outside the repository is refused
// rather than answered, because "it did not change" would read as "this change owes nothing". A name
// that is neither a file nor a changed path is refused the same way: it is a mistake, and answering
// "nothing to check" for it would hide the debt the caller asked about.
func scopedVerdict(cwd, root string, changed, all, deleted []string, d Deps) Result {
	// The caller spells its paths from the directory it asked about, and --cwd keeps its default "."
	// there: a relative value is relative to where the process stands, never to the repository root.
	// Making it absolute first is what keeps a caller standing in a subdirectory from having its paths
	// read as root-relative, which would answer "nothing to check" for a file it just named. A --cwd
	// no prefix can be read from is refused, never answered from the root in its place.
	prefix, placed := repositoryPrefix(cwd, root)
	if !placed {
		return Result{Exit: 2, Text: cwd + ": --cwd must be a directory inside the repository at " + root}
	}
	// A deleted file is still part of this change: git status carries its name even though nothing is
	// left on disk to stat, and ParsePorcelain drops deletions on purpose, so they are read here.
	inStatus := map[string]bool{}
	for _, p := range append(append([]string(nil), all...), deleted...) {
		inStatus[filepath.ToSlash(filepath.Clean(p))] = true
	}
	named := make(map[string]bool, len(d.Paths))
	for _, p := range d.Paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		given := p
		if !filepath.IsAbs(p) {
			p = filepath.Join(prefix, p)
		} else {
			p = repositoryRelative(root, p)
		}
		if outside(p) {
			return Result{Exit: 2, Text: given + ": a named path must be inside the repository at " + root}
		}
		clean := filepath.ToSlash(filepath.Clean(p))
		if !d.Exists(root, p) && !inStatus[clean] {
			return Result{Exit: 2, Text: "check: --paths names " + given + ", which is neither a file nor a changed path"}
		}
		named[clean] = true
	}
	var in []string
	for _, p := range changed {
		if named[p] {
			in = append(in, p)
		}
	}
	if len(in) == 0 {
		return Result{ReasonCode: ReasonNoSource, Text: "no production source in the named paths is changed: nothing to check"}
	}
	sort.Strings(in)
	line := changedLine(in)
	if _, err := d.ReadFile(filepath.Join(root, optOutName)); err == nil {
		return Result{Files: in, ReasonCode: ReasonOptOut, OptOut: true, Text: line + "\n" + optOutName + " is present: this repository opted out of the testing check"}
	}
	if reason, ok := waived(root, in, d); ok {
		return Result{Files: in, ReasonCode: ReasonWaived, Waiver: true, Text: line + "\nthis change needs no new test (waived: " + reason + ")"}
	}
	var tests []string
	deletedSet := map[string]bool{}
	for _, p := range deleted {
		deletedSet[filepath.ToSlash(filepath.Clean(p))] = true
	}
	for _, p := range all {
		// The rule is the bench's, not a copy: this file already depends on internal/bench for
		// RedCheck, and a second definition would let the two answers drift apart.
		if bench.IsTestFileIn(root, p) && !deletedSet[filepath.ToSlash(filepath.Clean(p))] {
			tests = append(tests, p)
		}
	}
	if len(tests) == 0 {
		return Result{Exit: 1, Files: in, ReasonCode: ReasonNoWitness, Text: line + "\n" + noWitnessDebt}
	}
	sort.Strings(tests)
	if d.TSPRun != nil {
		ran, err := d.TSPRun(root)
		if err != nil && !errors.Is(err, ErrNoRecord) {
			return Result{Exit: 2, ReasonCode: ReasonError, Text: line + "\nthe branch's findings record could not be read: " + err.Error()}
		}
		if err == nil && !ran {
			return Result{Exit: 1, Files: in, TestFiles: witnessCount(len(tests)), ReasonCode: ReasonNoRun, Text: line + "\n" + "a test came with it (" + capNames(tests) + "), but " + noRunDebt}
		}
	}
	return Result{Files: in, TestFiles: witnessCount(len(tests)), ReasonCode: ReasonWitness, Text: line + "\n" + "a test was added or changed with it: " + capNames(tests)}
}

// outside reports a repository-relative path that leaves the repository.
func outside(rel string) bool {
	rel = filepath.Clean(rel)
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel)
}

// repositoryRelative is an absolute --paths value as a repository-relative path, read the way git
// reads the root: physically. A host passes the path its editor reported, which may be spelled
// through a link that reached the repository, while git reports the root with every link resolved;
// compared as spelled, a file inside the repository reads as outside it and is refused. Only the
// directory is resolved: the named file itself may be a tracked symlink, and following it would
// answer for its target instead. The directory may be gone with a deleted file, so its nearest
// existing ancestor is resolved and the rest kept as written. A root that cannot be resolved
// leaves the lexical reading, which is all a path that names nothing on disk can be compared by.
func repositoryRelative(root, abs string) string {
	abs = filepath.Clean(abs)
	lexical := func() string {
		if rel, err := filepath.Rel(root, abs); err == nil {
			return rel
		}
		return abs
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return lexical()
	}
	dir, rest := filepath.Dir(abs), filepath.Base(abs)
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			if rel, err := filepath.Rel(base, filepath.Join(real, rest)); err == nil {
				return rel
			}
			return lexical()
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return lexical()
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// repositoryPrefix is --cwd as a repository-relative directory, read the way git reads the root and the
// changed files it reports. Both sides are resolved through their links because git reports physical
// paths: a --cwd reached through a symlink, kept under the link's own spelling, prefixes the named
// paths with a place git never reported, so the file the caller named answers "nothing to check". A
// --cwd that is not a directory inside the repository — outside it, absent, or a file — earns the
// refusal its caller returns instead: with no prefix, the named paths are read root-relative, which
// accuses a file the caller never named or clears the one it did. A root that cannot itself be
// resolved leaves no physical root to read --cwd against, and the lexical reading stands.
func repositoryPrefix(cwd, root string) (string, bool) {
	abs, err := filepath.Abs(filepath.Clean(cwd))
	if err != nil {
		return "", false
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		rel, err := filepath.Rel(root, abs)
		if err != nil || outside(rel) {
			return "", true
		}
		return rel, true
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return "", false
	}
	rel, err := filepath.Rel(base, real)
	if err != nil || outside(rel) {
		return "", false
	}
	return rel, true
}

// witnessVerdict is the reading without a plan: test-strategy 0.7 writes none, so the tests are what the
// tree can corroborate. A change is settled when at least one new test fails on HEAD's code, or when the
// repository opted out with .no-testing-gate. A suite that cannot be judged fails closed.
func witnessVerdict(root string, files []string, d Deps) Result {
	if _, err := d.ReadFile(filepath.Join(root, optOutName)); err == nil {
		return Result{ReasonCode: ReasonOptOut, OptOut: true, Text: optOutName + " is present: this repository opted out of the testing check"}
	}
	if reason, ok := waived(root, files, d); ok {
		return Result{ReasonCode: ReasonWaived, Waiver: true, Text: "this change needs no new test (waived: " + reason + ")"}
	}
	w, err := d.RedCheck(root)
	if err != nil {
		res := Result{Exit: 1, ReasonCode: ReasonError, Text: "the new tests could not be judged: " + err.Error()}
		// A suite that ran and named no usable outcome is the one condition a host must be able to tell from its
		// own verdict; every other failure keeps the reporting it always had (#653 review 1, finding 7).
		if bench.IsNoOutcome(err) {
			res.Unjudgeable, res.Cause = true, res.Text
		}
		return res
	}
	witness := WitnessCounts(w)
	if len(w.TestFiles) == 0 {
		return Result{Exit: 1, ReasonCode: ReasonNoWitness, TestFiles: witness.TestFiles, Red: witness.Red, PinsNothing: witness.PinsNothing, NewCode: witness.NewCode, Text: noWitnessDebt}
	}
	// The code a change starts from is named, because in a range check it is not HEAD and saying so would send
	// the reader looking at the wrong tree.
	where := "HEAD's code"
	if w.Base != "" {
		where = "the code at " + w.Base
	}
	if len(w.NewCode) > 0 {
		return Result{ReasonCode: ReasonWitness, TestFiles: witness.TestFiles, Red: witness.Red, PinsNothing: witness.PinsNothing, NewCode: witness.NewCode, Text: fmt.Sprintf("%d name(s) this change adds and the base commit does not define, so these tests witness it by not compiling without it: %s", len(w.NewCode), strings.Join(w.NewCode, ", "))}
	}
	if len(w.Red) == 0 {
		return Result{Exit: 1, ReasonCode: ReasonPinsNothing, TestFiles: witness.TestFiles, Red: witness.Red, PinsNothing: witness.PinsNothing, NewCode: witness.NewCode, Text: "no new test fails on " + where + ", so none of them pins a defect: change the input or setup until a test fails for the reason the contract names, or run tsp redcheck to see each test"}
	}
	return Result{ReasonCode: ReasonWitness, TestFiles: witness.TestFiles, Red: witness.Red, PinsNothing: witness.PinsNothing, NewCode: witness.NewCode, Text: fmt.Sprintf("%d new test(s) fail on %s: %s", len(w.Red), where, strings.Join(w.Red, ", "))}
}

// WitnessCounts is the content-free shape of what the red check saw: how many test files, how many
// pinned a defect on the base code, how many pinned nothing, and how many new names a test needed.
func WitnessCounts(w Witness) Result {
	return Result{
		TestFiles:   witnessCount(len(w.TestFiles)),
		Red:         witnessCount(len(w.Red)),
		PinsNothing: witnessCount(len(w.PinsNothing)),
		NewCode:     witnessCount(len(w.NewCode)),
	}
}

func witnessCount(n int) *int64 {
	value := int64(n)
	return &value
}

// waiver is what --no-test-needed records: a person's reason, bound to the content of the changed
// production files, so code written after it is not covered.
type waiver struct {
	Fingerprint string   `json:"fingerprint"`
	Files       []string `json:"files"`
	Reason      string   `json:"reason"`
	Recorded    string   `json:"recorded"`
}

// changeFingerprint hashes each changed production file's path and content, in path order.
func changeFingerprint(root string, files []string, d Deps) string {
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	h := sha256.New()
	for _, f := range sorted {
		body, err := d.ReadFile(filepath.Join(root, f))
		if err != nil {
			body = "\x00unreadable"
		}
		sum := sha256.Sum256([]byte(body))
		fmt.Fprintf(h, "%s\x00%x\n", f, sum)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// recordWaiver writes the waiver and reports whether it was actually recorded: a failed write is
// not a waiver, so the caller must report an error instead of a decided change.
func recordWaiver(root string, files []string, d Deps) (Result, bool) {
	w := waiver{Fingerprint: changeFingerprint(root, files, d), Files: files, Reason: d.Waive, Recorded: time.Now().UTC().Format(time.RFC3339)}
	body, err := json.MarshalIndent(w, "", "  ")
	if err == nil {
		err = os.WriteFile(filepath.Join(root, WaiverName), append(body, '\n'), 0o644)
	}
	if err != nil {
		return Result{Exit: 1, Text: "the waiver could not be recorded: " + err.Error()}, false
	}
	return Result{Text: "recorded in " + WaiverName + ": " + d.Waive + "\ncommit it with the change so the reviewer sees why there is no test; editing the code again voids it"}, true
}

// waived reports whether the recorded waiver covers exactly the change in the tree now.
// rangeWaived reports whether the waiver committed with the range names exactly its production files.
// A range is judged by the files it changed, never by the content of a working tree CI does not have:
// that is why the committed file list, not the content fingerprint, is the match.
func rangeWaived(root string, files []string, d Deps) (string, bool) {
	raw, err := d.ReadFile(filepath.Join(root, WaiverName))
	if err != nil {
		return "", false
	}
	var w waiver
	if json.Unmarshal([]byte(raw), &w) != nil || strings.TrimSpace(w.Reason) == "" || len(w.Files) != len(files) {
		return "", false
	}
	want := append([]string(nil), w.Files...)
	got := append([]string(nil), files...)
	sort.Strings(want)
	sort.Strings(got)
	if !slices.Equal(want, got) {
		return "", false
	}
	return w.Reason, true
}

// GateStatus reports the repository's effective gate level and reason and whether .no-testing-gate
// is present.
type GateStatus struct {
	Decision Decision
	OptOut   bool
}

// ResolveGate reads the repository's declared gate and runtime signal and reports whether
// .no-testing-gate is present. It fails closed when the declaration cannot be read or when a
// required gate contradicts .no-testing-gate.
func ResolveGate(root string, d Deps) (GateStatus, error) {
	if d.ReadFile == nil {
		d.ReadFile = readFile
	}
	if d.Gentle == nil {
		d.Gentle = mode.VerifiedGentleSignal
	}
	declared, err := plan.DeclaredGate(root, d.ReadFile)
	if err != nil {
		return GateStatus{}, fmt.Errorf("the plan declaration could not be read: %w", err)
	}
	dec := decideGate(declared, d.Gentle())
	_, optOutErr := d.ReadFile(filepath.Join(root, optOutName))
	optOut := optOutErr == nil
	if dec.Level == DecisionRequired && optOut {
		return GateStatus{Decision: dec, OptOut: true}, errors.New("the repository declares gate " + plan.GateAlways + " in " + plan.ConfigName + " and carries " + optOutName + ": the two answers contradict, so the check cannot say whether to gate. Remove " + optOutName + " or declare gate " + plan.GateAsk + " or " + plan.GateNever)
	}
	return GateStatus{Decision: dec, OptOut: optOut}, nil
}

// Waived reports whether a valid .tsp-waiver.json covers exactly the given production files.
func Waived(root string, files []string, d Deps) (string, bool) {
	if d.ReadFile == nil {
		d.ReadFile = readFile
	}
	return waived(root, files, d)
}

func waived(root string, files []string, d Deps) (string, bool) {
	raw, err := d.ReadFile(filepath.Join(root, WaiverName))
	if err != nil {
		return "", false
	}
	var w waiver
	if json.Unmarshal([]byte(raw), &w) != nil || strings.TrimSpace(w.Reason) == "" {
		return "", false
	}
	return w.Reason, w.Fingerprint == changeFingerprint(root, files, d)
}

// redCheck judges the candidate's tests against the code the change started from: base's tree when the
// caller named a range, HEAD's tree otherwise.
func redCheck(root, suite, runner, base string, candidate []string) (Witness, error) {
	var rep bench.RedCheckReport
	var err error
	if base != "" {
		rep, err = bench.RedCheckRangeWithRunner(root, suite, runner, base, candidate, 5*time.Minute)
	} else {
		rep, err = bench.RedCheckWithRunner(root, suite, runner, 5*time.Minute)
	}
	return Witness{TestFiles: rep.TestFiles, Red: rep.Red, PinsNothing: rep.PinsNothing, NewCode: rep.NewCode, Base: base}, err
}

// ignoredPlanWarning names the one thing check cannot see by reading the file: a plan path git will
// never version, so the run's central artifact can be lost while the repository reads as settled.
// It is a warning, never a verdict: check's exit code decides whether a run is blocked.
func ignoredPlanWarning(root, path string, d Deps) string {
	if _, err := d.Git(root, "check-ignore", "-q", path); err == nil {
		return "warning: git ignores " + path + ": the run's evidence cannot be versioned\n"
	}
	return ""
}

func changedLine(files []string) string {
	return fmt.Sprintf("%d production source file(s) changed: %s", len(files), capNames(files))
}

// measure fills the content-free shape of a verdict from what Run already computed. It reads no
// repository content into the result: only counts, extensions and runner names. An unreadable line
// count stays absent rather than becoming zero.
func measure(root string, d Deps, res Result) Result {
	if len(res.Files) > 0 {
		res.Languages = languagesOf(res.Files)
		res.Runners = runnersFor(res.Languages)
		res.Changed = witnessCount(len(res.Files))
		if root != "" {
			if lines, ok := changedLineCount(root, res.Files, d); ok {
				res.ChangedLines = witnessCount(lines)
			}
		}
		res.Suite = suiteName(d.Suite)
		if res.Suite == "" && len(res.Runners) > 0 {
			res.Suite = res.Runners[0]
		}
	}
	if res.ReasonCode == "" {
		switch {
		case res.Waiver:
			res.ReasonCode = ReasonWaived
		case res.OptOut:
			res.ReasonCode = ReasonOptOut
		case res.Exit == 0:
			res.ReasonCode = ReasonWitness
		case res.Exit == 1:
			res.ReasonCode = ReasonNoWitness
		default:
			res.ReasonCode = ReasonError
		}
	}
	return res
}

// languagesOf names the changed languages by file extension, lowercase, deduplicated and sorted, so
// the same change always reports the same list.
func languagesOf(files []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, file := range files {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(file)), ".")
		if ext == "" || seen[ext] {
			continue
		}
		seen[ext] = true
		out = append(out, ext)
	}
	sort.Strings(out)
	return out
}

// runnersFor maps a changed language to the runner command that language's tests use. A language the
// check has no runner for contributes none, so runners and languages stay derivable from each other.
func runnersFor(languages []string) []string {
	byLanguage := map[string]string{
		"go": "go test", "js": "node --test", "jsx": "node --test", "mjs": "node --test",
		"cjs": "node --test", "ts": "node --test", "tsx": "node --test",
		"py": "pytest", "rs": "cargo test",
	}
	seen := map[string]bool{}
	var out []string
	for _, language := range languages {
		runner := byLanguage[language]
		if runner == "" || seen[runner] {
			continue
		}
		seen[runner] = true
		out = append(out, runner)
	}
	return out
}

// knownSuiteRunners is the closed list of runner command names a suite may report. A telemetry
// reader compares these across repositories, so the caller's own command and any path stay out.
var knownSuiteRunners = []string{
	"go test",
	"pytest",
	"node --test",
	"jest",
	"vitest run",
	"cargo test",
	"npx jest",
	"npx vitest run",
}

// suiteName reduces the suite command to a known runner name, or "other". A suite the list does not
// know is still a measurement, but its text may be a path or a private command, so only "other" is
// kept.
func suiteName(suite string) string {
	normalized := strings.Join(strings.Fields(suite), " ")
	if normalized == "" {
		return ""
	}
	for _, runner := range knownSuiteRunners {
		if normalized == runner || strings.HasPrefix(normalized, runner+" ") {
			return runner
		}
	}
	return "other"
}

// changedLineCount adds the added and removed lines of the changed production files. A tracked file
// comes from git's numstat; an untracked one contributes its own lines, because git status names it
// as changed while no diff against HEAD carries it yet.
func changedLineCount(root string, files []string, d Deps) (int, bool) {
	args := []string{"diff", "--numstat"}
	if d.Base != "" {
		args = append(args, d.Base+"...HEAD")
	} else {
		args = append(args, "HEAD")
	}
	args = append(args, "--")
	args = append(args, files...)
	out, err := d.Git(root, args...)
	if err != nil {
		return 0, false
	}
	total := 0
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		added, addErr := strconv.Atoi(fields[0])
		removed, removeErr := strconv.Atoi(fields[1])
		if addErr != nil || removeErr != nil {
			continue
		}
		total += added + removed
		seen[fields[2]] = true
	}
	if d.Base == "" {
		args := append([]string{"ls-files", "--others", "--exclude-standard", "-z", "--"}, files...)
		if others, err := d.Git(root, args...); err == nil {
			for _, file := range splitNUL(others) {
				if seen[file] {
					continue
				}
				body, err := d.ReadFile(filepath.Join(root, file))
				if err != nil {
					continue
				}
				total += lineCount(body)
			}
		}
	}
	return total, true
}

func lineCount(body string) int {
	if body == "" {
		return 0
	}
	n := strings.Count(body, "\n")
	if !strings.HasSuffix(body, "\n") {
		n++
	}
	return n
}

// capNames lists at most MaxNamed paths and counts the rest: a host reads the answer through a bounded pipe.
func capNames(paths []string) string {
	if len(paths) <= MaxNamed {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:MaxNamed], ", "), len(paths)-MaxNamed)
}

func gitAt(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	// The repository is the one dir is in: a GIT_DIR a pre-commit hook exported must not make the check answer
	// about another checkout (#653 review 1, finding 4).
	cmd.Env = fixedLocaleEnv(bench.RepoFreeEnv(os.Environ()))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if cause := firstUsefulLine(stderr.String()); cause != "" {
			return string(out), errors.New(cause)
		}
		return string(out), err
	}
	return string(out), nil
}

// fixedLocaleEnv makes git print its messages in the fixed C locale whose text this package reads, after the
// inherited environment so it wins, and clears LANGUAGE so a user's translation preference cannot override it.
func fixedLocaleEnv(env []string) []string {
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		if strings.HasPrefix(kv, "LC_ALL=") || strings.HasPrefix(kv, "LANGUAGE=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "LC_ALL=C", "LANGUAGE=")
}

// firstUsefulLine is git's own statement about a failure: its first non-empty output line.
func firstUsefulLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// gitCause names why git failed, preferring its own stderr line over the process exit status.
func gitCause(err error) string {
	if err == nil {
		return ""
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
		if line := firstUsefulLine(string(exitErr.Stderr)); line != "" {
			return line
		}
	}
	if line := firstUsefulLine(err.Error()); line != "" {
		return line
	}
	return err.Error()
}

// isNotGitRepository reports the one git failure that is a quiet answer: the directory is not a repository.
// Every other failure — dubious ownership, a corrupt index, a missing git binary — must not read as quiet.
func isNotGitRepository(cause string) bool {
	return strings.Contains(strings.ToLower(cause), "not a git repository")
}

// isNoWorkingTree reports a repository with no work tree, such as a bare repository or a directory inside .git.
func isNoWorkingTree(cause string) bool {
	return strings.Contains(strings.ToLower(cause), "must be run in a work tree")
}

func readFile(path string) (string, error) {
	body, err := os.ReadFile(path)
	return string(body), err
}
