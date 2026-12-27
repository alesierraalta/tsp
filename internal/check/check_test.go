package check

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/plan"
)

type fakeRepo struct {
	root     string
	status   string
	diffOut  string
	rootErr  error
	plan     string
	planPath string
	plans    map[string]string
	config   string
	planErr  bool
	ignored  bool
	optOut   bool
	existing []string
	witness  Witness
	judgeErr error
	judged   int
	// diff is what `git diff --name-only -z <since> --` answers: NUL-separated paths, like git prints.
	diff string
	// diffErr, when set, is the failure of that range read.
	diffErr error
	// sinceErr, when set, is a --since that does not resolve to a commit.
	sinceErr error
	// gentle reports whether a verified Gentle session runs the check.
	gentle bool
}

func (f *fakeRepo) deps() Deps {
	return Deps{
		Git: func(dir string, args ...string) (string, error) {
			if f.rootErr != nil {
				return "", f.rootErr
			}
			switch args[0] {
			case "rev-parse":
				if len(args) > 1 && args[1] == "--verify" {
					if f.sinceErr != nil {
						return "", f.sinceErr
					}
					return "deadbeef", nil
				}
				return f.root + "\n", nil
			case "diff":
				if f.diffErr != nil {
					return "", f.diffErr
				}
				// diffOut is a --base range read; diff is the --since range. One fixture answers both.
				if f.diff != "" || f.diffOut == "" {
					return f.diff, nil
				}
				return f.diffOut, nil
			case "check-ignore":
				// `git check-ignore -q` exits 0 (no error) only when the path is ignored.
				if f.ignored {
					return "", nil
				}
				return "", errors.New("exit status 1")
			}
			return f.status, nil
		},
		Gentle: func() bool { return f.gentle },
		RedCheck: func(root string) (Witness, error) {
			f.judged++
			return f.witness, f.judgeErr
		},
		Exists: func(root, rel string) bool {
			rel = filepath.ToSlash(filepath.Clean(rel))
			for _, e := range f.existing {
				if filepath.ToSlash(filepath.Clean(e)) == rel {
					return true
				}
			}
			return false
		},
		ReadFile: func(path string) (string, error) {
			if path == f.root+"/"+optOutName {
				if f.optOut {
					return "", nil
				}
				return "", fs.ErrNotExist
			}
			if path == f.root+"/"+plan.ConfigName {
				if f.config == "" {
					return "", fs.ErrNotExist
				}
				return f.config, nil
			}
			if f.plans != nil {
				rel, err := filepath.Rel(f.root, path)
				if err != nil {
					return "", fs.ErrNotExist
				}
				body, ok := f.plans[rel]
				if !ok || f.planErr {
					return "", fs.ErrNotExist
				}
				return body, nil
			}
			declared := f.planPath
			if declared == "" {
				declared = plan.DefaultPath
			}
			if path != f.root+"/"+declared || f.planErr {
				return "", fs.ErrNotExist
			}
			return f.plan, nil
		},
	}
}

const owing = "## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
	"| Security | `appsec-adversarial-auditor` | input | pending |\n\n" +
	"## Ranked targets\n\n| Target | Verdict | Status |\n|---|---|---|\n| 1. auth | probe | done |\n"

const settled = "## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
	"| Security | `appsec-adversarial-auditor` | input | done |\n\n" +
	"## Ranked targets\n\n| Target | Verdict | Status |\n|---|---|---|\n| 1. auth | probe | done |\n"

const micro = "Micro: internal/text/trim.go · touches none\n\n" +
	"## Findings\n\n| Id | Finding | Status |\n|---|---|---|\n\n" +
	"## Evidence ledger\n\n| Id | Claim | Mutate | Label |\n|---|---|---|---|\n" +
	"| E1 | pinned | strings.TrimSpace(s) => s @ internal/text/trim.go:7 | observado |\n"

