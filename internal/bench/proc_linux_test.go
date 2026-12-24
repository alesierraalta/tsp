//go:build linux

package bench

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A command without boundProcessTree has no run mark of its own. If its environment carries a
// mark inherited from an enclosing run, runBounded must not treat that mark as its own and kill
// the processes carrying it, its caller included (#838).
func TestRunBoundedWithoutOwnMarkSparesMarkedHelper(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	outerMark := newRunMark()
	helper := helperCmd("sleep")
	helper.Env = append(helper.Env, runMarkEntry(outerMark))
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- helper.Wait() }()
	exited := false
	defer func() {
		if exited {
			return
		}
		_ = helper.Process.Kill()
		select {
		case <-waitCh:
		case <-time.After(2 * time.Second):
		}
	}()

	cmd := helperCmd("quick")
	cmd.Env = append(cmd.Env, runMarkEntry(outerMark))
	if err := runBounded(cmd); err != nil {
		t.Fatalf("the run failed: %v", err)
	}
	select {
	case err := <-waitCh:
		exited = true
		t.Fatalf("runBounded killed the process carrying the inherited mark: helper wait = %v", err)
	case <-time.After(500 * time.Millisecond):
	}
}

// Through a per-test suite, a test that runs a command without its own mark must not take the
// suite down with it: the suite still exits 0 and reports that test (#838).
func TestPerTestNestedRunWithoutOwnMarkDoesNotKillSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skipf("repository root not found above the test: %v", err)
	}
	const name = "github.com/alesierraalta/tsp/internal/bench.TestRunBoundedMeasuredWithoutMarkNotRecorded"
	outcomes, code, out, err := PerTest(root, "go test -count=1 -run ^TestRunBoundedMeasuredWithoutMarkNotRecorded$ ./internal/bench", 2*time.Minute)
	if err != nil || code != 0 || !outcomes[name] {
		t.Fatalf("PerTest = outcomes %v, code %d, err %v, want code 0 reporting %s; output:\n%s", outcomes, code, err, name, tail(out, 2000))
	}
}
