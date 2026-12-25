package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/plan"
)

const followPlanPath = "docs/testing/test-plan.md"

type followRepo struct {
	t        *testing.T
	bin, dir string
}

func (r followRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r followRepo) tsp(args ...string) (int, string) {
	r.t.Helper()
	out, err := exec.Command(r.bin, append(args, "--cwd", r.dir)...).CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(out)
	}
	if err != nil {
		r.t.Fatalf("%v: %v", args, err)
	}
	return 0, string(out)
}

func (r followRepo) sources(sum, neg string) {
	r.t.Helper()
	writeIn(r.t, r.dir, "a.go", "package sample\n\nfunc Sum(a, b int) int { return "+sum+" }\n\nfunc Neg(a int) int { return "+neg+" }\n")
}

func (r followRepo) commit(message string, paths ...string) {
	r.t.Helper()
	r.git(append([]string{"add", "--"}, paths...)...)
	r.git("commit", "-qm", message)
}

func (r followRepo) plan() string {
	r.t.Helper()
	body, err := os.ReadFile(filepath.Join(r.dir, followPlanPath))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(body)
}

func (r followRepo) writePlan(body string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Join(r.dir, filepath.Dir(followPlanPath)), 0o755); err != nil {
		r.t.Fatal(err)
	}
	writeIn(r.t, r.dir, followPlanPath, body)
}

// newFollowRepo records two defects, TestSum and TestNeg in a_test.go, as F2 and F1 of the registry.
func newFollowRepo(t *testing.T) followRepo {
	t.Helper()
	t.Setenv("TSP_HOME", t.TempDir())
	r := followRepo{t: t, bin: buildCLI(t), dir: t.TempDir()}
	r.git("init", "-q")
	writeIn(t, r.dir, "go.mod", "module example.com/sample\n\ngo 1.21\n")
	r.sources("a - b", "a")
	r.commit("base", "go.mod", "a.go")
	base := r.git("rev-parse", "HEAD")
	writeIn(t, r.dir, "a_test.go", "package sample\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif Sum(1, 2) != 3 {\n\t\tt.Fatal(\"sum\")\n\t}\n}\n\nfunc TestNeg(t *testing.T) {\n\tif Neg(1) != -1 {\n\t\tt.Fatal(\"neg\")\n\t}\n}\n")
	r.commit("witnesses", "a_test.go")
	if code, out := r.tsp("findings", "record", "--since", base); code != 0 {
		t.Fatalf("record: exit %d\n%s", code, out)
	}
	return r
}

func (r followRepo) fix(sum, neg string) {
	r.t.Helper()
	r.sources(sum, neg)
	r.commit("change", "a.go")
}

// followPlan is a plan as agents write it: free-text statuses, no ledger, a hand row, odd spacing.
func followPlan(rows ...string) string {
	return "# Test plan\n\n## Findings\n\n" +
		"| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		strings.Join(rows, "\n") + "\n\nnotes written by hand  \n"
}

func followRow(id, pin, status string) string {
	return "| " + id + " |  a.go:3 wrong | high | yes | E1 | " + pin + " |   " + status + "  |"
}

func noNotice(t *testing.T, out string) {
	t.Helper()
	if strings.Contains(out, "plan settle") {
		t.Fatalf("notice for a plan that does not contradict:\n%s", out)
	}
}

