//go:build !linux && !darwin

package bench

import (
	"os/exec"
	"time"
)

// boundProcessTree has no process groups to kill here; it still stops Wait from blocking on a pipe a
// surviving child holds open.
func boundProcessTree(cmd *exec.Cmd) {
	cmd.WaitDelay = 2 * time.Second
}

// runBoundedMeasured runs a bounded command; the resource fields are not recorded on this platform.
func runBoundedMeasured(cmd *exec.Cmd) (RunResources, error) {
	return RunResources{}, runBounded(cmd)
}

// runBounded runs a bounded command; with no process groups or /proc there is nothing left to end here, but a
// leftover child holding the output still must not turn a passing command into a failure.
func runBounded(cmd *exec.Cmd) error {
	return commandOutcome(cmd, cmd.Run())
}
