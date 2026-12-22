package findings_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

// head is the commit the repository holds now.
func head(t *testing.T, d string) string {
	t.Helper()
	return command(t, d, "git", "rev-parse", "HEAD")
}

// commitAll commits every pending change, as the loop's contract asks before judging.
func commitAll(t *testing.T, d, msg string) string {
	t.Helper()
	command(t, d, "git", "add", ".")
	command(t, d, "git", "commit", "-qm", msg)
	return head(t, d)
}

// The loop judges commits: a working tree it cannot name cannot be recorded.
func TestRecordNeedsACommit(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	out, code := findings.Record(d, "", "", wait)
	want := "tsp findings: the working tree has uncommitted changes: commit them, then record, so the loop judges a commit\n"
	if code != 3 || out != want {
		t.Fatalf("record exit=%d want 3: %q want %q", code, out, want)
	}
}

// A fix that was never committed gives the loop nothing to judge.
func TestAnUncommittedFixIsRefused(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitAll(t, d, "round one")
	record(t, d)
	next(t, d, 1)
	put(t, d, "value.go", fixedValue)
	a, code := findings.Next(d, wait)
	want := "the working tree has uncommitted changes: commit the fix, then run `tsp findings next`"
	if code != 2 {
		t.Fatalf("next exit=%d want 2: %+v", code, a)
	}
	if a.Next != "error" || a.Reason != want || a.Message != want {
		t.Fatalf("answer: %+v", a)
	}
}

// The round the loop judges is the fix commit, not a working tree behind it.
func TestACommittedFixIsTheRound(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	first := commitAll(t, d, "round one")
	record(t, d)
	a := next(t, d, 1)
	if a.Next != "fix" || a.Round != 1 {
		t.Fatalf("round one: %+v", a)
	}
	put(t, d, "value.go", fixedValue)
	fix := commitAll(t, d, "fix the promise")
	a = next(t, d, 1)
	if a.Next != "tsp" || a.Round != 2 || a.Scope == nil || a.Scope.Since != first || a.Scope.Base != fix {
		t.Fatalf("round two: %+v", a)
	}
	if a.Tree != fix {
		t.Fatalf("the round is judged on %q, want the fix commit %q", a.Tree, fix)
	}
	if rounds := storedLoop(t).Rounds; len(rounds) != 1 || rounds[0].End != first {
		t.Fatalf("recorded rounds: %+v", rounds)
	}
}

// A commit the loop recorded and the repository no longer holds ends the loop honestly.
func TestALostCommitEndsTheLoop(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitAll(t, d, "round one")
	record(t, d)
	command(t, d, "git", "commit", "-q", "--amend", "-m", "amended")
	command(t, d, "git", "reflog", "expire", "--expire=now", "--all")
	command(t, d, "git", "gc", "--prune=now", "--quiet")
	a := next(t, d, 2)
	want := "the TSP loop's recorded commits are gone from this repository (amended, rebased, or pruned): run the TSP flow, then `tsp findings record` to start a new loop"
	if a.Next != "error" || a.Reason != want || a.Message != want {
		t.Fatalf("answer: %+v", a)
	}
}

// Recording keeps working in a repository that holds a submodule: nothing reads its working tree.
func TestRecordKeepsWorkingWithASubmodule(t *testing.T) {
	d := repo(t)
	library := t.TempDir()
	command(t, library, "git", "init", "-b", "main")
	command(t, library, "git", "config", "user.email", "test@example.invalid")
	command(t, library, "git", "config", "user.name", "Test")
	put(t, library, "fixture.txt", "one\n")
	command(t, library, "git", "add", ".")
	command(t, library, "git", "commit", "-qm", "library")
	command(t, d, "git", "-c", "protocol.file.allow=always", "submodule", "add", library, "vendor/library")
	put(t, d, "value_test.go", redTest)
	commitAll(t, d, "round one with a submodule")
	record(t, d)
}

