package bench

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func pyWrite(t *testing.T, dir, rel, body string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A tree's packages are what its import roots expose at their top: a package beside the root, a src layout, the
// distribution a monorepo declares at any depth, and a PEP 420 namespace directory. A module deeper inside one of
// them is that package's submodule — types.py inside pkg is never the stdlib module "types" — and a test tree names
// no package of its own (#690 review).
func TestTheTreeImportRootsAndTopLevelNames(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		roots []string
		names []string
	}{
		{
			name:  "flat layout with stdlib-named submodules",
			files: []string{"pkg/__init__.py", "pkg/types.py", "pkg/json.py", "app.py", "conftest.py", "tests/test_x.py"},
			roots: []string{"."},
			names: []string{"app", "pkg"},
		},
		{
			name:  "src layout",
			files: []string{"pyproject.toml", "src/pkg/__init__.py", "src/pkg/types.py", "tests/test_x.py"},
			roots: []string{".", "src"},
			names: []string{"pkg"},
		},
		{
			name: "a monorepo distribution deeper than six levels",
			files: []string{
				"services/one/backend/packages/x/pyproject.toml",
				"services/one/backend/packages/x/src/x/__init__.py",
				"services/one/backend/packages/x/src/x/types.py",
				"services/one/backend/packages/x/setup.cfg",
			},
			roots: []string{".", "services/one/backend/packages/x", "services/one/backend/packages/x/src"},
			names: []string{"x"},
		},
		{
			name:  "a PEP 420 namespace directory",
			files: []string{"src/nspkg/greet.py", "src/pkg/__init__.py"},
			roots: []string{".", "src"},
			names: []string{"nspkg", "pkg"},
		},
		{
			name:  "only test trees",
			files: []string{"tests/__init__.py", "tests/test_a.py", "conftest.py", "test_helpers.py"},
			roots: []string{"."},
			names: nil,
		},
		{
			name:  "an environment and a dependency tree",
			files: []string{"pkg/__init__.py", ".venv/lib/python3.14/site-packages/leaked/__init__.py", "node_modules/mod/index.py"},
			roots: []string{"."},
			names: []string{"pkg"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range tc.files {
				pyWrite(t, dir, file, "x = 1\n")
			}
			gotRoots := pythonImportRoots(dir)
			wantRoots := make([]string, 0, len(tc.roots))
			for _, root := range tc.roots {
				wantRoots = append(wantRoots, filepath.Join(dir, filepath.FromSlash(root)))
			}
			if strings.Join(gotRoots, ",") != strings.Join(wantRoots, ",") {
				t.Fatalf("roots = %q, want %q", gotRoots, wantRoots)
			}
			if got := pythonTopLevelNames(gotRoots); strings.Join(got, ",") != strings.Join(tc.names, ",") {
				t.Fatalf("names = %q, want %q", got, tc.names)
			}
		})
	}
}

// The interpreter a probe may run is the suite's own first word, and only when it is one: a wrapper such as
// `uv run python -m pytest` chooses the python and the environment it builds, so tsp claims no interpreter for it and
// runs no probe on its behalf (#690 review). The bare `pytest` console script is resolved separately from its own
// shebang.
func TestPythonModuleInterpreterNamesOnlyTheRunInterpreter(t *testing.T) {
	for _, tc := range []struct {
		suite string
		want  string
	}{
		{"python3 -m pytest tests/test_change.py", "python3"},
		{"python3.13 -m pytest", "python3.13"},
		{"python -mpytest tests/test_change.py", "python"},
		{"python3 -u -m pytest tests/test_change.py", "python3"},
		{"python3 -m pytest -q", "python3"},
		{`"/home/me/repo/.venv/bin/python" -m pytest tests/test_change.py`, "/home/me/repo/.venv/bin/python"},
		{"uv run python -m pytest tests/test_change.py", ""},
		{"uv run pytest tests/test_change.py", ""},
		{"env python3 -m pytest tests/test_change.py", ""},
		{"./python3 -m pytest tests/test_change.py", ""},
		{"python3 tests/test_change.py", ""},
		{"go test ./...", ""},
	} {
		if got := pythonModuleInterpreter(tc.suite); got != tc.want {
			t.Errorf("pythonModuleInterpreter(%q) = %q, want %q", tc.suite, got, tc.want)
		}
	}
}

