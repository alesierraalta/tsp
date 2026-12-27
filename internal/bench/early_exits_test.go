package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func noJudge(t *testing.T) Agent {
	return func(context.Context, string, Key, Options) (AgentResult, error) {
		t.Fatal("a judge was spawned")
		return AgentResult{}, nil
	}
}

func assertNoOracleDir(t *testing.T, run string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(run, "oracle")); !os.IsNotExist(err) {
		t.Fatalf("oracle output written: %v", err)
	}
}

func TestOracleRefusalsNameTheirCause(t *testing.T) {
	for name, tc := range map[string]struct {
		spoil func(t *testing.T, run string, opts *Options)
		want  string
	}{
		"unknown runner": {func(t *testing.T, run string, opts *Options) { opts.Runner = "nope" }, "unknown verifier runner"},
		"fixture gone": {func(t *testing.T, run string, opts *Options) {
			if err := os.RemoveAll(filepath.Join(opts.BenchDir, "cases/demo/fixture")); err != nil {
				t.Fatal(err)
			}
		}, "demo: contract fixture unavailable: "},
		"file without tests": {func(t *testing.T, run string, opts *Options) {
			writeFile(t, filepath.Join(run, "demo/1/ws"), "agent_test.go", "package demo\n")
		}, "demo: cannot identify tests in agent_test.go"},
	} {
		t.Run(name, func(t *testing.T) {
			run, opts := oracleReading(t)
			opts.Agent = noJudge(t)
			tc.spoil(t, run, &opts)
			_, err := VerifyOracle(run, opts)
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			assertNoOracleDir(t, run)
		})
	}
}

func TestOracleKeepsThePreviousReportWhenNoContractCanBeRead(t *testing.T) {
	run, opts := oracleReading(t)
	writeFile(t, filepath.Join(opts.BenchDir, "cases/demo"), KeyFile, "{")
	var log bytes.Buffer
	opts.Agent, opts.Log = noJudge(t), &log
	report, err := VerifyOracle(run, opts)
	want := "no kept run could be judged: 1 kept run(s) without a contract; the previous report is unchanged"
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v", err)
	}
	if report.Unjudged != 1 || len(report.UnjudgedCases) != 1 || report.UnjudgedCases[0] != "demo" {
		t.Fatalf("unjudged = %d %v", report.Unjudged, report.UnjudgedCases)
	}
	if !strings.HasPrefix(log.String(), "verify-oracle: demo: no contract, unjudged: ") {
		t.Fatalf("log = %q", log.String())
	}
	assertNoOracleDir(t, run)
}

func TestOracleDryRunCountsWithoutJudgingOrWriting(t *testing.T) {
	run, opts := oracleReading(t)
	agg, err := readAggregate(run)
	if err != nil {
		t.Fatal(err)
	}
	agg.Cases = append(agg.Cases, Result{Case: "demo", Run: 2, Workspace: filepath.Join(run, "gone")})
	data, err := json.Marshal(agg)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, run, "aggregate.json", string(data))
	var log bytes.Buffer
	opts.Agent, opts.Log, opts.DryRun = noJudge(t), &log, true
	report, err := VerifyOracle(run, opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := log.String(); got != "verify-oracle dry-run: 1 files, 1 kept runs; no agents or artifacts\n" {
		t.Fatalf("log = %q", got)
	}
	if report.Skipped != 1 || report.Runner != RunnerPi || report.PromptDigest == "" || len(report.Files) != 0 {
		t.Fatalf("report = %+v", report)
	}
	assertNoOracleDir(t, run)
}

// runOneNodeCase runs a single fake node case once with the given agent and options.
func runOneNodeCase(t *testing.T, caseDir string, opts Options) Result {
	t.Helper()
	opts.CasesGlob, opts.Runs, opts.BenchDir = caseDir, 1, t.TempDir()
	opts.Out = filepath.Join(t.TempDir(), "results")
	opts.Timeout, opts.SuiteTimeout = time.Minute, time.Minute
	agg, _ := Run(opts)
	if len(agg.Cases) != 1 {
		t.Fatalf("cases = %d, want 1", len(agg.Cases))
	}
	return agg.Cases[0]
}

