package findings_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/findings"
)

const (
	newBranchA1 = "package cov\n\nfunc A() int { return 1 }\n"
	newBranchA2 = "package cov\n\nfunc A() int { return 2 }\n"
	newBranchA3 = "package cov\n\nfunc A() int { return 3 }\n"
	newBranchB1 = "package cov\n\nfunc B() int { return 1 }\n"
	newBranchB2 = "package cov\n\nfunc B() int { return 2 }\n"
	newBranchD1 = "package cov\n\nfunc D() int { return 1 }\n"
	newBranchD2 = "package cov\n\nfunc D() int { return 2 }\n"
	newBranchD3 = "package cov\n\nfunc D() int { return 3 }\n"
)

func newRemoteRepo(t *testing.T, files map[string]string) (dir, bare string) {
	t.Helper()
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	dir = t.TempDir()
	bare = filepath.Join(t.TempDir(), "origin.git")
	command(t, dir, "git", "init", "-q", "--bare", "-b", "main", bare)
	command(t, dir, "git", "init", "-q", "-b", "main")
	command(t, dir, "git", "config", "user.email", "test@example.com")
	command(t, dir, "git", "config", "user.name", "Test")
	put(t, dir, "go.mod", "module example.com/cov\n\ngo 1.22\n")
	if _, ok := files[".tsp.json"]; !ok {
		put(t, dir, ".tsp.json", `{"gate":"always"}`+"\n")
	}
	for p, body := range files {
		put(t, dir, p, body)
	}
	command(t, dir, "git", "add", "-A")
	command(t, dir, "git", "commit", "-qm", "base")
	command(t, dir, "git", "remote", "add", "origin", bare)
	command(t, dir, "git", "push", "-q", "-u", "origin", "main")
	return dir, bare
}

func runGitInput(t *testing.T, dir, input string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Dir = dir
	c.Stdin = strings.NewReader(input)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func runGitFailAllowed(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err == nil {
		t.Fatalf("git %v unexpectedly succeeded: %s", args, out)
	}
}

func TestPushGuardNewBranchFromRemoteDevAsksOwnCommits(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go":   newBranchA1,
		"dev.go": newBranchD1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "dev.go", newBranchD2)
	covCommitAll(t, dir, "dev publishes d2")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")

	command(t, dir, "git", "checkout", "-q", "-b", "feature", "origin/dev")
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "feature changes a")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if code != findings.ExitPushBlock {
		t.Fatalf("push new branch from origin/dev = (%q, %d), want block", out, code)
	}
	if !strings.Contains(out, "a.go") {
		t.Errorf("block message should name own changed file a.go:\n%s", out)
	}
	if strings.Contains(out, "dev.go") {
		t.Errorf("block message must not name origin/dev's already published file dev.go:\n%s", out)
	}
	if !strings.Contains(out, "origin/dev") {
		t.Errorf("block message should name the base compared with (origin/dev):\n%s", out)
	}
}

func TestPushGuardNewBranchOwnUncheckedChangeOnlyAndBaseFitsWaiver(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go": newBranchA1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "dev1.go", "package cov\n\nfunc Dev1() int { return 1 }\n")
	put(t, dir, "dev2.go", "package cov\n\nfunc Dev2() int { return 1 }\n")
	covCommitAll(t, dir, "dev publishes two files")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")

	command(t, dir, "git", "checkout", "-q", "-b", "feature", "origin/dev")
	put(t, dir, "owned.go", "package cov\n\nfunc Owned() int { return 1 }\n")
	covCommitAll(t, dir, "feature adds owned")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if code != findings.ExitPushBlock {
		t.Fatalf("push new branch with unchecked owned.go = (%q, %d), want block", out, code)
	}
	if !strings.Contains(out, "owned.go") {
		t.Errorf("block message should name owned.go:\n%s", out)
	}
	for _, published := range []string{"dev1.go", "dev2.go", "a.go"} {
		if strings.Contains(out, published) {
			t.Errorf("block message must not name already published file %s:\n%s", published, out)
		}
	}
	baseRe := regexp.MustCompile("tsp check --base ([^ ]+) --no-test-needed")
	m := baseRe.FindStringSubmatch(out)
	if len(m) < 2 {
		t.Fatalf("block message has no waiver --base instruction:\n%s", out)
	}
	base := strings.Trim(m[1], "`\"'")
	diff := command(t, dir, "git", "diff", "--name-only", base+"...HEAD")
	if diff != "owned.go" {
		t.Fatalf("waiver base %q compares files %q, want owned.go (message:\n%s)", base, diff, out)
	}
}

