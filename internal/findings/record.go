package findings

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/telemetry"
)

// Record records or refreshes precisely the witnesses RedCheck found.
func Record(dir, suite, since string, timeout time.Duration) (string, int) {
	return RecordClass(dir, suite, since, "", timeout)
}

// recordRound is what the steps of one `findings record` share.
type recordRound struct {
	dir, suite, since, class string
	timeout                  time.Duration

	path, top string    // the registry file and the repository root
	r         *registry // as first loaded, then as reloaded under the lock
	start     string    // the commit being judged
	base      string    // the commit the round is compared with
	fresh     bool      // false when the recorded commits of the open loop are gone

	rep           bench.RedCheckReport
	names         []string            // every test that fails without the fix, ignored ones last
	unjudgedByRun []bench.Uncollected // what the run could not collect, before the caller's scope is applied
	noDefectInFix bool
	created       []string       // ids of the findings this round added
	witnesses     []classWitness // the tests behind those ids
	unplaceable   []string       // red tests no file of the tree holds

	diagnostics, skipped, unjudged, out strings.Builder
}

// placedRed is a red test with the file of the tree that holds it.
type placedRed struct{ name, file, fingerprint, promise string }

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
	rr := &recordRound{dir: dir, suite: suite, since: since, class: class, timeout: timeout}
	if e := rr.openRepository(); e != nil {
		return failure(e)
	}
	if dirty, e := dirtyTree(rr.top); e != nil {
		return failure(e)
	} else if dirty {
		return "tsp findings: " + errDirtyRecord.Error() + "\n", 3
	}
	if e := rr.pinRound(); e != nil {
		return failure(e)
	}
	if e := rr.judge(); e != nil {
		return failure(e)
	}
	recorded.Count = telemetry.Count(len(rr.names))
	if e := rr.nameSuite(); e != nil {
		return failure(e)
	}
	rr.reportUncollected()
	// Even a round that pins nothing is booked: the loop converges on a round that attacked the current code
	// and found nothing, so that round has to be on record.
	if e := rr.stillAtJudgedCommit(); e != nil {
		return failure(e)
	}
	unlock, e := lockRegistry(rr.path)
	if e != nil {
		return failure(e)
	}
	defer unlock()
	if e := rr.reloadLoop(); e != nil {
		return failure(e)
	}
	rr.bookWitnesses(rr.placeWitnesses())
	if e := rr.refuseUnplaceable(); e != nil {
		return failure(e)
	}
	rr.closeRound()
	if e := rr.store(); e != nil {
		return failure(e)
	}
	return rr.answer()
}

// openRepository loads the findings of dir and refuses a suite that cannot be read test by test.
func (rr *recordRound) openRepository() error {
	r, path, top, e := load(rr.dir)
	if e != nil {
		return e
	}
	rr.r, rr.path, rr.top = r, path, top
	if rr.suite != "" && !bench.SupportsPerTest(rr.suite) {
		return unsupportedRunner
	}
	return nil
}

// pinRound decides which commit is judged, against which base, and whether the open loop goes on.
func (rr *recordRound) pinRound() error {
	// The commit is pinned before judging: a round whose base moved mid-run would compare a fix against code it
	// never saw, and the gates over the loop's whole change would then read the change as already reviewed.
	start, e := git(rr.top, "rev-parse", "HEAD")
	if e != nil {
		return e
	}
	rr.start = start
	rr.r.Loop, rr.fresh = alive(rr.top, rr.r.Loop)
	if !rr.fresh || (rr.r.Loop != nil && rr.r.Loop.Closed && !endedOn(rr.r.Loop, start)) {
		rr.r.Loop = nil
	}
	rr.base = roundBase(rr.r.Loop, start)
	if rr.since != "" {
		return rr.baseFromSince()
	}
	if rr.r.Loop == nil || len(rr.r.Loop.Rounds) == 0 {
		// The round is the change its commit made: a new loop judges that commit against its parent, and a later
		// round judges the commits after the one it ended on. Several commits at once would hide all but one.
		if parent, e := git(rr.top, "rev-parse", "--verify", rr.base+"^"); e == nil && parent != rr.base {
			rr.base = parent
		}
	}
	return nil
}