func TestRunMarksAFixtureThatCannotBeScaffoldedInvalid(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "nofixture")
	if err := os.RemoveAll(filepath.Join(caseDir, FixtureDir)); err != nil {
		t.Fatal(err)
	}
	res := runOneNodeCase(t, caseDir, Options{Agent: noJudge(t)})
	if !res.Invalid || res.InvalidReason == "" || res.Failed {
		t.Fatalf("result = %+v", res)
	}
}

func TestRunFailsWhenTheAgentConfigCannotBeCopied(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "noconfig")
	res := runOneNodeCase(t, caseDir, Options{Agent: noJudge(t), ConfigDir: filepath.Join(t.TempDir(), "absent")})
	if !res.Failed || !strings.HasPrefix(res.FailReason, "agent config could not be copied: ") {
		t.Fatalf("result = %+v", res)
	}
}

func TestRunAnswersWithTheRecordNudgeReply(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCaseNamed(t, t.TempDir(), "nudged")
	agent := func(_ context.Context, ws string, _ Key, opts Options) (AgentResult, error) {
		if opts.Followup == RecordInstruction {
			return AgentResult{Result: "second answer", Turns: 2}, nil
		}
		err := os.WriteFile(filepath.Join(ws, "tests", "b.test.mjs"), []byte("import { test } from 'node:test';\ntest('b', () => {});\n"), 0o644)
		return AgentResult{Result: "first answer", Turns: 3}, err
	}
	res := runOneNodeCase(t, caseDir, Options{Agent: agent, RecordNudge: true})
	note := "record nudge: the plan held no finding after 3 turn(s), so the run was asked once to record what it found"
	if res.FinalMessage != "second answer" || res.Turns != 5 {
		t.Fatalf("final=%q turns=%d", res.FinalMessage, res.Turns)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), note) {
		t.Fatalf("notes = %q", res.Notes)
	}
}

func TestRunScoresTheReviewRunnersWithoutACatchCheck(t *testing.T) {
	requireNodeAndGit(t)
	agent := func(context.Context, string, Key, Options) (AgentResult, error) {
		return AgentResult{Result: "looks fine"}, nil
	}
	for _, runner := range []string{RunnerReview, RunnerGentleReview} {
		t.Run(runner, func(t *testing.T) {
			caseDir := fakeCaseNamed(t, t.TempDir(), "reviewed")
			res := runOneNodeCase(t, caseDir, Options{Agent: agent, Runner: runner})
			if res.Catch.Checked || res.FinalMessage != "looks fine" || res.Total != 1 || res.Detected != 0 {
				t.Fatalf("checked=%v final=%q detected=%d/%d", res.Catch.Checked, res.FinalMessage, res.Detected, res.Total)
			}
			unanswered := strings.HasPrefix(res.FailReason, "the reviewer answered with no findings object: ")
			if unanswered != (runner == RunnerReview) || res.Failed != unanswered {
				t.Fatalf("failed = %v %q", res.Failed, res.FailReason)
			}
			if _, err := os.Stat(res.Workspace); err != nil {
				t.Fatalf("a run with a miss keeps its workspace: %v", err)
			}
		})
	}
}

func TestRunReportsAnEscalationThatCannotFinish(t *testing.T) {
	requireNodeAndGit(t)
	for name, tc := range map[string]struct {
		firstRun func(caseDir string) error
		reason   string
	}{
		"the workspace cannot be reset": {func(caseDir string) error {
			return os.RemoveAll(filepath.Join(caseDir, FixtureDir))
		}, "escalation could not reset the workspace: "},
		"the escalated agent fails": {func(string) error { return nil }, "agent error: boom"},
	} {
		t.Run(name, func(t *testing.T) {
			caseDir := fakeCaseNamed(t, t.TempDir(), "escalated")
			agent := func(_ context.Context, _ string, _ Key, opts Options) (AgentResult, error) {
				if opts.Model == "strong" {
					return AgentResult{}, errors.New("boom")
				}
				return AgentResult{}, tc.firstRun(caseDir)
			}
			res := runOneNodeCase(t, caseDir, Options{Agent: agent, Model: "cheap", EscalateModel: "strong"})
			if !res.Failed || !strings.HasPrefix(res.FailReason, tc.reason) {
				t.Fatalf("result = %+v", res)
			}
			notes := strings.Join(res.Notes, "\n")
			if !strings.Contains(notes, "no new test failed on the unmodified code: escalated to strong") || !strings.Contains(notes, res.FailReason) {
				t.Fatalf("notes = %q", res.Notes)
			}
		})
	}
}
