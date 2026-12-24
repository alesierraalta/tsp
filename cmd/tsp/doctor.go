// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"encoding/json"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/doctor"
	"github.com/alesierraalta/tsp/internal/mode"
	"github.com/alesierraalta/tsp/internal/repair"
	"github.com/alesierraalta/tsp/internal/sync"
	"os"
	"path/filepath"
	"strings"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

// runUninstall takes the installation off the machine: state decides what was installed, so no
// discovery runs here. An explicit --config-dir only redirects the hook unwire; without it the
// recorded host directory wins, because that is where the gate was wired. A modified file stops
// the whole run before anything is deleted (exit 1 naming --force), so a refusal never leaves a
// half-uninstalled tree.
func runUninstall(args []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	dryRun := fs.Bool("dry-run", false, "print the plan and write nothing")
	orphans := fs.Bool("orphans", false, "also remove recorded assets the manifest no longer ships")
	force := fs.Bool("force", false, "snapshot modified files to the central backup store, then remove them")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "uninstall: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	// The flag carries a default for --help, but only an explicit value may override what state
	// recorded: the default would unwire ~/.claude while the gate lives wherever sync installed it.
	explicitConfigDir, home := "", ""
	if flagSet(fs, "config-dir") {
		explicitConfigDir = *configDir
	} else if dir, err := os.UserHomeDir(); err == nil {
		home = dir
	}
	report, err := sync.Uninstall(sync.UninstallOptions{
		DryRun:    *dryRun,
		Orphans:   *orphans,
		Force:     *force,
		ConfigDir: explicitConfigDir,
		Home:      home,
	})
	fmt.Print(report.String())
	if err != nil {
		fmt.Fprintln(os.Stderr, "uninstall:", err)
		return 1
	}
	return 0
}

// runRestore puts a backup store entry back on disk. There is no --config-dir: the manifest
// records absolute original paths, so the store alone decides where the bytes land. Exit 1 is
// operational (no backup, unknown id, a refused path, a failed write), 2 is a usage mistake.
func runRestore(args []string) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	id := fs.String("id", "", "backup id to restore (default: the latest backup)")
	dryRun := fs.Bool("dry-run", false, "print the plan and write nothing")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "restore: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	report, err := sync.Restore(*id, *dryRun)
	// A report from a run that failed before it planned anything says nothing worth printing;
	// a partial apply still shows the files that did land, beside the error naming the one that
	// did not.
	if err == nil || len(report.Restored) > 0 {
		fmt.Print(report.String())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "restore:", err)
		return 1
	}
	return 0
}

// runRepair takes a broken install back to what doctor reports healthy. Exit 1 is operational
// (the running binary cannot be resolved, settings cannot be read, the sync fails), 2 is a
// usage mistake; a dry run and an already-healthy install both exit 0.
func runRepair(args []string) int {
	fs := flag.NewFlagSet("repair", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	dryRun := fs.Bool("dry-run", false, "print the plan and write nothing")
	force := fs.Bool("force", false, "replace files this tool installed that were modified afterwards, after backing them up")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "repair: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	report, err := repair.Run(repair.Options{
		DryRun:    *dryRun,
		Force:     *force,
		ConfigDir: *configDir,
	})
	if text := report.String(); text != "" {
		fmt.Print(text)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "repair:", err)
		return 1
	}
	return 0
}

func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	modeFlag := fs.String("mode", mode.Auto, "harness mode: auto, standalone, or gentle")
	asJSON := fs.Bool("json", false, "machine-readable output")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	// Resolve before inspecting anything: a mode this build cannot run must be refused at the
	// flag, with the reason, rather than answered with a report from a different contract.
	runMode, err := mode.Resolve(*modeFlag, mode.VerifiedGentleSignal())
	if err != nil {
		fmt.Fprintln(os.Stderr, "doctor:", err)
		return 2
	}
	report := doctorReport(*configDir, runMode)
	// The doctor's verdict answers for the hosts it reports: an extension that is there and wrong
	// is not healthy. The setup path shares doctorReport but stays Claude-centered (it refuses
	// --hosts pi), so its verdict must not change here.
	if problems := doctor.HostProblems(report.Hosts); len(problems) > 0 {
		report.Problems = append(report.Problems, problems...)
		report.Healthy = false
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return jsonWriteFailed("doctor", err)
		}
	} else {
		fmt.Print(report.String())
	}
	if report.Healthy {
		return 0
	}
	return 1
}

// selfDir is the directory put first on a spawned agent's PATH, so the agent runs this build when the
// skill tells it to call `tsp plan init`.
// The returned func removes whatever was staged for the run and must be called when the run ends.
func selfDir() (string, func()) {
	exe, err := os.Executable()
	if err != nil {
		return "", func() {}
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	dir, cleanup, err := agentBinDir(exe)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tsp: %v; the agent will run whatever tsp is on PATH\n", err)
		return filepath.Dir(exe), func() {}
	}
	return dir, cleanup
}

// agentBinDir returns a directory whose `tsp` is exe. The agent calls `tsp` by name, so a build saved under
// another name would otherwise lose to the installed one without a word; such a build gets a directory of its
// own holding a `tsp` link to it, removed by the returned func.
func agentBinDir(exe string) (string, func(), error) {
	stem, ext := filepath.Base(exe), ""
	if e := filepath.Ext(stem); strings.EqualFold(e, ".exe") {
		stem, ext = strings.TrimSuffix(stem, e), ".exe"
	}
	if strings.EqualFold(stem, "tsp") {
		return filepath.Dir(exe), func() {}, nil
	}
	dir, err := os.MkdirTemp("", "tsp-agent-bin-")
	if err != nil {
		return "", nil, fmt.Errorf("cannot stage %s as tsp: %w", exe, err)
	}
	cleanup := func() { os.RemoveAll(dir) }
	if err := os.Symlink(exe, filepath.Join(dir, "tsp"+ext)); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("cannot stage %s as tsp: %w", exe, err)
	}
	return dir, cleanup, nil
}
