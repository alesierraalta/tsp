package bench

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// corpusTmp returns a TMPDIR inside a git repository. Every process a reading starts gets a git ceiling at
// its workspace parent and at TMPDIR, so the temporary tree of a suite must live under a repository for the
// check to exercise that rule. A caller-provided TMPDIR under ~/bench-runs/tmp already is; otherwise make one.
func corpusTmp(t *testing.T) string {
	t.Helper()
	tmp := os.Getenv("TMPDIR")
	if tmp != "" {
		if st, err := os.Stat(tmp); err == nil && st.IsDir() {
			out, err := exec.Command("git", "-C", tmp, "rev-parse", "--show-toplevel").CombinedOutput()
			if err == nil && strings.TrimSpace(string(out)) != "" {
				return tmp
			}
		}
	}
	root := enclosingRepo(t)
	tmp = filepath.Join(root, "bench-runs", "tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	return tmp
}

// triggerShell is the shell the corpus check uses for KEY triggers. The default is `sh`: dash on
// Debian/Ubuntu, where the regression appeared. TSP_O_TRIGGER_SHELL=bash runs the same check under bash.
func triggerShell() string {
	if shell := os.Getenv("TSP_O_TRIGGER_SHELL"); shell != "" {
		return shell
	}
	return "sh"
}

// jsRunnerNeverStarted is what a fixture's lifecycle test prints when bench.PerTest could not start its per-test
// runner: the fallback entry for the whole suite with exit -1. A pin bump that reformats it falls back to a red
// fixture, which is the safe direction.
var jsRunnerNeverStarted = regexp.MustCompile(`outcomes: map\[suite:false\] -1`)

// npmInstallRootOutside returns the directory npm would install a temp project into, when that is not the project
// itself. npm resolves the project root by walking up from the working directory to the nearest package.json or
// node_modules, so a temp tree under a directory that already holds one installs there and leaves the fixture
// without node_modules/.bin: the local runner failure of #610. It answers "" when npm gives a fresh directory its
// own root, and when npm cannot answer at all, so an unexplained failure stays a red fixture.
func npmInstallRootOutside(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("npm"); err != nil {
		return ""
	}
	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.MkdirAll(probe, 0o755); err != nil {
		return ""
	}
	cmd := exec.Command("npm", "prefix")
	cmd.Dir = probe
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	got := strings.TrimSpace(string(out))
	if got == "" || samePath(got, probe) {
		return ""
	}
	return got
}

// samePath reports whether two paths name the same directory, reading symlinks as npm does.
func samePath(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(sa, sb)
}

// Every o* case must survive the path a reading takes: SOURCE.json to a materialized case, scaffold to a
// fixture suite that is green, and the key's own trigger, which must distinguish the fixture from fix/all.
// An exclusion that breaks a suite or a trigger fails here, before a paid reading can spend a run on it.
func TestCorpusOwnHistoryFixtureSuitesUnderAnEnclosingRepository(t *testing.T) {
	if testing.Short() {
		t.Skip("materializes own-history cases and runs their suites and triggers")
	}
	tmp := corpusTmp(t)
	t.Setenv("TMPDIR", tmp)
	runs := filepath.Join(tmp, "o-corpus-check")
	if err := os.MkdirAll(runs, 0o755); err != nil {
		t.Fatal(err)
	}
	cases, err := filepath.Glob(filepath.Join(corpusDir(t), "o*"))
	if err != nil || len(cases) == 0 {
		t.Fatalf("no own-history cases: %v", err)
	}
	for _, dir := range cases {
		id := filepath.Base(dir)
		t.Run(id, func(t *testing.T) {
			built, err := MaterializeCase(dir, DefaultCaseCache())
			if err != nil {
				t.Fatal(err)
			}
			key, err := LoadKey(built)
			if err != nil {
				t.Fatal(err)
			}
			ws, err := os.MkdirTemp(runs, id+"-fixture-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = removeTree(ws) })
			res, err := Scaffold(built, ws, key, 10*time.Minute)
			if err != nil || !res.Green {
				msg := fmt.Sprintf("fixture suite not green: err=%v exit=%d\n%s", err, res.ExitCode, tail(res.Output, 2000))
				// A suite that installs its own runner with npm cannot start it when npm hands the temp tree to an npm
				// project above it (#610). Saying why keeps a machine fact from reading as a red fixture, and leaves
				// every other failure red.
				if root := npmInstallRootOutside(t); root != "" && jsRunnerNeverStarted.MatchString(res.Output) {
					t.Skipf("jest or vitest cannot start here, so this fixture is not red: npm resolves a temp project to %s, because its project root walks up to the nearest package.json or node_modules; point TMPDIR at a directory outside any npm project to run this case\n%s", root, msg)
				}
				if strings.Contains(res.Output, "docs/testing/test-plan.md") {
					msg += "\nThe suite reads the shipped plan: drop docs/testing/test-plan.md from this case's SOURCE.json exclude (its plan rows stay visible)."
				}
				t.Fatal(msg)
			}
			fixed, err := os.MkdirTemp(runs, id+"-fixed-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = removeTree(fixed) })
			if err := copyTree(filepath.Join(built, FixtureDir), fixed); err != nil {
				t.Fatal(err)
			}
			if err := copyTree(filepath.Join(built, FixDir, "all"), fixed); err != nil {
				t.Fatal(err)
			}
			for _, defect := range key.Defects {
				for _, check := range []struct{ name, dir, want string }{
					{"trigger-red-on-fixture", ws, defect.Trigger.Actual},
					{"trigger-green-on-fix", fixed, defect.Trigger.Expected},
				} {
					t.Run(defect.ID+"-"+check.name, func(t *testing.T) {
						// A key trigger is a shell command: it pipes a base64 probe into a test file and then
						// runs go test. RunSuite takes command words, so hand the whole command to one shell.
						out, err := RunSuite(check.dir, triggerShell()+" -c "+shellQuote(defect.Trigger.Input), 10*time.Minute)
						if err != nil {
							t.Fatalf("trigger: %v", err)
						}
						if !strings.Contains(out.Output, check.want) {
							t.Fatalf("trigger = %q, want %q (exit %d)\n%s", tail(out.Output, 200), check.want, out.ExitCode, tail(out.Output, 2000))
						}
					})
				}
			}
		})
	}
}
