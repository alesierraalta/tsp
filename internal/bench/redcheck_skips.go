package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type fileSkipStats struct {
	count   int
	reasons map[string]int
	common  string
}

type skipStats struct {
	total    int
	common   string
	reasons  map[string]int
	files    map[string]*fileSkipStats
	testKeys map[string]bool
}

func newSkipStats() skipStats {
	return skipStats{reasons: map[string]int{}, files: map[string]*fileSkipStats{}, testKeys: map[string]bool{}}
}

func (s *skipStats) add(files []string, file, reason string, n int) {
	if reason == "" {
		reason = "skipped"
	}
	file = matchSkippedFile(files, file)
	if file == "" {
		return
	}
	s.total += n
	s.reasons[reason] += n
	f := s.files[file]
	if f == nil {
		f = &fileSkipStats{reasons: map[string]int{}}
		s.files[file] = f
	}
	f.count += n
	f.reasons[reason] += n
}

func (s skipStats) finalize() skipStats {
	s.common = mostCommonReason(s.reasons)
	for _, f := range s.files {
		f.common = mostCommonReason(f.reasons)
	}
	return s
}

func (s *skipStats) merge(other skipStats) {
	other.finalize()
	for _, key := range sortedKeys(other.files) {
		f := other.files[key]
		for reason, n := range f.reasons {
			s.add([]string{key}, key, reason, n)
		}
	}
	for key := range other.testKeys {
		s.testKeys[key] = true
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func mostCommonReason(counts map[string]int) string {
	best, bestCount := "", 0
	for _, reason := range sortedKeys(counts) {
		if counts[reason] > bestCount {
			best, bestCount = reason, counts[reason]
		}
	}
	if best == "" {
		return "skipped"
	}
	return best
}

func matchSkippedFile(files []string, file string) string {
	clean := cleanPytestPath(file)
	if clean != "" {
		for _, candidate := range files {
			if sameFilePath(candidate, clean) {
				return candidate
			}
		}
		return ""
	}
	if len(files) == 1 {
		return files[0]
	}
	return ""
}

// scanSkipped reads skipped test lines from the runners whose reports name them.
func scanSkipped(root string, files []string, suite, out string) skipStats {
	stats := newSkipStats()
	scanPytestSkipped(files, out, &stats)
	scanGoSkipped(root, files, out, &stats)
	scanNodeSkipped(root, files, out, &stats)
	return stats.finalize()
}

var pytestSkipLineRe = regexp.MustCompile(`^SKIPPED (?:\[(\d+)\]\s+)?(.+?):\d+:\s*(.*)$`)

func scanPytestSkipped(files []string, out string, stats *skipStats) {
	for _, raw := range strings.Split(out, "\n") {
		m := pytestSkipLineRe.FindStringSubmatch(strings.TrimSpace(strings.TrimRight(raw, "\r")))
		if m == nil {
			continue
		}
		n := 1
		if m[1] != "" {
			_, _ = fmt.Sscanf(m[1], "%d", &n)
		}
		stats.add(files, m[2], strings.TrimSpace(m[3]), n)
	}
}

type goJSONEvent struct {
	Action, Package, Test, Output string
}

func scanGoSkipped(root string, files []string, out string, stats *skipStats) {
	reasons := map[string]string{}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev goJSONEvent
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		key := ev.Package + "." + ev.Test
		if ev.Action == "output" && ev.Test != "" {
			if reason := goOutputReason(ev.Output); reason != "" {
				reasons[key] = reason
			}
			continue
		}
		if ev.Action != "skip" || ev.Test == "" {
			continue
		}
		reason := reasons[key]
		if reason == "" {
			reason = "skipped"
		}
		file := goTestFile(root, files, ev.Package, ev.Test)
		stats.add(files, file, reason, 1)
		stats.testKeys[key] = true
	}
	scanGoTextSkipped(root, files, out, stats)
}

var goOutputLineRe = regexp.MustCompile(`\.go:\d+:\s*(.*)$`)
var goTextSkipRe = regexp.MustCompile(`^--- SKIP: (\S+) \(\d+\.\d+s\)`)

func goOutputReason(output string) string {
	m := goOutputLineRe.FindStringSubmatch(strings.TrimSpace(output))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func scanGoTextSkipped(root string, files []string, out string, stats *skipStats) {
	lastReason := ""
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "{") {
			continue
		}
		if reason := goOutputReason(line); reason != "" {
			lastReason = reason
			continue
		}
		m := goTextSkipRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		file := firstFileDefiningTest(root, files, m[1])
		reason := lastReason
		if reason == "" {
			reason = "skipped"
		}
		stats.add(files, file, reason, 1)
		lastReason = ""
	}
}

func goTestFile(root string, files []string, pkg, test string) string {
	var matches []string
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") {
			continue
		}
		fdir := path.Dir(file)
		if fdir != "." && !strings.HasSuffix(pkg, "/"+fdir) && pkg != fdir {
			continue
		}
		if definedTestsIn(root, file)[test] {
			matches = append(matches, file)
		}
	}
	if len(matches) > 0 {
		return matches[0]
	}
	return ""
}

