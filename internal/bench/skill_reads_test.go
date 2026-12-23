package bench

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSkillReadsFromTranscripts(t *testing.T) {
	piScope := newSkillScope("/tmp/ws", "/tmp/cfg/.pi-agent-config/skills", "/tmp/cfg/skills")
	claudeScope := newSkillScope("/tmp/ws", "/home/u/.claude/skills", "/tmp/cfg/skills")
	codexScope := newSkillScope("/tmp/ws", "/tmp/cfg/skills")
	agyScope := newSkillScope("/tmp/ws", "/tmp/home/.gemini/config/skills", "/tmp/cfg/skills")

	t.Run("read tool across runners", func(t *testing.T) {
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"read","arguments":{"path":"/tmp/cfg/.pi-agent-config/skills/test-strategy/SKILL.md"}},{"type":"toolCall","id":"c2","name":"read","arguments":{"path":"/tmp/cfg/skills/llm-redteam/references/garak-probes.md"}}]}}`,
			`{"type":"turn_end"}`,
		}, "\n")
		if got, want := parsePiStream(strings.NewReader(pi), piScope).SkillReads, []string{"llm-redteam/references/garak-probes.md", "test-strategy/SKILL.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("pi SkillReads = %#v, want %#v", got, want)
		}

		claude := strings.Join([]string{
			`{"type":"system","subtype":"init","session_id":"c1"}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/home/u/.claude/skills/test-strategy/SKILL.md"}}]}}`,
			`{"type":"result","subtype":"success","result":"ok","num_turns":1}`,
		}, "\n")
		if got, want := parseStream(strings.NewReader(claude), claudeScope).SkillReads, []string{"test-strategy/SKILL.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("claude SkillReads = %#v, want %#v", got, want)
		}

		agy := strings.Join([]string{
			`{"event":"init","conversation_id":"a1"}`,
			`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"view_file","args":{"AbsolutePath":"/tmp/home/.gemini/config/skills/test-strategy/SKILL.md"}}}`,
			`{"event":"result","result":{"status":"SUCCESS","response":"ok"}}`,
		}, "\n")
		if got, want := parseAgyStream(strings.NewReader(agy), agyScope).SkillReads, []string{"test-strategy/SKILL.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("agy SkillReads = %#v, want %#v", got, want)
		}
	})

	t.Run("shell command with several files", func(t *testing.T) {
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"cat /tmp/cfg/skills/test-strategy/SKILL.md '/tmp/cfg/skills/llm-redteam/references/garak-probes.md'; ls /tmp/cfg/skills/no-excess-tests"}}]}}`,
		}, "\n")
		if got, want := parsePiStream(strings.NewReader(pi), piScope).SkillReads, []string{"llm-redteam/references/garak-probes.md", "test-strategy/SKILL.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("pi bash SkillReads = %#v, want %#v", got, want)
		}

		claude := strings.Join([]string{
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"sed -n '1,20p' \"/tmp/cfg/skills/test-strategy/references/change-impact.md\" && head -n 5 /tmp/cfg/skills/no-excess-tests/SKILL.md"}}]}}`,
			`{"type":"result","subtype":"success","result":"ok"}`,
		}, "\n")
		if got, want := parseStream(strings.NewReader(claude), claudeScope).SkillReads, []string{"no-excess-tests/SKILL.md", "test-strategy/references/change-impact.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("claude bash SkillReads = %#v, want %#v", got, want)
		}

		codex := strings.Join([]string{
			`{"type":"thread.started","thread_id":"t1"}`,
			`{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"cat /tmp/cfg/skills/test-strategy/SKILL.md /tmp/cfg/skills/no-excess-tests/SKILL.md"}}`,
			`{"type":"turn.completed"}`,
		}, "\n")
		if got, want := parseCodexStream(strings.NewReader(codex), codexScope).SkillReads, []string{"no-excess-tests/SKILL.md", "test-strategy/SKILL.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("codex SkillReads = %#v, want %#v", got, want)
		}

		agy := strings.Join([]string{
			`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"run_command","args":{"CommandLine":"cat /tmp/cfg/skills/a/SKILL.md /tmp/cfg/skills/b/ref.md"}}}`,
			`{"event":"result","result":{"status":"SUCCESS","response":"ok"}}`,
		}, "\n")
		if got, want := parseAgyStream(strings.NewReader(agy), agyScope).SkillReads, []string{"a/SKILL.md", "b/ref.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("agy CommandLine SkillReads = %#v, want %#v", got, want)
		}
	})

	t.Run("path present only in prompt, listing, or tool output is not counted", func(t *testing.T) {
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_start","message":{"role":"system","sections":{"skills":"<location>/tmp/cfg/skills/test-strategy/SKILL.md</location>"}}}`,
			`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"read /tmp/cfg/skills/llm-redteam/SKILL.md"}]}}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"/tmp/cfg/skills/no-excess-tests/SKILL.md"},{"type":"toolCall","id":"c1","name":"read","arguments":{"path":"src/app.go"}}]}}`,
			`{"type":"message_end","message":{"role":"toolResult","content":[{"type":"text","text":"error: /tmp/cfg/skills/test-strategy/SKILL.md mentioned in output"}]}}`,
			`{"type":"tool_execution_end","toolCallId":"c1","toolName":"read","result":{"content":[{"type":"text","text":"/tmp/cfg/skills/test-strategy/SKILL.md"}]}}`,
			`{"type":"turn_end"}`,
		}, "\n")
		got := parsePiStream(strings.NewReader(pi), piScope).SkillReads
		if got == nil || len(got) != 0 {
			t.Fatalf("pi SkillReads = %#v, want non-nil empty slice (recorded, opened nothing)", got)
		}

		claude := strings.Join([]string{
			`{"type":"system","subtype":"init","skills":["test-strategy","llm-redteam"]}`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"/tmp/cfg/skills/test-strategy/SKILL.md"},{"type":"tool_use","name":"Read","input":{"file_path":"README.md"}}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","content":"/tmp/cfg/skills/test-strategy/SKILL.md"}]}}`,
			`{"type":"result","subtype":"success","result":"/tmp/cfg/skills/test-strategy/SKILL.md"}`,
		}, "\n")
		got = parseStream(strings.NewReader(claude), claudeScope).SkillReads
		if got == nil || len(got) != 0 {
			t.Fatalf("claude SkillReads = %#v, want non-nil empty slice", got)
		}

		codex := strings.Join([]string{
			`{"type":"thread.started","thread_id":"t1"}`,
			`{"type":"item.completed","item":{"id":"i1","type":"reasoning","text":"/tmp/cfg/skills/test-strategy/SKILL.md"}}`,
			`{"type":"item.completed","item":{"id":"i2","type":"command_execution","command":"cat README.md","aggregated_output":"/tmp/cfg/skills/test-strategy/SKILL.md"}}`,
			`{"type":"item.completed","item":{"id":"i3","type":"agent_message","text":"/tmp/cfg/skills/test-strategy/SKILL.md"}}`,
			`{"type":"turn.completed"}`,
		}, "\n")
		got = parseCodexStream(strings.NewReader(codex), codexScope).SkillReads
		if got == nil || len(got) != 0 {
			t.Fatalf("codex SkillReads = %#v, want non-nil empty slice", got)
		}

		agy := strings.Join([]string{
			`{"event":"step_update","step_update":{"state":"DONE","step_type":"thought","text":"/tmp/cfg/skills/test-strategy/SKILL.md"}}`,
			`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"run_command","args":{"CommandLine":"cat README.md"},"output":"/tmp/cfg/skills/test-strategy/SKILL.md"}}`,
			`{"event":"result","result":{"status":"SUCCESS","response":"/tmp/cfg/skills/test-strategy/SKILL.md"}}`,
		}, "\n")
		got = parseAgyStream(strings.NewReader(agy), agyScope).SkillReads
		if got == nil || len(got) != 0 {
			t.Fatalf("agy SkillReads = %#v, want non-nil empty slice", got)
		}
	})

	t.Run("repeated reads and streaming deltas counted once without rebuilding deltas", func(t *testing.T) {
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_start","contentIndex":0,"id":"c1","toolName":"read"}}`,
			`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_delta","contentIndex":0,"delta":"{\"path\":\"/tmp/cfg/skills/only-delta/SKILL.md\"}"}}`,
			`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_start","contentIndex":1,"id":"c2","toolName":"read"}}`,
			`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_delta","contentIndex":1,"delta":"{\"path\":\"/tmp/cfg/skills/test-strategy/SKILL.md\"}"}}`,
			`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_end","contentIndex":1,"toolCall":{"type":"toolCall","id":"c2","name":"read","arguments":{"path":"/tmp/cfg/skills/test-strategy/SKILL.md"}}}}`,
			`{"type":"tool_execution_start","toolCallId":"c2","toolName":"read","args":{"path":"/tmp/cfg/skills/test-strategy/SKILL.md"}}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c2","name":"read","arguments":{"path":"/tmp/cfg/skills/test-strategy/SKILL.md"}}]}}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c3","name":"bash","arguments":{"command":"cat /tmp/cfg/skills/test-strategy/SKILL.md /tmp/cfg/skills/test-strategy/SKILL.md"}}]}}`,
		}, "\n")
		got := parsePiStream(strings.NewReader(pi), piScope).SkillReads
		want := []string{"test-strategy/SKILL.md"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SkillReads = %#v, want %#v (counted once, deltas ignored)", got, want)
		}
	})

	t.Run("unparseable or foreign transcript is not recorded", func(t *testing.T) {
		for name, parse := range map[string]func(string) []string{
			"pi":     func(s string) []string { return parsePiStream(strings.NewReader(s), piScope).SkillReads },
			"claude": func(s string) []string { return parseStream(strings.NewReader(s), claudeScope).SkillReads },
			"codex":  func(s string) []string { return parseCodexStream(strings.NewReader(s), codexScope).SkillReads },
			"agy":    func(s string) []string { return parseAgyStream(strings.NewReader(s), agyScope).SkillReads },
		} {
			for kind, input := range map[string]string{
				"empty":          "",
				"garbage":        "not json\n{broken",
				"opencode-style": `{"type":"step_start","part":{"tool":"read","path":"/tmp/cfg/skills/test-strategy/SKILL.md"}}`,
			} {
				if got := parse(input); got != nil {
					t.Fatalf("%s/%s: SkillReads = %#v, want nil (not recorded)", name, kind, got)
				}
			}
		}
	})

	t.Run("nested shell and python commands and quoted spaces", func(t *testing.T) {
		spacedRoot := "/tmp/my cfg/skills"
		scope := newSkillScope("/tmp/ws", spacedRoot, "/tmp/cfg/skills")
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[` +
				`{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"cat '/tmp/my cfg/skills/a/SKILL.md'"}},` +
				`{"type":"toolCall","id":"c2","name":"bash","arguments":{"command":"python -c 'open(\"/tmp/my cfg/skills/b/SKILL.md\").read()'"}},` +
				`{"type":"toolCall","id":"c3","name":"bash","arguments":{"command":"sh -c 'cat /tmp/cfg/skills/c/SKILL.md'"}}` +
				`]}}`,
		}, "\n")
		got := parsePiStream(strings.NewReader(pi), scope).SkillReads
		want := []string{"a/SKILL.md", "b/SKILL.md", "c/SKILL.md"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SkillReads = %#v, want %#v", got, want)
		}
	})
}

func TestSkillReadsJSONDistinctionAndLegacyCompat(t *testing.T) {
	notRecorded, err := json.Marshal(Result{Case: "c1", Run: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(notRecorded), `"skill_reads":null`) {
		t.Fatalf("nil SkillReads JSON = %s, want skill_reads:null", notRecorded)
	}

	recordedEmpty, err := json.Marshal(Result{Case: "c1", Run: 1, SkillReads: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(recordedEmpty), `"skill_reads":[]`) {
		t.Fatalf("empty SkillReads JSON = %s, want skill_reads:[]", recordedEmpty)
	}

	legacyJSON := `{"case":"c1","run":1,"total":1,"found":1,"recall":1,"plan_found":true,"plan_format":"table"}`
	var loaded Result
	if err := json.Unmarshal([]byte(legacyJSON), &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.SkillReads != nil {
		t.Fatalf("legacy Result SkillReads = %#v, want nil (not recorded)", loaded.SkillReads)
	}

	legacyAggJSON := `{"ts":"t0","model":"m","cases":[` + legacyJSON + `]}`
	var loadedAgg Aggregate
	if err := json.Unmarshal([]byte(legacyAggJSON), &loadedAgg); err != nil {
		t.Fatal(err)
	}
	if loadedAgg.SkillReads != nil || loadedAgg.SkillReadsRecorded != 0 {
		t.Fatalf("legacy Aggregate SkillReads = %#v, recorded = %d, want nil and 0", loadedAgg.SkillReads, loadedAgg.SkillReadsRecorded)
	}
}

func skillReadsSummarySection(summary string) string {
	const heading = "## Skill reads"
	start := strings.Index(summary, heading)
	if start < 0 {
		return ""
	}
	section := summary[start:]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	return section
}

func TestSkillReadsAggregateAndSummary(t *testing.T) {
	t.Run("not recorded", func(t *testing.T) {
		agg := Aggregate{Cases: []Result{{Case: "c1", Run: 1, Total: 1, PlanFound: true}}}
		finalizeAggregate(&agg)
		if agg.SkillReads != nil || agg.SkillReadsRecorded != 0 {
			t.Fatalf("SkillReads = %#v, recorded = %d, want nil and 0", agg.SkillReads, agg.SkillReadsRecorded)
		}
		raw, err := json.Marshal(agg)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"skill_reads":null`) || !strings.Contains(string(raw), `"skill_reads_recorded":0`) {
			t.Fatalf("aggregate JSON = %s", raw)
		}
		section := skillReadsSummarySection(Summary(agg))
		if !strings.Contains(section, "not recorded") {
			t.Fatalf("skill reads summary missing not recorded:\n%s", section)
		}
	})

	t.Run("recorded opened nothing", func(t *testing.T) {
		agg := Aggregate{Cases: []Result{
			{Case: "c1", Run: 1, Total: 1, PlanFound: true, SkillReads: []string{}},
			{Case: "c1", Run: 2, Total: 1, PlanFound: true, SkillReads: []string{}},
		}}
		finalizeAggregate(&agg)
		if agg.SkillReads == nil || len(agg.SkillReads) != 0 || agg.SkillReadsRecorded != 2 {
			t.Fatalf("SkillReads = %#v, recorded = %d, want non-nil empty map and 2", agg.SkillReads, agg.SkillReadsRecorded)
		}
		raw, err := json.Marshal(agg)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"skill_reads":{}`) || !strings.Contains(string(raw), `"skill_reads_recorded":2`) {
			t.Fatalf("aggregate JSON = %s", raw)
		}
		section := skillReadsSummarySection(Summary(agg))
		if !strings.Contains(section, "2/2") || strings.Contains(section, "not recorded") {
			t.Fatalf("skill reads summary should distinguish recorded-empty from not-recorded:\n%s", section)
		}
	})

	t.Run("recorded files with partial denominator and planless summary", func(t *testing.T) {
		agg := Aggregate{Cases: []Result{
			{Case: "c1", Run: 1, Total: 1, SkillReads: []string{"no-excess-tests/SKILL.md", "test-strategy/SKILL.md"}},
			{Case: "c1", Run: 2, Total: 1, SkillReads: []string{"test-strategy/SKILL.md"}},
			{Case: "c1", Run: 3, Total: 1, SkillReads: nil},
		}}
		finalizeAggregate(&agg)
		if agg.SkillReadsRecorded != 2 {
			t.Fatalf("SkillReadsRecorded = %d, want 2", agg.SkillReadsRecorded)
		}
		want := map[string]int{"test-strategy/SKILL.md": 2, "no-excess-tests/SKILL.md": 1}
		if !reflect.DeepEqual(agg.SkillReads, want) {
			t.Fatalf("SkillReads = %#v, want %#v", agg.SkillReads, want)
		}
		section := skillReadsSummarySection(Summary(agg))
		for _, sub := range []string{"2/3", "test-strategy/SKILL.md", "2/2", "no-excess-tests/SKILL.md", "1/2"} {
			if !strings.Contains(section, sub) {
				t.Fatalf("planless skill reads summary missing %q:\n%s", sub, section)
			}
		}
	})
}

func TestSkillReadsRescorePreservesField(t *testing.T) {
	if testing.Short() {
		t.Skip("runs sh")
	}
	caseDir, key := shellCase(t)
	caseName := filepath.Base(caseDir)
	key.Language = "node"
	for i := range key.Defects {
		key.Defects[i].Keywords = []string{key.Defects[i].ID}
	}
	if err := writeJSON(filepath.Join(caseDir, KeyFile), key); err != nil {
		t.Fatal(err)
	}
	results := t.TempDir()
	for run := 1; run <= 2; run++ {
		dir := filepath.Join(results, caseName, string(rune('0'+run)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "test-plan.md"), []byte(plan("", "")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	aggJSON := `{"ts":"t0","model":"m","runs":2,"cases":[` +
		`{"case":` + `"` + caseName + `"` + `,"run":1,"total":2,"skill_reads":["test-strategy/SKILL.md"]},` +
		`{"case":` + `"` + caseName + `"` + `,"run":2,"total":2}` +
		`]}`
	if err := os.WriteFile(filepath.Join(results, "aggregate.json"), []byte(aggJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Rescore(results, func(name string) (string, error) { return caseDir, nil }, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Cases[0].SkillReads, []string{"test-strategy/SKILL.md"}) {
		t.Fatalf("rescored run 1 SkillReads = %#v, want [test-strategy/SKILL.md]", got.Cases[0].SkillReads)
	}
	if got.Cases[1].SkillReads != nil {
		t.Fatalf("rescored legacy run 2 SkillReads = %#v, want nil", got.Cases[1].SkillReads)
	}
	if got.SkillReadsRecorded != 1 || got.SkillReads["test-strategy/SKILL.md"] != 1 {
		t.Fatalf("rescored aggregate SkillReads = %#v, recorded = %d", got.SkillReads, got.SkillReadsRecorded)
	}
}

func TestSkillReadsRunAccumulatesAcrossAttempts(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCase(t)
	attempt := 0
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		attempt++
		if attempt == 1 {
			return AgentResult{IsError: true, ErrorText: "flaky", SkillReads: []string{"test-strategy/SKILL.md"}}, nil
		}
		return AgentResult{Result: "done", Turns: 1, SkillReads: []string{"no-excess-tests/SKILL.md", "test-strategy/SKILL.md"}}, nil
	}
	agg, code := Run(Options{
		CasesGlob: caseDir, Runs: 1, Retries: 1, Timeout: time.Minute, SuiteTimeout: time.Minute,
		Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent,
	})
	if code != 0 {
		t.Fatalf("code = %d", code)
	}
	want := []string{"no-excess-tests/SKILL.md", "test-strategy/SKILL.md"}
	if !reflect.DeepEqual(agg.Cases[0].SkillReads, want) {
		t.Fatalf("run SkillReads = %#v, want %#v", agg.Cases[0].SkillReads, want)
	}
}

func TestSkillReadsWorkspaceVsInstalled(t *testing.T) {
	ws := t.TempDir()
	wsSkill := filepath.Join(ws, "assets", "skills", "x", "SKILL.md")
	cfgDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfgDir, "skills", "test-strategy"), 0o755); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(cfgDir, "skills", "test-strategy", "SKILL.md")
	scope := runnerSkillScope(RunnerPi, ws, cfgDir)

	t.Run("absolute workspace path is not counted", func(t *testing.T) {
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"read","arguments":{"path":` + quoteJSON(wsSkill) + `}}]}}`,
		}, "\n")
		got := parsePiStream(strings.NewReader(pi), scope).SkillReads
		if got == nil || len(got) != 0 {
			t.Fatalf("SkillReads = %#v, want non-nil empty slice (workspace file must not count)", got)
		}
	})

	t.Run("relative workspace path via read and shell is not counted", func(t *testing.T) {
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[` +
				`{"type":"toolCall","id":"c1","name":"read","arguments":{"path":"assets/skills/x/SKILL.md"}},` +
				`{"type":"toolCall","id":"c2","name":"bash","arguments":{"command":"cat assets/skills/x/SKILL.md"}}` +
				`]}}`,
		}, "\n")
		got := parsePiStream(strings.NewReader(pi), scope).SkillReads
		if got == nil || len(got) != 0 {
			t.Fatalf("SkillReads = %#v, want non-nil empty slice (relative workspace paths must not count)", got)
		}
	})

	t.Run("installed path via read and shell is counted", func(t *testing.T) {
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[` +
				`{"type":"toolCall","id":"c1","name":"read","arguments":{"path":` + quoteJSON(installed) + `}},` +
				`{"type":"toolCall","id":"c2","name":"bash","arguments":{"command":` + quoteJSON("cat "+installed) + `}}` +
				`]}}`,
		}, "\n")
		got := parsePiStream(strings.NewReader(pi), scope).SkillReads
		want := []string{"test-strategy/SKILL.md"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SkillReads = %#v, want %#v", got, want)
		}
	})

	t.Run("one run reading both workspace and installed counts installed once", func(t *testing.T) {
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[` +
				`{"type":"toolCall","id":"c1","name":"read","arguments":{"path":` + quoteJSON(wsSkill) + `}},` +
				`{"type":"toolCall","id":"c2","name":"read","arguments":{"path":"assets/skills/x/SKILL.md"}},` +
				`{"type":"toolCall","id":"c3","name":"bash","arguments":{"command":` + quoteJSON("cat assets/skills/x/SKILL.md "+wsSkill+" "+installed) + `}},` +
				`{"type":"toolCall","id":"c4","name":"read","arguments":{"path":` + quoteJSON(installed) + `}}` +
				`]}}`,
		}, "\n")
		got := parsePiStream(strings.NewReader(pi), scope).SkillReads
		want := []string{"test-strategy/SKILL.md"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SkillReads = %#v, want %#v", got, want)
		}
	})

	t.Run("pi cloned config resolves original skills dir from settings.json", func(t *testing.T) {
		origSkills := filepath.Join(t.TempDir(), ".pi-agent-config-1403547699", "skills")
		cloneCfg := t.TempDir()
		if err := os.WriteFile(filepath.Join(cloneCfg, "settings.json"), []byte(`{"skills":[`+quoteJSON(origSkills)+`]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		origSkill := filepath.Join(origSkills, "test-strategy", "SKILL.md")
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[` +
				`{"type":"toolCall","id":"c1","name":"read","arguments":{"path":` + quoteJSON(origSkill) + `}},` +
				`{"type":"toolCall","id":"c2","name":"read","arguments":{"path":"assets/skills/test-strategy/assets/test-plan-template.md"}}` +
				`]}}`,
		}, "\n")
		got := parsePiStream(strings.NewReader(pi), runnerSkillScope(RunnerPi, ws, cloneCfg)).SkillReads
		if want := []string{"test-strategy/SKILL.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("SkillReads = %#v, want %#v", got, want)
		}
	})

	t.Run("agy uses isolated home gemini config skills dir", func(t *testing.T) {
		agyCfg := t.TempDir()
		agyInstalled := AgySkillFile(agyCfg)
		agy := strings.Join([]string{
			`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"view_file","args":{"AbsolutePath":` + quoteJSON(agyInstalled) + `}}}`,
			`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"view_file","args":{"AbsolutePath":` + quoteJSON(wsSkill) + `}}}`,
			`{"event":"result","result":{"status":"SUCCESS","response":"ok"}}`,
		}, "\n")
		got := parseAgyStream(strings.NewReader(agy), runnerSkillScope(RunnerAgy, ws, agyCfg)).SkillReads
		if want := []string{"test-strategy/SKILL.md"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("SkillReads = %#v, want %#v", got, want)
		}
	})

	t.Run("missing or deleted config dir reports not recorded instead of empty", func(t *testing.T) {
		deleted := filepath.Join(t.TempDir(), "gone")
		pi := strings.Join([]string{
			`{"type":"session","id":"s1"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"read","arguments":{"path":` + quoteJSON(installed) + `}}]}}`,
		}, "\n")
		if got := ParsePiStream(strings.NewReader(pi)).SkillReads; got != nil {
			t.Fatalf("unscoped ParsePiStream SkillReads = %#v, want nil (not recorded)", got)
		}
		if got := parsePiStream(strings.NewReader(pi), runnerSkillScope(RunnerPi, ws, deleted)).SkillReads; got != nil {
			t.Fatalf("deleted config dir SkillReads = %#v, want nil (not recorded)", got)
		}
		claude := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":` + quoteJSON(installed) + `}}]}}`
		if got := ParseStream(strings.NewReader(claude)).SkillReads; got != nil {
			t.Fatalf("unscoped ParseStream SkillReads = %#v, want nil (not recorded)", got)
		}
		codex := `{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":` + quoteJSON("cat "+installed) + `}}`
		if got := ParseCodexStream(strings.NewReader(codex)).SkillReads; got != nil {
			t.Fatalf("unscoped ParseCodexStream SkillReads = %#v, want nil (not recorded)", got)
		}
		agy := `{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"view_file","args":{"AbsolutePath":` + quoteJSON(installed) + `}}}`
		if got := ParseAgyStream(strings.NewReader(agy)).SkillReads; got != nil {
			t.Fatalf("unscoped ParseAgyStream SkillReads = %#v, want nil (not recorded)", got)
		}
	})
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestSkillReadsUnparseableRetryReportsNotRecorded(t *testing.T) {
	requireNodeAndGit(t)
	caseDir := fakeCase(t)
	attempt := 0
	agent := func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
		attempt++
		if attempt == 1 {
			return AgentResult{IsError: true, ErrorText: "flaky", SkillReads: []string{}}, nil
		}
		return AgentResult{Result: "done", Turns: 1, SkillReads: nil}, nil
	}
	agg, code := Run(Options{
		CasesGlob: caseDir, Runs: 1, Retries: 1, Timeout: time.Minute, SuiteTimeout: time.Minute,
		Out: t.TempDir(), BenchDir: t.TempDir(), Agent: agent,
	})
	if code != 0 {
		t.Fatalf("code = %d", code)
	}
	if got := agg.Cases[0].SkillReads; got != nil {
		t.Fatalf("SkillReads = %#v, want nil (attempt 2 transcript could not be parsed; must not claim none opened)", got)
	}
	if agg.SkillReadsRecorded != 0 {
		t.Fatalf("SkillReadsRecorded = %d, want 0", agg.SkillReadsRecorded)
	}
	section := skillReadsSummarySection(Summary(agg))
	if !strings.Contains(section, "not recorded") {
		t.Fatalf("skill reads summary missing not recorded:\n%s", section)
	}
}

