package findings_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// The round runs the packages --suite names and says which changed test it left out (#971).
func TestRecordExplicitGoSuiteNamesThePackageItLeftOut(t *testing.T) {
	d := repo(t)
	ran := filepath.Join(t.TempDir(), "b-ran")
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(d, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a/a.go", "package a\n\nfunc F() int { return 0 }\n")
	write("b/b.go", "package b\n")
	commitPending(t, d)
	write("a/a.go", "package a\n\nfunc F() int { return 1 }\n")
	write("a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {\n\tif F() != 1 {\n\t\tt.Fatal(F())\n\t}\n}\n")
	write("b/b_test.go", fmt.Sprintf("package b\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestB(t *testing.T) {\n\tos.WriteFile(%q, nil, 0o644)\n}\n", ran))
	commitPending(t, d)

	out, code := findings.Record(d, "go test ./a", "HEAD~1", wait)

	if _, err := os.Stat(ran); err == nil {
		t.Error("record ran ./b, which --suite does not name")
	}
	if code != 0 || !strings.Contains(out, "example.invalid/sample/a.TestF\n") {
		t.Errorf("record exit=%d did not store a's witness: %q", code, out)
	}
	if !strings.Contains(out, "could not collect: b/b_test.go (the suite reported no outcome for its tests: --suite does not name its package)\n") {
		t.Errorf("record did not name the test it left out: %q", out)
	}
}
