package findings_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

const (
	planFile    = "docs/testing/test-plan.md"
	openPlanRow = "## Findings\n\n| Id | Pinning test | Status |\n| --- | --- | --- |\n| F1 | value_test.go :: TestPromise | open |\n"
	nothingOwed = "nothing is owed"
)

// fixRoundOne fixes the open witness and asks for the round that attacks the fix.
func fixRoundOne(t *testing.T) string {
	t.Helper()
	d := openRoundOne(t)
	put(t, d, "value.go", fixedValue)
	commitAll(t, d, "fix the promise")
	next(t, d, 1)
	return d
}

func converge(t *testing.T, d string) findings.Answer {
	t.Helper()
	recordSuite(t, d, "")
	return next(t, d, 0)
}

func TestNextSaysWhichPlanRowsItMoved(t *testing.T) {
	d := openRoundOne(t)
	put(t, d, "value.go", fixedValue)
	commitAll(t, d, "fix the promise")
	put(t, d, planFile, openPlanRow)

	a, _ := findings.Next(d, wait)
	want := "plan updated: " + planFile + " F1 fixed"
	if !slices.Contains(a.Notes, want) || !strings.Contains(a.Message, "\n"+want) {
		t.Fatalf("no plan line %q: %+v", want, a)
	}
	if b, _ := findings.Next(d, wait); strings.Contains(b.Message, "plan updated") {
		t.Fatalf("nothing changed in this call: %q", b.Message)
	}
}

func TestADryRoundOverAFixSaysTheTestsFoundNoDefect(t *testing.T) {
	d := fixRoundOne(t)
	put(t, d, "more_test.go", passingTest)
	out, code := recordSuite(t, d, "")
	want := regexp.MustCompile("^no defect witnesses recorded: the new tests found no defect in the fix \\(they pass on [0-9a-f]{7}\\)\\. The round is saved: run `tsp findings next`\n$")
	if code != 1 || !want.MatchString(out) {
		t.Fatalf("exit=%d: %q", code, out)
	}
}

func TestADryRoundThatProvesLessKeepsTheFacts(t *testing.T) {
	t.Run("first round", func(t *testing.T) {
		d := repo(t)
		put(t, d, "value.go", fixedValue)
		commitAll(t, d, "right from the start")
		put(t, d, "more_test.go", passingTest)
		if out, code := recordSuite(t, d, ""); code != 1 || !savedWithoutWitness(out) {
			t.Fatalf("exit=%d: %q", code, out)
		}
	})
	t.Run("a new test was skipped", func(t *testing.T) {
		d := fixRoundOne(t)
		put(t, d, "more_test.go", passingTest)
		put(t, d, "skipped_test.go", "package sample\nimport \"testing\"\nfunc TestLater(t *testing.T) { t.Skip(\"later\") }\n")
		out, code := recordSuite(t, d, "")
		if code != 1 || !strings.Contains(out, "no judged test fails") || !strings.Contains(out, "not judged as red or green: skipped_test.go.") ||
			strings.Contains(out, "no new or changed test fails") || strings.Contains(out, "found no defect") {
			t.Fatalf("exit=%d: %q", code, out)
		}
	})
}

func TestAProjectWithoutArchitectureRulesGetsNoNoteAboutThem(t *testing.T) {
	a := converge(t, fixRoundOne(t))
	if strings.Contains(a.Message, "probe arch") {
		t.Fatalf("the project never asked for the check: %q", a.Message)
	}
}

func TestBrokenArchitectureRulesAreStillReported(t *testing.T) {
	d := repo(t)
	put(t, d, ".tsp-arch.json", "{not json")
	commitAll(t, d, "rules")
	put(t, d, "value_test.go", redTest)
	record(t, d)
	next(t, d, 1)
	put(t, d, "value.go", fixedValue)
	commitAll(t, d, "fix the promise")
	next(t, d, 1)
	a := converge(t, d)
	if !strings.Contains(a.Message, "not measured: probe arch") {
		t.Fatalf("unreadable rules went unreported: %q", a.Message)
	}
	if strings.Contains(a.Message, nothingOwed) {
		t.Fatalf("something was not measured: %q", a.Message)
	}
}

func TestAConvergedAnswerSaysNothingIsOwed(t *testing.T) {
	a := converge(t, fixRoundOne(t))
	if !slices.Contains(a.Notes, nothingOwed) || !strings.HasSuffix(a.Message, "\n"+nothingOwed) {
		t.Fatalf("answer: %+v", a)
	}
}

func TestAConvergedAnswerWithAStalePlanRowDoesNotSayNothingIsOwed(t *testing.T) {
	d := fixRoundOne(t)
	recordSuite(t, d, "")
	put(t, d, planFile, strings.Replace(openPlanRow, "| open |", "| open, see the ticket |", 1))
	a, code := findings.Next(d, wait)
	if code != 0 || !strings.Contains(a.Message, "is out of date") || strings.Contains(a.Message, nothingOwed) {
		t.Fatalf("exit=%d: %q", code, a.Message)
	}
}
