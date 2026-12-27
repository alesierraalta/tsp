package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// redCheckGroup is one inferred runner and the test files it runs. Support files are staged for every group.
type redCheckGroup struct {
	suite       string
	files       []string
	fallbackEnv string
	noModule    bool
}

type inferredBuckets struct {
	goFiles, pyFiles, nodeFiles, otherFiles []string
}

func classifyInferredFiles(files []string) inferredBuckets {
	var b inferredBuckets
	for _, file := range files {
		switch {
		case strings.HasSuffix(file, "_test.go"):
			b.goFiles = append(b.goFiles, file)
		case strings.HasSuffix(file, ".py"):
			b.pyFiles = append(b.pyFiles, file)
		case isNodeTestPath(file):
			b.nodeFiles = append(b.nodeFiles, file)
		default:
			b.otherFiles = append(b.otherFiles, file)
		}
	}
	return b
}

// inferRedCheckGroups groups the changed test files by the runner each one needs, and names every test file
// whose runner is unknown with the reason it cannot be judged.
func inferRedCheckGroups(root string, files []string) (groups []redCheckGroup, uncollected []Uncollected) {
	b := classifyInferredFiles(files)
	goGroups, goUncollected := goRedCheckGroups(root, b.goFiles)
	groups = append(groups, goGroups...)
	uncollected = append(uncollected, goUncollected...)
	if group, ok := pythonRedCheckGroup(root, b.pyFiles); ok {
		groups = append(groups, group)
	}
	nodeGroups, nodeUncollected := nodeRedCheckGroups(root, b.nodeFiles)
	groups = append(groups, nodeGroups...)
	uncollected = append(uncollected, nodeUncollected...)
	for _, file := range b.otherFiles {
		uncollected = append(uncollected, Uncollected{File: file, Reason: unknownRunnerReason(file)})
	}
	return groups, uncollected
}

func unknownRunnerReason(file string) string {
	ext := path.Ext(file)
	if ext == "" {
		ext = "file"
	}
	return "no known test runner for " + ext
}

func goRedCheckGroups(root string, files []string) ([]redCheckGroup, []Uncollected) {
	if len(files) == 0 {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return goFileListGroups(files), nil
	}
	suite, ok := goSuite(root, files)
	if !ok {
		return nil, nil
	}
	return []redCheckGroup{{suite: suite, files: files}}, nil
}

// goFileListGroups runs Go test files without a module in file-list mode, one directory per group: go test
// accepts named files from one directory and needs no go.mod for them, so a lone witness still gets judged.
func goFileListGroups(files []string) []redCheckGroup {
	byDir := map[string][]string{}
	var dirs []string
	for _, file := range files {
		dir := path.Dir(file)
		if _, seen := byDir[dir]; !seen {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], file)
	}
	sort.Strings(dirs)
	var groups []redCheckGroup
	for _, dir := range dirs {
		list := byDir[dir]
		sort.Strings(list)
		quoted := make([]string, len(list))
		for i, file := range list {
			quoted[i] = shellQuote(file)
		}
		groups = append(groups, redCheckGroup{
			suite:    "go test -count=1 " + strings.Join(quoted, " "),
			files:    list,
			noModule: true,
		})
	}
	return groups
}

func pythonRedCheckGroup(root string, files []string) (redCheckGroup, bool) {
	if len(files) == 0 {
		return redCheckGroup{}, false
	}
	env := choosePytestInterpreter(root, files)
	suite := env.quoted + " -m pytest " + strings.Join(files, " ")
	return redCheckGroup{suite: suite, files: files, fallbackEnv: env.fallback}, true
}

func nodeRedCheckGroups(root string, files []string) (groups []redCheckGroup, uncollected []Uncollected) {
	if len(files) == 0 {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(root, "package.json")); err == nil {
		if suite, ok := nodeSuite(root, files); ok {
			return []redCheckGroup{{suite: suite, files: files}}, nil
		}
		return nil, nil
	}
	var plain, typed []string
	for _, file := range files {
		switch path.Ext(file) {
		case ".js", ".mjs", ".cjs":
			plain = append(plain, file)
		default:
			typed = append(typed, file)
		}
	}
	if len(plain) > 0 {
		groups = append(groups, redCheckGroup{suite: "node --test " + strings.Join(plain, " "), files: plain})
	}
	for _, file := range typed {
		uncollected = append(uncollected, Uncollected{File: file, Reason: "no known test runner for " + path.Ext(file) + " without a package.json"})
	}
	return groups, uncollected
}

