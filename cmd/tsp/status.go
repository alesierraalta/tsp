// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/buildinfo"
	"github.com/alesierraalta/tsp/internal/feedback"
	"github.com/alesierraalta/tsp/internal/state"
	"github.com/alesierraalta/tsp/internal/tui"
	"github.com/alesierraalta/tsp/internal/update"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

type statusFeature struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Enabled bool   `json:"enabled"`
}

type statusReport struct {
	StateRoot        string          `json:"stateRoot"`
	StateExists      bool            `json:"stateExists"`
	InstalledVersion string          `json:"installedVersion"`
	AvailableVersion string          `json:"availableVersion"`
	Features         []statusFeature `json:"features"`
}

const unknownAvailableVersion = "unknown (no update check yet)"

// statusView assembles the status table once for both `status` and the TUI's status pane.
func statusView() (tui.StatusView, error) {
	path, err := state.Path()
	if err != nil {
		return tui.StatusView{}, err
	}
	stateExists := true
	if _, err := os.Stat(path); os.IsNotExist(err) {
		stateExists = false
	} else if err != nil {
		return tui.StatusView{}, err
	}
	features, err := currentFeatureStates()
	if err != nil {
		return tui.StatusView{}, err
	}
	// The available version is the last check's cached answer, never a live probe: status and
	// the TUI must work offline, so an unreadable or failed check falls back to the unknown string.
	available := unknownAvailableVersion
	if cache, err := update.LoadCache(); err == nil && cache.AvailableVersion != "" {
		available = cache.AvailableVersion
	}
	return tui.StatusView{
		StateRoot:        filepath.Dir(path),
		StateExists:      stateExists,
		InstalledVersion: buildinfo.Version,
		AvailableVersion: available,
		Features:         features,
	}, nil
}

// runUpdate checks the module proxy for the latest tag, refreshes the cache `status` reads, and
// installs through `go install` when this build is behind. The binary a fresh install lands on
// only runs after a restart, so success points at a new shell instead of claiming this process
// became the new version. TSP_UPDATE_BASE_URL is canonical; the pre-rename
// TPP_UPDATE_BASE_URL and then the legacy RDD_PLUS_UPDATE_BASE_URL are read while the newer name is
// unset. An empty value means the public Go module proxy (tests point the check at a local one).
func runUpdate(args []string) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	checkOnly := fs.Bool("check", false, "only check and refresh the cache; never install")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "update: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	baseURL := os.Getenv("TSP_UPDATE_BASE_URL")
	if baseURL == "" {
		baseURL = os.Getenv("TPP_UPDATE_BASE_URL")
	}
	if baseURL == "" {
		baseURL = os.Getenv("RDD_PLUS_UPDATE_BASE_URL")
	}
	checker := update.Checker{BaseURL: baseURL}
	result, err := checker.Check(context.Background())
	if err != nil {
		// A failed check still lands in the cache so the record shows a check was attempted;
		// status keeps reporting the unknown string because no version was learned.
		_, _ = update.SaveCache(update.Cache{CheckedAt: time.Now().UTC().Format(time.RFC3339), Error: err.Error()})
		fmt.Fprintln(os.Stderr, "update:", err)
		return 1
	}
	if _, err := update.SaveCache(update.Cache{
		AvailableVersion: result.Latest,
		CheckedAt:        time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		fmt.Fprintln(os.Stderr, "update: cache:", err)
	}
	if result.Relation == update.Unknown {
		fmt.Println(update.Uncomparable(buildinfo.Version, result.Latest))
		return 0
	}
	if result.Relation != update.Behind {
		fmt.Printf("already up to date (installed %s, latest %s)\n", buildinfo.Version, result.Latest)
		return 0
	}
	if *checkOnly {
		fmt.Printf("update available (installed %s, latest %s)\n", buildinfo.Version, result.Latest)
		return 0
	}
	// go install writes to GOBIN, which need not be where the running binary lives: PATH and the Stop hook
	// would keep the old version (issue #144). The release goes where this binary is.
	gobin, err := runningBinaryDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "update: cannot locate the running binary:", err)
		return 1
	}
	// A binary in a directory this user cannot write (a system bin dir) cannot be replaced in place; say so
	// before go reports a bare permission error.
	if probe, err := os.CreateTemp(gobin, ".tsp-update-*"); err != nil {
		fmt.Fprintf(os.Stderr, "update: %s is not writable, so the running binary cannot be replaced there: %v\n", gobin, err)
		return 1
	} else {
		probe.Close()
		os.Remove(probe.Name())
	}
	err = update.RunInstall(result.Latest, exec.LookPath, func(name string, argv ...string) error {
		fmt.Printf("go found; running: GOBIN=%s %s\n", gobin, strings.Join(append([]string{name}, argv...), " "))
		// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the tool's own argv, from a release the update check validated
		cmd := exec.Command(name, argv...)
		cmd.Env = append(os.Environ(), "GOBIN="+gobin)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	})
	switch {
	case errors.Is(err, update.ErrGoMissing):
		fmt.Printf("go is not on PATH; run this from a shell with Go installed:\nGOBIN=%s %s\n", shellQuote(gobin), update.InstallCommand(result.Latest))
		return 0
	case err != nil:
		fmt.Fprintln(os.Stderr, "update:", err)
		return 1
	}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	target := "tsp" + map[bool]string{true: ".exe"}[strings.HasSuffix(exe, ".exe")]
	if filepath.Base(exe) != target {
		link := filepath.Join(gobin, fmt.Sprintf(".tpp-update-link-%d", os.Getpid()))
		err = os.Symlink(target, link)
		if err == nil {
			err = os.Rename(link, exe)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "update: installed tsp %s, but %s still points at the old build: %v\n", result.Latest, filepath.Base(exe), err)
		return 1
	}
	if filepath.Base(exe) == target {
		fmt.Printf("installed tsp %s into %s; restart your shell, confirm with `tsp version`, then run `tsp sync` to move your hooks to tsp\n", result.Latest, gobin)
	} else {
		fmt.Printf("installed tsp %s (tpp is now tsp) into %s; restart your shell, confirm with `tsp version`, then run `tsp sync` to move your hooks to tsp\n", result.Latest, gobin)
	}
	return 0
}

