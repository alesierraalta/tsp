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

func TestPerTestDoesNotWritePythonCache(t *testing.T) {
	if testing.Short() {
		t.Skip("real Python runner")
	}
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("PYTHONDONTWRITEBYTECODE", "")
	dir := t.TempDir()
	if out, err := exec.Command("python3", "-m", "pytest", "--version").CombinedOutput(); err != nil {
		t.Skipf("pytest unavailable: %s", out)
	}
	if err := os.WriteFile(filepath.Join(dir, "test_sample.py"), []byte("def test_sample():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outcomes, code, out, err := PerTest(dir, "python3 -m pytest test_sample.py", 30*time.Second)
	if err != nil || code != 0 || !outcomes["test_sample.py::test_sample"] {
		t.Fatalf("per-test outcome: %v %d %v %s", outcomes, code, err, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "test_sample.py" {
		t.Fatalf("runner wrote into repository: %v %v", entries, err)
	}
}

func TestCapturedRunnerOutcomes(t *testing.T) {
	for _, tc := range []struct {
		file, suite string
		want        map[string]bool
	}{
		{"jest-29.7.0.json", "jest", map[string]bool{"outer passes": true, "outer fails": false}},
		{"vitest-2.1.9.json", "vitest run", map[string]bool{"outer passes": true, "outer fails": false}},
		{"cargo-1.96.1.txt", "cargo test", map[string]bool{"tests::passes": true, "tests::fails": false}},
	} {
		t.Run(tc.suite, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			_, parse, err := perTestCommand(tc.suite)
			if err != nil || parse == nil {
				t.Fatalf("unsupported: %v", err)
			}
			if got := parse(string(data)); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
			if got := parse("build failed: not a report"); len(got) != 0 {
				t.Fatalf("invalid report: %v", got)
			}
		})
	}
}

func TestParseTAP(t *testing.T) {
	out := "TAP version 13\n# Subtest: escapes tags\nok 1 - escapes tags\n  ---\n  duration_ms: 0.8\n  ...\nnot ok 2 - escapes single quotes\n  ---\n  error: 'x'\n  ...\n# Subtest: file\n    ok 1 - nested case\nnot ok 3 - file\n1..3\n"
	got := parseTAP(out)
	want := map[string]bool{"escapes tags": true, "escapes single quotes": false, "file/nested case": true, "file": false}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if p, ok := got[k]; !ok || p != v {
			t.Fatalf("%s: got %v/%v, want %v (%v)", k, p, ok, v, got)
		}
	}
}

// TestDecodeTAPName reverses the escaping node's TAP reporter applies to a test name (#778). Every row is a
// real `node --test --test-reporter=tap` line of node v26.13.0: its tapEscape writes \b \f \t \n \r \v as a
// backslash and a letter, then doubles every backslash (so a control character prints as two backslashes and a
// letter), doubles a lone backslash, and writes # as \#. A directive (# SKIP, # TODO, # time=) is an unescaped #
// and is stripped by the line pattern before decoding, never part of the name.
func TestDecodeTAPName(t *testing.T) {
	for _, tc := range []struct{ escaped, want string }{
		{"\\#12: a \\\\ b", "#12: a \\ b"},                   // test('#12: a \\ b')        -> not ok 1 - \#12: a \\ b
		{"tab\\\\there", "tab\there"},                        // test('tab\there')          -> not ok 3 - tab\\there (a real tab)
		{"line\\\\nbreak", "line\nbreak"},                    // test('line\nbreak')        -> not ok 4 - line\\nbreak (a real line break)
		{"back\\\\slash", "back\\slash"},                     // test('back\\slash')        -> not ok 4 - back\\slash
		{"hash \\# inside", "hash # inside"},                 // test('hash # inside')      -> ok 5 - hash \# inside
		{"literal \\\\\\# escape", "literal \\# escape"},     // test('literal \\# escape') -> not ok 5 - literal \\\# escape
		{"skipped \\# SKIP reason", "skipped # SKIP reason"}, // ok 7 - skipped \# SKIP reason # SKIP not today
		{"parent \\# suite", "parent # suite"},
		{"child \\\\ nested", "child \\ nested"},
		{"\\\\", "\\"},                   // a name of one backslash     -> ok 6 - \\
		{"a\\\\", "a\\"},                 // a trailing backslash        -> ok - a\\
		{"a\\\\xb", "a\\xb"},             // backslash before another letter stays
		{"a\\\\tb", "a\tb"},              // a tab and a backslash+t both print as \\t: the control character wins
		{"plain name", "plain name"},     // untouched
		{"odd \\t tail", "odd \\t tail"}, // a lone backslash is kept, never guessed at
	} {
		if got := DecodeTAPName(tc.escaped); got != tc.want {
			t.Errorf("DecodeTAPName(%q) = %q, want %q", tc.escaped, got, tc.want)
		}
	}
}

// TestParseTAPDecodesEscapedNames reads a real node v26.13.0 TAP report whose test names carry #, a backslash,
// a tab, a line break, a literal \# and a nested suite (#778): the outcomes are keyed by the decoded names the
// source holds, and the # SKIP directive of a real skipped test is still read as a directive, not as the name.
func TestParseTAPDecodesEscapedNames(t *testing.T) {
	out := `TAP version 13
# Subtest: \#12: a \\ b
not ok 1 - \#12: a \\ b
  ---
  duration_ms: 1.757301
  ...
# Subtest: skipped \# SKIP inside
ok 2 - skipped \# SKIP inside # SKIP not today
  ---
  ...
# Subtest: tab\\there
not ok 3 - tab\\there
# Subtest: line\\nbreak
not ok 4 - line\\nbreak
# Subtest: literal \\\# escape
not ok 5 - literal \\\# escape
# Subtest: parent \# suite
    # Subtest: child \\ nested
    not ok 1 - child \\ nested
    1..1
not ok 6 - parent \# suite
1..6
`
	got := parseTAP(out)
	want := map[string]bool{
		"#12: a \\ b":                    false,
		"skipped # SKIP inside":          true,
		"tab\there":                      false,
		"line\nbreak":                    false,
		"literal \\# escape":             false,
		"parent # suite/child \\ nested": false,
		"parent # suite":                 false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestParseGoJSON(t *testing.T) {
	out := `{"Action":"run","Package":"p","Test":"TestA"}
{"Action":"pass","Package":"p","Test":"TestA","Elapsed":0}
{"Action":"fail","Package":"p","Test":"TestB","Elapsed":0}
{"Action":"pass","Package":"p/sub","Test":"TestA/case_1","Elapsed":0}
{"Action":"fail","Package":"p","Elapsed":0.1}
`
	got := parseGoJSON(out)
	want := map[string]bool{"p.TestA": true, "p.TestB": false, "p/sub.TestA/case_1": true}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s: got %v want %v", k, got[k], v)
		}
	}
}

func TestPerTestCommand(t *testing.T) {
	cases := map[string][]string{
		"node --test":             {"node", "--test", "--test-reporter=tap"},
		"go test ./...":           {"go", "test", "-json", "./..."},
		"go test -race ./...":     {"go", "test", "-json", "-race", "./..."},
		"sh run-tests.sh":         {"sh", "run-tests.sh"},
		"python3 -m pytest tests": {"python3", "-m", "pytest", "-rA", "-p", "no:cacheprovider", "--continue-on-collection-errors", "tests"},
		"pytest -q":               {"pytest", "-rA", "-p", "no:cacheprovider", "--continue-on-collection-errors", "-q"},
		"jest --runInBand":        {"jest", "--runInBand", "--json"},
		"npx jest x.test.js":      {"npx", "jest", "x.test.js", "--json"},
		"vitest run x.test.ts":    {"vitest", "run", "x.test.ts", "--reporter=json"},
		"npx vitest run":          {"npx", "vitest", "run", "--reporter=json"},
		"cargo test --lib":        {"cargo", "test", "--lib"},
	}
	for suite, want := range cases {
		got, _, err := perTestCommand(suite)
		if err != nil {
			t.Fatalf("%q: %v", suite, err)
		}
		if len(got) != len(want) {
			t.Fatalf("%q: %v", suite, got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%q: %v, want %v", suite, got, want)
			}
		}
	}
}

// An empty suite names no command, so a run has nothing to execute: it answers no outcome, no exit, no output, and no
// error. A tree holding the runner's module is present in half the cases, so the answer is the empty suite's and never
// the shadow refusal's (#660 review: the shadow check read the split words before the empty suite was answered).
func TestPerTestWithAnEmptySuiteAnswersNoOutcome(t *testing.T) {
	cases := []struct{ name, suite, shadow string }{
		{name: "empty", suite: ""},
		{name: "whitespace", suite: " \t\n "},
		{name: "empty in a shadowed tree", suite: "", shadow: "pytest.py"},
		{name: "whitespace in a shadowed tree", suite: "  \n\t", shadow: "pytest.py"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.shadow != "" {
				writeShadowingEntry(t, dir, tc.shadow)
			}
			outcomes, code, out, err := PerTest(dir, tc.suite, time.Minute)
			if outcomes != nil || code != -1 || out != "" || err != nil {
				t.Fatalf("PerTest(%q) = outcomes %v, code %d, out %q, err %v; want nil, -1, \"\", nil", tc.suite, outcomes, code, out, err)
			}
		})
	}
}

// go test ends a run on its own -timeout by panicking the test binary, and `go test -json` records that panic
// without any event for the test that hung: the report keeps the tests that finished, which read as a full pass
// (#610). A run the runner ended on its own timer stopped exactly where the cap would have stopped it, so the
// tests it never reported never ran.
func TestPerTestReadsAGoOwnTimeoutAsNotGreen(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/hang\n\ngo 1.21\n")
	writeFile(t, dir, "hang_test.go", "package hang\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestPass(t *testing.T) {}\n\nfunc TestHangs(t *testing.T) { time.Sleep(30 * time.Second) }\n")
	tests, code, out, err := perTest(dir, "go test -timeout 1s .", time.Minute)
	if !errors.Is(err, errSuiteTimedOut) {
		t.Fatalf("err = %v, want errSuiteTimedOut: the run reported %v, which is only the tests that finished\n%s", err, tests, tail(out, 600))
	}
	if !strings.Contains(err.Error(), "test timed out after 1s") {
		t.Fatalf("err = %v, want the runner's own statement of its timeout", err)
	}
	if code == 0 {
		t.Fatalf("code = %d, want the runner's failing exit status", code)
	}
	if !tests["example.com/hang.TestPass"] {
		t.Fatalf("tests = %v, want the outcome that did complete kept beside the error", tests)
	}
}

// Every runner the bench reads per test ends a run on its own timer and says so in its own words. Two of those
// statements leave a report that names only the tests that finished, all passing, and must be read as a cut run;
// the rest record the timeout as one failed test, which is a verdict the run keeps. Each shape is verbatim from
// its runner (cited per row), not a paraphrase, so the detector is pinned to what the tools really print.
func TestRunnerOwnTimeoutsAreReadAsNotGreen(t *testing.T) {
	goReport := `{"Action":"run","Package":"example.com/hang","Test":"TestPass"}
{"Action":"pass","Package":"example.com/hang","Test":"TestPass","Elapsed":0}
{"Action":"output","Package":"example.com/hang","Test":"TestHangs","Output":"panic: test timed out after 10m0s\n"}
{"Action":"fail","Package":"example.com/hang","Elapsed":600.04}`
	nodeReport := `TAP version 13
# Subtest: passes
ok 1 - passes
# Subtest: hangs
not ok 2 - hangs
  ---
  failureType: 'testTimeoutFailure'
  error: 'test timed out after 300ms'
  code: 'ERR_TEST_FAILURE'
  ...`
	pytestReport := `PASSED test_a.py::test_a
FAILED test_slow.py::test_slow - Failed: Timeout (>10.0s) from pytest-timeout.`
	for _, tc := range []struct {
		runner    string
		out       string
		tests     map[string]bool // the outcomes the run leaves for the parsers the bench reads it with
		cut       bool            // the timeout stopped the run before the rest of the suite reported
		noTimeout bool            // the runner has no timeout of its own: the cap is the only timer
	}{
		// go test panics the test binary (src/testing/test.go, timeout()), and `go test -json` emits no event for
		// the test that hung: TestPass is all the report holds.
		{runner: "go test", out: goReport, tests: parseGoJSON(goReport), cut: true},
		// jest's default circus runner (packages/jest-circus/src/utils.ts) fails the test with this message.
		{runner: "jest", out: "Exceeded timeout of 5000 ms for a test.\nAdd a timeout value to this test to increase the timeout, if this is a long-running test. See https://jestjs.io/docs/api#testname-fn-timeout.",
			tests: map[string]bool{"outer passes": true, "outer hangs": false}},
		// @vitest/runner's makeTimeoutMsg, shipped in @vitest/runner 2.1.9's dist/index.js.
		{runner: "vitest", out: "Test timed out in 5000ms.\nIf this is a long-running test, pass a timeout value as the last argument or configure it globally with \"testTimeout\".",
			tests: map[string]bool{"outer passes": true, "outer hangs": false}},
		// mocha's lib/runnable.js builds this message, and the bench reads mocha as one whole-suite result.
		{runner: "mocha", out: "Timeout of 2000ms exceeded. For async tests and hooks, ensure \"done()\" is called; if returning a Promise, ensure it resolves.",
			tests: map[string]bool{"suite": false}},
		{runner: "node --test", out: nodeReport, tests: parseTAP(nodeReport)},
		// pytest-timeout fails the test itself (PYTEST_FAILURE_MESSAGE), so the -rA summary names it failed.
		{runner: "pytest", out: pytestReport, tests: parsePytest(pytestReport)},
		// pytest-timeout's session limit stops the run between tests ("session-timeout: ... sec exceeded" is the
		// shouldfail message pytest_timeout.py sets): the tests that ran passed and the rest never ran.
		{runner: "pytest (session timeout)", out: "PASSED test_a.py::test_a\n!!!! Interrupted: session-timeout: 30.0 sec exceeded !!!!",
			tests: map[string]bool{"test_a.py::test_a": true}, cut: true},
		// Its thread method dumps a "Timeout" separator and exits, which is the only statement it leaves.
		{runner: "pytest (thread timeout)", out: "+++++++++++++++++++++++++++ Timeout +++++++++++++++++++++++++++\nPASSED test_a.py::test_a",
			tests: map[string]bool{"test_a.py::test_a": true}, cut: true},
		// cargo test --help names no timeout flag, so a passing cargo report is the suite's own verdict.
		{runner: "cargo test", out: "test tests::passes ... ok\n\ntest result: ok. 1 passed; 0 failed\n",
			tests: parseCargo("test tests::passes ... ok\n"), noTimeout: true},
	} {
		t.Run(tc.runner, func(t *testing.T) {
			said, cut := runnerTimedOut(tc.tests, tc.out)
			if tc.noTimeout {
				if said != "" || cut {
					t.Fatalf("%s has no timeout of its own, yet %q cut the run", tc.runner, said)
				}
				return
			}
			if cut != tc.cut {
				t.Fatalf("cut = %v, want %v (said %q, outcomes %v)", cut, tc.cut, said, tc.tests)
			}
			named := false
			for _, passed := range tc.tests {
				named = named || !passed
			}
			if !cut && !named {
				t.Fatalf("%s: its own timeout left a report that reads as a complete pass (%v)", tc.runner, tc.tests)
			}
			if cut && !strings.Contains(tc.out, said) {
				t.Fatalf("%s: cut on %q, which the run never printed", tc.runner, said)
			}
		})
	}
}

// node --test records its own timeout as a failed test, so the run is red rather than cut: a test that hangs on
// the code under judgement is a witness, and reading the timeout as a cut would throw that verdict away.
func TestPerTestKeepsTheVerdictOfANodeOwnTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	writeFile(t, dir, "a.test.js", "const test = require('node:test');\ntest('passes', () => {});\ntest('hangs', () => new Promise(() => {}));\n")
	tests, _, out, err := perTest(dir, "node --test --test-timeout=300 a.test.js", time.Minute)
	if err != nil {
		t.Fatalf("err = %v, want the verdict node reported\n%s", err, tail(out, 400))
	}
	if passed, ok := tests["hangs"]; !ok || passed {
		t.Fatalf("tests = %v, want hangs reported failed", tests)
	}
}

