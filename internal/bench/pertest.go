package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/hookcmd"
)

// perTestCommand selects a runner's per-test reporter, preserving the user's arguments.
// Other runners keep their command and are read as one whole-suite result.
// The suite is one field stored as one string, so it is split by the shared rule the hook command uses; a
// suite the splitter cannot read is reported instead of rewritten, for the same reason the whole-suite path
// refuses it: the words read so far are the head of a command nobody wrote.
func perTestCommand(suite string) (argv []string, parser func(string) map[string]bool, err error) {
	return perTestCommandWithRunner(suite, "")
}

// suiteRunnerParsers maps the runner a wrapper executes to the parser that reads its per-test report. The
// caller declares it, so tsp never guesses: without the declaration a wrapper stays one whole-suite result.
var suiteRunnerParsers = map[string]func(string) map[string]bool{
	"cargo test":     parseCargo,
	"go test":        parseGoReport,
	"jest":           parseJSJSON,
	"node --test":    parseTAP,
	"npx jest":       parseJSJSON,
	"npx vitest run": parseJSJSON,
	"pytest":         parsePytest,
	"vitest run":     parseJSJSON,
}

// SuiteRunners is the closed list of runners a wrapper may declare, sorted for a stable refusal: the flag's
// description and the refusal the parsers above never accept read it, so neither can list a runner that is not
// read here.
func SuiteRunners() []string {
	names := make([]string, 0, len(suiteRunnerParsers))
	for name := range suiteRunnerParsers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// perTestCommandWithRunner reads a suite through its own words, or, when the caller declared the runner a
// wrapper executes, keeps the wrapper's words whole and reads its output with that runner's parser. The
// runner's reporter flags are not added: they are the runner's flags, and the wrapper need not accept them,
// so a wrapper must already print the per-test report (go test -v or -json, pytest -rA or -v, and so on).
func perTestCommandWithRunner(suite, declared string) (argv []string, parser func(string) map[string]bool, err error) {
	fields, err := hookcmd.ShellWords(suite)
	if err != nil {
		return nil, nil, err
	}
	if len(fields) == 0 {
		return nil, nil, nil
	}
	if declared = strings.Join(strings.Fields(declared), " "); declared != "" {
		parser, ok := suiteRunnerParsers[declared]
		if !ok {
			return nil, nil, fmt.Errorf("--suite-runner %q is not a runner tsp can read; use one of: %s", declared, strings.Join(SuiteRunners(), ", "))
		}
		// The command's own words may already be that runner: declaring it then says what the command is, not how
		// to read a wrapper, so the built-in path keeps its reporter flag and the verdict cannot change (#653
		// review 1, finding 3).
		if builtin, _, names := builtinSuiteCommand(fields); contains(names, declared) && builtin != nil {
			return builtin, parser, nil
		}
		return fields, parser, nil
	}
	argv, parser, _ = builtinSuiteCommand(fields)
	return argv, parser, nil
}

// declaredWrapper reports whether --suite-runner names a runner a wrapper executes, rather than the built-in runner
// the command already is. Only a wrapper's report is what its author chose to print; when the command is the runner
// itself, the built-in path runs it and its report is complete (#653 review 2, C1).
func declaredWrapper(suite, runner string) bool {
	name := strings.Join(strings.Fields(runner), " ")
	if name == "" {
		return false
	}
	fields, err := hookcmd.ShellWords(suite)
	if err != nil || len(fields) == 0 {
		return false
	}
	if _, parser, names := builtinSuiteCommand(fields); parser != nil && contains(names, name) {
		return false
	}
	return true
}

// ValidateSuiteRunner refuses a declaration tsp cannot use: a runner it cannot read, or a wrapper around a runner
// whose report names no test file, which no judge can tie to the change's test files. A declaration that names the
// runner the command already is selects nothing and is always fine (#653 review 2, C1).
func ValidateSuiteRunner(suite, runner string) error {
	name := strings.Join(strings.Fields(runner), " ")
	if _, ok := suiteRunnerParsers[name]; !ok {
		return fmt.Errorf("--suite-runner %q is not a runner tsp can read; use one of: %s", name, strings.Join(SuiteRunners(), ", "))
	}
	if !declaredWrapper(suite, name) {
		return nil
	}
	switch name {
	case "go test", "pytest":
		return nil
	}
	return fmt.Errorf("--suite-runner %q cannot read a wrapper: its report names no test file, so no witness can be tied to the change's test files; declare go test or pytest for a wrapper, or name %q as the whole --suite command", name, name)
}

// contains reports whether names holds want.
func contains(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

// builtinSuiteCommand reads a suite whose own words are one of the runners tsp parses, adding the reporter flag
// that runner needs, and names the declarable runners it corresponds to. A shell may reach the same runner through a
// path to its binary, a leading `env` with assignments, or valueless flags before its subcommand; each of those is the
// same runner, so the command keeps the built-in path and its reporter flag (#656). A flag that takes a value stays a
// wrapper, because its value is a word this walk would misread as the subcommand, and so does a path into the tree: a
// script the change can rewrite is never the runner (#657). An unsettled spelling stays a wrapper, which the
// declaration path refuses when its report names no file: ambiguity never becomes the fail-open that reads a
// wrapper's own output as a complete report.
func builtinSuiteCommand(fields []string) (argv []string, parser func(string) map[string]bool, names []string) {
	at := runnerStart(fields)
	if at < 0 {
		return fields, nil, nil
	}
	head := runnerProgram(fields[at])
	// npx runs the JavaScript runners it ships and nothing else: `npx go test` is a wrapper (#657).
	if head == "npx" {
		at = npxPackage(fields, at+1)
		if at < 0 || at == len(fields) {
			return fields, nil, nil
		}
		if head = runnerProgram(fields[at]); head != "jest" && head != "vitest" {
			return fields, nil, nil
		}
	}
	if pythonInterpreter(head) {
		if start, ok := pythonPytestStart(fields, at); ok {
			return insertWords(fields, start, pytestFlags()), parsePytest, []string{"pytest"}
		}
		return fields, nil, nil
	}
	switch head {
	case "pytest":
		return insertWords(fields, at+1, pytestFlags()), parsePytest, []string{"pytest"}
	case "jest":
		return appendWords(fields, "--json"), parseJSJSON, []string{"jest", "npx jest"}
	case "vitest":
		if sub := runnerWord(fields, at+1); sub < len(fields) && fields[sub] == "run" {
			return appendWords(fields, "--reporter=json"), parseJSJSON, []string{"vitest run", "npx vitest run"}
		}
	case "cargo":
		if sub := runnerWord(fields, at+1); sub < len(fields) && fields[sub] == "test" {
			return fields, parseCargo, []string{"cargo test"}
		}
	case "go":
		if sub := runnerWord(fields, at+1); sub < len(fields) && fields[sub] == "test" {
			return insertWords(fields, sub+1, []string{"-json"}), parseGoJSON, []string{"go test"}
		}
	case "node":
		if test := nodeTestWord(fields, at+1); test >= 0 {
			if hasTestReporter(fields) {
				// The caller already chose the reporter, and node refuses a second one: keep the command as written.
				return fields, parseTAP, []string{"node --test"}
			}
			return insertWords(fields, test+1, []string{"--test-reporter=tap"}), parseTAP, []string{"node --test"}
		}
	}
	return fields, nil, nil
}

// npxValuelessFlags are the npx flags that take no value, so the word after them is the package npx runs. Any other
// flag (`-p`, `--package`, `--registry`) takes a value the walk cannot tell from the package, so the command stays a
// wrapper (#657).
var npxValuelessFlags = map[string]bool{"-y": true, "--yes": true, "-q": true, "--quiet": true, "--no-install": true}

// npxPackage is the index of the package npx runs, or -1 when a flag before it takes a value.
func npxPackage(fields []string, i int) int {
	for ; i < len(fields) && isFlag(fields[i]); i++ {
		if !npxValuelessFlags[fields[i]] {
			return -1
		}
	}
	return i
}

// nodeTestWord is the index of node's `--test` word among the valueless flags before it, or -1. The walk stops at the
// first word that is not a flag: a flag's value (`--require ./setup.js`) is not the test flag, so a node invocation
// with one stays a wrapper (#657).
func nodeTestWord(fields []string, i int) int {
	for ; i < len(fields) && isFlag(fields[i]); i++ {
		if fields[i] == "--test" {
			return i
		}
	}
	return -1
}

// hasTestReporter reports whether the command already names node's reporter, in the `=` or the separate-value form:
// adding a second one makes node exit with ERR_INVALID_ARG_VALUE (#657).
func hasTestReporter(fields []string) bool {
	for _, word := range fields {
		if word == "--test-reporter" || strings.HasPrefix(word, "--test-reporter=") {
			return true
		}
	}
	return false
}

// runnerProgram is the runner's program name when word names the runner itself, and "" when it names a file in the
// tree: a relative path is a script the change can rewrite, so only an absolute path (the operator's own binary) or a
// package manager's bin path is the runner (#657).
func runnerProgram(word string) string {
	if !strings.ContainsRune(word, '/') && !strings.ContainsRune(word, filepath.Separator) {
		return word
	}
	if filepath.IsAbs(word) || packageBinPath(word) {
		return filepath.Base(word)
	}
	return ""
}

// packageBinPath reports whether a relative path is a binary a package manager installed — node_modules/.bin/<runner>,
// or a virtual environment's bin directory — rather than a file the change can rewrite.
func packageBinPath(word string) bool {
	dir := path.Dir(path.Clean(filepath.ToSlash(word)))
	if strings.HasSuffix(dir, "node_modules/.bin") {
		return true
	}
	parent := path.Base(path.Dir(dir))
	return path.Base(dir) == "bin" && (parent == ".venv" || parent == "venv")
}

// pythonPytestStart is the index where the interpreter's `-m pytest` arguments begin: after the module name. -m is
// the interpreter's own flag and pytest its value, so the words before it are the interpreter's flags and any other
// word is a script, not this runner, which is why only an interpreter reaches it (#656).
func pythonPytestStart(fields []string, at int) (int, bool) {
	for i := at + 1; i < len(fields); i++ {
		if !isFlag(fields[i]) {
			return 0, false
		}
		if fields[i] == "-m" && i+1 < len(fields) && runnerProgram(fields[i+1]) == "pytest" {
			return i + 2, true
		}
	}
	return 0, false
}

// runnerTestFiles names where a built-in runner reads the test files a change adds, and how they are added there:
// a go test takes packages, pytest takes paths. It answers false for a wrapper, and for a runner that reads neither
// (cargo test takes no file argument), whose words stay exactly as the caller wrote them (#656).
func runnerTestFiles(argv []string) (kind string, start int, ok bool) {
	at := runnerStart(argv)
	if at < 0 {
		return "", 0, false
	}
	switch head := runnerProgram(argv[at]); {
	case head == "go":
		if sub := runnerWord(argv, at+1); sub < len(argv) && argv[sub] == "test" {
			return "go", sub + 1, true
		}
	case head == "pytest":
		return "pytest", at + 1, true
	case pythonInterpreter(head):
		if start, ok := pythonPytestStart(argv, at); ok {
			return "pytest", start, true
		}
	}
	return "", 0, false
}

// runnerStart is the index of the word that runs the suite: past a leading `env` and its VAR=value assignments,
// since those set the environment the runner reads instead of naming another command. -1 means the words do not
// settle what runs (an `env` flag takes a value the walk does not follow), so the command stays a wrapper.
func runnerStart(fields []string) int {
	if len(fields) == 0 {
		return -1
	}
	if filepath.Base(fields[0]) != "env" {
		return 0
	}
	i := 1
	for i < len(fields) && envAssignment.MatchString(fields[i]) {
		i++
	}
	if i == len(fields) || isFlag(fields[i]) {
		return -1
	}
	return i
}

// isFlag reports whether a word is one of a command's own flags rather than a name it acts on.
func isFlag(word string) bool { return strings.HasPrefix(word, "-") }

// runnerWord is the index of the first word at or after i that is not one of the runner's own flags.
func runnerWord(fields []string, i int) int {
	for i < len(fields) && isFlag(fields[i]) {
		i++
	}
	return i
}

// pythonInterpreter reports whether name is a Python interpreter a `-m pytest` command actually runs: python,
// python3, or a versioned python3.N. A path's base name is what is compared, so an interpreter in a virtual
// environment is the same interpreter (#656).
func pythonInterpreter(name string) bool {
	rest, ok := strings.CutPrefix(name, "python")
	if !ok {
		return false
	}
	version, ok := strings.CutPrefix(rest, "3")
	if !ok {
		return rest == ""
	}
	if version == "" {
		return true
	}
	minor, ok := strings.CutPrefix(version, ".")
	if !ok || minor == "" {
		return false
	}
	for _, r := range minor {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// insertWords is fields with words placed at index i, leaving the caller's slice untouched.
func insertWords(fields []string, i int, words []string) []string {
	out := make([]string, 0, len(fields)+len(words))
	out = append(out, fields[:i]...)
	out = append(out, words...)
	return append(out, fields[i:]...)
}

// appendWords is fields with words after its last, leaving the caller's slice untouched.
func appendWords(fields []string, words ...string) []string {
	return insertWords(fields, len(fields), words)
}

// runCapture runs argv in dir and returns the exit code with the complete combined output.
func runCapture(dir string, argv []string, timeout time.Duration) (int, string) {
	code, out, _ := runCaptureTimed(dir, argv, timeout)
	return code, out
}

func runCaptureTimed(dir string, argv []string, timeout time.Duration) (int, string, bool) {
	code, out, timedOut, _ := runCaptureDetail(dir, argv, timeout)
	return code, out, timedOut
}

// runCaptureDetail is runCaptureTimed with the error that kept the command from starting at all. A command the host
// cannot exec runs nothing, so it is a failure of the check, never a suite that ran and named no outcome (#653
// review 2, R5).
func runCaptureDetail(dir string, argv []string, timeout time.Duration) (code int, out string, timedOut bool, startErr error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// A repository interpreter under /tmp must remain visible in staged runs.
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) || !underTmp(filepath.Dir(argv[0])) {
		argv = suiteArgv(dir, argv)
	}
	// vitest's json reporter writes its report to a file instead of stdout: the report is read after the run,
	// and removed first so a later run cannot read one the suite before it left behind.
	report := filepath.Join(dir, ".vitest", "json", "output.json")
	_ = os.Remove(report)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	// benchGitEnv, not the inherited environment: a suite is run against the tree it is given, so a GIT_DIR a
	// pre-commit hook exported must not make its git — or a wrapper's `git rev-parse` — answer about the operator's
	// checkout (#653 review 1, finding 4).
	cmd.Env = append(benchProcessEnv(dir, RepoFreeEnv(os.Environ())), "PYTHONDONTWRITEBYTECODE=1")
	boundProcessTree(cmd)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := runBounded(cmd)
	if err != nil {
		code = -1
		if ee := (&exec.ExitError{}); errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if ctx.Err() == nil {
			// Not an exit: the process never started, so nothing ran and no report is missing.
			startErr = err
		}
	}
	if data, e := os.ReadFile(report); e == nil {
		_ = os.Remove(report)
		buf.WriteString("\n")
		buf.Write(data)
	}
	timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	if timedOut {
		code = -1
	}
	return code, buf.String(), timedOut, startErr
}

// goValueFlags are the go test and build flags whose value may be the next word, so that word is
// not a package ("-coverpkg ./..." would otherwise read as a pattern covering every directory).
var goValueFlags = map[string]bool{
	"-bench": true, "-benchtime": true, "-blockprofile": true, "-blockprofilerate": true, "-count": true,
	"-covermode": true, "-coverpkg": true, "-coverprofile": true, "-cpu": true, "-cpuprofile": true,
	"-fuzz": true, "-fuzzminimizetime": true, "-fuzztime": true, "-list": true, "-memprofile": true,
	"-memprofilerate": true, "-mutexprofile": true, "-mutexprofilefraction": true, "-outputdir": true,
	"-parallel": true, "-run": true, "-shuffle": true, "-skip": true, "-timeout": true, "-trace": true,
	"-vet": true, "-C": true, "-asmflags": true, "-compiler": true, "-exec": true, "-gccgoflags": true,
	"-gcflags": true, "-installsuffix": true, "-ldflags": true, "-mod": true, "-modfile": true, "-o": true,
	"-overlay": true, "-p": true, "-pgo": true, "-pkgdir": true, "-tags": true, "-toolexec": true,
	"-buildmode": true,
}

// goFlagName reduces a go test flag word to its canonical spelling: one dash, without the "test."
// prefix the test binary's flags also accept, so "--test.run" looks up as "-run".
func goFlagName(word string) string {
	return "-" + strings.TrimPrefix(strings.TrimLeft(word, "-"), "test.")
}

// withTestPackages adds to a go test argv the directory of every Go test file its package patterns do
// not already cover, so a test placed outside a scoped suite runs instead of being scored without ever
// executing. The packages go right after the suite's own: go test reads a package named after a flag
// as an argument for the test binary and silently skips it. start is where the runner reads its own
// arguments, so a `go test` reached through `env` or a path runs the same packages the plain spelling does (#656).
func withTestPackages(argv, testFiles []string, start int) []string {
	var patterns []string
	at := start
	for i := start; i < len(argv); i++ {
		if argv[i] == "-args" || argv[i] == "--args" {
			break // everything after -args belongs to the test binary
		}
		if strings.HasPrefix(argv[i], "-") {
			if goValueFlags[goFlagName(argv[i])] {
				i++
			}
			continue
		}
		patterns = append(patterns, argv[i])
		at = i + 1
	}
	implicit := len(patterns) == 0
	if implicit {
		patterns = []string{"."}
	}
	var extra []string
	for _, f := range testFiles {
		if !strings.HasSuffix(f, "_test.go") {
			continue
		}
		dir := path.Dir(filepath.ToSlash(f))
		if goPatternsCover(append(patterns, extra...), dir) {
			continue
		}
		if dir == "." {
			extra = append(extra, ".")
		} else {
			extra = append(extra, "./"+dir)
		}
	}
	if len(extra) == 0 {
		return argv
	}
	if implicit {
		extra = append([]string{"."}, extra...)
	}
	out := append(append([]string{}, argv[:at]...), extra...)
	return append(out, argv[at:]...)
}

// goPatternsCover reports whether relative package patterns (., ./x, ./x/, ./x/..., ./...) include dir.
func goPatternsCover(patterns []string, dir string) bool {
	for _, p := range patterns {
		p = strings.TrimSuffix(strings.TrimPrefix(p, "./"), "/")
		if p == "" {
			p = "."
		}
		switch base, recursive := strings.CutSuffix(p, "/..."); {
		case p == "...":
			return true
		case recursive && (dir == base || strings.HasPrefix(dir, base+"/")):
			return true
		case !recursive && p == dir:
			return true
		}
	}
	return false
}

// withPythonTestFiles adds agent files not already selected by a pytest path.
func withPythonTestFiles(dir string, argv, testFiles []string, start int) []string {
	var paths []string
	for i := start; i < len(argv); i++ {
		switch argv[i] {
		case "-p", "-k", "-m", "-c", "-o", "--override-ini", "--rootdir", "--confcutdir", "--ignore", "--ignore-glob", "--deselect", "--maxfail", "--basetemp", "--junitxml", "--junit-xml", "--import-mode", "--tb", "--capture", "-r", "--verbosity", "--log-level", "--color", "--durations":
			i++
			continue
		}
		if strings.HasPrefix(argv[i], "-") {
			continue
		}
		// A plugin flag's value (`-W error`, `--timeout 30`) is a word the list above cannot know; only a word
		// that names something in the tree, or a node id in a file of it, is a path the suite selects.
		p := path.Clean(filepath.ToSlash(argv[i]))
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(strings.SplitN(p, "::", 2)[0]))); err != nil {
			continue
		}
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		// A suite that names no path collects what its configuration (testpaths) says; any explicit path
		// would replace that collection, so the suite runs exactly as written.
		return argv
	}
	out := append([]string{}, argv...)
	for _, f := range testFiles {
		f = path.Clean(filepath.ToSlash(f))
		if !strings.HasSuffix(f, ".py") || !isTestFile(f) {
			continue
		}
		covered := false
		for _, p := range paths {
			if p == f {
				covered = true
				break
			}
			st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p)))
			if err == nil && st.IsDir() && (p == "." || strings.HasPrefix(f, p+"/")) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, f)
			paths = append(paths, f)
		}
	}
	return out
}

