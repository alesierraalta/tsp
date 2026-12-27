package bench

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	jsSource    = regexp.MustCompile(`\.[cm]?[jt]sx?$`)
	jsJestKey   = regexp.MustCompile(`\btest(?:Match|Regex)\b`)
	jsVitestKey = regexp.MustCompile(`(?s)\btest\s*:\s*\{.*\binclude\b`)
)

// customPatternFiles names the changed files a configured pattern may make tests of and their name does not:
// none of them is judged, so naming them keeps them from passing for no change at all.
func customPatternFiles(root, base string) (named []Uncollected) {
	_ = filepath.WalkDir(root, func(full string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, full)
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if entry.Name() == "node_modules" || staysOutOf(full, rel) {
				return filepath.SkipDir
			}
			return nil
		}
		python := strings.HasSuffix(rel, ".py")
		if !python && !jsSource.MatchString(rel) || isTestFileIn(root, rel) {
			return nil
		}
		var reason string
		if python {
			reason = pythonPatternReason(root, rel)
		} else {
			reason = jsPatternReason(root, rel)
		}
		if reason == "" {
			return nil
		}
		body, err := os.ReadFile(full)
		if old, oldErr := os.ReadFile(filepath.Join(base, rel)); err != nil || oldErr == nil && bytes.Equal(old, body) {
			return nil
		}
		// A JavaScript pattern is not matched against the name, so only a file that holds tests is named.
		if !python && !jsTests.Match(jsComment.ReplaceAll(body, nil)) {
			return nil
		}
		named = append(named, Uncollected{File: rel, Reason: reason})
		return nil
	})
	return named
}

// pythonPatternReason asks the nearest python_files above rel whether it names it.
func pythonPatternReason(root, rel string) string {
	for dir := path.Dir(rel); ; dir = path.Dir(dir) {
		if patterns, present := pytestPythonFiles(filepath.Join(root, dir)); present {
			specific := slices.DeleteFunc(patterns, func(p string) bool { return p == "*" || p == "*.py" })
			if !matchesAny(specific, path.Base(rel)) {
				return ""
			}
			return "not judged: only a custom python_files pattern, set under " + dir + ", selects it"
		}
		if dir == "." {
			return ""
		}
	}
}

// jsPatternReason names the nearest jest or vitest configuration above rel that sets its own test pattern.
func jsPatternReason(root, rel string) string {
	for dir := path.Dir(rel); ; dir = path.Dir(dir) {
		configs, _ := os.ReadDir(filepath.Join(root, dir))
		for _, config := range configs {
			name := config.Name()
			key := jsJestKey
			switch {
			case strings.HasPrefix(name, "vite.config.") || strings.HasPrefix(name, "vitest.config."):
				key = jsVitestKey
			case name != "package.json" && !strings.HasPrefix(name, "jest.config."):
				continue
			}
			if data, err := os.ReadFile(filepath.Join(root, dir, name)); err == nil && key.Match(data) {
				return "not judged: it holds tests, and the custom test pattern in " + path.Join(dir, name) + " was not read"
			}
		}
		if dir == "." {
			return ""
		}
	}
}
