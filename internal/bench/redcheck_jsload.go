package bench

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const addedByChange = ", which this change adds: there is no old behaviour to compare"

// stageMark stands for the directory a run was staged in, which differs on every run.
const stageMark = "<stage>/"

var (
	stagePathRe = regexp.MustCompile(`(?:file://)?/[^\s'"():]*?/(?:tpp-catch-|tsp-redcheck-)\d+/`)
	// Each pattern captures the specifier and the importer: vitest and vite, jest, node ESM, node CJS.
	missingModuleRes = []*regexp.Regexp{
		regexp.MustCompile(`Failed to load url (\S+) \(resolved id: [^)]*\) in (.+?)\. Does the file exist\?`),
		regexp.MustCompile(`Failed to resolve import "([^"]+)" from "([^"]+)"`),
		regexp.MustCompile(`Cannot find module '([^']+)' from '([^']+)'`),
		regexp.MustCompile(`Cannot find module '([^']+)' imported from '?([^'\n]+)`),
		regexp.MustCompile(`Cannot find module '([^']+)'\s*\n(?:# )?Require stack:\s*\n(?:# )?- (\S+)`),
	}
	missingExportRe = regexp.MustCompile(`The requested module '([^']+)' does not provide an export named '([^']+)'`)
	sourceLineRe    = regexp.MustCompile(stageMark + `(\S+?):\d+`)
	nodeLoadRe      = regexp.MustCompile(`Cannot find (?:module|package) '|does not provide an export named|ERR_MODULE_NOT_FOUND`)
	noSuiteRe       = regexp.MustCompile(`No test suite found|must contain at least one test`)
	tapOutcomeRe    = regexp.MustCompile(`^(ok|not ok) \d+ - (.*?)(?: # .*)?$`)
)

// loadCause is why a test file did not load on the unmodified code; newCode is set only when the change adds what
// was missing.
type loadCause struct{ reason, newCode string }

// loadCause reads the runner's own words about a JavaScript file that yielded no outcome.
func (run fileRun) loadCause(file string) (loadCause, bool) {
	if !isNodeTestExt(path.Ext(file)) {
		return loadCause{}, false
	}
	message := run.loadMessage(file)
	if message == "" || noSuiteRe.MatchString(message) {
		return loadCause{}, false
	}
	message = stagePathRe.ReplaceAllString(message, stageMark)
	if code := run.addedImport(file, message); code.newCode != "" {
		// node --test keeps such a file red: whether that is a witness is open (#826).
		_, reported := jsReport(run.out)
		return code, reported
	}
	return loadCause{reason: strings.ReplaceAll(firstCauseLine(message), stageMark, "")}, true
}

// loadMessage is jest's or vitest's message for a file with no assertion, or what node printed before failing it.
func (run fileRun) loadMessage(file string) string {
	if report, ok := jsReport(run.out); ok {
		result, _ := run.reported(report, file)
		if result.count > 0 {
			return ""
		}
		return result.message
	}
	if passed, ran := run.after[file]; !ran || passed {
		return ""
	}
	var block []string
	for _, line := range strings.Split(run.out, "\n") {
		if m := tapOutcomeRe.FindStringSubmatch(line); m != nil {
			if m[1] == "not ok" && DecodeTAPName(m[2]) == file {
				message := strings.Join(block, "\n")
				if nodeLoadRe.MatchString(message) {
					return message
				}
				return ""
			}
			block = nil
		} else if rest, ok := strings.CutPrefix(line, "# "); ok && !strings.HasPrefix(rest, "Subtest:") {
			block = append(block, rest)
		}
	}
	return ""
}

// firstCauseLine is the runner's first line that states the cause.
func firstCauseLine(message string) string {
	first := ""
	for _, raw := range strings.Split(message, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "●"):
			continue
		case strings.Contains(line, "Cannot ") || strings.Contains(line, "Error:") || strings.HasPrefix(line, "Failed "):
			return line
		case first == "":
			first = line
		}
	}
	return first
}

