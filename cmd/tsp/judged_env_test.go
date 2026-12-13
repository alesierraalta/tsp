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

// judgedCheckouts builds the two checkouts the reviewers ran into: A is judged and its working tree adds the
// change's test, while B is another checkout of the same package whose f() already answers 2, so a run that imports
// pkg from B passes that test at HEAD and would be read as a change that pins nothing.
func judgedCheckouts(t *testing.T) (a, b string) {
	t.Helper()
	a, b = t.TempDir(), t.TempDir()
	judgedWrite(t, a, "src/pkg/__init__.py", "def f():\n    return 1\n")
	judgedGit(t, a, "init", "-q")
	judgedGit(t, a, "add", "-A")
	judgedGit(t, a, "commit", "-qm", "base")
	judgedWrite(t, a, "tests/test_change.py", "from pkg import f\n\n\ndef test_f():\n    assert f() == 2\n")
	judgedWrite(t, b, "src/pkg/__init__.py", "def f():\n    return 2\n")
	return a, b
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

// The judged copy is extracted from a revision, so it holds no environment of its own and the suite runs under a
// checkout's interpreter. That interpreter cannot forget the tree it was installed from, so it can resolve the
// tree's own package in another checkout — and its report would then settle this change with code the tree does not
// hold. The run is refused, and the answer names the foreign path (#682).
func TestRedcheckRefusesAVerdictFromAnotherCheckout(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	bin := buildCLI(t)
	cases := []struct {
		name string
		leak func(t *testing.T, a, b string)
	}{
		{"an editable install's .pth", func(t *testing.T, a, b string) {
			interpreter := venvLike(t, a, map[string]string{"leak.pth": filepath.Join(b, "src") + "\n"})
			cmd := exec.Command(interpreter, "-c", "import pkg;print(pkg.__file__)")
			cmd.Dir = a
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.HasPrefix(strings.TrimSpace(string(out)), filepath.Join(b, "src")) {
				t.Skipf("this host's python does not read the venv fixture: %v %s", err, out)
			}
		}},
		{"an inherited PYTHONPATH", func(t *testing.T, a, b string) {
			t.Setenv("PYTHONPATH", filepath.Join(b, "src"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, b := judgedCheckouts(t)
			tc.leak(t, a, b)
			foreign := filepath.Join(b, "src", "pkg")

			code, stdout, stderr := runRedcheckCapturing(t, bin, a, "--json")
			if code != 2 {
				t.Fatalf("a run that imports another checkout's package is unjudgeable: code=%d\nstdout=%q\nstderr=%q", code, stdout, stderr)
			}
			if !strings.Contains(stdout, filepath.Join(foreign, "__init__.py")) {
				t.Fatalf("the cause must name the foreign path %q:\n%s", foreign, stdout)
			}
			if strings.Contains(stdout, "passes on the unmodified code") || strings.Contains(stdout, "fails on the unmodified code") {
				t.Fatalf("no verdict may be read from code outside the judged tree:\n%s", stdout)
			}
		})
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
	judgedGit(t, dir, "init", "-q")
	judgedGit(t, dir, "add", "-A")
	judgedGit(t, dir, "commit", "-qm", "base")
	judgedWrite(t, dir, "tests/test_db.py", "import psycopg\n\n\ndef test_db():\n    assert psycopg.connect\n")

	code, stdout, stderr := runRedcheckCapturing(t, bin, dir, "--json")
	if code != 2 {
		t.Fatalf("a run the host's python3 cannot perform is unjudgeable: code=%d\nstdout=%q\nstderr=%q", code, stdout, stderr)
	}
	for _, want := range []string{"no environment of its own", "uv run pytest"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("the cause and the remedy must name %q:\n%s", want, stdout)
		}
	}
}
