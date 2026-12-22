package bench

import (
	"encoding/json"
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
		di, okI := durations[filepath.Base(units[order[i]].caseDir)]
		dj, okJ := durations[filepath.Base(units[order[j]].caseDir)]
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
// aggregate still yields durations, because the per-run result.json files are enough.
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
	return durations, err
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
