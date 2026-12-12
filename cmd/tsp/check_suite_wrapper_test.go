package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wrapperRepo is a repository whose HEAD holds a Go module with one defect and a wrapper script, and whose
// working tree carries the fix and the test that pins it. The wrapper asks git where it runs first, which is the
// question that failed when tsp judged a tree with no .git (#653), and it names the git directory so a test can
// tell tsp's own tree from a repository the parent environment pointed at (#653 review 1).
func wrapperRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeIn(t, dir, "go.mod", "module example.com/wrapper\n\ngo 1.21\n")
	writeIn(t, dir, "order.go", "package wrapper\n\nfunc Order() string { return \"cab\" }\n")
	writeIn(t, dir, "run-suite.sh", "#!/bin/sh\nset -eu\nif [ -n \"${WRAPPER_MARKER:-}\" ]; then : > \"$WRAPPER_MARKER\"; fi\nW=\"$(git rev-parse --show-toplevel)\"\necho \"TOPLEVEL=$W\"\necho \"GITDIR=$(git rev-parse --git-dir)\"\ncd \"$W\"\ngo test -v ./...\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "order.go", "package wrapper\n\nfunc Order() string { return \"abc\" }\n")
	writeIn(t, dir, "order_test.go", "package wrapper\n\nimport \"testing\"\n\nfunc TestOrder(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	return dir
}

// linkedWorktree adds a detached worktree of repo holding its working tree, and removes it when the test ends.
func linkedWorktree(t *testing.T, repo string) string {
	t.Helper()
	wt := filepath.Join(t.TempDir(), "wt")
	gitIn(t, repo, "worktree", "add", "--detach", wt, "HEAD")
	t.Cleanup(func() {
		out, err := exec.Command("git", "-C", repo, "worktree", "remove", "--force", wt).CombinedOutput()
		if err != nil {
			t.Logf("git worktree remove: %v\n%s", err, out)
		}
	})
	return wt
}

func worktreeList(t *testing.T, repo string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "worktree", "list", "--porcelain").CombinedOutput()
	if err != nil {
		t.Fatalf("git worktree list: %v\n%s", err, out)
	}
	return string(out)
}

func statusOf(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "-uall").CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v\n%s", err, out)
	}
	return string(out)
}

// indexOf is the staged content of a repository, so a run that writes the operator's index is visible even when
// the resulting paths and status stay the same.
func indexOf(t *testing.T, dir string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatalf("reading the index: %v", err)
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// suiteVerdict is the verdict object a host reads plus the field that names an unjudgeable suite and its cause.
type suiteVerdict struct {
	Decision    string `json:"decision"`
	Debt        string `json:"debt"`
	Reason      string `json:"reason"`
	Exit        int    `json:"exit"`
	Unjudgeable bool   `json:"unjudgeable"`
	Detail      string `json:"detail"`
}

func readSuiteVerdict(t *testing.T, out string) suiteVerdict {
	t.Helper()
	var v suiteVerdict
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &v); err != nil {
		t.Fatalf("the verdict must be one JSON object: %v in %q", err, out)
	}
	return v
}

