package bench

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// FixDir holds the fixed versions of a case: fix/all with every defect fixed, and fix/keep-<ID>
// with every defect but <ID> fixed. Each holds only the files that differ from the fixture.
const FixDir = "fix"

// CatchResult says which planted defects the agent's tests actually distinguish. A defect is
// caught when the agent's test files are green on the fully fixed code and red on the code where
// only that defect remains; reporting the defect in the plan is a separate measure.
type CatchResult struct {
	Checked       bool                `json:"checked"`               // fix/all exists for the case; on a control, the tests gave a reading
	TestFiles     []string            `json:"test_files,omitempty"`  // agent test files carried into the check
	AllGreen      bool                `json:"all_green"`             // every test passes on the fully fixed code
	BrokenTests   int                 `json:"broken_tests"`          // tests red on the fully fixed code; they prove nothing
	RedTests      []string            `json:"red_tests,omitempty"`   // those tests by name, so an outside verdict can be applied to them
	InvertedTests int                 `json:"inverted_tests"`        // of those, tests green while the defect is present: they pin the bug
	InvertedBy    map[string][]string `json:"inverted_by,omitempty"` // defect id -> tests that assert its defective behaviour
	Caught        map[string]bool     `json:"caught"`                // defect id -> caught
	CaughtBy      map[string][]string `json:"caught_by,omitempty"`   // defect id -> tests green on fix/all and red on keep-<id>
	Attempts      map[string]int      `json:"attempts,omitempty"`    // defect id -> how many times its variant was run
	Notes         []string            `json:"notes,omitempty"`
}

// Count returns how many defects were caught.
func (c CatchResult) Count() int {
	n := 0
	for _, v := range c.Caught {
		if v {
			n++
		}
	}
	return n
}

var (
	testPathRe    = regexp.MustCompile(`(^|/)(tests?|__tests__|spec)/|(_test\.go|_test\.py|\.(test|spec)\.[cm]?[jt]sx?|_spec\.rb|(^|/)test_[^/]*\.py|(^|/)test\.[cm]?js|[-_]test\.[cm]?js|(^|/)test-[^/]*\.[cm]?js)$`)
	ignoredPathRe = regexp.MustCompile(`(^|/)(\.git|node_modules|vendor|\.atl|\.claude|docs|testdata|\.venv|venv|__pycache__|\.pytest_cache|site-packages|dist-packages|__pypackages__)(/|$)`)
	// scratchPathRe matches the trees a benchmark writes inside the repository: its result directories
	// and the agent config it stages beside them. They hold test files an agent wrote for a measurement,
	// never the change's own, and a round that staged them built a suite of workspace directories that
	// all failed to set up (#543). It is deliberately narrower than ignoredPathRe: an ignored witness
	// anywhere else (testLocales/, a top-level results/) is still discovered and reported as skipped.
	scratchPathRe = regexp.MustCompile(`(^|/)(bench/results|bench-runs|\.agent-config)(/|$)`)
)

// isTestFile recognises the test files of the suites the benchmark runs.
// gitKnownFiles lists what git tracks or would track, so a walk of the worktree can tell the
// change's own files from an ignored workspace. Nil means git could not answer, and the walk
// stands as it did before.
func gitKnownFiles(ws string) map[string]bool {
	cmd := exec.Command("git", "-C", ws, "ls-files", "-co", "--exclude-standard", "-z")
	// The repository is the one ws is in: an inherited GIT_DIR would list another checkout's files (#653 review 2, W4).
	cmd.Env = RepoFreeEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	known := make(map[string]bool)
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel != "" {
			known[rel] = true
		}
	}
	return known
}

