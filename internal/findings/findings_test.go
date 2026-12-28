package findings_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/findings"
	"github.com/alesierraalta/tsp/internal/testutil"
)

const wait = 30 * time.Second
const redTest = "package sample\nimport \"testing\"\n// Keeps the promise.\nfunc TestPromise(t *testing.T) { if Value() != 1 { t.Fatal(\"broken\") } }\n"

// TestMain gives the tests that cannot set the environment, the parallel ones, a home that is not the user's.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "tsp-findings-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("TSP_HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func command(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command(args[0], args[1:]...)
	c.Dir = dir
	b, e := c.CombinedOutput()
	if e != nil {
		t.Fatalf("%v: %v: %s", args, e, b)
	}
	return strings.TrimSpace(string(b))
}
func put(t *testing.T, dir, name, body string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}
func repo(t *testing.T) string {
	t.Helper()
	t.Setenv("TSP_HOME", t.TempDir())
	return sampleRepo(t)
}

// sampleRepo is repo for a parallel test, which may not set the environment: its state goes to the home of TestMain.
func sampleRepo(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("real git and Go runners")
	}
	d := t.TempDir()
	command(t, d, "git", "init", "-b", "topic")
	command(t, d, "git", "config", "user.email", "test@example.invalid")
	command(t, d, "git", "config", "user.name", "Test")
	put(t, d, "go.mod", "module example.invalid/sample\n\ngo 1.22\n")
	put(t, d, "value.go", "package sample\nfunc Value() int { return 0 }\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "base")
	return d
}

// commitPending commits whatever the test wrote, as the loop's contract asks before it judges.
func commitPending(t *testing.T, d string) {
	t.Helper()
	if strings.TrimSpace(command(t, d, "git", "status", "--porcelain")) == "" {
		return
	}
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "test round")
}

// recordSuite commits the round and records it with an explicit suite, as record does for the inferred one.
func recordSuite(t *testing.T, d, suite string) (string, int) {
	t.Helper()
	commitPending(t, d)
	return findings.Record(d, suite, "", wait)
}