func TestPushGuardNewBranchCommitsAlreadyOnAnotherSameRemoteBranch(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go": newBranchA1,
		"b.go": newBranchB1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "other", "main")
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "other publishes a2")
	command(t, dir, "git", "push", "-q", "-u", "origin", "other")

	command(t, dir, "git", "checkout", "-q", "-b", "renamed", "origin/other")
	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "renamed"})
	if code != findings.ExitPushAllow || out != "" {
		t.Fatalf("push renamed already-published commit = (%q, %d), want (\"\", 0)", out, code)
	}

	// One own unpublished commit on top of origin/other asks only about that commit.
	put(t, dir, "b.go", newBranchB2)
	covCommitAll(t, dir, "renamed adds b2")
	out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "renamed"})
	if code != findings.ExitPushBlock {
		t.Fatalf("push renamed with own b.go change = (%q, %d), want block", out, code)
	}
	if !strings.Contains(out, "b.go") || strings.Contains(out, "a.go") {
		t.Errorf("block message should name only b.go (not published a.go):\n%s", out)
	}
}

func TestPushGuardNewBranchCleanMergeOfRemoteDevAddsNothing(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go":   newBranchA1,
		"dev.go": newBranchD1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "dev.go", newBranchD2)
	covCommitAll(t, dir, "dev d2")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")

	command(t, dir, "git", "checkout", "-q", "-b", "feature", "origin/dev")
	// Advance origin/dev and merge it with --no-ff into feature, which has no own commits.
	command(t, dir, "git", "checkout", "-q", "dev")
	put(t, dir, "dev.go", newBranchD3)
	covCommitAll(t, dir, "dev d3")
	command(t, dir, "git", "push", "-q", "origin", "dev")
	command(t, dir, "git", "checkout", "-q", "feature")
	command(t, dir, "git", "merge", "-q", "--no-ff", "--no-edit", "origin/dev")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if code != findings.ExitPushAllow || out != "" {
		t.Fatalf("push new branch whose only merge is origin/dev = (%q, %d), want (\"\", 0)", out, code)
	}
}

func TestPushGuardMergeConflictResolutionHiddenChangeStillBlocks(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go": newBranchA1,
		"b.go": newBranchB1,
	})
	devA := "package cov\n\nfunc A() int { return 100 }\n"
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "a.go", devA)
	covCommitAll(t, dir, "dev changes a")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")

	command(t, dir, "git", "checkout", "-q", "-b", "feature", "main")
	put(t, dir, "a.go", "package cov\n\nfunc A() int { return 200 }\n")
	covCommitAll(t, dir, "feature changes a")
	runGitFailAllowed(t, dir, "merge", "origin/dev")
	// Resolve a.go to origin/dev's version (already remote) but hide an unchecked
	// production change to b.go inside the merge commit itself.
	put(t, dir, "a.go", devA)
	put(t, dir, "b.go", "package cov\n\nfunc B() int { return 999 }\n")
	command(t, dir, "git", "add", "-A")
	command(t, dir, "git", "commit", "-qm", "merge dev with hidden b")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if code != findings.ExitPushBlock {
		t.Fatalf("merge commit with hidden unchecked b.go = (%q, %d), want block", out, code)
	}
	if !strings.Contains(out, "b.go") {
		t.Errorf("block message should name hidden merge-conflict production file b.go:\n%s", out)
	}
	if strings.Contains(out, "a.go") {
		t.Errorf("block message must not name a.go whose final content came from origin/dev:\n%s", out)
	}
}

