package bench

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakePytest is a small pytest stand-in for tests that run without pytest installed. It reads the flags
// tsp adds (-rA, --continue-on-collection-errors) and prints the same per-test and collection-error
// lines real pytest prints, so the red check's parser and runner path are exercised for real.
const fakePytest = `import importlib.util, os, sys, types, unittest

def _collect_default():
    out = []
    for root, dirs, files in os.walk("."):
        dirs[:] = [d for d in dirs if d not in (".git", ".venv", "venv", "node_modules", "__pycache__")]
        for name in sorted(files):
            if name.startswith("test_") and name.endswith(".py") or name.endswith("_test.py"):
                out.append(os.path.relpath(os.path.join(root, name), "."))
    return sorted(out)

def main():
    args = sys.argv[1:]
    cont = "--continue-on-collection-errors" in args
    paths = []
    i = 0
    while i < len(args):
        a = args[i]
        if a == "-p":
            i += 2
            continue
        if a.startswith("-"):
            i += 1
            continue
        paths.append(a)
        i += 1
    if not paths:
        paths = _collect_default()
    test_files = []
    missing = []
    for p in paths:
        if not os.path.exists(p):
            missing.append(p)
        elif os.path.isdir(p):
            for root, dirs, files in os.walk(p):
                dirs[:] = [d for d in dirs if d not in (".git", ".venv", "venv", "node_modules", "__pycache__")]
                for name in sorted(files):
                    if (name.startswith("test_") and name.endswith(".py")) or name.endswith("_test.py"):
                        test_files.append(os.path.relpath(os.path.join(root, name), "."))
        else:
            test_files.append(p)
    for p in missing:
        print("ERROR: file or directory not found: " + p)
    if missing and not test_files:
        sys.exit(4)
    if missing and not cont:
        sys.exit(4)
    errors = []
    outcomes = []
    for path in test_files:
        name = "tpstest_" + str(abs(hash(path)))
        spec = importlib.util.spec_from_file_location(name, path)
        mod = importlib.util.module_from_spec(spec)
        try:
            spec.loader.exec_module(mod)
        except BaseException as exc:
            cls = type(exc).__name__
            msg = str(exc)
            if isinstance(exc, ImportError) and not isinstance(exc, ModuleNotFoundError):
                reason = "ImportError: " + msg
            elif isinstance(exc, ModuleNotFoundError):
                reason = "ModuleNotFoundError: " + msg
            else:
                reason = cls + ": " + msg
            print("==================================== ERRORS ====================================")
            print("_______________________ ERROR collecting " + os.path.abspath(path) + " _______________________")
            print("E   " + reason)
            print("=========================== short test summary info ============================")
            print("ERROR " + path)
            errors.append(path)
            if not cont:
                sys.exit(2)
            continue
        for fname in sorted(dir(mod)):
            if not fname.startswith("test_") or not fname.startswith("test_"):
                continue
            fn = getattr(mod, fname)
            if not callable(fn):
                continue
            try:
                fn()
                outcomes.append((path, fname, "passed", ""))
            except unittest.SkipTest as exc:
                outcomes.append((path, fname, "skipped", str(exc)))
            except BaseException as exc:
                outcomes.append((path, fname, "failed", ""))
    for path, fname, status, reason in outcomes:
        if status == "skipped":
            print("SKIPPED [1] " + path + ":1: " + (reason or "skipped"))
        else:
            print(("PASSED " if status == "passed" else "FAILED ") + path + "::" + fname)
    if errors:
        sys.exit(2)
    if any(status == "failed" for _, _, status, _ in outcomes):
        sys.exit(1)
    if not outcomes:
        print("no tests ran")
        sys.exit(5)
    sys.exit(0)

main()
`

// createVenvWithFakePytest builds a real virtual environment and installs the fake pytest module in it.
func createVenvWithFakePytest(t *testing.T, dir string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	if out, err := exec.Command("python3", "-m", "venv", "--without-pip", dir).CombinedOutput(); err != nil {
		t.Fatalf("create venv: %v\n%s", err, out)
	}
	python := filepath.Join(dir, "bin", "python")
	out, err := exec.Command(python, "-c", "import sysconfig; print(sysconfig.get_path('purelib'))").CombinedOutput()
	if err != nil {
		t.Fatalf("locate venv site-packages: %v\n%s", err, out)
	}
	site := strings.TrimSpace(string(out))
	if err := os.WriteFile(filepath.Join(site, "pytest.py"), []byte(fakePytest), 0o644); err != nil {
		t.Fatal(err)
	}
	return python
}

