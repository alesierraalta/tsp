//go:build !linux

package bench

import "os/exec"

// resourceSampler is a no-op off Linux: the fields are not recorded there, never zero.
type resourceSampler struct{}

// startResourceSampler returns a sampler that records nothing.
func startResourceSampler(cmd *exec.Cmd) *resourceSampler { return &resourceSampler{} }

// stop ends the sampling.
func (s *resourceSampler) stop() {}

// resources collects what the run recorded: nothing off Linux.
func (s *resourceSampler) resources(cmd *exec.Cmd) RunResources { return RunResources{} }

// readMachineInfo is not recorded off Linux.
func readMachineInfo() *MachineInfo { return nil }
