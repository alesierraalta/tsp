package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/testutil"
)

// redcheckRepo commits a Go module whose Order breaks its "sorted" contract, then lets the test add files.
func redcheckRepo(t *testing.T, agentTest string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/rc\n\ngo 1.21\n")
	write("order.go", "package rc\n\nfunc Order() string { return \"cab\" }\n")
	write("order_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestOrderLen(t *testing.T) {\n\tif len(Order()) != 3 {\n\t\tt.Fatal()\n\t}\n}\n")
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"},
		{"add", "-A"}, {"commit", "-qm", "base"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if agentTest != "" {
		write("agent_test.go", agentTest)
	}
	return dir
}

func runRedcheckCLI(t *testing.T, bin, dir string) (int, string) {
	t.Helper()
	cmd := exec.Command(bin, "redcheck", "--cwd", dir)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), string(out)
	}
	if err != nil {
		t.Fatalf("redcheck: %v", err)
	}
	return 0, string(out)
}

// The command's exit code is the verdict an agent acts on: 0 when at least one new test fails on the unmodified
// code (a defect witness exists), 1 when no new test fails there or none was added, 2 when nothing could be
// judged. A new test that passes beside a witness may check a promise the code keeps, so it is listed but
// never turns the verdict: telling the agent to make it fail would push it to break a correct test.
func TestRedcheckExitCodesAndReport(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if testing.Short() {
		t.Skip("builds the CLI and runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	const sorted = "func TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n"
	const blind = "func TestOrderNotEmpty(t *testing.T) {\n\tif Order() == \"\" {\n\t\tt.Fatal()\n\t}\n}\n"
	head := "package rc\n\nimport \"testing\"\n\n"
	cases := []struct {
		name     string
		dir      string
		wantCode int
		want     []string
		absent   []string
	}{
		{"only passing new tests pin nothing", redcheckRepo(t, head+blind), 1,
			[]string{"passes on the unmodified code: example.com/rc.TestOrderNotEmpty", "no new test fails on the unmodified code"}, []string{"fails on the unmodified code:"}},
		{"a passing test beside a witness is listed, not failed", redcheckRepo(t, head+sorted+blind), 0,
			[]string{"fails on the unmodified code: example.com/rc.TestOrderIsSorted", "passes on the unmodified code: example.com/rc.TestOrderNotEmpty"}, []string{"change each"}},
		{"every new test fails", redcheckRepo(t, head+sorted), 0,
			[]string{"fails on the unmodified code: example.com/rc.TestOrderIsSorted", "every new test fails on the unmodified code"}, []string{"pins nothing"}},
		{"no test was added", redcheckRepo(t, ""), 1, []string{"no test file was added or changed"}, nil},
		{"a test that does not compile", redcheckRepo(t, head+"func TestBroken(t *testing.T) { nope() }\n"), 2, []string{"could not be run test by test"}, []string{"fails on the unmodified code"}},
		{"outside a repository", t.TempDir(), 2, []string{"not inside a git repository"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out := runRedcheckCLI(t, bin, tc.dir)
			if code != tc.wantCode {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantCode, out)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("output missing %q:\n%s", w, out)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(out, a) {
					t.Errorf("output must not contain %q:\n%s", a, out)
				}
			}
		})
	}
}

// A test file pytest cannot import gives no verdict: the witnesses that did collect still judge the change,
// and the file that did not is named with its reason instead of hiding behind a failed run.
func TestRedcheckNamesAFilePytestCouldNotCollect(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the CLI and runs pytest")
	}
	if err := exec.Command("python3", "-m", "pytest", "--version").Run(); err != nil {
		t.Skip("pytest not installed")
	}
	bin := buildCLI(t)
	dir := t.TempDir()
	write := func(rel, body string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("calc.py", "def add(a, b):\n    return a - b\n")
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"},
		{"add", "-A"}, {"commit", "-qm", "base"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("tests/test_calc.py", "from calc import add\n\ndef test_add():\n    assert add(2, 2) == 4\n")
	write("tests/test_db.py", "import tsp_missing_module\n\ndef test_db():\n    pass\n")
	code, out := runRedcheckCLI(t, bin, dir)
	for _, want := range []string{
		"fails on the unmodified code: tests/test_calc.py::test_add",
		"could not collect: tests/test_db.py (ModuleNotFoundError: No module named 'tsp_missing_module')",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if code != 0 {
		t.Errorf("exit %d, want 0 (a witness exists):\n%s", code, out)
	}
}

// --falsify judges the green half on the agent's candidate fix and restores the source itself: only a test
// red at HEAD and green with the fix is a witness, and the source is back at HEAD when the command returns.
func TestRedcheckFalsifyNamesWitnessesAndRestoresTheSource(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the CLI and runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	dir := redcheckRepo(t, "package rc\n\nimport \"testing\"\n\n"+
		"func TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n\n"+
		"func TestWrongReason(t *testing.T) {\n\tt.Fatal(\"unrelated\")\n}\n")
	head, err := exec.Command("git", "-C", dir, "show", "HEAD:order.go").Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "order.go"), []byte("package rc\n\nfunc Order() string { return \"abc\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := runRedcheckArgs(t, bin, dir, "--falsify")
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (a witness exists)\n%s", code, out)
	}
	for _, want := range []string{
		"witness: example.com/rc.TestOrderIsSorted",
		"wrong_reason: example.com/rc.TestWrongReason",
		"saved the candidate fix:",
		"restored source files: order.go",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "order.go")); err != nil || string(got) != string(head) {
		t.Fatalf("order.go = %q, want HEAD's %q (%v)", got, head, err)
	}
	patches, err := filepath.Glob(filepath.Join(dir, ".git", "tsp", "falsify", "*.patch"))
	if err != nil || len(patches) != 1 {
		t.Fatalf("patches = %v, %v; want one under the git dir", patches, err)
	}
}

// Without a source diff the command refuses before it touches anything.
func TestRedcheckFalsifyRefusesWithoutASourceDiff(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the CLI and runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	dir := redcheckRepo(t, "package rc\n\nimport \"testing\"\n\nfunc TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	code, out := runRedcheckArgs(t, bin, dir, "--falsify")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\n%s", code, out)
	}
	if !strings.Contains(out, "write the candidate fix in the source first") {
		t.Errorf("output missing the candidate-fix refusal:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "agent_test.go")); err != nil {
		t.Fatalf("the refused run removed the agent's test: %v", err)
	}
}

// A save that fails leaves the fix in the working tree, so the run must not claim it saved anything: an agent
// that trusted the claim would hand-revert the only copy of its fix. The files it names as still changed are
// the ones git still reports, never the ones the command meant to restore.
func TestRedcheckFalsifyDoesNotClaimASaveThatFailed(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the CLI and runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	dir := redcheckRepo(t, "package rc\n\nimport \"testing\"\n\nfunc TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	if err := os.WriteFile(filepath.Join(dir, "order.go"), []byte("package rc\n\nfunc Order() string { return \"abc\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(dir, "order.go"))
	if err != nil {
		t.Fatal(err)
	}
	// A file where the patch directory must go makes the save fail.
	if err := os.WriteFile(filepath.Join(dir, ".git", "tsp"), []byte("not a directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := runRedcheckArgs(t, bin, dir, "--falsify")
	if code != 2 {
		t.Fatalf("exit = %d, want 2 (nothing could be judged)\n%s", code, out)
	}
	if strings.Contains(out, "saved the candidate fix:") {
		t.Errorf("the run claims it saved a patch that never landed:\n%s", out)
	}
	if !strings.Contains(out, "still changed: order.go") {
		t.Errorf("output must name the source the failed save left in the tree:\n%s", out)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "order.go")); err != nil || string(got) != string(source) {
		t.Fatalf("the failed save left no copy of the fix: %q, %v", got, err)
	}
}

func runRedcheckArgs(t *testing.T, bin, dir string, extra ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"redcheck", "--cwd", dir}, extra...)...)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), string(out)
	}
	if err != nil {
		t.Fatalf("redcheck %v: %v", extra, err)
	}
	return 0, string(out)
}