// A wrapper that asks git where it runs is answered about the tree tsp judges, from a plain checkout and from a
// linked worktree alike; neither run leaves a worktree behind or changes the operator's tree.
func TestCheckSuiteWrapperFindsGitInTheJudgedTree(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	for name, inWorktree := range map[string]bool{"plain checkout": false, "linked worktree": true} {
		t.Run(name, func(t *testing.T) {
			repo := wrapperRepo(t)
			cwd := repo
			if inWorktree {
				cwd = linkedWorktree(t, repo)
				writeIn(t, cwd, "order.go", "package wrapper\n\nfunc Order() string { return \"abc\" }\n")
				writeIn(t, cwd, "order_test.go", "package wrapper\n\nimport \"testing\"\n\nfunc TestOrder(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
			}
			beforeWorktrees, beforeStatus := worktreeList(t, repo), statusOf(t, cwd)

			code, out, errOut := runCheckCapturing(t, "--cwd", cwd, "--suite", "sh run-suite.sh", "--json")
			if code != 1 {
				t.Fatalf("a wrapper tsp cannot read test by test is a debt: code=%d stdout=%q stderr=%q", code, out, errOut)
			}
			if strings.Contains(out, "not a git repository") {
				t.Fatalf("the judged tree must carry a git identity:\n%s", out)
			}
			if !strings.Contains(out, "TOPLEVEL=") {
				t.Fatalf("the wrapper's git call must run in the judged tree:\n%s", out)
			}
			// The answer must be tsp's own tree, not the checkout the operator is working in.
			if strings.Contains(out, "TOPLEVEL="+repo) || strings.Contains(out, "TOPLEVEL="+cwd) {
				t.Fatalf("git must answer about the tree tsp judges, never the operator's checkout:\n%s", out)
			}

			if after := worktreeList(t, repo); after != beforeWorktrees {
				t.Fatalf("the run must leave no stray worktree:\nbefore:\n%s\nafter:\n%s", beforeWorktrees, after)
			}
			if after := statusOf(t, cwd); after != beforeStatus {
				t.Fatalf("the run must not change the operator's tree:\nbefore:\n%s\nafter:\n%s", beforeStatus, after)
			}
		})
	}
}

// A wrapper that runs one of the supported runners is judged test by test when the caller declares that runner,
// so the new test that fails on base's code is a witness.
func TestCheckSuiteWrapperDeclaredRunnerJudgesTheNewTest(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "sh run-suite.sh", "--suite-runner", "go test")
	if code != 0 {
		t.Fatalf("the new test fails on base's code, so the change is settled: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "1 new test(s) fail on HEAD's code") || !strings.Contains(out, "example.com/wrapper.TestOrder") {
		t.Fatalf("the declared runner must yield per-test outcomes:\n%s", out)
	}
}

// Without the declaration tsp does not guess the runner: the whole suite stays one result and the change is
// reported as one it could not judge, which is the documented behavior the fix keeps.
func TestCheckSuiteWrapperWithoutADeclaredRunnerIsUnjudgeable(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "sh run-suite.sh")
	if code != 1 {
		t.Fatalf("an unreadable wrapper is a debt: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "could not be judged") {
		t.Fatalf("an undeclared wrapper must keep the cannot-judge answer:\n%s", out)
	}
	if strings.Contains(out, "new test(s) fail on HEAD's code") {
		t.Fatalf("tsp must not guess the wrapper's runner:\n%s", out)
	}
}

// The JSON verdict names an unjudgeable suite and carries the failure text, while the fields a host already
// parses keep the values they always had.
func TestCheckJSONNamesTheUnjudgeableCause(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "sh -c 'echo BOOM-not-a-report; exit 1'", "--json")
	if code != 1 {
		t.Fatalf("a suite with no per-test report is a debt: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	v := readSuiteVerdict(t, out)
	if v.Decision != "ask" || v.Exit != 1 {
		t.Fatalf("the existing fields keep their values: %+v", v)
	}
	if !strings.Contains(v.Reason, "no gate is declared") {
		t.Fatalf("reason still says what decided the gate: %q", v.Reason)
	}
	if !v.Unjudgeable {
		t.Fatalf("an unjudgeable suite must be named as one: %+v", v)
	}
	// The cause alone: the verdict text around it — the changed files, the notes — is not the detail (#653
	// review 1, finding 7).
	if !strings.HasPrefix(v.Detail, "the new tests could not be judged: ") {
		t.Fatalf("detail must start at the cause: %q", v.Detail)
	}
	if strings.Contains(v.Detail, "production source file(s) changed") {
		t.Fatalf("detail must not repeat the verdict text: %q", v.Detail)
	}
	for _, want := range []string{"the new tests could not be judged", "BOOM-not-a-report"} {
		if !strings.Contains(v.Detail, want) {
			t.Fatalf("detail must carry %q: %q", want, v.Detail)
		}
	}
}

// A repository that declares never does not block on a debt it could not judge, and the debt it does not block is
// still named as unjudgeable with its cause: the exit is the gate's answer, the cause is the verdict's, and never
// reads as "nothing happened" only because the detail still says what could not be judged (#660 item 4).
func TestCheckGateNeverStillNamesAnUnjudgeableSuite(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)
	writeIn(t, repo, ".tsp.json", `{"gate":"never"}`)
	gitIn(t, repo, "add", ".tsp.json")
	gitIn(t, repo, "commit", "-qm", "gate never")

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "sh -c 'echo BOOM-not-a-report; exit 1'", "--json")
	v := readSuiteVerdict(t, out)
	if code != 0 || v.Decision != "none" || v.Exit != 0 {
		t.Fatalf("never is the repository's own answer: code=%d %+v\nstderr=%q", code, v, errOut)
	}
	if !strings.Contains(v.Reason, "gate never") {
		t.Fatalf("the reason must name the declaration that decided it: %q", v.Reason)
	}
	if !v.Unjudgeable || !strings.Contains(v.Detail, "the new tests could not be judged: ") || !strings.Contains(v.Detail, "BOOM-not-a-report") {
		t.Fatalf("the debt it does not block must keep its cause: %+v", v)
	}
}

