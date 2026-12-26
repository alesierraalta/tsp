// Package findings tracks defect witnesses outside the repository, per branch.
package findings

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/filelock"
	"github.com/alesierraalta/tsp/internal/hookcmd"
	"github.com/alesierraalta/tsp/internal/state"
	"github.com/alesierraalta/tsp/internal/telemetry"
)

type Finding struct {
	ID          string    `json:"id"`
	Test        string    `json:"test"`
	File        string    `json:"file"`
	Suite       string    `json:"suite"`
	Fingerprint string    `json:"fingerprint"`
	Promise     string    `json:"promise"`
	Commit      string    `json:"recorded_commit"`
	Time        time.Time `json:"recorded_at"`
	Status      string    `json:"status,omitempty"`
	Reviewed    bool      `json:"reviewed"`
	WasFixed    bool      `json:"was_fixed"`
	// Regressions counts the times the finding went from fixed back to failing.
	Regressions int      `json:"regressions,omitempty"`
	Verdict     *Verdict `json:"verdict,omitempty"`
}

type Verdict struct {
	Decision    string `json:"decision"`
	Reason      string `json:"reason"`
	Fingerprint string `json:"fingerprint"`
	Commit      string `json:"commit"`
}

type registry struct {
	Version    int       `json:"version"`
	Repository string    `json:"repository"`
	Branch     string    `json:"branch"`
	Review     int       `json:"review"`
	NextID     int       `json:"next_id"`
	Findings   []Finding `json:"findings"`
	Loop       *Loop     `json:"loop,omitempty"`
}

func git(dir string, args ...string) (string, error) {
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	b, e := c.CombinedOutput()
	if e != nil {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(b)))
	}
	return strings.TrimSpace(string(b)), nil
}

// NoRecordError says the branch cannot have a findings record at all: a detached HEAD has no branch to key it by.
// It is not a record that is there and unreadable, which a caller must report instead of answering from the tree.
type NoRecordError struct{ reason string }

func (e *NoRecordError) Error() string { return e.reason }

// NoRecord reports whether err means no record can exist for this branch, as opposed to one that exists and cannot
// be read. Only the former lets a caller keep the answer the working tree alone gives.
func NoRecord(err error) bool { var n *NoRecordError; return errors.As(err, &n) }

func load(dir string) (*registry, string, string, error) {
	return loadWithGit(dir, git)
}

func loadWithGit(dir string, gitFn func(dir string, args ...string) (string, error)) (*registry, string, string, error) {
	return loadForBranchWithGit(dir, "", gitFn)
}

func findingsRegistryDir(root, common string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(common)))
	return filepath.Join(root, "findings", fmt.Sprintf("%x", sum[:8]))
}

func loadForBranchWithGit(dir, explicitBranch string, gitFn func(dir string, args ...string) (string, error)) (*registry, string, string, error) {
	top, e := gitFn(dir, "rev-parse", "--show-toplevel")
	if e != nil {
		return nil, "", "", e
	}
	branch := explicitBranch
	if branch == "" {
		branch, e = gitFn(top, "symbolic-ref", "--short", "HEAD")
		if e != nil {
			return nil, "", "", &NoRecordError{"detached HEAD: findings require a branch"}
		}
	}
	common, e := gitFn(top, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if e != nil {
		return nil, "", "", e
	}
	root, e := state.Root()
	if e != nil {
		return nil, "", "", e
	}
	name := url.PathEscape(branch)
	if len(name) > 200 {
		hash := sha256.Sum256([]byte(branch))
		name = name[:175] + "-" + fmt.Sprintf("%x", hash[:12])
	}
	path := filepath.Join(findingsRegistryDir(root, common), name+".json")
	r := &registry{Version: 2, Repository: top, Branch: branch, NextID: 1}
	b, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return r, path, top, nil
	}
	if e != nil {
		return nil, "", "", e
	}
	r = nil
	if e = json.Unmarshal(b, &r); e != nil {
		return nil, "", "", fmt.Errorf("unreadable registry: %w", e)
	}
	if r == nil || (r.Version != 1 && r.Version != 2) || r.Branch != branch || r.NextID < 1 {
		return nil, "", "", fmt.Errorf("unreadable registry: invalid version, branch or next id")
	}
	if r.Version == 1 {
		// A registry recorded before test names were decoded from node's TAP output holds the escaped spelling
		// (#778): migrate it once, in memory, so the next save writes version 2 and no finding is left unsettled
		// forever because of the old spelling.
		decodeStoredNames(r)
		r.Version = 2
	}
	seen := map[string]bool{}
	for _, f := range r.Findings {
		if f.ID == "" || f.Test == "" || seen[f.ID] {
			return nil, "", "", fmt.Errorf("unreadable registry: invalid finding")
		}
		seen[f.ID] = true
	}
	return r, path, top, nil
}

