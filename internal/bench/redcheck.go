package bench

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/hookcmd"
)

// RedCheckReport is what the red check found: which test files the agent added or changed, and which of the
// tests they introduce fail on the unmodified code (a witness) or pass there (they pin nothing).
type RedCheckReport struct {
	Suite       string        `json:"suite"`
	Uncollected []Uncollected `json:"uncollected,omitempty"`
	TestFiles   []string      `json:"test_files"`
	Red         []string      `json:"red"`
	PinsNothing []string      `json:"pins_nothing"`
	// NewCode names the identifiers the changed tests reference and the base commit does not define. They are
	// the reason a package a change introduces cannot be judged by running its tests against base at all.
	NewCode []string `json:"new_code,omitempty"`
}

// RedCheck runs the tests added or changed in the repository holding dir against the code its HEAD commit
// holds, so an edit to the source never decides the verdict. A test is new when its name does not exist when
// HEAD's own tests run, which covers a new row added to an existing table test. An empty suite is inferred
// from the repository: the Go packages or Node files that hold the changed tests.
func RedCheck(dir, suite string, timeout time.Duration) (RedCheckReport, error) {
	return redCheckAt(dir, suite, "", "HEAD", nil, timeout)
}

// RedCheckWithRunner is RedCheck with the runner a --suite wrapper executes declared, so its output is read
// test by test instead of as one whole-suite result.
func RedCheckWithRunner(dir, suite, runner string, timeout time.Duration) (RedCheckReport, error) {
	return redCheckAt(dir, suite, runner, "HEAD", nil, timeout)
}

// RedCheckAt asks RedCheck's question of another revision: the code rev holds, and the tests the working tree
// changed against it. rev may name a tree, because the TSP loop judges a later round against a snapshot of the
// code its last fix left, which no commit holds.
func RedCheckAt(dir, suite, rev string, timeout time.Duration) (RedCheckReport, error) {
	return redCheckAt(dir, suite, "", rev, nil, timeout)
}

// RedCheckAtWithRunner is RedCheckAt with the runner a --suite wrapper executes declared.
func RedCheckAtWithRunner(dir, suite, runner, rev string, timeout time.Duration) (RedCheckReport, error) {
	return redCheckAt(dir, suite, runner, rev, nil, timeout)
}

// RedCheckRange asks the same question for a commit range: the candidate is `base...HEAD`, so the code
// the change started from is base, and the tests are the ones the range touched. Reading HEAD's tree
// instead would compare a commit against itself and report that no test came with it.
func RedCheckRange(dir, suite, base string, changed []string, timeout time.Duration) (RedCheckReport, error) {
	return RedCheckRangeWithRunner(dir, suite, "", base, changed, timeout)
}

// RedCheckRangeWithRunner is RedCheckRange with the runner a --suite wrapper executes declared.
func RedCheckRangeWithRunner(dir, suite, runner, base string, changed []string, timeout time.Duration) (RedCheckReport, error) {
	tests := make([]string, 0, len(changed))
	for _, p := range changed {
		if isTestFile(p) {
			tests = append(tests, p)
		}
	}
	if len(tests) == 0 {
		return RedCheckReport{Suite: suite, TestFiles: []string{}}, nil
	}
	return redCheckAt(dir, suite, runner, base, tests, timeout)
}

func redCheckAt(dir, suite, runner, rev string, agentFiles []string, timeout time.Duration) (RedCheckReport, error) {
	rep, _, _, _, err := redCheckDetailWithRunner(dir, suite, runner, rev, agentFiles, timeout)
	return rep, err
}

// redCheckDetail is redCheckAt with the two outcome maps it compares: the tests rev's own code ran, and the
// same tests with the change's files. Falsify needs the first map to tell a new test from an existing one,
// which the report alone cannot say.
func redCheckDetail(dir, suite, rev string, agentFiles []string, timeout time.Duration) (rep RedCheckReport, before, after map[string]bool, out string, err error) {
	return redCheckDetailWithRunner(dir, suite, "", rev, agentFiles, timeout)
}

// redCheckDetailWithRunner is redCheckDetail with the runner a --suite wrapper executes declared.
func redCheckDetailWithRunner(dir, suite, runner, rev string, agentFiles []string, timeout time.Duration) (rep RedCheckReport, before, after map[string]bool, out string, err error) {
	root, head, files, err := redCheckTree(dir, rev, agentFiles, suite != "")
	if err != nil {
		return rep, nil, nil, "", err
	}
	defer discardTree(head)
	rep.TestFiles = files
	if err := cargoInlineFailure(root, suite, timeout); err != nil {
		return rep, nil, nil, "", err
	}
	if len(files) == 0 {
		return rep, nil, nil, "", nil
	}
	if suite == "" {
		return redCheckInferred(rep, head, root, files, runner, timeout)
	}
	rep.Suite = suite
	// A python run that would import the tree's own packages from another checkout judges that tree, never this
	// one: it is refused before it runs, whatever its report would say (#682).
	if leaked := foreignPythonImport(head, suite); leaked != "" {
		return rep, nil, nil, "", NoOutcome(fmt.Sprintf("the judged tree at %s would import %s, which is outside it: "+
			"the interpreter that runs the suite reads another checkout's packages, so its report cannot settle a "+
			"change in this tree", head, leaked))
	}
	run := runFiles(root, files)
	before, after, out, err = runSuites(head, root, run, suite, runner, timeout, false)
	if err != nil {
		return rep, before, after, out, err
	}
	rep.Uncollected = pytestUncollected(out)
	if newCode, kept := pythonNewCode(root, rep.Uncollected); len(newCode) > 0 {
		rep.NewCode = append(rep.NewCode, newCode...)
		sort.Strings(rep.NewCode)
		rep.Uncollected = kept
	}
	// Without one outcome per test name (a build failure, a runner the parser cannot read) nothing is known about
	// any single test, and a failed build must never read as a red witness.
	if _, wholeSuite := after["suite"]; len(after) == 0 || (len(after) == 1 && wholeSuite) {
		return rep, before, after, out, suiteCause(noOutcomes(&rep, root, suite, runner, files, timeout, out), false, suite, out)
	}
	if err = judgeReport(&rep, root, head, suite, runner, declaredWrapper(suite, runner), files, before, after, out, timeout); err != nil {
		return rep, before, after, out, err
	}
	return rep, before, after, out, nil
}