// writeFakePytestSite installs the fake pytest module in a directory a test puts on PYTHONPATH.
func writeFakePytestSite(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pytest.py"), []byte(fakePytest), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A repository environment reached through a symlink is still the repository's environment: a linked worktree
// pointing backend/.venv at the main checkout's environment must use it instead of falling back to host python3.
func TestPytestInterpreterAcceptsSymlinkedVenv(t *testing.T) {
	root := t.TempDir()
	mainCheckout := t.TempDir()
	venv := filepath.Join(mainCheckout, ".venv")
	writeFile(t, venv, "pyvenv.cfg", "home = /usr/bin\n")
	writeFile(t, venv, "bin/python", "#!/bin/sh\n")
	if err := os.MkdirAll(filepath.Join(root, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "backend", ".venv")
	if err := os.Symlink(venv, link); err != nil {
		t.Skip("symlinks unavailable: " + err.Error())
	}
	suite, err := inferRedCheckSuite(root, []string{"backend/tests/test_change.py"})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(link, "bin", "python")
	if !strings.Contains(suite, want) {
		t.Fatalf("suite = %q, want the symlinked environment's interpreter %q", suite, want)
	}
}

// The reproduced case from #822: a linked worktree whose backend/.venv is a symlink to the main checkout's
// environment judges its changed test with that environment and returns a verdict instead of "no environment".
func TestRedCheckUsesSymlinkedVenvAndJudges(t *testing.T) {
	dir := redCheckRepo(t)
	venv := filepath.Join(t.TempDir(), ".venv")
	createVenvWithFakePytest(t, venv)
	if err := os.MkdirAll(filepath.Join(dir, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(venv, filepath.Join(dir, "backend", ".venv")); err != nil {
		t.Skip("symlinks unavailable: " + err.Error())
	}
	writeFile(t, dir, "backend/tests/test_symlink.py", "def test_red():\n    assert False\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if !strings.Contains(rep.Suite, filepath.Join(dir, "backend", ".venv", "bin", "python")) {
		t.Fatalf("suite = %q, want the symlinked environment interpreter %q", rep.Suite, filepath.Join(dir, "backend", ".venv", "bin", "python"))
	}
	if want := []string{"backend/tests/test_symlink.py::test_red"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v", rep.Red, want)
	}
}

// A shared environment whose editable install resolves the project from the MAIN checkout must never settle
// the judged copy: the foreign-import probe refuses the run instead of counting the main checkout's code.
func TestSharedEditableVenvFromMainCheckoutIsRefused(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "app/__init__.py", "VALUE = 1\n")
	commitAll(t, dir, "add app package")
	mainCheckout := t.TempDir()
	writeFile(t, mainCheckout, "app/__init__.py", "VALUE = 2\n")
	venv := filepath.Join(t.TempDir(), ".venv")
	python := createVenvWithFakePytest(t, venv)
	out, err := exec.Command(python, "-c", "import sysconfig; print(sysconfig.get_path('purelib'))").CombinedOutput()
	if err != nil {
		t.Fatalf("locate venv site-packages: %v\n%s", err, out)
	}
	site := strings.TrimSpace(string(out))
	hook := "import importlib.util, sys\n\n" +
		"class Finder:\n" +
		"    def find_spec(self, name, path=None, target=None):\n" +
		"        if name != 'app':\n" +
		"            return None\n" +
		"        return importlib.util.spec_from_file_location('app', " + pythonString(mainCheckout+"/app/__init__.py") + ")\n\n" +
		"sys.meta_path.insert(0, Finder())\n"
	if err := os.WriteFile(filepath.Join(site, "finder_hook.py"), []byte(hook), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "finder.pth"), []byte("import finder_hook\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(venv, filepath.Join(dir, ".venv")); err != nil {
		t.Skip("symlinks unavailable: " + err.Error())
	}
	if out, err := exec.Command(python, "-c", "import app; print(app.__file__)").CombinedOutput(); err != nil || !strings.Contains(string(out), mainCheckout) {
		t.Fatalf("the fixture hook does not resolve app outside the venv: %v %s", err, out)
	}
	writeFile(t, dir, "tests/test_app.py", "from app import VALUE\n\ndef test_value():\n    assert VALUE == 1\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck = %+v, %v; want the foreign-import refusal", rep, err)
	}
	want := "would import app from " + filepath.Join(mainCheckout, "app", "__init__.py")
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want %q", err, want)
	}
	if len(rep.Red) != 0 || len(rep.PinsNothing) != 0 {
		t.Fatalf("a refused run settled tests: red=%v pins=%v", rep.Red, rep.PinsNothing)
	}
}

// An editable install's .pth still names the main checkout, and the judged tree's roots stay ahead of it: the
// package resolves inside the judged tree and the probe accepts the run.
func TestSharedEditableDotPthKeepsTheJudgedCopyAhead(t *testing.T) {
	judged := t.TempDir()
	writeFile(t, judged, "app/__init__.py", "VALUE = 1\n")
	mainCheckout := t.TempDir()
	writeFile(t, mainCheckout, "app/__init__.py", "VALUE = 2\n")
	venv := filepath.Join(t.TempDir(), ".venv")
	python := createVenvWithFakePytest(t, venv)
	out, err := exec.Command(python, "-c", "import sysconfig; print(sysconfig.get_path('purelib'))").CombinedOutput()
	if err != nil {
		t.Fatalf("locate venv site-packages: %v\n%s", err, out)
	}
	site := strings.TrimSpace(string(out))
	if err := os.WriteFile(filepath.Join(site, "main_checkout.pth"), []byte(mainCheckout+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	suite := `"` + python + `" -m pytest tests/test_change.py`
	if leak := foreignPythonImport(judged, suite); leak != "" {
		t.Fatalf("the judged tree's roots must win over an editable .pth: got leak %q", leak)
	}
}

func pythonString(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", `\'`) + "'"
}

// A collection error whose summary line carries no reason still names a useful cause: the detail is read from
// the collection block even when its path is absolute and the summary path is relative.
func TestPytestUncollectedNeverHasAnEmptyReason(t *testing.T) {
	out := "==================================== ERRORS ====================================\n" +
		"________________ ERROR collecting /repo/backend/tests/test_cors.py ________________\n" +
		"ImportError while importing test module '/repo/backend/tests/test_cors.py'.\n" +
		"Traceback:\n" +
		"E       ImportError: cannot import name 'origin' from 'cors'\n" +
		"=========================== short test summary info ============================\n" +
		"ERROR backend/tests/test_cors.py\n"
	got := pytestUncollected(out)
	want := []Uncollected{{File: "backend/tests/test_cors.py", Reason: "ImportError: cannot import name 'origin' from 'cors'"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uncollected = %+v, want %+v", got, want)
	}
}

// One file that fails to collect does not discard the verdict of the files that do collect: the witness is
// judged, the uncollectable file is named with its reason, and the exit code says a witness exists.
func TestMixedCollectionJudgesTheFilesThatCollect(t *testing.T) {
	dir := redCheckRepo(t)
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "test_good.py", "def test_red():\n    assert False\n")
	writeFile(t, dir, "test_bad.py", "import tsp_missing_dependency_123456\n\ndef test_db():\n    pass\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"test_good.py::test_red"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v", rep.Red, want)
	}
	want := []Uncollected{{File: "test_bad.py", Reason: "ModuleNotFoundError: No module named 'tsp_missing_dependency_123456'"}}
	if !reflect.DeepEqual(rep.Uncollected, want) {
		t.Fatalf("uncollected = %+v, want %+v", rep.Uncollected, want)
	}
}

// When no file can be judged the present error stays and names every uncollected file, never an empty reason.
func TestAllFilesUncollectedKeepsTheError(t *testing.T) {
	dir := redCheckRepo(t)
	venv := filepath.Join(dir, "backend", ".venv")
	createVenvWithFakePytest(t, venv)
	writeFile(t, dir, "test_bad.py", "import tsp_missing_dependency_123456\n\ndef test_db():\n    pass\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck = %+v, %v; want an unjudgeable error", rep, err)
	}
	if !strings.Contains(err.Error(), "could not collect: test_bad.py (ModuleNotFoundError: ") {
		t.Fatalf("error = %v, want the named file and its non-empty reason", err)
	}
}

// A test that imports a name the change adds is new code, not an unjudgeable collection failure: the base
// tree does not define the name and the working tree does.
func TestPythonImportOfNewNameIsNewCode(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "app/__init__.py", "")
	writeFile(t, dir, "app/pipeline.py", "def existing():\n    return 1\n")
	commitAll(t, dir, "base app")
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "app/pipeline.py", "def existing():\n    return 1\n\ndef _decode_all():\n    return []\n")
	writeFile(t, dir, "tests/test_pipeline.py", "from app.pipeline import _decode_all\n\ndef test_decode_all():\n    assert _decode_all() == []\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"_decode_all"}; !reflect.DeepEqual(rep.NewCode, want) {
		t.Fatalf("new code = %v, want %v (uncollected=%+v)", rep.NewCode, want, rep.Uncollected)
	}
	if len(rep.Uncollected) != 1 || rep.Uncollected[0].File != "tests/test_pipeline.py" || !strings.HasPrefix(rep.Uncollected[0].Reason, "ImportError: cannot import name '_decode_all'") {
		t.Fatalf("uncollected = %+v, want the new-import file with its own reason", rep.Uncollected)
	}
}

