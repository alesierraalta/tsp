package check

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitFailureRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package sample\n\nfunc A() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "base")
	return dir
}

func TestFailedGitStatusIsAnErrorNotQuiet(t *testing.T) {
	repo := &fakeRepo{root: "/r", planErr: true}
	d := repo.deps()
	orig := d.Git
	d.Git = func(dir string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "status" {
			return "", errors.New("fatal: index file corrupt")
		}
		return orig(dir, args...)
	}
	res := Run(".", d)
	if res.Exit != 2 || res.ReasonCode != ReasonError {
		t.Fatalf("exit=%d reason=%q, want 2/error: %s", res.Exit, res.ReasonCode, res.Text)
	}
	for _, want := range []string{"git status failed", "fatal: index file corrupt"} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("text missing %q:\n%s", want, res.Text)
		}
	}
}

func TestFailedGitStatusNamesTheIndexAsCause(t *testing.T) {
	dir := gitFailureRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("not an index"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := Run(dir, Deps{})
	if res.Exit != 2 {
		t.Fatalf("exit=%d want 2: %s", res.Exit, res.Text)
	}
	if !strings.Contains(strings.ToLower(res.Text), "index") {
		t.Fatalf("text must carry git's cause about the index:\n%s", res.Text)
	}
}

func TestFailedBaseDiffIsAnErrorWithCauseAndUnresolvedRefHint(t *testing.T) {
	dir := gitFailureRepo(t)
	res := Run(dir, Deps{Base: "nosuchref"})
	if res.Exit != 2 || res.ReasonCode != ReasonError {
		t.Fatalf("exit=%d reason=%q, want 2/error: %s", res.Exit, res.ReasonCode, res.Text)
	}
	for _, want := range []string{"nosuchref", "unknown revision", "does not resolve"} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("text missing %q:\n%s", want, res.Text)
		}
	}
}

func TestNotARepositoryStaysQuiet(t *testing.T) {
	res := Run(t.TempDir(), Deps{})
	if res.Exit != 0 || !strings.Contains(res.Text, "not a git repository") {
		t.Fatalf("exit=%d text=%q, want quiet not-a-repository answer", res.Exit, res.Text)
	}
	if res.Gate != DecisionNone {
		t.Fatalf("gate=%q want none for a quiet answer", res.Gate)
	}
}

func TestRepositoryReadFailuresAreNotMistakenForNotARepository(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"dubious ownership", errors.New("fatal: detected dubious ownership in repository at '/r'"), "dubious ownership"},
		{"missing git", errors.New(`exec: "git": executable file not found in $PATH`), "executable file not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeRepo{root: "/r", rootErr: tc.err, planErr: true}
			res := Run(".", repo.deps())
			if res.Exit != 2 || !strings.Contains(res.Text, tc.want) {
				t.Fatalf("exit=%d text=%q, want exit 2 with %q", res.Exit, res.Text, tc.want)
			}
			if strings.Contains(res.Text, "nothing to check") {
				t.Fatalf("a git failure must not read as nothing to check:\n%s", res.Text)
			}
		})
	}
}