func TestPushGuardRoundUnderAnotherBranchNameCountsByContentNotNameOrMessage(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go": newBranchA1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "old-name", "main")
	put(t, dir, "a.go", newBranchA2)
	put(t, dir, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(A()) } }\n")
	covCommitAll(t, dir, "covered a2")
	if msg, rc := findings.Record(dir, "go test ./...", "", time.Minute); rc != 0 {
		t.Fatalf("record old-name failed (%d): %s", rc, msg)
	}

	// Same commit under a fresh branch name has no registry of its own.
	command(t, dir, "git", "checkout", "-q", "-b", "new-name")
	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "new-name"})
	if code != findings.ExitPushAllow || out != "" {
		t.Fatalf("push same covered commit under new-name = (%q, %d), want (\"\", 0)", out, code)
	}

	// Same branch name and commit message, but different content, must not count.
	command(t, dir, "git", "checkout", "-q", "-b", "other-name", "main")
	put(t, dir, "a.go", newBranchA3)
	covCommitAll(t, dir, "covered a2")
	out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "other-name"})
	if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
		t.Fatalf("push different content with same commit message = (%q, %d), want block naming a.go", out, code)
	}

	// Same object id but different mode must not count either.
	command(t, dir, "git", "checkout", "-q", "-b", "mode-name", "new-name")
	if err := os.Chmod(filepath.Join(dir, "a.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	covCommitAll(t, dir, "mode only change")
	out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "mode-name"})
	if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
		t.Fatalf("push same oid with different mode = (%q, %d), want block naming a.go", out, code)
	}
}

func TestPushGuardMissingRemoteTrackingRefsFallsBackStricterAndSaysCompared(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	dir := t.TempDir()
	bare := filepath.Join(t.TempDir(), "origin.git")
	command(t, dir, "git", "init", "-q", "--bare", "-b", "main", bare)
	command(t, dir, "git", "init", "-q", "-b", "main")
	command(t, dir, "git", "config", "user.email", "test@example.com")
	command(t, dir, "git", "config", "user.name", "Test")
	put(t, dir, "go.mod", "module example.com/cov\n\ngo 1.22\n")
	put(t, dir, ".tsp.json", `{"gate":"always"}`+"\n")
	put(t, dir, "a.go", newBranchA1)
	command(t, dir, "git", "add", "-A")
	command(t, dir, "git", "commit", "-qm", "base")
	command(t, dir, "git", "remote", "add", "origin", bare)
	command(t, dir, "git", "checkout", "-q", "-b", "feature")
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "unchecked feature change")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if code != findings.ExitPushBlock {
		t.Fatalf("missing tracking refs push = (%q, %d), want stricter block", out, code)
	}
	if !strings.Contains(out, "a.go") {
		t.Errorf("block message should name a.go:\n%s", out)
	}
	lower := strings.ToLower(out)
	if !strings.Contains(lower, "compared with") || !strings.Contains(out, "main") {
		t.Errorf("missing-refs block message must say what it compared with (main):\n%s", out)
	}
	if !strings.Contains(lower, "remote-tracking") {
		t.Errorf("missing-refs block message should explain missing remote-tracking refs:\n%s", out)
	}
}

func TestPushGuardRemoteURLFallsBackStricterAndSaysCompared(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	dir := t.TempDir()
	bare := filepath.Join(t.TempDir(), "origin.git")
	command(t, dir, "git", "init", "-q", "--bare", "-b", "main", bare)
	command(t, dir, "git", "init", "-q", "-b", "main")
	command(t, dir, "git", "config", "user.email", "test@example.com")
	command(t, dir, "git", "config", "user.name", "Test")
	put(t, dir, "go.mod", "module example.com/cov\n\ngo 1.22\n")
	put(t, dir, ".tsp.json", `{"gate":"always"}`+"\n")
	put(t, dir, "a.go", newBranchA1)
	command(t, dir, "git", "add", "-A")
	command(t, dir, "git", "commit", "-qm", "base")
	command(t, dir, "git", "checkout", "-q", "-b", "feature")
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "unchecked feature change")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "file://" + bare, "feature"})
	if code != findings.ExitPushBlock {
		t.Fatalf("URL remote push = (%q, %d), want stricter block", out, code)
	}
	if !strings.Contains(out, "a.go") {
		t.Errorf("block message should name a.go:\n%s", out)
	}
	lower := strings.ToLower(out)
	if !strings.Contains(lower, "compared with") || !strings.Contains(out, "main") {
		t.Errorf("URL remote block message must say what it compared with (main):\n%s", out)
	}
}