func record(t *testing.T, d string) {
	t.Helper()
	commitPending(t, d)
	out, code := recordSuite(t, d, "")
	want := "F1 recorded value_test.go example.invalid/sample.TestPromise\n"
	if code != 0 || out != want {
		t.Fatalf("record exit=%d: %q want %q", code, out, want)
	}
}
func review(t *testing.T, d string, n int, status string, fixed, open, newCount, regressed, need, code int) {
	t.Helper()
	before := command(t, d, "git", "status", "--porcelain", "--untracked-files=all")
	out, got := findings.Check(d, wait)
	want := fmt.Sprintf("review %d on topic: %d fixed, %d open, %d new, %d regressed", n, fixed, open, newCount, regressed)
	if need > 0 {
		want += fmt.Sprintf(", %d need review", need)
	}
	want += "\nF1 " + status + " value_test.go example.invalid/sample.TestPromise — Keeps the promise.\n"
	if got != code || out != want {
		t.Fatalf("check exit=%d want=%d\ngot: %q\nwant: %q", got, code, out, want)
	}
	if after := command(t, d, "git", "status", "--porcelain", "--untracked-files=all"); after != before {
		t.Fatalf("repository changed: %q -> %q", before, after)
	}
}
func TestD1StorageAndBranchIsolation(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)
	files, e := filepath.Glob(filepath.Join(os.Getenv("TSP_HOME"), "findings", "*", "topic.json"))
	if e != nil || len(files) != 1 {
		t.Fatalf("registry under TSP_HOME: %v %v", files, e)
	}
	command(t, d, "git", "switch", "-c", "other/branch")
	out, c := findings.Check(d, wait)
	if c != 0 || out != "no findings recorded on other/branch\n" {
		t.Fatalf("separate branch: %d %q", c, out)
	}
	record(t, d)
	files, _ = filepath.Glob(filepath.Join(os.Getenv("TSP_HOME"), "findings", "*", "*.json"))
	if len(files) != 2 {
		t.Fatalf("branch registries: %v", files)
	}
	command(t, d, "git", "switch", "--detach")
	if out, c := findings.Check(d, wait); c != 2 {
		t.Fatalf("detached exit=%d: %s", c, out)
	}
	if out, c := recordSuite(t, d, ""); c != 2 {
		t.Fatalf("detached record exit=%d: %s", c, out)
	}
}
func TestD2RecordRefreshesWitness(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)
	files, _ := filepath.Glob(filepath.Join(os.Getenv("TSP_HOME"), "findings", "*", "*.json"))
	read := func() findings.Finding {
		t.Helper()
		data, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		var stored struct{ Findings []findings.Finding }
		if err := json.Unmarshal(data, &stored); err != nil || len(stored.Findings) != 1 {
			t.Fatalf("stored witnesses: %s %v", data, err)
		}
		return stored.Findings[0]
	}
	original := read()
	if original.ID != "F1" || original.File != "value_test.go" || original.Test != "example.invalid/sample.TestPromise" || original.Suite != "go test -count=1 ." || original.Promise != "Keeps the promise." || len(original.Fingerprint) != 64 || original.Time.IsZero() || original.Commit != command(t, d, "git", "rev-parse", "HEAD") {
		t.Fatalf("witness metadata: %+v", original)
	}
	record(t, d)
	review(t, d, 1, "open", 0, 0, 1, 0, 0, 1)
	put(t, d, "value_test.go", strings.ReplaceAll(redTest, "broken", "still broken"))
	record(t, d)
	refreshed := read()
	if refreshed.ID != original.ID || refreshed.Fingerprint == original.Fingerprint || !refreshed.Time.After(original.Time) {
		t.Fatalf("refresh did not update witness: before=%+v after=%+v", original, refreshed)
	}
	review(t, d, 2, "open", 0, 1, 0, 0, 0, 1)
	put(t, d, "value_test.go", redTest+"func TestSecond(t *testing.T) { t.Fatal(\"second defect\") }\n")
	out, code := recordSuite(t, d, "")
	want := "F1 recorded value_test.go example.invalid/sample.TestPromise\nF2 recorded value_test.go example.invalid/sample.TestSecond\n"
	if code != 0 || out != want {
		t.Fatalf("next id: %d %q want %q", code, out, want)
	}
	out, code = findings.Check(d, wait)
	want = "review 3 on topic: 0 fixed, 1 open, 1 new, 0 regressed\nF1 open value_test.go example.invalid/sample.TestPromise — Keeps the promise.\nF2 open value_test.go example.invalid/sample.TestSecond\n"
	if code != 1 || out != want {
		t.Fatalf("multiple witnesses: %d %q want %q", code, out, want)
	}
}
func TestD3ChangedBodyCannotBeFixed(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)
	put(t, d, "value_test.go", strings.ReplaceAll(redTest, "!= 1", "!= 0"))
	review(t, d, 1, "test-changed", 0, 0, 0, 0, 1, 1)
}
func TestPythonDecoratorChangeNeedsReview(t *testing.T) {
	d := repo(t)
	if out, err := exec.Command("python3", "-m", "pytest", "--version").CombinedOutput(); err != nil {
		t.Skipf("pytest unavailable: %s", out)
	}
	put(t, d, "value.py", "value = 1\n")
	command(t, d, "git", "add", "value.py")
	command(t, d, "git", "commit", "-qm", "python defect")
	source := "import pytest\nfrom value import value\n# Keeps the parameter promise.\n@pytest.mark.parametrize(\n    \"want\", [pytest.param(2, id=\"\"\"expected\"\"\", marks=pytest.mark.skipif(False, reason='''brackets ) ]\n    multiline string'''))],\n)\ndef test_value(want):\n    assert value == want\n"
	put(t, d, "test_value.py", source)
	if out, code := recordSuite(t, d, "python3 -m pytest test_value.py"); code != 0 {
		t.Fatalf("record: %d %s", code, out)
	}
	put(t, d, "value.py", "value = 2\n")
	out, code := findings.Check(d, wait)
	want := "review 1 on topic: 1 fixed, 0 open, 0 new, 0 regressed\nF1 fixed test_value.py test_value.py::test_value[expected] — Keeps the parameter promise.\n"
	if code != 0 || out != want {
		t.Fatalf("unchanged decorated test: exit=%d got=%q want=%q", code, out, want)
	}
	put(t, d, "value.py", "value = 1\n")
	put(t, d, "test_value.py", strings.ReplaceAll(source, "pytest.param(2,", "pytest.param(1,"))
	out, code = findings.Check(d, wait)
	want = "review 2 on topic: 0 fixed, 0 open, 0 new, 0 regressed, 1 need review\nF1 test-changed test_value.py test_value.py::test_value[expected] — Keeps the parameter promise.\n"
	if code != 1 || out != want {
		t.Fatalf("decorator change: exit=%d got=%q want=%q", code, out, want)
	}
}

