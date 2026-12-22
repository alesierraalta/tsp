package bench

import (
	"strings"
	"testing"
)

// The Run profile and Time sections print memory in MiB or GiB with one decimal, seconds with one
// decimal (three for values under one second), and token counts as integers. The JSON keeps full
// precision; only the printed summary is readable.
func TestReadableSummaryFormatting(t *testing.T) {
	agg := Aggregate{
		Cases: []Result{
			{Case: "a", Run: 1, Total: 1, PlanFound: true,
				Profile:   StreamProfile{PeakContext: sptr(int64(21700))},
				Resources: RunResources{PeakRSSBytes: sptr(int64(1084915712)), CPUSeconds: sptr(14.553)},
				Phases:    Phases{QueueWait: sptr(0.0005), Agent: sptr(55.1139404475), Total: sptr(62.872789134)}},
			{Case: "a", Run: 2, Total: 1, PlanFound: true,
				Profile:   StreamProfile{PeakContext: sptr(int64(12851))},
				Resources: RunResources{PeakRSSBytes: sptr(int64(424083456)), CPUSeconds: sptr(11.85)},
				Phases:    Phases{QueueWait: sptr(0.000023), Agent: sptr(63.835344592), Total: sptr(69.057520286)}},
		},
	}
	agg.Machine = &MachineInfo{CPUs: 12, MemoryBytes: 32898633728, LoadAverage: 10.27}
	agg.Time = TimeTotals{
		Recorded: 2, Total: 2,
		UnitTotalMedian: sptr(66.0), UnitTotalP90: sptr(69.1), UnitTotalMax: sptr(69.1),
		AgentMedian: sptr(59.5), AgentP90: sptr(63.8), AgentMax: sptr(63.8),
		SecondsByPhase: map[string]float64{"queue_wait": 0.0005, "agent": 118.9493891665, "total": 131.934610572},
	}
	finalizeAggregate(&agg)

	got := Summary(agg)

	// Run profile: memory in MiB/GiB, token counts as integers, seconds readable.
	i := strings.Index(got, "## Run profile")
	if i < 0 {
		t.Fatalf("summary has no Run profile section:\n%s", got)
	}
	profile := got[i:]
	for _, want := range []string{
		"peak context tokens (recorded: 2/2 runs): median 17276 · max 21700",
		"peak RSS (recorded: 2/2 runs): median 719.5 MiB · max 1.0 GiB",
		"CPU seconds (recorded: 2/2 runs): total 26.4 s · median 13.2 s",
		"machine at start: 12 CPUs · 30.6 GiB RAM · load average 10.27",
	} {
		if !strings.Contains(profile, want) {
			t.Fatalf("Run profile missing %q:\n%s", want, profile)
		}
	}
	// No scientific notation or raw bytes.
	for _, bad := range []string{"e+08", "e+09", "bytes RAM", "430540800", "1084915712", "32898633728"} {
		if strings.Contains(profile, bad) {
			t.Fatalf("Run profile should not contain %q:\n%s", bad, profile)
		}
	}

	// Time section: seconds with one decimal (three for values under one second).
	j := strings.Index(got, "## Time")
	if j < 0 {
		t.Fatalf("summary has no Time section:\n%s", got)
	}
	timeSec := got[j:]
	for _, want := range []string{
		"| queue_wait | 0.001 s |",
		"| agent | 118.9 s |",
		"| total | 131.9 s |",
		"unit total: median 66.0 s · p90 69.1 s · max 69.1 s",
		"agent seconds: median 59.5 s · p90 63.8 s · max 63.8 s",
	} {
		if !strings.Contains(timeSec, want) {
			t.Fatalf("Time section missing %q:\n%s", want, timeSec)
		}
	}
	// No long decimal expansions.
	for _, bad := range []string{"11887.489", "62.872789", "55.113940"} {
		if strings.Contains(timeSec, bad) {
			t.Fatalf("Time section should not contain %q:\n%s", bad, timeSec)
		}
	}
}

// The Metrics table of bench compare and the staged page print peak memory in MiB or GiB, not raw
// bytes.
func TestReadableMetricsTableFormatting(t *testing.T) {
	before := Aggregate{Cases: []Result{
		{Case: "a", Run: 1, Total: 1, Resources: RunResources{PeakRSSBytes: sptr(int64(1084915712))}},
	}}
	after := Aggregate{Cases: []Result{
		{Case: "a", Run: 1, Total: 1, Resources: RunResources{PeakRSSBytes: sptr(int64(424083456))}},
	}}
	metrics := compareMetrics(before, after)
	var found bool
	for _, m := range metrics {
		if m.Name == "peak memory" {
			found = true
			if m.Unit != "MiB" && m.Unit != "GiB" && m.Unit != "bytes" {
				t.Fatalf("peak memory unit = %q, want MiB/GiB/bytes", m.Unit)
			}
			// The formatted value should not be raw bytes.
			formatted := formatMetricValue(m.Before, m.Unit)
			if strings.Contains(formatted, "1084915712") || strings.Contains(formatted, "424083456") {
				t.Fatalf("peak memory formatted as raw bytes: %q", formatted)
			}
			if !strings.Contains(formatted, "MiB") && !strings.Contains(formatted, "GiB") {
				t.Fatalf("peak memory should be in MiB or GiB, got %q", formatted)
			}
		}
	}
	if !found {
		t.Fatal("peak memory metric not found")
	}
}
