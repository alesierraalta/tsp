package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// rehearsalRepo builds a repository where every branch passes its own suite. The base keeps a.conf equal to
// expect.conf; the change raises both to 2; "legacy" makes the suite also demand a.conf = 1, which holds on the
// base but not next to the change; "clash" rewrites a.conf as the change does; "note" rewrites the file the
// change's evidence row pins. It returns the repository and the change's commit.
func rehearsalRepo(t *testing.T, bin string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("a.conf", "1\n")
	write("expect.conf", "1\n")
	write("note.txt", "x\n")
	write("check.sh", "test \"$(cat a.conf)\" = \"$(cat expect.conf)\"\n")
	git("add", "-A")
	git("commit", "-qm", "base")

	for _, branch := range []struct{ name, file, body string }{
		{"legacy", "check.sh", "test \"$(cat a.conf)\" = \"$(cat expect.conf)\" && test \"$(cat a.conf)\" = 1\n"},
		{"clash", "a.conf", "3\n"},
		{"note", "note.txt", "y\n"},
	} {
		git("checkout", "-qb", branch.name, "main")
		write(branch.file, branch.body)
		if branch.name == "clash" {
			write("expect.conf", "3\n")
		}
		git("commit", "-qam", branch.name)
	}

	git("checkout", "-qb", "change", "main")
	write("a.conf", "2\n")
	write("expect.conf", "2\n")
	git("commit", "-qam", "change")
	plan := []string{"plan", "init", "--micro", "--path", "plan.md"}
	evidence := []string{"plan", "add-evidence", "--path", "plan.md", "--id", "E1", "--claim", "the note the report prints",
		"--executed", "cat note.txt", "--admit", "cat note.txt", "--inputs", "note.txt", "--observed", "x"}
	record := []string{"plan", "admit", "--path", "plan.md", "--execute", "--record", "E1"}
	for _, args := range [][]string{plan, evidence, record} {
		if out, code := runCLIAt(t, dir, bin, args...); code != 0 {
			t.Fatalf("tsp %v: exit %d\n%s", args, code, out)
		}
	}
	git("add", "plan.md")
	git("commit", "-qm", "evidence")
	return dir, git("rev-parse", "HEAD")
}

type rehearsedCombination struct {
	Name    string `json:"name"`
	Change  string `json:"change"`
	Verdict string `json:"verdict"`
	Detail  string `json:"detail"`
}

func runRehearsal(t *testing.T, dir, bin string, args ...string) ([]rehearsedCombination, int, string) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"rehearse", "--json"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "XDG_CACHE_HOME="+t.TempDir())
	out, err := cmd.Output()
	code := 0
	var ee exec.ExitError
	if asExit(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("rehearse: %v", err)
	}
	var combos []rehearsedCombination
	if json.Unmarshal(out, &combos) != nil {
		t.Fatalf("rehearse --json printed no combinations (exit %d): %s", code, out)
	}
	return combos, code, string(out)
}

// Each combination gets its own verdict: the change alone on the base, then the change merged with each named
// branch. A branch that passes alone but breaks the suite next to the change, a text conflict, and a pinned
// observation that no longer holds are three different outcomes, and the operator's checkout is never touched.
func TestRehearseNamesWhichCombinationBreaksAndWhy(t *testing.T) {
	bin := buildCLI(t)
	dir, head := rehearsalRepo(t, bin)
	combos, code, out := runRehearsal(t, dir, bin, "--base", "main", "--suite", "sh check.sh",
		"--plan", "plan.md", "--with", "legacy", "--with", "clash", "--with", "note")

	want := map[string]string{
		"base":        "clean",
		"base+legacy": "suite-failure",
		"base+clash":  "merge-conflict",
		"base+note":   "refused-evidence",
	}
	if len(combos) != len(want) {
		t.Fatalf("combinations = %+v, want one per entry of %v", combos, want)
	}
	for _, c := range combos {
		if want[c.Name] != c.Verdict {
			t.Errorf("%s: verdict %q, want %q (detail %q)", c.Name, c.Verdict, want[c.Name], c.Detail)
		}
		if c.Verdict != "clean" && strings.TrimSpace(c.Detail) == "" {
			t.Errorf("%s: a %s verdict must say why", c.Name, c.Verdict)
		}
	}
	if code != 1 {
		t.Fatalf("exit = %d, want 1 when a combination breaks\n%s", code, out)
	}

	status, err := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if err != nil || len(status) != 0 {
		t.Fatalf("rehearsal left the checkout changed: %q, %v", status, err)
	}
	if got, _ := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output(); strings.TrimSpace(string(got)) != head {
		t.Fatalf("rehearsal moved HEAD to %s, want %s", got, head)
	}
	worktrees, _ := exec.Command("git", "-C", dir, "worktree", "list", "--porcelain").Output()
	if n := strings.Count(string(worktrees), "worktree "); n != 1 {
		t.Fatalf("rehearsal left %d worktrees behind:\n%s", n, worktrees)
	}
}