// A bare pytest run is the console script PATH resolves: when the script's shebang names a python interpreter, the
// run gets the tree's PYTHONPATH prepend and its probe, and a script whose interpreter cannot be read reliably stays
// unprobed (#696).
func TestBarePytestResolvesItsConsoleScriptInterpreter(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	envPath, err := exec.LookPath("env")
	if err != nil {
		t.Skip("env is not on PATH")
	}
	for _, tc := range []struct {
		name string
		sheb string
		want string
	}{
		{name: "absolute python", sheb: "#!" + python, want: python},
		{name: "python with args", sheb: "#!" + python + " -u", want: python},
		{name: "env python3", sheb: "#!" + envPath + " python3", want: "python3"},
		{name: "not python", sheb: "#!/bin/sh", want: ""},
		{name: "no shebang", sheb: "echo hi", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "pytest"), []byte(tc.sheb+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+filepath.Dir(python))
			if got := pythonModuleInterpreter("pytest tests/test_change.py"); got != tc.want {
				t.Fatalf("pythonModuleInterpreter(pytest) = %q, want %q", got, tc.want)
			}
		})
	}
}

// A bare pytest console script whose shebang names python gets the tree's own import roots first on PYTHONPATH and
// is probed with that interpreter, so a foreign package is still named (#696).
func TestBarePytestGetsTheTreeRootsAndTheProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("console script shebangs are not used on Windows")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	tree, other, hooks := t.TempDir(), t.TempDir(), t.TempDir()
	pyWrite(t, tree, "src/pkg/__init__.py", "def f():\n    return 1\n")
	pyWrite(t, other, "pkg/__init__.py", "def f():\n    return 2\n")
	bin := t.TempDir()
	script := "#!" + python + "\nimport os\nprint(os.environ.get('PYTHONPATH', ''))\n"
	if err := os.WriteFile(filepath.Join(bin, "pytest"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	t.Setenv("PYTHONPATH", other)
	code, out, timedOut, startErr := runCaptureDetail(tree, []string{"pytest"}, 10*time.Second)
	if startErr != nil || timedOut || code != 0 {
		t.Fatalf("bare pytest run failed: code=%d timedOut=%v startErr=%v out=%q", code, timedOut, startErr, out)
	}
	wantEnv := strings.Join([]string{tree, filepath.Join(tree, "src"), other}, string(os.PathListSeparator))
	if strings.TrimSpace(out) != wantEnv {
		t.Fatalf("pytest PYTHONPATH = %q, want %q", strings.TrimSpace(out), wantEnv)
	}

	pyWrite(t, hooks, "sitecustomize.py", "import importlib.util, sys\n\n"+
		"class Finder:\n    def find_spec(self, name, path=None, target=None):\n"+
		"        if name != 'pkg':\n            return None\n"+
		"        return importlib.util.spec_from_file_location('pkg', "+pythonLiteral(t, filepath.Join(other, "pkg", "__init__.py"))+")\n\n"+
		"sys.meta_path.insert(0, Finder())\n")
	t.Setenv("PYTHONPATH", hooks)
	foreign := filepath.Join(other, "pkg", "__init__.py")
	if leak := foreignPythonImport(tree, "pytest tests/test_change.py"); leak != "pkg from "+foreign {
		t.Fatalf("the probe must cover bare pytest and name the finder's path, got %q", leak)
	}
}

// A bare pytest console script whose shebang names python gets the tree root on PYTHONPATH, so a tree's own
// pytest.py can shadow the runner there just as it can for `python -m pytest`; the run is refused before it starts
// (#696).
func TestBarePytestWithKnownInterpreterRefusesATreeThatShadowsPytest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("console script shebangs are not used on Windows")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	tree, bin := t.TempDir(), t.TempDir()
	pyWrite(t, tree, "pytest.py", "print('FAILED tests/test_a.py::test_a - fake')\n")
	pyWrite(t, tree, "tests/test_a.py", "def test_a():\n    assert True\n")
	script := "#!" + python + "\nprint('PASSED tests/test_a.py::test_a')\n"
	if err := os.WriteFile(filepath.Join(bin, "pytest"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	outcomes, code, out, err := perTest(tree, "pytest tests/test_a.py", time.Minute)
	var shadow runnerShadowedError
	if !errors.As(err, &shadow) || shadow.entry != "pytest.py" {
		t.Fatalf("err = %v, want the root pytest.py named as the refused cause: outcomes=%v code=%d out=%q", err, outcomes, code, out)
	}
	refusedRun(t, outcomes, code, out)
}

// pytestShebangInterpreter reads the shebang line's interpreter without touching PATH, including env's -S form and
// lines that name no interpreter or a relative one.
func TestPytestShebangInterpreter(t *testing.T) {
	for _, tc := range []struct {
		line string
		want string
	}{
		{"#!/usr/bin/env -S python3 -E\n", "python3"},
		{"#!\n", ""},
		{"#!python3\n", ""},
	} {
		if got := pytestShebangInterpreter(tc.line); got != tc.want {
			t.Errorf("pytestShebangInterpreter(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}

// A python suite and its probe read the tree's own roots before anything the caller inherited: an editable install's
// .pth or a PYTHONPATH naming another checkout keeps its place after them, so the tree's packages resolve inside it
// (#682).
func TestPythonRunEnvPutsTheTreesOwnRootsFirst(t *testing.T) {
	dir := t.TempDir()
	pyWrite(t, dir, "pyproject.toml", "[project]\nname = \"pkg\"\n")
	pyWrite(t, dir, "src/pkg/__init__.py", "x = 1\n")
	roots := []string{dir, filepath.Join(dir, "src")}
	sep := string(os.PathListSeparator)
	for _, tc := range []struct {
		name string
		env  []string
		want []string
	}{
		{
			name: "an inherited PYTHONPATH stays after the tree's roots",
			env:  []string{"PATH=/bin", "PYTHONPATH=/other/src"},
			want: []string{"PATH=/bin", "PYTHONPATH=" + strings.Join(append(append([]string{}, roots...), "/other/src"), sep)},
		},
		{
			name: "no PYTHONPATH is named",
			env:  []string{"PATH=/bin"},
			want: []string{"PATH=/bin", "PYTHONPATH=" + strings.Join(roots, sep)},
		},
		{
			name: "an empty PYTHONPATH adds no empty entry",
			env:  []string{"PATH=/bin", "PYTHONPATH="},
			want: []string{"PATH=/bin", "PYTHONPATH=" + strings.Join(roots, sep)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pythonRunEnv(tc.env, dir); strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("env = %q, want %q", got, tc.want)
			}
		})
	}
}

// The tree's own roots settle a package another checkout also declares: the run reads the judged copy, and the probe
// says so (#682, #690).
func TestTheJudgedTreeResolvesItsOwnPackageAheadOfAnotherCheckout(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	tree, other := t.TempDir(), t.TempDir()
	pyWrite(t, tree, "src/pkg/__init__.py", "def f():\n    return 1\n")
	pyWrite(t, other, "pkg/__init__.py", "def f():\n    return 2\n")
	t.Setenv("PYTHONPATH", other)

	cmd := exec.Command("python3", "-c", "import pkg;print(pkg.__file__)")
	cmd.Dir = tree
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(out)), other) {
		t.Fatalf("the fixture must leak pkg from %q first: %v\n%s", other, err, out)
	}
	if leak := foreignPythonImport(tree, "python3 -m pytest tests/test_change.py"); leak != "" {
		t.Fatalf("the judged tree's own roots settle its package inside it: %q", leak)
	}
}

// A distribution installs a finder of its own (PEP 660), and no PYTHONPATH order overrides a finder: the probe is
// what keeps a verdict from being read out of that other tree, and it names the path the finder resolves (#682).
func TestTheProbeNamesAFinderThatResolvesOutsideTheTree(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	tree, other, hooks := t.TempDir(), t.TempDir(), t.TempDir()
	pyWrite(t, tree, "src/pkg/__init__.py", "def f():\n    return 1\n")
	pyWrite(t, other, "pkg/__init__.py", "def f():\n    return 2\n")
	pyWrite(t, hooks, "sitecustomize.py", "import importlib.util, sys\n\n"+
		"class Finder:\n    def find_spec(self, name, path=None, target=None):\n"+
		"        if name != 'pkg':\n            return None\n"+
		"        return importlib.util.spec_from_file_location('pkg', "+pythonLiteral(t, filepath.Join(other, "pkg", "__init__.py"))+")\n\n"+
		"sys.meta_path.insert(0, Finder())\n")
	t.Setenv("PYTHONPATH", hooks)

	foreign := filepath.Join(other, "pkg", "__init__.py")
	if leak := foreignPythonImport(tree, "python3 -m pytest tests/test_change.py"); leak != "pkg from "+foreign {
		t.Fatalf("the probe must name what the finder resolves, got %q", leak)
	}
}

// pythonLiteral is path as a python string literal.
func pythonLiteral(t *testing.T, path string) string {
	t.Helper()
	return "'" + strings.ReplaceAll(path, "'", "\\'") + "'"
}

// killRecordedProcess kills the process whose pid is in pidFile, and only while its command line still carries
// marker: a pid that has since been reused is another process and is left alone.
func killRecordedProcess(pidFile, marker string) {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
		return
	}
	cmdline, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		out, psErr := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
		if psErr != nil {
			return
		}
		cmdline = out
	}
	if !strings.Contains(string(cmdline), marker) {
		return
	}
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Kill()
	}
}

