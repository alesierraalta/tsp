package bench

import (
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

// #499: RedCheck runs each package whole, as it did before the gate began naming tests. The gate's range check names the
// changed tests, so a test that asserts state an unchanged setup test leaves behind fails when it runs alone. Here the
// setup runs first, so the new test passes on the code HEAD holds and pins nothing instead of being a witness.
func TestRedCheckRunsTheWholePackageSoASetupTestStillRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module scratch\n\ngo 1.21\n")
	writeFile(t, dir, "scratch.go", "package scratch\n")
	writeFile(t, dir, "a_setup_test.go", "package scratch\n\nimport \"testing\"\n\nvar ready bool\n\nfunc TestSetup(t *testing.T) { ready = true }\n")
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commitAll(t, dir, "base")
	writeFile(t, dir, "dep_test.go", "package scratch\n\nimport \"testing\"\n\nfunc TestDep(t *testing.T) {\n\tif !ready {\n\t\tt.Fatal(\"ready is not set\")\n\t}\n}\n")
	rep, err := RedCheck(dir, "", 2*time.Minute)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if len(rep.Red) != 0 {
		t.Fatalf("red = %v: TestDep passes once the package's TestSetup has run, so it is not a witness", rep.Red)
	}
	if want := []string{"scratch.TestDep"}; !reflect.DeepEqual(rep.PinsNothing, want) {
		t.Fatalf("pins nothing = %v, want %v", rep.PinsNothing, want)
	}
}

// #499: the cargo inline check runs the suite too. A run the deadline ends has reported only what it finished, so the
// check cannot say whether a Rust unit test failed: the verdict is a timeout, never a reading of partial output. The
// stand-in cargo sleeps on its first run and exits at once after that, so only the check's own run outlives the cap.
func TestRedCheckFailsClosedWhenTheCargoCheckOutlivesTheDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a shell stand-in for cargo")
	}
	bin := t.TempDir()
	ran := filepath.Join(bin, "ran")
	script := "#!/bin/sh\nif [ -e '" + ran + "' ]; then exit 0; fi\n: > '" + ran + "'\nsleep 30\n"
	if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := redCheckRepo(t)
	writeFile(t, dir, "agent_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestAgent(t *testing.T) {}\n")
	_, err := RedCheck(dir, "cargo test --quiet", time.Second)
	if err == nil || !strings.Contains(err.Error(), "could not be judged (timed out after 1s)") {
		t.Fatalf("a cargo check the deadline ends must be a timeout, not a reading of partial output: err = %v", err)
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

// #499 guard for tsp redcheck --falsify: a change whose test cannot build at base names its package as new code, and the
// verdicts cover only the tests the change adds. The package's other tests ran at HEAD, so they are not new, and falsify
// needs HEAD's whole outcome map to tell them apart.
func TestFalsifyJudgesOnlyTheTestsAChangeAddsToAPackageBaseCannotBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "order.go", "package rc\n\nfunc Order() string { return \"cab\" }\n\nfunc Len() int { return len(Order()) }\n\nfunc Seats() int { return 4 }\n")
	writeFile(t, dir, "seats_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestSeats(t *testing.T) {\n\tif Seats() != 4 {\n\t\tt.Fatal(Seats())\n\t}\n}\n")
	commitAll(t, dir, "change")
	red, before, _, _, err := redCheckDetail(dir, "go test -count=1 .", "HEAD~1", []string{"seats_test.go"}, 2*time.Minute)
	if err != nil {
		t.Fatalf("redCheckDetail: %v", err)
	}
	if want := []string{"."}; !reflect.DeepEqual(red.NewCode, want) {
		t.Fatalf("new code = %v, want %v", red.NewCode, want)
	}
	got, _, err := falsifyVerdicts(dir, []string{"seats_test.go"}, red, before, 2*time.Minute)
	if err != nil {
		t.Fatalf("falsifyVerdicts: %v", err)
	}
	if want := []FalsifyVerdict{{Test: "example.com/rc.TestSeats", Verdict: FalsifyWitness}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("verdicts = %+v, want %+v: TestLen ran at HEAD, so it is not a test the change adds", got, want)
	}
}

