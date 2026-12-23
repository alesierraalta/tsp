package findings_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// The node TAP reporter escapes #, a backslash and the control characters in a test name (#778): node v26.13.0
// prints test('#12: a \\ b') as `not ok 1 - \#12: a \\ b`. A failing test named #12: a \ b must be recorded
// under the decoded name the source holds, and a later review must settle it once the source is fixed. The
// skipped test beside it carries # SKIP inside its own name: its directive is still read as a directive, so the
// skipped test is no witness.
func TestEscapedNodeTestNameIsRecordedAndSettled(t *testing.T) {
	d := repo(t)
	put(t, d, "value.js", "exports.value = () => 0;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "value")
	put(t, d, "esc.test.js", `const {test} = require('node:test');
const {value} = require('./value.js');
// Offers the decode.
test('#12: a \\ b', () => { if (value() !== 1) throw new Error('broken'); });
test('skipped # SKIP inside', { skip: 'not today' }, () => {});
`)
	out, code := recordSuite(t, d, "node --test esc.test.js")
	want := "F1 recorded esc.test.js #12: a \\ b\n"
	if code != 0 || out != want {
		t.Fatalf("record exit=%d: %q want %q", code, out, want)
	}
	stored := storedFindings(t)
	if len(stored) != 1 || stored[0].Test != "#12: a \\ b" || stored[0].File != "esc.test.js" {
		t.Fatalf("stored finding keeps the escaped spelling: %+v", stored)
	}
	put(t, d, "value.js", "exports.value = () => 1;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "fix")
	out, code = findings.Check(d, wait)
	want = "review 1 on topic: 1 fixed, 0 open, 0 new, 0 regressed\n" +
		"F1 fixed esc.test.js #12: a \\ b — Offers the decode.\n"
	if code != 0 || out != want {
		t.Fatalf("review exit=%d: %q want %q", code, out, want)
	}
}

// A registry recorded before test names were decoded from node's TAP output holds the escaped spelling (#778):
// version 1 with `\#12: a \\ b` in the finding and in the loop's bookkeeping keys. It must still load without a
// crash, stay readable, refresh the same finding instead of duplicating it under the decoded spelling, and settle
// as fixed once the source is fixed — no finding left unsettled forever because of the old spelling.
func TestOldFormatRoundWithEscapedNameStillSettles(t *testing.T) {
	d := repo(t)
	put(t, d, "value.js", "exports.value = () => 0;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "value")
	put(t, d, "esc.test.js", `const {test} = require('node:test');
const {value} = require('./value.js');
// Offers the decode.
test('#12: a \\ b', () => { if (value() !== 1) throw new Error('broken'); });
`)
	if out, code := recordSuite(t, d, "node --test esc.test.js"); code != 0 {
		t.Fatalf("record: %d %q", code, out)
	}
	// Rewind the stored registry to the old format: version 1, the escaped spelling everywhere a test name was kept.
	path := registryFile(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["version"] = float64(1)
	fs := raw["findings"].([]any)
	fs[0].(map[string]any)["test"] = `\#12: a \\ b`
	loop := raw["loop"].(map[string]any)
	loop["started_failing"] = map[string]any{
		"failing:node\x00--test\x00esc.test.js:esc.test.js:" + `\#12: a \\ b`: float64(1),
	}
	loop["unsettled"] = []any{"F1:open"}
	old, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(old, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	// The same round is recorded again: the old spelling must refresh F1, not create a second finding.
	out, code := recordSuite(t, d, "node --test esc.test.js")
	want := "F1 recorded esc.test.js #12: a \\ b\n"
	if code != 0 || out != want {
		t.Fatalf("re-record exit=%d: %q want %q", code, out, want)
	}
	// The migrated registry is saved decoded, and the review reads it without a crash.
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var migrated struct {
		Version  int `json:"version"`
		Findings []struct {
			Test string `json:"test"`
		} `json:"findings"`
		Loop struct {
			StartedFailing map[string]int `json:"started_failing"`
		} `json:"loop"`
	}
	if err := json.Unmarshal(data, &migrated); err != nil {
		t.Fatal(err)
	}
	if migrated.Version != 2 || len(migrated.Findings) != 1 || migrated.Findings[0].Test != "#12: a \\ b" {
		t.Fatalf("registry not migrated: %s", data)
	}
	wantKey := "failing:node\x00--test\x00esc.test.js:esc.test.js:#12: a \\ b"
	if migrated.Loop.StartedFailing[wantKey] != 1 {
		t.Fatalf("loop key not migrated to the decoded spelling: %v", migrated.Loop.StartedFailing)
	}
	out, code = findings.Check(d, wait)
	want = "review 1 on topic: 0 fixed, 0 open, 1 new, 0 regressed\n" +
		"F1 open esc.test.js #12: a \\ b — Offers the decode.\n"
	if code != 1 || out != want {
		t.Fatalf("review exit=%d: %q want %q", code, out, want)
	}
	put(t, d, "value.js", "exports.value = () => 1;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "fix")
	out, code = findings.Check(d, wait)
	want = "review 2 on topic: 1 fixed, 0 open, 0 new, 0 regressed\n" +
		"F1 fixed esc.test.js #12: a \\ b — Offers the decode.\n"
	if code != 0 || out != want {
		t.Fatalf("settled review exit=%d: %q want %q", code, out, want)
	}
}
