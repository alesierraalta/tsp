package bench

import (
	"errors"
	"fmt"
	"math"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// phaseNow is the clock the phase measurements read; tests pin it to assert exact numbers without
// sleeping, the way falsifyNow pins the falsify clock.
var phaseNow = time.Now

// Phases is the per-case-run breakdown of where the time went. Each field is a pointer: nil means
// the run predates phase recording (a rescored or older result), never a recorded zero. QueueWait
// is the wait from scheduling to the unit's start; Total is the unit's own time from start to
// finish, so queue wait is not part of it. Over retries, sessions and rounds the phases add into
// the same fields. Whatever Total holds that no named phase covers is Other, so the named phases
// always add up to the total. finish closes Total before it writes result.json, so the file on
// disk carries the same phases as the aggregate's case; the work finish does after the write
// (keeping or removing the workspace) stays outside the total.
type Phases struct {
	QueueWait  *float64 `json:"queue_wait_seconds,omitempty"`
	Scaffold   *float64 `json:"scaffold_seconds,omitempty"`
	Agent      *float64 `json:"agent_seconds,omitempty"`
	RetryWait  *float64 `json:"retry_wait_seconds,omitempty"`
	CatchCheck *float64 `json:"catch_check_seconds,omitempty"`
	Scoring    *float64 `json:"scoring_seconds,omitempty"`
	Total      *float64 `json:"total_seconds,omitempty"`
	// start is the unit's start on the phase clock, opened by runOnce and closed by finish into
	// Total before result.json is written. Unexported, so it never reaches JSON; the zero value
	// means no unit is open.
	start time.Time
}

// Other is whatever the total holds that no named phase covers: total minus scaffold, agent,
// retry wait, catch check and scoring. Queue wait is before the unit started, so it is not part
// of the total.
func (p Phases) Other() float64 {
	if p.Total == nil {
		return 0
	}
	other := *p.Total
	for _, v := range []*float64{p.Scaffold, p.Agent, p.RetryWait, p.CatchCheck, p.Scoring} {
		if v != nil {
			other -= *v
		}
	}
	return other
}

// Recorded reports whether any phase was recorded.
func (p Phases) Recorded() bool {
	return p.QueueWait != nil || p.Scaffold != nil || p.Agent != nil || p.RetryWait != nil ||
		p.CatchCheck != nil || p.Scoring != nil || p.Total != nil
}

// addTo adds s to a pointer field, recording it if it was nil.
func addTo(dst **float64, s float64) *float64 {
	if *dst == nil {
		v := s
		return &v
	}
	v := *(*dst) + s
	return &v
}

func (p *Phases) addQueueWait(s float64)  { p.QueueWait = addTo(&p.QueueWait, s) }
func (p *Phases) addScaffold(s float64)   { p.Scaffold = addTo(&p.Scaffold, s) }
func (p *Phases) addAgent(s float64)      { p.Agent = addTo(&p.Agent, s) }
func (p *Phases) addRetryWait(s float64)  { p.RetryWait = addTo(&p.RetryWait, s) }
func (p *Phases) addCatchCheck(s float64) { p.CatchCheck = addTo(&p.CatchCheck, s) }
func (p *Phases) addScoring(s float64)    { p.Scoring = addTo(&p.Scoring, s) }
func (p *Phases) setTotal(s float64)      { p.Total = &s }

// RetryCause classifies why one attempt was retried.
type RetryCause string

const (
	RetryTimeout     RetryCause = "timeout"
	RetryExitStatus  RetryCause = "exit status"
	RetryErrorResult RetryCause = "error result"
	RetryProvider    RetryCause = "provider error"
	RetryConnection  RetryCause = "connection error"
	RetryError       RetryCause = "error"
)

// classifyRetryCause determines why an attempt was retried from the agent result and the error.
// A timeout and an error result are known from the result itself; an error is classified by its
// text when it says so (a connection failure, a provider or rate-limit error), and otherwise by
// whether it is an exit status.
func classifyRetryCause(ar AgentResult, err error) RetryCause {
	if ar.TimedOut {
		return RetryTimeout
	}
	if ar.IsError {
		return RetryErrorResult
	}
	if err == nil {
		return RetryError
	}
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "connection") || strings.Contains(text, "connect") ||
		strings.Contains(text, "refused") || strings.Contains(text, "reset") ||
		strings.Contains(text, "timeout") || strings.Contains(text, "timed out"):
		return RetryConnection
	case strings.Contains(text, "rate limit") || strings.Contains(text, "provider") ||
		strings.Contains(text, "overloaded") || strings.Contains(text, "429") ||
		strings.Contains(text, "529") || strings.Contains(text, "503"):
		return RetryProvider
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return RetryExitStatus
	}
	return RetryError
}

