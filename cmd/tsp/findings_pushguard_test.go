package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindingsPushGuardCLI(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	bin := buildCLI(t)

	run := func(cwd string, args ...string) (string, string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = cwd
		var stdout, stderr strings.Builder
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				t.Fatalf("run %v: %v", args, err)
			}
		}
		return stdout.String(), stderr.String(), code
	}

	gitCmd := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	dir := t.TempDir()
	gitCmd(dir, "init", "-q", "-b", "main")
	gitCmd(dir, "config", "user.email", "test@example.com")
	gitCmd(dir, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/pg\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".tsp.json"), []byte(`{"gate":"always"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package pg\n\nfunc A() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(dir, "add", "-A")
	gitCmd(dir, "commit", "-qm", "base")
	gitCmd(dir, "switch", "-q", "-c", "feat")

	// --help as a git arg after -- exits 0 silently (not intercepted by CLI help).
	if out, errOut, code := run(dir, "findings", "push-guard", "--", "--help"); code != 0 || out != "" || errOut != "" {
		t.Fatalf("push-guard -- --help = (%q, %q, %d), want silent 0", out, errOut, code)
	}
	// Non-push exits 0 silently.
	if out, errOut, code := run(dir, "findings", "push-guard", "--", "commit", "-m", "push"); code != 0 || out != "" || errOut != "" {
		t.Fatalf("push-guard -- commit -m push = (%q, %q, %d), want silent 0", out, errOut, code)
	}

	// Uncovered production change blocks with exit 1 and stderr message.
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package pg\n\nfunc A() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(dir, "add", "-A")
	gitCmd(dir, "commit", "-qm", "change a")

	out, errOut, code := run(dir, "findings", "push-guard", "--", "push", "origin", "feat")
	if code != 1 {
		t.Fatalf("blocked push exit = %d, want 1; stdout=%q stderr=%q", code, out, errOut)
	}
	if out != "" {
		t.Errorf("blocked push should write to stderr only, got stdout=%q", out)
	}
	if !strings.Contains(errOut, "a.go") || !strings.Contains(errOut, "tsp findings record --cwd") {
		t.Errorf("unexpected block stderr:\n%s", errOut)
	}

	// After recording a witness test, push is allowed silently.
	if err := os.WriteFile(filepath.Join(dir, "a_test.go"), []byte("package pg\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(A()) } }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(dir, "add", "-A")
	gitCmd(dir, "commit", "-qm", "test a")
	if recOut, recErr, recCode := run(dir, "findings", "record", "--cwd", dir, "--since", "main", "--suite", "go test ./..."); recCode != 0 {
		t.Fatalf("findings record exit=%d out=%q err=%q", recCode, recOut, recErr)
	}
	if out, errOut, code := run(dir, "findings", "push-guard", "--", "push", "origin", "feat"); code != 0 || out != "" || errOut != "" {
		t.Fatalf("covered push = (%q, %q, %d), want silent 0", out, errOut, code)
	}
}
