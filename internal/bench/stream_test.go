package bench

import (
	"strings"
	"testing"
)

func TestParseStream(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"s-123"}`,
		`not json at all`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}`,
		``,
		`{"type":"result","subtype":"success","result":"done","total_cost_usd":1.25,"num_turns":7,"duration_ms":4200,"session_id":"s-123"}`,
	}, "\n")
	got := ParseStream(strings.NewReader(stream))
	if got.Result != "done" || got.CostUSD != 1.25 || got.Turns != 7 || got.DurationMS != 4200 || got.SessionID != "s-123" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseStreamPartial(t *testing.T) {
	got := ParseStream(strings.NewReader(`{"type":"system","session_id":"s-9"}` + "\n" + `{"type":"assistant"}`))
	if got.SessionID != "s-9" || got.Result != "" || got.CostUSD != 0 || got.Turns != 0 {
		t.Fatalf("partial stream should yield only the session id: %+v", got)
	}
}

func TestParseStreamKeepsTheLastResult(t *testing.T) {
	stream := `{"type":"result","result":"first","total_cost_usd":0.1,"num_turns":1}` + "\n" +
		`{"type":"result","result":"second","total_cost_usd":0.3,"num_turns":3}`
	if got := ParseStream(strings.NewReader(stream)); got.Result != "second" || got.CostUSD != 0.3 {
		t.Fatalf("got %+v", got)
	}
}

func TestParseStreamErrorResult(t *testing.T) {
	in := "{\"type\":\"system\",\"session_id\":\"s1\"}\n{\"type\":\"result\",\"subtype\":\"error_during_execution\",\"is_error\":true,\"result\":\"rate limited\",\"num_turns\":1,\"total_cost_usd\":0}\n"
	ar := ParseStream(strings.NewReader(in))
	if !ar.IsError || !strings.Contains(ar.ErrorText, "rate limited") || ar.Turns != 1 {
		t.Fatalf("error result not detected: %+v", ar)
	}
	ok := ParseStream(strings.NewReader("{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"done\",\"num_turns\":3}\n"))
	if ok.IsError {
		t.Fatalf("success result flagged as error: %+v", ok)
	}
}

// The result event carries the run's usage: input already excludes what the cache read and wrote,
// and the cache writes split by lifetime.
func TestParseStreamRecordsResultUsage(t *testing.T) {
	stream := `{"type":"system","subtype":"init","session_id":"s-1"}` + "\n" +
		`{"type":"assistant","message":{"id":"msg_1","content":[],"usage":{"input_tokens":2,"cache_read_input_tokens":11668,"cache_creation_input_tokens":6701,"output_tokens":4,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":6701}}}}` + "\n" +
		`{"type":"result","subtype":"success","result":"done","num_turns":1,"usage":{"input_tokens":14,"cache_read_input_tokens":139664,"cache_creation_input_tokens":13086,"output_tokens":3251,"output_tokens_details":{"thinking_tokens":1134},"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":13086}}}`
	got := ParseStream(strings.NewReader(stream))
	want := Tokens{Recorded: true, Input: 14, CacheRead: 139664, CacheWrite: 13086, CacheWrite1h: 13086, Output: 3251, Reasoning: 1134}
	if got.Tokens != want {
		t.Fatalf("tokens = %+v, want the result event's usage %+v", got.Tokens, want)
	}
	if got.Tokens.CacheHitRate() != 139664.0/(14+139664+13086) {
		t.Fatalf("hit rate = %v, want cache_read over the whole prompt", got.Tokens.CacheHitRate())
	}
}

// A run that timed out before its result event has no result usage: the parser falls back to the
// assistant messages, which repeat one message id with the same usage, so each distinct message
// id counts once instead of once per event.
func TestParseStreamUsageFallbackCountsEachMessageOnce(t *testing.T) {
	stream := `{"type":"assistant","message":{"id":"msg_1","content":[],"usage":{"input_tokens":2,"cache_read_input_tokens":10,"output_tokens":1}}}` + "\n" +
		`{"type":"assistant","message":{"id":"msg_1","content":[],"usage":{"input_tokens":2,"cache_read_input_tokens":10,"output_tokens":1}}}` + "\n" +
		`{"type":"assistant","message":{"id":"msg_2","content":[],"usage":{"input_tokens":3,"cache_read_input_tokens":20,"output_tokens":2}}}`
	got := ParseStream(strings.NewReader(stream))
	want := Tokens{Recorded: true, Input: 5, CacheRead: 30, Output: 3}
	if got.Tokens != want {
		t.Fatalf("fallback tokens = %+v, want %+v (each message id once)", got.Tokens, want)
	}
}

// A stream that reports no usage leaves the tokens not recorded, never zero.
func TestParseStreamWithoutUsageIsNotRecorded(t *testing.T) {
	got := ParseStream(strings.NewReader(`{"type":"result","subtype":"success","result":"done","num_turns":1}`))
	if got.Tokens.HasUsage() {
		t.Fatalf("tokens = %+v, want not recorded", got.Tokens)
	}
}
