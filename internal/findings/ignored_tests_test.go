package findings_test

import (
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/bench"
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
