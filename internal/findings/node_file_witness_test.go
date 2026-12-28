package findings_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

const loadsA = `const {test} = require('node:test');
const assert = require('node:assert');
const {value} = require('../src/a.js');
test('reads the value', () => assert.equal(value(), 1));
`

// fileWitness adds src/a.js and its test: without the change node names the test file and nothing else.
func fileWitness(t *testing.T, body string, others map[string]string) (string, string) {
	t.Helper()
	d := repo(t)
	for _, dir := range []string{"src", "test"} {
		if err := os.MkdirAll(filepath.Join(d, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	suite := "node --test test/a.test.js"
	put(t, d, "src/a.js", "exports.value = () => 1;\n")
	put(t, d, "test/a.test.js", body)
	for name, other := range others {
		put(t, d, name, other)
		suite += " " + name
	}
	out, code := recordSuite(t, d, suite)
	if code != 0 || !strings.Contains(out, "F1 recorded test/a.test.js test/a.test.js\n") {
		t.Fatalf("record: exit=%d %q", code, out)
	}
	return d, suite
}

func wantFileStatus(t *testing.T, d, status string) {
	t.Helper()
	commitPending(t, d)
	out, _ := findings.Check(d, wait)
	if want := "F1 " + status + " test/a.test.js test/a.test.js"; !strings.Contains(out, want) {
		t.Fatalf("want %q in:\n%s", want, out)
	}
}

func TestANodeFileWitnessIsFixedOnceItsTestsPass(t *testing.T) {
	d, _ := fileWitness(t, loadsA, nil)
	put(t, d, "src/a.js", "exports.value = () => 1;\n")
	wantFileStatus(t, d, "fixed")
}

func TestANodeFileWitnessStaysOpenAndRegressesWhileTheFileCannotLoad(t *testing.T) {
	d, _ := fileWitness(t, loadsA, nil)
	if err := os.Remove(filepath.Join(d, "src/a.js")); err != nil {
		t.Fatal(err)
	}
	wantFileStatus(t, d, "open")
	put(t, d, "src/a.js", "exports.value = () => 1;\n")
	wantFileStatus(t, d, "fixed")
	if err := os.Remove(filepath.Join(d, "src/a.js")); err != nil {
		t.Fatal(err)
	}
	wantFileStatus(t, d, "regressed")
}

func TestANodeFileWitnessWhoseTestsAreAllSkippedIsNotFixed(t *testing.T) {
	d, _ := fileWitness(t, `const {test} = require('node:test');
require('../src/a.js');
test('reads the value', {skip: true}, () => {});
`, nil)
	put(t, d, "src/a.js", "exports.value = () => 1;\n")
	wantFileStatus(t, d, "missing")
}

func TestANodeFileWitnessWithAFailingTestIsOpen(t *testing.T) {
	d, _ := fileWitness(t, loadsA+"test('passes', () => {});\n", nil)
	put(t, d, "src/a.js", "exports.value = () => 2;\n")
	wantFileStatus(t, d, "open")
}

func TestANodeFileWitnessWithAFailingUnreadableNameIsNotFixed(t *testing.T) {
	d, _ := fileWitness(t, loadsA+"for (const n of [2]) test(`is ${n}`, () => assert.equal(value(), n));\n", nil)
	put(t, d, "src/a.js", "exports.value = () => 1;\n")
	wantFileStatus(t, d, "missing")
}

func TestAnEditedNodeFileWitnessIsTestChanged(t *testing.T) {
	d, _ := fileWitness(t, loadsA, nil)
	put(t, d, "src/a.js", "exports.value = () => 1;\n")
	put(t, d, "test/a.test.js", loadsA+"// edited\n")
	wantFileStatus(t, d, "test-changed")
}

func TestANameSharedWithAnotherFileDoesNotFixANodeFileWitness(t *testing.T) {
	other := "const {test} = require('node:test');\ntest('reads the value', () => {});\n"
	d, _ := fileWitness(t, loadsA, map[string]string{"test/b.test.js": other})
	put(t, d, "src/a.js", "exports.value = () => 1;\n")
	wantFileStatus(t, d, "missing")
}

// A failure of a shared name is hidden when the other file's pass is reported last.
func TestAUniquePassDoesNotHideAFailureUnderASharedName(t *testing.T) {
	other := "const {test} = require('node:test');\ntest('reads the value', () => {});\ntest('turns red', () => { if (require('node:fs').existsSync('src/red')) throw new Error('red'); });\n"
	d, _ := fileWitness(t, loadsA+"test('passes', () => {});\n", map[string]string{"test/b.test.js": other})
	put(t, d, "src/a.js", "exports.value = () => 2;\n")
	put(t, d, "src/red", "")
	wantFileStatus(t, d, "missing")
}
