package bench

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCargoQuietInlineDiagnostic(t *testing.T) {
	if testing.Short() {
		t.Skip("real cargo runner")
	}
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo unavailable")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "Cargo.toml", "[package]\nname = \"sample\"\nversion = \"0.1.0\"\nedition = \"2021\"\n[lib]\npath = \"lib.rs\"\n")
	writeFile(t, dir, "lib.rs", "#[test]\nfn promise() { assert_eq!(1, 2); }\n")
	_, err := RedCheck(dir, "cargo test --quiet", time.Minute)
	if err == nil || err.Error() != "promise: inline Rust unit tests are not supported; move the test to tests/" {
		t.Fatalf("diagnostic: %v", err)
	}
}

func TestInferPackageTestRunner(t *testing.T) {
	for _, tc := range []struct{ script, want string }{
		{"jest --runInBand", "npx jest a.test.ts"},
		{"npx vitest run --coverage", "npx vitest run a.test.ts"},
		{"vitest", "npx vitest run a.test.ts"},
		{"node scripts/jest-helper.js", "node --test a.test.ts"},
		{"echo jest", "node --test a.test.ts"},
		// The environment a real project sets before its runner is not the runner (#575).
		{"cross-env BROWSERSLIST_IGNORE_OLD_DATA=true jest", "npx jest a.test.ts"},
		{"NODE_ENV=test vitest", "npx vitest run a.test.ts"},
		{"cross-env CI=1 npx jest --ci", "npx jest a.test.ts"},
		{"cross-env CI=1 echo jest", "node --test a.test.ts"},
		{"node --test", "node --test a.test.ts"},
	} {
		t.Run(tc.script, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "package.json", `{"scripts":{"test":"`+tc.script+`"}}`)
			got, err := inferRedCheckSuite(dir, []string{"a.test.ts"})
			if err != nil || got != tc.want {
				t.Fatalf("got %q %v, want %q", got, err, tc.want)
			}
		})
	}
}

// A Go repository can carry a JavaScript suite with no package.json (tsp's own Pi extension test is one). Node
// runs .js, .mjs and .cjs test files as they are, so those are judged with node --test; a TypeScript test still
// needs a package.json to say how it runs.
func TestInferNodeTestsWithoutAPackageJSON(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/x\n\ngo 1.21\n")
	got, err := inferRedCheckSuite(dir, []string{"assets/hosts/pi/tsp.test.mjs", "web/a.test.js", "web/b.test.cjs"})
	if want := "node --test assets/hosts/pi/tsp.test.mjs web/a.test.js web/b.test.cjs"; err != nil || got != want {
		t.Fatalf("got %q %v, want %q", got, err, want)
	}
	if got, err := inferRedCheckSuite(dir, []string{"web/a.test.ts"}); err == nil {
		t.Fatalf("a TypeScript test without a package.json = %q, want the pass --suite refusal", got)
	}
}

