package bench

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sptr[T any](v T) *T { return &v }

// The claude result event's timing fields become seconds: ttft_ms is the time to the first token,
// duration_api_ms the run's total API time. A stream without them records nothing, and an explicit
// zero is a recorded zero, not a missing measurement.
func TestStreamProfileClaudeResultTiming(t *testing.T) {
	stream := `{"type":"result","subtype":"success","result":"done","num_turns":1,"ttft_ms":1723,"duration_api_ms":18787}`
	got := ParseStream(strings.NewReader(stream)).Profile
	if got.TimeToFirstToken == nil || *got.TimeToFirstToken != 1.723 {
		t.Fatalf("ttft = %v, want 1.723s", got.TimeToFirstToken)
	}
	if got.APITime == nil || *got.APITime != 18.787 {
		t.Fatalf("api time = %v, want 18.787s", got.APITime)
	}
	bare := ParseStream(strings.NewReader(`{"type":"result","subtype":"success","result":"done"}`)).Profile
	if bare.TimeToFirstToken != nil || bare.APITime != nil {
		t.Fatalf("a result event without timing fields records nothing: %+v", bare)
	}
	zero := ParseStream(strings.NewReader(`{"type":"result","subtype":"success","result":"done","ttft_ms":0}`)).Profile
	if zero.TimeToFirstToken == nil || *zero.TimeToFirstToken != 0 {
		t.Fatalf("ttft_ms 0 is a recorded zero: %+v", zero.TimeToFirstToken)
	}
}

// Peak context is the largest prompt of one model call: input plus cache read plus cache write of a
// single assistant message. The stream repeats one message id with the same usage, so each id counts
// once, and the result event's usage is the run's total, never a single message's prompt.
func TestStreamProfileClaudePeakContext(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"assistant","message":{"id":"m1","content":[],"usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":5,"output_tokens":5}}}`,
		`{"type":"assistant","message":{"id":"m1","content":[],"usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":5,"output_tokens":5}}}`,
		`{"type":"assistant","message":{"id":"m2","content":[],"usage":{"input_tokens":50,"cache_read_input_tokens":200,"output_tokens":7}}}`,
		`{"type":"result","subtype":"success","result":"done","usage":{"input_tokens":999,"cache_read_input_tokens":999,"cache_creation_input_tokens":999,"output_tokens":9}}`,
	}, "\n")
	got := ParseStream(strings.NewReader(stream)).Profile
	if got.PeakContext == nil || *got.PeakContext != 250 {
		t.Fatalf("peak context = %v, want 250 (m2: 50+200+0; the repeated m1 counts once, the result event never)", got.PeakContext)
	}
	none := ParseStream(strings.NewReader(`{"type":"result","subtype":"success","result":"done","usage":{"input_tokens":5}}`)).Profile
	if none.PeakContext != nil {
		t.Fatalf("no assistant message with usage means no peak context: %+v", none.PeakContext)
	}
}

// Tool calls are counted by tool name from the assistant events' tool_use blocks. A tool result's
// is_error flag says whether it returned an error; a result without the flag says nothing either way.
func TestStreamProfileClaudeToolCallsAndErrors(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","is_error":true,"content":"boom"},{"type":"tool_result","tool_use_id":"tu2","content":"ok"}]}}`,
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","name":"Read","input":{"file_path":"/x"}}]}}`,
		`{"type":"result","subtype":"success","result":"done"}`,
	}, "\n")
	got := ParseStream(strings.NewReader(stream)).Profile
	if got.ToolCalls["Bash"] != 1 || got.ToolCalls["Read"] != 1 || len(got.ToolCalls) != 2 {
		t.Fatalf("tool calls = %v, want Bash 1 and Read 1", got.ToolCalls)
	}
	if got.ToolErrors == nil || *got.ToolErrors != 1 {
		t.Fatalf("tool errors = %v, want 1 (only the result carrying is_error true)", got.ToolErrors)
	}
	// An assistant event with no tool_use records a zero, not a missing measurement.
	quiet := ParseStream(strings.NewReader(`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"hi"}]}}`)).Profile
	if quiet.ToolCalls == nil || len(quiet.ToolCalls) != 0 {
		t.Fatalf("tool calls = %v, want a recorded empty map", quiet.ToolCalls)
	}
	if quiet.ToolErrors != nil {
		t.Fatalf("no tool result carries the flag: errors stay not recorded, got %v", *quiet.ToolErrors)
	}
}