func TestFindingsNextMovesThePlanRowWithItsVerdict(t *testing.T) {
	for _, mode := range []string{"untracked", "ignored", "tracked"} {
		t.Run(mode, func(t *testing.T) {
			r := newFollowRepo(t)
			open := strings.ReplaceAll(followPlan(
				followRow("F9", "`a_test.go :: TestSum`", "Open (red)"),
				followRow("F1", "other_test.go :: TestSum", "open"),
				followRow("HAND", "-", "open"),
			), "\n", "\r\n")
			r.writePlan(open)
			switch mode {
			case "ignored":
				writeIn(t, r.dir, ".git/info/exclude", "docs/\n")
			case "tracked":
				r.commit("plan", followPlanPath)
			}
			r.fix("a + b", "a")

			code, out := r.tsp("findings", "next")
			want := strings.Replace(open, "|   Open (red)  |", "|   fixed  |", 1)
			if got := r.plan(); got != want {
				t.Fatalf("plan:\n%q\nwant:\n%q\n%s", got, want, out)
			}
			noNotice(t, out)

			again, second := r.tsp("findings", "next")
			if again != code || r.plan() != want {
				t.Fatalf("second next: exit %d then %d\n%s\n%s", code, again, out, second)
			}
			head := func(s string) string { line, _, _ := strings.Cut(s, "\n"); return line }
			if head(second) != head(out) {
				t.Fatalf("writing the plan moved the loop: %q then %q", head(out), head(second))
			}
			coverage, before := r.tsp("findings", "coverage")
			if mode == "tracked" {
				r.commit("settled plan", followPlanPath)
				if _, third := r.tsp("findings", "next"); head(third) != head(out) {
					t.Fatalf("committing the plan moved the loop: %q then %q", head(out), head(third))
				}
				if after, text := r.tsp("findings", "coverage"); after != coverage {
					t.Fatalf("committing the plan changed coverage: %d %s then %d %s", coverage, before, after, text)
				}
			}
		})
	}
}

func TestFindingsPlanReopensAndRejects(t *testing.T) {
	for _, command := range []string{"next", "check"} {
		t.Run(command, func(t *testing.T) {
			r := newFollowRepo(t)
			sum, neg := followRow("F1", "a_test.go :: TestSum", "open"), followRow("F2", "a_test.go::TestNeg", "open")
			r.writePlan(followPlan(sum, neg))
			r.fix("a + b", "a")
			r.tsp("findings", command)
			fixed := followPlan(followRow("F1", "a_test.go :: TestSum", "fixed"), neg)
			if got := r.plan(); got != fixed {
				t.Fatalf("fixed:\n%s", got)
			}
			r.fix("a * b", "a")
			r.tsp("findings", command)
			if got := r.plan(); got != followPlan(sum, neg) {
				t.Fatalf("reopened:\n%s", got)
			}
			if code, out := r.tsp("findings", "verdict", "F1", "rejected", "--reason", "not promised"); code != 0 {
				t.Fatalf("verdict: %d %s", code, out)
			}
			r.tsp("findings", command)
			if got := r.plan(); got != followPlan(sum, followRow("F2", "a_test.go::TestNeg", "rejected")) {
				t.Fatalf("rejected:\n%s", got)
			}
		})
	}
}

func TestFindingsPlanLeavesClosedRows(t *testing.T) {
	r := newFollowRepo(t)
	body := followPlan(
		followRow("F1", "a_test.go :: TestSum", "wontfix"),
		followRow("F2", "a_test.go :: TestSum", "accepted by the owner"),
		followRow("F3", "a_test.go :: TestSum", "Open (waiting for product)"),
		followRow("F4", "a_test.go :: TestSum", "Fixed (commit abc)"),
	)
	r.writePlan(body)
	r.fix("a + b", "a")
	_, out := r.tsp("findings", "next")
	if got := r.plan(); got != body {
		t.Fatalf("a row a person closed or annotated was overwritten:\n%s", got)
	}
	if !strings.Contains(out, "tsp plan settle --id F3 --status fixed") || strings.Count(out, "plan settle") != 1 {
		t.Fatalf("want exactly the F3 notice:\n%s", out)
	}
	r.fix("a * b", "a")
	_, out = r.tsp("findings", "next")
	if got := r.plan(); got != body {
		t.Fatalf("a row with a note was reopened:\n%s", got)
	}
	if !strings.Contains(out, "tsp plan settle --id F4 --status open") || strings.Count(out, "plan settle") != 1 {
		t.Fatalf("want exactly the F4 notice:\n%s", out)
	}
}

