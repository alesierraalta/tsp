package bench

import (
	"path/filepath"
	"strings"
	"testing"
)

// metricProvenance returns a provenance both arms of a metric test can share.
func metricProvenance() Provenance {
	return comparisonProvenance()
}

// metricAggregate builds an aggregate over the given cases with the shared provenance.
func metricAggregate(cases ...Result) Aggregate {
	p := metricProvenance()
	return Aggregate{Corpus: p.Corpus, Provenance: p, Cases: cases}
}

// defectCase builds a non-control defect case result.
func defectCase(name string, total, caught, found int) Result {
	return Result{Case: name, Total: total, Caught: caught, Found: found, PlanFound: true}
}

// controlCase builds a clean control case result.
func controlCase(name string, inventions int) Result {
	return Result{Case: name, Control: true, ControlInventions: inventions, PlanFound: true}
}

func findMetric(t *testing.T, cmp Comparison, name string) *MetricComparison {
	t.Helper()
	for i := range cmp.Metrics {
		if cmp.Metrics[i].Name == name {
			return &cmp.Metrics[i]
		}
	}
	t.Fatalf("metric %q not found in %d metrics", name, len(cmp.Metrics))
	return nil
}

func compareDirs(t *testing.T, before, after Aggregate) Comparison {
	t.Helper()
	b := writeAggregate(t, filepath.Join(t.TempDir(), "before"), before)
	a := writeAggregate(t, filepath.Join(t.TempDir(), "after"), after)
	cmp, err := Compare(b, a)
	if err != nil {
		t.Fatal(err)
	}
	return cmp
}

// Six cases where the after arm caught every defect and the before arm caught almost none:
// equal denominators keep the sum-over-sum ratio monotone in the per-case differences.
func TestMetricVerdictBetter(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 0, 0), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 0, 0), defectCase("e", 2, 1, 1), defectCase("f", 2, 0, 0),
	)
	after := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 2, 2), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 2, 2), defectCase("e", 2, 2, 2), defectCase("f", 2, 2, 2),
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "caught rate")
	if m.Verdict != "better" {
		t.Fatalf("caught rate verdict = %q, want better (diff=%+.3f interval=[%+.3f,%+.3f] cases=%d)",
			m.Verdict, m.Difference, m.Low, m.High, m.PairedCases)
	}
	if m.PairedCases != 6 {
		t.Fatalf("paired cases = %d, want 6", m.PairedCases)
	}
}

// The mirror image: the after arm caught nothing, the before arm caught everything.
func TestMetricVerdictWorse(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 2, 2), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 2, 2), defectCase("e", 2, 2, 2), defectCase("f", 2, 2, 2),
	)
	after := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 0, 0), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 0, 0), defectCase("e", 2, 1, 1), defectCase("f", 2, 0, 0),
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "caught rate")
	if m.Verdict != "worse" {
		t.Fatalf("caught rate verdict = %q, want worse (diff=%+.3f interval=[%+.3f,%+.3f])",
			m.Verdict, m.Difference, m.Low, m.High)
	}
}

// Half the cases improve, half regress: the interval straddles zero.
func TestMetricVerdictWithinNoise(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 2, 2), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 0, 0), defectCase("e", 2, 2, 2), defectCase("f", 2, 1, 1),
	)
	after := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 0, 0), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 2, 2), defectCase("e", 2, 0, 0), defectCase("f", 2, 1, 1),
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "caught rate")
	if m.Verdict != "within noise" {
		t.Fatalf("caught rate verdict = %q, want within noise (diff=%+.3f interval=[%+.3f,%+.3f])",
			m.Verdict, m.Difference, m.Low, m.High)
	}
}

// A neutral metric that moves consistently reads "changed", never better or worse.
func TestMetricVerdictChanged(t *testing.T) {
	beforeCases := []Result{
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	}
	afterCases := []Result{
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	}
	peakBefore, peakAfter := int64(1000), int64(2000)
	for i := range beforeCases {
		beforeCases[i].Profile.PeakContext = &peakBefore
	}
	for i := range afterCases {
		afterCases[i].Profile.PeakContext = &peakAfter
	}
	cmp := compareDirs(t, metricAggregate(beforeCases...), metricAggregate(afterCases...))
	m := findMetric(t, cmp, "peak context")
	if m.Verdict != "changed" {
		t.Fatalf("peak context verdict = %q, want changed (diff=%+.3f interval=[%+.3f,%+.3f])",
			m.Verdict, m.Difference, m.Low, m.High)
	}
}