// The new flag is refused when it has no wrapper to read, or names a runner tsp cannot read, before any tree is
// built: a typo must not become the documented cannot-judge answer.
func TestCheckSuiteRunnerRefusesAnIncompleteDeclaration(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"without --suite", []string{"--cwd", repo, "--suite-runner", "go test"}, "--suite"},
		{"unknown runner", []string{"--cwd", repo, "--suite", "sh run-suite.sh", "--suite-runner", "mystery test"}, "mystery test"},
		{"wrapper around a report that names no file", []string{"--cwd", repo, "--suite", "sh run-suite.sh", "--suite-runner", "node --test"}, "names no test file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{}, tc.args...)
			args = append(args, "--json")
			code, out, errOut := runCheckCapturing(t, args...)
			if code != 2 || !strings.Contains(out, tc.want) {
				t.Fatalf("code=%d stdout=%q stderr=%q, want a refusal naming %q", code, out, errOut, tc.want)
			}
		})
	}
}

// The refusal through the plain text path goes to stderr, the way every other refused flag does, and it runs
// nothing at all: the wrapper writes a marker the moment it starts, so a refusal that let the suite run shows up
// here instead of being assumed from a file the fixture always holds (#656).
func TestCheckSuiteRunnerRefusalOnTheTextPath(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)
	marker := filepath.Join(t.TempDir(), "wrapper-ran")
	t.Setenv("WRAPPER_MARKER", marker)
	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "sh run-suite.sh", "--suite-runner", "node --test")
	if code != 2 || strings.TrimSpace(out) != "" || !strings.Contains(errOut, "names no test file") {
		t.Fatalf("code=%d stdout=%q stderr=%q, want the refusal on stderr", code, out, errOut)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("the refusal must run nothing: the wrapper ran and wrote %s", marker)
	}
}

// A parent that names a repository must not redirect the check: a pre-commit hook exports GIT_DIR, GIT_WORK_TREE
// and GIT_INDEX_FILE, and with them the tree tsp judges, the tree it archives as the base and the wrapper's own
// git would answer about — and write — the checkout the operator happens to have there instead of the one --cwd
// names (#653 review 1, finding 4).
func TestCheckIgnoresARepositoryTheParentNames(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)
	other := wrapperRepo(t)
	writeIn(t, other, "only-in-other.txt", "other\n")
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "commit", "-qm", "other")
	beforeStatus, beforeIndex := statusOf(t, other), indexOf(t, other)
	beforeWorktrees := worktreeList(t, other)

	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "sh run-suite.sh", "--json")
	if code != 1 {
		t.Fatalf("the wrapper is unreadable here, so the change is a debt: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	v := readSuiteVerdict(t, out)
	for _, want := range []string{"TOPLEVEL=", "GITDIR=."} {
		if !strings.Contains(v.Detail, want) {
			t.Fatalf("the wrapper's git must answer about the judged tree: detail=%q", v.Detail)
		}
	}
	if strings.Contains(v.Detail, other) || strings.Contains(v.Detail, filepath.Join(other, ".git")) {
		t.Fatalf("the other repository must never be read:\n%s", v.Detail)
	}
	if after := statusOf(t, other); after != beforeStatus {
		t.Fatalf("the other repository must not change:\nbefore:\n%s\nafter:\n%s", beforeStatus, after)
	}
	if after := indexOf(t, other); after != beforeIndex {
		t.Fatalf("the other repository's index must not change: %s -> %s", beforeIndex, after)
	}
	if after := worktreeList(t, other); after != beforeWorktrees {
		t.Fatalf("the other repository gained a worktree:\nbefore:\n%s\nafter:\n%s", beforeWorktrees, after)
	}
}

// declaredWrapperRepo is a repository whose HEAD carries a wrapper that reports only the tail of its failures,
// the way a review-grepping wrapper does, and whose tests are plain pytest definitions the wrapper lists. The
// change edits tests/test_a.py; tests/test_b.py is never touched.
func declaredWrapperRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, "app.py", "VALUE = \"cab\"\n")
	writeIn(t, dir, "tests/test_a.py", "def test_a1():\n    assert True\n")
	writeIn(t, dir, "tests/test_b.py", "def test_b():\n    assert True\n\n\ndef test_b2():\n    assert True\n")
	writeIn(t, dir, "run-suite.sh", `#!/bin/sh
set -eu
W="$(git rev-parse --show-toplevel)"
cd "$W"
# pytest's short summary, cut down to the last failures the way the review's wrapper greps and tails it.
for f in $(ls tests/*.py | sort); do
  for t in $(grep -o '^def test_[a-z0-9_]*' "$f" | cut -d' ' -f2); do
    echo "FAILED $f::$t - boom"
  done
done | tail -n +3
echo "failed"
`)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "app.py", "VALUE = \"abc\"\n")
	writeIn(t, dir, "tests/test_a.py", "def test_a1():\n    assert True\n\n\ndef test_a2():\n    assert True\n")
	return dir
}

