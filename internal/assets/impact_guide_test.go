package assets

import (
	"io/fs"
	"strings"
	"testing"
)

// The change-impact ordering points to how it runs with `tsp impact`, and the guide states what the report owes:
// dependants probed before the changed file runs out the budget, checked and unchecked named, and the fallback said.
func TestChangeImpactSaysHowItRuns(t *testing.T) {
	criteria, err := fs.ReadFile(Skills(), "test-strategy/references/verification-techniques.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(criteria)
	if i := strings.Index(section, "## Change-impact ordering"); i >= 0 {
		section = section[i:]
		if j := strings.Index(section[3:], "\n## "); j >= 0 {
			section = section[:j+3]
		}
	}
	if !strings.Contains(section, "`references/change-impact.md`") {
		t.Fatalf("the change-impact ordering does not point to how it runs:\n%s", section)
	}
	guide, err := fs.ReadFile(Skills(), "test-strategy/references/change-impact.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"tsp impact", "--base", "--checked", "unchanged", "CodeGraph", "text search", "unchecked"} {
		if !strings.Contains(string(guide), want) {
			t.Errorf("references/change-impact.md does not say %q", want)
		}
	}
}
