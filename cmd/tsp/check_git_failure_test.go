package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckJSONReportsFailedGitStatusAsError(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	dir := committedUnit(t, map[string]string{"a.go": "package sample\n\nfunc F() int { return 1 }\n"})
	if err := os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("not an index"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--json")
	if code != 2 {
		t.Fatalf("code=%d stdout=%q stderr=%q, want 2", code, out, errOut)
	}
	v := readVerdict(t, out)
	if v.Decision != "error" || v.Exit != 2 {
		t.Fatalf("want decision error exit 2: %+v", v)
	}
	if !strings.Contains(strings.ToLower(v.Reason), "index") {
		t.Fatalf("reason must carry git's cause: %q", v.Reason)
	}
	if strings.Contains(v.Reason, "nothing to check") {
		t.Fatalf("git failure must not read as nothing to check: %q", v.Reason)
	}
}

func TestCheckJSONReportsBadBaseAsErrorWithHint(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	dir := committedUnit(t, map[string]string{"a.go": "package sample\n\nfunc F() int { return 1 }\n"})
	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--base", "nosuchref", "--json")
	if code != 2 {
		t.Fatalf("code=%d stdout=%q stderr=%q, want 2", code, out, errOut)
	}
	v := readVerdict(t, out)
	if v.Decision != "error" || v.Exit != 2 {
		t.Fatalf("want decision error exit 2: %+v", v)
	}
	for _, want := range []string{"nosuchref", "unknown revision", "does not resolve"} {
		if !strings.Contains(v.Reason, want) {
			t.Fatalf("reason missing %q: %q", want, v.Reason)
		}
	}
}
