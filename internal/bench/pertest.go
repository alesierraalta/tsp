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
	"slices"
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
	return perTestCommandMode(suite, declared, false)
}

// perTestCommandMode is perTestCommandWithRunner with inferred saying whether tsp generated the suite
// itself: an inferred suite may name a repository Python interpreter by absolute path, while a caller-supplied
// path stays a wrapper a change can rewrite (#657).
func perTestCommandMode(suite, declared string, inferred bool) (argv []string, parser func(string) map[string]bool, err error) {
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
		if builtin, _, names := builtinSuiteCommandMode(fields, inferred); contains(names, declared) && builtin != nil {
			return builtin, parser, nil
		}
		return fields, parser, nil
	}
	argv, parser, _ = builtinSuiteCommandMode(fields, inferred)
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
// that runner needs, and names the declarable runners it corresponds to. The words must be the runner's own, as the
// caller wrote them: a prefixed or path-qualified spelling — `env CI=1 go test`, `./pytest`, `node_modules/.bin/jest`,
// `/usr/bin/go test` — stays a wrapper. A script inside the judged tree is a file the change can rewrite, so reading
// its output as the runner's own would let it name an untouched test as a witness (#657). The one guard a bare word
// cannot fake is a `-m pytest` command's first word, which must be a Python interpreter (#656).
func builtinSuiteCommand(fields []string) (argv []string, parser func(string) map[string]bool, names []string) {
	return builtinSuiteCommandMode(fields, false)
}

func builtinSuiteCommandMode(fields []string, inferred bool) (argv []string, parser func(string) map[string]bool, names []string) {
	if cmd, p, n, ok := jsSuiteCommand(fields); ok {
		return cmd, p, n
	}
	if cmd, p, n, ok := cargoSuiteCommand(fields); ok {
		return cmd, p, n
	}
	if cmd, p, n, ok := nodeSuiteCommand(fields); ok {
		return cmd, p, n
	}
	if cmd, p, n, ok := goSuiteCommand(fields); ok {
		return cmd, p, n
	}
	if cmd, p, n, ok := pytestSuiteCommand(fields, inferred); ok {
		return cmd, p, n
	}
	return fields, nil, nil
}

func jsSuiteCommand(fields []string) ([]string, func(string) map[string]bool, []string, bool) {
	runner := fields
	if fields[0] == "npx" && len(fields) > 1 {
		runner = fields[1:]
	}
	if runner[0] == "jest" {
		return append(fields, "--json"), parseJSJSON, []string{"jest", "npx jest"}, true
	}
	if runner[0] == "vitest" && len(runner) > 1 && runner[1] == "run" {
		return append(fields, "--reporter=json"), parseJSJSON, []string{"vitest run", "npx vitest run"}, true
	}
	return nil, nil, nil, false
}

func cargoSuiteCommand(fields []string) ([]string, func(string) map[string]bool, []string, bool) {
	if fields[0] == "cargo" && len(fields) > 1 && fields[1] == "test" {
		return fields, parseCargo, []string{"cargo test"}, true
	}
	return nil, nil, nil, false
}

func nodeSuiteCommand(fields []string) ([]string, func(string) map[string]bool, []string, bool) {
	if fields[0] != "node" || len(fields) < 2 || fields[1] != "--test" {
		return nil, nil, nil, false
	}
	if namesBuiltinTestReporter(fields) {
		return fields, parseTAP, []string{"node --test"}, true
	}
	return append(fields[:2:2], append([]string{"--test-reporter=tap"}, fields[2:]...)...), parseTAP, []string{"node --test"}, true
}

func goSuiteCommand(fields []string) ([]string, func(string) map[string]bool, []string, bool) {
	if fields[0] != "go" || len(fields) < 2 || fields[1] != "test" {
		return nil, nil, nil, false
	}
	return append(fields[:2:2], append([]string{"-json"}, fields[2:]...)...), parseGoJSON, []string{"go test"}, true
}

