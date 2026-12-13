package bench

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/hookcmd"
)

// pythonProbeTimeout caps the resolution probe: it imports finders only, so a host that needs longer cannot have
// its disagreement read as a leak. pythonPackageDepth bounds the walk that names the tree's packages, because a
// monorepo keeps them a few directories down (`backend/packages/<name>/src/<module>`).
const (
	pythonProbeTimeout = 30 * time.Second
	pythonPackageDepth = 6
)

// pythonWalkSkips hold no package of the change: the vcs, caches, build output, and the environments themselves,
// whose site-packages hold other trees' packages by design.
var pythonWalkSkips = map[string]bool{
	".git": true, "node_modules": true, "__pycache__": true, "site-packages": true, ".venv": true,
	"venv": true, "env": true, ".tox": true, ".nox": true, ".eggs": true, "build": true, "dist": true,
	"target": true, "vendor": true, ".mypy_cache": true, ".pytest_cache": true, ".ruff_cache": true,
}

// pythonOrigins is the probe an interpreter runs to say where each of the tree's own packages resolves.
// importlib.util.find_spec reports the origin without importing the module, so a package the tree would load is
// named by its path even when importing it would fail.
const pythonOrigins = `import importlib.util, json, sys
found = []
for name in sys.argv[1:]:
    try:
        spec = importlib.util.find_spec(name)
    except Exception:
        continue
    if spec is None:
        continue
    paths = [spec.origin] if spec.origin else []
    paths.extend(spec.submodule_search_locations or [])
    found.append({"name": name, "paths": paths})
print(json.dumps(found))
`

// foreignPythonImport names the tree's own package a python run of it would import from outside the tree, as
// "<package> from <path>", and answers "" when every package resolves inside it.
//
// The judged copy is extracted from a revision, so it carries no environment, and the interpreter that runs the
// suite is a checkout's own, kept by absolute path (pytestInterpreter). That interpreter cannot be made to forget
// the tree it was installed from: an editable install's .pth sits in its site-packages, and an inherited
// PYTHONPATH names another tree the same way. Its report would settle this change with code the judged tree does
// not hold, so the run is refused instead of read (#682). Nothing is claimed for a suite whose interpreter tsp
// cannot name — a wrapper, the `pytest` console script — or for an interpreter that cannot run: no probe, no leak.
func foreignPythonImport(head, suite string) string {
	interpreter := pythonModuleInterpreter(suite)
	names := declaredPythonNames(head)
	if interpreter == "" || len(names) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), pythonProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, interpreter, append([]string{"-c", pythonOrigins}, names...)...)
	cmd.Dir = head
	// The environment the run itself gets: a resolution the run would make is the one to name.
	cmd.Env = append(benchProcessEnv(head, RepoFreeEnv(os.Environ())), "PYTHONDONTWRITEBYTECODE=1")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	var found []struct {
		Name  string   `json:"name"`
		Paths []string `json:"paths"`
	}
	if json.Unmarshal(out, &found) != nil {
		return ""
	}
	for _, module := range found {
		for _, path := range module.Paths {
			if !insideTree(head, path) {
				return module.Name + " from " + path
			}
		}
	}
	return ""
}

// pythonModuleInterpreter is the interpreter of a `python -m pytest` suite: python resolves the module from its own
// sys.path, so its resolution is the run's. The bare `pytest` console script is not one — python puts the script's
// directory first — and a wrapper names no interpreter at all.
func pythonModuleInterpreter(suite string) string {
	words, err := hookcmd.ShellWords(suite)
	if err != nil || len(words) < 2 || words[0] == "pytest" {
		return ""
	}
	for i := 1; i < len(words); i++ {
		if words[i] == "-mpytest" || (words[i] == "-m" && i+1 < len(words) && words[i+1] == "pytest") {
			return words[0]
		}
	}
	return ""
}

// declaredPythonNames names the modules the tree declares and python could import: every directory holding an
// __init__.py, which the finder imports as a package, and every module file beside it.
func declaredPythonNames(head string) []string {
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		if name == "" || name == "__init__" || seen[name] {
			return
		}
		seen[name] = true
		names = append(names, name)
	}
	_ = filepath.WalkDir(head, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(head, p)
		if relErr != nil || rel == "." {
			return nil
		}
		if entry.IsDir() {
			if pythonWalkSkips[entry.Name()] || len(strings.Split(rel, string(filepath.Separator))) > pythonPackageDepth {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "__init__.py")); err == nil {
				add(entry.Name())
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".py") {
			add(strings.TrimSuffix(entry.Name(), ".py"))
		}
		return nil
	})
	sort.Strings(names)
	return names
}

// insideTree reports whether path lies inside head. A path that cannot be resolved is not inside it, which refuses
// the run rather than reading it.
func insideTree(head, path string) bool {
	rel, err := filepath.Rel(realPath(head), realPath(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// realPath is the absolute path a symlink resolves to, which is the path a run would load.
func realPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return p
}

// systemPythonSuite reports whether the inferred suite runs the host's own python instead of an environment of the
// judged copy's own: pytestInterpreter answers the bare name only when the repository holds no environment, and a
// path to one is quoted (#683).
func systemPythonSuite(suite string) bool {
	words, err := hookcmd.ShellWords(suite)
	if err != nil || len(words) == 0 || !pythonInterpreter(words[0]) {
		return false
	}
	return pythonModuleInterpreter(suite) != ""
}

// suiteCause rewrites the unjudgeable answer of an inferred suite that ran on the host's python into the cause and
// the remedy (#683); every other answer passes through unchanged.
func suiteCause(err error, inferred bool, suite, out string) error {
	if !inferred || !systemPythonSuite(suite) {
		return err
	}
	return noEnvironmentCause(err, out)
}

// noEnvironmentCause names why an unjudgeable answer is the judged copy's missing environment: the extracted copy
// holds no .venv, so its tests ran on the host's python, which lacks what the project imports, and the raw
// ImportError would blame a module the change never touched. A failure without an import keeps its own text.
func noEnvironmentCause(err error, out string) error {
	missing := pythonImportFailure(out)
	if !IsNoOutcome(err) || missing == "" {
		return err
	}
	return NoOutcome("the judged copy has no environment of its own: its tests ran on the host's python3, which " +
		"is not the project's environment, and could not import what they need (" + missing +
		`); pass --suite with the project runner, for example --suite "uv run pytest"`)
}

// pythonImportFailure is the import line a python run failed on, or "" when it failed for another reason. A run
// started with `-m` names the module it could not find without an exception type, so both spellings are read.
func pythonImportFailure(out string) string {
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "ImportError") || strings.Contains(trimmed, "No module named") {
			return trimmed
		}
	}
	return ""
}