// redCheckRepo is a git repository whose HEAD holds a Go module with one defect: Order returns "cab"
// where its contract promises "abc". It also carries an existing table test the agent can extend.
func redCheckRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":        "module example.com/rc\n\ngo 1.21\n",
		"order.go":      "package rc\n\nfunc Order() string { return \"cab\" }\n\nfunc Len() int { return len(Order()) }\n",
		"order_test.go": "package rc\n\nimport \"testing\"\n\nfunc TestLen(t *testing.T) {\n\tfor _, c := range []struct{ name string; want int }{{\"three\", 3}} {\n\t\tt.Run(c.name, func(t *testing.T) {\n\t\t\tif Len() != c.want {\n\t\t\t\tt.Fatal(Len())\n\t\t\t}\n\t\t})\n\t}\n}\n",
	}
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"},
		{"add", "-A"}, {"commit", "-qm", "base"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func writeFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A new test that passes on the unmodified code pins nothing; one that fails there is a witness. Only tests
// the agent added are judged: the suite's existing tests pass by construction and say nothing. A new row in
// an existing table test is a new test too, judged by its own name.
func TestRedCheckNamesNewTestsThatPassOnTheUnmodifiedCode(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "agent_test.go", "package rc\n\nimport \"testing\"\n\n"+
		"func TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n\n"+
		"func TestOrderHasThreeLetters(t *testing.T) {\n\tif len(Order()) != 3 {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	writeFile(t, dir, "order_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestLen(t *testing.T) {\n\tfor _, c := range []struct{ name string; want int }{{\"three\", 3}, {\"still three\", 3}} {\n\t\tt.Run(c.name, func(t *testing.T) {\n\t\t\tif Len() != c.want {\n\t\t\t\tt.Fatal(Len())\n\t\t\t}\n\t\t})\n\t}\n}\n")
	// The agent's own edit to the source must not decide the verdict: the check runs on HEAD's code.
	writeFile(t, dir, "order.go", "package rc\n\nfunc Order() string { return \"abc\" }\n\nfunc Len() int { return len(Order()) }\n")

	got, err := RedCheck(dir, "", 2*time.Minute)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"agent_test.go", "order_test.go"}; !reflect.DeepEqual(got.TestFiles, want) {
		t.Errorf("test files = %v, want %v", got.TestFiles, want)
	}
	if want := []string{"example.com/rc.TestOrderIsSorted"}; !reflect.DeepEqual(got.Red, want) {
		t.Errorf("red = %v, want %v", got.Red, want)
	}
	if want := []string{"example.com/rc.TestLen/still_three", "example.com/rc.TestOrderHasThreeLetters"}; !reflect.DeepEqual(got.PinsNothing, want) {
		t.Errorf("pins nothing = %v, want %v", got.PinsNothing, want)
	}
}

// A row added to an existing table test that runs its cases without subtests keeps the test's name, so the
// name alone cannot say it is new. When the agent's version of a test that passed at HEAD fails on HEAD's code,
// the agent's change made it red: it is a witness. A test that already failed at HEAD says nothing.
func TestRedCheckCountsAnExistingTestTheAgentTurnedRed(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "order_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestLen(t *testing.T) {\n\tfor _, want := range []int{3} {\n\t\tif Len() != want {\n\t\t\tt.Fatal(Len())\n\t\t}\n\t}\n}\n\nfunc TestOrderTable(t *testing.T) {\n\tfor _, want := range []string{\"abc\"} {\n\t\tif Order() != want {\n\t\t\tt.Fatal(Order())\n\t\t}\n\t}\n}\n")
	if out, err := exec.Command("git", "-C", dir, "commit", "-qam", "TestOrderTable already red at HEAD").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	// The agent adds a row to TestLen (passing at HEAD) that the defect breaks, and a row to TestOrderTable,
	// which was red before the agent touched it.
	writeFile(t, dir, "order_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestLen(t *testing.T) {\n\tfor _, want := range []int{3, 4} {\n\t\tif Len() != want {\n\t\t\tt.Fatal(Len())\n\t\t}\n\t}\n}\n\nfunc TestOrderTable(t *testing.T) {\n\tfor _, want := range []string{\"abc\", \"cab\"} {\n\t\tif Order() != want {\n\t\t\tt.Fatal(Order())\n\t\t}\n\t}\n}\n")
	got, err := RedCheck(dir, "", 2*time.Minute)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"example.com/rc.TestLen"}; !reflect.DeepEqual(got.Red, want) {
		t.Errorf("red = %v, want %v", got.Red, want)
	}
	if len(got.PinsNothing) != 0 {
		t.Errorf("pins nothing = %v, want none: an existing test that keeps its verdict is not judged", got.PinsNothing)
	}
}

// With no test file added or changed there is nothing to judge: the report says so instead of passing.
func TestRedCheckReportsNoNewTests(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	got, err := RedCheck(redCheckRepo(t), "", 2*time.Minute)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if len(got.TestFiles) != 0 || len(got.Red) != 0 || len(got.PinsNothing) != 0 {
		t.Fatalf("report = %+v, want empty", got)
	}
}

