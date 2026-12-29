package findings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/arch"
	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/check"
	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/gate"
	"github.com/alesierraalta/tsp/internal/plan"
	"github.com/alesierraalta/tsp/internal/quality"
)

// MaxRounds is how many TSP rounds one loop runs before it hands the decision to the user.
const MaxRounds = 5

// The loop's answers. A host reads them from `tsp findings next --json`.
const (
	NextFix   = "fix"
	NextTSP   = "tsp"
	NextDone  = "done"
	NextStop  = "stop"
	NextError = "error"
)

const userDecides = " — the loop needs the user's decision"

var errMoved = errors.New("the TSP loop moved while it was judged: run next again")

// Loop is the TSP loop on one branch: the rounds TSP ran, and what the last answer owed. It lives in the branch's
// registry, so whether a finding was already fixed is read from there and never from a conversation's memory.
type Loop struct {
	Rounds []Round `json:"rounds"`
	// Next is the last answer next gave.
	Next string `json:"next,omitempty"`
	// Pending is the commit the next round's tests are judged against, set when next answers tsp: a round after a
	// fix attacks the code that fix left.
	Pending string `json:"pending,omitempty"`
	// FixTree is the working tree when the last fix answer was given, Unsettled what that answer listed, and
	// NoProgress how many fixes in a row since then left exactly the same items unsettled.
	FixTree    string   `json:"fix_tree,omitempty"`
	Unsettled  []string `json:"unsettled,omitempty"`
	NoProgress int      `json:"no_progress,omitempty"`
	// StartedFailing counts, per test that is not a finding, its failures that came after it was seen passing (the
	// first failure counts one), and Recovered marks the tests seen passing since: two means a fix made the test
	// pass and a later one broke it again.
	StartedFailing map[string]int  `json:"started_failing,omitempty"`
	Recovered      map[string]bool `json:"recovered,omitempty"`
	// SecondPass records that the one-time second pass over unchanged code after round 1 was asked for: once set,
	// the loop never asks for it again.
	SecondPass bool `json:"second_pass,omitempty"`
	// Closed is set by done and stop. Final is the answer that closed the loop, repeated while the tree is the one
	// it judged; the next record over another tree opens a new loop.
	Closed bool    `json:"closed,omitempty"`
	Final  *Answer `json:"final,omitempty"`
}

// Round is one TSP pass of the loop.
type Round struct {
	N int `json:"n"`
	// Base is the code the round's tests were judged against: HEAD's commit for round 1, the pending tree later.
	Base string `json:"base"`
	// End is the code the round attacked: the commit round one was first recorded on, the pending commit for a later
	// round. A later record never moves it, because next compares the current source with it: source committed
	// after it, a later round's own commit included, is source no round has attacked yet.
	End string   `json:"end"`
	New []string `json:"new"`
	// Suites are every suite a record of this round ran: next reruns all of them.
	Suites []string `json:"suites,omitempty"`
	// RanNoTest says the last review saw none of the round's suites run a test, in a repository that has tests: a
	// round that ran nothing covers nothing.
	RanNoTest bool `json:"ran_no_test,omitempty"`
	// Uncollected names the changed inputs no recorded suite reached: the round judged around them.
	Uncollected []string  `json:"uncollected,omitempty"`
	At          time.Time `json:"recorded_at"`
	// Witnessed says a record of this round recorded a witness, new or known. LeftIgnored names the changed tests
	// git ignores, which are never one.
	Witnessed   bool     `json:"witnessed,omitempty"`
	LeftIgnored []string `json:"left_ignored,omitempty"`
	// Coverage stores the git mode and object ids of production paths differing between the
	// branch's merge-base and the recorded commit. Optional so older binaries ignore it and
	// older registries without it answer unknown.
	Coverage *CoverageRecord `json:"coverage,omitempty"`
}

// CoverageEntry records one production path's git mode and object id at merge-base and at the
// recorded commit. An empty mode/oid means the path did not exist on that side.
type CoverageEntry struct {
	BaseMode string `json:"base_mode,omitempty"`
	BaseOID  string `json:"base_oid,omitempty"`
	HeadMode string `json:"head_mode,omitempty"`
	HeadOID  string `json:"head_oid,omitempty"`
}

// CoverageRecord holds the plumbing entries captured for a recorded round.
type CoverageRecord struct {
	BaseRef   string                   `json:"base_ref,omitempty"`
	MergeBase string                   `json:"merge_base,omitempty"`
	Entries   map[string]CoverageEntry `json:"entries"`
	// Scoped marks a round whose covered scope is narrower than the full branch diff.
	Scoped bool `json:"scoped,omitempty"`
}

// Answer is what the loop owes now, as next prints it.
type Answer struct {
	Next      string       `json:"next"`
	Round     int          `json:"round"`
	MaxRounds int          `json:"max_rounds"`
	Reason    string       `json:"reason"`
	Review    string       `json:"review"`
	Items     []Item       `json:"items"`
	Scope     *Scope       `json:"scope"`
	Rounds    []RoundCount `json:"rounds"`
	// Message is the instruction for the agent on fix and tsp, and the summary for the user otherwise.
	Message string `json:"message"`
	// Notes say what the answer did not hold against: the gates that could not measure.
	Notes []string `json:"notes"`
	// Tree is the working tree this answer judged, as a git tree id: the same tree and the same fix answer twice
	// means nothing changed in between.
	Tree string `json:"tree"`
	// Lines are the review's line for every finding, so a host can show the whole review beside the verdict.
	Lines []string `json:"lines"`
	// Classes are the defect classes this repository has been bitten by before, so the loop can say that this one
	// already bit here. It is knowledge about the repository, never evidence about this branch.
	Classes []ClassUse `json:"classes,omitempty"`
}

