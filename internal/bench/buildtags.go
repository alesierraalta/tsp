package bench

import (
	"bufio"
	"fmt"
	"go/build"
	"go/build/constraint"
	"io"
	"math/bits"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// platformTags are the constraint words -tags must not set: the toolchain decides them from GOOS, GOARCH, cgo
// and its own flags.
var platformTags = map[string]bool{}

func init() {
	for _, tag := range strings.Fields("aix android darwin dragonfly freebsd hurd illumos ios js linux netbsd openbsd plan9 solaris wasip1 windows zos " +
		"386 amd64 amd64p32 arm arm64 arm64be armbe loong64 mips mips64 mips64le mips64p32 mips64p32le mipsle ppc ppc64 ppc64le riscv riscv64 s390 s390x sparc sparc64 wasm " +
		"unix cgo gc gccgo race msan asan") {
		platformTags[tag] = true
	}
}

func platformTag(tag string) bool {
	arch, _, feature := strings.Cut(tag, ".")
	return platformTags[tag] || strings.HasPrefix(tag, "go1.") || strings.HasPrefix(tag, "goexperiment.") || feature && platformTags[arch]
}

type leftOutFile struct {
	name, line string
	expr       constraint.Expr
}

func readConstraint(root, file string) (left leftOutFile) {
	left.name = file
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return left
	}
	defer func() { _ = f.Close() }()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		line := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(line, "package ") {
			break
		}
		if constraint.IsGoBuild(line) {
			if expr, err := constraint.Parse(line); err == nil {
				left.line, left.expr = line, expr
			}
		}
	}
	return left
}

func exprTags(expr constraint.Expr) []string {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		return []string{e.Tag}
	case *constraint.NotExpr:
		return exprTags(e.X)
	case *constraint.AndExpr:
		return append(exprTags(e.X), exprTags(e.Y)...)
	case *constraint.OrExpr:
		return append(exprTags(e.X), exprTags(e.Y)...)
	}
	return nil
}

func compiledWith(root, file string, tags []string) bool {
	ctx := build.Default
	ctx.BuildTags = tags
	ok, err := ctx.MatchFile(filepath.Join(root, filepath.FromSlash(path.Dir(file))), path.Base(file))
	return err == nil && ok
}

// nameExcluded reports whether the file name's GOOS or GOARCH suffix leaves it out, whatever it holds.
func nameExcluded(file string) bool {
	ctx := build.Default
	ctx.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("package p\n")), nil }
	ok, err := ctx.MatchFile(".", path.Base(file))
	return err == nil && !ok
}

// tagsThatCompile is the smallest set of custom tags that, added to have, compiles the most of the files.
func tagsThatCompile(root string, files []leftOutFile, have []string) (added, compiled []string) {
	var candidates []string
	for _, f := range files {
		for _, tag := range exprTags(f.expr) {
			if !platformTag(tag) && !slices.Contains(have, tag) {
				candidates = append(candidates, tag)
			}
		}
	}
	candidates = uniqueSorted(candidates)
	for mask := 1; mask < 1<<len(candidates); mask++ {
		var set, ok []string
		for i, tag := range candidates {
			if mask&(1<<i) != 0 {
				set = append(set, tag)
			}
		}
		for _, f := range files {
			if compiledWith(root, f.name, append(slices.Clone(have), set...)) {
				ok = append(ok, f.name)
			}
		}
		if len(ok) > len(compiled) || len(ok) == len(compiled) && len(ok) > 0 && bits.OnesCount(uint(mask)) < len(added) {
			added, compiled = set, ok
		}
	}
	return added, compiled
}

var tagsFlagRe = regexp.MustCompile(`(\s)--?(?:test\.)?tags(?:=|\s+)(?:"[^"]*"|'[^']*'|\S+)`)
var goTestRe = regexp.MustCompile(`^\s*go\s+test`)

