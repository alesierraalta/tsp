// One check run: the questions Run asks about a repository, in the order it asks them, and what
// they share.

package check

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/gate"
	"github.com/alesierraalta/tsp/internal/mode"
	"github.com/alesierraalta/tsp/internal/plan"
)

// checkRun is what the steps of one Run share. Each step fills the fields the later ones read.
type checkRun struct {
	cwd string
	d   Deps // the caller's Deps with the missing defaults filled in

	root        string // repository root; also read by the report when git refused the directory
	planRelPath string // the plan file, relative to root
	// declaredRun scopes the verdict to the run the declaration selected; it stays empty when the
	// caller named a path explicitly, and manual check keeps its legacy whole-plan reading then.
	declaredRun string
	decision    Decision // the gate level the change is held to; empty until resolved
	body        string   // the plan document as read
	planErr     error    // why the plan document could not be read
	warn        string   // the plan versioning caveat that leads every later verdict
	// findingsBody is the plan document, when this verdict is the plan's: the open findings a host reports are its rows.
	findingsBody string

	all        []string // every changed path
	deleted    []string // the changed paths that were deleted
	submodules []string // changed gitlinks, sorted and unique
	candidate  []string // all without the deleted paths
	files      []string // the changed production source
	scope      string   // "base <ref>: " when a commit range is checked
}

// Run reports what the repository at cwd still owes. Exit 1 means there is something to do;
// exit 0 means there is not, and the text says which of the two it is either way.
func Run(cwd string, d Deps) Result {
	c := &checkRun{cwd: cwd, d: withDefaults(d)}
	res := firstAnswer(
		c.isThisARepository,
		c.whichPlan,
		c.whatGateApplies,
		c.canThePlanAndRangeCombine,
		c.whatChanged,
		c.isAnyProductionSourceChanged,
		c.didTheCallerAskForSomethingElse,
		c.whatDoesTheRangeOwe,
		c.whatIsOwedWithoutAPlan,
		c.whatDoesThePlanOwe,
	)
	// The exit code is settled here: every debt is held to the level the repository and the runtime agree on.
	res = applyGate(res, c.decision)
	return c.describe(res)
}

// firstAnswer asks each question in order and returns the first answer. The last question always answers.
func firstAnswer(questions ...func() *Result) Result {
	for _, ask := range questions {
		if res := ask(); res != nil {
			return *res
		}
	}
	return Result{}
}

func withDefaults(d Deps) Deps {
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
	return d
}

// describe adds what rides with a final verdict. The measurement is content-free shape derived from
// what Run already computed: it never changes Exit or Text.
func (c *checkRun) describe(res Result) Result {
	res = measure(c.root, c.d, res)
	res.OpenFindings = openFindingRows(c.findingsBody)
	if len(c.submodules) > 0 {
		res.Submodules = append([]string(nil), c.submodules...)
		for _, sub := range c.submodules {
			line := "submodule " + sub + " changed and is not covered in this repository: TSP must run inside it"
			if strings.TrimSpace(res.Text) == "" {
				res.Text = line
			} else {
				res.Text = strings.TrimRight(res.Text, "\n") + "\n" + line
			}
		}
	}
	return res
}

func (c *checkRun) isThisARepository() *Result {
	rootOut, err := c.d.Git(c.cwd, "rev-parse", "--show-toplevel")
	c.root = strings.TrimSpace(rootOut)
	if err != nil || c.root == "" {
		cause := gitCause(err)
		if c.root == "" && err == nil {
			cause = "git rev-parse --show-toplevel returned no repository root"
		}
		if isNotGitRepository(cause) {
			return &Result{ReasonCode: ReasonError, Text: "not a git repository: nothing to check"}
		}
		if c.d.Base == "" && isNoWorkingTree(cause) {
			return &Result{ReasonCode: ReasonError, Text: "not a git repository: nothing to check"}
		}
		return &Result{Exit: 2, ReasonCode: ReasonError, Text: "git could not read this repository: " + cause}
	}
	return nil
}

func (c *checkRun) whichPlan() *Result {
	c.planRelPath = c.d.PlanPath
	if c.planRelPath != "" {
		if err := plan.ValidatePlanPath("--path", c.planRelPath); err != nil {
			return &Result{Exit: 1, ReasonCode: ReasonError, Text: err.Error()}
		}
		c.planRelPath = filepath.Clean(c.planRelPath)
		return nil
	}
	var cfgErr error
	c.planRelPath, c.declaredRun, cfgErr = plan.Resolve(c.root, c.d.ReadFile)
	if cfgErr != nil {
		// A declaration that cannot be read is not a debt: it is the check unable to say what this
		// repository requires, so it fails closed and never invites a run it cannot justify.
		return &Result{Exit: 2, ReasonCode: ReasonError, Text: "the plan declaration could not be read: " + cfgErr.Error()}
	}
	return nil
}