func TestPushGuardChangedAndChangedBackFileIsNotOwed(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go":   newBranchA1,
		"dev.go": newBranchD1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "dev.go", newBranchD2)
	covCommitAll(t, dir, "dev d2")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")

	command(t, dir, "git", "checkout", "-q", "-b", "feature", "origin/dev")
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "change a")
	put(t, dir, "a.go", newBranchA1)
	covCommitAll(t, dir, "change a back")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	if code != findings.ExitPushAllow || out != "" {
		t.Fatalf("changed and changed back to remote content = (%q, %d), want (\"\", 0)", out, code)
	}
}

func TestPushGuardBranchOnlyOnAnotherRemoteStillBlocksOnOrigin(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go": newBranchA1,
	})
	backup := filepath.Join(t.TempDir(), "backup.git")
	command(t, dir, "git", "init", "-q", "--bare", "-b", "main", backup)
	command(t, dir, "git", "remote", "add", "backup", backup)
	command(t, dir, "git", "checkout", "-q", "-b", "only-backup", "main")
	put(t, dir, "backup.go", "package cov\n\nfunc Backup() int { return 1 }\n")
	covCommitAll(t, dir, "backup-only change")
	command(t, dir, "git", "push", "-q", "-u", "backup", "only-backup")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "only-backup"})
	if code != findings.ExitPushBlock || !strings.Contains(out, "backup.go") {
		t.Fatalf("push branch existing only on backup = (%q, %d), want block naming backup.go", out, code)
	}
}

func TestPushGuardTagPushRemainsAllowed(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go": newBranchA1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "feature", "main")
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "unchecked production")
	command(t, dir, "git", "tag", "v1")

	for _, args := range [][]string{
		{"-C", dir, "push", "origin", "v1"},
		{"-C", dir, "push", "origin", "refs/tags/v1"},
		{"-C", dir, "push", "origin", "tag", "v1"},
	} {
		out, code := findings.PushGuard(args)
		if code != findings.ExitPushAllow || out != "" {
			t.Errorf("tag push %v = (%q, %d), want (\"\", 0)", args, out, code)
		}
	}
}

func TestPushGuardSeveralRefsInOnePushBlocksOnlyOwedFiles(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go":   newBranchA1,
		"dev.go": newBranchD1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "dev.go", newBranchD2)
	covCommitAll(t, dir, "dev d2")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")

	command(t, dir, "git", "checkout", "-q", "-b", "ok", "origin/dev")
	command(t, dir, "git", "checkout", "-q", "-b", "bad", "origin/dev")
	put(t, dir, "bad.go", "package cov\n\nfunc Bad() int { return 1 }\n")
	covCommitAll(t, dir, "bad adds bad.go")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "ok", "bad"})
	if code != findings.ExitPushBlock {
		t.Fatalf("multi-ref push = (%q, %d), want block", out, code)
	}
	if !strings.Contains(out, "bad.go") {
		t.Errorf("multi-ref block should name bad.go:\n%s", out)
	}
	if strings.Contains(out, "dev.go") {
		t.Errorf("multi-ref block must not name already published dev.go:\n%s", out)
	}
}

