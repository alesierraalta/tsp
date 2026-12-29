package findings_test

import (
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// "covered" says when no witness backs it, and names the tests git ignores (#864).
func TestCoverageSaysWhenNoWitnessBacksTheRound(t *testing.T) {
	red := strings.Replace(redTest, "TestPromise", "TestPrivate", 1)
	const none = "against main; no witness backs it"
	for _, tc := range []struct {
		name, private, tracked string
		want                   []string
		unwanted               string
	}{
		{name: "only new test ignored and failing", private: red, want: []string{none, `ignored by git, so never a witness: "old_test.go"`}},
		{name: "only new test ignored and passing", private: passingPrivate, want: []string{none, `ignored by git, so never a witness: "old_test.go"`}},
		{name: "no new test", want: []string{none}, unwanted: "ignored by git"},
		{name: "witnessed", tracked: redTest, want: []string{"against main\n"}, unwanted: "no witness"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := privateRepo(t, tc.private, tc.tracked)
			command(t, d, "git", "branch", "main")
			put(t, d, "value.go", "package sample\nfunc Value() int { return 1 }\n")
			commitPending(t, d)
			recorded, _ := findings.Record(d, "", "", wait)
			ans, code := findings.Coverage(d, "")
			out := ans.Text()
			if code != findings.ExitCovered {
				t.Fatalf("coverage = %d %q after record %q", code, out, recorded)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Fatalf("coverage = %q, want %q (record %q)", out, want, recorded)
				}
			}
			if tc.unwanted != "" && strings.Contains(out, tc.unwanted) {
				t.Fatalf("coverage = %q, want no %q", out, tc.unwanted)
			}
		})
	}
}
