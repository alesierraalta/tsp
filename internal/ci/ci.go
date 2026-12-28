// Package ci reads the history of a CI workflow and says why it is slow. It only computes: the caller fetches the runs.
package ci

import (
	"slices"
	"time"
)

// Run is one finished run of the workflow: its last attempt.
type Run struct {
	ID      int64     `json:"id"`
	Created time.Time `json:"created_at"`
	Event   string    `json:"event"`
	Branch  string    `json:"head_branch"`
	SHA     string    `json:"head_sha"`
	Jobs    []Job     `json:"jobs"`
}

// Job is one job of a run, with the seconds it took to run and not those it waited for a machine.
type Job struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Started   time.Time `json:"started_at"`
	Completed time.Time `json:"completed_at"`
	Steps     []Step    `json:"steps"`
}

// Step is one step of a job.
type Step struct {
	Name      string    `json:"name"`
	Started   time.Time `json:"started_at"`
	Completed time.Time `json:"completed_at"`
}

// MinRuns is the fewest runs a history is judged from: two windows, one on each side of a change.
const MinRuns = 2 * window

const (
	// window is how many runs on each side of a point are compared to call it a jump.
	window = 10
	// A jump moves the median by a quarter and by 20 s: below that, two machines of the same kind differ as much.
	jumpRatio   = 0.25
	jumpSeconds = 20
	// A run stalls in a step when it takes three times its median and a minute more; one or two are chance.
	stallTimes   = 3
	stallSeconds = 60
	stallRuns    = 3
	// recent is how many of the last runs say which job decides the wait today.
	recent = 20
)