// A test that does not compile proves nothing: a failed build must never read as a red witness.
func TestRedCheckDoesNotCountABuildFailureAsRed(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "agent_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestBroken(t *testing.T) { undefinedHelper() }\n")
	got, err := RedCheck(dir, "", 2*time.Minute)
	if err == nil {
		t.Fatalf("RedCheck on a test that does not compile returned no error: %+v", got)
	}
	if len(got.Red) != 0 {
		t.Fatalf("a build failure was reported as red: %v", got.Red)
	}
}

// Outside a git repository there is no unmodified code to compare against.
func TestRedCheckRefusesADirectoryOutsideARepository(t *testing.T) {
	if _, err := RedCheck(t.TempDir(), "", time.Minute); err == nil {
		t.Fatal("RedCheck outside a repository returned no error")
	}
}

// pytest is read test by test like go test and node --test: a new test that fails on HEAD's code is a
// witness, one that passes there pins nothing, and the suite is inferred from the changed .py tests.
func TestRedCheckReadsPytestTestByTest(t *testing.T) {
	if testing.Short() {
		t.Skip("runs pytest")
	}
	if err := exec.Command("python3", "-m", "pytest", "--version").Run(); err != nil {
		t.Skip("pytest not installed")
	}
	dir := t.TempDir()
	writeFile(t, dir, "app/__init__.py", "")
	writeFile(t, dir, "app/order.py", "def order():\n    return 'cab'\n")
	writeFile(t, dir, "tests/test_order.py", "from app.order import order\n\ndef test_len():\n    assert len(order()) == 3\n")
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"},
		{"add", "-A"}, {"commit", "-qm", "base"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	writeFile(t, dir, "tests/test_order.py", "from app.order import order\n\ndef test_len():\n    assert len(order()) == 3\n\n"+
		"def test_sorted():\n    assert order() == 'abc'\n\ndef test_letters():\n    assert set(order()) == set('abc')\n")
	rep, err := RedCheck(dir, "", 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"tests/test_order.py::test_sorted"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v (pins nothing: %v)", rep.Red, want, rep.PinsNothing)
	}
	if want := []string{"tests/test_order.py::test_letters"}; !reflect.DeepEqual(rep.PinsNothing, want) {
		t.Fatalf("pins nothing = %v, want %v", rep.PinsNothing, want)
	}
}

// commitAll records the working tree as a commit, so a range check has a real base to compare against.
func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", message}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// A change that adds a package cannot compile its tests against the base commit. Saying "could not be run"
// would fail every pull request that introduces a command or a package, so the answer names what the code
// the change starts from lacks, and only after the change's own code compiles the same tests.
func TestRangeCheckNamesTheCodeTheBaseCommitLacks(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	t.Run("new package", func(t *testing.T) {
		dir := redCheckRepo(t)
		writeFile(t, dir, "fresh/fresh.go", "package fresh\n\nfunc New() int { return 4 }\n")
		writeFile(t, dir, "fresh/fresh_test.go", "package fresh\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {\n\tif New() != 4 {\n\t\tt.Fatal(New())\n\t}\n}\n")
		commitAll(t, dir, "change")
		rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"fresh/fresh_test.go"}, 2*time.Minute)
		if err != nil {
			t.Fatalf("a package the change introduces is a witness, not an unjudgeable suite: %v", err)
		}
		if want := []string{"fresh"}; !reflect.DeepEqual(rep.NewCode, want) {
			t.Fatalf("new code = %v, want %v", rep.NewCode, want)
		}
	})
	t.Run("symbol added to an existing package", func(t *testing.T) {
		dir := redCheckRepo(t)
		writeFile(t, dir, "order.go", "package rc\n\nfunc Order() string { return \"cab\" }\n\nfunc Len() int { return len(Order()) }\n\nfunc Seats() int { return 4 }\n")
		writeFile(t, dir, "seats_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestSeats(t *testing.T) {\n\tif Seats() != 4 {\n\t\tt.Fatal(Seats())\n\t}\n}\n")
		commitAll(t, dir, "change")
		rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"seats_test.go"}, 2*time.Minute)
		if err != nil {
			t.Fatalf("a test naming a symbol base never defined is a witness, not an unjudgeable suite: %v", err)
		}
		if want := []string{"."}; !reflect.DeepEqual(rep.NewCode, want) {
			t.Fatalf("new code = %v, want %v", rep.NewCode, want)
		}
	})
}

