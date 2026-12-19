// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/sync"
	"os"
	"path/filepath"
	"strings"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

func runSync(args []string) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	hostsFlag := fs.String("hosts", "", "comma-separated hosts to install into")
	dryRun := fs.Bool("dry-run", false, "print the plan and write nothing")
	force := fs.Bool("force", false, "replace files this tool installed that were modified afterwards, after backing them up")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	selected, err := parseSyncHostsAllowingPi(*hostsFlag, flagSet(fs, "hosts"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync:", err)
		return 2
	}
	code, _ := syncInstall(*configDir, flagSet(fs, "config-dir"), selected, sync.Options{DryRun: *dryRun, Force: *force})
	return code
}

// syncInstall is what sync and setup share: discover the hosts, narrow them to --config-dir and --hosts,
// add the opt-in Pi host only when --hosts named it (setup never can), run the planner, print its
// report, and return the exit code with the hosts it ran against.
func syncInstall(configDir string, explicitConfigDir bool, selected map[string]bool, opts sync.Options) (int, sync.Discovery) {
	discovery := discoverSync(configDir, explicitConfigDir)
	if explicitConfigDir {
		discovery.Hosts = filterSyncHosts(discovery.Hosts, map[string]bool{"claude": true})
	}
	if selected != nil {
		discovery.Hosts = filterSyncHosts(discovery.Hosts, selected)
		if selected["pi"] {
			home, homeErr := os.UserHomeDir()
			if homeErr != nil {
				discovery.Problems = append(discovery.Problems, fmt.Sprintf("the pi host needs a home directory: %v", homeErr))
			} else {
				discovery.Hosts = append(discovery.Hosts, sync.PiHost(home))
			}
		}
	}

	text, err := syncReport(discovery, opts)
	fmt.Print(text)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync:", err)
		return 1, discovery
	}
	// A sync that found no host installed nothing. Exit 0 would tell a scripted install (dotfiles, CI) it
	// succeeded, so it says how to proceed and exits 1, the code doctor uses for "action required".
	if len(discovery.Hosts) == 0 {
		fmt.Println("sync: nothing installed: no host found; install a host (Claude Code creates ~/.claude) or pass --config-dir <dir>")
		return 1, discovery
	}
	return 0, discovery
}

// runningBinaryDir is the directory of the binary that is executing, with symlinks resolved, so an update
// replaces the file PATH and the Stop hook actually run.
func runningBinaryDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe), nil
}

// discoverSync builds the host discovery sync runs against; an explicit --config-dir narrows the
// result to Claude, and a home directory that cannot be determined is a problem to report, not a
// failure, because discovery still answers with what it could see.
func discoverSync(configDir string, explicitConfigDir bool) sync.Discovery {
	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		home = ""
	}
	var discovery sync.Discovery
	if explicitConfigDir {
		discovery = sync.DiscoverHosts(home, configDir)
	} else {
		discovery = sync.DiscoverHosts(home)
	}
	if homeErr != nil {
		discovery.Problems = append(discovery.Problems, fmt.Sprintf("cannot determine home directory: %v", homeErr))
	}
	return discovery
}

// syncReport runs the sync planner over discovery and returns the classified report text: the one
// output path `sync` prints and the TUI's dry-run plan shows.
func syncReport(discovery sync.Discovery, opts sync.Options) (string, error) {
	bin, err := os.Executable()
	if err == nil {
		bin, _ = filepath.Abs(bin)
	}
	report, err := sync.SyncHosts(discovery.Hosts, bin, opts)
	report.LookedFor = discovery.LookedFor
	report.DiscoveryErrors = discovery.Problems
	report.ClaudeConfigDir = discovery.ClaudeConfigDir
	return report.String(), err
}

// syncPlan is the TUI's plan view: the dry-run planner only — writes nothing, forces nothing.
func syncPlan() (string, error) {
	return syncReport(discoverSync("", false), sync.Options{DryRun: true})
}

// parseSyncHosts reads --hosts for setup, which offers only the discovered skill hosts: setup's
// doctor pass and closing report are Claude-centered, so the opt-in Pi host stays a usage error
// there until setup itself learns what a Pi install means (the follow-up task owns that).
func parseSyncHosts(raw string, explicit bool) (map[string]bool, error) {
	return parseHostSelection(raw, explicit, nil)
}

// parseSyncHostsAllowingPi reads --hosts for sync, where naming pi opts into the extension host
// discovery never offers. The selection stays explicit: pi appears only when named, and only the
// hosts named are installed.
func parseSyncHostsAllowingPi(raw string, explicit bool) (map[string]bool, error) {
	return parseHostSelection(raw, explicit, []string{"pi"})
}

func parseHostSelection(raw string, explicit bool, extraKnown []string) (map[string]bool, error) {
	if !explicit {
		return nil, nil
	}
	selected := map[string]bool{}
	known := append(sync.KnownHosts(), extraKnown...)
	knownSet := make(map[string]bool, len(known))
	for _, name := range known {
		knownSet[name] = true
	}
	for _, value := range strings.Split(raw, ",") {
		name := strings.TrimSpace(value)
		if !knownSet[name] {
			return nil, fmt.Errorf("unknown host %q; known hosts: %s", name, strings.Join(known, ", "))
		}
		selected[name] = true
	}
	return selected, nil
}

// commaList splits a comma-separated flag value, so an empty flag selects nothing (and a misspelled name is
// refused by the reader that knows the accepted values, not here).
func commaList(raw string) []string {
	var out []string
	for _, value := range strings.Split(raw, ",") {
		if name := strings.TrimSpace(value); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func filterSyncHosts(hosts []sync.Host, selected map[string]bool) []sync.Host {
	filtered := make([]sync.Host, 0, len(hosts))
	for _, host := range hosts {
		if selected[host.Name] {
			filtered = append(filtered, host)
		}
	}
	return filtered
}