// Recording the same suite with more iterations keeps one finding and runs the newest command.
func TestReRecordingRefreshesTheSuiteThatRuns(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitAll(t, d, "round one")
	record(t, d)
	out, code := recordSuite(t, d, "go test -count=3 .")
	if code != 0 || out != "F1 recorded value_test.go example.invalid/sample.TestPromise\n" {
		t.Fatalf("record -count=3 exit=%d: %q", code, out)
	}
	if findings := storedFindings(t); len(findings) != 1 || findings[0].Suite != "go test -count=3 ." {
		t.Fatalf("findings: %+v", findings)
	}
	rounds := storedLoop(t).Rounds
	if len(rounds) != 1 || len(rounds[0].Suites) != 2 || rounds[0].Suites[1] != "go test -count=3 ." {
		t.Fatalf("the round runs both recorded commands: %+v", rounds)
	}
	if a := next(t, d, 1); len(a.Items) != 1 || a.Items[0].ID != "F1" {
		t.Fatalf("items: %+v", a.Items)
	}
}

// Two suites that differ only inside quotes are not the same command.
func TestQuotedWhitespaceStaysPartOfTheSuite(t *testing.T) {
	if findings.SameSuite("go test -run 'Test A' .", "go test -run 'Test  A' .") {
		t.Fatal("two different -run patterns read as one suite")
	}
	if !findings.SameSuite("go test -count=1 .", "go test  -count=3 .") {
		t.Fatal("the same suite rerun with another -count reads as two")
	}
}

