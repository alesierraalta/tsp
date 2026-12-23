package bench

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strings"
)

// The metric engine compares every recorded metric between two readings, not just caught.
// Each metric declares its unit, its good direction, and how it reads a single Result.
// Rates and ratios are recomputed as sum over sum inside each bootstrap resample, never as
// an average of per-case ratios: a per-case average lets a case with a tiny denominator
// dominate a rate it barely moved.

const (
	// metricBootstrapResamples and metricBootstrapSeed are fixed so a published interval is
	// reproducible, the same convention the caught comparison uses. The resample count is raised
	// to 600 per metric so the Bonferroni-adjusted tail (0.025/m of the draws) always rests on
	// at least about 15 draws, even when every declared metric has an interval.
	metricBootstrapResamples = 600 * 17 // enough for the adjusted tail at m = 17 metrics
	metricBootstrapSeed      = 767
	// metricMinPairedCases is the floor below which a resample has nothing to separate an arm
	// difference from one case's own noise.
	metricMinPairedCases = 5
	// metricMaxDroppedShare is the share of resamples with a zero denominator above which the
	// interval is not available: dropping more than this would bias the percentile bounds.
	metricMaxDroppedShare = 0.05
)

// metricDirection is which way a metric moves when the reading improves.
type metricDirection int

const (
	directionHigherBetter metricDirection = iota
	directionLowerBetter
	directionNeutral
)

func (d metricDirection) String() string {
	switch d {
	case directionHigherBetter:
		return "higher is better"
	case directionLowerBetter:
		return "lower is better"
	default:
		return "neutral"
	}
}

// caseFilter selects which cases a metric applies to.
type caseFilter int

const (
	caseAny    caseFilter = iota
	caseDefect            // non-control cases with keyed defects
	caseControl
)

// metricDef declares one metric: how it reads a Result, its unit, and its direction.
type metricDef struct {
	name      string
	unit      string
	direction metricDirection
	cases     caseFilter
	ratio     bool // true for rates and ratios: aggregate as sum(num)/sum(den), false for plain sums
	// read extracts numerator and denominator from one run. recorded is false when the run
	// did not record this metric (a nil pointer, an absent map, a zero-value usage struct).
	read func(r Result) (num, den float64, recorded bool)
}

