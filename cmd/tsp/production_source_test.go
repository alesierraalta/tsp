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
		// A compose file that runs for tests is the change, not a test: the manifest rule is about what
		// the file does, so the .test./.spec. filename veto must not shadow it.
		"docker-compose.test.yml",
		"compose.test.yml",
		"compose.spec.yaml",
		"helm/app/values.test.yaml",
		"k8s/a.test.yml",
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

// A caller spells a path the way its shell or its host did, and `--paths ./.github/workflows/ci.yml` is
// the same file as `.github/workflows/ci.yml`. The deploy rule is anchored to the path's first segment,
// so a leading `./` used to defeat it and answered "nothing to check" for the file just named.
func TestCheckNormalizesANamedPathBeforeMatching(t *testing.T) {
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	t.Setenv("TSP_HOME", t.TempDir())
	const change = ".github/workflows/ci.yml"
	dir := pathsRepo(t, "a.go")
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(change)), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, dir, change, "on: push\n")

	for _, spelled := range []string{"./" + change, ".//" + change, change} {
		code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", spelled, "--json")
		if code != 1 {
			t.Fatalf("--paths %s owes a test: code=%d stdout=%q stderr=%q", spelled, code, out, errOut)
		}
		if v := readVerdict(t, out); v.Decision == "none" || v.Decision == "" {
			t.Fatalf("--paths %s must not read as nothing to check: %+v", spelled, v)
		}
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
		// A manifest shaped like one, in a tree that is documentation or a sample: it ships nothing, so
		// the deploy tree's name inside it does not make it production source.
		"docs/k8s/x.yaml",
		"examples/helm/values.yaml",
		"samples/deploy/x.yml",
		// A manifest kept as a fixture: the Pi host has always treated testdata/ as a test tree, and the gate
		// now agrees for the manifest rule (#684).
		"testdata/k8s/deployment.yaml",
		"testdata/compose.yml",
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