func runRedcheckCapturing(t *testing.T, bin, dir string, extra ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"redcheck", "--cwd", dir}, extra...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), stdout.String(), stderr.String()
	}
	if err != nil {
		t.Fatalf("redcheck %v: %v", extra, err)
	}
	return 0, stdout.String(), stderr.String()
}

func parseSingleJSONObject(t *testing.T, stdout string) map[string]any {
	t.Helper()
	trimmed := strings.TrimSpace(stdout)
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		t.Fatalf("stdout must be a single JSON object, got %q", stdout)
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		t.Fatalf("decode JSON from stdout %q: %v", stdout, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		t.Fatalf("stdout contained trailing content after the single JSON object: %q (err=%v)", stdout, err)
	}
	return obj
}

func TestRedcheckJSON(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if testing.Short() {
		t.Skip("builds the CLI and runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	const sorted = "func TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n"
	const blind = "func TestOrderNotEmpty(t *testing.T) {\n\tif Order() == \"\" {\n\t\tt.Fatal()\n\t}\n}\n"
	head := "package rc\n\nimport \"testing\"\n\n"

	type uncollected struct {
		File   string `json:"file"`
		Reason string `json:"reason"`
	}
	type reportPayload struct {
		TestFiles   []string      `json:"test_files"`
		Red         []string      `json:"red"`
		PinsNothing []string      `json:"pins_nothing"`
		NewCode     []string      `json:"new_code"`
		Uncollected []uncollected `json:"uncollected"`
		Exit        int           `json:"exit"`
	}

	reportCases := []struct {
		name      string
		agentTest string
		wantCode  int
		want      reportPayload
	}{
		{
			name:      "new test fails on HEAD",
			agentTest: head + sorted,
			wantCode:  0,
			want: reportPayload{
				TestFiles:   []string{"agent_test.go"},
				Red:         []string{"example.com/rc.TestOrderIsSorted"},
				PinsNothing: []string{},
				NewCode:     []string{},
				Uncollected: []uncollected{},
				Exit:        0,
			},
		},
		{
			name:      "new test passes on HEAD",
			agentTest: head + blind,
			wantCode:  1,
			want: reportPayload{
				TestFiles:   []string{"agent_test.go"},
				Red:         []string{},
				PinsNothing: []string{"example.com/rc.TestOrderNotEmpty"},
				NewCode:     []string{},
				Uncollected: []uncollected{},
				Exit:        1,
			},
		},
	}

	expectedKeys := map[string]bool{
		"test_files":   true,
		"red":          true,
		"pins_nothing": true,
		"new_code":     true,
		"uncollected":  true,
		"exit":         true,
	}

	for _, tc := range reportCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := redcheckRepo(t, tc.agentTest)
			code, stdout, stderr := runRedcheckCapturing(t, bin, dir, "--json")
			if code != tc.wantCode {
				t.Fatalf("exit = %d, want %d\nstdout=%q\nstderr=%q", code, tc.wantCode, stdout, stderr)
			}
			if stderr != "" {
				t.Fatalf("stderr = %q, want empty", stderr)
			}
			raw := parseSingleJSONObject(t, stdout)
			if len(raw) != len(expectedKeys) {
				t.Fatalf("keys = %v, want exact keys %v", raw, expectedKeys)
			}
			for k := range expectedKeys {
				if _, ok := raw[k]; !ok {
					t.Fatalf("missing key %q in %v", k, raw)
				}
			}
			var got reportPayload
			if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &got); err != nil {
				t.Fatalf("unmarshal: %v\nstdout=%q", err, stdout)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("outside a repository", func(t *testing.T) {
		dir := t.TempDir()
		code, stdout, stderr := runRedcheckCapturing(t, bin, dir, "--json")
		if code != 2 {
			t.Fatalf("exit = %d, want 2\nstdout=%q\nstderr=%q", code, stdout, stderr)
		}
		if stderr != "" {
			t.Fatalf("stderr = %q, want empty", stderr)
		}
		raw := parseSingleJSONObject(t, stdout)
		if len(raw) != 2 {
			t.Fatalf("error keys = %v, want exact keys error and exit", raw)
		}
		var got struct {
			Error string `json:"error"`
			Exit  int    `json:"exit"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &got); err != nil {
			t.Fatalf("unmarshal error: %v\nstdout=%q", err, stdout)
		}
		if got.Exit != 2 || !strings.Contains(got.Error, "not inside a git repository") {
			t.Fatalf("got %+v, want exit=2 and non-repository message", got)
		}
	})

	t.Run("uncollected python file", func(t *testing.T) {
		if err := exec.Command("python3", "-m", "pytest", "--version").Run(); err != nil {
			t.Skip("pytest not installed")
		}
		dir := t.TempDir()
		write := func(rel, body string) {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("calc.py", "def add(a, b):\n    return a - b\n")
		for _, args := range [][]string{
			{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"},
			{"add", "-A"}, {"commit", "-qm", "base"},
		} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		write("tests/test_calc.py", "from calc import add\n\ndef test_add():\n    assert add(2, 2) == 4\n")
		write("tests/test_db.py", "import tsp_missing_module\n\ndef test_db():\n    pass\n")
		code, stdout, stderr := runRedcheckCapturing(t, bin, dir, "--json")
		if code != 0 {
			t.Fatalf("exit = %d, want 0\nstdout=%q\nstderr=%q", code, stdout, stderr)
		}
		if stderr != "" {
			t.Fatalf("stderr = %q, want empty", stderr)
		}
		_ = parseSingleJSONObject(t, stdout)
		var got reportPayload
		if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &got); err != nil {
			t.Fatalf("unmarshal: %v\nstdout=%q", err, stdout)
		}
		want := reportPayload{
			TestFiles:   []string{"tests/test_calc.py", "tests/test_db.py"},
			Red:         []string{"tests/test_calc.py::test_add"},
			PinsNothing: []string{},
			NewCode:     []string{},
			Uncollected: []uncollected{{
				File:   "tests/test_db.py",
				Reason: "ModuleNotFoundError: No module named 'tsp_missing_module'",
			}},
			Exit: 0,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
}

// The TSP run and the check that follows it judge the same revision: `--since` names the commit the work unit
// started from, so a test committed with its unit is judged against the code before it, exactly as `tsp check
// --since` reads the same range. Without it the test is inside HEAD and nothing was "added or changed".
func TestRedcheckSinceJudgesTheCommitRange(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if testing.Short() {
		t.Skip("builds the CLI and runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	dir := redcheckRepo(t, "")
	const sorted = "func TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "agent_test.go"), []byte("package rc\n\nimport \"testing\"\n\n"+sorted), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "work unit"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	code, stdout, stderr := runRedcheckCapturing(t, bin, dir, "--json")
	if code != 1 {
		t.Fatalf("HEAD holds the test, so nothing was added or changed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if got := parseSingleJSONObject(t, stdout)["test_files"]; len(got.([]any)) != 0 {
		t.Fatalf("without --since the unit is inside HEAD: test_files = %v", got)
	}

	code, stdout, stderr = runRedcheckCapturing(t, bin, dir, "--json", "--since", "HEAD~1")
	if code != 0 {
		t.Fatalf("the unit's test fails on the code before it: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	raw := parseSingleJSONObject(t, stdout)
	files, _ := raw["test_files"].([]any)
	if len(files) != 1 || files[0] != "agent_test.go" {
		t.Fatalf("test_files = %v, want the unit's test", raw["test_files"])
	}
	red, _ := raw["red"].([]any)
	if len(red) != 1 || red[0] != "example.com/rc.TestOrderIsSorted" {
		t.Fatalf("red = %v, want the witness the base code gives", raw["red"])
	}

	// A ref nobody can resolve is the caller's mistake, answered in the same object.
	code, stdout, _ = runRedcheckCapturing(t, bin, dir, "--json", "--since", "nope")
	if code != 2 {
		t.Fatalf("code=%d, want 2 for a ref that does not resolve: %q", code, stdout)
	}
	if got := parseSingleJSONObject(t, stdout)["error"]; got == nil {
		t.Fatalf("the refusal must carry an error: %q", stdout)
	}

	// A --since that names nothing is refused, never read as HEAD: a typo must not become a silent answer.
	code, stdout, _ = runRedcheckCapturing(t, bin, dir, "--json", "--since", " ")
	if code != 2 || !strings.Contains(stdout, "names no ref") {
		t.Fatalf("a blank --since is a usage error: code=%d stdout=%q", code, stdout)
	}
}

// Ignored local-only tests and files git knows stay reportable in the plain and --since forms, while
// nested repositories (ignored, unignored and linked worktrees) are not the change's tests.
func TestRedcheckIgnoredLocalOnlyAndNestedRepositoriesInBothForms(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if testing.Short() {
		t.Skip("builds the CLI and runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	dir := redcheckRepo(t, "")
	write := func(rel, body string) {
		t.Helper()
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write(".gitignore", ".runs/\nnested-repo/\nmylocal/\ngenerated/\n*_local_test.go\n")
	write("generated/keep_test.go", "package rc\n\n// old\n")
	write("mylocal/keep.go", "package rc\n\nfunc helper() {}\n")
	git("add", ".gitignore")
	git("add", "-f", "generated/keep_test.go", "mylocal/keep.go")
	git("commit", "-qm", "ignore rules")

	write(".runs/old/ws/.git/HEAD", "ref: refs/heads/main\n")
	write(".runs/old/ws/array_test.go", "package zap\n")
	write("nested-repo/.git/HEAD", "ref: refs/heads/main\n")
	write("nested-repo/old_test.go", "package nested\n")
	write("unignored-nested/.git/HEAD", "ref: refs/heads/main\n")
	write("unignored-nested/other_test.go", "package nested\n")
	write("linked/.git", "gitdir: ../.git/worktrees/linked\n")
	write("linked/linked_test.go", "package linked\n")
	write("a_local_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestLocalFile(t *testing.T) { t.Fatal(\"red local file\") }\n")
	write("mylocal/m_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestMyLocal(t *testing.T) { t.Fatal(\"red local folder\") }\n")
	write("generated/keep_test.go", "package rc\n\n// new\n")
	write("agent_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestOrderIsSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")

	wantFiles := []string{"a_local_test.go", "agent_test.go", "generated/keep_test.go", "mylocal/m_test.go"}
	wantRed := []string{"example.com/rc.TestLocalFile", "example.com/rc.TestOrderIsSorted", "example.com/rc/mylocal.TestMyLocal"}
	check := func(args ...string) {
		t.Helper()
		code, stdout, stderr := runRedcheckCapturing(t, bin, dir, args...)
		if code != 0 || stderr != "" {
			t.Fatalf("args %v: code=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
		raw := parseSingleJSONObject(t, stdout)
		var files []string
		for _, f := range raw["test_files"].([]any) {
			files = append(files, f.(string))
		}
		if !reflect.DeepEqual(files, wantFiles) {
			t.Fatalf("args %v: test_files = %v, want %v", args, files, wantFiles)
		}
		var red []string
		for _, r := range raw["red"].([]any) {
			red = append(red, r.(string))
		}
		if !reflect.DeepEqual(red, wantRed) {
			t.Fatalf("args %v: red = %v, want %v", args, red, wantRed)
		}
	}
	check("--json")
	git("add", "-f", "agent_test.go", "generated/keep_test.go")
	git("commit", "-qm", "work unit")
	check("--json", "--since", "HEAD~1")
}

// --falsify judges the working tree's candidate fix against HEAD and restores the source to HEAD, so a --since
// revision would name a base it never judges: silently judging against HEAD anyway is the typo-as-answer the
// blank --since check refuses, so the combination is a usage error before anything is saved or restored.
func TestRedcheckFalsifyRefusesSince(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the CLI")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	dir := redcheckRepo(t, "")
	const fix = "package rc\n\nfunc Order() string { return \"abc\" }\n"
	if err := os.WriteFile(filepath.Join(dir, "order.go"), []byte(fix), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := runRedcheckArgs(t, bin, dir, "--falsify", "--since", "HEAD~1")
	if code != 2 {
		t.Fatalf("exit = %d, want 2 (a usage error)\n%s", code, out)
	}
	if !strings.Contains(out, "--falsify") || !strings.Contains(out, "--since") {
		t.Errorf("the refusal names both flags:\n%s", out)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "order.go")); err != nil || string(got) != fix {
		t.Errorf("a refused run saves and restores nothing: order.go = %q (%v)", got, err)
	}
	patches, err := filepath.Glob(filepath.Join(dir, ".git", "tsp", "falsify", "*.patch"))
	if err != nil || len(patches) != 0 {
		t.Errorf("patches = %v, %v; want none", patches, err)
	}
}

// The text path names the revision it judged: with --since that commit, without it HEAD — and the flagless
// message stays byte-identical to the one the command always printed.
func TestRedcheckTextNamesTheJudgedRevision(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if testing.Short() {
		t.Skip("builds the CLI")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	bin := buildCLI(t)
	dir := redcheckRepo(t, "")
	// A second commit that changes source only: no test was added or changed against either base, so both
	// runs end on the "no test file" line, each naming its own revision.
	if err := os.WriteFile(filepath.Join(dir, "order.go"), []byte("package rc\n\nfunc Order() string { return \"abc\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "source only"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	code, out := runRedcheckArgs(t, bin, dir)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (nothing to pin)\n%s", code, out)
	}
	if want := "tsp redcheck: no test file was added or changed since HEAD, so no defect is pinned."; !strings.Contains(out, want) {
		t.Errorf("without --since the message stays byte-identical:\n%s", out)
	}
	code, out = runRedcheckArgs(t, bin, dir, "--since", "HEAD~1")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (nothing to pin)\n%s", code, out)
	}
	if want := "tsp redcheck: no test file was added or changed since HEAD~1, so no defect is pinned."; !strings.Contains(out, want) {
		t.Errorf("with --since the message names the revision it judged:\n%s", out)
	}
}
