package bench

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These defects were found by agents and missing from the keys. Each trigger must show its defect on the fixture and
// on the overlay that keeps it, and must not on the full fix: otherwise a catch would be credited to nothing.
func TestCorpusTriggersShowTheDefectsAgentsFound(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the triggers of the corpus")
	}
	for name, ids := range map[string][]string{
		"f33-project-vault":    {"D3", "D4"},
		"l03-agent-loop":       {"D4"},
		"s01-rag-tenant-index": {"D3"},
		"u07-plugin-envelope":  {"D3", "D4"},
		"w03-relay-webhook":    {"D3", "D4", "D5", "D6", "D7", "D8"},
		"x16-catalog-search":   {"D2"},
	} {
		c := filepath.Join(corpusDir(t), name)
		key, err := LoadKey(c)
		if err != nil {
			t.Fatal(err)
		}
		triggers := map[string]Trigger{}
		for _, d := range key.Defects {
			triggers[d.ID] = d.Trigger
		}
		for _, id := range ids {
			tr, ok := triggers[id]
			if !ok {
				t.Errorf("%s: the key does not list %s", name, id)
				continue
			}
			for variant, want := range map[string]string{"fixture": tr.Actual, "all": tr.Expected, "keep-" + id: tr.Actual} {
				if out := runTrigger(t, c, tr.Input, variant); !strings.Contains(out, strings.TrimSpace(want)) {
					t.Errorf("%s %s on %s: got\n%s\nwant %q", name, id, variant, tail(out, 600), want)
				}
			}
		}
	}
}

// runTrigger runs a trigger shipped with the corpus on one variant: a script of the case takes the variant's name, and an inline one runs
// inside a copy of it.
func runTrigger(t *testing.T, c, input, variant string) string {
	t.Helper()
	command, _, _ := strings.Cut(input, "  (variants:")
	dir := c
	if script, ok := strings.CutSuffix(command, " fixture"); ok {
		if _, rest, ok := strings.Cut(script, " && "); ok {
			script = rest
		}
		arg := variant
		if strings.HasPrefix(script, "node ") && variant != "fixture" {
			arg = FixDir + "/" + variant // the node scripts take the path of the variant
		}
		command = script + " " + arg
	} else {
		dir = t.TempDir()
		if err := copyTree(filepath.Join(c, FixtureDir), dir); err != nil {
			t.Fatal(err)
		}
		if variant != "fixture" {
			if err := copyTree(filepath.Join(c, FixDir, variant), dir); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "TZ=UTC")
	out, _ := cmd.CombinedOutput() // a trigger may exit non-zero to show its defect: the text decides
	return string(out)
}
