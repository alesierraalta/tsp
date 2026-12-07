package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/bench"
)

func buildTestTSPBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tsp")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build ./cmd/tsp: %v\n%s", err, out)
	}
	return bin
}

func waitForFile(t *testing.T, path string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) != "" {
			return strings.TrimSpace(string(data))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for readiness file %s", path)
	return ""
}

func TestBenchRunSignalCleanup(t *testing.T) {
	tspBin := buildTestTSPBinary(t)

	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		for _, tc := range []struct {
			name string
			args []string
		}{
			{name: "pi", args: []string{"--runner", "pi"}},
			{name: "codex-none", args: []string{"--runner", "codex", "--agent-config", "none"}},
			{name: "claude-none", args: []string{"--runner", "claude", "--agent-config", "none"}},
			{name: "agy", args: []string{"--runner", "agy"}},
		} {
			t.Run(sig.String()+"/"+tc.name, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				piDir, piAuth, piModels := setupFakePiConfig(t)
				codexDir, codexAuth := setupFakeCodexConfig(t)
				agyDir, agyToken := setupFakeAgyConfig(t, home)
				caseDir := setupMinimalBenchCase(t, "case-signal")

				readyFile := filepath.Join(t.TempDir(), "ready.pid")
				binDir := t.TempDir()
				script := "#!/bin/sh\n" +
					"sleep 30 &\n" +
					"CHILD=$!\n" +
					"echo \"$CHILD\" > " + readyFile + "\n" +
					"wait $CHILD\n"
				if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
				// The agy login is in the run's own HOME before the agent starts, so "no leaked login" is a
				// statement about a credential that really existed when the signal arrived.
				agyScript := "#!/bin/sh\n" +
					"test -f \"$HOME/.gemini/antigravity-cli/" + bench.AgyAuthFile + "\" || exit 31\n" +
					"sleep 30 &\n" +
					"CHILD=$!\n" +
					"echo \"$CHILD\" > " + readyFile + "\n" +
					"wait $CHILD\n"
				if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(agyScript), 0o755); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

				out := t.TempDir()
				args := append([]string{"bench", "run"}, tc.args...)
				args = append(args, "--cases", caseDir, "--out", out, "--bench-dir", t.TempDir(), "--retries", "0", "--timeout", "30s")

				cmd := exec.Command(tspBin, args...)
				if err := cmd.Start(); err != nil {
					t.Fatalf("start tsp: %v", err)
				}

				pidStr := waitForFile(t, readyFile, 5*time.Second)
				childPid, err := strconv.Atoi(pidStr)
				if err != nil {
					_ = cmd.Process.Kill()
					t.Fatalf("invalid child pid %q: %v", pidStr, err)
				}

				if err := cmd.Process.Signal(sig); err != nil {
					_ = cmd.Process.Kill()
					t.Fatalf("signal %v: %v", sig, err)
				}

				done := make(chan error, 1)
				go func() { done <- cmd.Wait() }()
				select {
				case err := <-done:
					if err == nil {
						t.Fatalf("expected non-zero exit on %v, got 0", sig)
					}
				case <-time.After(5 * time.Second):
					_ = cmd.Process.Kill()
					t.Fatalf("tsp did not exit within 5s after %v", sig)
				}

				// Child process must be gone.
				if err := syscall.Kill(childPid, 0); err == nil {
					_ = syscall.Kill(childPid, syscall.SIGKILL)
					t.Fatalf("child process %d survived %v", childPid, sig)
				}

				assertNoLeakedBenchConfig(t, out)

				if got, err := os.ReadFile(filepath.Join(piDir, "auth.json")); err != nil || string(got) != string(piAuth) {
					t.Fatalf("pi auth modified: err=%v", err)
				}
				if got, err := os.ReadFile(filepath.Join(piDir, "models-store.json")); err != nil || string(got) != string(piModels) {
					t.Fatalf("pi models modified: err=%v", err)
				}
				if got, err := os.ReadFile(filepath.Join(codexDir, "auth.json")); err != nil || string(got) != string(codexAuth) {
					t.Fatalf("codex auth modified: err=%v", err)
				}
				if got, err := os.ReadFile(filepath.Join(agyDir, bench.AgyAuthFile)); err != nil || string(got) != string(agyToken) {
					t.Fatalf("agy auth modified: err=%v got=%q", err, got)
				}
			})
		}
	}
}