// A module the change adds is new code when the base tree lacks it and the working tree defines it.
func TestPythonImportOfNewModuleIsNewCode(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "app/__init__.py", "")
	commitAll(t, dir, "base app")
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "app/newmod.py", "VALUE = 1\n")
	writeFile(t, dir, "tests/test_newmod.py", "from app.newmod import VALUE\n\ndef test_value():\n    assert VALUE == 1\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"app.newmod"}; !reflect.DeepEqual(rep.NewCode, want) {
		t.Fatalf("new code = %v, want %v (uncollected=%+v)", rep.NewCode, want, rep.Uncollected)
	}
	if len(rep.Uncollected) != 1 || rep.Uncollected[0].File != "tests/test_newmod.py" || !strings.HasPrefix(rep.Uncollected[0].Reason, "ModuleNotFoundError: No module named 'app.newmod'") {
		t.Fatalf("uncollected = %+v, want the new-module file with its own reason", rep.Uncollected)
	}
}

// An import that fails for any other reason stays uncollected: a missing dependency, or a name neither tree
// defines, is not new code.
func TestPythonOtherImportFailuresStayUncollected(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "app/__init__.py", "")
	writeFile(t, dir, "app/pipeline.py", "def existing():\n    return 1\n")
	commitAll(t, dir, "base app")
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "test_good.py", "def test_red():\n    assert False\n")
	writeFile(t, dir, "test_missing.py", "import tsp_missing_dependency_123456\n\ndef test_dep():\n    pass\n")
	writeFile(t, dir, "test_undefined.py", "from app.pipeline import _neither_tree_defines\n\ndef test_name():\n    pass\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if len(rep.NewCode) != 0 {
		t.Fatalf("new code = %v, want none for missing imports", rep.NewCode)
	}
	files := map[string]string{}
	for _, u := range rep.Uncollected {
		files[u.File] = u.Reason
	}
	for _, file := range []string{"test_missing.py", "test_undefined.py"} {
		if files[file] == "" {
			t.Fatalf("uncollected = %+v, want %s named with a reason", rep.Uncollected, file)
		}
	}
}

