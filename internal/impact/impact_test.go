package impact

import (
	"os/exec"
	"strings"
	"testing"
)

// A git grep that fails (exit 2 and above) is no answer about callers: the report carries the error and exits 2, never
// the "every dependant checked" an empty list would read as. Exit 1 is git grep's "no match".
func TestTextSearchFailureIsNeverAnAllClear(t *testing.T) {
	fail := func(code string) func(args ...string) (string, error) {
		return func(args ...string) (string, error) {
			cmd := exec.Command("false")
			if code == "2" {
				cmd = exec.Command("sh", "-c", "exit 2")
			}
			out, err := cmd.Output()
			return string(out), err
		}
	}
	changed := []Symbol{{Name: "parseAmount", File: "src/price.js", Line: 1}}
	r := Build(t.TempDir(), changed, map[string]bool{}, Deps{Git: fail("2")})
	if Exit(r) != 2 || len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "parseAmount") {
		t.Fatalf("a failed search: exit %d, errors %v; want 2 naming the symbol", Exit(r), r.Errors)
	}
	r = Build(t.TempDir(), changed, map[string]bool{}, Deps{Git: fail("1")})
	if Exit(r) != 0 || len(r.Errors) != 0 {
		t.Fatalf("no match: exit %d, errors %v; want 0 and no error", Exit(r), r.Errors)
	}
}