// Retries records how many attempts were retried and the cause of each, in order. It replaces
// nothing the notes already say: the notes keep the human-readable "attempt N failed, retrying"
// line, and this records the structured count and causes.
type Retries struct {
	Count  int          `json:"count"`
	Causes []RetryCause `json:"causes,omitempty"`
}

// record adds one retry with its cause.
func (r *Retries) record(cause RetryCause) {
	r.Count++
	r.Causes = append(r.Causes, cause)
}

// TimeTotals is the reading-level rollup of the per-run phases: wall clock, effective parallelism,
// concurrency used, median/p90/maximum of unit total and agent seconds, and seconds by phase summed.
type TimeTotals struct {
	WallClock         *float64           `json:"wall_clock_seconds,omitempty"`
	EffectiveParallel *float64           `json:"effective_parallelism,omitempty"`
	Concurrency       *int               `json:"concurrency,omitempty"`
	UnitTotalMedian   *float64           `json:"unit_total_median_seconds,omitempty"`
	UnitTotalP90      *float64           `json:"unit_total_p90_seconds,omitempty"`
	UnitTotalMax      *float64           `json:"unit_total_max_seconds,omitempty"`
	AgentMedian       *float64           `json:"agent_median_seconds,omitempty"`
	AgentP90          *float64           `json:"agent_p90_seconds,omitempty"`
	AgentMax          *float64           `json:"agent_max_seconds,omitempty"`
	SecondsByPhase    map[string]float64 `json:"seconds_by_phase,omitempty"`
	Recorded          int                `json:"recorded"`
	Total             int                `json:"total"`
}

// tallyTime rolls the cases' phases up into the reading's time totals. p90 is the nearest rank:
// the smallest value such that at least 90% of the values are less than or equal to it. Effective
// parallelism is the sum of unit totals (each excluding its queue wait) divided by the wall clock.
func tallyTime(cases []Result, wallClock float64, concurrency int) TimeTotals {
	var out TimeTotals
	if concurrency > 0 {
		out.Concurrency = &concurrency
	}
	out.Total = len(cases)
	if wallClock > 0 {
		out.WallClock = &wallClock
	}
	var unitTotals, agentTimes []float64
	phaseSums := map[string]float64{}
	var sumNoQueue float64
	for _, c := range cases {
		p := c.Phases
		if !p.Recorded() {
			continue
		}
		out.Recorded++
		if p.Total != nil {
			unitTotals = append(unitTotals, *p.Total)
			sumNoQueue += *p.Total
		}
		if p.Agent != nil {
			agentTimes = append(agentTimes, *p.Agent)
		}
		if p.QueueWait != nil {
			phaseSums["queue_wait"] += *p.QueueWait
		}
		if p.Scaffold != nil {
			phaseSums["scaffold"] += *p.Scaffold
		}
		if p.Agent != nil {
			phaseSums["agent"] += *p.Agent
		}
		if p.RetryWait != nil {
			phaseSums["retry_wait"] += *p.RetryWait
		}
		if p.CatchCheck != nil {
			phaseSums["catch_check"] += *p.CatchCheck
		}
		if p.Scoring != nil {
			phaseSums["scoring"] += *p.Scoring
		}
		if p.Total != nil {
			phaseSums["total"] += *p.Total
		}
		if other := p.Other(); other != 0 {
			phaseSums["other"] += other
		}
	}
	if len(phaseSums) > 0 {
		out.SecondsByPhase = phaseSums
	}
	if out.WallClock != nil && sumNoQueue > 0 {
		eff := sumNoQueue / *out.WallClock
		out.EffectiveParallel = &eff
	}
	if len(unitTotals) > 0 {
		out.UnitTotalMedian = floatPtr(medianOf(unitTotals))
		out.UnitTotalP90 = floatPtr(p90Of(unitTotals))
		out.UnitTotalMax = floatPtr(maxOf(unitTotals))
	}
	if len(agentTimes) > 0 {
		out.AgentMedian = floatPtr(medianOf(agentTimes))
		out.AgentP90 = floatPtr(p90Of(agentTimes))
		out.AgentMax = floatPtr(maxOf(agentTimes))
	}
	return out
}