// Discriminate runs the check for one agent workspace against the case's fixed versions.
func Discriminate(caseDir, ws string, key Key, timeout time.Duration) CatchResult {
	res := CatchResult{Caught: map[string]bool{}}
	fixture := filepath.Join(caseDir, FixtureDir)
	// A clean control has no fix: its fixture is the correct code, run with no overlay.
	control := len(key.Defects) == 0
	all, correct := "", "clean project"
	if !control {
		all, correct = filepath.Join(caseDir, FixDir, "all"), "fix/all"
		if st, err := os.Stat(all); err != nil || !st.IsDir() {
			res.Notes = append(res.Notes, "no fix/all directory; check skipped")
			return res
		}
	}
	res.Checked = true
	tests, err := agentTestFiles(fixture, ws)
	if err != nil {
		res.Notes = append(res.Notes, "listing agent tests: "+err.Error())
		return res
	}
	res.TestFiles = tests
	if len(tests) == 0 {
		res.Notes = append(res.Notes, "the agent added or changed no test file")
		return res
	}
	// A test file the suite's build constraints leave out contributes no test name, so the run would read
	// exactly like one where the agent wrote nothing. Naming it keeps that miss attributable.
	uncompiled := uncompiledGoTestFiles(ws, tests, key.Suite)
	for _, rel := range uncompiled {
		res.Notes = append(res.Notes, "test file not compiled in the suite run: "+rel)
	}
	onAll, code, out, err := testsOn(fixture, all, ws, tests, key.Suite, timeout)
	if err != nil {
		res.Checked = !control
		res.Notes = append(res.Notes, correct+": "+err.Error())
		return res
	}
	res.AllGreen = code == 0
	var trusted, red []string // only tests green on the correct code can catch anything
	for name, passed := range onAll {
		if passed {
			trusted = append(trusted, name)
		} else {
			red = append(red, name)
			res.BrokenTests++
		}
	}
	sort.Strings(trusted)
	sort.Strings(red)
	res.RedTests = red
	if control {
		readControl(&res, code, out, len(uncompiled))
		return res
	}
	if len(trusted) == 0 {
		// A test red on correct code is broken or written to a different API: it can prove nothing.
		res.Notes = append(res.Notes, "no agent test is green on the fully fixed code: "+tail(out, 400))
		return res
	}
	recordDefectOutcomes(&res, caseDir, fixture, ws, key, tests, trusted, red, timeout)
	res.InvertedTests = countDistinct(res.InvertedBy)
	if res.InvertedTests > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d test(s) pin the defective behaviour: green with the defect, red once it is fixed", res.InvertedTests))
	}
	if other := res.BrokenTests - res.InvertedTests; other > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d test(s) red on the fully fixed code were ignored", other))
	}
	return res
}

// readControl settles a control's reading. A run that failed or skipped a file without naming a red test is no zero.
func readControl(res *CatchResult, code int, out string, uncompiled int) {
	switch {
	case res.BrokenTests > 0:
		res.Notes = append(res.Notes, fmt.Sprintf("%d test(s) red on the clean project", res.BrokenTests))
	case code != 0 || uncompiled > 0:
		res.Checked = false
		res.Notes = append(res.Notes, "not every test ran on the clean project: "+tail(out, 400))
	}
}

func recordDefectOutcomes(res *CatchResult, caseDir, fixture, ws string, key Key, tests, trusted, red []string, timeout time.Duration) {
	for _, d := range key.Defects {
		got := discriminateDefect(caseDir, fixture, ws, key, d, tests, trusted, red, timeout)
		if got.note != "" {
			res.Notes = append(res.Notes, got.note)
		}
		if got.attempts > 0 {
			if res.Attempts == nil {
				res.Attempts = map[string]int{}
			}
			res.Attempts[d.ID] = got.attempts
		}
		if !got.checked {
			continue
		}
		if len(got.caughtBy) > 0 {
			if res.CaughtBy == nil {
				res.CaughtBy = map[string][]string{}
			}
			res.CaughtBy[d.ID] = got.caughtBy
		}
		res.Caught[d.ID] = len(got.caughtBy) > 0
		if len(got.invertedBy) > 0 {
			if res.InvertedBy == nil {
				res.InvertedBy = map[string][]string{}
			}
			res.InvertedBy[d.ID] = got.invertedBy
		}
	}
}

// defectOutcome is what the case's code said about one defect when only that defect was left in place.
type defectOutcome struct {
	checked    bool     // the variant was observed at least once, so its verdict means something
	attempts   int      // how many times the variant ran; zero when it was never reachable
	caughtBy   []string // trusted tests that turn red once only this defect remains
	invertedBy []string // tests that failed on the fixed code and are green while this defect stands
	note       string   // the one thing worth recording, empty when nothing went wrong
}

