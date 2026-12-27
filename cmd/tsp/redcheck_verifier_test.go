package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// rootdirPytest names tests as pytest does: relative to the rootdir, which a config below the repository moves
// there unless --rootdir says otherwise.
const rootdirPytest = `import glob, importlib.util, os, sys
args = [a for a in sys.argv[1:] if a.endswith(".py")]
root = "."
moved = any(a.startswith("--rootdir") for a in sys.argv)
if not moved and not glob.glob("pytest.ini"):
    for a in args:
        d = os.path.dirname(a)
        if d and os.path.exists(os.path.join(d, "pytest.ini")):
            root = d
for p in args:
    spec = importlib.util.spec_from_file_location("m%d" % abs(hash(p)), p)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    for name in sorted(n for n in dir(mod) if n.startswith("test_")):
        # As pytest: ids are printed relative to the working directory, except for a file outside the rootdir.
        ident = root if p == "test_ok.py" and root != "." else p
        ok = name == "test_rootpath" and not moved
        print("%s %s::%s" % ("PASSED" if ok else "FAILED", ident, name))
sys.exit(1)
`

func TestRedcheckNamesEachPythonWitnessByItsOwnFile(t *testing.T) {
	r := pythonVerdictRepo(t, "")
	site := os.Getenv("PYTHONPATH")
	if err := os.WriteFile(filepath.Join(site, "pytest.py"), []byte(rootdirPytest), 0o644); err != nil {
		t.Fatal(err)
	}
	r.write("sub/pytest.ini", "")
	commitIn(t, r)
	r.write("test_ok.py", "def test_ok():\n    assert False\n")
	r.write("sub/b_test.py", "def test_b():\n    assert False\ndef test_rootpath():\n    pass\ndef test_ok():\n    assert False\n")
	v := r.redcheck()
	wantVerdict(t, v, 0, []string{"sub/b_test.py", "test_ok.py"}, map[string]string{})
	if want := []string{"sub/b_test.py::test_b", "sub/b_test.py::test_ok", "test_ok.py::test_ok"}; !reflect.DeepEqual(v.red, want) {
		t.Errorf("red = %v, want %v", v.red, want)
	}
	if want := []string{"sub/b_test.py::test_rootpath"}; !reflect.DeepEqual(v.pins, want) {
		t.Errorf("pins_nothing = %v, want %v: the tests must see pytest's own rootdir", v.pins, want)
	}
}

func commitIn(t *testing.T, r verdictRepo) {
	t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "more"}} {
		if out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
}

func TestRedcheckKeepsIgnoredHelpersUnderATrackedTest(t *testing.T) {
	r := ignoringRepo(t)
	r.write("private_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestPrivate(t *testing.T) { t.Fatal() }\n\nfunc helper() string { return \"abc\" }\n")
	r.write("sorted_test.go", strings.Replace(goWitness, `"abc"`, "helper()", 1))
	v := r.redcheck()
	if v.code != 0 || !reflect.DeepEqual(v.red, []string{"example.com/rc.TestPrivate", "example.com/rc.TestSorted"}) {
		t.Fatalf("%+v", v)
	}
	if len(v.uncollected) != 1 || !strings.Contains(v.uncollected["private_test.go"], "ignored by git") {
		t.Errorf("uncollected = %v", v.uncollected)
	}
}

func fakeCargo(t *testing.T, output string) verdictRepo {
	t.Helper()
	bin := t.TempDir()
	// The base tree holds no test file, so the fake reports nothing there.
	script := "#!/bin/sh\n[ -d tests ] || exit 0\ncat <<'OUT'\n" + output + "OUT\nexit 101\n"
	if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return newVerdictRepo(t, map[string]string{"Cargo.toml": "[package]\n"})
}

const macroRs = "#[macro_use]\nmod common;\npub const N: i32 = 1;\nmk!(gen_one);\n"