// Item is one thing a fix has to settle.
type Item struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Suite  string `json:"suite,omitempty"`
	File   string `json:"file"`
	Test   string `json:"test"`
	Detail string `json:"detail"`
}

// Scope is the change the next round attacks: the source that differs between the last round's end and base.
type Scope struct {
	Since string   `json:"since"`
	Base  string   `json:"base"`
	Paths []string `json:"paths"`
}

// RoundCount names the findings each round recorded first.
type RoundCount struct {
	N   int      `json:"n"`
	New []string `json:"new"`
}

func open(l *Loop) bool { return l != nil && !l.Closed && len(l.Rounds) > 0 }

// roundBase retains the attacked base even when a duplicate record follows a terminal answer. A round without one is
// pinned to the commit its record judges, so work committed between records never silently becomes its base.
func roundBase(l *Loop, pin string) string {
	switch {
	case l == nil || len(l.Rounds) == 0:
		return pin
	case l.Pending != "":
		return l.Pending
	}
	return l.Rounds[len(l.Rounds)-1].Base
}

// alive is the loop a record or a next can still follow. Every commit it holds must still be in the repository, and
// a closed loop is no exception: without them a later record cannot judge the round it would continue, so it has to
// start a new loop instead of failing against a missing base.
func alive(top string, l *Loop) (*Loop, bool) {
	if l == nil {
		return l, true
	}
	gone := func() (*Loop, bool) {
		closed := *l
		closed.Closed = true
		return &closed, false
	}
	held := []string{l.Pending}
	for _, round := range l.Rounds {
		held = append(held, round.Base, round.End)
	}
	for _, object := range held {
		switch {
		case object == "", object == "HEAD":
			continue
		case lapsed(top, object):
			return gone()
		}
	}
	return l, true
}

// lapsed reports whether a recorded revision is no longer readable. The loop judges commits, so a round is gone when
// the repository no longer holds its commit: an amended, rebased or pruned round cannot be judged again.
func lapsed(top, object string) bool {
	kind, e := gitIn(top, nil, "cat-file", "-t", object)
	return e != nil || kind != "commit"
}

// withSuite adds the suite a record ran to the ones its round already holds.
func withSuite(suites []string, suite string) []string {
	if suite == "" || slices.Contains(suites, suite) {
		return suites
	}
	return append(suites, suite)
}

// advance books the round a record belongs to: a new loop when none is open, the round a tsp answer opened, or
// the round already open, whose end stays where its first record put it so a later fix is never hidden from next.
// The round's base is the commit it was judged from, so the change it owns is exactly the commit it recorded.
func advance(l *Loop, base, end, suite string, created, uncollected []string) *Loop {
	now := time.Now().UTC()
	if !open(l) {
		return &Loop{Rounds: []Round{{N: 1, Base: base, End: end, New: created, Suites: withSuite(nil, suite), Uncollected: uncollected, At: now}}}
	}
	if l.Pending != "" {
		l.Rounds = append(l.Rounds, Round{N: len(l.Rounds) + 1, Base: l.Pending, End: l.Pending, New: created, Suites: withSuite(nil, suite), Uncollected: uncollected, At: now})
		l.Pending = ""
		return l
	}
	last := &l.Rounds[len(l.Rounds)-1]
	last.New = append(last.New, created...)
	last.Suites = withSuite(last.Suites, suite)
	last.Uncollected = uncollected
	return l
}

// gitIn runs git in dir with extra environment and returns its standard output alone.
func gitIn(dir string, env []string, args ...string) (string, error) {
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), env...)
	var stderr strings.Builder
	c.Stderr = &stderr
	b, e := c.Output()
	if e != nil {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(stderr.String()))
	}
	if strings.ContainsRune(string(b), 0) {
		return string(b), nil
	}
	return strings.TrimSpace(string(b)), nil
}

// head is the commit the loop judges: a round is the change a commit made, never a working tree behind it.
func head(top string) (string, error) { return gitIn(top, nil, "rev-parse", "HEAD") }

// ignoredPlanPath returns TSP's resolved repository-relative plan path when it is safe to ignore in
// dirtyTree: a regular Markdown file (.md or .markdown, case-insensitive) that is neither production
// source nor a test file. A gitignored, uncommitted .tpp.json declaring a Markdown plan is accepted
// on purpose: a local declaration is legitimate and a Markdown document is not code.
func ignoredPlanPath(top string) (string, error) {
	p, err := plan.ResolvePath(top, nil)
	if err != nil {
		return "", err
	}
	p = path.Clean(filepath.ToSlash(p))
	if !plannable(p) {
		return "", nil
	}
	info, err := os.Lstat(filepath.Join(top, filepath.FromSlash(p)))
	if err != nil || !info.Mode().IsRegular() {
		return "", nil
	}
	return p, nil
}

// plannable is a Markdown document that is neither production source nor a test file.
func plannable(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	return (ext == ".md" || ext == ".markdown") && !gate.IsProductionSource(p) && !bench.IsTestAreaFile(p)
}