func pytestSuiteCommand(fields []string, inferred bool) ([]string, func(string) map[string]bool, []string, bool) {
	if fields[0] == "pytest" {
		return append(fields[:1:1], append(pytestFlags(), fields[1:]...)...), parsePytest, []string{"pytest"}, true
	}
	bare := len(fields) > 2 && fields[1] == "-m" && fields[2] == "pytest"
	if bare && (pythonInterpreter(fields[0]) || (inferred && pythonProbeInterpreter(fields[0]))) {
		return append(fields[:3:3], append(pytestFlags(), fields[3:]...)...), parsePytest, []string{"pytest"}, true
	}
	return nil, nil, nil, false
}

// nodeTestReporters are the reporter names node ships. Only these are the runner's own reporter: every other value is
// a module or a path — a file the judged tree holds, so a file the change can rewrite.
var nodeTestReporters = map[string]bool{"dot": true, "junit": true, "lcov": true, "spec": true, "tap": true}

// namesBuiltinTestReporter reports whether every node reporter the command names, in the `=` or the separate-value
// form, is one of node's own: adding a second reporter to that command would make node exit with
// ERR_INVALID_ARG_VALUE (#657).
//
// A value that is not a built-in name — `--test-reporter=./tests/rep.test.mjs` — is a file the change can rewrite, so
// the command is treated as one with no reporter: the reporter flag is injected exactly as origin/main does, node
// refuses the duplicate, and the run is unjudgeable instead of the in-tree file rewriting the outcomes into a false
// per-test verdict (#657).
func namesBuiltinTestReporter(fields []string) bool {
	found := false
	for i := 0; i < len(fields); i++ {
		if fields[i] == "--test-reporter" {
			if i+1 >= len(fields) || !nodeTestReporters[fields[i+1]] {
				return false
			}
			found = true
			i++
			continue
		}
		value, ok := strings.CutPrefix(fields[i], "--test-reporter=")
		if !ok {
			continue
		}
		if !nodeTestReporters[value] {
			return false
		}
		found = true
	}
	return found
}

// pythonInterpreter reports whether name is a Python interpreter a `-m pytest` command actually runs: python, python3,
// or a versioned python3.N. The word must be the interpreter's bare name, the way PATH resolves it — a path is a file
// the change can rewrite, so `/usr/bin/python3 -m pytest` and `./python3 -m pytest` stay wrappers (#656, #657).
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
	// A python module run resolves its packages from its own interpreter's sys.path, which is the resolution this run
	// must make from the tree it runs in (#682). Read before the private /tmp prefix wraps the command and hides it.
	pythonRun := pythonModuleRun(argv)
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
	// checkout (#653 review 1, finding 4). Also drop TSP's own `# tsp-git-wrapper-v1` directory from PATH so tests
	// that push to temporary bare repos do not get blocked by an inherited session publish-guard (#968).
	cmd.Env = append(withoutTSPGitWrapper(benchProcessEnv(dir, RepoFreeEnv(os.Environ()))), "PYTHONDONTWRITEBYTECODE=1")
	if pythonRun {
		// The tree's own packages first: an editable install's .pth or an inherited PYTHONPATH must not decide which
		// checkout the run reads (#682).
		cmd.Env = pythonRunEnv(cmd.Env, dir)
	}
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

// tspGitWrapperMarker matches findings.GitWrapperMarker without importing internal/findings
// (which imports internal/bench). Only directories whose `git` file carries this marker are removed
// from a test suite's PATH (#968).
const tspGitWrapperMarker = "# tsp-git-wrapper-v1"

func isTSPGitWrapperDir(dir string) bool {
	if dir == "" {
		return false
	}
	f, err := os.Open(filepath.Join(dir, "git"))
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [512]byte
	n, _ := f.Read(buf[:])
	return n > 0 && strings.Contains(string(buf[:n]), tspGitWrapperMarker)
}

