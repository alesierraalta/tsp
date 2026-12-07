package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// allocOwnedBenchConfig creates an exclusively owned temporary config directory under parent
// so concurrent or prior runs sharing the same output root cannot collide with or lose their own directories.
func allocOwnedBenchConfig(parent, prefix string) (string, error) {
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, prefix+"-*")
	if err != nil {
		return "", err
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return dir, nil
}

// cleanupOwnedBenchConfig removes a CLI-owned temporary config directory created for a bench run.
// If removal fails, it writes the error to errOut and returns it so the caller can surface a non-zero exit.
func cleanupOwnedBenchConfig(dir string, errOut io.Writer) error {
	if dir == "" {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintf(errOut, "bench config cleanup: remove %s: %v\n", dir, err)
		return err
	}
	return nil
}

// legacyAgyConfigDir is the fixed-name config directory an agy run built under --out before the run-owned path
// existed. It held a copy of the operator's login and nothing removed it, so a rerun into that directory refused
// to start and the credential stayed on disk.
const legacyAgyConfigDir = ".agy-agent-config"

// removeLegacyBenchConfig clears that residue when a bench run starts with an --out. Only the exact legacy name is
// touched, and only when it is a directory: no other entry of the results directory belongs to the cleanup.
func removeLegacyBenchConfig(parent string) error {
	if parent == "" {
		return nil
	}
	legacy := filepath.Join(parent, legacyAgyConfigDir)
	info, err := os.Lstat(legacy)
	if err != nil {
		// Nothing there, or a path the results-directory check reports in its own words: this cleanup never
		// replaces that answer for a directory it could not even look at.
		return nil
	}
	if !info.IsDir() {
		return nil
	}
	return os.RemoveAll(legacy)
}
