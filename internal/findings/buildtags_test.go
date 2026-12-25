package findings_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/findings"
)

func tagRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tagGit(t, dir, "init", "-q")
	tagGit(t, dir, "config", "user.email", "a@b")
	tagGit(t, dir, "config", "user.name", "n")
	tagWrite(t, dir, "go.mod", "module x\n\ngo 1.21\n")
	tagWrite(t, dir, "a.go", "package x\n\nfunc F() int { return 1 }\n")
	tagWrite(t, dir, "sub/s.go", "package sub\n\nfunc F() int { return 1 }\n")
	tagCommit(t, dir)
	return dir
}

func tagGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func tagWrite(t *testing.T, dir, name, body string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tagCommit(t *testing.T, dir string) {
	t.Helper()
	tagGit(t, dir, "add", "-A")
	tagGit(t, dir, "commit", "-qm", "c")
}

func tagTest(constraint, pkg, name string) string {
	head := ""
	if constraint != "" {
		head = "//go:build " + constraint + "\n\n"
	}
	return head + "package " + pkg + "\n\nimport \"testing\"\n\nfunc Test" + name + "(t *testing.T) {\n\tif F() != 2 {\n\t\tt.Fatal(\"f\")\n\t}\n}\n"
}

// record commits the files over the base and records the round.
func tagRecord(t *testing.T, suite string, files map[string]string) (string, string, int) {
	t.Helper()
	dir := tagRepo(t)
	for name, body := range files {
		tagWrite(t, dir, name, body)
	}
	tagCommit(t, dir)
	out, code := findings.Record(dir, suite, "", time.Minute)
	return dir, out, code
}

func TestRecordNamesTheBuildTagThatHidesTheChangedTests(t *testing.T) {
	cases := []struct {
		name, suite string
		files       map[string]string
		want        string
	}{
		{"inferred root package", "", map[string]string{"a_test.go": tagTest("testing", "x", "F")},
			`a_test.go is behind the build tag testing, so "go test -count=1 ." does not compile it: run tsp findings record --suite "go test -tags=testing ./..."`},
		{"inferred package path is kept", "", map[string]string{"sub/s_test.go": tagTest("testing", "sub", "F")},
			`sub/s_test.go is behind the build tag testing, so "go test -count=1 ./sub" does not compile it: run tsp findings record --suite "go test -tags=testing ./sub"`},
		{"only a tag set that makes the line true", "", map[string]string{"a_test.go": tagTest("testing && !slow && (linux || windows || plan9 || darwin)", "x", "F")},
			`a_test.go is behind the build tag testing, so "go test -count=1 ." does not compile it: run tsp findings record --suite "go test -tags=testing ./..."`},
		{"two files", "", map[string]string{"a_test.go": tagTest("testing", "x", "F"), "b_test.go": tagTest("integration", "x", "G")},
			`a_test.go and b_test.go are behind the build tags integration, testing, so "go test -count=1 ." does not compile them: run tsp findings record --suite "go test -tags=integration,testing ./..."`},
		{"caller tags are kept", "go test -tags=integration -count=1 .", map[string]string{"a_test.go": tagTest("testing", "x", "F")},
			`a_test.go is behind the build tag testing, so "go test -tags=integration -count=1 ." does not compile it: run tsp findings record --suite "go test -tags=integration,testing -count=1 ."`},
		{"caller suite whose other tests run", "go test -count=1 ./...", map[string]string{"a_test.go": tagTest("testing", "x", "F"), "sub/s_test.go": tagTest("", "sub", "G")},
			""},
		{"operating system", "", map[string]string{"a_test.go": tagTest("plan9", "x", "F")},
			`a_test.go is left out by its GOOS, GOARCH or cgo constraint (//go:build plan9), so "go test -count=1 ." does not compile it: no build tag changes that`},
		{"operating system beside a tag", "go test -count=1 .", map[string]string{"a_test.go": tagTest("testing && plan9", "x", "F")},
			`a_test.go is left out by its GOOS, GOARCH or cgo constraint (//go:build testing && plan9), so "go test -count=1 ." does not compile it: no build tag changes that`},
		{"file name suffix", "", map[string]string{"a_plan9_test.go": tagTest("", "x", "F")},
			`a_plan9_test.go is left out by its GOOS or GOARCH file name suffix, so "go test -count=1 ." does not compile it: no build tag changes that`},
		{"a tag beside an operating system file", "", map[string]string{"a_test.go": tagTest("testing", "x", "F"), "b_test.go": tagTest("plan9", "x", "G")},
			`a_test.go is behind the build tag testing, so "go test -count=1 ." does not compile it: run tsp findings record --suite "go test -tags=testing ./...". b_test.go is left out by its GOOS, GOARCH or cgo constraint (//go:build plan9), so "go test -count=1 ." does not compile it: no build tag changes that`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, out, code := tagRecord(t, c.suite, c.files)
			if c.want == "" {
				// The changed untagged test ran: the round is recorded and the left-out file is named.
				if code != 0 || !strings.Contains(out, "could not collect: a_test.go (excluded by build constraints: //go:build testing)\n") || !strings.Contains(out, "F1 recorded sub/s_test.go") {
					t.Fatalf("exit %d\n%s", code, out)
				}
				return
			}
			if code != 2 || out != "tsp findings: "+c.want+"\n" {
				t.Fatalf("exit %d\n got: %q\nwant: %q", code, out, "tsp findings: "+c.want+"\n")
			}
			if has, err := findings.HasRound(dir); err != nil || has {
				t.Fatalf("a round was recorded: %v %v", has, err)
			}
		})
	}
}

