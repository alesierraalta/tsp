package check

import (
	"strings"
	"testing"
)

// A deleted production file is a changed production file: it owes the same witness as an edit,
// and a --paths value naming it is answered rather than reported as nothing changed.
func TestDeletedProductionFileCountsAsAChangedSource(t *testing.T) {
	f := &fakeRepo{root: "/r", status: porcelain(" D src/app.js"), planErr: true}
	res := Run(".", f.deps())
	if res.Exit != 1 || !strings.Contains(res.Text, "src/app.js") || !strings.Contains(res.Text, noWitnessDebt) {
		t.Fatalf("a deleted source file owes a test: exit=%d text=%q", res.Exit, res.Text)
	}
}

// A rename counts both production paths, old and new, and the old path alone is still this change.
func TestRenamedProductionFileCountsBothPaths(t *testing.T) {
	status := porcelain("R  src/new.js", "src/old.js")
	for _, tc := range []struct {
		name  string
		paths []string
		want  string
	}{
		{"unscoped", nil, ""},
		{"old path", []string{"src/old.js"}, "src/old.js"},
		{"new path", []string{"src/new.js"}, "src/new.js"},
		{"both paths", []string{"src/old.js", "src/new.js"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeRepo{root: "/r", status: status, planErr: true, existing: []string{"src/new.js"}}
			d := f.deps()
			d.Paths = tc.paths
			res := Run(".", d)
			if res.Exit != 1 {
				t.Fatalf("a renamed source file owes a test: exit=%d text=%q", res.Exit, res.Text)
			}
			if tc.want != "" && !strings.Contains(res.Text, tc.want) {
				t.Fatalf("text missing %q: %q", tc.want, res.Text)
			}
			if tc.name == "unscoped" || tc.name == "both paths" {
				for _, want := range []string{"src/old.js", "src/new.js"} {
					if !strings.Contains(res.Text, want) {
						t.Fatalf("a rename must count both paths, missing %q: %q", want, res.Text)
					}
				}
			}
		})
	}
}

// Deleting only tests or documentation stays quiet, and a deleted test never stands in as the
// witness a production change needs.
func TestDeletingOnlyTestsOrDocumentationStaysQuiet(t *testing.T) {
	f := &fakeRepo{root: "/r", status: porcelain(" D tests/app.test.js", " D README.md"), planErr: true}
	res := Run(".", f.deps())
	if res.Exit != 0 || !strings.Contains(res.Text, "no production source is changed") {
		t.Fatalf("deleting only tests and docs owes nothing: exit=%d text=%q", res.Exit, res.Text)
	}
}

func TestDeletedTestIsNotAWitnessForAChangedSource(t *testing.T) {
	f := &fakeRepo{root: "/r", status: porcelain(" M src/app.js", " D tests/app.test.js"), planErr: true, existing: []string{"src/app.js"}}
	d := f.deps()
	d.Paths = []string{"src/app.js"}
	res := Run(".", d)
	if res.Exit != 1 || !strings.Contains(res.Text, noWitnessDebt) || strings.Contains(res.Text, "a test was added or changed with it") {
		t.Fatalf("a deleted test is not a witness: exit=%d text=%q", res.Exit, res.Text)
	}
}

// A dirty or moved submodule is not production source in the parent and owes nothing there, but
// it is reported with one line naming it and saying TSP must run inside it.
func TestChangedSubmoduleIsReportedNotTreatedAsSource(t *testing.T) {
	v2 := "1 .M S.M. 160000 160000 160000 1111111111111111111111111111111111111111 2222222222222222222222222222222222222222 vendor/lib\x00"
	f := &fakeRepo{root: "/r", status: v2, planErr: true}
	res := Run(".", f.deps())
	if res.Exit != 0 {
		t.Fatalf("a submodule change owes nothing in the parent: exit=%d text=%q", res.Exit, res.Text)
	}
	if len(res.Submodules) != 1 || res.Submodules[0] != "vendor/lib" {
		t.Fatalf("submodules = %v, want [vendor/lib]", res.Submodules)
	}
	for _, want := range []string{"vendor/lib", "TSP must run inside it"} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("text missing %q:\n%s", want, res.Text)
		}
	}
}

func TestSinceReportsMovedSubmoduleAndDoesNotCountItAsSource(t *testing.T) {
	raw := ":160000 160000 1111111111111111111111111111111111111111 2222222222222222222222222222222222222222 M\x00vendor/lib\x00"
	f := &fakeRepo{root: "/r", status: "", diff: raw, planErr: true}
	d := f.deps()
	d.Since = "BASE"
	res := Run(".", d)
	if res.Exit != 0 || len(res.Submodules) != 1 || res.Submodules[0] != "vendor/lib" {
		t.Fatalf("moved submodule: exit=%d submodules=%v text=%q", res.Exit, res.Submodules, res.Text)
	}
	if !strings.Contains(res.Text, "TSP must run inside it") {
		t.Fatalf("text must report the submodule:\n%s", res.Text)
	}
}

func TestBaseReportsMovedSubmoduleAndDoesNotCountItAsSource(t *testing.T) {
	raw := ":160000 160000 1111111111111111111111111111111111111111 2222222222222222222222222222222222222222 M\x00vendor/lib\x00"
	f := &fakeRepo{root: "/r", status: "", diffOut: raw, planErr: true}
	d := f.deps()
	d.Base = "origin/main"
	res := Run(".", d)
	if res.Exit != 0 || len(res.Submodules) != 1 || res.Submodules[0] != "vendor/lib" {
		t.Fatalf("base moved submodule: exit=%d submodules=%v text=%q", res.Exit, res.Submodules, res.Text)
	}
	if !strings.Contains(res.Text, "TSP must run inside it") {
		t.Fatalf("text must report the submodule:\n%s", res.Text)
	}
}

func TestChangedSubmoduleBesideChangedSourceKeepsTheDebtAndReportsIt(t *testing.T) {
	v2 := "1 .M N... 100644 100644 100644 aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb src/app.js\x00" +
		"1 .M S.M. 160000 160000 160000 1111111111111111111111111111111111111111 2222222222222222222222222222222222222222 vendor/lib\x00"
	f := &fakeRepo{root: "/r", status: v2, planErr: true}
	res := Run(".", f.deps())
	if res.Exit != 1 || len(res.Submodules) != 1 || res.Submodules[0] != "vendor/lib" {
		t.Fatalf("exit=%d submodules=%v text=%q", res.Exit, res.Submodules, res.Text)
	}
	for _, want := range []string{"src/app.js", "vendor/lib", "TSP must run inside it"} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("text missing %q:\n%s", want, res.Text)
		}
	}
}
