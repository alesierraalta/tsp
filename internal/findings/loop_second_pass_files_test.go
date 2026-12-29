package findings_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/feature"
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

func bigGoFile(pkg, prefix string, lines int) string {
	var b strings.Builder
	b.WriteString("package " + pkg + "\n\n")
	for i := range lines {
		fmt.Fprintf(&b, "func %s%d() int { return %d }\n", prefix, i, i)
	}
	return b.String()
}

func TestSecondPassAutoTriggersOnLargeChangeWhenUnset(t *testing.T) {
	d := repo(t)
	command(t, d, "git", "branch", "main")
	put(t, d, "part_a.go", bigGoFile("sample", "a", 160))
	put(t, d, "part_b.go", bigGoFile("sample", "b", 160))
	put(t, d, "value_test.go", redTest)
	record(t, d)

	files, _ := secondPassFiles(t, d)
	wantFiles(t, files, "part_a.go", "part_b.go")
}

func TestSecondPassStaysOffOnSmallChangeWhenUnset(t *testing.T) {
	d := repo(t)
	command(t, d, "git", "branch", "main")
	put(t, d, "part_a.go", bigGoFile("sample", "a", 20))
	put(t, d, "part_b.go", bigGoFile("sample", "b", 20))
	put(t, d, "value_test.go", redTest)
	record(t, d)

	a := next(t, d, 1)
	if a.Next != findings.NextFix {
		t.Fatalf("answer = %+v, want fix (no automatic second pass on small change)", a)
	}
}

func TestSecondPassStaysOffOnLargeSingleFileChangeWhenUnset(t *testing.T) {
	d := repo(t)
	command(t, d, "git", "branch", "main")
	put(t, d, "only_one.go", bigGoFile("sample", "a", 320))
	put(t, d, "value_test.go", redTest)
	record(t, d)

	a := next(t, d, 1)
	if a.Next != findings.NextFix {
		t.Fatalf("answer = %+v, want fix (single-file large change stays in round 1)", a)
	}
}

func TestSecondPassExplicitDisableSuppressesLargeChange(t *testing.T) {
	d := repo(t)
	if _, err := feature.Set(feature.SecondPassID, false); err != nil {
		t.Fatalf("disable second-pass: %v", err)
	}
	command(t, d, "git", "branch", "main")
	put(t, d, "part_a.go", bigGoFile("sample", "a", 160))
	put(t, d, "part_b.go", bigGoFile("sample", "b", 160))
	put(t, d, "value_test.go", redTest)
	record(t, d)

	a := next(t, d, 1)
	if a.Next != findings.NextFix {
		t.Fatalf("answer = %+v, want fix when user explicitly disabled second-pass", a)
	}
}

func TestSecondPassAutoSkipsLargeChangeWhenAllChangedFilesHaveFindings(t *testing.T) {
	d := repo(t)
	command(t, d, "git", "branch", "main")
	put(t, d, "part_a.go", bigGoFile("sample", "a", 160))
	put(t, d, "part_b.go", bigGoFile("sample", "b", 160))
	planAll := "# Plan\n\n## Findings\n\n| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| F1 | part_a.go:3 and part_b.go:3 | high | yes | - | value_test.go :: TestPromise | open |\n"
	put(t, d, "docs/testing/test-plan.md", planAll)
	put(t, d, "value_test.go", redTest)
	record(t, d)

	a := next(t, d, 1)
	if a.Next != findings.NextFix {
		t.Fatalf("answer = %+v, want fix when every changed file already has a finding", a)
	}
}
