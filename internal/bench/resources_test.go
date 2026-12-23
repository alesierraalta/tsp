package bench

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Merge folds retries, sessions and rounds with the run's rules: peak RSS takes the maximum and
// CPU seconds add up; a field an attempt did not record leaves the earlier reading untouched.
func TestRunResourcesMergeRules(t *testing.T) {
	var r RunResources
	r.Merge(RunResources{PeakRSSBytes: sptr(int64(100)), CPUSeconds: sptr(1.5)})
	r.Merge(RunResources{PeakRSSBytes: sptr(int64(300)), CPUSeconds: sptr(2.5)})
	r.Merge(RunResources{}) // an attempt that recorded nothing changes nothing
	if r.PeakRSSBytes == nil || *r.PeakRSSBytes != 300 {
		t.Fatalf("peak RSS = %v, want the maximum 300", r.PeakRSSBytes)
	}
	if r.CPUSeconds == nil || *r.CPUSeconds != 4.0 {
		t.Fatalf("CPU seconds = %v, want the sum 4", r.CPUSeconds)
	}
	if !r.Recorded() || (RunResources{}).Recorded() {
		t.Fatal("Recorded must separate a recorded reading from a zero one")
	}
	// A later attempt with a smaller peak never lowers it, and a nil field is never a zero.
	r.Merge(RunResources{PeakRSSBytes: sptr(int64(50))})
	if r.PeakRSSBytes == nil || *r.PeakRSSBytes != 300 {
		t.Fatalf("peak RSS = %v, want 300 to stand", r.PeakRSSBytes)
	}
}