func TestFindingsPlanRowWithSeveralTestsNeedsAllToAgree(t *testing.T) {
	for _, pin := range []string{
		"`a_test.go :: TestSum`, `:: TestNeg`",
		"a_test.go :: TestSum; a_test.go :: TestNeg",
		"a_test.go :: TestSum, TestNeg",
	} {
		t.Run(pin, func(t *testing.T) {
			r := newFollowRepo(t)
			open := followPlan(followRow("F1", pin, "open"))
			r.writePlan(open)
			r.fix("a + b", "a")
			_, out := r.tsp("findings", "next")
			if r.plan() != open {
				t.Fatalf("one of two is still open:\n%s", r.plan())
			}
			noNotice(t, out)
			r.fix("a + b", "-a")
			r.tsp("findings", "next")
			if got := r.plan(); got != followPlan(followRow("F1", pin, "fixed")) {
				t.Fatalf("both fixed:\n%s", got)
			}
		})
	}
}

func TestFindingsPlanNamesTheCommandWhenNotCertain(t *testing.T) {
	r := newFollowRepo(t)
	body := followPlan(
		followRow("F1", "a_test.go :: TestUnrelated", "open"),
		followRow("F7", "pkg/a_test.go :: TestSum", "open"),
		followRow("F8", "a_test.go :: TestSum, a_test.go :: TestUnrecorded", "open"),
	)
	r.writePlan(body)
	r.fix("a + b", "a")
	code, out := r.tsp("findings", "next", "--json")
	var answer struct {
		Message string   `json:"message"`
		Notes   []string `json:"notes"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	if r.plan() != body {
		t.Fatalf("exit %d, an uncertain row changed:\n%s", code, r.plan())
	}
	notes := strings.Join(answer.Notes, "\n")
	for _, id := range []string{"F7", "F8"} {
		command := "tsp plan settle --id " + id + " --status fixed"
		if !strings.Contains(notes, command) || !strings.Contains(answer.Message, command) {
			t.Fatalf("missing %q:\n%s", command, out)
		}
	}
	if strings.Contains(out, "--id F1 ") {
		t.Fatalf("an id alone named a row:\n%s", out)
	}
	if _, text := r.tsp("findings", "check"); !strings.Contains(text, "tsp plan settle --id F7 --status fixed") {
		t.Fatalf("check says nothing:\n%s", text)
	}
}

// A settled row owes admitted evidence: the loop never writes a breach plan check did not already report.
func TestFindingsPlanAddsNoBreach(t *testing.T) {
	r := newFollowRepo(t)
	body := "## Evidence ledger\n\n| id | Admit | Digest |\n| --- | --- | --- |\n| E1 | - | - |\n\n" +
		followPlan(followRow("F1", "a_test.go :: TestSum", "open"))
	r.writePlan(body)
	r.fix("a + b", "a")
	_, out := r.tsp("findings", "next")
	if r.plan() != body || !strings.Contains(out, "row F1 is out of date") || !strings.Contains(out, "never admitted") {
		t.Fatalf("plan:\n%s\n%s", r.plan(), out)
	}
	if strings.Contains(out, "plan settle --id") {
		t.Fatalf("a command that would refuse was printed:\n%s", out)
	}
}

// runPrinted runs the one settle command of an answer exactly as a shell would read it.
func (r followRepo) runPrinted(out string) {
	r.t.Helper()
	var command string
	for _, line := range strings.Split(out, "\n") {
		if _, rest, ok := strings.Cut(line, "run `tsp plan settle "); ok {
			command = "tsp plan settle " + strings.TrimSuffix(rest, "`")
		}
	}
	if command == "" {
		r.t.Fatalf("no command printed:\n%s", out)
	}
	cmd := exec.Command("sh", "-c", `tsp() { "$TSP_BIN" "$@"; }; `+command)
	cmd.Dir, cmd.Env = r.dir, append(os.Environ(), "TSP_BIN="+r.bin)
	if got, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("%s: %v\n%s", command, err, got)
	}
}