func TestSkillReadsPiUnknownConfigReportsNotRecorded(t *testing.T) {
	ws := t.TempDir()
	pi := strings.Join([]string{
		`{"type":"session","id":"s1"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"read","arguments":{"path":"/tmp/cfg/skills/test-strategy/SKILL.md"}}]}}`,
	}, "\n")

	t.Run("malformed settings.json", func(t *testing.T) {
		cfg := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{not valid json`), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := parsePiStream(strings.NewReader(pi), runnerSkillScope(RunnerPi, ws, cfg)).SkillReads; got != nil {
			t.Fatalf("SkillReads = %#v, want nil (malformed settings.json means skill dirs are unknown)", got)
		}
	})

	t.Run("empty config dir with neither settings.json nor skills dir", func(t *testing.T) {
		cfg := t.TempDir()
		if got := parsePiStream(strings.NewReader(pi), runnerSkillScope(RunnerPi, ws, cfg)).SkillReads; got != nil {
			t.Fatalf("SkillReads = %#v, want nil (no settings.json and no skills dir)", got)
		}
	})
}

func TestSkillReadsAgyReadFileCapitalPathArg(t *testing.T) {
	cfg := t.TempDir()
	installed := AgySkillFile(cfg)
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	agy := strings.Join([]string{
		`{"event":"init","conversation_id":"a1"}`,
		`{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"read_file","args":{"Path":` + quoteJSON(installed) + `}}}`,
		`{"event":"result","result":{"status":"SUCCESS","response":"ok"}}`,
	}, "\n")
	got := parseAgyStream(strings.NewReader(agy), runnerSkillScope(RunnerAgy, ws, cfg)).SkillReads
	want := []string{"test-strategy/SKILL.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SkillReads = %#v, want %#v (read_file uses capital Path argument)", got, want)
	}
}

func TestSkillReadsShellPartiallyQuotedPath(t *testing.T) {
	scope := newSkillScope("/tmp/ws", "/tmp/cfg/skills")
	pi := strings.Join([]string{
		`{"type":"session","id":"s1"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[` +
			`{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"cat \"/tmp/cfg/skills\"/test-strategy/SKILL.md"}},` +
			`{"type":"toolCall","id":"c2","name":"bash","arguments":{"command":"cat /tmp/cfg/skills/\"llm-redteam\"/references/garak-probes.md"}}` +
			`]}}`,
	}, "\n")
	got := parsePiStream(strings.NewReader(pi), scope).SkillReads
	want := []string{"llm-redteam/references/garak-probes.md", "test-strategy/SKILL.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SkillReads = %#v, want %#v", got, want)
	}
}

func TestSkillReadsIgnoresSubdirectoryPath(t *testing.T) {
	cfg := t.TempDir()
	refsDir := filepath.Join(cfg, "skills", "test-strategy", "references")
	if err := os.MkdirAll(refsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scope := runnerSkillScope(RunnerPi, t.TempDir(), cfg)
	pi := strings.Join([]string{
		`{"type":"session","id":"s1"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":` + quoteJSON("ls "+refsDir) + `}}]}}`,
	}, "\n")
	got := parsePiStream(strings.NewReader(pi), scope).SkillReads
	if got == nil || len(got) != 0 {
		t.Fatalf("SkillReads = %#v, want non-nil empty slice (subdirectory is not a skill file)", got)
	}
}

func TestSkillReadsCodexBareErrorEventIsNotRecorded(t *testing.T) {
	codexScope := newSkillScope("/tmp/ws", "/tmp/cfg/skills")
	got := parseCodexStream(strings.NewReader(`{"type":"error","message":"boom"}`), codexScope).SkillReads
	if got != nil {
		t.Fatalf("SkillReads = %#v, want nil (bare error event does not identify a recorded codex transcript)", got)
	}
}
