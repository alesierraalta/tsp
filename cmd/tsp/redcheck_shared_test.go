package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sharedCargo answers for tests/a.rs and tests/local.rs, which may declare one test name between them.
const sharedCargo = `#!/bin/sh
code=0
for f in tests/a.rs tests/local.rs; do
  [ -f "$f" ] || continue
  result=ok
  grep -q FAILS "$f" && grep -q 'u8 { 1 }' src/lib.rs && { result=FAILED; code=101; }
  grep -q 'mod support' "$f" && [ ! -f tests/support.rs ] && { echo 'error[E0583]: file not found for module'; exit 101; }
  printf '     Running %s (target/debug/deps/x-1)\nrunning 1 test\ntest it_works ... %s\n' "$f" "$result"
done
exit $code
`

// sharedJest is jest's report for test files whose test fails when its file says FAILS and v.js is still old.
const sharedJest = `#!/usr/bin/env python3
import json, os, re, sys
results = []
old = "= 1" in open("v.js").read()
import glob
for p in [a for a in sys.argv[1:] if a.endswith(".js")] or sorted(glob.glob("*.test.js")):
    if not p.endswith(".test.js"):
        continue
    body = open(p).read()
    results.append({"name": os.path.abspath(p), "status": "passed",
        "assertionResults": [{"fullName": n, "status": "failed" if "FAILS" in body and old else "passed"}
            for n in re.findall(r"test\('([^']+)'", body)]})
print(json.dumps({"testResults": results}))
sys.exit(any(t["status"] == "failed" for r in results for t in r["assertionResults"]))
`

