// Package gate decides, when an agent wants to end its turn, whether the change it made still owes testing.
package gate

import (
	"bufio"
	"fmt"
	"github.com/alesierraalta/tsp/internal/base"
	"github.com/alesierraalta/tsp/internal/plan"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var Skills = []string{"test-strategy", "exploit-testing", "no-excess-tests", "real-run-validation"}

var Adversarial = []string{"test-strategy", "exploit-testing"}

var recognizedSkills = append(append([]string(nil), Skills...), "tsp")

var sourceExt = map[string]bool{
	".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".py": true, ".go": true, ".rs": true, ".java": true, ".rb": true, ".php": true,
	".cs": true, ".swift": true, ".kt": true, ".scala": true, ".ex": true, ".exs": true,
	// A migration is the change, not the plan for it: .sql is source the gate protects.
	".sql": true,
	// A deploy or pipeline script is the change too: it runs what ships, so a change to it owes a test
	// (#684). An executable with no extension is out of scope — nothing here reads a shebang.
	".sh": true, ".bash": true,
}

// YAML is production source only where it decides what ships or runs: a CI workflow, a compose file, a
// k8s, helm or ansible manifest, all of which change behaviour as surely as a .go file does (#684).
// Every other YAML — data, fixtures, sample payloads, documents — changes nothing that runs, so the
// gate stays quiet for it. That is why .yml and .yaml are not in sourceExt: the rule is the path, not
// the extension, and reading the extension alone would judge every data file.
var deployYAMLNames = []string{".gitlab-ci", "docker-compose", "compose"}

var deployYAMLDirs = map[string]bool{
	"deploy": true, "deployment": true, "deployments": true,
	"k8s": true, "kubernetes": true, "helm": true, "charts": true,
	"ansible": true, "playbooks": true, ".circleci": true, ".buildkite": true,
}

// deployYAMLNeverDirs are the trees whose YAML is a document, a sample or a fixture, whatever it is spelled
// inside: a manifest quoted under docs/, examples/, samples/ or testdata/ ships nothing, so the deploy
// tree's name inside it does not make it production source. testdata belongs here and not in excludedDirs:
// this rule is about the manifest branch alone, and a testdata/*.go file's answer is not this issue's to
// change — which is also the tree the Pi host has always called a test tree.
var deployYAMLNeverDirs = map[string]bool{
	"doc": true, "docs": true, "example": true, "examples": true, "sample": true, "samples": true,
	"testdata": true,
}

var deployYAMLPrefixes = []string{".github/workflows/", ".github/actions/"}

// isDeployYAML reports whether a lowercase path is a manifest that ships or runs something: a compose
// or CI file by name, or any YAML under a tree that holds one.
func isDeployYAML(lower string) bool {
	switch filepath.Ext(lower) {
	case ".yml", ".yaml":
	default:
		return false
	}
	segments := strings.Split(lower, "/")
	for _, dir := range segments[:len(segments)-1] {
		if deployYAMLNeverDirs[dir] {
			return false
		}
	}
	for _, prefix := range deployYAMLPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	for _, dir := range segments[:len(segments)-1] {
		if deployYAMLDirs[dir] {
			return true
		}
	}
	// compose.yml, compose.prod.yaml, docker-compose.override.yml, .gitlab-ci.yml
	stem := strings.TrimSuffix(strings.TrimSuffix(segments[len(segments)-1], ".yml"), ".yaml")
	for _, name := range deployYAMLNames {
		if stem == name || strings.HasPrefix(stem, name+".") {
			return true
		}
	}
	return false
}

var excludedDirs = map[string]bool{
	"test": true, "tests": true, "spec": true, "__tests__": true, "e2e": true,
	"fixture": true, "fixtures": true, "eval": true, "evals": true,
	"node_modules": true, "vendor": true, "dist": true, "build": true, "target": true,
	".venv": true, "venv": true, ".cache": true, ".claude": true,
	// Installed Python packages, whatever the environment holding them is called (env, .conda, .tox/py313).
	"site-packages": true, "dist-packages": true, "__pypackages__": true,
}

var (
	skillCall = regexp.MustCompile(`"skill"\s*:\s*"(` + strings.Join(recognizedSkills, "|") + `)"`)
	skillRead = regexp.MustCompile(`skills/(` + strings.Join(recognizedSkills, "|") + `)/SKILL\.md`)
)

type Input struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	StopHookActive bool   `json:"stop_hook_active"`
}

