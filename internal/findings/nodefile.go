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
	own, others := nodeTestNames(top, file)
	proven, doubted := false, false
	for name, ok := range result.tests {
		mine, shared := own[name], others[name]
		_, executed := result.executed[name]
		switch {
		case !ok && mine && !shared:
			return false, true
		case !ok:
			// A shared name, or one no file writes because it is built at run time, may be this file's.
			doubted = doubted || mine || !shared
		case mine && shared:
			// The same name may have failed here and been overwritten by the other file's pass.
			doubted = doubted || result.code != 0
		case mine:
			proven = proven || executed
		}
	}
	proven = proven && !doubted
	return proven, proven
}

// nodeTestNames lists the test names written in file, and those written in every other file of the repository. A file
// that cannot load is reported under its own path, so each other path counts as a name of that file.
func nodeTestNames(top, file string) (own, others map[string]bool) {
	own, others = map[string]bool{}, map[string]bool{}
	for _, path := range repoFiles(top) {
		if !jsFile(path) {
			continue
		}
		names := own
		if filepath.ToSlash(path) != filepath.ToSlash(file) {
			names = others
			names[filepath.ToSlash(path)] = true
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
	return own, others
}
