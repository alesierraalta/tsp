package plan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFollowKeepsAnEditMadeWhileItWasDeciding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.md")
	head := "## Findings\n\n| Id | Pinning test | Status |\n| --- | --- | --- |\n"
	if err := os.WriteFile(path, []byte(head+"| F1 | a_test.go :: TestA | open |\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	edited := head + "| F1 | a_test.go :: TestA | open |\n| F2 | - | open |\n"
	beforeFollowWrite = func() {
		if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { beforeFollowWrite = nil })

	_, left := Follow(path, []Proven{{File: "a_test.go", Test: "TestA", Status: "fixed"}})

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != edited || len(left) != 1 || left[0] != (Unfollowed{ID: "F1", Status: "fixed"}) {
		t.Fatalf("plan:\n%s\nleft: %v", got, left)
	}
}
