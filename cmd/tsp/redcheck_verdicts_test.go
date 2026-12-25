package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/testutil"
)

const verdictPytest = `import importlib.util, sys
seen = 0
bad = False
for p in [a for a in sys.argv[1:] if a.endswith(".py")]:
    spec = importlib.util.spec_from_file_location("m%d" % abs(hash(p)), p)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    for name in sorted(n for n in dir(mod) if n.startswith("test_") and not getattr(getattr(mod, n), "is_fixture", False)):
        seen += 1
        try:
            getattr(mod, name)()
            print("PASSED %s::%s" % (p, name))
        except Exception:
            bad = True
            print("FAILED %s::%s" % (p, name))
sys.exit(1 if bad else 0 if seen else 5)
`

// verdictRunner answers as jest or vitest do: one testResults entry per file it collects, never for an "ignored" one.
const verdictRunner = `#!/usr/bin/env python3
import json, os, re, sys
results = []
for p in sys.argv[1:]:
    if not p.endswith(".js") or "skipme" in p:
        continue
    body = open(p).read()
    names = re.findall(r"test\('([^']+)'", body)
    results.append({"name": os.path.abspath(p), "status": "passed" if names else "failed",
        "assertionResults": [{"fullName": n, "status": "failed" if "fail" in n else "passed"} for n in names]})
print(json.dumps({"testResults": results}))
`

const verdictCargo = `#!/bin/sh
[ -f tests/real.rs ] || exit 0
echo "     Running tests/real.rs (target/debug/deps/real-1)"
echo "running 1 test"
echo "test real ... FAILED"
for f in empty gated forgot; do
  echo "     Running tests/$f.rs (target/debug/deps/$f-1)"
  echo "running 0 tests"
done
exit 101
`

type verdictRepo struct {
	t   *testing.T
	dir string
}

