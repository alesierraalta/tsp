package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What a deploy script and a manifest do is what a program does: a shell script a deploy runs and the
// YAML that decides what ships (a workflow, a compose file, a k8s/helm manifest) change production
// behaviour. Before they counted, a pull request whose production change was deploy/ec2/x.sh plus
// .github/workflows/tests.yml read as "no production source is changed: nothing to check" — the same
// false negative #652 fixed for .sql, so the reviewer had to notice the change the gate had skipped.
func TestCheckCountsShellAndDeployManifestsAsProductionSource(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	for _, changed := range []string{
		"deploy/ec2/render-backend-env.sh",
		"scripts/lint.bash",
		".github/workflows/ci.yml",
		"deploy/backend.yaml",
		"k8s/api/deployment.yaml",
		"docker-compose.override.yml",
	} {
		t.Run(changed, func(t *testing.T) {
			dir := pathsRepo(t, "a.go")
			if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(changed)), 0o755); err != nil {
				t.Fatal(err)
			}
			writeIn(t, dir, changed, "changed\n")

			// The named-path answer a host asks for after a run: the file it touched owes a test.
			code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", changed, "--json")
			if code != 1 {
				t.Fatalf("%s owes a test: code=%d stdout=%q stderr=%q", changed, code, out, errOut)
			}
			if v := readVerdict(t, out); v.Decision == "none" || v.Decision == "" {
				t.Fatalf("%s must not read as nothing to check: %+v", changed, v)
			}

			// The default scope over a commit range, which is what CI reads.
			gitIn(t, dir, "add", "-A")
			gitIn(t, dir, "commit", "-qm", "the change")
			code, out, errOut = runCheckCapturing(t, "--cwd", dir, "--base", "HEAD~1", "--json")
			if code != 1 {
				t.Fatalf("a range whose only change is %s owes a test: code=%d stdout=%q stderr=%q", changed, code, out, errOut)
			}
			v := readVerdict(t, out)
			if v.Decision == "none" || v.Decision == "" {
				t.Fatalf("a range whose only change is %s must not read as nothing to check: %+v", changed, v)
			}
			if !strings.Contains(v.Debt, changed) {
				t.Fatalf("the range's debt must name the file it counted: %+v", v)
			}
		})
	}
}

// The rule is about what the file changes, never the extension: a document, a fixture and a data file
// that happen to be YAML still answer "nothing to check", because nothing they say ships or runs.
func TestCheckKeepsDocsFixturesAndDataYAMLOutOfProductionSource(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	for _, untouched := range []string{
		"docs/deploy.md",
		"testdata/x.yml",
		"tests/fixtures/x.yaml",
		"data/report.yml",
		"config/settings.yaml",
		".github/ISSUE_TEMPLATE/bug.yml",
	} {
		t.Run(untouched, func(t *testing.T) {
			dir := pathsRepo(t, "a.go")
			if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(untouched)), 0o755); err != nil {
				t.Fatal(err)
			}
			writeIn(t, dir, untouched, "note: nothing that ships\n")

			if code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", untouched); code != 0 || !strings.Contains(out, "nothing to check") {
				t.Fatalf("%s owes nothing: code=%d stdout=%q stderr=%q", untouched, code, out, errOut)
			}

			gitIn(t, dir, "add", "-A")
			gitIn(t, dir, "commit", "-qm", "the note")
			if code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--base", "HEAD~1"); code != 0 || !strings.Contains(out, "nothing to check") {
				t.Fatalf("a range whose only change is %s owes nothing: code=%d stdout=%q stderr=%q", untouched, code, out, errOut)
			}
		})
	}
}