// A metric no run in one arm recorded reads "not recorded", with no number invented.
func TestMetricVerdictNotRecorded(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	)
	after := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	)
	peak := int64(1000)
	for i := range after.Cases {
		after.Cases[i].Profile.PeakContext = &peak
	}
	// before has no PeakContext recorded anywhere
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "peak context")
	if m.Verdict != "not recorded" {
		t.Fatalf("peak context verdict = %q, want not recorded", m.Verdict)
	}
}

// Fewer than five paired cases gives "too few cases" and no interval.
func TestMetricVerdictTooFewCases(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 0, 0), defectCase("c", 2, 0, 0),
	)
	after := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 2, 2), defectCase("c", 2, 2, 2),
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "caught rate")
	if m.Verdict != "too few cases" {
		t.Fatalf("caught rate verdict = %q, want too few cases (paired=%d)", m.Verdict, m.PairedCases)
	}
	if m.IntervalAvailable {
		t.Fatal("interval must not be available with fewer than 5 paired cases")
	}
}

// A lower-is-better metric that drops reads "better".
func TestMetricLowerIsBetterDropReadsBetter(t *testing.T) {
	beforeCases := []Result{
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	}
	afterCases := []Result{
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	}
	for i := range beforeCases {
		beforeCases[i].CostUSD = 10.0
	}
	for i := range afterCases {
		afterCases[i].CostUSD = 5.0
	}
	cmp := compareDirs(t, metricAggregate(beforeCases...), metricAggregate(afterCases...))
	m := findMetric(t, cmp, "cost")
	if m.Verdict != "better" {
		t.Fatalf("cost verdict = %q, want better (diff=%+.3f interval=[%+.3f,%+.3f])",
			m.Verdict, m.Difference, m.Low, m.High)
	}
}

// A metric recorded on only some cases pairs only those cases.
func TestMetricPairsOnlyCasesWhereBothRecorded(t *testing.T) {
	beforeCases := []Result{
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	}
	afterCases := []Result{
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	}
	// Only cases a, b, c, d, e record peak context; f does not in either arm.
	peak := int64(1000)
	for i := 0; i < 5; i++ {
		beforeCases[i].Profile.PeakContext = &peak
		afterCases[i].Profile.PeakContext = &peak
	}
	cmp := compareDirs(t, metricAggregate(beforeCases...), metricAggregate(afterCases...))
	m := findMetric(t, cmp, "peak context")
	if m.PairedCases != 5 {
		t.Fatalf("paired cases = %d, want 5 (only cases where both arms recorded)", m.PairedCases)
	}
}

// A ratio is sum over sum, not an average of per-case ratios. Here averaging per-case
// caught rates gives a lower after rate, but sum over sum gives a higher one: the small
// cases (where the rate dropped) weigh equally in an average but barely in a sum over sum.
func TestMetricRatioIsSumOverSum(t *testing.T) {
	// Small cases: Total=1, caught 1→0 (rate 1.0→0.0, a big drop per case).
	// Large cases: Total=1000, caught 100→900 (rate 0.1→0.9, a big rise per case).
	// Average of per-case rates: before (1+1+1+0.1+0.1+0.1)/6 ≈ 0.55, after (0+0+0+0.9+0.9+0.9)/6 ≈ 0.45 → after lower.
	// Sum over sum: before (1+1+1+100+100+100)/(1+1+1+1000+1000+1000) = 303/3003 ≈ 0.101,
	//               after  (0+0+0+900+900+900)/(1+1+1+1000+1000+1000) = 2700/3003 ≈ 0.899 → after higher.
	before := metricAggregate(
		defectCase("a", 1, 1, 1), defectCase("b", 1, 1, 1), defectCase("c", 1, 1, 1),
		defectCase("d", 1000, 100, 100), defectCase("e", 1000, 100, 100), defectCase("f", 1000, 100, 100),
	)
	after := metricAggregate(
		defectCase("a", 1, 0, 0), defectCase("b", 1, 0, 0), defectCase("c", 1, 0, 0),
		defectCase("d", 1000, 900, 900), defectCase("e", 1000, 900, 900), defectCase("f", 1000, 900, 900),
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "caught rate")
	// Sum over sum: before ≈ 0.101, after ≈ 0.899 → the difference is strongly positive.
	// An average of per-case ratios would give the opposite sign. The verdict may be "unclear"
	// after the Bonferroni adjustment, but the difference itself proves the aggregation rule.
	if m.Difference <= 0 {
		t.Fatalf("difference = %+.3f, want positive (sum over sum, not average of ratios)", m.Difference)
	}
}