// Pi records API time as the sum of the duration each assistant message reports, peak context as the
// largest prompt of one assistant message, tool calls by tool name, and tool errors from the isError
// flag a tool execution end carries. Pi's stream has no first-token timestamp.
func TestStreamProfilePiRun(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"session","id":"s"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","name":"bash","arguments":{}}],"usage":{"input":100,"output":5,"cacheRead":300,"cacheWrite":40},"durationMs":2811,"stopReason":"stop"}}`,
		`{"type":"tool_execution_start","toolCallId":"c1","toolName":"bash","args":{}}`,
		`{"type":"tool_execution_end","toolCallId":"c1","toolName":"bash","result":{"isError":true,"content":[]}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"usage":{"input":50,"output":7},"durationMs":1000,"stopReason":"stop"}}`,
	}, "\n")
	got := ParsePiStream(strings.NewReader(stream)).Profile
	if got.PeakContext == nil || *got.PeakContext != 440 {
		t.Fatalf("peak context = %v, want 440 (100+300+40)", got.PeakContext)
	}
	if got.APITime == nil || *got.APITime != 3.811 {
		t.Fatalf("api time = %v, want 3.811s (2811+1000 ms)", got.APITime)
	}
	if got.TimeToFirstToken != nil {
		t.Fatalf("pi has no first-token timestamp: %v", *got.TimeToFirstToken)
	}
	if got.ToolCalls["bash"] != 1 || len(got.ToolCalls) != 1 {
		t.Fatalf("tool calls = %v, want bash 1", got.ToolCalls)
	}
	if got.ToolErrors == nil || *got.ToolErrors != 1 {
		t.Fatalf("tool errors = %v, want 1", got.ToolErrors)
	}
	// A tool execution end whose result carries isError false records a zero.
	zero := ParsePiStream(strings.NewReader(`{"type":"tool_execution_end","toolCallId":"c","toolName":"read","result":{"isError":false,"content":[]}}`)).Profile
	if zero.ToolErrors == nil || *zero.ToolErrors != 0 {
		t.Fatalf("tool errors = %v, want a recorded zero", zero.ToolErrors)
	}
	// An assistant message without any tool execution records a zero tool-call map.
	quiet := ParsePiStream(strings.NewReader(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"hi"}],"stopReason":"stop"}}`)).Profile
	if quiet.ToolCalls == nil || len(quiet.ToolCalls) != 0 {
		t.Fatalf("tool calls = %v, want a recorded empty map", quiet.ToolCalls)
	}
}

// Codex names its actions by item type, so tool calls are counted by that type; the items that are
// not actions (agent messages, reasoning, todos, errors) are not tool calls. Codex's turn usage sums
// the turn's model calls, so no per-call peak, timing, or tool error marker is recorded.
func TestStreamProfileCodexRun(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"thread.started","thread_id":"t"}`,
		`{"type":"item.completed","item":{"type":"command_execution","command":"ls"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"done"}}`,
		`{"type":"item.completed","item":{"type":"function_call","name":"web_search"}}`,
		`{"type":"item.completed","item":{"type":"reasoning","text":"thinking"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":1100,"cached_input_tokens":100,"output_tokens":60}}`,
	}, "\n")
	got := ParseCodexStream(strings.NewReader(stream)).Profile
	if got.ToolCalls["command_execution"] != 1 || got.ToolCalls["function_call"] != 1 || len(got.ToolCalls) != 2 {
		t.Fatalf("tool calls = %v, want command_execution 1 and function_call 1", got.ToolCalls)
	}
	if got.PeakContext != nil || got.TimeToFirstToken != nil || got.APITime != nil || got.ToolErrors != nil {
		t.Fatalf("codex records only tool calls: %+v", got)
	}
}