// Deps are the process boundaries: git, the filesystem clock, the transcript, and time.
type Deps struct {
	Git            func(dir string, args ...string) (string, error)
	Stat           func(path string) (os.FileInfo, error)
	OpenTranscript func(path string) (io.ReadCloser, error)
	ReadPlan       func(path string) (string, error)
	Now            time.Time
	WorkDir        string
	// BindingDir is where `tpp bind` stores per-session bindings, wired by Run from the log path.
	// Empty keeps the environment-only contract, which is what a unit Deps exercises.
	BindingDir string
}

// Entry is one logged decision; skills_loaded is never null so the log stays queryable.
type Entry struct {
	TS           string   `json:"ts"`
	Session      string   `json:"session"`
	Repo         string   `json:"repo"`
	SkillsLoaded []string `json:"skills_loaded"`
	Audited      bool     `json:"audited,omitempty"`
	Fired        bool     `json:"fired"`
	Skipped      string   `json:"skipped,omitempty"`
	OptedOut     bool     `json:"opted_out,omitempty"`
	Plan         string   `json:"plan,omitempty"`
	// BaseDrift marks a stop whose admitted base ref moved before this report: the evidence was
	// validated on another commit than the one the ref points at now.
	BaseDrift bool `json:"base_drift,omitempty"`
	// Nudged marks the stop that asked the model to record an edited test, and NudgeAccepted the
	// later settle accepted without the row: together they make the nudge measurable from the log
	// alone, without a second source of truth.
	Nudged        bool `json:"nudged,omitempty"`
	NudgeAccepted bool `json:"nudge_accepted,omitempty"`
}

type Result struct {
	// Fire is the generic reminder this Stop no longer sends: a working-tree entry or a fresh
	// source mtime never proves this session authored a change, so nothing in Decide can set it.
	// The field and its emit line remain part of the hook's output contract.
	Fire   bool
	Audit  bool // the discipline ran and left breadth owed; a different question, same Stop
	Reason string
	// Block is the recording nudge: this session edited a test file the plan records no finding for,
	// and the host is asked to send the model back once to record it. It is the only decision in this
	// package that refuses a stop, it fires at most once per session, and it rides the hook's JSON
	// rather than its exit code, so a host that cannot read the JSON still ends the turn.
	Block       bool
	BlockReason string
	Entry       *Entry
	// Owed and Pending are the decision itself, structured: layers assigned and never invoked, and
	// ranked targets still pending. The operator line reads them instead of counting phrases inside
	// Reason — prose this package writes and is free to reword, which is how the line-anchored report
	// silently turned three owed layers into "the plan owes nothing".
	Owed    int
	Pending int
	// Unreadable and Unplanned complete the decision: a cut breadth table and a plan with no layer matrix
	// both make Gaps.Any() true without raising Owed or Pending.
	Unreadable int
	Unplanned  bool
	// Coverage and CoverageProblems are the third half of the same decision: blocked or deferred security
	// coverage, and a coverage table Gaps could not read. Either makes Gaps.Any() true without raising
	// Owed or Pending, so the operator line reads these counts instead of falling through to the all-clear.
	Coverage         int
	CoverageProblems int
	// Micro marks a plan that owes nothing because it is an activated micro plan: complete, with no layer swept.
	Micro bool
	// Problem is a repository state the gate could not act on: a plan declaration it cannot read. It is
	// not an audit — nothing was read — and it is never silence: the model and the operator both hear it.
	Problem string
	// RunProblem is why the bound run's scope could not be audited: a run no row in the plan carries,
	// or a table whose Run column cannot be read. The operator line reports it in place of the counts,
	// because no count over that scope is honest while the scope itself is unreadable — and the other
	// runs' rows it would have to borrow to say "owes nothing" are not this run's business.
	RunProblem string
	// Drift names the base ref's move since the plan was admitted: the run validated the recorded
	// commit, not the tip CI checks out. It reaches both audiences — appended to Reason for the
	// model and to the operator's line — whenever it is set, and an unreadable plan leaves it
	// unset: drift is checked in the one place the gate already reads state for this run.
	Drift string
}