// A test that goes green once the bug is back asserts the defective behaviour instead of demanding the
// fix, and a test that is red everywhere proves nothing: the two are counted apart, because the first is
// what a human has to be told about. Only a suite the splitter can read per test shows either.
func TestDiscriminateNamesTheTestThatPinsTheDefect(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	caseDir, key := nodeCase(t)
	ws := agentWorkspace(t, caseDir, map[string]string{
		"tests/agent.test.js": "const test = require('node:test'); const assert = require('node:assert'); const s = require('../src.js');\n" +
			"test('demands the fix', () => { assert.equal(s.d1(), 'ok'); });\n" +
			"test('pins the bug', () => { assert.equal(s.d1(), 'bug'); });\n" +
			"test('always broken', () => { assert.equal(1, 2); });\n",
	})
	got := Discriminate(caseDir, ws, key, 2*time.Minute)
	if !got.Checked {
		t.Fatalf("not checked: %v", got.Notes)
	}
	if !got.Caught["D1"] || got.Caught["D2"] {
		t.Fatalf("caught = %v notes=%v", got.Caught, got.Notes)
	}
	if got.InvertedTests != 1 {
		t.Fatalf("inverted tests = %d, want 1: %v", got.InvertedTests, got.InvertedBy)
	}
	if names := got.InvertedBy["D1"]; len(names) != 1 || !strings.Contains(names[0], "pins the bug") {
		t.Fatalf("inverted_by[D1] = %v, want the one test that pins the bug", got.InvertedBy)
	}
	if got.BrokenTests != 2 {
		t.Fatalf("broken tests = %d, want 2 (the inverted one and the one that fails everywhere)", got.BrokenTests)
	}
	var inverted, ignored bool
	for _, n := range got.Notes {
		if strings.Contains(n, "pin the defective behaviour") {
			inverted = true
		}
		if strings.Contains(n, "were ignored") {
			ignored = true
		}
	}
	if !inverted || !ignored {
		t.Fatalf("both notes must be reported, got %v", got.Notes)
	}
}