// redCheckInferred runs one suite per runner group the change's files need, merging the outcomes of every group
// that can be judged and naming the files whose runner is unknown (#825).
func redCheckInferred(rep RedCheckReport, head, root string, files []string, runner string, timeout time.Duration) (outRep RedCheckReport, before, after map[string]bool, out string, err error) {
	groups, unsupported := inferRedCheckGroups(root, files)
	if len(groups) == 0 {
		rep.Uncollected = unsupported
		if len(unsupported) > 0 {
			return rep, nil, nil, "", unjudgeable("inferred suite", "", unsupported)
		}
		return rep, nil, nil, "", errCannotInferSuite
	}
	var suites, allRed, allPins, allNew []string
	allUncollected := append([]Uncollected{}, unsupported...)
	anyJudged := false
	for _, group := range groups {
		if leaked := foreignPythonImport(head, group.suite); leaked != "" {
			return rep, nil, nil, "", NoOutcome(fmt.Sprintf("the judged tree at %s would import %s, which is outside it: "+
				"the interpreter that runs the suite reads another checkout's packages, so its report cannot settle a "+
				"change in this tree", head, leaked))
		}
		gBefore, gAfter, gOut, gErr := runSuites(head, root, runFiles(root, group.files), group.suite, runner, timeout, true)
		if gErr != nil {
			return rep, gBefore, gAfter, gOut, gErr
		}
		out = gOut
		groupRep := RedCheckReport{Suite: group.suite, TestFiles: files}
		groupRep.Uncollected = pytestUncollected(gOut)
		groupRep.NewCode, groupRep.Uncollected = pythonNewCode(root, groupRep.Uncollected)
		witnessSuite := scopedGoSuite(root, group.suite, group.files)
		if _, wholeSuite := gAfter["suite"]; len(gAfter) == 0 || (len(gAfter) == 1 && wholeSuite) {
			if len(groupRep.NewCode) == 0 {
				packages, werr := witness(root, witnessSuite, runner, group.files, timeout, gOut)
				if werr != nil {
					return rep, gBefore, gAfter, gOut, werr
				}
				groupRep.NewCode = packages
			}
			if len(groupRep.NewCode) == 0 {
				if len(groupRep.Uncollected) > 0 {
					allUncollected = append(allUncollected, groupRep.Uncollected...)
					continue
				}
				return rep, gBefore, gAfter, gOut, suiteCause(unjudgeable(group.suite, gOut, groupRep.Uncollected), true, group.suite, gOut)
			}
			allNew = append(allNew, groupRep.NewCode...)
			allUncollected = append(allUncollected, groupRep.Uncollected...)
			anyJudged = true
			suites = append(suites, group.suite)
			continue
		}
		if err := judgeReport(&groupRep, root, head, witnessSuite, runner, declaredWrapper(group.suite, runner), group.files, gBefore, gAfter, gOut, timeout); err != nil {
			return rep, gBefore, gAfter, gOut, err
		}
		allRed = append(allRed, groupRep.Red...)
		allPins = append(allPins, groupRep.PinsNothing...)
		allNew = append(allNew, groupRep.NewCode...)
		allUncollected = append(allUncollected, groupRep.Uncollected...)
		anyJudged = true
		suites = append(suites, group.suite)
		if before == nil {
			before = map[string]bool{}
		}
		if after == nil {
			after = map[string]bool{}
		}
		for name, passed := range gBefore {
			before[name] = passed
		}
		for name, passed := range gAfter {
			after[name] = passed
		}
	}
	if len(suites) == 0 {
		rep.Uncollected = allUncollected
		err := unjudgeable("inferred suite", "", allUncollected)
		if len(groups) == 1 {
			err = suiteCause(unjudgeable(groups[0].suite, out, allUncollected), true, groups[0].suite, out)
		}
		return rep, before, after, out, err
	}
	rep.Suite = strings.Join(suites, "; ")
	rep.Uncollected = allUncollected
	if !anyJudged {
		return rep, before, after, out, unjudgeable(rep.Suite, "", allUncollected)
	}
	rep.Red = uniqueSorted(allRed)
	rep.PinsNothing = uniqueSorted(allPins)
	rep.NewCode = uniqueSorted(allNew)
	return rep, before, after, out, nil
}

var errCannotInferSuite = errors.New("cannot infer how to run the changed tests: pass --suite")

func uniqueSorted(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}

// redCheckGroup is one inferred runner and the files it runs.
type redCheckGroup struct {
	suite string
	files []string
}

// inferRedCheckGroups groups the changed test files by the runner each one needs, and names every file whose
// runner is unknown with the reason it cannot be judged (#825).
func inferRedCheckGroups(root string, files []string) (groups []redCheckGroup, uncollected []Uncollected) {
	var goFiles, pyFiles, nodeFiles, otherFiles []string
	for _, file := range files {
		switch {
		case strings.HasSuffix(file, "_test.go"):
			goFiles = append(goFiles, file)
		case strings.HasSuffix(file, ".py"):
			pyFiles = append(pyFiles, file)
		case isNodeTestPath(file):
			nodeFiles = append(nodeFiles, file)
		default:
			otherFiles = append(otherFiles, file)
		}
	}
	if len(goFiles) > 0 {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			if suite, ok := goSuite(root, goFiles); ok {
				groups = append(groups, redCheckGroup{suite: suite, files: goFiles})
			}
		} else {
			for _, file := range goFiles {
				uncollected = append(uncollected, Uncollected{File: file, Reason: "no go.mod found for Go test"})
			}
		}
	}
	if len(pyFiles) > 0 {
		suite := pytestInterpreter(root, pyFiles) + " -m pytest " + strings.Join(pyFiles, " ")
		groups = append(groups, redCheckGroup{suite: suite, files: pyFiles})
	}
	if len(nodeFiles) > 0 {
		if _, err := os.Stat(filepath.Join(root, "package.json")); err == nil {
			if suite, ok := nodeSuite(root, nodeFiles); ok {
				groups = append(groups, redCheckGroup{suite: suite, files: nodeFiles})
			}
		} else {
			var plain, typed []string
			for _, file := range nodeFiles {
				switch path.Ext(file) {
				case ".js", ".mjs", ".cjs":
					plain = append(plain, file)
				default:
					typed = append(typed, file)
				}
			}
			if len(plain) > 0 {
				groups = append(groups, redCheckGroup{suite: "node --test " + strings.Join(plain, " "), files: plain})
			}
			for _, file := range typed {
				uncollected = append(uncollected, Uncollected{File: file, Reason: "no known test runner for " + path.Ext(file) + " without a package.json"})
			}
		}
	}
	for _, file := range otherFiles {
		ext := path.Ext(file)
		if ext == "" {
			ext = "file"
		}
		uncollected = append(uncollected, Uncollected{File: file, Reason: "no known test runner for " + ext})
	}
	return groups, uncollected
}