// IsProductionSource decides what the gate protects: source by extension — plus the YAML that decides
// what ships (isDeployYAML) — outside test, fixture, vendored, build, and Claude configuration trees.
func IsProductionSource(file string) bool {
	// A path arrives in the spelling git reported or the caller typed: "./deploy/x.sh" from a host that
	// built the name from a directory, "k8s//a.yaml" from a hand-typed argument. The deploy rule is
	// anchored to the first segment, so the path is cleaned before any rule reads it.
	lower := strings.ToLower(path.Clean(filepath.ToSlash(file)))
	manifest := isDeployYAML(lower)
	if !sourceExt[filepath.Ext(lower)] && !manifest {
		return false
	}
	// The `.test.`/`.spec.` veto names a test file, and `docker-compose.test.yml` is not one: a manifest
	// is what it does, so a name that would mark a source file as a test does not shadow it. The
	// directory exclusions below still win, which is what keeps tests/k8s and vendor/helm out.
	if !manifest && (strings.HasSuffix(lower, ".d.ts") || strings.Contains(lower, ".test.") || strings.Contains(lower, ".spec.")) {
		return false
	}
	// Go and pytest name tests by file, not by directory: x_test.go, test_x.py, x_test.py.
	base := filepath.Base(lower)
	if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, "_test.py") ||
		(strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")) {
		return false
	}
	segments := strings.Split(lower, "/")
	for _, dir := range segments[:len(segments)-1] {
		if excludedDirs[dir] {
			return false
		}
	}
	return true
}

// GitlinkMode is the mode git gives a submodule entry: the path holds another repository's commit.
const GitlinkMode = "160000"

// ChangeSet is the paths a git reading touched, split by what the readers need: all names, the
// names that are gone from the tree, and changed gitlinks, which are never production source in
// the parent but are still reported.
type ChangeSet struct {
	Paths      []string
	Deleted    []string
	Submodules []string
}

func (c *ChangeSet) add(path string, deleted, submodule bool) {
	if path == "" {
		return
	}
	c.Paths = append(c.Paths, path)
	if deleted {
		c.Deleted = append(c.Deleted, path)
	}
	if submodule {
		c.Submodules = append(c.Submodules, path)
	}
}

func isGitlinkMode(mode string) bool { return mode == GitlinkMode }

// ParsePorcelain reads `git status --porcelain=v2 -z --untracked-files=all --no-renames`, and
// accepts the v1 porcelain shape too. Deletions are changes, a rename or copy keeps both names,
// and a gitlink entry is named as a submodule rather than ordinary source.
func ParsePorcelain(raw string) []string {
	paths := ParsePorcelainChanges(raw).Paths
	if paths == nil {
		return []string{}
	}
	return paths
}

