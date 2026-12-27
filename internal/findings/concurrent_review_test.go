package findings_test

import (
	"net"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// gatedTest is redTest whose suite, while a gate is listening, waits until the gate hangs up.
const gatedTest = `package sample
import (
	"io"
	"net"
	"os"
	"testing"
)
// Keeps the promise.
func TestPromise(t *testing.T) {
	if c, err := net.Dial("tcp", os.Getenv("TSP_TEST_GATE")); err == nil {
		_, _ = io.ReadAll(c)
	}
	if Value() != 1 {
		t.Fatal("broken")
	}
}
`

// meanwhile runs do while the next run's suite is held at the gate; the returned func requires that it happened.
func meanwhile(t *testing.T, do func()) func() {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("TSP_TEST_GATE", l.Addr().String())
	done := make(chan bool, 1)
	go func() {
		c, e := l.Accept()
		if e != nil {
			done <- false
			return
		}
		_ = l.Close() // suites that do runs itself pass straight through
		do()
		_ = c.Close()
		done <- true
	}()
	return func() {
		t.Helper()
		_ = l.Close()
		if !<-done {
			t.Fatal("the suite never reached the gate")
		}
	}
}

func verdictMeanwhile(t *testing.T, d, decision string) func() {
	return meanwhile(t, func() {
		if out, code := findings.SetVerdict(d, "F1", decision, "given meanwhile"); code != 0 {
			t.Errorf("verdict: %d %q", code, out)
		}
	})
}

const findingChanged = "a finding changed while it was judged: run it again"

// A computed result that cannot be saved is not reported either: the answer would contradict the registry.
func TestNextRefusesWhenAFindingChangedWhileItJudged(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", gatedTest)
	record(t, d)
	put(t, d, "value.go", fixedValue)
	commitPending(t, d)
	happened := verdictMeanwhile(t, d, "wontfix")
	a, code := findings.Next(d, wait)
	happened()
	if code != 2 || a.Next != "error" || a.Reason != findingChanged {
		t.Fatalf("answer: %d %+v", code, a)
	}
	if a := next(t, d, 1); a.Next != "tsp" {
		t.Fatalf("asking again: %+v", a)
	}
}

func TestCheckRefusesAndKeepsAVerdictGivenWhileItJudged(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", gatedTest)
	record(t, d)
	happened := verdictMeanwhile(t, d, "wontfix")
	out, code := findings.Check(d, wait)
	happened()
	if want := "tsp findings: " + findingChanged + "\n"; code != 2 || out != want {
		t.Fatalf("check: %d %q want %q", code, out, want)
	}
	note := "kept failing by the user's wontfix: F1 value_test.go example.invalid/sample.TestPromise — given meanwhile"
	if a := next(t, d, 0); !hasNote(a, note) {
		t.Fatalf("the verdict was lost: %+v", a)
	}
}

// A record made meanwhile that adds a finding and touches none under review does not refuse the run.
func TestCheckAnswersWhenAnotherFindingIsRecordedWhileItJudged(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", gatedTest)
	record(t, d)
	put(t, d, "other/other_test.go", "package other\nimport \"testing\"\n// Keeps another promise.\nfunc TestOther(t *testing.T) { t.Fatal(\"broken\") }\n")
	commitPending(t, d)
	happened := meanwhile(t, func() {
		if out, code := findings.Record(d, "go test -count=1 ./other", "", wait); code != 0 {
			t.Errorf("record: %d %q", code, out)
		}
	})
	out, code := findings.Check(d, wait)
	happened()
	want := "review 1 on topic: 0 fixed, 0 open, 1 new, 0 regressed\nF1 open value_test.go example.invalid/sample.TestPromise — Keeps the promise.\n"
	if code != 1 || out != want {
		t.Fatalf("check: %d %q want %q", code, out, want)
	}
}
