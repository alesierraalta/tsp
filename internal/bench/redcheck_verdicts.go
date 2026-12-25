package bench

import (
	"encoding/json"
	"fmt"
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
	"unicode"
	"unicode/utf8"
)

const (
	noTestsReason      = "no tests found"
	noOutcomeReason    = "the suite reported no outcome for its tests"
	ignoredReason      = "ignored by git: no round records it, so it is not covered"
	excludedReason     = "excluded by build constraints"
	notCollectedReason = "the runner did not collect this file"
	cargoSkippedReason = "cargo ran no test from this file"
	cargoNotRunReason  = "cargo did not run this file: an earlier test binary failed (--no-fail-fast runs them all)"
	cargoLeftOutReason = "cargo did not run this file: the suite leaves it out"
	// helperFile marks a file that declares no test and that nobody would take for one: it is never reported.
	helperFile = "helper"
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

// pytestConfigDir is the nearest directory at or above file that holds a pytest configuration, or "".
func pytestConfigDir(root, file string) string {
	markers := [][2]string{{"pytest.ini", ""}, {".pytest.ini", ""}, {"pyproject.toml", "[tool.pytest"}, {"tox.ini", "[pytest]"}, {"setup.cfg", "[tool:pytest]"}}
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		for _, m := range markers {
			if data, err := os.ReadFile(filepath.Join(root, dir, m[0])); err == nil && strings.Contains(string(data), m[1]) {
				return dir
			}
		}
		if dir == "." || dir == "/" {
			return ""
		}
	}
}

// pytestRootdir pins the rootdir to the repository when the files sit under different configurations: one below it
// would move the rootdir, and with it the file each outcome is named after.
func pytestRootdir(root string, files []string) string {
	if pytestConfigDir(root, "x") == "." {
		return ""
	}
	for _, file := range files {
		if pytestConfigDir(root, file) != pytestConfigDir(root, files[0]) {
			return "--rootdir=. "
		}
	}
	return ""
}

var jsLiteralRe = regexp.MustCompile("['\"`]([^'\"`\\n]+)['\"`]")

// holdsName reports whether one of the files holds the test a report names.
func holdsName(root string, files []string, name string) bool {
	for _, file := range files {
		switch {
		case strings.HasSuffix(file, ".py"):
			if reported, _, ok := strings.Cut(name, "::"); ok && sameFilePath(reported, file) {
				return true
			}
		case strings.HasSuffix(file, "_test.go"):
			rest, ok := strings.CutPrefix(name, goPackagePath(root, file)+".")
			test, _, _ := strings.Cut(rest, "/")
			if ok && slices.Contains(readGoDecls(root, file).tests, test) {
				return true
			}
		default:
			body, _ := os.ReadFile(filepath.Join(root, file))
			for _, m := range jsLiteralRe.FindAllStringSubmatch(string(body), -1) {
				if name == m[1] || strings.HasSuffix(name, " "+m[1]) || strings.HasSuffix(name, "/"+m[1]) {
					return true
				}
			}
		}
	}
	return false
}

