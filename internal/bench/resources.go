package bench

import "math"

// RunResources is what one agent run's process tree used: the peak RSS in bytes and the CPU
// seconds. Every field is a pointer: nil means the platform or the run did not record it, never a
// recorded zero. Merge folds another attempt's reading into this one with the run's rules: peak RSS
// takes the maximum, CPU seconds add up.
type RunResources struct {
	PeakRSSBytes *int64   `json:"peak_rss_bytes,omitempty"`
	CPUSeconds   *float64 `json:"cpu_seconds,omitempty"`
}

// recordPeakRSS keeps the highest tree sum seen while the run was sampled.
func (r *RunResources) recordPeakRSS(bytes int64) {
	if r.PeakRSSBytes == nil || bytes > *r.PeakRSSBytes {
		v := bytes
		r.PeakRSSBytes = &v
	}
}

// addCPU adds one reading's CPU seconds, keeping the millisecond precision of the measurement.
func (r *RunResources) addCPU(seconds float64) {
	v := seconds
	if r.CPUSeconds != nil {
		v += *r.CPUSeconds
	}
	r.CPUSeconds = floatPtr(math.Round(v*1000) / 1000)
}

// Merge folds o into r: peak RSS takes the maximum, CPU seconds add up.
func (r *RunResources) Merge(o RunResources) {
	if o.PeakRSSBytes != nil {
		r.recordPeakRSS(*o.PeakRSSBytes)
	}
	if o.CPUSeconds != nil {
		r.addCPU(*o.CPUSeconds)
	}
}

// Recorded reports whether the run recorded any part of the reading.
func (r RunResources) Recorded() bool {
	return r.PeakRSSBytes != nil || r.CPUSeconds != nil
}

// MachineInfo is the machine a reading ran on, recorded once per reading at its start: CPU count,
// total memory and the 1-minute load average, because a loaded machine makes CPU seconds
// incomparable. Nil when the platform does not expose it.
type MachineInfo struct {
	CPUs        int     `json:"cpus"`
	MemoryBytes int64   `json:"memory_bytes"`
	LoadAverage float64 `json:"load_average"`
}

// ResourceTotals is the reading-level rollup of the per-run resources: median and maximum peak
// RSS, total and median CPU seconds, each with how many runs recorded it.
type ResourceTotals struct {
	PeakRSSMedian   *float64 `json:"peak_rss_median_bytes,omitempty"`
	PeakRSSMax      *int64   `json:"peak_rss_max_bytes,omitempty"`
	PeakRSSRecorded int      `json:"peak_rss_recorded"`
	CPUTotal        *float64 `json:"cpu_total_seconds,omitempty"`
	CPUMedian       *float64 `json:"cpu_median_seconds,omitempty"`
	CPURecorded     int      `json:"cpu_recorded"`
}

// tallyResources rolls the cases' resources up into the reading's totals.
func tallyResources(cases []Result) ResourceTotals {
	var out ResourceTotals
	var peaks, cpus []float64
	var cpuTotal float64
	for _, c := range cases {
		r := c.Resources
		if r.PeakRSSBytes != nil {
			out.PeakRSSRecorded++
			peaks = append(peaks, float64(*r.PeakRSSBytes))
			if out.PeakRSSMax == nil || *r.PeakRSSBytes > *out.PeakRSSMax {
				v := *r.PeakRSSBytes
				out.PeakRSSMax = &v
			}
		}
		if r.CPUSeconds != nil {
			out.CPURecorded++
			cpus = append(cpus, *r.CPUSeconds)
			cpuTotal += *r.CPUSeconds
		}
	}
	if out.PeakRSSRecorded > 0 {
		out.PeakRSSMedian = floatPtr(medianOf(peaks))
	}
	if out.CPURecorded > 0 {
		out.CPUTotal = floatPtr(math.Round(cpuTotal*1000) / 1000)
		out.CPUMedian = floatPtr(math.Round(medianOf(cpus)*1000) / 1000)
	}
	return out
}