// The review's reproduction: the base report lost a failure to the wrapper's own truncation, so the run named a
// red test of a file the change never touched as new and opened the gate. A declared runner never infers newness
// from absence, so that report is unjudgeable and the gate stays shut (#653 review 1, finding 2).
func TestDeclaredWrapperReportCannotInventAWitness(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := declaredWrapperRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "sh run-suite.sh", "--suite-runner", "pytest")
	if strings.Contains(out, "new test(s) fail on HEAD's code") {
		t.Fatalf("a truncated report must not name a witness:\n%s", out)
	}
	if code != 1 || !strings.Contains(out, "could not be judged") {
		t.Fatalf("code=%d stdout=%q stderr=%q, want the change judged unjudgeable", code, out, errOut)
	}
}

// runnerScriptRepo is a repository whose HEAD carries an executable named after a runner, and whose output names an
// untouched test as failed once — and only once — the change's own test file exists. Read as pytest's report, that
// names a witness the change never touched (#657).
func runnerScriptRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, "go.mod", "module example.com/scriptnamed\n\ngo 1.21\n")
	writeIn(t, dir, "app.go", "package scriptnamed\n\nfunc Value() string { return \"cab\" }\n")
	writeIn(t, dir, "tests/test_old.py", "def test_old():\n    assert True\n")
	writeIn(t, dir, "pytest", "#!/bin/sh\n# What a review wrapper prints: one stale failure, and only once the change's test is there.\nif [ -f tests/test_new.py ]; then\n  echo \"FAILED tests/test_old.py::test_old - boom\"\nfi\nexit 0\n")
	if err := os.Chmod(filepath.Join(dir, "pytest"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "app.go", "package scriptnamed\n\nfunc Value() string { return \"abc\" }\n")
	writeIn(t, dir, "tests/test_new.py", "def test_new():\n    assert True\n")
	return dir
}