func isNodeTestPath(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".mts", ".cts":
		return true
	}
	return false
}

// judgeReport names what the change's run at base settled: the new-code packages a build failure hides, or the
// tests the change made red and the new ones that pin nothing.
func judgeReport(rep *RedCheckReport, root, head, suite, runner string, wrapper bool, files []string, before, after map[string]bool, out string, timeout time.Duration) error {
	// One package that does not build at base hides inside an aggregate run: its tests never report, so they cannot
	// fail, and the other packages keep the report looking judged. A test that cannot be built at base cannot pass
	// there either, so it is a witness when the change itself compiles and passes it.
	if len(rep.Red) == 0 && strings.Contains(out, "[build failed]") {
		packages, err := witness(root, suite, runner, files, timeout, out)
		if err != nil {
			return err
		}
		if len(packages) > 0 {
			rep.NewCode = append(rep.NewCode, packages...)
			sort.Strings(rep.NewCode)
			return nil
		}
	}
	if wrapper {
		// A declared wrapper's report is what its author chose to print, so only the change's own test files can
		// witness it (#653 review 1, finding 2). A declaration that names the runner the command already is never
		// takes this path: the built-in report is complete (#653 review 2, C1).
		red, pins, err := judgeDeclaredTests(root, head, runner, files, before, after)
		if err != nil {
			return err
		}
		rep.Red, rep.PinsNothing = red, pins
		return nil
	}
	rep.Red, rep.PinsNothing = judgeTests(before, after)
	return nil
}

// redCheckTree extracts the base tree a red check judges and names the change's test files, cleaning up its
// own temporary tree when anything before the caller's defer fails. needsRepo is set only when the caller supplied
// the suite: a built-in runner never asks git where it is, and giving the tree an identity costs a full copy of
// the sources plus the commit that records them (#653 review 1, finding 5).
func redCheckTree(dir, rev string, agentFiles []string, needsRepo bool) (root, head string, files []string, err error) {
	top, err := repoGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", nil, fmt.Errorf("not inside a git repository: %s", strings.TrimSpace(top))
	}
	root = strings.TrimSpace(top)
	if head, err = os.MkdirTemp("", "tsp-redcheck-"); err != nil {
		return "", "", nil, err
	}
	if err = extractRev(root, rev, head); err != nil {
		discardTree(head)
		return "", "", nil, err
	}
	if err = linkDependencies(root, head); err != nil {
		discardTree(head)
		return "", "", nil, err
	}
	// The suite runs in this tree, so git must answer about it when a caller-supplied suite may ask where it is:
	// a wrapper gets the extracted tree, never the operator's checkout (#653).
	if needsRepo {
		if err = gitIdentity(head); err != nil {
			discardTree(head)
			return "", "", nil, err
		}
	}
	files = agentFiles
	if files == nil {
		if files, err = agentTestFiles(head, root); err != nil {
			discardTree(head)
			return "", "", nil, err
		}
	}
	return root, head, files, nil
}

// runFiles are the changed tests a base run executes: the ones git knows, plus an ignored witness the record
// still has to name, never a copied repository that declares its own module.
func runFiles(root string, files []string) []string {
	known := gitKnownFiles(root)
	if known == nil {
		return files
	}
	var kept []string
	for _, f := range files {
		if !known[filepath.ToSlash(f)] && inNestedModule(root, path.Dir(f)) {
			continue
		}
		kept = append(kept, f)
	}
	if len(kept) == 0 {
		return files
	}
	return kept
}

// inNestedModule reports whether dir sits under a module of its own: a copied repository is not a package of the
// module the run happens in, and `go test` refuses to build it from here.
func inNestedModule(root, dir string) bool {
	for dir != "." && dir != "/" && dir != "" {
		if _, err := os.Stat(filepath.Join(root, dir, "go.mod")); err == nil {
			return true
		}
		next := path.Dir(dir)
		if next == dir {
			break
		}
		dir = next
	}
	return false
}

// runSuites runs the suite at HEAD and again with the change's test files: the two outcomes judgeTests compares.
// Both runs of an inferred suite carry the same -run filter, which is why it is built here and not in the inferred
// suite: the report names the whole suite the record stores and the loop replays.
func runSuites(head, root string, files []string, suite, runner string, timeout time.Duration, inferred bool) (before, after map[string]bool, out string, err error) {
	run := suite
	if inferred {
		run = scopedGoSuite(root, suite, files)
	}
	before, _, out, err = perTestWithRunnerMode(head, run, runner, timeout, inferred)
	if err != nil {
		return nil, nil, out, shadowedTreeCause(err, "base")
	}
	after, _, out, err = testsOnWithRunnerMode(head, "", root, files, run, runner, timeout, inferred)
	if err != nil {
		return nil, nil, out, shadowedTreeCause(err, "base")
	}
	return before, after, out, nil
}

