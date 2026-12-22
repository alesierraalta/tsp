package findings

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPushGuardDeadlineStopsHangingGit(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")

	sleepPath, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep binary not found")
	}

	// Fake git that sleeps far longer than the deadline.
	fakeBin := t.TempDir()
	fakeGit := filepath.Join(fakeBin, "git")
	script := "#!/bin/sh\nexec " + sleepPath + " 30\n"
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin)

	prev := pushGuardTimeout
	pushGuardTimeout = 150 * time.Millisecond
	defer func() { pushGuardTimeout = prev }()

	start := time.Now()
	out, code := PushGuard([]string{"push", "origin", "feat"})
	elapsed := time.Since(start)

	if elapsed > 3*time.Second {
		t.Fatalf("PushGuard took %v, expected deadline near 150ms", elapsed)
	}
	if code == ExitPushAllow {
		t.Fatalf("hanging git allowed push silently; got (%q, %d)", out, code)
	}
	if !strings.Contains(strings.ToLower(out), "deadline") {
		t.Errorf("expected deadline reason in output, got:\n%s", out)
	}
}
