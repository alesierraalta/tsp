package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/alesierraalta/rdd-plus/internal/buildinfo"
	"github.com/alesierraalta/rdd-plus/internal/plan"
)

// buildCLI compiles the command once per test binary; the contract under test is the process's,
// not a function's, so it has to run as a process.
func buildCLI(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds a binary")
	}
	bin := filepath.Join(t.TempDir(), "rdd-plus")
	out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

func TestCLIContract(t *testing.T) {
	bin := buildCLI(t)
	cases := []struct {
		name     string
		args     []string
		stdin    string
		wantExit int
		wantOut  string // substring expected on stdout or stderr
	}{
		{name: "no command prints usage and exits 2", wantExit: 2, wantOut: "usage: rdd-plus"},
		{name: "unknown command prints usage and exits 2", args: []string{"bogus"}, wantExit: 2, wantOut: "usage: rdd-plus"},
		{name: "bench with no subcommand exits 2", args: []string{"bench"}, wantExit: 2, wantOut: "usage: rdd-plus"},
		{name: "bench with an unknown subcommand exits 2", args: []string{"bench", "bogus"}, wantExit: 2, wantOut: "usage: rdd-plus"},
		// A runner the bench cannot spawn must be refused before it scaffolds or spawns anything.
		{name: "bench run with an unknown runner exits 2", args: []string{"bench", "run", "--runner", "gemini"}, wantExit: 2, wantOut: "use pi or claude"},
		{name: "bench score without arguments exits 2", args: []string{"bench", "score"}, wantExit: 2, wantOut: "needs --case"},
		{name: "bench score with both workspace and plan exits 2", args: []string{"bench", "score", "--case", "c", "--workspace", "w", "--plan", "p"}, wantExit: 2, wantOut: "exactly one"},
		{name: "bench compare without two directories exits 2", args: []string{"bench", "compare", "only-one"}, wantExit: 2, wantOut: "two result directories"},
		{name: "bench compare on a missing directory exits 1", args: []string{"bench", "compare", "/nonexistent-a", "/nonexistent-b"}, wantExit: 1, wantOut: "compare:"},
		{name: "bench rescore without a directory exits 2", args: []string{"bench", "rescore"}, wantExit: 2, wantOut: "one results directory"},
		{name: "bench rescore on a missing directory exits 1", args: []string{"bench", "rescore", "/nonexistent"}, wantExit: 1, wantOut: "rescore:"},
		{name: "an unknown flag on a subcommand exits 2", args: []string{"doctor", "--nope"}, wantExit: 2, wantOut: "flag provided but not defined"},
		{name: "plan with no subcommand exits 2", args: []string{"plan"}, wantExit: 2, wantOut: "usage: rdd-plus"},
		{name: "plan with an unknown subcommand exits 2", args: []string{"plan", "bogus"}, wantExit: 2, wantOut: "usage: rdd-plus"},
		{name: "plan check on a missing file exits 1", args: []string{"plan", "check", "--path", "/nonexistent/plan.md"}, wantExit: 1, wantOut: "plan check:"},
		{name: "plan gaps on a missing file exits 1", args: []string{"plan", "gaps", "--path", "/nonexistent/plan.md"}, wantExit: 1, wantOut: "plan gaps:"},
		// The gate is a hook: whatever it receives, it must not break the turn.
		{name: "gate on empty stdin exits 0", args: []string{"gate"}, stdin: "", wantExit: 0},
		{name: "gate on malformed stdin exits 0", args: []string{"gate"}, stdin: "{not json", wantExit: 0},
		{name: "gate on an unknown flag exits 0", args: []string{"gate", "--nope"}, stdin: "{}", wantExit: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(bin, tc.args...)
			cmd.Stdin = strings.NewReader(tc.stdin)
			cmd.Env = append(os.Environ(), "TESTING_GATE_LOG="+filepath.Join(t.TempDir(), "gate.jsonl"))
			out, err := cmd.CombinedOutput()
			code := 0
			if ee := (&exec.ExitError{}); err != nil {
				if ok := asExit(err, ee); ok {
					code = ee.ExitCode()
				} else {
					t.Fatalf("run: %v", err)
				}
			}
			if code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
			if tc.wantOut != "" && !strings.Contains(string(out), tc.wantOut) {
				t.Fatalf("output missing %q:\n%s", tc.wantOut, out)
			}
		})
	}
}

