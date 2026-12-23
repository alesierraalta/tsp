package bench

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// StreamProfile is what one agent run's own stream reported about its model calls and tool use.
// Every field is a pointer or a map: nil means the stream did not record it, a pointer to zero or
// an empty non-nil map is a recorded zero, so a reading never mistakes "not recorded" for "nothing
// happened". Merge folds another attempt's profile into this one with the run's rules: counts add
// up, peak context takes the maximum, time to first token keeps the first attempt that has one,
// and API time adds up. What each runner records:
//
//   - claude: time to first token and API time from the result event (ttft_ms, duration_api_ms),
//     peak context as the largest prompt of one assistant message (each message id counted once),
//     tool calls by tool name, and tool errors from the is_error flag a tool result carries.
//   - pi: API time as the sum of the duration each assistant message reports, peak context as the
//     largest prompt of one assistant message, tool calls by tool name, and tool errors from the
//     isError flag a tool execution end carries. Pi's stream has no first-token timestamp.
//   - codex: tool calls by item type only; its turn usage sums the turn's model calls, so no
//     per-call peak, timing, or tool error marker is recorded, and compactions stay not recorded.
//   - agy: tool calls by tool name only; it reports no usage, timing, tool error marker, or
//     compaction marker.
//   - compactions: claude marks them with a system event of subtype compact_boundary; pi with a
//     compaction_end event that carries a result (not an aborted or failed one). A parsed stream
//     of either runner without a marker records zero.
type StreamProfile struct {
	TimeToFirstToken *float64       `json:"time_to_first_token_seconds,omitempty"`
	APITime          *float64       `json:"api_time_seconds,omitempty"`
	PeakContext      *int64         `json:"peak_context_tokens,omitempty"`
	ToolCalls        map[string]int `json:"tool_calls"` // nil: not recorded; empty: recorded, no calls
	ToolErrors       *int           `json:"tool_errors,omitempty"`
	Compactions      *int           `json:"compactions,omitempty"`
}

// recordTTFT sets the time to first token only when none is recorded yet: over retries the first
// attempt that has one wins.
func (p *StreamProfile) recordTTFT(seconds float64) {
	if p.TimeToFirstToken == nil {
		v := seconds
		p.TimeToFirstToken = &v
	}
}

// addAPI adds one model call's API time, keeping the millisecond precision the streams report.
func (p *StreamProfile) addAPI(seconds float64) {
	v := seconds
	if p.APITime != nil {
		v += *p.APITime
	}
	v = math.Round(v*1000) / 1000
	p.APITime = &v
}

// recordPeak records one model call's prompt size, keeping the maximum.
func (p *StreamProfile) recordPeak(prompt int64) {
	if p.PeakContext == nil || prompt > *p.PeakContext {
		v := prompt
		p.PeakContext = &v
	}
}

// recordToolCall counts one tool call by name; the first call marks tool calls as recorded, so a
// run that made none still records a zero once its stream is seen.
func (p *StreamProfile) recordToolCall(name string) {
	if p.ToolCalls == nil {
		p.ToolCalls = map[string]int{}
	}
	if name != "" {
		p.ToolCalls[name]++
	}
}

// recordToolCalls marks tool calls as recorded without counting any.
func (p *StreamProfile) recordToolCalls() { p.recordToolCall("") }

// recordCompaction counts one compaction the stream marked.
func (p *StreamProfile) recordCompaction() {
	if p.Compactions == nil {
		p.Compactions = new(int)
	}
	*p.Compactions++
}

// toolResult records a tool result's error flag when the stream carries one; a result without the
// flag says nothing either way.
func (p *StreamProfile) toolResult(marked, isError bool) {
	if !marked {
		return
	}
	if p.ToolErrors == nil {
		p.ToolErrors = new(int)
	}
	if isError {
		(*p.ToolErrors)++
	}
}

// Merge folds o into p: counts add up, peak context takes the maximum, time to first token keeps
// the first attempt that has one, and API time adds up.
func (p *StreamProfile) Merge(o StreamProfile) {
	if o.TimeToFirstToken != nil {
		p.recordTTFT(*o.TimeToFirstToken)
	}
	if o.APITime != nil {
		p.addAPI(*o.APITime)
	}
	if o.PeakContext != nil {
		p.recordPeak(*o.PeakContext)
	}
	if o.ToolCalls != nil {
		if p.ToolCalls == nil {
			p.ToolCalls = map[string]int{}
		}
		for name, n := range o.ToolCalls {
			p.ToolCalls[name] += n
		}
	}
	if o.ToolErrors != nil {
		if p.ToolErrors == nil {
			p.ToolErrors = new(int)
		}
		*p.ToolErrors += *o.ToolErrors
	}
	if o.Compactions != nil {
		if p.Compactions == nil {
			p.Compactions = new(int)
		}
		*p.Compactions += *o.Compactions
	}
}

// Recorded reports whether the stream recorded any part of the profile.
func (p StreamProfile) Recorded() bool {
	return p.TimeToFirstToken != nil || p.APITime != nil || p.PeakContext != nil ||
		p.ToolCalls != nil || p.ToolErrors != nil || p.Compactions != nil
}