// A real node case: one broken agent test must not hide the test that catches D1.
func TestDiscriminatePerTestSurvivesABrokenTest(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	caseDir, key := nodeCase(t)
	ws := agentWorkspace(t, caseDir, map[string]string{
		"tests/agent.test.js": "const test = require('node:test'); const assert = require('node:assert'); const s = require('../src.js');\n" +
			"test('d1 is fixed', () => { assert.equal(s.d1(), 'ok'); });\n" +
			"test('always broken', () => { assert.equal(1, 2); });\n",
	})
	got := Discriminate(caseDir, ws, key, 2*time.Minute)
	if !got.Checked || got.AllGreen {
		t.Fatalf("checked=%v allGreen=%v notes=%v", got.Checked, got.AllGreen, got.Notes)
	}
	if !got.Caught["D1"] || got.Caught["D2"] {
		t.Fatalf("caught = %v notes=%v", got.Caught, got.Notes)
	}
	if got.BrokenTests != 1 {
		t.Fatalf("broken tests = %d, want 1", got.BrokenTests)
	}
	if by := got.CaughtBy["D1"]; len(by) != 1 || by[0] != "d1 is fixed" {
		t.Fatalf("caught by = %v", got.CaughtBy)
	}
}

// A test that pins the defective behaviour is not a catch: it is green while the defect is there
// and red once it is fixed, so it resists the fix instead of demanding it.
func TestDiscriminateReportsInvertedTests(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	caseDir, key := nodeCase(t)
	ws := agentWorkspace(t, caseDir, map[string]string{
		"tests/agent.test.js": "const test = require('node:test'); const assert = require('node:assert'); const s = require('../src.js');\n" +
			"test('pins the bug', () => { assert.equal(s.d1(), 'bug'); });\n" +
			"test('catches d2', () => { assert.equal(s.d2(), 'ok'); });\n" +
			"test('red everywhere', () => { assert.equal(s.d1(), 'neither'); });\n",
	})
	got := Discriminate(caseDir, ws, key, 2*time.Minute)
	if got.Caught["D1"] {
		t.Fatal("a test asserting the defective value must not count as catching it")
	}
	if !got.Caught["D2"] {
		t.Fatalf("the sound test must still count: %v", got.Notes)
	}
	if got.InvertedTests != 1 {
		t.Fatalf("inverted = %d, want 1 (%v)", got.InvertedTests, got.Notes)
	}
	if got.BrokenTests != 2 {
		t.Fatalf("broken = %d, want 2 (the inverted one and the one red everywhere)", got.BrokenTests)
	}
	if by := got.InvertedBy["D1"]; len(by) != 1 || by[0] != "pins the bug" {
		t.Fatalf("inverted by = %v", got.InvertedBy)
	}
	if by := got.InvertedBy["D2"]; len(by) != 0 {
		t.Fatalf("a test red everywhere is broken, not inverted: %v", got.InvertedBy)
	}
	if !strings.Contains(strings.Join(got.Notes, " "), "pin the defective behaviour") {
		t.Fatalf("notes must name the failure: %v", got.Notes)
	}
}

// A test that hangs while the defect stands is killed by the timeout before the runner names it, so the
// run reports no per-test line at all. It is green on the fixed code and cannot pass on the defective
// code: that is a catch, not a test that never ran.
func TestDiscriminateCountsATestThatHangsOnTheDefectAsCaught(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	caseDir, key := nodeCase(t)
	ws := agentWorkspace(t, caseDir, map[string]string{
		"tests/agent.test.js": "const test = require('node:test'); const assert = require('node:assert'); const s = require('../src.js');\n" +
			"test('d1 settles', () => { while (s.d1() !== 'ok') {} });\n" +
			"test('d2 is fixed', () => { assert.equal(s.d2(), 'ok'); });\n",
	})
	got := Discriminate(caseDir, ws, key, 10*time.Second)
	if !got.Checked || !got.AllGreen {
		t.Fatalf("checked=%v allGreen=%v notes=%v", got.Checked, got.AllGreen, got.Notes)
	}
	if !got.Caught["D1"] || !got.Caught["D2"] {
		t.Fatalf("caught = %v, want both: the hang on D1 is a catch (notes=%v)", got.Caught, got.Notes)
	}
	if by := got.CaughtBy["D2"]; len(by) != 1 || by[0] != "d2 is fixed" {
		t.Fatalf("caught by[D2] = %v, want only the test that named its failure", got.CaughtBy)
	}
	if !strings.Contains(strings.Join(got.Notes, " "), "D1: caught by a run that stopped before reporting") {
		t.Fatalf("notes must say how D1 was caught: %v", got.Notes)
	}
}