// ParsePorcelainChanges is ParsePorcelain with the statuses readers need for deleted paths and
// changed submodules.
func ParsePorcelainChanges(raw string) ChangeSet {
	var out ChangeSet
	fields := strings.Split(raw, "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 || strings.HasPrefix(entry, "# ") {
			continue
		}
		switch entry[0] {
		case '1':
			parts := strings.SplitN(entry, " ", 9)
			if len(parts) == 9 {
				sub := parts[2]
				submodule := strings.HasPrefix(sub, "S") || isGitlinkMode(parts[3]) || isGitlinkMode(parts[4]) || isGitlinkMode(parts[5])
				out.add(parts[8], strings.ContainsRune(parts[1], 'D'), submodule)
				continue
			}
		case '2':
			parts := strings.SplitN(entry, " ", 10)
			if len(parts) == 10 {
				sub := parts[2]
				submodule := strings.HasPrefix(sub, "S") || isGitlinkMode(parts[3]) || isGitlinkMode(parts[4]) || isGitlinkMode(parts[5])
				dst := parts[9]
				src := ""
				if i+1 < len(fields) {
					i++
					src = fields[i]
				}
				out.add(dst, strings.ContainsRune(parts[1], 'D'), submodule)
				out.add(src, parts[1] == "R" || strings.HasPrefix(parts[1], "R"), submodule)
				continue
			}
		case 'u':
			parts := strings.SplitN(entry, " ", 11)
			if len(parts) == 11 {
				submodule := strings.Contains(parts[2], "S") || isGitlinkMode(parts[3]) || isGitlinkMode(parts[4]) || isGitlinkMode(parts[5])
				out.add(parts[10], strings.ContainsRune(parts[1], 'D'), submodule)
				continue
			}
		case '?', '!':
			path := entry[2:]
			if strings.HasPrefix(entry, "?? ") || strings.HasPrefix(entry, "!! ") {
				path = entry[3:]
			}
			out.add(path, false, false)
			continue
		}
		status, path := entry[:2], entry[3:]
		deleted := strings.ContainsRune(status, 'D')
		out.add(path, deleted, false)
		if (status[0] == 'R' || status[0] == 'C') && i+1 < len(fields) {
			i++
			out.add(fields[i], status[0] == 'R', false)
		}
	}
	return out
}

var diffStatus = regexp.MustCompile(`^[A-Z][0-9]*$`)

// ParseDiff reads a `git diff --raw -z --no-renames` listing and accepts the name-status and
// name-only fixtures older callers use. A gitlink is extracted before the production-source test:
// it is not source in the parent, but a changed submodule is reported.
func ParseDiff(raw string) ChangeSet {
	var out ChangeSet
	fields := strings.Split(raw, "\x00")
	if len(fields) > 0 && strings.HasPrefix(fields[0], ":") {
		for i := 0; i+1 < len(fields); {
			meta, first := fields[i], fields[i+1]
			i += 2
			parts := strings.Fields(strings.TrimPrefix(meta, ":"))
			if len(parts) < 5 {
				continue
			}
			status := parts[4]
			submodule := isGitlinkMode(parts[0]) || isGitlinkMode(parts[1])
			if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
				if i < len(fields) {
					dst := fields[i]
					i++
					out.add(first, strings.HasPrefix(status, "R"), submodule)
					out.add(dst, strings.ContainsRune(status, 'D'), submodule)
				}
				continue
			}
			out.add(first, strings.ContainsRune(status, 'D'), submodule)
		}
		return out
	}
	nameStatus := len(fields) > 0 && diffStatus.MatchString(fields[0])
	if nameStatus {
		for i := 0; i+1 < len(fields); {
			status, path := fields[i], fields[i+1]
			i += 2
			if status == "" {
				continue
			}
			if (strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C")) && i < len(fields) {
				dst := fields[i]
				i++
				out.add(path, strings.HasPrefix(status, "R"), false)
				out.add(dst, false, false)
				continue
			}
			out.add(path, strings.ContainsRune(status, 'D'), false)
		}
		return out
	}
	for _, path := range fields {
		if path != "" {
			out.add(path, false, false)
		}
	}
	return out
}

func eachLine(r io.Reader, fn func(line string) bool) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 && !fn(line) {
			return
		}
		if err != nil {
			return
		}
	}
}

// SkillsLoaded counts a skill only on a real invocation: a Skill tool call or a read of its
// SKILL.md. Its name in the available-skills listing does not count.
func SkillsLoaded(r io.Reader) []string {
	found := []string{}
	seen := map[string]bool{}
	add := func(name string) {
		if name == "tsp" {
			name = "test-strategy"
		}
		if !seen[name] {
			seen[name] = true
			found = append(found, name)
		}
	}
	if r == nil {
		return found
	}
	eachLine(r, func(line string) bool {
		if m := skillCall.FindStringSubmatch(line); m != nil {
			add(m[1])
		}
		if m := skillRead.FindStringSubmatch(line); m != nil {
			add(m[1])
		}
		return true
	})
	return found
}

