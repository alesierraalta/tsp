package findings_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// countingGitDir puts a thin `git` shim first on PATH that records each `ls-tree` invocation
// and execs the real git binary, so tests can prove push-guard reads each commit tree once
// rather than once per changed file (#961).
func countingGitDir(t *testing.T) (binDir, logFile string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("look up real git: %v", err)
	}
	binDir = t.TempDir()
	logFile = filepath.Join(binDir, "ls-tree.log")
	shim := fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "ls-tree" ]; then
    echo "ls-tree $*" >> %q
    break
  fi
done
exec %q "$@"
`, logFile, realGit)
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(shim), 0o755); err != nil {
		t.Fatalf("write git shim: %v", err)
	}
	return binDir, logFile
}

func commandEnv(t *testing.T, dir string, extraEnv []string, args ...string) string {
	t.Helper()
	c := exec.Command(args[0], args[1:]...)
	c.Dir = dir
	c.Env = append(os.Environ(), extraEnv...)
	b, e := c.CombinedOutput()
	if e != nil {
		t.Fatalf("%v: %v: %s", args, e, b)
	}
	return strings.TrimSpace(string(b))
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatalf("read %s: %v", path, err)
	}
	n := 0
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if line != "" {
			n++
		}
	}
	return n
}

// #961: on a branch with many changed files and remote/merged/recorded trees to compare against,
// push-guard must read each commit's tree once instead of spawning one `git ls-tree` per file.
func TestPushGuardReadsEachCommitTreeOnceRegardlessOfFileCount(t *testing.T) {
	d := repo(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	command(t, d, "git", "init", "--bare", "-q", bare)
	command(t, d, "git", "remote", "add", "origin", bare)
	put(t, d, ".tsp.json", "{\"gate\":\"always\"}\n")
	command(t, d, "git", "add", ".tsp.json")
	command(t, d, "git", "commit", "-qm", "require tsp")
	command(t, d, "git", "push", "-q", "-u", "origin", "HEAD:main")
	command(t, d, "git", "fetch", "-q", "origin")

	// Create a second remote branch holding 40 production files (explicitly older timestamp so
	// origin/main is deterministically the primary base and origin/shared-base is a separate remote tip).
	command(t, d, "git", "checkout", "-q", "-b", "shared-base")
	for i := range 40 {
		put(t, d, fmt.Sprintf("pkg/f%02d.go", i), fmt.Sprintf("package pkg\nfunc F%02d() int { return %d }\n", i, i))
	}
	command(t, d, "git", "add", "pkg")
	commandEnv(t, d, []string{"GIT_AUTHOR_DATE=2025-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2025-01-01T00:00:00Z"}, "git", "commit", "-qm", "add 40 shared files")
	command(t, d, "git", "push", "-q", "origin", "HEAD:shared-base")
	command(t, d, "git", "fetch", "-q", "origin")

	// Advance origin/main with 40 distinct production files of its own so whichever of origin/main or
	// origin/shared-base sorts first by SHA as the primary boundary, curDiff always holds >= 40 files
	// from the other remote tip — making the >= 40 per-file ls-tree calls 100% deterministic.
	command(t, d, "git", "checkout", "-q", "main")
	for i := range 40 {
		put(t, d, fmt.Sprintf("other/m%02d.go", i), fmt.Sprintf("package other\nfunc M%02d() int { return %d }\n", i, i))
	}
	command(t, d, "git", "add", "other")
	commandEnv(t, d, []string{"GIT_AUTHOR_DATE=2025-01-02T00:00:00Z", "GIT_COMMITTER_DATE=2025-01-02T00:00:00Z"}, "git", "commit", "-qm", "advance main with 40 files")
	command(t, d, "git", "push", "-q", "origin", "HEAD:main")
	command(t, bare, "git", "symbolic-ref", "HEAD", "refs/heads/main")
	command(t, d, "git", "fetch", "-q", "origin")
	command(t, d, "git", "remote", "set-head", "origin", "main")

	// Feature branch from the new main merges shared-base (40 files already on origin/shared-base)
	// and adds one own production change that is covered by a recorded TSP round.
	command(t, d, "git", "checkout", "-q", "-b", "feat-many", "origin/main")
	command(t, d, "git", "merge", "-q", "--no-ff", "-m", "merge shared-base", "origin/shared-base")
	put(t, d, "value.go", "package sample\n\nfunc Value() int { return 2 }\n")
	put(t, d, "value_test.go", "package sample\n\nimport \"testing\"\n\nfunc TestPromise(t *testing.T) {\n\tif Value() != 1 {\n\t\tt.Fatalf(\"got %d\", Value())\n\t}\n}\n")
	command(t, d, "git", "add", "value.go", "value_test.go")
	command(t, d, "git", "commit", "-qm", "feature change and witness")
	record(t, d)

	// Now run PushGuard with the counting git shim on PATH.
	binDir, logFile := countingGitDir(t)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	msg, code := findings.PushGuard([]string{"-C", d, "push", "origin", "HEAD:feat-many"})
	if code != 0 {
		t.Fatalf("PushGuard blocked a covered branch: code=%d msg=%q", code, msg)
	}
	calls := countLines(t, logFile)
	t.Logf("ls-tree calls = %d", calls)
	// 40 changed files across origin/shared-base trigger >=40 ls-tree calls with per-file lookups.
	// Reading each commit tree once needs at most a handful of ls-tree calls independent of file count.
	if calls == 0 || calls > 6 {
		t.Fatalf("git ls-tree invoked %d times for 40 changed files (want 1..6, O(1) per commit)", calls)
	}

	// Negative control: modify one production file without recording a new round -> PushGuard must still block.
	put(t, d, "pkg/f00.go", "package pkg\nfunc F00() int { return 999 }\n")
	command(t, d, "git", "add", "pkg/f00.go")
	command(t, d, "git", "commit", "-qm", "uncovered edit")
	msg, code = findings.PushGuard([]string{"-C", d, "push", "origin", "HEAD:feat-many"})
	if code == 0 {
		t.Fatalf("PushGuard allowed an uncovered edit after optimization: msg=%q", msg)
	}
}

// commitSorting commits everything and rewords the commit until its id sorts in the asked half. The guard
// compares with the published commit whose id sorts first, so a test that leaves it to chance is flaky.
func commitSorting(t *testing.T, dir, msg string, first bool) {
	t.Helper()
	covCommitAll(t, dir, msg)
	for i := range 200 {
		if id := command(t, dir, "git", "rev-parse", "HEAD"); (id[0] < '8') == first {
			return
		}
		command(t, dir, "git", "commit", "-q", "--amend", "-m", fmt.Sprintf("%s %d", msg, i))
	}
	t.Fatal("no commit id sorted in the asked half")
}

func TestPushGuardDoesNotTakeADirectoryForADeletedFile(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{"a.go": newBranchA1, "old.go": newBranchB1})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	if err := os.Remove(filepath.Join(dir, "old.go")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "old.go/inner.go", newBranchB1)
	commitSorting(t, dir, "dev makes old.go a directory", false)
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")
	command(t, dir, "git", "checkout", "-q", "main")
	put(t, dir, "a.go", newBranchA2)
	commitSorting(t, dir, "main changes a", true)
	command(t, dir, "git", "push", "-q", "origin", "main")
	command(t, dir, "git", "checkout", "-q", "-b", "release", "dev")
	command(t, dir, "git", "merge", "-q", "--no-edit", "main")
	command(t, dir, "git", "rm", "-q", "-r", "old.go")
	covCommitAll(t, dir, "release drops old.go")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "release"})
	if code != findings.ExitPushBlock || !strings.Contains(out, "old.go") {
		t.Fatalf("push that deletes old.go = (%q, %d), want a block naming it", out, code)
	}
}