func asExit(err error, target *exec.ExitError) bool {
	ee, ok := err.(*exec.ExitError)
	if ok {
		*target = *ee
	}
	return ok
}

// The feedback command is the destination the gate's offer always lacked: --template prints a
// skeleton, --file records it, and no flags reads the reports back.
func TestFeedbackCLI(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()

	out, code := runCLI(t, bin, "feedback", "--config-dir", dir, "--template")
	if code != 0 {
		t.Fatalf("template exit = %d\n%s", code, out)
	}
	for _, want := range []string{"ts:", "repo:", "plan:", "skill:", "build:", "--file", "verdict"} {
		if !strings.Contains(out, want) {
			t.Fatalf("template missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "telemetry")); !os.IsNotExist(err) {
		t.Fatalf("--template must write nothing, found a telemetry directory")
	}

	// No subcommand is the cheapest path to the answer.
	out, code = runCLI(t, bin, "feedback", "--config-dir", dir)
	if code != 0 || !strings.Contains(strings.ToLower(out), "no reports") {
		t.Fatalf("bare feedback = %d %q", code, out)
	}

	report := filepath.Join(t.TempDir(), "report.md")
	body := "ts: 2026-09-10T12:00:00Z\n" +
		"repo: " + dir + "\n" +
		"plan: docs/testing/test-plan.md\n" +
		"skill: 0.3.6\n" +
		"build: test\n" +
		"paid: it found the defect\n" +
		"cost: one hour\n" +
		"reason: it earned its keep\n" +
		"verdict: paid\n" +
		"guess: what a probe proves\n"
	if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code = runCLI(t, bin, "feedback", "--config-dir", dir, "--file", report)
	if code != 0 {
		t.Fatalf("submit exit = %d\n%s", code, out)
	}
	out, code = runCLI(t, bin, "feedback", "--config-dir", dir, "--summary")
	if code != 0 || !strings.Contains(out, "1 report") || !strings.Contains(out, "paid: 1") {
		t.Fatalf("summary after one report = %d\n%s", code, out)
	}

	bad := filepath.Join(t.TempDir(), "bad.md")
	if err := os.WriteFile(bad, []byte(body+"surprise: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code = runCLI(t, bin, "feedback", "--config-dir", dir, "--file", bad)
	if code != 2 || !strings.Contains(out, "surprise") {
		t.Fatalf("unknown key = %d %q", code, out)
	}

	if err := os.WriteFile(bad, []byte(strings.Replace(body, "verdict: paid", "verdict: maybe", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code = runCLI(t, bin, "feedback", "--config-dir", dir, "--file", bad)
	if code != 2 || !strings.Contains(out, "paid") || !strings.Contains(out, "partly") || !strings.Contains(out, "ceremony") {
		t.Fatalf("bad verdict = %d %q", code, out)
	}

	if err := os.WriteFile(bad, []byte(strings.Replace(body, "cost: one hour\n", "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code = runCLI(t, bin, "feedback", "--config-dir", dir, "--file", bad)
	if code != 2 || !strings.Contains(out, "cost") {
		t.Fatalf("missing field = %d %q", code, out)
	}

	// Every refusal wrote nothing: the ledger still holds the one accepted report.
	raw, err := os.ReadFile(filepath.Join(dir, "telemetry", "run-feedback.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if rows := strings.Count(strings.TrimRight(string(raw), "\n"), "\n") + 1; rows != 1 {
		t.Fatalf("a refusal must write nothing, ledger has %d rows:\n%s", rows, raw)
	}
}

func TestPlanAddFindingCLI(t *testing.T) {
	bin := buildCLI(t)

	t.Run("adds a finding and leaves a well formed plan", func(t *testing.T) {
		path := initPlanWithEvidence(t, bin)
		args := addFindingArgs(path, "F26", "E1", "fixed", "cmd/rdd-plus/main_test.go :: TestPlanAddFindingCLI")
		out, code := runCLI(t, bin, args...)
		if code != 0 {
			t.Fatalf("add-finding exit = %d, want 0\n%s", code, out)
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(raw), "\n")
		line := 0
		for i, candidate := range lines {
			if strings.HasPrefix(candidate, "| F26 |") {
				line = i + 1
				break
			}
		}
		if line == 0 {
			t.Fatal("the added finding row is missing")
		}
		want := fmt.Sprintf("added F26 to %s at line %d\n", path, line)
		if out != want {
			t.Fatalf("add-finding output = %q, want %q", out, want)
		}

		if !strings.Contains(string(raw), "| F26 | cmd/rdd-plus/main.go:250 |") {
			t.Fatalf("the finding row is not present:\n%s", raw)
		}
		out, code = runCLI(t, bin, "plan", "check", "--path", path)
		if code != 0 || out != path+": well formed\n" {
			t.Fatalf("plan check = %d %q, want 0 and well formed", code, out)
		}
	})

	t.Run("value refusals exit 2 without changing the plan", func(t *testing.T) {
		cases := []struct {
			name  string
			extra []string
			want  string
		}{
			{"status outside vocabulary", []string{"--status", "resolved"}, plan.FindingsStatusList},
			{"empty status lists vocabulary", []string{"--status", ""}, plan.FindingsStatusList},
			{"empty required flag", []string{"--reason", ""}, "--reason"},
			{"settled status without pinning test", []string{"--status", "fixed"}, "--test"},
			{"location is not path line", []string{"--location", "cmd/rdd-plus/main.go"}, "path:line"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				path := initPlanWithEvidence(t, bin)
				args := addFindingArgs(path, "F27", "E1", "open", "")
				args = append(args, tc.extra...)
				before, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}

				out, code := runCLI(t, bin, args...)
				if code != 2 || !strings.Contains(out, tc.want) {
					t.Fatalf("refusal = %d %q, want exit 2 containing %q", code, out, tc.want)
				}
				after, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if string(after) != string(before) {
					t.Fatal("a value refusal must leave the plan byte-identical")
				}
			})
		}
	})

	t.Run("plan refusals exit 1 without changing the plan", func(t *testing.T) {
		t.Run("duplicate id", func(t *testing.T) {
			path := initPlanWithEvidence(t, bin)
			args := addFindingArgs(path, "F28", "E1", "fixed", "cmd/rdd-plus/main_test.go :: TestPlanAddFindingCLI")
			if out, code := runCLI(t, bin, args...); code != 0 {
				t.Fatalf("first add-finding = %d\n%s", code, out)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out, code := runCLI(t, bin, args...)
			if code != 1 || !strings.Contains(out, "already row") {
				t.Fatalf("duplicate = %d %q, want exit 1 naming the existing row", code, out)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatal("a duplicate refusal must leave the plan byte-identical")
			}
		})

		t.Run("dangling evidence id", func(t *testing.T) {
			path := initPlanWithEvidence(t, bin)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			args := addFindingArgs(path, "F29", "E9", "open", "")
			out, code := runCLI(t, bin, args...)
			if code != 1 || !strings.Contains(out, "E9") {
				t.Fatalf("dangling evidence = %d %q, want exit 1 naming E9", code, out)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatal("a dangling evidence refusal must leave the plan byte-identical")
			}
		})

		t.Run("findings table cut by prose", func(t *testing.T) {
			path := initPlanWithEvidence(t, bin)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			cut := strings.Replace(string(raw),
				"|---|---|---|---|---|---|---|---|---|---|\n\nStatuses: open · confirmed · fixed · rejected · wontfix.",
				"|---|---|---|---|---|---|---|---|---|---|\nprose interrupted the Findings table\n| F0 | `src/old.go:1` | M | yes | E1 | | open | me | - | - |\n\nStatuses: open · confirmed · fixed · rejected · wontfix.", 1)
			if cut == string(raw) {
				t.Fatal("test fixture did not cut the Findings table")
			}
			if err := os.WriteFile(path, []byte(cut), 0o644); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			args := addFindingArgs(path, "F30", "E1", "open", "")
			out, code := runCLI(t, bin, args...)
			if code != 1 || !strings.Contains(out, "interrupted") {
				t.Fatalf("cut table = %d %q, want exit 1 naming the interruption", code, out)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatal("a cut-table refusal must leave the plan byte-identical")
			}
		})
	})
}

func initPlanWithEvidence(t *testing.T, bin string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docs", "testing", "test-plan.md")
	if out, code := runCLI(t, bin, "plan", "init", "--path", path); code != 0 {
		t.Fatalf("plan init = %d\n%s", code, out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	marker := "|---|---|---|---|---|---|---|---|\n\n### Hypotheses (razonado)"
	seeded := strings.Replace(string(raw), marker,
		"|---|---|---|---|---|---|---|---|\n| E1 | the observed command preserves quoted commas | `go test ./...` | input: quoted comma | output: preserved | reverted -> red | rerun it | observado |\n\n### Hypotheses (razonado)", 1)
	if seeded == string(raw) {
		t.Fatal("test fixture could not find the Evidence ledger table")
	}
	if err := os.WriteFile(path, []byte(seeded), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func addFindingArgs(path, id, evidence, status, test string) []string {
	args := []string{"plan", "add-finding", "--path", path, "--id", id, "--location", "cmd/rdd-plus/main.go:250", "--severity", "data loss", "--data-safe", "yes", "--evidence", evidence, "--status", status, "--verdict-by", "tester / 2026-09-14", "--reason", "confirmed by the real run"}
	if test != "" {
		args = append(args, "--test", test)
	}
	return args
}

func runCLI(t *testing.T, bin string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	var ee exec.ExitError
	if asExit(err, &ee) {
		return string(out), ee.ExitCode()
	}
	t.Fatalf("run %v: %v", args, err)
	return "", -1
}

// A usage text that does not list a command it accepts sends users to the wrong place.
func TestUsageListsEveryBenchSubcommand(t *testing.T) {
	for _, sub := range []string{"bench run", "bench score", "bench history", "bench compare", "bench rescore", "plan init", "plan check", "plan gaps", "plan add-finding"} {
		if !strings.Contains(usage, sub) {
			t.Errorf("usage does not document %q", sub)
		}
	}
	for _, cmd := range []string{"gate", "sync", "doctor", "bench", "plan", "feedback", "version"} {
		if !strings.Contains(usage, "  "+cmd+" ") {
			t.Errorf("usage does not document the %q command", cmd)
		}
	}
}

// The version command names the build: the release and the commit behind it. A bare literal
// would say nothing about which build is installed, so the shape is the contract. The release is
// derived from buildinfo.Version rather than repeated here: a version bump moves the binary and
// the expectation together, so the suite documents the shape without pinning a number to bump.
func TestVersionNamesTheBuild(t *testing.T) {
	bin := buildCLI(t)
	out, err := exec.Command(bin, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("version: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	want := regexp.MustCompile("^" + regexp.QuoteMeta(buildinfo.Version) + ` \(([0-9a-f]{7}(\+dirty)?|unknown)\)$`)
	if !want.MatchString(got) {
		t.Fatalf("version printed %q, want %s", got, want)
	}
}

// The probe runs the wired Stop command, so a command it cannot read must be refused before anything is
// run: an unterminated quote used to be an error the probe turned into the doctor's own verdict, and it
// must not become an attempt to execute the fragment. The split-rule cases that used to live here belong
// to the one splitter, doctor.ShellWords, and are tested in internal/doctor.
func TestProbeHookRefusesACommandItCannotRead(t *testing.T) {
	for _, command := range []string{"", "   \t", `"unbalanced`, `'unbalanced`, `/h/bin/rdd-plus "gate`} {
		err := probeHook(command)
		if err == nil {
			t.Fatalf("probeHook(%q) must refuse the command rather than run a fragment", command)
		}
		if !strings.Contains(err.Error(), "cannot read the wired command") {
			t.Fatalf("probeHook(%q) = %v, want the probe's own verdict", command, err)
		}
	}
}

// Reading the command with the shared rule must not change the command that gets executed: the probe has
// to keep running the double-quoted path sync writes, and keep reporting a wiring that exits non-zero.
func TestProbeHookRunsTheWiredCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Program Files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := probeHook(`"` + write("gate", "#!/bin/sh\nexit 0\n") + `"`); err != nil {
		t.Fatalf("a quoted path with a space that answers must pass the probe: %v", err)
	}
	if err := probeHook(`"` + write("broken", "#!/bin/sh\nexit 3\n") + `"`); err == nil {
		t.Fatal("a wired command that exits non-zero must fail the probe")
	}
}
