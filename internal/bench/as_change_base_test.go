package bench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// baseCase is a case whose base/ holds the project before the change: one edited file, one the change
// deleted, and the list of the files the change added.
func baseCase(t *testing.T, removed string) string {
	t.Helper()
	dir := t.TempDir()
	for path, body := range map[string]string{
		"fixture/README.md":      "after\n",
		"fixture/app.js":         "app\n",
		"fixture/src/feature.js": "feature\n",
		"base/README.md":         "before\n",
		"base/old.js":            "old\n",
		"base/.removed":          removed,
	} {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func scaffoldBaseCase(t *testing.T) string {
	t.Helper()
	ws := filepath.Join(t.TempDir(), "ws")
	suite, err := ScaffoldAsChange(baseCase(t, "src/feature.js\n"), ws, Key{Suite: "true"}, time.Minute)
	if err != nil || !suite.Green {
		t.Fatalf("ScaffoldAsChange = %+v, %v", suite, err)
	}
	return ws
}

func treeFiles(t *testing.T, ws, rev string) []string {
	t.Helper()
	out, err := gitRun(ws, "ls-tree", "-r", "--name-only", rev)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(out)
}

func TestScaffoldAsChangeBuildsTheBaseFromTheCaseOnMainAndTheFixtureOnFeature(t *testing.T) {
	ws := scaffoldBaseCase(t)
	if branch, _ := gitRun(ws, "branch", "--show-current"); strings.TrimSpace(branch) != "feature" {
		t.Fatalf("workspace branch = %q, want feature", branch)
	}
	if parent, main := treeRev(t, ws, "HEAD~1"), treeRev(t, ws, "main"); parent != main {
		t.Fatalf("main = %s, want the base commit %s", main, parent)
	}
	for file, want := range map[string]string{"README.md": "before\n", "app.js": "app\n", "old.js": "old\n"} {
		if got, err := gitRun(ws, "show", "main:"+file); err != nil || got != want {
			t.Errorf("main:%s = %q, %v; want %q", file, got, err, want)
		}
	}
}

func treeRev(t *testing.T, ws, rev string) string {
	t.Helper()
	out, err := gitRun(ws, "rev-parse", rev)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func TestScaffoldAsChangeAddsTheRemovedListOnlyInTheCandidate(t *testing.T) {
	ws := scaffoldBaseCase(t)
	if got, want := treeFiles(t, ws, "main"), []string{"README.md", "app.js", "old.js"}; !slices.Equal(got, want) {
		t.Errorf("base files = %v, want %v", got, want)
	}
	if got, want := treeFiles(t, ws, "feature"), []string{"README.md", "app.js", "src/feature.js"}; !slices.Equal(got, want) {
		t.Errorf("candidate files = %v, want %v", got, want)
	}
}

func TestScaffoldAsChangeRefusesABadRemovedLine(t *testing.T) {
	for _, line := range []string{"gone.js", "src", "../fixture/app.js", "/etc/hostname"} {
		_, err := ScaffoldAsChange(baseCase(t, line+"\n"), filepath.Join(t.TempDir(), "ws"), Key{Suite: "true"}, time.Minute)
		if err == nil || !strings.Contains(err.Error(), ".removed") {
			t.Errorf("line %q: err = %v, want a refusal naming .removed", line, err)
		}
	}
}

func TestScaffoldAsChangeEmptyBaseRequestWinsOverTheCaseBase(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	if _, err := ScaffoldAsChangeFrom(baseCase(t, "src/feature.js\n"), ws, Key{Suite: "true"}, time.Minute, true); err != nil {
		t.Fatal(err)
	}
	if got := treeFiles(t, ws, "HEAD~1"); len(got) != 0 {
		t.Fatalf("base files = %v, want none", got)
	}
}
