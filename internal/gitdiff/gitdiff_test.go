package gitdiff

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func fake(out string, err error) Runner {
	return func(dir string, args ...string) (string, error) { return out, err }
}

// A commit range is asked for with the three-dot form, so paths are the change's, not the base's drift.
func TestChangedReadsTheRangeWhenBaseIsNamed(t *testing.T) {
	var asked []string
	git := func(dir string, args ...string) (string, error) {
		asked = args
		return "a.go\n b.go \n\n", nil
	}
	paths, err := Changed(".", "origin/main", git)
	if err != nil {
		t.Fatalf("changed: %v", err)
	}
	if len(paths) != 2 || paths[0] != "a.go" || paths[1] != "b.go" {
		t.Fatalf("paths = %v, want the two names without blanks", paths)
	}
	if asked[0] != "diff" || asked[len(asked)-1] != "origin/main...HEAD" {
		t.Fatalf("git args = %v, want a three-dot diff", asked)
	}
}

// The working tree is the default scope, untracked files included: a new file is part of the change.
func TestChangedReadsTheWorkingTreeByDefault(t *testing.T) {
	git := func(dir string, args ...string) (string, error) {
		return " M a.go\x00?? b.go\x00", nil
	}
	paths, err := Changed(".", "", git)
	if err != nil {
		t.Fatalf("changed: %v", err)
	}
	if len(paths) != 2 || paths[0] != "a.go" || paths[1] != "b.go" {
		t.Fatalf("paths = %v, want porcelain entries reduced to names", paths)
	}
}

// A directory git does not know has no change to scope, and says so instead of returning nothing.
func TestRootOutsideARepositoryIsNotARepository(t *testing.T) {
	if _, err := Root("/tmp", fake("", errors.New("fatal"))); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("err = %v, want ErrNotRepository", err)
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFixtureFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func isolateGitEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"} {
		t.Setenv(key, "")
		_ = os.Unsetenv(key)
	}
}

func initCleanRepo(t *testing.T) string {
	t.Helper()
	isolateGitEnv(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	return dir
}

func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-q", "-m", msg)
}