// `findings record` judges a commit through RedCheckAt, which has no agent file list: the files are read from
// the base tree and the worktree. The same witness rule has to hold there, or every round whose new test names
// a symbol base never defined is refused with an empty detail and can never be booked.
func TestRangeCheckJudgesARecordedRoundWithoutTheAgentFileList(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "order.go", "package rc\n\nfunc Order() string { return \"cab\" }\n\nfunc Len() int { return len(Order()) }\n\nfunc Seats() int { return 4 }\n")
	writeFile(t, dir, "seats_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestSeats(t *testing.T) {\n\tif Seats() != 4 {\n\t\tt.Fatal(Seats())\n\t}\n}\n")
	commitAll(t, dir, "change")
	rep, err := RedCheckAt(dir, "go test -count=1 ./...", "HEAD~1", 2*time.Minute)
	if err != nil {
		t.Fatalf("a recorded round must judge a base tree that does not build: %v", err)
	}
	if want := []string{"."}; !reflect.DeepEqual(rep.NewCode, want) {
		t.Fatalf("new code = %v, want %v", rep.NewCode, want)
	}
}

// witness keeps the record path's rule: without a changed test file there is nothing to excuse, and a change
// whose own tests fail does not get the base tree's build failure blamed on code it lacks.
func TestWitnessNeedsChangedTestsAndAPassingChange(t *testing.T) {
	dir := redCheckRepo(t)
	if got, err := witness(dir, "go test -count=1 ./...", "", nil, time.Minute, "undefined: x"); err != nil || got != nil {
		t.Fatalf("witness without changed tests = %v, %v, want nil", got, err)
	}
	writeFile(t, dir, "broken_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestBroken(t *testing.T) { t.Fatal(\"red\") }\n")
	if got, err := witness(dir, "go test -count=1 ./...", "", []string{"broken_test.go"}, time.Minute, "undefined: x"); err != nil || got != nil {
		t.Fatalf("witness with a failing change = %v, %v, want nil", got, err)
	}
}

// redCheckTree cleans up its own extracted tree when the revision it was asked for cannot be read: a caller
// only gets a tree it must remove when the call succeeds.
func TestRedCheckTreeLeavesNoTreeBehindOnFailure(t *testing.T) {
	dir := redCheckRepo(t)
	before := redCheckTrees(t)
	if _, _, _, err := redCheckTree(dir, "no-such-revision", nil); err == nil {
		t.Fatal("an unreadable revision must fail")
	}
	if after := redCheckTrees(t); after != before {
		t.Fatalf("extracted trees leaked: %d before, %d after", before, after)
	}
}

