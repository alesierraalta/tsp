package bench

import (
	"strings"
	"testing"
)

// A codex turn reports its usage with input_tokens already counting the cached and written prompt,
// so the parser normalizes input to the prompt neither read from nor written to cache.
func TestParseCodexStreamRecordsTurnUsage(t *testing.T) {
	tests := []struct {
		name        string
		stream      string
		want        Tokens
		wantHitRate float64
	}{
		{
			name:        "all fields",
			stream:      `{"type":"turn.completed","usage":{"input_tokens":1100,"cached_input_tokens":100,"cache_write_input_tokens":50,"output_tokens":60,"reasoning_output_tokens":20}}`,
			want:        Tokens{Recorded: true, Input: 950, CacheRead: 100, CacheWrite: 50, Output: 60, Reasoning: 20},
			wantHitRate: 100.0 / 1100,
		},
		{
			name: "two turns add up",
			stream: `{"type":"turn.completed","usage":{"input_tokens":1000,"cached_input_tokens":100,"cache_write_input_tokens":50,"output_tokens":10,"reasoning_output_tokens":1}}` + "\n" +
				`{"type":"turn.completed","usage":{"input_tokens":2000,"cached_input_tokens":200,"cache_write_input_tokens":100,"output_tokens":20,"reasoning_output_tokens":2}}`,
			want:        Tokens{Recorded: true, Input: 2550, CacheRead: 300, CacheWrite: 150, Output: 30, Reasoning: 3},
			wantHitRate: 300.0 / 3000,
		},
		{
			name:        "without cache write",
			stream:      `{"type":"turn.completed","usage":{"input_tokens":1100,"cached_input_tokens":100,"output_tokens":50,"reasoning_output_tokens":20}}`,
			want:        Tokens{Recorded: true, Input: 1000, CacheRead: 100, Output: 50, Reasoning: 20},
			wantHitRate: 100.0 / 1100,
		},
		{
			name:        "input never below zero",
			stream:      `{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":8,"cache_write_input_tokens":5,"output_tokens":1}}`,
			want:        Tokens{Recorded: true, CacheRead: 8, CacheWrite: 5, Output: 1},
			wantHitRate: 8.0 / 13,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseCodexStream(strings.NewReader(tc.stream))
			if got.Tokens != tc.want {
				t.Fatalf("tokens = %+v, want %+v", got.Tokens, tc.want)
			}
			if got.Tokens.CacheHitRate() != tc.wantHitRate {
				t.Fatalf("hit rate = %v, want %v", got.Tokens.CacheHitRate(), tc.wantHitRate)
			}
		})
	}
}

// A turn whose stream reports no usage leaves the tokens not recorded, never zero.
func TestParseCodexStreamWithoutUsageIsNotRecorded(t *testing.T) {
	stream := `{"type":"thread.started","thread_id":"t-1"}` + "\n" + `{"type":"turn.completed"}`
	got := ParseCodexStream(strings.NewReader(stream))
	if got.Tokens.HasUsage() {
		t.Fatalf("tokens = %+v, want not recorded", got.Tokens)
	}
	if got.IsError {
		t.Fatalf("a completed turn is not an error: %+v", got)
	}
}
