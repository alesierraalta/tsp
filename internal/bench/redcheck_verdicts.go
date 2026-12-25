package bench

import (
	"encoding/json"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	noTestsReason   = "no tests found"
	noOutcomeReason = "the suite reported no outcome for its tests"
	ignoredReason   = "ignored by git: no round records it, so it is not covered"
)

// IgnoredTests are the changed tests git ignores. A later review could not find them, so they are judged apart
// from the rest and never count as the change's witness.
type IgnoredTests struct {
	Files       []string
	Judged      []string
	Red         []string
	PinsNothing []string
}

// Unjudged is the error of a run with nothing to run, for a reader that takes a report for a judgement; nil otherwise.
func (r RedCheckReport) Unjudged() error {
	if !r.NothingRan {
		return nil
	}
	reasons := make([]string, len(r.Uncollected))
	for i, u := range r.Uncollected {
		reasons[i] = u.File + " (" + u.Reason + ")"
	}
	return NoOutcome("no changed test holds anything to run: " + strings.Join(reasons, "; "))
}

// Listed is the report as redcheck shows it: every ignored test is named as not covered, and its verdict is listed
// only beside a witness a round can record, so it never reads as one by itself.
func (r RedCheckReport) Listed() RedCheckReport {
	if len(r.Ignored.Files) == 0 {
		return r
	}
	if len(r.Red) > 0 {
		r.TestFiles = uniqueSorted(slices.Concat(r.TestFiles, r.Ignored.Judged))
		r.Red = uniqueSorted(slices.Concat(r.Red, r.Ignored.Red))
		r.PinsNothing = uniqueSorted(slices.Concat(r.PinsNothing, r.Ignored.PinsNothing))
	}
	r.Uncollected = slices.Clone(r.Uncollected)
	for _, file := range r.Ignored.Files {
		r.Uncollected = append(r.Uncollected, Uncollected{File: file, Reason: ignoredReason})
	}
	return r
}

// splitIgnored separates the changed tests git ignores. A git that cannot answer ignores nothing.
func splitIgnored(root string, files []string) (covered, ignored []string) {
	args := []string{"--literal-pathspecs", "-C", root, "ls-files", "-o", "-i", "--exclude-standard", "-z", "--"}
	cmd := exec.Command("git", append(args, files...)...)
	cmd.Env = RepoFreeEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return files, nil
	}
	set := map[string]bool{}
	for _, rel := range strings.Split(string(out), "\x00") {
		set[rel] = true
	}
	for _, file := range files {
		if set[file] {
			ignored = append(ignored, file)
		} else {
			covered = append(covered, file)
		}
	}
	return covered, ignored
}

func without(files, drop []string) []string {
	if len(drop) == 0 {
		return files
	}
	kept := []string{}
	for _, file := range files {
		if !slices.Contains(drop, file) {
			kept = append(kept, file)
		}
	}
	return kept
}

// judgeIgnored runs the ignored tests on their own, so one that cannot be built costs no other verdict. A run that
// fails leaves them named and unjudged.
func judgeIgnored(head, root string, stage, ignored []string, suite, runner string, covered RedCheckReport, timeout time.Duration) IgnoredTests {
	result := IgnoredTests{Files: ignored}
	rep, _, _, _, err := judgeFiles(RedCheckReport{}, head, root, stage, ignored, suite, runner, timeout)
	if err != nil {
		return result
	}
	listed := slices.Concat(covered.Red, covered.PinsNothing)
	result.Judged = rep.TestFiles
	result.Red = without(rep.Red, listed)
	result.PinsNothing = without(rep.PinsNothing, listed)
	return result
}

// pythonFilesExcluded names the Python files the repository's own python_files keeps pytest from collecting.
func pythonFilesExcluded(root string, files []string) (excluded []Uncollected) {
	patterns, _ := pytestPythonFiles(root)
	if len(patterns) == 0 || slices.ContainsFunc(patterns, func(p string) bool { return strings.Contains(p, "/") }) {
		return nil
	}
	for _, file := range files {
		if strings.HasSuffix(file, ".py") && !matchesAny(patterns, path.Base(file)) {
			excluded = append(excluded, Uncollected{File: file, Reason: "not collected: the repository's python_files does not name it"})
		}
	}
	return excluded
}

func matchesAny(patterns []string, base string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		ok, _ := path.Match(p, base)
		return ok
	})
}

// namedByPythonFiles reports whether the repository's python_files names a file the default rule does not. A
// pattern that matches every module names no test convention, so it adds nothing.
func namedByPythonFiles(root, rel string) bool {
	base := path.Base(rel)
	if root == "" || !strings.HasSuffix(base, ".py") || base == "conftest.py" || base == "__init__.py" {
		return false
	}
	if ignoredPathRe.MatchString(rel) || scratchPathRe.MatchString(rel) || fixtureDirRe.MatchString(rel) {
		return false
	}
	patterns, _ := pytestPythonFiles(root)
	specific := slices.DeleteFunc(patterns, func(p string) bool { return p == "*" || p == "*.py" })
	return matchesAny(specific, base)
}