// A change mixing Go, Python, Node and shell files judges each known runner with its own suite, merges the
// results into one report, names the shell test uncollected with its reason, and keeps the shell helper out
// of test_files and uncollected (#825).
func TestMixedChangeJudgesEachRunnerAndNamesTheShellTest(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	dir := redCheckRepo(t)
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "agent_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestGoRed(t *testing.T) { t.Fatal(\"red\") }\n")
	writeFile(t, dir, "tests/test_py.py", "def test_py_red():\n    assert False\n")
	writeFile(t, dir, "web/app.test.js", "const { test } = require('node:test');\nconst assert = require('node:assert');\n\ntest('node red', () => { assert.equal(1, 2); });\n")
	writeFile(t, dir, "deploy/ec2/tests/test-release.sh", "#!/bin/sh\nexit 1\n")
	writeFile(t, dir, "deploy/ec2/tests/run.sh", "#!/bin/sh\nexit 1\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	wantFiles := []string{"agent_test.go", "deploy/ec2/tests/test-release.sh", "tests/test_py.py", "web/app.test.js"}
	if !reflect.DeepEqual(rep.TestFiles, wantFiles) {
		t.Fatalf("test_files = %v, want %v", rep.TestFiles, wantFiles)
	}
	wantRed := []string{"example.com/rc.TestGoRed", "node red", "tests/test_py.py::test_py_red"}
	if !reflect.DeepEqual(rep.Red, wantRed) {
		t.Fatalf("red = %v, want %v (uncollected=%+v)", rep.Red, wantRed, rep.Uncollected)
	}
	if len(rep.Uncollected) != 1 || rep.Uncollected[0].File != "deploy/ec2/tests/test-release.sh" {
		t.Fatalf("uncollected = %+v, want only the shell test", rep.Uncollected)
	}
	if reason := rep.Uncollected[0].Reason; !strings.Contains(reason, "no known test runner for .sh") {
		t.Fatalf("shell reason = %q, want no known test runner for .sh", reason)
	}
}