func redCheckTrees(t *testing.T) int {
	t.Helper()
	trees, err := filepath.Glob(filepath.Join(os.TempDir(), "tsp-redcheck-*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(trees)
}

// judgeTests is the comparison both the record and the range check end in. Splitting it out of redCheckAt
// must keep its four answers: a broken existing test, a new failing test, a new passing test that pins
// nothing, and a subtest whose new parent already says everything about it.
func TestJudgeTestsNamesRedPinsAndIgnoresUnchangedTests(t *testing.T) {
	before := map[string]bool{"pkg.TestKept": true, "pkg.TestBroken": true, "pkg.TestParent": true}
	after := map[string]bool{
		"pkg.TestKept":        true,
		"pkg.TestBroken":      false,
		"pkg.TestNew":         true,
		"pkg.TestNewRed":      false,
		"pkg.TestParent/case": false,
		"pkg.TestFresh":       true,
		"pkg.TestFresh/case":  false,
	}
	red, pins := judgeTests(before, after)
	if want := []string{"pkg.TestBroken", "pkg.TestNewRed", "pkg.TestParent/case"}; !reflect.DeepEqual(red, want) {
		t.Fatalf("red = %v, want %v", red, want)
	}
	if want := []string{"pkg.TestFresh", "pkg.TestNew"}; !reflect.DeepEqual(pins, want) {
		t.Fatalf("pins = %v, want %v", pins, want)
	}
}

// A benchmark run leaves ignored copies of the repository inside it. Reading the change's tests from the
// filesystem listed them as the change's own, and the suite's argument list overflowed before it ran.
// The base run executes the changed tests git knows and an ignored witness the record still names, but not a
// copied repository that declares its own module.
func TestRunFilesSkipsCopiedModulesAndKeepsIgnoredWitnesses(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, ".gitignore", "results/\n")
	writeFile(t, dir, "results/copy/order_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestCopy(t *testing.T) {}\n")
	commitAll(t, dir, "ignore")
	writeFile(t, dir, "order_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestLen(t *testing.T) {}\n")
	writeFile(t, dir, "untracked_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {}\n")
	files := []string{"order_test.go", "results/copy/order_test.go", "untracked_test.go"}
	if want := files; !reflect.DeepEqual(runFiles(dir, files), want) {
		t.Fatalf("run files = %v, want %v (an ignored witness is still the record's to name)", runFiles(dir, files), want)
	}
	writeFile(t, dir, "results/copy/go.mod", "module copy\n")
	commitAll(t, dir, "copy is its own module")
	if want := []string{"order_test.go", "untracked_test.go"}; !reflect.DeepEqual(runFiles(dir, files), want) {
		t.Fatalf("run files = %v, want %v (a copied module is not this module's package)", runFiles(dir, files), want)
	}
	if only := []string{"results/copy/order_test.go"}; !reflect.DeepEqual(runFiles(dir, only), only) {
		t.Fatalf("run files = %v, want %v (nothing else to run keeps the ignored witness)", runFiles(dir, only), only)
	}
}

// inferRedCheckSuite keeps its order after the split: a Go module answers with its packages even when the same
// change also touches Python, and a package.json with a vitest script names vitest rather than node.
func TestInferRedCheckSuiteKeepsItsOrder(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module rc\n\ngo 1.22\n")
	writeFile(t, dir, "pkg/a_test.go", "package pkg\n")
	writeFile(t, dir, "tools/check.py", "def test_x():\n    assert True\n")
	suite, err := inferRedCheckSuite(dir, []string{"pkg/a_test.go", "tools/check.py"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "go test -count=1 ./pkg"; suite != want {
		t.Fatalf("suite = %q, want %q", suite, want)
	}

	js := t.TempDir()
	writeFile(t, js, "package.json", `{"scripts":{"test":"vitest run"}}`)
	writeFile(t, js, "tests/a.test.js", "test('x', () => {})\n")
	suite, err = inferRedCheckSuite(js, []string{"tests/a.test.js"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "npx vitest run tests/a.test.js"; suite != want {
		t.Fatalf("suite = %q, want %q", suite, want)
	}
}

// nodeRunner reads only the two runners it knows and leaves the fallback to the caller.
func TestNodeRunnerReadsOnlyKnownRunners(t *testing.T) {
	cases := []struct {
		body, want string
		ok         bool
	}{
		{`{"scripts":{"test":"npx vitest run --reporter=json"}}`, "npx vitest run", true},
		{`{"scripts":{"test":"jest --ci"}}`, "npx jest", true},
		{`{"scripts":{"test":"node --test"}}`, "", false},
		{`{"scripts":{}}`, "", false},
		{`{broken`, "", false},
	}
	for _, tc := range cases {
		got, ok := nodeRunner([]byte(tc.body))
		if got != tc.want || ok != tc.ok {
			t.Fatalf("nodeRunner(%q) = %q,%v, want %q,%v", tc.body, got, ok, tc.want, tc.ok)
		}
	}
}

// inNestedModule walks up from the file's directory and stops before the root's own module: the repository's
// module is the run's, while a module inside the tree is not.
func TestInNestedModuleStopsAtTheRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "go.mod", "module x\n")
	writeFile(t, root, "pkg/a_test.go", "package pkg\n")
	if inNestedModule(root, "pkg") {
		t.Fatal("the root's own module is not a nested module")
	}
	writeFile(t, root, "pkg/copied/go.mod", "module copied\n")
	if !inNestedModule(root, "pkg/copied") {
		t.Fatal("a module inside the tree is nested")
	}
}

// Without git to say which files it knows, the run keeps every changed test: a directory that is not a
// repository behaves as before instead of reporting no tests at all.
func TestRunFilesKeepsEveryTestWithoutGit(t *testing.T) {
	dir := t.TempDir()
	files := []string{"tests/ledger.test.js"}
	if got := runFiles(dir, files); !reflect.DeepEqual(got, files) {
		t.Fatalf("run files = %v, want %v", got, files)
	}
}

// A package that does not build at base reports no outcome for any of its tests, and the packages beside it
// keep the run looking judged. A test that cannot be built at base cannot pass there, so the answer names it.
func TestRangeCheckNamesABuildFailureBesideAPassingPackage(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "quiet_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestQuiet(t *testing.T) {}\n")
	writeFile(t, dir, "fresh/fresh.go", "package fresh\n\nfunc New() int { return 4 }\n")
	writeFile(t, dir, "fresh/fresh_test.go", "package fresh\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {\n\tif New() != 4 {\n\t\tt.Fatal(New())\n\t}\n}\n")
	commitAll(t, dir, "change")
	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"quiet_test.go", "fresh/fresh_test.go"}, 2*time.Minute)
	if err != nil {
		t.Fatalf("a package that cannot build at base is a witness, not an unjudgeable suite: %v", err)
	}
	if want := []string{"fresh"}; !reflect.DeepEqual(rep.NewCode, want) {
		t.Fatalf("new code = %v, want %v", rep.NewCode, want)
	}
	if len(rep.PinsNothing) != 0 {
		t.Fatalf("pins nothing = %v, want none: the failure is a build problem, not a passing test", rep.PinsNothing)
	}
}

