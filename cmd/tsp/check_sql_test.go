package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A migration is production source. Before it counted, a pull request that touched only .sql read as
// "no production source is changed: nothing to check", so the host stayed silent for every migration
// and every schema change — the opposite of quiet.
func TestCheckCountsASQLMigrationAsProductionSource(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	const migration = "backend/migrations/0001_add_n.sql"
	dir := pathsRepo(t, "a.go")
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(migration)), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, migration, "ALTER TABLE t ADD COLUMN n int;\n")

	// The named-path answer a host asks for after a run: the file it touched owes a test.
	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", migration, "--json")
	if code != 1 {
		t.Fatalf("a .sql-only change owes a test: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	v := readVerdict(t, out)
	if v.Decision == "none" || v.Decision == "" {
		t.Fatalf("a .sql-only change must not read as nothing to check: %+v", v)
	}
	if !strings.Contains(v.Debt, "no test was added or changed with it") {
		t.Fatalf("the debt must be the missing test: %+v", v)
	}
	var named string
	if _, named, _ = runCheckCapturing(t, "--cwd", dir, "--paths", migration); !strings.Contains(named, migration) {
		t.Fatalf("the answer must name the .sql file it counted: %q", named)
	}

	// The default scope over a commit range, which is what CI reads: the migration is the change.
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "migration")
	code, out, errOut = runCheckCapturing(t, "--cwd", dir, "--base", "HEAD~1", "--json")
	if code != 1 {
		t.Fatalf("a range whose only change is .sql owes a test: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	v = readVerdict(t, out)
	if v.Decision == "none" || v.Decision == "" {
		t.Fatalf("a range whose only change is .sql must not read as nothing to check: %+v", v)
	}
	if !strings.Contains(v.Debt, migration) {
		t.Fatalf("the range's debt must name the .sql file it counted: %+v", v)
	}
	if _, named, _ = runCheckCapturing(t, "--cwd", dir, "--base", "HEAD~1"); !strings.Contains(named, migration) {
		t.Fatalf("the range answer must name the .sql file it counted: %q", named)
	}
}
