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
// runs no probe on its behalf (#690 review).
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
		{"pytest tests/test_change.py", ""},
		{"./python3 -m pytest tests/test_change.py", ""},
		{"python3 tests/test_change.py", ""},
		{"go test ./...", ""},
	} {
		if got := pythonModuleInterpreter(tc.suite); got != tc.want {
			t.Errorf("pythonModuleInterpreter(%q) = %q, want %q", tc.suite, got, tc.want)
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
	if elapsed > 30*time.Second {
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
		"pytest tests/test_change.py",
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