// decodeStoredNames migrates a version 1 registry, recorded before test names were decoded from node's TAP
// output (#778), to the decoded spelling: the finding names and the loop's bookkeeping keys that embed a test
// name are reversed with the same DecodeTAPName the parser uses, so a finding recorded under the old spelling
// still matches the test a fixed run reports and settles instead of staying unsettled forever. A key is decoded
// whole: its test name is the last field and test names can hold colons, so the fields cannot be split safely.
func decodeStoredNames(r *registry) {
	for i := range r.Findings {
		r.Findings[i].Test = bench.DecodeTAPName(r.Findings[i].Test)
	}
	l := r.Loop
	if l == nil {
		return
	}
	if l.StartedFailing != nil {
		keys := make(map[string]int, len(l.StartedFailing))
		for key, n := range l.StartedFailing {
			keys[bench.DecodeTAPName(key)] = n
		}
		l.StartedFailing = keys
	}
	if l.Recovered != nil {
		keys := make(map[string]bool, len(l.Recovered))
		for key, recovered := range l.Recovered {
			keys[bench.DecodeTAPName(key)] = recovered
		}
		l.Recovered = keys
	}
	for i, key := range l.Unsettled {
		l.Unsettled[i] = bench.DecodeTAPName(key)
	}
	if l.Final != nil {
		for i := range l.Final.Items {
			l.Final.Items[i].Test = bench.DecodeTAPName(l.Final.Items[i].Test)
		}
	}
}
func save(r *registry, path string) error {
	b, e := json.MarshalIndent(r, "", "  ")
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	return state.WriteAtomic(path, append(b, '\n'))
}

func lockRegistry(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := filelock.Lock(file); err != nil {
		file.Close()
		return nil, err
	}
	return func() { filelock.Unlock(file); file.Close() }, nil
}

var unsupportedRunner = errors.New("supported runners: go test, pytest, node --test, jest, vitest run, cargo test")

// ignored reports whether git refuses to version a path. A witness there proves nothing a later review could
// find: bench copies and other generated workspaces disappear, and the run then reports a debt it can never
// settle. Any git failure (exit 128, git missing) reads as not ignored, so an error never causes a prune.
func ignored(dir, rel string) bool {
	if rel == "" {
		return false
	}
	_, e := git(dir, "check-ignore", "-q", "--", rel)
	return e == nil
}

func failure(e error) (string, int) { return "tsp findings: " + e.Error() + "\n", 2 }

// noteFinding records one findings command's content-free result: its action, the defect class or
// verdict it carried, and how many findings it touched. A nil count stays absent.
func noteFinding(f telemetry.Finding) {
	body := f
	telemetry.Note(telemetry.Event{Kind: telemetry.KindFinding, Finding: &body})
}

// judgedCommitHook is the seam a test uses to move HEAD while a round is judged.
var judgedCommitHook func(top string)

// suiteKey is the identity of a suite command: the same suite rerun with different whitespace or another -count flag
// is the same witness, while a suite naming another runner, package or flag stays a different one.
// sameWitness keeps a finding attached to the test it was recorded for: the same file, or the same body
// once that file is gone. A test that merely borrows the name is a finding of its own.
func sameWitness(f Finding, file, fingerprint string) bool {
	if file != "" && f.File != "" && f.File == file {
		// The same file and name is the same witness: editing it in place refreshes the finding.
		return true
	}
	// A witness that moved keeps its identity only while its body is unchanged.
	return f.Fingerprint != "" && fingerprint != "" && f.Fingerprint == fingerprint
}

// noneFailed says which tests did not fail at base, and never speaks for the ones that were not judged.
func noneFailed(uncollected []bench.Uncollected, newCode []string, base string) string {
	var unjudged []string
	for _, u := range uncollected {
		unjudged = append(unjudged, u.File)
	}
	for _, dir := range newCode {
		unjudged = append(unjudged, dir+" (new code)")
	}
	if len(unjudged) == 0 {
		return fmt.Sprintf("no new or changed test fails because of the code at %.7s", base)
	}
	return fmt.Sprintf("no judged test fails because of the code at %.7s; not judged as red or green: %s", base, strings.Join(unjudged, ", "))
}

func uncollectedLines(in []bench.Uncollected) []string {
	out := make([]string, 0, len(in))
	for _, u := range in {
		out = append(out, fmt.Sprintf("%s: %s", u.File, u.Reason))
	}
	return out
}

