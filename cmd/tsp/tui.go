// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"fmt"

	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/tui"
	"os"
	"runtime"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

// runTUI wires the interactive menu to the same sources the subcommands read. The guard runs before
// tui.Run: raw mode exists only on linux/darwin terminals, and a pipe cannot be driven key-per-key,
// so a non-TTY stdin or stdout (or any other OS) is refused with the non-interactive equivalents instead.
func runTUI(args []string) int {
	if len(args) > 0 {
		fmt.Fprintf(os.Stderr, "tui: unexpected argument %q\n", args[0])
		return 2
	}
	isTTY := tui.IsTerminal(os.Stdin) && tui.IsTerminal(os.Stdout)
	supportedOS := runtime.GOOS == "linux" || runtime.GOOS == "darwin"
	if !isTTY || !supportedOS {
		fmt.Fprintln(os.Stderr, "tui: needs an interactive terminal; use status, feature, or sync --dry-run instead")
		return 1
	}
	if err := tui.Run(os.Stdin, os.Stdout, tui.Deps{
		Status:     statusView,
		Features:   currentFeatureStates,
		SetFeature: feature.Set,
		Preview:    feature.Preview,
		SyncPlan:   syncPlan,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "tui:", err)
		return 1
	}
	return 0
}
