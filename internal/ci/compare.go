package ci

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Verdict is what a comparison of two groups of runs says about the wait.
type Verdict string

const (
	Faster     Verdict = "faster"
	Slower     Verdict = "slower"
	CannotTell Verdict = "cannot_tell"
)

const (
	// MinEach is the fewest runs a side needs: with three and three, even a perfect separation happens by chance
	// one time in ten.
	MinEach = 4
	// chance is how often two groups of the same CI may be called different.
	chance = 0.05
	// A difference under 5% or 5 s is not one anybody waits for, however sure it is.
	leastRatio   = 0.05
	leastSeconds = 5
)

// Timed is one attempt of a run that ended well, and the seconds it took.
type Timed struct {
	Run     int64   `json:"run"`
	Attempt int     `json:"attempt"`
	Seconds float64 `json:"seconds"`
}

// Untimed is an attempt that says nothing about the time: it failed, was cancelled or could not be read.
type Untimed struct {
	Run     int64  `json:"run"`
	Attempt int    `json:"attempt"`
	Why     string `json:"why"`
}

// Side is one of the two groups.
type Side struct {
	Asked   string    `json:"asked"`
	Runs    []Timed   `json:"runs"`
	LeftOut []Untimed `json:"left_out,omitempty"`
	Median  float64   `json:"median_seconds"`
}

// Comparison is the answer, with everything needed to disagree with it.
type Comparison struct {
	Workflow string  `json:"workflow"`
	Verdict  Verdict `json:"verdict"`
	Why      string  `json:"why"`
	Before   Side    `json:"before"`
	After    Side    `json:"after"`
	// Chance is how often groups of the same CI would differ this much. It is absent when there were too few runs.
	Chance *float64 `json:"chance,omitempty"`
	// Notes are what makes the answer weaker than it looks.
	Notes []string `json:"notes,omitempty"`
}

// Compare says whether the runs after a change are faster than those before it. history holds the seconds of the
// runs that came before the change, and is only used to tell whether the group before stands for them.
func Compare(before, after Side, history []float64) Comparison {
	a, b := before.seconds(), after.seconds()
	before.Median, after.Median = median(a), median(b)
	c := Comparison{Verdict: CannotTell, Before: before, After: after}
	if len(a) < MinEach || len(b) < MinEach {
		c.Why = fmt.Sprintf("too few runs: %d before and %d after, and each side needs %d. Run the same commits again and compare them", len(a), len(b), MinEach)
		c.Notes = notes(before, after, history, true)
		return c
	}
	p := byChance(a, b)
	c.Chance = &p
	size := after.Median - before.Median
	biased := biasedSlow(before, history)
	switch {
	case p > chance:
		c.Why = "the difference is inside what runs of the same CI differ by"
	case math.Abs(size) < max(leastSeconds, leastRatio*before.Median):
		c.Why = "the difference is too small to notice"
	case size < 0 && biased && !beatsHistory(after.Median, history):
		c.Why = fmt.Sprintf("the runs before were unusually slow (median %s vs %s in history), and the runs after (%s) do not beat normal history; `tsp ci` says when it became slow",
			span(before.Median), span(median(history)), span(after.Median))
		c.Notes = notes(before, after, history, false)
		return c
	case size < 0:
		c.Verdict, c.Why = Faster, fmt.Sprintf("the median wait is %s shorter (%.0f%%)", span(-size), -100*size/before.Median)
	default:
		c.Verdict, c.Why = Slower, fmt.Sprintf("the median wait is %s longer (%.0f%%)", span(size), 100*size/before.Median)
	}
	c.Notes = notes(before, after, history, true)
	return c
}

func biasedSlow(before Side, history []float64) bool {
	return len(history) >= MinRuns && before.Median > quantile(history, 0.75)
}

func beatsHistory(afterMedian float64, history []float64) bool {
	usual := median(history)
	return usual-afterMedian >= max(leastSeconds, leastRatio*usual)
}

