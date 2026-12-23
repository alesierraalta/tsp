package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func submoduleGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{
		"-c", "user.email=t@t", "-c", "user.name=t", "-c", "protocol.file.allow=always",
	}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func captureFindings(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = wOut, wErr
	code := runFindings(args)
	wOut.Close()
	wErr.Close()
	os.Stdout, os.Stderr = origOut, origErr
	out, _ := io.ReadAll(rOut)
	errOut, _ := io.ReadAll(rErr)
	rOut.Close()
	rErr.Close()
	return code, string(out), string(errOut)
}

func TestCheckDeletedAndRenamedProductionFilesAtCLI(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())

	// Uncommitted deletion is a production change in JSON and text.
	dir := pathsRepo(t, "a.go", "a_test.go", "README.md")
	if err := os.Remove(filepath.Join(dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", "a.go", "--json")
	if code != 1 {
		t.Fatalf("uncommitted deleted production file owes a test: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	v := readVerdict(t, out)
	if v.Decision != "ask" || v.Exit != 1 {
		t.Fatalf("deleted production file verdict = %+v", v)
	}
	code, text, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", "a.go")
	if code != 1 || !strings.Contains(text, "a.go") || !strings.Contains(text, "no test was added or changed with it") {
		t.Fatalf("deleted production file text: code=%d stdout=%q stderr=%q", code, text, errOut)
	}

	// Committed deletion under --since is the same answer.
	dirDel := pathsRepo(t, "a.go", "a_test.go")
	submoduleGit(t, dirDel, "rm", "-q", "a.go")
	submoduleGit(t, dirDel, "commit", "-qm", "delete a")
	code, out, errOut = runCheckCapturing(t, "--cwd", dirDel, "--since", "HEAD~1", "--paths", "a.go", "--json")
	if code != 1 {
		t.Fatalf("committed deleted production file owes a test: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if v := readVerdict(t, out); v.Decision != "ask" || v.Exit != 1 {
		t.Fatalf("committed deletion verdict = %+v", v)
	}

	// A committed rename counts both names under --since and --base.
	dirRen := pathsRepo(t, "old.go", "old_test.go")
	submoduleGit(t, dirRen, "mv", "old.go", "new.go")
	submoduleGit(t, dirRen, "commit", "-qm", "rename")
	for _, args := range [][]string{
		{"--cwd", dirRen, "--since", "HEAD~1", "--paths", "old.go", "--paths", "new.go"},
		{"--cwd", dirRen, "--base", "HEAD~1"},
	} {
		code, text, errOut := runCheckCapturing(t, args...)
		if code != 1 {
			t.Fatalf("renamed production file %v owes a test: code=%d stdout=%q stderr=%q", args, code, text, errOut)
		}
		for _, want := range []string{"old.go", "new.go"} {
			if !strings.Contains(text, want) {
				t.Fatalf("renamed production answer %v missing %q:\n%s", args, want, text)
			}
		}
	}
}

func TestCheckDeletingOnlyTestsOrDocsStaysQuietAtCLI(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	for _, rel := range []string{"docs/guide.md", "a_test.go"} {
		dir := pathsRepo(t, "a.go", "a_test.go")
		if rel == "docs/guide.md" {
			if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeIn(t, dir, "docs/guide.md", "# guide\n")
			submoduleGit(t, dir, "add", "docs/guide.md")
			submoduleGit(t, dir, "commit", "-qm", "docs")
		}
		if err := os.Remove(filepath.Join(dir, rel)); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--json")
		if code != 0 || !strings.Contains(out, `"decision":"none"`) {
			t.Fatalf("deleting only %s must stay quiet: code=%d stdout=%q stderr=%q", rel, code, out, errOut)
		}
	}
}

func TestCheckAndCoverageReportSubmoduleChangesAtCLI(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())

	lib := t.TempDir()
	submoduleGit(t, lib, "init", "-q", "-b", "main")
	writeIn(t, lib, "lib.txt", "v1\n")
	submoduleGit(t, lib, "add", "lib.txt")
	submoduleGit(t, lib, "commit", "-qm", "v1")
	c1 := strings.TrimSpace(submoduleGitOut(t, lib, "rev-parse", "HEAD"))
	writeIn(t, lib, "lib.txt", "v2\n")
	submoduleGit(t, lib, "add", "lib.txt")
	submoduleGit(t, lib, "commit", "-qm", "v2")
	c2 := strings.TrimSpace(submoduleGitOut(t, lib, "rev-parse", "HEAD"))

	dir := t.TempDir()
	submoduleGit(t, dir, "init", "-q", "-b", "main")
	writeIn(t, dir, "README.md", "# repo\n")
	submoduleGit(t, dir, "add", "README.md")
	submoduleGit(t, dir, "commit", "-qm", "base")
	submoduleGit(t, dir, "submodule", "add", lib, "vendor/lib")
	submoduleGit(t, filepath.Join(dir, "vendor/lib"), "checkout", "-q", c1)
	submoduleGit(t, dir, "add", "vendor/lib")
	submoduleGit(t, dir, "commit", "-qm", "add submodule")
	submoduleGit(t, dir, "switch", "-q", "-c", "feat")

	// Dirty submodule in the working tree: reported by check, never offered as parent source.
	writeIn(t, filepath.Join(dir, "vendor/lib"), "lib.txt", "v2 dirty\n")
	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--json")
	if code != 0 {
		t.Fatalf("dirty submodule owes nothing in parent: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var checkDoc struct {
		Decision   string   `json:"decision"`
		Submodules []string `json:"submodules"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &checkDoc); err != nil {
		t.Fatalf("check json: %v in %q", err, out)
	}
	if checkDoc.Decision != "none" || len(checkDoc.Submodules) != 1 || checkDoc.Submodules[0] != "vendor/lib" {
		t.Fatalf("check summary = %+v", checkDoc)
	}
	code, text, errOut := runCheckCapturing(t, "--cwd", dir)
	if code != 0 || !strings.Contains(text, "vendor/lib") || !strings.Contains(text, "TSP must run inside it") {
		t.Fatalf("check submodule text: code=%d stdout=%q stderr=%q", code, text, errOut)
	}

	// Move the submodule to a committed commit: both check and findings coverage report it.
	submoduleGit(t, filepath.Join(dir, "vendor/lib"), "checkout", "-q", "-f", c2)
	submoduleGit(t, dir, "add", "vendor/lib")
	submoduleGit(t, dir, "commit", "-qm", "bump submodule")
	code, out, errOut = runCheckCapturing(t, "--cwd", dir, "--base", "main", "--json")
	if code != 0 {
		t.Fatalf("committed submodule owes nothing in parent: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var checkBaseDoc struct {
		Decision   string   `json:"decision"`
		Submodules []string `json:"submodules"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &checkBaseDoc); err != nil {
		t.Fatalf("check base json: %v in %q", err, out)
	}
	if checkBaseDoc.Decision != "none" || len(checkBaseDoc.Submodules) != 1 || checkBaseDoc.Submodules[0] != "vendor/lib" {
		t.Fatalf("check base summary = %+v", checkBaseDoc)
	}

	code, out, errOut = captureFindings(t, "coverage", "--cwd", dir, "--base", "main", "--json")
	if code != 3 {
		t.Fatalf("submodule-only coverage keeps nothing_to_cover exit 3: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var covDoc struct {
		State      string   `json:"state"`
		Submodules []string `json:"submodules"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &covDoc); err != nil {
		t.Fatalf("coverage json: %v in %q", err, out)
	}
	if covDoc.State != "nothing_to_cover" || len(covDoc.Submodules) != 1 || covDoc.Submodules[0] != "vendor/lib" {
		t.Fatalf("coverage summary = %+v", covDoc)
	}
	code, text, errOut = captureFindings(t, "coverage", "--cwd", dir, "--base", "main")
	if code != 3 || !strings.Contains(text, "vendor/lib") || !strings.Contains(text, "TSP must run inside it") {
		t.Fatalf("coverage submodule text: code=%d stdout=%q stderr=%q", code, text, errOut)
	}
}

func submoduleGitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{
		"-c", "user.email=t@t", "-c", "user.name=t", "-c", "protocol.file.allow=always",
	}, args...)...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}
