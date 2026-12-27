package scripts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// setup-go keys its cache on go.sum and only warns when there is none, so a module without dependencies looks cached
// and compiles everything in every job.
func TestEveryGoCacheIsKeyedOnAFileThatExists(t *testing.T) {
	workflows, err := filepath.Glob("../.github/workflows/*.yml")
	if err != nil || len(workflows) == 0 {
		t.Fatalf("no workflow found: %v", err)
	}
	keyed := regexp.MustCompile(`(?m)^ +cache: true\n +cache-dependency-path: (\S+)$`)
	caches := 0
	for _, path := range workflows {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		on, found := strings.Count(string(b), "cache: true\n"), keyed.FindAllStringSubmatch(string(b), -1)
		caches += on
		if on != len(found) {
			t.Errorf("%s: %d caches on, %d name the file they are keyed on", filepath.Base(path), on, len(found))
		}
		for _, m := range found {
			if _, err := os.Stat(filepath.Join("..", m[1])); err != nil {
				t.Errorf("%s: the cache is keyed on %s, which does not exist", filepath.Base(path), m[1])
			}
		}
	}
	if caches == 0 {
		t.Error("no workflow caches the Go build")
	}
}