// metricDefs is the one declared list of metrics bench compare reports. The order is the
// order the Metrics table prints them in.
var metricDefs = []metricDef{
	{
		name: "caught rate", unit: "caught/defects", direction: directionHigherBetter,
		cases: caseDefect, ratio: true,
		read: func(r Result) (float64, float64, bool) {
			return float64(r.Caught), float64(r.Total), r.Total > 0
		},
	},
	{
		name: "reported rate", unit: "found/defects", direction: directionHigherBetter,
		cases: caseDefect, ratio: true,
		read: func(r Result) (float64, float64, bool) {
			return float64(r.Found), float64(r.Total), r.Total > 0
		},
	},
	{
		name: "inventions per control run", unit: "rows/run", direction: directionLowerBetter,
		cases: caseControl, ratio: true,
		read: func(r Result) (float64, float64, bool) {
			return float64(r.ControlInventions), 1, true
		},
	},
	{
		name: "unmatched rows per defect run", unit: "rows/run", direction: directionLowerBetter,
		cases: caseDefect, ratio: true,
		read: func(r Result) (float64, float64, bool) {
			return float64(r.UnmatchedFindings), 1, true
		},
	},
	{
		name: "cost", unit: "USD", direction: directionLowerBetter,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			return r.CostUSD, 0, true
		},
	},
	{
		name: "cost per caught defect", unit: "USD/caught", direction: directionLowerBetter,
		cases: caseDefect, ratio: true,
		read: func(r Result) (float64, float64, bool) {
			// Recorded whenever the run has a cost, even when it caught nothing: the zero
			// denominator matters only for the whole resample, which is dropped and counted.
			// A case that cost money and caught nothing must raise this arm's cost per catch.
			return r.CostUSD, float64(r.Caught), true
		},
	},
	{
		name: "turns", unit: "turns", direction: directionNeutral,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			return float64(r.Turns), 0, true
		},
	},
	{
		name: "input tokens", unit: "tokens", direction: directionLowerBetter,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			return float64(r.Tokens.Input), 0, r.Tokens.HasUsage()
		},
	},
	{
		name: "output tokens", unit: "tokens", direction: directionLowerBetter,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			return float64(r.Tokens.Output), 0, r.Tokens.HasUsage()
		},
	},
	{
		name: "cache hit rate", unit: "cache_read/prompt", direction: directionHigherBetter,
		cases: caseAny, ratio: true,
		read: func(r Result) (float64, float64, bool) {
			if !r.Tokens.HasUsage() {
				return 0, 0, false
			}
			prompt := r.Tokens.Input + r.Tokens.CacheRead + r.Tokens.CacheWrite
			if prompt <= 0 {
				return 0, 0, false
			}
			return float64(r.Tokens.CacheRead), float64(prompt), true
		},
	},
	{
		name: "agent seconds", unit: "s", direction: directionLowerBetter,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			// Result.Seconds starts after the scaffold and ends before the final catch check and
			// scoring. It covers the agent, its retry waits and, with rounds, the checks between
			// rounds. Phases.Agent excludes retry waits, so the two fields measure different
			// quantities and must never be mixed inside one comparison: always read Seconds.
			if r.Seconds > 0 {
				return r.Seconds, 0, true
			}
			return 0, 0, false
		},
	},
	{
		name: "unit total seconds", unit: "s", direction: directionLowerBetter,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			if r.Phases.Total == nil {
				return 0, 0, false
			}
			return *r.Phases.Total, 0, true
		},
	},
	{
		name: "peak context", unit: "tokens", direction: directionNeutral,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			if r.Profile.PeakContext == nil {
				return 0, 0, false
			}
			return float64(*r.Profile.PeakContext), 0, true
		},
	},
	{
		name: "peak memory", unit: "bytes", direction: directionNeutral,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			if r.Resources.PeakRSSBytes == nil {
				return 0, 0, false
			}
			return float64(*r.Resources.PeakRSSBytes), 0, true
		},
	},
	{
		name: "CPU seconds", unit: "s", direction: directionNeutral,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			if r.Resources.CPUSeconds == nil {
				return 0, 0, false
			}
			return *r.Resources.CPUSeconds, 0, true
		},
	},
	{
		name: "tool calls", unit: "calls", direction: directionNeutral,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			if r.Profile.ToolCalls == nil {
				return 0, 0, false
			}
			total := 0
			for _, n := range r.Profile.ToolCalls {
				total += n
			}
			return float64(total), 0, true
		},
	},
	{
		name: "tool errors", unit: "errors", direction: directionLowerBetter,
		cases: caseAny, ratio: false,
		read: func(r Result) (float64, float64, bool) {
			if r.Profile.ToolErrors == nil {
				return 0, 0, false
			}
			return float64(*r.Profile.ToolErrors), 0, true
		},
	},
}

// metricCase is one case paired across both arms for one metric, with all of its runs summed.
type metricCase struct {
	beforeNum, beforeDen  float64
	afterNum, afterDen    float64
	beforeRuns, afterRuns int
}

// MetricComparison holds the comparison of one metric between two readings.
type MetricComparison struct {
	Name              string
	Unit              string
	Direction         metricDirection
	Before            float64
	After             float64
	Difference        float64
	Low, High         float64
	IntervalAvailable bool
	// AdjLow and AdjHigh are the Bonferroni-adjusted interval at level 1 - 0.05/m, where m is the
	// number of metrics with an interval in this table. Computed from the same draws as Low/High.
	AdjLow, AdjHigh      float64
	AdjIntervalAvailable bool
	PairedCases          int
	PairedRuns           int
	Dropped              int
	Verdict              string
	NotComparable        string // why a metric is not compared at all (e.g. usage version differs)
	// PointEstimateDefined is false when the point estimate cannot be computed: no paired case,
	// or a ratio whose arm has a zero denominator (an arm that caught nothing has no cost per
	// caught defect). Markdown prints no number for such a metric.
	PointEstimateDefined bool
}

// metricComputation is one metric's intermediate state between the two passes of compareMetrics.
type metricComputation struct {
	mc    MetricComparison
	def   metricDef
	cases []metricCase
	// draws are the sorted bootstrap differences, shared by the 95% and adjusted intervals.
	draws   []float64
	dropped int
}