// baseFromSince takes the base --since names, or says why it cannot be one.
func (rr *recordRound) baseFromSince() error {
	// The base is the commit --since names, as an id: the round stored is compared with it again on every record.
	commit, e := git(rr.top, "rev-parse", "--verify", rr.since+"^{commit}")
	if e != nil {
		return fmt.Errorf("--since %s is not a commit: %v", rr.since, e)
	}
	rr.base = commit
	if _, e := git(rr.top, "merge-base", "--is-ancestor", rr.base, rr.start); e != nil {
		return fmt.Errorf("--since %s is not an ancestor of HEAD", rr.since)
	}
	if count, e := git(rr.top, "rev-list", "--count", rr.base+".."+rr.start); e == nil && count == "0" {
		return fmt.Errorf("--since %s has no commits before HEAD", rr.since)
	}
	if open(rr.r.Loop) {
		if openBase := roundBase(rr.r.Loop, rr.start); commit != openBase {
			return fmt.Errorf("--since %s is not the base of the open TSP round %s: record without --since", rr.since, openBase)
		}
	}
	return nil
}

// judge runs the change's tests with and without the fix.
func (rr *recordRound) judge() error {
	rep, e := bench.RedCheckAt(rr.top, rr.suite, rr.base, rr.timeout)
	if e != nil {
		return e
	}
	if e := rep.Unjudged(); e != nil {
		return e
	}
	rr.rep = rep
	rr.names = slices.Concat(rep.Red, rep.Ignored.Red)
	return nil
}

// nameSuite settles which suite the round ran and refuses one that cannot be read test by test.
func (rr *recordRound) nameSuite() error {
	if rr.rep.Suite == "" {
		rr.rep.Suite = rr.suite
	}
	if rr.rep.Suite != "" && !bench.SupportsPerTest(rr.rep.Suite) {
		return unsupportedRunner
	}
	return nil
}

// reportUncollected notes a restarted loop and the test files the run left out.
func (rr *recordRound) reportUncollected() {
	if !rr.fresh {
		rr.diagnostics.WriteString("a new TSP loop starts: the recorded commits of the one that was open are gone from this repository\n")
	}
	rr.unjudgedByRun = slices.Clone(rr.rep.Uncollected)
	// A --suite the caller narrowed chose what the round runs; the inferred one has to account for every file.
	if rr.suite != "" {
		rr.rep.Uncollected = slices.DeleteFunc(rr.rep.Uncollected, func(u bench.Uncollected) bool { return u.OutOfScope })
	}
	for _, file := range rr.rep.Uncollected {
		fmt.Fprintf(&rr.diagnostics, "could not collect: %s (%s)\n", file.File, file.Reason)
	}
	// A file the build leaves out is not one the caller narrowed away: it is named even so.
	if rr.suite != "" {
		// A package the caller's suite leaves out did not run, so its tests are named rather than taken as passed.
		for _, file := range rr.unjudgedByRun {
			if file.Reason == bench.UnnamedPackageReason {
				fmt.Fprintf(&rr.diagnostics, "could not collect: %s (%s)\n", file.File, file.Reason)
			}
		}
		for _, file := range bench.LeftOutByBuild(rr.top, rr.rep.TestFiles, rr.suite) {
			if !slices.ContainsFunc(rr.rep.Uncollected, func(u bench.Uncollected) bool { return u.File == file.File }) {
				fmt.Fprintf(&rr.diagnostics, "could not collect: %s (%s)\n", file.File, file.Reason)
			}
		}
	}
}

// stillAtJudgedCommit refuses a round whose tree or HEAD moved while the tests ran.
func (rr *recordRound) stillAtJudgedCommit() error {
	if dirty, e := dirtyTree(rr.top); e != nil {
		return e
	} else if dirty {
		return errors.New("the working tree changed while the TSP loop judged the round: record it again")
	}
	if judgedCommitHook != nil {
		judgedCommitHook(rr.top)
	}
	commit, e := git(rr.top, "rev-parse", "HEAD")
	if e != nil {
		return e
	}
	if commit != rr.start {
		return errors.New("the commit changed while the TSP loop judged the round: record it again")
	}
	return nil
}

