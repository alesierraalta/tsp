package findings_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/findings"
)

const (
	narrowSuite = "go test -run ^TestPromise$ ."
	wideSuite   = "go test ./..."
	// cap for next: enough to build and run the narrow suite, never enough for the slow test.
	short = 20 * time.Second
)

// slowTest hangs only once SLOW is set, so both suites finish while the round is recorded.
const slowTest = "package sample\nimport (\"os\"; \"testing\"; \"time\")\nfunc TestSlow(t *testing.T) { if os.Getenv(\"SLOW\") != \"\" { time.Sleep(time.Minute) } }\n"

func recordWith(t *testing.T, d, suite string) {
	t.Helper()
	if out, code := recordSuite(t, d, suite); code != 0 {
		t.Fatalf("record %q exit=%d: %q", suite, code, out)
	}
}

func nextShort(t *testing.T, d string) findings.Answer {
	t.Helper()
	commitPending(t, d)
	a, _ := findings.Next(d, short)
	return a
}

func itemIDs(a findings.Answer) []string {
	ids := []string{}
	for _, it := range a.Items {
		if it.ID == "" {
			ids = append(ids, it.Status)
		} else {
			ids = append(ids, it.ID+" "+it.Status)
		}
	}
	return ids
}

func settledNote(a findings.Answer, id string) string {
	for _, n := range a.Notes {
		if strings.Contains(n, id+" ") && strings.Contains(n, "settled by") {
			return n
		}
	}
	return ""
}

func twoSuiteRepo(t *testing.T) string {
	t.Helper()
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	put(t, d, "z_test.go", slowTest)
	recordWith(t, d, narrowSuite)
	recordWith(t, d, wideSuite)
	return d
}

func TestAWitnessSettledByOneSuiteDoesNotWaitForASuiteThatTimedOut(t *testing.T) {
	d := twoSuiteRepo(t)
	put(t, d, "value.go", fixedValue)
	t.Setenv("SLOW", "1")
	a := nextShort(t, d)
	if a.Next != findings.NextTSP || len(a.Items) != 0 {
		t.Fatalf("answer: %s %v", a.Next, itemIDs(a))
	}
	note := settledNote(a, "F2")
	if !strings.Contains(note, "settled by F1") || !strings.Contains(note, "timed out") || strings.Contains(note, "\n") {
		t.Fatalf("note: %q in %q", note, a.Notes)
	}
}

func TestARejectedWitnessSettlesItsTwinFromTheSuiteThatTimedOut(t *testing.T) {
	d := twoSuiteRepo(t)
	if out, code := findings.SetVerdict(d, "F1", "rejected", "not promised"); code != 0 {
		t.Fatalf("verdict exit=%d: %q", code, out)
	}
	t.Setenv("SLOW", "1")
	a := nextShort(t, d)
	// F1 still owes its test's removal; only the twin stops counting.
	if !slices.Equal(itemIDs(a), []string{"F1 rejected"}) || !strings.Contains(settledNote(a, "F2"), "settled by F1") {
		t.Fatalf("items %v notes %q", itemIDs(a), a.Notes)
	}
}

func TestADisagreeingSuiteStillHoldsTheLoop(t *testing.T) {
	// The wide suite alone runs the test that breaks the value, so the two suites really differ.
	const polluter = "package sample\nimport (\"os\"; \"testing\")\nfunc TestPollutes(t *testing.T) { polluted = os.Getenv(\"POLLUTE\") != \"\" }\n"
	const value = "package sample\nvar polluted bool\nfunc Value() int { if polluted { return 0 }; return 1 }\n"
	for _, c := range []struct{ name, slow, status string }{
		{"the other suite fails", "", "open"},
		{"the other suite fails and then times out", "1", "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := repo(t)
			// The base commit needs the variable, since record judges the new tests against it.
			put(t, d, "value.go", "package sample\nvar polluted bool\nfunc Value() int { return 0 }\n")
			commitAll(t, d, "base value")
			put(t, d, "a_test.go", polluter)
			put(t, d, "value_test.go", redTest)
			put(t, d, "z_test.go", slowTest)
			recordWith(t, d, narrowSuite)
			recordWith(t, d, wideSuite)
			put(t, d, "value.go", value)
			t.Setenv("POLLUTE", "1")
			t.Setenv("SLOW", c.slow)
			a := nextShort(t, d)
			if !slices.Contains(itemIDs(a), "F2 "+c.status) || settledNote(a, "F2") != "" {
				t.Fatalf("items %v notes %q", itemIDs(a), a.Notes)
			}
		})
	}
}

func TestAnotherTestIsNotSettledByTheWitness(t *testing.T) {
	d := repo(t)
	const other = "func TestOther(t *testing.T) { if Value() != 1 { t.Fatal(\"other\") } }\n"
	put(t, d, "value_test.go", redTest+other)
	put(t, d, "z_test.go", slowTest)
	recordWith(t, d, narrowSuite)
	recordWith(t, d, wideSuite)
	put(t, d, "value.go", fixedValue)
	t.Setenv("SLOW", "1")
	a := nextShort(t, d)
	// F2 is TestOther, which no other suite judged; F3 is the witness's twin.
	if a.Next != findings.NextFix || !slices.Equal(itemIDs(a), []string{"F2 unknown", "suite"}) || settledNote(a, "F3") == "" {
		t.Fatalf("items %v notes %q", itemIDs(a), a.Notes)
	}
}

func TestAnotherBodyOrFileIsNotSettledByTheWitness(t *testing.T) {
	subTest := strings.Replace(redTest, "package sample", "package sub", 1)
	for _, c := range []struct{ name, file, first, second string }{
		{"another body", "value_test.go", redTest, strings.Replace(redTest, "broken", "still broken", 1)},
		{"another file", "sub/value_test.go", subTest, redTest},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "sub/value.go", "package sub\nfunc Value() int { return 0 }\n")
			commitAll(t, d, "base sub")
			put(t, d, c.file, c.first)
			put(t, d, "z_test.go", slowTest)
			recordWith(t, d, wideSuite)
			put(t, d, "value_test.go", c.second)
			recordWith(t, d, narrowSuite)
			put(t, d, "value.go", fixedValue)
			t.Setenv("SLOW", "1")
			a := nextShort(t, d)
			if !slices.Contains(itemIDs(a), "F1 unknown") || !slices.Contains(itemIDs(a), "suite") || settledNote(a, "F1") != "" {
				t.Fatalf("items %v notes %q", itemIDs(a), a.Notes)
			}
		})
	}
}