func suiteKey(suite string) string {
	words, e := hookcmd.ShellWords(suite)
	if e != nil {
		return "raw:" + suite
	}
	kept := words[:0]
	for _, word := range words {
		if strings.HasPrefix(word, "-count=") {
			continue
		}
		kept = append(kept, word)
	}
	return strings.Join(kept, "\x00")
}

func sameSuite(a, b string) bool { return suiteKey(a) == suiteKey(b) }

// Record records or refreshes precisely the witnesses RedCheck found.
func Record(dir, suite, since string, timeout time.Duration) (string, int) {
	return RecordClass(dir, suite, since, "", timeout)
}

// RecordClass is Record with the defect class the caller declares for the witnesses this round pins. The class is
// remembered for the repository, never stored on a finding: it is knowledge about the repository, not evidence about
// a branch. An empty class declares nothing and writes no memory.
func RecordClass(dir, suite, since, class string, timeout time.Duration) (text string, code int) {
	// Only a known family is a closed value; a refused class is the caller's own text and stays out.
	recorded := telemetry.Finding{Action: "record"}
	defer func() { noteFinding(recorded) }()
	if class != "" && !knownClass(class) {
		return failure(unknownClass(class))
	}
	recorded.Class = class
	r, path, top, e := load(dir)
	if e != nil {
		return failure(e)
	}
	if suite != "" && !bench.SupportsPerTest(suite) {
		return failure(unsupportedRunner)
	}
	if dirty, e := dirtyTree(top); e != nil {
		return failure(e)
	} else if dirty {
		return "tsp findings: " + errDirtyRecord.Error() + "\n", 3
	}
	// The commit is pinned before judging: a round whose base moved mid-run would compare a fix against code it
	// never saw, and the gates over the loop's whole change would then read the change as already reviewed.
	start, e := git(top, "rev-parse", "HEAD")
	if e != nil {
		return failure(e)
	}
	var fresh bool
	r.Loop, fresh = alive(top, r.Loop)
	if !fresh || (r.Loop != nil && r.Loop.Closed && !endedOn(r.Loop, start)) {
		r.Loop = nil
	}
	base := roundBase(r.Loop, start)
	if since != "" {
		// The base is the commit --since names, as an id: the round stored is compared with it again on every record.
		commit, e := git(top, "rev-parse", "--verify", since+"^{commit}")
		if e != nil {
			return failure(fmt.Errorf("--since %s is not a commit: %v", since, e))
		}
		base = commit
		if _, e := git(top, "merge-base", "--is-ancestor", base, start); e != nil {
			return failure(fmt.Errorf("--since %s is not an ancestor of HEAD", since))
		}
		if count, e := git(top, "rev-list", "--count", base+".."+start); e == nil && count == "0" {
			return failure(fmt.Errorf("--since %s has no commits before HEAD", since))
		}
		if open(r.Loop) {
			if openBase := roundBase(r.Loop, start); commit != openBase {
				return failure(fmt.Errorf("--since %s is not the base of the open TSP round %s: record without --since", since, openBase))
			}
		}
	} else if r.Loop == nil || len(r.Loop.Rounds) == 0 {
		// The round is the change its commit made: a new loop judges that commit against its parent, and a later
		// round judges the commits after the one it ended on. Several commits at once would hide all but one.
		if parent, e := git(top, "rev-parse", "--verify", base+"^"); e == nil && parent != base {
			base = parent
		}
	}
	rep, e := bench.RedCheckAt(top, suite, base, timeout)
	if e != nil {
		return failure(e)
	}
	if e := rep.Unjudged(); e != nil {
		return failure(e)
	}
	names := slices.Concat(rep.Red, rep.Ignored.Red)
	recorded.Count = telemetry.Count(len(names))
	if rep.Suite == "" {
		rep.Suite = suite
	}
	if rep.Suite != "" && !bench.SupportsPerTest(rep.Suite) {
		return failure(unsupportedRunner)
	}
	var diagnostics strings.Builder
	if !fresh {
		diagnostics.WriteString("a new TSP loop starts: the recorded commits of the one that was open are gone from this repository\n")
	}
	unjudgedByRun := slices.Clone(rep.Uncollected)
	// A --suite the caller narrowed chose what the round runs; the inferred one has to account for every file.
	if suite != "" {
		rep.Uncollected = slices.DeleteFunc(rep.Uncollected, func(u bench.Uncollected) bool { return u.OutOfScope })
	}
	for _, file := range rep.Uncollected {
		fmt.Fprintf(&diagnostics, "could not collect: %s (%s)\n", file.File, file.Reason)
	}
	// A file the build leaves out is not one the caller narrowed away: it is named even so.
	if suite != "" {
		for _, file := range bench.LeftOutByBuild(top, rep.TestFiles, suite) {
			if !slices.ContainsFunc(rep.Uncollected, func(u bench.Uncollected) bool { return u.File == file.File }) {
				fmt.Fprintf(&diagnostics, "could not collect: %s (%s)\n", file.File, file.Reason)
			}
		}
	}
	// Even a round that pins nothing is booked: the loop converges on a round that attacked the current code
	// and found nothing, so that round has to be on record.
	if dirty, e := dirtyTree(top); e != nil {
		return failure(e)
	} else if dirty {
		return failure(errors.New("the working tree changed while the TSP loop judged the round: record it again"))
	}
	if judgedCommitHook != nil {
		judgedCommitHook(top)
	}
	commit, e := git(top, "rev-parse", "HEAD")
	if e != nil {
		return failure(e)
	}
	if commit != start {
		return failure(errors.New("the commit changed while the TSP loop judged the round: record it again"))
	}
	unlock, e := lockRegistry(path)
	if e != nil {
		return failure(e)
	}
	defer unlock()
	r, _, _, e = load(dir)
	if e != nil {
		return failure(e)
	}
	var stillAlive bool
	r.Loop, stillAlive = alive(top, r.Loop)
	if !stillAlive || (r.Loop != nil && r.Loop.Closed && !endedOn(r.Loop, start)) {
		r.Loop = nil
	}
	if open(r.Loop) && roundBase(r.Loop, start) != base {
		return failure(errors.New("the TSP loop moved while this round was judged: record it again"))
	}
	var out, skipped, unjudged strings.Builder
	created := []string{}
	witnesses := []classWitness{}
	unplaceable := []string{}
	type placedRed struct{ name, file, fingerprint, promise string }
	placed := []placedRed{}
	for i, name := range names {
		files := rep.TestFiles
		if i >= len(rep.Red) {
			files = rep.Ignored.Files
		}
		file, fingerprint, promise := locate(top, name, files)
		// A witness the tree cannot place is not recorded: a finding with no file reads as debt no review can
		// settle. It is named on an unjudged line of the round's output instead of refusing the round, so one
		// unplaceable name — a suite node reports but no test body holds, a name a helper built at runtime —
		// never hides the witnesses around it. The round is still refused when no witness can be placed at all.
		if file == "" && i >= len(rep.Red) {
			// An ignored test never refuses the round: its file is named with the ones left out.
			continue
		}
		if file == "" {
			unplaceable = append(unplaceable, name)
			continue
		}
		if ignored(top, file) {
			fmt.Fprintf(&skipped, "skipped %s %s: witness under a git-ignored path\n", file, name)
			continue
		}
		placed = append(placed, placedRed{name, file, fingerprint, promise})
	}
	for _, p := range placed {
		name, file, fingerprint, promise := p.name, p.file, p.fingerprint, p.promise
		// A parent fails because its subtest does: booking both lets a rejected parent order the subtest's removal.
		if slices.ContainsFunc(placed, func(sub placedRed) bool { return strings.HasPrefix(sub.name, name+"/") }) {
			continue
		}
		index := -1
		for i := range r.Findings {
			if r.Findings[i].Test == name && sameSuite(r.Findings[i].Suite, rep.Suite) && sameWitness(r.Findings[i], file, fingerprint) {
				index = i
				break
			}
		}
		if index < 0 {
			r.Findings = append(r.Findings, Finding{ID: fmt.Sprintf("F%d", r.NextID), Test: name})
			r.NextID++
			index = len(r.Findings) - 1
			created = append(created, r.Findings[index].ID)
			witnesses = append(witnesses, classWitness{test: name, file: file})
		}
		f := &r.Findings[index]
		// The newest command is the one the loop runs: re-recording a suite with other iterations refreshes it.
		f.Suite = rep.Suite
		f.File, f.Fingerprint, f.Promise, f.Commit, f.Time = file, fingerprint, promise, commit, time.Now().UTC()
		fmt.Fprintf(&out, "%s recorded %s %s\n", f.ID, f.File, f.Test)
	}
	for _, name := range unplaceable {
		fmt.Fprintf(&unjudged, "unjudged %s: no test of that name is in %s%s\n", name, top, unwritten(top, name, rep.Suite, rep.TestFiles))
	}
	// No witness could be placed: the round is refused before anything is saved, and the first unplaceable
	// name says why, as before.
	if out.Len() == 0 && len(unplaceable) > 0 {
		others := ""
		for _, name := range unplaceable[1:] {
			others += fmt.Sprintf("\nunjudged %s: no test of that name is in %s%s", name, top, unwritten(top, name, rep.Suite, rep.TestFiles))
		}
		return failure(fmt.Errorf("cannot judge %s: no test of that name is in %s%s, so the round would pin a witness no review could read%s", unplaceable[0], top, unwritten(top, unplaceable[0], rep.Suite, rep.TestFiles), others))
	}
	if endedOn(r.Loop, start) {
		r.Loop.Closed = false
	}
	noDefectInFix := len(unjudgedByRun) == 0 && passedOverAFix(top, r.Loop, rep)
	prevRounds := 0
	if open(r.Loop) {
		prevRounds = len(r.Loop.Rounds)
	}
	r.Loop = advance(r.Loop, base, start, rep.Suite, created, uncollectedLines(rep.Uncollected))
	recordCoverage(top, r.Branch, start, base, prevRounds, since != "", r.Loop)
	if e = save(r, path); e != nil {
		return failure(e)
	}
	if class != "" && len(witnesses) > 0 {
		if e := rememberClass(top, class, witnesses); e != nil {
			return failure(fmt.Errorf("the round is recorded but its defect class could not be remembered: %w", e))
		}
	}
	var unnamed []string
	for _, file := range rep.Ignored.Files {
		if !strings.Contains(skipped.String(), "skipped "+file+" ") {
			unnamed = append(unnamed, file)
		}
	}
	if len(unnamed) > 0 {
		fmt.Fprintf(&diagnostics, "ignored by git, left out of this round: %s\n", strings.Join(unnamed, ", "))
	}
	if len(names) == 0 {
		found := noneFailed(unjudgedByRun, rep.NewCode, base)
		if noDefectInFix {
			found = fmt.Sprintf("the new tests found no defect in the fix (they pass on %.7s)", base)
		}
		return diagnostics.String() + "no defect witnesses recorded: " + found + ". The round is saved: run `tsp findings next`\n", 1
	}
	// Reaching here with nothing recorded means every witness the run found lives where git cannot version it.
	if out.Len() == 0 {
		return diagnostics.String() + skipped.String() + "nothing recorded: every witness lives under a path git ignores\n", 1
	}
	return diagnostics.String() + skipped.String() + unjudged.String() + out.String(), 0
}