// compareMetrics compares every declared metric between two readings. It runs in two passes: first
// every metric computes its paired cases and bootstrap draws; then, once the number m of metrics
// with an interval is known, each metric derives both the 95% and the Bonferroni-adjusted interval
// from the same draws and applies the verdict rule.
func compareMetrics(before, after Aggregate) []MetricComparison {
	bu := aggregateProvenance(before).UsageMetricsVersion
	au := aggregateProvenance(after).UsageMetricsVersion
	usageDiffers := bu != au

	comps := make([]metricComputation, 0, len(metricDefs))
	for _, def := range metricDefs {
		comps = append(comps, computeMetric(before, after, def, usageDiffers))
	}

	// m is the number of metrics with a valid interval; the Bonferroni level is 1 - 0.05/m.
	m := 0
	for _, c := range comps {
		if c.mc.IntervalAvailable {
			m++
		}
	}

	out := make([]MetricComparison, 0, len(comps))
	for _, c := range comps {
		mc := c.mc
		if mc.IntervalAvailable && m > 0 && len(c.draws) > 0 {
			alpha := 0.05 / float64(m)
			mc.AdjLow = percentile(c.draws, alpha/2)
			mc.AdjHigh = percentile(c.draws, 1-alpha/2)
			mc.AdjIntervalAvailable = true
			mc.Verdict = c.def.verdictAdjusted(mc.Difference, mc.Low, mc.High, mc.AdjLow, mc.AdjHigh)
		}
		out = append(out, mc)
	}
	return out
}

// computeMetric computes one metric's paired cases, point estimates and bootstrap draws. The
// verdict is set in the second pass of compareMetrics once m is known.
func computeMetric(before, after Aggregate, def metricDef, usageDiffers bool) metricComputation {
	mc := MetricComparison{
		Name: def.name, Unit: def.unit, Direction: def.direction,
	}
	comp := metricComputation{mc: mc, def: def}
	// Cache hit rate changed formula with usage metrics version 2: across versions it is not
	// comparable and says why, keeping the existing note's behaviour.
	if def.name == "cache hit rate" && usageDiffers {
		comp.mc.Verdict = "not comparable"
		comp.mc.NotComparable = fmt.Sprintf("usage metrics version differs (%d → %d); cache_hit_rate is computed under different formulas",
			aggregateProvenance(before).UsageMetricsVersion, aggregateProvenance(after).UsageMetricsVersion)
		return comp
	}

	byBefore, byAfter := runsByCase(before.Cases), runsByCase(after.Cases)

	// If either arm recorded the metric nowhere, the verdict is "not recorded" with no number invented.
	if !anyRecorded(byBefore, def) || !anyRecorded(byAfter, def) {
		comp.mc.Verdict = "not recorded"
		return comp
	}

	// Pair cases where both arms recorded the metric. A case is excluded when either arm has a
	// failed or invalid run for it, following the same exclusion the caught comparison applies.
	var cases []metricCase
	var pairedRuns int
	for _, name := range unionCaseNames(byBefore, byAfter) {
		rb, ra := byBefore[name], byAfter[name]
		if !caseMatches(def.cases, rb, ra) {
			continue
		}
		if !runsValid(rb) || !runsValid(ra) {
			continue
		}
		var bNum, bDen, aNum, aDen float64
		var bRuns, aRuns int
		bRecorded, aRecorded := false, false
		for _, r := range rb {
			num, den, rec := def.read(r)
			if rec {
				bNum += num
				bDen += den
				bRuns++
				bRecorded = true
			}
		}
		for _, r := range ra {
			num, den, rec := def.read(r)
			if rec {
				aNum += num
				aDen += den
				aRuns++
				aRecorded = true
			}
		}
		if !bRecorded || !aRecorded {
			continue
		}
		// A zero denominator in one arm does not exclude the case: the cost was still paid. The
		// zero-denominator check belongs to the whole resample, which is already dropped and counted.
		cases = append(cases, metricCase{
			beforeNum: bNum, beforeDen: bDen, afterNum: aNum, afterDen: aDen,
			beforeRuns: bRuns, afterRuns: aRuns,
		})
		pairedRuns += bRuns + aRuns
	}

	comp.cases = cases
	comp.mc.PairedCases = len(cases)
	comp.mc.PairedRuns = pairedRuns

	// Point estimates: sum over sum for ratios, mean per recorded run for other metrics. An
	// estimate that cannot be computed (no paired case, or a zero denominator for a ratio) is
	// undefined, not zero: the table prints no number for it.
	bEst, bOK := def.aggregate(cases, true)
	aEst, aOK := def.aggregate(cases, false)
	comp.mc.Before = bEst
	comp.mc.After = aEst
	comp.mc.PointEstimateDefined = bOK && aOK
	if comp.mc.PointEstimateDefined {
		comp.mc.Difference = aEst - bEst
	}

	if len(cases) < metricMinPairedCases {
		comp.mc.Verdict = "too few cases"
		return comp
	}

	draws, dropped, ok := def.intervalDraws(cases, metricBootstrapResamples)
	comp.draws = draws
	comp.dropped = dropped
	comp.mc.Dropped = dropped
	if !ok {
		comp.mc.Verdict = "interval unavailable"
		return comp
	}
	comp.mc.IntervalAvailable = true
	comp.mc.Low = percentile(draws, 0.025)
	comp.mc.High = percentile(draws, 0.975)
	return comp
}

