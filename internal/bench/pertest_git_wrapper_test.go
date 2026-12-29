package bench

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// #968: when tsp redcheck / findings next runs a repository's test suite from inside a Pi session
// with publish-guard active, PATH starts with tsp's own `# tsp-git-wrapper-v1` directory. PerTest
// must strip that wrapper from the child suite's PATH so tests pushing to temporary bare repos do
// not fail falsely, while leaving any non-tsp git wrapper on PATH untouched.
func TestPerTestStripsInheritedTSPGitWrapperFromPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell git wrapper test")
	}
	// Tiny Go module whose test invokes `git push` against a throwaway local bare repo.
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.invalid/pushtest\n\ngo 1.22\n",
		"push_test.go": `package pushtest

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLocalBarePush(t *testing.T) {
	bare := filepath.Join(t.TempDir(), "bare.git")
	work := t.TempDir()
	run := func(cwd string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = cwd
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run(work, "init", "--bare", "-q", bare)
	run(work, "init", "-q", "-b", "main")
	run(work, "config", "user.email", "t@example.invalid")
	run(work, "config", "user.name", "T")
	run(work, "remote", "add", "origin", bare)
	run(work, "commit", "--allow-empty", "-qm", "init")
	run(work, "push", "-q", "origin", "HEAD:main")
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Put a blocking `# tsp-git-wrapper-v1` shim first on PATH (simulating Pi's publish-guard).
	wrapperDir := t.TempDir()
	wrapperScript := "#!/bin/sh\n# tsp-git-wrapper-v1\necho 'tsp: push blocked — production files are not covered by a TSP run.' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(wrapperDir, "git"), []byte(wrapperScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", wrapperDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	outcomes, code, out, err := PerTest(dir, "go test -count=1 ./...", time.Minute)
	if err != nil {
		t.Fatalf("PerTest error: %v\nout:\n%s", err, out)
	}
	if code != 0 || !outcomes["example.invalid/pushtest.TestLocalBarePush"] {
		t.Fatalf("PerTest with inherited tsp git-wrapper: code=%d outcomes=%v\nout:\n%s", code, outcomes, out)
	}
}

// Negative control: a git executable on PATH that does NOT carry the tsp marker must NOT be stripped.
func TestPerTestKeepsNonTSPGitOnPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell git shim test")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.invalid/customgit\n\ngo 1.22\n",
		"git_test.go": `package customgit

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCustomGitPreserved(t *testing.T) {
	out, err := exec.Command("git", "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("git --version: %v: %s", err, out)
	}
	if !strings.Contains(string(out), "CUSTOM_NON_TSP_GIT_OK") {
		t.Fatalf("got %q, want custom non-tsp git shim to remain on PATH", string(out))
	}
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	customDir := t.TempDir()
	customGit := "#!/bin/sh\necho CUSTOM_NON_TSP_GIT_OK\n"
	if err := os.WriteFile(filepath.Join(customDir, "git"), []byte(customGit), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", customDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	outcomes, code, out, err := PerTest(dir, "go test -count=1 ./...", time.Minute)
	if err != nil {
		t.Fatalf("PerTest error: %v\nout:\n%s", err, out)
	}
	if code != 0 || !outcomes["example.invalid/customgit.TestCustomGitPreserved"] {
		t.Fatalf("PerTest dropped non-tsp git shim: code=%d outcomes=%v\nout:\n%s", code, outcomes, out)
	}
}
