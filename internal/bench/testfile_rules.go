package bench

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// fixtureDirRe names the folders whose tests belong to an example, not to the repository. Production source
// under fixture or fixtures is already left out (gate.excludedDirs), so the two answers have to agree.
var fixtureDirRe = regexp.MustCompile(`(^|/)(fixtures?|__fixtures__|testdata|__mocks__|__snapshots__)(/|$)`)

var documentDataExts = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true,
	".json": true, ".yaml": true, ".yml": true, ".toml": true,
	".csv": true, ".tsv": true, ".xml": true, ".html": true, ".htm": true,
	".lock": true, ".snap": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true,
	".webp": true, ".ico": true, ".bmp": true, ".tif": true, ".tiff": true,
	".pdf": true, ".zip": true, ".gz": true, ".tar": true, ".log": true,
}

// isTestFile starts from main's path rule and removes the files certainly not tests: documents and data,
// fixture trees, Python helpers pytest does not collect, non-test-like shell scripts and Rust mod.rs.
// Repository-aware callers use isTestFileIn to honour a repository's own pytest python_files.
func isTestFile(rel string) bool {
	rel = filepath.ToSlash(rel)
	if ignoredPathRe.MatchString(rel) || scratchPathRe.MatchString(rel) {
		return false
	}
	if fixtureDirRe.MatchString(rel) || documentDataExts[strings.ToLower(path.Ext(rel))] {
		return false
	}
	if isTestLikeShellPath(rel) {
		return true
	}
	if !testPathRe.MatchString(rel) {
		return false
	}
	return !certainlyNotTest(rel)
}

func isTestLikeShellPath(rel string) bool {
	base := path.Base(rel)
	ext := strings.ToLower(path.Ext(base))
	if ext == ".bats" {
		return true
	}
	if !isShellScriptExt(ext) {
		return false
	}
	return isTestLikeShellName(base, ext)
}

func certainlyNotTest(rel string) bool {
	if fixtureDirRe.MatchString(rel) || documentDataExts[strings.ToLower(path.Ext(rel))] {
		return true
	}
	base := path.Base(rel)
	ext := strings.ToLower(path.Ext(base))
	if isShellScriptExt(ext) && !isTestLikeShellName(base, ext) {
		return true
	}
	if ext == ".rs" && base == "mod.rs" && underTestDir(rel) {
		return true
	}
	return isExcludedPythonFile(rel)
}

func isShellScriptExt(ext string) bool { return ext == ".sh" || ext == ".bash" }

func isNodeTestExt(ext string) bool {
	switch ext {
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".mts", ".cts":
		return true
	}
	return false
}

func isTestLikeShellName(base, ext string) bool {
	if ext == ".bats" {
		return true
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	return strings.HasPrefix(base, "test-") || strings.HasPrefix(base, "test_") ||
		strings.HasSuffix(stem, "-test") || strings.HasSuffix(stem, "_test")
}

func isExcludedPythonFile(rel string) bool {
	base := path.Base(rel)
	return strings.HasSuffix(strings.ToLower(base), ".py") && underTestDir(rel) && !isDefaultPytestFileName(base)
}

func isDefaultPytestFileName(base string) bool {
	return strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py") || strings.HasSuffix(base, "_test.py")
}

// IsTestFile reports whether a repository-relative path is itself a test file.
func IsTestFile(rel string) bool { return isTestFile(rel) }

// IsTestFileIn applies IsTestFile with the repository's pytest python_files setting.
func IsTestFileIn(root, rel string) bool { return isTestFileIn(root, rel) }

// isTestFileIn applies the path rule with the repository's pytest configuration: a Python helper under a
// test directory stays a test when python_files names it, and stays a test when that setting exists in a
// form we do not parse (keeping a real test is safer than dropping it).
func isTestFileIn(root, rel string) bool {
	if isTestFile(rel) || namedByPythonFiles(root, filepath.ToSlash(rel)) || root != "" && namedByJest(root, filepath.ToSlash(rel)) {
		return true
	}
	if root == "" || !isExcludedPythonFile(filepath.ToSlash(rel)) {
		return false
	}
	patterns, present := pytestPythonFiles(root)
	if !present {
		return false
	}
	if len(patterns) == 0 {
		return true
	}
	base := path.Base(filepath.ToSlash(rel))
	for _, pattern := range patterns {
		if ok, _ := path.Match(pattern, base); ok {
			return true
		}
	}
	return false
}

func pytestPythonFiles(root string) ([]string, bool) {
	var patterns []string
	present := false
	for _, name := range []string{"pytest.ini", "pyproject.toml", "setup.cfg", "tox.ini"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		pats, ok := pythonFilesSetting(string(data))
		if ok {
			present = true
			patterns = append(patterns, pats...)
		}
	}
	return patterns, present
}

func pythonFilesSetting(text string) ([]string, bool) { return iniList(text, "python_files") }

// iniList reads one list setting of a pytest configuration, on its line or indented below it.
func iniList(text, key string) ([]string, bool) {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, key) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, key))
		if !strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, ":") {
			continue
		}
		values := splitPythonFiles(strings.TrimSpace(rest[1:]))
		if len(values) == 0 {
			for _, next := range lines[i+1:] {
				if next == "" || (!strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "\t")) {
					break
				}
				values = append(values, splitPythonFiles(next)...)
			}
		}
		return values, true
	}
	return nil, false
}

func splitPythonFiles(raw string) []string {
	raw = strings.Trim(raw, " \t\r,[]\"'")
	if raw == "" {
		return nil
	}
	var out []string
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '"' || r == '\'' || r == '[' || r == ']'
	}) {
		if field != "" {
			out = append(out, field)
		}
	}
	return out
}

// isTestAreaFile recognises files that belong to a test tree and must be staged for the tests to use: tests,
// conftest.py, and documents, fixtures and helpers under a test path. It is never a verdict on its own.
func isTestAreaFile(rel string) bool {
	rel = filepath.ToSlash(rel)
	if ignoredPathRe.MatchString(rel) || scratchPathRe.MatchString(rel) {
		return false
	}
	if isTestFile(rel) || testPathRe.MatchString(rel) {
		return true
	}
	return path.Base(rel) == "conftest.py"
}

func underTestDir(rel string) bool {
	for dir := path.Dir(filepath.ToSlash(rel)); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		switch path.Base(dir) {
		case "test", "tests", "__tests__", "spec":
			return true
		}
		if next := path.Dir(dir); next == dir {
			break
		}
	}
	return false
}

// IsTestAreaFile reports whether a repository-relative path belongs to a test area and must be staged
// or refused as tests, including support documents and fixtures that are not themselves tests.
func IsTestAreaFile(rel string) bool { return isTestAreaFile(rel) }

func realTestFiles(root string, files []string) []string {
	var out []string
	for _, file := range files {
		if isTestFileIn(root, file) {
			out = append(out, file)
		}
	}
	return out
}