// anyRecorded reports whether at least one run in the arm recorded the metric.
func anyRecorded(byCase map[string][]Result, def metricDef) bool {
	for _, runs := range byCase {
		for _, r := range runs {
			if _, _, rec := def.read(r); rec {
				return true
			}
		}
	}
	return false
}

// caseMatches reports whether a case pair belongs to the metric's case filter.
func caseMatches(filter caseFilter, rb, ra []Result) bool {
	control := hasControl(rb) || hasControl(ra)
	switch filter {
	case caseDefect:
		return !control
	case caseControl:
		return control
	default:
		return true
	}
}

// runsValid reports whether every run of a case is scoreable: a failed or invalid run makes the
// whole case unscoreable, the same exclusion the caught comparison applies.
func runsValid(results []Result) bool {
	if len(results) == 0 {
		return false
	}
	for _, r := range results {
		if r.Failed || r.Invalid {
			return false
		}
	}
	return true
}

// aggregate computes the point estimate over the paired cases. Ratios use sum over sum;
// non-ratio metrics use the mean per recorded run (sum of values over number of recorded runs),
// so an arm that recorded the metric in fewer runs is not penalised by a lower sum. The second
// return is false when the estimate is undefined and must not be printed as a number: no paired
// case, a ratio whose arm has a zero denominator (an arm that caught nothing has no cost per
// caught defect), or no recorded run.
func (def metricDef) aggregate(cases []metricCase, before bool) (float64, bool) {
	var num, den float64
	var runs int
	for _, c := range cases {
		if before {
			num += c.beforeNum
			den += c.beforeDen
			runs += c.beforeRuns
		} else {
			num += c.afterNum
			den += c.afterDen
			runs += c.afterRuns
		}
	}
	if len(cases) == 0 {
		return 0, false
	}
	if def.ratio {
		if den <= 0 {
			return 0, false
		}
		return num / den, true
	}
	if runs == 0 {
		return 0, false
	}
	return num / float64(runs), true
}

// intervalDraws computes the bootstrap draws of the difference over paired resampled cases. Both
// arms draw the same case in a replicate, so a difference between the arms is what varies, never
// which case was drawn. Ratios are sum over sum; non-ratio metrics are the mean per recorded run
// (sum over number of recorded runs in the resample). A resample with a zero denominator is dropped
// and counted; if more than 5% are dropped the interval is not available. The caller derives both
// the 95% and the Bonferroni-adjusted interval from these same sorted draws.
func (def metricDef) intervalDraws(cases []metricCase, resamples int) (draws []float64, dropped int, ok bool) {
	rng := rand.New(rand.NewSource(metricBootstrapSeed))
	draws = make([]float64, 0, resamples)
	for i := 0; i < resamples; i++ {
		var bNum, bDen, aNum, aDen float64
		var bRuns, aRuns int
		for range cases {
			c := cases[rng.Intn(len(cases))]
			bNum += c.beforeNum
			bDen += c.beforeDen
			bRuns += c.beforeRuns
			aNum += c.afterNum
			aDen += c.afterDen
			aRuns += c.afterRuns
		}
		var b, a float64
		if def.ratio {
			if bDen <= 0 || aDen <= 0 {
				dropped++
				continue
			}
			b = bNum / bDen
			a = aNum / aDen
		} else {
			if bRuns == 0 || aRuns == 0 {
				dropped++
				continue
			}
			b = bNum / float64(bRuns)
			a = aNum / float64(aRuns)
		}
		draws = append(draws, a-b)
	}
	if float64(dropped)/float64(resamples) > metricMaxDroppedShare {
		return nil, dropped, false
	}
	slices.Sort(draws)
	return draws, dropped, true
}

