package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// S2 (#669, #674): one declaration, one reader. tsp matrix and tsp replay read "environments" and
// "recording" from the repository declaration, and they read it through internal/plan's reader like
// every other command, so the legacy names, the one-declaration rule, the unknown and repeated keys
// and the shape of the value each command uses are one contract instead of three.

// declarationMatrix writes a Node project whose suite passes on any runtime, declares body under one
// declaration name, and answers the project: a declaration case is then judged by the reader alone.
func declarationMatrix(t *testing.T, name, body string) string {
	t.Helper()
	dir := matrixProject(t, "")
	writeIn(t, dir, name, body)
	return dir
}

// declarationReplay writes the replay fixture with body declared under one declaration name.
func declarationReplay(t *testing.T, name, body string) string {
	t.Helper()
	dir := replayFixture(t)
	writeIn(t, dir, name, body)
	return dir
}

// The canonical name and both legacy names are read: a repository that declares its environments
// under a name the reader accepted yesterday keeps its ordinary matrix verdict.
func TestMatrixReadsTheDeclarationUnderEveryAcceptedName(t *testing.T) {
	bin := buildCLI(t)
	for _, name := range []string{".tsp.json", ".tpp.json", ".rdd-plus.json"} {
		name := name
		t.Run(name, func(t *testing.T) {
			dir := declarationMatrix(t, name, `{"environments":{"only":"path:`+fakeRuntime(t, 22)+`"}}`)
			r, code, out := matrixCLI(t, dir, bin, filepath.Join(t.TempDir(), "log"), "--suite", "node suite.js")
			if len(r.Rows) != 1 || r.Rows[0].Verdict != "pass" || code != 0 {
				t.Fatalf("%s: rows = %+v, exit %d; want the one declared environment to pass\n%s", name, r.Rows, code, out)
			}
		})
	}
}

// The same for the recording replay reads: a declaration under any accepted name is the project's own.
func TestReplayReadsTheDeclarationUnderEveryAcceptedName(t *testing.T) {
	bin := buildCLI(t)
	for _, name := range []string{".tsp.json", ".tpp.json", ".rdd-plus.json"} {
		name := name
		t.Run(name, func(t *testing.T) {
			dir := declarationReplay(t, name, `{"recording":"recording.jsonl"}`)
			rows, code, out := replayCLI(t, dir, bin, "--before", "sh previous.sh", "--after", "sh current.sh")
			if len(rows) != 3 || code != 1 {
				t.Fatalf("%s: %d rows, exit %d; want the three recorded inputs judged and an unrequested difference\n%s", name, len(rows), code, out)
			}
		})
	}
}

// Every fault the shared reader refuses is refused by both commands, with exit 2 and the reason named.
func TestMatrixAndReplayRefuseTheSameDeclarationFaults(t *testing.T) {
	bin := buildCLI(t)
	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name:  "canonical and legacy name at the root",
			files: map[string]string{".tsp.json": `{}`, ".tpp.json": `{}`},
			want:  []string{"multiple declarations", ".tsp.json", ".tpp.json"},
		},
		{
			name:  "the two legacy names at the root",
			files: map[string]string{".tpp.json": `{}`, ".rdd-plus.json": `{}`},
			want:  []string{"multiple declarations", ".tpp.json", ".rdd-plus.json"},
		},
		{
			name:  "an undocumented key",
			files: map[string]string{".tsp.json": `{"recording":"recording.jsonl","unknown":1}`},
			want:  []string{"unknown field", "unknown"},
		},
		{
			name:  "a documented key declared twice",
			files: map[string]string{".rdd-plus.json": `{"environments":{"a":"path:/bin"},"environments":{"b":"path:/bin"}}`},
			want:  []string{"twice", "environments"},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			matrixDir := t.TempDir()
			for name, body := range tc.files {
				writeIn(t, matrixDir, name, body)
			}
			out, code := runCLIAt(t, matrixDir, bin, "matrix", "--suite", "node suite.js")
			for _, want := range append([]string{"matrix:"}, tc.want...) {
				if code != 2 || !strings.Contains(out, want) {
					t.Fatalf("matrix: exit %d, want 2 naming %q\n%s", code, want, out)
				}
			}
			replayDir := t.TempDir()
			for name, body := range tc.files {
				writeIn(t, replayDir, name, body)
			}
			out, code = runCLIAt(t, replayDir, bin, "replay", "--before", "sh previous.sh", "--after", "sh current.sh")
			for _, want := range append([]string{"replay:"}, tc.want...) {
				if code != 2 || !strings.Contains(out, want) {
					t.Fatalf("replay: exit %d, want 2 naming %q\n%s", code, want, out)
				}
			}
		})
	}
}

// A value of the key replay uses that is not a string is refused by name, instead of reading as
// "nothing declared" and sending the operator to the wrong problem.
func TestReplayRefusesARecordingThatIsNotAString(t *testing.T) {
	bin := buildCLI(t)
	for _, body := range []string{`{"recording":123}`, `{"recording":["recording.jsonl"]}`, `{"recording":true}`} {
		body := body
		t.Run(body, func(t *testing.T) {
			dir := declarationReplay(t, ".tsp.json", body)
			out, code := runCLIAt(t, dir, bin, "replay", "--before", "sh previous.sh", "--after", "sh current.sh")
			if code != 2 || !strings.Contains(out, "recording must be a string") || !strings.Contains(out, ".tsp.json") {
				t.Fatalf("exit %d, want 2 naming the declaration and the shape: %s", code, out)
			}
		})
	}
}

// The same for the value matrix uses: environments is an object of name to spec, not a list, not one
// spec, and not a number.
func TestMatrixRefusesEnvironmentsThatAreNotAnObjectOfSpecs(t *testing.T) {
	bin := buildCLI(t)
	for _, body := range []string{`{"environments":"path:/bin"}`, `{"environments":["path:/bin"]}`, `{"environments":123}`, `{"environments":{"only":123}}`} {
		body := body
		t.Run(body, func(t *testing.T) {
			dir := declarationMatrix(t, ".tsp.json", body)
			out, code := runCLIAt(t, dir, bin, "matrix", "--suite", "node suite.js")
			if code != 2 || !strings.Contains(out, "environments must be an object of environment name to spec") {
				t.Fatalf("exit %d, want 2 naming the declaration and the shape: %s", code, out)
			}
		})
	}
}

// --path names the plan the declaration carries, and the declaration is .tsp.json; the usage that says
// otherwise sends an operator to a file no command reads first.
func TestUsageNamesTheDeclarationTheCommandsRead(t *testing.T) {
	bin := buildCLI(t)
	out, _ := runCLI(t, bin)
	if !strings.Contains(out, "declared in .tsp.json") {
		t.Fatalf("the usage does not name .tsp.json as the declaration read for --path:\n%s", out)
	}
	if strings.Contains(out, "declared in .tpp.json") {
		t.Fatalf("the usage still names .tpp.json as the declaration read for --path:\n%s", out)
	}
}
