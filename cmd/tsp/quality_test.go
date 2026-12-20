package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// qualityBase is what the probe's fixtures commit first; qualityChange adds a sprawling function and a block
// copied inside the same change, so a probe that measures that change reports findings.
const qualityBase = "package app\n\nfunc Add(a, b int) int { return a + b }\n"

func qualityChange() string {
	block := "\tvalue := compute(input)\n\tstore(value)\n\ttotal += len(value)\n\tif total > limit {\n\t\treset(input)\n\t}\n"
	return "package app\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Sprawl(n int) int {\n\ttotal := 0\n\tfor i := 0; i < n; i++ {\n\t\tif i%2 == 0 {\n\t\t\tif i%3 == 0 {\n\t\t\t\tswitch i {\n\t\t\t\tcase 0:\n\t\t\t\t\ttotal++\n\t\t\t\tcase 1:\n\t\t\t\t\ttotal--\n\t\t\t\t}\n\t\t\t}\n\t\t}\n\t}\n\treturn total\n}\n\nfunc Copy() {\n" + block + block + "}\n"
}

// qualityRepo makes a repository whose only file is the base fixture, committed, and returns its root.
func qualityRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	verifyGit(t, dir, "init", "-q")
	verifyGit(t, dir, "config", "user.email", "test@example.com")
	verifyGit(t, dir, "config", "user.name", "test")
	writeGoFile(t, filepath.Join(dir, "app.go"), qualityBase)
	verifyGit(t, dir, "add", ".")
	verifyGit(t, dir, "commit", "-qm", "base")
	return dir
}

func writeGoFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestProbeQualityReportsOnARealChange drives the probe over a real repository: a complex function and a
// copied block inside the change exit 1, and a change the probe cannot measure exits 2 instead of passing.
// One fixture carries both violations on purpose: it proves the command wires the rules into an exit code.
// Each rule is pinned on its own in internal/quality (TestComplexityCountsOnlyWhatTheChangeTouches and its
// duplication sibling), so a rule breaking there fails there, not here.
func TestProbeQualityReportsOnARealChange(t *testing.T) {
	dir := qualityRepo(t)
	writeGoFile(t, filepath.Join(dir, "app.go"), qualityChange())

	if code := runProbeQuality([]string{"--cwd", dir, "--base", "HEAD"}); code != 1 {
		t.Fatalf("exit = %d, want 1 for a change with a complex function and a copied block", code)
	}

	// Only non-source markdown changed: nothing measurable, so the probe must refuse to report clean.
	writeGoFile(t, filepath.Join(dir, "NOTES.md"), "# notes\n")
	verifyGit(t, dir, "checkout", "--", "app.go")
	if code := runProbeQuality([]string{"--cwd", dir}); code != 2 {
		t.Fatalf("exit = %d, want 2 when the only changed file is not source", code)
	}
}

func TestProbeQualityLengthFlagsAndOutput(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	root := qualityRepo(t)
	var b strings.Builder
	b.WriteString("package app\n\nfunc Long() {\n")
	for i := 0; i < 6; i++ {
		b.WriteString("\t_ = 1\n")
	}
	b.WriteString("}\n")
	writeGoFile(t, filepath.Join(root, "app.go"), b.String())

	ctx, cancel := context.WithTimeout(context.Background(), cliChildTimeout)
	defer cancel()

	stdout, stderr, code := cliRun(t, ctx, root, bin, "", cliEnv(home, filepath.Dir(root), nil),
		"probe", "quality", "--cwd", root, "--base", "HEAD", "--max-function-lines", "5", "--max-file-lines", "7")
	if code != 1 {
		t.Fatalf("exit = %d, stdout %q, stderr %q: want 1 for function-length and file-length findings", code, stdout, stderr)
	}
	wantFile := "app.go:1 file-length — file is 10 lines (max 7): split it so a reader loads less"
	wantFunc := "app.go:3 function-length — function Long is 8 lines (max 5): split it so a reader loads less"
	if !strings.Contains(stdout, wantFile) {
		t.Fatalf("stdout %q does not contain %q", stdout, wantFile)
	}
	if !strings.Contains(stdout, wantFunc) {
		t.Fatalf("stdout %q does not contain %q", stdout, wantFunc)
	}
}

