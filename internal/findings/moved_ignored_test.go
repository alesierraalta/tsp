package findings_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// An open finding is not dropped because its test moved into a git-ignored folder: only a witness recorded under an
// ignored path is pruned. Dropping it would let an uncommitted `mv` erase the debt; it stays and is named missing.
func TestCheckKeepsAFindingWhoseWitnessMovedIntoAnIgnoredFolder(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	record(t, d)
	put(t, d, ".gitignore", "scratch/\n")
	if err := os.Remove(filepath.Join(d, "value_test.go")); err != nil {
		t.Fatal(err)
	}
	put(t, d, "scratch/value_test.go", redTest)
	out, code := findings.Check(d, wait)
	if code != 1 || !strings.Contains(out, "F1 missing value_test.go example.invalid/sample.TestPromise") {
		t.Fatalf("check after the move: %d %q", code, out)
	}
	if got := storedFindings(t); len(got) != 1 || got[0].ID != "F1" || got[0].File != "value_test.go" {
		t.Fatalf("registry: %+v", got)
	}
}
