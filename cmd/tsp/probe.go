// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"encoding/json"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/gate"
	"github.com/alesierraalta/tsp/internal/probe"
	"os"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

func runProbe(args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(os.Stderr, probeHelp)
		return 0
	}
	if len(args) > 0 && args[0] == "quality" {
		return runProbeQuality(args[1:])
	}
	if len(args) > 0 && args[0] == "arch" {
		return runProbeArch(args[1:])
	}
	if len(args) > 0 && args[0] == "surface" {
		return runProbeSurface(args[1:])
	}
	if len(args) == 0 || args[0] != "env" {
		fmt.Fprintln(os.Stderr, "probe:", "expected env [dir] [--json], quality [--cwd <dir>] [--base <ref>], arch [--cwd <dir>] [--base <ref>] [--rules <file>], or surface [--cwd <dir>] [--base <ref>]")
		return 2
	}
	return runProbeEnv(args[1:])
}

// probeHelp names every probe and what its exit codes mean.
const probeHelp = "Usage of probe:\n  tsp probe env [dir] [--json]\n  tsp probe quality [--cwd <dir>] [--base <ref>] [--max-complexity <n>] [--dup-window <n>] [--max-function-lines <n>] [--max-file-lines <n>] [--json]\n  tsp probe arch [--cwd <dir>] [--base <ref>] [--rules <file>] [--json]\n  tsp probe surface [--cwd <dir>] [--base <ref>] [--json]\nReports literal environment reads absent from deploy artifacts with deployed siblings, the hygiene of the\nlines a change touches (Go complexity, exact or heuristic function length, long source files, blocks copied inside the change),\nthe import edges a change added that <repo>/.tsp-arch.json refuses, naming the layer, and the selector when one is declared,\nof a rule that would judge nothing, or the per-function input/sink/guard inventory for the Go, JavaScript/TypeScript and Python functions touched by a change.\nExit 1: findings (or unguarded rows); 0: clean (probe surface still prints guarded rows); 2: usage error or nothing measurable; 4: the --json document could not be written. Never writes to the scanned tree.\n"

// envFlags are the environment probe's inputs after parsing.
type envFlags struct {
	dir    string
	asJSON bool
}

// runProbeEnv reports environment reads the deployment artifacts never deliver.
func runProbeEnv(args []string) int {
	parsed, code := parseProbeEnvArgs(args)
	if code != 0 {
		return code
	}
	info, err := os.Stat(parsed.dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "probe:", err)
		return 2
	}
	if !info.IsDir() {
		fmt.Fprintln(os.Stderr, "probe:", "not a directory: "+parsed.dir)
		return 2
	}
	findings, err := probe.Env(parsed.dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "probe:", err)
		return 1
	}
	if code := printEnvFindings(findings, parsed.asJSON); code != 0 {
		return code
	}
	if len(findings) > 0 {
		return 1
	}
	return 0
}

// parseProbeEnvArgs reads the environment probe's arguments; a non-zero code is the exit to return.
func parseProbeEnvArgs(args []string) (envFlags, int) {
	parsed := envFlags{dir: "."}
	haveDir := false
	for _, arg := range args {
		switch {
		case arg == "--help" || arg == "-h":
			fmt.Fprint(os.Stderr, probeHelp)
			return envFlags{}, 0
		case arg == "--json":
			parsed.asJSON = true
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintln(os.Stderr, "probe:", "unknown flag "+arg)
			return envFlags{}, 2
		case haveDir:
			fmt.Fprintln(os.Stderr, "probe:", "expected at most one directory")
			return envFlags{}, 2
		default:
			parsed.dir = arg
			haveDir = true
		}
	}
	return parsed, 0
}

// printEnvFindings writes the environment findings; a non-zero code means the output could not be written.
func printEnvFindings(findings []probe.Finding, asJSON bool) int {
	if asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(findings); err != nil {
			return jsonWriteFailed("probe", err)
		}
		return 0
	}
	for _, f := range findings {
		fmt.Printf("%s read at %s; siblings delivered by %s\n", f.Name, strings.Join(f.ReadAt, ", "), strings.Join(f.DeliveredBy, ", "))
	}
	return 0
}

func runGate(args []string) int {
	fs := flag.NewFlagSet("gate", flag.ContinueOnError)
	configDir := fs.String("config-dir", "", "Claude config directory")
	if err := fs.Parse(args); err != nil {
		return 0 // a hook must never break the turn, even on a bad flag
	}
	return gate.Run(os.Stdin, os.Stdout, gate.DefaultLogPath(*configDir), time.Now())
}