// goBuildTags lists the build tags a go test argv selects, so a file gated by one of them is read as
// compiled: the suite's own -tags are the tags the compiler saw. -race selects the race tag, and GOFLAGS
// carries tags too, so a file gated by either is not reported as one the run never compiled.
func goBuildTags(argv []string) []string {
	tags := tagsFromGoFlags(argv[2:])
	if extra, err := hookcmd.ShellWords(os.Getenv("GOFLAGS")); err == nil {
		tags = append(tags, tagsFromGoFlags(extra)...)
	}
	return tags
}

// tagsFromGoFlags reads the build tags a flag list selects.
func tagsFromGoFlags(words []string) []string {
	var tags []string
	for i := 0; i < len(words); i++ {
		if words[i] == "-args" || words[i] == "--args" {
			break // everything after -args belongs to the test binary
		}
		name, value, hasValue := strings.Cut(words[i], "=")
		switch goFlagName(name) {
		case "-tags":
			if !hasValue {
				if i+1 >= len(words) {
					continue
				}
				i++
				value = words[i]
			}
			tags = append(tags, strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' })...)
		case "-race":
			tags = append(tags, "race")
		}
	}
	return tags
}

// uncompiledGoTestFiles lists the Go test files among tests that the suite's build context leaves out of the
// run: a file behind a build tag or an architecture-gated name compiles nothing there, so it contributes no
// test name and the run would otherwise read exactly like one where the agent wrote no test. Only a go test
// suite is asked; every other runner keeps its own reading of the files it was given.
func uncompiledGoTestFiles(dir string, tests []string, suite string) []string {
	argv, _, err := perTestCommand(suite)
	if err != nil || len(argv) < 2 || argv[0] != "go" || argv[1] != "test" {
		return nil
	}
	ctx := build.Default
	ctx.BuildTags = append(ctx.BuildTags, goBuildTags(argv)...)
	var out []string
	for _, rel := range tests {
		slashed := filepath.ToSlash(rel)
		if !strings.HasSuffix(slashed, "_test.go") {
			continue
		}
		compiled, err := ctx.MatchFile(filepath.Join(dir, filepath.FromSlash(path.Dir(slashed))), path.Base(slashed))
		// A file whose own constraints cannot be read is not a test the go command could build either.
		if err != nil || !compiled {
			out = append(out, slashed)
		}
	}
	return out
}

// SupportsPerTest reports whether the shared runner can read individual outcomes.
func SupportsPerTest(suite string) bool {
	_, parser, err := perTestCommand(suite)
	return err == nil && parser != nil
}

// PerTest runs the same per-test runner used by RedCheck.
func PerTest(dir, suite string, timeout time.Duration) (map[string]bool, int, string, error) {
	return perTest(dir, suite, timeout)
}

// errSuiteTimedOut marks a run that was cut short: by the cap, or by the runner's own timeout. The outcomes
// returned with it are the ones that completed before the kill, and every test it does not name never ran.
var errSuiteTimedOut = errors.New("timed out")

// runnerTimeout is each runner's own statement that a timeout ended a run, in the words that runner prints:
//   - go test panics the test binary with "panic: test timed out after 10m0s" (src/testing/test.go's timeout()),
//   - jest's default circus runner reports "Exceeded timeout of 5000 ms for a test." (or "for a hook"),
//     packages/jest-circus/src/utils.ts,
//   - vitest reports "Test timed out in 5000ms." (or "Hook timed out in ..."), @vitest/runner's makeTimeoutMsg,
//   - mocha reports `Timeout of 2000ms exceeded.` (lib/runnable.js),
//   - node --test records a testTimeoutFailure whose error is "test timed out after 300ms",
//   - pytest-timeout fails a test with "Timeout (>10.0s) from pytest-timeout." and ends a session with
//     "session-timeout: 30.0 sec exceeded", printing a "Timeout" separator before its thread method exits.
//
// cargo test has no timeout of its own (cargo test --help names no such flag): there the cap is the only timer.
var runnerTimeout = regexp.MustCompile(strings.Join([]string{
	`panic: test timed out after \S+`,
	`Exceeded timeout of \S+ for a (?:test|hook)`,
	`(?:Test|Hook) timed out in \d+ms`,
	`Timeout of \S+ exceeded`,
	`test timed out after \d+ms`,
	`Timeout \(>\S+\) from pytest-timeout`,
	`session-timeout: \S+ sec exceeded`,
	`\+{3,} Timeout \+{3,}`,
}, "|"))

// runnerTimedOut names the runner's own statement that a timeout ended the run before the rest of the suite
// reported, and reports whether it did. A timeout the runner recorded as one failed test is that test's verdict,
// not a cut: the report already says the run is not green, and a test that hangs on the code under judgement is
// a witness rather than a run nobody can read.
func runnerTimedOut(tests map[string]bool, out string) (said string, cut bool) {
	for _, line := range strings.Split(out, "\n") {
		if said = runnerTimeout.FindString(strings.TrimSpace(line)); said != "" {
			break
		}
	}
	if said == "" {
		return "", false
	}
	for _, passed := range tests {
		if !passed {
			return "", false
		}
	}
	return said, true
}

// perTest runs the suite and returns each test's outcome by name. A runner without a per-test
// format yields the single entry "suite". A suite the splitter cannot read is refused before it runs.
// Go and pytest suites also run agent tests outside their scoped paths.
func perTest(dir, suite string, timeout time.Duration, testFiles ...string) (map[string]bool, int, string, error) {
	return perTestWithRunner(dir, suite, "", timeout, testFiles...)
}

// perTestWithRunner is perTest with the runner a wrapper executes declared, so its output is read test by test.
func perTestWithRunner(dir, suite, runner string, timeout time.Duration, testFiles ...string) (map[string]bool, int, string, error) {
	argv, parser, err := perTestCommandWithRunner(suite, runner)
	if err != nil {
		return nil, -1, "", err
	}
	if argv == nil {
		return nil, -1, "", nil
	}
	// The changed test files are added where the runner reads them, past any leading `env` assignment or a path to
	// the binary: the same command covers the same tests whichever spelling reached it (#656).
	if kind, start, ok := runnerTestFiles(argv); ok {
		if kind == "go" {
			argv = withTestPackages(argv, testFiles, start)
		} else {
			argv = withPythonTestFiles(dir, argv, testFiles, start)
		}
	}
	code, out, timedOut, startErr := runCaptureDetail(dir, argv, timeout)
	if startErr != nil {
		return nil, code, out, fmt.Errorf("the suite command %q could not start: %v", suite, startErr)
	}
	tests := map[string]bool{"suite": code == 0}
	if parser != nil {
		// A build failure or an empty run: the whole suite stands as one result.
		if parsed := parser(out); len(parsed) > 0 {
			tests = parsed
		}
	}
	if timedOut {
		// A cut run keeps the outcomes that completed and carries the error, so no caller reads it as complete.
		return tests, code, out, fmt.Errorf("%w after %s", errSuiteTimedOut, timeout)
	}
	if said, cut := runnerTimedOut(tests, out); cut {
		// The runner's own timer ends a run the same way the cap does, and the report it leaves is just as
		// incomplete: the tests it did not name never ran.
		return tests, code, out, fmt.Errorf("%w: the runner ended the run on its own timeout: %s", errSuiteTimedOut, said)
	}
	return tests, code, out, nil
}

// Jest and Vitest share assertionResults. Combined output can include diagnostics.
func parseJSJSON(out string) map[string]bool {
	res := map[string]bool{}
	for i := 0; i < len(out); i++ {
		if out[i] != '{' {
			continue
		}
		var report struct {
			TestResults []struct {
				AssertionResults []struct{ FullName, Status string }
			}
		}
		if json.NewDecoder(strings.NewReader(out[i:])).Decode(&report) != nil || report.TestResults == nil {
			continue
		}
		for _, file := range report.TestResults {
			for _, test := range file.AssertionResults {
				if test.FullName != "" && (test.Status == "passed" || test.Status == "failed") {
					res[test.FullName] = test.Status == "passed"
				}
			}
		}
		return res
	}
	return res
}

var cargoLine = regexp.MustCompile(`^test (\S+) \.\.\. (ok|FAILED|ignored)$`)

func parseCargo(out string) map[string]bool {
	res := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if m := cargoLine.FindStringSubmatch(strings.TrimSpace(line)); m != nil && m[2] != "ignored" {
			res[m[1]] = m[2] == "ok"
		}
	}
	return res
}