// excludesZero reports whether the interval [low, high] excludes zero beyond float noise. A
// difference of mathematically equal quantities computed from different float sums (a mean of
// 0.10 and 0.20 against a mean of 0.15 and 0.15 is the same 0.15) lands within an ulp or two of
// zero; that noise must not earn a verdict of better, worse or changed.
func excludesZero(low, high float64) bool {
	tol := 1e-9 * math.Max(1, math.Max(math.Abs(low), math.Abs(high)))
	return low > tol || high < -tol
}

// verdict maps the adjusted interval and the declared direction to a verdict word. When only the
// 95% interval excludes zero but the Bonferroni-adjusted one does not, the verdict is "unclear":
// the difference crosses the line alone, not once all m metrics are counted.
func (def metricDef) verdictAdjusted(difference, low95, high95, lowAdj, highAdj float64) string {
	if excludesZero(lowAdj, highAdj) {
		if def.direction == directionNeutral {
			return "changed"
		}
		positive := lowAdj > 0 // after > before
		if (positive && def.direction == directionHigherBetter) || (!positive && def.direction == directionLowerBetter) {
			return "better"
		}
		return "worse"
	}
	// The adjusted interval contains zero. If the 95% one excludes it, the crossing is chance-level
	// once all metrics are counted: "unclear".
	if excludesZero(low95, high95) {
		return "unclear"
	}
	return "within noise"
}

