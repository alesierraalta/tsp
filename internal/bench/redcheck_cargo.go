package bench

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	rustTargetRe = regexp.MustCompile(`(^|/)tests/([^/]+\.rs|[^/]+/main\.rs)$`)
	rustCallRe   = regexp.MustCompile(`(?m)^(?:\w+::)*\w+!\s*[({\[]`)
	cargoRerunRe = regexp.MustCompile("to rerun pass `?-p ([\\w-]+)")
	cargoNameRe  = regexp.MustCompile(`(?m)^\[package\][^\[]*?^name\s*=\s*"([^"]+)"`)
)

// cargoSection is what Cargo's output says one test binary did: it heads each with its file, relative to the
// package, then "running N tests". pkg is the package's directory, or "?" when the output does not tell.
type cargoSection struct {
	target, pkg, count, rerun string
	names                     []string
	ran, ignored              int
}

// cargoDir is the directory of the package a file belongs to.
func cargoDir(root, file string) string {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if fileExists(filepath.Join(root, dir, "Cargo.toml")) || dir == "." || dir == "/" {
			return dir
		}
	}
}

func cargoRel(dir, file string) string { return strings.TrimPrefix(file, dir+"/") }

// cargoSections reads the run's binaries and settles which package each is; --quiet hides the headings.
func cargoSections(root, out string) (sections []cargoSection) {
	current := -1
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if m := cargoRerunRe.FindStringSubmatch(line); m != nil && current >= 0 {
			sections[current].rerun = m[1]
		}
		switch {
		case len(fields) > 1 && (fields[0] == "Running" || fields[0] == "Doc-tests"):
			sections = append(sections, cargoSection{target: fields[1]})
			current = len(sections) - 1
		case current < 0:
		case len(fields) > 2 && fields[0] == "running":
			sections[current].count = fields[1]
		default:
			outcome, _, _ := strings.Cut(strings.TrimSpace(line), ", ")
			m := cargoLine.FindStringSubmatch(outcome)
			if m == nil {
				continue
			}
			sections[current].names = append(sections[current].names, m[1])
			if m[2] == "ignored" {
				sections[current].ignored++
			} else {
				sections[current].ran++
			}
		}
	}
	if len(sections) == 0 {
		return nil
	}
	known := gitKnownFiles(root)
	for i := range sections {
		sections[i].pkg = cargoOwner(root, known, sections[i])
	}
	return sections
}

// cargoOwner tells which package's target a section is, among those with a file at that path: the one Cargo names
// for a rerun, or the only one whose file declares every test the section ran.
func cargoOwner(root string, known map[string]bool, section cargoSection) string {
	var dirs []string
	for file := range known {
		if file == section.target || strings.HasSuffix(file, "/"+section.target) {
			if dir := cargoDir(root, file); cargoRel(dir, file) == section.target {
				dirs = append(dirs, dir)
			}
		}
	}
	slices.Sort(dirs)
	if len(dirs) < 2 {
		return strings.Join(dirs, "")
	}
	for _, dir := range dirs {
		data, _ := os.ReadFile(filepath.Join(root, dir, "Cargo.toml"))
		if m := cargoNameRe.FindSubmatch(data); m != nil && string(m[1]) == section.rerun {
			return dir
		}
	}
	var declaring []string
	for _, dir := range dirs {
		file := path.Join(dir, section.target)
		if len(section.names) > 0 && !slices.ContainsFunc(section.names, func(name string) bool { return !declaresTest(root, file, name) }) {
			declaring = append(declaring, dir)
		}
	}
	if len(declaring) == 1 {
		return declaring[0]
	}
	return "?"
}

// cargoFileSections are the sections that are certainly file's.
func cargoFileSections(root string, sections []cargoSection, file string) (own []cargoSection) {
	dir := cargoDir(root, file)
	for _, s := range sections {
		if s.target == cargoRel(dir, file) && (s.pkg == dir || s.pkg == "") {
			own = append(own, s)
		}
	}
	return own
}

func (run fileRun) cargoReason(file string) string {
	body, err := os.ReadFile(filepath.Join(run.root, file))
	if err != nil {
		return ""
	}
	sections := cargoSections(run.root, run.out)
	rel := cargoRel(cargoDir(run.root, file), file)
	var found, ran, ignored int
	zero := false
	for _, s := range cargoFileSections(run.root, sections, file) {
		found, ran, ignored = found+1, ran+s.ran, ignored+s.ignored
		zero = zero || s.count == "0"
		if s.count != "" && s.count != "0" && s.ran == 0 && s.ignored == 0 {
			return ""
		}
	}
	switch {
	case ran > 0:
		return ""
	case ignored > 0:
		return fmt.Sprintf("all %d tests skipped: #[ignore]", ignored)
	}
	declares, macro := rustTestRe.Match(body), rustCallRe.Match(body)
	switch {
	case !declares && !macro && !rustLookalikeRe.Match(body) && rustSharedRe.Match(body):
		return helperFile
	case len(strings.TrimSpace(string(body))) == 0:
		return noTestsReason
	case found == 0 && slices.ContainsFunc(sections, func(s cargoSection) bool { return s.pkg == "?" && s.target == rel }):
		return cargoUnclearReason
	case found == 0 && len(sections) > 0 && rustTargetRe.MatchString(file):
		if strings.Contains(run.out, "error: test failed") {
			return cargoNotRunReason
		}
		return cargoLeftOutReason
	case !declares && !macro:
		return noTestsReason
	case zero:
		return cargoSkippedReason
	case !declares:
		return noOutcomeReason
	}
	return ""
}
