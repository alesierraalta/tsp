package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/surface"
)

func buildProbeBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tsp")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	return bin
}

func initGitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	return dir
}

func TestProbeSurfaceBinaryExitCodesAndReadOnly(t *testing.T) {
	bin := buildProbeBinary(t)

	t.Run("unguarded fixture exits 1 with empty verdict and never writes", func(t *testing.T) {
		dir := initGitRepo(t, map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.22\n",
			"app.go": "package m\n\nfunc Hello() {}\n",
		})
		updated := `package m

import (
	"net/http"
	"os"
)

func ReadUserFile(r *http.Request) ([]byte, error) {
	p := r.FormValue("path")
	return os.ReadFile(p)
}
`
		if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte(updated), 0o644); err != nil {
			t.Fatal(err)
		}
		beforeEntries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}

		cmd := exec.Command(bin, "probe", "surface", "--cwd", dir, "--json")
		out, err := cmd.Output()
		var exitErr *exec.ExitError
		if !isExitCode(err, 1, &exitErr) {
			t.Fatalf("expected exit 1, got err=%v out=%s", err, out)
		}
		var report surface.Report
		if err := json.Unmarshal(out, &report); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		if report.Unguarded() != 1 {
			t.Fatalf("Unguarded() = %d, want 1: %+v", report.Unguarded(), report.Rows)
		}
		if report.Rows[0].SinkKind != surface.SinkFilesystemPath || report.Rows[0].Origin != "http" || report.Rows[0].Verdict != "" {
			t.Fatalf("unexpected row: %+v", report.Rows[0])
		}
		if !strings.Contains(string(out), `"verdict":""`) {
			t.Fatalf("expected explicit empty verdict in JSON, got %s", out)
		}

		afterEntries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(beforeEntries) != len(afterEntries) {
			t.Fatalf("probe wrote to tree: before=%d after=%d", len(beforeEntries), len(afterEntries))
		}
	})

	t.Run("guarded fixture exits 0", func(t *testing.T) {
		dir := initGitRepo(t, map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.22\n",
			"app.go": "package m\n\nfunc Hello() {}\n",
		})
		updated := `package m

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func ReadSafeFile(r *http.Request) ([]byte, error) {
	p := filepath.Clean(r.FormValue("path"))
	if !strings.HasPrefix(p, "/srv/data/") {
		return nil, os.ErrPermission
	}
	return os.ReadFile(p)
}
`
		if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte(updated), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "probe", "surface", "--cwd", dir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected exit 0 for guarded fixture, got err=%v out=%s", err, out)
		}
		if !strings.Contains(string(out), "guarded") {
			t.Fatalf("expected guarded row in text output, got %q", string(out))
		}
	})

	t.Run("nothing measurable exits 2", func(t *testing.T) {
		dir := initGitRepo(t, map[string]string{
			"notes.md": "hello\n",
		})
		if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("updated\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "probe", "surface", "--cwd", dir)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !isExitCode(err, 2, &exitErr) {
			t.Fatalf("expected exit 2 when nothing measurable, got err=%v out=%s", err, out)
		}
	})

	t.Run("a change that touches only test files exits 2", func(t *testing.T) {
		dir := initGitRepo(t, map[string]string{
			"package.json": "{}\n",
			"foo.js":       "function hello() {}\n",
			"foo.py":       "def hello():\n    pass\n",
		})
		for rel, body := range map[string]string{
			"foo.test.js": "execSync(req.query.c);\n",
			"test_foo.py": "open(request.args['p'])\n",
		} {
			if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(bin, "probe", "surface", "--cwd", dir)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !isExitCode(err, 2, &exitErr) {
			t.Fatalf("expected exit 2 for a change that touches only test files, got err=%v out=%s", err, out)
		}
	})

	t.Run("help exits 0 and names probe surface", func(t *testing.T) {
		cmd := exec.Command(bin, "probe", "surface", "--help")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected exit 0 for --help, got err=%v out=%s", err, out)
		}
		if !strings.Contains(string(out), "tsp probe surface") {
			t.Fatalf("help output missing usage: %s", out)
		}
	})

	t.Run("help names the languages and the heuristic fidelity", func(t *testing.T) {
		cmd := exec.Command(bin, "probe", "surface", "--help")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected exit 0 for --help, got err=%v out=%s", err, out)
		}
		text := string(out)
		for _, want := range []string{"JavaScript", "Python", "heuristic"} {
			if !strings.Contains(text, want) {
				t.Errorf("help does not name %q: %s", want, text)
			}
		}
	})

	t.Run("help says test files are skipped and points at the README", func(t *testing.T) {
		cmd := exec.Command(bin, "probe", "surface", "--help")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected exit 0 for --help, got err=%v out=%s", err, out)
		}
		text := string(out)
		for _, want := range []string{"Test files are skipped", "README"} {
			if !strings.Contains(text, want) {
				t.Errorf("help does not say %q: %s", want, text)
			}
		}
	})

	t.Run("javascript fixture exits 1 with heuristic rows", func(t *testing.T) {
		dir := initGitRepo(t, map[string]string{
			"package.json": "{}\n",
			"app.js":       "function hello() {}\n",
		})
		updated := `const fs = require('fs');

function readUser(req) {
  const p = req.query.path;
  return fs.readFileSync(p);
}
`
		if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte(updated), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "probe", "surface", "--cwd", dir, "--json")
		out, err := cmd.Output()
		var exitErr *exec.ExitError
		if !isExitCode(err, 1, &exitErr) {
			t.Fatalf("expected exit 1 for an unguarded JS sink, got err=%v out=%s", err, out)
		}
		var report surface.Report
		if err := json.Unmarshal(out, &report); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		if strings.Join(report.Measured, ",") != "javascript" {
			t.Fatalf("Measured = %v, want javascript", report.Measured)
		}
		if report.Unguarded() != 1 || report.Rows[0].SinkKind != surface.SinkFilesystemPath {
			t.Fatalf("unexpected rows: %+v", report.Rows)
		}
		if report.Rows[0].Fidelity != surface.FidelityHeuristic {
			t.Fatalf("row fidelity = %q, want %q", report.Rows[0].Fidelity, surface.FidelityHeuristic)
		}
		if !strings.Contains(string(out), `"fidelity":"heuristic"`) {
			t.Fatalf("expected the fidelity in the JSON contract, got %s", out)
		}
	})

	t.Run("python fixture exits 0 when every row is guarded", func(t *testing.T) {
		dir := initGitRepo(t, map[string]string{
			"app.py": "def hello():\n    pass\n",
		})
		updated := `def read_user(request):
    target = request.args['file']
    if not target.startswith('/srv/data/'):
        raise PermissionError('denied')
    return open(target)
`
		if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte(updated), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "probe", "surface", "--cwd", dir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected exit 0 for a guarded Python fixture, got err=%v out=%s", err, out)
		}
		rows := 0
		for _, line := range strings.Split(string(out), "\n") {
			if !strings.Contains(line, "->") {
				continue
			}
			rows++
			if !strings.Contains(line, "guarded") || !strings.Contains(line, "heuristic") {
				t.Fatalf("text row should name its guard and its fidelity, got %q", line)
			}
		}
		if rows == 0 {
			t.Fatalf("expected a Python row in text output, got %q", string(out))
		}
	})

	t.Run("a change in two languages measures both", func(t *testing.T) {
		dir := initGitRepo(t, map[string]string{
			"go.mod":  "module example.com/m\n\ngo 1.22\n",
			"app.go":  "package m\n\nfunc Hello() {}\n",
			"tool.py": "def hello():\n    pass\n",
		})
		goSrc := `package m

import "os"

func Read(path string) {
	_, _ = os.ReadFile(path)
}
`
		pySrc := `import os

def read(path):
    return open(path)
`
		if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte(goSrc), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tool.py"), []byte(pySrc), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "probe", "surface", "--cwd", dir, "--json")
		out, err := cmd.Output()
		var exitErr *exec.ExitError
		if !isExitCode(err, 1, &exitErr) {
			t.Fatalf("expected exit 1 for unguarded rows in both languages, got err=%v out=%s", err, out)
		}
		var report surface.Report
		if err := json.Unmarshal(out, &report); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		if strings.Join(report.Measured, ",") != "go,python" {
			t.Fatalf("Measured = %v, want go,python", report.Measured)
		}
		files := map[string]bool{}
		for _, row := range report.Rows {
			files[row.File] = true
		}
		if !files["app.go"] || !files["tool.py"] {
			t.Fatalf("expected rows from both files, got %+v", report.Rows)
		}
	})

	t.Run("a change whose every file is unreadable exits 2 and names each", func(t *testing.T) {
		dir := initGitRepo(t, map[string]string{
			"package.json": "{}\n",
			"app.js":       "function hello() {}\n",
			"tools/gen.js": "function gen() {}\n",
		})
		for rel, body := range map[string]string{
			"app.js":       "const s = 'unterminated\nfs.readFileSync(p);\n",
			"tools/gen.js": "/* never closed\nfs.readFileSync(p);\n",
		} {
			if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(bin, "probe", "surface", "--cwd", dir)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !isExitCode(err, 2, &exitErr) {
			t.Fatalf("expected exit 2 when every changed file is unreadable, got err=%v out=%s", err, out)
		}
		for _, want := range []string{"app.js", "tools/gen.js", "could not be read"} {
			if !strings.Contains(string(out), want) {
				t.Errorf("exit-2 message does not name %q: %s", want, out)
			}
		}
	})
}

func isExitCode(err error, want int, target **exec.ExitError) bool {
	if err == nil {
		return want == 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		*target = ee
		return ee.ExitCode() == want
	}
	return false
}
