package findings_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/check"
	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/findings"
)

func TestParseGitPushArgs(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantPush bool
		wantDir  string
		wantGD   string
		wantWT   string
		wantSkip bool // delete/tags-only/dry-run/help
		wantAll  bool
		wantRefs []string
	}{
		// Non-push subcommands and info flags
		{name: "empty", args: nil},
		{name: "status", args: []string{"status"}},
		{name: "commit message push", args: []string{"commit", "-m", "push"}},
		{name: "stash push", args: []string{"stash", "push"}},
		{name: "log grep push", args: []string{"log", "--grep", "push"}},
		{name: "checkout branch named push", args: []string{"checkout", "-b", "push"}},
		{name: "global version", args: []string{"--version"}},
		{name: "global -v", args: []string{"-v"}},
		{name: "global help before push", args: []string{"--help", "push"}},
		{name: "global -h before push", args: []string{"-h", "push"}},
		{name: "global html-path", args: []string{"--html-path"}},
		{name: "global man-path", args: []string{"--man-path"}},
		{name: "global info-path", args: []string{"--info-path"}},
		{name: "global exec-path no value", args: []string{"--exec-path"}},
		{name: "global list-cmds", args: []string{"--list-cmds=main"}},
		{name: "global -C status", args: []string{"-C", "sub", "status"}},
		{name: "global -c log", args: []string{"-c", "foo=bar", "log", "--grep", "push"}},
		{name: "global namespace status", args: []string{"--namespace", "ns", "status"}},
		{name: "global pager status", args: []string{"-p", "status"}},
		{name: "global no-pager status", args: []string{"--no-pager", "status"}},
		{name: "global -P status", args: []string{"-P", "status"}},
		{name: "global bare status", args: []string{"--bare", "status"}},
		{name: "global config-env status", args: []string{"--config-env", "foo=BAR", "status"}},
		{name: "global attr-source status", args: []string{"--attr-source", "HEAD", "status"}},
		{name: "global no-optional-locks status", args: []string{"--no-optional-locks", "status"}},
		{name: "global no-lazy-fetch status", args: []string{"--no-lazy-fetch", "status"}},
		{name: "global no-advice status", args: []string{"--no-advice", "status"}},
		{name: "global literal-pathspecs status", args: []string{"--literal-pathspecs", "status"}},
		{name: "global no-replace-objects status", args: []string{"--no-replace-objects", "status"}},
		{name: "global git-dir work-tree commit", args: []string{"--git-dir", "/g", "--work-tree", "/w", "commit", "-m", "push"}},

		// Global options with push
		{name: "plain push", args: []string{"push"}, wantPush: true, wantDir: "."},
		{name: "dash C push", args: []string{"-C", "sub", "push"}, wantPush: true, wantDir: "sub"},
		{name: "multiple dash C push", args: []string{"-C", "sub1", "-C", "sub2", "push"}, wantPush: true, wantDir: filepath.Join("sub1", "sub2")},
		{name: "attached dash C push", args: []string{"-Csub", "push"}, wantPush: true, wantDir: "sub"},
		{name: "dash pC attached push", args: []string{"-pC", "sub", "push"}, wantPush: true, wantDir: "sub"},
		{name: "dash c and C push", args: []string{"-c", "core.autocrlf=false", "-C", "repo", "push"}, wantPush: true, wantDir: "repo"},
		{name: "attached dash c push", args: []string{"-cfoo=bar", "push"}, wantPush: true, wantDir: "."},
		{name: "git-dir and work-tree separate", args: []string{"--git-dir", "/g", "--work-tree", "/w", "push"}, wantPush: true, wantDir: ".", wantGD: "/g", wantWT: "/w"},
		{name: "git-dir and work-tree equals", args: []string{"--git-dir=/g", "--work-tree=/w", "push"}, wantPush: true, wantDir: ".", wantGD: "/g", wantWT: "/w"},
		{name: "namespace pager no-pager push", args: []string{"--namespace", "ns", "-p", "--no-pager", "-C", "repo", "push"}, wantPush: true, wantDir: "repo"},
		{name: "config-env attr-source push", args: []string{"--config-env=a=B", "--attr-source=HEAD", "-C", "repo", "push"}, wantPush: true, wantDir: "repo"},
		{name: "exec-path equals push", args: []string{"--exec-path=/usr/lib/git-core", "push"}, wantPush: true, wantDir: "."},

		// Push flags and refspecs
		{name: "push remote only", args: []string{"push", "origin"}, wantPush: true, wantDir: "."},
		{name: "push HEAD", args: []string{"push", "origin", "HEAD"}, wantPush: true, wantDir: ".", wantRefs: []string{"HEAD"}},
		{name: "push HEAD:x", args: []string{"push", "origin", "HEAD:x"}, wantPush: true, wantDir: ".", wantRefs: []string{"HEAD:x"}},
		{name: "push branch", args: []string{"push", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push src:dst", args: []string{"push", "origin", "src:dst"}, wantPush: true, wantDir: ".", wantRefs: []string{"src:dst"}},
		{name: "push +src:dst", args: []string{"push", "origin", "+src:dst"}, wantPush: true, wantDir: ".", wantRefs: []string{"+src:dst"}},
		{name: "push branch named push", args: []string{"push", "origin", "push"}, wantPush: true, wantDir: ".", wantRefs: []string{"push"}},
		{name: "push --all", args: []string{"push", "--all"}, wantPush: true, wantDir: ".", wantAll: true},
		{name: "push --branches", args: []string{"push", "--branches"}, wantPush: true, wantDir: ".", wantAll: true},
		{name: "push --mirror", args: []string{"push", "--mirror"}, wantPush: true, wantDir: ".", wantAll: true},
		{name: "push --tags only", args: []string{"push", "origin", "--tags"}, wantPush: true, wantDir: ".", wantSkip: true},
		{name: "push --tags with branch", args: []string{"push", "origin", "--tags", "main"}, wantPush: true, wantDir: ".", wantRefs: []string{"main"}},
		{name: "push --follow-tags", args: []string{"push", "--follow-tags"}, wantPush: true, wantDir: "."},
		{name: "push --delete", args: []string{"push", "origin", "--delete", "feat"}, wantPush: true, wantDir: ".", wantSkip: true, wantRefs: []string{"feat"}},
		{name: "push -d", args: []string{"push", "origin", "-d", "feat"}, wantPush: true, wantDir: ".", wantSkip: true, wantRefs: []string{"feat"}},
		{name: "push -dn", args: []string{"push", "origin", "-dn", "feat"}, wantPush: true, wantDir: ".", wantSkip: true, wantRefs: []string{"feat"}},
		{name: "push --dry-run", args: []string{"push", "--dry-run", "origin", "main"}, wantPush: true, wantDir: ".", wantSkip: true, wantRefs: []string{"main"}},
		{name: "push -n", args: []string{"push", "-n", "origin", "main"}, wantPush: true, wantDir: ".", wantSkip: true, wantRefs: []string{"main"}},
		{name: "push -un", args: []string{"push", "-un", "origin", "main"}, wantPush: true, wantDir: ".", wantSkip: true, wantRefs: []string{"main"}},
		{name: "push dry-run after positional", args: []string{"push", "origin", "main", "--dry-run"}, wantPush: true, wantDir: ".", wantSkip: true, wantRefs: []string{"main"}},
		{name: "push negated dry-run", args: []string{"push", "--dry-run", "--no-dry-run", "origin", "main"}, wantPush: true, wantDir: ".", wantSkip: false, wantRefs: []string{"main"}},
		{name: "push short n negated dry-run", args: []string{"push", "-n", "--no-dry-run", "origin", "main"}, wantPush: true, wantDir: ".", wantSkip: false, wantRefs: []string{"main"}},
		{name: "push negated delete", args: []string{"push", "--delete", "--no-delete", "origin", "main"}, wantPush: true, wantDir: ".", wantSkip: false, wantRefs: []string{"main"}},
		{name: "push short d negated delete", args: []string{"push", "-d", "--no-delete", "origin", "main"}, wantPush: true, wantDir: ".", wantSkip: false, wantRefs: []string{"main"}},
		{name: "push negated tags", args: []string{"push", "--tags", "--no-tags", "origin"}, wantPush: true, wantDir: ".", wantSkip: false},
		{name: "push remote and --repo with refspec", args: []string{"push", "origin", "--repo=other", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push -h", args: []string{"push", "-h"}, wantPush: true, wantDir: ".", wantSkip: true},
		{name: "push --help", args: []string{"push", "--help"}, wantPush: true, wantDir: ".", wantSkip: true},
		{name: "push -fh", args: []string{"push", "-fh"}, wantPush: true, wantDir: ".", wantSkip: true},
		{name: "push --repo value with positional remote", args: []string{"push", "--repo", "origin", "feat"}, wantPush: true, wantDir: "."},
		{name: "push --repo=value with positional remote", args: []string{"push", "--repo=origin", "feat"}, wantPush: true, wantDir: "."},
		{name: "push -o option", args: []string{"push", "-o", "ci.skip", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push --push-option", args: []string{"push", "--push-option=ci.skip", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push -o attached", args: []string{"push", "-oci.skip", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push --receive-pack", args: []string{"push", "--receive-pack", "git-receive-pack", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push --force-with-lease", args: []string{"push", "--force-with-lease", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push --force-with-lease=", args: []string{"push", "--force-with-lease=refs/heads/feat", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push --signed=", args: []string{"push", "--signed=if-asked", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push --recurse-submodules=", args: []string{"push", "--recurse-submodules=check", "origin", "feat"}, wantPush: true, wantDir: ".", wantRefs: []string{"feat"}},
		{name: "push -- before ref", args: []string{"push", "origin", "--", "-weird"}, wantPush: true, wantDir: ".", wantRefs: []string{"-weird"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := findings.ParseGitPushArgs(tc.args)
			if got.IsPush != tc.wantPush {
				t.Fatalf("IsPush = %v, want %v (got %+v)", got.IsPush, tc.wantPush, got)
			}
			if !tc.wantPush {
				return
			}
			if got.Dir != tc.wantDir {
				t.Errorf("Dir = %q, want %q", got.Dir, tc.wantDir)
			}
			if got.GitDir != tc.wantGD {
				t.Errorf("GitDir = %q, want %q", got.GitDir, tc.wantGD)
			}
			if got.WorkTree != tc.wantWT {
				t.Errorf("WorkTree = %q, want %q", got.WorkTree, tc.wantWT)
			}
			if got.Skip != tc.wantSkip {
				t.Errorf("Skip = %v, want %v", got.Skip, tc.wantSkip)
			}
			if got.All != tc.wantAll {
				t.Errorf("All = %v, want %v", got.All, tc.wantAll)
			}
			if !slices.Equal(got.Refspecs, tc.wantRefs) {
				t.Errorf("Refspecs = %v, want %v", got.Refspecs, tc.wantRefs)
			}
		})
	}
}

func assertNoBypassSuggested(t *testing.T, msg string) {
	t.Helper()
	lower := strings.ToLower(msg)
	for _, banned := range []string{"--no-verify", "feature disable", "/usr/bin/git", "env -i", "git-wrapper", "bypass", "unset path"} {
		if strings.Contains(lower, banned) {
			t.Errorf("block message must not suggest a way around the guard (found %q):\n%s", banned, msg)
		}
	}
}

func TestPushGuardNonPushDoesNotCallGit(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	// Empty PATH proves git is never invoked for non-push commands.
	t.Setenv("PATH", t.TempDir())
	for _, args := range [][]string{
		{"status"},
		{"commit", "-m", "push"},
		{"stash", "push"},
		{"log", "--grep", "push"},
		{"-C", "/nonexistent", "diff"},
		{"--help", "push"},
	} {
		out, code := findings.PushGuard(args)
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("PushGuard(%v) = (%q, %d), want (\"\", 0)", args, out, code)
		}
	}
}

func TestPushGuardNotARepositoryLetsGitSpeak(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	notRepo := t.TempDir()
	out, code := findings.PushGuard([]string{"-C", notRepo, "push"})
	if code != findings.ExitPushAllow || out != "" {
		t.Fatalf("non-repo push = (%q, %d), want (\"\", 0)", out, code)
	}
}

func TestPushGuardDecisions(t *testing.T) {
	t.Run("required not_covered blocks with actionable message", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")

		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feat"})
		if code != findings.ExitPushBlock {
			t.Fatalf("code = %d, want %d; out:\n%s", code, findings.ExitPushBlock, out)
		}
		for _, want := range []string{"a.go", "requires TSP", "tsp findings record --cwd", "Only the user can waive", "tsp check --base ", "--no-test-needed", ".tsp-waiver.json"} {
			if !strings.Contains(out, want) {
				t.Errorf("block message missing %q:\n%s", want, out)
			}
		}
		assertNoBypassSuggested(t, out)
	})

	t.Run("required covered is silent and allowed", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		put(t, dir, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(A()) } }\n")
		covCommitAll(t, dir, "fix a")
		if msg, rc := findings.Record(dir, "go test ./...", "", time.Minute); rc != 0 {
			t.Fatalf("record failed (%d): %s", rc, msg)
		}

		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("covered push = (%q, %d), want (\"\", 0)", out, code)
		}
	})

	t.Run("required nothing_to_cover is silent and allowed", func(t *testing.T) {
		dir := covRepo(t, map[string]string{".tsp.json": `{"gate":"always"}`})
		put(t, dir, "README.md", "docs only\n")
		covCommitAll(t, dir, "docs")

		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("nothing_to_cover push = (%q, %d), want (\"\", 0)", out, code)
		}
	})

	t.Run("required valid waiver is silent and allowed", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		res := check.Run(dir, check.Deps{Waive: "approved by owner"})
		if res.Exit != 0 {
			t.Fatalf("waive failed (%d): %s", res.Exit, res.Text)
		}
		covCommitAll(t, dir, "waived change")

		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("waived push = (%q, %d), want (\"\", 0)", out, code)
		}
	})

	t.Run("required unknown blocks with reason", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")
		// Detached HEAD makes coverage unknown.
		command(t, dir, "git", "checkout", "-q", "--detach", "HEAD")

		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "HEAD"})
		if code != findings.ExitPushBlock {
			t.Fatalf("code = %d, want %d; out:\n%s", code, findings.ExitPushBlock, out)
		}
		if !strings.Contains(out, "detached HEAD") {
			t.Errorf("unknown block message missing reason 'detached HEAD':\n%s", out)
		}
		if !strings.Contains(out, "Only the user can waive") {
			t.Errorf("unknown block message missing waiver note:\n%s", out)
		}
		assertNoBypassSuggested(t, out)
	})

	t.Run("required contradiction with .no-testing-gate blocks", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json":        `{"gate":"always"}`,
			".no-testing-gate": "",
			"a.go":             "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")

		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushBlock {
			t.Fatalf("code = %d, want %d; out:\n%s", code, findings.ExitPushBlock, out)
		}
		if !strings.Contains(out, "contradict") {
			t.Errorf("block message should explain contradiction:\n%s", out)
		}
		assertNoBypassSuggested(t, out)
	})

	t.Run("ask gate not_covered warns once and allows", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")

		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow {
			t.Fatalf("code = %d, want 0; out:\n%s", code, out)
		}
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(lines) != 1 || !strings.Contains(lines[0], "a.go") || !strings.Contains(strings.ToLower(lines[0]), "warning") {
			t.Fatalf("want exactly 1 warning line naming a.go, got %q", out)
		}
	})

	t.Run("none gate not_covered warns once and allows", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"never"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")

		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow {
			t.Fatalf("code = %d, want 0; out:\n%s", code, out)
		}
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(lines) != 1 || !strings.Contains(lines[0], "a.go") {
			t.Fatalf("want exactly 1 warning line naming a.go, got %q", out)
		}
	})

	t.Run("ask gate with .no-testing-gate is silent and allowed", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".no-testing-gate": "",
			"a.go":             "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")

		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("opt-out push = (%q, %d), want (\"\", 0)", out, code)
		}
	})

	t.Run("deletions tags-only and dry-run are silent and allowed", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")
		command(t, dir, "git", "tag", "v1.0")

		for _, args := range [][]string{
			{"-C", dir, "push", "--delete", "origin", "feat"},
			{"-C", dir, "push", "-d", "origin", "feat"},
			{"-C", dir, "push", "origin", ":feat"},
			{"-C", dir, "push", "origin", ":refs/heads/feat"},
			{"-C", dir, "push", "origin", "--tags"},
			{"-C", dir, "push", "origin", "refs/tags/v1.0"},
			{"-C", dir, "push", "origin", "v1.0"},
			{"-C", dir, "push", "--dry-run", "origin", "feat"},
			{"-C", dir, "push", "-n", "origin", "feat"},
			{"-C", dir, "push", "-h"},
		} {
			out, code := findings.PushGuard(args)
			if code != findings.ExitPushAllow || out != "" {
				t.Errorf("args %v = (%q, %d), want (\"\", 0)", args, out, code)
			}
		}
	})

	t.Run("cross-worktree branch asks the worktree holding that branch", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		put(t, dir, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(A()) } }\n")
		covCommitAll(t, dir, "feat covered")
		if msg, rc := findings.Record(dir, "go test ./...", "", time.Minute); rc != 0 {
			t.Fatalf("record failed (%d): %s", rc, msg)
		}

		wtDir := filepath.Join(t.TempDir(), "wt-other")
		command(t, dir, "git", "worktree", "add", "-q", "-b", "other", wtDir, "main")
		put(t, wtDir, "a.go", "package cov\n\nfunc A() int { return 3 }\n")
		covCommitAll(t, wtDir, "other uncovered")

		// Pushing `other` from `dir` (where `feat` is covered) must check `wtDir` and BLOCK.
		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "other"})
		if code != findings.ExitPushBlock {
			t.Fatalf("push other from covered feat = (%q, %d), want block", out, code)
		}
		if !strings.Contains(out, "a.go") {
			t.Errorf("block message should name a.go:\n%s", out)
		}

		// Pushing `feat` from `wtDir` (where `other` is uncovered) must check `dir` and ALLOW.
		out, code = findings.PushGuard([]string{"-C", wtDir, "push", "origin", "feat"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("push feat from uncovered other = (%q, %d), want (\"\", 0)", out, code)
		}
	})

	t.Run("unchecked-out branch matching HEAD uses HEAD; differing commit is unknown", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		put(t, dir, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(A()) } }\n")
		covCommitAll(t, dir, "feat covered")
		if msg, rc := findings.Record(dir, "go test ./...", "", time.Minute); rc != 0 {
			t.Fatalf("record failed (%d): %s", rc, msg)
		}
		command(t, dir, "git", "branch", "same-as-head", "HEAD")

		// Same commit as HEAD -> covered -> allow.
		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "same-as-head"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("push same-as-head = (%q, %d), want (\"\", 0)", out, code)
		}

		// Branch at main has no production diff against main -> nothing_to_cover -> allow.
		command(t, dir, "git", "branch", "at-main", "main")
		out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "at-main"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("push at-main = (%q, %d), want (\"\", 0)", out, code)
		}

		// Differing uncovered commit, not checked out anywhere -> blocked naming the branch.
		command(t, dir, "git", "checkout", "-q", "-b", "older", "main")
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 99 }\n")
		covCommitAll(t, dir, "older uncovered")
		command(t, dir, "git", "checkout", "-q", "feat")
		out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "older"})
		if code != findings.ExitPushBlock {
			t.Fatalf("push older = (%q, %d), want block", out, code)
		}
		if !strings.Contains(out, "older") || !strings.Contains(out, "a.go") {
			t.Errorf("block message should name older and uncovered file:\n%s", out)
		}
	})

	t.Run("pushing --all blocks if any branch is uncovered or unknown", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "feat uncovered")

		out, code := findings.PushGuard([]string{"-C", dir, "push", "--all"})
		if code != findings.ExitPushBlock {
			t.Fatalf("push --all = (%q, %d), want block", out, code)
		}
	})

	t.Run("pushing base branch itself follows coverage against origin/main", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		bare := filepath.Join(t.TempDir(), "origin.git")
		command(t, dir, "git", "init", "--bare", "-q", bare)
		command(t, dir, "git", "remote", "add", "origin", bare)
		command(t, dir, "git", "checkout", "-q", "main")
		command(t, dir, "git", "push", "-q", "-u", "origin", "main")
		// Now add an unrecorded production commit directly on main.
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 9 }\n")
		covCommitAll(t, dir, "direct main commit")

		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "main"})
		if code != findings.ExitPushBlock {
			t.Fatalf("push base branch with unrecorded commit = (%q, %d), want block", out, code)
		}
		if !strings.Contains(out, "a.go") {
			t.Errorf("block message should name a.go:\n%s", out)
		}
	})

	t.Run("feature disabled allows silently", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")
		if _, err := feature.Set(feature.PublishGuardID, false); err != nil {
			t.Fatal(err)
		}

		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("disabled push-guard = (%q, %d), want (\"\", 0)", out, code)
		}
	})

	t.Run("corrupt state.json inside a repo returns internal error exit 2", func(t *testing.T) {
		dir := covRepo(t, map[string]string{".tsp.json": `{"gate":"always"}`})
		if err := os.WriteFile(filepath.Join(os.Getenv("TSP_HOME"), "state.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushError || out == "" {
			t.Fatalf("corrupt state push-guard = (%q, %d), want error exit %d", out, code, findings.ExitPushError)
		}
	})

	t.Run("wrapper marker on PATH does not cause recursion", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		fakeWrapDir := t.TempDir()
		markerFile := filepath.Join(fakeWrapDir, "git")
		// If PushGuard calls this wrapper instead of skipping it, it writes a sentinel and fails.
		sentinel := filepath.Join(fakeWrapDir, "hit")
		script := "#!/bin/sh\n# tsp-git-wrapper-v1\ntouch '" + sentinel + "'\nexit 99\n"
		if err := os.WriteFile(markerFile, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", fakeWrapDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		_, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow {
			t.Fatalf("code = %d, want 0 (nothing_to_cover)", code)
		}
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatal("PushGuard invoked the git wrapper on PATH instead of bypassing it")
		}
	})

	t.Run("tag-to-branch refspecs are not skipped", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")
		command(t, dir, "git", "tag", "v1")

		for _, ref := range []string{"v1:refs/heads/feat2", "refs/tags/v1:refs/heads/feat3"} {
			out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", ref})
			if code != findings.ExitPushBlock {
				t.Errorf("tag-to-branch %s = (%q, %d), want block", ref, out, code)
			}
		}
	})

	t.Run("separated git-dir and work-tree still enforce required gate", func(t *testing.T) {
		src := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, src, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, src, "change a")
		sepParent := t.TempDir()
		sepGit := filepath.Join(sepParent, "repo.git")
		sepWT := filepath.Join(sepParent, "wt")
		if err := os.Rename(filepath.Join(src, ".git"), sepGit); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(src, sepWT); err != nil {
			t.Fatal(err)
		}

		out, code := findings.PushGuard([]string{"--git-dir=" + sepGit, "--work-tree=" + sepWT, "push", "origin", "feat"})
		if code != findings.ExitPushBlock {
			t.Fatalf("separated git-dir/work-tree push = (%q, %d), want block", out, code)
		}
		if !strings.Contains(out, "a.go") {
			t.Errorf("expected a.go in block message:\n%s", out)
		}
	})

	t.Run("matching refspec colon and plus-colon are not skipped as deletions", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		bare := filepath.Join(t.TempDir(), "origin.git")
		command(t, dir, "git", "init", "--bare", "-q", bare)
		command(t, dir, "git", "remote", "add", "origin", bare)
		command(t, dir, "git", "push", "-q", "origin", "main")
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "uncovered feat")

		for _, ref := range []string{":", "+:"} {
			out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", ref})
			if code != findings.ExitPushBlock {
				t.Errorf("matching refspec %q = (%q, %d), want block (%d)", ref, out, code, findings.ExitPushBlock)
			}
		}
	})

	t.Run("GIT_DIR and GIT_WORK_TREE env vars enforce required gate from outside repo", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "uncovered feat")
		outside := t.TempDir()
		t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
		t.Setenv("GIT_WORK_TREE", dir)

		out, code := findings.PushGuard([]string{"-C", outside, "push", "origin", "feat"})
		if code != findings.ExitPushBlock {
			t.Fatalf("GIT_DIR/GIT_WORK_TREE push from outside = (%q, %d), want block (%d)", out, code, findings.ExitPushBlock)
		}
		if !strings.Contains(out, "a.go") {
			t.Errorf("expected a.go in block message:\n%s", out)
		}
	})

	t.Run("unknown coverage warns once and allows when gate is not required", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			cfg  string
		}{
			{name: "ask", cfg: ""},
			{name: "never", cfg: `{"gate":"never"}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				files := map[string]string{
					"a.go": "package cov\n\nfunc A() int { return 1 }\n",
				}
				if tc.cfg != "" {
					files[".tsp.json"] = tc.cfg
				}
				dir := covRepo(t, files)
				put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
				covCommitAll(t, dir, "change a")
				command(t, dir, "git", "checkout", "-q", "--detach", "HEAD")

				out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "HEAD"})
				if code != findings.ExitPushAllow {
					t.Fatalf("code = %d, want 0; out:\n%s", code, out)
				}
				lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
				if out == "" || len(lines) != 1 || !strings.Contains(strings.ToLower(lines[0]), "warning") || !strings.Contains(strings.ToLower(lines[0]), "detached head") {
					t.Fatalf("want exactly 1 warning line naming detached HEAD, got %q", out)
				}
			})
		}
	})

	t.Run("git push origin tag name is allowed in required repo while tag name plus branch still blocks", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "change a")
		command(t, dir, "git", "tag", "v1.0")

		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "tag", "v1.0"})
		if code != findings.ExitPushAllow || out != "" {
			t.Errorf("push origin tag v1.0 = (%q, %d), want (\"\", 0)", out, code)
		}

		out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "tag", "v1.0", "feat"})
		if code != findings.ExitPushBlock {
			t.Errorf("push origin tag v1.0 feat = (%q, %d), want block (%d)", out, code, findings.ExitPushBlock)
		}
	})
}

func TestParseGitPushArgsAbbreviatedLongOptions(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantPush bool
		wantSkip bool
		wantAll  bool
		wantRefs []string
	}{
		{name: "--dry skips", args: []string{"push", "--dry", "origin", "feat"}, wantPush: true, wantSkip: true, wantRefs: []string{"feat"}},
		{name: "--del skips", args: []string{"push", "--del", "origin", "feat"}, wantPush: true, wantSkip: true, wantRefs: []string{"feat"}},
		{name: "--dry --no-dry unskips", args: []string{"push", "--dry", "--no-dry", "origin", "feat"}, wantPush: true, wantSkip: false, wantRefs: []string{"feat"}},
		{name: "--del --no-del unskips", args: []string{"push", "--del", "--no-del", "origin", "feat"}, wantPush: true, wantSkip: false, wantRefs: []string{"feat"}},
		{name: "--al sets all", args: []string{"push", "--al", "origin"}, wantPush: true, wantAll: true},
		{name: "--br sets all", args: []string{"push", "--br", "origin"}, wantPush: true, wantAll: true},
		{name: "--mi sets all", args: []string{"push", "--mi", "origin"}, wantPush: true, wantAll: true},
		{name: "--ta tags-only skips", args: []string{"push", "--ta", "origin"}, wantPush: true, wantSkip: true},
		{name: "--ta with ref does not skip", args: []string{"push", "--ta", "origin", "feat"}, wantPush: true, wantSkip: false, wantRefs: []string{"feat"}},
		{name: "--rep takes value", args: []string{"push", "--rep", "origin", "other", "feat"}, wantPush: true, wantRefs: []string{"feat"}},
		{name: "--pu takes value", args: []string{"push", "--pu", "ci.skip", "origin", "feat"}, wantPush: true, wantRefs: []string{"feat"}},
		{name: "ambiguous --a left to git", args: []string{"push", "--a", "origin", "feat"}, wantPush: true, wantSkip: true},
		{name: "ambiguous --no-d left to git", args: []string{"push", "--no-d", "origin", "feat"}, wantPush: true, wantSkip: true},
		{name: "ambiguous --re left to git", args: []string{"push", "--re", "origin", "feat"}, wantPush: true, wantSkip: true},
		{name: "ambiguous --fo left to git", args: []string{"push", "--fo", "origin", "feat"}, wantPush: true, wantSkip: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := findings.ParseGitPushArgs(tc.args)
			if got.IsPush != tc.wantPush {
				t.Fatalf("IsPush = %v, want %v (got %+v)", got.IsPush, tc.wantPush, got)
			}
			if got.Skip != tc.wantSkip {
				t.Errorf("Skip = %v, want %v (got %+v)", got.Skip, tc.wantSkip, got)
			}
			if got.All != tc.wantAll {
				t.Errorf("All = %v, want %v (got %+v)", got.All, tc.wantAll, got)
			}
			if tc.wantRefs != nil && !slices.Equal(got.Refspecs, tc.wantRefs) {
				t.Errorf("Refspecs = %v, want %v", got.Refspecs, tc.wantRefs)
			}
		})
	}
}

func TestPushGuardAliases(t *testing.T) {
	newRepo := func(t *testing.T) string {
		t.Helper()
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "uncovered a")
		return dir
	}

	t.Run("config alias p=push blocks", func(t *testing.T) {
		dir := newRepo(t)
		command(t, dir, "git", "config", "alias.p", "push")
		out, code := findings.PushGuard([]string{"-C", dir, "p", "origin", "feat"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
			t.Fatalf("config alias = (%q, %d), want block naming a.go", out, code)
		}
	})

	t.Run("inline -c alias.p=push blocks", func(t *testing.T) {
		dir := newRepo(t)
		out, code := findings.PushGuard([]string{"-C", dir, "-c", "alias.p=push", "p", "origin", "feat"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
			t.Fatalf("-c alias = (%q, %d), want block naming a.go", out, code)
		}
	})

	t.Run("alias chain a->b->push blocks", func(t *testing.T) {
		dir := newRepo(t)
		command(t, dir, "git", "config", "alias.a", "b")
		command(t, dir, "git", "config", "alias.b", "push")
		out, code := findings.PushGuard([]string{"-C", dir, "a", "origin", "feat"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
			t.Fatalf("alias chain = (%q, %d), want block naming a.go", out, code)
		}
	})

	t.Run("alias with options dry-run skips and inline -c push blocks", func(t *testing.T) {
		dir := newRepo(t)
		command(t, dir, "git", "config", "alias.dry", "push --dry-run")
		if out, code := findings.PushGuard([]string{"-C", dir, "dry", "origin", "feat"}); code != findings.ExitPushAllow || out != "" {
			t.Fatalf("dry alias = (%q, %d), want allow", out, code)
		}
		command(t, dir, "git", "config", "alias.cpush", "-c foo.bar=baz push")
		if out, code := findings.PushGuard([]string{"-C", dir, "cpush", "origin", "feat"}); code != findings.ExitPushBlock {
			t.Fatalf("cpush alias = (%q, %d), want block", out, code)
		}
		command(t, dir, "git", "config", "alias.pf", "push --force-with-lease")
		if out, code := findings.PushGuard([]string{"-C", dir, "pf", "origin", "feat"}); code != findings.ExitPushBlock {
			t.Fatalf("pf alias = (%q, %d), want block", out, code)
		}
	})

	t.Run("shell alias direct git push resolves and unresolvable shell push blocks current branch", func(t *testing.T) {
		dir := newRepo(t)
		command(t, dir, "git", "config", "alias.sp", "!git push origin feat")
		if out, code := findings.PushGuard([]string{"-C", dir, "sp"}); code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
			t.Fatalf("shell direct push = (%q, %d), want block", out, code)
		}
		command(t, dir, "git", "config", "alias.sdry", "!git push --dry-run origin feat")
		if out, code := findings.PushGuard([]string{"-C", dir, "sdry"}); code != findings.ExitPushAllow || out != "" {
			t.Fatalf("shell dry-run = (%q, %d), want allow", out, code)
		}
		command(t, dir, "git", "config", "alias.sfn", `!f() { git push origin "$1"; }; f`)
		if out, code := findings.PushGuard([]string{"-C", dir, "sfn", "feat"}); code != findings.ExitPushBlock || !strings.Contains(out, "a.go") {
			t.Fatalf("shell function push = (%q, %d), want block", out, code)
		}
		command(t, dir, "git", "config", "alias.sno", "!echo hello")
		if out, code := findings.PushGuard([]string{"-C", dir, "sno"}); code != findings.ExitPushAllow || out != "" {
			t.Fatalf("non-push shell alias = (%q, %d), want allow", out, code)
		}
	})

	t.Run("alias shadowing built-in status is ignored", func(t *testing.T) {
		dir := newRepo(t)
		command(t, dir, "git", "config", "alias.status", "push")
		if out, code := findings.PushGuard([]string{"-C", dir, "status"}); code != findings.ExitPushAllow || out != "" {
			t.Fatalf("shadowed status = (%q, %d), want allow", out, code)
		}
	})
}

func TestPushGuardConfiguredPushes(t *testing.T) {
	newWithSecret := func(t *testing.T) string {
		t.Helper()
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		// Create an uncovered secret branch, then return to main (covered/nothing_to_cover).
		command(t, dir, "git", "checkout", "-q", "-b", "secret")
		put(t, dir, "secret.go", "package cov\n\nfunc Secret() int { return 9 }\n")
		covCommitAll(t, dir, "secret change")
		command(t, dir, "git", "checkout", "-q", "main")
		return dir
	}

	t.Run("remote.<name>.push refspec blocks uncovered branch when HEAD is clean", func(t *testing.T) {
		dir := newWithSecret(t)
		command(t, dir, "git", "config", "remote.origin.push", "refs/heads/secret:refs/heads/secret")
		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
			t.Fatalf("remote.origin.push = (%q, %d), want block naming secret", out, code)
		}
	})

	t.Run("remote.<name>.mirror blocks uncovered branch", func(t *testing.T) {
		dir := newWithSecret(t)
		command(t, dir, "git", "config", "remote.origin.mirror", "true")
		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
			t.Fatalf("remote.origin.mirror = (%q, %d), want block naming secret", out, code)
		}
	})

	t.Run("push.default=matching blocks uncovered branch", func(t *testing.T) {
		dir := newWithSecret(t)
		command(t, dir, "git", "config", "push.default", "matching")
		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
			t.Fatalf("push.default=matching = (%q, %d), want block naming secret", out, code)
		}
	})

	t.Run("push.default=nothing allows push without refspec", func(t *testing.T) {
		dir := newWithSecret(t)
		command(t, dir, "git", "config", "push.default", "nothing")
		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("push.default=nothing = (%q, %d), want allow", out, code)
		}
	})

	t.Run("branch.<name>.pushRemote and remote.pushDefault pick the remote config", func(t *testing.T) {
		dir := newWithSecret(t)
		command(t, dir, "git", "config", "remote.pushDefault", "backup")
		command(t, dir, "git", "config", "remote.backup.push", "refs/heads/secret:refs/heads/secret")
		out, code := findings.PushGuard([]string{"-C", dir, "push"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
			t.Fatalf("remote.pushDefault = (%q, %d), want block naming secret", out, code)
		}

		dir2 := newWithSecret(t)
		command(t, dir2, "git", "config", "remote.pushDefault", "origin")
		command(t, dir2, "git", "config", "branch.main.pushRemote", "alt")
		command(t, dir2, "git", "config", "remote.alt.push", "refs/heads/secret:refs/heads/secret")
		out, code = findings.PushGuard([]string{"-C", dir2, "push"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
			t.Fatalf("branch.main.pushRemote = (%q, %d), want block naming secret", out, code)
		}
	})
}

func TestPushGuardUpToDateAndCoveredNonHead(t *testing.T) {
	t.Run("up-to-date uncovered ref stays blocked and notes tracking ref may be stale", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		bare := filepath.Join(t.TempDir(), "origin.git")
		command(t, dir, "git", "init", "-q", "--bare", bare)
		command(t, dir, "git", "remote", "add", "origin", bare)
		command(t, dir, "git", "push", "-q", "origin", "main")
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		covCommitAll(t, dir, "uncovered a")
		command(t, dir, "git", "push", "-q", "-u", "origin", "feat")

		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feat"})
		if code != findings.ExitPushBlock {
			t.Fatalf("up-to-date uncovered push = (%q, %d), want block", out, code)
		}
		if !strings.Contains(strings.ToLower(out), "stale") {
			t.Errorf("expected note explaining tracking ref may be stale:\n%s", out)
		}
	})

	t.Run("covered branch not checked out and covered non-HEAD commit are allowed", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		put(t, dir, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(A()) } }\n")
		covCommitAll(t, dir, "covered feat")
		if msg, rc := findings.Record(dir, "go test ./...", "", time.Minute); rc != 0 {
			t.Fatalf("record failed (%d): %s", rc, msg)
		}
		coveredSHA := strings.TrimSpace(command(t, dir, "git", "rev-parse", "HEAD"))

		// Switch back to main so feat is no longer HEAD.
		command(t, dir, "git", "checkout", "-q", "main")
		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feat"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("covered un-checked-out branch = (%q, %d), want allow", out, code)
		}

		// Also push the covered SHA directly onto feat while on main.
		out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", coveredSHA + ":refs/heads/feat"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("covered non-HEAD sha = (%q, %d), want allow", out, code)
		}

		// And an uncovered commit after the covered commit on feat stays blocked.
		command(t, dir, "git", "checkout", "-q", "feat")
		put(t, dir, "a.go", "package cov\n\nfunc A() int { return 3 }\n")
		covCommitAll(t, dir, "uncovered after round")
		out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", coveredSHA + ":refs/heads/feat"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("pushing covered older commit of feat = (%q, %d), want allow", out, code)
		}
		out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "feat"})
		if code != findings.ExitPushBlock {
			t.Fatalf("pushing uncovered newer feat = (%q, %d), want block", out, code)
		}
	})
}

func TestPushGuardPrintedCommandsRunWithSpacesQuotesAndWaiverBase(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "repo with 'quote' and space")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "my 'app' dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	command(t, dir, "git", "init", "-q", "-b", "main")
	command(t, dir, "git", "config", "user.email", "test@example.com")
	command(t, dir, "git", "config", "user.name", "Test")
	put(t, dir, "go.mod", "module example.com/cov\n\ngo 1.22\n")
	put(t, dir, ".tsp.json", `{"gate":"always"}`+"\n")
	put(t, dir, "a.go", "package cov\n\nfunc A() int { return 1 }\n")
	command(t, dir, "git", "add", "-A")
	command(t, dir, "git", "commit", "-qm", "base")
	command(t, dir, "git", "checkout", "-q", "-b", "feat")
	put(t, dir, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, dir, "uncovered a")

	// Build a local tsp binary in a temp dir so we execute the exact printed commands.
	binDir := t.TempDir()
	tspBin := filepath.Join(binDir, "tsp")
	build := exec.Command("go", "build", "-o", tspBin, "./cmd/tsp")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build tsp: %v\n%s", err, out)
	}

	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "feat"})
	if code != findings.ExitPushBlock {
		t.Fatalf("code = %d, want block; out:\n%s", code, out)
	}

	// Verify `findings coverage` quotes the path in its printed command BEFORE recording round 1.
	recRe := regexp.MustCompile("`(tsp findings record --cwd [^`]+)`")
	shEnv := append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	covAns, _ := findings.Coverage(dir, "")
	covMatch := recRe.FindStringSubmatch(covAns.Message)
	if len(covMatch) < 2 {
		t.Fatalf("no record command found in coverage message:\n%s", covAns.Message)
	}
	covRun := exec.Command("sh", "-c", covMatch[1])
	covRun.Env = shEnv
	covOut, err := covRun.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 2 {
		t.Fatalf("printed coverage record command failed with usage/path error (rc=2): %q\nout:\n%s", covMatch[1], covOut)
	}

	// Extract and run the printed `tsp findings record --cwd ...` command from PushGuard.
	recMatch := recRe.FindStringSubmatch(out)
	if len(recMatch) < 2 {
		t.Fatalf("no record command found in:\n%s", out)
	}
	recCmd := exec.Command("sh", "-c", recMatch[1])
	recCmd.Env = shEnv
	recOut, err := recCmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 2 {
		t.Fatalf("printed record command failed with usage/path error (rc=2): %q\nout:\n%s", recMatch[1], recOut)
	}

	// Extract and run the printed waiver command with <reason> filled in, commit it, and verify push is allowed.
	waiveRe := regexp.MustCompile("`(tsp check [^`]+--no-test-needed [^`]+)`")
	waiveMatch := waiveRe.FindStringSubmatch(out)
	if len(waiveMatch) < 2 {
		t.Fatalf("no waiver command found in:\n%s", out)
	}
	if !strings.Contains(waiveMatch[1], "--base") {
		t.Fatalf("printed waiver command must include --base for committed changes, got: %q", waiveMatch[1])
	}
	waiveSh := strings.ReplaceAll(waiveMatch[1], "<reason>", "approved by owner")
	wCmd := exec.Command("sh", "-c", waiveSh)
	wCmd.Dir = dir
	wCmd.Env = shEnv
	if wOut, err := wCmd.CombinedOutput(); err != nil {
		t.Fatalf("printed waiver command failed: %q: %v\n%s", waiveSh, err, wOut)
	}
	if _, err := os.Stat(filepath.Join(dir, check.WaiverName)); err != nil {
		t.Fatalf("waiver file not written by printed command %q: %v", waiveSh, err)
	}
	command(t, dir, "git", "add", check.WaiverName)
	command(t, dir, "git", "commit", "-qm", "waive")
	if out2, code2 := findings.PushGuard([]string{"-C", dir, "push", "origin", "feat"}); code2 != findings.ExitPushAllow || out2 != "" {
		t.Fatalf("push after running printed waiver = (%q, %d), want allow", out2, code2)
	}
}

func TestPushGuardMirrorBoolTruthValues(t *testing.T) {
	newWithSecret := func(t *testing.T) string {
		t.Helper()
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		command(t, dir, "git", "checkout", "-q", "-b", "secret")
		put(t, dir, "secret.go", "package cov\n\nfunc Secret() int { return 9 }\n")
		covCommitAll(t, dir, "secret change")
		command(t, dir, "git", "checkout", "-q", "main")
		return dir
	}

	for _, truthy := range []string{"yes", "on", "1"} {
		t.Run("mirror="+truthy, func(t *testing.T) {
			dir := newWithSecret(t)
			command(t, dir, "git", "config", "remote.origin.mirror", truthy)
			out, code := findings.PushGuard([]string{"-C", dir, "push", "origin"})
			if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
				t.Fatalf("remote.origin.mirror=%s = (%q, %d), want block naming secret", truthy, out, code)
			}
		})
	}

	t.Run("valueless mirror key", func(t *testing.T) {
		dir := newWithSecret(t)
		cfgPath := filepath.Join(dir, ".git", "config")
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, append(data, []byte("[remote \"origin\"]\n\tmirror\n")...), 0o600); err != nil {
			t.Fatal(err)
		}
		out, code := findings.PushGuard([]string{"-C", dir, "push", "origin"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
			t.Fatalf("valueless remote.origin.mirror = (%q, %d), want block naming secret", out, code)
		}
	})

	t.Run("inline -c remote.origin.mirror=yes", func(t *testing.T) {
		dir := newWithSecret(t)
		out, code := findings.PushGuard([]string{"-C", dir, "-c", "remote.origin.mirror=yes", "push", "origin"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
			t.Fatalf("-c remote.origin.mirror=yes = (%q, %d), want block naming secret", out, code)
		}
	})

	for _, falsy := range []string{"false", "no", "off", "0"} {
		t.Run("mirror="+falsy, func(t *testing.T) {
			dir := newWithSecret(t)
			command(t, dir, "git", "config", "remote.origin.mirror", falsy)
			out, code := findings.PushGuard([]string{"-C", dir, "push", "origin"})
			if code != findings.ExitPushAllow || out != "" {
				t.Fatalf("remote.origin.mirror=%s = (%q, %d), want allow", falsy, out, code)
			}
		})
	}
}

func TestPushGuardShellAliasWrappers(t *testing.T) {
	dir := covRepo(t, map[string]string{
		".tsp.json": `{"gate":"always"}`,
		"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
	})
	command(t, dir, "git", "checkout", "-q", "-b", "secret")
	put(t, dir, "secret.go", "package cov\n\nfunc Secret() int { return 9 }\n")
	covCommitAll(t, dir, "secret change")
	// Keep HEAD on clean main so opaque HEAD-only checking would still miss secret.
	command(t, dir, "git", "checkout", "-q", "main")

	blockCases := []struct {
		name  string
		alias string
		args  []string
	}{
		{name: "sh -c", alias: `!sh -c "git push origin secret"`, args: []string{"origin"}},
		{name: "sh -c ignores trailing dry-run", alias: `!sh -c "git push origin secret"`, args: []string{"--dry-run"}},
		{name: "bash -c", alias: `!bash -c "git push origin secret"`, args: nil},
		{name: "env VAR=val", alias: `!env FOO=1 git push origin secret`, args: nil},
		{name: "env -u VAR", alias: `!env -u FOO git push origin secret`, args: nil},
		{name: "leading VAR=val", alias: `!GIT_TRACE=0 git push origin secret`, args: nil},
		{name: "command prefix", alias: `!command git push origin secret`, args: nil},
		{name: "exec prefix", alias: `!exec git push origin secret`, args: nil},
	}
	for i, tc := range blockCases {
		t.Run("block/"+tc.name, func(t *testing.T) {
			name := "bw" + string(rune('a'+i))
			command(t, dir, "git", "config", "alias."+name, tc.alias)
			argv := append([]string{"-C", dir, name}, tc.args...)
			out, code := findings.PushGuard(argv)
			if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
				t.Fatalf("alias %q %v = (%q, %d), want block naming secret", tc.alias, tc.args, out, code)
			}
		})
	}

	allowCases := []struct {
		name  string
		alias string
	}{
		{name: "echo push", alias: `!echo push`},
		{name: "sh -c echo push", alias: `!sh -c "echo push"`},
		{name: "env git commit -m push", alias: `!env FOO=1 git commit -m push`},
		{name: "sh -c git push --dry-run", alias: `!sh -c "git push --dry-run origin secret"`},
	}
	for i, tc := range allowCases {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			name := "aw" + string(rune('a'+i))
			command(t, dir, "git", "config", "alias."+name, tc.alias)
			out, code := findings.PushGuard([]string{"-C", dir, name})
			if code != findings.ExitPushAllow || out != "" {
				t.Fatalf("alias %q = (%q, %d), want allow", tc.alias, out, code)
			}
		})
	}
}

