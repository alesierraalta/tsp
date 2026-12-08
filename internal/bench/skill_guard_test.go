package bench

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaudeSkillGuard(t *testing.T) {
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")

	files, err := embeddedSkillFiles(".")
	if err != nil {
		t.Fatal(err)
	}
	otherSkill := ""
	for p := range files {
		name := strings.Split(p, "/")[0]
		if name != "" && name != BenchSkill {
			otherSkill = name
			break
		}
	}
	if otherSkill == "" {
		t.Skip("no other embedded skill besides " + BenchSkill)
	}

	tests := []struct {
		name       string
		configMode string
		transcript string
		wantValid  bool
		wantNote   string
	}{
		{
			name:       "none arm with Skill(test-strategy) tool_use is invalid",
			configMode: ConfigNone,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","verify"]}` + "\n" +
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: test-strategy",
		},
		{
			name:       "none arm with only built-ins in init and no Skill call stays valid",
			configMode: ConfigNone,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","design","verify","debug","code-review","simplify"]}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: true,
		},
		{
			name:       "bench arm calling Skill(test-strategy) stays valid",
			configMode: ConfigBench,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","test-strategy"]}` + "\n" +
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: true,
		},
		{
			name:       "bench arm calling another embedded tsp skill is invalid",
			configMode: ConfigBench,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","test-strategy"]}` + "\n" +
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"` + otherSkill + `"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: " + otherSkill,
		},
		{
			name:       "none arm with bare embedded skill in init is invalid",
			configMode: ConfigNone,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","` + otherSkill + `"]}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: " + otherSkill,
		},
		{
			name:       "bench arm with namespaced anthropic-skills:test-strategy in init is invalid",
			configMode: ConfigBench,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","anthropic-skills:test-strategy"]}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: anthropic-skills:test-strategy",
		},
		{
			name:       "none arm with commands_changed injection ignores builtin and flags embedded",
			configMode: ConfigNone,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research"]}` + "\n" +
				`{"type":"system","subtype":"commands_changed","commands":[{"name":"test-strategy","builtin":true},{"name":"anthropic-skills:test-strategy","builtin":false}]}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: anthropic-skills:test-strategy",
		},
		{
			name:       "inherited configMode bypasses skill guard",
			configMode: ConfigInherited,
			transcript: `{"type":"system","subtype":"init","skills":["anthropic-skills:test-strategy"]}` + "\n" +
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: true,
		},
		{
			name:       "unknown configMode does not bypass skill guard",
			configMode: "unknown-mode",
			transcript: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: test-strategy",
		},
		{
			name:       "malformed sibling block in message.content does not hide Skill block",
			configMode: ConfigNone,
			transcript: `{"type":"assistant","message":{"content":[{"type":"tool_use","input":"not-an-object"},{"type":"tool_use","name":"Skill","input":{"skill":"/test-strategy"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: test-strategy",
		},
		{
			name:       "empty configMode does not bypass skill guard",
			configMode: "",
			transcript: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: test-strategy",
		},
		{
			name:       "bench arm with commands_changed alias anthropic-skills:test-strategy is invalid",
			configMode: ConfigBench,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","test-strategy"]}` + "\n" +
				`{"type":"system","subtype":"commands_changed","commands":[{"name":"test-strategy","aliases":["anthropic-skills:test-strategy"],"builtin":false}]}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: anthropic-skills:test-strategy",
		},
		{
			name:       "bench arm with leading slash and whitespace in init stays valid",
			configMode: ConfigBench,
			transcript: `{"type":"system","subtype":"init","skills":[" /test-strategy "]}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: true,
		},
		{
			name:       "oversized line over 64KiB and final line without trailing newline",
			configMode: ConfigNone,
			transcript: `{"type":"assistant","message":{"content":[{"type":"text","text":"` + strings.Repeat("a", 70*1024) + `"}]}}` + "\n" +
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}`,
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: test-strategy",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "out")
			var logBuf bytes.Buffer
			agg, exitCode := Run(Options{
				BenchDir:     t.TempDir(),
				CasesGlob:    caseDir,
				CaseCache:    t.TempDir(),
				Out:          outDir,
				Log:          &logBuf,
				Runner:       RunnerClaude,
				ConfigMode:   tc.configMode,
				Runs:         1,
				Timeout:      10 * time.Second,
				SuiteTimeout: 10 * time.Second,
				Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
					return AgentResult{
						Result:     "done",
						Transcript: []byte(tc.transcript),
					}, nil
				},
			})
			if len(agg.Cases) != 1 {
				t.Fatalf("got %d cases, want 1 (log: %s)", len(agg.Cases), logBuf.String())
			}
			r := agg.Cases[0]
			if tc.wantValid {
				if r.Invalid {
					t.Fatalf("got Invalid=true (%q), want valid", r.InvalidReason)
				}
				return
			}
			if exitCode == 0 {
				t.Fatalf("got exitCode=0, want non-zero for invalid run")
			}
			if !r.Invalid {
				t.Fatalf("got Invalid=false, want invalid with %q", tc.wantNote)
			}
			if !strings.Contains(r.InvalidReason, tc.wantNote) {
				t.Fatalf("InvalidReason = %q, want %q", r.InvalidReason, tc.wantNote)
			}
			hasNote := false
			for _, n := range r.Notes {
				if strings.Contains(n, tc.wantNote) {
					hasNote = true
					break
				}
			}
			if !hasNote {
				t.Fatalf("Notes = %v, want entry containing %q", r.Notes, tc.wantNote)
			}
		})
	}
}

func TestClaudeArgsDisableSlashCommands(t *testing.T) {
	for _, mode := range []string{ConfigNone, ConfigBench, ConfigProduct, ConfigBenchAll, ConfigInherited, ConfigCustom, ""} {
		args := strings.Join(claudeArgs("prompt", Options{ConfigMode: mode, MaxTurns: 5}), " ")
		hasFlag := strings.Contains(args, "--disable-slash-commands")
		if mode == ConfigNone && !hasFlag {
			t.Fatalf("ConfigNone: expected --disable-slash-commands in %q", args)
		}
		if mode != ConfigNone && hasFlag {
			t.Fatalf("ConfigMode=%q: unexpected --disable-slash-commands in %q", mode, args)
		}
	}
}

func TestClaudeSkillGuardAggregateExclusion(t *testing.T) {
	casesRoot := t.TempDir()
	fakeCaseNamed(t, casesRoot, "case-1")
	fakeCaseNamed(t, casesRoot, "case-2")

	agg, exitCode := Run(Options{
		BenchDir:     t.TempDir(),
		CasesGlob:    filepath.Join(casesRoot, "*"),
		CaseCache:    t.TempDir(),
		Out:          filepath.Join(t.TempDir(), "out"),
		Log:          &bytes.Buffer{},
		Runner:       RunnerClaude,
		ConfigMode:   ConfigNone,
		Runs:         1,
		Timeout:      10 * time.Second,
		SuiteTimeout: 10 * time.Second,
		Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
			if key.ID == "case-1" {
				return AgentResult{
					Result:     "done",
					Transcript: []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n"),
				}, nil
			}
			return AgentResult{
				Result:     "done",
				Transcript: []byte(`{"type":"system","subtype":"init","skills":["deep-research"]}` + "\n"),
			}, nil
		},
	})
	if exitCode == 0 {
		t.Fatalf("got exitCode=0, want non-zero when one case is invalid")
	}
	if agg.Invalid != 1 {
		t.Fatalf("agg.Invalid = %d, want 1", agg.Invalid)
	}
	if agg.Defects != 1 {
		t.Fatalf("agg.Defects = %d, want 1 (denominator should exclude invalid case)", agg.Defects)
	}
}

func TestClaudeSkillGuardRetryAndRound(t *testing.T) {
	t.Run("skill call only in retry attempt 1 stops retrying and marks invalid", func(t *testing.T) {
		caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")
		calls := 0
		agg, exitCode := Run(Options{
			BenchDir:     t.TempDir(),
			CasesGlob:    caseDir,
			CaseCache:    t.TempDir(),
			Out:          filepath.Join(t.TempDir(), "out"),
			Log:          &bytes.Buffer{},
			Runner:       RunnerClaude,
			ConfigMode:   ConfigNone,
			Runs:         1,
			Retries:      1,
			Timeout:      10 * time.Second,
			SuiteTimeout: 10 * time.Second,
			Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
				calls++
				if calls == 1 {
					return AgentResult{
						IsError:    true,
						ErrorText:  "transient error",
						Transcript: []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n"),
					}, nil
				}
				return AgentResult{
					Result:     "done",
					Transcript: []byte(`{"type":"system","subtype":"init","skills":["deep-research"]}` + "\n"),
				}, nil
			},
		})
		if exitCode == 0 {
			t.Fatalf("got exitCode=0, want non-zero")
		}
		if calls != 1 {
			t.Fatalf("got %d calls, want 1 (should stop retrying on skill leak)", calls)
		}
		if len(agg.Cases) != 1 || !agg.Cases[0].Invalid {
			t.Fatalf("expected case to be marked Invalid")
		}
	})

	t.Run("skill call only in round 2 marks invalid", func(t *testing.T) {
		caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")
		calls := 0
		agg, exitCode := Run(Options{
			BenchDir:     t.TempDir(),
			CasesGlob:    caseDir,
			CaseCache:    t.TempDir(),
			Out:          filepath.Join(t.TempDir(), "out"),
			Log:          &bytes.Buffer{},
			Runner:       RunnerClaude,
			ConfigMode:   ConfigNone,
			Runs:         1,
			Rounds:       2,
			Timeout:      10 * time.Second,
			SuiteTimeout: 10 * time.Second,
			Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
				calls++
				if calls == 1 {
					return AgentResult{
						Result:     "done",
						Transcript: []byte(`{"type":"system","subtype":"init","skills":["deep-research"]}` + "\n"),
					}, nil
				}
				return AgentResult{
					Result:     "done",
					Transcript: []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n"),
				}, nil
			},
		})
		if exitCode == 0 {
			t.Fatalf("got exitCode=0, want non-zero")
		}
		if calls != 2 {
			t.Fatalf("got %d calls, want 2", calls)
		}
		if len(agg.Cases) != 1 || !agg.Cases[0].Invalid {
			t.Fatalf("expected case to be marked Invalid")
		}
	})
}

func TestClaudeSkillGuardSessions(t *testing.T) {
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")
	outDir := filepath.Join(t.TempDir(), "out")
	calls := 0
	agg, exitCode := Run(Options{
		BenchDir:     t.TempDir(),
		CasesGlob:    caseDir,
		CaseCache:    t.TempDir(),
		Out:          outDir,
		Log:          &bytes.Buffer{},
		Runner:       RunnerClaude,
		ConfigMode:   ConfigNone,
		Runs:         1,
		Sessions:     2,
		Timeout:      10 * time.Second,
		SuiteTimeout: 10 * time.Second,
		Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
			calls++
			if calls == 1 {
				return AgentResult{
					Result:     "done",
					Transcript: []byte(`{"type":"system","subtype":"init","skills":["deep-research"]}` + "\n"),
				}, nil
			}
			return AgentResult{
				Result:     "done",
				Transcript: []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n"),
			}, nil
		},
	})
	if exitCode == 0 {
		t.Fatalf("got exitCode=0, want non-zero")
	}
	if len(agg.Cases) != 1 || !agg.Cases[0].Invalid {
		t.Fatalf("expected case to be marked Invalid")
	}
	raw, err := os.ReadFile(filepath.Join(outDir, "case-1", "1", "result.json"))
	if err != nil {
		t.Fatalf("read result.json: %v", err)
	}
	var disk Result
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatalf("unmarshal result.json: %v", err)
	}
	if !disk.Invalid {
		t.Fatalf("result.json Invalid=false, want true")
	}
	if disk.Found != 0 || disk.Caught != 0 {
		t.Fatalf("result.json scored Found=%d Caught=%d on invalid session run, want 0/0", disk.Found, disk.Caught)
	}
}

func TestClaudeSkillGuardNudgeEscalateAndFixLoop(t *testing.T) {
	t.Run("record nudge skill leak marks invalid", func(t *testing.T) {
		caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")
		calls := 0
		agg, exitCode := Run(Options{
			BenchDir:     t.TempDir(),
			CasesGlob:    caseDir,
			CaseCache:    t.TempDir(),
			Out:          filepath.Join(t.TempDir(), "out"),
			Log:          &bytes.Buffer{},
			Runner:       RunnerClaude,
			ConfigMode:   ConfigNone,
			Runs:         1,
			RecordNudge:  true,
			Timeout:      10 * time.Second,
			SuiteTimeout: 10 * time.Second,
			Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
				calls++
				if calls == 1 {
					_ = os.WriteFile(filepath.Join(ws, "b_test.go"), []byte("package a\nimport \"testing\"\nfunc TestB(t *testing.T) {}\n"), 0o644)
					return AgentResult{
						Result:     "done",
						Transcript: []byte(`{"type":"system","subtype":"init","skills":["deep-research"]}` + "\n"),
					}, nil
				}
				return AgentResult{
					Result:     "done",
					Transcript: []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n"),
				}, nil
			},
		})
		if calls != 2 {
			t.Fatalf("got %d agent calls, want 2 (escalation must run)", calls)
		}
		if exitCode == 0 || len(agg.Cases) != 1 || !agg.Cases[0].Invalid {
			t.Fatalf("expected invalid run on record nudge skill leak (exitCode=%d, cases=%d)", exitCode, len(agg.Cases))
		}
	})

	t.Run("escalate model skill leak marks invalid", func(t *testing.T) {
		caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")
		calls := 0
		agg, exitCode := Run(Options{
			BenchDir:      t.TempDir(),
			CasesGlob:     caseDir,
			CaseCache:     t.TempDir(),
			Out:           filepath.Join(t.TempDir(), "out"),
			Log:           &bytes.Buffer{},
			Runner:        RunnerClaude,
			ConfigMode:    ConfigNone,
			Runs:          1,
			EscalateModel: "opus",
			Timeout:       10 * time.Second,
			SuiteTimeout:  10 * time.Second,
			Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
				calls++
				if calls == 1 {
					return AgentResult{
						Result:     "done",
						Transcript: []byte(`{"type":"system","subtype":"init","skills":["deep-research"]}` + "\n"),
					}, nil
				}
				return AgentResult{
					Result:     "done",
					Transcript: []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n"),
				}, nil
			},
		})
		if calls != 2 {
			t.Fatalf("got %d agent calls, want 2 (escalation must run)", calls)
		}
		if exitCode == 0 || len(agg.Cases) != 1 || !agg.Cases[0].Invalid {
			t.Fatalf("expected invalid run on escalate model skill leak (exitCode=%d, cases=%d)", exitCode, len(agg.Cases))
		}
	})

	t.Run("fixloop skill leak marks fix step failed/invalid", func(t *testing.T) {
		caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")
		ws := filepath.Join(t.TempDir(), "ws")
		if _, err := Scaffold(caseDir, ws, Key{}, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "witness_test.go"), []byte("package p\nimport \"testing\"\nfunc TestWitness(t *testing.T) { t.Fatal(\"witness\") }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		loop := runFixLoop(caseDir, ws, Key{ID: "case-1"}, Options{}, Options{
			Runner:       RunnerClaude,
			ConfigMode:   ConfigNone,
			Timeout:      10 * time.Second,
			SuiteTimeout: 10 * time.Second,
			Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
				return AgentResult{
					Result:     "done",
					Transcript: []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n"),
				}, nil
			},
		})
		if !strings.Contains(loop.Fix.Reason, "loaded skill not given to this arm: test-strategy") {
			t.Fatalf("loop.Fix.Reason = %q, want skill leak reason", loop.Fix.Reason)
		}
	})
}

func TestVerifyOracleClaudeConfigInherited(t *testing.T) {
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")
	ws := filepath.Join(t.TempDir(), "ws")
	if _, err := Scaffold(caseDir, ws, Key{}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "a_test.go"), []byte("package a\nimport \"testing\"\nfunc TestX(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := oracleJudge(ws, "a_test.go", "contract", []string{"TestX"}, Options{
		Runner:  RunnerClaude,
		Timeout: 10 * time.Second,
		Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
			return AgentResult{
				Result:     `{"TestX":{"verdict":"pass","reason":"ok"}}`,
				Transcript: []byte(`{"type":"system","subtype":"init","skills":["anthropic-skills:test-strategy"]}` + "\n"),
			}, nil
		},
	}, false)
	if err != nil {
		t.Fatalf("oracleJudge with RunnerClaude and synced skill failed: %v", err)
	}
}

func TestRealBenchTranscriptStillPasses(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	p := filepath.Join(home, ".cache", "tsp-full", "results-hk-core7", "f01-renewal-calendar", "1", "transcript-1.jsonl.gz")
	f, err := os.Open(p)
	if err != nil {
		t.Skipf("real transcript not present: %v", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	data, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	if got := unexpectedClaudeSkill(data, ConfigBench); got != "" {
		t.Fatalf("unexpectedClaudeSkill on real bench transcript = %q, want empty", got)
	}
}