func TestProbeQualityHeuristicJSONAndText(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	root := qualityRepo(t)
	writeGoFile(t, filepath.Join(root, "app.go"), "package app\n\nfunc LongGo() {\n\t_ = 1\n\t_ = 1\n\t_ = 1\n\t_ = 1\n\t_ = 1\n}\n")
	writeGoFile(t, filepath.Join(root, "app.js"), "function longJS() {\n  let a = 1;\n  a += 1;\n  a += 1;\n  a += 1;\n  a += 1;\n  return a;\n}\n")

	ctx, cancel := context.WithTimeout(context.Background(), cliChildTimeout)
	defer cancel()

	stdout, stderr, code := cliRun(t, ctx, root, bin, "", cliEnv(home, filepath.Dir(root), nil),
		"probe", "quality", "--cwd", root, "--base", "HEAD", "--max-function-lines", "5", "--json")
	if code != 1 {
		t.Fatalf("exit = %d, stdout %q, stderr %q: want 1", code, stdout, stderr)
	}
	if !strings.Contains(stdout, `"heuristic":true`) {
		t.Fatalf("json stdout %q missing heuristic:true for non-Go finding", stdout)
	}
	// Go finding must omit heuristic.
	if strings.Contains(stdout, `"LongGo"`) && strings.Contains(stdout, `"heuristic":false`) {
		t.Fatalf("json stdout %q must omit heuristic for Go finding", stdout)
	}

	stdoutText, stderrText, codeText := cliRun(t, ctx, root, bin, "", cliEnv(home, filepath.Dir(root), nil),
		"probe", "quality", "--cwd", root, "--base", "HEAD", "--max-function-lines", "5")
	if codeText != 1 {
		t.Fatalf("exit = %d, stdout %q, stderr %q: want 1", codeText, stdoutText, stderrText)
	}
	if !strings.Contains(stdoutText, "(max 5, heuristic)") {
		t.Fatalf("text stdout %q missing (max 5, heuristic) marker", stdoutText)
	}
	if !strings.Contains(stdoutText, "function LongGo is 7 lines (max 5):") {
		t.Fatalf("text stdout %q changed Go finding format", stdoutText)
	}
}

// #502 S3: the probe analyses the repository its directory belongs to, or says the directory is not one. A
// --cwd inside a larger repository is analysed as that repository, whose change may name files the caller
// never mentioned, so the command says which repository it measured instead of reporting silently.
func TestProbeQualityNamesTheRepositoryAboveItsCwd(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	root := qualityRepo(t)
	writeGoFile(t, filepath.Join(root, "app.go"), qualityChange())
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cliChildTimeout)
	defer cancel()

	stdout, stderr, code := cliRun(t, ctx, sub, bin, "", cliEnv(home, filepath.Dir(root), nil), "probe", "quality", "--cwd", ".")
	if code != 1 {
		t.Fatalf("exit = %d, stdout %q, stderr %q: want 1, because the repository's change has findings", code, stdout, stderr)
	}
	want := "probe quality: analysed the repository at " + root + ", which contains " + sub
	if !strings.Contains(stderr, want) {
		t.Fatalf("stderr %q does not say %q: the probe measured a repository above the directory it was given without saying so", stderr, want)
	}

	// The directory is the repository's own root, so there is nothing above it to disclose.
	if _, stderr, code = cliRun(t, ctx, root, bin, "", cliEnv(home, filepath.Dir(root), nil), "probe", "quality", "--cwd", "."); code != 1 {
		t.Fatalf("exit = %d at the repository root (stderr %q), want 1 for the same change", code, stderr)
	}
	if strings.Contains(stderr, "analysed the repository at") {
		t.Fatalf("stderr %q names a repository above a directory that is the repository root", stderr)
	}
}

// #502 S2: a CLI test that says "no repository" gets it whatever the machine looks like. TMPDIR can itself sit
// inside another repository, and git then climbs from the temp directory into it: the probe reports that
// repository's change instead of refusing. The directory a test hands the child must be the top of what git
// may discover.
func TestProbeQualityIgnoresTheRepositoryItsCwdSitsIn(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	root := qualityRepo(t)
	// The change the probe would report if it walked up to the repository planted above the directory.
	writeGoFile(t, filepath.Join(root, "app.go"), qualityChange())
	child := filepath.Join(root, "tmp", "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := telemetryRunIn(t, child, bin, home, "", nil, "probe", "quality", "--cwd", child)
	if code != 2 || !strings.Contains(stderr, "not a git repository") {
		t.Fatalf("exit = %d, stdout %q, stderr %q: want 2 and \"not a git repository\", because %s is not a repository even though the one above it at %s has findings",
			code, stdout, stderr, child, root)
	}
}

// An inherited GIT_DIR is the other way a temp directory turns into a repository: the variable names a
// repository outright, whatever a discovery ceiling says, so the child must not inherit the test's own GIT_*
// repository variables.
func TestProbeQualityIgnoresAnInheritedGitDir(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	root := qualityRepo(t)
	writeGoFile(t, filepath.Join(root, "app.go"), qualityChange())
	child := filepath.Join(root, "tmp", "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(root, ".git"))

	stdout, stderr, code := telemetryRunIn(t, child, bin, home, "", nil, "probe", "quality", "--cwd", child)
	if code != 2 || !strings.Contains(stderr, "not a git repository") {
		t.Fatalf("exit = %d, stdout %q, stderr %q: want 2 and \"not a git repository\", because GIT_DIR belongs to the test's environment, not to the directory the child was given",
			code, stdout, stderr)
	}
}