// The same input gives the same interval twice: the seed is fixed.
func TestMetricIntervalIsDeterministic(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 1, 1), defectCase("c", 2, 0, 0),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 0, 0), defectCase("f", 2, 1, 1),
	)
	after := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 2, 2), defectCase("f", 2, 1, 1),
	)
	cmp1 := compareDirs(t, before, after)
	cmp2 := compareDirs(t, before, after)
	m1 := findMetric(t, cmp1, "caught rate")
	m2 := findMetric(t, cmp2, "caught rate")
	if m1.Low != m2.Low || m1.High != m2.High {
		t.Fatalf("interval not deterministic: [%+.3f,%+.3f] vs [%+.3f,%+.3f]",
			m1.Low, m1.High, m2.Low, m2.High)
	}
}

// Comparing an aggregate with itself gives zero differences and no better or worse.
func TestMetricSelfComparisonGivesZeroDiff(t *testing.T) {
	cases := []Result{
		defectCase("a", 2, 1, 1), defectCase("b", 2, 0, 0), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 0, 0), defectCase("f", 2, 2, 2),
	}
	for i := range cases {
		cases[i].CostUSD = 3.0
		cases[i].Turns = 10
	}
	agg := metricAggregate(cases...)
	cmp := compareDirs(t, agg, agg)
	for _, m := range cmp.Metrics {
		if m.Verdict == "better" || m.Verdict == "worse" {
			t.Fatalf("self-comparison of %s gave verdict %q (diff=%+.3f)", m.Name, m.Verdict, m.Difference)
		}
		if m.IntervalAvailable && (m.Low < 0 || m.High > 0) {
			// A self-comparison should have both bounds at or near zero.
			if m.Low != 0 || m.High != 0 {
				t.Fatalf("self-comparison of %s gave interval [%+.3f,%+.3f], want [0,0]", m.Name, m.Low, m.High)
			}
		}
	}
}

// A failed or invalid run excludes its case from the metric pairing, following the
// same exclusion the caught comparison applies.
func TestMetricExcludesFailedRuns(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 0, 0), defectCase("c", 2, 0, 0),
		defectCase("d", 2, 0, 0), defectCase("e", 2, 0, 0),
		Result{Case: "f", Total: 2, Failed: true, FailReason: "exit 1"},
	)
	after := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 2, 2), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 2, 2), defectCase("e", 2, 2, 2),
		defectCase("f", 2, 2, 2),
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "caught rate")
	// Case f failed before, so it is excluded: 5 paired cases (exactly at the floor).
	if m.PairedCases != 5 {
		t.Fatalf("paired cases = %d, want 5 (case f excluded because it failed before)", m.PairedCases)
	}
}

// Control cases are paired for control metrics and excluded from defect metrics.
func TestMetricControlAndDefectPairing(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1),
		controlCase("ctrl1", 2), controlCase("ctrl2", 1), controlCase("ctrl3", 0),
		controlCase("ctrl4", 1), controlCase("ctrl5", 2),
	)
	after := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 2, 2), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 2, 2), defectCase("e", 2, 2, 2),
		controlCase("ctrl1", 0), controlCase("ctrl2", 0), controlCase("ctrl3", 0),
		controlCase("ctrl4", 0), controlCase("ctrl5", 0),
	)
	cmp := compareDirs(t, before, after)

	caught := findMetric(t, cmp, "caught rate")
	if caught.PairedCases != 5 {
		t.Fatalf("caught rate paired cases = %d, want 5 (controls excluded)", caught.PairedCases)
	}

	inv := findMetric(t, cmp, "inventions per control run")
	if inv.PairedCases != 5 {
		t.Fatalf("inventions paired cases = %d, want 5 (defects excluded)", inv.PairedCases)
	}
	if inv.Verdict != "better" {
		t.Fatalf("inventions verdict = %q, want better (inventions dropped to zero)", inv.Verdict)
	}
}

