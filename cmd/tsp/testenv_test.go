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
	"time"
)

// cliChildTimeout bounds every CLI child a test starts. A probe that hangs is ended with its process group
// instead of holding the test binary past its own deadline.
const cliChildTimeout = 60 * time.Second

// cliEnv is the environment one CLI child runs with: TSP_HOME and its siblings pointed at home, the caller's
// extra entries after them, and nothing left of the test's own GIT_* environment or of the home variables this
// function provides. A child then answers about the directory it was given, not about the shell that started
// the test (#502). When ceiling is set, git stops its repository search there.
func cliEnv(home, ceiling string, extra []string) []string {
	env := make([]string, 0, len(os.Environ())+5)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "GIT_") || cliHomeEntry(entry) {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "TSP_HOME="+home, "TPP_HOME=", "RDD_PLUS_HOME=", "TSP_RUN_ID=")
	if ceiling != "" {
		env = append(env, "GIT_CEILING_DIRECTORIES="+ceiling)
	}
	return append(env, extra...)
}

// cliHomeEntry reports whether entry sets one of the home variables cliEnv provides: a duplicate appended
// later loses to the inherited one, so the value a test asks for must replace it.
func cliHomeEntry(entry string) bool {
	return strings.HasPrefix(entry, "TSP_HOME=") || strings.HasPrefix(entry, "TPP_HOME=") ||
		strings.HasPrefix(entry, "RDD_PLUS_HOME=") || strings.HasPrefix(entry, "TSP_RUN_ID=")
}

// cliCeiling is the directory git must not climb past when it searches from dir: dir's parent, so the
// directory a test hands the CLI is the top of what it may discover.
func cliCeiling(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	return filepath.Dir(abs)
}

// cliRun runs one CLI child under ctx's deadline, in a process group of its own, and returns its streams and
// exit code apart. The group is ended when the test ends, however it ends, so nothing a CLI test starts
// outlives the test that started it; a child its deadline killed exits with -1.
func cliRun(t *testing.T, ctx context.Context, dir, bin, stdin string, env []string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	processGroup(cmd)
	// A descendant the kill did not reach still holds the output pipes, and Wait reads them to end of file.
	cmd.WaitDelay = waitDelayAfterKill
	t.Cleanup(func() { _ = killGroup(cmd) })
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	switch {
	case err == nil:
		return stdout.String(), stderr.String(), 0
	case ctx.Err() != nil:
		return stdout.String(), stderr.String(), -1
	case errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success():
		// The command itself succeeded; only a process it left behind still held the pipes.
		return stdout.String(), stderr.String(), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return stdout.String(), stderr.String(), ee.ExitCode()
	}
	t.Fatalf("run %v in %s: %v", args, dir, err)
	return "", "", -1
}

// #502 S1: a child a CLI test starts is bounded by a deadline and ended with its process group. A probe that
// hangs on a descendant holds the test binary until its own timeout, and leaves that descendant running after
// the test that started it is gone, unless the run ends the whole tree.
func TestCLIChildTimeoutKillsItsProcessGroup(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not installed")
	}
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc to observe a survivor by")
	}
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "grandchild.pid")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, _, code := cliRun(t, ctx, dir, "sh", "", cliEnv(t.TempDir(), "", nil), "-c", "sleep 30 & echo $! > "+pidFile+"; wait")
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the child hit its 500ms deadline but the run returned after %s: its grandchild held it", took.Round(time.Second))
	}
	if code == 0 {
		t.Fatalf("exit = 0, want the child ended by its deadline instead of finishing on its own")
	}
	if grandchildSurvived(t, pidFile) {
		t.Fatal("a grandchild of the timed-out child outlived the test that started it")
	}
}

// grandchildSurvived reports whether the process whose pid the timed-out run wrote is still alive, killing it
// if so, so a failing test does not leave it behind either.
func grandchildSurvived(t *testing.T, pidFile string) bool {
	t.Helper()
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the run never started its grandchild: %v", err)
	}
	pid := strings.TrimSpace(string(raw))
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join("/proc", pid)); err != nil {
			return false
		}
	}
	return true
}
