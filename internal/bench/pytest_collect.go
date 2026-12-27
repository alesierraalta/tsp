package bench

import (
	"path/filepath"
	"sort"
	"strings"
)

// Uncollected identifies a pytest file that never produced a test verdict.
type Uncollected struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
	// OutOfScope says the suite that ran leaves the file out; it holds tests another run could judge.
	OutOfScope bool `json:"-"`
}

func pytestUncollected(out string) []Uncollected {
	reasons := pytestCollectionReasons(out)
	var result []Uncollected
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if entry, ok := pytestSummaryEntry(strings.TrimSpace(strings.TrimRight(line, "\r")), reasons); ok && !seen[entry.File] {
			seen[entry.File] = true
			result = append(result, entry)
		}
	}
	return result
}

// pytestCollectionReasons reads each collection block's exception line, stopping at the next banner or
// subsection heading so later sections never supply another file's reason.
func pytestCollectionReasons(out string) map[string]string {
	reasons := map[string]string{}
	current := ""
	capture := false
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if at := strings.Index(line, "ERROR collecting "); at >= 0 {
			current = cleanPytestPath(line[at+len("ERROR collecting "):])
			capture = true
			continue
		}
		if isPytestSectionLine(trimmed) {
			current, capture = "", false
			continue
		}
		if capture && current != "" && strings.HasPrefix(trimmed, "E ") {
			if reason := strings.TrimSpace(strings.TrimPrefix(trimmed, "E")); reason != "" {
				reasons[current] = capPytestReason(reason)
			}
		}
	}
	return reasons
}

func pytestSummaryEntry(line string, reasons map[string]string) (Uncollected, bool) {
	if !strings.HasPrefix(line, "ERROR ") {
		return Uncollected{}, false
	}
	rest := strings.TrimPrefix(line, "ERROR ")
	if strings.HasPrefix(rest, "collecting ") || strings.HasPrefix(rest, ":") {
		return Uncollected{}, false
	}
	file, reason, _ := strings.Cut(rest, " - ")
	file = cleanPytestPath(file)
	if !strings.HasSuffix(file, ".py") || strings.Contains(file, "::") {
		return Uncollected{}, false
	}
	reason = strings.TrimSpace(reason)
	if sectionReason := reasonForPytestFile(file, reasons); sectionReason != "" {
		reason = sectionReason
	}
	if reason == "" {
		reason = "pytest reported a collection error"
	}
	return Uncollected{File: file, Reason: reason}, true
}

// isPytestSectionLine reports whether a trimmed line is a pytest section banner or subsection heading,
// which ends the collection block currently being read.
func isPytestSectionLine(trimmed string) bool {
	if strings.HasPrefix(trimmed, "===") && strings.HasSuffix(trimmed, "===") {
		return true
	}
	return strings.HasPrefix(trimmed, "___") && strings.HasSuffix(trimmed, "___")
}

// maxPytestReason caps one exception line while keeping ordinary exception messages whole.
const maxPytestReason = 1000

func capPytestReason(reason string) string {
	r := []rune(reason)
	if len(r) <= maxPytestReason {
		return reason
	}
	return strings.TrimSpace(string(r[:maxPytestReason-3])) + "..."
}

// cleanPytestPath is a file path pytest printed in a heading or summary, without decoration.
func cleanPytestPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `_ `)
	p = strings.Trim(p, `"'`)
	p = strings.TrimPrefix(p, "./")
	return filepath.ToSlash(p)
}

// reasonForPytestFile matches a summary path to the collection block even when pytest spelled one absolute
// and the other relative.
func reasonForPytestFile(file string, reasons map[string]string) string {
	if reason := reasons[file]; reason != "" {
		return reason
	}
	keys := make([]string, 0, len(reasons))
	for key := range reasons {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if reason := reasons[key]; reason != "" && (strings.HasSuffix(key, "/"+file) || strings.HasSuffix(file, "/"+key)) {
			return reason
		}
	}
	return ""
}
