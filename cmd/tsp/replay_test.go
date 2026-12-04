package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// replayFixture writes two versions of a tiny price CLI and a recording of real invocations. The changed version
// prints JSON amounts in cents (the requested change) and also, unasked, rounds the text total down.
func replayFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"previous.sh": `case "$1" in
  json) printf '{"total":%s,"at":"2026-12-03T01:02:03Z"}\n' "$2" ;;
  text) printf 'total %s at 2026-12-03T01:02:03Z\n' "$2" ;;
  fail) echo "no such order" >&2; exit 3 ;;
  *) echo "unknown format" >&2; exit 2 ;;
esac
`,
		"current.sh": `case "$1" in
  json) printf '{"total":%s00,"at":"2026-12-03T09:09:09Z"}\n' "$2" ;;
  text) printf 'total %s at 2026-12-03T09:09:09Z\n' "${2%.*}" ;;
  fail) echo "no such order" >&2; exit 3 ;;
  *) echo "unknown format" >&2; exit 2 ;;
esac
`,
		"recording.jsonl": `{"name":"json total","args":["json","12"]}
{"name":"text total","args":["text","12.5"]}
{"name":"missing order","args":["fail","x"]}
`,
		"intended.txt": "# the requirement: JSON amounts are printed in cents\njson total\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type replayRow struct {
	Name    string `json:"name"`
	Verdict string `json:"verdict"`
	Detail  string `json:"detail"`
}

func replayCLI(t *testing.T, dir, bin string, args ...string) ([]replayRow, int, string) {
	t.Helper()
	out, code := runCLIAt(t, dir, bin, append([]string{"replay", "--json"}, args...)...)
	var rows []replayRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("replay --json printed no rows (exit %d): %s", code, out)
	}
	return rows, code, out
}

func verdicts(rows []replayRow) map[string]replayRow {
	got := map[string]replayRow{}
	for _, r := range rows {
		got[r.Name] = r
	}
	return got
}

const replayNoise = `[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z`

// S11: every recorded input runs against both versions. The difference the requirement names is intended, the
// difference nobody asked for is unrequested and named with both outputs, an input that answers the same is the same,
// and timestamps declared as noise never count as a difference.
func TestReplaySeparatesIntendedFromUnrequestedDifferences(t *testing.T) {
	bin := buildCLI(t)
	dir := replayFixture(t)
	rows, code, out := replayCLI(t, dir, bin, "--recording", "recording.jsonl", "--before", "sh previous.sh",
		"--after", "sh current.sh", "--intended", "intended.txt", "--normalize", replayNoise)
	got := verdicts(rows)
	for name, want := range map[string]string{"json total": "intended", "text total": "unrequested", "missing order": "same"} {
		if got[name].Verdict != want {
			t.Errorf("%s: %q, want %q\n%s", name, got[name].Verdict, want, out)
		}
	}
	if d := got["text total"].Detail; !strings.Contains(d, "total 12.5") || !strings.Contains(d, "total 12 ") {
		t.Errorf("the unrequested difference does not show both outputs: %q", d)
	}
	if code != 1 {
		t.Fatalf("exit %d, want 1 for an unrequested difference\n%s", code, out)
	}
}

// Without the noise declaration the timestamps differ on every input, and the run says so instead of passing.
func TestReplayNormalisesOnlyDeclaredNoise(t *testing.T) {
	bin := buildCLI(t)
	dir := replayFixture(t)
	rows, _, out := replayCLI(t, dir, bin, "--recording", "recording.jsonl", "--before", "sh previous.sh",
		"--after", "sh current.sh", "--intended", "intended.txt")
	if got := verdicts(rows)["missing order"]; got.Verdict != "same" {
		t.Errorf("missing order: %q, want same (it prints no timestamp)\n%s", got.Verdict, out)
	}
	if got := verdicts(rows)["text total"]; got.Verdict != "unrequested" {
		t.Errorf("text total: %q, want unrequested\n%s", got.Verdict, out)
	}
	// A noise pattern that would hide the payload itself is refused for that input, never used to call it the same.
	rows, code, out := replayCLI(t, dir, bin, "--recording", "recording.jsonl", "--before", "sh previous.sh",
		"--after", "sh current.sh", "--normalize", ".+")
	for _, r := range rows {
		if r.Verdict == "same" && r.Name != "missing order" {
			t.Errorf("%s: a pattern that covers the whole output made it read %q\n%s", r.Name, r.Verdict, out)
		}
	}
	if got := verdicts(rows)["text total"]; got.Verdict != "unavailable" || !strings.Contains(got.Detail, "noise") {
		t.Errorf("text total: %+v, want unavailable naming the noise pattern", got)
	}
	if code == 0 {
		t.Fatalf("a run that could not judge its inputs exited 0\n%s", out)
	}
}