// agy counts completed tool steps by tool name and reports nothing else: no usage, no timing, no
// tool error marker.
func TestStreamProfileAgyRun(t *testing.T) {
	stream := strings.Join([]string{
		`{"event":"init","conversation_id":"c"}`,
		`{"event":"step_update","step_update":{"step_type":"tool","state":"DONE","tool_name":"bash","args":{}}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","state":"RUNNING","tool_name":"read"}}`,
		`{"event":"step_update","step_update":{"step_type":"think","state":"DONE"}}`,
		`{"event":"result","result":{"status":"SUCCESS","response":"done","duration_seconds":5}}`,
	}, "\n")
	got := ParseAgyStream(strings.NewReader(stream)).Profile
	if got.ToolCalls["bash"] != 1 || len(got.ToolCalls) != 1 {
		t.Fatalf("tool calls = %v, want bash 1 (only completed tool steps)", got.ToolCalls)
	}
	if got.PeakContext != nil || got.TimeToFirstToken != nil || got.APITime != nil || got.ToolErrors != nil {
		t.Fatalf("agy records only tool calls: %+v", got)
	}
}

// Compactions: claude marks them with a system event of subtype compact_boundary; pi with a
// compaction_end that carries a result (not an aborted or failed one). A parsed stream of either
// runner without a marker records zero; codex and agy stay not recorded.
func TestStreamProfileCompactions(t *testing.T) {
	// claude: a compact_boundary system event counts; a stream without one records zero.
	withBoundary := ParseStream(strings.NewReader(strings.Join([]string{
		`{"type":"system","subtype":"compact_boundary"}`,
		`{"type":"system","subtype":"init"}`,
		`{"type":"result","subtype":"success","result":"done"}`,
	}, "\n"))).Profile
	if withBoundary.Compactions == nil || *withBoundary.Compactions != 1 {
		t.Fatalf("claude compactions = %v, want 1", withBoundary.Compactions)
	}
	withoutBoundary := ParseStream(strings.NewReader(`{"type":"result","subtype":"success","result":"done"}`)).Profile
	if withoutBoundary.Compactions == nil || *withoutBoundary.Compactions != 0 {
		t.Fatalf("claude stream without marker = %v, want recorded zero", withoutBoundary.Compactions)
	}
	// pi: a compaction_end with a result counts; one without (aborted or failed) does not.
	piWithResult := ParsePiStream(strings.NewReader(strings.Join([]string{
		`{"type":"compaction_end","reason":"threshold","result":{"summary":"s"},"aborted":false}`,
		`{"type":"compaction_end","reason":"threshold","aborted":true}`,
		`{"type":"compaction_end","reason":"overflow","errorMessage":"failed"}`,
	}, "\n"))).Profile
	if piWithResult.Compactions == nil || *piWithResult.Compactions != 1 {
		t.Fatalf("pi compactions = %v, want 1 (only the one carrying a result)", piWithResult.Compactions)
	}
	piWithout := ParsePiStream(strings.NewReader(`{"type":"session","id":"s"}`)).Profile
	if piWithout.Compactions == nil || *piWithout.Compactions != 0 {
		t.Fatalf("pi stream without marker = %v, want recorded zero", piWithout.Compactions)
	}
	// codex and agy do not mark compactions: the field stays not recorded.
	codex := ParseCodexStream(strings.NewReader(`{"type":"thread.started","thread_id":"t"}`)).Profile
	if codex.Compactions != nil {
		t.Fatalf("codex compactions = %v, want not recorded", codex.Compactions)
	}
	agy := ParseAgyStream(strings.NewReader(`{"event":"init","conversation_id":"c"}`)).Profile
	if agy.Compactions != nil {
		t.Fatalf("agy compactions = %v, want not recorded", agy.Compactions)
	}
}