// A test that does not build against the change's own code proves nothing about it, so the suite stays
// unjudgeable instead of being excused.
func TestRangeCheckKeepsATestBrokenEverywhereUnjudgeable(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "fresh/fresh_test.go", "package fresh\n\nimport \"testing\"\n\nfunc TestMissing(t *testing.T) {\n\tMissing()\n}\n")
	commitAll(t, dir, "change")
	if _, err := RedCheckRange(dir, "", "HEAD~1", []string{"fresh/fresh_test.go"}, 2*time.Minute); err == nil {
		t.Fatal("a test that compiles nowhere must stay unjudgeable")
	}
}

func TestLinkDependenciesGivesTheBaseTreeTheInstalledModules(t *testing.T) {
	worktree := t.TempDir()
	writeFile(t, worktree, "package.json", `{"scripts":{"test":"vitest run"}}`)
	writeFile(t, worktree, "node_modules/vite/index.js", "module.exports = 1;\n")
	tree := t.TempDir()
	writeFile(t, tree, "package.json", `{"scripts":{"test":"vitest run"}}`)
	if err := linkDependencies(worktree, tree); err != nil {
		t.Fatalf("link: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(tree, "node_modules", "vite", "index.js"))
	if err != nil || string(data) != "module.exports = 1;\n" {
		t.Fatalf("linked modules unreadable: %v %q", err, data)
	}
	// A tree that declares no Node project gets nothing, even when the worktree has modules.
	other := t.TempDir()
	if err := linkDependencies(worktree, other); err != nil {
		t.Fatalf("link without a package.json: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(other, "node_modules")); err == nil {
		t.Fatal("linked node_modules into a tree that declares no Node project")
	}
	// A worktree that never installed leaves the tree as it is.
	bare, plain := t.TempDir(), t.TempDir()
	writeFile(t, bare, "package.json", "{}")
	writeFile(t, plain, "package.json", "{}")
	if err := linkDependencies(bare, plain); err != nil {
		t.Fatalf("link without installed modules: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(plain, "node_modules")); err == nil {
		t.Fatal("linked node_modules that do not exist in the worktree")
	}
}

func TestRedCheckTimeoutFailsClosed(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "slow_test.go", "package rc\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) {\n\ttime.Sleep(2 * time.Second)\n}\n")
	commitAll(t, dir, "add slow test")
	writeFile(t, dir, "new_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestOrder(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	_, err := RedCheck(dir, "go test -count=1 .", 150*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out after") {
		t.Fatalf("got err = %v, want timed out after", err)
	}
}

// The cap is not the only timer that can end the base run: go test's own -timeout panics the binary and leaves
// the tests that finished, which read as a green base run (#610). Judging the change against that report compares
// it with a run the base commit never gave, so the check fails closed exactly as it does for the cap.
func TestRedCheckFailsClosedOnAGoOwnTimeoutInTheBaseRun(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "slow_test.go", "package rc\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) {\n\ttime.Sleep(30 * time.Second)\n}\n")
	commitAll(t, dir, "add a test that hangs")
	writeFile(t, dir, "new_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestOrder(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	rep, err := RedCheck(dir, "go test -count=1 -timeout 1s .", time.Minute)
	if !errors.Is(err, errSuiteTimedOut) {
		t.Fatalf("err = %v, want errSuiteTimedOut (red=%v pinsNothing=%v)", err, rep.Red, rep.PinsNothing)
	}
}

func TestRedCheckInferredGoSuiteScopesToChangedTests(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "slow_test.go", "package rc\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) {\n\ttime.Sleep(3 * time.Second)\n}\n")
	commitAll(t, dir, "add slow test")
	writeFile(t, dir, "new_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestOrder(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	rep, err := RedCheck(dir, "", time.Second)
	if err != nil {
		t.Fatalf("RedCheck failed: %v", err)
	}
	if !reflect.DeepEqual(rep.Red, []string{"example.com/rc.TestOrder"}) {
		t.Fatalf("got Red = %v, want [example.com/rc.TestOrder]", rep.Red)
	}
	// Only the runs that judge are scoped: the record stores the inferred suite as it is and later rounds replay it.
	if rep.Suite != "go test -count=1 ." {
		t.Fatalf("Suite = %q, want the unscoped inferred suite", rep.Suite)
	}
}

// The filter the judging runs carry is a real go test invocation that still reports test by test, which is what
// lets a suite slower than the cap name the test the change added.
func TestScopedGoSuiteRunsTheChangedTestsTestByTest(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/scope\n\ngo 1.21\n")
	writeFile(t, dir, "a_test.go", "package scope\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n\nfunc TestSlow(t *testing.T) {}\n\nfunc helper() {}\n")
	if got, want := scopedGoSuite(dir, "go test -count=1 .", []string{"a_test.go"}), "go test -count=1 . -run '^(TestA|TestSlow)$'"; got != want {
		t.Fatalf("scoped suite = %q, want %q", got, want)
	}
	// A file whose only top-level entry is TestMain declares no test to name: the whole package runs.
	writeFile(t, dir, "main_test.go", "package scope\n\nimport \"testing\"\n\nfunc TestMain(m *testing.M) { m.Run() }\n")
	if got, want := scopedGoSuite(dir, "go test -count=1 .", []string{"main_test.go"}), "go test -count=1 ."; got != want {
		t.Fatalf("scoped suite = %q, want the whole package %q", got, want)
	}
	tests, code, out, err := perTest(dir, scopedGoSuite(dir, "go test -count=1 .", []string{"a_test.go"}), time.Minute)
	if err != nil || code != 0 {
		t.Fatalf("scoped run = %d %v\n%s", code, err, out)
	}
	if !reflect.DeepEqual(tests, map[string]bool{"example.com/scope.TestA": true, "example.com/scope.TestSlow": true}) {
		t.Fatalf("scoped run reported %v, want one outcome per named test", tests)
	}
}

func TestRangeCheckNewCodeWitnessScopesInferredGoSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "a/a.go", "package a\n\nfunc Existing() int { return 1 }\n")
	writeFile(t, dir, "a/slow_test.go", "package a\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) {\n\ttime.Sleep(3 * time.Second)\n}\n")
	commitAll(t, dir, "base package with slow test")

	writeFile(t, dir, "a/a.go", "package a\n\nfunc Existing() int { return 1 }\nfunc NewSymbol() int { return 3 }\n")
	writeFile(t, dir, "a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {\n\tif NewSymbol() != 3 {\n\t\tt.Fatal(NewSymbol())\n\t}\n}\n")
	writeFile(t, dir, "quiet_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestPass(t *testing.T) {}\n")
	commitAll(t, dir, "add new symbol test in a and passing test at root")

	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"a/a_test.go", "quiet_test.go"}, time.Second)
	if err != nil {
		t.Fatalf("RedCheckRange failed: %v", err)
	}
	if want := []string{"a"}; !reflect.DeepEqual(rep.NewCode, want) {
		t.Fatalf("new code = %v, want %v (pinsNothing=%v)", rep.NewCode, want, rep.PinsNothing)
	}
	if len(rep.PinsNothing) != 0 {
		t.Fatalf("pins nothing = %v, want none", rep.PinsNothing)
	}
}

