package bench

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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

// The tree's own package resolving from somewhere else is the leak the run must never be read through: an
// inherited PYTHONPATH, an editable install's .pth and a virtualenv all point the run at another checkout (#682).
func TestTheProbeNamesAPackageThatResolvesOutsideTheTree(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	tree, other := t.TempDir(), t.TempDir()
	pyWrite(t, tree, "src/pkg/__init__.py", "def f():\n    return 1\n")
	pyWrite(t, tree, "tests/test_change.py", "from pkg import f\n\n\ndef test_f():\n    assert f() == 2\n")
	pyWrite(t, other, "pkg/__init__.py", "def f():\n    return 2\n")
	const suite = "python3 -m pytest tests/test_change.py"

	if leak := foreignPythonImport(tree, suite); leak != "" {
		t.Fatalf("the tree's own package resolves inside it: %q", leak)
	}
	t.Setenv("PYTHONPATH", other)
	leak := foreignPythonImport(tree, suite)
	if leak != "pkg from "+filepath.Join(other, "pkg", "__init__.py") {
		t.Fatalf("the probe must name the package and the foreign path, got %q", leak)
	}
}

// A suite whose interpreter tsp cannot name says nothing: a wrapper runs its own environment, and no leak may be
// claimed for a run the probe never made.
func TestTheProbeClaimsNothingForAnInterpreterItCannotName(t *testing.T) {
	tree := t.TempDir()
	pyWrite(t, tree, "src/pkg/__init__.py", "def f():\n    return 1\n")
	for _, suite := range []string{"uv run pytest tests/test_change.py", "pytest tests/test_change.py", "go test ./..."} {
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
