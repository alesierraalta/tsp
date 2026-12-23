package findings_test

import (
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// A failing test inside describe blocks is recorded under its own name (#779): node reports the suites around
// it as failed too (type 'suite', failureType 'subtestsFailed'), but they are not witnesses — the test inside
// them is, under the full path the TAP report names it. Two nested describes deep, the round records the deep
// test and a later review settles it once the source is fixed.
func TestFailingTestInNestedDescribesIsRecordedAndSettled(t *testing.T) {
	d := repo(t)
	put(t, d, "value.js", "exports.value = () => 0;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "value")
	put(t, d, "nest.test.js", `const {describe, it} = require('node:test');
const {value} = require('./value.js');
describe('outer suite', () => {
  describe('inner suite', () => {
    // Offers the nested decode.
    it('deep case', () => { if (value() !== 1) throw new Error('broken'); });
  });
  it('shallow case', () => {});
});
`)
	out, code := recordSuite(t, d, "node --test nest.test.js")
	want := "F1 recorded nest.test.js outer suite/inner suite/deep case\n"
	if code != 0 || out != want {
		t.Fatalf("record exit=%d: %q want %q", code, out, want)
	}
	stored := storedFindings(t)
	if len(stored) != 1 || stored[0].Test != "outer suite/inner suite/deep case" || stored[0].File != "nest.test.js" {
		t.Fatalf("stored finding: %+v", stored)
	}
	put(t, d, "value.js", "exports.value = () => 1;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "fix")
	out, code = findings.Check(d, wait)
	want = "review 1 on topic: 1 fixed, 0 open, 0 new, 0 regressed\n" +
		"F1 fixed nest.test.js outer suite/inner suite/deep case — Offers the nested decode.\n"
	if code != 0 || out != want {
		t.Fatalf("review exit=%d: %q want %q", code, out, want)
	}
}

// A suite that failed by itself (its before hook throws) is reported, never lost in silence, and never blocks
// the round (#779): the round records the other witnesses and names the suite on an unjudged line. When no
// witness of the round can be placed at all, the refusal stays.
func TestFailingHookNamesTheSuiteAndKeepsTheRound(t *testing.T) {
	d := repo(t)
	put(t, d, "value.js", "exports.value = () => 0;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "value")
	put(t, d, "hook.test.js", `const {describe, it, test, before} = require('node:test');
const {value} = require('./value.js');
describe('hook suite', () => {
  before(() => { throw new Error('boom in before'); });
  it('never runs', () => {});
});
test('top case', () => { if (value() !== 1) throw new Error('broken'); });
`)
	out, code := recordSuite(t, d, "node --test hook.test.js")
	want := "unjudged hook suite: no test of that name is in " + d + "\n" +
		"F1 recorded hook.test.js top case\n"
	if code != 0 || out != want {
		t.Fatalf("record exit=%d: %q want %q", code, out, want)
	}
	// The unplaceable name is not silent once the round is recorded: next reruns the suite and lists the suite
	// and its cancelled child as failing items that are not findings, so the loop cannot converge while they
	// fail and the user still sees what no finding holds.
	ans, nextCode := findings.Next(d, wait)
	if nextCode != 1 || ans.Next != findings.NextFix {
		t.Fatalf("next exit=%d next=%q", nextCode, ans.Next)
	}
	var named bool
	for _, it := range ans.Items {
		if it.Status == "failing" && it.Test == "hook suite" {
			named = true
		}
	}
	if !named {
		t.Fatalf("next does not name the unplaceable suite: %+v", ans.Items)
	}
	// Alone, the unplaceable suite still refuses the round: no witness can be placed.
	d2 := repo(t)
	put(t, d2, "value.js", "exports.value = () => 0;\n")
	command(t, d2, "git", "add", "-A")
	command(t, d2, "git", "commit", "-qm", "value")
	put(t, d2, "hook.test.js", `const {describe, it, before} = require('node:test');
describe('hook suite', () => {
  before(() => { throw new Error('boom in before'); });
  it('never runs', () => {});
});
`)
	out, code = recordSuite(t, d2, "node --test hook.test.js")
	want = "tsp findings: cannot judge hook suite: no test of that name is in " + d2 + ", so the round would pin a witness no review could read\n"
	if code != 2 || out != want {
		t.Fatalf("alone record exit=%d: %q want %q", code, out, want)
	}
}

// Two tests with the same name in two different suites are not confused with each other (#779): the TAP report
// names them under their suite, s1/dup and s2/dup, and each is recorded and settled on its own body.
func TestSameTestNameInTwoSuites(t *testing.T) {
	d := repo(t)
	put(t, d, "value.js", "exports.value = () => 0;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "value")
	put(t, d, "dup.test.js", `const {describe, test} = require('node:test');
const {value} = require('./value.js');
describe('s1', () => {
  // First duplicate.
  test('dup', () => { if (value() !== 1) throw new Error('broken'); });
});
describe('s2', () => {
  // Second duplicate.
  test('dup', () => { if (value() !== 1) throw new Error('broken'); });
});
`)
	out, code := recordSuite(t, d, "node --test dup.test.js")
	want := "F1 recorded dup.test.js s1/dup\nF2 recorded dup.test.js s2/dup\n"
	if code != 0 || out != want {
		t.Fatalf("record exit=%d: %q want %q", code, out, want)
	}
	put(t, d, "value.js", "exports.value = () => 1;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "fix")
	out, code = findings.Check(d, wait)
	want = "review 1 on topic: 2 fixed, 0 open, 0 new, 0 regressed\n" +
		"F1 fixed dup.test.js s1/dup — First duplicate.\n" +
		"F2 fixed dup.test.js s2/dup — Second duplicate.\n"
	if code != 0 || out != want {
		t.Fatalf("review exit=%d: %q want %q", code, out, want)
	}
}

// A test whose subtests fail (t.test) has a defined way (#779): the parent test is the witness — its verdict
// covers the subtests — and it is recorded and settled under its own name.
func TestFailingSubtestIsCoveredByItsParentTest(t *testing.T) {
	d := repo(t)
	put(t, d, "value.js", "exports.value = () => 0;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "value")
	put(t, d, "sub.test.js", `const {test} = require('node:test');
const {value} = require('./value.js');
// Offers the parent witness.
test('outer test', async (t) => {
  await t.test('inner subtest', () => { if (value() !== 1) throw new Error('broken'); });
});
`)
	out, code := recordSuite(t, d, "node --test sub.test.js")
	want := "F1 recorded sub.test.js outer test\n"
	if code != 0 || out != want {
		t.Fatalf("record exit=%d: %q want %q", code, out, want)
	}
	put(t, d, "value.js", "exports.value = () => 1;\n")
	command(t, d, "git", "add", "-A")
	command(t, d, "git", "commit", "-qm", "fix")
	out, code = findings.Check(d, wait)
	want = "review 1 on topic: 1 fixed, 0 open, 0 new, 0 regressed\n" +
		"F1 fixed sub.test.js outer test — Offers the parent witness.\n"
	if code != 0 || out != want {
		t.Fatalf("review exit=%d: %q want %q", code, out, want)
	}
}