// whatGateApplies resolves the decision before any debt is computed. A declaration that cannot be
// read fails closed with an error of its own.
func (c *checkRun) whatGateApplies() *Result {
	declared, gateErr := plan.DeclaredGate(c.root, c.d.ReadFile)
	if gateErr != nil {
		return &Result{Exit: 2, ReasonCode: ReasonError, Text: "the plan declaration could not be read: " + gateErr.Error()}
	}
	c.decision = decideGate(declared, c.d.Gentle())
	// A declared gate always and an opt-out answer the same question differently. Settling that by
	// silence would let a repository that asked to be held stop being held, which is the failure this
	// check exists to prevent; two answers have no answer, so it fails closed before any verdict.
	if c.decision.Level == DecisionRequired {
		if _, err := c.d.ReadFile(filepath.Join(c.root, optOutName)); err == nil {
			return &Result{Exit: 2, ReasonCode: ReasonError, Text: "the repository declares gate " + plan.GateAlways + " in " + plan.ConfigName + " and carries " + optOutName + ": the two answers contradict, so the check cannot say whether to gate. Remove " + optOutName + " or declare gate " + plan.GateAsk + " or " + plan.GateNever}
		}
	}
	return nil
}

// canThePlanAndRangeCombine reads the plan, then refuses --base beside what answers for the working tree.
func (c *checkRun) canThePlanAndRangeCombine() *Result {
	// The plan is read before the diff so the versioning caveat rides with every verdict, including
	// the quiet ones: a plan git will never version is a half persistence whatever the tree shows.
	c.body, c.planErr = c.d.ReadFile(filepath.Join(c.root, c.planRelPath))
	if c.planErr == nil {
		c.warn = ignoredPlanWarning(c.root, c.planRelPath, c.d)
	}
	if c.d.Base != "" && (len(c.d.Paths) > 0 || c.d.PlanPath != "") {
		return &Result{Exit: 2, ReasonCode: ReasonError, Text: c.warn + "--base checks a commit range: --paths and a plan file answer for the working tree, so neither combines with it. --no-test-needed does, because a range can warrant no test too: it records the waiver the commit carries"}
	}
	return nil
}

func (c *checkRun) whatChanged() *Result {
	changes, err := c.d.changedPaths(c.root)
	if err != nil {
		return &Result{Exit: 2, ReasonCode: ReasonError, Text: c.warn + err.Error()}
	}
	all, deleted, touchedSubmodules := changes.Paths, changes.Deleted, changes.Submodules
	if c.d.Base != "" {
		c.scope = "base " + c.d.Base + ": "
	}
	// A work unit that committed before the turn ended is gone from the tree, so the range the caller
	// names is read as part of the change: those paths are what this unit changed, whether or not they
	// still sit uncommitted. A ref that does not resolve, or a range git cannot read, is refused rather
	// than answered from the tree alone, because that answer reads as "owes nothing" for a change the
	// check never saw.
	if c.d.Since != "" {
		sinceChanges, refusal := c.changedSince()
		if refusal != nil {
			return refusal
		}
		all = append(all, sinceChanges.Paths...)
		deleted = append(deleted, sinceChanges.Deleted...)
		touchedSubmodules = append(touchedSubmodules, sinceChanges.Submodules...)
	}
	c.all, c.deleted = all, deleted
	c.sortChanges(touchedSubmodules)
	return nil
}

// changedSince reads what changed after the commit Since names, or the refusal when it cannot.
func (c *checkRun) changedSince() (gate.ChangeSet, *Result) {
	sha, err := c.d.Git(c.root, "rev-parse", "--verify", "--quiet", c.d.Since+"^{commit}")
	sha = strings.TrimSpace(sha)
	if err != nil || sha == "" {
		return gate.ChangeSet{}, &Result{Exit: 2, ReasonCode: ReasonError, Text: c.warn + "--since " + c.d.Since + " is not a commit in this repository: name a ref that resolves"}
	}
	// The range is read raw with its modes: a deleted production file is changed, both sides of a
	// rename count, and a changed gitlink is classified before ordinary production source.
	out, err := c.d.Git(c.root, "diff", "--raw", "-z", "--no-renames", sha, "--")
	if err != nil {
		return gate.ChangeSet{}, &Result{Exit: 2, ReasonCode: ReasonError, Text: c.warn + "--since " + c.d.Since + " could not be read: " + err.Error()}
	}
	return gate.ParseDiff(out), nil
}

// sortChanges splits the changed paths into submodules, surviving candidates and production source.
func (c *checkRun) sortChanges(touchedSubmodules []string) {
	deletedSet := map[string]bool{}
	for _, p := range c.deleted {
		deletedSet[filepath.ToSlash(filepath.Clean(p))] = true
	}
	subSet := map[string]bool{}
	for _, p := range touchedSubmodules {
		if p != "" && !subSet[p] {
			subSet[p] = true
			c.submodules = append(c.submodules, p)
		}
	}
	sort.Strings(c.submodules)
	c.candidate = make([]string, 0, len(c.all))
	for _, p := range c.all {
		if !deletedSet[filepath.ToSlash(filepath.Clean(p))] {
			c.candidate = append(c.candidate, p)
		}
	}
	seen := map[string]bool{}
	for _, p := range c.all {
		if gate.IsProductionSource(p) && !subSet[p] && !seen[p] {
			seen[p] = true
			c.files = append(c.files, p)
		}
	}
}