// Other rows of a real plan already break plan check; the printed command must run anyway.
func TestFindingsPlanPrintedCommandRuns(t *testing.T) {
	const reason = "it's $(touch pwned) `not` promised | by the contract"
	broken := "| F5 |  no path | high | yes | E1 | - | Open (red) |"
	for _, tc := range []struct {
		name, header, status, verdict string
	}{
		{"fixed", "", "open", ""},
		{"reopened", "", "fixed", "open"},
		{"rejected with a Reason column", " Reason |", "open", "rejected"},
		{"rejected without one", "", "open", "rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFollowRepo(t)
			row, other := followRow("F7", "pkg/a_test.go :: TestSum", tc.status), broken
			body := followPlan(other, row)
			if tc.header != "" {
				body = followPlan(other+" - |", row+" - |")
				body = strings.Replace(body, "| Status |", "| Status |"+tc.header, 1)
				body = strings.Replace(body, "| --- |\n", "| --- | --- |\n", 1)
			}
			r.writePlan(strings.ReplaceAll(body, "\n", "\r\n"))
			want := tc.verdict
			switch tc.verdict {
			case "":
				want = "fixed"
				r.fix("a + b", "a")
			case "open":
				r.fix("a * b", "a")
			case "rejected":
				if code, out := r.tsp("findings", "verdict", "F2", "rejected", "--reason", reason); code != 0 {
					t.Fatalf("verdict: %d %s", code, out)
				}
			}
			_, out := r.tsp("findings", "check")
			r.runPrinted(out)
			got := r.plan()
			if !strings.Contains(got, "TestSum | "+want+" |") || strings.Count(got, "\r\n") != strings.Count(got, "\n") {
				t.Fatalf("plan: %q", got)
			}
			if tc.header != "" && !strings.Contains(got, `it's $(touch pwned)`) {
				t.Fatalf("the reason did not land: %q", got)
			}
			if _, err := os.Stat(filepath.Join(r.dir, "pwned")); err == nil {
				t.Fatal("the reason ran as a command")
			}
		})
	}
}

func TestPlanSettleRejectsWithoutAReasonColumn(t *testing.T) {
	r := newFollowRepo(t)
	r.writePlan(followPlan(followRow("F7", "a_test.go :: TestSum", "open")))
	cmd := exec.Command(r.bin, "plan", "settle", "--id", "F7", "--status", "rejected", "--reason", "not promised")
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "no Reason column") || !strings.Contains(string(out), "not promised") {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(r.plan(), "| rejected |") || strings.Contains(r.plan(), "not promised") {
		t.Fatalf("plan:\n%s", r.plan())
	}
}

func TestFindingsPlanPrintsNoCommandForAnIgnoredPlan(t *testing.T) {
	r := newFollowRepo(t)
	body := followPlan(followRow("F7", "pkg/a_test.go :: TestSum", "open"))
	r.writePlan(body)
	writeIn(t, r.dir, ".git/info/exclude", "docs/\n")
	r.fix("a + b", "a")
	_, out := r.tsp("findings", "next")
	if r.plan() != body || !strings.Contains(out, "row F7 is out of date") || !strings.Contains(out, "git ignores") || strings.Contains(out, "plan settle --id") {
		t.Fatalf("plan:\n%s\n%s", r.plan(), out)
	}
}