// A test absent from a run that failed nothing proves nothing: a green run that simply did not list a
// test is not a catch.
func TestDiscriminateDoesNotCreditAnAbsentTestOnAGreenRun(t *testing.T) {
	if testing.Short() {
		t.Skip("runs node")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	caseDir, key := nodeCase(t)
	ws := agentWorkspace(t, caseDir, map[string]string{
		"tests/agent.test.js": "const test = require('node:test'); const s = require('../src.js');\n" +
			"if (s.d1() === 'ok') test('only listed on the fix', () => {});\n" +
			"test('always green', () => {});\n",
	})
	got := Discriminate(caseDir, ws, key, 10*time.Second)
	if got.Caught["D1"] || got.Caught["D2"] {
		t.Fatalf("caught = %v, want none (notes=%v)", got.Caught, got.Notes)
	}
}

// A Go test file the suite's build constraints exclude contributes no test name to the per-test run, so
// the run reads exactly like one where the agent wrote no test at all. It is named in the run's notes
// instead, and scoring stays as it was: a file that never compiled catches nothing either way.
func TestDiscriminateNotesAGoTestFileTheSuiteNeverCompiled(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	const catches = "package sub\n\nimport \"testing\"\n\nfunc TestOrderIsSorted(t *testing.T) {\n\tif got := Order(); got != \"abc\" {\n\t\tt.Fatalf(\"Order() = %q, want abc\", got)\n\t}\n}\n"
	const note = "test file not compiled in the suite run: "
	for _, tc := range []struct {
		name, suite, goflags, file, body string
		wantNote                         bool
		wantCaught                       bool
	}{
		{name: "a file gated by a build tag", file: "gated_arch_test.go", body: "//go:build 386 || arm || mips || mipsle || wasm\n\n" + catches, wantNote: true},
		{name: "a file gated by its filename", file: "agent_386_test.go", body: catches, wantNote: true},
		{name: "a file the suite compiles", file: "agent_test.go", body: catches, wantCaught: true},
		// A tag the suite asks for itself compiles the file: reporting it as uncompiled would be a note
		// about a test that ran.
		{name: "a file behind a tag the suite selects", suite: "go test -tags integration ./...", file: "gated_tag_test.go", body: "//go:build integration\n\n" + catches, wantCaught: true},
		{name: "a file behind a tag GOFLAGS selects", goflags: "-tags=integration", file: "gated_tag_test.go", body: "//go:build integration\n\n" + catches, wantCaught: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			suite := tc.suite
			if suite == "" {
				suite = "go test ./..."
			}
			t.Setenv("GOFLAGS", tc.goflags)
			caseDir, key := goSubpackageCase(t, suite)
			ws := agentWorkspace(t, caseDir, map[string]string{tc.file: tc.body})
			got := Discriminate(caseDir, ws, key, 2*time.Minute)
			notes := strings.Join(got.Notes, "; ")
			if named := strings.Contains(notes, note+tc.file); named != tc.wantNote {
				want := "absent"
				if tc.wantNote {
					want = "named as not compiled"
				}
				t.Fatalf("notes = %q, want the file %s", notes, want)
			}
			if got.Caught["D1"] != tc.wantCaught {
				t.Fatalf("caught[D1] = %v, want %v (notes = %q)", got.Caught["D1"], tc.wantCaught, notes)
			}
			if got.BrokenTests != 0 {
				t.Fatalf("broken tests = %d, want 0: the note must not move scoring (notes = %q)", got.BrokenTests, notes)
			}
		})
	}
}

