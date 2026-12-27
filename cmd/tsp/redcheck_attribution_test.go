package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// verdictCargoHelper builds tests/a.rs only when the ignored helper it declares is there.
const verdictCargoHelper = `#!/bin/sh
[ -f tests/a.rs ] || exit 0
if [ ! -f tests/priv_util.rs ]; then echo 'error[E0583]: file not found for module'; exit 101; fi
printf '     Running tests/a.rs (target/debug/deps/a-1)\nrunning 1 test\ntest a_t ... FAILED\nerror: test failed, to rerun pass --test a\n'
exit 101
`

func ignoreBase(t *testing.T, r verdictRepo, pattern string) {
	t.Helper()
	r.write(".gitignore", pattern+"\n")
	commitIn(t, r)
}

// An outcome is an ignored file's only when that is certain; a helper it holds takes nothing from a tracked test.
func TestRedcheckKeepsAWitnessNoIgnoredFileCanBeShownToHold(t *testing.T) {
	cases := []struct {
		runner string
		need   string
		repo   func(t *testing.T) (verdictRepo, []string)
		red    string
	}{
		{"cargo", "", func(t *testing.T) (verdictRepo, []string) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(verdictCargoHelper), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			r := newVerdictRepo(t, map[string]string{"Cargo.toml": "[package]\n"})
			ignoreBase(t, r, "tests/priv_util.rs")
			r.write("tests/priv_util.rs", "pub fn h() -> i32 { 1 }\n")
			r.write("tests/a.rs", "mod priv_util;\n#[test]\nfn a_t() {}\n")
			return r, []string{"--suite", "cargo test"}
		}, "a_t"},
		{"node", "node", func(t *testing.T) (verdictRepo, []string) {
			r := newVerdictRepo(t, map[string]string{"package.json": `{"type":"module"}`})
			ignoreBase(t, r, "test/priv.mjs")
			r.write("test/priv.mjs", "export const h = () => 1\n")
			r.write("a.test.mjs", "import {test} from 'node:test'\nimport {h} from './test/priv.mjs'\nconst n = h()\ntest(`case ${n}`, () => { throw new Error() })\n")
			return r, nil
		}, "case 1"},
		{"go suite methods", "", func(t *testing.T) (verdictRepo, []string) {
			r := goVerdictRepo(t)
			r.write("run_test.go", "package rc\n\nimport (\n\t\"reflect\"\n\t\"testing\"\n)\n\ntype S struct{}\n\nfunc TestSuite(t *testing.T) {\n\tv := reflect.ValueOf(S{})\n\tfor i := 0; i < v.NumMethod(); i++ {\n\t\tm := v.Method(i)\n\t\tt.Run(v.Type().Method(i).Name, func(t *testing.T) { m.Interface().(func(*testing.T))(t) })\n\t}\n}\n")
			ignoreBase(t, r, "priv_test.go")
			r.write("priv_test.go", "package rc\n\nfunc want() string { return \"abc\" }\n")
			r.write("m_test.go", "package rc\n\nimport \"testing\"\n\nfunc (S) TestNew(t *testing.T) {\n\tif Order() != want() {\n\t\tt.Fatal()\n\t}\n}\n")
			return r, nil
		}, "example.com/rc.TestSuite/TestNew"},
		{"pytest", "python3", func(t *testing.T) (verdictRepo, []string) {
			r := pythonVerdictRepo(t, "")
			ignoreBase(t, r, "tests/test_priv.py")
			r.write("tests/test_priv.py", "def test_private():\n    assert False\n\ndef want():\n    return 3\n")
			r.write("tests/test_a.py", "import sys\nsys.path.insert(0, 'tests')\nfrom test_priv import want\ndef test_a():\n    assert want() == 0\n")
			return r, nil
		}, "tests/test_a.py::test_a"},
	}
	for _, c := range cases {
		t.Run(c.runner, func(t *testing.T) {
			if _, err := exec.LookPath(c.need); c.need != "" && err != nil {
				t.Skip(c.need + " is not on PATH")
			}
			r, args := c.repo(t)
			v := r.redcheck(args...)
			found := false
			for _, name := range v.red {
				found = found || name == c.red
			}
			if v.code != 0 || !found {
				t.Errorf("exit %d red %v, want the witness %q: %v", v.code, v.red, c.red, v.uncollected)
			}
		})
	}
}

