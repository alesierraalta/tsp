package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeRuntime makes a bin directory whose `node` reports a version and runs a script only when the script's needs
// fit that version: "uses-groupBy" fails below 21, the way Object.groupBy does on a real Node.
func fakeRuntime(t *testing.T, major int) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo v` + strconv.Itoa(major) + `.0.0; exit 0; fi
echo "run $1 on ` + strconv.Itoa(major) + `" >> "$MATRIX_LOG"
if grep -q uses-groupBy "$1" && [ ` + strconv.Itoa(major) + ` -lt 21 ]; then echo "TypeError: Object.groupBy is not a function" >&2; i=0; while [ $i -lt 60 ]; do echo "    at frame $i (node:internal/test_runner/test:631:25)" >&2; i=$((i+1)); done; echo "# fail 2" >&2; exit 1; fi
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// matrixProject writes a package that declares Node >=18 and a suite that uses an API only Node 21 has.
func matrixProject(t *testing.T, engines string) string {
	t.Helper()
	dir := t.TempDir()
	pkg := `{"name":"m","type":"module"}`
	if engines != "" {
		pkg = `{"name":"m","type":"module","engines":{"node":"` + engines + `"}}`
	}
	for name, body := range map[string]string{"package.json": pkg, "suite.js": "// uses-groupBy\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type matrixRow struct {
	Env     string `json:"env"`
	Runtime string `json:"runtime"`
	Verdict string `json:"verdict"`
	Detail  string `json:"detail"`
}

type matrixReport struct {
	Declared string      `json:"declared"`
	Matrix   string      `json:"matrix"`
	Rows     []matrixRow `json:"environments"`
}

func matrixCLI(t *testing.T, dir, bin, log string, args ...string) (matrixReport, int, string) {
	t.Helper()
	t.Setenv("MATRIX_LOG", log)
	out, code := runCLIAt(t, dir, bin, append([]string{"matrix", "--json"}, args...)...)
	var r matrixReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("matrix --json printed no report (exit %d): %s", code, out)
	}
	return r, code, out
}

func matrixRows(r matrixReport) map[string]matrixRow {
	got := map[string]matrixRow{}
	for _, row := range r.Rows {
		got[row.Env] = row
	}
	return got
}

// S12: the suite runs in every declared environment, and the one that fails is named with its runtime and output.
func TestMatrixNamesTheEnvironmentWhereTheSuiteFails(t *testing.T) {
	bin := buildCLI(t)
	dir := matrixProject(t, ">=18")
	log := filepath.Join(t.TempDir(), "log")
	r, code, out := matrixCLI(t, dir, bin, log, "--suite", "node suite.js",
		"--env", "newest=path:"+fakeRuntime(t, 26), "--env", "minimum=path:"+fakeRuntime(t, 18))
	got := matrixRows(r)
	if got["newest"].Verdict != "pass" || got["minimum"].Verdict != "fail" {
		t.Fatalf("verdicts = %+v, want newest pass and minimum fail\n%s", r.Rows, out)
	}
	if got["minimum"].Runtime != "node v18.0.0" || !strings.Contains(got["minimum"].Detail, "Object.groupBy") {
		t.Errorf("the failing environment does not name its runtime and output: %+v", got["minimum"])
	}
	if r.Declared != "node >=18" {
		t.Errorf("declared = %q, want the engines range", r.Declared)
	}
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
}

// S12: one environment runs once, and the matrix is reported as not applicable rather than as a matrix that passed.
func TestMatrixWithOneEnvironmentRunsOnceAndIsNotApplicable(t *testing.T) {
	bin := buildCLI(t)
	dir := matrixProject(t, "")
	log := filepath.Join(t.TempDir(), "log")
	r, code, out := matrixCLI(t, dir, bin, log, "--suite", "node suite.js", "--env", "only=path:"+fakeRuntime(t, 26))
	runs, _ := os.ReadFile(log)
	if n := strings.Count(string(runs), "run "); n != 1 {
		t.Fatalf("the suite ran %d times, want once\n%s", n, runs)
	}
	if !strings.HasPrefix(r.Matrix, "not applicable") || code != 0 {
		t.Fatalf("matrix = %q, exit %d; want not applicable and exit 0\n%s", r.Matrix, code, out)
	}
}

