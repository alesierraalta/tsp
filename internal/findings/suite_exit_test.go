package findings_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// TestCheckDoesNotCallASuiteGreenWhenTestMainExitsNonZero reproduces a Go package whose tests all pass but whose
// TestMain exits 1. The finding must not settle green; it stays unknown with the suite exit as its cause.
func TestCheckDoesNotCallASuiteGreenWhenTestMainExitsNonZero(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", `package sample

import (
	"os"
	"testing"
)

// Keeps the promise.
func TestPromise(t *testing.T) {
	if Value() != 1 {
		t.Fatal("broken")
	}
}

func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 {
		code = 1
	}
	os.Exit(code)
}
`)
	commitPending(t, d)
	if out, code := findings.Record(d, "go test -count=1 .", "", wait); code != 0 || !strings.Contains(out, "F1 recorded") {
		t.Fatalf("record the witness: exit=%d %q", code, out)
	}
	put(t, d, "value.go", "package sample\nfunc Value() int { return 1 }\n")
	commitPending(t, d)
	out, code := findings.Check(d, wait)
	if code != 2 {
		t.Fatalf("suite exit 1 with every named test passing must not be green: exit=%d %q", code, out)
	}
	for _, want := range []string{"F1 unknown", "the suite exited 1 although every named test passed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("check output missing %q: %q", want, out)
		}
	}
}

// TestCheckDoesNotCallASuiteGreenOnPytestTeardownError reproduces pytest exiting 1 while every named test it
// printed passed, because a teardown raised. The finding must stay unknown with that cause.
func TestCheckDoesNotCallASuiteGreenOnPytestTeardownError(t *testing.T) {
	if py := os.Getenv("TSP_TEST_PYTEST_PYTHON"); py != "" {
		t.Setenv("PATH", filepath.Dir(py)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	if out, err := exec.Command("python3", "-m", "pytest", "--version").CombinedOutput(); err != nil {
		t.Skipf("pytest unavailable: %s", out)
	}
	d := repo(t)
	put(t, d, "value.py", "value = 0\n")
	commit(t, d, map[string]string{})
	put(t, d, "test_value.py", `import pytest
from value import value


@pytest.fixture
def broken_teardown():
    yield
    raise RuntimeError("teardown boom")


def test_value():
    assert value == 1


def test_teardown_error(broken_teardown):
    assert True
`)
	commitPending(t, d)
	if out, code := findings.Record(d, "python3 -m pytest test_value.py", "", wait); code != 0 || !strings.Contains(out, "F1 recorded") {
		t.Fatalf("record the witness: exit=%d %q", code, out)
	}
	put(t, d, "value.py", "value = 1\n")
	commitPending(t, d)
	out, code := findings.Check(d, wait)
	if code != 2 {
		t.Fatalf("suite exit 1 with every named test passing must not be green: exit=%d %q", code, out)
	}
	for _, want := range []string{"F1 unknown", "the suite exited 1 although every named test passed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("check output missing %q: %q", want, out)
		}
	}
}

// TestCheckKeepsPresentBehaviourWhenAnOutsideTestFails guards the legitimate case: the suite exits 1 because a
// test outside the recorded findings fails, while the finding's own test passes. The finding still settles fixed.
func TestCheckKeepsPresentBehaviourWhenAnOutsideTestFails(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitPending(t, d)
	if out, code := findings.Record(d, "", "", wait); code != 0 {
		t.Fatalf("record: exit=%d %q", code, out)
	}
	put(t, d, "value.go", "package sample\nfunc Value() int { return 1 }\n")
	put(t, d, "outside_test.go", "package sample\nimport \"testing\"\nfunc TestOutside(t *testing.T) { t.Fatal(\"outside failure\") }\n")
	commitPending(t, d)
	out, code := findings.Check(d, wait)
	if code != 0 || !strings.Contains(out, "F1 fixed") {
		t.Fatalf("an outside failing test must not turn the finding unknown: exit=%d %q", code, out)
	}
	if strings.Contains(out, "could not run") {
		t.Fatalf("an outside failing test is not a suite refusal: %q", out)
	}
}
