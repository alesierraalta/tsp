package bench

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// namePytestFiles repairs the ids pytest prints for a file outside its rootdir, which a configuration below the
// repository moves: "sub::test_ok" names the rootdir, not the file. The file is the one of the run that defines the
// test; when two do, the id is left as it is. The rootdir the tests see is not touched.
func namePytestFiles(dir string, argv []string, out string) string {
	start := pytestStart(argv)
	if start == 0 {
		return out
	}
	lines := strings.Split(out, "\n")
	// A file printed by its own path is inside the rootdir, so it is not one of the misnamed ones.
	args := slices.DeleteFunc(slices.Clone(argv[start:]), func(arg string) bool {
		return slices.ContainsFunc(lines, func(line string) bool {
			m := pytestLine.FindStringSubmatch(line)
			return m != nil && strings.HasPrefix(m[2], arg+"::")
		})
	})
	for i, line := range lines {
		m := pytestLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		file, test, _ := strings.Cut(m[2], "::")
		if strings.HasSuffix(file, ".py") {
			continue
		}
		if owner := pytestOwner(dir, args, test); owner != "" {
			lines[i] = strings.Replace(line, m[2], owner+"::"+test, 1)
		}
	}
	return strings.Join(lines, "\n")
}

// pytestOwner is the file of test, "Class::method" or "function[case]", when that is certain: one argument
// defines it and no other could hold it, by naming it (an import, an assignment) or by importing everything.
func pytestOwner(dir string, args []string, test string) string {
	test, _, _ = strings.Cut(test, "[")
	parts := strings.Split(test, "::")
	patterns := []string{`(?m)^(?:async\s+)?def\s+` + regexp.QuoteMeta(parts[0]) + `\b`}
	if len(parts) > 1 {
		patterns = []string{`(?m)^class\s+` + regexp.QuoteMeta(parts[0]) + `\b`, `(?m)^\s+(?:async\s+)?def\s+` + regexp.QuoteMeta(parts[len(parts)-1]) + `\b`}
	}
	mention := regexp.MustCompile(`\b` + regexp.QuoteMeta(parts[0]) + `\b|(?m)^\s*from\s+\S+\s+import\s+\*`)
	owner := ""
	for _, arg := range args {
		if !strings.HasSuffix(arg, ".py") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, arg))
		if err != nil || !mention.Match(body) {
			continue
		}
		if owner != "" || !allMatch(patterns, body) {
			return ""
		}
		owner = filepath.ToSlash(arg)
	}
	return owner
}

func allMatch(patterns []string, body []byte) bool {
	for _, pattern := range patterns {
		if !regexp.MustCompile(pattern).Match(body) {
			return false
		}
	}
	return true
}