// A process the probe starts can hold its output open past the cap: the probe must answer at the cap instead of
// waiting for the process that outlived it (#690 review). Skipped where there are no process groups to kill.
func TestTheProbeAnswersAtItsCap(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no process groups to kill")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	tree, hooks := t.TempDir(), t.TempDir()
	pyWrite(t, tree, "src/pkg/__init__.py", "def f():\n    return 1\n")
	pidFile := filepath.Join(hooks, "child.pid")
	// -I keeps the child from reading PYTHONPATH, so it never loads this hook again; stdout and stderr stay
	// inherited, so it still holds the probe's output open past the cap, which is what this test is about (#808).
	pyWrite(t, hooks, "sitecustomize.py", "import subprocess, sys\n"+
		"p = subprocess.Popen([sys.executable, '-I', '-c', 'import time;time.sleep(75)', "+pythonLiteral(t, pidFile)+"])\n"+
		"open("+pythonLiteral(t, pidFile)+", 'w').write(str(p.pid))\n")
	t.Cleanup(func() { killRecordedProcess(pidFile, pidFile) })
	t.Setenv("PYTHONPATH", hooks)

	start := time.Now()
	leak := foreignPythonImportWithin(tree, "python3 -m pytest tests/test_change.py", 2*time.Second)
	elapsed := time.Since(start)
	if leak != "" {
		t.Fatalf("a probe that was cut claims nothing, got %q", leak)
	}
	// The cap is 2s; 10s leaves generous room for startup and process-group cleanup on a loaded machine while
	// still failing well before the 75s sleep a probe that waited for its child would observe.
	if elapsed > 10*time.Second {
		t.Fatalf("the probe outlived its cap: %s", elapsed)
	}
}