// passedOverAFix reports a round opened over changed source whose new tests were all judged and all passed: only
// then does finding no witness say anything about the fix.
func passedOverAFix(top string, l *Loop, rep bench.RedCheckReport) bool {
	if !open(l) || l.Pending == "" || len(rep.Red) > 0 || len(rep.PinsNothing) == 0 || len(rep.Ignored.Files) > 0 {
		return false
	}
	changed, err := changedSource(top, l.Rounds[len(l.Rounds)-1].End, l.Pending)
	return err == nil && len(changed) > 0
}

// HasRound reports whether a TSP round is on record for the current branch: a round that pinned nothing counts,
// and a loop whose commits are gone from the repository does not. A detached HEAD has no record to read.
func HasRound(dir string) (bool, error) {
	r, _, top, e := load(dir)
	if e != nil {
		return false, e
	}
	l, live := alive(top, r.Loop)
	return live && l != nil && len(l.Rounds) > 0, nil
}

// SetVerdict records a human decision against the current test fingerprint.
func SetVerdict(dir, id, decision, reason string) (string, int) {
	r, path, top, err := load(dir)
	if err != nil {
		return failure(err)
	}
	if decision != "rejected" && decision != "wontfix" && decision != "clear" {
		return failure(fmt.Errorf("verdict must be rejected, wontfix or clear"))
	}
	if decision != "clear" && strings.TrimSpace(reason) == "" {
		return failure(fmt.Errorf("%s requires a non-empty --reason", decision))
	}
	unlock, err := lockRegistry(path)
	if err != nil {
		return failure(err)
	}
	defer unlock()
	r, _, _, err = load(dir)
	if err != nil {
		return failure(err)
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		if f.ID != id {
			continue
		}
		out := id + " verdict cleared\n"
		f.Verdict = nil
		if decision != "clear" {
			_, fingerprint, _ := locate(top, f.Test, []string{f.File})
			commit, err := git(top, "rev-parse", "HEAD")
			if err != nil {
				return failure(err)
			}
			f.Verdict = &Verdict{Decision: decision, Reason: reason, Fingerprint: fingerprint, Commit: commit}
			out = fmt.Sprintf("%s %s: %s\n", id, decision, reason)
		}
		if err := save(r, path); err != nil {
			return failure(err)
		}
		noteFinding(telemetry.Finding{Action: "verdict", Verdict: decision, Count: telemetry.Count(1)})
		return out, 0
	}
	return failure(fmt.Errorf("unknown finding %s", id))
}