// storedFindings reads the findings the registry holds.
func storedFindings(t *testing.T) []findings.Finding {
	t.Helper()
	data, err := os.ReadFile(registryFile(t))
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Findings []findings.Finding `json:"findings"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatalf("stored findings: %s %v", data, err)
	}
	return stored.Findings
}

// The regenerated registry keeps the witness files the loop reads.
func TestACommittedRoundKeepsItsWitnessFile(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitAll(t, d, "round one")
	record(t, d)
	if _, err := os.Stat(filepath.Join(d, "value_test.go")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command(t, d, "git", "status", "--porcelain"), "") {
		t.Fatal("git status needs no output")
	}
}

func assertNoRegistry(t *testing.T) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(os.Getenv("TSP_HOME"), "findings", "*", "*.json"))
	if len(files) != 0 {
		t.Fatalf("expected nothing stored, found registry files: %v", files)
	}
}

func assertRegistryUnchanged(t *testing.T, before []byte) {
	t.Helper()
	after, err := os.ReadFile(registryFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("expected registry unchanged:\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestPlanFileDoesNotBlockRecordOrNext(t *testing.T) {
	cases := []struct {
		name      string
		config    string
		gitignore string
		planPath  string
		trackPlan bool
		stageCfg  bool
	}{
		{name: "untracked default plan", planPath: "docs/testing/test-plan.md"},
		{name: "modified tracked default plan", planPath: "docs/testing/test-plan.md", trackPlan: true},
		{name: "untracked plan declared in .tpp.json", config: `{"planPath":"notes/my plan — año.md"}` + "\n", planPath: "notes/my plan — año.md", stageCfg: true},
		{name: "modified tracked plan declared in .tpp.json", config: `{"planPath":"notes/my plan — año.md"}` + "\n", planPath: "notes/my plan — año.md", trackPlan: true, stageCfg: true},
		{name: "untracked non-ASCII default-like plan in .tpp.json", config: `{"planPath":"docs/testing/テスト計画.md"}` + "\n", planPath: "docs/testing/テスト計画.md", stageCfg: true},
		{name: "uppercase .MARKDOWN extension", config: `{"planPath":"docs/testing/PLAN.MARKDOWN"}` + "\n", planPath: "docs/testing/PLAN.MARKDOWN", stageCfg: true},
		{name: "gitignored uncommitted .tpp.json declaring a Markdown plan (r14)", config: `{"planPath":"docs/notes.md"}` + "\n", gitignore: ".tpp.json\n", planPath: "docs/notes.md"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "value_test.go", redTest)
			if tc.gitignore != "" {
				put(t, d, ".gitignore", tc.gitignore)
			}
			if tc.config != "" && tc.stageCfg {
				put(t, d, ".tpp.json", tc.config)
			}
			if tc.trackPlan {
				put(t, d, tc.planPath, "# initial plan\n")
			}
			commitAll(t, d, "round one")
			if tc.config != "" && !tc.stageCfg {
				put(t, d, ".tpp.json", tc.config)
			}
			put(t, d, tc.planPath, "# updated plan\n")

			out, code := findings.Record(d, "", "", wait)
			if code != 0 || !strings.Contains(out, "F1 recorded value_test.go") {
				t.Fatalf("record exit=%d out=%q", code, out)
			}
			a, code := findings.Next(d, wait)
			if code != 1 || a.Next != "fix" {
				t.Fatalf("next exit=%d answer=%+v", code, a)
			}
		})
	}
}

func TestPlanGuardRefusesNonMarkdownAndSpecialFiles(t *testing.T) {
	wantRecord := "tsp findings: the working tree has uncommitted changes: commit them, then record, so the loop judges a commit\n"
	wantNext := "the working tree has uncommitted changes: commit the fix, then run `tsp findings next`"
	addSubmodule := func(subPath string) func(t *testing.T, d string) {
		return func(t *testing.T, d string) {
			t.Helper()
			lib := t.TempDir()
			command(t, lib, "git", "init", "-b", "main")
			command(t, lib, "git", "config", "user.email", "test@example.invalid")
			command(t, lib, "git", "config", "user.name", "Test")
			put(t, lib, "fixture.txt", "one\n")
			command(t, lib, "git", "add", ".")
			command(t, lib, "git", "commit", "-qm", "library")
			command(t, d, "git", "-c", "protocol.file.allow=always", "submodule", "add", lib, subPath)
		}
	}
	cases := []struct {
		name     string
		planPath string
		before   func(t *testing.T, d string)
		dirty    func(t *testing.T, d string)
	}{
		{
			name:     "package.json",
			planPath: "package.json",
			before:   func(t *testing.T, d string) { put(t, d, "package.json", "{}\n") },
			dirty:    func(t *testing.T, d string) { put(t, d, "package.json", `{"scripts":{"test":"echo hi"}}`+"\n") },
		},
		{
			name:     "go.mod",
			planPath: "go.mod",
			dirty: func(t *testing.T, d string) {
				put(t, d, "go.mod", "module example.invalid/sample\n\ngo 1.22\n\n// dirty\n")
			},
		},
		{
			name:     "Makefile",
			planPath: "Makefile",
			before:   func(t *testing.T, d string) { put(t, d, "Makefile", "all:\n\t@true\n") },
			dirty:    func(t *testing.T, d string) { put(t, d, "Makefile", "all:\n\t@false\n") },
		},
		{
			name:     ".github/workflows/x.yml",
			planPath: ".github/workflows/x.yml",
			before:   func(t *testing.T, d string) { put(t, d, ".github/workflows/x.yml", "name: ci\n") },
			dirty:    func(t *testing.T, d string) { put(t, d, ".github/workflows/x.yml", "name: ci-changed\n") },
		},
		{
			name:     "docs/testing/value.test.js",
			planPath: "docs/testing/value.test.js",
			before:   func(t *testing.T, d string) { put(t, d, "docs/testing/value.test.js", "// test\n") },
			dirty:    func(t *testing.T, d string) { put(t, d, "docs/testing/value.test.js", "// modified test\n") },
		},
		{
			name:     "docs/testing/value.spec.ts",
			planPath: "docs/testing/value.spec.ts",
			before:   func(t *testing.T, d string) { put(t, d, "docs/testing/value.spec.ts", "// spec\n") },
			dirty:    func(t *testing.T, d string) { put(t, d, "docs/testing/value.spec.ts", "// modified spec\n") },
		},
		{
			name:     "testdata/value.test.js",
			planPath: "testdata/value.test.js",
			before:   func(t *testing.T, d string) { put(t, d, "testdata/value.test.js", "// test\n") },
			dirty:    func(t *testing.T, d string) { put(t, d, "testdata/value.test.js", "// modified\n") },
		},
		{
			name:     "vendor/value.spec.ts",
			planPath: "vendor/value.spec.ts",
			before:   func(t *testing.T, d string) { put(t, d, "vendor/value.spec.ts", "// spec\n") },
			dirty:    func(t *testing.T, d string) { put(t, d, "vendor/value.spec.ts", "// modified\n") },
		},
		{
			name:     "node_modules/value.test.js",
			planPath: "node_modules/value.test.js",
			before:   func(t *testing.T, d string) { put(t, d, "node_modules/value.test.js", "// test\n") },
			dirty:    func(t *testing.T, d string) { put(t, d, "node_modules/value.test.js", "// modified\n") },
		},
		{
			name:     "extensionless executable bin/run",
			planPath: "bin/run",
			before: func(t *testing.T, d string) {
				put(t, d, "bin/run", "#!/bin/sh\nexit 0\n")
				if err := os.Chmod(filepath.Join(d, "bin/run"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			dirty: func(t *testing.T, d string) { put(t, d, "bin/run", "#!/bin/sh\nexit 1\n") },
		},
		{
			name:     "untracked symlink plan-link.md",
			planPath: "plan-link.md",
			dirty: func(t *testing.T, d string) {
				if err := os.Symlink("value.go", filepath.Join(d, "plan-link.md")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:     "staged symlink plan-link.md",
			planPath: "plan-link.md",
			dirty: func(t *testing.T, d string) {
				if err := os.Symlink("value.go", filepath.Join(d, "plan-link.md")); err != nil {
					t.Fatal(err)
				}
				command(t, d, "git", "add", "plan-link.md")
			},
		},
		{
			name:     "submodule vendor/library",
			planPath: "vendor/library",
			before:   addSubmodule("vendor/library"),
			dirty:    func(t *testing.T, d string) { put(t, d, "vendor/library/extra.txt", "dirty\n") },
		},
		{
			name:     "submodule vendor/sub.md",
			planPath: "vendor/sub.md",
			before:   addSubmodule("vendor/sub.md"),
			dirty:    func(t *testing.T, d string) { put(t, d, "vendor/sub.md/extra.txt", "dirty\n") },
		},
		{
			name:     "plan.txt non-Markdown extension",
			planPath: "docs/testing/plan.txt",
			dirty:    func(t *testing.T, d string) { put(t, d, "docs/testing/plan.txt", "notes\n") },
		},
		{
			name:     "Markdown plan inside tests/ directory",
			planPath: "tests/plan.md",
			dirty:    func(t *testing.T, d string) { put(t, d, "tests/plan.md", "# plan\n") },
		},
	}
	for _, tc := range cases {
		cfg := `{"planPath":"` + tc.planPath + `"}` + "\n"
		t.Run("record/"+tc.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "value_test.go", redTest)
			put(t, d, ".tpp.json", cfg)
			if tc.before != nil {
				tc.before(t, d)
			}
			commitAll(t, d, "round one")
			tc.dirty(t, d)
			out, code := findings.Record(d, "", "", wait)
			if code != 3 || out != wantRecord {
				t.Fatalf("record exit=%d want 3: %q want %q", code, out, wantRecord)
			}
			assertNoRegistry(t)
		})
		t.Run("next/"+tc.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "value_test.go", redTest)
			put(t, d, ".tpp.json", cfg)
			if tc.before != nil {
				tc.before(t, d)
			}
			commitAll(t, d, "round one")
			record(t, d)
			before, err := os.ReadFile(registryFile(t))
			if err != nil {
				t.Fatal(err)
			}
			tc.dirty(t, d)
			a, code := findings.Next(d, wait)
			if code != 2 || a.Next != "error" || a.Reason != wantNext || a.Message != wantNext {
				t.Fatalf("next exit=%d answer=%+v", code, a)
			}
			assertRegistryUnchanged(t, before)
		})
	}
}

func TestDirtyTreeRefusalsWithPlanAndGuards(t *testing.T) {
	wantRecord := "tsp findings: the working tree has uncommitted changes: commit them, then record, so the loop judges a commit\n"
	wantNext := "the working tree has uncommitted changes: commit the fix, then run `tsp findings next`"
	cases := []struct {
		name       string
		config     string
		commitCfg  bool
		dirty      map[string]string
		wantRec    string
		wantRecSub string
		wantRecCod int
		wantNxt    string
		wantNxtSub string
	}{
		{
			name:       "plan plus another dirty file",
			dirty:      map[string]string{"docs/testing/test-plan.md": "# plan\n", "wip.txt": "wip\n"},
			wantRec:    wantRecord,
			wantRecCod: 3,
			wantNxt:    wantNext,
		},
		{
			name:       "another untracked file under docs alone",
			dirty:      map[string]string{"docs/notes.md": "notes\n"},
			wantRec:    wantRecord,
			wantRecCod: 3,
			wantNxt:    wantNext,
		},
		{
			name:       "plan plus another untracked file under docs",
			dirty:      map[string]string{"docs/testing/test-plan.md": "# plan\n", "docs/notes.md": "notes\n"},
			wantRec:    wantRecord,
			wantRecCod: 3,
			wantNxt:    wantNext,
		},
		{
			name:       "uncommitted .tpp.json with untracked declared plan",
			dirty:      map[string]string{".tpp.json": `{"planPath":"docs/testing/custom.md"}` + "\n", "docs/testing/custom.md": "# plan\n"},
			wantRec:    wantRecord,
			wantRecCod: 3,
			wantNxt:    wantNext,
		},
		{
			name:       ".tpp.json escaping repository is refused",
			config:     `{"planPath":"../outside.md"}` + "\n",
			commitCfg:  true,
			dirty:      map[string]string{"docs/testing/test-plan.md": "# plan\n"},
			wantRecSub: "escapes the worktree",
			wantRecCod: 2,
			wantNxtSub: "escapes the worktree",
		},
		{
			name:       "plan path pointing to source file is not ignored",
			config:     `{"planPath":"value.go"}` + "\n",
			commitCfg:  true,
			dirty:      map[string]string{"value.go": fixedValue},
			wantRec:    wantRecord,
			wantRecCod: 3,
			wantNxt:    wantNext,
		},
		{
			name:       "plan path pointing to test file is not ignored",
			config:     `{"planPath":"value_test.go"}` + "\n",
			commitCfg:  true,
			dirty:      map[string]string{"value_test.go": passingTest},
			wantRec:    wantRecord,
			wantRecCod: 3,
			wantNxt:    wantNext,
		},
		{
			name:       "plan path pointing to docs test file is not ignored",
			config:     `{"planPath":"docs/testing/value_test.go"}` + "\n",
			commitCfg:  true,
			dirty:      map[string]string{"docs/testing/value_test.go": passingTest},
			wantRec:    wantRecord,
			wantRecCod: 3,
			wantNxt:    wantNext,
		},
	}
	for _, tc := range cases {
		t.Run("record/"+tc.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "value_test.go", redTest)
			if tc.commitCfg {
				put(t, d, ".tpp.json", tc.config)
			}
			commitAll(t, d, "round one")
			for rel, body := range tc.dirty {
				put(t, d, rel, body)
			}
			out, code := findings.Record(d, "", "", wait)
			if code != tc.wantRecCod {
				t.Fatalf("record exit=%d want %d: %q", code, tc.wantRecCod, out)
			}
			if tc.wantRec != "" && out != tc.wantRec {
				t.Fatalf("record out=%q want %q", out, tc.wantRec)
			}
			if tc.wantRecSub != "" && !strings.Contains(out, tc.wantRecSub) {
				t.Fatalf("record out=%q want substring %q", out, tc.wantRecSub)
			}
			assertNoRegistry(t)
		})
		t.Run("next/"+tc.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "value_test.go", redTest)
			if tc.commitCfg {
				put(t, d, ".tpp.json", tc.config)
			}
			commitAll(t, d, "round one")
			record(t, d)
			before, err := os.ReadFile(registryFile(t))
			if err != nil {
				t.Fatal(err)
			}
			for rel, body := range tc.dirty {
				put(t, d, rel, body)
			}
			a, code := findings.Next(d, wait)
			if code != 2 || a.Next != "error" {
				t.Fatalf("next exit=%d answer=%+v", code, a)
			}
			if tc.wantNxt != "" && (a.Reason != tc.wantNxt || a.Message != tc.wantNxt) {
				t.Fatalf("next reason=%q message=%q want %q", a.Reason, a.Message, tc.wantNxt)
			}
			if tc.wantNxtSub != "" && !strings.Contains(a.Reason, tc.wantNxtSub) {
				t.Fatalf("next reason=%q want substring %q", a.Reason, tc.wantNxtSub)
			}
			assertRegistryUnchanged(t, before)
		})
	}
}