// Merge folds retries, sessions and rounds with the run's rules: counts add up, peak context takes
// the maximum, time to first token keeps the first attempt that has one, and API time adds up.
func TestStreamProfileMergeRules(t *testing.T) {
	var p StreamProfile
	p.Merge(StreamProfile{TimeToFirstToken: sptr(1.5), APITime: sptr(10.0), PeakContext: sptr(int64(100)), ToolCalls: map[string]int{"Bash": 2}, ToolErrors: sptr(1)})
	p.Merge(StreamProfile{TimeToFirstToken: sptr(9.9), APITime: sptr(5.0), PeakContext: sptr(int64(300)), ToolCalls: map[string]int{"Bash": 1, "Read": 4}, ToolErrors: sptr(2)})
	if p.TimeToFirstToken == nil || *p.TimeToFirstToken != 1.5 {
		t.Fatalf("ttft = %v, want the first attempt's 1.5", p.TimeToFirstToken)
	}
	if p.APITime == nil || *p.APITime != 15.0 {
		t.Fatalf("api time = %v, want 15", p.APITime)
	}
	if p.PeakContext == nil || *p.PeakContext != 300 {
		t.Fatalf("peak context = %v, want the maximum 300", p.PeakContext)
	}
	if p.ToolCalls["Bash"] != 3 || p.ToolCalls["Read"] != 4 {
		t.Fatalf("tool calls = %v, want Bash 3 and Read 4", p.ToolCalls)
	}
	if p.ToolErrors == nil || *p.ToolErrors != 3 {
		t.Fatalf("tool errors = %v, want 3", p.ToolErrors)
	}
	// An attempt that recorded nothing leaves the earlier recording untouched, and a first attempt
	// without a ttft lets a later one supply it.
	var q StreamProfile
	q.Merge(StreamProfile{APITime: sptr(2.0)})
	q.Merge(StreamProfile{})
	q.Merge(StreamProfile{TimeToFirstToken: sptr(0.5)})
	if q.TimeToFirstToken == nil || *q.TimeToFirstToken != 0.5 || q.APITime == nil || *q.APITime != 2.0 {
		t.Fatalf("merge = %+v, want ttft 0.5 from the third attempt and api 2", q)
	}
	if !q.Recorded() || (StreamProfile{}).Recorded() {
		t.Fatal("Recorded must separate a recorded profile from a zero one")
	}
}

// JSON tells "not recorded" from a real zero the way Tokens and SkillReads do: the whole profile is
// omitted while nothing was recorded, a recorded zero is written, and a nil tool-call map is null
// while an empty one is {}.
func TestStreamProfileJSONNotRecordedVsZero(t *testing.T) {
	data, err := json.Marshal(Result{Case: "c"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"profile"`) {
		t.Fatalf("a run that recorded nothing omits the profile: %s", data)
	}
	recorded := Result{Case: "c", Profile: StreamProfile{TimeToFirstToken: sptr(0.0), ToolCalls: map[string]int{}}}
	data, err = json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"profile"`, `"time_to_first_token_seconds":0`, `"tool_calls":{}`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("recorded zero JSON missing %s: %s", want, data)
		}
	}
	if strings.Contains(string(data), "tool_errors") {
		t.Fatalf("a stream that does not say leaves tool_errors out, not null: %s", data)
	}
	var back Result
	if err := json.Unmarshal([]byte(`{"case":"c","profile":{"tool_calls":null}}`), &back); err != nil {
		t.Fatal(err)
	}
	if back.Profile.Recorded() {
		t.Fatal("tool_calls null must read as not recorded")
	}
	if err := json.Unmarshal([]byte(`{"case":"c","profile":{"tool_calls":{}}}`), &back); err != nil {
		t.Fatal(err)
	}
	if !back.Profile.Recorded() {
		t.Fatal("tool_calls {} must read as a recorded zero")
	}
}