var bareJestTestRe = regexp.MustCompile(`(^|/)(test|spec)\.[jt]sx?$`)

// namedByJest reports whether rel is a bare test.ts or spec.js, which jest collects by default.
func namedByJest(root, rel string) bool {
	if !bareJestTestRe.MatchString(rel) || ignoredPathRe.MatchString(rel) || fixtureDirRe.MatchString(rel) {
		return false
	}
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return false
	}
	runner, _ := nodeRunner(data)
	return runner == "npx jest"
}

// fileRun is what one run of a suite said, as far as one test file is concerned.
type fileRun struct {
	root, suite, out string
	explicit         bool
	files            []string
	after            map[string]bool
}

// settle names each file the run gave no verdict, with the reason, skipping the ones already named and the ones a
// new-code witness covers.
func (run fileRun) settle(named []Uncollected, newCode []string) (unjudged []Uncollected) {
	for _, file := range run.files {
		if slices.ContainsFunc(named, func(u Uncollected) bool { return sameFilePath(u.File, file) }) {
			continue
		}
		if !strings.HasSuffix(file, ".py") && slices.Contains(newCode, path.Dir(file)) {
			continue
		}
		if reason := run.unjudgedReason(file); reason != "" {
			unjudged = append(unjudged, Uncollected{File: file, Reason: reason, OutOfScope: !strings.HasPrefix(reason, noTestsReason)})
		}
	}
	return unjudged
}

func (run fileRun) unjudgedReason(file string) string {
	switch ext := path.Ext(file); {
	case strings.HasSuffix(file, "_test.go"):
		return run.goReason(file)
	case ext == ".py":
		return run.pythonReason(file)
	case ext == ".rs":
		return run.cargoReason(file)
	case isNodeTestExt(ext):
		return run.nodeReason(file)
	case isTestLikeShellPath(file):
		if _, parse, err := perTestCommand(run.suite); err == nil && parse != nil {
			return unknownRunnerReason(file)
		}
	}
	return ""
}

func goTestFuncs(root, file string) (names []string, benchmarks, parsed bool) {
	tree, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, file), nil, 0)
	if err != nil {
		return nil, false, false
	}
	for _, decl := range tree.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name == "TestMain" {
			continue
		}
		switch name := fn.Name.Name; {
		case isGoTestName(name):
			names = append(names, name)
		case strings.HasPrefix(name, "Benchmark"):
			benchmarks = true
		}
	}
	return names, benchmarks, true
}

func isGoTestName(name string) bool {
	return strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz") || strings.HasPrefix(name, "Example")
}

// goStaticReason is what the source alone says about a Go test file go test can run nothing from.
func goStaticReason(root, suite, file string) string {
	base := path.Base(file)
	if strings.HasPrefix(base, "_") || strings.HasPrefix(base, ".") {
		return "go ignores files whose name starts with _ or ."
	}
	if !strings.Contains(suite, "-tags") && !strings.Contains(os.Getenv("GOFLAGS"), "-tags") {
		if match, err := build.Default.MatchFile(filepath.Join(root, path.Dir(file)), base); err == nil && !match {
			return "excluded by build constraints"
		}
	}
	names, benchmarks, parsed := goTestFuncs(root, file)
	switch {
	case !parsed || len(names) > 0:
		return ""
	case benchmarks:
		return noTestsReason + ": only benchmarks, which redcheck does not run"
	}
	return noTestsReason
}

var goModuleRe = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)`)

// goPackagePath is the import path go test reports for a file's package, or "" when no go.mod names one.
func goPackagePath(root, file string) string {
	dir := path.Dir(file)
	for at := dir; ; at = path.Dir(at) {
		if data, err := os.ReadFile(filepath.Join(root, at, "go.mod")); err == nil {
			m := goModuleRe.FindSubmatch(data)
			if m == nil {
				return ""
			}
			rel, _ := filepath.Rel(at, dir)
			return path.Join(string(m[1]), filepath.ToSlash(rel))
		}
		if at == "." || at == "/" {
			return ""
		}
	}
}

func (run fileRun) goReason(file string) string {
	if reason := goStaticReason(run.root, run.suite, file); reason != "" {
		return reason
	}
	names, _, parsed := goTestFuncs(run.root, file)
	if !parsed {
		names = nil
	}
	pkg := goPackagePath(run.root, file)
	for key := range run.after {
		for _, name := range names {
			if pkg == "" {
				if strings.HasSuffix(key, "."+name) || strings.Contains(key, "."+name+"/") {
					return ""
				}
			} else if key == pkg+"."+name || strings.HasPrefix(key, pkg+"."+name+"/") {
				return ""
			}
		}
	}
	if line, failed := goBuildFailure(run.out); failed {
		return noOutcomeReason + ": " + line
	}
	return noOutcomeReason
}

var pythonTestRe = regexp.MustCompile(`(?m)^\s*(?:async\s+)?def\s+test|^\s*class\s`)

func (run fileRun) pythonReason(file string) string {
	for key := range run.after {
		reported, _, ok := strings.Cut(key, "::")
		if ok && (reported == file || sameFilePath(reported, file) && !fileExists(filepath.Join(run.root, reported))) {
			return ""
		}
	}
	if body, err := os.ReadFile(filepath.Join(run.root, file)); err == nil && !pythonTestRe.Match(body) {
		return noTestsReason
	}
	return noOutcomeReason
}

var (
	rustTestRe = regexp.MustCompile(`#\[\s*(?:\w+\s*::\s*)*(?:test|rstest|test_case)\b|proptest!`)
	jsComment  = regexp.MustCompile(`(?s:/\*.*?\*/)|(^|\s)//[^\n]*`)
	// jsChecks matches a test declaration, or the bare assertion a script-style node test makes.
	jsChecks      = regexp.MustCompile("(^|[^.\\w$])(it|test|fit|xit|xtest)(\\.[\\w$]+)*\\s*[(`]|assert|expect|throw|process\\.exit")
	jsLiteralTest = regexp.MustCompile("(^|[^.\\w$])(it|test)\\s*\\(\\s*['\"`]")
	nodeNamedRe   = regexp.MustCompile(`(^|/)(__tests__|test)/|[._-](test|spec)\.[cm]?[jt]sx?$|(^|/)(test|spec)[-.]`)
)