var tapLine = regexp.MustCompile(`^( *)(ok|not ok) \d+ - (.*?)(?: # .*)?$`)

// parseTAP reads node's TAP output; nested subtests are named parent/child by indentation.
func parseTAP(out string) map[string]bool {
	res := map[string]bool{}
	type frame struct {
		indent int
		name   string
	}
	var pending []frame // subtests seen deeper than the line being read, until their parent line closes them
	for _, line := range strings.Split(out, "\n") {
		m := tapLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		indent, ok, name := len(m[1]), m[2] == "ok", strings.TrimSpace(m[3])
		// Children are printed before their parent: name them once the parent line arrives.
		var children []frame
		for len(pending) > 0 && pending[len(pending)-1].indent > indent {
			children = append(children, pending[len(pending)-1])
			pending = pending[:len(pending)-1]
		}
		for _, c := range children {
			passed := res[c.name]
			delete(res, c.name)
			res[name+"/"+c.name] = passed
		}
		res[name] = ok
		pending = append(pending, frame{indent, name})
	}
	return res
}

// pytestFlags ask pytest for one summary line per test (-rA) and keep its cache out of the tree it runs in.
func pytestFlags() []string {
	return []string{"-rA", "-p", "no:cacheprovider", "--continue-on-collection-errors"}
}