func TestFindingsPlanNeverStopsTheLoop(t *testing.T) {
	row := followRow("F1", "a_test.go :: TestSum", "open")
	for name, setup := range map[string]func(followRepo) string{
		"missing":     func(followRepo) string { return "" },
		"no findings": func(r followRepo) string { r.writePlan("# Plan\n" + row + "\n"); return r.plan() },
		"cut table": func(r followRepo) string {
			r.writePlan(followPlan(row, "stray line", followRow("F2", "a_test.go :: TestNeg", "open")))
			return r.plan()
		},
		"short row": func(r followRepo) string {
			r.writePlan(followPlan("| F1 | a_test.go :: TestSum | open |"))
			return r.plan()
		},
		"unreadable": func(r followRepo) string {
			r.writePlan(followPlan(row))
			body := r.plan()
			if err := os.Chmod(filepath.Join(r.dir, followPlanPath), 0); err != nil {
				r.t.Fatal(err)
			}
			return body
		},
		"locked by another writer": func(r followRepo) string {
			r.writePlan(followPlan(row))
			lock, err := plan.LockPlan(filepath.Join(r.dir, followPlanPath))
			if err != nil {
				r.t.Fatal(err)
			}
			r.t.Cleanup(func() { plan.UnlockPlan(lock) })
			return r.plan()
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFollowRepo(t)
			body := setup(r)
			r.fix("a + b", "a")
			code, out := r.tsp("findings", "next")
			if code == 2 {
				t.Fatalf("the plan stopped the loop:\n%s", out)
			}
			path := filepath.Join(r.dir, followPlanPath)
			if body == "" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("a plan appeared: %v", err)
				}
				noNotice(t, out)
				return
			}
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
			if r.plan() != body {
				t.Fatalf("rewritten:\n%s", r.plan())
			}
		})
	}
}

func TestFindingsPlanLeavesAReadOnlyPlan(t *testing.T) {
	r := newFollowRepo(t)
	body := followPlan(followRow("F1", "a_test.go :: TestSum", "open"))
	r.writePlan(body)
	if err := os.Chmod(filepath.Join(r.dir, followPlanPath), 0o444); err != nil {
		t.Fatal(err)
	}
	r.fix("a + b", "a")
	code, out := r.tsp("findings", "next")
	if code == 2 || r.plan() != body {
		t.Fatalf("exit %d\n%s\n%s", code, out, r.plan())
	}
	if !strings.Contains(out, "not writable") || strings.Contains(out, "plan settle --id") {
		t.Fatalf("notice:\n%s", out)
	}
}

func TestFindingsPlanThroughSymlinks(t *testing.T) {
	row := followRow("F1", "a_test.go :: TestSum", "open")
	for _, tc := range []struct {
		name, link, target, real string
		outside, commit, follows bool
	}{
		{name: "file outside", link: followPlanPath, real: "plan.md", target: "plan.md", outside: true},
		{name: "directory outside", link: "docs/testing", real: "test-plan.md", outside: true},
		{name: "directory inside", link: "docs/testing", real: "kept/test-plan.md", target: "../kept", commit: true, follows: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFollowRepo(t)
			base := r.dir
			if tc.outside {
				base = t.TempDir()
				tc.target = filepath.Join(base, tc.target)
			}
			real := filepath.Join(base, tc.real)
			if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
				t.Fatal(err)
			}
			writeIn(t, base, tc.real, followPlan(row))
			link := filepath.Join(r.dir, tc.link)
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(tc.target, link); err != nil {
				t.Fatal(err)
			}
			if tc.commit {
				r.commit("plan", tc.real, tc.link)
			} else {
				writeIn(t, r.dir, ".git/info/exclude", "docs/\n")
			}
			r.fix("a + b", "a")
			code, out := r.tsp("findings", "next")
			got, err := os.ReadFile(real)
			if err != nil {
				t.Fatal(err)
			}
			want := followPlan(row)
			if tc.follows {
				want = followPlan(followRow("F1", "a_test.go :: TestSum", "fixed"))
			}
			if code == 2 || string(got) != want {
				t.Fatalf("exit %d\n%s\nplan:\n%s", code, out, got)
			}
			if again, second := r.tsp("findings", "next"); again == 2 {
				t.Fatalf("writing the plan stopped the loop:\n%s", second)
			}
		})
	}
}