// S12: an environment that cannot be provisioned is unavailable with the reason, never passed, and exits 2.
func TestMatrixNeverPassesAnEnvironmentThatDidNotRun(t *testing.T) {
	bin := buildCLI(t)
	dir := matrixProject(t, "")
	log := filepath.Join(t.TempDir(), "log")
	r, code, out := matrixCLI(t, dir, bin, log, "--suite", "node suite.js",
		"--env", "newest=path:"+fakeRuntime(t, 26), "--env", "ghost=path:"+filepath.Join(t.TempDir(), "missing"))
	if got := matrixRows(r)["ghost"]; got.Verdict != "unavailable" || !strings.Contains(got.Detail, "missing") {
		t.Fatalf("ghost = %+v, want unavailable naming the missing directory\n%s", got, out)
	}
	if code != 2 {
		t.Fatalf("exit %d, want 2\n%s", code, out)
	}
}

// A path environment provides its runtime from its own bin directory. One that exists but holds no runtime would
// fall through PATH to the operator's, so it is unavailable rather than passed or probed as the host's version.
func TestMatrixNeverFallsThroughToTheOperatorsRuntime(t *testing.T) {
	bin := buildCLI(t)
	log := filepath.Join(t.TempDir(), "log")
	empty := t.TempDir()
	for _, engines := range []string{"", ">=18"} {
		dir := matrixProject(t, engines)
		r, code, out := matrixCLI(t, dir, bin, log, "--suite", "node suite.js",
			"--env", "newest=path:"+fakeRuntime(t, 26), "--env", "hollow=path:"+empty)
		got := matrixRows(r)["hollow"]
		if got.Verdict != "unavailable" || !strings.Contains(got.Detail, "no node") || got.Runtime != "" {
			t.Errorf("engines %q: hollow = %+v, want unavailable naming the missing node and no host version\n%s", engines, got, out)
		}
		if code != 2 {
			t.Errorf("engines %q: exit %d, want 2\n%s", engines, code, out)
		}
	}
}

// The declared minimum is owed: when no environment runs it, the matrix says so instead of passing on newer runtimes.
func TestMatrixOwesTheDeclaredMinimum(t *testing.T) {
	bin := buildCLI(t)
	dir := matrixProject(t, ">=18")
	log := filepath.Join(t.TempDir(), "log")
	r, code, out := matrixCLI(t, dir, bin, log, "--suite", "node suite.js",
		"--env", "a=path:"+fakeRuntime(t, 22), "--env", "b=path:"+fakeRuntime(t, 26))
	if !strings.Contains(r.Matrix, "minimum") || !strings.Contains(r.Matrix, "18") || code != 2 {
		t.Fatalf("matrix = %q, exit %d; want the unprovisioned minimum named and exit 2\n%s", r.Matrix, code, out)
	}
}

// Environments come from .tsp.json when no --env is given; with none declared anywhere the command says so.
func TestMatrixReadsDeclaredEnvironmentsAndRefusesNone(t *testing.T) {
	bin := buildCLI(t)
	dir := matrixProject(t, "")
	log := filepath.Join(t.TempDir(), "log")
	out, code := runCLIAt(t, dir, bin, "matrix", "--suite", "node suite.js")
	if code != 2 || !strings.Contains(out, "no environment") {
		t.Fatalf("exit %d, output %q; want exit 2 naming the missing declaration", code, out)
	}
	decl := `{"environments":{"newest":"path:` + fakeRuntime(t, 26) + `","minimum":"path:` + fakeRuntime(t, 18) + `"}}`
	if err := os.WriteFile(filepath.Join(dir, ".tsp.json"), []byte(decl), 0o644); err != nil {
		t.Fatal(err)
	}
	r, code, out := matrixCLI(t, dir, bin, log, "--suite", "node suite.js")
	if len(r.Rows) != 2 || matrixRows(r)["minimum"].Verdict != "fail" || code != 1 {
		t.Fatalf("declared environments = %+v, exit %d\n%s", r.Rows, code, out)
	}
}