// witness keeps the record path's rule: without a changed test file there is nothing to excuse, and a change
// whose own tests fail does not get the base tree's build failure blamed on code it lacks.
func TestWitnessNeedsChangedTestsAndAPassingChange(t *testing.T) {
	dir := redCheckRepo(t)
	if got, err := witness(dir, "go test -count=1 ./...", nil, time.Minute, "undefined: x", redWhole); got != nil || err != nil {
		t.Fatalf("witness without changed tests = %v, want nil", got)
	}
	writeFile(t, dir, "broken_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestBroken(t *testing.T) { t.Fatal(\"red\") }\n")
	if got, err := witness(dir, "go test -count=1 ./...", []string{"broken_test.go"}, time.Minute, "undefined: x", redWhole); got != nil || err != nil {
		t.Fatalf("witness with a failing change = %v, want nil", got)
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

// #499 verifier, through the range: an unchanged test that sets package state is what lets a new test pass in the whole
// package. The budgeted run selects only the new test, so it runs without that setup and fails. The change's own code runs
// it the same way and it fails there too, so the red only shows that the test needs its package. It is no witness.
func TestRangeCheckDoesNotCountATestThatOnlyFailsWithoutItsSetup(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module scratch\n\ngo 1.21\n")
	writeFile(t, dir, "scratch.go", "package scratch\n")
	writeFile(t, dir, "a_setup_test.go", "package scratch\n\nimport \"testing\"\n\nvar ready bool\n\nfunc TestSetup(t *testing.T) { ready = true }\n")
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commitAll(t, dir, "base")
	writeFile(t, dir, "dep_test.go", "package scratch\n\nimport \"testing\"\n\nfunc TestDep(t *testing.T) {\n\tif !ready {\n\t\tt.Fatal(\"ready is not set\")\n\t}\n}\n")
	writeFile(t, dir, "scratch.go", "package scratch\n\nfunc Extra() int { return 1 }\n")
	commitAll(t, dir, "dep")
	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"scratch.go", "dep_test.go"}, 2*time.Minute)
	if err != nil {
		t.Fatalf("RedCheckRange: %v", err)
	}
	if len(rep.Red) != 0 {
		t.Fatalf("red = %v: TestDep fails only without TestSetup, so it is not a witness", rep.Red)
	}
	if len(rep.Unjudged) != 1 || rep.Unjudged[0].Test != "scratch.TestDep" || !strings.Contains(rep.Unjudged[0].Reason, "without the package's other tests") {
		t.Fatalf("unjudged = %+v, want scratch.TestDep named with the isolation reason", rep.Unjudged)
	}
}

// #499 guard, written after the helper: the budget narrows a go test run to the names the testing package reports, a
// Test, Example or Fuzz function with nothing lower case after the prefix. A method, a helper, TestMain and a file that
// is not a Go test file are not names a run selects.
func TestChangedGoTestsNamesWhatGoTestRunsByName(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a_test.go", "package a\n\nimport \"testing\"\n\n"+
		"func TestOne(t *testing.T) {}\n"+
		"func Test(t *testing.T) {}\n"+
		"func Testing(t *testing.T) {}\n"+
		"func TestMain(m *testing.M) {}\n"+
		"func ExampleOne() {}\n"+
		"func FuzzOne(f *testing.F) {}\n"+
		"func helper() {}\n"+
		"type T struct{}\n"+
		"func (T) TestMethod(t *testing.T) {}\n")
	writeFile(t, dir, "notes.txt", "func TestNotGo() {}\n")
	got := changedGoTests(dir, []string{"a_test.go", "missing_test.go", "notes.txt"})
	if want := []string{"ExampleOne", "FuzzOne", "Test", "TestOne"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
}

// #499 guard, written after the helper: a go test run is narrowed only when the suite does not select its own tests. A
// suite with -run keeps that selection, and no names leave the argv as it was.
func TestWithTestNamesKeepsTheSuitesOwnSelection(t *testing.T) {
	argv := []string{"go", "test", "-json", "-count=1", "./pkg"}
	want := []string{"go", "test", "-json", "-run", "^(TestA|TestB)$", "-count=1", "./pkg"}
	if got := withTestNames(argv, []string{"TestA", "TestB"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("narrowed argv = %q, want %q", got, want)
	}
	if got := withTestNames(argv, nil); !reflect.DeepEqual(got, argv) {
		t.Fatalf("no names changed the argv: %q", got)
	}
	own := []string{"go", "test", "-json", "-run=TestOwn", "./pkg"}
	if got := withTestNames(own, []string{"TestA"}); !reflect.DeepEqual(got, own) {
		t.Fatalf("a suite's own -run was overridden: %q", got)
	}
}

// #499: a suite the deadline ends has reported only the tests it finished. Judged as a whole, a new test that never
// ran reads as absent, and the gate answers "no new test fails" about a test it never executed. The run must name the
// deadline instead, so the unreached test cannot be read as passing.
func TestRangeCheckFailsClosedWhenItsSuiteOutlivesTheDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	// TestAFastPin finishes first and passes on the base commit. TestZSlowRed is the defect's witness, but it runs past
	// the deadline, so only the first test reports.
	writeFile(t, dir, "agent_test.go", "package rc\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\n"+
		"func TestAFastPin(t *testing.T) {}\n\n"+
		"func TestZSlowRed(t *testing.T) {\n\ttime.Sleep(time.Minute)\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	commitAll(t, dir, "change")
	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"agent_test.go"}, 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "could not be judged (timed out after 10s)") {
		t.Fatalf("a suite the deadline ended must not be judged: err = %v, red = %v, pins nothing = %v", err, rep.Red, rep.PinsNothing)
	}
}

