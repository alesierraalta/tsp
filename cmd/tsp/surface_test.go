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