// nodeCase is a two-defect fixture whose suite reports one result per test.
func nodeCase(t *testing.T) (string, Key) {
	t.Helper()
	caseDir := t.TempDir()
	files := map[string]string{
		"fixture/src.js":              "module.exports = { d1: () => 'bug', d2: () => 'bug' };\n",
		"fixture/tests/happy.test.js": "const test = require('node:test'); const assert = require('node:assert'); const s = require('../src.js');\ntest('exports', () => { assert.equal(typeof s.d1, 'function'); });\n",
		"fix/all/src.js":              "module.exports = { d1: () => 'ok', d2: () => 'ok' };\n",
		"fix/keep-D1/src.js":          "module.exports = { d1: () => 'bug', d2: () => 'ok' };\n",
		"fix/keep-D2/src.js":          "module.exports = { d1: () => 'ok', d2: () => 'bug' };\n",
	}
	for p, c := range files {
		full := filepath.Join(caseDir, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return caseDir, Key{ID: "node", Suite: "node --test", Defects: []Defect{{ID: "D1"}, {ID: "D2"}}}
}

// vitest's json reporter writes its report to a file instead of stdout, and a later run must not read the
// report the run before it left behind.
func TestRunCaptureReadsAVitestReportWrittenToAFile(t *testing.T) {
	dir := t.TempDir()
	write := "mkdir -p .vitest/json && printf '{\"testResults\":[]}' > .vitest/json/output.json"
	code, out := runCapture(dir, []string{"sh", "-c", write}, time.Minute)
	if code != 0 || !strings.Contains(out, `{"testResults":[]}`) {
		t.Fatalf("code=%d out=%q, want the report read from the file", code, out)
	}
	if _, out := runCapture(dir, []string{"sh", "-c", "true"}, time.Minute); strings.Contains(out, "testResults") {
		t.Fatalf("out=%q, want no report from the run before", out)
	}
}

// A wrapper's words are the caller's: declaring the runner it executes selects the parser and leaves the
// command whole, because the runner's reporter flags are not flags the wrapper promised to accept.
func TestDeclaredRunnerReadsAWrapperReport(t *testing.T) {
	argv, parse, err := perTestCommandWithRunner("sh run-suite.sh", "go test")
	if err != nil || !reflect.DeepEqual(argv, []string{"sh", "run-suite.sh"}) {
		t.Fatalf("argv = %q, %v; the wrapper must run as written", argv, err)
	}
	report := "TOPLEVEL=/tmp/tree\n=== RUN   TestOrder\n--- FAIL: TestOrder (0.00s)\nFAIL\nFAIL\texample.com/w\t0.00s\n"
	want := map[string]bool{"example.com/w.TestOrder": false}
	if got := parse(report); !reflect.DeepEqual(got, want) {
		t.Fatalf("outcomes = %v, want %v", got, want)
	}

	if _, _, err := perTestCommandWithRunner("sh run-suite.sh", "mystery test"); err == nil || !strings.Contains(err.Error(), "mystery test") {
		t.Fatalf("an undeclared runner must be refused by name: %v", err)
	}
	if _, parse, err := perTestCommandWithRunner("sh run-suite.sh", ""); err != nil || parse != nil {
		t.Fatalf("without a declaration a wrapper keeps one whole-suite result: parse=%v err=%v", parse != nil, err)
	}
}

// go test's text report names a passing package's tests only under -v, and names their package on the block's
// closing ok/FAIL line, so the outcomes wait for the line that says which package they belong to.
func TestParseGoTextNamesPassesFailsAndSubtests(t *testing.T) {
	out := "=== RUN   TestOuter\n=== RUN   TestOuter/passes\n--- PASS: TestOuter (0.00s)\n    --- PASS: TestOuter/passes (0.00s)\nok  \texample.com/w\t0.01s\n=== RUN   TestFails\n--- FAIL: TestFails (0.00s)\nFAIL\nFAIL\texample.com/w\t0.01s\n"
	want := map[string]bool{
		"example.com/w.TestOuter":        true,
		"example.com/w.TestOuter/passes": true,
		"example.com/w.TestFails":        false,
	}
	if got := parseGoText(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("outcomes = %v, want %v", got, want)
	}
}

// Declaring the runner a suite command already names selects nothing: the command is the built-in runner, so it
// keeps the reporter flag the parser needs, and the verdict cannot change because the caller spelled the runner
// out. Only a wrapper's words are left whole (#653 review 1, finding 3).
func TestDeclaredRunnerOnABuiltInCommandKeepsTheBuiltInPath(t *testing.T) {
	for _, tc := range []struct{ suite, runner string }{
		{"go test -count=1 ./...", "go test"},
		{"pytest tests/", "pytest"},
		{"npx jest tests/", "npx jest"},
		{"jest tests/", "jest"},
		{"npx vitest run", "npx vitest run"},
		{"node --test tests/", "node --test"},
		{"cargo test --lib", "cargo test"},
	} {
		wantArgv, wantParser, err := perTestCommand(tc.suite)
		if err != nil || wantParser == nil {
			t.Fatalf("%s: the built-in path must read it: parser=%v err=%v", tc.suite, wantParser != nil, err)
		}
		gotArgv, gotParser, err := perTestCommandWithRunner(tc.suite, tc.runner)
		if err != nil {
			t.Fatalf("%s with --suite-runner %q: %v", tc.suite, tc.runner, err)
		}
		if !reflect.DeepEqual(gotArgv, wantArgv) {
			t.Fatalf("%s with --suite-runner %q: argv = %q, want the built-in %q", tc.suite, tc.runner, gotArgv, wantArgv)
		}
		if gotParser == nil || len(gotParser("nothing here")) != 0 {
			t.Fatalf("%s with --suite-runner %q: the built-in parser must still read the output", tc.suite, tc.runner)
		}
	}
	// A wrapper still keeps its own words: this is the case the declaration exists for.
	argv, parser, err := perTestCommandWithRunner("sh run-suite.sh", "go test")
	if err != nil || parser == nil || !reflect.DeepEqual(argv, []string{"sh", "run-suite.sh"}) {
		t.Fatalf("a wrapper must run as written: argv=%q err=%v", argv, err)
	}
}

// Declaring a runner that the command already is selects nothing; a wrapper may declare the runners whose reports
// name each test with its file, and a wrapper around any other runner is refused instead of advertised (#653
// review 2, C1).
func TestDeclaredWrapperIsOnlyAWrapper(t *testing.T) {
	for _, runner := range SuiteRunners() {
		if _, parser, _ := builtinSuiteCommand(strings.Fields(runner)); parser == nil {
			t.Fatalf("%q is declarable but no built-in command reads it", runner)
		}
		if declaredWrapper(runner, runner) {
			t.Fatalf("a --suite that already is %q must take the built-in path", runner)
		}
		if err := ValidateSuiteRunner(runner, runner); err != nil {
			t.Fatalf("%q as its own command must be accepted: %v", runner, err)
		}
	}
	if !declaredWrapper("sh run-suite.sh", "go test") {
		t.Fatal("a wrapper declares the runner it executes")
	}
	for _, runner := range []string{"go test", "pytest"} {
		if err := ValidateSuiteRunner("sh run-suite.sh", runner); err != nil {
			t.Fatalf("a wrapper declaring %q must be accepted: %v", runner, err)
		}
	}
	for _, runner := range []string{"node --test", "jest", "npx jest", "vitest run", "npx vitest run", "cargo test"} {
		if err := ValidateSuiteRunner("sh run-suite.sh", runner); err == nil || !strings.Contains(err.Error(), "names no test file") {
			t.Fatalf("a wrapper declaring %q must be refused by name: %v", runner, err)
		}
	}
	if err := ValidateSuiteRunner("sh run-suite.sh", "mystery test"); err == nil || !strings.Contains(err.Error(), "mystery test") {
		t.Fatalf("an unknown runner must be refused by name: %v", err)
	}
}

// `-m pytest` is the python interpreter's own flag sequence: only an interpreter makes the command pytest. A script
// that merely takes those words as its arguments is a wrapper, and injecting the interpreter's reporter flags would
// rewrite a command nobody wrote — a lossy wrapper then reads as a readable report (#656, item 1).
func TestPythonDashMPytestRequiresAnInterpreter(t *testing.T) {
	wrapper := []string{"./run-suite.sh", "-m", "pytest"}
	argv, parser, err := perTestCommandWithRunner("./run-suite.sh -m pytest", "pytest")
	if err != nil || parser == nil {
		t.Fatalf("a wrapper around pytest keeps the pytest parser: parser=%v err=%v", parser != nil, err)
	}
	if !reflect.DeepEqual(argv, wrapper) {
		t.Fatalf("argv = %q, want the wrapper's own words %q: the reporter flags are the interpreter's, not the wrapper's", argv, wrapper)
	}
	if !declaredWrapper("./run-suite.sh -m pytest", "pytest") {
		t.Fatal("./run-suite.sh -m pytest is a wrapper, never the built-in pytest")
	}
	for _, suite := range []string{
		"python -m pytest tests",
		"python3 -m pytest tests",
		"python3.11 -m pytest tests",
	} {
		argv, parser, err := perTestCommand(suite)
		if err != nil || parser == nil {
			t.Fatalf("%q: the built-in path must read it: parser=%v err=%v", suite, parser != nil, err)
		}
		if !contains(argv, "-rA") {
			t.Fatalf("%q: argv = %q, want the interpreter's reporter flags injected", suite, argv)
		}
	}
	// The interpreter is the bare word PATH resolves: a path to one is a file the change can rewrite (#657).
	for _, suite := range []string{
		"/usr/bin/python3 -m pytest tests",
		"./.venv/bin/python3 -m pytest tests",
		"./python3 -m pytest tests",
	} {
		if !declaredWrapper(suite, "pytest") {
			t.Fatalf("%q is a wrapper: a path is not the interpreter", suite)
		}
	}
}

// refusedByTree runs the built-in python -m pytest suite in dir and returns the root entry the tree was refused
// for, and nothing for a run the tree did not shadow. The refusal is observable through the run alone, so every
// form python's finder resolves is checked as a run, and a refused run is asserted to have executed nothing
// (#658, #660 item 1).
func refusedByTree(t *testing.T, dir string) string {
	t.Helper()
	outcomes, code, out, err := PerTest(dir, "python3 -m pytest", time.Minute)
	var shadow runnerShadowedError
	if !errors.As(err, &shadow) {
		return ""
	}
	refusedRun(t, outcomes, code, out)
	return shadow.entry
}

// writeShadowingEntry places one tree entry: a file with that exact name, or, for a name ending in "/", the
// package directory python imports it as.
func writeShadowingEntry(t *testing.T, dir, rel string) {
	t.Helper()
	if name, isPackage := strings.CutSuffix(rel, "/"); isPackage {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "__main__.py"), []byte("raise SystemExit(0)\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte("raise SystemExit(0)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A run read as pytest's report imports from the tree root, so the judged tree's own pytest or _pytest runs in
// place of the runner or its internals, in whichever form CPython's finder resolves for a bare module name. A
// module below the root is not imported by name, and a neighbour that is not one of the forms the finder tries is
// not a module at all, so neither is refused (#658, #660 item 1).
func TestPerTestRefusesEveryRootModuleFormPythonImports(t *testing.T) {
	for _, tc := range []struct {
		name string
		rel  string
		want string
	}{
		{"root pytest.py", "pytest.py", "pytest.py"},
		// A pyc needs no source: python imports the sourceless module the same way (#660 item 1).
		{"root pytest.pyc", "pytest.pyc", "pytest.pyc"},
		{"root _pytest.pyc", "_pytest.pyc", "_pytest.pyc"},
		{"root pytest.so", "pytest.so", "pytest.so"},
		{"root pytest.pyd", "pytest.pyd", "pytest.pyd"},
		{"root pytest tagged extension", "pytest.cpython-314-x86_64-linux-gnu.so", "pytest.cpython-314-x86_64-linux-gnu.so"},
		{"root pytest abi3 extension", "pytest.abi3.so", "pytest.abi3.so"},
		{"root _pytest tagged abi3 extension", "_pytest.abi3-x86_64-linux-gnu.so", "_pytest.abi3-x86_64-linux-gnu.so"},
		{"root pytest/ package", filepath.Join("pytest", "__main__.py"), "pytest/"},
		{"root _pytest/ package", filepath.Join("_pytest", "__init__.py"), "_pytest/"},
		{"no root module", "tests/test_old.py", ""},
		{"nested pytest.py", filepath.Join("tests", "pytest.py"), ""},
		{"nested pytest.pyc", filepath.Join("tests", "pytest.pyc"), ""},
		// Names a module finder never resolves pytest from: its config, a test file about it, a neighbour.
		{"root pytest.ini", "pytest.ini", ""},
		{"root test_pytest.py", "test_pytest.py", ""},
		{"root pytest_backup.py", "pytest_backup.py", ""},
		{"root pytest.py.orig", "pytest.py.orig", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeShadowingEntry(t, dir, tc.rel)
			if got := refusedByTree(t, dir); got != tc.want {
				t.Fatalf("refusal for %s = %q, want %q", tc.rel, got, tc.want)
			}
		})
	}
}

// A package reached through a symlink is still the directory the finder imports from, so it is refused like the
// directory itself (#660 item 1).
func TestPythonModulePytestRefusesASymlinkedPackage(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "vendor", "pytest"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vendor", "pytest", "__main__.py"), []byte("raise SystemExit(0)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("vendor", "pytest"), filepath.Join(dir, "pytest")); err != nil {
		t.Skip("symlinks are unavailable: " + err.Error())
	}
	if got := refusedByTree(t, dir); got != "pytest/" {
		t.Fatalf("refusal for a symlinked package = %q, want %q", got, "pytest/")
	}
}

// refusedRun asserts that a run the tree shadowed executed nothing and reported nothing: the refusal happens before
// the command starts, so no outcome, no exit and no output of it can be read as the report (#658, #660).
func refusedRun(t *testing.T, outcomes map[string]bool, code int, out string) {
	t.Helper()
	if len(outcomes) != 0 || code != -1 || out != "" {
		t.Fatalf("a refused run must not execute or report: outcomes=%v code=%d out=%s", outcomes, code, out)
	}
}

// Python imports a sourceless module and an extension module exactly as it imports a source module: the finder
// resolves the bare name against every loader it supports, so each form at the tree root stands in for the runner
// and is refused for the same reason (#660 item 1).
func TestPythonModulePytestRefusesASourcelessOrExtensionRootModule(t *testing.T) {
	for _, name := range []string{
		"pytest.pyc",
		"_pytest.pyc",
		"pytest.so",
		"pytest.pyd",
		"pytest.cpython-314-x86_64-linux-gnu.so",
		"pytest.abi3.so",
		"_pytest.abi3-x86_64-linux-gnu.so",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), []byte("import nothing from here\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			outcomes, code, out, err := perTest(dir, "python3 -m pytest", time.Minute)
			var shadow runnerShadowedError
			if !errors.As(err, &shadow) || shadow.entry != name {
				t.Fatalf("err = %v, want %s named as the refused cause: outcomes=%v out=%s", err, name, outcomes, out)
			}
			refusedRun(t, outcomes, code, out)
		})
	}
}

