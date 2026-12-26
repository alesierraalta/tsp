package bench

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScoringKeepsTheRecordNudgeFlags(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "nudged")
	agent := func(_ context.Context, ws string, _ Key, opts Options) (AgentResult, error) {
		if opts.Followup == RecordInstruction {
			writeFile(t, ws, PlanPath, "# Plan\n\n## Findings\n\n| Id | Finding (path:line, one line) | Status |\n|---|---|---|\n| F1 | src/a.mjs:1 wrong | open |\n")
			return AgentResult{}, nil
		}
		writeFile(t, ws, "tests/b.test.mjs", "import { test } from 'node:test';\ntest('b', () => {});\n")
		return AgentResult{}, nil
	}
	out := filepath.Join(t.TempDir(), "results")
	agg, _ := Run(Options{CasesGlob: caseDir, Runs: 1, BenchDir: t.TempDir(), Out: out, Keep: true,
		Timeout: time.Minute, SuiteTimeout: time.Minute, RecordNudge: true, Agent: agent})
	if len(agg.Cases) != 1 {
		t.Fatalf("cases = %d, want 1", len(agg.Cases))
	}
	if got := agg.Cases[0]; !got.RecordNudgeAsked || !got.RecordedAfterNudge {
		t.Errorf("run: asked=%v recorded=%v, want both true", got.RecordNudgeAsked, got.RecordedAfterNudge)
	}

	// A rescore is held to the reading's own flags, whatever the run above wrote.
	agg.Cases[0].RecordNudgeAsked, agg.Cases[0].RecordedAfterNudge = true, true
	if err := writeJSON(filepath.Join(out, "aggregate.json"), agg); err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"with the workspace", "from the kept plan"} {
		if kept == "from the kept plan" {
			ws := agg.Cases[0].Workspace
			if err := os.Rename(ws, ws+".gone"); err != nil {
				t.Fatal(err)
			}
		}
		again, err := Rescore(out, func(string) (string, error) { return caseDir, nil }, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if got := again.Cases[0]; !got.RecordNudgeAsked || !got.RecordedAfterNudge {
			t.Errorf("rescore %s: asked=%v recorded=%v, want both true", kept, got.RecordNudgeAsked, got.RecordedAfterNudge)
		}
	}
}