func standIn(t *testing.T, name, body string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func recordRound(t *testing.T, r verdictRepo, args ...string) (string, int) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cmd := exec.Command(buildCLI(t), append([]string{"findings", "record", "--cwd", r.dir, "--since", "HEAD~1"}, args...)...)
	out, err := cmd.CombinedOutput()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		t.Fatal(err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

func TestRecordPinsNoTrackedTestWhenOnlyItsIgnoredNamesakeFails(t *testing.T) {
	const passes, fails = "#[test]\nfn it_works() {}\n", "#[test]\nfn it_works() {} // FAILS\n"
	const jsPasses, jsFails = "test('it works', () => {})\n", "test('it works', () => {}) // FAILS\n"
	cargo := []string{"Cargo.toml", "[package]\n", "src/lib.rs", "pub fn f() -> u8 { 1 }\n", "pub fn f() -> u8 { 2 }\n", "tests/a.rs", "tests/local.rs"}
	jest := []string{"package.json", `{"scripts":{"test":"jest"}}`, "v.js", "module.exports = 1\n", "module.exports = 2\n", "a.test.js", "local.test.js"}
	cases := []struct {
		name               string
		layout             []string
		tracked, local     string
		args               []string
		code               int
		recorded, mentions string
	}{
		{"cargo", cargo, passes, fails, []string{"--suite", "cargo test"}, 1, "", "tests/local.rs"},
		{"jest", jest, jsPasses, jsFails, []string{"--suite", "npx jest"}, 1, "", "local.test.js"},
		{"cargo tracked fails", cargo, fails, passes, []string{"--suite", "cargo test"}, 0, "F1 recorded tests/a.rs it_works", ""},
		{"jest tracked fails", jest, jsFails, jsPasses, []string{"--suite", "npx jest"}, 0, "F1 recorded a.test.js it works", ""},
		{"cargo tracked needs an ignored file", cargo, "mod support;\n" + fails, passes, []string{"--suite", "cargo test"}, 1, "", "may also be a test of tests/local.rs, ignored by git, and the run cannot tell them apart"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			standIn(t, "cargo", sharedCargo)
			standIn(t, "npx", sharedJest)
			source, tracked, local := c.layout[2], c.layout[5], c.layout[6]
			r := newVerdictRepo(t, map[string]string{c.layout[0]: c.layout[1], source: c.layout[3], ".gitignore": local + "\ntests/support.rs\n"})
			r.write(source, c.layout[4])
			r.write(tracked, c.tracked)
			commitIn(t, r)
			r.write(local, c.local)
			if strings.Contains(c.tracked, "mod support") {
				r.write("tests/support.rs", "pub fn h() {}\n")
			}
			out, code := recordRound(t, r, c.args...)
			if code != c.code || !strings.Contains(out, c.mentions) {
				t.Fatalf("exit %d, want %d naming %q:\n%s", code, c.code, c.mentions, out)
			}
			if c.recorded == "" && strings.Contains(out, " recorded "+tracked) || !strings.Contains(out, c.recorded) {
				t.Fatalf("want recorded %q:\n%s", c.recorded, out)
			}
		})
	}
}

// inheritedPytest reports, as pytest does, a test under the class that inherits it.
const inheritedPytest = `import os, sys
if not os.path.exists("tests/test_child.py"):
    sys.exit(5)
bad = "return 1" in open("app.py").read()
for name in os.environ["TSP_TEST_IDS"].split():
    print(("FAILED " if bad else "PASSED ") + name)
sys.exit(int(bad))
`

func TestRecordNamesAnInheritedUnittestMethodAndWhy(t *testing.T) {
	const base = "import unittest\n\nclass Base(unittest.TestCase):\n    def test_f(self):\n        pass\n\n"
	const child, inherited = "tests/test_child.py::TestChild::test_f", "tests/test_child.py::Base::test_f"
	const why = "no `def test_f` is written in class TestChild"
	for _, c := range []struct {
		name, body, ids string
		code            int
		want            []string
	}{
		{"same file", base + "class TestChild(Base):\n    pass\n", inherited + " " + child, 0, []string{"recorded tests/test_child.py " + inherited, "unjudged " + child, why}},
		{"base elsewhere", "from tests.base import Base\n\nclass TestChild(Base):\n    pass\n", child + " " + inherited, 2, []string{child, why, inherited}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := exec.LookPath("python3"); err != nil {
				t.Skip("python3 is not on PATH")
			}
			site := t.TempDir()
			if err := os.WriteFile(filepath.Join(site, "pytest.py"), []byte(inheritedPytest), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PYTHONPATH", site)
			t.Setenv("PYTHONDONTWRITEBYTECODE", "1")
			t.Setenv("TSP_TEST_IDS", c.ids)
			r := newVerdictRepo(t, map[string]string{"app.py": "def f():\n    return 1\n", "tests/base.py": base})
			r.write("app.py", "def f():\n    return 2\n")
			r.write("tests/test_child.py", c.body)
			commitIn(t, r)
			out, code := recordRound(t, r)
			if code != c.code {
				t.Fatalf("exit %d, want %d:\n%s", code, c.code, out)
			}
			for _, want := range c.want {
				if !strings.Contains(out, want) {
					t.Errorf("output does not say %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestRecordNamesAMacroMadeCargoTestAndWhy(t *testing.T) {
	standIn(t, "cargo", `#!/bin/sh
[ -f tests/a.rs ] || exit 0
result=ok; code=0
grep -q 'u8 { 1 }' src/lib.rs && { result=FAILED; code=101; }
printf '     Running tests/a.rs (target/debug/deps/a-1)\nrunning 1 test\ntest made ... %s\n' "$result"
exit $code
`)
	r := newVerdictRepo(t, map[string]string{"Cargo.toml": "[package]\n", "src/lib.rs": "pub fn f() -> u8 { 1 }\n"})
	r.write("src/lib.rs", "pub fn f() -> u8 { 2 }\n")
	r.write("tests/a.rs", "macro_rules! case { ($n:ident) => { #[test] fn $n() {} } }\ncase!(made);\n")
	commitIn(t, r)
	out, code := recordRound(t, r, "--suite", "cargo test")
	if code != 2 || !strings.Contains(out, "made") || !strings.Contains(out, "no `fn made` is written in a changed test file") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}
