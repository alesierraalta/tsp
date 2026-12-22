package bench

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
)

// AgentResult is what one agent run produced, as read from Claude Code's stream-json output.
type AgentResult struct {
	Result                string        `json:"result"`
	CostUSD               float64       `json:"cost_usd"`
	Turns                 int           `json:"turns"`
	DurationMS            int64         `json:"duration_ms"`
	SessionID             string        `json:"session_id"`
	ExitCode              int           `json:"exit_code"`
	TimedOut              bool          `json:"timed_out"`
	IsError               bool          `json:"is_error"`
	ErrorText             string        `json:"error_text,omitempty"`
	Tokens                Tokens        `json:"tokens,omitzero"`
	Profile               StreamProfile `json:"profile,omitzero"`
	Resources             RunResources  `json:"resources,omitzero"`
	OutsideWorkspacePaths []string      `json:"outside_workspace_paths,omitempty"`
	SkillReads            []string      `json:"skill_reads"`
	Raw                   string        `json:"-"` // tail of the raw stream, written to agent.log for diagnosis
	// Transcript is the whole stream, kept compressed beside the result: the tail in agent.log loses the
	// run's exploration, which is where a reading has to look to say what its turns were spent on.
	Transcript []byte `json:"-"`
}

// UsageMetricsVersion identifies the meaning of the token counters and the cache hit rate. Version 1
// computed the hit rate as cache_read / (input + cache_read) and left input undefined across runners;
// version 2 computes cache_read / (input + cache_read + cache_write), with input the prompt tokens
// neither read from nor written to cache, one definition across runners.
const UsageMetricsVersion = 2

// Tokens counts what the model read and wrote over a run. Input is the prompt tokens neither read from
// nor written to cache, CacheRead the prompt served from cache and CacheWrite the prompt written to it
// (CacheWrite5m/CacheWrite1h split that by lifetime when the runner reports one). A runner whose stream
// reports no usage leaves every counter zero, and the json tag omits it, so a reading cannot mistake
// "not recorded" for "nothing spent": a recorded zero still writes the field, with explicit zeros.
// Recorded is the in-memory marker for that; HasUsage also reads older results, which carry counters
// but no marker.
type Tokens struct {
	Recorded     bool  `json:"-"`
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite5m int64 `json:"cache_write_5m,omitempty"`
	CacheWrite1h int64 `json:"cache_write_1h,omitempty"`
	Reasoning    int64 `json:"reasoning"`
}

// Add folds o into t.
func (t *Tokens) Add(o Tokens) {
	t.Recorded = t.Recorded || o.Recorded
	t.Input += o.Input
	t.Output += o.Output
	t.CacheRead += o.CacheRead
	t.CacheWrite += o.CacheWrite
	t.CacheWrite5m += o.CacheWrite5m
	t.CacheWrite1h += o.CacheWrite1h
	t.Reasoning += o.Reasoning
}

// HasUsage reports whether the run's stream reported usage at all: Recorded marks a stream that
// reported it even with every counter zero, and any counter marks a Tokens read from an older
// result.json, which predates the marker.
func (t Tokens) HasUsage() bool {
	return t.Recorded || t.Input != 0 || t.Output != 0 || t.CacheRead != 0 || t.CacheWrite != 0 || t.CacheWrite5m != 0 || t.CacheWrite1h != 0 || t.Reasoning != 0
}

// CacheHitRate is the share of the whole prompt served from cache: cache_read over input plus
// cache_read plus cache_write, 0 when no prompt was counted.
func (t Tokens) CacheHitRate() float64 {
	if prompt := t.Input + t.CacheRead + t.CacheWrite; prompt > 0 {
		return float64(t.CacheRead) / float64(prompt)
	}
	return 0
}

