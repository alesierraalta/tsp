//go:build linux

package bench

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// resourceSampleInterval is how often the sampler reads /proc while a bounded run is in flight:
// fast enough to catch a tree's memory peak within a fraction of a second, slow enough that the
// scan (every process's environment, looking for the run's mark) stays a small share of the
// bench's own CPU.
const resourceSampleInterval = 250 * time.Millisecond

// resourceSampler samples the resident set of a run's process tree while the run is in flight. The
// tree is identified the way the package identifies a run's descendants: every process the run
// started inherits the run's mark in its environment, so markedProcesses finds them even after they
// are reparented away from the command. The harness's own process carries no mark, and a concurrent
// run's processes carry a different one, so neither is counted.
//
// Peak RSS is the highest sum of the live tree's /proc stat rss fields seen between samples, in
// bytes. Shared pages are counted once per process, so the sum is an upper estimate of the tree's
// memory. CPU seconds are not sampled: they come from the finished command's rusage, which folds in
// every descendant it waited for.
type resourceSampler struct {
	mark    string
	enabled bool
	stopCh  chan struct{}
	doneCh  chan struct{}
	peakRSS int64
	peakSet bool
}

// startResourceSampler starts sampling cmd's marked process tree. It records nothing — the reading
// stays not recorded, never zero — when the command carries no run mark or /proc cannot be read.
func startResourceSampler(cmd *exec.Cmd) *resourceSampler {
	s := &resourceSampler{}
	mark := runMarkOf(cmd)
	if mark == "" {
		return s
	}
	if _, err := os.ReadDir(procRoot); err != nil {
		return s
	}
	s.mark, s.enabled = mark, true
	s.stopCh = make(chan struct{})
	s.doneCh = make(chan struct{})
	go s.loop()
	return s
}

func (s *resourceSampler) loop() {
	defer close(s.doneCh)
	s.sample()
	ticker := time.NewTicker(resourceSampleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			s.sample() // a final sample while any leftover is still alive
			return
		case <-ticker.C:
			s.sample()
		}
	}
}

// sample reads the resident set of every process carrying the run's mark and keeps the highest sum.
func (s *resourceSampler) sample() {
	var sum int64
	read := false
	for _, pid := range markedProcesses(s.mark) {
		rss, ok := procRSS(pid)
		if !ok {
			continue
		}
		sum += rss
		read = true
	}
	if !read {
		return
	}
	s.peakSet = true
	if sum > s.peakRSS {
		s.peakRSS = sum
	}
}

// procRSS reads one process's resident set in bytes from /proc/<pid>/stat.
func procRSS(pid int) (int64, bool) {
	raw, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	fields := statFieldsAfterComm(string(raw))
	// Field 24 overall (rss, in pages) is index 21 after the command name.
	if len(fields) < 22 {
		return 0, false
	}
	pages, err := strconv.ParseInt(fields[21], 10, 64)
	if err != nil || pages < 0 {
		return 0, false
	}
	return pages * int64(os.Getpagesize()), true
}

// stop ends the sampling and waits for the loop to finish: no sample runs after it returns and no
// goroutine is left behind.
func (s *resourceSampler) stop() {
	if !s.enabled {
		return
	}
	close(s.stopCh)
	<-s.doneCh
}

// resources collects what the run recorded: the sampled peak RSS and the CPU seconds of the finished
// command. A sampler that could not start records nothing, never a zero.
func (s *resourceSampler) resources(cmd *exec.Cmd) RunResources {
	var out RunResources
	if !s.enabled {
		return out
	}
	if s.peakSet {
		out.recordPeakRSS(s.peakRSS)
	}
	if cpu, ok := commandCPUSeconds(cmd); ok {
		out.addCPU(cpu)
	}
	return out
}

// commandCPUSeconds reads the CPU seconds the finished command used: user plus system from its
// rusage. The rusage of a waited-for command includes the times of every descendant it waited for
// (cutime and cstime fold in transitively), so the whole waited-for tree is counted once and no
// child is counted twice. It can miss a detached process the command never waited for — one that
// outlives the run and is killed by the bounded cleanup instead.
func commandCPUSeconds(cmd *exec.Cmd) (float64, bool) {
	if cmd.ProcessState == nil {
		return 0, false
	}
	ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
	if !ok {
		return 0, false
	}
	return timevalSeconds(ru.Utime) + timevalSeconds(ru.Stime), true
}

// timevalSeconds converts a syscall.Timeval to seconds.
func timevalSeconds(tv syscall.Timeval) float64 {
	return float64(tv.Sec) + float64(tv.Usec)/1e6
}

// readMachineInfo records the machine once per reading: CPU count, total memory and the 1-minute
// load average at the start, because a loaded machine makes CPU seconds incomparable. It is not
// recorded when /proc cannot be read.
func readMachineInfo() *MachineInfo {
	mem, ok := procMemTotal()
	if !ok {
		return nil
	}
	load, ok := procLoadAverage()
	if !ok {
		return nil
	}
	return &MachineInfo{CPUs: runtime.NumCPU(), MemoryBytes: mem, LoadAverage: load}
}

// procMemTotal reads MemTotal from /proc/meminfo, in bytes.
func procMemTotal() (int64, bool) {
	raw, err := os.ReadFile(procRoot + "/meminfo")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			return 0, false
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || fields[2] != "kB" {
			return 0, false
		}
		return kb * 1024, true
	}
	return 0, false
}

// procLoadAverage reads the 1-minute load average from /proc/loadavg.
func procLoadAverage() (float64, bool) {
	raw, err := os.ReadFile(procRoot + "/loadavg")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 1 {
		return 0, false
	}
	load, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, false
	}
	return load, true
}
