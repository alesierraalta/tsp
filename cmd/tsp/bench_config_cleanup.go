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
