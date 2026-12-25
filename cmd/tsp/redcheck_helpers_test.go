package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRedcheckLeavesGoHelperFilesOutOfUncollected(t *testing.T) {
	r := goVerdictRepo(t)
	r.write("sorted_test.go", goWitness)
	r.write("export_test.go", "package rc\n\nvar Exported = Order\n")
	r.write("helpers_test.go", "package rc\n\nimport \"testing\"\n\ntype fake struct{}\n\nfunc testName(t *testing.T) string { return t.Name() }\n\nfunc assertOrder(t *testing.T, want string) {}\n")
	r.write("p/main_test.go", "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n")
	files := []string{"export_test.go", "helpers_test.go", "p/main_test.go", "sorted_test.go"}
	wantVerdict(t, r.redcheck(), 0, files, map[string]string{})
}

func TestRedcheckStillNamesAMisspelledOrEmptyGoTest(t *testing.T) {
	r := goVerdictRepo(t)
	r.write("sorted_test.go", goWitness)
	r.write("lower_test.go", "package rc\n\nimport \"testing\"\n\nfunc testFoo(t *testing.T) {}\n")
	r.write("p/typo_test.go", "package p\n\nimport \"testing\"\n\nfunc Testfoo(t *testing.T) {}\n")
	r.write("empty_test.go", "package rc\n")
	r.write("tagged_test.go", "//go:build integration\n\npackage rc\n\nvar x = 1\n")
	files := []string{"empty_test.go", "lower_test.go", "p/typo_test.go", "sorted_test.go", "tagged_test.go"}
	wantVerdict(t, r.redcheck(), 0, files, map[string]string{
		"lower_test.go":  "no tests found",
		"p/typo_test.go": "no tests found",
		"empty_test.go":  "no tests found",
		"tagged_test.go": "//go:build integration",
	})
}

func TestRedcheckLeavesPythonHelperFilesOutOfUncollected(t *testing.T) {
	r := pythonVerdictRepo(t, "")
	r.write("tests/test_ok.py", pyWitness)
	r.write("test_fixtures.py", "def fixture(f):\n    f.is_fixture = True\n    return f\n\n@fixture\ndef test_db():\n    return 1\n")
	r.write("helpers_test.py", "class Fake:\n    pass\n\ndef build():\n    return Fake()\n")
	r.write("test_private.py", "def _test_f():\n    pass\n")
	r.write("test_comment.py", "# def test_f(): pass\n")
	files := []string{"helpers_test.py", "test_comment.py", "test_fixtures.py", "test_private.py", "tests/test_ok.py"}
	wantVerdict(t, r.redcheck(), 0, files, map[string]string{"test_private.py": "no tests found", "test_comment.py": "no tests found"})
}

func TestRedcheckPythonHelperGroupDoesNotStopTheGoVerdict(t *testing.T) {
	r := pythonVerdictRepo(t, "")
	r.write("go.mod", "module example.com/rc\n\ngo 1.21\n")
	for _, args := range [][]string{{"add", "go.mod"}, {"commit", "-qm", "go"}} {
		if out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	r.write("a_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) { t.Fatal() }\n")
	r.write("test_util.py", "def build():\n    return 1\n")
	wantVerdict(t, r.redcheck(), 0, []string{"a_test.go", "test_util.py"}, map[string]string{})
}

func TestRedcheckLeavesJSHelperFilesOutOfUncollected(t *testing.T) {
	r := newVerdictRepo(t, map[string]string{"v.js": "module.exports = 1\n"})
	r.write("v.js", "module.exports = 2\n")
	r.write("real.test.js", "const {test} = require('node:test')\ntest('v', () => { if (require('./v.js') !== 2) throw new Error() })\n")
	r.write("helpers.test.js", "const assert = require('node:assert')\nmodule.exports = (v) => assert.ok(v)\n")
	r.write("unused.test.js", "function testFoo() {}\n")
	v := r.redcheck()
	wantVerdict(t, v, 0, []string{"helpers.test.js", "real.test.js", "unused.test.js"}, map[string]string{"unused.test.js": "no tests found"})
	if len(v.pins) != 0 {
		t.Errorf("pins_nothing = %v: a helper is no test", v.pins)
	}
}

func TestRedcheckLeavesJestHelperFilesOutOfUncollected(t *testing.T) {
	for _, runner := range []string{"jest", "vitest run"} {
		t.Run(runner, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "npx"), []byte(verdictRunner), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			r := newVerdictRepo(t, map[string]string{"package.json": `{"scripts":{"test":"` + runner + `"}}`})
			r.write("real.test.js", "test('fails', () => {})\n")
			r.write("helpers.test.js", "export function check(v) { expect(v).toBe(1) }\n")
			wantVerdict(t, r.redcheck(), 0, []string{"helpers.test.js", "real.test.js"}, map[string]string{})
		})
	}
}

func TestRedcheckLeavesCargoHelperFilesOutOfUncollected(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(verdictCargo), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := newVerdictRepo(t, map[string]string{"Cargo.toml": "[package]\n"})
	r.write("tests/real.rs", "#[test]\nfn real() {}\n")
	r.write("tests/support.rs", "pub fn build() -> u8 { 1 }\n")
	r.write("tests/forgot.rs", "pub fn test_it() {}\n")
	v := r.redcheck("--suite", "cargo test")
	wantVerdict(t, v, 0, []string{"tests/forgot.rs", "tests/real.rs", "tests/support.rs"}, map[string]string{"tests/forgot.rs": "no tests found"})
	if want := []string{"real"}; !reflect.DeepEqual(v.red, want) {
		t.Errorf("red = %v, want %v", v.red, want)
	}
}