func porcelain(entries ...string) string {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e)
		b.WriteByte(0)
	}
	return b.String()
}

// The question a host cannot answer for us is which session did what; the question any host can
// answer is what the repository shows. This one needs no hook payload and no transcript, so it
// works the same from a Claude Stop hook, another agent, a Makefile, or CI.
func TestCheckReadsTheRepositoryAlone(t *testing.T) {
	cases := []struct {
		name     string
		repo     *fakeRepo
		wantExit int
		wantOut  string
	}{
		{
			name:     "changed source, no plan and no test",
			repo:     &fakeRepo{root: "/r", status: porcelain(" M src/app.js"), planErr: true},
			wantExit: 1, wantOut: "no test was added or changed",
		},
		{
			name:     "changed source and a plan that owes breadth",
			repo:     &fakeRepo{root: "/r", status: porcelain(" M src/app.js"), plan: owing},
			wantExit: 1, wantOut: "appsec-adversarial-auditor",
		},
		{
			name:     "changed source and a settled plan",
			repo:     &fakeRepo{root: "/r", status: porcelain(" M src/app.js"), plan: settled},
			wantExit: 0, wantOut: "owes nothing",
		},
		{
			name:     "no production source changed",
			repo:     &fakeRepo{root: "/r", status: porcelain(" M README.md", " M tests/a.test.js"), planErr: true},
			wantExit: 0, wantOut: "no production source",
		},
		{
			name:     "not a repository",
			repo:     &fakeRepo{rootErr: errors.New("not a git repository")},
			wantExit: 0, wantOut: "not a git repository",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Run(".", tc.repo.deps())
			if res.Exit != tc.wantExit {
				t.Fatalf("exit = %d, want %d: %s", res.Exit, tc.wantExit, res.Text)
			}
			if !strings.Contains(res.Text, tc.wantOut) {
				t.Fatalf("text missing %q:\n%s", tc.wantOut, res.Text)
			}
		})
	}
}

// test-strategy 0.7 writes no plan: the tests are the deliverable. Without a plan, check asks for the
// one thing the tree can corroborate, a new test that fails on HEAD's code, or the repository's opt-out.
func TestCheckWithoutAPlanAsksForAWitness(t *testing.T) {
	src := porcelain(" M src/app.js", " M tests/app.test.js")
	cases := []struct {
		name       string
		repo       *fakeRepo
		wantExit   int
		wantOut    string
		wantJudged int
	}{
		{
			name:     "a new test fails on HEAD",
			repo:     &fakeRepo{root: "/r", status: src, planErr: true, witness: Witness{TestFiles: []string{"tests/app.test.js"}, Red: []string{"rejects empty"}, PinsNothing: []string{"keeps order"}}},
			wantExit: 0, wantOut: "1 new test(s) fail on HEAD's code: rejects empty", wantJudged: 1,
		},
		{
			name:     "every new test passes on HEAD",
			repo:     &fakeRepo{root: "/r", status: src, planErr: true, witness: Witness{TestFiles: []string{"tests/app.test.js"}, PinsNothing: []string{"keeps order"}}},
			wantExit: 1, wantOut: "no new test fails on HEAD's code", wantJudged: 1,
		},
		{
			name:     "the new tests cannot be judged",
			repo:     &fakeRepo{root: "/r", status: src, planErr: true, judgeErr: errors.New("cannot infer how to run the changed tests: pass --suite")},
			wantExit: 1, wantOut: "the new tests could not be judged: cannot infer", wantJudged: 1,
		},
		{
			name:     "the repository opted out",
			repo:     &fakeRepo{root: "/r", status: porcelain(" M src/app.js"), planErr: true, optOut: true},
			wantExit: 0, wantOut: ".no-testing-gate", wantJudged: 0,
		},
		{
			name:     "a plan keeps its legacy reading",
			repo:     &fakeRepo{root: "/r", status: src, plan: settled},
			wantExit: 0, wantOut: "owes nothing", wantJudged: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Run(".", tc.repo.deps())
			if res.Exit != tc.wantExit || !strings.Contains(res.Text, tc.wantOut) {
				t.Fatalf("exit = %d, want %d; text missing %q:\n%s", res.Exit, tc.wantExit, tc.wantOut, res.Text)
			}
			if strings.Contains(res.Text, "no test plan") {
				t.Fatalf("check still asks for a plan the skill no longer writes:\n%s", res.Text)
			}
			if tc.repo.judged != tc.wantJudged {
				t.Fatalf("red check ran %d time(s), want %d", tc.repo.judged, tc.wantJudged)
			}
		})
	}
}