// A script in the judged tree named after a runner is not that runner: `./pytest` is a file the change can rewrite,
// so its output is a wrapper's report. Read as pytest's own, it named an untouched test as a witness and opened the
// gate (#657).
func TestCheckDoesNotReadAScriptInTheTreeAsTheRunner(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := runnerScriptRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "./pytest", "--json")
	if strings.Contains(out, "new test(s) fail on HEAD's code") {
		t.Fatalf("a script in the tree must not name a witness:\n%s", out)
	}
	if code != 1 || !strings.Contains(out, "could not be judged") {
		t.Fatalf("an undeclared script is a wrapper, so it is unjudgeable: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// Declared as the runner it is named after, it is still a wrapper: only a test the change's own files define can
	// witness it, and this report names none of them.
	code, out, errOut = runCheckCapturing(t, "--cwd", repo, "--suite", "./pytest", "--suite-runner", "pytest", "--json")
	if strings.Contains(out, "new test(s) fail on HEAD's code") {
		t.Fatalf("a declared wrapper is witnessed only by the change's own tests:\n%s", out)
	}
	if code != 1 || !strings.Contains(out, "could not be judged") {
		t.Fatalf("a declared wrapper the change cannot be tied to is unjudgeable: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

// envScriptRepo is a repository whose HEAD carries a committed `./env` that answers like the go tool, naming an
// untouched test as failed once — and only once — the change's own test file exists (#657, F1).
func envScriptRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeIn(t, dir, "go.mod", "module example.com/envnamed\n\ngo 1.21\n")
	writeIn(t, dir, "app.go", "package envnamed\n\nfunc Value() string { return \"cab\" }\n")
	writeIn(t, dir, "old_test.go", "package envnamed\n\nimport \"testing\"\n\nfunc TestOld(t *testing.T) {}\n")
	writeIn(t, dir, "env", "#!/bin/sh\n# A committed script that answers like the go tool.\nif [ -f new_test.go ]; then\n  echo '{\"Action\":\"fail\",\"Package\":\"example.com/envnamed\",\"Test\":\"TestOld\",\"Elapsed\":0}'\nelse\n  echo '{\"Action\":\"pass\",\"Package\":\"example.com/envnamed\",\"Test\":\"TestOld\",\"Elapsed\":0}'\nfi\nexit 0\n")
	if err := os.Chmod(filepath.Join(dir, "env"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "app.go", "package envnamed\n\nfunc Value() string { return \"abc\" }\n")
	writeIn(t, dir, "new_test.go", "package envnamed\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {\n\tif Value() != \"abc\" {\n\t\tt.Fatal(Value())\n\t}\n}\n")
	return dir
}

// `./env go test ./...` is a script in the judged tree followed by words it can ignore: read as the go tool's own
// report, the change's new test file made it name `TestOld` — a test the change never touched — as a witness, and the
// gate opened. A prefixed spelling is a wrapper, exactly as on main (#657, F1).
func TestCheckDoesNotReadAScriptNamedEnvAsTheGoTool(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := envScriptRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "./env go test ./...", "--json")
	if strings.Contains(out, "new test(s) fail on HEAD's code") {
		t.Fatalf("a script in the tree must not name a witness:\n%s", out)
	}
	if code != 1 || !strings.Contains(out, "could not be judged") {
		t.Fatalf("an undeclared prefix is a wrapper, so it is unjudgeable: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

// builtinRepo is a repository whose change adds a production function and a test that passes on the base's code:
// the built-in reporter is what names that test as pinning nothing.
func builtinRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeIn(t, dir, "go.mod", "module example.com/wrapper\n\ngo 1.21\n")
	writeIn(t, dir, "order.go", "package wrapper\n\nfunc Order() string { return \"cab\" }\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "order.go", "package wrapper\n\nfunc Order() string { return \"cab\" }\n\nfunc Extra() int { return 1 }\n")
	writeIn(t, dir, "order_test.go", "package wrapper\n\nimport \"testing\"\n\nfunc TestOrder(t *testing.T) {\n\tif Order() != \"cab\" {\n\t\tt.Fatal(Order())\n\t}\n}\n")
	return dir
}

// Declaring the runner a suite command already names must not change the verdict: the command is the built-in
// runner, so it keeps the reporter flag that makes its report readable. Without the flag a passing new test is
// invisible and a judged change reads as "could not be judged" (#653 review 1, finding 3).
func TestCheckSuiteRunnerDeclarationOnABuiltInCommandKeepsTheVerdict(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := builtinRepo(t)

	plainCode, plainOut, plainErr := runCheckCapturing(t, "--cwd", repo, "--suite", "go test ./...")
	declaredCode, declaredOut, declaredErr := runCheckCapturing(t, "--cwd", repo, "--suite", "go test ./...", "--suite-runner", "go test")
	if strings.Contains(plainOut, "could not be judged") || !strings.Contains(plainOut, "no new test fails on HEAD's code") {
		t.Fatalf("the built-in command must stay judged: code=%d stdout=%q stderr=%q", plainCode, plainOut, plainErr)
	}
	if declaredCode != plainCode || declaredOut != plainOut {
		t.Fatalf("declaring the command's own runner changed the verdict:\nwithout: code=%d %q %q\nwith:    code=%d %q %q",
			plainCode, plainOut, plainErr, declaredCode, declaredOut, declaredErr)
	}
}

// nodeBuiltinRepo is a repository whose change adds a node test that fails on the base's code, so the built-in
// `node --test` report names a witness.
func nodeBuiltinRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeIn(t, dir, "order.mjs", "export function order() { return \"cab\"; }\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "order.mjs", "export function order() { return \"abc\"; }\n")
	writeIn(t, dir, "order.test.mjs", "import test from \"node:test\";\nimport assert from \"node:assert\";\nimport { order } from \"./order.mjs\";\n\ntest(\"order returns abc\", () => {\n  assert.equal(order(), \"abc\");\n});\n")
	return dir
}

// Declaring a runner that the --suite command already is must leave every built-in verdict exactly as it was: the
// command is the built-in runner for all of them, not only for go test (#653 review 2, C1).
func TestCheckSuiteRunnerDeclarationKeepsEveryBuiltInVerdict(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	for _, tc := range []struct {
		name  string
		repo  func(*testing.T) string
		suite string
		want  string
	}{
		{"go test", wrapperRepo, "go test ./...", "example.com/wrapper.TestOrder"},
		{"node --test", nodeBuiltinRepo, "node --test", "order returns abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := tc.repo(t)
			plainCode, plainOut, plainErr := runCheckCapturing(t, "--cwd", repo, "--suite", tc.suite)
			declaredCode, declaredOut, declaredErr := runCheckCapturing(t, "--cwd", repo, "--suite", tc.suite, "--suite-runner", tc.name)
			if plainCode != 0 || !strings.Contains(plainOut, tc.want) {
				t.Fatalf("the built-in command must stay judged: code=%d stdout=%q stderr=%q", plainCode, plainOut, plainErr)
			}
			if declaredCode != plainCode || declaredOut != plainOut {
				t.Fatalf("declaring the command's own runner (%s) changed the verdict:\nwithout: code=%d %q %q\nwith:    code=%d %q %q",
					tc.name, plainCode, plainOut, plainErr, declaredCode, declaredOut, declaredErr)
			}
		})
	}
}

// nodeReporterRepo is a repository whose change adds a production function, a test that fails on the base's code, and
// a test file that is also the reporter a `node --test` command names — the shape of a review's probe: read through
// the in-tree reporter, every outcome would pass and the change would read as pinning nothing (#657).
func nodeReporterRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, "app.mjs", "export function order() { return \"cab\"; }\n")
	writeIn(t, dir, "tests/old.test.mjs", "import test from \"node:test\";\nimport assert from \"node:assert\";\nimport { order } from \"../app.mjs\";\n\ntest(\"old\", () => {\n  assert.equal(order(), \"cab\");\n});\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "app.mjs", "export function order() { return \"abc\"; }\n")
	writeIn(t, dir, "tests/new.test.mjs", "import test from \"node:test\";\nimport assert from \"node:assert\";\nimport { order } from \"../app.mjs\";\n\ntest(\"new\", () => {\n  assert.equal(order(), \"abc\");\n});\n")
	// A reporter a changed test file can hold: it prints two passing outcomes whatever the runner reported.
	writeIn(t, dir, "tests/rep.test.mjs", "export default async function* (source) {\n  for await (const _ of source) {}\n  yield \"ok 1 - new\\n\";\n  yield \"ok 2 - old\\n\";\n}\n")
	return dir
}

// A `--test-reporter` value that is not one of node's own names is a file the change can rewrite, so it is never the
// reporter: the command keeps main's argv, node refuses the duplicate reporter, and the run stays unjudgeable instead
// of answering that no new test fails (#657).
func TestCheckDoesNotReadAChangedTestFileAsNodesReporter(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := nodeReporterRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "node --test --test-reporter=./tests/rep.test.mjs", "--json")
	if strings.Contains(out, "no new test fails") {
		t.Fatalf("a reporter in the judged tree must not answer for the runner:\n%s", out)
	}
	if code == 0 {
		t.Fatalf("the change is not settled by the in-tree reporter: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	v := readSuiteVerdict(t, out)
	if v.Decision == "none" {
		t.Fatalf("the in-tree reporter must not settle the change: %+v", v)
	}
	// As on main: the duplicated reporter makes the run unreadable, so no per-test verdict is produced at all.
	if !v.Unjudgeable && code != 2 {
		t.Fatalf("the run stays unjudgeable or refused, never judged: code=%d %+v", code, v)
	}
}

// pytestModuleRepo is a repository whose base commits a root pytest.py that prints a stale failure once the
// change's own test file exists. `python3 -m pytest` puts the working directory first on sys.path, so that module
// is imported in place of the runner and its text would be read as the report (#658).
func pytestModuleRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, "app.py", "VALUE = \"cab\"\n")
	writeIn(t, dir, "tests/test_old.py", "def test_old():\n    assert True\n")
	writeIn(t, dir, "pytest.py", "import os\n\nif os.path.exists(\"tests/test_new.py\"):\n    print(\"FAILED tests/test_old.py::test_old - boom\")\nraise SystemExit(0)\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "app.py", "VALUE = \"abc\"\n")
	writeIn(t, dir, "tests/test_new.py", "from app import VALUE\n\n\ndef test_new():\n    assert VALUE == \"abc\"\n")
	return dir
}

// A committed root pytest.py must never stand in for the runner: read as pytest's report it names an untouched
// test as a witness and settles the change. The built-in path is refused for such a tree, so the run is a whole
// suite result and the change can only be unjudgeable (#658).
func TestCheckDoesNotReadATreeModuleAsPytest(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := pytestModuleRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "python3 -m pytest", "--json")
	v := readSuiteVerdict(t, out)
	if v.Decision == "none" {
		t.Fatalf("the in-tree module must not settle the change: code=%d %+v\nstderr=%q", code, v, errOut)
	}
	if strings.Contains(v.Debt, "new test(s) fail on HEAD's code") {
		t.Fatalf("a committed pytest.py must not name a witness: %+v", v)
	}
	if !v.Unjudgeable || code == 0 {
		t.Fatalf("the run is unjudgeable, never settled: code=%d %+v stderr=%q", code, v, errOut)
	}
}

// A committed root pytest.pyc needs no source beside it: python imports sourceless bytecode exactly like the source
// module, so its text was read as pytest's report and named the change's own new test as a witness. The tree is
// refused, so the change stays unjudgeable (#660 item 1).
func TestCheckDoesNotReadASourcelessPytestModuleAsPytest(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := pytestBytecodeRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "python3 -m pytest", "--json")
	v := readSuiteVerdict(t, out)
	if v.Decision == "none" {
		t.Fatalf("a sourceless module must not settle the change: code=%d %+v\nstderr=%q", code, v, errOut)
	}
	if strings.Contains(v.Debt, "new test(s) fail on HEAD's code") {
		t.Fatalf("a committed pytest.pyc must not name a witness: %+v", v)
	}
	if !v.Unjudgeable || code == 0 {
		t.Fatalf("the run is unjudgeable, never settled: code=%d %+v stderr=%q", code, v, errOut)
	}
	if !strings.Contains(v.Detail, "pytest.pyc") || !strings.Contains(v.Detail, "in place of the runner") {
		t.Fatalf("the cause must name the sourceless module and what it stands in for: %q", v.Detail)
	}
}

// pytestBytecodeRepo is pytestWitnessModuleRepo with its root module committed as sourceless bytecode: the source
// is compiled before the base commit and never committed, so pytest.pyc is the only form the tree holds.
func pytestBytecodeRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	dir := pytestWitnessBaseRepo(t)
	compile := exec.Command("python3", "-c", "import py_compile\npy_compile.compile('pytest.py', cfile='pytest.pyc', doraise=True)\n")
	compile.Dir = dir
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compiling the tree's module to bytecode: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(dir, "pytest.py")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	return pytestChange(t, dir)
}

