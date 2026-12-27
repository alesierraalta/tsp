package testlocale

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestAgentsGuideListsEveryPackage(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z]+)` \\|").FindAllStringSubmatch(string(raw), -1) {
		listed[m[1]] = true
	}
	entries, err := os.ReadDir(filepath.Join(root, "internal"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() && !listed[e.Name()] {
			t.Errorf("AGENTS.md does not list internal/%s: add a row that says what it answers", e.Name())
		}
		delete(listed, e.Name())
	}
	for name := range listed {
		t.Errorf("AGENTS.md lists internal/%s, which does not exist", name)
	}
}
