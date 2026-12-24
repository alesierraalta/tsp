package bench

import (
	"bufio"
	"bytes"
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

// pythonProbeTimeout caps the resolution probe. It imports finders only, so a host that needs longer cannot have
// its disagreement read as a leak.
const pythonProbeTimeout = 30 * time.Second

// pythonWalkSkips hold no package of the change: the vcs, caches, build output, and the environments themselves,
// whose site-packages hold other trees' packages by design.
var pythonWalkSkips = map[string]bool{
	".git": true, "node_modules": true, "__pycache__": true, "site-packages": true, ".venv": true,
	"venv": true, "env": true, ".tox": true, ".nox": true, ".eggs": true, "build": true, "dist": true,
	"target": true, "vendor": true, ".mypy_cache": true, ".pytest_cache": true, ".ruff_cache": true,
}

// pythonProjects name the files that make a directory a distribution of its own, whose packages live beside them or
// under its src directory.
var pythonProjects = map[string]bool{"pyproject.toml": true, "setup.py": true, "setup.cfg": true}

// pythonTestOnlyNames are the directories a test tree carries: they hold tests, never a package of the change.
var pythonTestOnlyNames = map[string]bool{"tests": true, "test": true, "conftest": true}

// pythonOrigins is the probe an interpreter runs to say where each of the tree's own packages resolves. The names
// python already owns as stdlib modules are its own and are skipped here, where the set is the interpreter's;
// importlib.util.find_spec reports the origin without importing the module, so a package the tree would load is
// named by its path even when importing it would fail (#682).
const pythonOrigins = `import importlib.util, json, sys
stdlib = getattr(sys, "stdlib_module_names", ())
found = []
for name in sys.argv[1:]:
    if name in stdlib:
        continue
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

// pythonImportRoots names the directories a python run of the tree reads its packages from: the tree root, every
// src directory, and the directory and src of every distribution the tree declares. A monorepo keeps its packages
// in those — backend/packages/<name>/src/<module> — whatever their depth (#690).
func pythonImportRoots(head string) []string {
	seen := map[string]bool{}
	var roots []string
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		roots = append(roots, dir)
	}
	add(head)
	_ = filepath.WalkDir(head, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if pythonWalkSkips[entry.Name()] {
				return filepath.SkipDir
			}
			if entry.Name() == "src" {
				add(p)
			}
			return nil
		}
		if !pythonProjects[entry.Name()] {
			return nil
		}
		dir := filepath.Dir(p)
		add(dir)
		add(filepath.Join(dir, "src"))
		return nil
	})
	sort.Strings(roots)
	return roots
}

// pythonTopLevelNames names the modules a run over those roots imports as packages: the direct children of a root
// that python imports as a name — a package with an __init__.py, or a PEP 420 namespace directory holding .py
// files — and the top-level .py modules beside them. A module deeper inside a package is that package's submodule,
// never a package of the tree, and a name a test tree carries is not the tree's package (#690).
func pythonTopLevelNames(roots []string) []string {
	rootSet := make(map[string]bool, len(roots))
	for _, root := range roots {
		rootSet[root] = true
	}
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		if name == "" || name == "__init__" || seen[name] || pythonTestOnlyNames[name] || strings.HasPrefix(name, "test_") {
			return
		}
		seen[name] = true
		names = append(names, name)
	}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			path := filepath.Join(root, entry.Name())
			if entry.IsDir() {
				if pythonWalkSkips[entry.Name()] || rootSet[path] {
					continue
				}
				if pythonPackageDir(path) {
					add(entry.Name())
				}
				continue
			}
			if strings.HasSuffix(entry.Name(), ".py") {
				add(strings.TrimSuffix(entry.Name(), ".py"))
			}
		}
	}
	sort.Strings(names)
	return names
}

// pythonPackageDir reports whether dir is a name python imports: a package with an __init__.py, or a PEP 420
// namespace directory holding .py files.
func pythonPackageDir(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "__init__.py")); err == nil {
		return true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".py") {
			return true
		}
	}
	return false
}

// foreignPythonImport names the tree's own package a python run of it would still import from outside the tree, as
// "<package> from <path>", and answers "" when every package resolves inside it.
//
// The judged copy is extracted from a revision, so it carries no environment, and the interpreter that runs the
// suite is a checkout's own, kept by absolute path (pytestInterpreter). That interpreter cannot be made to forget
// the tree it was installed from: an editable install's .pth sits in its site-packages, and an inherited
// PYTHONPATH names another tree the same way. The run therefore gets the judged copy's own import roots first on
// PYTHONPATH (pythonRunEnv), which settles the reported case — a src layout whose package is installed editable
// from the checkout — inside the judged tree. What no environment order can override — a distribution that
// installs a finder of its own (PEP 660), a namespace portion another checkout contributes — is what this probe
// answers for (#682, #690). Nothing is claimed for a suite whose interpreter tsp cannot name — a wrapper like
// `uv run pytest` — or for an interpreter that cannot run: no probe, no leak.
func foreignPythonImport(head, suite string) string {
	return foreignPythonImportWithin(head, suite, pythonProbeTimeout)
}

// foreignPythonImportWithin is foreignPythonImport with the probe's own cap, so a test can bound it.
func foreignPythonImportWithin(head, suite string, timeout time.Duration) string {
	interpreter := pythonModuleInterpreter(suite)
	if interpreter == "" {
		return ""
	}
	names := pythonTopLevelNames(pythonImportRoots(head))
	if len(names) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, interpreter, append([]string{"-c", pythonOrigins}, names...)...)
	cmd.Dir = head
	cmd.Env = pythonRunEnv(append(benchProcessEnv(head, RepoFreeEnv(os.Environ())), "PYTHONDONTWRITEBYTECODE=1"), head)
	// The probe is bounded the way a suite is: a tree can leave a process behind that holds the probe's output, and
	// the answer must arrive at the cap instead of after the process that outlived it (#690 review).
	boundProcessTree(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if runBounded(cmd) != nil {
		return ""
	}
	var found []struct {
		Name  string   `json:"name"`
		Paths []string `json:"paths"`
	}
	if json.Unmarshal(out.Bytes(), &found) != nil {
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

// pythonRunEnv is the environment a python suite and its probe share: the tree's own import roots go first on
// PYTHONPATH, so the tree's packages resolve inside it before an editable install's .pth or an inherited PYTHONPATH
// names another checkout. Entries the caller already names stay after them (#682).
func pythonRunEnv(env []string, dir string) []string {
	roots := pythonImportRoots(dir)
	if len(roots) == 0 {
		return env
	}
	entries := append([]string{}, roots...)
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "PYTHONPATH="); ok {
			if value != "" {
				entries = append(entries, value)
			}
			continue
		}
		out = append(out, entry)
	}
	return append(out, "PYTHONPATH="+strings.Join(entries, string(os.PathListSeparator)))
}

// pythonModuleInterpreter is the interpreter of a `python -m pytest` suite or a bare `pytest` console script:
// python resolves the module from its own sys.path, so that interpreter's resolution is the run's, and it is the one
// tsp makes and verifies. A bare `pytest` names its interpreter in the resolved script's shebang when that is a
// python interpreter; a script with no reliable shebang, or a wrapper such as `uv run pytest`, claims none, because
// the wrapper chooses the python and the environment it builds (#690 review, #696).
func pythonModuleInterpreter(suite string) string {
	words, err := hookcmd.ShellWords(suite)
	if err != nil {
		return ""
	}
	return pythonModuleInterpreterWords(words)
}

// pythonModuleInterpreterWords is pythonModuleInterpreter over words already split.
func pythonModuleInterpreterWords(words []string) string {
	if len(words) == 0 {
		return ""
	}
	if words[0] == "pytest" {
		return pytestConsoleInterpreter()
	}
	if len(words) < 2 || !pythonProbeInterpreter(words[0]) {
		return ""
	}
	for i := 1; i < len(words); i++ {
		if words[i] != "-mpytest" && !(words[i] == "-m" && i+1 < len(words) && words[i+1] == "pytest") {
			continue
		}
		// Only the interpreter's own flags may stand between it and -m: any other word is a wrapper's argument.
		if !pythonInterpreterFlags(words[1:i]) {
			return ""
		}
		return words[0]
	}
	return ""
}

// pytestConsoleInterpreter reads the python interpreter named by the shebang of the `pytest` script PATH resolves.
// A direct absolute python path or a simple `#!/usr/bin/env python3` is reliable; a script without a shebang or with
// an interpreter tsp cannot name stays unprobed rather than guessing (#696).
func pytestConsoleInterpreter() string {
	path, err := exec.LookPath("pytest")
	if err != nil {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	line, err := bufio.NewReader(file).ReadString('\n')
	if err != nil && line == "" {
		return ""
	}
	return pytestShebangInterpreter(line)
}

// pytestShebangInterpreter reads the python interpreter a shebang line names, or "" when it names none reliably.
func pytestShebangInterpreter(line string) string {
	if !strings.HasPrefix(line, "#!") {
		return ""
	}
	fields := strings.Fields(strings.TrimSpace(line[2:]))
	if len(fields) == 0 {
		return ""
	}
	interpreter := fields[0]
	if filepath.Base(interpreter) == "env" {
		rest := fields[1:]
		if len(rest) > 0 && rest[0] == "-S" {
			rest = rest[1:]
		}
		if len(rest) == 0 || !pythonInterpreter(rest[0]) {
			return ""
		}
		return rest[0]
	}
	if !filepath.IsAbs(interpreter) || !pythonInterpreter(filepath.Base(interpreter)) {
		return ""
	}
	return interpreter
}

// pythonProbeInterpreter reports whether word names an interpreter a probe may run: its bare name, resolved by PATH
// like the run resolves it, or an absolute path such as a repository environment's. A relative path is a file the
// change can rewrite, and a word that is not a python interpreter at all is a wrapper.
func pythonProbeInterpreter(word string) bool {
	return pythonInterpreter(word) || (filepath.IsAbs(word) && pythonInterpreter(filepath.Base(word)))
}

// pythonInterpreterFlags reports whether every word is a flag of the interpreter itself, never a wrapper's
// argument.
func pythonInterpreterFlags(words []string) bool {
	for _, word := range words {
		if !strings.HasPrefix(word, "-") {
			return false
		}
	}
	return true
}

// pythonModuleRun reports whether argv runs pytest as a module of its first word, which is the run whose sys.path
// resolution tsp makes and verifies (#682).
func pythonModuleRun(argv []string) bool {
	return pythonModuleInterpreterWords(argv) != ""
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
	return pythonModuleInterpreterWords(words) != ""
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
