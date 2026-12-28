package bench

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// B inverted: main's path rule plus directory-recognised tests, minus the short list of files certainly not
// tests (documents/data, fixture trees, pytest-disabled Python helpers, non-test-like shell scripts, Rust
// tests/**/mod.rs). JS/TS helpers under a test directory stay tests as they do on main.
func TestIsTestFileInvertedRule(t *testing.T) {
	table := []struct {
		path string
		want bool
	}{
		{"test/sum.js", true},
		{"tests/login.mjs", true},
		{"src/__tests__/sum.js", true},
		{"src/__tests__/Button.tsx", true},
		{"tests/integration.rs", true},
		{"src/test/java/FooTest.java", true},
		{"tests/UserTest.php", true},
		{"spec/user_spec.rb", true},
		{"src/a.spec.ts", true},
		{"tests/test_a.py", true},
		{"tests/a_test.py", true},
		{"tests/helpers.py", false},
		{"tests/conftest.py", false},
		{"tests/README.md", false},
		{"tests/fixtures/data.py", false},
		{"tests/fixtures/run.sh", false},
		{"bench/cases/k01-theme-pack/fixture/test/themes.test.js", false},
		{"bench/cases/a/fixture/store_test.go", false},
		{"src/fixture.test.js", true},
		{"tests/fixture_loader.test.js", true},
		{"pkg/a_test.go", true},
		{"tests/common/mod.rs", false},
		{"tests/run.sh", false},
		{"tests/test-run.sh", true},
		{"scripts/test-db.sh", true},
		{"scripts/suite.bats", true},
		{"tests/data.json", false},
		{"tests/snapshot.png", false},
	}
	for _, tc := range table {
		if got := isTestFile(tc.path); got != tc.want {
			t.Errorf("isTestFile(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

// A repository that configures python_files keeps its directory-named Python tests.
func TestIsTestFileHonoursPytestPythonFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pytest.ini"), []byte("[pytest]\npython_files = check_*.py\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if isTestFileIn(root, "tests/check_api.py") != true {
		t.Fatal("tests/check_api.py should be a test with python_files = check_*.py")
	}
	if isTestFileIn(root, "tests/helpers.py") != false {
		t.Fatal("tests/helpers.py should stay a helper")
	}
	// A setting we cannot parse keeps the directory-named Python file as a test rather than dropping one.
	root2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(root2, "pyproject.toml"), []byte("[tool.pytest.ini_options]\npython_files =\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if isTestFileIn(root2, "tests/helpers.py") != true {
		t.Fatal("an unparsed python_files setting should keep the Python file as a test")
	}
}

// A directory-recognised node:test file outside any test directory (test/sum.js) is judged and its failure named.
func TestRedCheckJudgesDirectoryNamedNodeTest(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	dir := redCheckRepo(t)
	writeFile(t, dir, "test/sum.js", "const { test } = require('node:test');\nconst assert = require('node:assert');\n\ntest('two', () => { assert.equal(1, 2); });\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v", err)
	}
	if want := []string{"test/sum.js"}; !reflect.DeepEqual(rep.TestFiles, want) {
		t.Fatalf("test_files = %v, want %v", rep.TestFiles, want)
	}
	if want := []string{"two"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v (uncollected=%+v)", rep.Red, want, rep.Uncollected)
	}
}
