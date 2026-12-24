package repair_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/assets"
	"github.com/alesierraalta/tsp/internal/repair"
	"github.com/alesierraalta/tsp/internal/sync"
)

// lockedPiExtension installs the shipped Pi extension and takes every permission from the named files.
func lockedPiExtension(t *testing.T, locked ...string) (cfg string, paths []string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	_, cfg = seed(t)
	home := filepath.Dir(cfg)
	if _, err := sync.SyncHosts([]sync.Host{sync.PiHost(home)}, currentBin(t), sync.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, rel := range locked {
		path := filepath.Join(home, ".pi", "agent", "extensions", "tpp", filepath.FromSlash(rel))
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
		paths = append(paths, path)
	}
	return cfg, paths
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// A dry run names the permission it would change and changes none (#820).
func TestRepairDryRunLeavesAnUnreadablePiExtensionFileLocked(t *testing.T) {
	for _, rel := range []string{"index.ts", "tsp/memory.ts"} {
		t.Run(rel, func(t *testing.T) {
			cfg, paths := lockedPiExtension(t, rel)
			report, err := repair.Run(repair.Options{ConfigDir: cfg, DryRun: true})
			if err != nil {
				t.Fatalf("dry run: %v", err)
			}
			if mode := modeOf(t, paths[0]); mode != 0 {
				t.Fatalf("dry run changed the mode to %o", mode)
			}
			if want := "[dry-run] " + paths[0] + " would be made readable"; !strings.Contains(report.String(), want) {
				t.Fatalf("report = %q, want %q", report.String(), want)
			}
		})
	}
}

// The extension is several files and any of them can be the unreadable one, or more than one at once.
func TestRepairRestoresEveryUnreadablePiExtensionFile(t *testing.T) {
	for _, locked := range [][]string{{"tsp/memory.ts"}, {"index.ts", "tsp/memory.ts"}} {
		t.Run(strings.Join(locked, "+"), func(t *testing.T) {
			cfg, paths := lockedPiExtension(t, locked...)
			report, err := repair.Run(repair.Options{ConfigDir: cfg})
			if err != nil {
				t.Fatalf("repair: %v", err)
			}
			for i, path := range paths {
				source := "pi/" + locked[i]
				if locked[i] == "index.ts" {
					source = "pi/tsp.ts"
				}
				shipped, err := fs.ReadFile(assets.Hosts(), source)
				if err != nil {
					t.Fatal(err)
				}
				installed, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("still unreadable: %v", err)
				}
				if !bytes.Equal(installed, shipped) {
					t.Fatalf("%s differs from the shipped file", path)
				}
				if want := path + " made readable"; !strings.Contains(report.String(), want) {
					t.Fatalf("report = %q, want %q", report.String(), want)
				}
			}
			if strings.Contains(strings.Join(report.Remaining, "\n"), "pi extension") {
				t.Fatalf("remaining = %v, want no pi extension problem", report.Remaining)
			}
		})
	}
}