// When usage_metrics_version differs, cache hit rate is not compared and says why.
func TestMetricCacheHitRateNotComparedAcrossUsageVersions(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1),
	)
	after := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1),
	)
	// Record tokens on all cases in both arms.
	for i := range before.Cases {
		before.Cases[i].Tokens = Tokens{Recorded: true, Input: 100, CacheRead: 50, CacheWrite: 10}
	}
	for i := range after.Cases {
		after.Cases[i].Tokens = Tokens{Recorded: true, Input: 100, CacheRead: 80, CacheWrite: 5}
	}
	// Change the usage metrics version on the after arm.
	after.Provenance.UsageMetricsVersion = 1

	b := writeAggregate(t, filepath.Join(t.TempDir(), "before"), before)
	a := writeAggregate(t, filepath.Join(t.TempDir(), "after"), after)
	cmp, err := Compare(b, a)
	if err != nil {
		t.Fatal(err)
	}
	m := findMetric(t, cmp, "cache hit rate")
	if m.Verdict != "not comparable" {
		t.Fatalf("cache hit rate verdict = %q, want not comparable", m.Verdict)
	}
	if m.NotComparable == "" {
		t.Fatal("cache hit rate must carry a reason for not being comparable")
	}
	md := cmp.Markdown()
	if !strings.Contains(md, "usage metrics version differs") {
		t.Fatalf("markdown must keep the existing usage-metrics note:\n%s", md)
	}
}

// The Metrics section is placed first in the Markdown output, before the existing totals.
func TestMetricsSectionPlacedFirst(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 0, 0), defectCase("c", 2, 0, 0),
		defectCase("d", 2, 0, 0), defectCase("e", 2, 0, 0),
	)
	after := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 2, 2), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 2, 2), defectCase("e", 2, 2, 2),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	metricsIdx := strings.Index(md, "## Metrics")
	totalsIdx := strings.Index(md, "reported (defect-runs):")
	if metricsIdx < 0 {
		t.Fatalf("markdown must contain a ## Metrics section:\n%s", md)
	}
	if totalsIdx < 0 {
		t.Fatalf("markdown must keep the existing totals line:\n%s", md)
	}
	if metricsIdx > totalsIdx {
		t.Fatalf("## Metrics must be placed before the existing totals:\n%s", md)
	}
}

// The page states how many metrics received a verdict and the multiple-comparisons caveat.
func TestMetricsSummaryStatesVerdictCountAndChance(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 0, 0), defectCase("c", 2, 0, 0),
		defectCase("d", 2, 0, 0), defectCase("e", 2, 0, 0),
	)
	after := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 2, 2), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 2, 2), defectCase("e", 2, 2, 2),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "received a verdict") {
		t.Fatalf("markdown must state how many metrics received a verdict:\n%s", md)
	}
	if !strings.Contains(md, "1 in 20") {
		t.Fatalf("markdown must state the 1-in-20 chance caveat:\n%s", md)
	}
}

// Seconds carry a machine-load caveat, printing both machines' CPU count and load when recorded.
func TestMetricsSecondsMachineCaveat(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1),
	)
	after := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1),
	)
	agentBefore, agentAfter := 10.0, 12.0
	totalBefore, totalAfter := 15.0, 18.0
	for i := range before.Cases {
		before.Cases[i].Phases.Agent = &agentBefore
		before.Cases[i].Phases.Total = &totalBefore
	}
	for i := range after.Cases {
		after.Cases[i].Phases.Agent = &agentAfter
		after.Cases[i].Phases.Total = &totalAfter
	}
	before.Machine = &MachineInfo{CPUs: 8, LoadAverage: 0.5}
	after.Machine = &MachineInfo{CPUs: 16, LoadAverage: 2.0}

	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "similar load") {
		t.Fatalf("markdown must carry the machine-load caveat for seconds:\n%s", md)
	}
	if !strings.Contains(md, "8 CPUs") || !strings.Contains(md, "16 CPUs") {
		t.Fatalf("markdown must print both machines' CPU count:\n%s", md)
	}
}

