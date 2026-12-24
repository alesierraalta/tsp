package bench

import (
	"os"
	"path/filepath"
	"strings"
)

type pythonEnvChoice struct {
	quoted   string
	fallback string // interpreter path from the main worktree when a linked worktree has none of its own
}

func choosePytestInterpreter(root string, files []string) pythonEnvChoice {
	if candidate := nearestEnvInterpreter(root, files); candidate != "" {
		return pythonEnvChoice{quoted: quoteInterpreter(candidate)}
	}
	if mainRoot, ok := mainWorktreeRoot(root); ok {
		if candidate := nearestEnvInterpreter(mainRoot, files); candidate != "" {
			return pythonEnvChoice{quoted: quoteInterpreter(candidate), fallback: candidate}
		}
	}
	return pythonEnvChoice{quoted: "python3"}
}

func quoteInterpreter(candidate string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(candidate, `\`, `\\`), `"`, `\"`) + `"`
}

// pytestInterpreter uses the nearest repository environment, keeping its absolute path because the red check
// runs against extracted trees without the environment itself.
func pytestInterpreter(root string, files []string) string {
	return choosePytestInterpreter(root, files).quoted
}

func nearestEnvInterpreter(base string, files []string) string {
	best, bestDistance := "", int(^uint(0)>>1)
	_ = filepath.WalkDir(base, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		dir, ok := envWalkDir(entry, p)
		if !ok {
			return nil
		}
		if skipEnvWalk(entry, base, p) {
			return skipWalkReturn(entry)
		}
		if _, err := os.Stat(filepath.Join(p, "pyvenv.cfg")); err != nil {
			return nil
		}
		for _, binary := range []string{"bin/python", "Scripts/python.exe"} {
			candidate := filepath.Join(p, filepath.FromSlash(binary))
			if st, err := os.Stat(candidate); err != nil || st.IsDir() {
				continue
			}
			distance := envDistance(base, p, files)
			if distance < bestDistance || (distance == bestDistance && (best == "" || candidate < best)) {
				best, bestDistance = candidate, distance
			}
		}
		if dir {
			return filepath.SkipDir
		}
		return nil
	})
	return best
}

func envWalkDir(entry os.DirEntry, p string) (bool, bool) {
	if entry.IsDir() {
		return true, true
	}
	if entry.Type()&os.ModeSymlink == 0 {
		return false, false
	}
	st, err := os.Stat(p)
	return false, err == nil && st.IsDir()
}

func skipEnvWalk(entry os.DirEntry, base, p string) bool {
	if entry.Name() == ".git" || entry.Name() == "node_modules" {
		return true
	}
	rel, _ := filepath.Rel(base, p)
	if rel == "." {
		return false
	}
	return len(strings.Split(rel, string(filepath.Separator))) > 3
}

func skipWalkReturn(entry os.DirEntry) error {
	if entry.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

func envDistance(base string, envDir string, files []string) int {
	best := int(^uint(0) >> 1)
	for _, file := range files {
		r, err := filepath.Rel(filepath.Dir(filepath.Join(base, file)), envDir)
		if err != nil {
			continue
		}
		d := 0
		if r != "." {
			d = len(strings.Split(r, string(filepath.Separator)))
		}
		if d < best {
			best = d
		}
	}
	return best
}

// mainWorktreeRoot names the main checkout of a linked worktree of the same repository, and nothing for the
// main checkout itself or a submodule (whose git and common directories are the same).
func mainWorktreeRoot(root string) (string, bool) {
	common, err := repoGit(root, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", false
	}
	gitDir, err := repoGit(root, "rev-parse", "--git-dir")
	if err != nil {
		return "", false
	}
	commonPath, gitPath := absGitPath(root, common), absGitPath(root, gitDir)
	if sameCleanPath(commonPath, gitPath) {
		return "", false
	}
	mainRoot := filepath.Dir(commonPath)
	if sameCleanPath(mainRoot, root) {
		return "", false
	}
	if st, err := os.Stat(mainRoot); err != nil || !st.IsDir() {
		return "", false
	}
	return mainRoot, true
}

func absGitPath(root, p string) string {
	p = strings.TrimSpace(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	abs, _ := filepath.Abs(p)
	return filepath.Clean(abs)
}

func sameCleanPath(a, b string) bool {
	aa, err := filepath.Abs(a)
	if err != nil {
		aa = a
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		bb = b
	}
	if ra, err := filepath.EvalSymlinks(aa); err == nil {
		aa = ra
	}
	if rb, err := filepath.EvalSymlinks(bb); err == nil {
		bb = rb
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}

func withUsedEnvironment(reason, used string) string {
	if used == "" {
		return reason
	}
	return reason + " (used environment " + used + ")"
}

func withUsedEnvironmentError(err error, used string) error {
	if err == nil || used == "" || strings.Contains(err.Error(), used) {
		return err
	}
	if IsNoOutcome(err) {
		return NoOutcome(withUsedEnvironment(err.Error(), used))
	}
	return err
}