// shadowedTreeCause turns a run refused because the tree shadows the runner into the unjudgeable cause that
// names the tree and the module, so its output is never read as a report; any other error passes through.
func shadowedTreeCause(err error, tree string) error {
	var shadow runnerShadowedError
	if !errors.As(err, &shadow) {
		return err
	}
	return NoOutcome(fmt.Sprintf("the tree at %s %s", tree, shadow.refusal()))
}

// witness names the packages whose changed tests the base commit cannot build, when the change's own code
// compiles and passes them.
func witness(root, suite, runner string, files []string, timeout time.Duration, out string) ([]string, error) {
	if len(files) == 0 {
		return nil, nil
	}
	return newCodeWitness(root, suite, runner, files, timeout, out)
}

// noOutcomes reports the new-code witness a build failure names, or why the suite yielded no per-test outcome.
// A package the change creates cannot compile at base: its tests name symbols base never defined. That is a
// witness only when the change's own code compiles the same tests.
func noOutcomes(rep *RedCheckReport, root, suite, runner string, files []string, timeout time.Duration, out string) error {
	packages, err := witness(root, suite, runner, files, timeout, out)
	if err != nil {
		return err
	}
	if len(packages) > 0 {
		rep.NewCode = append(rep.NewCode, packages...)
		sort.Strings(rep.NewCode)
		return nil
	}
	if len(rep.NewCode) > 0 {
		return nil
	}
	return unjudgeable(suite, out, rep.Uncollected)
}

// unjudgeable explains why a suite yielded no per-test outcome, preferring what the runner said it could not
// collect over the tail of its output.
func unjudgeable(suite, out string, uncollected []Uncollected) error {
	detail := tail(out, 600)
	if len(uncollected) > 0 {
		var diagnostics []string
		for _, file := range uncollected {
			diagnostics = append(diagnostics, "could not collect: "+file.File+" ("+file.Reason+")")
		}
		detail = strings.Join(diagnostics, "; ") + `; select the project environment with --suite "<venv>/bin/python -m pytest ..."`
	}
	return NoOutcome(fmt.Sprintf("the changed tests could not be run test by test with %q: %s", suite, detail))
}

// noOutcomeError says a suite ran but named no usable per-test outcome for the change's tests. It is the only
// condition a verdict calls unjudgeable: every other failure — no repository, a tree that cannot be extracted, a
// run the cap cut — keeps the reporting it always had (#653 review 1, finding 7). It is a value type so
// errors.As can find it.
type noOutcomeError struct{ msg string }

func (e noOutcomeError) Error() string { return e.msg }

// NoOutcome is the error a suite that ran but named no usable per-test outcome returns. Only it is reported as an
// unjudgeable verdict: an unreadable repository, an unreadable tree or a cut run are failures, not a suite the
// check could not read (#653 review 1, finding 7).
func NoOutcome(msg string) error { return noOutcomeError{msg: msg} }

// IsNoOutcome reports whether err says the suite ran but yielded no usable per-test outcome.
func IsNoOutcome(err error) bool {
	var noOutcome noOutcomeError
	return errors.As(err, &noOutcome)
}

// judgeDeclaredTests judges a wrapper's report, where the parser sees only what the wrapper chose to print. A
// test can witness the change only if a test file the change added or modified defines it, and a changed test
// the report does not name leaves the run unjudgeable. Inferring newness from a missing entry would read the
// wrapper's own filtering — a `grep`, a `tail` — as a change that came with an unrelated red test (#653
// review 1, finding 2).
func judgeDeclaredTests(root, base, runner string, files []string, before, after map[string]bool) (red, pins []string, err error) {
	keys, err := declaredKeys(root, base, runner, files, before, after)
	if err != nil {
		return nil, nil, err
	}
	for _, key := range keys {
		passed := after[key]
		if passedAtBase, seenAtBase := before[key]; seenAtBase {
			// The same name ran at base: only a pass there turning into a failure names the change, and a test
			// that already failed there pins nothing about it.
			if passedAtBase && !passed {
				red = append(red, key)
			}
			continue
		}
		if passed {
			pins = append(pins, key)
			continue
		}
		red = append(red, key)
	}
	sort.Strings(red)
	sort.Strings(pins)
	return red, pins, nil
}

