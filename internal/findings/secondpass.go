package findings

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/alesierraalta/tsp/internal/gate"
	"github.com/alesierraalta/tsp/internal/plan"
)

// maxUnnamedSources bounds the second pass's list: naming 12 files lost the gain that naming 40 measured.
const maxUnnamedSources = 40

// Large-change thresholds for enabling the second pass automatically when the operator has not set
// `second-pass` explicitly: reading 4 measured 480-700-line multi-file changes (30 -> 50 of 72,
// p < 0.001), whereas reading 2 showed small single-defect changes gain nothing at +40% cost.
const (
	largeChangeMinLines = 300
	largeChangeMinFiles = 2
)

// isLargeChange reports whether the branch's production diff is large enough to trigger the
// automatic second pass and still has at least one changed production file not named by a finding.
func isLargeChange(top, snap string, records []Finding) bool {
	run := func(dir string, args ...string) (string, error) { return gitIn(dir, nil, args...) }
	base, e := resolveBaseWith(top, "", run)
	if e != nil {
		return false
	}
	mergeBase, e := mergeBaseOfWith(top, base, "HEAD", run)
	if e != nil {
		return false
	}
	out, e := gitIn(top, nil, "-c", "core.quotepath=false", "diff", "--numstat", "--no-renames", "-z", mergeBase, snap)
	if e != nil {
		return false
	}
	var prodFiles []string
	var prodLines int
	for entry := range strings.SplitSeq(out, "\x00") {
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		path := filepath.ToSlash(strings.TrimSpace(parts[2]))
		if !gate.IsProductionSource(path) {
			continue
		}
		prodFiles = append(prodFiles, path)
		if parts[0] != "-" {
			if n, err := strconv.Atoi(parts[0]); err == nil {
				prodLines += n
			}
		}
		if parts[1] != "-" {
			if n, err := strconv.Atoi(parts[1]); err == nil {
				prodLines += n
			}
		}
	}
	if len(prodFiles) < largeChangeMinFiles || prodLines < largeChangeMinLines {
		return false
	}
	rows := findingRows(top, records)
	for _, f := range prodFiles {
		if _, err := os.Stat(filepath.Join(top, filepath.FromSlash(f))); err == nil && !namesPath(rows, f) {
			return true
		}
	}
	return false
}

// unnamedSources is the part of the second-pass message that names the production sources no recorded finding names,
// largest first: those the branch changes, or every one in the repository when the branch changes none. In large code
// an agent stops after a few files, and asking it only to look again mostly adds unfounded tests.
func unnamedSources(top, snap string, records []Finding) string {
	files, e := branchSources(top, snap)
	if e != nil || len(files) == 0 {
		if files, e = trackedSources(top); e != nil {
			return ""
		}
	}
	rows := findingRows(top, records)
	sizes := map[string]int64{}
	files = slices.DeleteFunc(files, func(f string) bool {
		info, e := os.Stat(filepath.Join(top, filepath.FromSlash(f)))
		if e != nil || namesPath(rows, f) {
			return true
		}
		sizes[f] = info.Size()
		return false
	})
	if len(files) == 0 {
		return ""
	}
	slices.SortStableFunc(files, func(a, b string) int { return int(sizes[b] - sizes[a]) })
	more := ""
	if n := len(files) - maxUnnamedSources; n > 0 {
		files, more = files[:maxUnnamedSources], fmt.Sprintf("\n(and %d smaller ones)", n)
	}
	return "\nNo finding names these source files yet. Read each one against the contract:\n- " + strings.Join(files, "\n- ") + more +
		"\nMost of them hold no defect. Pin one only when you can copy the sentence of the contract it breaks, and start " +
		"the finding with that sentence. A check that no sentence promises is not a defect, however sensible it looks."
}

// branchSources lists the production sources that differ between the branch's base and the judged tree.
func branchSources(top, snap string) ([]string, error) {
	run := func(dir string, args ...string) (string, error) { return gitIn(dir, nil, args...) }
	base, e := resolveBaseWith(top, "", run)
	if e != nil {
		return nil, e
	}
	mergeBase, e := mergeBaseOfWith(top, base, "HEAD", run)
	if e != nil {
		return nil, e
	}
	return changedSource(top, mergeBase, snap)
}

func trackedSources(top string) ([]string, error) {
	out, e := gitIn(top, nil, "ls-files", "-z")
	if e != nil {
		return nil, e
	}
	return slices.DeleteFunc(strings.Split(out, "\x00"), func(f string) bool { return f == "" || !gate.IsProductionSource(f) }), nil
}

// findingRows returns the plan's lines that name a recorded finding's test, so a row left by older work hides no file.
func findingRows(top string, records []Finding) string {
	p, e := plan.ResolvePath(top, nil)
	if e != nil {
		return ""
	}
	body, e := os.ReadFile(filepath.Join(top, filepath.FromSlash(p)))
	if e != nil {
		return ""
	}
	var rows []string
	for line := range strings.Lines(string(body)) {
		if slices.ContainsFunc(records, func(f Finding) bool { return f.Test != "" && strings.Contains(line, planTestName(f)) }) {
			rows = append(rows, line)
		}
	}
	return strings.Join(rows, "")
}

// namesPath reports whether text names path as a whole: value.go is not named by myvalue.go or pkg/value.go.
func namesPath(text, path string) bool {
	return regexp.MustCompile(`(^|[^\w./-])(\./)?` + regexp.QuoteMeta(path) + `($|[^\w/-])`).MatchString(text)
}
