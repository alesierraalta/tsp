package bench

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// unitOrder returns the order the units start in: cases with no known duration first (they may be
// long), then known durations longest first, ties keeping the present order. With no duration
// source it is the identity — the order stays as today. The aggregate keeps the units' own order;
// only the start order changes.
func unitOrder(units []unit, durations map[string]float64) []int {
	order := make([]int, len(units))
	for i := range order {
		order[i] = i
	}
	if len(durations) == 0 {
		return order
	}
	sort.SliceStable(order, func(i, j int) bool {
		di, okI := durationFor(durations, filepath.Base(units[order[i]].caseDir))
		dj, okJ := durationFor(durations, filepath.Base(units[order[j]].caseDir))
		switch {
		case !okI && !okJ:
			return false
		case !okI:
			return true
		case !okJ:
			return false
		case di != dj:
			return di > dj
		default:
			return false
		}
	})
	return order
}

// unitDuration is a run's expected duration: its per-run total when one was recorded, else its
// seconds.
func unitDuration(res Result) float64 {
	if res.Phases.Total != nil {
		return *res.Phases.Total
	}
	return res.Seconds
}

// durationsOf reads the per-case expected duration from an earlier reading's results: each case's
// duration is the largest per-run total it recorded. A reading interrupted before it wrote an
// aggregate still yields durations, because the per-run result.json files are enough. When no
// result.json yields one — a stored reading such as a baseline keeps only its aggregate.json — the
// aggregate's own cases provide them, with the same rule. An unreadable directory keeps its
// present behaviour: the walk error is returned.
func durationsOf(dir string) (map[string]float64, error) {
	durations := map[string]float64{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "result.json" {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || len(strings.Split(rel, string(filepath.Separator))) != 3 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil // half-written: skip it
		}
		var res Result
		if err := json.Unmarshal(data, &res); err != nil {
			return nil
		}
		if t := unitDuration(res); t > durations[res.Case] {
			durations[res.Case] = t
		}
		return nil
	})
	if err != nil || len(durations) > 0 {
		return durations, err
	}
	agg, err := readAggregate(dir)
	if err != nil {
		return durations, nil // no per-run results and no readable aggregate: no durations
	}
	for _, res := range agg.Cases {
		if t := unitDuration(res); t > durations[res.Case] {
			durations[res.Case] = t
		}
	}
	return durations, nil
}

// durationFor looks up a case's expected duration in an earlier reading's durations. An exact
// recorded name wins; otherwise the case is matched by its name without the cache digest suffix
// (CaseID's rule), because a case shipped by reference is rebuilt under a new digest when its
// source or patch changes and the earlier reading recorded the old one. A vendored case may end in
// something that looks like a suffix, so the exact name is always tried first and the suffix is
// stripped only when it does not match. Among the stored names that share the case id the highest
// duration wins: the start order is only a hint, and starting the longest possible first is the
// safe direction. The match is an ordering hint only — no other comparison treats different
// digests as the same case.
func durationFor(durations map[string]float64, name string) (float64, bool) {
	if d, ok := durations[name]; ok {
		return d, true
	}
	id := CaseID(name)
	best, found := 0.0, false
	for stored, d := range durations {
		if CaseID(stored) == id && (!found || d > best) {
			best, found = d, true
		}
	}
	return best, found
}

// reportDurationCoverage logs how many of the selected cases a duration source covers, so a
// --durations flag that matches nothing says so instead of silently keeping the listed order.
func reportDurationCoverage(log io.Writer, durations map[string]float64, units []unit) {
	seen := map[string]bool{}
	covered, total := 0, 0
	for _, u := range units {
		name := filepath.Base(u.caseDir)
		if seen[name] {
			continue
		}
		seen[name] = true
		total++
		if _, ok := durationFor(durations, name); ok {
			covered++
		}
	}
	if covered == 0 {
		fmt.Fprintf(log, "durations: none of the %d selected cases has a duration; the order stays as listed\n", total)
		return
	}
	fmt.Fprintf(log, "durations: %d of %d selected cases have a duration\n", covered, total)
}

// keptDurations derives the expected durations from the runs a resume kept, so a resumed reading
// starts its longest cases first.
func keptDurations(kept map[int]Result, units []unit) map[string]float64 {
	durations := map[string]float64{}
	for i, res := range kept {
		name := filepath.Base(units[i].caseDir)
		if t := unitDuration(res); t > durations[name] {
			durations[name] = t
		}
	}
	return durations
}
