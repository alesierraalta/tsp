package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wrapperRepo is a repository whose HEAD holds a Go module with one defect and a wrapper script, and whose
// working tree carries the fix and the test that pins it. The wrapper asks git where it runs first, which is the
// question that failed when tsp judged a tree with no .git (#653).
func wrapperRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeIn(t, dir, "go.mod", "module example.com/wrapper\n\ngo 1.21\n")
	writeIn(t, dir, "order.go", "package wrapper\n\nfunc Order() string { return \"cab\" }\n")
	writeIn(t, dir, "run-suite.sh", "#!/bin/sh\nset -eu\nW=\"$(git rev-parse --show-toplevel)\"\necho \"TOPLEVEL=$W\"\ncd \"$W\"\ngo test -v ./...\n")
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
	for _, want := range []string{"the new tests could not be judged", "BOOM-not-a-report"} {
		if !strings.Contains(v.Detail, want) {
			t.Fatalf("detail must carry %q: %q", want, v.Detail)
		}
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

// The refusal through the plain text path goes to stderr, the way every other refused flag does.
func TestCheckSuiteRunnerRefusalOnTheTextPath(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	repo := wrapperRepo(t)
	code, out, errOut := runCheckCapturing(t, "--cwd", repo, "--suite-runner", "go test")
	if code != 2 || strings.TrimSpace(out) != "" || !strings.Contains(errOut, "--suite") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(repo, "order_test.go")); err != nil {
		t.Fatalf("the refusal must run nothing: %v", err)
	}
}
