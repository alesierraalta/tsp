package findings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The registry records each runner's own test id; a plan writes the file and then the bare name.
func TestFollowPlanReadsEachRunnersTestName(t *testing.T) {
	for _, tc := range []struct{ file, recorded, pin string }{
		{"pkg/a_test.go", "example.com/m/pkg.TestX/case_one", "pkg/a_test.go :: TestX/case_one"},
		{"tests/test_a.py", "tests/test_a.py::test_x", "tests/test_a.py :: test_x"},
		{"tests/test_a.py", "tests/test_a.py::TestC::test_x", "tests/test_a.py::TestC::test_x"},
		{"tests/a.test.js", "keeps a, b and c.d", "tests/a.test.js :: keeps a, b and c.d"},
	} {
		t.Run(tc.pin, func(t *testing.T) {
			top := t.TempDir()
			head := "## Findings\n\n| Id | Pinning test | Status |\n| --- | --- | --- |\n| F1 | " + tc.pin
			path := filepath.Join(top, "docs", "testing", "test-plan.md")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(head+" | open |\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			notes, _ := followPlan(top, []Finding{{File: tc.file, Test: tc.recorded, Status: "fixed"}})

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != head+" | fixed |\n" || strings.Join(notes, "\n") != "plan updated: docs/testing/test-plan.md F1 fixed" {
				t.Fatalf("plan:\n%s\nnotes: %s", got, strings.Join(notes, "\n"))
			}
		})
	}
}
