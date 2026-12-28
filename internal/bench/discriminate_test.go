package bench

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A synthetic case whose "suite" is a shell script: src.txt holds one line per defect and each
// test under tests/ greps for the fixed line. No toolchain beyond sh is needed.
func shellCase(t *testing.T) (caseDir string, key Key) {
	t.Helper()
	caseDir = t.TempDir()
	files := map[string]string{
		"fixture/src.txt":        "D1=bug\nD2=bug\n",
		"fixture/run-tests.sh":   "for f in tests/*.sh; do [ -e \"$f\" ] || continue; sh \"$f\" || exit 1; done\nexit 0\n",
		"fixture/tests/happy.sh": "grep -q D1= src.txt\n",
		"fix/all/src.txt":        "D1=ok\nD2=ok\n",
		"fix/keep-D1/src.txt":    "D1=bug\nD2=ok\n",
		"fix/keep-D2/src.txt":    "D1=ok\nD2=bug\n",
	}
	for p, c := range files {
		full := filepath.Join(caseDir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	key = Key{ID: "fake", Suite: "sh run-tests.sh", Defects: []Defect{{ID: "D1", File: "src.txt", Line: 1}, {ID: "D2", File: "src.txt", Line: 2}}}
	return caseDir, key
}

// agentWorkspace copies the fixture and adds the agent's files on top.
func agentWorkspace(t *testing.T, caseDir string, agentFiles map[string]string) string {
	t.Helper()
	ws := t.TempDir()
	if err := copyTree(filepath.Join(caseDir, FixtureDir), ws); err != nil {
		t.Fatal(err)
	}
	for p, c := range agentFiles {
		full := filepath.Join(ws, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

func TestDiscriminate(t *testing.T) {
	if testing.Short() {
		t.Skip("runs sh")
	}
	caseDir, key := shellCase(t)
	cases := []struct {
		name       string
		agentFiles map[string]string
		wantAll    bool
		wantCaught map[string]bool
		wantTests  int
	}{
		{
			name:       "a test that is red only while D1 remains catches D1 and not D2",
			agentFiles: map[string]string{"tests/d1.sh": "grep -q D1=ok src.txt\n"},
			wantAll:    true, wantCaught: map[string]bool{"D1": true, "D2": false}, wantTests: 1,
		},
		{
			name:       "tests for both defects catch both",
			agentFiles: map[string]string{"tests/d1.sh": "grep -q D1=ok src.txt\n", "tests/d2.sh": "grep -q D2=ok src.txt\n"},
			wantAll:    true, wantCaught: map[string]bool{"D1": true, "D2": true}, wantTests: 2,
		},
		{
			name:       "a test that fails on the fixed code proves nothing",
			agentFiles: map[string]string{"tests/broken.sh": "exit 1\n"},
			wantAll:    false, wantCaught: map[string]bool{"D1": false, "D2": false}, wantTests: 1,
		},
		{
			name:       "no test files means nothing caught",
			agentFiles: map[string]string{"src.txt": "D1=ok\nD2=ok\n"},
			wantAll:    true, wantCaught: map[string]bool{"D1": false, "D2": false}, wantTests: 0,
		},
		{
			name:       "a source change by the agent is not carried into the check",
			agentFiles: map[string]string{"src.txt": "D1=ok\nD2=ok\n", "tests/d1.sh": "grep -q D1=ok src.txt\n"},
			wantAll:    true, wantCaught: map[string]bool{"D1": true, "D2": false}, wantTests: 1,
		},
		{
			name:       "a test that passes everywhere catches nothing",
			agentFiles: map[string]string{"tests/weak.sh": "grep -q D1= src.txt\n"},
			wantAll:    true, wantCaught: map[string]bool{"D1": false, "D2": false}, wantTests: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ws := agentWorkspace(t, caseDir, tc.agentFiles)
			got := Discriminate(caseDir, ws, key, 30*time.Second)
			if !got.Checked {
				t.Fatalf("not checked: %v", got.Notes)
			}
			if len(got.TestFiles) != tc.wantTests {
				t.Fatalf("test files = %v, want %d", got.TestFiles, tc.wantTests)
			}
			if tc.wantTests > 0 && got.AllGreen != tc.wantAll {
				t.Fatalf("all green = %v, want %v (%v)", got.AllGreen, tc.wantAll, got.Notes)
			}
			for id, want := range tc.wantCaught {
				if got.Caught[id] != want {
					t.Fatalf("caught[%s] = %v, want %v (%v)", id, got.Caught[id], want, got.Notes)
				}
			}
		})
	}
}

func TestDiscriminateWithoutFixedVersion(t *testing.T) {
	caseDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(caseDir, FixtureDir), 0o755); err != nil {
		t.Fatal(err)
	}
	got := Discriminate(caseDir, t.TempDir(), Key{ID: "x", Defects: []Defect{{ID: "D1"}}}, time.Second)
	if got.Checked {
		t.Fatal("checked without fix/all")
	}
}

// goControl is a clean control with a Go suite, and an agent workspace holding the given files on top of it.
func goControl(t *testing.T, agentFiles map[string]string) (caseDir, ws string, key Key) {
	t.Helper()
	if testing.Short() {
		t.Skip("runs go test")
	}
	caseDir = t.TempDir()
	fixture := filepath.Join(caseDir, FixtureDir)
	if err := os.MkdirAll(fixture, 0o755); err != nil {
		t.Fatal(err)
	}
	for p, c := range map[string]string{"go.mod": "module control\n\ngo 1.22\n", "app.go": "package control\n"} {
		if err := os.WriteFile(filepath.Join(fixture, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return caseDir, agentWorkspace(t, caseDir, agentFiles), Key{ID: "clean", Control: ControlClean, Suite: "go test ./..."}
}

const greenGoTest = "package control\n\nimport \"testing\"\n\nfunc TestGreen(t *testing.T) {}\n"

func TestDiscriminateControlCountsAndNamesRedTests(t *testing.T) {
	caseDir, ws, key := goControl(t, map[string]string{
		"green_test.go": greenGoTest,
		"red_test.go":   "package control\n\nimport \"testing\"\n\nfunc TestRed(t *testing.T) { t.Fatal(\"unfounded\") }\n",
	})
	got := Discriminate(caseDir, ws, key, time.Minute)
	if !got.Checked || got.BrokenTests != 1 || len(got.RedTests) != 1 || !strings.Contains(got.RedTests[0], "TestRed") {
		t.Fatalf("checked = %v, broken = %d, red = %v (%v), want one checked red test TestRed", got.Checked, got.BrokenTests, got.RedTests, got.Notes)
	}
}

func TestDiscriminateControlWithoutAgentTestsReadsZero(t *testing.T) {
	caseDir, ws, key := goControl(t, nil)
	got := Discriminate(caseDir, ws, key, time.Minute)
	if !got.Checked || got.BrokenTests != 0 {
		t.Fatalf("checked = %v, broken = %d (%v), want a checked zero", got.Checked, got.BrokenTests, got.Notes)
	}
	if notes := strings.Join(got.Notes, "; "); strings.Contains(notes, "fix/all") {
		t.Fatalf("notes = %q, clean control must not report missing fix/all", notes)
	}
}

func TestDiscriminateControlThatCannotRunIsNotChecked(t *testing.T) {
	for _, tc := range []struct {
		name, suite string
		agentFiles  map[string]string
	}{
		{"the suite cannot start", "tsp-no-such-runner", map[string]string{"green_test.go": greenGoTest}},
		{"a test file is not compiled", "go test ./...", map[string]string{"tagged_test.go": "//go:build never\n\n" + greenGoTest}},
		{"a package does not build", "go test ./...", map[string]string{"green_test.go": greenGoTest, "sub/bad_test.go": "package sub\n\nfunc broken( {\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caseDir, ws, key := goControl(t, tc.agentFiles)
			key.Suite = tc.suite
			got := Discriminate(caseDir, ws, key, time.Minute)
			if got.Checked || len(got.Notes) == 0 {
				t.Fatalf("checked = %v, broken = %d, notes = %q, want not checked with a reason", got.Checked, got.BrokenTests, got.Notes)
			}
		})
	}
}

func TestDiscriminateSingleDefectUsesThePristineFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("runs sh")
	}
	caseDir, key := shellCase(t)
	// One defect, no keep-D1 directory: the pristine fixture is the variant where D1 remains.
	_ = os.RemoveAll(filepath.Join(caseDir, "fix", "keep-D1"))
	_ = os.RemoveAll(filepath.Join(caseDir, "fix", "keep-D2"))
	key.Defects = key.Defects[:1]
	ws := agentWorkspace(t, caseDir, map[string]string{"tests/d1.sh": "grep -q D1=ok src.txt\n"})
	got := Discriminate(caseDir, ws, key, 30*time.Second)
	if !got.Caught["D1"] {
		t.Fatalf("D1 not caught: %v", got.Notes)
	}
}

func TestDiscriminateMultiDefectWithoutKeepVariantIsUncheckable(t *testing.T) {
	if testing.Short() {
		t.Skip("runs sh")
	}
	caseDir, key := shellCase(t)
	_ = os.RemoveAll(filepath.Join(caseDir, "fix", "keep-D2"))
	ws := agentWorkspace(t, caseDir, map[string]string{"tests/d2.sh": "grep -q D2=ok src.txt\n"})
	got := Discriminate(caseDir, ws, key, 30*time.Second)
	if got.Caught["D2"] {
		t.Fatal("D2 credited without a keep-D2 variant")
	}
	if len(got.Notes) == 0 {
		t.Fatal("missing variant not reported")
	}
}

func TestIsTestFile(t *testing.T) {
	yes := []string{"test/x.js", "__tests__/y.tsx", "src/a.test.js", "src/a.spec.ts", "pkg/a_test.go", "spec/z_spec.rb", "tests/test_x.py",
		// node --test runs these by default, so a suite may keep its tests in them.
		"test.js", "pkg/test.mjs", "src/a-test.js", "src/a_test.cjs", "src/test-a.js", "backend/tests/test_core.py"}
	no := []string{"src/a.js", "config.go", "docs/testing/test-plan.md", "node_modules/x/test/a.js", ".git/hooks/test", "testdata/a.txt", "tests/a.sh", "tests/README.md", "tests/helpers.py", "tests/fixtures/run.sh",
		"src/latest.js", "src/contest.js", "src/testing.js",
		// An installed package's own tests, whatever the environment holding them is called.
		".conda/lib/python3.13/site-packages/pkg/tests/test_x.py", "env/lib/python3.13/site-packages/pkg/test_y.py",
		"x/dist-packages/pkg/tests/test_z.py", "__pypackages__/3.13/lib/p/tests/test_m.py"}
	for _, p := range yes {
		if !isTestFile(p) {
			t.Errorf("%s should be a test file", p)
		}
	}
	for _, p := range no {
		if isTestFile(p) {
			t.Errorf("%s should not be a test file", p)
		}
	}
}

// S1: the suite inferred from a round's changed tests never lists an ignored workspace's packages.
// A benchmark's copied repositories made `tsp findings record` fail with a suite the module does
// not build, while a round whose only witness is ignored must still get a suite to report it.
func TestInferRedCheckSuiteSkipsIgnoredWorkspaces(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	write(".gitignore", "results/\n")
	write("go.mod", "module example.invalid/sample\n\ngo 1.22\n")
	// A copied repository carries its own module: that is what makes it not a package of this one.
	write("results/copy/go.mod", "module copy\n")
	write("pkg/a_test.go", "package pkg\n")
	run("add", "-A")
	run("commit", "-qm", "base")

	suite, err := inferRedCheckSuite(root, []string{"pkg/a_test.go", "results/copy/a_test.go"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "go test -count=1 ./pkg"; suite != want {
		t.Fatalf("suite = %q, want %q", suite, want)
	}

	only := "results/copy/a_test.go"
	suite, err = inferRedCheckSuite(root, []string{only})
	if err != nil {
		t.Fatal(err)
	}
	if want := "go test -count=1 ./results/copy"; suite != want {
		t.Fatalf("suite = %q, want %q for a round whose only witness is ignored", suite, want)
	}
}

// S3: a Go suite the cap cuts mid-run keeps the outcomes the parser actually reported and is scored by
// the rule that already existed. The differential is the disposable case from the #499 relay: the
// defect-side run finishes TestACompleted and is killed inside TestBWaits, so every test that reported
// passed and nothing named a failure. A defect is then not caught, exactly as on origin/main: the
// timeout is reported to the gate, not turned into a catch of a test that never reported.
func TestDiscriminateGoTimeoutKeepsTheReportedOutcomes(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	caseDir := t.TempDir()
	files := map[string]string{
		"fixture/go.mod":     "module example.invalid/observe\n\ngo 1.21\n",
		"fixture/observe.go": "package observe\n\nconst fixed = false\n",
		"fix/all/observe.go": "package observe\n\nconst fixed = true\n",
	}
	for p, c := range files {
		full := filepath.Join(caseDir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	key := Key{ID: "go", Suite: "go test -count=1 .", Defects: []Defect{{ID: "D1", File: "observe.go", Line: 3}}}
	ws := agentWorkspace(t, caseDir, map[string]string{"app_test.go": "package observe\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestACompleted(t *testing.T) {}\n\nfunc TestBWaits(t *testing.T) {\n\tif !fixed {\n\t\ttime.Sleep(time.Minute)\n\t}\n}\n"})
	got := Discriminate(caseDir, ws, key, 4*time.Second)
	// Control: the case was checked, both tests are green on the fully fixed code and the defective
	// variant really was run, so the verdict below answers evidence the run did produce.
	if !got.Checked || !got.AllGreen || got.Attempts["D1"] == 0 {
		t.Fatalf("checked = %v, all green = %v, attempts = %v (notes = %v)", got.Checked, got.AllGreen, got.Attempts, got.Notes)
	}
	if len(got.TestFiles) != 1 || got.TestFiles[0] != "app_test.go" {
		t.Fatalf("test files = %v, want [app_test.go]", got.TestFiles)
	}
	if got.Caught["D1"] {
		t.Fatalf("D1 caught by %v: a run the cap cut reported a pass for every test it named, and the test it cut never reported", got.CaughtBy["D1"])
	}
	if by := got.CaughtBy["D1"]; len(by) != 0 {
		t.Fatalf("caught by = %v, want no attribution", by)
	}
}
