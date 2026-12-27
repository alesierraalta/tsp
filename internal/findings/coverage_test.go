package findings_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/check"
	"github.com/alesierraalta/tsp/internal/findings"
)

func covRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	d := t.TempDir()
	command(t, d, "git", "init", "-q", "-b", "main")
	command(t, d, "git", "config", "user.email", "test@example.com")
	command(t, d, "git", "config", "user.name", "Test")
	put(t, d, "go.mod", "module example.com/cov\n\ngo 1.22\n")
	for p, body := range files {
		put(t, d, p, body)
	}
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "base")
	command(t, d, "git", "switch", "-q", "-c", "feat")
	return d
}

func covCommitAll(t *testing.T, dir, msg string) string {
	t.Helper()
	command(t, dir, "git", "add", "-A")
	command(t, dir, "git", "commit", "-qm", msg)
	return command(t, dir, "git", "rev-parse", "HEAD")
}

func covRegistryFiles(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	home := os.Getenv("TSP_HOME")
	err := filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(home, p)
		out[rel] = b
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertCoverageWroteNothing(t *testing.T, before map[string][]byte) {
	t.Helper()
	after := covRegistryFiles(t)
	if len(after) != len(before) {
		t.Fatalf("registry file set changed:\nbefore: %d files\nafter:  %d files", len(before), len(after))
	}
	for k, bv := range before {
		av, ok := after[k]
		if !ok || !bytes.Equal(bv, av) {
			t.Fatalf("registry file %s was modified by coverage check", k)
		}
	}
}

func registryPath(t *testing.T) string {
	t.Helper()
	home := os.Getenv("TSP_HOME")
	var found []string
	err := filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".json") {
			found = append(found, p)
		}
		return nil
	})
	if err != nil || len(found) != 1 {
		t.Fatalf("expected 1 registry file, got %v (err=%v)", found, err)
	}
	return found[0]
}

func askCoverage(t *testing.T, dir, base string) (findings.CoverageAnswer, int) {
	t.Helper()
	before := covRegistryFiles(t)
	ans, code := findings.Coverage(dir, base)
	assertCoverageWroteNothing(t, before)
	if ans.Exit != code {
		t.Fatalf("exit mismatch: ans.Exit=%d code=%d state=%s", ans.Exit, code, ans.State)
	}
	if ans.UncoveredFiles == nil {
		t.Fatalf("uncovered_files must be non-nil slice: %+v", ans)
	}
	if ans.UncommittedFiles == nil {
		t.Fatalf("uncommitted_files must be non-nil slice: %+v", ans)
	}
	return ans, code
}

func TestCoverageStatesAndZeroWitnessAndTestsDocs(t *testing.T) {
	d := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
	})
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitNothingToCover || ans.State != findings.CoverageNothingToCover {
		t.Fatalf("clean branch: exit=%d ans=%+v", code, ans)
	}
	if ans.Gate != "ask" || ans.GateReason == "" {
		t.Fatalf("expected default gate ask with reason: %+v", ans)
	}

	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "change a")
	ans, code = askCoverage(t, d, "")
	if code != findings.ExitNotCovered || ans.State != findings.CoverageNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"a.go"}) {
		t.Fatalf("no run: exit=%d ans=%+v", code, ans)
	}
	if strings.Contains(ans.Text(), "about tests only") {
		t.Fatalf("only a covered answer needs its scope: %q", ans.Text())
	}
	if !strings.Contains(ans.Message, "tsp findings record") {
		t.Fatalf("message must name next command: %q", ans.Message)
	}

	// Zero-witness round exits 1 but still books the round and covers the branch.
	put(t, d, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n")
	covCommitAll(t, d, "non-failing test")
	if out, rc := findings.Record(d, "", "", time.Minute); rc != 1 || !strings.Contains(out, "no defect witnesses recorded") {
		t.Fatalf("expected zero-witness exit 1: rc=%d out=%q", rc, out)
	}
	ans, code = askCoverage(t, d, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered || ans.Round != 1 {
		t.Fatalf("after zero-witness round: exit=%d ans=%+v", code, ans)
	}
	// "covered" is about tests: the reader is told so, and the JSON message stays as it was.
	const scope = "\nThis is about tests only. If a type check, linter or build you ran reported errors, tell the user, even if you think they are false.\n"
	if !strings.HasSuffix(ans.Text(), scope) || ans.Message != "covered by round 1" {
		t.Fatalf("covered answer: message=%q text=%q", ans.Message, ans.Text())
	}

	// Test-only and doc-only commits keep it covered.
	put(t, d, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { _ = A() }\n")
	put(t, d, "README.md", "# docs\n")
	covCommitAll(t, d, "tests and docs")
	ans, code = askCoverage(t, d, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("after test/doc commit: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageF1UncommittedAndHiddenEdits(t *testing.T) {
	d := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		"b.go": "package cov\n\nfunc B() int { return 1 }\n",
	})
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 7 }\n")
	covCommitAll(t, d, "feat a")
	findings.Record(d, "", "", time.Minute)

	// Plain uncommitted edit does not decide state, and is reported in uncommitted_files and text.
	put(t, d, "b.go", "package cov\n\nfunc B() int { return 99 }\n")
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("uncommitted edit must not decide state: exit=%d ans=%+v", code, ans)
	}
	if !slices.Equal(ans.UncommittedFiles, []string{"b.go"}) {
		t.Fatalf("expected uncommitted_files=[b.go], got %v", ans.UncommittedFiles)
	}
	if !strings.Contains(ans.Text(), `uncommitted: "b.go"`) {
		t.Fatalf("expected quoted uncommitted line in text, got:\n%s", ans.Text())
	}

	// Untracked production file also appears in uncommitted_files without changing state.
	put(t, d, "u.go", "package cov\n\nfunc U() int { return 1 }\n")
	ans, code = askCoverage(t, d, "")
	if code != findings.ExitCovered || !slices.Equal(ans.UncommittedFiles, []string{"b.go", "u.go"}) {
		t.Fatalf("untracked file: exit=%d ans=%+v", code, ans)
	}
	_ = os.Remove(filepath.Join(d, "u.go"))

	// assume-unchanged and skip-worktree edits leave committed HEAD covered (F1 no longer affects state).
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 777 }\n")
	command(t, d, "git", "update-index", "--assume-unchanged", "a.go")
	command(t, d, "git", "update-index", "--skip-worktree", "b.go")
	ans, code = askCoverage(t, d, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("hidden edits on committed HEAD: exit=%d ans=%+v", code, ans)
	}
	command(t, d, "git", "update-index", "--no-assume-unchanged", "a.go")
	command(t, d, "git", "update-index", "--no-skip-worktree", "b.go")
}