func TestPushGuardRepoFlagPrecedence(t *testing.T) {
	t.Run("positional remote overrides --repo even when name matches uncovered branch", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		originBare := filepath.Join(t.TempDir(), "origin.git")
		altBare := filepath.Join(t.TempDir(), "alt.git")
		command(t, dir, "git", "init", "-q", "--bare", originBare)
		command(t, dir, "git", "init", "-q", "--bare", altBare)
		command(t, dir, "git", "remote", "add", "origin", originBare)
		command(t, dir, "git", "remote", "add", "alt", altBare)
		command(t, dir, "git", "checkout", "-q", "-b", "alt")
		put(t, dir, "alt.go", "package cov\n\nfunc Alt() int { return 2 }\n")
		covCommitAll(t, dir, "alt uncovered")
		command(t, dir, "git", "checkout", "-q", "main")

		out, code := findings.PushGuard([]string{"-C", dir, "push", "--repo=" + originBare, "alt"})
		if code != findings.ExitPushAllow || out != "" {
			t.Fatalf("push --repo=<origin> alt = (%q, %d), want allow (pushes clean HEAD main to remote alt)", out, code)
		}
	})

	t.Run("positional remote overrides --repo and enforces its remote.push config", func(t *testing.T) {
		dir := covRepo(t, map[string]string{
			".tsp.json": `{"gate":"always"}`,
			"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		})
		originBare := filepath.Join(t.TempDir(), "origin.git")
		backupBare := filepath.Join(t.TempDir(), "backup.git")
		command(t, dir, "git", "init", "-q", "--bare", originBare)
		command(t, dir, "git", "init", "-q", "--bare", backupBare)
		command(t, dir, "git", "remote", "add", "origin", originBare)
		command(t, dir, "git", "remote", "add", "backup", backupBare)
		command(t, dir, "git", "checkout", "-q", "-b", "secret")
		put(t, dir, "secret.go", "package cov\n\nfunc Secret() int { return 9 }\n")
		covCommitAll(t, dir, "secret uncovered")
		command(t, dir, "git", "checkout", "-q", "main")
		command(t, dir, "git", "branch", "backup", "main")
		command(t, dir, "git", "config", "remote.backup.push", "refs/heads/secret")

		out, code := findings.PushGuard([]string{"-C", dir, "push", "--repo=" + originBare, "backup"})
		if code != findings.ExitPushBlock || !strings.Contains(out, "secret") {
			t.Fatalf("push --repo=<origin> backup = (%q, %d), want block naming secret", out, code)
		}
	})
}

func TestPushGuardPrunableWorktreeFallsBackToRef(t *testing.T) {
	dir := covRepo(t, map[string]string{
		".tsp.json": `{"gate":"always"}`,
		"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
	})

	cleanWT := filepath.Join(t.TempDir(), "wt-clean")
	command(t, dir, "git", "worktree", "add", "-q", "-b", "cleanwt", cleanWT, "main")
	if err := os.RemoveAll(cleanWT); err != nil {
		t.Fatal(err)
	}
	out, code := findings.PushGuard([]string{"-C", dir, "push", "origin", "cleanwt"})
	if code != findings.ExitPushAllow || out != "" {
		t.Fatalf("prunable clean worktree push = (%q, %d), want allow", out, code)
	}

	dirtyWT := filepath.Join(t.TempDir(), "wt-dirty")
	command(t, dir, "git", "worktree", "add", "-q", "-b", "dirtywt", dirtyWT, "main")
	put(t, dirtyWT, "a.go", "package cov\n\nfunc A() int { return 42 }\n")
	covCommitAll(t, dirtyWT, "dirtywt uncovered")
	if err := os.RemoveAll(dirtyWT); err != nil {
		t.Fatal(err)
	}
	out, code = findings.PushGuard([]string{"-C", dir, "push", "origin", "dirtywt"})
	if code != findings.ExitPushBlock || !strings.Contains(out, "dirtywt") {
		t.Fatalf("prunable dirty worktree push = (%q, %d), want block naming dirtywt", out, code)
	}
}