// A suite whose interpreter tsp cannot name says nothing: a wrapper runs its own environment, and no leak may be
// claimed for a run the probe never made (#682, #690 review).
func TestTheProbeClaimsNothingForAnInterpreterItCannotName(t *testing.T) {
	tree := t.TempDir()
	pyWrite(t, tree, "src/pkg/__init__.py", "def f():\n    return 1\n")
	for _, suite := range []string{
		"uv run pytest tests/test_change.py",
		"uv run python -m pytest tests/test_change.py",
		"./python3 -m pytest tests/test_change.py",
		"go test ./...",
	} {
		if leak := foreignPythonImport(tree, suite); leak != "" {
			t.Fatalf("%q is not a python module run tsp can probe: %q", suite, leak)
		}
	}
}

// The bare interpreter pytestInterpreter answers when the repository holds no environment is the host's own python,
// and only that run is reported as a copy without an environment (#683).
func TestSystemPythonSuiteNamesTheBareInterpreterOnly(t *testing.T) {
	for _, tc := range []struct {
		suite string
		want  bool
	}{
		{"python3 -m pytest tests/test_change.py", true},
		{"python -m pytest tests/test_change.py", true},
		{"python3.13 -m pytest tests/test_change.py", true},
		{`"/home/me/repo/.venv/bin/python" -m pytest tests/test_change.py`, false},
		{"uv run pytest tests/test_change.py", false},
		{"uv run python -m pytest tests/test_change.py", false},
		{"pytest tests/test_change.py", false},
		{"go test ./...", false},
	} {
		if got := systemPythonSuite(tc.suite); got != tc.want {
			t.Errorf("systemPythonSuite(%q) = %v, want %v", tc.suite, got, tc.want)
		}
	}
}

// An import the host's python could not perform is the judged copy's missing environment, not a defect of the module
// it named: the answer carries the cause and the remedy (#683).
func TestAMissingImportOnTheHostPythonNamesTheMissingEnvironment(t *testing.T) {
	raw := NoOutcome(`the changed tests could not be run test by test with "python3 -m pytest": ImportError while loading conftest`)
	out := "conftest.py:3: in <module>\n    import psycopg\nE   ModuleNotFoundError: No module named 'psycopg'\n"
	got := noEnvironmentCause(raw, out)
	for _, want := range []string{"no environment of its own", "uv run pytest", "No module named 'psycopg'"} {
		if !strings.Contains(got.Error(), want) {
			t.Fatalf("the cause must name %q: %v", want, got)
		}
	}
	if !IsNoOutcome(got) {
		t.Fatalf("the answer stays unjudgeable: %v", got)
	}
	// An interpreter started with -m names the module it could not find without an exception type.
	if bare := noEnvironmentCause(raw, "/usr/bin/python3: No module named pytest"); !strings.Contains(bare.Error(), "no environment of its own") {
		t.Fatalf("a run whose python cannot find pytest is the same missing environment: %v", bare)
	}
	// A run that failed for another reason, or a failure that is not unjudgeable, keeps the answer it had.
	if other := noEnvironmentCause(raw, "no usable per-test report"); other.Error() != raw.Error() {
		t.Fatalf("a failure without an import keeps its text: %v", other)
	}
	failure := errors.New("not inside a git repository")
	if got := noEnvironmentCause(failure, out); got.Error() != failure.Error() {
		t.Fatalf("a failure is not an environment: %v", got)
	}
}
