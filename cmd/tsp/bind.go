// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/gate"
	"github.com/alesierraalta/tsp/internal/plan"
	"os"
	"strings"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

// runBind writes or removes the file the Stop hook reads when the host environment carries no
// binding: keyed outside the repository by canonical root and exact session, validated with the
// same rules the gate applies on read. It never falls back to the worktree declaration, and the
// session identity never reaches the terminal.
func runBind(args []string) int {
	fs := flag.NewFlagSet("bind", flag.ContinueOnError)
	session := fs.String("session", "", "exact session ID the binding belongs to")
	path := fs.String("path", "", "repository-relative plan path to audit")
	run := fs.String("run", "", "run slug the audit is scoped to")
	unset := fs.Bool("unset", false, "remove this session's binding instead of writing one")
	cwd := fs.String("cwd", ".", "directory inside the worktree to bind")
	configDir := fs.String("config-dir", "", "Claude config directory")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if strings.TrimSpace(*session) == "" {
		fmt.Fprintln(os.Stderr, "bind: --session is required")
		return 2
	}
	if !*unset {
		if err := plan.ValidatePlanPath("--path", *path); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if err := plan.ValidateRun("--run", *run); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}
	root, err := gitToplevel(*cwd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bind:", err)
		return 2
	}
	// The same derivation `tpp gate` uses, so bind and Stop can never hold different directories.
	dir := gate.BindingsDir(gate.DefaultLogPath(*configDir))
	if *unset {
		if err := gate.UnsetBinding(dir, *session, root); err != nil {
			fmt.Fprintln(os.Stderr, "bind:", err)
			return 1
		}
		fmt.Println("binding removed")
		return 0
	}
	b := gate.Binding{Session: *session, Root: root, PlanPath: *path, Run: *run}
	if err := gate.SetBinding(dir, b); err != nil {
		fmt.Fprintln(os.Stderr, "bind:", err)
		return 1
	}
	fmt.Printf("bound %s\n", *path)
	return 0
}
