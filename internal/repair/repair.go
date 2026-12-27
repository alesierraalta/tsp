// Package repair brings a broken installation back to what doctor reports healthy: it
// re-syncs drifted or missing managed skills through the sync planner and re-wires the Stop
// hook when settings.json lost it or points at a different binary, never touching foreign or
// modified-user files without force.
package repair

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/alesierraalta/tsp/internal/doctor"
	"github.com/alesierraalta/tsp/internal/manifest"
	"github.com/alesierraalta/tsp/internal/sync"
)

// Options controls a repair run.
type Options struct {
	DryRun    bool
	Force     bool
	ConfigDir string
}

// Report says what repair found, did, or would do. Problems is what the first doctor pass
// classified as repairable; Remaining is what the post-repair pass still sees (filled only on
// a real run). Sync carries the re-sync detail.
type Report struct {
	DryRun          bool
	ConfigDir       string
	Problems        []string
	AlreadyHealthy  bool
	SettingsChanged bool
	RemovedHooks    []string
	Sync            sync.Report
	// PiSync carries the re-sync of the opt-in Pi host, present only when its extension needed
	// repair; the Claude host is the Sync above.
	PiSync *sync.Report
	// MadeReadable names the Pi extension files nobody could read. A dry run lists them and changes no mode.
	MadeReadable []string
	Remaining    []string

	completed bool // the post-repair inspection ran; Remaining is final
}

// String renders the report for a terminal. An empty string means the run failed before it
// classified anything, so the caller prints only the error.
func (r Report) String() string {
	if r.AlreadyHealthy {
		return "already healthy\n"
	}
	if len(r.Problems) == 0 {
		return ""
	}
	var b strings.Builder
	prefix := ""
	if r.DryRun {
		prefix = "[dry-run] "
	}
	fmt.Fprintf(&b, "%srepair found %d problem(s):\n", prefix, len(r.Problems))
	for _, p := range r.Problems {
		fmt.Fprintf(&b, "%s  %s\n", prefix, p)
	}
	r.writeLocalChanges(&b, prefix)
	b.WriteString(r.Sync.String())
	if r.PiSync != nil {
		b.WriteString(r.PiSync.String())
	}
	r.writeRemaining(&b)
	return b.String()
}

// writeLocalChanges names what repair itself changed, apart from what the two syncs report.
func (r Report) writeLocalChanges(b *strings.Builder, prefix string) {
	if r.SettingsChanged || len(r.RemovedHooks) > 0 {
		path := filepath.Join(r.ConfigDir, "settings.json")
		if r.DryRun {
			fmt.Fprintf(b, "%sStop gate would be rewired in %s\n", prefix, path)
		} else {
			fmt.Fprintf(b, "%sStop gate rewired in %s\n", prefix, path)
		}
	}
	for _, h := range r.RemovedHooks {
		fmt.Fprintf(b, "%sremoved previous gate hook: %s\n", prefix, h)
	}
	for _, path := range r.MadeReadable {
		if r.DryRun {
			fmt.Fprintf(b, "%s%s would be made readable; its content is compared only then\n", prefix, path)
		} else {
			fmt.Fprintf(b, "%s made readable\n", path)
		}
	}
}

// writeRemaining closes a real run with what the post-repair inspection still sees.
func (r Report) writeRemaining(b *strings.Builder) {
	if r.completed && !r.DryRun {
		if len(r.Remaining) == 0 {
			fmt.Fprintf(b, "after repair: healthy\n")
		} else {
			fmt.Fprintf(b, "after repair: %d problem(s) remain:\n", len(r.Remaining))
			for _, p := range r.Remaining {
				fmt.Fprintf(b, "  %s\n", p)
			}
		}
	}
}