func newVerdictRepo(t *testing.T, base map[string]string) verdictRepo {
	t.Helper()
	testutil.CeilingGitAt(t, os.TempDir())
	if testing.Short() {
		t.Skip("builds the CLI")
	}
	r := verdictRepo{t, t.TempDir()}
	for rel, body := range base {
		r.write(rel, body)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"}, {"add", "-A"}, {"commit", "-qm", "base"}} {
		if out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return r
}

func (r verdictRepo) write(rel, body string) {
	r.t.Helper()
	full := filepath.Join(r.dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

type answer struct {
	code        int
	files       []string
	red, pins   []string
	uncollected map[string]string
}

func (r verdictRepo) redcheck(args ...string) answer {
	r.t.Helper()
	code, stdout, stderr := runRedcheckCapturing(r.t, buildCLI(r.t), r.dir, append([]string{"--json"}, args...)...)
	raw := parseSingleJSONObject(r.t, stdout)
	if raw["error"] != nil {
		r.t.Fatalf("redcheck error (exit %d): %v %s", code, raw["error"], stderr)
	}
	strs := func(key string) []string {
		out := []string{}
		for _, v := range raw[key].([]any) {
			out = append(out, v.(string))
		}
		sort.Strings(out)
		return out
	}
	v := answer{code: code, files: strs("test_files"), red: strs("red"), pins: strs("pins_nothing"), uncollected: map[string]string{}}
	for _, u := range raw["uncollected"].([]any) {
		e := u.(map[string]any)
		v.uncollected[e["file"].(string)] = e["reason"].(string)
	}
	return v
}

func wantVerdict(t *testing.T, v answer, code int, files []string, reasons map[string]string) {
	t.Helper()
	if v.code != code {
		t.Errorf("exit = %d, want %d: %+v", v.code, code, v)
	}
	if !reflect.DeepEqual(v.files, files) {
		t.Errorf("test_files = %v, want %v", v.files, files)
	}
	if len(v.uncollected) != len(reasons) {
		t.Errorf("uncollected = %v, want %v", v.uncollected, reasons)
	}
	for file, reason := range reasons {
		if !strings.Contains(v.uncollected[file], reason) {
			t.Errorf("uncollected[%s] = %q, want %q", file, v.uncollected[file], reason)
		}
	}
}

func pythonVerdictRepo(t *testing.T, config string) verdictRepo {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	site := t.TempDir()
	if err := os.WriteFile(filepath.Join(site, "pytest.py"), []byte(verdictPytest), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PYTHONPATH", site)
	t.Setenv("PYTHONDONTWRITEBYTECODE", "1")
	r := newVerdictRepo(t, map[string]string{"m.py": "def f():\n    return 1\n", "pyproject.toml": config})
	r.write("m.py", "def f():\n    return 2\n")
	return r
}

const (
	pyWitness = "import sys\nsys.path.insert(0, '.')\nimport m\ndef test_f():\n    assert m.f() == 2\n"
	goWitness = "package rc\n\nimport \"testing\"\n\nfunc TestSorted(t *testing.T) {\n\tif Order() != \"abc\" {\n\t\tt.Fatal(Order())\n\t}\n}\n"
)

func TestRedcheckNamesEveryChangedPythonTest(t *testing.T) {
	r := pythonVerdictRepo(t, "[tool.pytest.ini_options]\npythonpath = [\".\"]\n")
	r.write("tests/test_ok.py", pyWitness)
	r.write("new_test.py", pyWitness)
	r.write("tests/test_empty.py", "")
	v := r.redcheck()
	wantVerdict(t, v, 0, []string{"new_test.py", "tests/test_empty.py", "tests/test_ok.py"}, map[string]string{"tests/test_empty.py": "no tests found"})
	if want := []string{"new_test.py::test_f", "tests/test_ok.py::test_f"}; !reflect.DeepEqual(v.red, want) {
		t.Errorf("red = %v, want %v", v.red, want)
	}
}

func TestRedcheckOnlyAnEmptyPythonTestJudgesNothing(t *testing.T) {
	r := pythonVerdictRepo(t, "")
	r.write("test_empty.py", "")
	wantVerdict(t, r.redcheck(), 2, []string{"test_empty.py"}, map[string]string{"test_empty.py": "no tests found"})
}

func TestRedcheckHonoursPythonFiles(t *testing.T) {
	r := pythonVerdictRepo(t, "[tool.pytest.ini_options]\npython_files = [\"check_*.py\"]\n")
	r.write("check_api.py", pyWitness)
	r.write("new_test.py", pyWitness)
	wantVerdict(t, r.redcheck(), 0, []string{"check_api.py", "new_test.py"}, map[string]string{"new_test.py": "python_files"})
}

func TestRedcheckStillLeavesPythonSupportFilesOut(t *testing.T) {
	r := pythonVerdictRepo(t, "")
	r.write("tests/test_ok.py", pyWitness)
	r.write("conftest.py", "")
	r.write("tests/conftest.py", "")
	r.write("tests/helpers.py", "")
	r.write("tests/fixtures/test_data.py", "")
	wantVerdict(t, r.redcheck(), 0, []string{"tests/test_ok.py"}, map[string]string{})
}

func goVerdictRepo(t *testing.T) verdictRepo {
	t.Helper()
	return newVerdictRepo(t, map[string]string{"go.mod": "module example.com/rc\n\ngo 1.21\n", "order.go": "package rc\n\nfunc Order() string { return \"cab\" }\n", "p/p.go": "package p\n"})
}

func TestRedcheckNamesGoTestFilesWithoutATestItRan(t *testing.T) {
	r := goVerdictRepo(t)
	r.write("sorted_test.go", goWitness)
	r.write("empty_test.go", "package rc\n")
	r.write("tagged_test.go", "//go:build never\n\n"+goWitness)
	r.write("p/empty_test.go", "package p\n")
	wantVerdict(t, r.redcheck(), 0, []string{"empty_test.go", "p/empty_test.go", "sorted_test.go", "tagged_test.go"}, map[string]string{
		"empty_test.go":   "no tests found",
		"p/empty_test.go": "no tests found",
		"tagged_test.go":  "build constraints",
	})
}

func TestRedcheckOnlyExcludedGoTestsJudgeNothing(t *testing.T) {
	r := goVerdictRepo(t)
	r.write("tagged_test.go", "//go:build never\n\n"+goWitness)
	wantVerdict(t, r.redcheck(), 2, []string{"tagged_test.go"}, map[string]string{"tagged_test.go": "build constraints"})
}

func TestRedcheckNamesGoTestsTheSuiteNeverRan(t *testing.T) {
	r := goVerdictRepo(t)
	r.write("sorted_test.go", goWitness)
	r.write("p/p_test.go", "package p\n\nimport \"testing\"\n\nfunc TestP(t *testing.T) {}\n")
	wantVerdict(t, r.redcheck("--suite", "go test -run TestSorted ."), 0, []string{"p/p_test.go", "sorted_test.go"}, map[string]string{"p/p_test.go": "no outcome"})
}

func TestRedcheckNamesNodeTestFilesWithoutTests(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	r := newVerdictRepo(t, map[string]string{"v.js": "module.exports = 1\n"})
	r.write("real.test.js", "const {test} = require('node:test')\ntest('v', () => { if (require('./v.js') !== 2) throw new Error() })\n")
	r.write("v.js", "module.exports = 2\n")
	r.write("empty.test.js", "")
	r.write("plain.test.js", "const x = 1 // test(\n")
	v := r.redcheck()
	wantVerdict(t, v, 0, []string{"empty.test.js", "plain.test.js", "real.test.js"}, map[string]string{"empty.test.js": "no tests found", "plain.test.js": "no tests found"})
	if len(v.pins) != 0 {
		t.Errorf("pins_nothing = %v: a file without tests is no test", v.pins)
	}
}

func TestRedcheckNamesJSTestFilesTheRunnerDidNotTest(t *testing.T) {
	for _, runner := range []string{"jest", "vitest run"} {
		t.Run(runner, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "npx"), []byte(verdictRunner), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			r := newVerdictRepo(t, map[string]string{"package.json": `{"scripts":{"test":"` + runner + `"}}`})
			r.write("real.test.js", "test('fails', () => {})\n")
			r.write("empty.test.js", "")
			r.write("skipme.test.js", "test('unseen', () => {})\n")
			r.write("spec.js", "test('bare', () => {})\n")
			// Only jest collects a bare spec.js by default.
			files := []string{"empty.test.js", "real.test.js", "skipme.test.js"}
			if runner == "jest" {
				files = append(files, "spec.js")
			}
			wantVerdict(t, r.redcheck(), 0, files, map[string]string{"empty.test.js": "no tests found", "skipme.test.js": "did not collect"})
		})
	}
}

func TestRedcheckNamesCargoTestFilesWithoutTests(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(verdictCargo), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := newVerdictRepo(t, map[string]string{"Cargo.toml": "[package]\n"})
	r.write("tests/real.rs", "#[test]\nfn real() {}\n")
	r.write("tests/empty.rs", "fn nothing() {}\n")
	r.write("tests/gated.rs", "#[cfg(never)]\n#[test]\nfn gated() {}\n")
	wantVerdict(t, r.redcheck("--suite", "cargo test"), 0, []string{"tests/empty.rs", "tests/gated.rs", "tests/real.rs"}, map[string]string{"tests/empty.rs": "no tests found", "tests/gated.rs": "ran no test"})
}

func ignoringRepo(t *testing.T) verdictRepo {
	t.Helper()
	r := goVerdictRepo(t)
	r.write(".gitignore", "private_test.go\n")
	if out, err := exec.Command("git", "-C", r.dir, "add", ".gitignore").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := exec.Command("git", "-C", r.dir, "commit", "-qm", "ignore").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return r
}

func TestRedcheckDoesNotReadAnOnlyIgnoredTestAsAWitness(t *testing.T) {
	r := ignoringRepo(t)
	r.write("private_test.go", strings.Replace(goWitness, "TestSorted", "TestPrivate", 1))
	v := r.redcheck()
	wantVerdict(t, v, 2, []string{}, map[string]string{"private_test.go": "ignored by git"})
	if len(v.red) != 0 {
		t.Errorf("red = %v, want none", v.red)
	}
	code, out := runRedcheckArgs(t, buildCLI(t), r.dir)
	if code != 2 || !strings.Contains(out, "ignored by git") || strings.Contains(out, "fails on the unmodified code") {
		t.Errorf("text: exit %d\n%s", code, out)
	}
}

func TestRedcheckBrokenIgnoredTestLeavesTheWitnessAlone(t *testing.T) {
	r := ignoringRepo(t)
	r.write("private_test.go", "package rc\n\nimport \"example.com/rc/gone\"\n")
	r.write("sorted_test.go", goWitness)
	v := r.redcheck()
	wantVerdict(t, v, 0, []string{"sorted_test.go"}, map[string]string{"private_test.go": "ignored by git"})
	if want := []string{"example.com/rc.TestSorted"}; !reflect.DeepEqual(v.red, want) {
		t.Errorf("red = %v, want %v", v.red, want)
	}
}
