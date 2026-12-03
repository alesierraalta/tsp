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
