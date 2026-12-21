// Package quality probes the lines a change touches for the code hygiene a reviewer would have to point
// out by hand: functions over the complexity (Go) or length bar (Go exact, other source languages
// heuristic), files over the length bar, and blocks copied inside the change across all recognized
// source languages.
//
// Two rules make the probe usable twice. It measures only the lines the change touches, because a
// five-year-old repository returns thousands of findings nobody acts on; and it names the languages it
// could not measure instead of passing them over, because silence there reads as clean.
package quality

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alesierraalta/tsp/internal/gitdiff"
)

// ErrUnusable marks a probe that measured no language the change touched.
var ErrUnusable = errors.New("quality probe unusable")

// The rules this package reports.
const (
	RuleComplexity     = "complexity"
	RuleDuplication    = "duplication"
	RuleFunctionLength = "function-length"
	RuleFileLength     = "file-length"
)

// Finding is one hygiene problem, located where a person can open it.
type Finding struct {
	Rule      string `json:"rule"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Message   string `json:"message"`
	Heuristic bool   `json:"heuristic,omitempty"`
}

// Report is what one probe measured.
type Report struct {
	Measured   []string  `json:"measured,omitempty"`
	Skipped    []string  `json:"skipped,omitempty"`
	NotChecked []string  `json:"not_checked,omitempty"`
	Findings   []Finding `json:"findings,omitempty"`
}

// Blocking reports whether the probe found anything worth fixing.
func (r Report) Blocking() bool { return len(r.Findings) > 0 }

// Deps are the process boundaries, injected so the decisions are testable.
type Deps struct {
	Git      gitdiff.Runner
	ReadFile func(string) ([]byte, error)
}

// Options are one probe.
type Options struct {
	Cwd              string
	Base             string // commit-ish the change is measured from; empty reads the working tree
	MaxComplexity    int    // functions scoring over this are reported; 0 means the default of 15
	DupWindow        int    // identical normalized lines that make a block; 0 means the default of 6
	MaxFunctionLines int    // functions longer than this are reported; 0 means the default of 80
	MaxFileLines     int    // files longer than this are reported when lines are added; 0 means the default of 800
	Deps             Deps
}

// Run probes the change and reports what it found, and what it could not look at.
func Run(ctx context.Context, opts Options) (Report, error) {
	d, limits := withDefaults(opts)
	report := newReport()
	root, err := gitdiff.Root(opts.Cwd, d.Git)
	if err != nil {
		return report, fmt.Errorf("%w: not a git repository: nothing to probe", ErrUnusable)
	}
	ranges, err := changedLines(root, opts.Base, d)
	if err != nil {
		return report, err
	}
	if len(ranges) == 0 {
		return report, nil
	}
	changed := changedPaths(ranges)
	source := classify(&report, changed)
	goFiles, sourceFiles, err := measurable(&report, source)
	if err != nil {
		return report, err
	}
	baseIdx := loadBaseIndex(root, opts.Base, changed, limits.DupWindow, d)
	candGoFuncs, candHeuristicFuncs := countCandidateFuncs(root, goFiles, sourceFiles, d)
	report.Findings = append(report.Findings, complexityFindings(root, goFiles, ranges, limits.MaxComplexity, limits.MaxFunctionLines, baseIdx, candGoFuncs, d)...)
	report.Findings = append(report.Findings, heuristicFunctionLengthFindings(root, sourceFiles, ranges, limits.MaxFunctionLines, baseIdx, candHeuristicFuncs, d)...)
	report.Findings = append(report.Findings, fileLengthFindings(root, sourceFiles, ranges, limits.MaxFileLines, d)...)
	dupes, err := duplicationFindings(root, sourceFiles, ranges, limits.DupWindow, baseIdx, d)
	if err != nil {
		return report, err
	}
	report.Findings = append(report.Findings, dupes...)
	report.Findings = append(report.Findings, deadCodeFindings(root, goFiles, d)...)
	report.NotChecked = append(report.NotChecked, deadCodeNote)
	sortFindings(report.Findings)
	return report, nil
}

// withDefaults fills the collaborators and the limits the probe runs with.
func withDefaults(opts Options) (Deps, Options) {
	d := opts.Deps
	if d.Git == nil {
		d.Git = gitdiff.Default
	}
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	if opts.MaxComplexity <= 0 {
		opts.MaxComplexity = 15
	}
	if opts.DupWindow <= 0 {
		opts.DupWindow = 6
	}
	if opts.MaxFunctionLines <= 0 {
		opts.MaxFunctionLines = 80
	}
	if opts.MaxFileLines <= 0 {
		opts.MaxFileLines = 800
	}
	return d, opts
}

// changedPaths lists the files the change touched, in a stable order.
func changedPaths(ranges map[string][]lineRange) []string {
	paths := make([]string, 0, len(ranges))
	for rel := range ranges {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	return paths
}

// newReport is the honest floor every run reports: the rules this probe does not implement.
func newReport() Report {
	return Report{NotChecked: []string{
		"test files: the bar governs shipped code, so Go *_test.go, JS/TS *.test.*/*.spec.*/test/tests/__tests__, and Python test_*.py/*_test.py/test/tests files are not measured",
	}}
}

// isTestFile reports whether a path is a test file excluded from quality measurement.
// It applies each language's runner convention (matching internal/surface and internal/impact):
// Go uses *_test.go only; JS/TS use *.test.*, *.spec.* and test/tests/__tests__ dirs;
// Python uses test_*.py, *_test.py and test/tests dirs.
func isTestFile(p string) bool {
	lower := filepath.ToSlash(strings.ToLower(p))
	segments := strings.Split(lower, "/")
	base := segments[len(segments)-1]
	dirs := segments[:len(segments)-1]
	switch filepath.Ext(lower) {
	case ".go":
		return strings.HasSuffix(base, "_test.go")
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx":
		return isJSTestFile(base, dirs)
	case ".py":
		return isPythonTestFile(base, dirs)
	}
	return false
}

func isJSTestFile(base string, dirs []string) bool {
	return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		hasDir(dirs, "test", "tests", "__tests__")
}

func isPythonTestFile(base string, dirs []string) bool {
	return strings.HasSuffix(base, "_test.py") ||
		(strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")) ||
		hasDir(dirs, "test", "tests")
}

func hasDir(dirs []string, names ...string) bool {
	for _, d := range dirs {
		for _, n := range names {
			if d == n {
				return true
			}
		}
	}
	return false
}

// classify groups the changed paths by language and records what is not source at all.
func classify(report *Report, changed []string) map[string][]string {
	source := map[string][]string{}
	for _, p := range changed {
		if isTestFile(p) {
			continue
		}
		language, isSource := languageOf(p)
		if !isSource {
			report.Skipped = appendUnique(report.Skipped, "not source: "+filepath.ToSlash(p))
			continue
		}
		source[language] = append(source[language], p)
	}
	return source
}

// measurable returns the Go files and all recognized source files to measure, and refuses to report clean
// when no source language was touched at all.
func measurable(report *Report, source map[string][]string) ([]string, []string, error) {
	var goFiles, sourceFiles []string
	for _, language := range sortedKeys(source) {
		report.Measured = append(report.Measured, language)
		sourceFiles = append(sourceFiles, source[language]...)
		if language != "go" {
			report.NotChecked = appendUnique(report.NotChecked, "complexity for "+language+" ("+fmt.Sprint(len(source[language]))+" file(s)): not implemented yet")
			continue
		}
		goFiles = source[language]
	}
	if len(report.Measured) == 0 {
		return nil, nil, fmt.Errorf("%w: the change touched no language this probe measures (%s)", ErrUnusable, strings.Join(report.Skipped, "; "))
	}
	sort.Strings(sourceFiles)
	return goFiles, sourceFiles, nil
}

// sortFindings orders the report so two runs on the same change print the same lines.
func sortFindings(findings []Finding) {
	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Rule < b.Rule
	})
}

// baseIndex caches normalized function body hashes and duplication window counts from the base
// versions of deleted/modified/changed files, so code that was only moved is not reported as touched.
type baseIndex struct {
	goFuncs        map[[32]byte]int
	heuristicFuncs map[[32]byte]int
	blocks         map[string]int
}

func loadBaseIndex(root, base string, changed []string, window int, d Deps) baseIndex {
	idx := baseIndex{
		goFuncs:        map[[32]byte]int{},
		heuristicFuncs: map[[32]byte]int{},
		blocks:         map[string]int{},
	}
	baseRef := base
	if baseRef == "" {
		baseRef = "HEAD"
	}
	for _, rel := range baseCandidatePaths(root, baseRef, changed, d) {
		if isTestFile(rel) {
			continue
		}
		language, isSource := languageOf(rel)
		if !isSource {
			continue
		}
		out, err := d.Git(root, "show", baseRef+":"+rel)
		if err != nil {
			continue
		}
		body := []byte(out)
		spec := specFor(language)
		if language == "go" {
			indexBaseGoFile(&idx, rel, body)
		} else {
			indexBaseHeuristicFile(&idx, body, spec)
		}
		indexBaseBlocks(&idx, body, window, spec)
	}
	return idx
}

func baseCandidatePaths(root, baseRef string, changed []string, d Deps) []string {
	seen := map[string]bool{}
	var paths []string
	addPath := func(p string) {
		p = filepath.ToSlash(strings.TrimSpace(p))
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	for _, p := range changed {
		addPath(p)
	}
	if out, err := d.Git(root, "diff", "--name-only", "--diff-filter=DM", "--no-renames", "--end-of-options", baseRef, "--"); err == nil {
		for _, p := range strings.Split(out, "\n") {
			addPath(p)
		}
	}
	return paths
}

func hashNormalizedBody(lines []string, start, end int) [32]byte {
	if start < 1 {
		start = 1
	}
	if end > len(lines) {
		end = len(lines)
	}
	parts := make([]string, 0, end-start+1)
	for i := start - 1; i < end; i++ {
		if n := normalizeLine(lines[i]); n != "" {
			parts = append(parts, n)
		}
	}
	return sha256.Sum256([]byte(strings.Join(parts, "\n")))
}

func indexBaseGoFile(idx *baseIndex, rel string, body []byte) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, body, 0)
	if err != nil {
		return
	}
	lines := strings.Split(string(body), "\n")
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start := fset.Position(fn.Body.Lbrace).Line
		end := fset.Position(fn.Body.Rbrace).Line
		idx.goFuncs[hashNormalizedBody(lines, start, end)]++
	}
}

func indexBaseHeuristicFile(idx *baseIndex, body []byte, spec langSpec) {
	lines := strings.Split(string(body), "\n")
	for _, fn := range detectFunctions(body, spec) {
		idx.heuristicFuncs[hashNormalizedBody(lines, fn.start, fn.end)]++
	}
}

func indexBaseBlocks(idx *baseIndex, body []byte, window int, spec langSpec) {
	if window <= 0 {
		return
	}
	lines := strings.Split(string(body), "\n")
	normalized := make([]string, len(lines))
	for i, line := range lines {
		normalized[i] = normalizeLine(line)
	}
	for i := 0; i+window <= len(lines); i++ {
		key, ok := windowSignature(normalized, i, window, spec)
		if !ok {
			continue
		}
		idx.blocks[key]++
	}
}

// complexityFindings scores the Go functions the change touches and reports the ones over the complexity or length bar.
func complexityFindings(root string, files []string, ranges map[string][]lineRange, bar, maxFuncLines int, baseIdx baseIndex, candGoFuncs map[[32]byte]int, d Deps) []Finding {
	var findings []Finding
	for _, rel := range files {
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		findings = append(findings, fileComplexity(root, rel, ranges[filepath.ToSlash(rel)], bar, maxFuncLines, baseIdx, candGoFuncs, d)...)
	}
	return findings
}

func readSourceLines(root, rel string, d Deps) ([]byte, []string, bool) {
	body, err := d.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return nil, nil, false
	}
	return body, strings.Split(string(body), "\n"), true
}

// fileComplexity scores one parsed file, keeping the functions whose lines meet the change.
func fileComplexity(root, rel string, touched []lineRange, bar, maxFuncLines int, baseIdx baseIndex, candGoFuncs map[[32]byte]int, d Deps) []Finding {
	fset := token.NewFileSet()
	body, lines, ok := readSourceLines(root, rel, d)
	if !ok {
		return nil
	}
	file, err := parser.ParseFile(fset, filepath.Join(root, rel), body, 0)
	if err != nil {
		return nil
	}
	whole := wholeFile(touched)
	var findings []Finding
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		findings = append(findings, goFuncFindings(fset, rel, fn, lines, touched, whole, bar, maxFuncLines, baseIdx, candGoFuncs)...)
	}
	return findings
}

func shouldCheckSpan(base, cand map[[32]byte]int, lines []string, touched []lineRange, whole bool, spanStart, spanEnd, bodyStart, bodyEnd int) bool {
	if !whole && !intersects(touched, spanStart, spanEnd) {
		return false
	}
	h := hashNormalizedBody(lines, bodyStart, bodyEnd)
	return cand[h] > base[h]
}

func goFuncFindings(fset *token.FileSet, rel string, fn *ast.FuncDecl, lines []string, touched []lineRange, whole bool, bar, maxFuncLines int, baseIdx baseIndex, candGoFuncs map[[32]byte]int) []Finding {
	start := fset.Position(fn.Pos()).Line
	end := fset.Position(fn.End()).Line
	bodyStart := fset.Position(fn.Body.Lbrace).Line
	bodyEnd := fset.Position(fn.Body.Rbrace).Line
	if !shouldCheckSpan(baseIdx.goFuncs, candGoFuncs, lines, touched, whole, start, end, bodyStart, bodyEnd) {
		return nil
	}
	var findings []Finding
	if score := Score(fn); score > bar {
		findings = append(findings, Finding{
			Rule:    RuleComplexity,
			File:    filepath.ToSlash(rel),
			Line:    start,
			Message: fmt.Sprintf("%s scores %d over the bar of %d: split it or name why it stays", fn.Name.Name, score, bar),
		})
	}
	if length := end - start + 1; length > maxFuncLines {
		findings = append(findings, Finding{
			Rule:    RuleFunctionLength,
			File:    filepath.ToSlash(rel),
			Line:    start,
			Message: fmt.Sprintf("function %s is %d lines (max %d): split it so a reader loads less", fn.Name.Name, length, maxFuncLines),
		})
	}
	return findings
}

// heuristicFunctionLengthFindings measures non-Go recognized source files with the data-driven
// function boundary detector and marks every finding heuristic.
func heuristicFunctionLengthFindings(root string, files []string, ranges map[string][]lineRange, maxFuncLines int, baseIdx baseIndex, candHeuristicFuncs map[[32]byte]int, d Deps) []Finding {
	var findings []Finding
	for _, rel := range files {
		language, isSource := languageOf(rel)
		if !isSource || language == "go" {
			continue
		}
		touched := ranges[filepath.ToSlash(rel)]
		if len(touched) == 0 {
			continue
		}
		findings = append(findings, fileHeuristicFunctionLengths(root, rel, language, touched, maxFuncLines, baseIdx, candHeuristicFuncs, d)...)
	}
	return findings
}

func fileHeuristicFunctionLengths(root, rel, language string, touched []lineRange, maxFuncLines int, baseIdx baseIndex, candHeuristicFuncs map[[32]byte]int, d Deps) []Finding {
	body, lines, ok := readSourceLines(root, rel, d)
	if !ok {
		return nil
	}
	whole := wholeFile(touched)
	var findings []Finding
	for _, fn := range detectFunctions(body, specFor(language)) {
		if !shouldCheckSpan(baseIdx.heuristicFuncs, candHeuristicFuncs, lines, touched, whole, fn.start, fn.end, fn.start, fn.end) {
			continue
		}
		if length := fn.end - fn.start + 1; length > maxFuncLines {
			findings = append(findings, Finding{
				Rule:      RuleFunctionLength,
				File:      filepath.ToSlash(rel),
				Line:      fn.start,
				Heuristic: true,
				Message:   fmt.Sprintf("function %s is %d lines (max %d, heuristic): split it so a reader loads less", fn.name, length, maxFuncLines),
			})
		}
	}
	return findings
}

// fileLengthFindings reports any recognized source file the change added lines to that ends over the bar.
func fileLengthFindings(root string, files []string, ranges map[string][]lineRange, bar int, d Deps) []Finding {
	var findings []Finding
	for _, rel := range files {
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		if len(ranges[filepath.ToSlash(rel)]) == 0 {
			continue
		}
		body, err := d.ReadFile(filepath.Join(root, rel))
		if err != nil {
			continue
		}
		if n := countLines(body); n > bar {
			findings = append(findings, Finding{
				Rule:    RuleFileLength,
				File:    filepath.ToSlash(rel),
				Line:    1,
				Message: fmt.Sprintf("file is %d lines (max %d): split it so a reader loads less", n, bar),
			})
		}
	}
	return findings
}

// countLines counts text lines in body, counting a final line without a trailing newline.
func countLines(body []byte) int {
	if len(body) == 0 {
		return 0
	}
	n := bytes.Count(body, []byte{'\n'})
	if body[len(body)-1] != '\n' {
		n++
	}
	return n
}

// duplicationFindings compares normalized windows inside the change: a block copied twice in changed
// code is a review comment the author can still act on. Overlapping windows of one copy are not a
// duplicate, so a pair only counts when the two occurrences do not overlap, and one copy is reported
// once even as its windows slide.
func duplicationFindings(root string, files []string, ranges map[string][]lineRange, window int, baseIdx baseIndex, d Deps) ([]Finding, error) {
	blocks := collectBlocks(root, files, ranges, window, d)
	candidates := duplicatePairs(blocks, window, baseIdx)
	return dropSlidingCopies(candidates, window), nil
}

// occurrence is one place a block of lines appears, and whether the change touches it.
type occurrence struct {
	file         string
	line         int
	touched      bool
	startTouched bool
}

type dupCandidate struct {
	finding      Finding
	startTouched bool
}

// collectBlocks indexes every window of every changed file by its normalized content. Occurrences
// outside the change are kept too, so a copy inside the change is still caught.
func collectBlocks(root string, files []string, ranges map[string][]lineRange, window int, d Deps) map[string][]occurrence {
	blocks := map[string][]occurrence{}
	for _, rel := range files {
		body, err := d.ReadFile(filepath.Join(root, rel))
		if err != nil {
			continue
		}
		language, _ := languageOf(rel)
		spec := specFor(language)
		lines := strings.Split(string(body), "\n")
		normalized := make([]string, len(lines))
		for i, line := range lines {
			normalized[i] = normalizeLine(line)
		}
		whole := wholeFile(ranges[filepath.ToSlash(rel)])
		touched := ranges[filepath.ToSlash(rel)]
		for i := 0; i+window <= len(lines); i++ {
			key, ok := windowSignature(normalized, i, window, spec)
			if !ok {
				continue
			}
			blocks[key] = append(blocks[key], occurrence{
				file:         filepath.ToSlash(rel),
				line:         i + 1,
				touched:      whole || intersects(touched, i+1, i+window),
				startTouched: whole || intersects(touched, i+1, i+1),
			})
		}
	}
	return blocks
}

// duplicatePairs pairs two non-overlapping occurrences of the same block in one file: a window pair that
// overlaps is the same copy seen through a sliding window, not a second copy.
func duplicatePairs(blocks map[string][]occurrence, window int, baseIdx baseIndex) []dupCandidate {
	var findings []dupCandidate
	for key, occurrences := range blocks {
		if len(occurrences) < 2 || len(occurrences) <= baseIdx.blocks[key] {
			continue
		}
		sort.Slice(occurrences, func(i, j int) bool {
			if occurrences[i].file != occurrences[j].file {
				return occurrences[i].file < occurrences[j].file
			}
			return occurrences[i].line < occurrences[j].line
		})
		findings = append(findings, firstPairPerCopy(occurrences, window)...)
	}
	return findings
}

// firstPairPerCopy reports each touched copy once, pointing at the earliest non-overlapping
// occurrence in the same file. When a copy is inserted before an existing untouched occurrence,
// it reports the touched copy pointing at the later one.
func firstPairPerCopy(occurrences []occurrence, window int) []dupCandidate {
	var findings []dupCandidate
	for i := range occurrences {
		if !occurrences[i].touched {
			continue
		}
		if other, ok := pairPartner(occurrences, i, window); ok {
			findings = append(findings, newDupCandidate(occurrences[i], other, window))
		}
	}
	return findings
}

func pairPartner(occurrences []occurrence, i, window int) (occurrence, bool) {
	cur := occurrences[i]
	for j := 0; j < i; j++ {
		if occurrences[j].file == cur.file && cur.line-occurrences[j].line >= window {
			return occurrences[j], true
		}
	}
	for j := i + 1; j < len(occurrences); j++ {
		if occurrences[j].file == cur.file && !occurrences[j].touched && occurrences[j].line-cur.line >= window {
			return occurrences[j], true
		}
	}
	return occurrence{}, false
}

func newDupCandidate(a, b occurrence, window int) dupCandidate {
	return dupCandidate{
		finding: Finding{
			Rule:    RuleDuplication,
			File:    a.file,
			Line:    a.line,
			Message: fmt.Sprintf("this %d-line block also appears at %s:%d: keep one of them", window, b.file, b.line),
		},
		startTouched: a.startTouched,
	}
}

// dropSlidingCopies keeps one finding per copied block: a block of N lines produces N overlapping
// candidates, and the author only has one decision to make.
func dropSlidingCopies(candidates []dupCandidate, window int) []Finding {
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i].finding, candidates[j].finding
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	var kept []Finding
	lastIdxByFile := map[string]int{}
	lastStartTouched := map[string]bool{}
	for _, c := range candidates {
		f := c.finding
		idx, seen := lastIdxByFile[f.File]
		if seen && f.Line-kept[idx].Line < window {
			if !lastStartTouched[f.File] && c.startTouched {
				kept[idx] = f
				lastStartTouched[f.File] = true
			}
			continue
		}
		lastIdxByFile[f.File] = len(kept)
		lastStartTouched[f.File] = c.startTouched
		kept = append(kept, f)
	}
	return kept
}

// windowSignature is the canonical form of a window of lines, or false when the window has too little
// substance to count: blank lines, braces and comments repeat for honest reasons.
func windowSignature(normalized []string, start, window int, spec langSpec) (string, bool) {
	parts := make([]string, 0, window)
	content := 0
	for _, line := range normalized[start : start+window] {
		if line != "" && !structural(line, spec) {
			content++
		}
		parts = append(parts, line)
	}
	// Braces, blanks and comments repeat for honest reasons: a window needs real statements in it before
	// an identical window elsewhere counts as a copied block.
	if content < 3 {
		return "", false
	}
	return strings.Join(parts, "\x1f"), true
}

// structural reports a line that carries punctuation or commentary but no statement of its own.
func structural(line string, spec langSpec) bool {
	switch line {
	case "", "{", "}", "};", ")", "else {", "return", "break", "continue":
		return true
	}
	return isCommentLine(line, spec)
}

// normalizeLine removes the whitespace that formatting decides, so indentation does not hide a copy.
func normalizeLine(line string) string { return strings.Join(strings.Fields(line), " ") }

// lineRange is one run of changed lines in the new version of a file.
type lineRange struct{ first, last int }

// wholeFile reports whether the ranges mean "the entire file", which is how a new file is treated.
func wholeFile(ranges []lineRange) bool {
	spans := make([]gitdiff.Range, 0, len(ranges))
	for _, r := range ranges {
		spans = append(spans, gitdiff.Range{First: r.first, Last: r.last})
	}
	return gitdiff.WholeFile(spans)
}

// intersects reports whether [first,last] meets any changed range.
func intersects(ranges []lineRange, first, last int) bool {
	for _, r := range ranges {
		if first <= r.last && r.first <= last {
			return true
		}
	}
	return false
}

// changedLines reads the new-side line ranges of the change: the hunks of the diff, plus every line of
// each untracked file, because the whole file is new.
func changedLines(root, base string, d Deps) (map[string][]lineRange, error) {
	found, err := gitdiff.ChangedRanges(root, base, d.Git)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnusable, err)
	}
	ranges := make(map[string][]lineRange, len(found))
	for path, spans := range found {
		for _, span := range spans {
			ranges[path] = append(ranges[path], lineRange{first: span.First, last: span.Last})
		}
	}
	return ranges, nil
}

// languageOf names the language of a path and whether it is source at all.
func languageOf(p string) (string, bool) {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".go":
		return "go", true
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript", true
	case ".ts", ".tsx":
		return "typescript", true
	case ".py":
		return "python", true
	case ".rb":
		return "ruby", true
	case ".rs":
		return "rust", true
	case ".java":
		return "java", true
	case ".c", ".h", ".cc", ".cpp", ".hpp":
		return "c/c++", true
	case ".sh", ".bash":
		return "shell", true
	case "":
		return "", false
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".md", ".json", ".yml", ".yaml", ".toml", ".txt", ".lock", ".mod", ".sum":
		return "", false
	}
	return "unclassified", true
}

func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
