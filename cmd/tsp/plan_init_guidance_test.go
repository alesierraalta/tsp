package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A repository that keeps one plan per topic declares the last topic's plan. A new topic then finds that plan in the
// way: the refusal names a new --path for the new topic, not only --force, which would replace another topic's plan.
func TestPlanInitOnAnotherTopicsPlanNamesANewPath(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	plans := filepath.Join(dir, "docs", "testing")
	if err := os.MkdirAll(plans, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(plans, "test-plan-pending-items.md")
	if err := os.WriteFile(other, []byte("# Test plan — pending items\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".tpp.json"), []byte(`{ "planPath": "docs/testing/test-plan-pending-items.md" }`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runCLIAt(t, dir, bin, "plan", "init", "--micro")
	if code != 1 || !strings.Contains(out, "--path docs/testing/test-plan-<topic>.md") || !strings.Contains(out, "--force") {
		t.Fatalf("exit %d; want 1 naming a new --path for a new topic beside --force\n%s", code, out)
	}
	if raw, _ := os.ReadFile(other); string(raw) != "# Test plan — pending items\n" {
		t.Fatalf("the other topic's plan changed: %q", raw)
	}
	// The suggested form works.
	if out, code := runCLIAt(t, dir, bin, "plan", "init", "--micro", "--path", "docs/testing/test-plan-quick-entry.md"); code != 0 {
		t.Fatalf("plan init --path for the new topic: exit %d\n%s", code, out)
	}
}

// --spec names a file. A request passed as text is not one, and the refusal says how to pass text instead.
func TestPlanInitSpecGivenAsTextSaysHowToPassText(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	out, code := runCLIAt(t, dir, bin, "plan", "init", "--spec", "quick entry accepts accounting notation")
	if code != 1 || !strings.Contains(out, "--spec -") || !strings.Contains(out, "is not a file") {
		t.Fatalf("exit %d; want 1 saying the value is not a file and how to pipe text with --spec -\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "testing", "test-plan.md")); err == nil {
		t.Fatal("a refused init wrote a plan")
	}
}