// A micro plan owes no layer sweep, so check passes it, and never says a layer was swept.
func TestCheckPassesAMicroPlanWithoutClaimingEveryLayer(t *testing.T) {
	res := Run(".", (&fakeRepo{root: "/r", status: porcelain(" M src/app.js"), plan: micro}).deps())
	if res.Exit != 0 || !strings.Contains(res.Text, "micro plan") || strings.Contains(res.Text, "every assigned layer") {
		t.Fatalf("exit = %d:\n%s", res.Exit, res.Text)
	}
}

func TestCheckReadsTheDeclaredPlan(t *testing.T) {
	const declared = "docs/testing/scoped-plan.md"
	repo := &fakeRepo{
		root:   "/r",
		status: porcelain(" M src/app.js"),
		plans: map[string]string{
			plan.DefaultPath: owing,
			declared:         settled,
		},
		config: `{"planPath":"` + declared + `"}`,
	}
	res := Run(".", repo.deps())
	if res.Exit != 0 {
		t.Fatalf("exit = %d, want 0: %s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, declared) || strings.Contains(res.Text, plan.DefaultPath) {
		t.Fatalf("text = %s", res.Text)
	}
}

func TestCheckPathBeatsTheDeclaration(t *testing.T) {
	const explicit = "docs/testing/explicit-plan.md"
	repo := &fakeRepo{
		root:   "/r",
		status: porcelain(" M src/app.js"),
		plans: map[string]string{
			"docs/testing/declared-plan.md": owing,
			explicit:                        settled,
		},
		config: `{"planPath":"docs/testing/declared-plan.md"}`,
	}
	deps := repo.deps()
	deps.PlanPath = explicit
	res := Run(".", deps)
	if res.Exit != 0 {
		t.Fatalf("exit = %d, want 0: %s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, explicit) || strings.Contains(res.Text, "declared-plan.md") {
		t.Fatalf("text = %s", res.Text)
	}
}

func TestCheckRefusesAnAbsolutePath(t *testing.T) {
	deps := (&fakeRepo{root: "/r", status: porcelain(" M src/app.js"), plan: settled}).deps()
	deps.PlanPath = "/tmp/outside-plan.md"
	res := Run(".", deps)
	if res.Exit != 1 {
		t.Fatalf("exit = %d, want 1: %s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, "--path") {
		t.Fatalf("text = %q, want the flag named", res.Text)
	}
}

func TestCheckResolvesARelativePathAgainstTheRoot(t *testing.T) {
	const rootOnly = "docs/testing/root-only.md"
	repo := &fakeRepo{
		root:   "/repository-root",
		status: porcelain(" M src/app.js"),
		plans:  map[string]string{rootOnly: settled},
	}
	deps := repo.deps()
	deps.PlanPath = rootOnly
	res := Run("/repository-root/subdirectory", deps)
	if res.Exit != 0 {
		t.Fatalf("exit = %d, want 0: %s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, rootOnly) {
		t.Fatalf("text = %q, want the root-relative plan named", res.Text)
	}
}

// A declaration that cannot be read is the check unable to say what the repository requires, so it fails
// closed: reporting it as a debt would invite a run the check cannot justify.
func TestCheckNamesABrokenDeclaration(t *testing.T) {
	repo := &fakeRepo{root: "/r", status: porcelain(" M src/app.js"), config: `{`}
	res := Run(".", repo.deps())
	if res.Exit != 2 {
		t.Fatalf("exit = %d, want 2", res.Exit)
	}
	for _, want := range []string{"the plan declaration could not be read", plan.ConfigName} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("text missing %q:\n%s", want, res.Text)
		}
	}
}

func TestCheckFallsBackToTheDefaultWhenNothingIsDeclared(t *testing.T) {
	repo := &fakeRepo{root: "/r", status: porcelain(" M src/app.js"), plan: settled}
	res := Run(".", repo.deps())
	if res.Exit != 0 || !strings.Contains(res.Text, plan.DefaultPath) {
		t.Fatalf("exit = %d, text = %s", res.Exit, res.Text)
	}
}

// Every host can read plain text; only some can read a hook schema.
func TestTextNamesEveryChangedFileUpToALimit(t *testing.T) {
	var entries []string
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		entries = append(entries, " M src/"+n+".js")
	}
	res := Run(".", (&fakeRepo{root: "/r", status: porcelain(entries...), planErr: true}).deps())
	if !strings.Contains(res.Text, "src/a.js") || !strings.Contains(res.Text, "and 2 more") {
		t.Fatalf("text = %s", res.Text)
	}
}

// A plan git will never version is persistence without a record: the run's central artifact can
// vanish from history while check reports the repository as settled. It is a warning, not a block.
func TestCheckNamesAPlanGitIgnores(t *testing.T) {
	repo := &fakeRepo{root: "/r", status: porcelain(" M README.md"), plan: settled, ignored: true}
	res := Run(".", repo.deps())
	if res.Exit != 0 {
		t.Fatalf("an ignored plan is a warning, not a block: exit = %d: %s", res.Exit, res.Text)
	}
	for _, want := range []string{plan.DefaultPath, "git ignores", "versioned"} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("text missing %q:\n%s", want, res.Text)
		}
	}
}

