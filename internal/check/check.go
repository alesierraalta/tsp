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

// noWitnessDebt is what a change owes when no test came with it: one sentence, because it reaches the
// model as an instruction and the human as the reason nothing was verified.
const noWitnessDebt = "no test was added or changed with it: run the testing discipline (\"haz el TSP\"), record tsp check --no-test-needed \"<reason>\" when this change warrants no test, or add " + optOutName + " when this repository does not warrant it"

// noRunDebt is what a tested change owes while no TSP run is on record for its branch.
const noRunDebt = "no TSP run is on record for this branch: run the testing discipline (\"haz el TSP\"), record tsp check --no-test-needed \"<reason>\" when this change warrants no run, or add " + optOutName + " when this repository does not warrant it"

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
