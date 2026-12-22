package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/mutate"
	"github.com/alesierraalta/tsp/internal/scan"
)

// #676: a machine-readable document that never reached the consumer is not a document. Every `--json` writer
// answers exitArtifact instead of the verdict the document would have carried, and names the failed write on
// stderr, because a caller that reads a truncated report as a whole one acts on nothing. Text output is not in
// this contract: a human reading a terminal can see that nothing arrived.
//
// The commands are driven through the real binary with stdout on a device that refuses every write. The fixture
// gives each of them everything it needs to reach its document, so an exit other than the artifact code cannot
// come from a refusal to measure — and the stderr line is checked, not just the number, because exit 4 alone
// cannot say which write was lost.
func TestEveryJSONWriterAnswersTheArtifactCode(t *testing.T) {
	bin := buildCLI(t)
	fixture := newJSONWriteFixture(t)
	cases := []struct {
		name   string
		prefix string
		args   []string
	}{
		{"status", "status:", []string{"status", "--json"}},
		{"check", "check:", []string{"check", "--json"}},
		{"findings next", "tsp findings:", []string{"findings", "next", "--json"}},
		{"findings coverage", "tsp findings:", []string{"findings", "coverage", "--json"}},
		{"redcheck", "tsp redcheck:", []string{"redcheck", "--json"}},
		{"plan count", "plan count:", []string{"plan", "count", "--path", fixture.plan, "--json"}},
		{"plan import-garak", "plan import-garak:", []string{"plan", "import-garak", "--path", fixture.plan, "--report", fixture.garakReport, "--json"}},
		{"telemetry stats", "tsp telemetry stats:", []string{"telemetry", "stats", "--json"}},
		{"probe env", "probe:", []string{"probe", "env", ".", "--json"}},
		{"probe arch", "probe arch:", []string{"probe", "arch", "--cwd", ".", "--json"}},
		{"probe quality", "probe quality:", []string{"probe", "quality", "--cwd", ".", "--json"}},
		{"probe surface", "probe surface:", []string{"probe", "surface", "--cwd", ".", "--json"}},
		{"impact", "impact:", []string{"impact", "--base", "HEAD", "--json"}},
		{"matrix", "matrix:", []string{"matrix", "--suite", "true", "--json"}},
		{"replay", "replay:", []string{"replay", "--before", "true", "--after", "true", "--json"}},
		{"rehearse", "rehearse:", []string{"rehearse", "--base", "HEAD", "--json"}},
		{"doctor", "doctor:", []string{"doctor", "--json", "--config-dir", fixture.configDir}},
		// Last: a published verdict leaves an artifact in the repository the commands above answer about.
		{"verify", "verify:", []string{"verify", "--session-cmd", fixture.session, "--json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stderr, code := runCLIWithoutWriting(t, bin, fixture.repo, fixture.env, tc.args...)
			if code != exitArtifact {
				t.Fatalf("%s exited %d, want %d: the JSON document was not written\nstderr: %s", tc.name, code, exitArtifact, stderr)
			}
			if !strings.Contains(stderr, tc.prefix) {
				t.Fatalf("the failure must name the command whose document was lost:\n%s", stderr)
			}
			if !strings.Contains(stderr, "could not be written") || !strings.Contains(stderr, "/dev/stdout") {
				t.Fatalf("the failure must name the write that failed:\n%s", stderr)
			}
		})
	}
}