// pythonFilesExcluded names the Python files the repository's own python_files keeps pytest from collecting.
func pythonFilesExcluded(root string, files []string) (excluded []Uncollected) {
	patterns, _ := pytestPythonFiles(root)
	if len(patterns) == 0 || slices.ContainsFunc(patterns, func(p string) bool { return strings.Contains(p, "/") }) {
		return nil
	}
	for _, file := range files {
		if !strings.HasSuffix(file, ".py") || matchesAny(patterns, path.Base(file)) {
			continue
		}
		if body, err := os.ReadFile(filepath.Join(root, file)); err != nil || !isPythonHelper(root, file, body) {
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
	root, head, suite, out string
	explicit               bool
	files                  []string
	after                  map[string]bool
}

// settle names each file the run gave no verdict, with the reason, skipping the ones already named and the ones a
// new-code witness covers. Helpers, which nobody would take for a test, come back apart.
func (run fileRun) settle(named []Uncollected, newCode []string) (unjudged []Uncollected, helpers, added []string) {
	for _, file := range run.files {
		if slices.ContainsFunc(named, func(u Uncollected) bool { return sameFilePath(u.File, file) }) {
			continue
		}
		if strings.HasSuffix(file, "_test.go") && slices.Contains(newCode, path.Dir(file)) {
			continue
		}
		reason := run.unjudgedReason(file)
		if reason == helperFile {
			helpers = append(helpers, file)
			continue
		}
		if cause, ok := run.loadCause(file); ok {
			if cause.newCode != "" {
				added = append(added, cause.newCode)
			}
			unjudged = append(unjudged, Uncollected{File: file, Reason: cause.reason})
		} else if reason != "" {
			outOfScope := strings.HasPrefix(reason, noOutcomeReason) || strings.HasPrefix(reason, excludedReason) || reason == notCollectedReason || reason == cargoSkippedReason || reason == cargoLeftOutReason
			unjudged = append(unjudged, Uncollected{File: file, Reason: reason, OutOfScope: outOfScope})
		}
	}
	return unjudged, helpers, added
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

// goDecls is what a Go test file declares, as far as telling a test from a helper goes.
type goDecls struct {
	tests, suiteMethods                     []string
	benchmarks, lookalike, declares, parsed bool
}

func readGoDecls(root, file string) (d goDecls) {
	tree, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, file), nil, 0)
	if err != nil {
		return d
	}
	d.parsed = true
	for _, decl := range tree.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			gen, isGen := decl.(*ast.GenDecl)
			d.declares = d.declares || isGen && gen.Tok != token.IMPORT
			continue
		}
		d.declares = true
		name := fn.Name.Name
		params, results := fn.Type.Params.NumFields(), fn.Type.Results.NumFields()
		if fn.Recv != nil {
			if goTestPrefix(name) == "Test" && params == 0 && results == 0 {
				d.suiteMethods = append(d.suiteMethods, name)
			}
			continue
		}
		if name == "TestMain" {
			continue
		}
		prefix, harness := goTestPrefix(name), ""
		if params == 1 && results == 0 {
			harness = testingType(fn.Type.Params.List[0].Type)
		}
		switch {
		case prefix == "Test" && harness == "T", prefix == "Fuzz" && harness == "F", prefix == "Example" && params == 0 && results == 0:
			d.tests = append(d.tests, name)
		case prefix == "Benchmark" && harness == "B":
			d.benchmarks = true
		case prefix != "" && prefix != "Example", harness != "" && (ast.IsExported(name) || lookalikeNameRe.MatchString(name)):
			d.lookalike = true
		}
	}
	return d
}

var lookalikeNameRe = regexp.MustCompile(`(?i)^_*(test|fuzz|bench|example)`)

// goTestPrefix is the prefix that makes go test take name for a test: what follows it must not be lower case.
func goTestPrefix(name string) string {
	for _, prefix := range []string{"Test", "Fuzz", "Example", "Benchmark"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			if first, _ := utf8.DecodeRuneInString(rest); rest == "" || !unicode.IsLower(first) {
				return prefix
			}
		}
	}
	return ""
}

// testingType is T, F or B for a *testing parameter, and "" otherwise.
func testingType(expr ast.Expr) string {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return ""
	}
	name := ""
	switch at := star.X.(type) {
	case *ast.SelectorExpr:
		name = at.Sel.Name
	case *ast.Ident:
		name = at.Name
	}
	if name == "T" || name == "F" || name == "B" {
		return name
	}
	return ""
}

func isGoTestName(name string) bool {
	return strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz") || strings.HasPrefix(name, "Example")
}

var buildLineRe = regexp.MustCompile(`(?m)^//(go:build|\s*\+build)\s.*$`)

// goExcludedReason says why the go command leaves a file out of the build, or "".
func goExcludedReason(root, suite, file string) string {
	base := path.Base(file)
	if strings.HasPrefix(base, "_") || strings.HasPrefix(base, ".") {
		return "go ignores files whose name starts with _ or ."
	}
	if strings.Contains(suite, "-tags") || strings.Contains(os.Getenv("GOFLAGS"), "-tags") {
		return ""
	}
	if match, err := build.Default.MatchFile(filepath.Join(root, path.Dir(file)), base); err != nil || match {
		return ""
	}
	body, _ := os.ReadFile(filepath.Join(root, file))
	if line := buildLineRe.Find(body); line != nil {
		return excludedReason + ": " + strings.TrimSpace(string(line))
	}
	return excludedReason + ": the file name's GOOS or GOARCH suffix"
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
	if reason := goExcludedReason(run.root, run.suite, file); reason != "" {
		return reason
	}
	d := readGoDecls(run.root, file)
	pkg := goPackagePath(run.root, file)
	ran := func(match func(key string) bool) bool {
		for key := range run.after {
			if pkg == "" || strings.HasPrefix(key, pkg+".") {
				if match(key) {
					return true
				}
			}
		}
		return false
	}
	switch {
	case !d.parsed:
	case len(d.tests) > 0:
		for _, name := range d.tests {
			if ran(func(key string) bool { return strings.HasSuffix(key, "."+name) || strings.Contains(key, "."+name+"/") }) {
				return ""
			}
		}
	case d.benchmarks:
		return noTestsReason + ": only benchmarks, which redcheck does not run"
	case len(d.suiteMethods) > 0:
		for _, name := range d.suiteMethods {
			if ran(func(key string) bool { return strings.HasSuffix(key, "/"+name) }) {
				return ""
			}
		}
		return noTestsReason
	case d.lookalike || !d.declares:
		return noTestsReason
	default:
		return helperFile
	}
	if line, failed := goBuildFailure(run.out); failed {
		return noOutcomeReason + ": " + line
	}
	return noOutcomeReason
}

