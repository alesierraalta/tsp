package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/rehearse"
)

func TestRehearseS1OptionInjectionAndCompanionValidation(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)

	out, code := runCLIAt(t, dir, bin, "rehearse", "--base", "main", "--with", "--strategy=ours", "--suite", "sh check.sh")
	if code != 2 {
		t.Fatalf("expected exit 2 for option-like --with, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "does not name a commit") && !strings.Contains(out, "must not start with") {
		t.Fatalf("expected companion validation error, got:\n%s", out)
	}

	out, code = runCLIAt(t, dir, bin, "rehearse", "--base", "main", "--prs", "--remote", "-oProxyCommand=false", "--suite", "sh check.sh")
	if code != 2 {
		t.Fatalf("expected exit 2 for option-like --remote, got %d\n%s", code, out)
	}
}

func TestRehearseS2UntrackedFileAndGitStatusFailure(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)

	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runCLIAt(t, dir, bin, "rehearse", "--base", "main", "--suite", "sh check.sh")
	if code != 2 {
		t.Fatalf("expected exit 2 when untracked file exists, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "uncommitted edits") {
		t.Fatalf("expected uncommitted edits message, got:\n%s", out)
	}
}

func TestRehearseS3TruncatedPRListing(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)

	fakeBin := t.TempDir()
	var prs []string
	for i := 1; i <= 101; i++ {
		prs = append(prs, fmt.Sprintf(`{"number":%d,"headRefName":"pr-%d","baseRefName":"other","files":[]}`, i, i))
	}
	ghScript := fmt.Sprintf("#!/bin/sh\necho '[%s]'\n", strings.Join(prs, ","))
	if err := os.WriteFile(filepath.Join(fakeBin, "gh"), []byte(ghScript), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "rehearse", "--base", "main", "--prs", "--json", "--suite", "sh check.sh")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit when gh pr list is truncated, got 0\n%s", out)
	}
	var combos []rehearse.Combination
	if jsonErr := json.Unmarshal(out, &combos); jsonErr != nil {
		t.Fatalf("unmarshal json: %v\n%s", jsonErr, out)
	}
	var found bool
	for _, c := range combos {
		if c.Name == rehearse.SelectionName {
			found = true
			if c.Verdict != rehearse.Unavailable {
				t.Fatalf("expected pr-selection unavailable, got %s: %s", c.Verdict, c.Detail)
			}
			if !strings.Contains(strings.ToLower(c.Detail), "truncat") && !strings.Contains(c.Detail, "100") {
				t.Fatalf("expected truncation detail, got: %s", c.Detail)
			}
		}
	}
	if !found {
		t.Fatalf("missing %s in output: %s", rehearse.SelectionName, out)
	}
}

func TestRehearseS4GHDeadline(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)

	fakeBin := t.TempDir()
	ghScript := "#!/bin/sh\nsleep 10\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "gh"), []byte(ghScript), 0o755); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	cmd := exec.Command(bin, "rehearse", "--base", "main", "--prs", "--timeout", "200ms", "--suite", "sh check.sh")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected non-zero exit when gh times out, got 0\n%s", out)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("gh was not bounded by timeout: took %v", elapsed)
	}
}

func TestRehearseS5InterruptionCleansWorktree(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)

	cmd := exec.Command(bin, "rehearse", "--base", "main", "--suite", "sleep 10")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var seenWorktree bool
	for time.Now().Before(deadline) {
		out, _ := exec.Command("git", "-C", dir, "worktree", "list").CombinedOutput()
		if strings.Contains(string(out), "tsp-rehearse-") {
			seenWorktree = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !seenWorktree {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("never observed tsp-rehearse worktree before timeout")
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	if err == nil {
		t.Fatal("expected non-zero exit after SIGINT")
	}

	out, _ := exec.Command("git", "-C", dir, "worktree", "list").CombinedOutput()
	if strings.Contains(string(out), "tsp-rehearse-") {
		t.Fatalf("worktree still registered after SIGINT:\n%s", out)
	}
}

func TestRehearseS6VerdictCauses(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)

	// 1. Suite killed by --timeout should be unavailable, not suite-failure.
	out, code := runCLIAt(t, dir, bin, "rehearse", "--base", "main", "--timeout", "150ms", "--json", "--suite", "sleep 5")
	if code != 2 {
		t.Fatalf("expected exit 2 for timed-out suite, got %d\n%s", code, out)
	}
	var combos []rehearse.Combination
	if err := json.Unmarshal([]byte(out), &combos); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, out)
	}
	if len(combos) == 0 || combos[0].Verdict != rehearse.Unavailable {
		t.Fatalf("expected unavailable for timed-out suite, got %+v", combos)
	}

	// 2. Empty plan should not print <nil>.
	if err := os.WriteFile(filepath.Join(dir, "empty-plan.md"), []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	exec.Command("git", "-C", dir, "add", "empty-plan.md").Run()
	exec.Command("git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", "empty plan").Run()
	out, code = runCLIAt(t, dir, bin, "rehearse", "--base", "main", "--plan", "empty-plan.md", "--suite", "sh check.sh")
	if code != 2 {
		t.Fatalf("expected exit 2 for empty plan, got %d\n%s", code, out)
	}
	if strings.Contains(out, "<nil>") {
		t.Fatalf("empty plan output must not contain <nil>:\n%s", out)
	}

	// 3. Selection with no rehearsable PRs should say why it is unavailable.
	fakeBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeBin, "gh"), []byte("#!/bin/sh\necho '[]'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "rehearse", "--base", "main", "--prs", "--json", "--suite", "sh check.sh")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"))
	outBytes, _ := cmd.CombinedOutput()
	if err := json.Unmarshal(outBytes, &combos); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, outBytes)
	}
	for _, c := range combos {
		if c.Name == rehearse.SelectionName {
			if c.Verdict != rehearse.Unavailable {
				t.Fatalf("expected unavailable selection, got %s", c.Verdict)
			}
			if !strings.Contains(strings.ToLower(c.Detail), "no ") {
				t.Fatalf("expected explanation for why selection is unavailable, got: %s", c.Detail)
			}
		}
	}
}

func TestRehearseS7HostCommandsOverridden(t *testing.T) {
	bin := buildCLI(t)
	dir, _ := rehearsalRepo(t, bin)

	markerDir := t.TempDir()
	textconvMarker := filepath.Join(markerDir, "textconv-ran")
	textconvScript := filepath.Join(markerDir, "textconv.sh")
	if err := os.WriteFile(textconvScript, []byte("#!/bin/sh\ntouch "+textconvMarker+"\ncat \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	exec.Command("git", "-C", dir, "config", "diff.conf.textconv", textconvScript).Run()

	out, code := runCLIAt(t, dir, bin, "rehearse", "--base", "main", "--suite", "git -C . diff HEAD~1 HEAD -- a.conf")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d\n%s", code, out)
	}
	if _, err := os.Stat(textconvMarker); err == nil {
		t.Fatalf("diff.conf.textconv host command ran during rehearsal")
	}
}