// metricsMarkdown renders the Metrics section: a table of every metric, then the summary that
// states how many received a verdict, the multiple-comparisons caveat with the Bonferroni
// adjustment, the "unclear" explanation, and the machine-load caveat for seconds.
func (c Comparison) metricsMarkdown() string {
	if len(c.Metrics) == 0 {
		return ""
	}
	var w strings.Builder
	w.WriteString("## Metrics\n\n")
	w.WriteString("| metric | unit | direction | before | after | diff | 95% interval | adj. interval | cases | runs | verdict |\n")
	w.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
	verdicts := 0
	m := 0 // number of metrics with an interval in this table
	for _, metric := range c.Metrics {
		if metric.IntervalAvailable {
			m++
		}
		if metric.Verdict == "better" || metric.Verdict == "worse" || metric.Verdict == "within noise" || metric.Verdict == "changed" || metric.Verdict == "unclear" {
			verdicts++
		}
		before, after, diff, interval, adjInterval := "-", "-", "-", "-", "-"
		if metric.Verdict != "not recorded" && metric.Verdict != "not comparable" && metric.PointEstimateDefined {
			before = formatMetricValue(metric.Before, metric.Unit)
			after = formatMetricValue(metric.After, metric.Unit)
			diff = formatMetricSigned(metric.Difference, metric.Unit)
			if metric.IntervalAvailable {
				interval = fmt.Sprintf("[%s, %s]", formatMetricSigned(metric.Low, metric.Unit), formatMetricSigned(metric.High, metric.Unit))
			}
			if metric.AdjIntervalAvailable {
				adjInterval = fmt.Sprintf("[%s, %s]", formatMetricSigned(metric.AdjLow, metric.Unit), formatMetricSigned(metric.AdjHigh, metric.Unit))
			}
		}
		cases, runs := "-", "-"
		if metric.PairedCases > 0 {
			cases = fmt.Sprintf("%d", metric.PairedCases)
			runs = fmt.Sprintf("%d", metric.PairedRuns)
		}
		verdict := metric.Verdict
		if metric.NotComparable != "" {
			verdict += " (" + metric.NotComparable + ")"
		}
		fmt.Fprintf(&w, "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			metric.Name, metric.Unit, metric.Direction, before, after, diff, interval, adjInterval, cases, runs, verdict)
	}
	total := len(c.Metrics)
	if m > 0 {
		adjLevel := 1 - 0.05/float64(m)
		fmt.Fprintf(&w, "\n%d of %d metrics received a verdict. At 95%% confidence about 1 in 20 comparisons crosses the line by chance: expected %.1f of %d. ",
			verdicts, total, float64(verdicts)/20.0, verdicts)
		fmt.Fprintf(&w, "The adjusted interval uses level %.4f (Bonferroni over %d metrics with an interval); a verdict of better, worse or changed requires it to exclude zero. ", adjLevel, m)
	}
	if hasUnclear(c.Metrics) {
		w.WriteString("\"unclear\" means the 95% interval crosses the line alone, not once all metrics are counted.\n")
	} else {
		w.WriteString("\n")
	}
	if c.hasSecondsMetric() {
		w.WriteString(c.machineCaveat())
	}
	w.WriteString(c.duplicateTotalsNote())
	return w.String()
}

// hasUnclear reports whether any metric received the "unclear" verdict.
func hasUnclear(metrics []MetricComparison) bool {
	for _, m := range metrics {
		if m.Verdict == "unclear" {
			return true
		}
	}
	return false
}

// hasSecondsMetric reports whether any metric compares seconds, which are only comparable on a
// machine under similar load.
func (c Comparison) hasSecondsMetric() bool {
	for _, m := range c.Metrics {
		if m.Unit == "s" && m.PairedCases > 0 {
			return true
		}
	}
	return false
}

// machineCaveat prints both machines' CPU count and load average when recorded, because seconds
// are only comparable on a machine under similar load.
func (c Comparison) machineCaveat() string {
	bm, am := c.Before.Machine, c.After.Machine
	if bm == nil && am == nil {
		return "note: seconds are only comparable on a machine under similar load; neither reading recorded its machine.\n"
	}
	var parts []string
	if bm != nil {
		parts = append(parts, fmt.Sprintf("before: %d CPUs, load %.2f", bm.CPUs, bm.LoadAverage))
	} else {
		parts = append(parts, "before: machine not recorded")
	}
	if am != nil {
		parts = append(parts, fmt.Sprintf("after: %d CPUs, load %.2f", am.CPUs, am.LoadAverage))
	} else {
		parts = append(parts, "after: machine not recorded")
	}
	return "note: seconds are only comparable on a machine under similar load (" + strings.Join(parts, " · ") + ").\n"
}

// duplicateTotalsNote names the existing totals row that now duplicates a metric with less
// information, instead of removing it.
func (c Comparison) duplicateTotalsNote() string {
	var notes []string
	if hasPlans(c.Before) && hasPlans(c.After) {
		if c.hasMetric("turns") && c.hasMetric("cost") {
			notes = append(notes, "the totals line below duplicates the turns and cost metrics with less information; the Metrics table carries them with intervals")
		}
	}
	if len(notes) == 0 {
		return ""
	}
	return "note: " + strings.Join(notes, "; ") + ".\n"
}

// hasMetric reports whether the comparison carries a metric with the given name.
func (c Comparison) hasMetric(name string) bool {
	for _, m := range c.Metrics {
		if m.Name == name {
			return true
		}
	}
	return false
}

// formatMetricValue formats a metric value for the table. Small amounts use four significant
// digits so a difference of a fraction of a cent is visible; larger amounts use three decimals.
func formatMetricValue(v float64, unit string) string {
	if unit == "USD" || unit == "USD/caught" {
		return formatUSD(v)
	}
	if unit == "bytes" {
		return formatBytes(int64(v))
	}
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.3f", v)
}

// formatUSD formats a dollar amount with four significant digits for small values, so cost per
// caught defect differences like $0.007 vs $0.008 are visible.
func formatUSD(v float64) string {
	a := math.Abs(v)
	if a > 0 && a < 1 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.3f", v)
}

// formatMetricSigned formats a signed metric value for the diff and interval columns. A zero
// bound prints as 0, not +0; negative dollar amounts print as -$1.096, not $-1.096.
func formatMetricSigned(v float64, unit string) string {
	if v == 0 {
		return "0"
	}
	if unit == "USD" || unit == "USD/caught" {
		if v < 0 {
			return "-" + formatUSD(-v)
		}
		return "+" + formatUSD(v)
	}
	if unit == "bytes" {
		if v < 0 {
			return "-" + formatBytes(int64(-v))
		}
		return "+" + formatBytes(int64(v))
	}
	if v == float64(int64(v)) {
		return fmt.Sprintf("%+d", int64(v))
	}
	return fmt.Sprintf("%+.3f", v)
}