// addedImport names the module or export the change adds that the message says is missing. Only a relative import,
// or a path inside the staged tree, is resolved: an alias or a package name is left to the runner's words.
func (run fileRun) addedImport(file, message string) loadCause {
	if m := missingExportRe.FindStringSubmatch(message); m != nil {
		importer := file
		if at := sourceLineRe.FindStringSubmatch(message); at != nil {
			importer = at[1]
		}
		spec := strings.ReplaceAll(m[1], stageMark, "")
		target := run.module(m[1], importer)
		if target != "" && exportsName(filepath.Join(run.root, target), m[2]) && fileExists(filepath.Join(run.head, target)) && !exportsName(filepath.Join(run.head, target), m[2]) {
			return loadCause{"imports " + m[2] + " from " + spec + addedByChange, m[2]}
		}
		return loadCause{}
	}
	for _, re := range missingModuleRes {
		m := re.FindStringSubmatch(message)
		if m == nil {
			continue
		}
		spec := strings.ReplaceAll(m[1], stageMark, "")
		if target := run.module(m[1], strings.TrimSpace(m[2])); target != "" && !fileExists(filepath.Join(run.head, target)) {
			return loadCause{"imports " + spec + addedByChange, spec}
		}
		return loadCause{}
	}
	return loadCause{}
}

var moduleExts = []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".json"}

// module is the working-tree file an import names, or "" when that is not certain. A module the base tree also
// resolves is returned as it is there, so the caller can tell it from a new one.
func (run fileRun) module(spec, importer string) string {
	importer = strings.TrimPrefix(importer, stageMark)
	if !fileExists(filepath.Join(run.root, importer)) {
		if file := run.fileEndingIn(importer); file != "" {
			importer = file
		} else {
			return ""
		}
	}
	target, ok := strings.CutPrefix(spec, stageMark)
	if !ok {
		if spec != "." && spec != ".." && !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
			return ""
		}
		target = path.Join(path.Dir(importer), spec)
	}
	if target == ".." || strings.HasPrefix(target, "../") {
		return ""
	}
	candidates := []string{target}
	for _, ext := range moduleExts {
		candidates = append(candidates, target+ext, path.Join(target, "index"+ext))
	}
	if ext := path.Ext(target); slices.Contains([]string{".js", ".jsx", ".mjs", ".cjs"}, ext) {
		stem := strings.TrimSuffix(target, ext)
		candidates = append(candidates, stem+".ts", stem+".tsx", stem+".mts", stem+".cts")
	}
	for _, c := range candidates {
		if fileExists(filepath.Join(run.head, c)) {
			return c
		}
	}
	for _, c := range candidates {
		if fileExists(filepath.Join(run.root, c)) {
			if _, ignored := splitIgnored(run.root, []string{c}); len(ignored) > 0 {
				return ""
			}
			return c
		}
	}
	return ""
}

// fileEndingIn is the one changed test file a runner's shortened path names.
func (run fileRun) fileEndingIn(name string) string {
	found := ""
	for _, file := range run.files {
		if strings.HasSuffix(file, "/"+name) {
			if found != "" {
				return ""
			}
			found = file
		}
	}
	return found
}

func exportsName(file, name string) bool {
	body, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	if name == "default" {
		return regexp.MustCompile(`export\s+default\b|\bas\s+default\b`).Match(body)
	}
	q := regexp.QuoteMeta(name)
	return regexp.MustCompile(`export\s+(?:declare\s+)?(?:async\s+)?(?:function\s*\*?|class|const|let|var)\s*` + q + `\b|export\s*\{[^}]*\b` + q + `\b[^}]*\}|\bexports\.` + q + `\b`).Match(body)
}

// failedToLoad reports whether the runner's words and the sources together explain a run with no outcome at all.
func (run fileRun) failedToLoad() bool {
	loads := false
	for _, file := range run.files {
		if _, ok := run.loadCause(file); ok {
			loads = true
		} else if !allHoldNoTests(run.root, run.suite, run.out, []string{file}) {
			return false
		}
	}
	return loads
}