// A caller's suite whose other tests run judges nothing when every changed test is behind a tag.
func TestRecordRefusesARoundWhoseChangedTestsAllHideBehindATag(t *testing.T) {
	dir := tagRepo(t)
	tagWrite(t, dir, "sub/s_test.go", tagTest("", "sub", "Old"))
	tagCommit(t, dir)
	tagWrite(t, dir, "a_test.go", tagTest("testing", "x", "F"))
	tagCommit(t, dir)
	out, code := findings.Record(dir, "go test -count=1 ./...", "", time.Minute)
	if code != 2 || !strings.Contains(out, `run tsp findings record --suite "go test -tags=testing -count=1 ./..."`) {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if has, err := findings.HasRound(dir); err != nil || has {
		t.Fatalf("a round was recorded: %v %v", has, err)
	}
}

func TestTheTagHintNeverRunsTheTaggedSuite(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	body := "//go:build testing\n\npackage x\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestF(t *testing.T) {\n\tos.WriteFile(" + `"` + filepath.ToSlash(marker) + `"` + ", nil, 0o644)\n}\n"
	_, out, code := tagRecord(t, "", map[string]string{"a_test.go": body})
	if _, err := os.Stat(marker); code != 2 || !os.IsNotExist(err) {
		t.Fatalf("exit %d, marker %v\n%s", code, err, out)
	}
}

func TestRedCheckWithRunnerCarriesTheTagHint(t *testing.T) {
	dir := tagRepo(t)
	tagWrite(t, dir, "a_test.go", tagTest("testing", "x", "F"))
	_, err := bench.RedCheckWithRunner(dir, "", "", time.Minute)
	if !bench.IsNoOutcome(err) || err.Error() != `a_test.go is behind the build tag testing, so "go test -count=1 ." does not compile it: run tsp findings record --suite "go test -tags=testing ./..."` {
		t.Fatalf("got %v", err)
	}
}

// Every other failure keeps the answer it had.
func TestRecordKeepsTheRawAnswerForAnUntaggedSuiteThatRunsNothing(t *testing.T) {
	_, out, code := tagRecord(t, "go test -count=1 -nosuchflag .", map[string]string{"a_test.go": tagTest("", "x", "F")})
	if code != 2 || !strings.HasPrefix(out, `tsp findings: the changed tests could not be run test by test with "go test -count=1 -nosuchflag .": `) {
		t.Fatalf("exit %d\n%s", code, out)
	}
}