// #499 guard: the run that confirms a red on the change's own code is bounded like the others. The change's code is the
// only one that starts slowly, so only that run outlives the deadline: the verdict must be a timeout, never a red.
func TestRangeCheckFailsClosedWhenTheConfirmationOutlivesTheDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "agent_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	writeFile(t, dir, "order.go", "package rc\n\nimport \"time\"\n\nfunc init() { time.Sleep(time.Minute) }\n\nfunc Order() string { return \"abc\" }\n\nfunc Len() int { return len(Order()) }\n")
	commitAll(t, dir, "change")
	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"agent_test.go"}, 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "could not be judged (timed out after 10s)") {
		t.Fatalf("a red the change's own code cannot confirm within the deadline must not be judged: err = %v, red = %v", err, rep.Red)
	}
}

// #499: a package slower than the deadline must not hide the test the change adds. The base run and the candidate run
// name only the changed tests, so an existing test that outlives the deadline is never run to reach them.
func TestRangeCheckJudgesARedTestInAPackageSlowerThanTheDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	// The file sorts before the change's, so a run of the whole package spends the deadline on it.
	writeFile(t, dir, "a_slow_test.go", "package rc\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlowSetup(t *testing.T) {\n\ttime.Sleep(time.Minute)\n}\n")
	commitAll(t, dir, "slow package")
	writeFile(t, dir, "agent_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	// The change also fixes the defect the test pins, so the change's own code passes it: a red is a witness only when it does.
	writeFile(t, dir, "order.go", "package rc\n\nfunc Order() string { return \"abc\" }\n\nfunc Len() int { return len(Order()) }\n")
	commitAll(t, dir, "change")
	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"agent_test.go"}, 10*time.Second)
	if err != nil {
		t.Fatalf("a new test in a package slower than the deadline must still be judged: %v", err)
	}
	if want := []string{"example.com/rc.TestOrderIsSorted"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v (pins nothing: %v)", rep.Red, want, rep.PinsNothing)
	}
}

// #499 guard: the budget names the tests a change touches, so an existing test the change edits keeps its name and is
// judged. A row added to a table test that already passed at base is the case a name filter would drop.
func TestRangeCheckJudgesAnExistingTestTheChangeEdits(t *testing.T) {
	if testing.Short() {
		t.Skip("real git and go runner")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "order_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestLen(t *testing.T) {\n\tfor _, want := range []int{3, 4} {\n\t\tif Len() != want {\n\t\t\tt.Fatal(Len())\n\t\t}\n\t}\n}\n")
	commitAll(t, dir, "change")
	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"order_test.go"}, 2*time.Minute)
	if err != nil {
		t.Fatalf("RedCheckRange: %v", err)
	}
	if len(rep.Red) != 0 {
		t.Fatalf("red = %v: TestLen also fails on the change's own code, so it is not a witness", rep.Red)
	}
	if len(rep.Unjudged) != 1 || rep.Unjudged[0].Test != "example.com/rc.TestLen" {
		t.Fatalf("unjudged = %+v, want example.com/rc.TestLen: an existing test the change edited must be judged, not dropped by the budget", rep.Unjudged)
	}
}

// #499 guard: the budget is a Go concern. A pytest suite still runs its changed files whole, so its verdicts are the
// ones it gave before the budget existed.
func TestRangeCheckKeepsANonGoSuiteWholeAsBefore(t *testing.T) {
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
	commitAll(t, dir, "change")
	rep, err := RedCheckRange(dir, "", "HEAD~1", []string{"tests/test_order.py"}, 2*time.Minute)
	if err != nil {
		t.Fatalf("RedCheckRange: %v", err)
	}
	if want := []string{"tests/test_order.py::test_sorted"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v (pins nothing: %v)", rep.Red, want, rep.PinsNothing)
	}
	if want := []string{"tests/test_order.py::test_letters"}; !reflect.DeepEqual(rep.PinsNothing, want) {
		t.Fatalf("pins nothing = %v, want %v", rep.PinsNothing, want)
	}
}