// Run inspects opts.ConfigDir with the doctor, re-wires the Stop hook when it is missing or
// points at a different binary, re-syncs drifted or missing managed skills through the sync
// planner, and on a real run re-inspects to report what remains. It runs against the single
// Claude host only — discovery multi-host is sync's job, not the doctor-guided fix's. A dry
// run classifies and plans but writes nothing.
func Run(opts Options) (Report, error) {
	binPath, err := os.Executable()
	if err != nil {
		return Report{}, err
	}
	binPath, err = filepath.Abs(binPath)
	if err != nil {
		return Report{}, err
	}
	desired := sync.HookCommand(binPath)
	report := Report{DryRun: opts.DryRun, ConfigDir: opts.ConfigDir}
	home := homeOf(opts.ConfigDir)

	before := doctor.Run(opts.ConfigDir, exec.LookPath)
	report.Problems = classify(before, desired)
	piBefore := piExtension(home, opts.ConfigDir)
	piOwed := piProblems(piBefore)
	report.Problems = append(report.Problems, piOwed...)
	if len(report.Problems) == 0 {
		report.AlreadyHealthy = true
		return report, nil
	}

	if !before.HookWired || before.HookCommand != desired {
		changed, removed, err := sync.RewireStopHook(opts.ConfigDir, binPath, opts.DryRun)
		report.SettingsChanged = changed
		report.RemovedHooks = removed
		if err != nil {
			return report, err
		}
	}

	syncReport, err := sync.Sync(opts.ConfigDir, binPath, sync.Options{DryRun: opts.DryRun, Force: opts.Force})
	report.Sync = syncReport
	if err != nil {
		return report, err
	}

	if len(piOwed) > 0 {
		if err := repairPi(&report, home, binPath, piBefore.ExtensionPath, opts); err != nil {
			return report, err
		}
	}

	if !opts.DryRun {
		after := doctor.Run(opts.ConfigDir, exec.LookPath)
		report.Remaining = classify(after, desired)
		report.Remaining = append(report.Remaining, piProblems(piExtension(home, opts.ConfigDir))...)
		report.completed = true
	}
	return report, nil
}

// repairPi re-syncs the Pi host. The planner reads a destination before it decides, so a copy nobody can read
// fails the whole host plan. Repair is the explicit fixer: it makes the file readable first, so the plan can back
// up what is there and replace it.
func repairPi(report *Report, home, binPath, entry string, opts Options) error {
	locked, err := unreadableExtensionFiles(entry)
	if err != nil {
		return err
	}
	report.MadeReadable = locked
	if opts.DryRun && len(locked) > 0 {
		return nil
	}
	for _, path := range locked {
		if err := os.Chmod(path, 0o644); err != nil {
			return fmt.Errorf("make %s readable: %w", path, err)
		}
	}
	piReport, err := sync.SyncHosts([]sync.Host{sync.PiHost(home)}, binPath, sync.Options{DryRun: opts.DryRun, Force: opts.Force})
	report.PiSync = &piReport
	return err
}

// homeOf is the home directory a config dir lives under, where the opt-in Pi host keeps its
// extension; an unnamed config dir names no home.
func homeOf(configDir string) string {
	if configDir == "" {
		return ""
	}
	return filepath.Dir(configDir)
}

// piExtension reports the Pi host when this machine has one, so repair can see its extension
// without installing the opt-in host on machines that never asked for it.
func piExtension(home, configDir string) *doctor.HostStatus {
	if home == "" {
		return nil
	}
	for _, host := range doctor.HostInventory(home, configDir) {
		if host.Name == "pi" {
			return &host
		}
	}
	return nil
}

// unreadableExtensionFiles lists the installed extension files whose permissions keep them from being read.
func unreadableExtensionFiles(entry string) ([]string, error) {
	files, err := manifest.ComponentFiles("tpp")
	if err != nil {
		return nil, err
	}
	var locked []string
	for _, file := range files {
		path := filepath.Join(filepath.Dir(entry), filepath.FromSlash(file.Rel))
		if _, err := os.ReadFile(path); errors.Is(err, fs.ErrPermission) {
			locked = append(locked, path)
		}
	}
	return locked, nil
}

// piProblems names what repair owes the Pi host: an extension that is there and wrong, and the
// skills an installed extension still needs, even when the extension itself is current. An absent
// extension is the opt-in default and owes nothing.
func piProblems(status *doctor.HostStatus) []string {
	if status == nil {
		return nil
	}
	var problems []string
	switch status.ExtensionState {
	case doctor.ExtensionCurrent, doctor.ExtensionAbsent:
	default:
		problems = append(problems, "pi extension "+status.ExtensionState)
	}
	return append(problems, doctor.PiSkillProblems(*status)...)
}

// classify extracts the four problems repair fixes from a doctor pass: a missing skill, a
// drifted skill, an unwired Stop hook, and a Stop hook pointing at a different binary.
// doctor's own Problems list is not used — it also carries git/probe findings repair cannot
// fix — and BinariesDiffer is left out on purpose: rewiring to the same command changes nothing.
func classify(r doctor.Report, desired string) []string {
	var out []string
	for _, s := range r.Skills {
		switch {
		case s.Foreign:
			// another tool's skill; leave it alone
		case !s.Installed:
			out = append(out, "skill not installed: "+s.Name)
		case !s.Matches:
			out = append(out, "skill differs from the embedded version: "+s.Name)
		}
	}
	switch {
	case !r.HookWired:
		out = append(out, "Stop hook not wired in settings.json")
	case r.HookCommand != desired:
		out = append(out, "Stop hook points at a different binary: "+r.HookCommand)
	}
	return out
}