func TestPushGuardForcedPushStillBlocksUncovered(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go": newBranchA1,
	})
	// Create existing remote feat branch at main, then fetch its tracking ref.
	command(t, dir, "git", "push", "-q", "origin", "main:refs/heads/feat")
	command(t, dir, "git", "fetch", "-q", "origin")
	command(t, dir, "git", "checkout", "-q", "-b", "feat", "main")
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "uncovered rewrite")

	out, code := findings.PushGuard([]string{"-C", dir, "push", "--force", "origin", "feat"})
	if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
		t.Fatalf("forced push existing branch = (%q, %d), want block naming a.go", out, code)
	}
}

func TestPushGuardExistingBranchMergeOfRemoteDevSkipsMergedFiles(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go":   newBranchA1,
		"dev.go": newBranchD1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "dev.go", newBranchD2)
	covCommitAll(t, dir, "dev d2")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")

	// Make origin/feat exist at main so the push is to an existing remote branch.
	command(t, dir, "git", "push", "-q", "origin", "main:refs/heads/feat")
	command(t, dir, "git", "fetch", "-q", "origin")
	command(t, dir, "git", "checkout", "-q", "-b", "feat", "main")
	command(t, dir, "git", "merge", "-q", "--no-ff", "--no-edit", "origin/dev")

	// Only the merge of origin/dev arrives: nothing new to answer for.
	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feat"})
	if code != findings.ExitPushAllow || out != "" {
		t.Fatalf("existing branch merge with only remote dev changes = (%q, %d), want (\"\", 0)", out, code)
	}

	// Add one own uncovered change: block only for it, not for dev.go.
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "own a change")
	out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "feat"})
	if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") || strings.Contains(out, "dev.go") {
		t.Fatalf("existing branch with own change after merging dev = (%q, %d), want block only a.go", out, code)
	}
}

func TestPushGuardCorruptOtherBranchRegistryKeepsPathUncovered(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go": newBranchA1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "old-name", "main")
	put(t, dir, "a.go", newBranchA2)
	put(t, dir, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(A()) } }\n")
	covCommitAll(t, dir, "covered a2")
	if msg, rc := findings.Record(dir, "go test ./...", "", time.Minute); rc != 0 {
		t.Fatalf("record old-name failed (%d): %s", rc, msg)
	}
	regPath := ""
	if err := filepath.WalkDir(os.Getenv("TSP_HOME"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(filepath.Base(path), "old-name.json") {
			regPath = path
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if regPath == "" {
		t.Fatal("old-name registry file not found")
	}
	if err := os.WriteFile(regPath, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	command(t, dir, "git", "checkout", "-q", "-b", "new-name")
	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "new-name"})
	if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
		t.Fatalf("push with corrupt other-branch registry = (%q, %d), want block naming a.go", out, code)
	}
}

func TestPushGuardManyRemoteBranchesMeetsDeadline(t *testing.T) {
	dir, _ := newRemoteRepo(t, map[string]string{
		"a.go":   newBranchA1,
		"dev.go": newBranchD1,
	})
	command(t, dir, "git", "checkout", "-q", "-b", "dev", "main")
	put(t, dir, "dev.go", newBranchD2)
	covCommitAll(t, dir, "dev d2")
	command(t, dir, "git", "push", "-q", "-u", "origin", "dev")

	command(t, dir, "git", "checkout", "-q", "-b", "feature", "origin/dev")
	put(t, dir, "a.go", newBranchA2)
	covCommitAll(t, dir, "feature a")

	mainSHA := command(t, dir, "git", "rev-parse", "main")
	var input bytes.Buffer
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&input, "create refs/remotes/origin/b%03d %s\n", i, mainSHA)
	}
	runGitInput(t, dir, input.String(), "update-ref", "--stdin")

	start := time.Now()
	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feature"})
	elapsed := time.Since(start)
	if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") || strings.Contains(out, "dev.go") {
		t.Fatalf("push in repo with 500 remote branches = (%q, %d), want block only a.go", out, code)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("push guard took %v in repo with 500 remote branches, want under 5s (deadline %v)", elapsed, findings.PushGuardTimeout)
	}
	t.Logf("push guard with 500 remote branches took %v", elapsed)
}
