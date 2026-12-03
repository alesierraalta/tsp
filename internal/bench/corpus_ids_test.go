package bench

import (
	"path/filepath"
	"regexp"
	"testing"
)

// A case is named by its prefix in readings, adjudications and conversation ("x03 missed both defects"), so two
// cases sharing a prefix make every such reference ambiguous.
func TestCorpusCasePrefixesAreUnique(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(corpusDir(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	prefix := regexp.MustCompile(`^([a-z]+[0-9]+)-`)
	owner := map[string]string{}
	for _, dir := range dirs {
		name := filepath.Base(dir)
		m := prefix.FindStringSubmatch(name)
		if m == nil {
			t.Errorf("%s: a case directory is named <letters><number>-<slug>", name)
			continue
		}
		if first, taken := owner[m[1]]; taken {
			t.Errorf("%s and %s share the prefix %s", first, name, m[1])
			continue
		}
		owner[m[1]] = name
	}
}