func TestRangeCheckNewCodeWitnessTimeoutFailsClosed(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "a/a.go", "package a\n\nfunc Existing() int { return 1 }\n")
	commitAll(t, dir, "base package")

	writeFile(t, dir, "a/a.go", "package a\n\nfunc Existing() int { return 1 }\nfunc NewSymbol() int { return 3 }\n")
	writeFile(t, dir, "a/a_test.go", "package a\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestNew(t *testing.T) {\n\t_ = NewSymbol()\n\ttime.Sleep(2 * time.Second)\n}\n")
	writeFile(t, dir, "quiet_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestPass(t *testing.T) {}\n")
	commitAll(t, dir, "add slow new-symbol test in a and passing test at root")

	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"a/a_test.go", "quiet_test.go"}, 300*time.Millisecond)
	if !errors.Is(err, errSuiteTimedOut) {
		t.Fatalf("err = %v, want errSuiteTimedOut (newCode=%v, pinsNothing=%v)", err, rep.NewCode, rep.PinsNothing)
	}
}

// The tree a suite runs in answers git about itself: the toplevel is the tree, HEAD resolves, and the tree reads
// clean, so a wrapper that starts with `git rev-parse --show-toplevel` runs here and nowhere near the operator's
// checkout (#653).
func TestGitIdentityMakesTheTreeItsOwnRepository(t *testing.T) {
	tree := t.TempDir()
	writeFile(t, tree, "a.txt", "a\n")
	if err := gitIdentity(tree); err != nil {
		t.Fatal(err)
	}
	out, err := gitCommand(tree, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatalf("rev-parse --show-toplevel: %v\n%s", err, out)
	}
	want, _ := filepath.EvalSymlinks(tree)
	got, _ := filepath.EvalSymlinks(strings.TrimSpace(out))
	if got != want {
		t.Fatalf("toplevel = %q, want %q", got, want)
	}
	if head, err := gitCommand(tree, nil, "rev-parse", "--verify", "HEAD"); err != nil || strings.TrimSpace(head) == "" {
		t.Fatalf("HEAD must resolve: %v %q", err, head)
	}
	if status, err := gitCommand(tree, nil, "status", "--porcelain"); err != nil || strings.TrimSpace(status) != "" {
		t.Fatalf("the tree must read clean: %v %q", err, status)
	}
	if err := gitIdentity(tree); err != nil {
		t.Fatalf("a tree that already has an identity is left alone: %v", err)
	}
}
