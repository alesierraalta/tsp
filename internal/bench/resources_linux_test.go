//go:build linux

package bench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// The helper re-execs the test binary, so a bounded run under test is a real process tree and the
// measurement is exercised against /proc the way a run sees it. The helper acts only when its
// environment carries the marker; a plain `go test` run of it is a no-op.
const resourceHelperEnv = "GO_WANT_RESOURCE_HELPER"

// helperCmd builds the re-exec of the test binary in one helper mode. CommandContext is required:
// boundProcessTree sets cmd.Cancel, and exec refuses a non-nil Cancel on a plain Command.
func helperCmd(mode string) *exec.Cmd {
	cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=TestResourceHelperProcess")
	cmd.Env = append(os.Environ(), resourceHelperEnv+"=1", "HELPER_MODE="+mode)
	return cmd
}

// helperAlloc allocates n bytes and touches every page so they are resident.
func helperAlloc(n int) []byte {
	buf := make([]byte, n)
	for i := 0; i < len(buf); i += 4096 {
		buf[i] = 1
	}
	return buf
}

// helperBurn burns CPU for d of wall time. On a loaded machine a single-threaded loop may get less
// than a full core, so tests assert lower bounds that allow for starvation, never exact values.
func helperBurn(d time.Duration) {
	deadline := time.Now().Add(d)
	x := 0
	for time.Now().Before(deadline) {
		x++
	}
	_ = x
}

// TestResourceHelperProcess is the re-executed half of the resource tests: it never asserts, it
// only behaves as the process a bounded run would spawn.
func TestResourceHelperProcess(t *testing.T) {
	if os.Getenv(resourceHelperEnv) != "1" {
		return
	}
	switch os.Getenv("HELPER_MODE") {
	case "tree-root":
		buf := helperAlloc(64 << 20)
		helperBurn(500 * time.Millisecond)
		child := helperCmd("tree-child")
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		_ = child.Wait()
		runtime.KeepAlive(buf)
	case "tree-child":
		buf := helperAlloc(32 << 20)
		grandchild := helperCmd("tree-grandchild")
		if err := grandchild.Start(); err != nil {
			os.Exit(2)
		}
		_ = grandchild.Wait()
		helperBurn(500 * time.Millisecond)
		runtime.KeepAlive(buf)
	case "tree-grandchild":
		helperBurn(1000 * time.Millisecond)
	case "small":
		buf := helperAlloc(32 << 20)
		helperBurn(500 * time.Millisecond)
		runtime.KeepAlive(buf)
	case "quick":
		helperBurn(200 * time.Millisecond)
	case "alloc":
		buf := helperAlloc(256 << 20)
		time.Sleep(5 * time.Second)
		runtime.KeepAlive(buf)
	case "burn":
		helperBurn(3 * time.Second)
	case "sleep":
		time.Sleep(30 * time.Second)
	}
	os.Exit(0)
}

// A bounded run's process tree is measured: a root that allocates 64 MB and burns CPU, a child that
// allocates 32 MB and burns CPU, and a grandchild that burns CPU, each waited for in order. Peak
// RSS is the highest sampled sum of the live tree; CPU seconds come from the finished command's
// rusage, which folds in every descendant it waited for. Bounds are lower bounds with starvation
// slack and generous upper bounds, never exact values.
func TestRunBoundedMeasuredTree(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	cmd := helperCmd("tree-root")
	boundProcessTree(cmd)
	resources, err := runBoundedMeasured(cmd)
	if err != nil {
		t.Fatalf("the run failed: %v", err)
	}
	if !resources.Recorded() {
		t.Fatal("the tree was run: nothing was recorded")
	}
	if resources.PeakRSSBytes == nil {
		t.Fatal("peak RSS not recorded")
	}
	peak := *resources.PeakRSSBytes
	// Lower bound: the root's own 64 MB allocation alone. Upper bound: generous headroom over the
	// ~96 MB the tree holds plus the test binary's own footprint.
	if peak < 64<<20 {
		t.Fatalf("peak RSS = %d bytes, want at least the root's 64 MB allocation", peak)
	}
	if peak > 512<<20 {
		t.Fatalf("peak RSS = %d bytes, want a generous upper bound over ~96 MB", peak)
	}
	if resources.CPUSeconds == nil {
		t.Fatal("CPU seconds not recorded")
	}
	cpu := *resources.CPUSeconds
	// Lower bound: half of the 2 s the tree spends burning (starvation slack). Upper: generous.
	if cpu < 1.0 {
		t.Fatalf("CPU seconds = %v, want at least 1 s of the tree's 2 s of burning", cpu)
	}
	if cpu > 30 {
		t.Fatalf("CPU seconds = %v, want a generous upper bound", cpu)
	}
}

