package bench

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

func modulelessRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "a/a.go", "package a\n\nfunc F() int { return 1 }\n")
	runGitInTest(t, dir, "init", "-q")
	runGitInTest(t, dir, "config", "user.email", "t@example.com")
	runGitInTest(t, dir, "config", "user.name", "t")
	runGitInTest(t, dir, "add", "-A")
	runGitInTest(t, dir, "commit", "-qm", "base")
	return dir
}

// Point 1: a module-less file-list Go test that cannot build names its files uncollected with a readable
// no-go.mod reason and the first compiler line, never raw go JSON, and reaches no verdict list.
func TestModulelessGoBuildFailureNamesReasonWithoutRawJSON(t *testing.T) {
	dir := modulelessRepo(t)
	writeFile(t, dir, "a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {\n\tif F() != 1 {\n\t\tt.Fatal(F())\n\t}\n}\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck = %+v, %v; want an unjudgeable error", rep, err)
	}
	if len(rep.Uncollected) != 1 || rep.Uncollected[0].File != "a/a_test.go" {
		t.Fatalf("uncollected = %+v, want a/a_test.go", rep.Uncollected)
	}
	reason := rep.Uncollected[0].Reason
	if !strings.Contains(reason, "no go.mod found for this Go test") || !strings.Contains(reason, "undefined: F") {
		t.Fatalf("reason = %q, want no go.mod and the first compiler line", reason)
	}
	if strings.Contains(reason, "{") || strings.Contains(reason, "build-output") || strings.Contains(reason, "Action") {
		t.Fatalf("reason = %q, want no raw go JSON", reason)
	}
	if !strings.Contains(err.Error(), reason) {
		t.Fatalf("error = %q, want the uncollected reason %q", err.Error(), reason)
	}
	if strings.Contains(err.Error(), "build-output") || strings.Contains(err.Error(), "\"Action\"") {
		t.Fatalf("error = %q, want no raw go JSON", err.Error())
	}
	if len(rep.Red) != 0 || len(rep.PinsNothing) != 0 || len(rep.NewCode) != 0 {
		t.Fatalf("module-less build failure reached a verdict: %+v", rep)
	}
}

// Point 2: in a mixed change the unbuildable module-less Go group is named uncollected while the Node test
// is still judged.
func TestModulelessGoBuildFailureDoesNotStopMixedJudging(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	dir := modulelessRepo(t)
	writeFile(t, dir, "a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {\n\tif F() != 1 {\n\t\tt.Fatal(F())\n\t}\n}\n")
	writeFile(t, dir, "web/app.test.js", "const { test } = require('node:test');\nconst assert = require('node:assert');\n\ntest('node red', () => { assert.equal(1, 2); });\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v (uncollected=%+v)", err, rep.Uncollected)
	}
	if want := []string{"node red"}; !reflect.DeepEqual(rep.Red, want) {
		t.Fatalf("red = %v, want %v (uncollected=%+v)", rep.Red, want, rep.Uncollected)
	}
	if len(rep.Uncollected) != 1 || rep.Uncollected[0].File != "a/a_test.go" {
		t.Fatalf("uncollected = %+v, want a/a_test.go", rep.Uncollected)
	}
	if reason := rep.Uncollected[0].Reason; !strings.Contains(reason, "no go.mod found for this Go test") || !strings.Contains(reason, "undefined: F") {
		t.Fatalf("reason = %q, want no go.mod and the first compiler line", reason)
	}
	if len(rep.NewCode) != 0 || len(rep.PinsNothing) != 0 {
		t.Fatalf("mixed module-less build failure reached new_code/pins: %+v", rep)
	}
}

// Point 3: file names with spaces or shell characters reach go test as one word.
func TestModulelessGoFileNamesWithSpacesAreSingleWords(t *testing.T) {
	files := []string{"a/with space_test.go", "a/semi;colon_test.go"}
	groups := goFileListGroups(files)
	if len(groups) != 1 {
		t.Fatalf("groups = %+v, want one group", groups)
	}
	argv, _, err := perTestCommand(groups[0].suite)
	if err != nil {
		t.Fatalf("perTestCommand: %v", err)
	}
	got := map[string]int{}
	for _, arg := range argv {
		got[arg]++
	}
	for _, file := range files {
		if got[file] != 1 {
			t.Fatalf("argv = %q, want %q as one word; counts=%v", argv, file, got)
		}
	}
}

// The previous fix's case: a self-contained module-less Go test is judged red.
func TestModulelessSelfContainedGoTestIsJudgedRed(t *testing.T) {
	dir := t.TempDir()
	runGitInTest(t, dir, "init", "-q")
	runGitInTest(t, dir, "config", "user.email", "t@example.com")
	runGitInTest(t, dir, "config", "user.name", "t")
	writeFile(t, dir, "base.txt", "base\n")
	runGitInTest(t, dir, "add", "-A")
	runGitInTest(t, dir, "commit", "-qm", "base")
	writeFile(t, dir, "witness_test.go", "package p\nimport \"testing\"\nfunc TestWitness(t *testing.T) { t.Fatal(\"witness\") }\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err != nil {
		t.Fatalf("RedCheck: %v (uncollected=%+v)", err, rep.Uncollected)
	}
	if len(rep.Red) != 1 || !strings.HasSuffix(rep.Red[0], ".TestWitness") {
		t.Fatalf("red = %v, want TestWitness red (uncollected=%+v)", rep.Red, rep.Uncollected)
	}
	if len(rep.Uncollected) != 0 || len(rep.NewCode) != 0 || len(rep.PinsNothing) != 0 {
		t.Fatalf("report = %+v, want only the red witness", rep)
	}
}

// A normal module whose test does not compile on either tree keeps its unjudgeable verdict but names the first
// compiler line instead of raw go JSON.
func TestModuleGoBuildFailureNamesCompilerLine(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "broken_test.go", "package rc\n\nimport \"testing\"\n\nfunc TestMissing(t *testing.T) {\n\tMissing()\n}\n")
	rep, err := RedCheck(dir, "", 30*time.Second)
	if err == nil || !IsNoOutcome(err) {
		t.Fatalf("RedCheck = %+v, %v; want an unjudgeable error", rep, err)
	}
	if !strings.Contains(err.Error(), "undefined: Missing") {
		t.Fatalf("error = %q, want the first compiler line", err.Error())
	}
	if strings.Contains(err.Error(), "build-output") || strings.Contains(err.Error(), "\"Action\"") {
		t.Fatalf("error = %q, want no raw go JSON", err.Error())
	}
	if len(rep.Red) != 0 || len(rep.PinsNothing) != 0 || len(rep.NewCode) != 0 {
		t.Fatalf("build failure reached a verdict: %+v", rep)
	}
}

// check and falsify read a report as a judgement, so a change with nothing to run must stay unjudgeable for them.
func TestRedCheckWithNothingToRunIsNoOutcomeForTheCheckPath(t *testing.T) {
	dir := redCheckRepo(t)
	writeFile(t, dir, "sub/tagged_test.go", "//go:build never\n\npackage sub\n")
	_, err := RedCheckWithRunner(dir, "", "", time.Minute)
	if !IsNoOutcome(err) || !strings.Contains(err.Error(), "tagged_test.go") {
		t.Fatalf("err = %v, want an unjudgeable run that names tagged_test.go", err)
	}
}