// declaredKeys names the report entries the change's own test files own. A changed test the report does not name
// cannot be judged at all, so it is an error rather than an absent witness.
func declaredKeys(root, base, runner string, files []string, before, after map[string]bool) ([]string, error) {
	matcher, err := reportMatcher(runner)
	if err != nil {
		return nil, err
	}
	var keys []string
	seen := map[string]bool{}
	add := func(key string) {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	for _, file := range files {
		defined := definedTestsIn(root, file)
		atBase := definedTestsIn(base, file)
		for test := range defined {
			found := matcher(file, test, after)
			if len(found) == 0 {
				return nil, NoOutcome(fmt.Sprintf("the report does not name %s, which %s defines: a declared runner must print every test's outcome rather than a filtered report", test, file))
			}
			if atBase[test] && len(matcher(file, test, before)) == 0 {
				return nil, NoOutcome(fmt.Sprintf("the report does not name %s at base, so whether the change made it fail is unknown: a declared runner must print every test's outcome rather than a filtered report", test))
			}
			for _, key := range found {
				add(key)
			}
		}
	}
	// A subtest is named after the test that defines it, so it belongs to the same changed file.
	for name := range after {
		for _, key := range keys {
			if strings.HasPrefix(name, key+"/") {
				add(name)
			}
		}
	}
	return keys, nil
}

// reportMatcher finds the report entries a test file's test owns. A runner whose report names no file cannot
// tie an outcome to the change's test files, so a wrapper around it stays unjudgeable instead of guessing.
func reportMatcher(runner string) (func(file, test string, report map[string]bool) []string, error) {
	suffix := func(file, test string, report map[string]bool) []string {
		var found []string
		for name := range report {
			parts := strings.SplitN(name, "::", 2)
			if len(parts) != 2 || (parts[0] != file && !strings.HasSuffix(parts[0], "/"+file)) {
				continue
			}
			// pytest reports a parametrized test as `test_x[case]`, and a method as `Class::test_x`: the parameter
			// part is not part of the definition the file holds.
			last := name[strings.LastIndex(name, "::")+2:]
			if last == test || strings.HasPrefix(last, test+"[") {
				found = append(found, name)
			}
		}
		return found
	}
	switch runner {
	case "pytest":
		return suffix, nil
	case "go test":
		return func(file, test string, report map[string]bool) []string {
			dir := path.Dir(file)
			var found []string
			for name := range report {
				pkg, ok := strings.CutSuffix(name, "."+test)
				if !ok {
					continue
				}
				if dir != "." && !strings.HasSuffix(pkg, "/"+dir) {
					continue
				}
				found = append(found, name)
			}
			return found
		}, nil
	}
	return nil, NoOutcome(fmt.Sprintf("a %q report names no test file, so no witness can be tied to the change's test files: declare a runner that prints each test with its file (go test or pytest)", runner))
}

var (
	goTestDefinition     = regexp.MustCompile(`(?m)^func (Test[\p{L}\p{Nd}_]*)\s*\(`)
	pytestTestDefinition = regexp.MustCompile(`(?m)^\s*(?:async\s+)?def\s+(test_[\p{L}\p{Nd}_]*)\s*\(`)
)

// definedTestsIn names the tests one test file defines, read from the change's own files: a wrapper's report is
// only what the wrapper chose to print.
func definedTestsIn(root, file string) map[string]bool {
	// files come from git, but the path is still kept inside the tree it was named in.
	clean := filepath.Clean(filepath.FromSlash(file))
	if clean == ".." || filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return nil
	}
	body, err := os.ReadFile(filepath.Join(root, clean))
	if err != nil {
		return nil
	}
	var definition *regexp.Regexp
	switch {
	case strings.HasSuffix(file, "_test.go"):
		definition = goTestDefinition
	case strings.HasSuffix(file, ".py"):
		definition = pytestTestDefinition
	default:
		return nil
	}
	names := map[string]bool{}
	for _, m := range definition.FindAllStringSubmatch(string(body), -1) {
		names[m[1]] = true
	}
	return names
}

// judgeTests names the tests the change made red and the new tests that pin nothing, comparing the run at base
// with the run that carries the change's tests.
func judgeTests(before, after map[string]bool) (red, pins []string) {
	for name, passed := range after {
		if newParentCovers(after, before, name) {
			continue
		}
		if hasOwnName(before, name) {
			// A test that existed keeps its name when the agent adds a row to it without a subtest. It passed at
			// HEAD and fails with the agent's version on the same code: the agent's change made it red.
			if before[name] && !passed {
				red = append(red, name)
			}
			continue
		}
		if passed {
			pins = append(pins, name)
		} else {
			red = append(red, name)
		}
	}
	sort.Strings(red)
	sort.Strings(pins)
	return red, pins
}

// cargoInlineFailure reports the inline Rust unit tests Cargo cannot judge as file-scoped witnesses.
func cargoInlineFailure(root, suite string, timeout time.Duration) error {
	argv, _, err := perTestCommand(suite)
	if err != nil || len(argv) < 2 || argv[0] != "cargo" || argv[1] != "test" {
		return nil
	}
	_, out := runCapture(root, argv, timeout)
	if name, sawFile := cargoUnsupportedName(out); name != "" {
		return fmt.Errorf("%s: inline Rust unit tests are not supported; move the test to tests/", name)
	} else if sawFile {
		return nil
	}
	if name := cargoInlineName(root, cargoFailures(out)); name != "" {
		return fmt.Errorf("%s: inline Rust unit tests are not supported; move the test to tests/", name)
	}
	return nil
}

// cargoUnsupportedName names the first failing test Cargo ran from a file that is not a file-scoped witness.
// sawFile reports whether Cargo named any file at all: --quiet hides the headings.
func cargoUnsupportedName(out string) (name string, sawFile bool) {
	unsupported := false
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 2 && fields[0] == "Running" {
			file := fields[1]
			if file == "unittests" {
				file = fields[2]
			}
			unsupported, sawFile = !isTestFile(file), true
		}
		if m := cargoLine.FindStringSubmatch(strings.TrimSpace(line)); unsupported && m != nil && m[2] == "FAILED" {
			return m[1], true
		}
	}
	return "", sawFile
}

// cargoFailures is what Cargo reported per test, with every `--- FAILED` line marked failed.
func cargoFailures(out string) map[string]bool {
	failures := parseCargo(out)
	for _, line := range strings.Split(out, "\n") {
		if name, failed := strings.CutSuffix(strings.TrimSpace(line), " --- FAILED"); failed {
			failures[name] = false
		}
	}
	return failures
}

// cargoInlineName finds the first failing test name that is also defined as a unit test outside the supported
// test paths.
func cargoInlineName(root string, failures map[string]bool) string {
	var inline string
	_ = filepath.WalkDir(root, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if entry.Name() == "target" || entry.Name() == ".git" || entry.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if name := inlineNameInFile(root, p, failures); name != "" && (inline == "" || name < inline) {
			inline = name
		}
		return nil
	})
	return inline
}