func isNodeTestPath(file string) bool {
	return isNodeTestExt(strings.ToLower(path.Ext(file)))
}

type inferredState struct {
	rep          RedCheckReport
	before       map[string]bool
	after        map[string]bool
	out          string
	suites       []string
	red          []string
	pins         []string
	newCode      []string
	uncollected  []Uncollected
	anyJudged    bool
	skippedFiles map[string]bool
	skipStats    skipStats
	testFiles    []string
	unsupported  int
	unjudged     []string
	helpers      int
}

func newInferredState(rep RedCheckReport, testFiles []string, unsupported []Uncollected) *inferredState {
	return &inferredState{
		rep:          rep,
		uncollected:  append([]Uncollected{}, unsupported...),
		skippedFiles: map[string]bool{},
		skipStats:    newSkipStats(),
		testFiles:    testFiles,
		unsupported:  len(unsupported),
	}
}

type inferredGroupResult struct {
	group     redCheckGroup
	before    map[string]bool
	after     map[string]bool
	out       string
	rep       RedCheckReport
	judged    bool
	allSkip   bool
	skipStats skipStats
	unjudged  []string
	helpers   int
}

func (st *inferredState) add(r inferredGroupResult) {
	st.uncollected = append(st.uncollected, r.rep.Uncollected...)
	st.unjudged = append(st.unjudged, r.unjudged...)
	st.helpers += r.helpers
	st.out = r.out
	if r.allSkip {
		st.skipStats.merge(r.skipStats)
		for _, file := range r.group.files {
			st.skippedFiles[file] = true
		}
		return
	}
	if !r.judged {
		return
	}
	st.anyJudged = true
	st.suites = append(st.suites, r.group.suite)
	st.red = append(st.red, r.rep.Red...)
	st.pins = append(st.pins, r.rep.PinsNothing...)
	st.newCode = append(st.newCode, r.rep.NewCode...)
	st.mergeOutcomes(r.before, r.after)
}

func (st *inferredState) mergeOutcomes(before, after map[string]bool) {
	if len(before) == 0 && len(after) == 0 {
		return
	}
	if st.before == nil {
		st.before = map[string]bool{}
	}
	if st.after == nil {
		st.after = map[string]bool{}
	}
	for name, passed := range before {
		st.before[name] = passed
	}
	for name, passed := range after {
		st.after[name] = passed
	}
}

func (st *inferredState) allTestsSkipped(groups int) bool {
	if len(st.suites) > 0 || st.unsupported > 0 || len(st.testFiles) == 0 {
		return false
	}
	for _, file := range st.testFiles {
		if !st.skippedFiles[file] {
			return false
		}
	}
	return true
}

func redCheckInferred(rep RedCheckReport, head, root string, stageFiles, testFiles []string, runner string, timeout time.Duration) (RedCheckReport, map[string]bool, map[string]bool, string, error) {
	excluded := pythonFilesExcluded(root, testFiles)
	testFiles = without(testFiles, fileNames(excluded))
	groups, unsupported := inferRedCheckGroups(root, testFiles)
	if len(groups) == 0 {
		if len(excluded) > 0 {
			rep.Uncollected, rep.NothingRan = append(excluded, unsupported...), true
			return rep, nil, nil, "", nil
		}
		return noInferredGroups(rep, unsupported)
	}
	stage := runFiles(root, stageFiles)
	st := newInferredState(rep, testFiles, unsupported)
	st.uncollected = append(st.uncollected, excluded...)
	for _, group := range groups {
		result, err := runInferredGroup(head, root, stage, group, runner, timeout)
		if err != nil {
			return result.repOrDefault(rep), result.before, result.after, result.out, err
		}
		st.add(result)
	}
	return st.finish(groups)
}

func noInferredGroups(rep RedCheckReport, unsupported []Uncollected) (RedCheckReport, map[string]bool, map[string]bool, string, error) {
	rep.Uncollected = unsupported
	if len(unsupported) == 0 {
		return rep, nil, nil, "", errCannotInferSuite
	}
	return rep, nil, nil, "", NoOutcome(fmt.Sprintf("none of the %d changed test files has a runner tsp knows: %s",
		len(unsupported), cappedFileNames(unsupported)))
}

