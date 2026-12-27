package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedcheckNamesTheBuildTagThatHidesTheChangedTests(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module x\n\ngo 1.21\n")
	write("a.go", "package x\n")
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "a@b"}, {"config", "user.name", "n"}, {"add", "-A"}, {"commit", "-qm", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write("a_test.go", "//go:build testing\n\npackage x\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {}\n")
	out, code := runCLIAt(t, dir, bin, "redcheck")
	want := "\n" + `a_test.go is behind the build tag testing, so "go test -count=1 ." does not compile it: run tsp findings record --suite "go test -tags=testing ./..."` + "\n"
	if code != 2 || !strings.Contains(out, want) {
		t.Fatalf("exit %d\n%s", code, out)
	}
}
