package bench

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitIn runs git on dir without the test's own git environment, so an assertion reads the workspace's
// repository rather than the GIT_DIR the test exported.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v: %s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// wsPointingAt makes a workspace whose .git is a pointer file at outer's git dir: the hazard that no environment
// strip reaches, because it is on disk rather than in the caller's environment.
func wsPointingAt(t *testing.T, outer string) string {
	t.Helper()
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	pointer := "gitdir: " + filepath.Join(outer, ".git") + "\n"
	if err := os.WriteFile(filepath.Join(ws, ".git"), []byte(pointer), 0o644); err != nil {
		t.Fatal(err)
	}
	return ws
}

// gitState reads everything a git write into a repository would show: its config, its HEAD, every ref, and the
// commits those refs name. Equal readings before and after are the proof that a refused scaffold left it alone.
func gitState(t *testing.T, repo string) string {
	t.Helper()
	var b strings.Builder
	for _, name := range []string{"config", "HEAD"} {
		body, err := os.ReadFile(filepath.Join(repo, ".git", name))
		if err != nil {
			t.Fatalf("read %s of %s: %v", name, repo, err)
		}
		b.WriteString("--" + name + "--\n" + string(body) + "\n")
	}
	b.WriteString("--refs--\n" + gitIn(t, repo, "for-each-ref", "--format=%(refname) %(objectname)") + "\n")
	b.WriteString("--commits--\n" + gitIn(t, repo, "rev-list", "--all", "--count") + "\n")
	return b.String()
}

// S3: a scaffold run while GIT_DIR points at the enclosing repository must leave that repository's config byte
// for byte as it was, and must still produce ws/.git holding the bench identity. Without the inherited GIT_*
// variables removed from the scaffold's own git commands, `git init` re-initialises the pointed-at repository
// and `git config` writes the bench identity into it — #501.
func TestScaffoldWithGITDirSetLeavesTheOuterRepositoryAlone(t *testing.T) {
	outer := enclosingRepo(t)
	outerConfig := filepath.Join(outer, ".git", "config")
	before, err := os.ReadFile(outerConfig)
	if err != nil {
		t.Fatalf("read the outer repository's config: %v", err)
	}

	caseDir := fakeCase(t)
	ws := filepath.Join(t.TempDir(), "ws")
	t.Setenv("GIT_DIR", filepath.Join(outer, ".git"))
	if _, err := Scaffold(caseDir, ws, Key{}, 10*time.Second); err != nil {
		t.Fatalf("Scaffold with GIT_DIR pointing at %s: %v", outer, err)
	}

	after, err := os.ReadFile(outerConfig)
	if err != nil {
		t.Fatalf("read the outer repository's config: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the outer repository's config changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	if st, err := os.Stat(filepath.Join(ws, ".git")); err != nil || !st.IsDir() {
		t.Fatalf("%s is not the workspace's own git dir: %v", filepath.Join(ws, ".git"), err)
	}
	if got := gitIn(t, ws, "rev-parse", "--git-dir"); got != ".git" {
		t.Fatalf("ws git dir = %q, want the workspace's own .git", got)
	}
	// --local is what keeps the identity in the workspace's config even when a global one also sets it.
	if got := gitIn(t, ws, "config", "--local", "user.email"); got != "bench@rdd-plus" {
		t.Fatalf("ws local user.email = %q, want the bench identity", got)
	}
	if _, err := os.Stat(filepath.Join(ws, "src", "a.mjs")); err != nil {
		t.Fatalf("the fixture was not scaffolded into %s: %v", ws, err)
	}
}

// S4 (#610): the suite the scaffold starts runs with the same stripped git environment as the scaffold's own git
// commands. A bench started from a shell that exported GIT_DIR would otherwise hand the fixture suite another
// repository to read and write, exactly as it would have handed it to `git init`.
func TestRunSuiteDropsInheritedGitRepoVars(t *testing.T) {
	outer := enclosingRepo(t)
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(outer, ".git"))
	t.Setenv("GIT_WORK_TREE", outer)
	res, err := RunSuite(ws, `sh -c 'printf "%s|%s\n" "${GIT_DIR-unset}" "${GIT_WORK_TREE-unset}"'`, time.Minute)
	if err != nil {
		t.Fatalf("RunSuite: %v", err)
	}
	if got := strings.TrimSpace(res.Output); got != "unset|unset" {
		t.Fatalf("the suite saw %q, want the caller's GIT_DIR and GIT_WORK_TREE stripped", got)
	}
}

