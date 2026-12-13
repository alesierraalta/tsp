package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/alesierraalta/tsp/internal/surface"
)

// runProbeSurface lists, for each Go, JavaScript/TypeScript or Python function a change touches, the
// inputs and their origins, the sensitive sinks they reach, and whether a guard appears between them.
// Exit 1: unguarded input-to-sink rows exist; 0: none; 2: nothing measurable or usage error.
func runProbeSurface(args []string) int {
	stderr := os.Stderr
	parsed, code, help := parseSurfaceFlags(args, stderr)
	if help {
		return 0
	}
	if code != 0 {
		return code
	}
	report, err := surface.Run(context.Background(), surface.Options{Cwd: parsed.dir, Base: parsed.base})
	if err != nil {
		fmt.Fprintln(stderr, "probe surface:", err)
		return 2
	}
	if note := analysedNote(parsed.dir); note != "" {
		fmt.Fprintln(stderr, "probe surface:", note)
	}
	if code := printSurfaceReport(report, parsed.asJSON, os.Stdout); code != 0 {
		return code
	}
	if report.Unguarded() > 0 {
		return 1
	}
	return 0
}

type surfaceFlags struct {
	dir    string
	base   string
	asJSON bool
}

const surfaceHelp = "Usage of probe surface:\n  tsp probe surface [dir] [--cwd <dir>] [--base <ref>] [--json]\nLists, for each Go, JavaScript/TypeScript or Python function a change touches, the inputs and their origins,\nthe sensitive sinks reached, and whether a guard appears between them, with an empty verdict left for the model.\nGo is read with go/ast; JavaScript/TypeScript and Python rows are heuristic (a tokenizer and an indentation\nscan) and carry that fidelity on every row, next to the languages measured and the ones skipped.\nTest files are skipped: *_test.go for Go, and *.test.*, *.spec.*, test_*.py, *_test.py and every file\nunder a test, fixture or build directory for JavaScript/TypeScript and Python; the README lists the rule.\nExit 1: unguarded input-to-sink rows; 0: none; 2: nothing measurable or usage error; 4: the --json document could not be written. Never writes.\n"

func parseSurfaceFlags(args []string, stderr io.Writer) (surfaceFlags, int, bool) {
	fs := flag.NewFlagSet("probe surface", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, surfaceHelp) }
	base := fs.String("base", "", "commit or ref the change is compared with; empty means the working tree")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	cwd := fs.String("cwd", ".", "directory the change lives in")
	dir := "."
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		dir = args[0]
		args = args[1:]
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return surfaceFlags{}, 0, true
		}
		return surfaceFlags{}, 2, false
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "probe surface: unexpected argument "+fs.Arg(0))
		return surfaceFlags{}, 2, false
	}
	if *cwd != "." {
		dir = *cwd
	}
	return surfaceFlags{dir: dir, base: *base, asJSON: *asJSON}, 0, false
}

func printSurfaceReport(report surface.Report, asJSON bool, stdout io.Writer) int {
	if asJSON {
		if err := json.NewEncoder(stdout).Encode(report); err != nil {
			return jsonWriteFailed("probe surface", err)
		}
		return 0
	}
	for _, row := range report.Rows {
		state := "unguarded"
		if row.Guarded {
			state = "guarded (" + row.Guard + ")"
		}
		if row.Fidelity != "" {
			state = row.Fidelity + ", " + state
		}
		fmt.Fprintf(stdout, "%s:%d %s %s(%s) -> %s [%s] %s\n",
			row.File, row.Line, row.Function, row.Input, row.Origin, row.SinkKind, row.Sink, state)
	}
	for _, note := range report.NotChecked {
		fmt.Fprintln(stdout, "note:", note)
	}
	return 0
}