// A clean integration is reported as clean, with exit 0, only when every combination ran.
func TestRehearseReportsACleanIntegrationAsClean(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	combos, code, out := runRehearsal(t, dir, bin, "--base", "main", "--suite", "sh check.sh", "--plan", "plan.md")
	if code != 0 || len(combos) != 1 || combos[0].Name != "base" || combos[0].Verdict != "clean" {
		t.Fatalf("clean rehearsal = %+v, exit %d\n%s", combos, code, out)
	}
}

// withPullRequests gives the rehearsal repository an origin whose refs/pull/N/head carry the companion branches,
// as GitHub publishes them, and a gh on PATH that lists those pull requests. It returns the environment to run with.
func withPullRequests(t *testing.T, dir string, listing string) []string {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	for _, args := range [][]string{
		{"init", "-q", "--bare", origin},
		{"-C", dir, "remote", "add", "origin", origin},
		{"-C", dir, "push", "-q", "origin", "main", "legacy:refs/pull/7/head", "note:refs/pull/8/head",
			"clash:refs/pull/9/head", "change:refs/pull/10/head", "clash:refs/pull/11/head"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncat <<'JSON'\n" + listing + "\nJSON\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
}

func runRehearsalEnv(t *testing.T, dir, bin string, env []string, args ...string) ([]rehearsedCombination, int, string) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"rehearse", "--json"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "XDG_CACHE_HOME="+t.TempDir()), env...)
	out, err := cmd.Output()
	code := 0
	var ee exec.ExitError
	if asExit(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("rehearse: %v", err)
	}
	var combos []rehearsedCombination
	if json.Unmarshal(out, &combos) != nil {
		t.Fatalf("rehearse --json printed no combinations (exit %d): %s", code, out)
	}
	return combos, code, string(out)
}

// --prs rehearses the change next to every open pull request into the same base, not only those that touch its
// files: the legacy pull request edits a different file and still breaks the change. The change's own pull
// request and one into another base are skipped, and the selection says which were rehearsed and why others
// were not.
func TestRehearseDiscoversOpenPullRequestsIntoTheSameBase(t *testing.T) {
	bin := buildCLI(t)
	dir, head := rehearsalRepo(t, bin)
	env := withPullRequests(t, dir, `[
 {"number":7,"headRefName":"legacy","baseRefName":"main","files":[{"path":"check.sh"}]},
 {"number":8,"headRefName":"note","baseRefName":"main","files":[{"path":"note.txt"}]},
 {"number":9,"headRefName":"clash","baseRefName":"release","files":[{"path":"a.conf"}]},
 {"number":10,"headRefName":"change","baseRefName":"main","files":[{"path":"a.conf"}]},
 {"number":11,"headRefName":"clash-again","baseRefName":"main","files":[{"path":"a.conf"}]}
]`)
	combos, code, out := runRehearsalEnv(t, dir, bin, env, "--base", "origin/main", "--suite", "sh check.sh", "--plan", "plan.md", "--prs")

	got := map[string]rehearsedCombination{}
	for _, c := range combos {
		got[c.Name] = c
		if c.Change != head[:7] {
			t.Errorf("%s: change = %q, want %q", c.Name, c.Change, head[:7])
		}
	}
	for name, verdict := range map[string]string{"base": "clean", "base+#7": "suite-failure", "base+#8": "refused-evidence",
		"base+#11": "merge-conflict", "pr-selection": "clean"} {
		if got[name].Verdict != verdict {
			t.Errorf("%s: verdict %q, want %q\n%s", name, got[name].Verdict, verdict, out)
		}
	}
	if _, rehearsed := got["base+#9"]; rehearsed {
		t.Errorf("a pull request into another base was rehearsed\n%s", out)
	}
	if _, rehearsed := got["base+#10"]; rehearsed {
		t.Errorf("the change's own pull request was rehearsed against itself\n%s", out)
	}
	if conflict := got["base+#11"].Detail; !strings.Contains(conflict, "#11") || !strings.Contains(conflict, "a.conf") {
		t.Errorf("conflict detail %q must name the pull request and the file, not a commit hash", conflict)
	}
	// The pull request that touches the change's file is rehearsed before the ones that do not.
	if strings.Index(out, `"base+#11"`) > strings.Index(out, `"base+#7"`) {
		t.Errorf("the overlapping pull request #11 was not rehearsed first\n%s", out)
	}
	selection := got["pr-selection"].Detail
	for _, want := range []string{"#7", "#8", "#9", "#10", "#11"} {
		if !strings.Contains(selection, want) {
			t.Errorf("selection %q does not account for %s", selection, want)
		}
	}
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
}

