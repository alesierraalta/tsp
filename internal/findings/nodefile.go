package findings

import (
	"os"
	"path/filepath"
	"strings"
)

func jsFile(file string) bool {
	switch filepath.Ext(file) {
	case ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".mts", ".cts":
		return true
	}
	return false
}

// fileOutcome is what a run says about a witness that is a whole Node test file: node names such a file only when it
// cannot load, and its tests otherwise. A name another file also writes proves nothing about this one.
func fileOutcome(top, file string, result suiteRun) (passed, ran bool) {
	if !jsFile(file) {
		return false, false
	}
	own, others := map[string]bool{}, map[string]bool{}
	for _, path := range repoFiles(top) {
		if !jsFile(path) {
			continue
		}
		names := others
		if filepath.ToSlash(path) == filepath.ToSlash(file) {
			names = own
		} else {
			// A file that cannot load is reported under its own path: that failure is not this file's.
			others[filepath.ToSlash(path)] = true
		}
		source, err := os.ReadFile(filepath.Join(top, path))
		if err != nil {
			continue
		}
		nodeCalls(string(source), func(titles []string, _, _ int) bool {
			names[strings.Join(titles, " ")], names[strings.Join(titles, "/")] = true, true
			return false
		})
	}
	proven, doubted := false, false
	for name, ok := range result.tests {
		switch {
		case !ok && own[name] && !others[name]:
			return false, true
		case !ok && (own[name] || !others[name]):
			// It may be this file's: a shared name, or one built at run time.
			doubted = true
		case ok && own[name] && others[name] && result.code != 0:
			// The same name may have failed here and been overwritten by the other file's pass.
			doubted = true
		case ok && own[name] && !others[name]:
			if _, executed := result.executed[name]; executed {
				proven = true
			}
		}
	}
	proven = proven && !doubted
	return proven, proven
}
