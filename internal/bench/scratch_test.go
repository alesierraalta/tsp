package bench

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The skip is a shape, not a word: the trees a bench writes stay out, and the same words anywhere
// else stay in, which is what keeps an ignored witness a repository can still record.
func TestScratchPathIsAShapeNotAName(t *testing.T) {
	for _, skipped := range []string{
		"bench/results/x/ws/tests/a_test.go",
		"bench-runs/x/tests/a_test.go",
		".agent-config/s/tests/a_test.go",
	} {
		if !scratchPathRe.MatchString(skipped) {
			t.Fatalf("%s is a scratch tree and must be skipped", skipped)
		}
	}
	for _, kept := range []string{
		"results/run/ws/tests/a_test.go",
		"testLocales/tests/local.test.js",
		"bench/other/tests/a_test.go",
	} {
		if scratchPathRe.MatchString(kept) {
			t.Fatalf("%s is not a bench output tree; the walk must still see it", kept)
		}
	}
}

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
