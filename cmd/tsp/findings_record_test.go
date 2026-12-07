package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindingsRecordSinceMultiCommitRound(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	bin := buildCLI(t)
	dir := t.TempDir()

	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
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

	git("init")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test")

	write("go.mod", "module example.com/multi\n\ngo 1.21\n")
	write("add.go", "package multi\n\nfunc Add(a, b int) int { return a - b }\n")
	git("add", ".")
	git("commit", "-m", "base")
	base := git("rev-parse", "HEAD")

	// Side branch commit (not an ancestor of main/HEAD).
	git("checkout", "-b", "side")
	write("side.txt", "side\n")
	git("add", "side.txt")
	git("commit", "-m", "side commit")
	sideCommit := git("rev-parse", "HEAD")

	// Back to main branch and land 3 reviewable commits.
	git("checkout", "-")
	write("add.go", "package multi\n\nfunc Add(a, b int) int { return a + b }\n")
	write("add_test.go", "package multi\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Fatal(\"want 5\")\n\t}\n}\n")
	git("add", "add.go", "add_test.go")
	git("commit", "-m", "fix and witness")

	write("README.md", "# multi\n")
	git("add", "README.md")
	git("commit", "-m", "docs")

	write("notes.txt", "notes\n")
	git("add", "notes.txt")
	git("commit", "-m", "notes")
	tip := git("rev-parse", "HEAD")

	run := func(args ...string) (int, string, string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), stdout.String(), stderr.String()
		}
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return 0, stdout.String(), stderr.String()
	}

	// 1. Multi-commit range --since <base> records ONE round with exact base and tip.
	code, out, errOut := run("findings", "record", "--cwd", dir, "--since", base)
	if code != 0 || errOut != "" || !strings.Contains(out, "F1") || !strings.Contains(out, "TestAdd") {
		t.Fatalf("record multi-commit: exit=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// Inspect the stored registry to verify exact base, tip, and 1 round.
	var regFiles []string
	if err := filepath.WalkDir(os.Getenv("TSP_HOME"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".json") {
			regFiles = append(regFiles, p)
		}
		return nil
	}); err != nil || len(regFiles) != 1 {
		t.Fatalf("expected 1 registry file, got %v (err=%v)", regFiles, err)
	}
	regPath := regFiles[0]
	rawBefore, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	var reg struct {
		Loop struct {
			Rounds []struct {
				Base string `json:"base"`
				End  string `json:"end"`
			} `json:"rounds"`
		} `json:"loop"`
	}
	if err := json.Unmarshal(rawBefore, &reg); err != nil {
		t.Fatal(err)
	}
	if len(reg.Loop.Rounds) != 1 {
		t.Fatalf("expected 1 round, got %d: %s", len(reg.Loop.Rounds), rawBefore)
	}
	if reg.Loop.Rounds[0].Base != base || reg.Loop.Rounds[0].End != tip {
		t.Fatalf("round base/end mismatch: got (%s, %s), want (%s, %s)",
			reg.Loop.Rounds[0].Base, reg.Loop.Rounds[0].End, base, tip)
	}

	// 2. Rejected inputs leave the record unchanged with a clear error.
	cases := []struct {
		name    string
		since   string
		wantErr string
	}{
		{"unknown base", "nonexistent-rev", "is not a commit"},
		{"not an ancestor", sideCommit, "is not an ancestor of HEAD"},
		{"empty range", tip, "has no commits before HEAD"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := run("findings", "record", "--cwd", dir, "--since", tc.since)
			if code != 2 || errOut != "" || !strings.Contains(out, tc.wantErr) {
				t.Fatalf("rejected %s: exit=%d stdout=%q stderr=%q (want %q)", tc.name, code, out, errOut, tc.wantErr)
			}
			rawAfter, err := os.ReadFile(regPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(rawAfter) != string(rawBefore) {
				t.Fatalf("registry changed on rejected input %s:\nbefore: %s\nafter: %s", tc.name, rawBefore, rawAfter)
			}
		})
	}
}