func isAdversarial(loaded []string) bool {
	for _, name := range loaded {
		for _, adv := range Adversarial {
			if name == adv {
				return true
			}
		}
	}
	return false
}

func openOrNil(d Deps, path string) io.ReadCloser {
	if path == "" || d.OpenTranscript == nil {
		return nil
	}
	rc, err := d.OpenTranscript(path)
	if err != nil {
		return nil
	}
	return rc
}

// SkippedRunUnbound is the telemetry reason for a stop whose binding carried no valid run. The
// audit reads one run's rows, so without a run there is no scope to read: the gate stays silent
// with this reason in the log instead of falling back to the whole plan, whose rows belong to
// other runs and would read as this session's debt or its all-clear.
const SkippedRunUnbound = "session_run_unbound"

// SkippedBoundPlanUnreadable records that the exact session-bound plan could not be read.
const SkippedBoundPlanUnreadable = "bound_plan_unreadable"

// Decide is the whole contract: audit the bound run when this session's own transcript evidences an
// adversarial testing skill invocation, and stay silent otherwise. A working-tree entry or a fresh
// source mtime never proves this stop's session authored a change — another session or a shell in
// the same checkout writes both — so there is no reminder to send without a binding, a run, and the
// invocation in the transcript.
func Decide(in Input, d Deps) Result {
	if in.StopHookActive {
		// The host sets this flag when the Stop hook already ran for this stop, and that run wrote its own
		// line: a second line here would count one stop twice, and silence in the log still means `the hook
		// did not run`. A payload that could not be read is the case that leaves nothing behind, and `Run`
		// records that one itself. The one exception is the settle that follows a recording nudge: the model
		// was asked and this stop is accepted, which is a different fact, and the nudge is measurable only
		// if the log says so.
		cwd := in.Cwd
		if cwd == "" {
			cwd = d.WorkDir
		}
		if root, ok := repoRoot(d, cwd); ok && nudged(d.BindingDir, root, in.SessionID) {
			return Result{Entry: &Entry{
				TS:            d.Now.UTC().Format(time.RFC3339),
				Session:       in.SessionID,
				SkillsLoaded:  []string{},
				Skipped:       SkippedNudgeAccepted,
				NudgeAccepted: true,
			}}
		}
		return Result{}
	}
	cwd := in.Cwd
	if cwd == "" {
		cwd = d.WorkDir
	}
	root, ok := repoRoot(d, cwd)
	if !ok {
		return Result{}
	}
	entry := &Entry{
		TS:           d.Now.UTC().Format(time.RFC3339),
		Session:      in.SessionID,
		Repo:         filepath.Base(root),
		SkillsLoaded: []string{},
	}
	// The repository's own opt-out silences every stop in it, bound or not, before any binding is read.
	if _, err := d.Stat(filepath.Join(root, ".no-testing-gate")); err == nil {
		entry.OptedOut = true
		return Result{Entry: entry}
	}
	// The plan comes only from this session's explicit binding — environment or stored file, each
	// exact — and never the worktree-wide declaration, so two sessions in one worktree each audit
	// their own plan. Without a binding the stop audits nothing and says so, whatever the tree shows.
	binding, bound := sessionBinding(in.SessionID, root, d.BindingDir)
	if !bound {
		entry.Skipped = SkippedUnbound
		return Result{Entry: entry}
	}
	entry.Plan = binding.PlanPath
	// The audit is scoped to one run, so the binding has to carry one: a missing or invalid run
	// has no scope to audit, and silence with the reason logged is the only honest answer — a
	// whole-plan fallback would speak for rows the binding never claimed.
	if err := plan.ValidateRun(BindingEnv, binding.Run); err != nil {
		entry.Skipped = SkippedRunUnbound
		return Result{Entry: entry}
	}
	// The only evidence this gate trusts that the discipline ran is this session's own transcript.
	if rc := openOrNil(d, in.TranscriptPath); rc != nil {
		entry.SkillsLoaded = SkillsLoaded(rc)
		rc.Close()
	}
	if !isAdversarial(entry.SkillsLoaded) {
		// Nothing in this session invoked the discipline, so there is nothing to audit, and no
		// source change this stop can be proven to own: silence, with the row saying what was loaded.
		return Result{Entry: entry}
	}
	// The recording nudge comes first: a defect this session pinned and never recorded is lost to
	// every reader of the plan, and the breadth counters can wait for the stop that follows the record.
	if res, asked := nudge(d, root, binding.PlanPath, in, entry); asked {
		return res
	}
	return audit(d, root, binding.PlanPath, binding.Run, Result{Entry: entry}, entry)
}