// Check runs each recorded suite once and saves the computed review.
func Check(dir string, timeout time.Duration) (string, int) {
	j, e := reviewAll(dir, timeout, nil, nil)
	if e != nil {
		return failure(e)
	}
	noteFinding(telemetry.Finding{Action: "check", Count: telemetry.Count(j.findings)})
	if j.summary == "" {
		return fmt.Sprintf("no findings recorded on %s\n", j.branch), 0
	}
	out := j.summary + "\n" + j.lines
	planNotes, _ := followPlan(j.top, j.records)
	for _, note := range planNotes {
		out += note + "\n"
	}
	return out, j.code
}

// judged is one review of every recorded finding, as it was saved.
type judged struct {
	branch   string
	summary  string // the review line; empty when nothing is recorded
	lines    string // one line per finding
	code     int    // check's exit code
	findings int    // how many findings the review read
	top      string
	records  []Finding
}

// suiteRun is one run of a suite: each test's outcome, whether the run could be judged at all, and the cause a run
// that named no outcome was refused for.
type suiteRun struct {
	suite  string
	tests  map[string]bool
	failed bool
	code   int
	cause  string
}

// runSuite runs one suite test by test.
func runSuite(top, suite string, timeout time.Duration) suiteRun {
	tests, code, out, err := bench.PerTest(top, suite, timeout)
	_, whole := tests["suite"]
	// Cargo uses 101 for test failures as well as build errors; only a
	// parsed per-test report makes that exit code judgeable.
	argv, _ := hookcmd.ShellWords(suite)
	cargoFailure := code == 101 && len(argv) > 1 && argv[0] == "cargo" && argv[1] == "test"
	failed := err != nil || whole || len(tests) == 0 || code < 0 || (code > 1 && !cargoFailure)
	cause := refusalCause(err)
	// An empty suite runs nothing and also answers -1, so there is no run to have ended.
	if cause == "" && strings.TrimSpace(suite) != "" {
		if cause = bench.EarlyEnd(code, out); cause != "" {
			failed = true
		}
	}
	if cause == "" && code != 0 && allNamedTestsPassed(tests) {
		failed = true
		cause = fmt.Sprintf("the suite exited %d although every named test passed", code)
	}
	return suiteRun{suite: suite, tests: tests, failed: failed, code: code, cause: cause}
}