// p90Of returns the 90th percentile by the nearest rank method: the smallest value such that at
// least 90% of the values are less than or equal to it.
func p90Of(values []float64) float64 {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	rank := int(math.Ceil(0.9 * float64(len(sorted))))
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

func maxOf(values []float64) float64 {
	max := values[0]
	for _, v := range values[1:] {
		if v > max {
			max = v
		}
	}
	return max
}

func floatPtr(v float64) *float64 { return &v }

// timeSection renders the summary's Time section: the reading's wall clock, effective parallelism,
// concurrency, the phase sums, the unit and agent distributions, and the five slowest case-runs.
// A reading no run recorded phases says so instead of printing zeros.
func timeSection(agg Aggregate) string {
	t := agg.Time
	if t.Recorded == 0 {
		return "\n## Time\n\nnot recorded\n"
	}
	total := len(agg.Cases)
	var b strings.Builder
	b.WriteString("\n## Time\n\n")
	if t.WallClock != nil && t.EffectiveParallel != nil && t.Concurrency != nil {
		fmt.Fprintf(&b, "wall clock: %s s · concurrency: %d · effective parallelism: %s\n",
			formatProfileFloat(*t.WallClock), *t.Concurrency, formatProfileFloat(*t.EffectiveParallel))
	} else if t.WallClock != nil && t.Concurrency != nil {
		fmt.Fprintf(&b, "wall clock: %s s · concurrency: %d\n",
			formatProfileFloat(*t.WallClock), *t.Concurrency)
	}
	fmt.Fprintf(&b, "phases recorded: %d/%d case-runs\n\n", t.Recorded, total)
	if t.SecondsByPhase != nil {
		b.WriteString("| phase | seconds |\n|---|---|\n")
		for _, name := range []string{"queue_wait", "scaffold", "agent", "retry_wait", "catch_check", "scoring", "other", "total"} {
			if v, ok := t.SecondsByPhase[name]; ok {
				fmt.Fprintf(&b, "| %s | %s |\n", name, formatProfileFloat(v))
			}
		}
		b.WriteString("\n")
	}
	if t.UnitTotalMedian != nil {
		fmt.Fprintf(&b, "unit total: median %s s · p90 %s s · max %s s\n",
			formatProfileFloat(*t.UnitTotalMedian), formatProfileFloat(*t.UnitTotalP90), formatProfileFloat(*t.UnitTotalMax))
	}
	if t.AgentMedian != nil {
		fmt.Fprintf(&b, "agent seconds: median %s s · p90 %s s · max %s s\n",
			formatProfileFloat(*t.AgentMedian), formatProfileFloat(*t.AgentP90), formatProfileFloat(*t.AgentMax))
	}
	slowest := slowestCaseRuns(agg.Cases, 5)
	if len(slowest) > 0 {
		b.WriteString("\nfive slowest case-runs:\n\n| case | run | total s | agent s |\n|---|---|---|---|\n")
		for _, c := range slowest {
			agent := "not recorded"
			if c.Phases.Agent != nil {
				agent = formatProfileFloat(*c.Phases.Agent)
			}
			fmt.Fprintf(&b, "| %s | %d | %s | %s |\n", c.Case, c.Run, formatProfileFloat(*c.Phases.Total), agent)
		}
	}
	return b.String()
}

// slowestCaseRuns returns up to n case-runs with the largest recorded total, slowest first.
func slowestCaseRuns(cases []Result, n int) []Result {
	withTotal := make([]Result, 0, len(cases))
	for _, c := range cases {
		if c.Phases.Total != nil {
			withTotal = append(withTotal, c)
		}
	}
	sort.Slice(withTotal, func(i, j int) bool {
		return *withTotal[i].Phases.Total > *withTotal[j].Phases.Total
	})
	if len(withTotal) > n {
		withTotal = withTotal[:n]
	}
	return withTotal
}
