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

func runGitInTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// A: every changed test skipped is an error that names the count and key reason, without environment advice.
func TestAllPytestSkippedNamesCountAndCommonReason(t *testing.T) {
	dir := redCheckRepo(t)
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "tests/test_skip.py",
		"import unittest\n\n"+
			"def check():\n    raise unittest.SkipTest('LEVELUP_TEST_DSN not set or DB unreachable')\n\n"+
			"def test_a(): check()\n\ndef test_b(): check()\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck = %+v, %v; want an unjudgeable all-skipped error", rep, err)
	}
	for _, want := range []string{"all 2 changed tests were skipped", "LEVELUP_TEST_DSN not set or DB unreachable"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q", err, want)
		}
	}
	for _, absent := range []string{"--suite", "virtual environment", "no environment"} {
		if strings.Contains(err.Error(), absent) {
			t.Fatalf("all-skipped error must not mention %q: %v", absent, err)
		}
	}
	if len(rep.Red) != 0 || len(rep.PinsNothing) != 0 || len(rep.NewCode) != 0 {
		t.Fatalf("all-skipped run judged tests: %+v", rep)
	}
}

// A: in a mixed run, a file whose tests all skipped is named in uncollected, while other files are judged.
func TestMixedRunSkippedFileGoesUncollected(t *testing.T) {
	dir := redCheckRepo(t)
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "tests/test_good.py", "def test_red():\n    assert False\n")
	writeFile(t, dir, "tests/test_skip.py", "import unittest\n\ndef test_a():\n    raise unittest.SkipTest('no database here')\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"tests/test_good.py::test_red"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v", rep.Red, want)
	}
	if len(rep.Uncollected) != 1 || rep.Uncollected[0].File != "tests/test_skip.py" {
		t.Fatalf("uncollected = %+v, want the all-skipped file", rep.Uncollected)
	}
	for _, want := range []string{"all 1", "skipped", "no database here"} {
		if !strings.Contains(rep.Uncollected[0].Reason, want) {
			t.Fatalf("skip reason = %q, want %q", rep.Uncollected[0].Reason, want)
		}
	}
}

// A: Go all-skipped tests are named too.
func TestAllGoTestsSkippedReportsSkipReason(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "skip_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestSkipNoDB(t *testing.T) {\n\tt.Skip(\"LEVELUP_DSN not set or DB unreachable\")\n}\n")
	_, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck error = %v, want unjudgeable all-skipped", err)
	}
	for _, want := range []string{"all 1 changed tests were skipped", "LEVELUP_DSN not set or DB unreachable"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q", err, want)
		}
	}
}

// A: Node all-skipped tests are named too.
func TestAllNodeTestsSkippedReportsSkipReason(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "web/skip.test.js", "const { test } = require('node:test');\ntest('skip node', { skip: 'NODE_TEST_DSN not set' }, () => {});\n")
	_, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck error = %v, want unjudgeable all-skipped", err)
	}
	for _, want := range []string{"all 1 changed tests were skipped", "NODE_TEST_DSN not set"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q", err, want)
		}
	}
}

// B: non-test documents, helpers, fixtures and conftest are staged but never judged, reported or uncollected.
func TestRedCheckExcludesNonTestsButStagesSupportFiles(t *testing.T) {
	dir := redCheckRepo(t)
	site := filepath.Join(t.TempDir(), "pytest-site")
	writeFakePytestSite(t, site)
	t.Setenv("PYTHONPATH", site)
	writeFile(t, dir, "tests/__init__.py", "")
	writeFile(t, dir, "tests/plugin.py", "VALUE = 42\n")
	writeFile(t, dir, "tests/conftest.py", "import pytest\n")
	writeFile(t, dir, "tests/README.md", "# tests\n")
	writeFile(t, dir, "tests/fixtures/area-state.sh", "fixture\n")
	writeFile(t, dir, "tests/test_real.py",
		"from pathlib import Path\nfrom tests.plugin import VALUE\n\n"+
			"def test_real():\n    assert Path(__file__).parent.joinpath('fixtures', 'area-state.sh').read_text() == 'fixture\\n'\n    assert VALUE == 0\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"tests/test_real.py"}; !reflect.DeepEqual(rep.TestFiles, want) {
		t.Fatalf("test_files = %v, want only %v", rep.TestFiles, want)
	}
	if len(rep.Uncollected) != 0 {
		t.Fatalf("uncollected = %+v, want no non-test files", rep.Uncollected)
	}
	if want := []string{"tests/test_real.py::test_real"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v (helper/fixture staged)", rep.Red, want)
	}
	for _, absent := range []string{"plugin.py", "conftest.py", "README.md", "area-state.sh"} {
		if strings.Contains(rep.Suite, absent) {
			t.Fatalf("suite passed non-test %q to the runner: %s", absent, rep.Suite)
		}
	}
}

