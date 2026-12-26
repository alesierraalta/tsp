package findings

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func failGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command(realGitBin(os.Getenv("PATH")), args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func failWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// failRepo is a repository on branch feat with one uncovered change over main.
func failRepo(t *testing.T, plan string) string {
	t.Helper()
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	d := t.TempDir()
	failGit(t, d, "init", "-q", "-b", "main")
	failGit(t, d, "config", "user.email", "test@example.com")
	failGit(t, d, "config", "user.name", "Test")
	failWrite(t, filepath.Join(d, "go.mod"), "module example.com/fail\n\ngo 1.22\n")
	failWrite(t, filepath.Join(d, "a.go"), "package fail\n\nfunc A() int { return 1 }\n")
	if plan != "" {
		failWrite(t, filepath.Join(d, ".tsp.json"), plan)
	}
	failGit(t, d, "add", "-A")
	failGit(t, d, "commit", "-qm", "base")
	failGit(t, d, "switch", "-q", "-c", "feat")
	failWrite(t, filepath.Join(d, "a.go"), "package fail\n\nfunc A() int { return 2 }\n")
	failGit(t, d, "commit", "-qam", "change")
	return d
}

// failingGit puts before git a script that does instead when the arguments hold match.
func failingGit(t *testing.T, match, instead string) {
	t.Helper()
	bin := t.TempDir()
	real := realGitBin(os.Getenv("PATH"))
	failWrite(t, filepath.Join(bin, "git"),
		"#!/bin/sh\ncase \"$*\" in *'"+match+"'*) "+instead+";; esac\nexec '"+real+"' \"$@\"\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func wantAnswer(t *testing.T, out string, code, wantCode int, parts ...string) {
	t.Helper()
	if code != wantCode {
		t.Fatalf("code = %d, want %d; out:\n%s", code, wantCode, out)
	}
	for _, part := range parts {
		if !strings.Contains(out, part) {
			t.Fatalf("out does not say %q:\n%s", part, out)
		}
	}
}

func TestPushGuardRefspecItCannotResolve(t *testing.T) {
	const reason = `refspec "nonsense" is not checked out as HEAD in any worktree`

	d := failRepo(t, `{"gate":"always"}`)
	out, code := PushGuard([]string{"-C", d, "push", "origin", "nonsense"})
	wantAnswer(t, out, code, ExitPushBlock, "coverage could not be verified", reason)

	d = failRepo(t, "")
	out, code = PushGuard([]string{"-C", d, "push", "origin", "feat", "nonsense"})
	wantAnswer(t, out, code, ExitPushAllow, "warning", `not covered by TSP ("a.go") and coverage could not be verified (`+reason)
}

func TestPushGuardFailsClosedWhenItCannotRead(t *testing.T) {
	const internal = "tsp: publish-guard internal error: "

	t.Run("plan declaration", func(t *testing.T) {
		d := failRepo(t, "{not json")
		out, code := PushGuard([]string{"-C", d, "push"})
		wantAnswer(t, out, code, ExitPushError, internal, "the plan declaration could not be read")
	})
	for name, c := range map[string]struct{ match, option string }{
		"worktrees": {"worktree list", "--quiet"},
		"branches":  {"for-each-ref --format=%(refname:short)", "--all"},
	} {
		t.Run(name, func(t *testing.T) {
			d := failRepo(t, `{"gate":"always"}`)
			failingGit(t, c.match, "echo broken >&2; exit 128")
			out, code := PushGuard([]string{"-C", d, "push", c.option})
			wantAnswer(t, out, code, ExitPushError, internal, "broken")
		})
	}
}

func TestPushGuardDeadlineInsideARepositoryFollowsItsGate(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep binary not found")
	}
	prev := pushGuardTimeout
	pushGuardTimeout = 2 * time.Second
	defer func() { pushGuardTimeout = prev }()

	for _, c := range []struct {
		plan string
		code int
		says string
	}{
		{`{"gate":"always"}`, ExitPushBlock, "push blocked"},
		{"", ExitPushAllow, "warning"},
	} {
		d := failRepo(t, c.plan)
		failingGit(t, "worktree list", "exec "+sleep+" 30")
		out, code := PushGuard([]string{"-C", d, "push"})
		wantAnswer(t, out, code, c.code, c.says, "push-guard deadline exceeded")
	}
}

// failWitness commits a fix of a.go with a test that fails without it, after running body.
func failWitness(t *testing.T, d, body string) {
	t.Helper()
	failWrite(t, filepath.Join(d, "a.go"), "package fail\n\nfunc A() int { return 3 }\n")
	failWrite(t, filepath.Join(d, "a_test.go"), "package fail\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\n"+
		"func TestA(t *testing.T) {\n\t_ = os.Args\n\t"+body+"\n\tif A() != 3 {\n\t\tt.Fatal(A())\n\t}\n}\n")
	failGit(t, d, "add", "-A")
	failGit(t, d, "commit", "-qm", "fix")
}

func wantFindings(t *testing.T, d string, want int) {
	t.Helper()
	r, _, _, err := load(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != want {
		t.Fatalf("findings stored = %d, want %d: %+v", len(r.Findings), want, r.Findings)
	}
}

func TestRecordStoresNothingWhenTheRepositoryMovesWhileItJudges(t *testing.T) {
	t.Run("tree", func(t *testing.T) {
		d := failRepo(t, "")
		failWitness(t, d, `_ = os.WriteFile(`+"`"+filepath.Join(d, "scratch.txt")+"`"+`, nil, 0o600)`)
		out, code := Record(d, "", "", time.Minute)
		wantAnswer(t, out, code, 2, "the working tree changed while the TSP loop judged the round")
		wantFindings(t, d, 0)
	})
	t.Run("commit", func(t *testing.T) {
		d := failRepo(t, "")
		failWitness(t, d, "")
		judgedCommitHook = func(string) { failGit(t, d, "commit", "-qm", "later", "--allow-empty") }
		defer func() { judgedCommitHook = nil }()
		out, code := Record(d, "", "", time.Minute)
		wantAnswer(t, out, code, 2, "the commit changed while the TSP loop judged the round")
		wantFindings(t, d, 0)
	})
}

func TestRecordRefusesASinceThatIsNotBehindHead(t *testing.T) {
	d := failRepo(t, "")
	failGit(t, d, "switch", "-q", "-c", "side", "main")
	failGit(t, d, "commit", "-qm", "side", "--allow-empty")
	failGit(t, d, "switch", "-q", "feat")

	out, code := Record(d, "", "side", time.Minute)
	wantAnswer(t, out, code, 2, "--since side is not an ancestor of HEAD")
	out, code = Record(d, "", "HEAD", time.Minute)
	wantAnswer(t, out, code, 2, "--since HEAD has no commits before HEAD")
}

func TestRecordKeepsTheRoundWhenItsClassCannotBeRemembered(t *testing.T) {
	d := failRepo(t, "")
	failWitness(t, d, "")
	memory, err := memoryPath(d)
	if err != nil {
		t.Fatal(err)
	}
	// A directory where the memory file goes cannot be read or replaced.
	if err := os.MkdirAll(memory, 0o700); err != nil {
		t.Fatal(err)
	}
	out, code := RecordClass(d, "", "", "numeric", time.Minute)
	wantAnswer(t, out, code, 2, "the round is recorded but its defect class could not be remembered")
	wantFindings(t, d, 1)
}