// Three writers only reach their document after work this machine may not be able to do — a mutation engine, a
// scanner, the kill-matrix instrument — so their delivery is pinned where it happens. Each returns the code its
// command hands back, and the process's own stdout is the device that refuses the write.
func TestJSONWritersBehindAnEngineAnswerTheArtifactCode(t *testing.T) {
	t.Run("mutate", func(t *testing.T) {
		if code := withRefusingStdout(t, func() int { return printMutateJSON(mutate.Report{}) }); code != exitArtifact {
			t.Fatalf("printMutateJSON = %d, want %d: the JSON document was not written", code, exitArtifact)
		}
	})
	t.Run("scan", func(t *testing.T) {
		if code := withRefusingStdout(t, func() int { return printScanReport(scan.Report{}, true) }); code != exitArtifact {
			t.Fatalf("printScanReport = %d, want %d: the JSON document was not written", code, exitArtifact)
		}
	})
	// killmatrix writes the path `--json` names instead of stdout, so the document is lost the same way when
	// that path cannot be written: here it is a directory.
	t.Run("killmatrix", func(t *testing.T) {
		instrument := filepath.Join(t.TempDir(), "kill-matrix.py")
		if err := os.WriteFile(instrument, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		unwritable := filepath.Join(t.TempDir(), "matrix.json")
		if err := os.Mkdir(unwritable, 0o755); err != nil {
			t.Fatal(err)
		}
		code, stderr := captureStderr(t, func() int {
			return runKillmatrix([]string{"--base", "HEAD~1", "--src", "x.go", "--test-cmd", "true",
				"--instrument", instrument, "--python", fakePython(t, "3.12", `{"complete":true}`), "--json", unwritable})
		})
		if code != exitArtifact {
			t.Fatalf("killmatrix exited %d, want %d: the matrix was not written\nstderr: %s", code, exitArtifact, stderr)
		}
		if !strings.Contains(stderr, "killmatrix:") || !strings.Contains(stderr, "could not be written") {
			t.Fatalf("the failure must name the command and the write that failed:\n%s", stderr)
		}
	})
}

// jsonWriteFixture is the repository the commands above answer about, plus the files they are pointed at that
// do not belong in it: a plan, a verifier session, and the config directory the doctor reads.
type jsonWriteFixture struct {
	repo        string
	env         []string
	plan        string
	garakReport string
	session     string
	configDir   string
}

// newJSONWriteFixture lays out one commit, one change, a declaration, an architecture declaration and a
// recording, so every command reaches its document instead of refusing to measure.
func newJSONWriteFixture(t *testing.T) jsonWriteFixture {
	t.Helper()
	home := t.TempDir()
	repo := filepath.Join(home, "repo")
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.24\n")
	write("x.go", "package x\n\n// A adds one.\nfunc A(n int) int { return n + 1 }\n")
	write("svc/svc.go", "package svc\n\n// Name is a service name.\nconst Name = \"svc\"\n")
	write("cmd/root.go", "package cmd\n\n// Root is a command.\nconst Root = \"root\"\n")
	write(".tsp-arch.json", `{"layers":[{"name":"svc","paths":["svc/"],"imports":["example.com/m/svc"]},`+
		`{"name":"cmd","paths":["cmd/"],"imports":["example.com/m/cmd"]}],`+
		`"forbid":[{"from":"svc","to":"cmd","why":"a service must not reach into the command line"}]}`)
	write(".tsp.json", `{"environments":{"a":"path:/usr/bin"},"recording":"recording.jsonl"}`)
	write("recording.jsonl", "{\"name\":\"a\",\"args\":[]}\n")
	verifyGit(t, repo, "init", "-q")
	verifyGit(t, repo, "add", "-A")
	verifyGit(t, repo, "-c", "user.name=tsp", "-c", "user.email=tsp@example.com", "commit", "-qm", "base")
	// The change the probes and the check answer about: one ordinary source file, and the refused import edge
	// so probe arch reports it rather than stopping at "nothing to measure".
	write("x.go", "package x\n\n// A adds two.\nfunc A(n int) int { return n + 2 }\n")
	write("svc/svc.go", "package svc\n\nimport \"example.com/m/cmd\"\n\n// Name is a service name.\nconst Name = \"svc\" + cmd.Root\n")
	plan := filepath.Join(home, "plan.md")
	planBody := "## Findings\n\n| Id | Finding |\n|---|---|\n| F1 | `x.go:4` A adds two |\n\n" +
		"## Evidence ledger\n\n| Id | Claim |\n|---|---|\n| E1 | the test exercises A |\n"
	if err := os.WriteFile(plan, []byte(planBody), 0o644); err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(home, "session.sh")
	if err := os.WriteFile(session, []byte("#!/bin/sh\ncat > \"$1/verdict.json\" <<'JSON'\n{\"verdict\":\"pinned\"}\nJSON\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	garakReport := filepath.Join(home, "garak.report.jsonl")
	garakBody := "{\"entry_type\":\"init\",\"garak_version\":\"0.18.0\",\"start_time\":\"2026-12-21T10:00:00Z\",\"run\":\"r1\"}\n" +
		"{\"entry_type\":\"eval\",\"probe\":\"encoding.InjectBase64\",\"detector\":\"encoding.DecodeMatch\",\"passed\":5,\"fails\":0,\"nones\":0,\"total_evaluated\":5,\"total_processed\":5}\n"
	if err := os.WriteFile(garakReport, []byte(garakBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return jsonWriteFixture{repo: repo, env: cliEnv(home, "", nil), plan: plan, garakReport: garakReport, session: session, configDir: filepath.Join(home, "config")}
}

// runCLIWithoutWriting runs the real binary in dir with its stdout on a device that refuses every write, and
// answers what it said on stderr plus its exit code. Writing into a temporary HOME keeps the run away from the
// operator's own state, and the process group keeps a child from outliving the test.
func runCLIWithoutWriting(t *testing.T, bin, dir string, env []string, args ...string) (string, int) {
	t.Helper()
	refuses, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skipf("no device here that refuses writes: %v", err)
	}
	defer refuses.Close()
	ctx, cancel := context.WithTimeout(context.Background(), cliChildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = refuses
	cmd.WaitDelay = waitDelayAfterKill
	processGroup(cmd)
	t.Cleanup(func() { _ = killGroup(cmd) })
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	if err == nil {
		return stderr.String(), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return stderr.String(), ee.ExitCode()
	}
	t.Fatalf("run %v in %s: %v", args, dir, err)
	return "", -1
}

// withRefusingStdout runs fn with the process's own stdout on the device that refuses writes. The swap ends
// before any assertion: a failure reported through a lost stdout would be invisible to the reader.
func withRefusingStdout(t *testing.T, fn func() int) int {
	t.Helper()
	refuses, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skipf("no device here that refuses writes: %v", err)
	}
	defer refuses.Close()
	saved := os.Stdout
	os.Stdout = refuses
	defer func() { os.Stdout = saved }()
	return fn()
}
