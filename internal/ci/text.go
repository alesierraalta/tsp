package ci

import (
	"fmt"
	"strings"
)

// Text is the report for a person or an agent: what was read, what it shows, and how far it can be trusted.
func Text(r Report) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	if len(r.UnreadRuns) > 0 {
		line("not read: %d runs whose jobs GitHub did not return: %s", len(r.UnreadRuns), ids(r.UnreadRuns))
	}
	if r.Runs == 0 {
		line("%s has no successful run to read", r.Workflow)
		return b.String()
	}
	line("%s: %d successful runs, %s to %s", r.Workflow, r.Runs, r.From.Format("2006-01-02"), r.To.Format("2006-01-02"))
	line("total: median %s, mean %s, worst %s (run %d)", span(r.Median), span(r.Mean), span(r.Worst), r.WorstRun)
	if d := r.Decides; d != nil {
		line("decides the wait: %q ends last in %d of the last %d runs, median %s", d.Job, d.Runs, d.Of, span(d.Seconds))
		if d.Step != "" {
			line("  its longest step is %q, median %s", d.Step, span(d.StepSeconds))
		}
	}
	if !r.Enough {
		line("cannot tell whether it became slower or stalls: that takes %d runs. Ask for more with --runs, or wait for them.", MinRuns)
	}
	for _, j := range r.Jumps {
		word := "slower"
		if j.After < j.Before {
			word = "faster"
		}
		line("became %s on %s: median %s in the %d runs before, %s from then on (run %d, %s, %.9s)",
			word, j.At.Format("2006-01-02 15:04"), span(j.Before), window, span(j.After), j.Run, j.Branch, j.SHA)
		if j.Job != "" {
			line("  the job that moved most is %q, from %s to %s", j.Job, span(j.JobBefore), span(j.JobAfter))
		}
	}
	for _, s := range r.Stalls {
		line("stalls at times: step %q of %q takes %s, but far more in %d of %d runs; mean %s, worst %s (run %d)",
			s.Step, s.Job, span(s.Median), s.Slow, s.Of, span(s.Mean), span(s.Worst), s.WorstRun)
		if s.Gone {
			line("  last slow on %s; the latest run no longer has this step", s.LastSlow.Format("2006-01-02"))
		} else {
			line("  last slow on %s", s.LastSlow.Format("2006-01-02"))
		}
	}
	if r.TwiceRun > 0 {
		line("runs twice: %d of %d commits ran by push and again by pull request", r.TwiceRun, r.Commits)
	}
	logsText(r, line)
	if r.NothingSeen {
		line("no jump, stall, repeated commit, slow test or useless cache in these runs")
	}
	return b.String()
}

func logsText(r Report, line func(string, ...any)) {
	if r.LogsUnread != "" {
		line("logs not read, so slow tests and useless caches are not judged: %s", r.LogsUnread)
	}
	l := r.Logs
	if l == nil {
		return
	}
	for _, t := range l.SlowTests {
		line("slow test: %q takes %s, %.0f%% of %q (run %d). The log cannot say whether it works or waits: look for a sleep, a pause or a timeout in it",
			t.Name, span(t.Seconds), 100*t.Share, l.Job, t.Run)
	}
	if !l.Timed {
		line("slow tests not judged: the log of %q has no time per test. go test -v, node --test and pytest --durations=10 print them", l.Job)
	}
	for _, c := range l.Caches {
		if c.Kind == CacheNeverRestored {
			line("useless cache: %q restored nothing in the last %d runs: %s", l.Job, c.Of, c.Detail)
		} else {
			line("useless cache: in %d of the last %d runs of %q, %s", c.Runs, c.Of, l.Job, c.Detail)
		}
	}
}

func ids(runs []int64) string {
	text := make([]string, len(runs))
	for i, id := range runs {
		text[i] = fmt.Sprint(id)
	}
	return strings.Join(text, ", ")
}

func span(seconds float64) string {
	s := int(seconds + 0.5)
	if s < 60 {
		return fmt.Sprintf("%d s", s)
	}
	return fmt.Sprintf("%d min %d s", s/60, s%60)
}