func runStatus(args []string) int {
	jsonOutput := false
	for _, arg := range args {
		if arg == "--json" {
			jsonOutput = true
			continue
		}
		fmt.Fprintf(os.Stderr, "status: unknown argument %q\n", arg)
		return 2
	}

	view, err := statusView()
	if err != nil {
		fmt.Fprintln(os.Stderr, "status:", err)
		return 1
	}
	report := statusReport{
		StateRoot:        view.StateRoot,
		StateExists:      view.StateExists,
		InstalledVersion: view.InstalledVersion,
		AvailableVersion: view.AvailableVersion,
		Features:         make([]statusFeature, len(view.Features)),
	}
	for i, row := range view.Features {
		report.Features[i] = statusFeature{ID: row.ID, Title: row.Title, Enabled: row.Enabled}
	}
	if jsonOutput {
		encoded, err := json.Marshal(report)
		if err != nil {
			fmt.Fprintln(os.Stderr, "status:", err)
			return 1
		}
		return writeJSONDocument("status", os.Stdout, encoded)
	}
	fmt.Printf("State root: %s\nState exists: %s\nInstalled version: %s\nAvailable version: %s\n\nFeatures:\n", report.StateRoot, yesNo(report.StateExists), report.InstalledVersion, report.AvailableVersion)
	fmt.Println("ID\tTitle\tState")
	for _, item := range report.Features {
		fmt.Printf("%s\t%s\t%s\n", item.ID, item.Title, enabledState(item.Enabled))
	}
	// An unreadable ledger or cursor stays silent here: status is a glance, `tsp feedback` names the error.
	if pendingCount, err := feedback.PendingCount(defaultConfigDir()); err == nil && pendingCount > 0 {
		fmt.Printf("\nPending feedback: %d report(s) since the review cursor; read them with `tsp feedback --pending`\n", pendingCount)
	}
	return 0
}