// The aggregate rolls the cases' profiles up, and the summary carries them in one Run profile
// section; each metric names how many runs recorded it. Assertions read only that section.
func TestStreamProfileAggregateAndSummary(t *testing.T) {
	agg := Aggregate{Cases: []Result{
		{Case: "a", Run: 1, Total: 1, PlanFound: true, Profile: StreamProfile{PeakContext: sptr(int64(100)), TimeToFirstToken: sptr(1.0), ToolCalls: map[string]int{"Bash": 2}}},
		{Case: "a", Run: 2, Total: 1, PlanFound: true, Profile: StreamProfile{PeakContext: sptr(int64(300)), TimeToFirstToken: sptr(3.0), ToolCalls: map[string]int{"Bash": 1, "Read": 4}}},
		{Case: "b", Run: 1, Total: 1, PlanFound: true},
	}}
	finalizeAggregate(&agg)
	if agg.Profile.ToolCalls["Bash"] != 3 || agg.Profile.ToolCalls["Read"] != 4 || agg.Profile.ToolCallsRecorded != 2 {
		t.Fatalf("aggregate tool calls = %v recorded %d", agg.Profile.ToolCalls, agg.Profile.ToolCallsRecorded)
	}
	if agg.Profile.PeakContextRecorded != 2 || agg.Profile.PeakContextMax == nil || *agg.Profile.PeakContextMax != 300 ||
		agg.Profile.PeakContextMedian == nil || *agg.Profile.PeakContextMedian != 200 {
		t.Fatalf("aggregate peak context = %+v", agg.Profile)
	}
	if agg.Profile.TTFTRecorded != 2 || agg.Profile.TTFTMedian == nil || *agg.Profile.TTFTMedian != 2.0 {
		t.Fatalf("aggregate ttft = %+v", agg.Profile)
	}
	got := Summary(agg)
	i := strings.Index(got, "## Run profile")
	if i < 0 {
		t.Fatalf("summary has no Run profile section:\n%s", got)
	}
	section := got[i:]
	for _, want := range []string{
		"tool calls (recorded: 2/3 runs):",
		"| Bash | 3 |",
		"| Read | 4 |",
		"peak context tokens (recorded: 2/3 runs): median 200 · max 300",
		"time to first token (recorded: 2/3 runs): median 2.0 s",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("Run profile section missing %q:\n%s", want, section)
		}
	}
}

// A reading no run recorded says so, in both the full and the planless summary path.
func TestStreamProfileSummaryNotRecorded(t *testing.T) {
	for _, agg := range []Aggregate{
		{Cases: []Result{{Case: "a", Run: 1, Total: 1, PlanFound: true}}},
		{Cases: []Result{{Case: "a", Run: 1, Total: 1}}},
	} {
		finalizeAggregate(&agg)
		got := Summary(agg)
		i := strings.Index(got, "## Run profile")
		if i < 0 || !strings.Contains(got[i:], "not recorded") {
			t.Fatalf("summary must say not recorded:\n%s", got)
		}
	}
}