// An existing totals row that duplicates a metric with less information is called out,
// not silently removed.
func TestMetricsNotesDuplicatedTotalsRow(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1),
	)
	after := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1),
	)
	for i := range before.Cases {
		before.Cases[i].CostUSD = 1.0
		before.Cases[i].Turns = 5
	}
	for i := range after.Cases {
		after.Cases[i].CostUSD = 2.0
		after.Cases[i].Turns = 8
	}
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "duplicat") {
		t.Fatalf("markdown must note that an existing totals row duplicates a metric:\n%s", md)
	}
}

// Defect 1: non-ratio metrics must use the mean per recorded run, not a plain sum. When one arm
// recorded the metric in fewer runs of a case, its sum is lower and reads "better" with no real
// change. Identical values per run, one arm recording fewer runs, must give zero difference.
func TestMetricNonRatioUsesMeanPerRecordedRun(t *testing.T) {
	// Both arms record cost=10.0 per run, but the before arm records it in 2 runs of case "a"
	// while the after arm records it in 1 run. A plain sum would read before=20, after=10 and
	// say "better"; the mean per recorded run is 10.0 for both arms, giving zero difference.
	before := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
	)
	after := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 10.0},
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "cost")
	if m.Difference != 0 {
		t.Fatalf("cost difference = %+.3f, want 0 (mean per recorded run: both arms 10.0/run)", m.Difference)
	}
	if m.Verdict == "better" || m.Verdict == "worse" {
		t.Fatalf("cost verdict = %q, want within noise or similar (identical per-run values)", m.Verdict)
	}
}

// Defect 2: the per-case ratio filter drops cases where an arm caught nothing. A case that cost
// money and caught nothing in one arm must raise that arm's cost per caught defect, because the
// zero denominator matters only for the whole resample, which is already dropped and counted.
func TestMetricRatioKeepsCasesWithZeroDenominator(t *testing.T) {
	// Case "a" costs money but catches nothing in the after arm. The per-case filter
	// `bDen <= 0 || aDen <= 0` drops this case entirely, hiding the cost. Without the filter,
	// the after arm's cost per caught defect goes up because it paid for a case that caught nothing.
	// The point estimate must reflect the extra cost; the bootstrap interval contains zero because
	// a resample that does not draw case "a" has zero difference, which is correct behaviour.
	beforeCases := make([]Result, 0, 10)
	afterCases := make([]Result, 0, 10)
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		beforeCases = append(beforeCases, Result{Case: name, Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 5.0})
		if name == "a" {
			afterCases = append(afterCases, Result{Case: name, Total: 2, Caught: 0, Found: 0, PlanFound: true, CostUSD: 5.0})
		} else {
			afterCases = append(afterCases, Result{Case: name, Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 5.0})
		}
	}
	cmp := compareDirs(t, metricAggregate(beforeCases...), metricAggregate(afterCases...))
	m := findMetric(t, cmp, "cost per caught defect")
	// Before: 10 cases × $5 / 10 caught = $5.00 per caught
	// After: 10 cases × $5 / 9 caught = $5.56 per caught (case a cost money but caught nothing)
	// With the per-case filter, case a is dropped: after = 9 × $5 / 9 caught = $5.00 (no change)
	// Without the filter, the after cost per caught defect rises.
	if m.PairedCases != 10 {
		t.Fatalf("paired cases = %d, want 10 (case a must be kept despite zero caught in after)", m.PairedCases)
	}
	if m.Difference <= 0 {
		t.Fatalf("cost per caught defect difference = %+.3f, want positive (after paid for a case that caught nothing: before=$5.00, after=$5.56)", m.Difference)
	}
	// The point estimates must reflect the inclusion of case "a".
	if m.Before != 5.0 {
		t.Fatalf("before = $%.3f, want $5.00 (10 cases × $5 / 10 caught)", m.Before)
	}
	if m.After <= m.Before {
		t.Fatalf("after = $%.3f, want > $5.00 (10 cases × $5 / 9 caught = $5.56)", m.After)
	}
}

