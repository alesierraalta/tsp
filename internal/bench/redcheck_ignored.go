package bench

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// judgeBesideIgnored judges the tracked tests with the ignored files where they lie, as they may hold what those
// tests need, and keeps out every outcome that is certainly an ignored file's. Only when that run cannot judge them
// all is it repeated without the ignored files, one of which may be what does not build.
func judgeBesideIgnored(rep RedCheckReport, head, root string, files, covered, ignored []string, suite, runner string, timeout time.Duration) (RedCheckReport, map[string]bool, map[string]bool, string, error) {
	with, before, after, out, err := judgeFiles(rep, head, root, files, covered, suite, runner, timeout)
	if len(ignored) == 0 {
		return with, before, after, out, err
	}
	keepTracked(&with, root, out, covered, ignored)
	unsettled := len(with.Uncollected) + len(with.NewCode)
	shared := sharedNames(with, root, out, covered, ignored)
	if err == nil && unsettled == 0 && len(shared) == 0 {
		return with, before, after, out, nil
	}
	alone, b, a, o, aloneErr := judgeFiles(rep, head, root, without(files, ignored), covered, suite, runner, timeout)
	if aloneErr != nil {
		settleShared(&with, RedCheckReport{}, root, out, covered, ignored, shared)
		return with, before, after, out, err
	}
	better := len(alone.NewCode) < len(with.NewCode) || len(alone.NewCode) == len(with.NewCode) && len(alone.Uncollected) < len(with.Uncollected)
	if err != nil || better {
		return alone, b, a, o, nil
	}
	settleShared(&with, alone, root, out, covered, ignored, shared)
	return with, before, after, out, nil
}

// sharedNames are the judged names an ignored file may hold too: runners merge two tests of one name into one
// outcome, so that outcome does not say whose it is.
func sharedNames(rep RedCheckReport, root, out string, covered, ignored []string) []string {
	return slices.DeleteFunc(slices.Concat(rep.Red, rep.PinsNothing), func(name string) bool {
		return len(claimants(root, out, covered, ignored, name)) == 0
	})
}

// claimants are the ignored files that may hold a test of that name. A name built at run time is only guessed at
// where the runner names no file for it.
func claimants(root, out string, covered, ignored []string, name string) []string {
	owners := attributedTo(root, out, slices.Concat(covered, ignored), name)
	return slices.DeleteFunc(slices.Clone(ignored), func(file string) bool {
		return !slices.Contains(owners, file) && !declaresTest(root, file, name) && (len(owners) > 0 || !buildsNames(root, file, name))
	})
}

// settleShared gives each shared name the verdict it has without the ignored files, and none when that run has none.
func settleShared(rep *RedCheckReport, alone RedCheckReport, root, out string, covered, ignored, shared []string) {
	for _, name := range shared {
		is := func(n string) bool { return n == name }
		rep.Red, rep.PinsNothing = slices.DeleteFunc(rep.Red, is), slices.DeleteFunc(rep.PinsNothing, is)
		switch {
		case slices.Contains(alone.Red, name):
			rep.Red = uniqueSorted(append(rep.Red, name))
		case slices.Contains(alone.PinsNothing, name):
			rep.PinsNothing = uniqueSorted(append(rep.PinsNothing, name))
		default:
			file := covered[0]
			if i := slices.IndexFunc(covered, func(f string) bool { return declaresTest(root, f, name) }); i >= 0 {
				file = covered[i]
			}
			rep.Uncollected = append(rep.Uncollected, Uncollected{File: file, Reason: "`" + name + "` may also be a test of " +
				strings.Join(claimants(root, out, covered, ignored, name), ", ") + ", ignored by git, and the run cannot tell them apart"})
		}
	}
}

// keepTracked takes out of a report what belongs to the ignored files.
func keepTracked(rep *RedCheckReport, root, out string, covered, ignored []string) {
	theirs := func(name string) bool { return ignoredOutcome(root, out, covered, ignored, name) }
	rep.Red, rep.PinsNothing = slices.DeleteFunc(rep.Red, theirs), slices.DeleteFunc(rep.PinsNothing, theirs)
	var dropped []Uncollected
	rep.Uncollected = slices.DeleteFunc(rep.Uncollected, func(u Uncollected) bool {
		is := slices.ContainsFunc(ignored, func(file string) bool { return sameFilePath(file, u.File) }) && !slices.Contains(covered, u.File)
		if is {
			dropped = append(dropped, u)
		}
		return is
	})
	if len(dropped) > 0 {
		added := pythonNewCode(root, rep.Uncollected)
		for _, name := range pythonNewCode(root, dropped) {
			if !slices.Contains(added, name) {
				rep.NewCode = slices.DeleteFunc(rep.NewCode, func(n string) bool { return n == name })
			}
		}
	}
}