// The real pytest output of the mixed run: the file's reason is its own ImportError from its ERROR collecting
// section, never assertion text another failing test printed later in the run.
func TestPytestUncollectedReadsOwnSectionReasonInMixedRun(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "pytest-mixed-collection.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got := pytestUncollected(string(body))
	want := []Uncollected{{
		File:   "tests/test_pipeline_parallel.py",
		Reason: "ImportError: cannot import name '_decode_all' from 'app.pipeline' (/repo/app/pipeline.py)",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uncollected = %+v, want %+v", got, want)
	}
}

// A full exception line from the ERROR collecting section wins over pytest's truncated short-summary line.
func TestPytestUncollectedKeepsFullSectionReasonOverSummary(t *testing.T) {
	out := "==================================== ERRORS ====================================\n" +
		"________________ ERROR collecting tests/test_x.py ________________\n" +
		"Traceback:\n" +
		"E   FileNotFoundError: [Errno 2] No such file or directory: '/repo/missing/fixture.json'\n" +
		"=========================== short test summary info ============================\n" +
		"ERROR tests/test_x.py - FileNotFoundError: [Errno 2] No su...\n"
	got := pytestUncollected(out)
	want := []Uncollected{{
		File:   "tests/test_x.py",
		Reason: "FileNotFoundError: [Errno 2] No such file or directory: '/repo/missing/fixture.json'",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uncollected = %+v, want %+v", got, want)
	}
}

// A new import in the mixed run is classified into new_code while its file stays uncollected with its own
// reason, so no reader can take the file for judged.
func TestMixedRunClassifiesNewImportAndKeepsItUncollected(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "app/__init__.py", "")
	writeFile(t, dir, "app/pipeline.py", "def existing():\n    return 1\n")
	commitAll(t, dir, "base app")
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "app/pipeline.py", "def existing():\n    return 1\n\ndef _decode_all():\n    return []\n")
	writeFile(t, dir, "test_good.py", "def test_red():\n    assert False\n")
	writeFile(t, dir, "tests/test_pipeline.py", "from app.pipeline import _decode_all\n\ndef test_decode_all():\n    assert _decode_all() == []\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"test_good.py::test_red"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v", rep.Red, want)
	}
	if want := []string{"_decode_all"}; !reflect.DeepEqual(rep.NewCode, want) {
		t.Fatalf("new code = %v, want %v", rep.NewCode, want)
	}
	if len(rep.Uncollected) != 1 || rep.Uncollected[0].File != "tests/test_pipeline.py" {
		t.Fatalf("uncollected = %+v, want the new-import file", rep.Uncollected)
	}
	if !strings.HasPrefix(rep.Uncollected[0].Reason, "ImportError: cannot import name '_decode_all'") {
		t.Fatalf("reason = %q, want its own ImportError", rep.Uncollected[0].Reason)
	}
}