func withoutTSPGitWrapper(environ []string) []string {
	out := make([]string, len(environ))
	copy(out, environ)
	for i, entry := range out {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || !strings.EqualFold(key, "PATH") {
			continue
		}
		parts := filepath.SplitList(val)
		kept := make([]string, 0, len(parts))
		for _, p := range parts {
			if isTSPGitWrapperDir(p) {
				continue
			}
			kept = append(kept, p)
		}
		out[i] = key + "=" + strings.Join(kept, string(os.PathListSeparator))
	}
	return out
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
// as an argument for the test binary and silently skips it.
func withTestPackages(argv, testFiles []string) []string {
	if goFileListMode(argv) {
		return argv
	}
	patterns, at := goSuitePatterns(argv)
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

// goSuitePatterns names the packages a go test argv lists and where the last of them ends.
func goSuitePatterns(argv []string) ([]string, int) {
	var patterns []string
	at := 2
	for i := 2; i < len(argv); i++ {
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
	return patterns, at
}

// goUnnamedPackage reports whether a go test suite's relative patterns leave dir out. Import paths and file lists
// are not judged: nothing here resolves them.
func goUnnamedPackage(suite, dir string) bool {
	argv, _, err := perTestCommand(suite)
	if err != nil || len(argv) < 2 || argv[0] != "go" || argv[1] != "test" || goFileListMode(argv) {
		return false
	}
	patterns, _ := goSuitePatterns(argv)
	if len(patterns) == 0 {
		patterns = []string{"."}
	}
	if slices.ContainsFunc(patterns, func(p string) bool { return !strings.HasPrefix(p, ".") }) {
		return false
	}
	return !goPatternsCover(patterns, dir)
}

// goFileListMode reports whether a go test argv names .go files instead of package patterns.
func goFileListMode(argv []string) bool {
	for i := 2; i < len(argv); i++ {
		if argv[i] == "-args" || argv[i] == "--args" {
			return false
		}
		if strings.HasPrefix(argv[i], "-") {
			if goValueFlags[goFlagName(argv[i])] {
				i++
			}
			continue
		}
		if strings.HasSuffix(argv[i], ".go") {
			return true
		}
	}
	return false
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
		if !strings.HasSuffix(f, ".py") || !isTestFileIn(dir, f) {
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
	return perTestWithRunnerMode(dir, suite, runner, timeout, false, testFiles...)
}

// perTestWithRunnerMode is perTestWithRunner with inferred saying whether tsp generated the suite itself:
// an inferred suite may name a repository Python interpreter by absolute path.
func perTestWithRunnerMode(dir, suite, runner string, timeout time.Duration, inferred bool, testFiles ...string) (map[string]bool, int, string, error) {
	argv, parser, err := suiteCommandMode(dir, suite, runner, inferred)
	if err != nil || argv == nil {
		return nil, -1, "", err
	}
	code, out, timedOut, startErr := runCaptureDetail(dir, withAgentTestFiles(dir, argv, testFiles), timeout)
	if startErr != nil {
		return nil, code, out, fmt.Errorf("the suite command %q could not start: %v", suite, startErr)
	}
	out = namePytestFiles(dir, withAgentTestFiles(dir, argv, testFiles), out)
	tests := perTestOutcomes(parser, out, code)
	if err := runCut(tests, out, timedOut, timeout); err != nil {
		return tests, code, out, err
	}
	return tests, code, out, nil
}

// suiteCommand is the command a run executes and the parser that reads its report. An empty suite answers no argv,
// and a tree that would be imported in place of the runner is refused before it starts, so that text never reaches a
// witness path and the caller names the tree as the reason the change is unjudgeable (#658).
func suiteCommandMode(dir, suite, runner string, inferred bool) ([]string, func(string) map[string]bool, error) {
	argv, parser, err := perTestCommandMode(suite, runner, inferred)
	if err != nil {
		return nil, nil, err
	}
	// An empty suite names no command, so there is nothing to refuse: answering it before the shadow check keeps the
	// check from reading words nobody wrote, and leaves the empty suite as the run's own answer.
	if argv == nil {
		return nil, nil, nil
	}
	if entry := shadowedPytestReport(dir, suite, runner); entry != "" {
		return nil, nil, runnerShadowedError{entry}
	}
	return argv, parser, nil
}

// withAgentTestFiles adds the agent's own test files to a scoped suite, for the two runners whose selection tsp can
// widen without changing what the suite already runs: every other runner keeps its own reading of the files it is
// given.
func withAgentTestFiles(dir string, argv, testFiles []string) []string {
	switch start := pytestStart(argv); {
	case start > 0:
		return withPythonTestFiles(dir, argv, testFiles, start)
	case len(argv) > 1 && argv[0] == "go" && argv[1] == "test":
		return withTestPackages(argv, testFiles)
	}
	return argv
}

// pytestStart is the index where a pytest command's own arguments begin, or 0 when the command is not pytest.
func pytestStart(argv []string) int {
	switch {
	case argv[0] == "pytest":
		return 1
	case len(argv) > 2 && argv[1] == "-m" && argv[2] == "pytest":
		return 3
	}
	return 0
}

// perTestOutcomes reads the report test by test; a build failure or an empty report leaves the whole suite as the one
// result its exit code settles.
func perTestOutcomes(parser func(string) map[string]bool, out string, code int) map[string]bool {
	if parser != nil {
		if parsed := parser(out); len(parsed) > 0 {
			return parsed
		}
	}
	return map[string]bool{"suite": code == 0}
}

// runCut names the reason a run stopped short of the end of the suite: tsp's own cap, or the runner's own timer, whose
// report names only the tests that finished, every one of them passing (#610). The outcomes it leaves stay with the
// error, so no caller reads the cut run as complete.
func runCut(tests map[string]bool, out string, timedOut bool, timeout time.Duration) error {
	if timedOut {
		return fmt.Errorf("%w after %s%s", errSuiteTimedOut, timeout, hungTests(out))
	}
	if said, cut := runnerTimedOut(tests, out); cut {
		return fmt.Errorf("%w: the runner ended the run on its own timeout: %s", errSuiteTimedOut, said)
	}
	return nil
}

// maxHungNames caps how many unfinished tests a timeout names: parallel packages can leave many.
const maxHungNames = 3

// hungTests names the tests a go test -json report shows running when the cap ended the run, oldest first. A parent
// waits for its subtests and a paused test waits for its turn, so neither is what hung.
func hungTests(out string) string {
	var running []string
	for _, line := range strings.Split(out, "\n") {
		var ev struct{ Action, Package, Test string }
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Test == "" {
			continue
		}
		name := ev.Package + "." + ev.Test
		switch ev.Action {
		case "run", "cont":
			running = append(running, name)
		case "pass", "fail", "skip", "pause":
			running = slices.DeleteFunc(running, func(n string) bool { return n == name })
		}
	}
	var hung []string
	for _, name := range running {
		if !slices.ContainsFunc(running, func(n string) bool { return strings.HasPrefix(n, name+"/") }) {
			hung = append(hung, name)
		}
	}
	switch {
	case len(hung) == 0:
		return ""
	case len(hung) > maxHungNames:
		return fmt.Sprintf(" while running %s and %d more", strings.Join(hung[:maxHungNames], ", "), len(hung)-maxHungNames)
	}
	return " while running " + strings.Join(hung, ", ")
}

// EarlyEnd says that a signal ended the run, naming the last test a go test -json report shows started and never
// finished; "" for a run no signal ended. A timeout and a command that never started report their own errors.
func EarlyEnd(code int, out string) string {
	var running []string
	signalled := code == -1
	for _, line := range strings.Split(out, "\n") {
		var ev struct{ Action, Package, Test, Output string }
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		// go test exits 1 when only its test binary is signalled, and reports the signal as a line of output.
		signalled = signalled || ev.Output == "signal: killed\n"
		if ev.Test == "" {
			continue
		}
		name := ev.Package + "." + ev.Test
		switch ev.Action {
		case "run", "cont":
			running = append(slices.DeleteFunc(running, func(n string) bool { return n == name }), name)
		case "pass", "fail", "skip":
			running = slices.DeleteFunc(running, func(n string) bool { return n == name })
		}
	}
	// Only an unfinished test tells a killed binary apart from a test that printed the same words.
	if !signalled || (code != -1 && len(running) == 0) {
		return ""
	}
	cause := fmt.Sprintf("the run ended early (killed by a signal, exit code %d)", code)
	if len(running) > 0 {
		cause += " while running " + running[len(running)-1]
	}
	return cause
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

// DecodeTAPName reverses the escaping node's TAP reporter applies to a test name (#778), so an outcome read from
// the report is keyed by the name the source holds. node's tapEscape (lib/internal/test_runner/reporters/tap.js)
// writes \b \f \t \n \r \v as a backslash and a letter, then doubles every backslash — so a control character
// prints as two backslashes and a letter — doubles a lone backslash, and writes # as \#. A directive (# SKIP,
// # TODO, # time=) is an unescaped # and is stripped by the line pattern before decoding, never part of the name.
// The mapping is lossy where node's own output collides: a tab and a backslash followed by t both print as \\t,
// and the control character is the reading kept here.
func DecodeTAPName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); {
		if name[i] != '\\' || i+1 >= len(name) {
			b.WriteByte(name[i])
			i++
			continue
		}
		switch name[i+1] {
		case '\\':
			if i+2 < len(name) && strings.IndexByte("bftnrv", name[i+2]) >= 0 {
				b.WriteByte(tapControl(name[i+2]))
				i += 3
			} else {
				b.WriteByte('\\')
				i += 2
			}
		case '#':
			b.WriteByte('#')
			i += 2
		default:
			// A lone backslash node never prints: keep it and the character after it as they are.
			b.WriteByte('\\')
			i++
		}
	}
	return b.String()
}

// tapControl is the control character a TAP escape letter stands for: b backspace, f form feed, t tab,
// n line feed, r carriage return, v vertical tab.
func tapControl(letter byte) byte {
	switch letter {
	case 'b':
		return '\b'
	case 'f':
		return '\f'
	case 't':
		return '\t'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	default:
		return '\v'
	}
}

// parseTAP reads node's TAP output; nested subtests are named parent/child by indentation. A suite node reports
// as failed only because its children failed (type 'suite' with failureType 'subtestsFailed' in the YAML block
// under its line) is not an outcome of its own: its children are reported under it, so the line is dropped and
// the children keep the full path. A suite that failed by itself (a hook, its own body) keeps its line, and so
// does a test that failed because of its subtests (t.test): only the suite kind is dropped (#779). Outcomes that
// share a name pass only when all of them pass.
func parseTAP(out string) map[string]bool {
	res, _ := readTAP(out)
	return res
}

// readTAP is parseTAP plus the names more than one node carries, such as test('api') in one file and
// describe('api') in another: no one of them speaks for the subtests of another (#864).
func readTAP(out string) (res map[string]bool, shared map[string]bool) {
	type outcome struct {
		name   string
		passed bool
	}
	type frame struct {
		indent int
		nodes  []string  // the names of this line's node and of every node under it
		filed  []outcome // the outcomes among them
	}
	var pending []frame // subtests seen deeper than the line being read, until their parent line closes them
	lines := strings.Split(out, "\n")
	for i := 0; i < len(lines); i++ {
		m := tapLine.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		indent, ok, name := len(m[1]), m[2] == "ok", DecodeTAPName(strings.TrimRight(m[3], "\r"))
		typ, failureType := tapOutcomeType(lines, i, indent)
		// Children are printed before their parent: name them once the parent line arrives. Every outcome
		// already folded under a child keeps the full path, so a test two describes deep is named
		// grandparent/parent/child and not parent/child.
		node := frame{indent: indent, nodes: []string{name}}
		children := 0
		for len(pending) > 0 && pending[len(pending)-1].indent > indent {
			c := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			children++
			for _, n := range c.nodes {
				node.nodes = append(node.nodes, name+"/"+n)
			}
			for _, o := range c.filed {
				node.filed = append(node.filed, outcome{name + "/" + o.name, o.passed})
			}
		}
		if ok || typ != "suite" || failureType != "subtestsFailed" || children == 0 {
			node.filed = append(node.filed, outcome{name, ok})
		}
		pending = append(pending, node)
	}
	res, shared = map[string]bool{}, map[string]bool{}
	seen := map[string]bool{}
	for _, f := range pending {
		for _, n := range f.nodes {
			shared[n] = shared[n] || seen[n]
			seen[n] = true
		}
		for _, o := range f.filed {
			passed, held := res[o.name]
			res[o.name] = o.passed && (passed || !held)
		}
	}
	return res, shared
}

var tapSkipped = regexp.MustCompile(`(?m)^ *ok \d+ - .*? # SKIP.*\n`)

// TAPExecuted reads a TAP report without its skipped tests, which parseTAP counts as passed.
func TAPExecuted(out string) map[string]bool { return parseTAP(tapSkipped.ReplaceAllString(out, "")) }

// tapOutcomeType reads the YAML block node prints under a TAP line — the block that opens with `---` indented
// deeper than the line itself and closes with `...` — and reports the outcome's type ('test' or 'suite') and its
// failureType. Only the block's own fields count: a block scalar such as a multi-line error message or a stack
// trace is indented deeper than the fields and can carry lines that look like `type: 'suite'`, which must not
// rewrite the outcome the reporter printed. A line the reporter printed without such a block yields empty
// values, and the caller keeps the line: the block is what tells a suite that failed only because of its
// children apart from one that failed by itself.
func tapOutcomeType(lines []string, i, indent int) (typ, failureType string) {
	j := i + 1
	for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
		j++
	}
	if j >= len(lines) || strings.TrimSpace(lines[j]) != "---" {
		return "", ""
	}
	opener := lines[j]
	blockIndent := len(opener) - len(strings.TrimLeft(opener, " "))
	if blockIndent <= indent {
		return "", ""
	}
	for j++; j < len(lines); j++ {
		text := lines[j]
		if strings.TrimSpace(text) == "" {
			continue
		}
		fieldIndent := len(text) - len(strings.TrimLeft(text, " "))
		if fieldIndent < blockIndent {
			return typ, failureType
		}
		if fieldIndent > blockIndent {
			continue // block scalar content (a multi-line error, a stack trace), never a field
		}
		field := strings.TrimSpace(text)
		if field == "..." {
			return typ, failureType
		}
		switch {
		case strings.HasPrefix(field, "type: "):
			typ = strings.Trim(field[len("type: "):], "'")
		case strings.HasPrefix(field, "failureType: "):
			failureType = strings.Trim(field[len("failureType: "):], "'")
		}
	}
	return typ, failureType
}

// pytestFlags ask pytest for one summary line per test (-rA) and keep its cache out of the tree it runs in.
func pytestFlags() []string {
	return []string{"-rA", "-p", "no:cacheprovider", "--continue-on-collection-errors"}
}

// shadowedPytestReport names the tree root's entry that a run read as pytest's report imports in place of the
// runner, and names nothing for a run read as another runner's report or for the console script, which python runs
// with its own directory first on sys.path. The guarded run imports modules from the tree's root — python's -m flag
// puts it first on sys.path, and a wrapper's pytest and the tests it collects import from that same root — so no
// output of that command can be read as pytest's report. Refusing it before it starts keeps the tree's text out of
// every witness path, and the caller names the tree as the reason the change is unjudgeable (#658, #660).
func shadowedPytestReport(dir, suite, declared string) string {
	if !readsPytestReport(suite, declared) {
		return ""
	}
	return shadowingEntry(dir)
}

// readsPytestReport reports whether a run's output is read as pytest's report from a python that imports pytest from
// the tree root: the runner the caller declared, or the built-in `-m pytest`, which puts the tree root first on
// sys.path. A bare `pytest` console script takes the guard only when its shebang names the interpreter whose run
// gets the tree roots on PYTHONPATH; otherwise python puts only the script's own directory first, so its output is
// read without the guard (#660 item 2, R3, #696).
func readsPytestReport(suite, declared string) bool {
	fields, err := hookcmd.ShellWords(suite)
	if err == nil && len(fields) > 0 && fields[0] == "pytest" {
		return pytestConsoleInterpreter() != ""
	}
	if strings.Join(strings.Fields(declared), " ") == "pytest" {
		return true
	}
	if err != nil {
		return false
	}
	_, parser, names := builtinSuiteCommand(fields)
	return parser != nil && contains(names, "pytest")
}

// shadowingEntry names the tree root's own module that a run read as pytest's report imports in place of the
// runner: a pytest module or a pytest/ package, and the runner's own _pytest module or package, which a committed
// entry of the same name takes over the same way.
//
// Every form CPython's finder resolves for a bare module name at a sys.path entry is refused, not only the source
// module — importlib._bootstrap_external._get_supported_file_loaders loads an extension module, then source, then
// sourceless bytecode, and a directory is a package (#660).
func shadowingEntry(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, module := range []string{"pytest", "_pytest"} {
		for _, entry := range entries {
			if found := shadowingForm(dir, entry, module); found != "" {
				return found
			}
		}
	}
	return ""
}

// shadowingForm names the entry that stands in for module when python imports that bare name, and nothing for an
// entry the finder never resolves it from: the package is the directory named for the module, and the module is a
// file beside it whose suffix the finder loads, so a config file or an unrelated neighbour is neither (#660).
func shadowingForm(dir string, entry os.DirEntry, module string) string {
	suffix, ok := strings.CutPrefix(entry.Name(), module)
	if !ok {
		return ""
	}
	if suffix == "" {
		return shadowingPackage(dir, entry.Name(), module)
	}
	if entry.IsDir() || !pythonImportsSuffix(suffix) {
		return ""
	}
	return entry.Name()
}

// shadowingPackage names the package that stands in for module: the root directory named for it, which the finder
// imports as that package, and a symlink to one is followed the way the finder follows it. The directory is refused
// even without __init__.py: refusing it can only make the change unjudgeable, never settle it.
func shadowingPackage(dir, name, module string) string {
	st, err := os.Stat(filepath.Join(dir, name))
	if err != nil || !st.IsDir() {
		return ""
	}
	return module + "/"
}

// pythonImportsSuffix reports whether suffix is one CPython's finder resolves a bare module name with, so that a
// file named for the module plus this suffix is a module the run could import: the source module (.py, and .pyw
// where CPython itself is a Windows build), its sourceless bytecode (.pyc), and an extension module, whose suffix a
// build composes from the platform's .so/.pyd and the ABI tags it supports (#660).
func pythonImportsSuffix(suffix string) bool {
	switch suffix {
	case ".py", ".pyw", ".pyc":
		// importlib._bootstrap_external's SOURCE_SUFFIXES and BYTECODE_SUFFIXES.
		return true
	}
	return pythonExtensionSuffix.MatchString(suffix)
}

// pythonExtensionSuffix is the shape of an entry in _imp.extension_suffixes(), the list CPython's finder tries
// after its source and bytecode loaders: the bare '.so' (or '.pyd' in a Windows build) and the same with the tags a
// build supports in front of it — '.cpython-314-x86_64-linux-gnu.so', '.abi3.so', '.abi3-x86_64-linux-gnu.so',
// '.cp311-win_amd64.pyd'. A tag is a dot-prefixed run of name and version characters, never empty, so an
// unrelated neighbour like pytest.ini or pytest_backup.py is not read as a module.
var pythonExtensionSuffix = regexp.MustCompile(`^(?:\.[0-9A-Za-z_-]+)*\.(?:so|pyd)$`)

// runnerShadowedError says the run was refused because the judged tree holds a module Python imports in place of
// the runner, so the command's output can never be read as pytest's report. It is a value type so a caller can
// tell a refused run from a suite that ran and named no outcome (#658).
type runnerShadowedError struct{ entry string }

func (e runnerShadowedError) Error() string { return "the tree " + e.refusal() }

// refusal names the entry and what it stands in for: a pytest module replaces the runner itself, while a _pytest
// module takes over the runner's own internals (#660 item 5).
func (e runnerShadowedError) refusal() string {
	if strings.HasPrefix(e.entry, "_pytest") {
		return fmt.Sprintf("holds %s, which python would import in place of the runner's internals", e.entry)
	}
	return fmt.Sprintf("holds %s, which python would import in place of the runner", e.entry)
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