func TestCoverageF2MovedIdenticalHunks(t *testing.T) {
	base := "package cov\n\nfunc Run() {\n" +
		"\ta()\n\tb()\n\tc()\n\td()\n\te()\n\tf3()\n" +
		"\ta()\n\tb()\n\tc()\n\td()\n\te()\n\tf3()\n" +
		"\ta()\n\tb()\n\tc()\n\td()\n\te()\n\tf3()\n" +
		"}\n"
	// Variant 1: move single added line from after 1st c() to after 2nd c().
	d := covRepo(t, map[string]string{"a.go": base})
	pos1 := strings.Replace(base, "\tc()\n", "\tc()\n\tX()\n", 1)
	put(t, d, "a.go", pos1)
	covCommitAll(t, d, "add X at first c")
	findings.Record(d, "", "", time.Minute)

	pos2 := "package cov\n\nfunc Run() {\n" +
		"\ta()\n\tb()\n\tc()\n\td()\n\te()\n\tf3()\n" +
		"\ta()\n\tb()\n\tc()\n\tX()\n\td()\n\te()\n\tf3()\n" +
		"\ta()\n\tb()\n\tc()\n\td()\n\te()\n\tf3()\n" +
		"}\n"
	put(t, d, "a.go", pos2)
	covCommitAll(t, d, "move X to second c")
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"a.go"}) {
		t.Fatalf("F2 variant 1 (moved single hunk): exit=%d ans=%+v", code, ans)
	}

	// Variant 2: two identical hunks, one moved to a third identical spot.
	d2 := covRepo(t, map[string]string{"a.go": base})
	two1 := "package cov\n\nfunc Run() {\n" +
		"\ta()\n\tb()\n\tc()\n\tX()\n\td()\n\te()\n\tf3()\n" +
		"\ta()\n\tb()\n\tc()\n\tX()\n\td()\n\te()\n\tf3()\n" +
		"\ta()\n\tb()\n\tc()\n\td()\n\te()\n\tf3()\n" +
		"}\n"
	put(t, d2, "a.go", two1)
	covCommitAll(t, d2, "add two X")
	findings.Record(d2, "", "", time.Minute)

	two2 := "package cov\n\nfunc Run() {\n" +
		"\ta()\n\tb()\n\tc()\n\tX()\n\td()\n\te()\n\tf3()\n" +
		"\ta()\n\tb()\n\tc()\n\td()\n\te()\n\tf3()\n" +
		"\ta()\n\tb()\n\tc()\n\tX()\n\td()\n\te()\n\tf3()\n" +
		"}\n"
	put(t, d2, "a.go", two2)
	covCommitAll(t, d2, "move one X to third spot")
	ans, code = askCoverage(t, d2, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"a.go"}) {
		t.Fatalf("F2 variant 2 (two hunks, one moved): exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageF4ReRecordUpdatesCoverage(t *testing.T) {
	d := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		"b.go": "package cov\n\nfunc B() int { return 1 }\n",
	})
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "commit a")
	findings.Record(d, "", "", time.Minute)

	put(t, d, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
	covCommitAll(t, d, "commit b")
	if _, rc := findings.Record(d, "", "", time.Minute); rc == 2 {
		t.Fatal("re-record failed")
	}
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("F4 re-record must store coverage of the new commit it judged: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageF5DifferentBaseAndPartlyMergedIntoBase(t *testing.T) {
	// Stacked branches: main <- feat1 (a.go) <- feat2 (b.go).
	d := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		"b.go": "package cov\n\nfunc B() int { return 1 }\n",
	})
	command(t, d, "git", "switch", "-q", "-c", "feat1", "main")
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "feat1 a")
	command(t, d, "git", "switch", "-q", "-c", "feat2", "feat1")
	put(t, d, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
	covCommitAll(t, d, "feat2 b")
	findings.Record(d, "", "", time.Minute)

	ans, code := askCoverage(t, d, "feat1")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("F5 --base feat1: exit=%d ans=%+v", code, ans)
	}

	// Branch partly merged into main: merge feat1 (a.go) into main; feat2 (b.go) stays covered.
	command(t, d, "git", "switch", "-q", "main")
	command(t, d, "git", "merge", "-q", "--no-edit", "feat1")
	command(t, d, "git", "switch", "-q", "feat2")
	ans, code = askCoverage(t, d, "main")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered {
		t.Fatalf("partly merged into base: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageF6ForeignGitEnvDoesNotAffectLoad(t *testing.T) {
	d := covRepo(t, map[string]string{"a.go": "package cov\n\nfunc A() int { return 1 }\n"})
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "feat a")
	findings.Record(d, "", "", time.Minute)

	other := t.TempDir()
	command(t, other, "git", "init", "-q", "-b", "other")
	command(t, other, "git", "config", "user.email", "t@t")
	command(t, other, "git", "config", "user.name", "t")
	put(t, other, "x.go", "package x\n")
	covCommitAll(t, other, "other")

	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))

	ans, code := askCoverage(t, d, "")
	if code != findings.ExitCovered || ans.State != findings.CoverageCovered || ans.Branch != "feat" {
		t.Fatalf("F6 foreign GIT_* env leaked into load: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageDeletionRenameAndSubmoduleReporting(t *testing.T) {
	d := covRepo(t, map[string]string{"a.go": "package cov\n\nfunc A() int { return 1 }\n", "b.go": "package cov\n\nfunc B() int { return 1 }\n"})
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "feat a")
	findings.Record(d, "", "", time.Minute)

	// A committed production deletion is uncovered like any other production change.
	_ = os.Remove(filepath.Join(d, "b.go"))
	covCommitAll(t, d, "delete b")
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"b.go"}) {
		t.Fatalf("committed deletion: exit=%d ans=%+v", code, ans)
	}
	if len(ans.Submodules) != 0 || strings.Contains(ans.Text(), "TSP must run inside it") {
		t.Fatalf("delete without submodule must not report one: %+v", ans)
	}

	// A committed production rename counts both its names.
	dRen := covRepo(t, map[string]string{"a.go": "package cov\n\nfunc A() int { return 1 }\n"})
	put(t, dRen, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, dRen, "feat a")
	findings.Record(dRen, "", "", time.Minute)
	command(t, dRen, "git", "mv", "a.go", "b.go")
	covCommitAll(t, dRen, "rename a to b")
	ans, code = askCoverage(t, dRen, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"a.go", "b.go"}) {
		t.Fatalf("committed rename: exit=%d ans=%+v", code, ans)
	}

	// Uncommitted deletion and rename are listed as uncommitted production changes.
	dUn := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		"b.go": "package cov\n\nfunc B() int { return 1 }\n",
	})
	put(t, dUn, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, dUn, "feat a")
	findings.Record(dUn, "", "", time.Minute)
	_ = os.Remove(filepath.Join(dUn, "b.go"))
	ans, code = askCoverage(t, dUn, "")
	if code != findings.ExitCovered || !slices.Equal(ans.UncommittedFiles, []string{"b.go"}) {
		t.Fatalf("uncommitted deletion: exit=%d ans=%+v", code, ans)
	}

	// A committed submodule move is reported, never counted as production source.
	sub := t.TempDir()
	command(t, sub, "git", "init", "-q", "-b", "main")
	command(t, sub, "git", "config", "user.email", "t@t")
	command(t, sub, "git", "config", "user.name", "t")
	put(t, sub, "f.txt", "v1\n")
	s1 := covCommitAll(t, sub, "v1")
	put(t, sub, "f.txt", "v2\n")
	s2 := covCommitAll(t, sub, "v2")
	dSub := covRepo(t, map[string]string{"z.go": "package cov\n\nfunc Z() int { return 1 }\n"})
	command(t, dSub, "git", "update-index", "--add", "--cacheinfo", "160000,"+s1+",vendor/lib")
	command(t, dSub, "git", "clone", "-q", sub, "vendor/lib")
	command(t, dSub, "git", "-C", "vendor/lib", "checkout", "-q", s1)
	command(t, dSub, "git", "commit", "-qm", "add submodule")
	put(t, dSub, "z.go", "package cov\n\nfunc Z() int { return 2 }\n")
	covCommitAll(t, dSub, "feat z")
	findings.Record(dSub, "", "", time.Minute)
	command(t, dSub, "git", "update-index", "--add", "--cacheinfo", "160000,"+s2+",vendor/lib")
	command(t, dSub, "git", "commit", "-qm", "move submodule")
	ans, code = askCoverage(t, dSub, "")
	if code != findings.ExitCovered || !slices.Equal(ans.UncoveredFiles, []string{}) {
		t.Fatalf("submodule move left production coverage unchanged: exit=%d ans=%+v", code, ans)
	}
	if !slices.Equal(ans.Submodules, []string{"vendor/lib"}) {
		t.Fatalf("submodule move not reported: %+v", ans)
	}
	if !strings.Contains(ans.Text(), "vendor/lib") || !strings.Contains(ans.Text(), "TSP must run inside it") {
		t.Fatalf("submodule line missing: %q", ans.Text())
	}

	// An uncommitted dirty submodule is reported but stays out of uncommitted production files.
	dDirty := t.TempDir()
	t.Setenv("TSP_HOME", t.TempDir())
	command(t, dDirty, "git", "init", "-q", "-b", "main")
	command(t, dDirty, "git", "config", "user.email", "t@t")
	command(t, dDirty, "git", "config", "user.name", "t")
	put(t, dDirty, "go.mod", "module example.com/cov\n\ngo 1.22\n")
	put(t, dDirty, "a.go", "package cov\n\nfunc A() int { return 1 }\n")
	command(t, dDirty, "git", "add", "go.mod", "a.go")
	command(t, dDirty, "git", "update-index", "--add", "--cacheinfo", "160000,"+s1+",vendor/lib")
	command(t, dDirty, "git", "clone", "-q", sub, "vendor/lib")
	command(t, dDirty, "git", "-C", "vendor/lib", "checkout", "-q", s1)
	command(t, dDirty, "git", "commit", "-qm", "base")
	command(t, dDirty, "git", "switch", "-q", "-c", "feat")
	put(t, dDirty, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, dDirty, "feat a")
	findings.Record(dDirty, "", "", time.Minute)
	command(t, dDirty, "git", "update-index", "--add", "--cacheinfo", "160000,"+s2+",vendor/lib")
	ans, code = askCoverage(t, dDirty, "")
	if code != findings.ExitCovered {
		t.Fatalf("dirty submodule must not decide committed coverage: exit=%d ans=%+v", code, ans)
	}
	if !slices.Equal(ans.Submodules, []string{"vendor/lib"}) {
		t.Fatalf("dirty submodule not reported: %+v", ans)
	}
	if slices.Contains(ans.UncommittedFiles, "vendor/lib") {
		t.Fatalf("submodule path must not be counted as production source: %v", ans.UncommittedFiles)
	}

	// Untouched submodules stay silent.
	dClean := t.TempDir()
	t.Setenv("TSP_HOME", t.TempDir())
	command(t, dClean, "git", "init", "-q", "-b", "main")
	command(t, dClean, "git", "config", "user.email", "t@t")
	command(t, dClean, "git", "config", "user.name", "t")
	put(t, dClean, "go.mod", "module example.com/cov\n\ngo 1.22\n")
	put(t, dClean, "z.go", "package cov\n\nfunc Z() int { return 1 }\n")
	command(t, dClean, "git", "add", "go.mod", "z.go")
	command(t, dClean, "git", "update-index", "--add", "--cacheinfo", "160000,"+s1+",vendor/lib")
	command(t, dClean, "git", "clone", "-q", sub, "vendor/lib")
	command(t, dClean, "git", "-C", "vendor/lib", "checkout", "-q", s1)
	command(t, dClean, "git", "commit", "-qm", "base")
	command(t, dClean, "git", "switch", "-q", "-c", "feat")
	put(t, dClean, "z.go", "package cov\n\nfunc Z() int { return 2 }\n")
	covCommitAll(t, dClean, "feat z")
	findings.Record(dClean, "", "", time.Minute)
	ans, code = askCoverage(t, dClean, "")
	if code != findings.ExitCovered || len(ans.Submodules) != 0 || strings.Contains(ans.Text(), "TSP must run inside it") {
		t.Fatalf("untouched submodule must stay silent: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageF7SubmoduleIgnoredConfigDoesNotHideBump(t *testing.T) {
	sub := t.TempDir()
	command(t, sub, "git", "init", "-q", "-b", "main")
	command(t, sub, "git", "config", "user.email", "t@t")
	command(t, sub, "git", "config", "user.name", "t")
	put(t, sub, "f.txt", "v1\n")
	c1 := covCommitAll(t, sub, "v1")
	put(t, sub, "f.txt", "v2\n")
	c2 := covCommitAll(t, sub, "v2")

	d := covRepo(t, map[string]string{"a.go": "package cov\n"})
	command(t, d, "git", "update-index", "--add", "--cacheinfo", "160000,"+c1+",sub.go")
	command(t, d, "git", "commit", "-qm", "add submodule")
	findings.Record(d, "", "", time.Minute)

	command(t, d, "git", "config", "diff.ignoreSubmodules", "all")
	command(t, d, "git", "update-index", "--cacheinfo", "160000,"+c2+",sub.go")
	command(t, d, "git", "commit", "-qm", "bump submodule")

	ans, code := askCoverage(t, d, "")
	if code != findings.ExitNothingToCover || ans.State != findings.CoverageNothingToCover || len(ans.UncoveredFiles) != 0 {
		t.Fatalf("F7 a gitlink is not production source in the parent: exit=%d ans=%+v", code, ans)
	}
	if !slices.Equal(ans.Submodules, []string{"sub.go"}) {
		t.Fatalf("F7 submodule bump must be reported even under diff.ignoreSubmodules: got %v", ans.Submodules)
	}
	if !strings.Contains(ans.Text(), "sub.go") || !strings.Contains(ans.Text(), "TSP must run inside it") {
		t.Fatalf("F7 submodule line missing: %q", ans.Text())
	}
}

func TestCoverageD4QuotesNewlineFileNames(t *testing.T) {
	d := covRepo(t, map[string]string{"a.go": "package cov\n"})
	weird := "weird\nname.go"
	put(t, d, weird, "package cov\n\nfunc W() int { return 1 }\n")
	covCommitAll(t, d, "weird file")
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{weird}) {
		t.Fatalf("weird name: exit=%d ans=%+v", code, ans)
	}
	text := ans.Text()
	if !strings.Contains(text, `"weird\nname.go"`) {
		t.Fatalf("D4 expected quoted newline filename in text:\n%s", text)
	}
}