// taggedSuite is the suite with its -tags replaced by tags; an inferred one keeps only its packages.
func taggedSuite(suite string, inferred bool, tags []string) string {
	flag := "-tags=" + strings.Join(tags, ",")
	if inferred {
		pkgs := strings.TrimPrefix(suite, "go test -count=1 ")
		if pkgs == "." {
			pkgs = "./..."
		}
		return "go test " + flag + " " + pkgs
	}
	if tagsFlagRe.MatchString(suite) {
		return tagsFlagRe.ReplaceAllString(suite, "${1}"+flag)
	}
	return goTestRe.ReplaceAllString(suite, "go test "+flag)
}

// holdsNoGoTest reports whether a changed file is one nobody would expect to run: not a test, or a Go helper.
func holdsNoGoTest(root, file string) bool {
	if !isTestFileIn(root, file) {
		return true
	}
	if !strings.HasSuffix(file, "_test.go") {
		return false
	}
	d := readGoDecls(root, file)
	return d.parsed && d.declares && len(d.tests) == 0 && len(d.suiteMethods) == 0 && !d.benchmarks && !d.lookalike
}

// hiddenTestsHint says which build constraint hid every changed test from the suite, and the command that
// compiles them; "" when something else is why nothing was judged. It runs nothing.
func hiddenTestsHint(root, suite string, testFiles []string) string {
	inferred := suite == ""
	if inferred {
		var goFiles []string
		for _, f := range testFiles {
			if strings.HasSuffix(f, "_test.go") {
				goFiles = append(goFiles, f)
			}
		}
		groups, _ := goRedCheckGroups(root, goFiles)
		if len(groups) != 1 {
			return ""
		}
		suite = groups[0].suite
	}
	names := uncompiledGoTestFiles(root, testFiles, suite)
	if len(names) == 0 {
		return ""
	}
	for _, f := range testFiles {
		if !slices.Contains(names, filepath.ToSlash(f)) && !holdsNoGoTest(root, f) {
			return ""
		}
	}
	argv, _, err := perTestCommand(suite)
	if err != nil {
		return ""
	}
	have := goBuildTags(argv)
	files := make([]leftOutFile, len(names))
	for i, name := range names {
		if base := path.Base(name); strings.HasPrefix(base, "_") || strings.HasPrefix(base, ".") {
			return ""
		}
		files[i] = readConstraint(root, name)
	}
	added, fixed := tagsThatCompile(root, files, have)
	var sentences []string
	if len(fixed) > 0 {
		verb, tag, it := "is", "tag", "it"
		if len(fixed) > 1 {
			verb, it = "are", "them"
		}
		if len(added) > 1 {
			tag = "tags"
		}
		tags := slices.DeleteFunc(slices.Concat(have, added), func(t string) bool { return t == "race" })
		sentences = append(sentences, fmt.Sprintf("%s %s behind the build %s %s, so %q does not compile %s: run tsp findings record --suite %q",
			strings.Join(fixed, " and "), verb, tag, strings.Join(added, ", "), suite, it, taggedSuite(suite, inferred, tags)))
	}
	for _, f := range files {
		if slices.Contains(fixed, f.name) {
			continue
		}
		cause := "its " + f.line + " line"
		switch {
		case nameExcluded(f.name):
			cause = "its GOOS or GOARCH file name suffix"
		case f.expr == nil:
			return ""
		case slices.ContainsFunc(exprTags(f.expr), platformTag):
			cause = "its GOOS, GOARCH or cgo constraint (" + f.line + ")"
		}
		sentences = append(sentences, fmt.Sprintf("%s is left out by %s, so %q does not compile it: no build tag changes that", f.name, cause, suite))
	}
	return strings.Join(sentences, ". ")
}

// LeftOutByBuild names the changed Go test files the suite's build context does not compile, and why.
func LeftOutByBuild(root string, testFiles []string, suite string) []Uncollected {
	var out []Uncollected
	for _, name := range uncompiledGoTestFiles(root, testFiles, suite) {
		reason := excludedReason + ": " + readConstraint(root, name).line
		if nameExcluded(name) {
			reason = excludedReason + ": the file name's GOOS or GOARCH suffix"
		}
		out = append(out, Uncollected{File: name, Reason: reason})
	}
	return out
}
