package bench

import (
	"errors"
	"io"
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
	if _, _, _, err := redCheckTree(dir, "no-such-revision", nil, false); err == nil {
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

// Ignored local-only tests are deliberate: a single ignored test file, an ignored folder of
// another name, the local-only roots and a tracked test under an ignore rule all stay reportable,
// alongside a new untracked test.
func TestAgentTestFilesReportsIgnoredLocalOnlyTests(t *testing.T) {
	dir, fixture := t.TempDir(), t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ignore := ".runs/\nmylocal/\ngenerated/\ntestLocales/\nresults/\n*_local_test.go\n"
	base := map[string]string{
		".gitignore":             ignore,
		"generated/keep_test.go": "package rc\n\n// old\n",
		"unchanged_test.go":      "package rc\n\nimport \"testing\"\n\nfunc TestUnchanged(t *testing.T) {}\n",
	}
	for rel, body := range base {
		writeFile(t, dir, rel, body)
		writeFile(t, fixture, rel, body)
	}
	runGit("init", "-q")
	runGit("add", ".gitignore", "unchanged_test.go")
	runGit("add", "-f", "generated/keep_test.go")
	runGit("commit", "-qm", "base")

	writeFile(t, dir, "a_local_test.go", "package rc\n")
	writeFile(t, dir, "mylocal/m_test.go", "package rc\n")
	writeFile(t, dir, "generated/keep_test.go", "package rc\n\n// new\n")
	writeFile(t, dir, "new_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {}\n")
	writeFile(t, dir, "testLocales/tests/local.test.js", "test('x', () => {})\n")
	writeFile(t, dir, "results/run/ws/cmd/asdf/main_test.go", "package asdf\n")

	want := []string{"a_local_test.go", "generated/keep_test.go", "mylocal/m_test.go", "new_test.go", "results/run/ws/cmd/asdf/main_test.go", "testLocales/tests/local.test.js"}
	got, err := agentTestFiles(fixture, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("agent tests = %v, want %v", got, want)
	}
}

// A nested repository is another checkout whether git ignores it, does not ignore it, or it is a
// linked worktree (`.git` file); the walk stays out of all three while a root test still reports.
func TestAgentTestFilesSkipsIgnoredAndLinkedNestedRepositories(t *testing.T) {
	dir, fixture := t.TempDir(), t.TempDir()
	writeFile(t, dir, ".gitignore", ".runs/\nnested-repo/\n")
	writeFile(t, dir, ".runs/old/ws/.git/HEAD", "ref: refs/heads/main\n")
	writeFile(t, dir, ".runs/old/ws/array_test.go", "package zap\n")
	writeFile(t, dir, "nested-repo/.git/HEAD", "ref: refs/heads/main\n")
	writeFile(t, dir, "nested-repo/old_test.go", "package nested\n")
	writeFile(t, dir, "unignored-nested/.git/HEAD", "ref: refs/heads/main\n")
	writeFile(t, dir, "unignored-nested/other_test.go", "package nested\n")
	writeFile(t, dir, "linked/.git", "gitdir: ../.git/worktrees/linked\n")
	writeFile(t, dir, "linked/linked_test.go", "package linked\n")
	writeFile(t, dir, "root_test.go", "package rc\n")

	got, err := agentTestFiles(fixture, dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"root_test.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("agent tests = %v, want %v: nested checkouts are not the change's tests", got, want)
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

// A host whose global git config signs commits, or points init at a template, must not break the identity: the
// base tree's repository is plumbing, so a signing prompt, a failing signer or a template that ships hooks would
// turn every suite run into "could not be judged" (#653 review 1, finding 1).
func TestGitIdentityIgnoresHostSigningAndTemplates(t *testing.T) {
	template := t.TempDir()
	writeFile(t, template, "hooks/pre-commit", "#!/bin/sh\nexit 1\n")
	cfgDir := t.TempDir()
	writeFile(t, cfgDir, "gitconfig", "[commit]\n\tgpgsign = true\n[tag]\n\tgpgsign = true\n[gpg]\n\tprogram = /bin/false\n[init]\n\ttemplateDir = "+template+"\n")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(cfgDir, "gitconfig"))
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	tree := t.TempDir()
	writeFile(t, tree, "a.txt", "a\n")
	if err := gitIdentity(tree); err != nil {
		t.Fatalf("gitIdentity under a signing host config: %v", err)
	}
	if head, err := gitCommand(tree, nil, "rev-parse", "--verify", "HEAD"); err != nil || strings.TrimSpace(head) == "" {
		t.Fatalf("HEAD must resolve: %v %q", err, head)
	}
	if status, err := gitCommand(tree, nil, "status", "--porcelain"); err != nil || strings.TrimSpace(status) != "" {
		t.Fatalf("the tree must read clean: %v %q", err, status)
	}
}

// A wrapper's report is only what the wrapper chose to print, so a red test of a file the change never touched
// must not become a witness just because the report dropped it from the base run. This is the review's
// reproduction: 4 failing tests, the wrapper prints the tail of them, and a change that adds no test opens the
// gate on an untouched test (#653 review 1, finding 2).
func TestDeclaredJudgeNeverInventsAWitnessFromATruncatedReport(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	testA := "def test_a1():\n    pass\n\n\ndef test_a2():\n    pass\n"
	writeFile(t, root, "tests/test_a.py", testA)
	writeFile(t, base, "tests/test_a.py", testA)
	testB := "def test_b():\n    pass\n\n\ndef test_b2():\n    pass\n"
	writeFile(t, root, "tests/test_b.py", testB)
	writeFile(t, base, "tests/test_b.py", testB)
	// The change edited tests/test_a.py only. The truncated reports name neither test_a1 nor test_a2, and the
	// base run lost tests/test_b.py::test_b to the same truncation.
	before := map[string]bool{"tests/test_b.py::test_b2": false}
	after := map[string]bool{"tests/test_b.py::test_b": false, "tests/test_b.py::test_b2": false}
	red, pins, err := judgeDeclaredTests(root, base, "pytest", []string{"tests/test_a.py"}, before, after)
	if len(red) != 0 || len(pins) != 0 {
		t.Fatalf("red = %v pins = %v, want none: tests/test_b.py is not a file the change touched", red, pins)
	}
	if !IsNoOutcome(err) {
		t.Fatalf("err = %v, want the changed file's tests reported as unjudgeable", err)
	}
}

// A report that names the change's own new test as failing on base is still a witness, even when the wrapper
// prints only failures: the test's file says it belongs to the change (#653 review 1, finding 2).
func TestDeclaredJudgeKeepsAWitnessTheWrappedReportNames(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	writeFile(t, root, "tests/test_c.py", "def test_c():\n    pass\n")
	writeFile(t, root, "tests/test_a.py", "def test_a1():\n    pass\n")
	writeFile(t, base, "tests/test_a.py", "def test_a1():\n    pass\n")
	before := map[string]bool{"tests/test_a.py::test_a1": true}
	after := map[string]bool{"tests/test_a.py::test_a1": true, "tests/test_c.py::test_c": false}
	red, pins, err := judgeDeclaredTests(root, base, "pytest", []string{"tests/test_a.py", "tests/test_c.py"}, before, after)
	if err != nil || len(pins) != 0 || !reflect.DeepEqual(red, []string{"tests/test_c.py::test_c"}) {
		t.Fatalf("red = %v pins = %v err = %v, want the new test as the only witness", red, pins, err)
	}
	// A new test the report does name as passing pins nothing: it cannot fail on the code it was written for.
	after["tests/test_c.py::test_c"] = true
	red, pins, err = judgeDeclaredTests(root, base, "pytest", []string{"tests/test_a.py", "tests/test_c.py"}, before, after)
	if err != nil || len(red) != 0 || !reflect.DeepEqual(pins, []string{"tests/test_c.py::test_c"}) {
		t.Fatalf("red = %v pins = %v err = %v, want the new passing test as pins_nothing", red, pins, err)
	}
}

// A changed test the report does not name has no outcome to judge: it must never read as a witness or as
// pinning nothing, and the run is unjudgeable instead (#653 review 1, finding 2).
func TestDeclaredJudgeRefusesAChangedTestTheReportNeverNames(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	writeFile(t, root, "tests/test_c.py", "def test_c():\n    pass\n\n\ndef test_d():\n    pass\n")
	writeFile(t, root, "tests/test_a.py", "def test_a1():\n    pass\n")
	writeFile(t, base, "tests/test_a.py", "def test_a1():\n    pass\n")
	before := map[string]bool{"tests/test_a.py::test_a1": true}
	after := map[string]bool{"tests/test_a.py::test_a1": false, "tests/test_c.py::test_c": false}
	red, pins, err := judgeDeclaredTests(root, base, "pytest", []string{"tests/test_c.py"}, before, after)
	if !IsNoOutcome(err) || len(red) != 0 || len(pins) != 0 {
		t.Fatalf("red = %v pins = %v err = %v, want unjudgeable: test_d never reported", red, pins, err)
	}

	// The same when the base report is the one that lost it: a test the base file already defines must have an
	// outcome there, or the change's effect on it is unknown.
	writeFile(t, root, "tests/test_a.py", "def test_a1():\n    pass\n\n\ndef test_a2():\n    pass\n")
	writeFile(t, base, "tests/test_a.py", "def test_a1():\n    pass\n\n\ndef test_a2():\n    pass\n")
	before = map[string]bool{"tests/test_a.py::test_a1": false}
	after = map[string]bool{"tests/test_a.py::test_a1": false, "tests/test_a.py::test_a2": false}
	red, pins, err = judgeDeclaredTests(root, base, "pytest", []string{"tests/test_a.py"}, before, after)
	if !IsNoOutcome(err) || len(red) != 0 || len(pins) != 0 {
		t.Fatalf("red = %v pins = %v err = %v, want unjudgeable: the base report never named test_a2", red, pins, err)
	}
}

// A built-in runner is judged exactly as it always was when the caller declares it: its report is complete, so
// nothing about it is inferred (#653 review 1, findings 2 and 3).
func TestDeclaredJudgeKeepsABuiltInReportUnchanged(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	writeFile(t, root, "go.mod", "module example.com/w\n\ngo 1.21\n")
	writeFile(t, root, "w_test.go", "package w\n\nimport \"testing\"\n\nfunc TestOld(t *testing.T) {}\n\nfunc TestNew(t *testing.T) {}\n")
	writeFile(t, base, "w_test.go", "package w\n\nimport \"testing\"\n\nfunc TestOld(t *testing.T) {}\n")
	before := map[string]bool{"example.com/w.TestOld": true}
	after := map[string]bool{"example.com/w.TestOld": true, "example.com/w.TestNew": false}
	red, pins, err := judgeDeclaredTests(root, base, "go test", []string{"w_test.go"}, before, after)
	if err != nil || len(pins) != 0 || !reflect.DeepEqual(red, []string{"example.com/w.TestNew"}) {
		t.Fatalf("red = %v pins = %v err = %v, want the new Go test as a witness", red, pins, err)
	}
}

// A tree the check cannot remove is reported instead of dropped on the floor: an interrupted run leaves a tree
// that is now a whole repository larger, and a silent failure hides it (#653 review 1, finding 6).
func TestDiscardTreeReportsARemovalItCannotFinish(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	parent := t.TempDir()
	tree := filepath.Join(parent, "tsp-redcheck-unremovable")
	if err := os.MkdirAll(filepath.Join(tree, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	os.Stderr = w
	discardTree(tree)
	os.Stderr = original
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	if !strings.Contains(string(body), "tsp-redcheck-unremovable") {
		t.Fatalf("a removal that could not finish must be reported, got %q", string(body))
	}
}

// The identity exists only for a caller-supplied suite: a built-in runner never asks git where it is, and the
// repository plus its commit is a second copy of the tree every inferred run would pay for (#653 review 1,
// finding 5).
func TestRedCheckTreeGivesTheTreeGitsOnlyForACallerSuppliedSuite(t *testing.T) {
	dir := redCheckRepo(t)
	_, inferred, _, err := redCheckTree(dir, "HEAD", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer discardTree(inferred)
	if _, err := os.Lstat(filepath.Join(inferred, ".git")); err == nil {
		t.Fatalf("the inferred suite's tree must not carry a repository")
	}
	_, supplied, _, err := redCheckTree(dir, "HEAD", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer discardTree(supplied)
	if _, err := os.Lstat(filepath.Join(supplied, ".git")); err != nil {
		t.Fatalf("a caller-supplied suite's tree must carry a repository: %v", err)
	}
}

// A change that renames a test which already failed at base is judged the same way by both paths: the built-in
// complete report names the old test at base and the new one after, and the declared path must not differ from it.
// The built-in path reads the rename as a witness, so that is the documented behaviour both paths keep (#653
// review 2, W1).
func TestRenameOfAFailingTestIsJudgedTheSameByBothPaths(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	writeFile(t, root, "tests/test_a.py", "def test_new():\n    pass\n")
	writeFile(t, base, "tests/test_a.py", "def test_old():\n    pass\n")
	before := map[string]bool{"tests/test_a.py::test_old": false}
	after := map[string]bool{"tests/test_a.py::test_new": false}

	redBuiltin, pinsBuiltin := judgeTests(before, after)
	redDeclared, pinsDeclared, err := judgeDeclaredTests(root, base, "pytest", []string{"tests/test_a.py"}, before, after)
	if err != nil {
		t.Fatalf("the declared path must judge the rename, not refuse it: %v", err)
	}
	if !reflect.DeepEqual(redBuiltin, redDeclared) || !reflect.DeepEqual(pinsBuiltin, pinsDeclared) {
		t.Fatalf("the two paths must agree: built-in red=%v pins=%v, declared red=%v pins=%v",
			redBuiltin, pinsBuiltin, redDeclared, pinsDeclared)
	}
	if !reflect.DeepEqual(redBuiltin, []string{"tests/test_a.py::test_new"}) {
		t.Fatalf("the built-in path reads a rename of a failing test as a witness (pre-existing): %v", redBuiltin)
	}
}

// RepoFreeEnv drops what names a repository and keeps everything else: a CI-supplied `safe.directory` arrives
// through GIT_CONFIG_COUNT/GIT_CONFIG_KEY_n/GIT_CONFIG_VALUE_n, and a ceiling the user set on purpose is theirs
// (#653 review 2, W2 and W3).
func TestRepoFreeEnvDropsOnlyRepositoryVariables(t *testing.T) {
	env := []string{
		"GIT_DIR=/other/.git",
		"GIT_WORK_TREE=/other",
		"GIT_INDEX_FILE=/other/.git/index",
		"GIT_OBJECT_DIRECTORY=/other/objects",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=/other/alt",
		"GIT_COMMON_DIR=/other/.git",
		"GIT_NAMESPACE=review",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.directory",
		"GIT_CONFIG_VALUE_0=/repo",
		"GIT_CEILING_DIRECTORIES=/ceiling",
		"GIT_CONFIG_GLOBAL=/home/u/.gitconfig",
		"PATH=/usr/bin",
	}
	got := RepoFreeEnv(env)
	joined := strings.Join(got, "\n")
	for _, kept := range []string{
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=/repo",
		"GIT_CEILING_DIRECTORIES=/ceiling", "GIT_CONFIG_GLOBAL=/home/u/.gitconfig", "PATH=/usr/bin",
	} {
		if !strings.Contains(joined, kept) {
			t.Fatalf("%q names no repository and must be kept:\n%s", kept, joined)
		}
	}
	for _, dropped := range []string{
		"GIT_DIR=", "GIT_WORK_TREE=", "GIT_INDEX_FILE=", "GIT_OBJECT_DIRECTORY=",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=", "GIT_COMMON_DIR=", "GIT_NAMESPACE=",
	} {
		if strings.Contains(joined, dropped) {
			t.Fatalf("%q names a repository and must be dropped:\n%s", dropped, joined)
		}
	}
	if len(got) != 6 {
		t.Fatalf("kept %d variables, want the 6 that name no repository:\n%s", len(got), joined)
	}
}

// gitKnownFiles answers about the repository the path is in, never about one an inherited GIT_DIR names: the files it
// lists decide which of the change's tests are run (#653 review 2, W4).
func TestGitKnownFilesIgnoresAnInheritedRepository(t *testing.T) {
	ws := redCheckRepo(t)
	other := t.TempDir()
	writeFile(t, other, "theirs.txt", "y\n")
	gitIn(t, other, "init", "-q")
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qm", "other")
	writeFile(t, ws, "mine.txt", "x\n")

	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))

	known := gitKnownFiles(ws)
	if known == nil {
		t.Fatal("git must answer about the tree it was asked about")
	}
	if !known["mine.txt"] {
		t.Fatalf("the tree's own file must be known: %v", known)
	}
	if known["theirs.txt"] {
		t.Fatalf("the inherited repository must not answer: %v", known)
	}
}

// A `.git` that is a file is a linked worktree's pointer, not a directory to cut out: skipping its directory would
// drop every neighbour the tree holds (#653 review 2, S1).
func TestCopyTreeWithoutRepoSkipsAGitFileWithoutDroppingItsNeighbours(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, src, ".git", "gitdir: /elsewhere/.git/worktrees/wt\n")
	writeFile(t, src, "a.txt", "a\n")
	writeFile(t, src, "keep/b.txt", "b\n")
	if err := copyTreeWithoutRepo(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dst, ".git")); err == nil {
		t.Fatal("a repository pointer must not be copied")
	}
	for _, rel := range []string{"a.txt", "keep/b.txt"} {
		if _, err := os.Stat(filepath.Join(dst, rel)); err != nil {
			t.Fatalf("%s must still be copied: %v", rel, err)
		}
	}
}

// pytest prints a parametrized test with its parameters, and a test may be named in any script: the definition is
// what ties a report entry to the change's test file, so a red parametrized or non-ASCII test is a witness rather
// than a silent miss (#653 review 2, S2).
func TestDeclaredJudgeReadsParametrizedAndUnicodeTestNames(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	writeFile(t, root, "tests/test_a.py", "def test_a1():\n    pass\n")
	writeFile(t, base, "tests/test_a.py", "def test_a1():\n    pass\n")
	writeFile(t, root, "tests/test_b.py", "def test_add(case):\n    pass\n\n\ndef test_übersicht():\n    pass\n\ndef test_日本語():\n    pass\n")
	before := map[string]bool{"tests/test_a.py::test_a1": true}
	after := map[string]bool{
		"tests/test_a.py::test_a1":        true,
		"tests/test_b.py::test_add[one]":  false,
		"tests/test_b.py::test_add[two]":  false,
		"tests/test_b.py::test_übersicht": false,
		"tests/test_b.py::test_日本語":       false,
	}
	red, pins, err := judgeDeclaredTests(root, base, "pytest", []string{"tests/test_a.py", "tests/test_b.py"}, before, after)
	if err != nil {
		t.Fatalf("a parametrized or non-ASCII test must be judged, not refused: %v", err)
	}
	for _, name := range []string{"tests/test_b.py::test_add[one]", "tests/test_b.py::test_add[two]", "tests/test_b.py::test_übersicht", "tests/test_b.py::test_日本語"} {
		found := false
		for _, got := range red {
			if got == name {
				found = true
			}
		}
		if !found {
			t.Fatalf("red = %v, want %s among the witnesses", red, name)
		}
	}
	if len(pins) != 0 {
		t.Fatalf("pins = %v, want none", pins)
	}
}