func TestRedcheckTellsCargoTargetsApartByPackage(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\n[ -d m1/tests ] || exit 0\ncat <<'OUT'\n     Running tests/it.rs (target/debug/deps/it-1)\nrunning 1 test\ntest one ... FAILED\nerror: test failed, to rerun pass `-p m1 --test it`\nOUT\nexit 101\n"
	if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := newVerdictRepo(t, map[string]string{"Cargo.toml": "[workspace]\n", "m1/Cargo.toml": "[package]\nname = \"m1\"\n", "m2/Cargo.toml": "[package]\nname = \"m2\"\n"})
	r.write("m1/tests/it.rs", "#[test]\nfn one() { panic!() }\n")
	r.write("m2/tests/it.rs", "#[test]\nfn two() { panic!() }\n")
	wantVerdict(t, r.redcheck("--suite", "cargo test"), 0, []string{"m1/tests/it.rs", "m2/tests/it.rs"}, map[string]string{"m2/tests/it.rs": "did not run"})
}

func TestRedcheckSaysNoResultRatherThanNoTests(t *testing.T) {
	r := pythonVerdictRepo(t, "")
	r.write("cases.py", "class Base:\n    pass\n")
	commitIn(t, r)
	r.write("tests/test_ok.py", pyWitness)
	r.write("test_factory.py", "def make(v):\n    def t():\n        pass\n    t.is_fixture = True\n    return t\ntest_a = make(1)\n")
	r.write("test_base.py", "from cases import Base\nclass Checks(Base):\n    factory = 1\n")
	r.write("test_loop.py", "def build(n):\n    pass\nfor n in (1,):\n    build(n)\n")
	r.write("test_empty.py", "")
	want := map[string]string{"test_empty.py": "no tests found", "test_factory.py": "no outcome", "test_base.py": "no outcome", "test_loop.py": "no outcome"}
	wantVerdict(t, r.redcheck(), 1, []string{"test_base.py", "test_empty.py", "test_factory.py", "test_loop.py", "tests/test_ok.py"}, want)
}

func TestRedcheckSaysNoResultForAGoMethodOrACargoMacroItNeverRan(t *testing.T) {
	r := goVerdictRepo(t)
	r.write("sorted_test.go", goWitness)
	r.write("m_test.go", "package rc\n\nimport \"testing\"\n\ntype S struct{}\n\nfunc (S) TestNew(t *testing.T) {}\n")
	wantVerdict(t, r.redcheck(), 0, []string{"m_test.go", "sorted_test.go"}, map[string]string{"m_test.go": "no outcome"})

	c := fakeCargo(t, "running 1 test\ntest a_t ... FAILED\n")
	c.write("tests/a.rs", "#[test]\nfn a_t() {}\n")
	c.write("tests/m.rs", "mod common;\nmk!(gen_one);\n")
	v := c.redcheck("--suite", "cargo test --quiet")
	if got := v.uncollected["tests/m.rs"]; strings.Contains(got, "no tests found") {
		t.Errorf("uncollected = %v: a macro's tests are not absent", v.uncollected)
	}
}

func TestRedcheckDoesNotReportASetupFile(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	r := newVerdictRepo(t, map[string]string{"package.json": `{"type":"module","scripts":{"test":"node --test"}}`})
	r.write("a.test.mjs", "import {test} from 'node:test'\ntest('a', () => { throw new Error() })\n")
	r.write("test/setup.mjs", "process.env.X = '1';\nconsole.log('setup');\n")
	r.write("test/globals.mjs", "export const g = 1;\nObject.freeze({});\n")
	r.write("test/env.mjs", "process.env.Y = '2';\n")
	r.write("test/empty.mjs", "")
	v := r.redcheck()
	wantVerdict(t, v, 0, []string{"a.test.mjs", "test/empty.mjs", "test/env.mjs", "test/globals.mjs", "test/setup.mjs"}, map[string]string{"test/empty.mjs": "no tests found"})
	if want := []string{}; !reflect.DeepEqual(v.pins, want) {
		t.Errorf("pins_nothing = %v: a setup file is no test", v.pins)
	}
}