var (
	pythonTestRe  = regexp.MustCompile(`(?m)^\s*(?:async\s+)?def\s+test|^\s*class\s+\w*Test`)
	pythonComment = regexp.MustCompile(`(?m)^\s*#.*$|[ \t]+#[^'"\n]*$`)
	pythonTriple  = regexp.MustCompile(`(?s)""".*?"""|\'\'\'.*?\'\'\'`)
	pythonQuoted  = regexp.MustCompile(`"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'`)
	pythonFixture = regexp.MustCompile(`(?ms)^[ \t]*@(?:[\w.]+\.)?fixture\b.*?^[ \t]*(?:async\s+)?def\s+\w+`)
	pythonDefRe   = regexp.MustCompile(`(?m)^\s*(?:async\s+)?(def|class)\s+(\w+)\s*(?:\(([^)]*)\))?`)
	pythonAssign  = regexp.MustCompile(`^([A-Za-z_]\w*)\s*(?::[^=]*)?=[^=]`)
	pythonImport  = regexp.MustCompile(`(?m)^(?:from[ \t]+(\S+)[ \t]+)?import[ \t]+(\([^)]*\)|[^\n]*)`)
	pythonPlain   = regexp.MustCompile(`^(import\s|from\s|async\s+def\s|def\s|class\s|@|[)\]}]|if\s+(TYPE_CHECKING\b|__name__\s*==)|else\s*:)`)
	// pythonTestName is what pytest takes by default, and what a person would take for a test.
	pythonTestName = regexp.MustCompile(`^_*(?i:test)|^Test|Tests?$`)
)

// pythonNaming holds the repository's own names for tests.
type pythonNaming struct{ patterns []string }

func pythonNamingFor(root, file string) pythonNaming {
	var naming pythonNaming
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		for _, name := range []string{"pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini"} {
			data, err := os.ReadFile(filepath.Join(root, dir, name))
			if err != nil {
				continue
			}
			for _, key := range []string{"python_functions", "python_classes"} {
				values, _ := iniList(string(data), key)
				naming.patterns = append(naming.patterns, values...)
			}
		}
		if dir == "." || dir == "/" {
			return naming
		}
	}
}

// configured reports whether the repository's setting picks name: a prefix, or a glob.
func (n pythonNaming) configured(name string) bool {
	return slices.ContainsFunc(n.patterns, func(p string) bool {
		if strings.ContainsAny(p, "*?[") {
			ok, _ := path.Match(p, name)
			return ok
		}
		return strings.HasPrefix(name, p)
	})
}

func (n pythonNaming) test(name string) bool {
	return pythonTestName.MatchString(name) || n.configured(name)
}

// selects reports whether the repository's own naming picks a definition in body.
func (n pythonNaming) selects(body []byte) bool {
	return slices.ContainsFunc(pythonDefRe.FindAllSubmatch(body, -1), func(m [][]byte) bool { return n.configured(string(m[2])) })
}

// isPythonHelper reports whether the module can be shown to hold no test: it only declares, under names pytest does
// not take, and brings in nothing that could be one. Anything it cannot show keeps the file reported.
func isPythonHelper(root, file string, body []byte) bool {
	naming := pythonNamingFor(root, file)
	code := pythonComment.ReplaceAllString(pythonTriple.ReplaceAllString(string(body), `""`), "")
	if pythonImportsTests(root, naming, code) {
		return false
	}
	code = pythonFixture.ReplaceAllString(pythonQuoted.ReplaceAllString(code, `""`), "def _fixture")
	declares := false
	for _, m := range pythonDefRe.FindAllStringSubmatch(code, -1) {
		// A base class can hand down tests.
		bases := strings.TrimSpace(m[3])
		if naming.test(m[2]) || m[1] == "class" && bases != "" && bases != "object" {
			return false
		}
		declares = true
	}
	depth := 0
	for _, line := range strings.Split(code, "\n") {
		top := depth == 0 && line != "" && !strings.ContainsAny(line[:1], " \t\r")
		depth += strings.Count(line, "(") + strings.Count(line, "[") + strings.Count(line, "{") -
			strings.Count(line, ")") - strings.Count(line, "]") - strings.Count(line, "}")
		if !top {
			continue
		}
		if m := pythonAssign.FindStringSubmatch(line); m != nil {
			if naming.test(m[1]) {
				return false
			}
			declares = true
		} else if !pythonPlain.MatchString(line) {
			return false
		}
	}
	return declares
}

