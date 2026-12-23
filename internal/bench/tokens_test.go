package bench

import (
	"encoding/json"
	"testing"
)

// Add folds every counter, including the cache-write lifetime split, and keeps the recorded flag:
// one attempt that reported usage and one that reported none still record the run's usage.
func TestTokensAdd(t *testing.T) {
	var got Tokens
	got.Add(Tokens{Recorded: true, Input: 10, Output: 2, CacheRead: 100, CacheWrite: 5, CacheWrite5m: 1, CacheWrite1h: 4, Reasoning: 1})
	got.Add(Tokens{Input: 3}) // an attempt whose stream reported no usage
	want := Tokens{Recorded: true, Input: 13, Output: 2, CacheRead: 100, CacheWrite: 5, CacheWrite5m: 1, CacheWrite1h: 4, Reasoning: 1}
	if got != want {
		t.Fatalf("added tokens = %+v, want %+v", got, want)
	}
}

// HasUsage says the stream reported usage, even when every counter is zero: a recorded zero and a
// run whose stream reported nothing are different facts. A Tokens read from an older result.json
// carries counters but no flag, and those were recorded too.
func TestTokensHasUsage(t *testing.T) {
	cases := []struct {
		name string
		t    Tokens
		want bool
	}{
		{"not recorded", Tokens{}, false},
		{"recorded zero", Tokens{Recorded: true}, true},
		{"recorded counters", Tokens{Input: 1}, true},
		{"older result with counters but no flag", Tokens{CacheRead: 10}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.t.HasUsage(); got != tc.want {
				t.Fatalf("HasUsage() = %v, want %v", got, tc.want)
			}
		})
	}
}

// CacheHitRate is the share of the whole prompt the cache served: input plus what the cache read
// plus what the cache wrote. A prompt counted with nothing served from cache is a real zero.
func TestTokensCacheHitRate(t *testing.T) {
	cases := []struct {
		name string
		t    Tokens
		want float64
	}{
		{"cache writes stay in the denominator", Tokens{Input: 14, CacheRead: 139664, CacheWrite: 13086}, 139664.0 / (14 + 139664 + 13086)},
		{"nothing read from cache is a real zero", Tokens{Input: 100, Output: 5}, 0},
		{"no prompt counted", Tokens{}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.t.CacheHitRate(); got != tc.want {
				t.Fatalf("CacheHitRate() = %v, want %v", got, tc.want)
			}
		})
	}
}

// The recorded marker is in-memory only: a result.json written by a runner that records usage looks
// exactly as it did before the marker existed. A recorded zero writes the field with explicit zeros,
// and an older result whose tokens carry counters but no marker still reads as recorded.
func TestTokensJSONKeepsTheRecordedShape(t *testing.T) {
	data, err := json.Marshal(Tokens{Recorded: true, Input: 33254, Output: 23, CacheRead: 113, Reasoning: 12})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"input":33254,"output":23,"cache_read":113,"cache_write":0,"reasoning":12}`
	if string(data) != want {
		t.Fatalf("tokens JSON = %s, want %s", data, want)
	}
	zero, err := json.Marshal(Tokens{Recorded: true})
	if err != nil {
		t.Fatal(err)
	}
	if string(zero) != `{"input":0,"output":0,"cache_read":0,"cache_write":0,"reasoning":0}` {
		t.Fatalf("recorded zero JSON = %s", zero)
	}
	var result Result
	if err := json.Unmarshal([]byte(`{"tokens":{"input":40,"cache_read":10}}`), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Tokens.HasUsage() {
		t.Fatalf("an older result's tokens must read as recorded: %+v", result.Tokens)
	}
}
