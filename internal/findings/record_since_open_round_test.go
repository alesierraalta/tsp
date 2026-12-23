package findings_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// A --since that is not the open round's base is refused before any suite runs, naming that base.
func TestRecordSinceMustBeTheOpenRoundsBase(t *testing.T) {
	d := repo(t)
	earlier := head(t, d)
	put(t, d, "other.go", "package sample\nfunc Other() int { return 2 }\n")
	roundBase := commitAll(t, d, "before the round")
	markerTest := "package sample\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\n// Keeps the promise.\nfunc TestPromise(t *testing.T) {\n\tif p := os.Getenv(\"TSP_SUITE_MARKER\"); p != \"\" {\n\t\tif err := os.WriteFile(p, []byte(\"ran\"), 0o600); err != nil {\n\t\t\tt.Fatal(err)\n\t\t}\n\t}\n\tif Value() != 1 {\n\t\tt.Fatal(\"broken\")\n\t}\n}\n"
	put(t, d, "value_test.go", markerTest)
	commitAll(t, d, "round one")
	record(t, d)
	if got := storedLoop(t).Rounds[0].Base; got != roundBase {
		t.Fatalf("open round base = %s, want %s", got, roundBase)
	}
	before, err := os.ReadFile(registryFile(t))
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "suite-ran")
	t.Setenv("TSP_SUITE_MARKER", marker)
	out, code := findings.Record(d, "go test -count=1 .", earlier, wait)
	want := "tsp findings: --since " + earlier + " is not the base of the open TSP round " + roundBase + ": record without --since\n"
	if code != 2 || out != want {
		t.Fatalf("record --since exit=%d: %q want %q", code, out, want)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the suite ran before --since was refused: marker stat err=%v", err)
	}
	assertRegistryUnchanged(t, before)
}

// A --since naming the pending commit of the open round is still recorded as that round's base.
func TestRecordSinceMatchingTheOpenRoundsPendingBaseIsRecorded(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitAll(t, d, "round one")
	record(t, d)
	put(t, d, "value.go", fixedValue)
	fix := commitAll(t, d, "fix the promise")
	if a := next(t, d, 1); a.Next != "tsp" || a.Round != 2 {
		t.Fatalf("round two: %+v", a)
	}
	if got := storedLoop(t).Pending; got != fix {
		t.Fatalf("pending base = %s, want %s", got, fix)
	}
	put(t, d, "second_test.go", "package sample\n\nimport \"testing\"\n\nfunc TestSecondPromise(t *testing.T) { if Value() != 2 { t.Fatal(\"broken\") } }\n")
	commitAll(t, d, "round two")
	out, code := findings.Record(d, "go test -count=1 .", fix, wait)
	if code != 0 || !strings.Contains(out, "F2 recorded second_test.go example.invalid/sample.TestSecondPromise") {
		t.Fatalf("record --since pending base exit=%d: %q", code, out)
	}
	rounds := storedLoop(t).Rounds
	if len(rounds) != 2 || rounds[1].Base != fix {
		t.Fatalf("rounds after --since pending base: %+v", rounds)
	}
}

// A loop that really changed while the round was judged keeps the old refusal.
func TestRecordReportsALoopThatMovedWhileJudged(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitAll(t, d, "round one")
	record(t, d)
	put(t, d, "value.go", fixedValue)
	fix := commitAll(t, d, "fix the promise")
	if a := next(t, d, 1); a.Next != "tsp" || a.Round != 2 {
		t.Fatalf("round two: %+v", a)
	}
	if got := storedLoop(t).Pending; got != fix {
		t.Fatalf("pending base = %s, want %s", got, fix)
	}
	put(t, d, "README.md", "# moved\n")
	tip := commitAll(t, d, "documentation after the fix")
	t.Cleanup(func() { findings.SetJudgedCommitHook(nil) })
	findings.SetJudgedCommitHook(func(top string) {
		findings.SetJudgedCommitHook(nil)
		if a, code := findings.Next(top, wait); code != 1 || a.Next != "tsp" || a.Scope == nil || a.Scope.Base != tip {
			t.Errorf("next while judged exit=%d: %+v", code, a)
		}
	})
	out, code := findings.Record(d, "go test -count=1 .", fix, wait)
	want := "tsp findings: the TSP loop moved while this round was judged: record it again\n"
	if code != 2 || out != want {
		t.Fatalf("record while the loop moved exit=%d: %q want %q", code, out, want)
	}
}