// The suffix list is CPython's own, not a guess: every extension suffix the interpreter on PATH reports is a form
// its finder resolves pytest from, so each one shadows the runner (#660 item 1).
func TestRefusalCoversTheSuffixesTheInterpreterReports(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	out, err := exec.Command("python3", "-c", "import importlib.machinery as m; print('\\n'.join(m.EXTENSION_SUFFIXES + m.SOURCE_SUFFIXES + m.BYTECODE_SUFFIXES))").CombinedOutput()
	if err != nil {
		t.Fatalf("reading the interpreter's import suffixes: %v: %s", err, out)
	}
	suffixes := strings.Fields(string(out))
	if len(suffixes) < 2 {
		t.Fatalf("the interpreter reported no import suffixes: %q", out)
	}
	for _, suffix := range suffixes {
		for _, module := range []string{"pytest", "_pytest"} {
			t.Run(module+suffix, func(t *testing.T) {
				dir := t.TempDir()
				name := module + suffix
				if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/usr/bin/env python3\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if got := refusedByTree(t, dir); got != name {
					t.Fatalf("refusal for %s = %q, want %q: the interpreter imports it", name, got, name)
				}
			})
		}
	}
}

// Every run whose output is read as pytest's report takes the guard, whether it is the built-in runner or a wrapper
// the caller declared: -m in either spelling and the interpreter's own flags import pytest from the tree root, so the
// tree's own module stands in for the report nobody can then trust (#660 item 2).
func TestEveryRunReadAsPytestRefusesATreeThatShadowsTheRunner(t *testing.T) {
	refused := []struct{ suite, runner string }{
		{"python3 -m pytest", ""},
		// The compact spelling and the interpreter's own flags reach the same interpreter; as wrapper spellings they
		// normally keep their words, and the guard is what keeps the tree's module out of the witness path.
		{"python3 -mpytest", "pytest"},
		{"python3 -B -m pytest", "pytest"},
		{"sh run-suite.sh", "pytest"},
		{"./run-suite.sh -m pytest", "pytest"},
	}
	for _, tc := range refused {
		t.Run(tc.suite+" declaring "+tc.runner, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "pytest.py"), []byte("print(\"FAILED test_old.py::test_old - boom\")\nraise SystemExit(0)\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			outcomes, code, out, err := perTestWithRunner(dir, tc.suite, tc.runner, time.Minute)
			var shadow runnerShadowedError
			if !errors.As(err, &shadow) || shadow.entry != "pytest.py" {
				t.Fatalf("%q declaring %q: err = %v, want the root module named as the refused cause: outcomes=%v out=%s", tc.suite, tc.runner, err, outcomes, out)
			}
			refusedRun(t, outcomes, code, out)
		})
	}
	// A run read as another runner's report is untouched: only pytest imports the tree's pytest module by name.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pytest.py"), []byte("raise SystemExit(0)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ suite, runner string }{
		{"go test ./...", ""},
		{"go test ./...", "go test"},
		{"sh run-suite.sh", "go test"},
		{"node --test", ""},
	} {
		if _, _, _, err := perTestWithRunner(dir, tc.suite, tc.runner, time.Minute); func() bool {
			var shadow runnerShadowedError
			return errors.As(err, &shadow)
		}() {
			t.Fatalf("%q declaring %q is not read as pytest's report, so it is never refused for a pytest module: %v", tc.suite, tc.runner, err)
		}
	}
	// The bare `pytest` console script is not refused: python puts the script's own directory first on sys.path, not
	// the tree root, so the tree's module never stands in for the runner, and its own words run as written — with the
	// reporter flags the built-in path adds, and whether the caller repeats the declaration (#660 R3).
	shim := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$(dirname \"$0\")/argv\"\necho \"PASSED tests/test_old.py::test_old\"\n"
	if err := os.WriteFile(filepath.Join(shim, "pytest"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	wantArgs := "-rA\n-p\nno:cacheprovider\n--continue-on-collection-errors\ntests/test_old.py\n"
	for _, runner := range []string{"", "pytest"} {
		outcomes, code, out, err := perTestWithRunner(dir, "pytest tests/test_old.py", runner, time.Minute)
		var shadow runnerShadowedError
		if errors.As(err, &shadow) || code != 0 || !outcomes["tests/test_old.py::test_old"] {
			t.Fatalf("the console script declaring %q must run, never refuse the tree: outcomes=%v code=%d out=%s err=%v", runner, outcomes, code, out, err)
		}
		if args, _ := os.ReadFile(filepath.Join(shim, "argv")); string(args) != wantArgs {
			t.Fatalf("console script ran with %q, want %q: the reporter flags stay the built-in path's", args, wantArgs)
		}
	}
}

// The cause a refused run reports names what the entry stands in for: a pytest module replaces the runner, a
// _pytest module the runner's own internals. A reader of the refusal can tell which seam the tree took over
// (#660 item 5).
func TestRefusalCauseNamesTheRunnerOrItsInternals(t *testing.T) {
	for _, tc := range []struct{ entry, want string }{
		{"pytest.py", "the tree holds pytest.py, which python would import in place of the runner"},
		{"pytest.pyc", "the tree holds pytest.pyc, which python would import in place of the runner"},
		{"pytest/", "the tree holds pytest/, which python would import in place of the runner"},
		{"_pytest.py", "the tree holds _pytest.py, which python would import in place of the runner's internals"},
		{"_pytest.pyc", "the tree holds _pytest.pyc, which python would import in place of the runner's internals"},
		{"_pytest/", "the tree holds _pytest/, which python would import in place of the runner's internals"},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			dir := t.TempDir()
			writeShadowingEntry(t, dir, tc.entry)
			outcomes, code, out, err := PerTest(dir, "python3 -m pytest", time.Minute)
			var shadow runnerShadowedError
			if !errors.As(err, &shadow) {
				t.Fatalf("the tree's %s must refuse the run: err = %v outcomes=%v out=%s", tc.entry, err, outcomes, out)
			}
			refusedRun(t, outcomes, code, out)
			if got := err.Error(); got != tc.want {
				t.Fatalf("cause = %q, want %q", got, tc.want)
			}
		})
	}
}