// C: only runnerless test-like files changed names them and does not advise an environment.
func TestOnlyUnknownRunnerTestFilesErrorNamesThem(t *testing.T) {
	dir := redCheckRepo(t)
	for _, file := range []string{"scripts/test-db.sh", "scripts/cleanup_test.sh", "scripts/suite.bats"} {
		writeFile(t, dir, file, "#!/bin/sh\nexit 0\n")
	}
	writeFile(t, dir, "tests/README.md", "# notes\n")
	writeFile(t, dir, "tests/fixtures/area-state.sh", "fixture\n")
	_, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck error = %v, want unjudgeable", err)
	}
	got := err.Error()
	for _, want := range []string{"none of the 3 changed test files has a runner tsp knows", "scripts/test-db.sh", "scripts/cleanup_test.sh", "scripts/suite.bats"} {
		if !strings.Contains(got, want) {
			t.Fatalf("error = %q, want %q", got, want)
		}
	}
	for _, absent := range []string{"inferred suite", "virtual environment", "README.md", "area-state.sh"} {
		if strings.Contains(got, absent) {
			t.Fatalf("error must not name %q: %s", absent, got)
		}
	}
}

// D: a linked worktree without its own environment uses the main worktree's same-relative environment; the
// editable .pth pointing at the main checkout cannot replace the judged copy, and a missing dependency stays
// unjudged with the environment named.
func TestLinkedWorktreeUsesMainEnvironment(t *testing.T) {
	mainRepo := t.TempDir()
	writeFile(t, mainRepo, ".gitignore", ".venv/\n")
	writeFile(t, mainRepo, "app.py", "def value():\n    return 1\n")
	runGitInTest(t, mainRepo, "init", "-q")
	runGitInTest(t, mainRepo, "add", "-A")
	runGitInTest(t, mainRepo, "commit", "-qm", "base")
	python := createVenvWithFakePytest(t, filepath.Join(mainRepo, ".venv"))
	out, err := exec.Command(python, "-c", "import sysconfig; print(sysconfig.get_path('purelib'))").CombinedOutput()
	if err != nil {
		t.Fatalf("locate main venv site-packages: %v\n%s", err, out)
	}
	site := strings.TrimSpace(string(out))
	if err := os.WriteFile(filepath.Join(site, "main_checkout.pth"), []byte(mainRepo+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The main checkout moves ahead of the worktree's base commit; importing it would hide the change's red test.
	writeFile(t, mainRepo, "app.py", "def value():\n    return 2\n")

	t.Run("judged with main environment", func(t *testing.T) {
		wt := filepath.Join(t.TempDir(), "wt")
		runGitInTest(t, mainRepo, "worktree", "add", "--detach", "-q", wt, "HEAD")
		writeFile(t, wt, "tests/test_env.py", "import app\n\n\ndef test_env():\n    assert app.value() == 2\n")
		rep, err := RedCheck(wt, "", 30*time.Second)
		if err != nil {
			t.Fatalf("RedCheck: %v", err)
		}
		if want := []string{"tests/test_env.py::test_env"}; !reflect.DeepEqual(rep.Red, want) {
			t.Fatalf("red = %v, want %v (suite=%q)", rep.Red, want, rep.Suite)
		}
		if !strings.Contains(rep.Suite, filepath.Join(mainRepo, ".venv", "bin", "python")) {
			t.Fatalf("suite = %q, want the main worktree's environment", rep.Suite)
		}
	})

	t.Run("missing dependency names environment", func(t *testing.T) {
		wt := filepath.Join(t.TempDir(), "wt")
		runGitInTest(t, mainRepo, "worktree", "add", "--detach", "-q", wt, "HEAD")
		writeFile(t, wt, "tests/test_missing.py", "import missing_dep_worktree_xyz\n\n\ndef test_missing():\n    pass\n")
		rep, err := RedCheck(wt, "", 30*time.Second)
		if err == nil || !IsNoOutcome(err) {
			t.Fatalf("RedCheck = %+v, %v; want unjudgeable missing dependency", rep, err)
		}
		if len(rep.Red) != 0 || len(rep.NewCode) != 0 {
			t.Fatalf("missing dependency must not be red/new_code: %+v", rep)
		}
		for _, want := range []string{"No module named 'missing_dep_worktree_xyz'", python} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want %q", err, want)
			}
		}
	})
}

// E: a missing Node module in the runner names the module and says dependencies are not installed.
func TestNodeMissingDependencyErrorNamesModule(t *testing.T) {
	dir := redCheckRepo(t)
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "npx"), []byte("#!/bin/sh\necho \"Error: Cannot find module 'next/jest'\" >&2\necho \"Require stack:\" >&2\necho \"- /repo/jest.config.js\" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeFile(t, dir, "package.json", "{\"scripts\":{\"test\":\"jest\"}}\n")
	writeFile(t, dir, "web/a.test.js", "test('x', () => {});\n")
	_, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck error = %v, want unjudgeable missing dependency", err)
	}
	for _, want := range []string{"next/jest", "dependencies are not installed"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q", err, want)
		}
	}
}