func TestCoverageRebaseThreeWaySquashAmendMergeAndMissingBlobs(t *testing.T) {
	orig := "package cov\n\n// l3\n// l4\n// l5\n// l6\n// l7\n// l8\n// l9\n// l10\nfunc A() int { return 1 }\n"
	d := covRepo(t, map[string]string{"a.go": orig})
	put(t, d, "a.go", strings.Replace(orig, "return 1", "return 42", 1))
	covCommitAll(t, d, "feat a")
	findings.Record(d, "", "", time.Minute)

	// Amend of message only -> covered.
	command(t, d, "git", "commit", "-q", "--amend", "-m", "feat a renamed")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitCovered {
		t.Fatalf("amend message: exit=%d ans=%+v", code, ans)
	}

	// Rebase with base touching same file far away -> covered via 3-way merge.
	command(t, d, "git", "switch", "-q", "main")
	far := strings.Replace(orig, "// l3\n", "// main-added-1\n// main-added-2\n// l3\n", 1)
	put(t, d, "a.go", far)
	covCommitAll(t, d, "main far edit")
	command(t, d, "git", "switch", "-q", "feat")
	command(t, d, "git", "rebase", "-q", "main")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitCovered {
		t.Fatalf("rebase far edit: exit=%d ans=%+v", code, ans)
	}

	// Merge of base touching unrelated file -> covered.
	command(t, d, "git", "switch", "-q", "main")
	put(t, d, "c.go", "package cov\n\nfunc C() int { return 3 }\n")
	covCommitAll(t, d, "main c")
	command(t, d, "git", "switch", "-q", "feat")
	command(t, d, "git", "merge", "-q", "--no-edit", "main")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitCovered {
		t.Fatalf("merge base: exit=%d ans=%+v", code, ans)
	}

	// Squash -> covered.
	put(t, d, "notes.md", "docs\n")
	covCommitAll(t, d, "docs")
	command(t, d, "git", "reset", "-q", "--soft", "main")
	command(t, d, "git", "commit", "-qm", "squashed")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitCovered {
		t.Fatalf("squash: exit=%d ans=%+v", code, ans)
	}

	// Blobs missing after gc when base touched the same file -> not_covered.
	command(t, d, "git", "reflog", "expire", "--expire=now", "--all")
	command(t, d, "git", "gc", "-q", "--prune=now")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitNotCovered {
		t.Fatalf("missing blobs after rebase+gc on same file: exit=%d ans=%+v", code, ans)
	}

	// Blobs missing after gc when base did NOT touch the file -> still covered (HEAD blob matches).
	dNoTouch := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		"b.go": "package cov\n\nfunc B() int { return 1 }\n",
	})
	put(t, dNoTouch, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, dNoTouch, "feat a")
	findings.Record(dNoTouch, "", "", time.Minute)
	command(t, dNoTouch, "git", "switch", "-q", "main")
	put(t, dNoTouch, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
	covCommitAll(t, dNoTouch, "main b")
	command(t, dNoTouch, "git", "switch", "-q", "feat")
	command(t, dNoTouch, "git", "rebase", "-q", "main")
	command(t, dNoTouch, "git", "reflog", "expire", "--expire=now", "--all")
	command(t, dNoTouch, "git", "gc", "-q", "--prune=now")
	if ans, code := askCoverage(t, dNoTouch, ""); code != findings.ExitCovered {
		t.Fatalf("untouched file after rebase+gc must stay covered: exit=%d ans=%+v", code, ans)
	}

	// Rebase with base touching adjacent line -> conflict -> not_covered.
	dAdj := covRepo(t, map[string]string{"a.go": orig})
	put(t, dAdj, "a.go", strings.Replace(orig, "return 1", "return 42", 1))
	covCommitAll(t, dAdj, "feat a")
	findings.Record(dAdj, "", "", time.Minute)
	command(t, dAdj, "git", "switch", "-q", "main")
	put(t, dAdj, "a.go", strings.Replace(orig, "// l10\n", "// main-adjacent\n", 1))
	covCommitAll(t, dAdj, "main adjacent")
	command(t, dAdj, "git", "switch", "-q", "feat")
	command(t, dAdj, "git", "reset", "-q", "--hard", "main")
	put(t, dAdj, "a.go", strings.Replace(strings.Replace(orig, "// l10\n", "// main-adjacent\n", 1), "return 1", "return 42", 1))
	covCommitAll(t, dAdj, "resolved adjacent")
	if ans, code := askCoverage(t, dAdj, ""); code != findings.ExitNotCovered {
		t.Fatalf("rebase adjacent line must be not_covered: exit=%d ans=%+v", code, ans)
	}

	// Overlapping edit (conflict resolved to different code) -> not_covered.
	dOv := covRepo(t, map[string]string{"a.go": orig})
	put(t, dOv, "a.go", strings.Replace(orig, "return 1", "return 42", 1))
	covCommitAll(t, dOv, "feat a")
	findings.Record(dOv, "", "", time.Minute)
	command(t, dOv, "git", "switch", "-q", "main")
	put(t, dOv, "a.go", strings.Replace(orig, "return 1", "return 99", 1))
	covCommitAll(t, dOv, "main overlap")
	command(t, dOv, "git", "switch", "-q", "feat")
	command(t, dOv, "git", "reset", "-q", "--hard", "main")
	put(t, dOv, "a.go", strings.Replace(orig, "return 1", "return 42 + 99", 1))
	covCommitAll(t, dOv, "resolved overlap")
	if ans, code := askCoverage(t, dOv, ""); code != findings.ExitNotCovered {
		t.Fatalf("overlapping edit must be not_covered: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageModeSymlinkDeleteRestoreRevertAndBinary(t *testing.T) {
	d := covRepo(t, map[string]string{
		"a.go":      "package cov\n\nfunc A() int { return 1 }\n",
		"b.go":      "package cov\n\nfunc B() int { return 1 }\n",
		"script.sh": "#!/bin/sh\necho hi\n",
	})
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	put(t, d, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
	covCommitAll(t, d, "round 1")
	findings.Record(d, "", "", time.Minute)

	// F3: revert b.go to base after round -> not_covered saying "changed since round 1".
	put(t, d, "b.go", "package cov\n\nfunc B() int { return 1 }\n")
	covCommitAll(t, d, "revert b")
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"b.go"}) || !strings.Contains(ans.Message, "changed since round 1") {
		t.Fatalf("F3 revert: exit=%d ans=%+v", code, ans)
	}
	put(t, d, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
	covCommitAll(t, d, "restore b")

	// Mode-only change -> not_covered.
	if err := os.Chmod(filepath.Join(d, "script.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	covCommitAll(t, d, "chmod script")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"script.sh"}) {
		t.Fatalf("mode-only change: exit=%d ans=%+v", code, ans)
	}

	// Deleted then restored -> not_covered.
	_ = os.Remove(filepath.Join(d, "script.sh"))
	covCommitAll(t, d, "delete script")
	findings.Record(d, "", "", time.Minute)
	put(t, d, "script.sh", "#!/bin/sh\necho hi\n")
	if err := os.Chmod(filepath.Join(d, "script.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	covCommitAll(t, d, "restore script")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"script.sh"}) {
		t.Fatalf("deleted then restored: exit=%d ans=%+v", code, ans)
	}

	// Symlink retarget -> not_covered.
	if err := os.Symlink("a.go", filepath.Join(d, "link.go")); err != nil {
		t.Fatal(err)
	}
	covCommitAll(t, d, "add symlink")
	findings.Record(d, "", "", time.Minute)
	_ = os.Remove(filepath.Join(d, "link.go"))
	if err := os.Symlink("b.go", filepath.Join(d, "link.go")); err != nil {
		t.Fatal(err)
	}
	covCommitAll(t, d, "retarget symlink")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"link.go"}) {
		t.Fatalf("symlink retarget: exit=%d ans=%+v", code, ans)
	}

	// Binary file when base also touched it -> not_covered.
	dBin := covRepo(t, map[string]string{"bin.go": "package cov\n\x00v1\n"})
	put(t, dBin, "bin.go", "package cov\n\x00v1\n// feat\n")
	covCommitAll(t, dBin, "feat bin")
	findings.Record(dBin, "", "", time.Minute)
	command(t, dBin, "git", "switch", "-q", "main")
	put(t, dBin, "bin.go", "// main\npackage cov\n\x00v1\n")
	covCommitAll(t, dBin, "main bin")
	command(t, dBin, "git", "switch", "-q", "feat")
	command(t, dBin, "git", "reset", "-q", "--hard", "main")
	put(t, dBin, "bin.go", "// main\npackage cov\n\x00v1\n// feat\n")
	covCommitAll(t, dBin, "rebased bin")
	if ans, code := askCoverage(t, dBin, ""); code != findings.ExitNotCovered {
		t.Fatalf("binary file 3-way must be not_covered: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageOldRegistryAndUnknownCases(t *testing.T) {
	// 1. Detached HEAD -> unknown.
	d := covRepo(t, map[string]string{"a.go": "package cov\n\nfunc A() int { return 1 }\n"})
	command(t, d, "git", "checkout", "-q", "--detach")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitUnknown || ans.State != findings.CoverageUnknown {
		t.Fatalf("detached HEAD: exit=%d ans=%+v", code, ans)
	}
	command(t, d, "git", "switch", "-q", "feat")

	// 2. Old registry without coverage field -> unknown (even when End commit still exists).
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "feat a")
	findings.Record(d, "", "", time.Minute)
	regFile := registryPath(t)
	raw, _ := os.ReadFile(regFile)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	round0 := doc["loop"].(map[string]any)["rounds"].([]any)[0].(map[string]any)
	delete(round0, "coverage")
	stripped, _ := json.MarshalIndent(doc, "", "  ")
	_ = os.WriteFile(regFile, stripped, 0o600)
	if ans, code := askCoverage(t, d, ""); code != findings.ExitUnknown || ans.State != findings.CoverageUnknown {
		t.Fatalf("old registry without coverage field must be unknown: exit=%d ans=%+v", code, ans)
	}

	// 3. Corrupt registry -> unknown even on clean tree.
	_ = os.WriteFile(regFile, []byte("{broken"), 0o600)
	command(t, d, "git", "reset", "-q", "--hard", "main")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitUnknown || ans.State != findings.CoverageUnknown {
		t.Fatalf("corrupt registry: exit=%d ans=%+v", code, ans)
	}

	// 4. No base branch found -> unknown.
	noBase := t.TempDir()
	t.Setenv("TSP_HOME", t.TempDir())
	command(t, noBase, "git", "init", "-q", "-b", "topic")
	command(t, noBase, "git", "config", "user.email", "t@t")
	command(t, noBase, "git", "config", "user.name", "t")
	put(t, noBase, "a.go", "package cov\n")
	covCommitAll(t, noBase, "init")
	if ans, code := askCoverage(t, noBase, ""); code != findings.ExitUnknown || !strings.Contains(ans.Message, "--base") {
		t.Fatalf("no base: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageMultiRoundScopeAndPartialSince(t *testing.T) {
	// Explicit partial --since -> Scoped -> unknown.
	d := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		"b.go": "package cov\n\nfunc B() int { return 1 }\n",
	})
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	mid := covCommitAll(t, d, "commit a")
	put(t, d, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
	covCommitAll(t, d, "commit b")
	findings.Record(d, "", mid, time.Minute)
	if ans, code := askCoverage(t, d, ""); code != findings.ExitUnknown || ans.State != findings.CoverageUnknown {
		t.Fatalf("partial --since: exit=%d ans=%+v", code, ans)
	}

	// Round 1 covers {a.go, b.go}; fix changes a.go; next opens Pending; Round 2 covers fix -> covered.
	d2 := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		"b.go": "package cov\n\nfunc B() int { return 1 }\n",
	})
	put(t, d2, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	put(t, d2, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
	put(t, d2, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(\"bad\") } }\n")
	covCommitAll(t, d2, "round 1")
	if _, rc := findings.Record(d2, "", "", time.Minute); rc != 0 {
		t.Fatalf("round 1 rc=%d", rc)
	}
	put(t, d2, "a.go", "package cov\n\nfunc A() int { return 2 }\nfunc helper() int { return 3 }\n")
	covCommitAll(t, d2, "fix a")
	if nextAns, nextCode := findings.Next(d2, time.Minute); nextCode != 1 || nextAns.Next != findings.NextTSP {
		t.Fatalf("expected next=tsp: code=%d ans=%+v", nextCode, nextAns)
	}
	findings.Record(d2, "", "", time.Minute)
	if ans, code := askCoverage(t, d2, ""); code != findings.ExitCovered || ans.Round != 2 {
		t.Fatalf("after round 2: exit=%d ans=%+v", code, ans)
	}

	// Round 1 missing b.go; Round 2 only looks at a.go's fix -> b.go stays uncovered.
	d3 := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
		"b.go": "package cov\n\nfunc B() int { return 1 }\n",
	})
	put(t, d3, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	put(t, d3, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
	put(t, d3, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(\"bad\") } }\n")
	covCommitAll(t, d3, "round 1")
	findings.Record(d3, "", "", time.Minute)
	regFile := registryPath(t)
	raw, _ := os.ReadFile(regFile)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	round0 := doc["loop"].(map[string]any)["rounds"].([]any)[0].(map[string]any)
	covMap := round0["coverage"].(map[string]any)
	delete(covMap["entries"].(map[string]any), "b.go")
	b, _ := json.MarshalIndent(doc, "", "  ")
	_ = os.WriteFile(regFile, b, 0o600)

	put(t, d3, "a.go", "package cov\n\nfunc A() int { return 2 }\nfunc helper() int { return 3 }\n")
	covCommitAll(t, d3, "fix a only")
	if nextAns, _ := findings.Next(d3, time.Minute); nextAns.Next != findings.NextTSP {
		t.Fatalf("expected next=tsp: %+v", nextAns)
	}
	findings.Record(d3, "", "", time.Minute)
	if ans, code := askCoverage(t, d3, ""); code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"b.go"}) {
		t.Fatalf("round 2 must not claim uncovered b.go: exit=%d ans=%+v", code, ans)
	}
}

func TestCoverageGateWaiverOptOutAndLinkedWorktree(t *testing.T) {
	d := covRepo(t, map[string]string{"pkg/a.go": "package pkg\n\nfunc A() int { return 1 }\n"})
	put(t, d, "pkg/a.go", "package pkg\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "change a")

	put(t, d, ".tsp.json", `{"gate":"never"}`+"\n")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitNotCovered || ans.Gate != "none" {
		t.Fatalf("gate never: exit=%d ans=%+v", code, ans)
	}
	put(t, d, ".tsp.json", `{"gate":"always"}`+"\n")
	put(t, d, ".no-testing-gate", "")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitUnknown || !ans.OptOut || ans.Gate != "required" {
		t.Fatalf("gate always + opt-out: exit=%d ans=%+v", code, ans)
	}
	put(t, d, ".tsp.json", `{"gate":"ask"}`+"\n")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitNotCovered || !ans.OptOut || ans.Gate != "ask" {
		t.Fatalf("gate ask + opt-out: exit=%d ans=%+v", code, ans)
	}
	_ = os.Remove(filepath.Join(d, ".no-testing-gate"))
	_ = os.Remove(filepath.Join(d, ".tsp.json"))

	t.Setenv("TSP_GENTLE_OBSERVATION", "pi-session-gentle-active")
	if ans, code := askCoverage(t, d, ""); code != findings.ExitNotCovered || ans.Gate != "required" {
		t.Fatalf("gentle signal: exit=%d ans=%+v", code, ans)
	}
	t.Setenv("TSP_GENTLE_OBSERVATION", "")

	linked := filepath.Join(t.TempDir(), "wt-cov")
	command(t, d, "git", "worktree", "add", "-q", "-b", "wt-cov", linked, "main")
	put(t, linked, "pkg/a.go", "package pkg\n\nfunc A() int { return 9 }\n")
	covCommitAll(t, linked, "wt change")
	findings.Record(linked, "", "", time.Minute)
	if ans, code := askCoverage(t, filepath.Join(linked, "pkg"), ""); code != findings.ExitCovered || ans.Branch != "wt-cov" {
		t.Fatalf("linked worktree subdir: exit=%d ans=%+v", code, ans)
	}
}

func TestCoveragePendingRoundDoesNotCoverCommitAfterPending(t *testing.T) {
	t.Run("normal pending round", func(t *testing.T) {
		d := covRepo(t, map[string]string{
			"a.go": "package cov\n\nfunc A() int { return 1 }\n",
			"b.go": "package cov\n\nfunc B() int { return 1 }\n",
			"c.go": "package cov\n\nfunc C() int { return 1 }\n",
		})
		put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		put(t, d, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(\"bad\") } }\n")
		covCommitAll(t, d, "round 1")
		if _, rc := findings.Record(d, "", "", time.Minute); rc != 0 {
			t.Fatalf("round 1 rc=%d", rc)
		}
		put(t, d, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
		covCommitAll(t, d, "fix b")
		if n, code := findings.Next(d, time.Minute); code != 1 || n.Next != findings.NextTSP {
			t.Fatalf("expected next=tsp for b.go: code=%d ans=%+v", code, n)
		}
		// Commit c.go after next pinned Pending at the b.go commit, before record runs.
		put(t, d, "c.go", "package cov\n\nfunc C() int { return 2 }\n")
		covCommitAll(t, d, "unattacked c")
		if _, rc := findings.Record(d, "", "", time.Minute); rc == 2 {
			t.Fatal("round 2 record failed")
		}
		ans, code := askCoverage(t, d, "")
		if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"c.go"}) {
			t.Fatalf("pending round 2 must not cover c.go committed after Pending: exit=%d ans=%+v", code, ans)
		}
	})

	t.Run("second pass pending round", func(t *testing.T) {
		d := covRepo(t, map[string]string{
			"a.go": "package cov\n\nfunc A() int { return 1 }\n",
			"b.go": "package cov\n\nfunc B() int { return 1 }\n",
		})
		enableSecondPass(t)
		put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		put(t, d, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n")
		covCommitAll(t, d, "round 1")
		if _, rc := findings.Record(d, "", "", time.Minute); rc != 1 {
			t.Fatalf("round 1 rc=%d", rc)
		}
		if n, code := findings.Next(d, time.Minute); code != 1 || n.Next != findings.NextTSP {
			t.Fatalf("expected second pass tsp: code=%d ans=%+v", code, n)
		}
		// Commit b.go after second pass asked for unchanged round-1 code.
		put(t, d, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
		covCommitAll(t, d, "unattacked b")
		if _, rc := findings.Record(d, "", "", time.Minute); rc == 2 {
			t.Fatal("round 2 record failed")
		}
		ans, code := askCoverage(t, d, "")
		if code != findings.ExitNotCovered || !slices.Equal(ans.UncoveredFiles, []string{"b.go"}) {
			t.Fatalf("second-pass round 2 must not cover b.go committed after Pending: exit=%d ans=%+v", code, ans)
		}
	})

	t.Run("test-only commit after pending stays covered", func(t *testing.T) {
		d := covRepo(t, map[string]string{
			"a.go": "package cov\n\nfunc A() int { return 1 }\n",
			"b.go": "package cov\n\nfunc B() int { return 1 }\n",
		})
		put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
		put(t, d, "a_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 2 { t.Fatal(\"bad\") } }\n")
		covCommitAll(t, d, "round 1")
		if _, rc := findings.Record(d, "", "", time.Minute); rc != 0 {
			t.Fatalf("round 1 rc=%d", rc)
		}
		put(t, d, "b.go", "package cov\n\nfunc B() int { return 2 }\n")
		covCommitAll(t, d, "fix b")
		if n, code := findings.Next(d, time.Minute); code != 1 || n.Next != findings.NextTSP {
			t.Fatalf("expected next=tsp for b.go: code=%d ans=%+v", code, n)
		}
		put(t, d, "b_test.go", "package cov\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n")
		covCommitAll(t, d, "test only")
		if _, rc := findings.Record(d, "", "", time.Minute); rc == 2 {
			t.Fatal("round 2 record failed")
		}
		if ans, code := askCoverage(t, d, ""); code != findings.ExitCovered || ans.Round != 2 {
			t.Fatalf("test-only commit after Pending must stay covered: exit=%d ans=%+v", code, ans)
		}
	})
}

func TestCoverageWaiverMatchesCommittedHeadNotWorkingTree(t *testing.T) {
	d := covRepo(t, map[string]string{
		"a.go": "package cov\n\nfunc A() int { return 1 }\n",
	})
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	covCommitAll(t, d, "feat a")

	res := check.Run(d, check.Deps{Base: "main", Waive: "refactor only"})
	if res.Exit != 0 {
		t.Fatalf("check waive failed: %+v", res)
	}
	command(t, d, "git", "add", ".tsp-waiver.json")
	command(t, d, "git", "commit", "-qm", "commit waiver")

	// Uncommitted edit must not hide a valid waiver for committed HEAD.
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 999 }\n")
	ans, code := askCoverage(t, d, "")
	if code != findings.ExitNotCovered || !ans.Waiver || ans.WaiverReason != "refactor only" {
		t.Fatalf("dirty working tree hid HEAD waiver: exit=%d ans=%+v", code, ans)
	}

	// Uncommitted revert matching a stale waiver must not report HEAD as waived.
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 999 }\n")
	covCommitAll(t, d, "commit unwaived change")
	put(t, d, "a.go", "package cov\n\nfunc A() int { return 2 }\n")
	ans, code = askCoverage(t, d, "")
	if code != findings.ExitNotCovered || ans.Waiver {
		t.Fatalf("dirty working tree faked waiver for unwaived HEAD: exit=%d ans=%+v", code, ans)
	}
}