// Uncollected identifies a pytest file that never produced a test verdict.
type Uncollected struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

func pytestUncollected(out string) []Uncollected {
	var result []Uncollected
	seen := map[string]bool{}
	reasons := map[string]string{}
	current := ""
	for _, line := range strings.Split(out, "\n") {
		if at := strings.Index(line, "ERROR collecting "); at >= 0 {
			current = strings.Trim(strings.TrimSpace(line[at+len("ERROR collecting "):]), "_ ")
		}
		if current != "" && strings.HasPrefix(line, "E   ") && reasons[current] == "" {
			reasons[current] = strings.TrimSpace(strings.TrimPrefix(line, "E   "))
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "ERROR ") {
			continue
		}
		file, reason, _ := strings.Cut(strings.TrimPrefix(line, "ERROR "), " - ")
		file = strings.TrimSpace(file)
		if !strings.HasSuffix(file, ".py") || strings.Contains(file, "::") || seen[file] {
			continue
		}
		seen[file] = true
		if reason == "" {
			reason = reasons[file]
		}
		result = append(result, Uncollected{File: file, Reason: strings.TrimSpace(reason)})
	}
	return result
}

var pytestLine = regexp.MustCompile(`^(PASSED|FAILED) (\S+::\S+)`)

// parsePytest reads the -rA short summary; a test is named path::test. ERROR lines are left out: a setup or
// collection error is not a test outcome, and a failed build must never read as a red witness.
func parsePytest(out string) map[string]bool {
	res := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if m := pytestLine.FindStringSubmatch(line); m != nil {
			res[m[2]] = m[1] == "PASSED"
		}
	}
	return res
}

