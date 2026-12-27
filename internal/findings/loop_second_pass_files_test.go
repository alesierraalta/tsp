package findings_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

const planRow = "# Plan\n\n## Findings\n\n| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |\n" +
	"| --- | --- | --- | --- | --- | --- | --- |\n| F1 | value.go:2 returns 0 | high | yes | - | value_test.go :: TestPromise | open |\n"

// secondPassFiles returns the source files the second-pass message lists, in its order, and the message.
func secondPassFiles(t *testing.T, d string) ([]string, string) {
	t.Helper()
	a := next(t, d, 1)
	if a.Next != findings.NextTSP || a.Round != 2 {
		t.Fatalf("answer = %+v, want the second pass", a)
	}
	_, list, _ := strings.Cut(a.Message, "No finding names these source files yet.")
	var files []string
	for _, line := range strings.Split(list, "\n") {
		if f, ok := strings.CutPrefix(line, "- "); ok {
			files = append(files, f)
		}
	}
	return files, a.Message
}

func wantFiles(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

func TestSecondPassNamesTheSourcesWithoutAFindingLargestFirst(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "small.go", "package sample\n")
	put(t, d, "myvalue.go", "package sample\n\n// A longer file.\nconst longer = 1\n")
	put(t, d, "README.md", "Value returns 1.\n")
	put(t, d, "docs/testing/test-plan.md", planRow)
	put(t, d, "value_test.go", redTest)
	record(t, d)

	files, message := secondPassFiles(t, d)
	wantFiles(t, files, "myvalue.go", "small.go")
	if !strings.Contains(message, "copy the sentence of the contract it breaks") {
		t.Fatalf("the message does not ask for the broken promise:\n%s", message)
	}
}

func TestSecondPassNamesOnlyTheFilesOfTheBranchChange(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "untouched.go", "package sample\n")
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", "before the branch")
	command(t, d, "git", "branch", "main")
	put(t, d, "changed.go", "package sample\n")
	put(t, d, "value_test.go", redTest)
	record(t, d)

	files, _ := secondPassFiles(t, d)
	wantFiles(t, files, "changed.go")
}

func TestSecondPassListsAtMostFortyFilesAndCountsTheRest(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	for i := range 41 {
		put(t, d, fmt.Sprintf("f%02d.go", i), "package sample\n")
	}
	put(t, d, "value_test.go", redTest)
	record(t, d)

	files, message := secondPassFiles(t, d)
	if len(files) != 40 || !strings.Contains(message, "(and 2 smaller ones)") {
		t.Fatalf("listed %d files, want 40 and the other 2 counted:\n%s", len(files), message)
	}
}

func TestSecondPassAddsNoListWhenEveryFileHasAFinding(t *testing.T) {
	d := repo(t)
	enableSecondPass(t)
	put(t, d, "docs/testing/test-plan.md", planRow)
	put(t, d, "value_test.go", redTest)
	record(t, d)

	files, message := secondPassFiles(t, d)
	wantFiles(t, files)
	if strings.Contains(message, "No finding names") || strings.Contains(message, "copy the sentence") {
		t.Fatalf("the message introduces an empty list:\n%s", message)
	}
}
