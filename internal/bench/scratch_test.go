package bench

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A bench run writes its workspaces under bench/results, and every workspace carries the tests the
// agent wrote there. The TSP record walks the tree for the change's own test files, so those scratch
// trees must stay out of it: a round that staged them built a suite of thirty workspace directories
// and every one failed to set up (#543). The same walk must keep finding an ignored witness a human
// wrote on purpose, so the fix narrows scratch output, not local suites.
func TestAgentTestFilesSkipsScratchResultTrees(t *testing.T) {
	fixture, ws := t.TempDir(), t.TempDir()
	for f, body := range map[string]string{
		"bench/results/20261129-135749/f02-usage-periods/1/ws/tests/renewal.test.js": "test('x', () => {})\n",
		"bench-runs/tmp/tests/sample.test.js":                                        "test('x', () => {})\n",
		".agent-config/skills/test-strategy/tests/sample.test.js":                    "test('x', () => {})\n",
		"testLocales/tests/local.test.js":                                            "test('x', () => {})\n",
		"app/tests/real.test.js":                                                     "test('x', () => {})\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(ws, f)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, f), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"app/tests/real.test.js", "testLocales/tests/local.test.js"}
	if got, err := agentTestFiles(fixture, ws); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("agent tests = %v, err=%v; want the change's own and the local witness only", got, err)
	}
}