// Rescore recovers the profile from the kept transcripts through the same path the tokens recovery
// uses: one gzip per attempt, merged the way the run merged its attempts. A run whose transcripts
// are missing or unreadable keeps its profile not recorded, and the source aggregate is never
// rewritten.
func TestRescoreRecoversProfileFromKeptTranscripts(t *testing.T) {
	results := t.TempDir()
	caseDir := t.TempDir()
	keyJSON := `{"id":"c5","language":"node","suite":"sh true","defects":[{"id":"D1","file":"src.txt","line":1,"keywords":["x"]}]}`
	if err := os.WriteFile(filepath.Join(caseDir, KeyFile), []byte(keyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	stream := func(prompt, ttft, api int) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}],"usage":{"input_tokens":%d,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":5}}}`+"\n"+
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","is_error":true,"content":"boom"}]}}`+"\n"+
			`{"type":"result","subtype":"success","result":"done","num_turns":1,"ttft_ms":%d,"duration_api_ms":%d,"usage":{"input_tokens":1,"output_tokens":5}}`, prompt, ttft, api)
	}
	writeTranscript := func(caseName string, attempt int, s string) {
		t.Helper()
		dir := filepath.Join(results, caseName, "1")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("transcript-%d.jsonl.gz", attempt)))
		if err != nil {
			t.Fatal(err)
		}
		zw := gzip.NewWriter(f)
		if _, err := zw.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
		_ = zw.Close()
		_ = f.Close()
	}
	writeTranscript("c1", 1, stream(10, 1500, 18000))
	writeTranscript("c2", 1, stream(10, 1500, 18000))
	writeTranscript("c2", 2, stream(40, 1600, 20000)) // a retry: both attempts merge
	// c3 keeps no transcript; c4 keeps one that is not a gzip stream at all.
	dir4 := filepath.Join(results, "c4", "1")
	if err := os.MkdirAll(dir4, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir4, "transcript-1.jsonl.gz"), []byte("not a gzip stream"), 0o644); err != nil {
		t.Fatal(err)
	}
	// c5 is a valid case with a kept plan: recovery has to survive the merge that re-scores it.
	dir5 := filepath.Join(results, "c5", "1")
	if err := os.MkdirAll(dir5, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir5, "test-plan.md"), []byte(plan("| F1 | src.txt:1 x | M | yes | | open | me | - | - |\n", "")), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTranscript("c5", 1, stream(30, 1500, 18000))
	original := Aggregate{TS: "t0", Model: "m", Provenance: Provenance{Runner: RunnerClaude}, Cases: []Result{
		{Case: "c1", Run: 1, Invalid: true},
		{Case: "c2", Run: 1, Invalid: true},
		{Case: "c3", Run: 1, Invalid: true},
		{Case: "c4", Run: 1, Invalid: true},
		{Case: "c5", Run: 1, Total: 1, PlanFound: true},
	}}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), original); err != nil {
		t.Fatal(err)
	}
	lookup := func(name string) (string, error) {
		if name != "c5" {
			t.Fatalf("lookup called for %s: invalid cases need no case directory", name)
		}
		return caseDir, nil
	}
	got, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c1 := got.Cases[0].Profile
	if c1.TimeToFirstToken == nil || *c1.TimeToFirstToken != 1.5 || c1.APITime == nil || *c1.APITime != 18.0 ||
		c1.PeakContext == nil || *c1.PeakContext != 10 || c1.ToolCalls["Bash"] != 1 || c1.ToolErrors == nil || *c1.ToolErrors != 1 {
		t.Fatalf("c1 profile = %+v, want recovered from its transcript", c1)
	}
	c2 := got.Cases[1].Profile
	if c2.TimeToFirstToken == nil || *c2.TimeToFirstToken != 1.5 || c2.APITime == nil || *c2.APITime != 38.0 ||
		c2.PeakContext == nil || *c2.PeakContext != 40 || c2.ToolCalls["Bash"] != 2 || c2.ToolErrors == nil || *c2.ToolErrors != 2 {
		t.Fatalf("c2 profile = %+v, want both attempts merged (ttft first, api and counts added, peak max)", c2)
	}
	for i, name := range []string{"c3", "c4"} {
		if got.Cases[2+i].Profile.Recorded() {
			t.Fatalf("%s profile = %+v, want not recorded (no readable transcript)", name, got.Cases[2+i].Profile)
		}
	}
	c5 := got.Cases[4].Profile
	if c5.PeakContext == nil || *c5.PeakContext != 30 || c5.ToolCalls["Bash"] != 1 {
		t.Fatalf("c5 profile = %+v, want recovery to survive the merge", c5)
	}
	// The source aggregate is never rewritten: its cases still carry no profile.
	data, err := os.ReadFile(filepath.Join(results, "aggregate.json"))
	if err != nil {
		t.Fatal(err)
	}
	var src Aggregate
	if err := json.Unmarshal(data, &src); err != nil {
		t.Fatal(err)
	}
	for _, c := range src.Cases {
		if c.Profile.Recorded() {
			t.Fatalf("source case %s was rewritten with profile %+v", c.Case, c.Profile)
		}
	}
}