// waitForGlob returns the first path matching pattern, or fails when none appears within timeout.
func waitForGlob(t *testing.T, pattern string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if matches, err := filepath.Glob(pattern); err == nil && len(matches) > 0 {
			return matches[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", pattern)
	return ""
}

// An interrupt while the run is still building the config it owns, before any agent starts, has to exit 1
// without leaving that config or the copied login under --out. The copy of the operator's login blocks on a fifo,
// so the signal lands inside setup deterministically instead of racing the agent: the run-owned directory exists,
// the login copy cannot finish until this test writes to it, and no agent can have been started.
func TestBenchRunSignalDuringSetupCleansUp(t *testing.T) {
	tspBin := buildTestTSPBinary(t)

	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			piDir := t.TempDir()
			login := filepath.Join(piDir, bench.PiAuthFile)
			if err := syscall.Mkfifo(login, 0o600); err != nil {
				t.Fatalf("mkfifo %s: %v", login, err)
			}
			t.Setenv("PI_CODING_AGENT_DIR", piDir)

			agentRan := filepath.Join(t.TempDir(), "agent-ran")
			binDir := t.TempDir()
			agentScript := "#!/bin/sh\necho ran > " + agentRan + "\nexit 0\n"
			if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(agentScript), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

			caseDir := setupMinimalBenchCase(t, "case-setup-signal")
			out := t.TempDir()
			args := []string{"bench", "run", "--runner", "pi", "--cases", caseDir, "--out", out, "--bench-dir", t.TempDir(), "--retries", "0", "--timeout", "30s"}
			cmd := exec.Command(tspBin, args...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Start(); err != nil {
				t.Fatalf("start tsp: %v", err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill() })

			owned := waitForGlob(t, filepath.Join(out, ".pi-agent-config-*"), 5*time.Second)
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatalf("signal %v: %v", sig, err)
			}
			// Release the copy the signal found: the run is waiting for a writer on the login it is copying. The
			// write is bounded, so a run that died instead of handling the signal fails here instead of hanging.
			release := make(chan error, 1)
			go func() {
				writer, err := os.OpenFile(login, os.O_WRONLY, 0)
				if err != nil {
					release <- err
					return
				}
				if _, err := writer.WriteString(`{"synthetic":"setup-signal-token"}`); err != nil {
					_ = writer.Close()
					release <- err
					return
				}
				release <- writer.Close()
			}()
			select {
			case err := <-release:
				if err != nil {
					t.Fatalf("release the blocked login copy: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("the run never read the login it was copying after %v: it died instead of handling the signal", sig)
			}

			done := make(chan struct{})
			go func() { _ = cmd.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("tsp did not exit within 10s after %v during setup", sig)
			}
			// Exactly 1: the signal was handled, so the deferred cleanup ran. A death by the signal reads -1
			// here and would leave the config directory below behind, which is the regression this covers.
			if got := cmd.ProcessState.ExitCode(); got != 1 {
				t.Fatalf("exit = %d on %v during setup, want 1; stdout=%q stderr=%q", got, sig, stdout.String(), stderr.String())
			}
			// The run has no summary to point at, so it must not print the results promise a finished run makes.
			if output := stdout.String() + stderr.String(); strings.Contains(output, "results:") {
				t.Fatalf("a run interrupted in setup printed a results promise: %q", output)
			}
			if _, err := os.Stat(agentRan); err == nil {
				t.Fatal("an agent started although the run was interrupted in setup")
			}
			if _, err := os.Stat(owned); !os.IsNotExist(err) {
				t.Fatalf("run-owned config dir %s survived %v: %v", owned, sig, err)
			}
			assertNoLeakedBenchConfig(t, out)
		})
	}
}