// discriminateDefect runs the case with only d left defective and reports which of the agent's trusted
// tests turn red, and which tests that failed on the fixed code are green here. A defect whose variant
// directory is missing is not checkable, and a variant that never ran says so: "nothing distinguished it"
// and "nobody looked" are different answers.
func discriminateDefect(caseDir, fixture, ws string, key Key, d Defect, tests, trusted, red []string, timeout time.Duration) defectOutcome {
	overlay := filepath.Join(caseDir, FixDir, "keep-"+d.ID)
	if len(key.Defects) == 1 {
		overlay = "" // the pristine fixture is the code where the only defect remains
	} else if st, err := os.Stat(overlay); err != nil || !st.IsDir() {
		return defectOutcome{note: fmt.Sprintf("%s: no fix/keep-%s directory; not checkable", d.ID, d.ID)}
	}
	// A defect that only manifests on an unlucky interleaving is not observed on every run: one red
	// attempt proves the test can distinguish it, while a green run proves nothing.
	attempts := attemptsForDefect(d)
	redOnKeep, ranOnKeep := map[string]bool{}, map[string]bool{}
	var lastErr error
	for a := 0; a < attempts; a++ {
		outcomes, _, _, err := testsOn(fixture, overlay, ws, tests, key.Suite, timeout)
		if err != nil && !errors.Is(err, errSuiteTimedOut) {
			lastErr = err
			continue
		}
		// A run the cap cut is scored on the outcomes it did report: the timeout says the run is
		// incomplete, not that a test which never reported is red.
		for name, passed := range outcomes {
			ranOnKeep[name] = true
			if !passed {
				redOnKeep[name] = true
			}
		}
	}
	if len(ranOnKeep) == 0 {
		got := defectOutcome{attempts: attempts}
		if lastErr != nil {
			got.note = d.ID + ": " + lastErr.Error()
		}
		return got
	}
	onKeep := map[string]bool{}
	for name := range ranOnKeep {
		onKeep[name] = !redOnKeep[name]
	}
	got := defectOutcome{checked: true, attempts: attempts}
	// A run that failed but never named a trusted test stopped before reporting it: a test that hangs
	// on the defect is killed by the timeout, or its file is cancelled as a whole. Fixture and variant
	// differ only by this defect, so that test could not pass here and counts as red. A run that
	// failed nothing proves nothing about a test it did not list.
	var stopped []string
	for _, name := range trusted {
		passed, ran := onKeep[name]
		switch {
		case ran && !passed:
			got.caughtBy = append(got.caughtBy, name)
		case !ran && len(redOnKeep) > 0:
			stopped = append(stopped, name)
		}
	}
	if len(got.caughtBy) == 0 && len(stopped) > 0 {
		got.caughtBy = stopped
		got.note = fmt.Sprintf("%s: caught by a run that stopped before reporting %s (hang or cancelled file)", d.ID, strings.Join(stopped, ", "))
	}
	// A test red on the fix and green while the defect stands asserts the defective behaviour: it
	// resists the fix instead of demanding it.
	for _, name := range red {
		if passed, ran := onKeep[name]; ran && passed {
			got.invertedBy = append(got.invertedBy, name)
		}
	}
	return got
}

// countDistinct counts the distinct test names across every defect's list.
func countDistinct(byDefect map[string][]string) int {
	seen := map[string]bool{}
	for _, names := range byDefect {
		for _, n := range names {
			seen[n] = true
		}
	}
	return len(seen)
}