// Report is what a history shows. Every finding names the runs that show it.
type Report struct {
	Workflow   string    `json:"workflow"`
	Runs       int       `json:"runs"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Median     float64   `json:"median_seconds"`
	Mean       float64   `json:"mean_seconds"`
	Worst      float64   `json:"worst_seconds"`
	WorstRun   int64     `json:"worst_run"`
	Enough     bool      `json:"enough_runs"`
	Jumps      []Jump    `json:"jumps"`
	Decides    *Decider  `json:"decides,omitempty"`
	Stalls     []Stall   `json:"stalls"`
	TwiceRun   int       `json:"commits_run_twice"`
	Commits    int       `json:"commits"`
	UnreadRuns []int64   `json:"unread_runs,omitempty"`
	// Logs is what the logs of the job that decides the wait show; LogsUnread says why they could not be read.
	Logs        *LogFindings `json:"logs,omitempty"`
	LogsUnread  string       `json:"logs_unread,omitempty"`
	NothingSeen bool         `json:"nothing_seen"`
}

// Jump is a run from which the total stayed slower, or faster, than before it.
type Jump struct {
	Run    int64     `json:"run"`
	At     time.Time `json:"at"`
	Branch string    `json:"branch"`
	SHA    string    `json:"sha"`
	Before float64   `json:"before_seconds"`
	After  float64   `json:"after_seconds"`
	// Job is the one whose median moved most in the same direction. It is empty when none explains half the jump,
	// as when the jobs were renamed or split.
	Job       string  `json:"job,omitempty"`
	JobBefore float64 `json:"job_before_seconds,omitempty"`
	JobAfter  float64 `json:"job_after_seconds,omitempty"`
}

// Decider is the job that most often ends last among those that do work, and its longest step.
type Decider struct {
	Job         string  `json:"job"`
	Runs        int     `json:"runs"`
	Of          int     `json:"of"`
	Seconds     float64 `json:"median_seconds"`
	Step        string  `json:"step,omitempty"`
	StepSeconds float64 `json:"step_median_seconds,omitempty"`
}

// Stall is a step that usually takes little and sometimes far more. Gone says the latest run has no such step, so it
// may be solved already.
type Stall struct {
	Job      string    `json:"job"`
	Step     string    `json:"step"`
	Median   float64   `json:"median_seconds"`
	Mean     float64   `json:"mean_seconds"`
	Worst    float64   `json:"worst_seconds"`
	WorstRun int64     `json:"worst_run"`
	Slow     int       `json:"slow_runs"`
	Of       int       `json:"of"`
	LastSlow time.Time `json:"last_slow"`
	Gone     bool      `json:"gone"`
}

// JobsNamed lists the last n runs of a job, the latest first.
func JobsNamed(runs []Run, name string, n int) (jobs []Job, of []int64) {
	runs = slices.SortedFunc(slices.Values(runs), func(a, b Run) int { return b.Created.Compare(a.Created) })
	for _, r := range runs {
		for _, j := range r.Jobs {
			if j.Name == name && len(jobs) < n {
				jobs, of = append(jobs, j), append(of, r.ID)
			}
		}
	}
	return jobs, of
}

// Read judges a history. Runs without a finished job are left out, since they have no time.
func Read(runs []Run) Report {
	runs = slices.DeleteFunc(slices.Clone(runs), func(r Run) bool { return len(r.Jobs) == 0 })
	slices.SortFunc(runs, func(a, b Run) int { return a.Created.Compare(b.Created) })
	r := Report{Runs: len(runs), Enough: len(runs) >= MinRuns, Jumps: []Jump{}, Stalls: []Stall{}}
	if len(runs) == 0 {
		return r
	}
	totals := make([]float64, len(runs))
	for i, run := range runs {
		totals[i] = run.Total()
		if totals[i] > r.Worst {
			r.Worst, r.WorstRun = totals[i], run.ID
		}
	}
	r.From, r.To = runs[0].Created, runs[len(runs)-1].Created
	r.Median, r.Mean = median(totals), mean(totals)
	r.Decides = decider(runs[max(0, len(runs)-recent):])
	r.TwiceRun, r.Commits = twice(runs)
	if r.Enough {
		r.Jumps = jumps(runs, totals)
		r.Stalls = stalls(runs)
	}
	r.NothingSeen = r.Enough && len(r.Jumps) == 0 && len(r.Stalls) == 0 && r.TwiceRun == 0
	return r
}

// Total is the time from the first job to start until the last to end: what a person waits once machines are free.
func (r Run) Total() float64 {
	first, last := r.Jobs[0].Started, r.Jobs[0].Completed
	for _, j := range r.Jobs {
		if j.Started.Before(first) {
			first = j.Started
		}
		if j.Completed.After(last) {
			last = j.Completed
		}
	}
	return last.Sub(first).Seconds()
}

// Seconds is how long the job ran.
func (j Job) Seconds() float64 { return j.seconds() }

func (j Job) seconds() float64  { return j.Completed.Sub(j.Started).Seconds() }
func (s Step) seconds() float64 { return s.Completed.Sub(s.Started).Seconds() }

// jumps finds the points where the runs of one side are slower than those of the other, the clearest first, and
// keeps one per window: the runs next to a jump look like one too.
func jumps(runs []Run, totals []float64) []Jump {
	type point struct {
		at    int
		score float64
	}
	var points []point
	for i := window; i+window <= len(totals); i++ {
		before, after := totals[i-window:i], totals[i:i+window]
		from, to := median(before), median(after)
		low, high := before, after
		if to < from {
			low, high = after, before
		}
		size := median(high) - median(low)
		if size < jumpSeconds || size < jumpRatio*median(low) || quantile(high, 0.25) <= quantile(low, 0.75) {
			continue
		}
		points = append(points, point{i, ordered(low, high) * size / median(low)})
	}
	slices.SortStableFunc(points, func(a, b point) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return 0
	})
	var kept []int
	for _, p := range points {
		if !slices.ContainsFunc(kept, func(k int) bool { return max(k-p.at, p.at-k) < window }) {
			kept = append(kept, p.at)
		}
	}
	slices.Sort(kept)
	out := []Jump{}
	for _, i := range kept {
		j := Jump{Run: runs[i].ID, At: runs[i].Created, Branch: runs[i].Branch, SHA: runs[i].SHA,
			Before: median(totals[i-window : i]), After: median(totals[i : i+window])}
		j.Job, j.JobBefore, j.JobAfter = moved(runs[i-window:i], runs[i:i+window], j.After-j.Before)
		out = append(out, j)
	}
	return out
}

// moved names the job, among those of both sides, whose median moved most in the direction of the jump.
func moved(before, after []Run, jump float64) (string, float64, float64) {
	was, is := jobTimes(before), jobTimes(after)
	var name string
	var from, to float64
	most := max(jump, -jump) / 2
	for _, job := range sortedKeys(was) {
		if len(is[job]) == 0 {
			continue
		}
		a, b := median(was[job]), median(is[job])
		by := b - a
		if jump < 0 {
			by = -by
		}
		if by >= most {
			name, from, to, most = job, a, b, by
		}
	}
	return name, from, to
}

func jobTimes(runs []Run) map[string][]float64 {
	times := map[string][]float64{}
	for _, r := range runs {
		for _, j := range r.Jobs {
			times[j.Name] = append(times[j.Name], j.seconds())
		}
	}
	return times
}

// decider names the job that most often ends last, and its longest step.
func decider(runs []Run) *Decider {
	ended := map[string][]Job{}
	for _, r := range runs {
		if last, ok := lastAtWork(r); ok {
			ended[last.Name] = append(ended[last.Name], last)
		}
	}
	name := ""
	for _, job := range sortedKeys(ended) {
		if len(ended[job]) > len(ended[name]) {
			name = job
		}
	}
	if name == "" {
		return nil
	}
	d := &Decider{Job: name, Runs: len(ended[name]), Of: len(runs)}
	var times []float64
	steps := map[string][]float64{}
	for _, j := range ended[name] {
		times = append(times, j.seconds())
		for _, s := range j.Steps {
			steps[s.Name] = append(steps[s.Name], s.seconds())
		}
	}
	d.Seconds = median(times)
	for _, step := range sortedKeys(steps) {
		if s := median(steps[step]); s > d.StepSeconds {
			d.Step, d.StepSeconds = step, s
		}
	}
	return d
}

// lastAtWork is the job of a run that ends last. A job that only gathers the results of others ends last too, without
// being what anyone waits for, so a job under a tenth of the run is passed over.
func lastAtWork(r Run) (last Job, ok bool) {
	for _, j := range r.Jobs {
		if j.seconds() >= r.Total()/10 && (!ok || j.Completed.After(last.Completed)) {
			last, ok = j, true
		}
	}
	return last, ok
}

type stepKey struct{ job, step string }

// timing is how long a step took in one run.
type timing struct {
	seconds float64
	run     int64
	at      time.Time
}

func stalls(runs []Run) []Stall {
	seen := map[stepKey][]timing{}
	var keys []stepKey // in the order the jobs list them
	for _, r := range runs {
		for _, j := range r.Jobs {
			for _, s := range j.Steps {
				k := stepKey{j.Name, s.Name}
				if seen[k] == nil {
					keys = append(keys, k)
				}
				seen[k] = append(seen[k], timing{s.seconds(), r.ID, r.Created})
			}
		}
	}
	latest := runs[len(runs)-1].Created
	out := []Stall{}
	for _, k := range keys {
		if len(seen[k]) < MinRuns {
			continue
		}
		if st := stall(k, seen[k], latest); st.Slow >= stallRuns {
			out = append(out, st)
		}
	}
	return out
}

func stall(k stepKey, times []timing, latest time.Time) Stall {
	seconds := make([]float64, len(times))
	for i, t := range times {
		seconds[i] = t.seconds
	}
	st := Stall{Job: k.job, Step: k.step, Median: median(seconds), Mean: mean(seconds), Of: len(times), Gone: true}
	for _, t := range times {
		if t.seconds >= stallTimes*st.Median && t.seconds-st.Median >= stallSeconds {
			st.Slow, st.LastSlow = st.Slow+1, t.at
		}
		if t.seconds > st.Worst {
			st.Worst, st.WorstRun = t.seconds, t.run
		}
		if t.at.Equal(latest) {
			st.Gone = false
		}
	}
	return st
}

// twice counts the commits a push and a pull request both ran.
func twice(runs []Run) (both, commits int) {
	events := map[string]map[string]bool{}
	for _, r := range runs {
		if events[r.SHA] == nil {
			events[r.SHA] = map[string]bool{}
		}
		events[r.SHA][r.Event] = true
	}
	for _, e := range events {
		if e["push"] && e["pull_request"] {
			both++
		}
	}
	return both, len(events)
}
