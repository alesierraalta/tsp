package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/bench"
)

// leakedBenchConfigPaths names every bench config directory and login file left under out. It is a value, not an
// assertion, so a test can prove the scan itself fails on a real leak instead of trusting a check that has only
// ever passed.
func leakedBenchConfigPaths(out string) ([]string, error) {
	var leaks []string
	err := filepath.WalkDir(out, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() && (strings.HasPrefix(name, ".pi-agent-config") || strings.HasPrefix(name, ".pi-none-config") || strings.HasPrefix(name, ".codex-none-config") || strings.HasPrefix(name, ".claude-none-config") || strings.HasPrefix(name, ".agy-agent-config") || strings.HasPrefix(name, ".agy-none-config")) {
			leaks = append(leaks, "config dir: "+path)
		}
		if !d.IsDir() && (name == bench.PiAuthFile || name == bench.PiModelsStoreFile || name == bench.CodexAuthFile || name == bench.CredentialsFile || name == bench.AgyAuthFile) {
			leaks = append(leaks, "login file: "+path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return leaks, nil
}

func assertNoLeakedBenchConfig(t *testing.T, out string) {
	t.Helper()
	leaks, err := leakedBenchConfigPaths(out)
	if err != nil {
		t.Fatalf("walk %s: %v", out, err)
	}
	for _, leak := range leaks {
		t.Errorf("leaked bench %s under %s", leak, out)
	}
}

// The scan above is the whole "no credential left in results" claim, so it has to be able to fail: a login a
// cleanup missed is named here exactly as a real one would be.
func TestBenchConfigLeakScanFindsALeakedAgyLogin(t *testing.T) {
	out := t.TempDir()
	leaked := filepath.Join(out, ".agy-agent-config-123", bench.IsolatedHomeDir, ".gemini", "antigravity-cli", bench.AgyAuthFile)
	if err := os.MkdirAll(filepath.Dir(leaked), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leaked, []byte("synthetic-token"), 0o600); err != nil {
		t.Fatal(err)
	}

	leaks, err := leakedBenchConfigPaths(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(leaks, "\n"), leaked) {
		t.Fatalf("leaks = %v, want the leaked agy login named: a scan that cannot fail proves nothing", leaks)
	}
}

// setupFakeAgyConfig seeds the operator's agy login under home. Without it the isolated config carries no
// credential at all, so a run that leaked its whole config would still look clean.
func setupFakeAgyConfig(t *testing.T, home string) (dir string, token []byte) {
	t.Helper()
	dir = filepath.Join(home, ".gemini", "antigravity-cli")
	token = []byte("synthetic-agy-token-marker-500")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, bench.AgyAuthFile), token, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, token
}

func setupFakePiConfig(t *testing.T) (dir string, authBytes, modelsBytes []byte) {
	t.Helper()
	dir = t.TempDir()
	authBytes = []byte(`{"synthetic_pi_auth":"marker-pi-123"}`)
	modelsBytes = []byte(`{"synthetic_pi_models":"marker-models-456"}`)
	if err := os.WriteFile(filepath.Join(dir, bench.PiAuthFile), authBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, bench.PiModelsStoreFile), modelsBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	return dir, authBytes, modelsBytes
}

func setupFakeCodexConfig(t *testing.T) (dir string, authBytes []byte) {
	t.Helper()
	dir = t.TempDir()
	authBytes = []byte(`{"synthetic_codex_auth":"marker-codex-789"}`)
	if err := os.WriteFile(filepath.Join(dir, bench.CodexAuthFile), authBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", dir)
	return dir, authBytes
}

func setupMinimalBenchCase(t *testing.T, id string) string {
	t.Helper()
	caseDir := filepath.Join(t.TempDir(), id)
	if err := os.MkdirAll(filepath.Join(caseDir, "fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	key := `{"id":"` + id + `","language":"node","suite":"sh run-tests.sh","defects":[{"id":"D1","file":"src.txt","line":1,"keywords":["unused"]}]}`
	if err := os.WriteFile(filepath.Join(caseDir, "KEY.json"), []byte(key), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, "fixture", "run-tests.sh"), []byte("exit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, "fixture", "src.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return caseDir
}

func TestBenchRunConfigCleanup_PreFixResidual(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	piDir, piAuth, piModels := setupFakePiConfig(t)
	codexDir, codexAuth := setupFakeCodexConfig(t)
	agyDir, agyToken := setupFakeAgyConfig(t, home)

	for _, tc := range []struct {
		name string
		args []string
		// legacy seeds the fixed-name config directory an agy run built before the run-owned path existed.
		legacy bool
	}{
		{
			name: "pi",
			args: []string{"--runner", "pi"},
		},
		{
			name: "codex-none",
			args: []string{"--runner", "codex", "--agent-config", "none"},
		},
		{
			name: "claude-none",
			args: []string{"--runner", "claude", "--agent-config", "none"},
		},
		{
			name:   "agy",
			args:   []string{"--runner", "agy"},
			legacy: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			legacy := filepath.Join(out, ".agy-agent-config")
			// The cleanup owns that one exact name. A sibling of the residue is not residue: deleting it would
			// drop results a rerun into the same --out still needs.
			sibling := filepath.Join(out, "keep-me-dir", "keep-me.txt")
			if err := os.MkdirAll(filepath.Dir(sibling), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sibling, []byte("unrelated"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.legacy {
				residue := filepath.Join(legacy, bench.IsolatedHomeDir, ".gemini", "antigravity-cli", bench.AgyAuthFile)
				if err := os.MkdirAll(filepath.Dir(residue), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(residue, []byte("pre-fix residue"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			noneCases := filepath.Join(t.TempDir(), "none-*")
			args := append(tc.args, "--dry-run", "--cases", noneCases, "--out", out)
			_ = runBenchRun(args)

			if tc.legacy {
				if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
					t.Fatalf("the legacy .agy-agent-config a pre-fix run left was not removed: %v", err)
				}
			}
			if got, err := os.ReadFile(sibling); err != nil || string(got) != "unrelated" {
				t.Fatalf("an unrelated sibling of the legacy config did not survive the run: err=%v got=%q", err, got)
			}
			assertNoLeakedBenchConfig(t, out)
		})
	}

	if got, err := os.ReadFile(filepath.Join(piDir, bench.PiAuthFile)); err != nil || string(got) != string(piAuth) {
		t.Fatalf("pi auth modified: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(piDir, bench.PiModelsStoreFile)); err != nil || string(got) != string(piModels) {
		t.Fatalf("pi models modified: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(codexDir, bench.CodexAuthFile)); err != nil || string(got) != string(codexAuth) {
		t.Fatalf("codex auth modified: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(agyDir, bench.AgyAuthFile)); err != nil || string(got) != string(agyToken) {
		t.Fatalf("agy auth modified: err=%v got=%q", err, got)
	}
}

func TestBenchRunConfigCleanup_NormalRun_PiAndCodex(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	piDir, piAuth, piModels := setupFakePiConfig(t)
	codexDir, codexAuth := setupFakeCodexConfig(t)
	caseDir := setupMinimalBenchCase(t, "case-cleanup-normal")

	binDir := t.TempDir()
	piSeen := filepath.Join(t.TempDir(), "pi-seen")
	piScript := "#!/bin/sh\n" +
		"test -f \"$PI_CODING_AGENT_DIR/auth.json\" || exit 11\n" +
		"test ! -L \"$PI_CODING_AGENT_DIR/auth.json\" || exit 12\n" +
		"echo ok > " + piSeen + "\n" +
		"exit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(piScript), 0o755); err != nil {
		t.Fatal(err)
	}

	codexSeen := filepath.Join(t.TempDir(), "codex-seen")
	codexScript := "#!/bin/sh\n" +
		"test -f \"$CODEX_HOME/auth.json\" || exit 21\n" +
		"test ! -L \"$CODEX_HOME/auth.json\" || exit 22\n" +
		"echo ok > " + codexSeen + "\n" +
		"echo '{\"type\":\"turn.completed\"}'\n" +
		"exit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(codexScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, tc := range []struct {
		name   string
		args   []string
		cfgSub string
		seen   string
	}{
		{
			name:   "pi",
			args:   []string{"--runner", "pi"},
			cfgSub: ".pi-agent-config",
			seen:   piSeen,
		},
		{
			name:   "codex-none",
			args:   []string{"--runner", "codex", "--agent-config", "none"},
			cfgSub: ".codex-none-config",
			seen:   codexSeen,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			args := append(tc.args, "--cases", caseDir, "--out", out, "--bench-dir", t.TempDir(), "--retries", "0")
			code := runBenchRun(args)
			if code != 0 {
				t.Fatalf("expected exit 0 for normal %s run, got %d", tc.name, code)
			}

			if _, err := os.Stat(tc.seen); err != nil {
				t.Fatalf("fake runner did not observe copied non-symlink login file: %v", err)
			}
			assertNoLeakedBenchConfig(t, out)
			if _, err := os.Stat(filepath.Join(out, "summary.md")); err != nil {
				t.Fatalf("expected summary.md to remain in %s: %v", out, err)
			}
		})
	}

	if got, err := os.ReadFile(filepath.Join(piDir, bench.PiAuthFile)); err != nil || string(got) != string(piAuth) {
		t.Fatalf("pi auth modified: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(piDir, bench.PiModelsStoreFile)); err != nil || string(got) != string(piModels) {
		t.Fatalf("pi models modified: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(codexDir, bench.CodexAuthFile)); err != nil || string(got) != string(codexAuth) {
		t.Fatalf("codex auth modified: err=%v got=%q", err, got)
	}
}

func TestBenchRunConfigCleanup_AgentTimeout_PiAndCodex(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	piDir, piAuth, piModels := setupFakePiConfig(t)
	codexDir, codexAuth := setupFakeCodexConfig(t)
	agyDir, agyToken := setupFakeAgyConfig(t, home)
	caseDir := setupMinimalBenchCase(t, "case-cleanup-timeout")

	binDir := t.TempDir()
	sleepScript := "#!/bin/sh\nsleep 2\nexit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(sleepScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(sleepScript), 0o755); err != nil {
		t.Fatal(err)
	}
	// The agy login has to be in the run's own HOME before the agent starts, or a leaked copy would be
	// indistinguishable from a config that never carried one. The marker proves the check ran: this case expects
	// a timeout either way, so an agent that never saw the login would otherwise pass unnoticed.
	agySeen := filepath.Join(t.TempDir(), "agy-seen")
	agyScript := "#!/bin/sh\n" +
		"test -f \"$HOME/.gemini/antigravity-cli/" + bench.AgyAuthFile + "\" || exit 31\n" +
		"test ! -L \"$HOME/.gemini/antigravity-cli/" + bench.AgyAuthFile + "\" || exit 32\n" +
		"echo ok > " + agySeen + "\n" +
		"sleep 2\nexit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(agyScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, tc := range []struct {
		name   string
		args   []string
		cfgSub string
		seen   string
	}{
		{
			name:   "pi",
			args:   []string{"--runner", "pi"},
			cfgSub: ".pi-agent-config",
		},
		{
			name:   "codex-none",
			args:   []string{"--runner", "codex", "--agent-config", "none"},
			cfgSub: ".codex-none-config",
		},
		{
			name:   "claude-none",
			args:   []string{"--runner", "claude", "--agent-config", "none"},
			cfgSub: ".claude-none-config",
		},
		{
			name:   "agy",
			args:   []string{"--runner", "agy"},
			cfgSub: ".agy-agent-config",
			seen:   agySeen,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			args := append(tc.args, "--cases", caseDir, "--out", out, "--bench-dir", t.TempDir(), "--timeout", "150ms", "--retries", "0")
			code := runBenchRun(args)
			if code == 0 {
				t.Fatalf("expected non-zero exit on agent timeout, got 0")
			}
			if tc.seen != "" {
				if _, err := os.Stat(tc.seen); err != nil {
					t.Fatalf("the fake agy never saw the copied login in the run's HOME: %v", err)
				}
			}
			assertNoLeakedBenchConfig(t, out)
			if _, err := os.Stat(filepath.Join(out, "summary.md")); err != nil {
				t.Fatalf("expected summary.md to remain after timeout: %v", err)
			}
		})
	}

	if got, err := os.ReadFile(filepath.Join(piDir, bench.PiAuthFile)); err != nil || string(got) != string(piAuth) {
		t.Fatalf("pi auth modified: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(piDir, bench.PiModelsStoreFile)); err != nil || string(got) != string(piModels) {
		t.Fatalf("pi models modified: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(codexDir, bench.CodexAuthFile)); err != nil || string(got) != string(codexAuth) {
		t.Fatalf("codex auth modified: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(agyDir, bench.AgyAuthFile)); err != nil || string(got) != string(agyToken) {
		t.Fatalf("agy auth modified: err=%v got=%q", err, got)
	}
}

func TestBenchRunConfigCleanup_BorrowedDirUntouched(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	borrowed := t.TempDir()
	marker := filepath.Join(borrowed, "keep-me.txt")
	if err := os.WriteFile(marker, []byte("borrowed-marker"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := t.TempDir()
	noneCases := filepath.Join(t.TempDir(), "none-*")
	_ = runBenchRun([]string{"--runner", "pi", "--agent-config", borrowed, "--dry-run", "--cases", noneCases, "--out", out})

	if got, err := os.ReadFile(marker); err != nil || string(got) != "borrowed-marker" {
		t.Fatalf("borrowed dir was touched or removed: err=%v got=%q", err, got)
	}
}

func TestBenchRunConfigCleanup_RefusalBeforeRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setupFakePiConfig(t)

	out := t.TempDir()
	code := runBenchRun([]string{"--runner", "pi", "--empty-base", "--cases", filepath.Join(t.TempDir(), "none-*"), "--out", out})
	if code != 2 {
		t.Fatalf("expected exit 2 for --empty-base without --as-change, got %d", code)
	}
	assertNoLeakedBenchConfig(t, out)
}

func TestBenchRunConfigCleanup_ErrorNotSwallowed(t *testing.T) {
	parent := t.TempDir()
	locked := filepath.Join(parent, "locked")
	child := filepath.Join(locked, "cfg")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "auth.json"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	var errBuf bytes.Buffer
	err := cleanupOwnedBenchConfig(child, &errBuf)
	if err == nil {
		t.Fatal("expected cleanupOwnedBenchConfig to return error when dir cannot be removed")
	}
	if !strings.Contains(errBuf.String(), "bench config cleanup:") {
		t.Fatalf("expected error message in stderr, got %q", errBuf.String())
	}
}

func TestBenchRunConfigCleanup_PreservesPreExistingFixedPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setupFakePiConfig(t)
	setupFakeCodexConfig(t)
	caseDir := setupMinimalBenchCase(t, "case-preexisting")

	binDir := t.TempDir()
	piScript := "#!/bin/sh\ntest -f \"$PI_CODING_AGENT_DIR/auth.json\" || exit 11\nexit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(piScript), 0o755); err != nil {
		t.Fatal(err)
	}
	codexScript := "#!/bin/sh\ntest -f \"$CODEX_HOME/auth.json\" || exit 21\nexit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(codexScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	t.Run("pi-preexisting-dir", func(t *testing.T) {
		out := t.TempDir()
		preExisting := filepath.Join(out, ".pi-agent-config")
		if err := os.MkdirAll(preExisting, 0o755); err != nil {
			t.Fatal(err)
		}
		keepFile := filepath.Join(preExisting, "prior-unrelated.txt")
		if err := os.WriteFile(keepFile, []byte("keep-prior"), 0o644); err != nil {
			t.Fatal(err)
		}

		_ = runBenchRun([]string{"--runner", "pi", "--cases", caseDir, "--out", out, "--bench-dir", t.TempDir(), "--retries", "0"})

		if got, err := os.ReadFile(keepFile); err != nil || string(got) != "keep-prior" {
			t.Fatalf("pre-existing .pi-agent-config was deleted or modified: err=%v got=%q", err, got)
		}
	})

	t.Run("codex-preexisting-symlink", func(t *testing.T) {
		out := t.TempDir()
		targetDir := t.TempDir()
		targetFile := filepath.Join(targetDir, "prior-target.txt")
		if err := os.WriteFile(targetFile, []byte("keep-target"), 0o644); err != nil {
			t.Fatal(err)
		}
		preExisting := filepath.Join(out, ".codex-none-config")
		if err := os.Symlink(targetDir, preExisting); err != nil {
			t.Fatal(err)
		}

		_ = runBenchRun([]string{"--runner", "codex", "--agent-config", "none", "--cases", caseDir, "--out", out, "--bench-dir", t.TempDir(), "--retries", "0"})

		if _, err := os.Lstat(preExisting); err != nil {
			t.Fatalf("pre-existing .codex-none-config symlink was deleted: %v", err)
		}
		if got, err := os.ReadFile(targetFile); err != nil || string(got) != "keep-target" {
			t.Fatalf("pre-existing symlink target was modified: err=%v got=%q", err, got)
		}
	})
}
