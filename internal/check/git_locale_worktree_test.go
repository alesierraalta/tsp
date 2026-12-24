package check

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fakeGitOnPath(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A translated "not a git repository" message must not turn a plain directory into an error, and git must run
// with LC_ALL=C and LANGUAGE cleared after the inherited environment so its own cause is the fixed English text.
func TestNotARepositoryIsReadWithFixedLocale(t *testing.T) {
	t.Setenv("LANG", "es_ES.UTF-8")
	t.Setenv("LC_ALL", "es_ES.UTF-8")
	t.Setenv("LANGUAGE", "es")
	fakeGitOnPath(t, `
if [ "$LC_ALL" = "C" ] && [ -z "$LANGUAGE" ]; then
  echo "fatal: not a git repository (or any of the parent directories): .git" >&2
  exit 128
fi
echo "fatal: no es un repositorio git" >&2
exit 128
`)
	res := Run(t.TempDir(), Deps{})
	if res.Exit != 0 || !strings.Contains(res.Text, "not a git repository") {
		t.Fatalf("exit=%d text=%q, want quiet not-a-repository answer", res.Exit, res.Text)
	}
}

func TestGitStatusCauseIsReadWithFixedLocale(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LANGUAGE", "es")
	t.Setenv("LC_ALL", "es_ES.UTF-8")
	fakeGitOnPath(t, `
if [ "$1" = "rev-parse" ] && [ "$2" = "--show-toplevel" ]; then
  printf '%s\n' `+shellQuoteForTest(dir)+`
  exit 0
fi
if [ "$1" = "status" ]; then
  if [ "$LC_ALL" = "C" ] && [ -z "$LANGUAGE" ]; then
    echo "fatal: index file corrupt" >&2
  else
    echo "fatal: indice corrupto" >&2
  fi
  exit 128
fi
echo "fatal: unexpected" >&2
exit 128
`)
	res := Run(dir, Deps{})
	if res.Exit != 2 || !strings.Contains(res.Text, "index file corrupt") {
		t.Fatalf("exit=%d text=%q, want exit 2 with the English git cause", res.Exit, res.Text)
	}
}

func shellQuoteForTest(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func initForWorktree(t *testing.T, args ...string) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "init", "-q"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init %v: %v\n%s", args, err, out)
	}
	return dir
}

func TestBareRepositoryHasNothingToCheckWithoutBase(t *testing.T) {
	bare := initForWorktree(t, "--bare", "-b", "main")
	res := Run(bare, Deps{})
	if res.Exit != 0 || !strings.Contains(res.Text, "nothing to check") || strings.Contains(res.Text, "git could not read") {
		t.Fatalf("bare repository: exit=%d text=%q, want quiet nothing to check", res.Exit, res.Text)
	}
	withBase := Run(bare, Deps{Base: "main"})
	if withBase.Exit == 0 {
		t.Fatalf("bare repository with --base must not answer quiet: %+v", withBase)
	}
}

func TestDirectoryInsideGitDirHasNothingToCheckWithoutBase(t *testing.T) {
	repo := initForWorktree(t, "-b", "main")
	inside := filepath.Join(repo, ".git")
	res := Run(inside, Deps{})
	if res.Exit != 0 || !strings.Contains(res.Text, "nothing to check") || strings.Contains(res.Text, "git could not read") {
		t.Fatalf("inside .git: exit=%d text=%q, want quiet nothing to check", res.Exit, res.Text)
	}
	withBase := Run(inside, Deps{Base: "main"})
	if withBase.Exit == 0 {
		t.Fatalf("inside .git with --base must not answer quiet: %+v", withBase)
	}
}