// reloadLoop reads the registry again, under the lock, and refuses if another record moved the loop.
func (rr *recordRound) reloadLoop() error {
	r, _, _, e := load(rr.dir)
	if e != nil {
		return e
	}
	rr.r = r
	var stillAlive bool
	rr.r.Loop, stillAlive = alive(rr.top, rr.r.Loop)
	if !stillAlive || (rr.r.Loop != nil && rr.r.Loop.Closed && !endedOn(rr.r.Loop, rr.start)) {
		rr.r.Loop = nil
	}
	if open(rr.r.Loop) && roundBase(rr.r.Loop, rr.start) != rr.base {
		return errors.New("the TSP loop moved while this round was judged: record it again")
	}
	return nil
}

// placeWitnesses finds the file of each red test; those without one, or in a git-ignored path, are set aside.
func (rr *recordRound) placeWitnesses() []placedRed {
	rr.created = []string{}
	rr.witnesses = []classWitness{}
	rr.unplaceable = []string{}
	placed := []placedRed{}
	for i, name := range rr.names {
		files := rr.rep.TestFiles
		if i >= len(rr.rep.Red) {
			files = rr.rep.Ignored.Files
		}
		file, fingerprint, promise := locate(rr.top, name, files)
		// A witness the tree cannot place is not recorded: a finding with no file reads as debt no review can
		// settle. It is named on an unjudged line of the round's output instead of refusing the round, so one
		// unplaceable name — a suite node reports but no test body holds, a name a helper built at runtime —
		// never hides the witnesses around it. The round is still refused when no witness can be placed at all.
		if file == "" && i >= len(rr.rep.Red) {
			// An ignored test never refuses the round: its file is named with the ones left out.
			continue
		}
		if file == "" {
			rr.unplaceable = append(rr.unplaceable, name)
			continue
		}
		if ignored(rr.top, file) {
			fmt.Fprintf(&rr.skipped, "skipped %s %s: witness under a git-ignored path\n", file, name)
			continue
		}
		placed = append(placed, placedRed{name, file, fingerprint, promise})
	}
	// A suite's runner fails because its method does: with the method placed, the runner needs no witness.
	rr.unplaceable = slices.DeleteFunc(rr.unplaceable, func(name string) bool {
		return slices.ContainsFunc(placed, func(sub placedRed) bool { return strings.HasPrefix(sub.name, name+"/") })
	})
	return placed
}

// bookWitnesses adds or refreshes one finding per placed test.
func (rr *recordRound) bookWitnesses(placed []placedRed) {
	r := rr.r
	for _, p := range placed {
		name, file, fingerprint, promise := p.name, p.file, p.fingerprint, p.promise
		// A parent fails because its subtest does: booking both lets a rejected parent order the subtest's removal.
		if slices.ContainsFunc(placed, func(sub placedRed) bool { return strings.HasPrefix(sub.name, name+"/") }) {
			continue
		}
		index := -1
		for i := range r.Findings {
			if r.Findings[i].Test == name && sameSuite(r.Findings[i].Suite, rr.rep.Suite) && sameWitness(r.Findings[i], file, fingerprint) {
				index = i
				break
			}
		}
		if index < 0 {
			r.Findings = append(r.Findings, Finding{ID: fmt.Sprintf("F%d", r.NextID), Test: name})
			r.NextID++
			index = len(r.Findings) - 1
			rr.created = append(rr.created, r.Findings[index].ID)
			rr.witnesses = append(rr.witnesses, classWitness{test: name, file: file})
		}
		f := &r.Findings[index]
		// The newest command is the one the loop runs: re-recording a suite with other iterations refreshes it.
		f.Suite = rr.rep.Suite
		f.File, f.Fingerprint, f.Promise, f.Commit, f.Time = file, fingerprint, promise, rr.start, time.Now().UTC()
		fmt.Fprintf(&rr.out, "%s recorded %s %s\n", f.ID, f.File, f.Test)
	}
}