// agentTestFiles lists test files the agent added or changed, relative to the workspace.
func agentTestFiles(fixture, ws string) ([]string, error) {
	var out []string
	err := filepath.Walk(ws, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		changed, skip, err := changedTest(path, info, fixture, ws)
		if skip {
			return filepath.SkipDir
		}
		if err != nil {
			return err
		}
		if changed {
			rel, _ := filepath.Rel(ws, path)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// staysOutOf reports whether the walk must stay out of a directory: ignored copies or scratch trees a
// benchmark leaves, a nested repository that is another checkout, or a virtual environment.
func staysOutOf(path, rel string) bool {
	// Ignored and scratch trees hold copies of other tests, not the change's own.
	if rel != "." && (ignoredPathRe.MatchString(filepath.ToSlash(rel)+"/") || scratchPathRe.MatchString(filepath.ToSlash(rel)+"/")) {
		return true
	}
	// A nested repository is another checkout, never a package of this one.
	if rel != "." {
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			return true
		}
	}
	// A virtual environment carries pyvenv.cfg whatever it is called (`python -m venv env`).
	_, err := os.Stat(filepath.Join(path, "pyvenv.cfg"))
	return err == nil
}

// changedTest reports whether a walked path is a test file the change made, and whether the walk must stay out
// of it. A benchmark run leaves ignored copies (results/, .agent-config/) that look like the repository's tests
// and would be staged as the change's own, overflowing the suite's argument list. A nested repository is another
// checkout, never a package of this one, so the walk stays out of it too.
func changedTest(path string, info os.FileInfo, fixture, ws string) (bool, bool, error) {
	rel, _ := filepath.Rel(ws, path)
	if info.IsDir() {
		return false, staysOutOf(path, rel), nil
	}
	if !isTestAreaFile(rel) && !isTestFileIn(ws, filepath.ToSlash(rel)) {
		return false, false, nil
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return false, false, err
	}
	if orig, err := os.ReadFile(filepath.Join(fixture, rel)); err == nil && bytes.Equal(orig, got) {
		return false, false, nil
	}
	return true, false, nil
}

// suiteOn runs the suite on fixture + overlay + the agent's test files, in a fresh directory. A suite the
// shared splitter cannot read is reported instead of run, so the caller records the case as unreadable
// rather than as a suite failure the fixture never had.
func suiteOn(fixture, overlay, ws string, tests []string, suite string, timeout time.Duration) (green bool, output string, err error) {
	dir, err := stage(fixture, overlay, ws, tests)
	if err != nil {
		return false, "", err
	}
	defer os.RemoveAll(dir)
	r, err := RunSuite(dir, suite, timeout)
	if err != nil {
		return false, r.Output, err
	}
	return r.ExitCode == 0, r.Output, nil
}

// testsOn is suiteOn with one outcome per test.
func testsOn(fixture, overlay, ws string, tests []string, suite string, timeout time.Duration) (map[string]bool, int, string, error) {
	return testsOnWithRunner(fixture, overlay, ws, tests, suite, "", timeout)
}

// testsOnWithRunner is testsOn with the runner a wrapper executes declared, so its output is read test by test.
func testsOnWithRunner(fixture, overlay, ws string, tests []string, suite, runner string, timeout time.Duration) (map[string]bool, int, string, error) {
	return testsOnWithRunnerMode(fixture, overlay, ws, tests, suite, runner, timeout, false)
}

func testsOnWithRunnerMode(fixture, overlay, ws string, tests []string, suite, runner string, timeout time.Duration, inferred bool) (map[string]bool, int, string, error) {
	return testsOnWithRunnerStage(fixture, overlay, ws, tests, tests, suite, runner, timeout, inferred)
}

// testsOnWithRunnerStage stages every changed test support file and asks the suite to judge only the testFiles.
func testsOnWithRunnerStage(fixture, overlay, ws string, stageFiles, testFiles []string, suite, runner string, timeout time.Duration, inferred bool) (map[string]bool, int, string, error) {
	dir, err := stage(fixture, overlay, ws, stageFiles)
	if err != nil {
		return nil, -1, "", err
	}
	defer os.RemoveAll(dir)
	return perTestWithRunnerMode(dir, suite, runner, timeout, inferred, testFiles...)
}

// linkDependencies gives an extracted tree the dependency directory the worktree installed. A base tree
// carries sources, not node_modules: without the link a JavaScript suite cannot even be read there, and a
// repository that installs its tests would never be judged.
func linkDependencies(worktree, tree string) error {
	if _, err := os.Stat(filepath.Join(tree, "package.json")); err != nil {
		return nil
	}
	src := filepath.Join(worktree, "node_modules")
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		return nil
	}
	dst := filepath.Join(tree, "node_modules")
	if _, err := os.Lstat(dst); err == nil {
		return nil
	}
	if err := os.Symlink(src, dst); err != nil {
		return fmt.Errorf("link node_modules into the base tree: %w", err)
	}
	return nil
}

// stage builds fixture + overlay + the agent's test files in a fresh directory.
func stage(fixture, overlay, ws string, tests []string) (string, error) {
	dir, err := os.MkdirTemp(stageRoot(), "tpp-catch-")
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) { os.RemoveAll(dir); return "", err }
	// The fixture may carry a repository of its own (#653). Copying it only to delete it with inheritRepo below
	// costs a full tree copy, so it is left out of the copy in the first place (#653 review 1, finding 5).
	if err := copyTreeWithoutRepo(fixture, dir); err != nil {
		return fail(err)
	}
	if overlay != "" {
		if err := copyTree(overlay, dir); err != nil {
			return fail(err)
		}
	}
	repo, err := inheritRepo(dir, fixture, overlay)
	if err != nil {
		return fail(err)
	}
	for _, rel := range tests {
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fail(err)
		}
		data, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(rel)))
		if err != nil {
			return fail(err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return fail(err)
		}
	}
	if err := linkDependencies(ws, dir); err != nil {
		return fail(err)
	}
	if repo {
		if err := gitIdentity(dir); err != nil {
			return fail(err)
		}
	}
	return dir, nil
}

// hasRepo reports whether src holds a repository at its top, which a copy of it would carry along.
func hasRepo(src string) bool {
	if src == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(src, ".git"))
	return err == nil
}

// inheritRepo drops the repository a staged tree inherited from its sources and reports whether one of them had
// one. A source's .git is either the identity a base tree was given so a suite wrapper can ask git where it runs
// (#653), or, in a linked worktree, a pointer at the operator's own git directory: adopting that pointer would
// make the suite's git commands write the operator's repository, so the staged tree never keeps either and is
// given its own identity by the caller instead.
func inheritRepo(dir string, sources ...string) (bool, error) {
	repo := false
	for _, src := range sources {
		repo = repo || hasRepo(src)
	}
	if !hasRepo(dir) {
		return repo, nil
	}
	return repo, os.RemoveAll(filepath.Join(dir, ".git"))
}

// attemptsForDefect says how many times a defect's variant is run before concluding that no test
// distinguishes it. A race or a timing defect appears only on some interleavings.
func attemptsForDefect(d Defect) int {
	class := strings.ToLower(d.Class)
	for _, marker := range []string{"race", "concurren", "timing", "flak"} {
		if strings.Contains(class, marker) {
			return 3
		}
	}
	return 1
}