// pythonImportsTests reports whether an import could bring a test in: a name pytest takes, or every name, from a
// module of the repository.
func pythonImportsTests(root string, naming pythonNaming, code string) bool {
	for _, m := range pythonImport.FindAllStringSubmatch(code, -1) {
		module := m[1]
		if module == "" || !strings.HasPrefix(module, ".") && !pythonDefinesModule(root, module) {
			continue
		}
		for _, name := range strings.FieldsFunc(m[2], func(r rune) bool { return strings.ContainsRune("(), \n\t\r", r) }) {
			if name == "*" || naming.test(name) {
				return true
			}
		}
	}
	return false
}

func (run fileRun) pythonReason(file string) string {
	for key := range run.after {
		reported, _, ok := strings.Cut(key, "::")
		if ok && (reported == file || sameFilePath(reported, file) && !fileExists(filepath.Join(run.root, reported))) {
			return ""
		}
	}
	body, err := os.ReadFile(filepath.Join(run.root, file))
	switch {
	case err != nil:
		return noOutcomeReason
	case isPythonHelper(run.root, file, body):
		return helperFile
	case !pythonTestRe.Match(pythonComment.ReplaceAll(body, nil)) && !pythonNamingFor(run.root, file).selects(body):
		return noTestsReason
	}
	return noOutcomeReason
}

var (
	rustTestRe = regexp.MustCompile(`#\[\s*(?:\w+\s*::\s*)*(?:test|rstest|test_case)\b|proptest!`)
	// rustLookalikeRe is a test without its attribute; rustSharedRe is what another test file can use.
	rustLookalikeRe = regexp.MustCompile(`\bfn\s+_*test\w*\s*\(\s*\)\s*\{`)
	rustSharedRe    = regexp.MustCompile(`(?m)^\s*pub(\([^)]*\))?\s+(async\s+)?(fn|struct|enum|trait|const|static|mod|type|use)\b|^\s*macro_rules!`)
	jsComment       = regexp.MustCompile(`(?s:/\*.*?\*/)|(^|\s)//[^\n]*`)
	jsTests         = regexp.MustCompile("(^|[^.\\w$])(it|test|fit|xit|xtest|describe|suite|specify)(\\.[\\w$]+)*\\s*[(`]")
	// jsChecks is the bare assertion a script-style node test makes; jsExports is what a helper does.
	jsChecks  = regexp.MustCompile(`assert|expect|throw|process\.exit`)
	jsExports = regexp.MustCompile(`(?m)^\s*export\s|module\.exports|(^|[^.\w$])exports\.\w+\s*=`)
	// jsFramework brings a test function in under any name; jsTopCall may register tests from elsewhere.
	jsFramework   = regexp.MustCompile(`(?m)^\s*import\s+(?:[\w$]+|\*\s+as\s+[\w$]+|\{[^}]*\b(?:test|it|describe|suite|default)\b[^}]*\})[^'"\n]*from\s*['"](?:node:test|test|vitest|@jest/globals|bun:test)['"]|require\(['"](?:node:test|test)['"]\)`)
	jsTopCall     = regexp.MustCompile(`(?m)^(?:await\s+)?[A-Za-z_$][\w$.]*\s*\(`)
	jsLiteralTest = regexp.MustCompile("(^|[^.\\w$])(it|test)\\s*\\(\\s*['\"`]")
	nodeNamedRe   = regexp.MustCompile(`(^|/)(__tests__|test)/|[._-](test|spec)\.[cm]?[jt]sx?$|(^|/)(test|spec)[-.]`)
)

var (
	rustTargetRe = regexp.MustCompile(`(^|/)tests/([^/]+\.rs|[^/]+/main\.rs)$`)
	rustCallRe   = regexp.MustCompile(`(?m)^(?:\w+::)*\w+!\s*[({\[]`)
)

// cargoBinary is what Cargo's output says one test binary did: it heads each with its file, then "running N tests".
type cargoBinary struct {
	found, headings bool
	count           string
	ran, ignored    int
}