// parseGoReport reads either report a Go wrapper may print: `go test -json` events, or the text `go test -v`
// leaves, where each package's tests precede the package's own ok/FAIL line.
func parseGoReport(out string) map[string]bool {
	if res := parseGoJSON(out); len(res) > 0 {
		return res
	}
	return parseGoText(out)
}

var goTextOutcome = regexp.MustCompile(`^--- (PASS|FAIL|SKIP): (\S+)`)

// parseGoText reads go test's verbose text. A passing package names its tests only under -v, and the package
// they belong to is the one the block's closing ok/FAIL line names, which is why the outcomes wait for it.
func parseGoText(out string) map[string]bool {
	res := map[string]bool{}
	var pending []struct {
		name   string
		passed bool
	}
	flush := func(pkg string) {
		for _, test := range pending {
			res[pkg+"."+test.name] = test.passed
		}
		pending = nil
	}
	for _, line := range strings.Split(out, "\n") {
		if m := goTextOutcome.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			if m[1] != "SKIP" {
				pending = append(pending, struct {
					name   string
					passed bool
				}{m[2], m[1] == "PASS"})
			}
			continue
		}
		// Only a line that starts the package status, never an indented test log that happens to read like one.
		if line != strings.TrimLeft(line, " \t") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && (fields[0] == "ok" || (fields[0] == "FAIL" && len(fields) >= 3)) {
			flush(fields[1])
		}
	}
	return res
}

// parseGoJSON reads go test -json events; a test is named package.Test.
func parseGoJSON(out string) map[string]bool {
	res := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		var ev struct {
			Action, Package, Test string
		}
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Test == "" {
			continue
		}
		switch ev.Action {
		case "pass":
			res[ev.Package+"."+ev.Test] = true
		case "fail":
			res[ev.Package+"."+ev.Test] = false
		}
	}
	return res
}