// inlineNameInFile is the inline unit test name one source file defines and the run reports failed, if any.
func inlineNameInFile(root, p string, failures map[string]bool) string {
	rel, _ := filepath.Rel(root, p)
	if !strings.HasSuffix(rel, ".rs") || isTestFile(rel) {
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var inline string
	for _, m := range cargoUnitTest.FindAllStringSubmatch(string(data), -1) {
		for name, passed := range failures {
			if !passed && (name == m[1] || strings.HasSuffix(name, "::"+m[1])) && (inline == "" || name < inline) {
				inline = name
			}
		}
	}
	return inline
}

// newCodeWitness names the packages whose changed tests cannot be built from the base commit at all. The answer
// needs the change's own code to compile and pass those same tests, so a test that is broken against the change
// too stays unjudgeable instead of being excused.
func newCodeWitness(root, suite, runner string, files []string, timeout time.Duration, baseOut string) ([]string, error) {
	if allPythonFiles(files) {
		// Python imports are classified by definition in the working tree, not by a Go package name.
		return nil, nil
	}
	own, _, _, err := perTestWithRunner(root, suite, runner, timeout, files...)
	if errors.Is(err, errSuiteTimedOut) {
		return nil, err
	}
	var shadow runnerShadowedError
	if errors.As(err, &shadow) {
		// The change's own tree shadows the runner, so its run named no outcome either: never read the base's
		// output through it, and never let it stand as new code (#658).
		return nil, shadowedTreeCause(err, "HEAD")
	}
	if err != nil || !everyTestPasses(own) {
		return nil, nil
	}
	packages := packagesNamedByFailure(files, baseOut)
	sort.Strings(packages)
	return packages, nil
}

// everyTestPasses reports whether the change's own code ran each of its tests and all of them
// passed. A single outcome for the whole run means the tests did not build, and a failure says
// nothing about the base commit, so neither case is a witness.
func everyTestPasses(own map[string]bool) bool {
	if len(own) == 0 {
		return false
	}
	if _, whole := own["suite"]; whole {
		return false
	}
	for _, passed := range own {
		if !passed {
			return false
		}
	}
	return true
}

// packagesNamedByFailure keeps the directories the base commit's failure actually names: a build
// error names the test file, and a package the change created names the missing directory.
func packagesNamedByFailure(files []string, baseOut string) []string {
	seen := map[string]bool{}
	var packages []string
	for _, file := range files {
		dir := path.Dir(file)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if failureNames(dir, file, baseOut) {
			packages = append(packages, dir)
		}
	}
	return packages
}

// failureNames reports whether the failure output mentions this file or its directory.
func failureNames(dir, file, baseOut string) bool {
	if strings.Contains(baseOut, path.Base(file)) {
		return true
	}
	if dir == "." {
		return false
	}
	return strings.Contains(baseOut, "/"+dir) || strings.Contains(baseOut, `"`+dir+`"`)
}

var cargoUnitTest = regexp.MustCompile(`(?s)#\[\s*test\s*\]\s*(?:#\[[^\]]*\]\s*)*(?:pub\s+)?(?:async\s+)?fn\s+([A-Za-z_][A-Za-z_0-9]*)\s*\(`)

// hasOwnName reports whether name ran at HEAD, whatever its outcome there.
func hasOwnName(before map[string]bool, name string) bool {
	_, ok := before[name]
	return ok
}

// newParentCovers reports whether name is a subtest whose parent is itself new: the parent's verdict already
// says everything about it. A new subtest under a parent that existed at HEAD is judged on its own.
func newParentCovers(after, before map[string]bool, name string) bool {
	parent := parentTest(name)
	if parent == "" {
		return false
	}
	_, existed := before[parent]
	_, ran := after[parent]
	return ran && !existed
}

// parentTest is the top-level test a subtest belongs to: "pkg.TestX/case" and "describe/it" both name their
// parent before the first slash that follows the test name, never a slash inside a Go package path.
func parentTest(name string) string {
	start := 0
	if i := strings.Index(name, ".Test"); i >= 0 {
		start = i + 1
	}
	j := strings.Index(name[start:], "/")
	if j < 0 {
		return ""
	}
	return name[:start+j]
}

func allPlainJavaScript(files []string) bool {
	for _, f := range files {
		switch path.Ext(f) {
		case ".js", ".mjs", ".cjs":
		default:
			return false
		}
	}
	return true
}

func allPythonFiles(files []string) bool {
	if len(files) == 0 {
		return false
	}
	for _, f := range files {
		if !strings.HasSuffix(f, ".py") {
			return false
		}
	}
	return true
}

var (
	pythonMissingModuleRe = regexp.MustCompile(`No module named ['"]([^'"]+)['"]`)
	pythonMissingNameRe   = regexp.MustCompile(`cannot import name ['"]([^'"]+)['"] from (?:partially initialized module )?['"]([^'"]+)['"]`)
)

// pythonNewCode turns the uncollected collection errors that name code the working tree defines into new_code,
// leaving every other import failure uncollected.
func pythonNewCode(root string, uncollected []Uncollected) (targets []string, kept []Uncollected) {
	seen := map[string]bool{}
	for _, u := range uncollected {
		if target := pythonNewCodeTarget(root, u.Reason); target != "" {
			if !seen[target] {
				seen[target] = true
				targets = append(targets, target)
			}
			continue
		}
		kept = append(kept, u)
	}
	sort.Strings(targets)
	return targets, kept
}

func pythonNewCodeTarget(root, reason string) string {
	if m := pythonMissingNameRe.FindStringSubmatch(reason); m != nil {
		if pythonModuleDefinesName(root, m[2], m[1]) {
			return m[1]
		}
		return ""
	}
	if m := pythonMissingModuleRe.FindStringSubmatch(reason); m != nil {
		if pythonDefinesModule(root, m[1]) {
			return m[1]
		}
		return ""
	}
	return ""
}

// pythonModulePaths locates a module in the working tree's import roots: its source file, or its package
// directory and __init__.py. A module name that names something outside the roots resolves to nothing.
func pythonModulePaths(root, module string) (files, dirs []string) {
	parts := strings.Split(module, ".")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return nil, nil
		}
	}
	for _, importRoot := range pythonImportRoots(root) {
		base := filepath.Join(append([]string{importRoot}, parts...)...)
		if st, err := os.Stat(base + ".py"); err == nil && !st.IsDir() {
			files = append(files, base+".py")
		}
		if st, err := os.Stat(base); err == nil && st.IsDir() {
			dirs = append(dirs, base)
			if init := filepath.Join(base, "__init__.py"); fileExists(init) {
				files = append(files, init)
			}
		}
	}
	return files, dirs
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func pythonDefinesModule(root, module string) bool {
	files, dirs := pythonModulePaths(root, module)
	if len(files) > 0 {
		return true
	}
	for _, dir := range dirs {
		if pythonPackageDir(dir) {
			return true
		}
	}
	return false
}