func firstFileDefiningTest(root string, files []string, test string) string {
	for _, file := range files {
		if definedTestsIn(root, file)[test] {
			return file
		}
	}
	if len(files) == 1 {
		return files[0]
	}
	return ""
}

func scanNodeSkipped(root string, files []string, out string, stats *skipStats) {
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		mark := strings.Index(line, "# SKIP")
		if mark < 0 || !strings.Contains(line[:mark], "ok ") {
			continue
		}
		namePart := line[:mark]
		if i := strings.Index(namePart, " - "); i >= 0 {
			namePart = namePart[i+3:]
		}
		name := DecodeTAPName(strings.TrimSpace(namePart))
		reason := strings.TrimSpace(strings.TrimPrefix(line[mark:], "# SKIP"))
		if reason == "" {
			reason = "skipped"
		}
		file := nodeTestFile(root, files, name)
		stats.add(files, file, reason, 1)
		stats.testKeys[name] = true
	}
}

func nodeTestFile(root string, files []string, name string) string {
	for _, file := range files {
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			continue
		}
		text := string(body)
		for _, quote := range []string{"'", `"`, "`"} {
			if strings.Contains(text, quote+name+quote) {
				return file
			}
		}
	}
	if len(files) == 1 {
		return files[0]
	}
	return ""
}

func (s skipStats) filterOutcomes(outcomes map[string]bool) map[string]bool {
	if len(s.testKeys) == 0 {
		return outcomes
	}
	out := make(map[string]bool, len(outcomes))
	for key, passed := range outcomes {
		if !s.testKeys[key] {
			out[key] = passed
		}
	}
	return out
}

func (s skipStats) uncollected(root string, files []string, outcomes map[string]bool) []Uncollected {
	var result []Uncollected
	for _, file := range files {
		f := s.files[file]
		if f == nil || fileHasOutcome(root, file, outcomes) {
			continue
		}
		result = append(result, Uncollected{
			File:   file,
			Reason: fmt.Sprintf("all %d tests skipped: %s", f.count, f.common),
		})
	}
	return result
}

func (s skipStats) allSkipped(root string, files []string, outcomes map[string]bool) bool {
	if len(files) == 0 || len(s.uncollected(root, files, outcomes)) != len(files) {
		return false
	}
	for _, file := range files {
		if s.files[file] == nil {
			return false
		}
	}
	return true
}

func (s skipStats) changedTotals(files []string) (int, string) {
	total := 0
	counts := map[string]int{}
	for _, file := range files {
		f := s.files[file]
		if f == nil {
			continue
		}
		total += f.count
		for reason, n := range f.reasons {
			counts[reason] += n
		}
	}
	return total, mostCommonReason(counts)
}

func allSkippedError(stats skipStats, files []string) error {
	total, common := stats.changedTotals(files)
	return NoOutcome(fmt.Sprintf("all %d changed tests were skipped (most common reason: %s)", total, common))
}

func fileHasOutcome(root, file string, outcomes map[string]bool) bool {
	if _, whole := outcomes["suite"]; len(outcomes) == 0 || whole {
		return false
	}
	for key := range outcomes {
		if strings.Contains(key, "::") {
			if sameFilePath(strings.SplitN(key, "::", 2)[0], file) {
				return true
			}
			continue
		}
		if strings.HasSuffix(file, "_test.go") {
			if goOutcomeMatchesFile(root, file, key) {
				return true
			}
			continue
		}
		if nodeOutcomeMatchesFile(root, file, key) {
			return true
		}
	}
	return false
}

func sameFilePath(a, b string) bool {
	a, b = filepath.ToSlash(a), filepath.ToSlash(b)
	return a == b || strings.HasSuffix(a, "/"+b) || strings.HasSuffix(b, "/"+a)
}

func goOutcomeMatchesFile(root, file, key string) bool {
	test := key
	if i := strings.LastIndex(test, "."); i >= 0 {
		test = test[i+1:]
	}
	if i := strings.Index(test, "/"); i >= 0 {
		test = test[:i]
	}
	return definedTestsIn(root, file)[test]
}

func nodeOutcomeMatchesFile(root, file, key string) bool {
	body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return false
	}
	for _, quote := range []string{"'", `"`, "`"} {
		if strings.Contains(string(body), quote+key+quote) {
			return true
		}
	}
	return false
}

var nodeMissingModuleRe = regexp.MustCompile(`Cannot find module ['"]([^'"]+)['"]`)

func nodeMissingModuleCause(out string) error {
	m := nodeMissingModuleRe.FindStringSubmatch(out)
	if m == nil {
		return nil
	}
	return NoOutcome(fmt.Sprintf("the Node test dependencies are not installed: cannot find module %q", m[1]))
}