func TestRedcheckNeverCallsACargoFileWithAnOutcomeTestless(t *testing.T) {
	r := fakeCargo(t, "     Running tests/m.rs (target/debug/deps/m-1)\nrunning 1 test\ntest gen_one ... FAILED\nerror: test failed, to rerun pass `--test m`\n")
	r.write("tests/m.rs", "#[macro_use]\nmod common;\nmk!(gen_one);\n")
	wantVerdict(t, r.redcheck("--suite", "cargo test"), 0, []string{"tests/m.rs"}, map[string]string{})
}

func TestRedcheckNamesTheCargoFilesThatNeverRanOrAreIgnored(t *testing.T) {
	r := fakeCargo(t, "     Running tests/a.rs (target/debug/deps/a-1)\nrunning 1 test\ntest a_t ... FAILED\n     Running tests/ign.rs (target/debug/deps/ign-1)\nrunning 1 test\ntest i ... ignored\nerror: test failed, to rerun pass `--test ign`\n")
	r.write("tests/a.rs", "#[test]\nfn a_t() { panic!() }\n")
	r.write("tests/b.rs", "#[test]\nfn b_t() {}\n")
	r.write("tests/m.rs", macroRs)
	r.write("tests/ign.rs", "#[test]\n#[ignore]\nfn i() {}\n")
	r.write("tests/support.rs", "pub fn build() -> u8 { 1 }\n")
	wantVerdict(t, r.redcheck("--suite", "cargo test"), 0, []string{"tests/a.rs", "tests/b.rs", "tests/ign.rs", "tests/m.rs", "tests/support.rs"}, map[string]string{
		"tests/b.rs":   "did not run",
		"tests/m.rs":   "did not run",
		"tests/ign.rs": "skipped",
	})
}

func TestRedcheckReportsAPythonFileNotProvenToBeAHelper(t *testing.T) {
	r := pythonVerdictRepo(t, "[tool.pytest.ini_options]\npython_functions = \"check_*\"\npython_classes = \"Spec*\"\n")
	r.write("cases.py", "class Base:\n    pass\n")
	commitIn(t, r)
	r.write("tests/test_ok.py", pyWitness)
	unproven := map[string]string{
		"test_func.py":     "def check_hidden():\n    pass\n",
		"test_class.py":    "class SpecThing:\n    pass\n",
		"test_assign.py":   "def make(v):\n    def t():\n        pass\n    t.is_fixture = True\n    return t\ntest_a = make(1)\n",
		"test_inherit.py":  "from cases import Base\nclass Checks(Base):\n    factory = 1\n",
		"test_reexport.py": "from cases import *\nX = 1\n",
		"test_loop.py":     "def build(n):\n    pass\nfor n in (1,):\n    build(n)\n",
	}
	files, want := []string{"test_fixtures.py", "tests/test_ok.py"}, map[string]string{}
	for name, body := range unproven {
		r.write(name, body)
		files = append(files, name)
		want[name] = ""
	}
	r.write("test_fixtures.py", "from unittest import TestCase as TestClient\n\ndef fixture(f):\n    f.is_fixture = True\n    return f\n\n@fixture\ndef test_client():\n    return TestClient(\n    )\n")
	sort.Strings(files)
	wantVerdict(t, r.redcheck(), 1, files, want)
}

func TestRedcheckReportsAJSFileNotProvenToBeAHelper(t *testing.T) {
	r := newVerdictRepo(t, map[string]string{"package.json": `{"type":"module"}`, "reg.mjs": "export const register = () => {}\n"})
	r.write("a.test.mjs", "import {test} from 'node:test'\ntest('a', () => { throw new Error() })\n")
	r.write("alias.test.mjs", "import check from 'node:test'\nexport const x = 1\ncheck.skip\n")
	r.write("calls.test.mjs", "import {register} from './reg.mjs'\nexport const x = 1\nregister()\n")
	r.write("helpers.test.mjs", "import assert from 'node:assert'\nexport function ok(v) {\n  assert.ok(v)\n}\n")
	v := r.redcheck()
	wantVerdict(t, v, 0, []string{"a.test.mjs", "alias.test.mjs", "calls.test.mjs", "helpers.test.mjs"}, map[string]string{"alias.test.mjs": "no tests found", "calls.test.mjs": "no tests found"})
}