func (run fileRun) cargoReason(file string) string {
	body, err := os.ReadFile(filepath.Join(run.root, file))
	if err != nil {
		return ""
	}
	if !rustTestRe.Match(body) {
		return noTestsReason
	}
	// Cargo heads each test binary with its file and "running N tests"; --quiet hides the headings.
	heading := false
	for _, line := range strings.Split(run.out, "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) > 1 && fields[0] == "Running":
			heading = fields[1] == file
		case heading && len(fields) > 2 && fields[0] == "running":
			if fields[1] == "0" {
				return "cargo ran no test from this file"
			}
			return ""
		}
	}
	return ""
}

// jsReport reads the per-file results jest and vitest print: how many tests each file they collected holds.
func jsReport(out string) (map[string]int, bool) {
	for i := 0; i < len(out); i++ {
		if out[i] != '{' {
			continue
		}
		var report struct {
			TestResults []struct {
				Name             string
				AssertionResults []struct{ Status string }
			}
		}
		if json.NewDecoder(strings.NewReader(out[i:])).Decode(&report) != nil || report.TestResults == nil {
			continue
		}
		counts := map[string]int{}
		for _, file := range report.TestResults {
			if file.Name == "" {
				return nil, false
			}
			counts[filepath.ToSlash(file.Name)] += len(file.AssertionResults)
		}
		return counts, true
	}
	return nil, false
}

func (run fileRun) nodeReason(file string) string {
	if !nodeNamedRe.MatchString(file) && !namedByJest(run.root, file) {
		return ""
	}
	body, err := os.ReadFile(filepath.Join(run.root, file))
	if err != nil {
		return ""
	}
	code := jsComment.ReplaceAll(body, nil)
	empty := !jsChecks.Match(code)
	if report, ok := jsReport(run.out); ok {
		count, collected := run.reportedTests(report, file)
		switch {
		case count > 0:
			return ""
		case empty:
			return noTestsReason
		case !collected:
			return "the runner did not collect this file"
		}
		return noOutcomeReason
	}
	// node --test reports a file without tests as a passing test named after it.
	passed, ran := run.after[file]
	if empty && (!ran || passed) {
		return noTestsReason
	}
	if !run.explicit || ran || !jsLiteralTest.Match(code) {
		return ""
	}
	for key := range run.after {
		for _, part := range strings.Split(key, "/") {
			for _, quote := range []string{"'", `"`, "`"} {
				if strings.Contains(string(body), quote+part+quote) {
					return ""
				}
			}
		}
	}
	return noOutcomeReason
}

// reportedTests counts the report's tests for file; a report path belongs to the longest changed file it ends with.
func (run fileRun) reportedTests(report map[string]int, file string) (count int, collected bool) {
	names := make([]string, 0, len(report))
	for name := range report {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		owner := ""
		for _, candidate := range run.files {
			if (name == candidate || strings.HasSuffix(name, "/"+candidate)) && len(candidate) > len(owner) {
				owner = candidate
			}
		}
		if owner == file {
			count, collected = count+report[name], true
		}
	}
	return count, collected
}

// allHoldNoTests reports whether the sources alone explain a run that named no outcome: none of the files holds a
// test the suite could have run.
func allHoldNoTests(root, suite, out string, files []string) bool {
	run := fileRun{root: root, suite: suite, out: out, files: files}
	for _, file := range files {
		reason := run.unjudgedReason(file)
		if !strings.HasPrefix(reason, noTestsReason) && reason != "excluded by build constraints" && !strings.HasPrefix(reason, "go ignores") {
			return false
		}
	}
	return len(files) > 0
}

func fileNames(entries []Uncollected) []string {
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.File
	}
	return names
}
