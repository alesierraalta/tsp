package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanAdmitQuoteHint(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	spec := filepath.Join(dir, "request.txt")
	planPath := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(spec, []byte("Deliver the feature\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, code := runCLI(t, bin, "plan", "init", "--spec", spec, "--path", planPath); code != 0 {
		t.Fatalf("init %d: %s", code, out)
	}
	before, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}

	// S1 & S3: metacharacter inside a word gets a quoting hint and no doubled space.
	out, code := runCLI(t, bin, "plan", "add-evidence", "--path", planPath,
		"--claim", "c", "--executed", "e", "--observed", "o",
		"--admit", "go test ./x -run ^(A|B)$")
	if code != 2 {
		t.Fatalf("S1: exit code = %d, want 2; out = %s", code, out)
	}
	if !strings.Contains(out, "-run '^(A|B)$'") {
		t.Fatalf("S1: expected quoting hint -run '^(A|B)$', got: %s", out)
	}
	if strings.Contains(out, "evidence  admits") || strings.Contains(out, "  ") {
		t.Fatalf("S3: unexpected doubled space in: %s", out)
	}
	after, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("S1: refused input modified plan file")
	}

	// S2: real shell operator gets no quoting hint.
	out, code = runCLI(t, bin, "plan", "add-evidence", "--path", planPath,
		"--claim", "c", "--executed", "e", "--observed", "o",
		"--admit", "echo a | wc")
	if code != 2 {
		t.Fatalf("S2: exit code = %d, want 2; out = %s", code, out)
	}
	if strings.Contains(out, "quote") || strings.Contains(out, "'|'") {
		t.Fatalf("S2: expected no quoting hint for operator pipe, got: %s", out)
	}
	if strings.Contains(out, "evidence  admits") {
		t.Fatalf("S3: unexpected doubled space in: %s", out)
	}
	after, err = os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("S2: refused input modified plan file")
	}

	// S4: quoted form is admitted and recorded.
	out, code = runCLI(t, bin, "plan", "add-evidence", "--path", planPath,
		"--claim", "c", "--executed", "e", "--observed", "o",
		"--admit", "go test ./x -run '^(A|B)$'")
	if code != 0 {
		t.Fatalf("S4: exit code = %d, want 0; out = %s", code, out)
	}
	after, err = os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), `go test ./x -run '^(A\|B)$'`) {
		t.Fatalf("S4: expected recorded row with quoted command in plan, got:\n%s", string(after))
	}
}