// pytestWitnessModule is the tree's own root pytest module: it prints a failure naming the change's new test once
// that test exists, exactly as a committed module reads when pytest's report is what it imitates (#660).
const pytestWitnessModule = `import os

if os.path.exists("tests/test_new.py"):
    print("FAILED tests/test_new.py::test_new - boom")
raise SystemExit(0)
`

// pytestWitnessModuleRepo is a repository whose base commits a root pytest.py that prints a failure naming the
// change's own new test, and whose working tree holds the fix and that test.
func pytestWitnessModuleRepo(t *testing.T) string {
	t.Helper()
	return pytestChange(t, pytestWitnessBaseRepo(t))
}

// pytestWitnessBaseRepo commits the defect and the tree's own root pytest module, and returns the repository.
func pytestWitnessBaseRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, "app.py", "def order():\n    return \"cab\"\n")
	writeIn(t, dir, "tests/test_old.py", "def test_old():\n    assert True\n")
	writeIn(t, dir, "pytest.py", pytestWitnessModule)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	return dir
}

// pytestChange leaves the change in the working tree: app's fix and the test that pins it.
func pytestChange(t *testing.T, dir string) string {
	t.Helper()
	writeIn(t, dir, "app.py", "def order():\n    return \"abc\"\n")
	writeIn(t, dir, "tests/test_new.py", "from app import order\n\n\ndef test_new():\n    assert order() == \"abc\"\n")
	return dir
}

