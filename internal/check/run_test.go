package check

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRunFailsClosedWhenGitNamesNoRepositoryRoot(t *testing.T) {
	repo := &fakeRepo{}
	d := repo.deps()
	d.Git = func(string, ...string) (string, error) { return "", nil }
	got := Run("/repo", d)
	want := "git could not read this repository: git rev-parse --show-toplevel returned no repository root"
	if got.Exit != 2 || got.ReasonCode != ReasonError || got.Text != want {
		t.Fatalf("got exit %d, reason %q, text %q", got.Exit, got.ReasonCode, got.Text)
	}
}

// A named plan path skips the declaration when the plan is located, so the gate is what reads it.
func TestRunRefusesAnUnreadableGateDeclarationBesideANamedPlan(t *testing.T) {
	repo := &fakeRepo{root: "/repo", status: porcelain(" M src/app.go"), config: "{nope"}
	d := repo.deps()
	d.PlanPath = "p.md"
	got := Run("/repo", d)
	if got.Exit != 2 || got.ReasonCode != ReasonError || !strings.HasPrefix(got.Text, "the plan declaration could not be read: ") {
		t.Fatalf("got exit %d, reason %q, text %q", got.Exit, got.ReasonCode, got.Text)
	}
}

func TestRunReportsAWaiverItCannotWriteAtEveryGateLevel(t *testing.T) {
	for _, config := range []string{"", `{"gate":"always"}`, `{"gate":"never"}`} {
		root := filepath.Join(t.TempDir(), "gone")
		repo := &fakeRepo{root: root, status: porcelain(" M src/app.go"), planErr: true, config: config}
		d := repo.deps()
		d.Waive = "generated"
		got := Run(root, d)
		head := "1 production source file(s) changed: src/app.go\nthe waiver could not be recorded: "
		if got.Exit != 2 || got.ReasonCode != ReasonError || got.Waiver || !strings.HasPrefix(got.Text, head) {
			t.Errorf("config %q: got exit %d, reason %q, waiver %v, text %q", config, got.Exit, got.ReasonCode, got.Waiver, got.Text)
		}
	}
}

// With a plan on disk a waiver is refused for the tree, but a commit range still records one.
func TestRunRecordsARangeWaiverEvenWithAPlan(t *testing.T) {
	root := t.TempDir()
	repo := &fakeRepo{root: root, plan: owing, diffOut: "src/app.go\x00"}
	d := repo.deps()
	d.Base, d.Waive = "main", "only a rename"
	got := Run(root, d)
	head := "base main: 1 production source file(s) changed: src/app.go\nrecorded in " + WaiverName + ": only a rename\n"
	if got.Exit != 0 || got.ReasonCode != ReasonWaived || !got.Waiver || !strings.HasPrefix(got.Text, head) {
		t.Fatalf("got exit %d, reason %q, waiver %v, text %q", got.Exit, got.ReasonCode, got.Waiver, got.Text)
	}
	if repo.judged != 0 {
		t.Fatalf("a waived range ran the red check %d time(s)", repo.judged)
	}
}