// allNamedTestsPassed reports a run whose report named outcomes and every one passed: a non-zero exit then
// came from outside the tests (TestMain, a hook or teardown), so the run cannot settle them as green.
func allNamedTestsPassed(tests map[string]bool) bool {
	if len(tests) == 0 {
		return false
	}
	for _, passed := range tests {
		if !passed {
			return false
		}
	}
	return true
}

// unjudgedSuffix names why a finding could not be judged, and nothing for one that was: a run refused before it
// produced an outcome says so in the error it returns, and the status and the exit are the same whether or not that
// refusal is stated. The run's own output is never reprinted here, only the error about the run (#660 item 3).
func unjudgedSuffix(status, cause string) string {
	if status != "unknown" || cause == "" {
		return ""
	}
	return " (could not run: " + cause + ")"
}

// refusalCause is what a run that named no outcome said about itself, and nothing for a run that completed: the error
// is a statement about the run — the tree's own module in place of the report, a command that could not start, a
// timeout — never the run's output, which is not reprinted here (#660 item 3).
func refusalCause(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// reviewAll runs each recorded suite once, and every extra suite, and saves the computed review. amend, when
// given, changes the registry that is saved, under the same lock and after the review is merged into it, with
// every suite's run and the review in hand; it runs even when nothing is recorded, which saves no review of its own.
func reviewAll(dir string, timeout time.Duration, extra []string, amend func(latest *registry, runs map[string]suiteRun, j judged) error) (judged, error) {
	r, path, top, e := load(dir)
	if e != nil {
		return judged{}, e
	}
	p := &reviewPass{top: top, timeout: timeout, runs: map[string]suiteRun{}}
	if len(r.Findings) == 0 {
		if amend != nil {
			p.runExtras(extra)
			e = saveAmended(dir, path, func(latest *registry) error { return amend(latest, p.runs, judged{branch: r.Branch}) })
		}
		return judged{branch: r.Branch, findings: len(r.Findings)}, e
	}
	original := append([]Finding(nil), r.Findings...)
	for i := range r.Findings {
		p.judge(&r.Findings[i])
	}
	p.runExtras(extra)
	unlock, e := lockRegistry(path)
	if e != nil {
		return judged{}, e
	}
	defer unlock()
	latest, _, _, e := load(dir)
	if e != nil {
		return judged{}, e
	}
	if !keepComputed(latest, r.Findings, original) {
		return judged{}, errFindingChanged
	}
	removed := dropWitnesses(latest, p.dropped)
	r = latest
	p.announceDropped(removed)
	r.Review++
	j := judged{branch: r.Branch, summary: p.summary(r), lines: p.lines.String(), code: p.exitCode(), findings: len(r.Findings),
		top: top, records: r.Findings}
	if amend != nil {
		if e = amend(r, p.runs, j); e != nil {
			return judged{}, e
		}
	}
	if e = save(r, path); e != nil {
		return judged{}, e
	}
	return j, nil
}

// reviewPass is one review in progress: the suites it has run, the witnesses it drops, the lines it writes, and what
// it counted for the report.
type reviewPass struct {
	top         string
	timeout     time.Duration
	runs        map[string]suiteRun
	dropped     []Finding // witnesses whose path git ignores: pruned from the registry, never reported as debt
	lines       strings.Builder
	fixed       int
	open        int
	added       int
	regressed   int
	need        int
	cannotJudge bool
}

// judge sets one finding's status and writes its line, or drops it when its witness is gone from an ignored path.
func (p *reviewPass) judge(f *Finding) {
	if p.pruned(f) {
		return
	}
	file, fingerprint := p.witness(f)
	suffix, settled := p.verdict(f, file, fingerprint)
	if settled {
		return
	}
	p.apply(f, file, fingerprint, suffix)
}

// pruned reports a witness under a git-ignored path whose file is gone. Pruning needs both: git refuses the path AND
// the file is gone under the repository root, so a transient .gitignore line never deletes a witness a review could
// still judge.
func (p *reviewPass) pruned(f *Finding) bool {
	if !ignored(p.top, f.File) {
		return false
	}
	if _, e := os.Stat(filepath.Join(p.top, f.File)); !errors.Is(e, os.ErrNotExist) {
		return false
	}
	p.dropped = append(p.dropped, *f)
	return true
}

// witness names where a finding's test lives now, relocating it against its recorded file when that file no longer
// holds the test.
func (p *reviewPass) witness(f *Finding) (string, string) {
	file, fingerprint, _ := locate(p.top, f.Test, []string{f.File})
	if file != "" {
		return file, fingerprint
	}
	want := ""
	if f.Verdict != nil {
		want = f.Verdict.Fingerprint
	}
	file, fingerprint, _ = relocate(p.top, *f, want)
	return file, fingerprint
}

// verdict settles a finding whose verdict still holds, without running its suite: a verdict holds while its test is
// unchanged, and once the test is gone. When it no longer holds, the verdict is dropped and the suffix says why.
func (p *reviewPass) verdict(f *Finding, file, fingerprint string) (string, bool) {
	if f.Verdict == nil {
		return "", false
	}
	// Removing an invented test is how a rejection ends, whichever of the two came first.
	if fingerprint == f.Verdict.Fingerprint || file == "" {
		if file != "" {
			// The rejection names where the test lives now, not where it was recorded.
			f.File = file
		}
		f.Status, f.Reviewed = f.Verdict.Decision, true
		p.writeLine(*f, f.Verdict.Reason, "")
		return "", true
	}
	f.Verdict = nil
	return " (verdict dropped: test changed)", false
}

// apply runs a finding's suite, sets the status that run proves, and counts what that status owes.
func (p *reviewPass) apply(f *Finding, file, fingerprint, suffix string) {
	result := p.run(f.Suite)
	previous := f.Status
	passed, ran := result.tests[f.Test]
	if file == "" && ran {
		file, fingerprint, _ = relocate(p.top, *f, "")
		if file != "" {
			f.File = file
		}
	}
	status := reviewStatus(f, result, file, fingerprint, passed, ran)
	f.Status = status
	p.count(f, status, previous)
	f.Reviewed = true
	p.writeLine(*f, f.Promise, suffix+unjudgedSuffix(status, result.cause))
}

// run runs one suite once and reuses its result from then on.
func (p *reviewPass) run(suite string) suiteRun {
	if result, ok := p.runs[suite]; ok {
		return result
	}
	result := runSuite(p.top, suite, p.timeout)
	p.runs[suite] = result
	return result
}

// runExtras runs every extra suite the loop recorded. Runs are keyed by the command as recorded: two commands one
// finding shares, say -count=1 and -count=3, are still two runs, so a failure only a later iteration shows is never
// skipped.
func (p *reviewPass) runExtras(extra []string) {
	for _, suite := range extra {
		if suite != "" {
			p.run(suite)
		}
	}
}

// count books a finding's status: what the review reports under it, and the state the next review reads.
func (p *reviewPass) count(f *Finding, status, previous string) {
	switch status {
	case "fixed":
		f.WasFixed = true
		if previous != "fixed" {
			p.fixed++
		}
	case "open":
		if f.Reviewed {
			p.open++
		} else {
			p.added++
		}
	case "regressed":
		if previous == "fixed" {
			f.Regressions++
		}
		p.regressed++
	case "unknown":
		p.cannotJudge = true
		p.need++
	case "missing", "test-changed":
		p.need++
	}
}

// writeLine writes what the review prints for one finding: its identity, the promise or reason it carries, then any
// suffix the review adds.
func (p *reviewPass) writeLine(f Finding, promise, suffix string) {
	fmt.Fprintf(&p.lines, "%s %s %s %s", f.ID, f.Status, f.File, f.Test)
	if promise != "" {
		fmt.Fprintf(&p.lines, " — %s", promise)
	}
	fmt.Fprintln(&p.lines, suffix)
}

// announceDropped names every witness the registry really lost, so the report never claims a drop the registry kept.
func (p *reviewPass) announceDropped(removed []Finding) {
	for _, f := range removed {
		fmt.Fprintf(&p.lines, "%s dropped %s %s: witness under a git-ignored path\n", f.ID, f.File, f.Test)
	}
}

// summary is the one line the review reports after its per-finding lines.
func (p *reviewPass) summary(r *registry) string {
	report := fmt.Sprintf("review %d on %s: %d fixed, %d open, %d new, %d regressed", r.Review, r.Branch, p.fixed, p.open, p.added, p.regressed)
	if p.need > 0 {
		report += fmt.Sprintf(", %d need review", p.need)
	}
	return report
}

// exitCode is what the review owes the caller: 2 when nothing could judge it, 1 when anything is left, 0 when not.
func (p *reviewPass) exitCode() int {
	switch {
	case p.cannotJudge:
		return 2
	case p.open+p.added+p.regressed+p.need > 0:
		return 1
	}
	return 0
}

// reviewStatus says what a run proves about one finding, before anything is counted.
func reviewStatus(f *Finding, result suiteRun, file, fingerprint string, passed, ran bool) string {
	if status := unjudgedStatus(result, file, ran); status != "" {
		return status
	}
	switch {
	case !passed && !f.WasFixed:
		return "open"
	case !passed:
		return "regressed"
	case fingerprint == "" || f.Fingerprint == "" || fingerprint != f.Fingerprint:
		return "test-changed"
	}
	return "fixed"
}

// unjudgedStatus names the status a run that cannot judge its finding earns it, or "" when the run does say something
// about it. The case order is the precedence of the proof, so a suite that failed without a per-test report is unknown
// on its exit code before a missing file can make its finding missing.
func unjudgedStatus(result suiteRun, file string, ran bool) string {
	switch {
	case !ran && !result.failed:
		return "missing"
	case result.failed && result.code != 0:
		return "unknown"
	case file == "":
		return "missing"
	case result.failed:
		return "unknown"
	}
	return ""
}

var errFindingChanged = errors.New("a finding changed while it was judged: run it again")

// keepComputed writes the computed review into the registry saved under the lock, and reports false when a finding
// changed meanwhile into something else: its computed result cannot be saved, so it must not be answered either.
func keepComputed(latest *registry, computed, original []Finding) bool {
	for i := range latest.Findings {
		for j, c := range computed {
			if latest.Findings[i].ID != c.ID {
				continue
			}
			if reflect.DeepEqual(latest.Findings[i], original[j]) {
				latest.Findings[i] = c
			} else if !reflect.DeepEqual(latest.Findings[i], c) {
				return false
			}
			break
		}
	}
	return true
}

// dropWitnesses removes from the registry every dropped witness it still holds, and returns what it really lost.
func dropWitnesses(latest *registry, dropped []Finding) []Finding {
	if len(dropped) == 0 {
		return nil
	}
	var removed []Finding
	kept := latest.Findings[:0]
	for _, f := range latest.Findings {
		if holdsDropped(dropped, f) {
			removed = append(removed, f)
			continue
		}
		kept = append(kept, f)
	}
	latest.Findings = kept
	return removed
}

// holdsDropped reports the row a dropped witness names, unchanged since the review read it.
func holdsDropped(dropped []Finding, f Finding) bool {
	for _, want := range dropped {
		if f.ID == want.ID && reflect.DeepEqual(f, want) {
			return true
		}
	}
	return false
}

// saveAmended applies amend to the registry under its lock and saves the result.
func saveAmended(dir, path string, amend func(latest *registry) error) error {
	unlock, e := lockRegistry(path)
	if e != nil {
		return e
	}
	defer unlock()
	latest, _, _, e := load(dir)
	if e != nil {
		return e
	}
	if e = amend(latest); e != nil {
		return e
	}
	return save(latest, path)
}