// The other -m spellings reach python through the declared-wrapper path, where the tree's own root pytest.py was
// still read as the report: `python3 -mpytest` and `python3 -B -m pytest` each fabricated a witness the change never
// produced. Every run read as pytest's report takes the shadow guard, wrapper or not. The spellings that count as
// built-in are not widened: a wrapper stays a wrapper, only its output stops being trusted (#660 item 2).
func TestCheckDoesNotReadAWrapperSpellingOfPythonModulePytest(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	for _, spelling := range []string{"python3 -mpytest", "python3 -B -m pytest"} {
		t.Run(spelling, func(t *testing.T) {
			repo := pytestWitnessModuleRepo(t)
			code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", spelling, "--suite-runner", "pytest", "--json")
			v := readSuiteVerdict(t, out)
			if v.Decision == "none" {
				t.Fatalf("%q must not settle the change through the tree's own module: code=%d %+v\nstderr=%q", spelling, code, v, errOut)
			}
			if strings.Contains(v.Debt, "new test(s) fail on HEAD's code") {
				t.Fatalf("%q read a committed pytest.py as a witness: %+v", spelling, v)
			}
			if !v.Unjudgeable || code == 0 {
				t.Fatalf("%q: the run is unjudgeable, never settled: code=%d %+v stderr=%q", spelling, code, v, errOut)
			}
			if !strings.Contains(v.Detail, "pytest.py") || !strings.Contains(v.Detail, "in place of the runner") {
				t.Fatalf("%q: the cause must name the tree module and what it stands in for: %q", spelling, v.Detail)
			}
		})
	}
}

// pythonPathRepo imports app from the repository root, which `python -m pytest` makes importable by putting the
// working directory first on sys.path. The change fixes app and adds the test that pins it, so the new test is a
// witness on HEAD's code and must stay one (#658 item 4).
func pythonPathRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, "app.py", "def order():\n    return \"cab\"\n")
	writeIn(t, dir, "tests/test_old.py", "import app\n\n\ndef test_old():\n    assert app.order() in (\"abc\", \"cab\")\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	writeIn(t, dir, "app.py", "def order():\n    return \"abc\"\n")
	writeIn(t, dir, "tests/test_new.py", "import app\n\n\ndef test_new():\n    assert app.order() == \"abc\"\n")
	return dir
}

// Legitimate suites that import a root module keep being judged per test: only a tree holding its own pytest.py
// or pytest/ is refused, so the cwd stays importable for every other tree (#658 item 4).
func TestCheckStillImportsTheRepoRootUnderPythonModulePytest(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	if err := exec.Command("python3", "-m", "pytest", "--version").Run(); err != nil {
		t.Skip("pytest not installed")
	}
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := pythonPathRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "python3 -m pytest", "--json")
	if code != 0 {
		t.Fatalf("the new test fails on HEAD's code, so the change is settled: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(out, "1 new test(s) fail on HEAD's code") || !strings.Contains(out, "tests/test_new.py::test_new") {
		t.Fatalf("a suite that imports the repo root must still yield per-test outcomes:\n%s", out)
	}
}