func (s Side) seconds() []float64 {
	out := make([]float64, len(s.Runs))
	for i, r := range s.Runs {
		out[i] = r.Seconds
	}
	return out
}

func notes(before, after Side, history []float64, warnBiased bool) []string {
	var out []string
	if warnBiased && biasedSlow(before, history) {
		out = append(out, fmt.Sprintf("the runs before are slower than three in four of the last %d: their median is %s and that of the history %s. "+
			"Part of a gain may be CI going back to normal; `tsp ci` says when it became slow", len(history), span(before.Median), span(median(history))))
	}
	for _, side := range []struct {
		name string
		Side
	}{{"before", before}, {"after", after}} {
		if len(side.LeftOut) > 0 {
			out = append(out, fmt.Sprintf("%d of the attempts %s have no time: %s", len(side.LeftOut), side.name, leftOut(side.LeftOut)))
		}
	}
	return out
}

func leftOut(list []Untimed) string {
	text := make([]string, len(list))
	for i, u := range list {
		text[i] = fmt.Sprintf("run %d attempt %d %s", u.Run, u.Attempt, u.Why)
	}
	return strings.Join(text, ", ")
}

// byChance is the two-sided p-value of the rank-sum test: how often dealing these same times into two groups at
// random separates them at least this much. It counts every deal, so it is exact and needs no shape for the times.
func byChance(a, b []float64) float64 {
	all := slices.Concat(a, b)
	ranks := doubledRanks(all)
	sum, total := 0, 0
	for i, r := range ranks {
		total += r
		if i < len(a) {
			sum += r
		}
	}
	// ways[k][s] is how many sets of k runs have ranks that add up to s.
	ways := make([][]float64, len(a)+1)
	for k := range ways {
		ways[k] = make([]float64, total+1)
	}
	ways[0][0] = 1
	for _, r := range ranks {
		for k := len(a); k > 0; k-- {
			for s := total; s >= r; s-- {
				ways[k][s] += ways[k-1][s-r]
			}
		}
	}
	middle := float64(len(a)) * float64(total) / float64(len(all))
	far := math.Abs(float64(sum)-middle) - 1e-9
	var extreme, every float64
	for s, n := range ways[len(a)] {
		every += n
		if math.Abs(float64(s)-middle) >= far {
			extreme += n
		}
	}
	return extreme / every
}

// doubledRanks ranks the times from 1, twice over so that equal times can share a middle rank and stay whole.
func doubledRanks(v []float64) []int {
	sorted := slices.Sorted(slices.Values(v))
	out := make([]int, len(v))
	for i, x := range v {
		first, _ := slices.BinarySearch(sorted, x)
		last := first
		for last+1 < len(sorted) && sorted[last+1] == x {
			last++
		}
		out[i] = first + last + 2
	}
	return out
}

// CompareText is the answer for a person or an agent, with every time behind it.
func CompareText(c Comparison) string {
	var b strings.Builder
	word := strings.ReplaceAll(string(c.Verdict), "_", " ")
	fmt.Fprintf(&b, "%s: %s\n", word, c.Why)
	for _, side := range []struct {
		name string
		Side
	}{{"before", c.Before}, {"after", c.After}} {
		times := side.seconds()
		slices.Sort(times)
		text := make([]string, len(times))
		for i, t := range times {
			text[i] = fmt.Sprintf("%.0f", t)
		}
		fmt.Fprintf(&b, "%s (%s): median %s of %d runs; seconds: %s\n", side.name, side.Asked, span(side.Median), len(times), strings.Join(text, ", "))
	}
	if c.Chance != nil {
		fmt.Fprintf(&b, "runs of the same CI would differ this much %.1f%% of the time\n", 100**c.Chance)
	}
	for _, n := range c.Notes {
		fmt.Fprintln(&b, "note:", n)
	}
	return b.String()
}