// resolvedInRepo is where the file at the repository path p really lives, or "" when that is outside the repository.
func resolvedInRepo(top, p string) string {
	root, rootErr := filepath.EvalSymlinks(top)
	real, err := filepath.EvalSymlinks(filepath.Join(top, filepath.FromSlash(p)))
	if rootErr != nil || err != nil {
		return ""
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

// isPlanIgnoredStatus allows only an untracked or modified (including staged add/modify) plan file.
func isPlanIgnoredStatus(status string) bool {
	switch status {
	case "??", " M", "M ", "MM", "A ", "AM":
		return true
	default:
		return false
	}
}

// dirtyTree reports whether the working tree holds anything a commit would not show, ignoring only
// TSP's own resolved plan path when it is untracked or modified.
func dirtyTree(top string) (bool, error) {
	out, e := gitIn(top, nil, "status", "--porcelain", "-z", "-uall")
	if e != nil {
		return false, e
	}
	if out == "" {
		return false, nil
	}
	ignore, e := ignoredPlanPath(top)
	if e != nil {
		return false, e
	}
	// A plan reached through a symlinked directory shows in git under the file's own path.
	real := ""
	if ignore != "" {
		real = resolvedInRepo(top, ignore)
		if !plannable(real) {
			real = ""
		}
	}
	for _, entry := range strings.Split(out, "\x00") {
		if entry == "" {
			continue
		}
		if len(entry) < 4 {
			return true, nil
		}
		status, p := entry[:2], entry[3:]
		if status[0] == 'R' || status[0] == 'C' {
			return true, nil
		}
		if ignore != "" && (p == ignore || p == real) && isPlanIgnoredStatus(status) {
			continue
		}
		return true, nil
	}
	return false, nil
}

// errDirtyNext refuses to judge a working tree the loop cannot name.
var errDirtyNext = errors.New("the working tree has uncommitted changes: commit the fix, then run `tsp findings next`")

// errDirtyRecord refuses to record a working tree the loop cannot name.
var errDirtyRecord = errors.New("the working tree has uncommitted changes: commit them, then record, so the loop judges a commit")

// changedSource names the production source that differs between two trees, as `tsp check` counts it.
func changedSource(top, from, to string) ([]string, error) {
	if from == to {
		return nil, nil
	}
	out, e := gitIn(top, nil, "diff", "--name-only", "-z", "--no-renames", from, to, "--")
	if e != nil {
		return nil, e
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" && gate.IsProductionSource(p) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// sameLoop compares two loops as the registry stores them.
func sameLoop(a, b *Loop) bool {
	x, ex := json.Marshal(a)
	y, ey := json.Marshal(b)
	return ex == nil && ey == nil && bytes.Equal(x, y)
}

// Next answers what the TSP loop on this branch owes now: fix what is unsettled, run a round over the source the
// last fix changed, stop and hand the decision to the user, or nothing more because the loop converged.
// nextJudgedHook is the seam a test uses to move HEAD while next judges its round.
var nextJudgedHook func(top string)

func Next(dir string, timeout time.Duration) (Answer, int) {
	r, path, top, e := load(dir)
	if e != nil {
		return failed(e)
	}
	if _, ok := alive(top, r.Loop); !ok {
		return failed(errors.New("the TSP loop's recorded commits are gone from this repository (amended, rebased, or pruned): run the TSP flow, then `tsp findings record` to start a new loop"))
	}
	noRound := fmt.Errorf("no TSP round is open on %s: run the TSP flow, then `tsp findings record`", r.Branch)
	if r.Loop == nil || len(r.Loop.Rounds) == 0 {
		return failed(noRound)
	}
	if dirty, e := dirtyTree(top); e != nil {
		return failed(e)
	} else if dirty {
		return failed(errDirtyNext)
	}
	snap, e := head(top)
	if e != nil {
		return failed(e)
	}
	diffGit := "git --literal-pathspecs diff"
	changed, e := changedSource(top, r.Loop.Rounds[len(r.Loop.Rounds)-1].End, snap)
	if e != nil {
		return failed(e)
	}
	changed = remoteHeldOwedPathsWith(context.Background(), top, r.Branch, snap, changed, gitCov)
	// A round is open at the commit its record judged: until a new commit lands there is nothing new to attack.
	keep := r.Loop.Pending != "" && r.Loop.Pending == snap
	secondPass, explicitSecondPass, _ := feature.ExplicitReadOnly(feature.SecondPassID)
	secondPassFor := func(records []Finding) bool {
		if explicitSecondPass {
			return secondPass
		}
		return isLargeChange(top, snap, records)
	}
	var a Answer
	var notes []string
	if n := len(r.Loop.Rounds); n > 0 {
		if missed := r.Loop.Rounds[n-1].Uncollected; len(missed) > 0 {
			notes = append(notes, "not measured: no recorded suite collected "+strings.Join(missed, ", "))
		}
	}
	var settled []byte
	suites := make([]string, 0, len(r.Loop.Rounds))
	for _, round := range r.Loop.Rounds {
		suites = append(suites, round.Suites...)
	}
	j, e := reviewAll(dir, timeout, suites, func(latest *registry, runs map[string]suiteRun, j judged) error {
		if !sameLoop(latest.Loop, r.Loop) {
			return errMoved
		}
		if nextJudgedHook != nil {
			nextJudgedHook(top)
		}
		if e := unchanged(top, snap); e != nil {
			return e
		}
		var items []Item
		latest.Loop.Closed = false
		var settleNotes []string
		items, settleNotes = settle(latest, runs, top)
		if n := len(latest.Loop.Rounds); n > 0 {
			last := &latest.Loop.Rounds[n-1]
			last.RanNoTest = emptyRound(*last, runs, top)
			if missed := latest.Loop.Rounds[n-1].Uncollected; len(missed) > 0 {
				// A round whose suite could not collect every input judged around what it could not reach.
				file, reason := missed[0], ""
				if i := strings.Index(file, ": "); i >= 0 {
					file, reason = file[:i], file[i+2:]
				}
				items = append(items, Item{Status: "unjudged", File: file, Detail: "the changed inputs were not judged (" + reason + ")"})
			}
		}
		notes = append(notes, settleNotes...)
		a = decide(latest, items, notes, snap, changed, keep, secondPassFor(latest.Findings), nil, diffGit, top)
		conclude(latest.Loop, &a, j)
		settled, _ = json.Marshal(latest.Loop)
		return nil
	})
	if e != nil {
		return failed(e)
	}
	if a.Next == "" {
		// Nothing is unsettled and the last round attacked this very code: the gates over the loop's whole change
		// decide whether it converged. They run outside the registry's lock, because they run work of their own.
		g := runGates(top, r.Branch, r.Loop.Rounds[0].Base, snap)
		e = saveAmended(dir, path, func(latest *registry) error {
			if now, _ := json.Marshal(latest.Loop); !bytes.Equal(now, settled) {
				return errMoved
			}
			if e := unchanged(top, snap); e != nil {
				return e
			}
			a = decide(latest, g.items, append(notes, g.notes...), snap, changed, keep, secondPassFor(latest.Findings), &g, diffGit, top)
			conclude(latest.Loop, &a, j)
			return nil
		})
		if e != nil {
			return failed(e)
		}
	}
	planNotes, stalePlan := followPlan(top, j.records)
	if a.Next == NextDone && !stalePlan && !slices.ContainsFunc(a.Notes, unmeasured) {
		planNotes = append(planNotes, "nothing is owed")
	}
	for _, note := range planNotes {
		a.Notes = append(a.Notes, note)
		a.Message += "\n" + note
	}
	if classes, e := ClassMemory(dir); e == nil {
		a.Classes = classes
	}
	return a, exitOf(a.Next)
}

func unmeasured(note string) bool { return strings.HasPrefix(note, "not measured:") }

var errChanged = errors.New("the commit changed while next judged it: run next again")

// unchanged refuses to answer for a commit that moved while next judged it: a suite, a commit or a person changed
// what the answer would be about, so the answer would describe code that no longer exists.
func unchanged(top, snap string) error {
	now, e := head(top)
	if e != nil {
		return e
	}
	if now != snap {
		return errChanged
	}
	dirty, e := dirtyTree(top)
	if e != nil {
		return e
	}
	if dirty {
		return errChanged
	}
	return nil
}

// conclude stamps the review an answer was judged with, and keeps a terminal answer so asking again over the same
// tree repeats it.
func conclude(l *Loop, a *Answer, j judged) {
	a.Review, a.Lines = j.summary, reviewLines(j.lines)
	if a.Next == NextDone || a.Next == NextStop {
		final := *a
		l.Final = &final
	}
}

// reviewLines splits a review's per-finding text into its lines.
func reviewLines(s string) []string {
	lines := []string{}
	for _, line := range strings.Split(s, "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// endedOn reports a closed loop whose end judged this very tree: a record over it attacks nothing new, so the loop
// stays closed and its end stands.
func endedOn(l *Loop, tree string) bool {
	return l != nil && l.Closed && l.Final != nil && l.Final.Tree == tree
}

// failingTests names the tests a run saw fail, outside the given witnesses.
func failingTests(run suiteRun, witnesses map[string]bool) []string {
	failing := []string{}
	for name, passed := range run.tests {
		if !passed && !witnesses[name] {
			failing = append(failing, name)
		}
	}
	sort.Strings(failing)
	return failing
}

// ranClean reports a run that exited cleanly with no failing test, a suite with no test at all included: nothing
// in it is broken, even when it gave no per-test report. A run with no test proves nothing passes either, so settle
// names it as not measured.
func ranClean(run suiteRun) bool { return run.code == 0 && len(failingTests(run, nil)) == 0 }

// suiteDetail says what a suite the loop cannot use owes, with the cause when the run was refused before it named
// anything: the refusal is the only statement of why nothing it holds can be judged (#660 item 3).
func suiteDetail(run suiteRun) string {
	detail := fmt.Sprintf("did not run test by test (exit %d)", run.code)
	if run.cause != "" {
		return detail + ": " + run.cause
	}
	return detail
}

// ranNoTest reports a run that gave no outcome for any test of its own: its only entry, if any, is the whole suite's.
func ranNoTest(run suiteRun) bool {
	for name := range run.tests {
		if name != "suite" {
			return false
		}
	}
	return true
}

// emptyRound reports a round whose every suite exited cleanly without running a test although the repository has
// some, such as one narrowed by a pattern nothing matches. A repository with no test yet has nothing to run.
func emptyRound(round Round, runs map[string]suiteRun, top string) bool {
	if len(round.Suites) == 0 {
		return false
	}
	for _, suite := range round.Suites {
		if run, ok := runs[suite]; !ok || run.code != 0 || !ranNoTest(run) {
			return false
		}
	}
	files, e := gitIn(top, nil, "ls-files", "-z")
	return e == nil && slices.ContainsFunc(strings.Split(files, "\x00"), func(rel string) bool {
		return rel != "" && bench.IsTestFileIn(top, rel)
	})
}

// settle lists what a fix still owes: the findings not yet fixed or closed by a verdict, every suite that did not run
// test by test, and every test in the suites the loop ran that fails and is not a finding of that suite. A failure
// older than the loop counts too, because the loop cannot tell it from one the change caused. While a round is
// pending its tests are witnesses nobody has recorded yet, so failures are read again once the round is recorded.
// The notes name the witnesses the user kept failing with wontfix, so the end never reads as every test passing.
func settle(r *registry, runs map[string]suiteRun, top string) ([]Item, []string) {
	items := unsettled(r.Findings, top)
	witnesses, notes := witnessSet(r.Findings, runs, top)
	suiteItems, suiteNotes := settleSuites(r.Loop, runs, witnesses)
	items, suiteItems, settledNotes := settledElsewhere(r.Findings, runs, witnesses, items, suiteItems)
	notes = append(notes, settledNotes...)
	return append(items, suiteItems...), append(notes, suiteNotes...)
}

// settledElsewhere stops counting a finding its own suite could not judge when the same witness (file, test and
// body) was fixed or rejected under another suite in this review. A suite that never finished and owes nothing
// else stops counting with it.
func settledElsewhere(findings []Finding, runs map[string]suiteRun, witnesses map[string]map[string]bool, items, suiteItems []Item) ([]Item, []Item, []string) {
	var notes []string
	settled, held := map[string]bool{}, map[string]bool{}
	for _, f := range findings {
		if f.Status != "unknown" {
			continue
		}
		run := runs[f.Suite]
		passed, ran := run.tests[f.Test]
		twin := slices.IndexFunc(findings, func(o Finding) bool {
			// A failure this suite did report disagrees with a pass, but not with a verdict that rejects the test.
			fixed := o.Status == "fixed" && o.Fingerprint == f.Fingerprint && (!ran || passed)
			rejected := o.Status == "rejected" && verdictBody(o) == f.Fingerprint
			return f.Fingerprint != "" && o.File == f.File && o.Test == f.Test && (fixed || rejected)
		})
		if twin < 0 {
			held[f.Suite] = true
			continue
		}
		settled[f.ID] = true
		notes = append(notes, fmt.Sprintf("not measured: %s %s %s is settled by %s; its own suite `%s` %s",
			f.ID, f.File, f.Test, findings[twin].ID, f.Suite, suiteDetail(run)))
	}
	items = slices.DeleteFunc(items, func(it Item) bool { return settled[it.ID] })
	suiteItems = slices.DeleteFunc(suiteItems, func(it Item) bool {
		if it.Status != "suite" || held[it.Test] {
			return false
		}
		// A negative exit is a run that was cut short or never started: it reported no failure a fix could take.
		run := runs[it.Test]
		unfinished := run.code < 0 && !slices.ContainsFunc(failingTests(run, witnesses[suiteKey(it.Test)]), func(name string) bool { return name != "suite" })
		return unfinished && slices.ContainsFunc(findings, func(f Finding) bool { return f.Suite == it.Test && settled[f.ID] })
	})
	return items, suiteItems, notes
}

// witnessSet names the tests settle never reports as unrelated failures: every finding's own test, and a rejected
// one's while its test is still there. It also writes the note a witness the user kept failing with wontfix leaves, so
// the end never reads as every test passing.
func witnessSet(findings []Finding, runs map[string]suiteRun, top string) (map[string]map[string]bool, []string) {
	witnesses := map[string]map[string]bool{}
	var notes []string
	for _, f := range findings {
		key := suiteKey(f.Suite)
		if witnesses[key] == nil {
			witnesses[key] = map[string]bool{}
		}
		if f.Status != "rejected" {
			witnesses[key][f.Test] = true
		} else if file, _, _ := relocate(top, f, verdictBody(f)); file != "" {
			// Its explicit removal item already holds the loop; do not also call it an unrelated failure.
			witnesses[key][f.Test] = true
			coverSubtests(witnesses[key], f.Test, key, runs)
		}
		coverParents(witnesses[key], f.Test, key, runs)
		if note, ok := wontfixNote(f, runs[f.Suite]); ok {
			notes = append(notes, note)
		}
	}
	return witnesses, notes
}

// coverSubtests adds the subtests of a rejected test: removing it removes them.
func coverSubtests(witnesses map[string]bool, test, key string, runs map[string]suiteRun) {
	for _, run := range runs {
		for name := range run.tests {
			if suiteKey(run.suite) == key && strings.HasPrefix(name, test+"/") {
				witnesses[name] = true
			}
		}
	}
}

// coverParents adds the parents of a finding that still fails: they fail because of it. Once it passes, a parent
// that keeps failing is nobody's finding and is listed.
func coverParents(witnesses map[string]bool, test, key string, runs map[string]suiteRun) {
	for _, run := range runs {
		if passed, ran := run.tests[test]; !ran || passed || suiteKey(run.suite) != key {
			continue
		}
		for name := range run.tests {
			if strings.HasPrefix(test, name+"/") {
				witnesses[name] = true
			}
		}
	}
}

// wontfixNote names a witness the user kept failing with wontfix, with the reason they gave.
func wontfixNote(f Finding, run suiteRun) (string, bool) {
	passed, ran := run.tests[f.Test]
	if f.Status != "wontfix" || !ran || passed || f.Verdict == nil {
		return "", false
	}
	return fmt.Sprintf("kept failing by the user's wontfix: %s %s %s — %s", f.ID, f.File, f.Test, f.Verdict.Reason), true
}

// settleSuites lists what the suites the loop ran still owe: the ones that did not run test by test, and the failures
// that are nobody's finding. It marks the tests seen passing again for the loop's stop rules.
func settleSuites(l *Loop, runs map[string]suiteRun, witnesses map[string]map[string]bool) ([]Item, []string) {
	var items []Item
	var notes []string
	for _, suite := range sortedSuites(runs) {
		run := runs[suite]
		if run.failed && !ranClean(run) {
			items = append(items, Item{Status: "suite", Test: run.suite, Detail: suiteDetail(run)})
			continue
		}
		markRecovered(l, suite, run)
		if ranNoTest(run) {
			notes = append(notes, fmt.Sprintf("not measured: `%s` ran no test", run.suite))
		}
		for _, name := range failingTests(run, witnesses[suiteKey(run.suite)]) {
			items = append(items, Item{Status: "failing", Suite: run.suite, Test: name, Detail: "fails now and is not one of the loop's findings"})
		}
	}
	return items, notes
}

// sortedSuites orders the suites a review ran, so two runs over the same registry report them in the same order.
func sortedSuites(runs map[string]suiteRun) []string {
	suites := make([]string, 0, len(runs))
	for suite := range runs {
		suites = append(suites, suite)
	}
	sort.Strings(suites)
	return suites
}

// markRecovered marks the tests the loop saw fail before and pass now.
func markRecovered(l *Loop, suite string, run suiteRun) {
	for name, passed := range run.tests {
		if key := itemKey(Item{Status: "failing", Suite: suite, Test: name}); passed && l.StartedFailing[key] > 0 {
			if l.Recovered == nil {
				l.Recovered = map[string]bool{}
			}
			l.Recovered[key] = true
		}
	}
}

// witnessUnrecorded reports a failing test that lives in a file changed after the commit the round was recorded on:
// that is the round's own witness, written but not recorded yet, so a fix is not asked for it. A test whose file the

// rejectedDetail says what a rejected finding whose test is still in the suite owes: its removal.
func rejectedDetail(f Finding) string {
	if f.Verdict == nil || f.Verdict.Reason == "" {
		return "rejected by the user: remove this test"
	}
	return "rejected by the user (" + f.Verdict.Reason + "): remove this test"
}

// verdictBody is the body a rejected witness must still have to be suppressed as the loop's own finding.
func verdictBody(f Finding) string {
	if f.Verdict == nil {
		return ""
	}
	return f.Verdict.Fingerprint
}

// unsettled lists the findings a fix still owes: any status but fixed or a verdict, and a rejected finding whose test
// is still in the suite, since rejecting an invented test ends with removing it.
func unsettled(fs []Finding, top string) []Item {
	items := []Item{}
	for _, f := range fs {
		switch f.Status {
		case "fixed", "wontfix":
			continue
		case "rejected":
			// Rejecting an invented witness ends with removing its test: while it is still in the suite, the removal is
			// owed; once it is gone, the user's verdict settles the finding.
			if file, _, _ := relocate(top, f, verdictBody(f)); file != "" {
				items = append(items, Item{ID: f.ID, Status: f.Status, File: file, Test: f.Test, Detail: rejectedDetail(f)})
			}
			continue
		case "":
			f.Status = "open"
		}
		items = append(items, Item{ID: f.ID, Status: f.Status, File: f.File, Test: f.Test, Detail: f.Promise})
	}
	return items
}

// gateReport is what the gates over the loop's whole change found, and what they could not measure.
type gateReport struct {
	items []Item
	notes []string
}

// runGates holds the loop's whole change, from round 1's base to the current tree, to the repository's own
// standards: the test the check owes changed source, the complexity and duplication the quality probe measures,
// and the import edges the architecture declaration refuses. A gate that cannot measure is named, never passed.
func runGates(top, branch, base, snap string) gateReport {
	var g gateReport
	notMeasured := func(gate string, e error) {
		g.notes = append(g.notes, fmt.Sprintf("not measured: %s: %v", gate, e))
	}
	paths, e := changedSource(top, base, snap)
	if e == nil {
		paths = remoteHeldOwedPathsWith(context.Background(), top, branch, snap, paths, gitCov)
	}
	switch {
	case e != nil:
		notMeasured("tsp check", e)
	case len(paths) > 0:
		res := check.Run(top, check.Deps{Paths: paths, Since: base})
		switch res.Exit {
		case 0:
		case 1:
			g.items = append(g.items, Item{Status: "check", Detail: check.DebtLine(res.Text)})
		default:
			notMeasured("tsp check", errors.New(strings.TrimSpace(res.Reason+" "+check.DebtLine(res.Text))))
		}
	}
	if q, e := quality.Run(context.Background(), quality.Options{Cwd: top, Base: base}); e != nil {
		notMeasured("probe quality", e)
	} else {
		for _, f := range q.Findings {
			g.items = append(g.items, Item{Status: "quality", File: f.File, Detail: fmt.Sprintf("line %d: %s", f.Line, f.Message)})
		}
	}
	if r, e := arch.Run(context.Background(), arch.Options{Cwd: top, Base: base}); e != nil {
		// A project with no rules file never asked for this check.
		if _, missing := os.Lstat(filepath.Join(top, arch.RulesName)); !errors.Is(missing, fs.ErrNotExist) {
			notMeasured("probe arch", e)
		}
	} else {
		for _, f := range r.Findings {
			g.items = append(g.items, Item{Status: "arch", File: f.File, Detail: fmt.Sprintf("line %d: %s", f.Line, f.Message)})
		}
	}
	return g
}

// decide picks the answer and books it in the registry's loop. With nothing unsettled and nothing changed since the
// last round it answers nothing until the gates have run (gates is nil): only they can call the loop converged.
func decide(r *registry, items []Item, notes []string, snap string, changed []string, keep, secondPass bool, gates *gateReport, diffGit, top string) Answer {
	l := r.Loop
	a := Answer{Round: len(l.Rounds), MaxRounds: MaxRounds, Items: items, Rounds: counts(l), Notes: append([]string{}, notes...), Tree: snap}
	if a.Items == nil {
		// `items` is a list in the JSON contract: a converged round carries [] and never null.
		a.Items = []Item{}
	}
	witnesses := openWitnesses(r.Findings)
	if l.SecondPass && len(l.Rounds) == 1 && l.Pending != "" && (!secondPass || len(changed) > 0) {
		l.Pending = ""
	}
	switch {
	case wantSecondPass(l, items, witnesses, changed, secondPass):
		if !l.SecondPass || l.Pending == "" {
			l.Pending = snap
		}
		l.SecondPass = true
		l.FixTree, l.Unsettled, l.NoProgress = "", nil, 0
		a.Next, a.Round = NextTSP, a.Round+1
		a.Reason = fmt.Sprintf("round %d of %d — second pass over code round 1 did not change", a.Round, MaxRounds)
		a.Message = fmt.Sprintf("round %d of %d of the TSP loop: %s\nThen run `tsp findings record` and `tsp findings next`.",
			a.Round, MaxRounds, secondPassPrompt(witnesses, a.Notes)+unnamedSources(top, snap, r.Findings)) + noteLines(a.Notes)
	case len(items) > 0:
		a = settleOrStop(r, a, snap)
	case len(changed) > 0 && a.Round >= MaxRounds:
		a.Next, l.Closed = NextStop, true
		a.Reason = fmt.Sprintf("%d rounds reached: %s changed after round %d and no round has attacked that change", MaxRounds, strings.Join(changed, ", "), a.Round)
		a.Message = a.Reason + userDecides + noteLines(a.Notes)
	case len(changed) > 0:
		if !keep {
			l.Pending = snap
		}
		l.FixTree, l.Unsettled, l.NoProgress = "", nil, 0
		since := l.Rounds[len(l.Rounds)-1].End
		a.Next, a.Round = NextTSP, a.Round+1
		a.Scope = &Scope{Since: since, Base: l.Pending, Paths: changed}
		a.Reason = fmt.Sprintf("round %d of %d — the last fix changed %s: %s", a.Round, MaxRounds, plural(len(changed), "source file"), strings.Join(changed, ", "))
		a.Message = fmt.Sprintf("round %d of %d of the TSP loop: the last fix changed %s. Attack that change and everything it affects (`%s %s %s -- %s`); do not re-attack code it did not touch. Then run `tsp findings record` and `tsp findings next`.",
			a.Round, MaxRounds, strings.Join(changed, ", "), diffGit, since, l.Pending, quoted(changed)) + noteLines(a.Notes)
	case gates == nil:
		return Answer{}
	default:
		a.Next, l.Closed = NextDone, true
		fixed, rejected, wontfix, closedLines := tally(r.Findings, l)
		a.Reason = fmt.Sprintf("converged after %s: %d fixed, %d rejected, %d wontfix", plural(a.Round, "round"), fixed, rejected, wontfix)
		a.Message = a.Reason + closedLines + noteLines(a.Notes)
	}
	l.Next = a.Next
	return a
}

// wantSecondPass reports whether the loop owes its one-time second pass over unchanged code after round 1.
// Before it is asked (and when no open witness remains), any suite that did not run test by test or owed item with
// no open finding (such as removing a rejected test) is settled first.
// Once asked, it stays owed until a round is recorded, production source changes, or the feature is disabled.
func wantSecondPass(l *Loop, items []Item, witnesses, changed []string, enabled bool) bool {
	if !enabled || len(l.Rounds) != 1 || len(l.Rounds) >= MaxRounds || len(changed) > 0 || hasItemStatus(items, "suite") {
		return false
	}
	if len(witnesses) == 0 && hasItemStatus(items, "rejected") {
		return false
	}
	if l.SecondPass {
		return l.Pending != ""
	}
	return len(witnesses) > 0 || len(items) == 0
}

func hasItemStatus(items []Item, status string) bool {
	return slices.ContainsFunc(items, func(it Item) bool { return it.Status == status })
}

func secondPassPrompt(witnesses, notes []string) string {
	if len(witnesses) == 0 && slices.ContainsFunc(notes, func(n string) bool {
		return strings.HasPrefix(n, "kept failing by the user's wontfix:")
	}) {
		return "Earlier rounds of this task left no open defect witness (only wontfix test(s) noted below remain failing). " +
			"Keep those tests as they are and do not pin the same defects again: look for defects they do not cover. " +
			"Finding no new defect is a valid result."
	}
	return bench.RoundFollowup(witnesses)
}

// openWitnesses returns the distinct test names of findings failing on the unmodified code, in recorded order.
func openWitnesses(fs []Finding) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range fs {
		switch f.Status {
		case "", "open", "regressed":
			if f.Test != "" && !seen[f.Test] {
				seen[f.Test] = true
				out = append(out, f.Test)
			}
		}
	}
	return out
}

// settleOrStop answers fix, unless the fixes have stopped converging: a finding or a test they undid twice, or
// two fixes in a row that left exactly the same items unsettled. Asking again over the same tree is not a fix.
func settleOrStop(r *registry, a Answer, snap string) Answer {
	l := r.Loop
	keys := make([]string, 0, len(a.Items))
	for _, it := range a.Items {
		key := itemKey(it)
		keys = append(keys, key)
		if it.Status != "failing" {
			continue
		}
		if l.StartedFailing == nil {
			l.StartedFailing = map[string]int{}
		}
		// A test counts as failing again only after it was seen passing: an answer in between that found its suite
		// not building proves nothing about it.
		switch {
		case l.StartedFailing[key] == 0:
			l.StartedFailing[key] = 1
		case l.Recovered[key]:
			l.StartedFailing[key]++
			delete(l.Recovered, key)
		}
	}
	switch {
	case l.Next == NextFix && slices.Equal(keys, l.Unsettled) && snap != l.FixTree:
		l.NoProgress++
	case !slices.Equal(keys, l.Unsettled):
		l.NoProgress = 0
	}
	l.Unsettled, l.FixTree = keys, snap
	undone := ""
	for _, it := range a.Items {
		if f := findingByID(r.Findings, it.ID); f != nil && f.Status == "regressed" && f.Regressions >= 2 {
			undone = it.ID + " regressed twice"
		} else if it.Status == "failing" && l.StartedFailing[itemKey(it)] >= 2 {
			undone = it.Test + " failed again after a fix had made it pass"
		}
		if undone != "" {
			break
		}
	}
	switch {
	case undone != "":
		a.Next, l.Closed = NextStop, true
		a.Reason = undone + ": the fixes keep undoing each other"
	case l.NoProgress >= 2:
		a.Next, l.Closed = NextStop, true
		a.Reason = fmt.Sprintf("no progress: %s stayed unsettled after two fixes", plural(len(a.Items), "item"))
	default:
		a.Next = NextFix
		a.Reason = fmt.Sprintf("round %d of %d left %s unsettled", a.Round, MaxRounds, plural(len(a.Items), "item"))
		a.Message = itemLines(a.Items) + fixInstruction(a.Items) + noteLines(a.Notes)
		return a
	}
	a.Message = a.Reason + userDecides + "\n" + strings.TrimSuffix(itemLines(a.Items), "\n") + noteLines(a.Notes)
	return a
}

// fixInstruction says how to settle the items listed, naming only the kinds of item the list holds.
func fixInstruction(items []Item) string {
	var failing, suite, gated, rejected bool
	for _, it := range items {
		switch it.Status {
		case "rejected":
			rejected = true
		case "failing":
			failing = true
		case "suite":
			suite = true
		case "check", "quality", "arch":
			gated = true
		}
	}
	var b strings.Builder
	b.WriteString("settle each item: when the contract promises what its test asserts, fix the source; when it does not, record `tsp findings verdict F<n> rejected --reason \"<why>\"` and remove that test. Outside input that takes effect beyond the result of the call (a file outside its directory, shared state, a command, a query, a header, markup) is a defect without any promise, unless a document allows it.")
	if suite {
		b.WriteString(" A suite that did not run test by test is fixed first: nothing it holds can be judged until it does.")
	}
	if rejected {
		b.WriteString(" A rejected item is settled by removing its test: the user already decided the contract does not promise it.")
	}
	if failing {
		b.WriteString(" A failing test is not a finding, and the loop does not converge while it fails: fix the source that makes it fail. Never edit or remove that test; when it cannot pass otherwise, stop and say so, because that decision is the user's.")
	}
	if gated {
		b.WriteString(" A check, quality or arch item is fixed in the code or the tests it names.")
	}
	b.WriteString(" Never edit a witness test to make it pass, and never record wontfix, a check waiver or .no-testing-gate: those decisions are the user's. Then run `tsp findings next`.")
	return b.String()
}

// quoted joins paths for a POSIX shell command, each one quoted, so a name with spaces or shell syntax is one word
// and runs nothing.
func quoted(paths []string) string {
	words := make([]string, len(paths))
	for i, p := range paths {
		words[i] = "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
	}
	return strings.Join(words, " ")
}

// itemKey names an item across answers: a finding by its id and status, anything else by what it is about.
func itemKey(it Item) string {
	if it.ID != "" {
		return it.ID + ":" + it.Status
	}
	return it.Status + ":" + suiteKey(it.Suite) + ":" + it.File + ":" + it.Test
}

func findingByID(fs []Finding, id string) *Finding {
	for i := range fs {
		if id != "" && fs[i].ID == id {
			return &fs[i]
		}
	}
	return nil
}

func itemLines(items []Item) string {
	var b strings.Builder
	for _, it := range items {
		var fields []string
		for _, f := range []string{it.ID, it.Status, it.File, it.Test} {
			if f != "" {
				fields = append(fields, f)
			}
		}
		b.WriteString(strings.Join(fields, " "))
		if it.Detail != "" {
			fmt.Fprintf(&b, " — %s", it.Detail)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func noteLines(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return "\n" + strings.Join(notes, "\n")
}

func counts(l *Loop) []RoundCount {
	out := make([]RoundCount, 0, len(l.Rounds))
	for _, round := range l.Rounds {
		out = append(out, RoundCount{N: round.N, New: append([]string{}, round.New...)})
	}
	return out
}

// tally counts how this loop's findings ended and lists the ones a verdict closed, with the reason.
func tally(fs []Finding, l *Loop) (fixed, rejected, wontfix int, closedLines string) {
	mine := map[string]bool{}
	for _, round := range l.Rounds {
		for _, id := range round.New {
			mine[id] = true
		}
	}
	var b strings.Builder
	for _, f := range fs {
		if !mine[f.ID] {
			continue
		}
		switch f.Status {
		case "fixed":
			fixed++
		case "rejected", "wontfix":
			if f.Status == "rejected" {
				rejected++
			} else {
				wontfix++
			}
			fmt.Fprintf(&b, "\n%s %s %s %s", f.ID, f.Status, f.File, f.Test)
			if f.Verdict != nil && f.Verdict.Reason != "" {
				fmt.Fprintf(&b, " — %s", f.Verdict.Reason)
			}
		}
	}
	return fixed, rejected, wontfix, b.String()
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func exitOf(next string) int {
	switch next {
	case NextDone:
		return 0
	case NextFix, NextTSP:
		return 1
	case NextStop:
		return 3
	}
	return 2
}

func failed(e error) (Answer, int) {
	return Answer{Next: NextError, MaxRounds: MaxRounds, Reason: e.Error(), Items: []Item{}, Rounds: []RoundCount{}, Message: e.Error(), Notes: []string{}, Lines: []string{}}, 2
}

// Text is the answer for a reader: the verdict line, the review, then the items and what to do with them.
func (a Answer) Text() string {
	head, body := a.Reason, a.Message
	if a.Next != NextFix && a.Next != NextTSP {
		head, body, _ = strings.Cut(a.Message, "\n")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n", a.Next, head)
	if a.Review != "" {
		b.WriteString(a.Review + "\n")
	}
	if len(a.Classes) > 0 {
		b.WriteString("already bitten here: " + classList(a.Classes) + "\n")
	}
	if body != "" {
		b.WriteString(strings.TrimSuffix(body, "\n") + "\n")
	}
	return b.String()
}
