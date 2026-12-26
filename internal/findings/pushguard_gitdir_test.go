package findings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The gate comes from the repository being pushed, wherever the command runs (#911).
func TestPushGuardReadsTheGateOfTheRepositoryNamedByGitDir(t *testing.T) {
	d := failRepo(t, `{"gate":"always"}`)
	origin := filepath.Join(t.TempDir(), "o.git")
	failGit(t, d, "init", "-q", "--bare", origin)
	failGit(t, d, "remote", "add", "origin", origin)
	failGit(t, d, "push", "-q", "origin", "main")
	linked := filepath.Join(t.TempDir(), "linked")
	failGit(t, d, "worktree", "add", "-q", "-b", "other", linked, "feat")
	bare := filepath.Join(t.TempDir(), "copy.git")
	failGit(t, d, "clone", "-q", "--bare", d, bare)
	gitDir := filepath.Join(d, ".git")
	elsewhere := t.TempDir()

	for _, c := range []struct {
		name, cwd, env string
		args           []string
		want           int
	}{
		{"root", d, "", []string{"--git-dir=" + gitDir, "push", "origin", "feat"}, ExitPushBlock},
		{"elsewhere", elsewhere, "", []string{"--git-dir=" + gitDir, "push", "origin", "feat"}, ExitPushBlock},
		{"elsewhere with GIT_DIR", elsewhere, gitDir, []string{"push", "origin", "feat"}, ExitPushBlock},
		{"relative git dir", elsewhere, "", []string{"-C", d, "--git-dir=.git", "push", "origin", "feat"}, ExitPushBlock},
		{"linked worktree", elsewhere, "", []string{"--git-dir=" + filepath.Join(gitDir, "worktrees", "linked"), "push", "origin", "other"}, ExitPushBlock},
		{"explicit work tree", elsewhere, "", []string{"--git-dir=" + gitDir, "--work-tree=" + d, "push", "origin", "feat"}, ExitPushBlock},
		{"bare repository", elsewhere, "", []string{"--git-dir=" + bare, "push", "origin", "feat"}, ExitPushAllow},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(c.cwd)
			if c.env != "" {
				t.Setenv("GIT_DIR", c.env)
			}
			out, code := PushGuard(c.args)
			if code != c.want || (c.want == ExitPushBlock && !strings.Contains(out, "a.go")) {
				t.Fatalf("PushGuard = (%q, %d), want exit %d", out, code, c.want)
			}
		})
	}
}

// A git directory kept outside its work tree does not say where that is: the directory the push runs in does.
func TestPushGuardReadsTheGateOfAWorkTreeWithASeparateGitDir(t *testing.T) {
	d := failRepo(t, `{"gate":"always"}`)
	origin := filepath.Join(t.TempDir(), "o.git")
	failGit(t, d, "init", "-q", "--bare", origin)
	failGit(t, d, "remote", "add", "origin", origin)
	failGit(t, d, "push", "-q", "origin", "main")
	store := filepath.Join(t.TempDir(), ".git")
	failGit(t, d, "init", "-q", "--separate-git-dir="+store)
	sub := filepath.Join(d, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{d, sub} {
		t.Chdir(cwd)
		if out, code := PushGuard([]string{"--git-dir=" + store, "push", "origin", "feat"}); code != ExitPushBlock {
			t.Errorf("from %s: PushGuard = (%q, %d), want a block", cwd, out, code)
		}
	}
}