func TestChangedRangesStagedOnlyModification(t *testing.T) {
	dir := initCleanRepo(t)
	writeFixtureFile(t, dir, "a.go", "package p\n\nfunc f() int { return 1 }\n")
	commitAll(t, dir, "initial")

	writeFixtureFile(t, dir, "a.go", "package p\n\nfunc f() int { return 2 }\n")
	runGit(t, dir, "add", "a.go")

	got, err := ChangedRanges(dir, "", nil)
	if err != nil {
		t.Fatalf("ChangedRanges: %v", err)
	}
	want := map[string][]Range{"a.go": {{First: 3, Last: 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %v, want %v", got, want)
	}
}

func TestChangedRangesStagedOnlyNewFile(t *testing.T) {
	dir := initCleanRepo(t)
	writeFixtureFile(t, dir, "base.go", "package p\n")
	commitAll(t, dir, "initial")

	writeFixtureFile(t, dir, "new.go", "package p\n\nfunc g() {}\n")
	runGit(t, dir, "add", "new.go")

	got, err := ChangedRanges(dir, "", nil)
	if err != nil {
		t.Fatalf("ChangedRanges: %v", err)
	}
	want := map[string][]Range{"new.go": {{First: 1, Last: 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %v, want %v", got, want)
	}
}

func TestChangedRangesStagedAndUnstagedEditsSameFile(t *testing.T) {
	dir := initCleanRepo(t)
	writeFixtureFile(t, dir, "a.go", "line1\nline2\nline3\nline4\nline5\n")
	commitAll(t, dir, "initial")

	// Stage an insertion near the top (shifting later lines down by 1).
	writeFixtureFile(t, dir, "a.go", "line1\ninserted\nline2\nline3\nline4\nline5\n")
	runGit(t, dir, "add", "a.go")

	// Then make an unstaged edit on the last line (now line 6 in the working tree).
	writeFixtureFile(t, dir, "a.go", "line1\ninserted\nline2\nline3\nline4\nline5-edited\n")

	got, err := ChangedRanges(dir, "", nil)
	if err != nil {
		t.Fatalf("ChangedRanges: %v", err)
	}
	want := map[string][]Range{
		"a.go": {
			{First: 2, Last: 2},
			{First: 6, Last: 6},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %v, want %v", got, want)
	}
}

func TestChangedRangesUnstagedOnlyModification(t *testing.T) {
	dir := initCleanRepo(t)
	writeFixtureFile(t, dir, "a.go", "line1\nline2\nline3\n")
	commitAll(t, dir, "initial")

	writeFixtureFile(t, dir, "a.go", "line1\nline2-mod\nline3\n")

	got, err := ChangedRanges(dir, "", nil)
	if err != nil {
		t.Fatalf("ChangedRanges: %v", err)
	}
	want := map[string][]Range{"a.go": {{First: 2, Last: 2}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %v, want %v", got, want)
	}
}

func TestChangedRangesUntrackedFileIsWholeFile(t *testing.T) {
	dir := initCleanRepo(t)
	writeFixtureFile(t, dir, "a.go", "package p\n")
	commitAll(t, dir, "initial")

	writeFixtureFile(t, dir, "untracked.go", "package p\n\nfunc u() {}\n")

	got, err := ChangedRanges(dir, "", nil)
	if err != nil {
		t.Fatalf("ChangedRanges: %v", err)
	}
	if !WholeFile(got["untracked.go"]) {
		t.Fatalf("got[untracked.go] = %v, want WholeFile", got["untracked.go"])
	}
	if len(got) != 1 {
		t.Fatalf("got = %v, want only untracked.go", got)
	}
}

func TestChangedRangesStagedThenRevertedToHeadIsEmpty(t *testing.T) {
	dir := initCleanRepo(t)
	orig := "line1\nline2\nline3\n"
	writeFixtureFile(t, dir, "a.go", orig)
	commitAll(t, dir, "initial")

	writeFixtureFile(t, dir, "a.go", "line1\nchanged\nline3\n")
	runGit(t, dir, "add", "a.go")
	writeFixtureFile(t, dir, "a.go", orig)

	got, err := ChangedRanges(dir, "", nil)
	if err != nil {
		t.Fatalf("ChangedRanges: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got = %v, want empty ranges when worktree matches HEAD", got)
	}
}

func TestChangedRangesDeletedAndRenamedFiles(t *testing.T) {
	dir := initCleanRepo(t)
	writeFixtureFile(t, dir, "del.go", "package p\n")
	writeFixtureFile(t, dir, "old.go", "package p\n\nfunc r() {}\n")
	commitAll(t, dir, "initial")

	runGit(t, dir, "rm", "-q", "del.go")
	runGit(t, dir, "mv", "old.go", "moved.go")

	got, err := ChangedRanges(dir, "", nil)
	if err != nil {
		t.Fatalf("ChangedRanges: %v", err)
	}
	want := map[string][]Range{"moved.go": {{First: 1, Last: 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %v, want %v", got, want)
	}
}

func TestChangedRangesUnbornRepository(t *testing.T) {
	t.Run("staged new file", func(t *testing.T) {
		dir := initCleanRepo(t)
		writeFixtureFile(t, dir, "new.go", "package p\n\nfunc f() {}\n")
		runGit(t, dir, "add", "new.go")

		got, err := ChangedRanges(dir, "", nil)
		if err != nil {
			t.Fatalf("ChangedRanges: %v", err)
		}
		want := map[string][]Range{"new.go": {{First: 1, Last: 3}}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got = %v, want %v", got, want)
		}
	})

	t.Run("staged new file edited further plus untracked", func(t *testing.T) {
		dir := initCleanRepo(t)
		writeFixtureFile(t, dir, "new.go", "line1\nline2\n")
		runGit(t, dir, "add", "new.go")
		writeFixtureFile(t, dir, "new.go", "line1\nline2\nline3\nline4\n")
		writeFixtureFile(t, dir, "untracked.go", "package p\n")

		got, err := ChangedRanges(dir, "", nil)
		if err != nil {
			t.Fatalf("ChangedRanges: %v", err)
		}
		wantNew := []Range{{First: 1, Last: 4}}
		if !reflect.DeepEqual(got["new.go"], wantNew) {
			t.Fatalf("got[new.go] = %v, want %v", got["new.go"], wantNew)
		}
		if !WholeFile(got["untracked.go"]) {
			t.Fatalf("got[untracked.go] = %v, want WholeFile", got["untracked.go"])
		}
		if len(got) != 2 {
			t.Fatalf("got = %v, want 2 files", got)
		}
	})

	t.Run("staged file removed from worktree emits no phantom range", func(t *testing.T) {
		dir := initCleanRepo(t)
		writeFixtureFile(t, dir, "gone.go", "line1\nline2\n")
		runGit(t, dir, "add", "gone.go")
		if err := os.Remove(filepath.Join(dir, "gone.go")); err != nil {
			t.Fatalf("remove gone.go: %v", err)
		}

		got, err := ChangedRanges(dir, "", nil)
		if err != nil {
			t.Fatalf("ChangedRanges: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("got = %v, want empty ranges", got)
		}
	})
}

func TestChangedRangesExplicitBaseDiffsAgainstWorktree(t *testing.T) {
	dir := initCleanRepo(t)
	writeFixtureFile(t, dir, "a.go", "line1\nline2\n")
	commitAll(t, dir, "first")

	writeFixtureFile(t, dir, "a.go", "line1\nline2-committed\n")
	writeFixtureFile(t, dir, "b.go", "package p\n")
	commitAll(t, dir, "second")

	// Also add an unstaged edit on top of HEAD.
	writeFixtureFile(t, dir, "b.go", "package p\n\nfunc b() {}\n")

	got, err := ChangedRanges(dir, "HEAD~1", nil)
	if err != nil {
		t.Fatalf("ChangedRanges: %v", err)
	}
	want := map[string][]Range{
		"a.go": {{First: 2, Last: 2}},
		"b.go": {{First: 1, Last: 3}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %v, want %v", got, want)
	}
}

func TestChangedRangesPropagatesGitDiffErrors(t *testing.T) {
	t.Run("runner always fails", func(t *testing.T) {
		if _, err := ChangedRanges(".", "", fake("", errors.New("boom"))); err == nil {
			t.Fatal("expected error when git diff fails, got nil")
		}
	})

	t.Run("diff fails when HEAD exists", func(t *testing.T) {
		git := func(dir string, args ...string) (string, error) {
			if len(args) > 0 && args[0] == "diff" {
				return "", errors.New("diff failed")
			}
			return "deadbeef\n", nil
		}
		if _, err := ChangedRanges(".", "", git); err == nil {
			t.Fatal("expected error when git diff fails with valid HEAD, got nil")
		}
	})

	t.Run("diff fails on unborn repo", func(t *testing.T) {
		git := func(dir string, args ...string) (string, error) {
			if len(args) == 0 {
				return "", errors.New("no args")
			}
			switch args[0] {
			case "diff":
				return "", errors.New("diff failed")
			case "rev-parse":
				return "", errors.New("not a valid object name")
			case "symbolic-ref":
				return "refs/heads/main\n", nil
			case "hash-object":
				return "4b825dc642cb6eb9a060e54bf8d69288fbee4904\n", nil
			default:
				return "", nil
			}
		}
		if _, err := ChangedRanges(".", "", git); err == nil {
			t.Fatal("expected error when unborn fallback git diff fails, got nil")
		}
	})

	t.Run("non-repository directory returns error", func(t *testing.T) {
		isolateGitEnv(t)
		if _, err := ChangedRanges(t.TempDir(), "", nil); err == nil {
			t.Fatal("expected error outside a git repository, got nil")
		}
	})
}

func TestChangedRangesRejectsFlagLikeBaseAndIgnoresHostDiffConfig(t *testing.T) {
	dir := initCleanRepo(t)
	writeFixtureFile(t, dir, "a.go", "package p\n\nfunc f() int { return 1 }\n")
	commitAll(t, dir, "initial")

	writeFixtureFile(t, dir, "a.go", "package p\n\nfunc f() int { return 2 }\n")
	runGit(t, dir, "add", "a.go")

	// Reject flag-like base values so --output=... cannot write to disk on a read-only probe.
	outFile := filepath.Join(t.TempDir(), "should-not-exist")
	if _, err := ChangedRanges(dir, "--output="+outFile, nil); err == nil {
		t.Fatal("expected flag-like base to be rejected, got nil")
	}
	if _, statErr := os.Stat(outFile); !os.IsNotExist(statErr) {
		t.Fatalf("flag-like base created file %s", outFile)
	}

	// Host diff config like mnemonicPrefix or always-on color must not corrupt hunk paths.
	runGit(t, dir, "config", "diff.mnemonicPrefix", "true")
	runGit(t, dir, "config", "color.diff", "always")
	got, err := ChangedRanges(dir, "", nil)
	if err != nil {
		t.Fatalf("ChangedRanges with mnemonicPrefix/color: %v", err)
	}
	want := map[string][]Range{"a.go": {{First: 3, Last: 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %v, want %v", got, want)
	}
}
