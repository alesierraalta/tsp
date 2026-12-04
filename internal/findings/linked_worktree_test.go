package findings_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// linkedRepo creates a repository and a linked worktree of it on a branch of its own, and answers both roots.
func linkedRepo(t *testing.T, name string) (string, string) {
	t.Helper()
	if _, e := exec.LookPath("node"); e != nil {
		t.Skip("node unavailable")
	}
	d := repo(t)
	put(t, d, "package.json", "{\"type\":\"module\"}\n")
	command(t, d, "git", "add", "package.json")
	command(t, d, "git", "commit", "-qm", "node base")
	linked := filepath.Join(t.TempDir(), name)
	command(t, d, "git", "worktree", "add", "-q", "-b", name, linked)
	return d, linked
}

func TestS1ALinkedWorktreeWitnessResolvesAgainstItsOwnTree(t *testing.T) {
	primary, linked := linkedRepo(t, "linked-s1")
	// The same test file in the primary tree promises something else and passes. A witness read from there
	// would be named with the primary's promise, and the run would never have seen it fail.
	put(t, primary, "tests/named.test.js", "import { test } from 'node:test';\n// Primary promise.\ntest('rejects bad meta', () => {});\n")
	command(t, primary, "git", "add", ".")
	command(t, primary, "git", "commit", "-qm", "primary copy")
	put(t, linked, "tests/named.test.js", "import { test } from 'node:test';\nimport assert from 'node:assert/strict';\n// Linked promise.\ntest('rejects bad meta', () => { assert.equal('a', 'b'); });\n")
	// A file that fails to load is reported by node under the file's own name, not under a test's.
	put(t, linked, "tests/throwing.test.js", "import { test } from 'node:test';\nthrow new Error('cannot load this file');\ntest('never runs', () => {});\n")
	commitPending(t, linked)
	suite := "node --test tests/named.test.js tests/throwing.test.js"
	out, code := findings.Record(linked, suite, "", wait)
	want := "F1 recorded tests/named.test.js rejects bad meta\nF2 recorded tests/throwing.test.js tests/throwing.test.js\n"
	if code != 0 || out != want {
		t.Fatalf("record in a linked worktree: exit=%d\ngot:  %q\nwant: %q", code, out, want)
	}
	out, code = findings.Check(linked, wait)
	want = "review 1 on linked-s1: 0 fixed, 0 open, 2 new, 0 regressed\n" +
		"F1 open tests/named.test.js rejects bad meta — Linked promise.\n" +
		"F2 open tests/throwing.test.js tests/throwing.test.js\n"
	if code != 1 || out != want {
		t.Fatalf("check in a linked worktree: exit=%d\ngot:  %q\nwant: %q", code, out, want)
	}
}

func TestS2AWitnessNoFileCarriesIsRefused(t *testing.T) {
	_, linked := linkedRepo(t, "linked-s2")
	// The test name is built at run time, so no file holds a test called alpha: the witness cannot be read.
	put(t, linked, "tests/table.test.js", "import { test } from 'node:test';\nimport assert from 'node:assert/strict';\nfor (const title of ['alpha', 'beta']) {\n  test(title, () => { assert.equal('a', 'b'); });\n}\n")
	commitPending(t, linked)
	out, code := findings.Record(linked, "node --test tests/table.test.js", "", wait)
	if code != 2 || !strings.Contains(out, "cannot judge alpha") {
		t.Fatalf("an unreadable witness: exit=%d %q", code, out)
	}
	out, code = findings.Check(linked, wait)
	if want := "no findings recorded on linked-s2\n"; code != 0 || out != want {
		t.Fatalf("a refused round left a finding behind: exit=%d %q want %q", code, out, want)
	}
}

// TestS1BAWitnessNamedAfterItsPathKeepsTheNarrowerBody pins the order the two ways of reading a witness have:
// a test whose title is its own path is named, and its body, not the whole file, is what a review compares.
func TestS1BAWitnessNamedAfterItsPathKeepsTheNarrowerBody(t *testing.T) {
	d := repo(t)
	put(t, d, "package.json", "{\"type\":\"module\"}\n")
	put(t, d, "lib/meta.js", "export const meta = 'bad';\n")
	witness := "import { test } from 'node:test';\nimport assert from 'node:assert/strict';\nimport { meta } from '../lib/meta.js';\n" +
		"// Fails until the meta check lands.\ntest('tests/same.test.js', () => { assert.equal(meta, 'ok'); });\n"
	put(t, d, "tests/same.test.js", witness)
	out, code := recordSuite(t, d, "node --test tests/same.test.js")
	if want := "F1 recorded tests/same.test.js tests/same.test.js\n"; code != 0 || out != want {
		t.Fatalf("record a witness named after its path: exit=%d %q want %q", code, out, want)
	}
	// The witness is kept from outside its own body and is byte for byte the same; an unrelated line changes the
	// file. Read as the whole file, the witness looks changed and a fixed finding is never reported as fixed.
	put(t, d, "lib/meta.js", "export const meta = 'ok';\n")
	put(t, d, "tests/same.test.js", witness+"\n// An unrelated line a later commit added.\n")
	commitPending(t, d)
	out, code = findings.Check(d, wait)
	want := "review 1 on topic: 1 fixed, 0 open, 0 new, 0 regressed\n" +
		"F1 fixed tests/same.test.js tests/same.test.js — Fails until the meta check lands.\n"
	if code != 0 || out != want {
		t.Fatalf("a kept witness in a file that changed elsewhere: exit=%d\ngot:  %q\nwant: %q", code, out, want)
	}
}
