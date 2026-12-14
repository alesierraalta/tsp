package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/testutil"
)

func judgedWrite(t *testing.T, dir, rel, body string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func judgedGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// judgedCommit commits what the fixture has written so far, so the red check's copy holds it at HEAD.
func judgedCommit(t *testing.T, dir string) {
	t.Helper()
	judgedGit(t, dir, "init", "-q")
	judgedGit(t, dir, "add", "-A")
	judgedGit(t, dir, "commit", "-qm", "base")
}

// judgedChange is the change's own test: it asserts the value the change intends (2), so it fails on the copy's
// code (1) and passes only when another checkout's code answers for it.
func judgedChange(t *testing.T, dir, importer string) {
	t.Helper()
	judgedWrite(t, dir, "tests/test_change.py", "from "+importer+" import f\n\n\ndef test_f():\n    assert f() == 2\n")
}

// venvLike builds the shape pytestInterpreter looks for — a directory holding pyvenv.cfg with a python under bin —
// with site-packages entries written as given, and answers the interpreter's path.
func venvLike(t *testing.T, dir string, site map[string]string) string {
	t.Helper()
	version, err := exec.Command("python3", "-c", "import sys;print('python%d.%d'%sys.version_info[:2])").Output()
	if err != nil {
		t.Skipf("python3 cannot name its version: %v", err)
	}
	base, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	root := filepath.Join(dir, ".venv")
	sitePackages := filepath.Join(root, "lib", strings.TrimSpace(string(version)), "site-packages")
	judgedWrite(t, sitePackages, ".keep", "")
	judgedWrite(t, root, "pyvenv.cfg", "home = "+filepath.Dir(base)+"\nversion = "+strings.TrimSpace(string(version))+"\n")
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	interpreter := filepath.Join(root, "bin", "python")
	if err := os.Symlink(base, interpreter); err != nil {
		t.Skipf("cannot build a venv-like interpreter: %v", err)
	}
	for name, body := range site {
		judgedWrite(t, sitePackages, name, body)
	}
	return interpreter
}

// A Python suite is judged from the copy tsp extracted, whatever the checkout's environment says: the copy's own
// import roots go first on PYTHONPATH, so a flat layout, a src layout installed editable from the checkout, an
// inherited PYTHONPATH naming another checkout and a monorepo distribution deep inside it all settle the change on
// the code the copy holds. The change's test fails on that code (1 against the 2 it asserts), which is the witness;
// read from another checkout's copy it would pass and the change would be reported as pinning nothing (#682, #690).
func TestRedcheckJudgesAPythonTreeFromItsOwnCopy(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	bin := buildCLI(t)
	cases := []struct {
		name string
		// build writes the tree, commits it, adds the change, and names the extra PYTHONPATH entries it needs.
		build func(t *testing.T, dir string) (extraPath []string)
	}{
		{"a flat layout with stdlib-named submodules", func(t *testing.T, dir string) []string {
			judgedWrite(t, dir, "pkg/__init__.py", "def f():\n    return 1\n")
			judgedWrite(t, dir, "pkg/types.py", "def names():\n    return []\n")
			judgedWrite(t, dir, "pkg/json.py", "def dumps():\n    return ''\n")
			judgedCommit(t, dir)
			judgedChange(t, dir, "pkg")
			return nil
		}},
		{"an inherited PYTHONPATH naming another checkout", func(t *testing.T, dir string) []string {
			judgedWrite(t, dir, "src/pkg/__init__.py", "def f():\n    return 1\n")
			judgedCommit(t, dir)
			judgedChange(t, dir, "pkg")
			other := t.TempDir()
			// Another checkout of the same package, already at the value the change intends: a run that read it
			// would report the change as pinning nothing.
			judgedWrite(t, other, "src/pkg/__init__.py", "def f():\n    return 2\n")
			return []string{filepath.Join(other, "src")}
		}},
		{"a monorepo distribution deeper than six levels", func(t *testing.T, dir string) []string {
			judgedWrite(t, dir, "services/one/backend/packages/pkg/pyproject.toml", "[project]\nname = \"pkg\"\n")
			judgedWrite(t, dir, "services/one/backend/packages/pkg/src/pkg/__init__.py", "def f():\n    return 1\n")
			judgedCommit(t, dir)
			judgedChange(t, dir, "pkg")
			return nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			extraPath := tc.build(t, dir)
			// The runner sits outside the judged tree, the way a project's own pytest does, so no pytest needs to be
			// installed for the run to name one outcome per test.
			t.Setenv("PYTHONPATH", strings.Join(append([]string{installedPytestStandin(t)}, extraPath...), string(os.PathListSeparator)))

			code, out := runRedcheckArgs(t, bin, dir)
			if code != 0 {
				t.Fatalf("the change's test fails on the judged copy's own code, so it is a witness: code=%d\n%s", code, out)
			}
			if !strings.Contains(out, "fails on the unmodified code: tests/test_change.py::test_f") {
				t.Fatalf("the verdict must come from the judged copy's code:\n%s", out)
			}
			if strings.Contains(out, "passes on the unmodified code") {
				t.Fatalf("a test that passes at base was read from another checkout:\n%s", out)
			}
		})
	}
}

// A src layout whose package is installed editable from the checkout is the user's own setup: the copy carries no
// .venv, so the interpreter is the checkout's and the .pth it installed names the checkout's src. The copy's roots go
// first on PYTHONPATH, so the suite the check reads is the copy's — its test fails on the copy's code (1 against the 2
// the change intends) instead of the run being refused (#682, #690).
func TestCheckJudgesASrcTreeItsOwnCheckoutInstalledEditable(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	dir := t.TempDir()
	judgedWrite(t, dir, "src/pkg/__init__.py", "def f():\n    return 1\n")
	judgedWrite(t, dir, "tests/test_old.py", "from pkg import f\n\n\ndef test_old():\n    assert f() in (1, 2)\n")
	judgedCommit(t, dir)
	interpreter := venvLike(t, dir, map[string]string{"_editable_impl_pkg.pth": filepath.Join(dir, "src") + "\n"})
	judgedWrite(t, dir, "src/pkg/__init__.py", "def f():\n    return 2\n")
	judgedChange(t, dir, "pkg")
	t.Setenv("PYTHONPATH", installedPytestStandin(t))

	// The interpreter is a path, so its report is read test by test only when the runner it executes is declared.
	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--suite", interpreter+" -m pytest", "--suite-runner", "pytest", "--json")
	v := readSuiteVerdict(t, out)
	if v.Unjudgeable || code != 0 {
		t.Fatalf("the copy's own code settles the change: code=%d %+v\nstderr=%q", code, v, errOut)
	}
	if !strings.Contains(v.Debt, "tests/test_change.py::test_f") {
		t.Fatalf("the witness is the change's test failing on the copy's code: %+v", v)
	}
}

// A PEP 420 namespace package is a portion of its own in every directory on sys.path: another checkout's portion
// stays visible beside the judged copy's, so the resolution cannot be settled by order and the run is refused,
// naming the foreign portion. A verdict from that portion would judge code the tree does not hold (#682, #690).
func TestRedcheckRefusesANamespacePortionFromAnotherCheckout(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	bin := buildCLI(t)
	dir := t.TempDir()
	judgedWrite(t, dir, "pyproject.toml", "[project]\nname = \"nspkg\"\n")
	judgedWrite(t, dir, "src/nspkg/greet.py", "def f():\n    return 1\n")
	judgedCommit(t, dir)
	judgedChange(t, dir, "nspkg.greet")
	other := t.TempDir()
	judgedWrite(t, other, "src/nspkg/greet.py", "def f():\n    return 2\n")
	t.Setenv("PYTHONPATH", strings.Join([]string{installedPytestStandin(t), filepath.Join(other, "src")}, string(os.PathListSeparator)))

	code, out := runRedcheckArgs(t, bin, dir)
	if code != 2 {
		t.Fatalf("a run whose package is a portion of another checkout is unjudgeable: code=%d\n%s", code, out)
	}
	if !strings.Contains(out, filepath.Join(other, "src", "nspkg")) {
		t.Fatalf("the cause must name the foreign portion:\n%s", out)
	}
	if strings.Contains(out, "passes on the unmodified code") || strings.Contains(out, "fails on the unmodified code") {
		t.Fatalf("no verdict may be read from code outside the judged tree:\n%s", out)
	}
}

// A checkout with no environment of its own is judged on the host's python3, which lacks what the project's tests
// import. The answer names that cause and the remedy — the project's own runner — instead of leaving the raw
// ImportError to blame a module the change never touched (#683).
func TestRedcheckNamesAJudgedCopyWithoutAnEnvironment(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	bin := buildCLI(t)
	dir := t.TempDir()
	judgedWrite(t, dir, "app.py", "def order():\n    return \"cab\"\n")
	judgedCommit(t, dir)
	judgedWrite(t, dir, "tests/test_db.py", "import psycopg\n\n\ndef test_db():\n    assert psycopg.connect\n")

	code, out := runRedcheckArgs(t, bin, dir)
	if code != 2 {
		t.Fatalf("a run the host's python3 cannot perform is unjudgeable: code=%d\n%s", code, out)
	}
	for _, want := range []string{"no environment of its own", "uv run pytest"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the cause and the remedy must name %q:\n%s", want, out)
		}
	}
}