// refuseUnplaceable names the unplaceable tests and refuses the round when nothing else was placed.
func (rr *recordRound) refuseUnplaceable() error {
	top, unplaceable := rr.top, rr.unplaceable
	for _, name := range unplaceable {
		fmt.Fprintf(&rr.unjudged, "unjudged %s: no test of that name is in %s%s\n", name, top, unwritten(top, name, rr.rep.Suite, rr.rep.TestFiles))
	}
	// No witness could be placed: the round is refused before anything is saved, and the first unplaceable
	// name says why, as before.
	if rr.out.Len() == 0 && len(unplaceable) > 0 {
		others := ""
		for _, name := range unplaceable[1:] {
			others += fmt.Sprintf("\nunjudged %s: no test of that name is in %s%s", name, top, unwritten(top, name, rr.rep.Suite, rr.rep.TestFiles))
		}
		return fmt.Errorf("cannot judge %s: no test of that name is in %s%s, so the round would pin a witness no review could read%s", unplaceable[0], top, unwritten(top, unplaceable[0], rr.rep.Suite, rr.rep.TestFiles), others)
	}
	return nil
}

// closeRound adds the round to the loop and records what it covers.
func (rr *recordRound) closeRound() {
	r := rr.r
	if endedOn(r.Loop, rr.start) {
		r.Loop.Closed = false
	}
	rr.noDefectInFix = len(rr.unjudgedByRun) == 0 && passedOverAFix(rr.top, r.Loop, rr.rep)
	prevRounds := 0
	if open(r.Loop) {
		prevRounds = len(r.Loop.Rounds)
	}
	r.Loop = advance(r.Loop, rr.base, rr.start, rr.rep.Suite, rr.created, uncollectedLines(rr.rep.Uncollected))
	last := &r.Loop.Rounds[len(r.Loop.Rounds)-1]
	last.Witnessed = last.Witnessed || rr.out.Len() > 0
	last.LeftIgnored = append(last.LeftIgnored, rr.rep.Ignored.Files...)
	recordCoverage(rr.top, r.Branch, rr.start, rr.base, prevRounds, rr.since != "", r.Loop)
}

// store saves the registry, then remembers the defect class for the new witnesses.
func (rr *recordRound) store() error {
	if e := save(rr.r, rr.path); e != nil {
		return e
	}
	if rr.class != "" && len(rr.witnesses) > 0 {
		if e := rememberClass(rr.top, rr.class, rr.witnesses); e != nil {
			return fmt.Errorf("the round is recorded but its defect class could not be remembered: %w", e)
		}
	}
	return nil
}

// answer is what the saved round says, and its exit code.
func (rr *recordRound) answer() (string, int) {
	var unnamed []string
	for _, file := range rr.rep.Ignored.Files {
		if !strings.Contains(rr.skipped.String(), "skipped "+file+" ") {
			unnamed = append(unnamed, file)
		}
	}
	if len(unnamed) > 0 {
		fmt.Fprintf(&rr.diagnostics, "ignored by git, left out of this round: %s\n", strings.Join(unnamed, ", "))
	}
	if len(rr.names) == 0 {
		found := noneFailed(rr.unjudgedByRun, rr.rep.NewCode, rr.base)
		if rr.noDefectInFix {
			found = fmt.Sprintf("the new tests found no defect in the fix (they pass on %.7s)", rr.base)
		}
		return rr.diagnostics.String() + "no defect witnesses recorded: " + found + ". The round is saved: run `tsp findings next`\n", 1
	}
	// Reaching here with nothing recorded means every witness the run found lives where git cannot version it.
	if rr.out.Len() == 0 {
		return rr.diagnostics.String() + rr.skipped.String() + "nothing recorded: every witness lives under a path git ignores\n", 1
	}
	return rr.diagnostics.String() + rr.skipped.String() + rr.unjudged.String() + rr.out.String(), 0
}