// ProfileTotals is the reading-level rollup of the per-run stream profiles: tool call totals by
// tool, and the median and maximum peak context and median time to first token over the runs that
// recorded each, each with how many runs recorded it.
type ProfileTotals struct {
	ToolCalls           map[string]int `json:"tool_calls"` // nil when no run recorded tool calls
	ToolCallsRecorded   int            `json:"tool_calls_recorded"`
	PeakContextMedian   *float64       `json:"peak_context_median,omitempty"`
	PeakContextMax      *int64         `json:"peak_context_max,omitempty"`
	PeakContextRecorded int            `json:"peak_context_recorded"`
	TTFTMedian          *float64       `json:"ttft_median_seconds,omitempty"`
	TTFTRecorded        int            `json:"ttft_recorded"`
}

// tallyRunProfile rolls the cases' profiles up into the reading's totals, so a run and a rescore
// cannot disagree about the same case results.
func tallyRunProfile(cases []Result) ProfileTotals {
	var out ProfileTotals
	var peaks, ttfts []float64
	for _, c := range cases {
		p := c.Profile
		if p.ToolCalls != nil {
			out.ToolCallsRecorded++
			if out.ToolCalls == nil {
				out.ToolCalls = map[string]int{}
			}
			for name, n := range p.ToolCalls {
				out.ToolCalls[name] += n
			}
		}
		if p.PeakContext != nil {
			out.PeakContextRecorded++
			peaks = append(peaks, float64(*p.PeakContext))
			if out.PeakContextMax == nil || *p.PeakContext > *out.PeakContextMax {
				v := *p.PeakContext
				out.PeakContextMax = &v
			}
		}
		if p.TimeToFirstToken != nil {
			out.TTFTRecorded++
			ttfts = append(ttfts, *p.TimeToFirstToken)
		}
	}
	if out.PeakContextRecorded > 0 {
		median := medianOf(peaks)
		out.PeakContextMedian = &median
	}
	if out.TTFTRecorded > 0 {
		// The streams report milliseconds, so the median keeps that precision instead of the
		// averaging artifact of two per-run second values.
		median := math.Round(medianOf(ttfts)*1000) / 1000
		out.TTFTMedian = &median
	}
	return out
}

// medianOf is the middle value of the sorted input, or the average of the two middles when the
// count is even.
func medianOf(values []float64) float64 {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// runProfileSection renders the summary's Run profile section the way tokensSection renders the
// Tokens section: each metric names how many runs recorded it, and a metric no run recorded says
// so instead of printing a zero.
func runProfileSection(agg Aggregate) string {
	p := agg.Profile
	r := agg.Resources
	if p.ToolCallsRecorded == 0 && p.PeakContextRecorded == 0 && p.TTFTRecorded == 0 &&
		r.PeakRSSRecorded == 0 && r.CPURecorded == 0 && agg.Machine == nil {
		return "\n## Run profile\n\nnot recorded\n"
	}
	total := len(agg.Cases)
	var b strings.Builder
	b.WriteString("\n## Run profile\n\n")
	switch {
	case p.ToolCallsRecorded == 0:
		b.WriteString("tool calls: not recorded\n")
	case len(p.ToolCalls) == 0:
		fmt.Fprintf(&b, "tool calls (recorded: %d/%d runs): none\n", p.ToolCallsRecorded, total)
	default:
		fmt.Fprintf(&b, "tool calls (recorded: %d/%d runs):\n\n| tool | calls |\n|---|---|\n", p.ToolCallsRecorded, total)
		tools := make([]string, 0, len(p.ToolCalls))
		for name := range p.ToolCalls {
			tools = append(tools, name)
		}
		sort.Slice(tools, func(i, j int) bool {
			if p.ToolCalls[tools[i]] != p.ToolCalls[tools[j]] {
				return p.ToolCalls[tools[i]] > p.ToolCalls[tools[j]]
			}
			return tools[i] < tools[j]
		})
		for _, name := range tools {
			fmt.Fprintf(&b, "| %s | %d |\n", name, p.ToolCalls[name])
		}
		b.WriteString("\n")
	}
	if p.PeakContextRecorded == 0 {
		b.WriteString("peak context tokens: not recorded\n")
	} else {
		fmt.Fprintf(&b, "peak context tokens (recorded: %d/%d runs): median %s · max %d\n",
			p.PeakContextRecorded, total, formatProfileFloat(*p.PeakContextMedian), *p.PeakContextMax)
	}
	if p.TTFTRecorded == 0 {
		b.WriteString("time to first token: not recorded\n")
	} else {
		fmt.Fprintf(&b, "time to first token (recorded: %d/%d runs): median %s s\n",
			p.TTFTRecorded, total, formatProfileFloat(*p.TTFTMedian))
	}
	if r.PeakRSSRecorded == 0 {
		b.WriteString("peak RSS: not recorded\n")
	} else {
		fmt.Fprintf(&b, "peak RSS (recorded: %d/%d runs): median %s bytes · max %d bytes\n",
			r.PeakRSSRecorded, total, formatProfileFloat(*r.PeakRSSMedian), *r.PeakRSSMax)
	}
	if r.CPURecorded == 0 {
		b.WriteString("CPU seconds: not recorded\n")
	} else {
		fmt.Fprintf(&b, "CPU seconds (recorded: %d/%d runs): total %s s · median %s s\n",
			r.CPURecorded, total, formatProfileFloat(*r.CPUTotal), formatProfileFloat(*r.CPUMedian))
	}
	if m := agg.Machine; m != nil {
		fmt.Fprintf(&b, "machine at start: %d CPUs · %d bytes RAM · load average %s\n",
			m.CPUs, m.MemoryBytes, formatProfileFloat(m.LoadAverage))
	}
	return b.String()
}

// formatProfileFloat prints a profile number with the shortest representation that reads back.
func formatProfileFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}