// Defect 3: agent seconds must fall back to Result.Seconds when Phases.Agent is nil (older readings).
// The two fields may mean different things (retries, sessions); check before mixing them.
func TestMetricAgentSecondsFallsBackToSeconds(t *testing.T) {
	// Older readings carry the agent's time in Result.Seconds but have no Phases.Agent.
	// The agent seconds metric must read Seconds when Phases.Agent is nil and Seconds > 0.
	before := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0},
	)
	after := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 15.0},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 15.0},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 15.0},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 15.0},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 15.0},
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "agent seconds")
	if m.Verdict == "not recorded" {
		t.Fatalf("agent seconds verdict = %q, want a real comparison (Seconds field is recorded)", m.Verdict)
	}
	if m.Difference <= 0 {
		t.Fatalf("agent seconds difference = %+.3f, want positive (after took longer: 15s vs 10s)", m.Difference)
	}
}

// Agent seconds always reads Result.Seconds in both arms, never Phases.Agent. Result.Seconds starts
// after the scaffold and ends before the final catch check and scoring: it covers the agent, its
// retry waits and, with rounds, the checks between rounds. Phases.Agent excludes retry waits, so the
// two fields measure different quantities and must never be mixed inside one comparison.
func TestMetricAgentSecondsAlwaysUsesSeconds(t *testing.T) {
	agentBefore, agentAfter := 8.0, 12.0
	before := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0, Phases: Phases{Agent: &agentBefore}},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0, Phases: Phases{Agent: &agentBefore}},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0, Phases: Phases{Agent: &agentBefore}},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0, Phases: Phases{Agent: &agentBefore}},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 10.0, Phases: Phases{Agent: &agentBefore}},
	)
	after := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 20.0, Phases: Phases{Agent: &agentAfter}},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 20.0, Phases: Phases{Agent: &agentAfter}},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 20.0, Phases: Phases{Agent: &agentAfter}},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 20.0, Phases: Phases{Agent: &agentAfter}},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, Seconds: 20.0, Phases: Phases{Agent: &agentAfter}},
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "agent seconds")
	// Result.Seconds: before=10, after=20 → diff=+10. Phases.Agent: before=8, after=12 → diff=+4.
	// The metric must read Seconds (+10), never Phases.Agent (+4), because mixing the two sources
	// would compare different quantities across arms.
	if m.Difference != 10.0 {
		t.Fatalf("agent seconds difference = %+.3f, want +10.0 (always Result.Seconds, never Phases.Agent)", m.Difference)
	}
}

// Bonferroni: when many metrics are compared at once, a metric that crosses the 95% line but not the
// adjusted (Bonferroni) line reads "unclear", not "better" or "worse".
func TestMetricBonferroniUnclear(t *testing.T) {
	// Eight cases, each Total=100. Seven improve caught 50→51 (+1 each); one regresses 50→49 (-1).
	// Before: 400/800 = 0.500. After: (51*7 + 49)/800 = 406/800 = 0.5075. Diff = +0.0075.
	// In a resample of 8 draws, if the regressing case is drawn r times the difference is
	// (8 - 2r)/800, which is ≤ 0 when r ≥ 4. P(Binomial(8, 1/8) ≥ 4) ≈ 0.011.
	// With 6 metrics having intervals, the adjusted tail is 0.025/6 ≈ 0.0042.
	// Since 0.0042 < 0.011 < 0.025, the 95% interval excludes zero but the adjusted one contains it.
	before := metricAggregate(
		defectCase("a", 100, 50, 50), defectCase("b", 100, 50, 50), defectCase("c", 100, 50, 50),
		defectCase("d", 100, 50, 50), defectCase("e", 100, 50, 50), defectCase("f", 100, 50, 50),
		defectCase("g", 100, 50, 50), defectCase("h", 100, 50, 50),
	)
	after := metricAggregate(
		defectCase("a", 100, 51, 51), defectCase("b", 100, 51, 51), defectCase("c", 100, 51, 51),
		defectCase("d", 100, 51, 51), defectCase("e", 100, 51, 51), defectCase("f", 100, 51, 51),
		defectCase("g", 100, 51, 51), defectCase("h", 100, 49, 49),
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "caught rate")
	if m.Verdict != "unclear" {
		t.Fatalf("caught rate verdict = %q, want unclear (95%% interval excludes 0 but Bonferroni-adjusted does not; diff=%+.4f interval=[%+.4f,%+.4f] adj=[%+.4f,%+.4f])",
			m.Verdict, m.Difference, m.Low, m.High, m.AdjLow, m.AdjHigh)
	}
}