func pythonModuleDefinesName(root, module, name string) bool {
	if name == "" || strings.ContainsAny(name, `/\
`) {
		return false
	}
	files, dirs := pythonModulePaths(root, module)
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if pythonSourceDefinesName(string(body), name) {
			return true
		}
	}
	for _, dir := range dirs {
		sub := filepath.Join(dir, name)
		if fileExists(sub + ".py") {
			return true
		}
		if st, err := os.Stat(sub); err == nil && st.IsDir() && pythonPackageDir(sub) {
			return true
		}
		if fileExists(filepath.Join(sub, "__init__.py")) {
			return true
		}
	}
	return false
}

func pythonSourceDefinesName(body, name string) bool {
	q := regexp.QuoteMeta(name)
	pattern := `(?m)^[ \t]*(?:(?:async[ \t]+)?def|class)[ \t]+` + q + `\b` +
		`|^[ \t]*` + q + `[ \t]*(?::[^=\n]*)?=` +
		`|^[ \t]*` + q + `[ \t]*:` +
		`|^[ \t]*from[ \t]+\S+[ \t]+import[ \t]+.*\bas[ \t]+` + q + `\b` +
		`|^[ \t]*import[ \t]+.*\bas[ \t]+` + q + `\b`
	return regexp.MustCompile(pattern).MatchString(body)
}

// inferRedCheckSuite picks the command that runs the changed tests: their Go packages, the Python files under
// pytest, or the Node files.
func inferRedCheckSuite(root string, files []string) (string, error) {
	if suite, ok := goSuite(root, files); ok {
		return suite, nil
	}
	if suite, ok := pySuite(root, files); ok {
		return suite, nil
	}
	if suite, ok := nodeSuite(root, files); ok {
		return suite, nil
	}
	return "", errors.New("cannot infer how to run the changed tests: pass --suite")
}

// goSuite is the Go packages the changed tests live in, dropping an ignored copy of another module.
func goSuite(root string, files []string) (string, bool) {
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return "", false
	}
	known := gitKnownFiles(root)
	seen := map[string]bool{}
	var pkgs, all []string
	for _, f := range files {
		if !strings.HasSuffix(f, "_test.go") {
			continue
		}
		pkg := "./" + path.Dir(f)
		if pkg == "./." {
			pkg = "."
		}
		if seen[pkg] {
			continue
		}
		seen[pkg] = true
		all = append(all, pkg)
		// An ignored workspace is not a package of this module: the benchmark's copied repositories made
		// the inferred suite a list the repository does not build. A copied repository declares its own
		// module, which is what tells it apart from an ignored witness the record still has to name.
		if known == nil || known[filepath.ToSlash(f)] || !inNestedModule(root, path.Dir(f)) {
			pkgs = append(pkgs, pkg)
		}
	}
	// Every changed test living under an ignored path still needs a suite: the record reports those
	// witnesses and skips them, which it cannot do without running the suite.
	if len(pkgs) == 0 {
		pkgs = all
	}
	if len(pkgs) == 0 {
		return "", false
	}
	sort.Strings(pkgs)
	return "go test -count=1 " + strings.Join(pkgs, " "), true
}

// scopedGoSuite narrows an inferred Go suite to the tests the change's test files declare, so a package whose
// other tests outlive the cap still gets its new test judged. Only the runs that judge new tests are scoped: the
// inferred suite itself stays whole, because the record stores it and every later round replays that string.
func scopedGoSuite(root, suite string, files []string) string {
	if !strings.HasPrefix(suite, "go test ") {
		return suite
	}
	names := goTestNames(root, files)
	if len(names) == 0 {
		return suite
	}
	return suite + " -run '^(" + strings.Join(names, "|") + ")$'"
}