// An intended change the changed version does not make is reported: the requirement asked for a difference.
func TestReplayReportsAnIntendedChangeThatDidNotHappen(t *testing.T) {
	bin := buildCLI(t)
	dir := replayFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "intended.txt"), []byte("missing order\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, code, out := replayCLI(t, dir, bin, "--recording", "recording.jsonl", "--before", "sh previous.sh",
		"--after", "sh previous.sh", "--intended", "intended.txt", "--normalize", replayNoise)
	if got := verdicts(rows)["missing order"]; got.Verdict != "intended-missing" {
		t.Errorf("missing order: %q, want intended-missing\n%s", got.Verdict, out)
	}
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
}

// S11: with no recording source declared, the technique is unavailable with that reason, exit 2.
func TestReplayWithoutARecordingSourceIsUnavailable(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	out, code := runCLIAt(t, dir, bin, "replay", "--before", "true", "--after", "true")
	if code != 2 || !strings.Contains(out, "unavailable") || !strings.Contains(out, "no recording source") {
		t.Fatalf("exit %d, output %q; want exit 2 naming the missing recording source", code, out)
	}
	// A source declared in .tsp.json is used when the flag is absent.
	fixture := replayFixture(t)
	if err := os.WriteFile(filepath.Join(fixture, ".tsp.json"), []byte(`{"recording":"recording.jsonl"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, _, out := replayCLI(t, fixture, bin, "--before", "sh previous.sh", "--after", "sh previous.sh")
	if len(rows) != 3 {
		t.Fatalf("the declared recording was not replayed: %s", out)
	}
	for _, r := range rows {
		if r.Verdict != "same" {
			t.Errorf("%s: %q replaying one version against itself, want same", r.Name, r.Verdict)
		}
	}
}

// S11 on the bench case: the price CLI's release 1.5 asks only for JSON totals in cents. Replaying the recorded
// invocations of release 1.4 reports that change as intended and the text total it also changed as unrequested; on
// the fixed release nothing is unrequested.
func TestReplayOnTheBenchCaseFindsTheUnrequestedChange(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	bin := buildCLI(t)
	caseDir := filepath.Join("..", "..", "bench", "cases", "x14-price-cli")
	for variant, wantText := range map[string]string{"fixture": "unrequested", "fix": "same"} {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(caseDir, "fixture"))); err != nil {
			t.Fatal(err)
		}
		if variant == "fix" {
			fixed, err := os.ReadFile(filepath.Join(caseDir, "fix", "all", "cli.js"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "cli.js"), fixed, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "intended.txt"), []byte("json A-1\njson B-7\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rows, code, out := replayCLI(t, dir, bin, "--recording", "recordings/requests.jsonl", "--before", "node previous/cli.js",
			"--after", "node cli.js", "--intended", "intended.txt")
		got := verdicts(rows)
		for name, want := range map[string]string{"json A-1": "intended", "json B-7": "intended", "text A-1": wantText,
			"unknown order": "same", "unknown format": "same"} {
			if got[name].Verdict != want {
				t.Errorf("%s: %s: %q, want %q\n%s", variant, name, got[name].Verdict, want, out)
			}
		}
		if wantCode := map[string]int{"fixture": 1, "fix": 0}[variant]; code != wantCode {
			t.Errorf("%s: exit %d, want %d\n%s", variant, code, wantCode, out)
		}
	}
}

// The answer is the exit status and both streams: a change that only exits differently, or only writes a different
// error, is a difference like any other.
func TestReplayComparesTheExitStatusAndStandardError(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"previous.sh": `echo ok; echo "warn: $1" >&2; exit 0`,
		"exit.sh":     `echo ok; echo "warn: $1" >&2; exit 4`,
		"stderr.sh":   `echo ok; echo "warning: $1" >&2; exit 0`,
		"rec.jsonl":   `{"name":"one","args":["x"]}` + "\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, changed := range []string{"exit.sh", "stderr.sh"} {
		rows, code, out := replayCLI(t, dir, bin, "--recording", "rec.jsonl", "--before", "sh previous.sh", "--after", "sh "+changed)
		if got := verdicts(rows)["one"]; got.Verdict != "unrequested" || code != 1 {
			t.Errorf("%s: %+v, exit %d; want unrequested and exit 1\n%s", changed, got, code, out)
		}
	}
}

// An intended change that names no recorded input would check the requirement against nothing, so it is refused.
func TestReplayRefusesAnIntendedChangeTheRecordingDoesNotHold(t *testing.T) {
	bin := buildCLI(t)
	dir := replayFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "intended.txt"), []byte("json totals\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runCLIAt(t, dir, bin, "replay", "--recording", "recording.jsonl", "--before", "sh previous.sh",
		"--after", "sh current.sh", "--intended", "intended.txt")
	if code != 2 || !strings.Contains(out, `"json totals" names no recorded input`) {
		t.Fatalf("exit %d, output %q; want exit 2 naming the intended change that matches nothing", code, out)
	}
}

// The deadline bounds the whole version, not only its shell: a descendant that keeps the output pipes open must not
// hold the replay past --timeout, and the input it never answered is unavailable.
func TestReplayDeadlineEndsAVersionThatLeftADescendantRunning(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"slow.sh":   "sleep 30 &\nwait\n",
		"rec.jsonl": `{"name":"one","args":[]}` + "\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	started := time.Now()
	rows, code, out := replayCLI(t, dir, bin, "--recording", "rec.jsonl", "--before", "true", "--after", "sh slow.sh", "--timeout", "1s")
	if took := time.Since(started); took > 12*time.Second {
		t.Fatalf("the replay took %s past a 1s deadline", took)
	}
	if got := verdicts(rows)["one"]; got.Verdict != "unavailable" || !strings.Contains(got.Detail, "changed") || code != 2 {
		t.Fatalf("%+v, exit %d; want unavailable naming the changed version and exit 2\n%s", got, code, out)
	}
}

// A version that answers and exits within the deadline, leaving a background process that still holds its output, has
// answered: its captured answer is compared, never discarded as a timeout that did not happen.
func TestReplayKeepsTheAnswerOfAVersionThatExitedLeavingAProcessBehind(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"quick.sh":  "echo ok\nsleep 30 &\n",
		"rec.jsonl": `{"name":"one","args":[]}` + "\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	started := time.Now()
	rows, code, out := replayCLI(t, dir, bin, "--recording", "rec.jsonl", "--before", "echo ok", "--after", "sh quick.sh", "--timeout", "20s")
	if took := time.Since(started); took > 15*time.Second {
		t.Fatalf("the replay waited %s for a process the version left behind", took)
	}
	if got := verdicts(rows)["one"]; got.Verdict != "same" || code != 0 {
		t.Fatalf("%+v, exit %d; want same: the version answered ok and exited\n%s", got, code, out)
	}
}

// When both versions fail, the report names the same one every time.
func TestReplayNamesTheSameVersionWhenBothFail(t *testing.T) {
	bin := buildCLI(t)
	dir := replayFixture(t)
	for i := 0; i < 6; i++ {
		rows, _, out := replayCLI(t, dir, bin, "--recording", "recording.jsonl", "--before", "no-such-previous", "--after", "no-such-changed")
		if d := verdicts(rows)["json total"].Detail; !strings.Contains(d, "previous version") {
			t.Fatalf("run %d named %q, want the previous version first every time\n%s", i, d, out)
		}
	}
}

// A version that cannot run an input is no verdict about the change.
func TestReplayReportsAVersionThatCannotRunAsUnavailable(t *testing.T) {
	bin := buildCLI(t)
	dir := replayFixture(t)
	rows, code, out := replayCLI(t, dir, bin, "--recording", "recording.jsonl", "--before", "no-such-previous-build",
		"--after", "sh current.sh")
	for _, r := range rows {
		if r.Verdict != "unavailable" {
			t.Errorf("%s: %q, want unavailable when the previous version cannot start", r.Name, r.Verdict)
		}
	}
	if code != 2 {
		t.Fatalf("exit %d, want 2\n%s", code, out)
	}
}

// A recording and an intended list named on the command line may be relative to where the command runs, not only to
// --cwd: an operator pointing --cwd at the project from its parent names the files as the shell sees them.
func TestReplayFindsFilesNamedFromTheInvokingDirectory(t *testing.T) {
	bin := buildCLI(t)
	dir := replayFixture(t)
	parent, project := filepath.Dir(dir), filepath.Base(dir)
	rows, code, out := replayCLI(t, parent, bin, "--cwd", project,
		"--recording", filepath.Join(project, "recording.jsonl"), "--intended", filepath.Join(project, "intended.txt"),
		"--before", "sh previous.sh", "--after", "sh current.sh", "--normalize", replayNoise)
	got := verdicts(rows)
	for name, want := range map[string]string{"json total": "intended", "text total": "unrequested", "missing order": "same"} {
		if got[name].Verdict != want {
			t.Errorf("%s: %q, want %q\n%s", name, got[name].Verdict, want, out)
		}
	}
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	// The established form, a path relative to --cwd, still works.
	if _, code, out := replayCLI(t, parent, bin, "--cwd", project, "--recording", "recording.jsonl",
		"--intended", "intended.txt", "--before", "sh previous.sh", "--after", "sh current.sh", "--normalize", replayNoise); code != 1 {
		t.Fatalf("--cwd-relative paths: exit %d, want 1\n%s", code, out)
	}
}

// --cwd wins when the named file exists in both places; a file .tsp.json declares is the project's own and never falls
// back to the invoking directory; and a path found in neither place names both, so a typo is easy to see.
func TestReplayPathPrecedence(t *testing.T) {
	bin := buildCLI(t)
	dir := replayFixture(t)
	parent, project := filepath.Dir(dir), filepath.Base(dir)
	// The invoking directory holds a different recording under the same name: every input there is unknown to both.
	if err := os.WriteFile(filepath.Join(parent, "recording.jsonl"), []byte(`{"name":"decoy","args":["zzz"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, _, out := replayCLI(t, parent, bin, "--cwd", project, "--recording", "recording.jsonl",
		"--before", "sh previous.sh", "--after", "sh current.sh", "--normalize", replayNoise)
	if got := verdicts(rows); got["decoy"].Verdict != "" || got["json total"].Verdict == "" {
		t.Fatalf("the --cwd recording must win over the invoking directory's: %s", out)
	}
	if err := os.WriteFile(filepath.Join(dir, ".tsp.json"), []byte(`{"recording":"gone.jsonl"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "gone.jsonl"), []byte(`{"name":"decoy","args":["zzz"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runCLIAt(t, parent, bin, "replay", "--cwd", project, "--before", "sh previous.sh", "--after", "sh current.sh")
	if code != 2 || !strings.Contains(out, "gone.jsonl") || strings.Contains(out, "decoy") {
		t.Fatalf("a declared recording missing under --cwd: exit %d, want 2 naming it\n%s", code, out)
	}
	out, code = runCLIAt(t, parent, bin, "replay", "--cwd", project, "--recording", "typo.jsonl", "--before", "sh previous.sh", "--after", "sh current.sh")
	if code != 2 || !strings.Contains(out, filepath.Join(project, "typo.jsonl")) || !strings.Contains(out, "or typo.jsonl") {
		t.Fatalf("a missing recording names both places it was looked for: exit %d\n%s", code, out)
	}
}
