package findings_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/findings"
)

const ignoredLine = "ignored by git, left out of this round: old_test.go\n"

// privateRepo holds one older test git ignores, beside a committed change with its own red test.
func privateRepo(t *testing.T, private, change string) string {
	t.Helper()
	d := repo(t)
	put(t, d, ".gitignore", "old_test.go\n")
	command(t, d, "git", "add", ".gitignore")
	command(t, d, "git", "commit", "-qm", "ignore the private test")
	if private != "" {
		put(t, d, "old_test.go", private)
	}
	if change != "" {
		put(t, d, "value_test.go", change)
	}
	return d
}

const (
	brokenPrivate  = "package sample\nimport \"example.invalid/sample/gone\"\n"
	passingPrivate = "package sample\nimport \"testing\"\nfunc TestPrivate(t *testing.T) {}\n"
)

func TestAnOlderIgnoredTestLeavesTheRecordedRoundAlone(t *testing.T) {
	for name, private := range map[string]string{"cannot be built": brokenPrivate, "passes": passingPrivate} {
		t.Run(name, func(t *testing.T) {
			without, wantCode := recordSuite(t, privateRepo(t, "", redTest), "")
			out, code := recordSuite(t, privateRepo(t, private, redTest), "")
			if code != wantCode || code != 0 || out != ignoredLine+without {
				t.Fatalf("record with an ignored test: %d %q, want %d %q", code, out, wantCode, ignoredLine+without)
			}
		})
	}
}

func TestAnOnlyIgnoredNewTestIsNotAWitnessForRedcheckOrRecord(t *testing.T) {
	d := privateRepo(t, strings.Replace(redTest, "TestPromise", "TestPrivate", 1), "")
	put(t, d, "value.go", "package sample\nfunc Value() int { return 1 }\n")
	out, code := recordSuite(t, d, "")
	if code != 1 || strings.Contains(out, " recorded F") || strings.Contains(out, "could not collect") || !strings.Contains(out, "old_test.go") {
		t.Fatalf("record: %d %q", code, out)
	}
	rep, err := bench.RedCheckAt(d, "", "HEAD~1", wait)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Red) != 0 || len(rep.TestFiles) != 0 {
		t.Fatalf("redcheck disagrees with record: %+v", rep)
	}
}

// A helper file is ordinary Go, so the round that carries one is complete.
func TestAGoHelperFileLeavesTheRecordedRoundComplete(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	put(t, d, "export_test.go", "package sample\n\nvar Exported = Value\n")
	out, code := recordSuite(t, d, "")
	if code != 0 || out != "F1 recorded value_test.go example.invalid/sample.TestPromise\n" {
		t.Fatalf("record: %d %q", code, out)
	}
}

// A name built at run time cannot be placed in a file, and an ignored test must not refuse the round for it.
func TestAnIgnoredTestWithARuntimeNameNeverRefusesTheRound(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	d := repo(t)
	put(t, d, "package.json", "{\"type\":\"module\"}\n")
	put(t, d, ".gitignore", "priv.test.mjs\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "node")
	put(t, d, "priv.test.mjs", "import {test} from 'node:test'; for (const n of [1]) test('case'+n, () => { throw new Error() })\n")
	put(t, d, "a.test.mjs", "import {test} from 'node:test'; test('ok', () => {})\n")
	out, code := recordSuite(t, d, "node --test")
	if code != 1 || !strings.Contains(out, "ignored by git, left out of this round: priv.test.mjs\n") || strings.Contains(out, "cannot judge") {
		t.Fatalf("record: %d %q", code, out)
	}
	if ok, err := findings.HasRound(d); err != nil || !ok {
		t.Fatalf("no round recorded: %v %v", ok, err)
	}
}

// The ignored file only holds a helper, so the tracked test's witness is recorded as it would be without it.
func TestAWitnessThatNeedsAnIgnoredHelperIsRecorded(t *testing.T) {
	d := repo(t)
	bin := t.TempDir()
	put(t, bin, "cargo", "#!/bin/sh\n[ -f tests/a.rs ] || exit 0\nif [ ! -f tests/priv_util.rs ]; then echo 'error[E0583]: file not found for module'; exit 101; fi\nprintf '     Running tests/a.rs (target/debug/deps/a-1)\\nrunning 1 test\\ntest a_t ... FAILED\\n'\nexit 101\n")
	command(t, bin, "chmod", "+x", "cargo")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	put(t, d, "Cargo.toml", "[package]\n")
	put(t, d, ".gitignore", "tests/priv_util.rs\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "cargo")
	put(t, d, "tests/priv_util.rs", "pub fn h() -> i32 { 1 }\n")
	put(t, d, "tests/a.rs", "mod priv_util;\n#[test]\nfn a_t() {}\n")
	out, code := recordSuite(t, d, "cargo test")
	if code != 0 || !strings.Contains(out, "recorded tests/a.rs a_t") {
		t.Fatalf("record: %d %q", code, out)
	}
}

// Names are compared decoded and whole: an ignored test keeps its own name, whatever characters it holds.
func TestAnIgnoredNodeTestNeverRefusesTheRoundWhateverItsName(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	for label, c := range map[string]struct{ tracked, private string }{
		"quote":  {"ok", `'returns "x" twice'`},
		"dollar": {"ok", `'costs $5'`},
		"escape": {"ok", `'it\'s here'`},
		"suffix": {"input", `'rejects bad input'`},
	} {
		for _, suite := range []string{"", "node --test"} {
			t.Run(label+" "+suite, func(t *testing.T) {
				d := repo(t)
				put(t, d, "package.json", "{\"type\":\"module\"}\n")
				put(t, d, ".gitignore", "priv.test.mjs\n")
				command(t, d, "git", "add", ".")
				command(t, d, "git", "commit", "-qm", "node")
				put(t, d, "a.test.mjs", "import {test} from 'node:test'; test('"+c.tracked+"', () => {})\n")
				put(t, d, "priv.test.mjs", "import {test} from 'node:test'; test("+c.private+", () => { throw new Error() })\n")
				out, code := recordSuite(t, d, suite)
				if code != 1 || strings.Contains(out, "cannot judge") || !strings.Contains(out, "priv.test.mjs") {
					t.Fatalf("record: %d %q", code, out)
				}
				rep, err := bench.RedCheckAt(d, suite, "HEAD~1", wait)
				if err != nil || len(rep.Red) != 0 {
					t.Fatalf("redcheck red = %v, %v", rep.Red, err)
				}
			})
		}
	}
}

// pytest names a file outside its rootdir by the rootdir; when another file could be its owner, none is chosen.
func TestAnOutcomeWithAnUncertainPythonFileIsNotRecorded(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	d := repo(t)
	site := t.TempDir()
	put(t, site, "pytest.py", `import os, sys
if os.path.exists("test_a.py"):
    print("FAILED sub::test_x")
    print("PASSED sub/test_s.py::test_s")
    sys.exit(1)
sys.exit(5)
`)
	t.Setenv("PYTHONPATH", site)
	t.Setenv("PYTHONDONTWRITEBYTECODE", "1")
	put(t, d, "sub/pytest.ini", "[pytest]\n")
	put(t, d, "cases.py", "def test_x():\n    assert False\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "python")
	put(t, d, "test_a.py", "from cases import test_x\n")
	put(t, d, "test_b.py", "def test_x():\n    pass\n")
	put(t, d, "sub/test_s.py", "def test_s():\n    pass\n")
	out, code := recordSuite(t, d, "")
	if code != 2 || strings.Contains(out, "test_b.py::test_x") {
		t.Fatalf("record: %d %q", code, out)
	}
}