// A root pytest.py is imported by `python -m pytest` and prints a stale failure. Its text is a file's output,
// never pytest's report, so the run is refused before it starts and the caller can name the tree as the reason
// the change is unjudgeable (#658).
func TestPythonModulePytestRefusesATreeThatShadowsTheRunner(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test_old.py"), []byte("def test_old():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pytest.py"), []byte("print(\"FAILED test_old.py::test_old - boom\")\nraise SystemExit(0)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outcomes, code, out, err := perTest(dir, "python3 -m pytest", time.Minute)
	var shadow runnerShadowedError
	if !errors.As(err, &shadow) || shadow.entry != "pytest.py" {
		t.Fatalf("err = %v, want the root module named as the refused cause: outcomes=%v out=%s", err, outcomes, out)
	}
	if want := "the tree holds pytest.py, which python would import in place of the runner"; err.Error() != want {
		t.Fatalf("refusal = %q, want %q", err.Error(), want)
	}
	refusedRun(t, outcomes, code, out)
}

// withPytestFlags places pytest's reporter flags where the interpreter's own flags end, the way the built-in path
// injects them, so a table row spells only the command it is about.
func withPytestFlags(argv ...string) []string {
	flags := pytestFlags()
	at := len(argv)
	for i, word := range argv {
		if filepath.Base(word) == "pytest" {
			at = i + 1
			break
		}
	}
	out := append([]string{}, argv[:at]...)
	out = append(out, flags...)
	return append(out, argv[at:]...)
}

// The plain spellings are the only built-in ones, and their argv is exactly what origin/main builds: the reporter
// flag the parser needs, injected where the runner reads it. Every prefixed or path-qualified spelling stays a
// wrapper, so a script in the tree can never be read as the runner it imitates (#656 item 2 withdrawn, #657).
func TestBuiltInRunnerSpellingsAndRealWrappers(t *testing.T) {
	builtIn := []struct {
		suite, runner string
		want          []string
	}{
		{"go test ./...", "go test", []string{"go", "test", "-json", "./..."}},
		{"go test -v ./...", "go test", []string{"go", "test", "-json", "-v", "./..."}},
		{"pytest tests/", "pytest", withPytestFlags("pytest", "tests/")},
		{"python3 -m pytest tests", "pytest", withPytestFlags("python3", "-m", "pytest", "tests")},
		{"npx jest tests/", "npx jest", []string{"npx", "jest", "tests/", "--json"}},
		{"jest tests/", "jest", []string{"jest", "tests/", "--json"}},
		{"npx vitest run x.test.ts", "npx vitest run", []string{"npx", "vitest", "run", "x.test.ts", "--reporter=json"}},
		{"vitest run x.test.ts", "vitest run", []string{"vitest", "run", "x.test.ts", "--reporter=json"}},
		{"cargo test --lib", "cargo test", []string{"cargo", "test", "--lib"}},
		{"node --test tests/", "node --test", []string{"node", "--test", "--test-reporter=tap", "tests/"}},
		// A reporter the caller already chose is never duplicated: node refuses two (#657).
		{"node --test --test-reporter=tap", "node --test", []string{"node", "--test", "--test-reporter=tap"}},
		{"node --test --test-reporter tap", "node --test", []string{"node", "--test", "--test-reporter", "tap"}},
		{"node --test --test-reporter=spec", "node --test", []string{"node", "--test", "--test-reporter=spec"}},
		// A reporter value that is not one of node's own names is a file the change can rewrite, so the command keeps
		// main's argv and node refuses the duplicate instead of that file rewriting the outcomes (#657).
		{"node --test --test-reporter=./tests/rep.test.mjs", "node --test", []string{"node", "--test", "--test-reporter=tap", "--test-reporter=./tests/rep.test.mjs"}},
		{"node --test --test-reporter ./x.mjs", "node --test", []string{"node", "--test", "--test-reporter=tap", "--test-reporter", "./x.mjs"}},
	}
	for _, tc := range builtIn {
		if declaredWrapper(tc.suite, tc.runner) {
			t.Fatalf("%q already is %q, so a declaration selects nothing", tc.suite, tc.runner)
		}
		if err := ValidateSuiteRunner(tc.suite, tc.runner); err != nil {
			t.Fatalf("%q declaring %q must be accepted: %v", tc.suite, tc.runner, err)
		}
		argv, parser, err := perTestCommandWithRunner(tc.suite, tc.runner)
		if err != nil || parser == nil {
			t.Fatalf("%q declaring %q: the built-in path must read it: parser=%v err=%v", tc.suite, tc.runner, parser != nil, err)
		}
		if !reflect.DeepEqual(argv, tc.want) {
			t.Fatalf("%q declaring %q: argv = %q, want the built-in %q", tc.suite, tc.runner, argv, tc.want)
		}
	}
	// The reviewers' probes: every one of these is a wrapper, and the declaration says how to read it. A built-in
	// runner reached behind `env`, a path or its own flags is what let a script in the tree name a witness (#657).
	wrappers := []struct{ suite, runner string }{
		{"./env go test ./...", "go test"},
		{"env PATH=./.evil:/usr/bin:/bin pytest", "pytest"},
		{"env CI=1 go test", "go test"},
		{"./xnode_modules/.bin/jest", "jest"},
		{"node_modules/.bin/jest", "jest"},
		{"sub/.venv/bin/pytest", "pytest"},
		{"/abs/path/pytest", "pytest"},
		{"npx --yes jest", "npx jest"},
		{"node --no-warnings --test", "node --test"},
		{"./pytest", "pytest"},
		{"./go", "go test"},
		// The rest of the spellings, each a wrapper for the same reason.
		{"bin/pytest", "pytest"},
		{"scripts/jest", "jest"},
		{"uv run pytest", "pytest"},
		{"python2 -m pytest tests", "pytest"},
		{"python3 -m ./pytest tests", "pytest"},
		{"/usr/bin/python3 -m pytest tests", "pytest"},
		{"./.venv/bin/python3 -m pytest tests", "pytest"},
		{"./run-suite.sh -m pytest", "pytest"},
		{"node --require ./setup.js --test", "node --test"},
		{"/usr/local/bin/node --test", "node --test"},
		{"/usr/local/bin/go test ./...", "go test"},
		{"/usr/local/bin/jest x.test.js", "jest"},
		{"npx go test", "go test"},
		{"npx pytest", "pytest"},
		{"npx cargo test", "cargo test"},
		{"npx node --test", "node --test"},
		{"npx -p jest jest", "npx jest"},
		{"go -C pkg test", "go test"},
		{"env -i go test", "go test"},
		{"sh run-suite.sh", "go test"},
		{"./run.sh", "pytest"},
		{"sh -c 'npx jest'", "npx jest"},
	}
	for _, tc := range wrappers {
		if !declaredWrapper(tc.suite, tc.runner) {
			t.Fatalf("%q is a wrapper around %q, never the built-in runner", tc.suite, tc.runner)
		}
		argv, parser, err := perTestCommandWithRunner(tc.suite, tc.runner)
		want := strings.Fields(tc.suite)
		if tc.suite == "sh -c 'npx jest'" {
			want = []string{"sh", "-c", "npx jest"}
		}
		if err != nil || parser == nil || !reflect.DeepEqual(argv, want) {
			t.Fatalf("%q declaring %q: argv=%q want=%q parser=%v err=%v", tc.suite, tc.runner, argv, want, parser != nil, err)
		}
	}
}

// A suite the host cannot even start is a failure of the check with its own error text, never a suite that ran and
// named no outcome: nothing ran, so nothing is missing from a report (#653 review 2, R5).
func TestPerTestReportsASuiteThatCannotStart(t *testing.T) {
	dir := t.TempDir()
	_, _, _, err := perTest(dir, "definitely-not-a-real-command-653", time.Minute)
	if err == nil {
		t.Fatal("a command that cannot start must fail")
	}
	if IsNoOutcome(err) {
		t.Fatalf("a command that cannot start is not an unjudgeable suite: %v", err)
	}
	if !strings.Contains(err.Error(), "could not start") || !strings.Contains(err.Error(), "definitely-not-a-real-command-653") {
		t.Fatalf("err = %v, want the start failure and the command it names", err)
	}
}

// TestParseTAPDropsASuiteThatFailedOnlyByItsChildren reads a real node v26.13.0 TAP report of two nested
// describes whose deep test fails (#779): node prints every suite around the failure as `not ok` with
// type 'suite' and failureType 'subtestsFailed', and those suites are not witnesses — the deep test is, under
// the full path the report names it (children are printed before their parent, so the path is completed as
// each parent line arrives).
func TestParseTAPDropsASuiteThatFailedOnlyByItsChildren(t *testing.T) {
	out := `TAP version 13
# Subtest: outer suite
    # Subtest: inner suite
        # Subtest: deep case
        not ok 1 - deep case
          ---
          duration_ms: 1.107585
          type: 'test'
          failureType: 'testCodeFailure'
          ...
        1..1
    not ok 1 - inner suite
      ---
      duration_ms: 1.873389
      type: 'suite'
      failureType: 'subtestsFailed'
      error: '1 subtest failed'
      ...
    # Subtest: shallow case
    ok 2 - shallow case
      ---
      duration_ms: 4.070214
      type: 'test'
      ...
    1..2
not ok 1 - outer suite
  ---
  duration_ms: 6.621383
  type: 'suite'
  failureType: 'subtestsFailed'
  error: '1 subtest failed'
  ...
1..1
`
	got := parseTAP(out)
	want := map[string]bool{
		"outer suite/inner suite/deep case": false,
		"outer suite/shallow case":          true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// TestParseTAPKeepsASuiteThatFailedByItself reads a real node v26.13.0 TAP report of a describe whose before
// hook throws (#779): the suite failed by itself, so its line is kept as an outcome (failureType 'hookFailed',
// not 'subtestsFailed'), and its cancelled child is still folded under it. A passing suite beside it is
// unchanged.
func TestParseTAPKeepsASuiteThatFailedByItself(t *testing.T) {
	out := `TAP version 13
# Subtest: hook suite
    # Subtest: never runs
    not ok 1 - never runs
      ---
      duration_ms: 0
      type: 'test'
      failureType: 'cancelledByParent'
      ...
    1..1
not ok 1 - hook suite
  ---
  duration_ms: 1.098677
  type: 'suite'
  failureType: 'hookFailed'
  error: 'boom in before'
  ...
# Subtest: ok suite
    # Subtest: passes here
    ok 1 - passes here
      ---
      duration_ms: 0.481586
      type: 'test'
      ...
    1..1
ok 2 - ok suite
  ---
  duration_ms: 7.717185
  type: 'suite'
  ...
1..2
`
	got := parseTAP(out)
	want := map[string]bool{
		"hook suite/never runs": false,
		"hook suite":            false,
		"ok suite/passes here":  true,
		"ok suite":              true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// TestParseTAPKeepsATestThatFailedByItsSubtests reads a real node v26.13.0 TAP report of a test whose t.test
// subtest fails (#779): the parent is type 'test', not 'suite', so it keeps its own line even with
// failureType 'subtestsFailed' — it is a witness in its own right, and the subtests fold under it.
func TestParseTAPKeepsATestThatFailedByItsSubtests(t *testing.T) {
	out := `TAP version 13
# Subtest: outer test
    # Subtest: inner subtest
    not ok 1 - inner subtest
      ---
      duration_ms: 2.042031
      type: 'test'
      failureType: 'testCodeFailure'
      ...
    # Subtest: inner passing
    ok 2 - inner passing
      ---
      duration_ms: 0.329547
      type: 'test'
      ...
    1..2
not ok 1 - outer test
  ---
  duration_ms: 4.262992
  type: 'test'
  failureType: 'subtestsFailed'
  error: '1 subtest failed'
  ...
# Subtest: sibling test
ok 2 - sibling test
  ---
  duration_ms: 0.24438
  type: 'test'
  ...
1..2
`
	got := parseTAP(out)
	want := map[string]bool{
		"outer test/inner subtest": false,
		"outer test/inner passing": true,
		"outer test":               false,
		"sibling test":             true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// TestParseTAPKeepsTheNameWhitespace reads real node v26.13.0 lines of tests whose names carry a trailing or
// a leading space (#779 probe): the name is everything the reporter printed after "- ", so the whitespace is
// part of the name and must reach the map untrimmed for locate to find the literal in the source.
func TestParseTAPKeepsTheNameWhitespace(t *testing.T) {
	out := "TAP version 13\nnot ok 1 - trailing \n  ---\n  type: 'test'\n  ...\nok 2 -  leading\n  ---\n  type: 'test'\n  ...\n1..2\n"
	got := parseTAP(out)
	want := map[string]bool{"trailing ": false, " leading": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// TestParseTAPIgnoresOutcomeLookingErrorText reads a real node v26.13.0 report of a test whose subtest failed
// and whose own error message is multi-line (#779 probe): node prints the message as a YAML block scalar, and
// the scalar's lines can look like outcome fields. They are indented deeper than the block's fields and must
// not rewrite the outcome: the parent is type 'test', keeps its line, and the subtest folds under it. Reading
// the scalar's lines as fields would drop the parent's line from the map — a failing test lost in silence.
func TestParseTAPIgnoresOutcomeLookingErrorText(t *testing.T) {
	out := `TAP version 13
# Subtest: outer test
    # Subtest: inner subtest
    not ok 1 - inner subtest
      ---
      duration_ms: 2.042031
      type: 'test'
      failureType: 'testCodeFailure'
      ...
    1..1
not ok 1 - outer test
  ---
  duration_ms: 4.262992
  type: 'test'
  location: '/var/tmp/x.test.js:2:1'
  failureType: 'testCodeFailure'
  error: |-
    boom
    type: 'suite'
    failureType: 'subtestsFailed'
  code: 'ERR_TEST_FAILURE'
  stack: |-
    TestContext.<anonymous> (/var/tmp/x.test.js:2:39)
  ...
1..1
`
	got := parseTAP(out)
	want := map[string]bool{
		"outer test":               false,
		"outer test/inner subtest": false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// TestParseTAPKeepsAnUnrelatedSamePrefixName reads real node v26.13.0 lines of a top-level test whose name
// carries a slash ('a/b') beside a nested test whose name is its prefix ('a' inside the suite 's') (#779
// probe): when the nested test's frame folds under its parent, only the keys that test's own line filed move,
// so the unrelated top-level test keeps its own name instead of being swallowed under the suite.
func TestParseTAPKeepsAnUnrelatedSamePrefixName(t *testing.T) {
	out := `TAP version 13
ok 1 - a/b
  ---
  type: 'test'
  ...
# Subtest: s
    ok 1 - a
      ---
      type: 'test'
      ...
ok 2 - s
  ---
  type: 'suite'
  ...
1..2
`
	got := parseTAP(out)
	want := map[string]bool{"a/b": true, "s": true, "s/a": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestPerTestEarlyEndNamesOnlyAnUnfinishedTest(t *testing.T) {
	const run = `{"Action":"run","Package":"p","Test":"A"}` + "\n"
	const pass = `{"Action":"pass","Package":"p","Test":"A"}` + "\n"
	const said = `{"Action":"output","Package":"p","Test":"A","Output":"signal: killed\\n"}` + "\n"
	const early = "the run ended early (killed by a signal, exit code -1)"
	for _, c := range []struct {
		code      int
		out, want string
	}{
		{-1, "no report", early},
		{-1, run + pass, early},
		{-1, run, early + " while running p.A"},
		{1, run + said + pass, ""},
		{1, run, ""},
	} {
		if got := EarlyEnd(c.code, c.out); got != c.want {
			t.Errorf("EarlyEnd(%d, %q) = %q, want %q", c.code, c.out, got, c.want)
		}
	}
}

func TestRunCutNamesTheTestsThatNeverFinished(t *testing.T) {
	event := func(action, name string) string {
		return `{"Action":"` + action + `","Package":"p","Test":"` + name + `"}` + "\n"
	}
	const capped = "timed out after 1s"
	for _, c := range []struct{ name, out, want string }{
		{"a finished test is not named", event("run", "A") + event("pass", "A") + event("run", "B"), capped + " while running p.B"},
		{"a parent is named by its unfinished subtest", event("run", "A") + event("run", "A/x"), capped + " while running p.A/x"},
		{"a parent whose subtests ended is named", event("run", "A") + event("run", "A/x") + event("pass", "A/x"), capped + " while running p.A"},
		{"a test waiting for its turn is not named", event("run", "A") + event("pause", "A") + event("run", "B"), capped + " while running p.B"},
		{"the oldest come first, three at most", event("run", "A") + event("run", "B") + event("run", "C") + event("run", "D"), capped + " while running p.A, p.B, p.C and 1 more"},
		{"every test finished", event("run", "A") + event("fail", "A"), capped},
		{"another runner's report", "ok 1 - a\n", capped},
	} {
		err := runCut(nil, c.out, true, time.Second)
		if !errors.Is(err, errSuiteTimedOut) || err.Error() != c.want {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}