// repoRoot is the repository the run happened in. A directory that is not one, or a git that cannot answer,
// leaves the gate nothing to decide about.
func repoRoot(d Deps, cwd string) (string, bool) {
	out, err := d.Git(cwd, "rev-parse", "--show-toplevel")
	root := strings.TrimSpace(out)
	if err != nil || root == "" {
		return "", false
	}
	return root, true
}

// audit asks whether the discipline ran all the way: a layer assigned and never
// invoked leaves the report reading as coverage of a surface nobody examined, so the plan's breadth counters
// are read back and one of three reasons is attached — what is owed, what could not be read in the plan, or
// that it is complete. The plan path and run arrive from the session's binding; the counters are scoped to
// that run alone, and a scope the plan cannot answer for is reported as itself through RunProblem.
func audit(d Deps, root, rel, run string, res Result, entry *Entry) Result {
	planPath := filepath.Join(root, rel)
	body, err := readPlan(d, planPath)
	if err != nil {
		entry.Skipped = SkippedBoundPlanUnreadable
		return res
	}
	gaps, err := plan.GapsForRun(body, run)
	if err != nil {
		return res
	}
	res.Audit = true
	entry.Audited = true
	res.Owed, res.Pending = len(gaps.UnsweptLayers), len(gaps.PendingTargets)
	res.Unreadable, res.Unplanned = len(gaps.InterruptedTables), gaps.NoLayerMatrix
	res.Coverage, res.CoverageProblems = len(gaps.IncompleteCoverage), len(gaps.CoverageProblems)
	res.Micro = gaps.Micro != ""
	// A run no row carries, or a table whose Run column cannot be read, fails closed as a scoped
	// problem: the counts above are not an all-clear, and the rows of other runs are never printed
	// here as this run's debt or its proof of completion.
	switch {
	case len(gaps.RunProblems) > 0:
		res.RunProblem = strings.Join(gaps.RunProblems, "; ")
	case gaps.RunMissing:
		res.RunProblem = "no row in " + rel + " carries run \"" + run + "\": tsp plan gaps --all shows every row"
	}
	// The admitted base is checked here, once: the gate is the moment this run's report is
	// written, and a base that moved since admission means the evidence was validated on another
	// commit than the ref's current tip. Fail open in every unknown — no record, an unresolvable
	// ref — so a session on a detached HEAD or with no admit under this cache stays silent.
	if rec, ok := base.Load(root); ok {
		if cur, ok := base.Resolve(d.Git, root, rec.Ref); ok && cur != rec.SHA {
			res.Drift = fmt.Sprintf("tsp: base drift: %s advanced from %s to %s since the plan was admitted: the evidence was validated on %s, not on the current tip", rec.Ref, rec.SHA, cur, rec.SHA)
			entry.BaseDrift = true
		}
	}
	switch {
	case gaps.Any():
		res.Reason = BuildAuditReason(rel, gaps.Report())
	case res.Micro:
		res.Reason = BuildMicroCompleteReason(rel)
	default:
		res.Reason = BuildCompleteReason(rel)
	}
	return res
}

func readPlan(d Deps, path string) (string, error) {
	if d.ReadPlan != nil {
		return d.ReadPlan(path)
	}
	body, err := os.ReadFile(path)
	return string(body), err
}