// Without a way to list open pull requests, --prs cannot say the change integrates with them: the selection is
// unavailable with the reason, and the exit is 2, never the 0 of a clean rehearsal.
func TestRehearseWithoutPullRequestListingIsUnavailable(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is required")
	}
	bare := t.TempDir()
	if err := os.Symlink(gitPath, filepath.Join(bare, "git")); err != nil {
		t.Fatal(err)
	}
	shPath, _ := exec.LookPath("sh")
	if err := os.Symlink(shPath, filepath.Join(bare, "sh")); err != nil {
		t.Fatal(err)
	}
	catPath, _ := exec.LookPath("cat")
	if err := os.Symlink(catPath, filepath.Join(bare, "cat")); err != nil {
		t.Fatal(err)
	}
	combos, code, out := runRehearsalEnv(t, dir, bin, []string{"PATH=" + bare}, "--base", "main", "--suite", "sh check.sh", "--prs")
	var selection rehearsedCombination
	for _, c := range combos {
		if c.Name == "pr-selection" {
			selection = c
		}
	}
	if selection.Verdict != "unavailable" || !strings.Contains(selection.Detail, "gh") || code != 2 {
		t.Fatalf("selection without gh = %+v, exit %d; want unavailable naming gh and exit 2\n%s", selection, code, out)
	}
}

// A rehearsal is a dry run of a merge, not a merge: the operator's git hooks (post-merge, post-checkout) must not
// run for the throwaway worktrees, so a rehearsal never deploys, notifies or rewrites anything a real merge would.
func TestRehearseRunsNoGitHooks(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hook := "#!/bin/sh\necho \"$0\" >> " + marker + "\n"
	for _, name := range []string{"post-merge", "post-checkout", "pre-merge-commit"} {
		if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", name), []byte(hook), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, code, out := runRehearsal(t, dir, bin, "--base", "main", "--suite", "sh check.sh", "--with", "note"); code != 0 {
		t.Fatalf("rehearsal exit %d\n%s", code, out)
	}
	if ran, err := os.ReadFile(marker); err == nil {
		t.Fatalf("rehearsal ran the repository's git hooks:\n%s", ran)
	}
}