func cappedFileNames(entries []Uncollected) string {
	const maxNames = 8
	names := make([]string, 0, len(entries))
	for i, entry := range entries {
		if i == maxNames {
			break
		}
		names = append(names, entry.File)
	}
	out := strings.Join(names, ", ")
	if len(entries) > maxNames {
		out += fmt.Sprintf(" (+%d more)", len(entries)-maxNames)
	}
	return out
}

func runInferredGroup(head, root string, stage []string, group redCheckGroup, runner string, timeout time.Duration) (inferredGroupResult, error) {
	res := inferredGroupResult{group: group}
	if leaked := foreignPythonImport(head, group.suite); leaked != "" {
		return res, foreignImportNoOutcome(head, leaked)
	}
	before, after, out, aside, err := runSuites(head, root, stage, group.files, group.suite, runner, timeout, true)
	res.before, res.after, res.out = before, after, out
	if err != nil {
		return res, err
	}
	// The files set aside are reported and take no further part; the group keeps the rest.
	group.files = without(group.files, fileNames(aside))
	skips := scanSkipped(root, group.files, group.suite, out)
	res.skipStats = skips
	after = skips.filterOutcomes(after)
	res.after = after
	res.rep = RedCheckReport{Suite: group.suite, TestFiles: group.files}
	res.rep.Uncollected = append(aside, pytestUncollected(out)...)
	skipped := skips.uncollected(root, group.files, after)
	if skips.allSkipped(root, group.files, after) {
		res.rep.Uncollected = withUsedEnvironmentEntries(skipped, group.fallbackEnv)
		res.allSkip = true
		return res, nil
	}
	res.rep.Uncollected = withUsedEnvironmentEntries(append(res.rep.Uncollected, skipped...), group.fallbackEnv)
	res.rep.NewCode = pythonNewCode(root, res.rep.Uncollected)
	run := fileRun{root: root, head: head, suite: group.suite, out: out, files: group.files, after: after}
	// Files that did not load are explained one by one below, not by a witness for their whole directory.
	if !wholeSuiteOutcome(after) || !run.failedToLoad() {
		res, err = finishInferredGroup(res, root, head, runner, timeout, out)
		if err != nil {
			return res, err
		}
	}
	unjudged, helpers, added := run.settle(res.rep.Uncollected, res.rep.NewCode)
	if len(added) > 0 {
		res.rep.NewCode, res.judged = uniqueSorted(append(res.rep.NewCode, added...)), true
	}
	res.unjudged, res.helpers = fileNames(unjudged), len(helpers)
	res.rep.Uncollected = append(res.rep.Uncollected, withUsedEnvironmentEntries(unjudged, group.fallbackEnv)...)
	dropped := append(helpers, res.unjudged...)
	res.rep.Red, res.rep.PinsNothing = without(res.rep.Red, dropped), without(res.rep.PinsNothing, dropped)
	return res, nil
}

func finishInferredGroup(res inferredGroupResult, root, head, runner string, timeout time.Duration, out string) (inferredGroupResult, error) {
	group := res.group
	line, failed := goBuildFailure(out)
	if group.noModule && failed && wholeSuiteOutcome(res.after) {
		reason := "no go.mod found for this Go test"
		if line != "" {
			reason += ": " + line
		}
		for _, file := range group.files {
			res.rep.Uncollected = append(res.rep.Uncollected, Uncollected{File: file, Reason: reason})
		}
		return res, nil
	}
	witnessSuite := scopedGoSuite(root, group.suite, group.files)
	if !wholeSuiteOutcome(res.after) {
		if err := judgeReport(&res.rep, root, head, witnessSuite, runner, declaredWrapper(group.suite, runner), group.files, res.before, res.after, out, timeout); err != nil {
			return res, err
		}
		res.judged = true
		return res, nil
	}
	if len(res.rep.NewCode) == 0 {
		packages, err := witness(root, witnessSuite, runner, group.files, timeout, out)
		if err != nil {
			return res, err
		}
		res.rep.NewCode = packages
	}
	if len(res.rep.NewCode) > 0 {
		res.judged = true
		return res, nil
	}
	if len(res.rep.Uncollected) > 0 {
		return res, nil
	}
	if failed && line != "" {
		for _, file := range group.files {
			res.rep.Uncollected = append(res.rep.Uncollected, Uncollected{File: file, Reason: line})
		}
	}
	if allHoldNoTests(root, group.suite, out, group.files) {
		return res, nil
	}
	err := suiteCause(unjudgeable(group.suite, out, res.rep.Uncollected), true, group.suite, out)
	return res, withUsedEnvironmentError(err, group.fallbackEnv)
}

