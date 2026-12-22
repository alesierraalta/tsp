package findings_test

import (
	"encoding/json"
	"os"
	"os/exec"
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

func TestPlanGitStatusAndConfigMatrix(t *testing.T) {
	wantRecord := "tsp findings: the working tree has uncommitted changes: commit them, then record, so the loop judges a commit\n"
	allowed := []struct {
		name  string
		setup func(t *testing.T, d string)
	}{
		{
			name: "staged new plan (A )",
			setup: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "# plan\n")
				command(t, d, "git", "add", "docs/testing/test-plan.md")
			},
		},
		{
			name: "staged new plan then modified (AM)",
			setup: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "# staged\n")
				command(t, d, "git", "add", "docs/testing/test-plan.md")
				put(t, d, "docs/testing/test-plan.md", "# modified\n")
			},
		},
		{
			name: "empty 0-byte default plan",
			setup: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "")
			},
		},
		{
			name: "status.showUntrackedFiles=no with only untracked plan",
			setup: func(t *testing.T, d string) {
				command(t, d, "git", "config", "status.showUntrackedFiles", "no")
				put(t, d, "docs/testing/test-plan.md", "# plan\n")
			},
		},
		{
			name: "core.quotepath=true with non-ASCII declared plan",
			setup: func(t *testing.T, d string) {
				command(t, d, "git", "config", "core.quotepath", "true")
				put(t, d, "docs/testing/計画.md", "# plan\n")
			},
		},
		{
			name: "gitignored .tsp.json declaring Markdown plan",
			setup: func(t *testing.T, d string) {
				put(t, d, ".tsp.json", `{"planPath":"docs/local.md"}`+"\n")
				put(t, d, "docs/local.md", "# plan\n")
			},
		},
		{
			name: "gitignored .rdd-plus.json declaring Markdown plan",
			setup: func(t *testing.T, d string) {
				put(t, d, ".rdd-plus.json", `{"planPath":"docs/legacy.md"}`+"\n")
				put(t, d, "docs/legacy.md", "# plan\n")
			},
		},
		{
			name: "leading dot-slash planPath",
			setup: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "# plan\n")
			},
		},
		{
			name: "tracked plan staged modification (M )",
			setup: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "# v2\n")
				command(t, d, "git", "add", "docs/testing/test-plan.md")
			},
		},
		{
			name: "tracked plan staged and unstaged modification (MM)",
			setup: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "# v2\n")
				command(t, d, "git", "add", "docs/testing/test-plan.md")
				put(t, d, "docs/testing/test-plan.md", "# v3\n")
			},
		},
	}
	allowedBefore := map[string]func(t *testing.T, d string){
		"core.quotepath=true with non-ASCII declared plan": func(t *testing.T, d string) {
			put(t, d, ".tsp.json", `{"planPath":"docs/testing/計画.md"}`+"\n")
		},
		"gitignored .tsp.json declaring Markdown plan": func(t *testing.T, d string) {
			put(t, d, ".gitignore", ".tsp.json\n")
		},
		"gitignored .rdd-plus.json declaring Markdown plan": func(t *testing.T, d string) {
			put(t, d, ".gitignore", ".rdd-plus.json\n")
		},
		"leading dot-slash planPath": func(t *testing.T, d string) {
			put(t, d, ".tpp.json", `{"planPath":"./docs/testing/test-plan.md"}`+"\n")
		},
		"tracked plan staged modification (M )": func(t *testing.T, d string) {
			put(t, d, "docs/testing/test-plan.md", "# v1\n")
		},
		"tracked plan staged and unstaged modification (MM)": func(t *testing.T, d string) {
			put(t, d, "docs/testing/test-plan.md", "# v1\n")
		},
	}
	for _, tc := range allowed {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "value_test.go", redTest)
			if before := allowedBefore[tc.name]; before != nil {
				before(t, d)
			}
			commitAll(t, d, "round one")
			tc.setup(t, d)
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

	refused := []struct {
		name     string
		before   func(t *testing.T, d string)
		dirty    func(t *testing.T, d string)
		wantCode int
		wantSub  string
	}{
		{
			name:   "tracked plan deleted in worktree ( D)",
			before: func(t *testing.T, d string) { put(t, d, "docs/testing/test-plan.md", "# plan\n") },
			dirty: func(t *testing.T, d string) {
				if err := os.Remove(filepath.Join(d, "docs/testing/test-plan.md")); err != nil {
					t.Fatal(err)
				}
			},
			wantCode: 3,
		},
		{
			name:     "tracked plan staged delete (D )",
			before:   func(t *testing.T, d string) { put(t, d, "docs/testing/test-plan.md", "# plan\n") },
			dirty:    func(t *testing.T, d string) { command(t, d, "git", "rm", "-q", "docs/testing/test-plan.md") },
			wantCode: 3,
		},
		{
			name:   "tracked plan staged rename away (R )",
			before: func(t *testing.T, d string) { put(t, d, "docs/testing/test-plan.md", "# plan\n") },
			dirty: func(t *testing.T, d string) {
				command(t, d, "git", "mv", "docs/testing/test-plan.md", "docs/testing/moved.md")
			},
			wantCode: 3,
		},
		{
			name:   "another file staged rename onto planPath (R )",
			before: func(t *testing.T, d string) { put(t, d, "docs/other.md", "# other\n") },
			dirty: func(t *testing.T, d string) {
				if err := os.MkdirAll(filepath.Join(d, "docs/testing"), 0o755); err != nil {
					t.Fatal(err)
				}
				command(t, d, "git", "mv", "docs/other.md", "docs/testing/test-plan.md")
			},
			wantCode: 3,
		},
		{
			name:   "tracked regular plan replaced by symlink ( T)",
			before: func(t *testing.T, d string) { put(t, d, "docs/testing/test-plan.md", "# plan\n") },
			dirty: func(t *testing.T, d string) {
				p := filepath.Join(d, "docs/testing/test-plan.md")
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../../value.go", p); err != nil {
					t.Fatal(err)
				}
			},
			wantCode: 3,
		},
		{
			name: "staged symlink replaced by regular file (AT)",
			dirty: func(t *testing.T, d string) {
				p := filepath.Join(d, "docs/testing/test-plan.md")
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../../value.go", p); err != nil {
					t.Fatal(err)
				}
				command(t, d, "git", "add", "docs/testing/test-plan.md")
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				put(t, d, "docs/testing/test-plan.md", "# fake regular plan\n")
			},
			wantCode: 3,
		},
		{
			name: "intent-to-add default plan ( A)",
			dirty: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "# plan\n")
				command(t, d, "git", "add", "-N", "docs/testing/test-plan.md")
			},
			wantCode: 3,
		},
		{
			name:   "tracked plan staged modified then deleted (MD)",
			before: func(t *testing.T, d string) { put(t, d, "docs/testing/test-plan.md", "# v1\n") },
			dirty: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "# v2\n")
				command(t, d, "git", "add", "docs/testing/test-plan.md")
				if err := os.Remove(filepath.Join(d, "docs/testing/test-plan.md")); err != nil {
					t.Fatal(err)
				}
			},
			wantCode: 3,
		},
		{
			name: "status.showUntrackedFiles=no does not hide untracked source",
			before: func(t *testing.T, d string) {
				command(t, d, "git", "config", "status.showUntrackedFiles", "no")
			},
			dirty:    func(t *testing.T, d string) { put(t, d, "extra.go", "package sample\n") },
			wantCode: 3,
		},
		{
			name: "committed .tsp.json plus gitignored .tpp.json fails closed",
			before: func(t *testing.T, d string) {
				put(t, d, ".gitignore", ".tpp.json\n")
				put(t, d, ".tsp.json", `{"planPath":"docs/a.md"}`+"\n")
			},
			dirty: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{"planPath":"docs/b.md"}`+"\n")
				put(t, d, "docs/a.md", "# a\n")
			},
			wantCode: 2,
			wantSub:  "multiple declarations",
		},
		{
			name: "gitignored malformed .tpp.json fails closed on dirty plan",
			before: func(t *testing.T, d string) {
				put(t, d, ".gitignore", ".tpp.json\n")
			},
			dirty: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{broken`)
				put(t, d, "docs/testing/test-plan.md", "# plan\n")
			},
			wantCode: 2,
			wantSub:  ".tpp.json:",
		},
		{
			name: "gitignored .tpp.json cannot hide JS test under docs",
			before: func(t *testing.T, d string) {
				put(t, d, ".gitignore", ".tpp.json\n")
				put(t, d, "docs/testing/value.test.js", "// test\n")
			},
			dirty: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{"planPath":"docs/testing/value.test.js"}`+"\n")
				put(t, d, "docs/testing/value.test.js", "// edited\n")
			},
			wantCode: 3,
		},
		{
			name: "default plan dirty when .tpp.json declares a different plan",
			before: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{"planPath":"docs/testing/custom.md"}`+"\n")
			},
			dirty:    func(t *testing.T, d string) { put(t, d, "docs/testing/test-plan.md", "# wrong plan\n") },
			wantCode: 3,
		},
		{
			name: "case mismatch between declaration and disk file",
			before: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{"planPath":"Docs/Testing/Test-Plan.md"}`+"\n")
			},
			dirty:    func(t *testing.T, d string) { put(t, d, "docs/testing/test-plan.md", "# plan\n") },
			wantCode: 3,
		},
		{
			name: "near-Markdown extension .mdx",
			before: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{"planPath":"docs/testing/plan.mdx"}`+"\n")
			},
			dirty:    func(t *testing.T, d string) { put(t, d, "docs/testing/plan.mdx", "# mdx\n") },
			wantCode: 3,
		},
		{
			name: "near-Markdown extension .md.bak",
			before: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{"planPath":"docs/testing/plan.md.bak"}`+"\n")
			},
			dirty:    func(t *testing.T, d string) { put(t, d, "docs/testing/plan.md.bak", "# bak\n") },
			wantCode: 3,
		},
		{
			name: "symlink parent directory for declared plan",
			before: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{"planPath":"docs/link/plan.md"}`+"\n")
				if err := os.MkdirAll(filepath.Join(d, "real"), 0o755); err != nil {
					t.Fatal(err)
				}
				put(t, d, "real/plan.md", "# real\n")
			},
			dirty: func(t *testing.T, d string) {
				if err := os.MkdirAll(filepath.Join(d, "docs"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../real", filepath.Join(d, "docs/link")); err != nil {
					t.Fatal(err)
				}
			},
			wantCode: 3,
		},
		{
			name: "directory at default planPath",
			dirty: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md/inside.md", "# inside\n")
			},
			wantCode: 3,
		},
		{
			name: "plan hard-linked to tracked source and modified",
			before: func(t *testing.T, d string) {
				put(t, d, ".tpp.json", `{"planPath":"docs/hard.md"}`+"\n")
			},
			dirty: func(t *testing.T, d string) {
				if err := os.MkdirAll(filepath.Join(d, "docs"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(filepath.Join(d, "value.go"), filepath.Join(d, "docs/hard.md")); err != nil {
					t.Fatal(err)
				}
				put(t, d, "docs/hard.md", fixedValue)
			},
			wantCode: 3,
		},
		{
			name: "merge conflict in default plan (UU)",
			before: func(t *testing.T, d string) {
				put(t, d, "docs/testing/test-plan.md", "# base\n")
			},
			dirty: func(t *testing.T, d string) {
				command(t, d, "git", "checkout", "-q", "-b", "side")
				put(t, d, "docs/testing/test-plan.md", "# side\n")
				command(t, d, "git", "commit", "-qam", "side")
				command(t, d, "git", "checkout", "-q", "-")
				put(t, d, "docs/testing/test-plan.md", "# main\n")
				command(t, d, "git", "commit", "-qam", "main")
				cmd := exec.Command("git", "-C", d, "merge", "--no-edit", "side")
				_ = cmd.Run()
			},
			wantCode: 3,
		},
	}
	for _, tc := range refused {
		t.Run("refuse/"+tc.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "value_test.go", redTest)
			if tc.before != nil {
				tc.before(t, d)
			}
			commitAll(t, d, "round one")
			tc.dirty(t, d)
			out, code := findings.Record(d, "", "", wait)
			if code != tc.wantCode {
				t.Fatalf("record exit=%d want %d: %q", code, tc.wantCode, out)
			}
			if tc.wantCode == 3 && out != wantRecord {
				t.Fatalf("record out=%q want %q", out, wantRecord)
			}
			if tc.wantSub != "" && !strings.Contains(out, tc.wantSub) {
				t.Fatalf("record out=%q want substring %q", out, tc.wantSub)
			}
		})
	}
}