// A large difference crosses both the 95% and the Bonferroni-adjusted interval and reads "better".
func TestMetricBonferroniLargeDifferenceStillBetter(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 0, 0), defectCase("b", 2, 0, 0), defectCase("c", 2, 0, 0),
		defectCase("d", 2, 0, 0), defectCase("e", 2, 0, 0), defectCase("f", 2, 0, 0),
	)
	after := metricAggregate(
		defectCase("a", 2, 2, 2), defectCase("b", 2, 2, 2), defectCase("c", 2, 2, 2),
		defectCase("d", 2, 2, 2), defectCase("e", 2, 2, 2), defectCase("f", 2, 2, 2),
	)
	cmp := compareDirs(t, before, after)
	m := findMetric(t, cmp, "caught rate")
	if m.Verdict != "better" {
		t.Fatalf("caught rate verdict = %q, want better (large difference crosses both intervals)", m.Verdict)
	}
}

// Defect: an arm that caught nothing in every paired case has no cost per caught defect — the
// ratio is undefined, not zero. The table must print no number for it instead of inventing
// $0.000 and a diff that reads as an improvement.
func TestMetricUndefinedRatioPrintsNoNumber(t *testing.T) {
	beforeCases := make([]Result, 0, 18)
	afterCases := make([]Result, 0, 18)
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		for run := 1; run <= 3; run++ {
			beforeCases = append(beforeCases, Result{Case: name, Run: run, Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 5.0})
			afterCases = append(afterCases, Result{Case: name, Run: run, Total: 2, Caught: 0, Found: 0, PlanFound: true, CostUSD: 5.0})
		}
	}
	cmp := compareDirs(t, metricAggregate(beforeCases...), metricAggregate(afterCases...))
	md := cmp.Markdown()
	if !strings.Contains(md, "| cost per caught defect | USD/caught | lower is better | - | - | - |") {
		t.Fatalf("an arm that caught nothing has no cost per caught defect; the row must print no invented number:\n%s", md)
	}
	if strings.Contains(md, "| cost per caught defect | USD/caught | lower is better | $5.000 | $0.000 |") {
		t.Fatalf("the row invents $0.000 for the arm that caught nothing:\n%s", md)
	}
}

// Defect: a metric with zero paired cases (no control case to pair for "inventions per control
// run") must not print invented 0/0/0 point estimates.
func TestMetricZeroPairedCasesPrintsNoNumber(t *testing.T) {
	before := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	)
	after := metricAggregate(
		defectCase("a", 2, 1, 1), defectCase("b", 2, 1, 1), defectCase("c", 2, 1, 1),
		defectCase("d", 2, 1, 1), defectCase("e", 2, 1, 1), defectCase("f", 2, 1, 1),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "| inventions per control run | rows/run | lower is better | - | - | - |") {
		t.Fatalf("no control case paired, so there is no point estimate to print:\n%s", md)
	}
}

// Defect: float noise around zero must never earn a verdict. A mean of 0.10 and 0.20 against a
// mean of 0.15 and 0.15 is the same 0.15; the float sums differ by an ulp, and that noise must
// read "within noise", never better, worse or changed.
func TestMetricFloatNoiseAroundZeroGivesNoVerdict(t *testing.T) {
	beforeCases := make([]Result, 0, 10)
	afterCases := make([]Result, 0, 10)
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		beforeCases = append(beforeCases,
			Result{Case: name, Run: 1, Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 0.10},
			Result{Case: name, Run: 2, Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 0.20})
		afterCases = append(afterCases,
			Result{Case: name, Run: 1, Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 0.15},
			Result{Case: name, Run: 2, Total: 2, Caught: 1, Found: 1, PlanFound: true, CostUSD: 0.15})
	}
	cmp := compareDirs(t, metricAggregate(beforeCases...), metricAggregate(afterCases...))
	for _, name := range []string{"cost", "cost per caught defect"} {
		m := findMetric(t, cmp, name)
		if m.Verdict == "better" || m.Verdict == "worse" || m.Verdict == "changed" {
			t.Fatalf("%s verdict = %q on a difference of %.3g (float noise around zero must read within noise)",
				name, m.Verdict, m.Difference)
		}
	}
}