// The caveat must not depend on the diff: a warning that only appears when source changed would
// vanish on exactly the quiet runs whose plan still needs to be persisted.
func TestIgnoredPlanWarnsEvenWithNoChangedSource(t *testing.T) {
	repo := &fakeRepo{root: "/r", status: porcelain(" M README.md", " M tests/a.test.js"), plan: settled, ignored: true}
	res := Run(".", repo.deps())
	if res.Exit != 0 {
		t.Fatalf("exit = %d: %s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, "git ignores") {
		t.Fatalf("text = %s", res.Text)
	}
	if !strings.Contains(res.Text, "no production source") {
		t.Fatalf("the ordinary verdict must survive the warning: %s", res.Text)
	}
}

// A tracked plan under version control is the good case and must add nothing.
func TestTrackedPlanAddsNoWarning(t *testing.T) {
	repo := &fakeRepo{root: "/r", status: porcelain(" M src/app.js"), plan: settled}
	res := Run(".", repo.deps())
	if strings.Contains(res.Text, "git ignores") {
		t.Fatalf("a versioned plan needs no caveat:\n%s", res.Text)
	}
}

// No repository, no plan, no claim: the versioning caveat must stay quiet and must not break the
// verdicts check already produced.
func TestVersioningCaveatStaysQuietWithoutARepositoryOrAPlan(t *testing.T) {
	cases := []struct {
		name string
		repo *fakeRepo
	}{
		{"not a repository", &fakeRepo{rootErr: errors.New("not a git repository"), plan: settled, ignored: true}},
		{"no plan file", &fakeRepo{root: "/r", status: porcelain(" M src/app.js"), planErr: true, ignored: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Run(".", tc.repo.deps())
			if strings.Contains(res.Text, "git ignores") {
				t.Fatalf("the caveat must stay quiet here:\n%s", res.Text)
			}
		})
	}
}

// Two runs share one plan: the declaration's run decides what check reports. Another run's pending
// rows are not this run's debt, so a settled declared run passes even while another run still owes —
// the whole-plan reading would fail the manual check on rows it was never asked about.
func TestCheckScopesToTheDeclaredRunAcrossTwoRuns(t *testing.T) {
	repo := &fakeRepo{
		root:   "/r",
		status: porcelain(" M src/app.js"),
		plans:  map[string]string{plan.DefaultPath: twoRunPlan},
		config: `{"run":"run-a"}`,
	}
	res := Run(".", repo.deps())
	if res.Exit != 0 {
		t.Fatalf("exit = %d, want 0: run-a owes nothing while run-b is another run's debt:\n%s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, "owes nothing") || !strings.Contains(res.Text, "for run run-a") {
		t.Fatalf("text must say the declared run's verdict by name:\n%s", res.Text)
	}
	for _, otherRun := range []string{"database-persistence-testing", "2. billing"} {
		if strings.Contains(res.Text, otherRun) {
			t.Fatalf("text prints run-b's row %q as if it were run-a's:\n%s", otherRun, res.Text)
		}
	}
}

// A declared run no row carries cannot borrow the finished rows of other runs as its own proof of
// completion: check fails closed with the scoped problem named, instead of reporting owes nothing.
func TestCheckFailsClosedWhenTheDeclaredRunHasNoRow(t *testing.T) {
	settledOtherRun := "## Layer matrix\n\n| Layer | Skill | Scope | Status | Run |\n|---|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | input | done | run-b |\n\n" +
		"## Ranked targets\n\n| Target | Verdict | Status | Run |\n|---|---|---|---|\n" +
		"| 1. auth | probe | done | run-b |\n"
	repo := &fakeRepo{
		root:   "/r",
		status: porcelain(" M src/app.js"),
		plans:  map[string]string{plan.DefaultPath: settledOtherRun},
		config: `{"run":"run-x"}`,
	}
	res := Run(".", repo.deps())
	if res.Exit != 1 {
		t.Fatalf("exit = %d, want 1: a run nobody opened is never an all-clear:\n%s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, `run "run-x"`) {
		t.Fatalf("text must name the missing run:\n%s", res.Text)
	}
	if strings.Contains(res.Text, "owes nothing") {
		t.Fatalf("other runs' finished rows are not this run's completion:\n%s", res.Text)
	}
}

// The manual check keeps its legacy whole-plan reading when the declaration names no run: without a
// selected run there is no scope, and every pending row is still owed work somebody can pick up.
func TestCheckKeepsTheWholePlanWhenNoRunIsDeclared(t *testing.T) {
	repo := &fakeRepo{
		root:   "/r",
		status: porcelain(" M src/app.js"),
		plans:  map[string]string{plan.DefaultPath: twoRunPlan},
		config: `{"planPath":"` + plan.DefaultPath + `"}`,
	}
	res := Run(".", repo.deps())
	if res.Exit != 1 {
		t.Fatalf("exit = %d, want 1: the legacy whole-plan reading counts every pending row:\n%s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, "database-persistence-testing") {
		t.Fatalf("text = %s, want the pending row from the whole plan", res.Text)
	}
}

const twoRunPlan = "## Layer matrix\n\n| Layer | Skill | Scope | Status | Run |\n|---|---|---|---|---|\n" +
	"| Security | `appsec-adversarial-auditor` | input | done | run-a |\n" +
	"| Persistence | `database-persistence-testing` | input | pending | run-b |\n\n" +
	"## Ranked targets\n\n| Target | Verdict | Status | Run |\n|---|---|---|---|\n" +
	"| 1. auth | probe | done | run-a |\n" +
	"| 2. billing | probe | pending | run-b |\n"

// waiverRepo is a real git repository with one changed production file and no plan.
func waiverRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n\n// renamed nothing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A change that warrants no test is waived by a person with a reason, for that change only: the
// waiver is a versioned file, and editing the code again brings the witness requirement back.
func TestNoTestNeededWaivesThisChangeOnly(t *testing.T) {
	dir := waiverRepo(t)
	judged := 0
	deps := func(waive string) Deps {
		return Deps{Waive: waive, RedCheck: func(string) (Witness, error) { judged++; return Witness{}, nil }}
	}

	rec := Run(dir, deps("comment-only change"))
	if rec.Exit != 0 || !strings.Contains(rec.Text, "recorded in "+WaiverName+": comment-only change") {
		t.Fatalf("recording: exit %d\n%s", rec.Exit, rec.Text)
	}
	if _, err := os.Stat(filepath.Join(dir, WaiverName)); err != nil {
		t.Fatalf("the waiver must be a file in the repository: %v", err)
	}

	again := Run(dir, deps(""))
	if again.Exit != 0 || !strings.Contains(again.Text, "needs no new test (waived: comment-only change)") || judged != 0 {
		t.Fatalf("waived change: exit %d, red check ran %d time(s)\n%s", again.Exit, judged, again.Text)
	}

	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n\nfunc F() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed := Run(dir, deps(""))
	if changed.Exit != 1 || strings.Contains(changed.Text, "waived") || judged != 1 {
		t.Fatalf("a waiver must not cover code written after it: exit %d, red check ran %d time(s)\n%s", changed.Exit, judged, changed.Text)
	}
}

func TestNoTestNeededIsRefusedWhenAPlanExists(t *testing.T) {
	dir := waiverRepo(t)
	if err := os.MkdirAll(filepath.Join(dir, "docs/testing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, plan.DefaultPath), []byte(settled), 0o644); err != nil {
		t.Fatal(err)
	}
	res := Run(dir, Deps{Waive: "comment-only change"})
	if res.Exit != 2 || !strings.Contains(res.Text, "--no-test-needed") {
		t.Fatalf("exit %d\n%s", res.Exit, res.Text)
	}
	if _, err := os.Stat(filepath.Join(dir, WaiverName)); err == nil {
		t.Fatal("a refused waiver must write nothing")
	}
}

// A commit range is judged on its own tests, never on the plan document: an unfinished target in the
// repository's plan must not block an unrelated pull request.
func TestBaseModeAsksForAWitnessEvenWhenThePlanOwes(t *testing.T) {
	repo := &fakeRepo{
		root:    "/r",
		plan:    owing,
		diffOut: "src/app.js\x00tests/app.test.js\x00",
		witness: Witness{TestFiles: []string{"tests/app.test.js"}, Red: []string{"rejects empty"}},
	}
	res := Run(".", Deps{Git: repo.deps().Git, RedCheck: repo.deps().RedCheck, ReadFile: repo.deps().ReadFile, Exists: repo.deps().Exists, Base: "origin/main"})
	if res.Exit != 0 || !strings.Contains(res.Text, "the plan document is not consulted") || !strings.Contains(res.Text, "1 new test(s) fail on HEAD's code") {
		t.Fatalf("exit = %d, want 0 with the range's witness verdict:\n%s", res.Exit, res.Text)
	}
}

// A plan file records one session, so naming one beside a commit range is a usage error, not a
// silently ignored flag.
func TestBaseModeRefusesAPlanFile(t *testing.T) {
	repo := &fakeRepo{root: "/r", plan: owing, diffOut: "src/app.js\x00"}
	res := Run(".", Deps{Git: repo.deps().Git, ReadFile: repo.deps().ReadFile, Exists: repo.deps().Exists, Base: "origin/main", PlanPath: "docs/testing/test-plan.md"})
	if res.Exit != 2 || !strings.Contains(res.Text, "a plan file answer for the working tree") {
		t.Fatalf("exit = %d, want 2 naming the refusal:\n%s", res.Exit, res.Text)
	}
}

// A change that introduces a package cannot compile its tests against the base commit. That is what the
// change is for, so the range check names it as a witness instead of failing the pull request.
func TestBaseModeReportsTheCodeOnlyTheChangeHas(t *testing.T) {
	repo := &fakeRepo{
		root:    "/r",
		plan:    owing,
		diffOut: "internal/quality/quality.go\x00internal/quality/quality_test.go\x00",
		witness: Witness{TestFiles: []string{"internal/quality/quality_test.go"}, NewCode: []string{"internal/quality"}},
	}
	res := Run(".", Deps{Git: repo.deps().Git, RedCheck: repo.deps().RedCheck, ReadFile: repo.deps().ReadFile, Exists: repo.deps().Exists, Base: "origin/main"})
	if res.Exit != 0 || !strings.Contains(res.Text, "the base commit does not define") || !strings.Contains(res.Text, "internal/quality") {
		t.Fatalf("exit = %d, want 0 naming the package the change introduces:\n%s", res.Exit, res.Text)
	}
}

// A range can warrant no test exactly as a working tree can: the release bump is the case that exposed
// it. The waiver travels in the commit, and the range check names it instead of demanding a witness.
func TestBaseModeHonoursAWaiverCommittedWithTheRange(t *testing.T) {
	repo := &fakeRepo{
		root:    "/r",
		plan:    owing,
		diffOut: "internal/buildinfo/buildinfo.go\x00",
		plans: map[string]string{
			WaiverName: `{"fingerprint":"sha256:x","files":["internal/buildinfo/buildinfo.go"],"reason":"the release number is not a behaviour","recorded":"2026-10-24T00:00:00Z"}`,
		},
	}
	res := Run(".", Deps{Git: repo.deps().Git, ReadFile: repo.deps().ReadFile, Exists: repo.deps().Exists, Base: "origin/main"})
	if res.Exit != 0 || !strings.Contains(res.Text, "no test is required for this range") || !strings.Contains(res.Text, "the release number is not a behaviour") {
		t.Fatalf("exit = %d, want 0 naming the committed waiver:\n%s", res.Exit, res.Text)
	}
	if repo.judged != 0 {
		t.Fatalf("the witness question was asked %d times, want 0 with a committed waiver", repo.judged)
	}
}

// A waiver for other files covers nothing: the range it was written for is the only range it answers.
func TestBaseModeIgnoresAWaiverForOtherFiles(t *testing.T) {
	repo := &fakeRepo{
		root:    "/r",
		plan:    owing,
		diffOut: "internal/buildinfo/buildinfo.go\x00",
		plans: map[string]string{
			WaiverName: `{"fingerprint":"sha256:x","files":["internal/other.go"],"reason":"unrelated","recorded":"2026-10-24T00:00:00Z"}`,
		},
	}
	res := Run(".", Deps{Git: repo.deps().Git, ReadFile: repo.deps().ReadFile, Exists: repo.deps().Exists, Base: "origin/main"})
	if res.Exit == 0 || strings.Contains(res.Text, "no test is required for this range") {
		t.Fatalf("exit = %d, want the range judged on its own test:\n%s", res.Exit, res.Text)
	}
}

// Recording one for a range is allowed, because the alternative is a tautological test or a red gate.
func TestBaseModeRecordsAWaiverForTheRange(t *testing.T) {
	root := t.TempDir()
	repo := &fakeRepo{root: root, plan: owing, diffOut: "internal/buildinfo/buildinfo.go\x00"}
	repo.plans = map[string]string{"internal/buildinfo/buildinfo.go": "package buildinfo\n"}
	res := Run(".", Deps{Git: repo.deps().Git, ReadFile: repo.deps().ReadFile, Exists: repo.deps().Exists, Base: "origin/main", Waive: "the release number is not a behaviour"})
	if res.Exit != 0 || !strings.Contains(res.Text, "recorded in "+WaiverName) {
		t.Fatalf("exit = %d, want 0 recording the waiver:\n%s", res.Exit, res.Text)
	}
}

func TestRedCheckTimeoutErrorVerdict(t *testing.T) {
	repo := &fakeRepo{
		root:     "/r",
		diffOut:  "internal/a.go\x00internal/a_test.go\x00",
		plan:     owing,
		judgeErr: errors.New("timed out after 150ms"),
	}
	d := repo.deps()
	d.Base = "origin/main"
	res := Run(".", d)
	if res.Exit != 1 {
		t.Fatalf("exit = %d, want 1:\n%s", res.Exit, res.Text)
	}
	if !strings.Contains(res.Text, "the new tests could not be judged: timed out after") || strings.Contains(res.Text, "no new test fails") {
		t.Fatalf("unexpected text:\n%s", res.Text)
	}
	if res.ReasonCode != ReasonError {
		t.Fatalf("unexpected reasonCode=%q reason=%q", res.ReasonCode, res.Reason)
	}
}

// A suite tsp ran but could not read test by test is marked as unjudgeable, and the cause it carries is exactly
// the sentence that says why — not the verdict text around it (#653 review 1, finding 7).
func TestCheckMarksAnUnjudgeableSuite(t *testing.T) {
	src := porcelain(" M src/app.js", " M tests/app.test.js")
	suiteErr := bench.NoOutcome(`the changed tests could not be run test by test with "sh run-suite.sh": no usable report`)
	repo := &fakeRepo{root: "/r", status: src, planErr: true, judgeErr: suiteErr}
	res := Run(".", repo.deps())
	if res.Exit != 1 || !res.Unjudgeable {
		t.Fatalf("exit = %d unjudgeable = %v, want 1 true:\n%s", res.Exit, res.Unjudgeable, res.Text)
	}
	want := "the new tests could not be judged: " + suiteErr.Error()
	if res.Cause != want {
		t.Fatalf("cause = %q, want exactly %q", res.Cause, want)
	}
	if !strings.Contains(res.Text, want) {
		t.Fatalf("the cause stays in the text:\n%s", res.Text)
	}
}

// Only a suite that ran and named no usable outcome is unjudgeable: an error that says the tree is not a
// repository, or that the run was cut, keeps the reporting it always had (#653 review 1, finding 7).
func TestCheckDoesNotMarkEveryErrorUnjudgeable(t *testing.T) {
	src := porcelain(" M src/app.js", " M tests/app.test.js")
	failure := errors.New("not inside a git repository: /r")
	repo := &fakeRepo{root: "/r", status: src, planErr: true, judgeErr: failure}
	res := Run(".", repo.deps())
	if res.Exit != 1 || res.Unjudgeable {
		t.Fatalf("exit = %d unjudgeable = %v, want 1 false:\n%s", res.Exit, res.Unjudgeable, res.Text)
	}
	if res.Cause != "" {
		t.Fatalf("cause = %q, want none for an ordinary failure", res.Cause)
	}
	if !strings.Contains(res.Text, "the new tests could not be judged: "+failure.Error()) {
		t.Fatalf("the failure stays in the text:\n%s", res.Text)
	}
}

// A repository that configures pytest python_files keeps a directory-named Python test as the witness.
func TestCheckHonoursPytestPythonFilesInTestDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pytest.ini"), []byte("[pytest]\npython_files = check_*.py\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := &fakeRepo{
		root:    root,
		status:  porcelain(" M src/app.js", "?? tests/check_api.py"),
		planErr: true,
		witness: Witness{TestFiles: []string{"tests/check_api.py"}, Red: []string{"rejects empty"}},
	}
	res := Run(".", repo.deps())
	if res.Exit != 0 || !strings.Contains(res.Text, "new test") || repo.judged != 1 {
		t.Fatalf("exit=%d judged=%d text=%q, want the configured Python test counted and judged", res.Exit, repo.judged, res.Text)
	}
}