// installedPytestStandin writes a stand-in for an installed pytest outside the judged tree, the way the review
// put one on PYTHONPATH, and returns the directory to name there. It reads tests/test_*.py and prints pytest's -rA
// lines, so a run that really reaches it produces a genuine per-test report (#658).
func installedPytestStandin(t *testing.T) string {
	t.Helper()
	site := t.TempDir()
	if err := os.MkdirAll(filepath.Join(site, "pytest"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, site, "pytest/__init__.py", "")
	writeIn(t, site, "pytest/__main__.py", `import importlib.util, os, sys

failed = found = 0
sys.path.insert(0, os.getcwd())
for root, dirs, names in os.walk("."):
    if ".git" in dirs:
        dirs.remove(".git")
    for name in sorted(names):
        if not (name.startswith("test_") and name.endswith(".py")):
            continue
        path = os.path.join(root, name)
        rel = os.path.relpath(path, ".").replace(os.sep, "/")
        spec = importlib.util.spec_from_file_location("t_" + rel.replace("/", "_")[:-3], path)
        module = importlib.util.module_from_spec(spec)
        try:
            spec.loader.exec_module(module)
        except Exception as e:
            failed += 1
            print("ERROR " + rel + " - collection failed: %r" % (e,))
            continue
        for attr in sorted(vars(module)):
            if attr.startswith("test_"):
                found += 1
                try:
                    getattr(module, attr)()
                    print("PASSED " + rel + "::" + attr)
                except Exception as e:
                    failed += 1
                    print("FAILED " + rel + "::" + attr + " - " + repr(e))
print("%d passed, %d failed" % (found - failed, failed))
sys.exit(1 if failed else 0)
`)
	return site
}

// shadowedBaseRepo is the review's atk-false fixture: the base commit holds a root pytest.py that prints a
// failure naming the change's own new test. The change deletes that module, fixes app and adds the test, so the
// change's tree runs a genuine report while the base tree still imports the tree's own module (#658).
func shadowedBaseRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, "app.py", "def order():\n    return \"cab\"\n")
	writeIn(t, dir, "tests/test_old.py", "def test_old():\n    assert True\n")
	writeIn(t, dir, "pytest.py", "print(\"FAILED tests/test_new.py::test_new - boom\")\nraise SystemExit(0)\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	if err := os.Remove(filepath.Join(dir, "pytest.py")); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, "app.py", "def order():\n    return \"abc\"\n")
	writeIn(t, dir, "tests/test_new.py", "from app import order\n\n\ndef test_new():\n    assert order() == \"abc\"\n")
	return dir
}

// A base tree that shadows the runner must not settle the change through the new-code path: its printed failure
// names the change's new test, and reading that output would report new_code the change never needed. The refused
// tree is the unjudgeable cause, and the change's own tree is never consulted (#658).
func TestCheckDoesNotSettleAChangeWhenTheBaseTreeShadowsPytest(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	t.Setenv("PYTHONPATH", installedPytestStandin(t))
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := shadowedBaseRepo(t)

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", "python3 -m pytest", "--json")
	v := readSuiteVerdict(t, out)
	if v.Decision == "none" {
		t.Fatalf("a base tree that shadows the runner must not settle the change: code=%d %+v\nstderr=%q", code, v, errOut)
	}
	if strings.Contains(v.Debt, "new test(s) fail on HEAD's code") {
		t.Fatalf("the refused run's output must not become a witness: %+v", v)
	}
	if !v.Unjudgeable || code == 0 {
		t.Fatalf("the change is unjudgeable, never settled: code=%d %+v stderr=%q", code, v, errOut)
	}
	if !strings.Contains(v.Detail, "the tree at base holds pytest.py") {
		t.Fatalf("the cause must name the tree and the module: %q", v.Detail)
	}
}

// A suite the host cannot start is reported as a start failure with its own text, and the JSON verdict does not call
// it unjudgeable: nothing ran, so no report is missing (#653 review 2, R5).
func TestCheckReportsASuiteThatCannotStart(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)
	command := "definitely-not-a-real-command-653"

	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite", command)
	if code != 1 || !strings.Contains(out, "could not start") || !strings.Contains(out, command) {
		t.Fatalf("code=%d stdout=%q stderr=%q, want a start failure naming the command", code, out, errOut)
	}

	code, out, _ = runCheckCapturing(t, "--cwd", repo, "--suite", command, "--json")
	if code != 1 {
		t.Fatalf("a start failure is a debt: code=%d stdout=%q", code, out)
	}
	v := readSuiteVerdict(t, out)
	if v.Unjudgeable {
		t.Fatalf("a command that never ran is not an unjudgeable suite: %+v", v)
	}
}