// goBuildFailure returns the first compiler diagnostic from a go test -json report and whether the build failed.
func goBuildFailure(out string) (string, bool) {
	line := ""
	failed := false
	for _, raw := range strings.Split(out, "\n") {
		var ev struct {
			Action string
			Output string
		}
		if json.Unmarshal([]byte(raw), &ev) != nil {
			continue
		}
		switch ev.Action {
		case "build-output":
			for _, text := range strings.Split(ev.Output, "\n") {
				text = strings.TrimSpace(text)
				if text == "" || strings.HasPrefix(text, "#") {
					continue
				}
				if line == "" {
					line = goDiagnosticMessage(text)
				}
			}
		case "build-fail":
			failed = true
		}
	}
	return line, failed || line != ""
}

func goDiagnosticMessage(text string) string {
	idx := strings.Index(text, ".go:")
	if idx < 0 {
		return text
	}
	rest := text[idx+len(".go:"):]
	for rest != "" && (rest[0] == ':' || rest[0] >= '0' && rest[0] <= '9') {
		rest = rest[1:]
	}
	rest = strings.TrimSpace(rest)
	if rest != "" {
		return rest
	}
	return text
}

func wholeSuiteOutcome(after map[string]bool) bool {
	_, whole := after["suite"]
	return len(after) == 0 || (len(after) == 1 && whole)
}

func (st *inferredState) finish(groups []redCheckGroup) (RedCheckReport, map[string]bool, map[string]bool, string, error) {
	if len(st.suites) == 0 {
		st.rep.Uncollected = st.uncollected
		if len(st.unjudged) > 0 && len(st.unjudged)+st.helpers == len(st.testFiles) {
			st.rep.NothingRan = true
			return st.rep, st.before, st.after, st.out, nil
		}
		if st.allTestsSkipped(len(groups)) {
			return st.rep, st.before, st.after, st.out, allSkippedError(st.skipStats, st.testFiles)
		}
		return st.rep, st.before, st.after, st.out, st.unjudgedInferredError(groups)
	}
	st.rep.Suite = strings.Join(st.suites, "; ")
	st.rep.Uncollected = st.uncollected
	st.rep.Red = uniqueSorted(st.red)
	st.rep.PinsNothing = uniqueSorted(st.pins)
	st.rep.NewCode = uniqueSorted(st.newCode)
	return st.rep, st.before, st.after, st.out, nil
}

func (st *inferredState) unjudgedInferredError(groups []redCheckGroup) error {
	err := unjudgeable("inferred suite", "", st.uncollected)
	if len(groups) != 1 {
		return err
	}
	group := groups[0]
	err = suiteCause(unjudgeable(group.suite, st.out, st.uncollected), true, group.suite, st.out)
	return withUsedEnvironmentError(err, group.fallbackEnv)
}

func (r inferredGroupResult) repOrDefault(rep RedCheckReport) RedCheckReport {
	if len(r.rep.TestFiles) > 0 || r.rep.Suite != "" {
		return r.rep
	}
	return rep
}

func withUsedEnvironmentEntries(entries []Uncollected, used string) []Uncollected {
	if used == "" {
		return entries
	}
	out := make([]Uncollected, len(entries))
	for i, entry := range entries {
		entry.Reason = withUsedEnvironment(entry.Reason, used)
		out[i] = entry
	}
	return out
}

func foreignImportNoOutcome(head, leaked string) error {
	return NoOutcome(fmt.Sprintf("the judged tree at %s would import %s, which is outside it: "+
		"the interpreter that runs the suite reads another checkout's packages, so its report cannot settle a "+
		"change in this tree", head, leaked))
}