func TestIgnoredPlanCommittedLaterAndUnchangedHook(t *testing.T) {
	t.Run("committing ignored plan with fix keeps round scope and converges", func(t *testing.T) {
		d := repo(t)
		put(t, d, "value_test.go", redTest)
		round1 := commitAll(t, d, "round one")
		put(t, d, "docs/testing/test-plan.md", "# round 1 plan\n")
		if out, code := findings.Record(d, "", "", wait); code != 0 || !strings.Contains(out, "F1 recorded") {
			t.Fatalf("record 1 exit=%d out=%q", code, out)
		}
		if a, code := findings.Next(d, wait); code != 1 || a.Next != "fix" || a.Tree != round1 {
			t.Fatalf("next 1 exit=%d answer=%+v", code, a)
		}
		// Commit only the plan first: must not start round 2 or converge while F1 is still red.
		planOnly := commitAll(t, d, "commit plan only")
		if a, code := findings.Next(d, wait); code != 1 || a.Next != "fix" || a.Round != 1 || a.Tree != planOnly {
			t.Fatalf("next after plan-only commit exit=%d answer=%+v", code, a)
		}
		// Now fix value.go and update+commit the plan together.
		put(t, d, "value.go", fixedValue)
		put(t, d, "docs/testing/test-plan.md", "# updated plan\n")
		fixCommit := commitAll(t, d, "fix and update plan")
		a, code := findings.Next(d, wait)
		if code != 1 || a.Next != "tsp" || a.Round != 2 || a.Scope == nil {
			t.Fatalf("next after fix exit=%d answer=%+v", code, a)
		}
		if a.Scope.Since != round1 || a.Scope.Base != fixCommit || strings.Join(a.Scope.Paths, ",") != "value.go" {
			t.Fatalf("unexpected scope: %+v (round1=%s fix=%s)", a.Scope, round1, fixCommit)
		}
		// Round 2 leaves the plan modified and commits a passing test.
		put(t, d, "docs/testing/test-plan.md", "# round 2 plan\n")
		put(t, d, "value_extra_test.go", "package sample\n\nimport \"testing\"\n\nfunc TestExtra(t *testing.T) { if Value() != 1 { t.Fatal(\"bad\") } }\n")
		commitAll(t, d, "round two")
		if out, code := findings.Record(d, "", "", wait); code != 1 {
			t.Fatalf("record 2 exit=%d out=%q", code, out)
		}
		if a, code := findings.Next(d, wait); code != 0 || a.Next != "done" {
			t.Fatalf("next 2 exit=%d answer=%+v", code, a)
		}
	})

	t.Run("unchanged hook tolerates plan edits and refuses other dirty files", func(t *testing.T) {
		d := repo(t)
		put(t, d, "value_test.go", redTest)
		commitAll(t, d, "round one")
		record(t, d)
		t.Cleanup(func() { findings.SetNextJudgedHook(nil) })

		findings.SetNextJudgedHook(func(top string) {
			put(t, top, "docs/testing/test-plan.md", "# written during next\n")
		})
		if a, code := findings.Next(d, wait); code != 1 || a.Next != "fix" {
			t.Fatalf("plan edit during next should not fail: exit=%d answer=%+v", code, a)
		}

		findings.SetNextJudgedHook(func(top string) {
			put(t, top, "docs/notes.md", "# unexpected dirty file\n")
		})
		a, code := findings.Next(d, wait)
		if code != 2 || a.Next != "error" || !strings.Contains(a.Reason, "the commit changed while next judged it") {
			t.Fatalf("non-plan edit during next must fail: exit=%d answer=%+v", code, a)
		}
	})

	t.Run("record --since ignores untracked default plan", func(t *testing.T) {
		d := repo(t)
		base := head(t, d)
		put(t, d, "value_test.go", redTest)
		end := commitAll(t, d, "round one")
		put(t, d, "docs/testing/test-plan.md", "# plan\n")
		out, code := findings.Record(d, "", base, wait)
		if code != 0 || !strings.Contains(out, "F1 recorded") {
			t.Fatalf("record --since exit=%d out=%q", code, out)
		}
		rounds := storedLoop(t).Rounds
		if len(rounds) != 1 || rounds[0].Base != base || rounds[0].End != end {
			t.Fatalf("unexpected rounds: %+v (base=%s end=%s)", rounds, base, end)
		}
	})
}
