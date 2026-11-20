package telemetry

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/feature"
)

// claudeTranscript is a real-shaped Claude Code transcript: one user prompt, one assistant message
// Claude wrote as three separate JSONL lines (each repeating the same message.id and the same
// usage), a tool result marked as an error, a second assistant message, and one line that is not
// JSON at all — the last line a transcript can always end with.
func claudeTranscript() string {
	return strings.Join([]string{
		`{"type":"user","timestamp":"2026-01-01T00:00:00Z","message":{"role":"user","content":"run tsp"}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:00:01Z","message":{"id":"msg_1","model":"claude-sonnet-4","usage":{"input_tokens":10,"output_tokens":2,"cache_read_input_tokens":100,"cache_creation_input_tokens":5},"content":[{"type":"text","text":"working"}]}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:00:02Z","message":{"id":"msg_1","model":"claude-sonnet-4","usage":{"input_tokens":10,"output_tokens":2,"cache_read_input_tokens":100,"cache_creation_input_tokens":5},"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:00:02Z","message":{"id":"msg_1","model":"claude-sonnet-4","usage":{"input_tokens":10,"output_tokens":2,"cache_read_input_tokens":100,"cache_creation_input_tokens":5},"content":[{"type":"tool_use","id":"toolu_2","name":"Read","input":{"file_path":"secret"}}]}}`,
		`{"type":"user","timestamp":"2026-01-01T00:00:03Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"boom"}]}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:00:04Z","message":{"id":"msg_2","model":"claude-sonnet-4","usage":{"input_tokens":3,"output_tokens":4,"cache_read_input_tokens":0,"cache_creation_input_tokens":0},"content":[{"type":"text","text":"done"}]}}`,
		`not json at all`,
	}, "\n") + "\n"
}

// claudeNextTurn appends the turn a later Stop must count, and nothing already counted.
func claudeNextTurn() string {
	return `{"type":"assistant","timestamp":"2026-01-01T00:00:10Z","message":{"id":"msg_3","model":"claude-sonnet-4","usage":{"input_tokens":7,"output_tokens":8,"cache_read_input_tokens":200,"cache_creation_input_tokens":9},"content":[{"type":"tool_use","id":"toolu_3","name":"Skill","input":{"skill":"tsp"}}]}}` + "\n" +
		`{"type":"user","timestamp":"2026-01-01T00:00:11Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_3","content":"ok"}]}}` + "\n"
}

// One message.id is one turn: Claude repeats the same usage on every content-block line, so the
// tokens are counted once, while the tool calls those lines carry are counted with it.
func TestParseTranscriptDedupesAssistantLinesSharingOneMessageID(t *testing.T) {
	transcript, err := ParseTranscript(strings.NewReader(claudeTranscript()))
	if err != nil {
		t.Fatalf("parse transcript: %v", err)
	}
	if len(transcript.Turns) != 2 {
		t.Fatalf("turns = %d, want 2 (msg_1 and msg_2)", len(transcript.Turns))
	}
	first := transcript.Turns[0]
	if first.ID != "msg_1" || first.Model != "claude-sonnet-4" {
		t.Fatalf("first turn = %#v", first)
	}
	for name, got := range map[string]*int64{
		"input": first.Tokens.Input, "output": first.Tokens.Output,
		"cache_read": first.Tokens.CacheRead, "cache_write": first.Tokens.CacheWrite,
	} {
		if got == nil {
			t.Fatalf("first turn %s is absent, want the repeated usage counted once", name)
		}
	}
	if *first.Tokens.Input != 10 || *first.Tokens.Output != 2 || *first.Tokens.CacheRead != 100 || *first.Tokens.CacheWrite != 5 {
		t.Fatalf("first turn tokens = %+v, want input 10 output 2 cache_read 100 cache_write 5", first.Tokens)
	}
	if first.Tools["Bash"] != 1 || first.Tools["Read"] != 1 {
		t.Fatalf("first turn tools = %v, want one Bash and one Read", first.Tools)
	}
	if first.ToolErrors != 1 {
		t.Fatalf("first turn tool errors = %d, want the is_error tool_result counted", first.ToolErrors)
	}
	// A measured zero is a value, not an absent field.
	if second := transcript.Turns[1]; second.Tokens.CacheRead == nil || *second.Tokens.CacheRead != 0 || second.Tokens.CacheWrite == nil {
		t.Fatalf("second turn tokens = %+v, want measured zeros for the cache counts", second.Tokens)
	}

	event := transcript.HostEvent("sess-claude-raw")
	if event.Source != SourceClaude || event.Kind != KindHostRun || event.Session != "sess-claude-raw" {
		t.Fatalf("event envelope = %+v, want source claude and raw session kept for Flush to seal", event)
	}
	host := event.Host
	if host == nil {
		t.Fatal("host body is nil")
	}
	if host.Model != "claude-sonnet-4" {
		t.Fatalf("model = %q", host.Model)
	}
	if host.Turns == nil || *host.Turns != 2 {
		t.Fatalf("turns = %v, want 2", host.Turns)
	}
	if host.ToolCalls == nil || *host.ToolCalls != 2 {
		t.Fatalf("tool calls = %v, want 2", host.ToolCalls)
	}
	if host.ToolErrors == nil || *host.ToolErrors != 1 {
		t.Fatalf("tool errors = %v, want 1", host.ToolErrors)
	}
	if host.WallMS == nil || *host.WallMS != 4000 {
		t.Fatalf("wall_ms = %v, want 4000 from the transcript timestamps", host.WallMS)
	}
	if host.Tokens == nil || host.Tokens.Input == nil || *host.Tokens.Input != 13 || *host.Tokens.Output != 6 {
		t.Fatalf("run tokens = %+v, want input 13 output 6", host.Tokens)
	}
	if len(host.PerTurn) != 2 {
		t.Fatalf("per_turn = %v, want the two deduped turns", host.PerTurn)
	}
}

