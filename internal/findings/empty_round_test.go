package findings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A round whose suite matched no test covers nothing, until a suite of it runs one (#907).
func TestCoverageRefusesARoundThatRanNoTest(t *testing.T) {
	const none, all = "go test ./ -run '^()$'", "go test ./"
	for _, c := range []struct {
		name     string
		hasTests bool
		suites   []string
		want     string
	}{
		{"pattern that matches nothing", true, []string{none}, CoverageUnknown},
		{"then a suite that runs one", true, []string{none, all}, CoverageCovered},
		{"suite that runs one", true, []string{all}, CoverageCovered},
		{"repository without tests", false, []string{all}, CoverageCovered},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := failRepo(t, `{"gate":"always"}`)
			if c.hasTests {
				failGit(t, d, "switch", "-q", "main")
				failWrite(t, filepath.Join(d, "a_test.go"), "package fail\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tif A() < 1 {\n\t\tt.Fatal()\n\t}\n}\n")
				failGit(t, d, "add", "-A")
				failGit(t, d, "commit", "-qm", "test")
				failGit(t, d, "switch", "-q", "feat")
				failGit(t, d, "rebase", "-q", "main")
			}
			for _, suite := range c.suites {
				if out, code := Record(d, suite, "main", time.Minute); !strings.Contains(out, "The round is saved") {
					t.Fatalf("record = (%q, %d)", out, code)
				}
				Next(d, time.Minute)
			}
			ans, _ := Coverage(d, "main")
			if ans.State != c.want {
				t.Fatalf("coverage = %+v, want %s", ans, c.want)
			}
			if c.want != CoverageUnknown {
				return
			}
			if !strings.Contains(ans.Reason, none) {
				t.Errorf("the reason does not name the suite: %q", ans.Reason)
			}
			failGit(t, d, "remote", "add", "origin", filepath.Join(os.TempDir(), "none.git"))
			failGit(t, d, "update-ref", "refs/remotes/origin/main", "main")
			t.Chdir(d)
			if out, code := PushGuard([]string{"push", "origin", "feat"}); code != ExitPushBlock {
				t.Errorf("push guard = (%q, %d), want a block", out, code)
			}
			failGit(t, d, "switch", "-q", "-c", "child")
			if ans, _ := Coverage(d, "main"); ans.State == CoverageCovered {
				t.Errorf("a child branch is covered by its parent's empty round: %+v", ans)
			}
		})
	}
}