// claudeUsage is the usage a Claude stream event reports. input_tokens already excludes the tokens the
// cache read and wrote, so it is the input of the single definition; the cache writes split by
// lifetime in cache_creation, and the thinking tokens in output_tokens_details are the reasoning.
type claudeUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	OutputTokensDetails      struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
	CacheCreation struct {
		Ephemeral5mInputTokens int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1hInputTokens int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func (u claudeUsage) tokens() Tokens {
	return Tokens{
		Recorded:     true,
		Input:        u.InputTokens,
		CacheRead:    u.CacheReadInputTokens,
		CacheWrite:   u.CacheCreationInputTokens,
		CacheWrite5m: u.CacheCreation.Ephemeral5mInputTokens,
		CacheWrite1h: u.CacheCreation.Ephemeral1hInputTokens,
		Output:       u.OutputTokens,
		Reasoning:    u.OutputTokensDetails.ThinkingTokens,
	}
}

// ParseStream keeps the last "result" event of a stream-json transcript; every other line is
// ignored, including lines that are not JSON, so a partial stream still yields what it has.
func ParseStream(r io.Reader) AgentResult {
	return parseStream(r, skillScope{})
}

func parseStream(r io.Reader, scope skillScope) AgentResult {
	var out AgentResult
	reads := newSkillReadTracker(scope)
	var resultUsage *claudeUsage
	var messageUsage []claudeUsage
	seenMessage := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type          string       `json:"type"`
			Result        string       `json:"result"`
			CostUSD       float64      `json:"total_cost_usd"`
			Turns         int          `json:"num_turns"`
			DurationMS    int64        `json:"duration_ms"`
			TTFTMS        *int64       `json:"ttft_ms"`
			DurationAPIMS *int64       `json:"duration_api_ms"`
			SessionID     string       `json:"session_id"`
			IsError       bool         `json:"is_error"`
			Subtype       string       `json:"subtype"`
			Usage         *claudeUsage `json:"usage"`
			Message       struct {
				ID      string       `json:"id"`
				Usage   *claudeUsage `json:"usage"`
				Content []struct {
					Type    string          `json:"type"`
					Name    string          `json:"name"`
					Input   json.RawMessage `json:"input"`
					IsError *bool           `json:"is_error"`
				} `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.SessionID != "" && out.SessionID == "" {
			out.SessionID = ev.SessionID
		}
		switch ev.Type {
		case "system":
			reads.markRecognized()
			if ev.Subtype == "compact_boundary" {
				out.Profile.recordCompaction()
			}
		case "user":
			reads.markRecognized()
			for _, c := range ev.Message.Content {
				if c.Type == "tool_result" {
					out.Profile.toolResult(c.IsError != nil, c.IsError != nil && *c.IsError)
				}
			}
		case "assistant":
			reads.markRecognized()
			out.Profile.recordToolCalls()
			for _, c := range ev.Message.Content {
				if c.Type == "tool_use" {
					reads.addToolCall(c.Name, c.Input)
					out.Profile.recordToolCall(c.Name)
				}
			}
			// The stream repeats one message id with the same usage; each distinct id counts once.
			if ev.Message.Usage != nil && (ev.Message.ID == "" || !seenMessage[ev.Message.ID]) {
				seenMessage[ev.Message.ID] = true
				messageUsage = append(messageUsage, *ev.Message.Usage)
				u := ev.Message.Usage
				out.Profile.recordPeak(u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens)
			}
		case "result":
			reads.markRecognized()
			out.Result, out.CostUSD, out.Turns, out.DurationMS = ev.Result, ev.CostUSD, ev.Turns, ev.DurationMS
			if ev.TTFTMS != nil {
				v := float64(*ev.TTFTMS) / 1000
				out.Profile.TimeToFirstToken = &v
			}
			if ev.DurationAPIMS != nil {
				v := float64(*ev.DurationAPIMS) / 1000
				out.Profile.APITime = &v
			}
			if ev.Usage != nil {
				resultUsage = ev.Usage
			}
			// A result event can carry an error instead of an answer; the exit code alone does not say so.
			if ev.IsError || strings.HasPrefix(ev.Subtype, "error") {
				out.IsError = true
				out.ErrorText = strings.TrimSpace(ev.Subtype + " " + ev.Result)
			}
			if ev.SessionID != "" {
				out.SessionID = ev.SessionID
			}
		}
	}
	// The result event carries the run's usage. A run that timed out before it has none, so the
	// fallback sums the assistant messages, each distinct message id once.
	switch {
	case resultUsage != nil:
		out.Tokens = resultUsage.tokens()
	case len(messageUsage) > 0:
		for _, u := range messageUsage {
			out.Tokens.Add(u.tokens())
		}
	}
	// A claude stream marks compactions with a system event; a parsed stream without one records zero.
	if out.Profile.Compactions == nil {
		out.Profile.Compactions = new(int)
	}
	out.SkillReads = reads.result(sc.Err())
	return out
}
