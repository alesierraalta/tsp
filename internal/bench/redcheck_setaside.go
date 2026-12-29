package bench

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// maxSetAsideRebuilds bounds the extra runs on the base tree. With the change's own run before them and the
// control after them, a red check runs its suite at most five more times, however many packages failed.
const maxSetAsideRebuilds = 3

var goCompilerLine = regexp.MustCompile(`^(?:vet: )?(\S+_test\.go):\d+(?::\d+)?: (.+)$`)

// setAsideUnbuildable judges the Go packages the base cannot build because of some changed test files: it
// leaves out the files the compiler names and runs the rest. A package is judged that way only when the change
// itself builds and passes it, the rest builds on the base and passes on the change without those files, and
// none of them sets up how the others run. Every other package keeps the outcomes and output it had. The old
// version of an adapted file is left out too: a helper it kept could make the rest assert what the change does not.
func setAsideUnbuildable(head, root string, stageFiles, testFiles []string, suite, run, runner string, timeout time.Duration, inferred bool, before, after map[string]bool, out string) (map[string]bool, string, []Uncollected, error) {
	argv, _, err := perTestCommandMode(run, runner, inferred)
	if err != nil || len(argv) < 2 || argv[0] != "go" || argv[1] != "test" || goFileListMode(argv) ||
		declaredWrapper(suite, runner) || len(goFailedPackages(out)) == 0 {
		return after, out, nil, nil
	}
	named := compilerNamed(out, testFiles)
	if len(named) == 0 {
		return after, out, nil, nil
	}
	clean, err := witness(root, run, runner, testFiles, timeout, out)
	if err != nil {
		return after, out, nil, err
	}
	open := map[string]bool{}
	for _, dir := range clean {
		open[dir] = true
	}

	removed := map[string]string{}
	widen := testFiles
	if !inferred {
		widen = withoutGoTests(testFiles)
	}
	runWithout := func(fixture, ws string, files []string) (map[string]bool, string, error) {
		dir, err := stage(fixture, "", ws, files)
		if err != nil {
			return nil, "", err
		}
		defer os.RemoveAll(dir)
		for file := range removed {
			if err := os.Remove(filepath.Join(dir, filepath.FromSlash(file))); err != nil && !os.IsNotExist(err) {
				return nil, "", err
			}
		}
		outcomes, _, text, err := perTestWithRunnerMode(dir, run, runner, timeout, inferred, widen...)
		return outcomes, text, shadowedTreeCause(err, "base")
	}
	var rebuilt map[string]bool
	var rebuiltOut string
	for range maxSetAsideRebuilds {
		added := false
		for file, line := range named {
			dir := path.Dir(file)
			if _, done := removed[file]; done || !open[dir] {
				continue
			}
			if setsUpTests(filepath.Join(root, file)) || setsUpTests(filepath.Join(head, file)) {
				open[dir] = false
				continue
			}
			removed[file], added = line, true
		}
		if !added {
			break
		}
		if rebuilt, rebuiltOut, err = runWithout(head, root, stageFiles); err != nil {
			return after, out, nil, err
		}
		named = compilerNamed(rebuiltOut, testFiles)
	}

	// judged maps each package that now builds to one of its test files.
	judged := map[string]string{}
	failed := goFailedPackages(rebuiltOut)
	for file := range removed {
		dir := path.Dir(file)
		if !open[dir] || goPackageFailed(root, file, failed) {
			continue
		}
		rest := slices.DeleteFunc(slices.Clone(testFiles), func(f string) bool {
			_, gone := removed[f]
			return gone || path.Dir(f) != dir
		})
		prefix := goPackagePath(root, file) + "."
		if slices.ContainsFunc(goTestNames(root, rest), func(name string) bool {
			_, old := before[prefix+name]
			_, ran := rebuilt[prefix+name]
			return ran && !old
		}) {
			judged[dir] = file
		}
	}
	if len(judged) == 0 {
		return after, out, nil, nil
	}
	control, _, err := runWithout(root, "", nil)
	if err != nil {
		return after, out, nil, err
	}

	merged := maps.Clone(after)
	var aside []Uncollected
	var accepted []string
	for dir, file := range judged {
		if ran, passed := goPackageOutcomes(root, file, control); !ran || !passed {
			continue
		}
		accepted = append(accepted, file)
		delete(merged, "suite")
		prefix := goPackagePath(root, file) + "."
		for name, passed := range rebuilt {
			test, ok := strings.CutPrefix(name, prefix)
			if test, _, _ = strings.Cut(test, "/"); ok && !strings.Contains(test, ".") {
				merged[name] = passed
			}
		}
		for gone, line := range removed {
			if path.Dir(gone) == dir {
				aside = append(aside, Uncollected{File: gone, Reason: "set aside, it does not build on the unmodified code: " + line})
			}
		}
	}
	slices.SortFunc(aside, func(a, b Uncollected) int { return strings.Compare(a.File, b.File) })
	return merged, withoutBuildFailures(root, accepted, out), aside, nil
}

// compilerNamed maps each changed test file the compiler names to its first line about it.
func compilerNamed(out string, testFiles []string) map[string]string {
	named := map[string]string{}
	for _, line := range outputLines(out) {
		m := goCompilerLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		file := path.Clean(filepath.ToSlash(m[1]))
		if _, seen := named[file]; !seen && slices.Contains(testFiles, file) {
			named[file] = m[2]
		}
	}
	return named
}

// outputLines splits go test output, reading the text out of each -json event.
func outputLines(out string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		var ev struct{ Output string }
		if json.Unmarshal([]byte(line), &ev) == nil {
			line = ev.Output
		}
		lines = append(lines, strings.TrimRight(line, "\r\n"))
	}
	return lines
}

// setsUpTests reports whether a test file changes how the tests beside it run. A file that cannot be parsed
// counts as one that does; a file the tree does not hold does not.
func setsUpTests(file string) bool {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		return !os.IsNotExist(err)
	}
	return slices.ContainsFunc(parsed.Decls, func(decl ast.Decl) bool {
		fn, ok := decl.(*ast.FuncDecl)
		return ok && fn.Recv == nil && (fn.Name.Name == "init" || fn.Name.Name == "TestMain")
	})
}

// withoutBuildFailures drops the failure lines of the packages that were judged after all, so none of them is
// called new code too.
func withoutBuildFailures(root string, judged []string, out string) string {
	lines := strings.Split(out, "\n")
	return strings.Join(slices.DeleteFunc(lines, func(line string) bool {
		failed := goFailedPackages(line)
		return slices.ContainsFunc(judged, func(file string) bool { return goPackageFailed(root, file, failed) })
	}), "\n")
}