// A merge driver is a command the operator's repository configures. A rehearsal is not a merge, so the driver must
// not run; without it the same merge is a conflict, which is what the rehearsal reports.
func TestRehearseRunsNoMergeDriver(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	marker := filepath.Join(t.TempDir(), "driver-ran")
	for _, args := range [][]string{
		{"-C", dir, "config", "merge.probe.driver", "cp %A " + marker + "; exit 0"},
		{"-C", dir, "config", "merge.probe.name", "probe"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("a.conf merge=probe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "add", ".gitattributes").CombinedOutput(); err != nil {
		t.Fatalf("add attributes: %v\n%s", err, out)
	}
	if out, err := exec.Command("git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-qm", "attributes").CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}

	combos, code, out := runRehearsal(t, dir, bin, "--base", "main", "--suite", "sh check.sh", "--with", "clash")
	if ran, err := os.ReadFile(marker); err == nil {
		t.Fatalf("rehearsal ran the repository's merge driver:\n%s", ran)
	}
	var clash rehearsedCombination
	for _, c := range combos {
		if c.Name == "base+clash" {
			clash = c
		}
	}
	if clash.Verdict != "merge-conflict" || code != 1 {
		t.Fatalf("with the driver neutralised the merge is %q (exit %d), want merge-conflict and exit 1\n%s", clash.Verdict, code, out)
	}
}

// A checkout filter is how the repository turns what it stores into the files its suite reads (Git LFS stores a
// pointer and smudges it into the content). The rehearsal checks out like any clone does, so a required filter
// keeps working there: disabling it would fail every checkout, or run the suite against pointers.
func TestRehearseKeepsTheRepositorysCheckoutFilters(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	for _, args := range [][]string{
		{"config", "filter.probe.clean", "sed s/content/pointer/"},
		{"config", "filter.probe.smudge", "sed s/pointer/content/"},
		{"config", "filter.probe.required", "true"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for name, body := range map[string]string{".gitattributes": "data.txt filter=probe\n", "data.txt": "content\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"add", ".gitattributes", "data.txt"},
		{"-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-qm", "filtered data"},
		{"branch", "-f", "main", "HEAD"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if stored, err := exec.Command("git", "-C", dir, "show", "HEAD:data.txt").Output(); err != nil || string(stored) != "pointer\n" {
		t.Fatalf("the filter did not store a pointer: %q, %v", stored, err)
	}
	combos, code, out := runRehearsal(t, dir, bin, "--base", "main", "--suite", "grep -qx content data.txt")
	if code != 0 || len(combos) != 1 || combos[0].Verdict != "clean" {
		t.Fatalf("a required checkout filter must keep working in the rehearsal: %+v, exit %d\n%s", combos, code, out)
	}
}

// A suite that never starts is no verdict about the combination: unavailable with the reason and exit 2, never the
// suite-failure and exit 1 a broken change carries.
func TestRehearseReportsAnUnrunnableSuiteAsUnavailable(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	combos, code, out := runRehearsal(t, dir, bin, "--base", "main", "--suite", "no-such-suite-binary-551")
	if code != 2 || len(combos) != 1 || combos[0].Verdict != "unavailable" || !strings.Contains(combos[0].Detail, "cannot run") {
		t.Fatalf("unrunnable suite = %+v, exit %d; want unavailable naming the suite and exit 2\n%s", combos, code, out)
	}
}

// The base may be spelled as a full remote ref; pull request discovery must still match it against each pull
// request's base branch instead of skipping every one and reporting a clean selection.
func TestRehearseAcceptsAFullRemoteRefAsTheBase(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	env := withPullRequests(t, dir, `[{"number":7,"headRefName":"legacy","baseRefName":"main","files":[{"path":"check.sh"}]}]`)
	if out, err := exec.Command("git", "-C", dir, "update-ref", "refs/remotes/origin/main", "main").CombinedOutput(); err != nil {
		t.Fatalf("update-ref: %v\n%s", err, out)
	}
	combos, code, out := runRehearsalEnv(t, dir, bin, env, "--base", "refs/remotes/origin/main", "--suite", "sh check.sh", "--prs")
	var selected bool
	for _, c := range combos {
		if c.Name == "base+#7" {
			selected = true
		}
	}
	if !selected || code != 1 {
		t.Fatalf("full remote base: #7 was not rehearsed (exit %d)\n%s", code, out)
	}
}

// With no pull request that can be rehearsed, the selection says so and is unavailable, so "nothing to rehearse"
// never reads as "integrates cleanly".
func TestRehearseSelectionWithoutRehearsablePullsIsUnavailable(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	env := withPullRequests(t, dir, `[{"number":10,"headRefName":"change","baseRefName":"main","files":[]}]`)
	combos, code, out := runRehearsalEnv(t, dir, bin, env, "--base", "main", "--suite", "sh check.sh", "--prs")
	var selection rehearsedCombination
	for _, c := range combos {
		if c.Name == "pr-selection" {
			selection = c
		}
	}
	if selection.Verdict != "unavailable" || code != 2 {
		t.Fatalf("empty selection = %+v (exit %d), want unavailable and exit 2\n%s", selection, code, out)
	}
}

// A change that is not committed cannot be rehearsed: the worktrees see only commits, so the answer is
// unavailable with the reason, never clean, and exit 2 says nothing was judged.
func TestRehearseRefusesToCallAnUncommittedChangeClean(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)
	if err := os.WriteFile(filepath.Join(dir, "a.conf"), []byte("9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	combos, code, out := runRehearsal(t, dir, bin, "--base", "main", "--suite", "sh check.sh", "--with", "legacy")
	if code != 2 || len(combos) != 2 {
		t.Fatalf("dirty rehearsal = %+v, exit %d, want two unavailable combinations and exit 2\n%s", combos, code, out)
	}
	for _, c := range combos {
		if c.Verdict != "unavailable" || !strings.Contains(c.Detail, "commit") {
			t.Fatalf("%s: verdict %q detail %q, want unavailable naming the uncommitted change", c.Name, c.Verdict, c.Detail)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "a.conf")); string(data) != "9\n" {
		t.Fatalf("rehearsal touched the uncommitted change: %q", data)
	}
}
