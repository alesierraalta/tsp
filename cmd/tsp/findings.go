// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"encoding/json"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/findings"
	"os"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

// runRedcheck tells a testing agent which of its new tests pin nothing: they pass on the code HEAD holds.
// findingsHelp is the findings command's own usage: its subcommands and the flags each documents.
const findingsHelp = "Usage of findings:\n  tsp findings record [--cwd <dir>] [--suite <cmd>] [--since <rev>] [--class <familia>] [--timeout <duration>]\n  tsp findings check [--cwd <dir>] [--timeout <duration>]\n  tsp findings next [--cwd <dir>] [--timeout <duration>] [--json]\n  tsp findings verdict F<n> rejected|wontfix --reason <why> | verdict F<n> clear [--cwd <dir>]\nSupported suites: go test, pytest, node --test, jest, vitest run (also npx), cargo test.\nCargo witnesses must be in recognized test files (e.g. tests/), not inline unit tests.\n--class remembers the class of the witnesses this round pins for this repository; a record without it remembers nothing.\nrecord exits 0 when witnesses are recorded, 1 when none are found, 2 on error, or 3 when a commit is required (no round recorded).\nnext answers what the TSP loop owes now: fix, tsp, done or stop (exit 1, 1, 0, 3; 2 cannot judge; 4 when the --json document could not be written).\n"

func runFindings(args []string) int {
	if len(args) == 0 || (args[0] != "record" && args[0] != "check" && args[0] != "next" && args[0] != "verdict") {
		fmt.Fprint(os.Stderr, findingsHelp)
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			return 0
		}
		return 2
	}
	fs := flag.NewFlagSet("findings "+args[0], flag.ContinueOnError)
	cwd := fs.String("cwd", ".", "directory inside the repository")
	timeout := fs.Duration("timeout", 5*time.Minute, "cap for each suite run")
	var suite, since, class, reason, id, decision string
	flags := args[1:]
	if args[0] == "verdict" {
		fs.StringVar(&reason, "reason", "", "why the finding is closed")
		if len(args) >= 3 {
			id, decision, flags = args[1], args[2], args[3:]
		}
	}
	asJSON := false
	if args[0] == "next" {
		fs.BoolVar(&asJSON, "json", false, "print the answer as one JSON object")
	}
	if args[0] == "record" {
		fs.StringVar(&suite, "suite", "", "test command: go test, pytest, node --test, jest, vitest run (also npx), cargo test (tests/ witnesses, not inline unit tests); default: inferred")
		fs.StringVar(&since, "since", "", "commit the round starts from (records <rev>..HEAD as one round); default: the parent of HEAD for a new loop")
		fs.StringVar(&class, "class", "", "defect class of the witnesses this round pins: boundary, concurrency, contract, input-domain, numeric, performance, resilience-io, security, state-logic, time, ui")
	}
	if code, ok := parseFlags(fs, flags); !ok {
		return code
	}
	if args[0] == "verdict" {
		if id == "" || fs.NArg() != 0 {
			fmt.Fprintln(os.Stderr, "tsp findings: verdict requires an id and rejected, wontfix or clear")
			return 2
		}
		out, code := findings.SetVerdict(*cwd, id, decision, reason)
		if code == 2 {
			fmt.Fprint(os.Stderr, out)
		} else {
			fmt.Print(out)
		}
		return code
	}
	if fs.NArg() != 0 || *timeout <= 0 {
		fmt.Fprint(os.Stderr, findingsHelp)
		return 2
	}
	var out string
	var code int
	switch args[0] {
	case "record":
		out, code = findings.RecordClass(*cwd, suite, since, class, *timeout)
	case "next":
		answer, next := findings.Next(*cwd, *timeout)
		if !asJSON {
			fmt.Print(answer.Text())
			return next
		}
		body, err := json.Marshal(answer)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tsp findings:", err)
			return 2
		}
		if code := writeJSONDocument("tsp findings", os.Stdout, body); code != 0 {
			return code
		}
		return next
	default:
		out, code = findings.Check(*cwd, *timeout)
	}
	fmt.Print(out)
	return code
}