func (c *checkRun) isAnyProductionSourceChanged() *Result {
	if len(c.files) == 0 {
		return &Result{ReasonCode: ReasonNoSource, Text: c.warn + c.scope + "no production source is changed: nothing to check"}
	}
	return nil
}

// didTheCallerAskForSomethingElse answers --paths, and --no-test-needed where no plan can be read.
func (c *checkRun) didTheCallerAskForSomethingElse() *Result {
	if c.d.Waive != "" && c.planErr == nil && c.d.Base == "" {
		return &Result{Exit: 2, Files: c.files, ReasonCode: ReasonError, Text: c.warn + "--no-test-needed applies only without a plan: " + c.planRelPath + " is this change's record"}
	}
	if len(c.d.Paths) > 0 {
		res := scopedVerdict(c.cwd, c.root, c.files, c.all, c.deleted, c.d)
		res.Text = c.warn + res.Text
		return &res
	}
	if c.planErr != nil && c.d.Waive != "" {
		return c.waiverRecord()
	}
	return nil
}

func (c *checkRun) waiverRecord() *Result {
	res, recorded := recordWaiver(c.root, c.files, c.d)
	res.Files = c.files
	if recorded {
		res.ReasonCode = ReasonWaived
		res.Waiver = true
	} else {
		res.ReasonCode = ReasonError
	}
	res.Text = c.warn + c.scope + changedLine(c.files) + "\n" + res.Text
	return &res
}

// whatDoesTheRangeOwe answers a commit range, which is judged on its own tests and never on the plan
// document: a plan records the session that wrote it, so an unfinished target in the repository's plan
// would otherwise block every unrelated pull request. The witness question is the range's answer.
func (c *checkRun) whatDoesTheRangeOwe() *Result {
	if c.d.Base == "" {
		return nil
	}
	if reason, ok := rangeWaived(c.root, c.files, c.d); ok {
		return &Result{Files: c.files, ReasonCode: ReasonWaived, Waiver: true, Text: c.warn + c.scope + changedLine(c.files) + "\nno test is required for this range: " + WaiverName + " records why — " + reason}
	}
	if c.d.Waive != "" {
		return c.waiverRecord()
	}
	res := c.witnessAnswer()
	res.Text = c.warn + c.scope + changedLine(c.files) + "\nthe plan document is not consulted for a commit range: it records a session, not a candidate\n" + res.Text
	return &res
}

func (c *checkRun) whatIsOwedWithoutAPlan() *Result {
	if c.planErr == nil {
		return nil
	}
	res := c.witnessAnswer()
	res.Text = c.warn + c.scope + changedLine(c.files) + "\n" + res.Text
	return &res
}

// witnessAnswer is the witness verdict over the changed source, running the real red check unless one was given.
func (c *checkRun) witnessAnswer() Result {
	if c.d.RedCheck == nil {
		suite, runner, base, candidate := c.d.Suite, c.d.SuiteRunner, c.d.Base, c.candidate
		if base == "" {
			// A work unit's own start commit is the tree its test must fail against: judging the test
			// against HEAD would read the code and the test it already contains as never apart.
			base = c.d.Since
		}
		c.d.RedCheck = func(root string) (Witness, error) { return redCheck(root, suite, runner, base, candidate) }
	}
	res := witnessVerdict(c.root, c.files, c.d)
	res.Files = c.files
	return res
}

// whatDoesThePlanOwe scopes the verdict to the declared run when one is declared: GapsForRun counts
// only the rows that run owns, so another run's pending rows are never this run's debt and another
// run's finished rows are never this run's proof of completion. With no run declared the run is empty
// and every row counts, the legacy whole-plan reading the manual command has always had.
func (c *checkRun) whatDoesThePlanOwe() *Result {
	c.findingsBody = c.body // this verdict is the plan's, so its open findings are what the caller reads too
	head := c.warn + c.scope + changedLine(c.files)
	gaps, err := plan.GapsForRun(c.body, c.declaredRun)
	if err != nil {
		return &Result{Exit: 1, Files: c.files, ReasonCode: ReasonError, Text: head + "\nthe plan could not be read: " + err.Error()}
	}
	if !gaps.Any() && gaps.Micro != "" {
		return &Result{Files: c.files, ReasonCode: ReasonPlanMicro, Text: head + "\n" + c.planRelPath + " owes nothing: it is a micro plan for one small function, which owes no layer sweep"}
	}
	if !gaps.Any() {
		owes := c.planRelPath + " owes nothing"
		if c.declaredRun != "" {
			owes += " for run " + c.declaredRun
		}
		return &Result{Files: c.files, ReasonCode: ReasonPlanDone, Text: head + "\n" + owes + ": every assigned layer was swept and every ranked target is done"}
	}
	return &Result{Exit: 1, Files: c.files, ReasonCode: ReasonPlanOpen, Text: head + "\n" + gaps.Report()}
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