// JSON tells "not recorded" from a recorded zero the way the profile does: the field is omitted
// while nothing was recorded, an old result without it loads as not recorded, and a recorded zero
// is written with explicit zeros.
func TestRunResourcesJSONNotRecordedVsZero(t *testing.T) {
	data, err := json.Marshal(Result{Case: "c"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"resources"`) {
		t.Fatalf("a run that recorded nothing omits resources: %s", data)
	}
	var old Result
	if err := json.Unmarshal([]byte(`{"case":"c","run":1}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Resources.Recorded() {
		t.Fatal("an old result without the field loads as not recorded")
	}
	recorded := Result{Case: "c", Resources: RunResources{PeakRSSBytes: sptr(int64(0)), CPUSeconds: sptr(0.0)}}
	data, err = json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"resources"`, `"peak_rss_bytes":0`, `"cpu_seconds":0`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("recorded zero JSON missing %s: %s", want, data)
		}
	}
}

// The aggregate rolls the cases' resources up — median and maximum peak RSS, total and median CPU
// seconds, each with how many runs recorded it — and the Run profile section prints them beside
// the machine the reading ran on.
func TestResourceTotalsAndSummary(t *testing.T) {
	agg := Aggregate{Cases: []Result{
		{Case: "a", Run: 1, Total: 1, PlanFound: true, Resources: RunResources{PeakRSSBytes: sptr(int64(100)), CPUSeconds: sptr(1.0)}},
		{Case: "a", Run: 2, Total: 1, PlanFound: true, Resources: RunResources{PeakRSSBytes: sptr(int64(300)), CPUSeconds: sptr(3.0)}},
		{Case: "b", Run: 1, Total: 1, PlanFound: true},
	}}
	agg.Machine = &MachineInfo{CPUs: 8, MemoryBytes: 16 << 30, LoadAverage: 0.5}
	finalizeAggregate(&agg)
	r := agg.Resources
	if r.PeakRSSRecorded != 2 || r.PeakRSSMax == nil || *r.PeakRSSMax != 300 ||
		r.PeakRSSMedian == nil || *r.PeakRSSMedian != 200 {
		t.Fatalf("aggregate peak RSS = %+v, want recorded 2, max 300, median 200", r)
	}
	if r.CPURecorded != 2 || r.CPUTotal == nil || *r.CPUTotal != 4.0 ||
		r.CPUMedian == nil || *r.CPUMedian != 2.0 {
		t.Fatalf("aggregate CPU = %+v, want recorded 2, total 4, median 2", r)
	}
	got := Summary(agg)
	i := strings.Index(got, "## Run profile")
	if i < 0 {
		t.Fatalf("summary has no Run profile section:\n%s", got)
	}
	section := got[i:]
	for _, want := range []string{
		"peak RSS (recorded: 2/3 runs): median 200 bytes · max 300 bytes",
		"CPU seconds (recorded: 2/3 runs): total 4 s · median 2 s",
		"machine at start: 8 CPUs · 17179869184 bytes RAM · load average 0.5",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("Run profile section missing %q:\n%s", want, section)
		}
	}
}

// A reading whose runs recorded the profile but no resources says so per metric instead of
// printing zeros, and prints no machine line it does not have.
func TestResourceSummaryPartialNotRecorded(t *testing.T) {
	agg := Aggregate{Cases: []Result{
		{Case: "a", Run: 1, Total: 1, PlanFound: true, Profile: StreamProfile{ToolCalls: map[string]int{"Bash": 1}}},
	}}
	finalizeAggregate(&agg)
	got := Summary(agg)
	i := strings.Index(got, "## Run profile")
	if i < 0 {
		t.Fatalf("summary has no Run profile section:\n%s", got)
	}
	section := got[i:]
	for _, want := range []string{"peak RSS: not recorded", "CPU seconds: not recorded"} {
		if !strings.Contains(section, want) {
			t.Fatalf("Run profile section missing %q:\n%s", want, section)
		}
	}
	if strings.Contains(section, "machine at start") {
		t.Fatalf("no machine was recorded, so no machine line: %s", section)
	}
}

// An old aggregate without the fields loads and prints "not recorded".
func TestResourceSummaryNotRecordedForOldReading(t *testing.T) {
	var agg Aggregate
	if err := json.Unmarshal([]byte(`{"cases":[{"case":"a","run":1,"total":1}]}`), &agg); err != nil {
		t.Fatal(err)
	}
	finalizeAggregate(&agg)
	if agg.Machine != nil || agg.Resources.PeakRSSRecorded != 0 || agg.Resources.CPURecorded != 0 {
		t.Fatalf("an old aggregate carries no resources or machine: %+v", agg)
	}
	got := Summary(agg)
	i := strings.Index(got, "## Run profile")
	if i < 0 || !strings.Contains(got[i:], "not recorded") {
		t.Fatalf("summary must say not recorded:\n%s", got)
	}
}

// A rescore keeps what the original run recorded: the case results keep their resources and the
// aggregate keeps the original's machine instead of dropping or re-measuring either.
func TestRescoreKeepsRecordedResources(t *testing.T) {
	results := t.TempDir()
	original := Aggregate{TS: "t0", Model: "m", Cases: []Result{
		{Case: "c1", Run: 1, Invalid: true, Resources: RunResources{PeakRSSBytes: sptr(int64(123)), CPUSeconds: sptr(4.5)}},
	}}
	original.Machine = &MachineInfo{CPUs: 8, MemoryBytes: 1 << 30, LoadAverage: 0.25}
	if err := writeJSON(filepath.Join(results, "aggregate.json"), original); err != nil {
		t.Fatal(err)
	}
	lookup := func(string) (string, error) {
		t.Fatal("an invalid case needs no case directory")
		return "", nil
	}
	got, err := Rescore(results, lookup, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got.Machine == nil || got.Machine.CPUs != 8 || got.Machine.MemoryBytes != 1<<30 || got.Machine.LoadAverage != 0.25 {
		t.Fatalf("rescore machine = %+v, want the original's", got.Machine)
	}
	c := got.Cases[0]
	if c.Resources.PeakRSSBytes == nil || *c.Resources.PeakRSSBytes != 123 ||
		c.Resources.CPUSeconds == nil || *c.Resources.CPUSeconds != 4.5 {
		t.Fatalf("rescore case resources = %+v, want the original's", c.Resources)
	}
	if got.Resources.PeakRSSRecorded != 1 || got.Resources.CPURecorded != 1 ||
		got.Resources.CPUTotal == nil || *got.Resources.CPUTotal != 4.5 {
		t.Fatalf("rescore aggregate resources = %+v", got.Resources)
	}
}
