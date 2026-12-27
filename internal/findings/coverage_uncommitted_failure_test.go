package findings_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/findings"
)

// TestCoverageIsUnknownWhenUncommittedChangesCannotBeRead guards the case where git status fails: coverage must
// not treat the tree as clean and report it covered, but answer unknown with git's own cause.
func TestCoverageIsUnknownWhenUncommittedChangesCannotBeRead(t *testing.T) {
	d := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
	})
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "feat a")
	if _, rc := findings.Record(d, "", "", time.Minute); rc == 2 {
		t.Fatal("record failed")
	}
	// A git on PATH that fails only `git status` leaves every plumbing command coverage uses intact, so the
	// status read fails while coverage would otherwise answer covered.
	// git's own exec directory, not PATH: the first git there may be a wrapper or another shim.
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	realGit := filepath.Join(strings.TrimSpace(string(execPath)), "git")
	bin := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = status ]; then\n    echo 'fatal: status unavailable in test' >&2\n    exit 128\n  fi\ndone\nexec " + realGit + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitUnknown || ans.State != findings.CoverageUnknown {
		t.Fatalf("unreadable uncommitted changes must be unknown: exit=%d ans=%+v", code, ans)
	}
	if !strings.Contains(ans.Reason, "status unavailable in test") {
		t.Fatalf("reason must carry git's cause: %q", ans.Reason)
	}
	if len(ans.UncommittedFiles) != 0 {
		t.Fatalf("unknown must not list fabricated uncommitted files: %v", ans.UncommittedFiles)
	}
}