// Two Stops over one growing transcript: the first counts its turns, the second only the turns the
// cursor has not seen, and a third Stop with nothing new writes nothing.
func TestCaptureClaudeCountsOnlyNewTurns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TSP_HOME", home)
	takeBuffer()
	if _, err := feature.Set(feature.TelemetryID, true); err != nil {
		t.Fatal(err)
	}

	counted, err := CaptureClaude("sess-claude-raw", strings.NewReader(claudeTranscript()))
	if err != nil || !counted {
		t.Fatalf("first capture = %v, %v; want true, nil", counted, err)
	}
	events := takeBuffer()
	if len(events) != 1 || events[0].Host == nil {
		t.Fatalf("first capture events = %+v, want one host_run", events)
	}
	if *events[0].Host.Turns != 2 {
		t.Fatalf("first capture turns = %d, want 2", *events[0].Host.Turns)
	}

	dir := filepath.Join(home, DirName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read telemetry dir: %v", err)
	}
	cursorName := ""
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "cursor-") {
			cursorName = entry.Name()
		}
	}
	if cursorName == "" {
		t.Fatalf("no cursor file in %s: %v", dir, entries)
	}
	if strings.Contains(cursorName, "sess-claude-raw") {
		t.Fatalf("cursor file %q carries the raw session id", cursorName)
	}
	cursorBody, err := os.ReadFile(filepath.Join(dir, cursorName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cursorBody), "sess-claude-raw") {
		t.Fatalf("cursor body carries the raw session id: %s", cursorBody)
	}

	second := claudeTranscript() + claudeNextTurn()
	counted, err = CaptureClaude("sess-claude-raw", strings.NewReader(second))
	if err != nil || !counted {
		t.Fatalf("second capture = %v, %v; want true, nil", counted, err)
	}
	events = takeBuffer()
	if len(events) != 1 || events[0].Host == nil {
		t.Fatalf("second capture events = %+v, want one host_run", events)
	}
	host := events[0].Host
	if host.Turns == nil || *host.Turns != 1 {
		t.Fatalf("second capture turns = %v, want only the new turn", host.Turns)
	}
	if host.Tokens == nil || host.Tokens.Input == nil || *host.Tokens.Input != 7 || *host.Tokens.Output != 8 {
		t.Fatalf("second capture tokens = %+v, want only msg_3's input 7 output 8", host.Tokens)
	}
	if host.ToolCalls == nil || *host.ToolCalls != 1 || host.Tools["Skill"] != 1 {
		t.Fatalf("second capture tool calls = %v tools = %v, want one Skill", host.ToolCalls, host.Tools)
	}
	if host.WallMS == nil || *host.WallMS != 1000 {
		t.Fatalf("second capture wall_ms = %v, want 1000 from the new turns' timestamps", host.WallMS)
	}

	counted, err = CaptureClaude("sess-claude-raw", strings.NewReader(second))
	if err != nil || counted {
		t.Fatalf("third capture = %v, %v; want false, nil: nothing new was written", counted, err)
	}
	if events := takeBuffer(); len(events) != 0 {
		t.Fatalf("third capture noted %+v, want nothing", events)
	}
}

// Telemetry off is the absence of everything: no event, no telemetry directory and no cursor.
func TestCaptureClaudeWritesNothingWhenTelemetryIsOff(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TSP_HOME", home)
	takeBuffer()
	counted, err := CaptureClaude("sess-claude-raw", strings.NewReader(claudeTranscript()))
	if err != nil || counted {
		t.Fatalf("capture with telemetry off = %v, %v; want false, nil", counted, err)
	}
	if events := takeBuffer(); len(events) != 0 {
		t.Fatalf("telemetry off noted %+v", events)
	}
	if _, err := os.Stat(filepath.Join(home, DirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("telemetry off created %s (err %v)", filepath.Join(home, DirName), err)
	}
}

// A transcript with no assistant usage yet is not a run: nothing is noted and no cursor is written.
func TestCaptureClaudeWithoutAssistantTurnsWritesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TSP_HOME", home)
	takeBuffer()
	if _, err := feature.Set(feature.TelemetryID, true); err != nil {
		t.Fatal(err)
	}
	counted, err := CaptureClaude("sess-claude-raw", strings.NewReader(`{"type":"user","message":{"role":"user","content":"go"}}`))
	if err != nil || counted {
		t.Fatalf("capture without turns = %v, %v; want false, nil", counted, err)
	}
	if events := takeBuffer(); len(events) != 0 {
		t.Fatalf("capture without turns noted %+v", events)
	}
	if _, err := os.Stat(filepath.Join(home, DirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("capture without turns created %s (err %v)", filepath.Join(home, DirName), err)
	}
}

// Without the raw session id there is no key for the cursor, so the run cannot be counted without
// risking a double count on the next Stop.
func TestCaptureClaudeWithoutSessionWritesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TSP_HOME", home)
	takeBuffer()
	if _, err := feature.Set(feature.TelemetryID, true); err != nil {
		t.Fatal(err)
	}
	counted, err := CaptureClaude("", strings.NewReader(claudeTranscript()))
	if err != nil || counted {
		t.Fatalf("capture without session = %v, %v; want false, nil", counted, err)
	}
	if events := takeBuffer(); len(events) != 0 {
		t.Fatalf("capture without session noted %+v", events)
	}
}