// cargoRan reads file's binary out of the run; --quiet hides the headings.
func cargoRan(out, file string) (b cargoBinary) {
	current := false
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) > 1 && (fields[0] == "Running" || fields[0] == "Doc-tests"):
			current = file == fields[1] || strings.HasSuffix(file, "/"+fields[1])
			b.headings, b.found = true, b.found || current
		case !current:
		case len(fields) > 2 && fields[0] == "running":
			b.count = fields[1]
		default:
			outcome, _, _ := strings.Cut(strings.TrimSpace(line), ", ")
			switch m := cargoLine.FindStringSubmatch(outcome); {
			case m == nil:
			case m[2] == "ignored":
				b.ignored++
			default:
				b.ran++
			}
		}
	}
	return b
}

func (run fileRun) cargoReason(file string) string {
	body, err := os.ReadFile(filepath.Join(run.root, file))
	if err != nil {
		return ""
	}
	binary := cargoRan(run.out, file)
	switch {
	case binary.ran > 0:
		return ""
	case binary.ignored > 0:
		return fmt.Sprintf("all %d tests skipped: #[ignore]", binary.ignored)
	case binary.found && binary.count != "" && binary.count != "0":
		return ""
	}
	declares := rustTestRe.Match(body)
	switch {
	case !declares && !rustLookalikeRe.Match(body) && !rustCallRe.Match(body) && rustSharedRe.Match(body):
		return helperFile
	case len(strings.TrimSpace(string(body))) == 0:
		return noTestsReason
	case !binary.found && binary.headings && rustTargetRe.MatchString(file):
		if strings.Contains(run.out, "error: test failed") {
			return cargoNotRunReason
		}
		return cargoLeftOutReason
	case !declares:
		return noTestsReason
	case binary.found && binary.count == "0":
		return cargoSkippedReason
	}
	return ""
}

type jsFile struct {
	count   int
	message string
}

// jsReport reads the per-file results jest and vitest print: the tests each file they collected holds, and what
// they say about the ones that did not load.
func jsReport(out string) (map[string]jsFile, bool) {
	for i := 0; i < len(out); i++ {
		if out[i] != '{' {
			continue
		}
		var report struct {
			TestResults []struct {
				Name, Message    string
				AssertionResults []struct{ Status string }
			}
		}
		if json.NewDecoder(strings.NewReader(out[i:])).Decode(&report) != nil || report.TestResults == nil {
			continue
		}
		counts := map[string]jsFile{}
		for _, file := range report.TestResults {
			if file.Name == "" {
				return nil, false
			}
			name := filepath.ToSlash(file.Name)
			counts[name] = jsFile{counts[name].count + len(file.AssertionResults), counts[name].message + file.Message}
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
	declares := jsTests.Match(code)
	registers := jsFramework.Match(code) || jsTopCall.Match(code)
	helper := !declares && jsExports.Match(code) && !registers
	empty := !declares && !jsChecks.Match(code)
	if report, ok := jsReport(run.out); ok {
		result, collected := run.reported(report, file)
		count := result.count
		switch {
		case count > 0:
			return ""
		case helper:
			return helperFile
		case !declares:
			return noTestsReason
		case !collected:
			return notCollectedReason
		}
		return noOutcomeReason
	}
	// node --test reports a file without tests as a passing test named after it.
	passed, ran := run.after[file]
	if helper && (!ran || passed) {
		return helperFile
	}
	// A file that registered tests is named by them, not by itself, so it has no entry of its own.
	if ran && passed && !declares && (empty || jsExports.Match(code) || registers) {
		return noTestsReason
	}
	if !ran && empty && run.explicit {
		return noOutcomeReason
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

// reported is what the report says of file; a report path belongs to the longest changed file it ends with.
func (run fileRun) reported(report map[string]jsFile, file string) (result jsFile, collected bool) {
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
			result, collected = jsFile{result.count + report[name].count, result.message + report[name].message}, true
		}
	}
	return result, collected
}

// allHoldNoTests reports whether the sources alone explain a run that named no outcome: none of the files holds a
// test the suite could have run.
func allHoldNoTests(root, suite, out string, files []string) bool {
	run := fileRun{root: root, suite: suite, out: out, files: files}
	for _, file := range files {
		reason := run.unjudgedReason(file)
		if reason != helperFile && !strings.HasPrefix(reason, noTestsReason) && !strings.HasPrefix(reason, excludedReason) && !strings.HasPrefix(reason, "go ignores") {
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