// A process outside the run — same machine, same moment, no mark — is not counted: the run
// allocates 32 MB and burns briefly while a sibling allocates 256 MB and burns for seconds. The
// measurement stays below what the sibling alone would add.
func TestRunBoundedMeasuredSparesOutsideProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	siblingAlloc := helperCmd("alloc")
	if err := siblingAlloc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = siblingAlloc.Process.Kill(); _ = siblingAlloc.Wait() }()
	siblingBurn := helperCmd("burn")
	if err := siblingBurn.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = siblingBurn.Process.Kill(); _ = siblingBurn.Wait() }()
	// Let the siblings reach their allocation and burn before the run starts.
	time.Sleep(300 * time.Millisecond)
	cmd := helperCmd("small")
	boundProcessTree(cmd)
	resources, err := runBoundedMeasured(cmd)
	if err != nil {
		t.Fatalf("the run failed: %v", err)
	}
	if resources.PeakRSSBytes == nil || resources.CPUSeconds == nil {
		t.Fatalf("the run was measured: %+v", resources)
	}
	// The run holds 32 MB; if the sibling's 256 MB were counted the peak would reach it, so the
	// upper bound sits between the two.
	if peak := *resources.PeakRSSBytes; peak < 16<<20 || peak > 160<<20 {
		t.Fatalf("peak RSS = %d bytes, want the run's 32 MB and not the sibling's 256 MB", peak)
	}
	// The run burns ~0.5 s; the sibling burns 3 s. The upper bound excludes the sibling.
	if cpu := *resources.CPUSeconds; cpu < 0.05 || cpu > 2.0 {
		t.Fatalf("CPU seconds = %v, want the run's burn and not the sibling's 3 s", cpu)
	}
}

// A timeout still ends the sampling: the run returns, the partial reading is kept (the samples
// taken before the kill and the finished command's rusage), and no sampler goroutine is left
// behind.
func TestRunBoundedMeasuredTimeoutEndsSampling(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestResourceHelperProcess")
	cmd.Env = append(os.Environ(), resourceHelperEnv+"=1", "HELPER_MODE=sleep")
	boundProcessTree(cmd)
	resources, _ := runBoundedMeasured(cmd)
	if !resources.Recorded() {
		t.Fatal("the partial reading is kept")
	}
	if resources.PeakRSSBytes == nil {
		t.Fatal("peak RSS from the samples before the timeout is kept")
	}
	if resources.CPUSeconds == nil {
		t.Fatal("CPU seconds from the finished command's rusage is kept")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("sampler goroutine leaked: %d goroutines before the run, %d after", before, runtime.NumGoroutine())
}

// The sampler's own stop hands the goroutine its exit: after stop returns the loop is done.
func TestResourceSamplerStopEndsTheLoop(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	cmd := helperCmd("sleep")
	boundProcessTree(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	sampler := startResourceSampler(cmd)
	time.Sleep(300 * time.Millisecond)
	sampler.stop()
	select {
	case <-sampler.doneCh:
	default:
		t.Fatal("the sampler loop is still running after stop")
	}
}

// When /proc cannot be read the fields are not recorded, never zero — through the procRoot seam,
// which also covers the machine info.
func TestRunBoundedMeasuredNotRecordedWithoutProc(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	old := procRoot
	procRoot = filepath.Join(t.TempDir(), "no-such-proc")
	defer func() { procRoot = old }()
	if info := readMachineInfo(); info != nil {
		t.Fatalf("machine info with an unreadable /proc = %+v, want not recorded", info)
	}
	cmd := helperCmd("quick")
	boundProcessTree(cmd)
	resources, err := runBoundedMeasured(cmd)
	if err != nil {
		t.Fatalf("the run itself failed: %v", err)
	}
	if resources.Recorded() {
		t.Fatalf("with /proc unreadable nothing is recorded, never zero: %+v", resources)
	}
}

// A command the package did not bound carries no run mark, so there is no tree to identify and
// nothing is recorded.
func TestRunBoundedMeasuredWithoutMarkNotRecorded(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	resources, err := runBoundedMeasured(helperCmd("quick"))
	if err != nil {
		t.Fatalf("the run itself failed: %v", err)
	}
	if resources.Recorded() {
		t.Fatalf("a command without a run mark records nothing: %+v", resources)
	}
}

// The machine is recorded once per reading on a machine with a readable /proc.
func TestReadMachineInfo(t *testing.T) {
	info := readMachineInfo()
	if info == nil {
		t.Skip("/proc is not readable here")
	}
	if info.CPUs < 1 || info.MemoryBytes <= 0 || info.LoadAverage < 0 {
		t.Fatalf("machine info = %+v", info)
	}
}