func TestD4StatusTransitions(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)
	review(t, d, 1, "open", 0, 0, 1, 0, 0, 1)
	put(t, d, "value.go", "package sample\nfunc Value() int { return 1 }\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "fix")
	review(t, d, 2, "fixed", 1, 0, 0, 0, 0, 0)
	review(t, d, 3, "fixed", 0, 0, 0, 0, 0, 0)
	put(t, d, "value.go", "package sample\nfunc Value() int { return 0 }\n")
	review(t, d, 4, "regressed", 0, 0, 0, 1, 0, 1)
	put(t, d, "value.go", "not valid Go")
	review(t, d, 5, "unknown", 0, 0, 0, 0, 1, 2)
	put(t, d, "value.go", "package sample\nfunc Value() int { return 0 }\n")
	put(t, d, "value_test.go", "package sample\n")
	review(t, d, 6, "missing", 0, 0, 0, 0, 1, 1)
}
func TestD5ReportWithoutPromise(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", strings.ReplaceAll(redTest, "// Keeps the promise.\n", ""))
	record(t, d)
	out, c := findings.Check(d, wait)
	want := "review 1 on topic: 0 fixed, 0 open, 1 new, 0 regressed\nF1 open value_test.go example.invalid/sample.TestPromise\n"
	if c != 1 || out != want {
		t.Fatalf("report: %d %q want %q", c, out, want)
	}
}
func TestD6ExitCodes(t *testing.T) {
	testutil.CeilingGitAt(t, os.TempDir())
	d := repo(t)
	if out, c := recordSuite(t, d, ""); c != 1 {
		t.Fatalf("no witness: %d %s", c, out)
	}
	if out, c := findings.Check(d, wait); c != 0 || out != "no findings recorded on topic\n" {
		t.Fatalf("empty: %d %q", c, out)
	}
	if out, c := findings.Check(t.TempDir(), wait); c != 2 {
		t.Fatalf("not git: %d %s", c, out)
	}
	put(t, d, "value_test.go", redTest)
	record(t, d)
	files, _ := filepath.Glob(filepath.Join(os.Getenv("TSP_HOME"), "findings", "*", "*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	if e := os.WriteFile(files[0], []byte("{broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if out, c := findings.Check(d, wait); c != 2 {
		t.Fatalf("corrupt: %d %s", c, out)
	}
}
func TestD7UnsupportedRunnerRefused(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	out, c := recordSuite(t, d, "make test")
	if c != 2 || !strings.Contains(out, "go test, pytest, node --test") {
		t.Fatalf("unsupported: %d %q", c, out)
	}
	entries, _ := os.ReadDir(os.Getenv("TSP_HOME"))
	if len(entries) != 0 {
		t.Fatalf("unsupported runner wrote registry: %v", entries)
	}
}

// ignoredRepo is the incident: a red test inside a git-ignored bench workspace. The workspace is a copy of
// another repository, so nothing it proves about itself is a witness of this one.
func ignoredRepo(t *testing.T) string {
	t.Helper()
	d := repo(t)
	put(t, d, ".gitignore", "results/\n")
	command(t, d, "git", "add", ".gitignore")
	command(t, d, "git", "commit", "-qm", "ignore the bench results")
	put(t, d, "results/run/ws/cmd/asdf/main.go", "package asdf\n\nfunc Main() {}\n")
	put(t, d, "results/run/ws/cmd/asdf/main_test.go", "package asdf\n\nimport \"testing\"\n\nfunc TestBats(t *testing.T) { t.Fatal(\"the shim is red\") }\n")
	return d
}

func TestD8IgnoredWitnessIsNeverRecorded(t *testing.T) {
	d := ignoredRepo(t)
	out, code := recordSuite(t, d, "")
	want := "skipped results/run/ws/cmd/asdf/main_test.go example.invalid/sample/results/run/ws/cmd/asdf.TestBats: witness under a git-ignored path\nnothing recorded: every witness lives under a path git ignores\n"
	if code != 1 || out != want {
		t.Fatalf("ignored witness: exit=%d\n got %q\nwant %q", code, out, want)
	}
	if out, code := findings.Check(d, wait); code != 0 || out != "no findings recorded on topic\n" {
		t.Fatalf("registry: %d %q", code, out)
	}
}

func TestD9CheckDropsAnIgnoredWitnessAlreadyRecorded(t *testing.T) {
	d := ignoredRepo(t)
	put(t, d, "value_test.go", redTest)
	recorded, c := recordSuite(t, d, "")
	if want := "skipped results/run/ws/cmd/asdf/main_test.go example.invalid/sample/results/run/ws/cmd/asdf.TestBats: witness under a git-ignored path\nF1 recorded value_test.go example.invalid/sample.TestPromise\n"; c != 0 || recorded != want {
		t.Fatalf("record: exit=%d\n got %q\nwant %q", c, recorded, want)
	}
	path := seedIgnoredFinding(t)
	// The real incident: the bench workspace under results/ is deleted, leaving the recorded witness behind.
	if e := os.RemoveAll(filepath.Join(d, "results", "run")); e != nil {
		t.Fatal(e)
	}
	out, code := findings.Check(d, wait)
	want := "review 1 on topic: 0 fixed, 0 open, 1 new, 0 regressed\nF1 open value_test.go example.invalid/sample.TestPromise — Keeps the promise.\nF2 dropped results/run/ws/cmd/asdf/main_test.go example.invalid/sample/results/run/ws/cmd/asdf.TestBats: witness under a git-ignored path\n"
	if code != 1 || out != want {
		t.Fatalf("drop: exit=%d\n got %q\nwant %q", code, out, want)
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var stored registry
	if e = json.Unmarshal(raw, &stored); e != nil {
		t.Fatal(e)
	}
	if len(stored.Findings) != 1 || stored.Findings[0].ID != "F1" {
		t.Fatalf("registry still carries the ignored witness: %+v", stored.Findings)
	}
}

// registry is the on-disk shape record and check share; a test edits it to stand in for a witness an older run left.
type registry struct {
	Version    int                `json:"version"`
	Repository string             `json:"repository"`
	Branch     string             `json:"branch"`
	Review     int                `json:"review"`
	NextID     int                `json:"next_id"`
	Findings   []findings.Finding `json:"findings"`
	// Loop rides through unchanged: a test that edits a finding seeds an older run, it does not end the loop.
	Loop json.RawMessage `json:"loop,omitempty"`
}

// seedIgnoredFinding appends the witness a bench workspace leaves behind: a red test under a path git ignores, recorded
// by an older run, and returns the registry file so a test can read it back.
func seedIgnoredFinding(t *testing.T) string {
	t.Helper()
	return seedIgnoredWitness(t, "F2", 3, false)
}

// seedIgnoredWitness seeds that witness with the given id, before every recorded finding when first is set: an older
// run leaves it wherever the registry stored it, and the review announces the drop in its own place either way.
func seedIgnoredWitness(t *testing.T, id string, nextID int, first bool) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(os.Getenv("TSP_HOME"), "findings", "*", "topic.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	var stored registry
	raw, e := os.ReadFile(files[0])
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &stored); e != nil {
		t.Fatal(e)
	}
	legacy := stored.Findings[0]
	legacy.ID = id
	legacy.Test = "example.invalid/sample/results/run/ws/cmd/asdf.TestBats"
	legacy.File = "results/run/ws/cmd/asdf/main_test.go"
	legacy.Status = "missing"
	stored.NextID = nextID
	if first {
		stored.Findings = append([]findings.Finding{legacy}, stored.Findings...)
	} else {
		stored.Findings = append(stored.Findings, legacy)
	}
	body, e := json.MarshalIndent(stored, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(files[0], append(body, '\n'), 0600); e != nil {
		t.Fatal(e)
	}
	return files[0]
}

// TestD11ADroppedWitnessIsAnnouncedOnce announces the drop the registry performed and then stops, so the report and
// the registry agree after the first run and the second has nothing left to say.
func TestD11ADroppedWitnessIsAnnouncedOnce(t *testing.T) {
	d := ignoredRepo(t)
	put(t, d, "value_test.go", redTest)
	if out, c := recordSuite(t, d, ""); c != 0 {
		t.Fatalf("record: %d %q", c, out)
	}
	seedIgnoredFinding(t)
	// The real incident: the bench workspace under results/ is deleted, leaving the recorded witness behind.
	if e := os.RemoveAll(filepath.Join(d, "results", "run")); e != nil {
		t.Fatal(e)
	}
	out, code := findings.Check(d, wait)
	if code != 1 || !strings.Contains(out, "F2 dropped ") {
		t.Fatalf("first check: exit=%d\n got %q", code, out)
	}
	if out, code = findings.Check(d, wait); strings.Contains(out, "dropped") {
		t.Fatalf("the drop was announced twice: exit=%d\n got %q", code, out)
	}
}

// TestD13AnIgnoredWitnessStillOnDiskIsKept pins the transient-ignore rule: a .gitignore line appearing while the
// witness file still exists must not delete a witness a review could still judge. Pruning requires both — git
// ignores the path and the file is gone (the deleted bench workspace of the real incident).
func TestD13AnIgnoredWitnessStillOnDiskIsKept(t *testing.T) {
	d := ignoredRepo(t)
	put(t, d, "value_test.go", redTest)
	if out, c := recordSuite(t, d, ""); c != 0 {
		t.Fatalf("record: %d %q", c, out)
	}
	path := seedIgnoredFinding(t)
	out, code := findings.Check(d, wait)
	if strings.Contains(out, "dropped") {
		t.Fatalf("an ignored witness still on disk was announced as dropped: exit=%d\n got %q", code, out)
	}
	if !strings.Contains(out, "\nF2 ") {
		t.Fatalf("the ignored witness still on disk was not judged: exit=%d\n got %q", code, out)
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var stored registry
	if e = json.Unmarshal(raw, &stored); e != nil {
		t.Fatal(e)
	}
	kept := false
	for _, f := range stored.Findings {
		if f.ID == "F2" {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("the ignored witness still on disk was pruned from the registry: %+v", stored.Findings)
	}
}

func TestD10ADeletedTrackedWitnessStaysMissing(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", "package sample\n\nimport \"testing\"\n\nfunc TestPromise(t *testing.T) {}\n")
	command(t, d, "git", "add", "value_test.go")
	command(t, d, "git", "commit", "-qm", "the witness")
	put(t, d, "value_test.go", redTest)
	if out, c := recordSuite(t, d, ""); c != 0 {
		t.Fatalf("record: %d %q", c, out)
	}
	if e := os.Remove(filepath.Join(d, "value_test.go")); e != nil {
		t.Fatal(e)
	}
	review(t, d, 1, "missing", 0, 0, 0, 0, 1, 1)
}

// A run that finds no red witness keeps the contract it had before this change: the same line, the same exit
// and no finding written. Only a witness git cannot version produces the new message.
func TestD12AZeroWitnessRunKeepsTheBaselineExit(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", "package sample\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) { if Value() != 0 { t.Fatal(\"changed\") } }\n")
	if out, code := recordSuite(t, d, ""); code != 1 || !savedWithoutWitness(out) {
		t.Fatalf("record exit=%d: %q", code, out)
	}
	if out, code := findings.Check(d, wait); code != 0 || out != "no findings recorded on topic\n" {
		t.Fatalf("a run with no witness wrote a registry entry: exit=%d: %q", code, out)
	}
}

// HasRound is what tsp check reads to tell a tested change from a reviewed one: a branch with no record has no
// round, a recorded round counts even when it pinned nothing, and another branch's round is not this one's.
func TestHasRoundReadsTheBranchRecord(t *testing.T) {
	d := repo(t)
	if ran, e := findings.HasRound(d); e != nil || ran {
		t.Fatalf("no record yet: ran=%v e=%v", ran, e)
	}
	put(t, d, "value_test.go", "package sample\nimport \"testing\"\nfunc TestNothing(t *testing.T) {}\n")
	if out, code := recordSuite(t, d, ""); code != 1 {
		t.Fatalf("a round that pins nothing exits 1: %d %s", code, out)
	}
	if ran, e := findings.HasRound(d); e != nil || !ran {
		t.Fatalf("after a round: ran=%v e=%v", ran, e)
	}
	command(t, d, "git", "switch", "-c", "other/branch")
	if ran, e := findings.HasRound(d); e != nil || ran {
		t.Fatalf("another branch: ran=%v e=%v", ran, e)
	}
	command(t, d, "git", "switch", "--detach")
	if _, e := findings.HasRound(d); e == nil || !findings.NoRecord(e) {
		t.Fatalf("a detached HEAD has no branch record to read: e=%v", e)
	}
	command(t, d, "git", "switch", "topic")
	files, _ := filepath.Glob(filepath.Join(os.Getenv("TSP_HOME"), "findings", "*", "*.json"))
	if len(files) == 0 {
		t.Fatal("the round left no registry to corrupt")
	}
	if e := os.WriteFile(files[0], []byte("{broken"), 0o644); e != nil {
		t.Fatalf("corrupt the registry: %v", e)
	}
	if _, e := findings.HasRound(d); e == nil || findings.NoRecord(e) {
		t.Fatalf("a registry that is there and unreadable is not a missing record: e=%v", e)
	}
}

// A throwaway directory below a repository must still answer "not a repository" once the
// enclosing repository is ceiled off. This is the contract the tests' shared git ceiling pins.
func TestOutsideTempDirUnderEnclosingRepositoryIsNotARepository(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	outer := t.TempDir()
	command(t, outer, "git", "init", "-q", "-b", "outer")
	root := filepath.Join(outer, "tmp-root")
	outside := filepath.Join(root, "outside")
	if e := os.MkdirAll(outside, 0o700); e != nil {
		t.Fatal(e)
	}
	if top := command(t, outside, "git", "rev-parse", "--show-toplevel"); top != outer {
		t.Fatalf("fixture has no enclosing repository: top=%q want %q", top, outer)
	}
	testutil.CeilingGitAt(t, root)
	if out, c := findings.Check(outside, wait); c != 2 {
		t.Fatalf("outside a repository: exit=%d %q", c, out)
	}
}

// mixedRepo is two rounds, one suite each: the loop settles the b fix before it opens the round that records a, so
// each finding is judged by the suite its own round ran. Each source comes a commit before its test, which is the base
// a record overlays its witness on.
func mixedRepo(t *testing.T) string {
	t.Helper()
	d := ignoredRepo(t)
	put(t, d, "a/a.go", "package a\n\nfunc A() int { return 0 }\n")
	put(t, d, "b/b.go", "package b\n\nfunc B() int { return 0 }\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "two sources")
	put(t, d, "b/b_test.go", "package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) { if B() != 1 { t.Fatal(\"B\") } }\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "the b witness")
	if out, code := recordSuite(t, d, "go test -count=1 ./b"); code != 0 {
		t.Fatalf("record b: exit=%d %q", code, out)
	}
	put(t, d, "b/b.go", "package b\n\nfunc B() int { return 1 }\n")
	commitPending(t, d)
	if answer, code := findings.Next(d, wait); code != 1 || answer.Next != "tsp" {
		t.Fatalf("the settled fix opens the next round: exit=%d %+v", code, answer)
	}
	put(t, d, "a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if A() != 1 { t.Fatal(\"A\") } }\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "the a witness")
	if out, code := recordSuite(t, d, "go test -count=1 ./a"); code != 0 {
		t.Fatalf("record a: exit=%d %q", code, out)
	}
	return d
}

// A review whose findings disagree keeps one order and one precedence: each finding is judged by the suite its own
// round ran, the lines follow the registry, a witness git ignores is announced last even when the registry lists it
// first, an unjudgeable suite counts once as needing review, exit 2 outranks the debt of 1, and next names the suites
// that did not run test by test after the findings rather than before them.
func TestAMixedReviewKeepsItsOrderAndPrecedence(t *testing.T) {
	d := mixedRepo(t)
	put(t, d, "b/b.go", "package b\n\nfunc B() int { return 0 }\n")
	put(t, d, "a/a.go", "package a\n\nfunc A() int { return }\n")
	seedIgnoredWitness(t, "F3", 4, true)
	if e := os.RemoveAll(filepath.Join(d, "results", "run")); e != nil {
		t.Fatal(e)
	}
	commitPending(t, d)
	out, code := findings.Check(d, wait)
	want := "review 2 on topic: 0 fixed, 0 open, 0 new, 1 regressed, 1 need review\n" +
		"F1 regressed b/b_test.go example.invalid/sample/b.TestB\n" +
		"F2 unknown a/a_test.go example.invalid/sample/a.TestA\n" +
		"F3 dropped results/run/ws/cmd/asdf/main_test.go example.invalid/sample/results/run/ws/cmd/asdf.TestBats: witness under a git-ignored path\n"
	if code != 2 || out != want {
		t.Fatalf("mixed check: exit=%d\n got %q\nwant %q", code, out, want)
	}
	answer, nextCode := findings.Next(d, wait)
	if nextCode != 1 || answer.Next != "fix" {
		t.Fatalf("next: exit=%d %+v", nextCode, answer)
	}
	if len(answer.Items) != 3 ||
		answer.Items[0].ID != "F1" || answer.Items[0].Status != "regressed" ||
		answer.Items[1].ID != "F2" || answer.Items[1].Status != "unknown" ||
		answer.Items[2].Status != "suite" || answer.Items[2].Test != "go test -count=1 ./a" ||
		!strings.HasPrefix(answer.Items[2].Detail, "did not run test by test") {
		t.Fatalf("items: %+v", answer.Items)
	}
}