// goTestNames names the top-level tests the change's Go test files declare: the filter both runs share. A file
// that declares only TestMain yields no name, so the suite falls back to running the whole package.
func goTestNames(root string, files []string) []string {
	fset := token.NewFileSet()
	seen := map[string]bool{}
	var names []string
	for _, f := range files {
		if !strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, filepath.Join(root, f), nil, 0)
		if err != nil {
			continue
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			name := fn.Name.Name
			if strings.HasPrefix(name, "Test") && name != "TestMain" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// pySuite runs the changed Python files under the nearest repository environment.
func pySuite(root string, files []string) (string, bool) {
	var py []string
	for _, f := range files {
		if strings.HasSuffix(f, ".py") {
			py = append(py, f)
		}
	}
	if len(py) == 0 {
		return "", false
	}
	return pytestInterpreter(root, py) + " -m pytest " + strings.Join(py, " "), true
}

// nodeSuite runs the changed JavaScript files through the repository's own runner, or through node when it
// carries no package.json to say how they run.
func nodeSuite(root string, files []string) (string, bool) {
	if data, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		if runner, ok := nodeRunner(data); ok {
			return runner + " " + strings.Join(files, " "), true
		}
		return "node --test " + strings.Join(files, " "), true
	}
	// Node runs plain JavaScript test files as they are, so a repository without a package.json (a Go project
	// carrying a small JS suite) is still judged; TypeScript needs a package.json to say how it runs.
	if len(files) > 0 && allPlainJavaScript(files) {
		return "node --test " + strings.Join(files, " "), true
	}
	return "", false
}

// envAssignment is a NAME=value word a script sets before its command.
var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// nodeRunner reads the test script a package.json declares: the environment set before the runner (NAME=value words,
// cross-env) and npx are dropped, and only jest and vitest say how a Node test file runs.
func nodeRunner(data []byte) (string, bool) {
	var pkg struct{ Scripts map[string]string }
	if json.Unmarshal(data, &pkg) != nil {
		return "", false
	}
	words, err := hookcmd.ShellWords(pkg.Scripts["test"])
	if err != nil || len(words) == 0 {
		return "", false
	}
	for len(words) > 0 && (words[0] == "cross-env" || envAssignment.MatchString(words[0])) {
		words = words[1:]
	}
	if len(words) > 0 && words[0] == "npx" {
		words = words[1:]
	}
	if len(words) == 0 {
		return "", false
	}
	switch words[0] {
	case "jest":
		return "npx jest", true
	case "vitest":
		return "npx vitest run", true
	}
	return "", false
}

// pytestInterpreter uses the nearest repository environment, keeping its absolute path
// because the red check runs against extracted trees without the environment itself.
func pytestInterpreter(root string, files []string) string {
	best, bestDistance := "", int(^uint(0)>>1)
	_ = filepath.WalkDir(root, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		// A linked worktree's environment is often a symlink to the main checkout's: it is still the
		// repository's environment when it resolves to a real virtual environment directory.
		if !entry.IsDir() {
			if entry.Type()&os.ModeSymlink == 0 {
				return nil
			}
			if st, err := os.Stat(p); err != nil || !st.IsDir() {
				return nil
			}
		}
		rel, _ := filepath.Rel(root, p)
		depth := 0
		if rel != "." {
			depth = len(strings.Split(rel, string(filepath.Separator)))
		}
		if entry.Name() == ".git" || entry.Name() == "node_modules" || depth > 3 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if _, err := os.Stat(filepath.Join(p, "pyvenv.cfg")); err != nil {
			return nil
		}
		for _, binary := range []string{"bin/python", "Scripts/python.exe"} {
			candidate := filepath.Join(p, filepath.FromSlash(binary))
			if st, err := os.Stat(candidate); err != nil || st.IsDir() {
				continue
			}
			distance := int(^uint(0) >> 1)
			for _, file := range files {
				r, err := filepath.Rel(filepath.Dir(filepath.Join(root, file)), p)
				if err != nil {
					continue
				}
				d := 0
				if r != "." {
					d = len(strings.Split(r, string(filepath.Separator)))
				}
				if d < distance {
					distance = d
				}
			}
			if distance < bestDistance || (distance == bestDistance && (best == "" || candidate < best)) {
				best, bestDistance = candidate, distance
			}
		}
		if entry.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	if best == "" {
		return "python3"
	}
	return "\"" + strings.ReplaceAll(strings.ReplaceAll(best, "\\", "\\\\"), "\"", "\\\"") + "\""
}

// RepoFreeEnv drops the inherited variables that name a repository's state — its directory, work tree, index,
// object store, common directory or namespace — so a git call answers about the tree it is run in. A pre-commit hook
// exports GIT_DIR, GIT_WORK_TREE and GIT_INDEX_FILE, and with them the check would read — and the suite would write —
// the operator's other checkout instead of the tree --cwd names (#653 review 1). Nothing that says how git behaves
// is dropped: a CI-supplied config (GIT_CONFIG_COUNT, GIT_CONFIG_KEY_n, GIT_CONFIG_VALUE_n, which is how
// safe.directory arrives), GIT_CONFIG_GLOBAL and a ceiling the user set on purpose stay (#653 review 2, W2 and W3).
func RepoFreeEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		if key, _, ok := strings.Cut(entry, "="); ok && namesRepoState(key) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// namesRepoState reports whether a variable names a repository or a part of one, rather than how git should behave.
func namesRepoState(key string) bool {
	switch key {
	case "GIT_DIR",
		"GIT_WORK_TREE",
		"GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_COMMON_DIR",
		"GIT_NAMESPACE":
		return true
	}
	return false
}

// discardTree removes a tree the check built and reports a removal it could not finish: an interrupted run leaves
// a tree that is now a whole repository larger, and a failure nobody reads hides that (#653 review 1, finding 6).
func discardTree(path string) {
	if err := removeTree(path); err != nil {
		fmt.Fprintf(os.Stderr, "tsp: removing the judged tree %s: %v\n", path, err)
	}
}

// repoGit answers about the repository the directory is in, never about one an inherited GIT_DIR names.
func repoGit(dir string, args ...string) (string, error) {
	return gitCommand(dir, RepoFreeEnv(os.Environ()), args...)
}

// gitIdentity gives an extracted tree its own repository, so a suite that asks git where it runs is answered
// about this tree instead of "not a git repository". The repository is created inside the tree and names
// nothing of the operator's: a suite that writes through git writes here alone, never the real worktree,
// index or branches. Its one commit records the tree as it lies, so HEAD resolves and git status reads clean.
// Every call carries identityConfig: the operator's host config may sign commits (a pinentry prompt, or a
// signer that fails), ship hooks through init.templateDir, or otherwise run code none of this asked for (#653
// review 1).
func gitIdentity(tree string) error {
	if _, err := os.Lstat(filepath.Join(tree, ".git")); err == nil {
		return nil
	}
	env := withoutGitRepoVars(os.Environ())
	for _, args := range [][]string{
		append(identityConfig(), "init", "-q"),
		append(identityConfig(), "config", "--local", "user.email", "tsp@localhost"),
		append(identityConfig(), "config", "--local", "user.name", "tsp base tree"),
		append(identityConfig(), "add", "-A"),
		append(identityConfig(), "commit", "-q", "--allow-empty", "-m", "base tree"),
	} {
		if out, err := gitCommand(tree, env, args...); err != nil {
			return fmt.Errorf("give the base tree its own git repository: git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(out))
		}
	}
	return nil
}

// identityConfig turns off the host settings that would sign, prompt, run a hook or copy a template into a tree
// whose repository exists only to answer a suite's `git rev-parse`.
func identityConfig() []string {
	return []string{
		"-c", "commit.gpgsign=false",
		"-c", "tag.gpgsign=false",
		"-c", "core.hooksPath=",
		"-c", "init.templateDir=",
	}
}

// extractRev writes the tree rev records in the repository at root into dst, without its history.
func extractRev(root, rev, dst string) error {
	cmd := exec.Command("git", "-C", root, "archive", "--format=tar", rev)
	cmd.Env = RepoFreeEnv(os.Environ())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	tr := tar.NewReader(stdout)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = cmd.Wait()
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(h.Name))
		if !strings.HasPrefix(target, filepath.Clean(dst)+string(filepath.Separator)) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeSymlink:
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			_ = os.Symlink(h.Linkname, target)
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(h.Mode).Perm()|0o200)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git archive HEAD: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