// S5 (#610): one row per variable the strip list names, so a list entry that stops stripping fails here by name,
// and the kept rows keep a helper that strips the whole environment from passing. The scaffold's git commands and
// the fixture suite read the same helper, so this table covers both callers.
func TestBenchGitEnvStripsEveryNamedRepoVar(t *testing.T) {
	for _, tc := range []struct {
		variable string
		stripped bool
	}{
		{"GIT_DIR", true},
		{"GIT_WORK_TREE", true},
		{"GIT_INDEX_FILE", true},
		{"GIT_OBJECT_DIRECTORY", true},
		{"GIT_ALTERNATE_OBJECT_DIRECTORIES", true},
		{"GIT_COMMON_DIR", true},
		{"GIT_CONFIG", true},
		{"GIT_CONFIG_COUNT", true},
		{"GIT_NAMESPACE", true},
		{"GIT_CONFIG_KEY_0", true},
		{"GIT_CONFIG_VALUE_0", true},
		{"PATH", false},
		{"GIT_CONFIG_GLOBAL", false}, // kept on purpose: it carries no repository identity
		{"GIT_TRACE", false},         // not in the list: an inherited trace still reaches the suite
	} {
		t.Run(tc.variable, func(t *testing.T) {
			t.Setenv(tc.variable, "/inherited")
			got := envValues(benchGitEnv(t.TempDir()), tc.variable)
			if tc.stripped {
				if len(got) != 0 {
					t.Fatalf("%s survived the strip as %q", tc.variable, got)
				}
				return
			}
			if len(got) != 1 || got[0] != "/inherited" {
				t.Fatalf("%s = %q, want the inherited value kept", tc.variable, got)
			}
		})
	}
}

// S2 before the first write: a workspace whose .git is already a pointer at another repository is refused, and
// the repository it points at keeps its config, HEAD, refs and commits unchanged. `git init` in such a workspace
// re-initialises the repository the pointer names, so a check made after the scaffold would report the leak only
// once the bench identity was already in there.
func TestScaffoldRefusesAGitFileBeforeAnyGitWrite(t *testing.T) {
	outer := enclosingRepo(t)
	ws := wsPointingAt(t, outer)
	pointer, err := os.ReadFile(filepath.Join(ws, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	before := gitState(t, outer)

	if _, err := Scaffold(fakeCase(t), ws, Key{}, 10*time.Second); err == nil {
		t.Fatal("expected Scaffold to refuse a workspace whose .git is a pointer at another repository")
	} else if !strings.Contains(err.Error(), "is a file") {
		t.Fatalf("Scaffold refused with %v, want the .git file it would have adopted", err)
	}

	if after := gitState(t, outer); after != before {
		t.Fatalf("the pointed-at repository changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if got, err := os.ReadFile(filepath.Join(ws, ".git")); err != nil || !bytes.Equal(got, pointer) {
		t.Fatalf("the workspace's .git pointer was rewritten: %v %q", err, got)
	}
}

// S2 on the other scaffold entry point: a case presented as a change runs its own git commands, and a workspace
// whose .git points elsewhere must be refused there before those commands write into it.
func TestScaffoldAsChangeRefusesAGitFileBeforeAnyGitWrite(t *testing.T) {
	outer := enclosingRepo(t)
	ws := wsPointingAt(t, outer)
	before := gitState(t, outer)

	if _, err := ScaffoldAsChange(asChangeCase(t), ws, Key{Suite: "true"}, time.Minute); err == nil {
		t.Fatal("expected ScaffoldAsChange to refuse a workspace whose .git is a pointer at another repository")
	} else if !strings.Contains(err.Error(), "is a file") {
		t.Fatalf("ScaffoldAsChange refused with %v, want the .git file it would have adopted", err)
	}

	if after := gitState(t, outer); after != before {
		t.Fatalf("the pointed-at repository changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// S2 after the fact: the git dir the workspace answers with is read and compared, so a workspace that ends up
// pointing at another repository — or at none — is refused rather than committed into.
func TestVerifyScaffoldGitDirRefusesAGitFile(t *testing.T) {
	ws := wsPointingAt(t, enclosingRepo(t))
	err := verifyScaffoldGitDir(ws)
	if err == nil || !strings.Contains(err.Error(), "rev-parse --git-dir") {
		t.Fatalf("verifyScaffoldGitDir = %v, want the git dir it read", err)
	}
}

// S2, other branch: a directory where git finds no repository of its own at all is refused too, so a workspace
// that was never scaffolded cannot pass for one that was.
func TestVerifyScaffoldGitDirRefusesADirectoryWithoutItsOwnGitDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := verifyScaffoldGitDir(dir); err == nil {
		t.Fatal("expected verifyScaffoldGitDir to refuse a directory without its own .git")
	}
	if err := verifyScaffoldGitDir(t.TempDir()); err == nil {
		t.Fatal("expected verifyScaffoldGitDir to refuse a directory that was never scaffolded")
	}
}