// ignoredOutcome reports whether an outcome belongs to an ignored file, for every runner. It does when the runner
// attributes it there or an ignored file declares it and no tracked one does. An outcome nothing declares is theirs
// only when an ignored file could have built its name at run time and no tracked one could.
func ignoredOutcome(root, out string, covered, ignored []string, name string) bool {
	if file, _, ok := strings.Cut(name, "::"); ok && strings.HasSuffix(file, ".py") {
		return !slices.Contains(covered, file) && slices.ContainsFunc(ignored, func(f string) bool { return sameFilePath(f, file) })
	}
	if files := attributedTo(root, out, slices.Concat(covered, ignored), name); len(files) > 0 {
		return !slices.ContainsFunc(files, func(f string) bool { return slices.Contains(covered, f) })
	}
	any := func(files []string, holds func(root, file, name string) bool) bool {
		return slices.ContainsFunc(files, func(f string) bool { return holds(root, f, name) })
	}
	switch {
	case any(covered, declaresTest):
		return false
	case any(ignored, declaresTest):
		return true
	}
	return any(ignored, buildsNames) && !any(covered, buildsNames)
}

// attributedTo is the files the runner itself says an outcome came from: jest's report, or Cargo's headings.
func attributedTo(root, out string, files []string, name string) (owners []string) {
	if report, ok := jsReport(out); ok {
		run := fileRun{files: files}
		for _, file := range files {
			if result, _ := run.reported(report, file); slices.Contains(result.names, name) {
				owners = append(owners, file)
			}
		}
		return owners
	}
	sections := cargoSections(root, out)
	for _, file := range files {
		if strings.HasSuffix(file, ".rs") && slices.ContainsFunc(cargoFileSections(root, sections, file), func(s cargoSection) bool { return slices.Contains(s.names, name) }) {
			owners = append(owners, file)
		}
	}
	return owners
}

var (
	// jsTestTitle captures a title written out whole, whichever quote holds it; a template that interpolates is not one.
	jsTestTitle = regexp.MustCompile("(?:^|[^.\\w$])(?:it|test|describe|suite|specify)(?:\\.[\\w$]+)*\\s*\\(\\s*(?:'((?:\\\\.|[^'\\\\\\n])*)'|\"((?:\\\\.|[^\"\\\\\\n])*)\"|`((?:\\\\.|[^`\\\\$]|\\$[^{`])*)`)\\s*[,)]")
	jsBuiltName = regexp.MustCompile("(?:^|[^.\\w$])(?:it|test|describe|suite|specify)(?:\\.[\\w$]+)*\\s*\\(\\s*(?:`[^`]*\\$\\{|['\"][^'\"\\n]*['\"]\\s*\\+|[A-Za-z_$])")
)

// declaresTest reports whether file's source declares the test a report names.
func declaresTest(root, file, name string) bool {
	switch {
	case strings.HasSuffix(file, "_test.go"):
		rest, ok := strings.CutPrefix(name, goPackagePath(root, file)+".")
		if !ok {
			return false
		}
		d := readGoDecls(root, file)
		parts := strings.Split(rest, "/")
		return slices.Contains(d.tests, parts[0]) || slices.ContainsFunc(parts[1:], func(p string) bool { return slices.Contains(d.suiteMethods, p) })
	case strings.HasSuffix(file, ".py"):
		return false
	}
	body, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return false
	}
	if strings.HasSuffix(file, ".rs") {
		last := name[strings.LastIndex(name, ":")+1:]
		return regexp.MustCompile(`#\[[^\]]*test[^\]]*\]\s*(?:#\[[^\]]*\]\s*)*(?:pub\s+)?(?:async\s+)?fn\s+` + regexp.QuoteMeta(last) + `\b`).Match(body)
	}
	// node names a file that did not load after the file itself.
	if sameFilePath(name, file) {
		return true
	}
	var titles []string
	for _, m := range jsTestTitle.FindAllSubmatch(body, -1) {
		titles = append(titles, jsUnescape(string(m[1])+string(m[2])+string(m[3])))
	}
	// node joins nested titles with "/" and jest with a space; either way every part is one whole title.
	return composedOf(name, titles, "/") || composedOf(name, titles, " ")
}

func composedOf(name string, titles []string, separator string) bool {
	return slices.ContainsFunc(titles, func(title string) bool {
		rest, ok := strings.CutPrefix(name, title+separator)
		return name == title || ok && composedOf(rest, titles, separator)
	})
}

// jsUnescape decodes a string literal's escapes; one Go does not know stands for the character itself.
func jsUnescape(literal string) string {
	var decoded strings.Builder
	for literal != "" {
		char, _, rest, err := strconv.UnquoteChar(literal, 0)
		if err != nil {
			if literal[0] == '\\' && len(literal) > 1 {
				literal = literal[1:]
			}
			char, rest = rune(literal[0]), literal[1:]
			if char >= utf8.RuneSelf {
				var size int
				char, size = utf8.DecodeRuneInString(literal)
				rest = literal[size:]
			}
		}
		decoded.WriteRune(char)
		literal = rest
	}
	return decoded.String()
}

// buildsNames reports whether file can make a test whose name its source does not spell out.
func buildsNames(root, file, name string) bool {
	body, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return false
	}
	switch path.Ext(file) {
	case ".py":
		return false
	case ".go":
		return strings.HasPrefix(name, goPackagePath(root, file)+".") && strings.Contains(name, "/") && strings.Contains(string(body), ".Run(")
	case ".rs":
		return rustCallRe.Match(body)
	}
	return jsBuiltName.Match(body)
}
