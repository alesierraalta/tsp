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
const findingsHelp = "Usage of findings:\n  tsp findings record [--cwd <dir>] [--suite <cmd>] [--since <rev>] [--class <familia>] [--timeout <duration>]\n  tsp findings check [--cwd <dir>] [--timeout <duration>]\n  tsp findings next [--cwd <dir>] [--timeout <duration>] [--json]\n  tsp findings coverage [--cwd <dir>] [--base <ref>] [--json]\n  tsp findings push-guard -- <git-args...>\n  tsp findings verdict F<n> rejected|wontfix --reason <why> | verdict F<n> clear [--cwd <dir>]\nSupported suites: go test, pytest, node --test, jest, vitest run (also npx), cargo test.\nCargo witnesses must be in recognized test files (e.g. tests/), not inline unit tests.\n--class remembers the class of the witnesses this round pins for this repository; a record without it remembers nothing.\nrecord exits 0 when witnesses are recorded, 1 when none are found, 2 on error, or 3 when a commit is required (no round recorded).\nnext answers what the TSP loop owes now: fix, tsp, done or stop (exit 1, 1, 0, 3; 2 cannot judge; 4 when the --json document could not be written).\nnext and check also set the Status of a plan Findings row to fixed, rejected or (from fixed) open when its pinning test cell names the judged witness by exact file and test name; the rows they set are named on a `plan updated:` line, and a row they cannot move safely is left and named with its `tsp plan settle` command.\ncoverage answers whether the last recorded round covers the committed production diff at HEAD against what the branch adds to what other remote branches already hold (integration branches and non-descendant ancestors count; the branch own remote copy does not), or against an explicit --base: covered, not_covered, unknown or nothing_to_cover (exit 0, 1, 2, 3; 4 when the --json document could not be written); uncommitted production changes are listed in uncommitted_files without deciding the state.\npush-guard decides whether a git invocation may proceed based on coverage and the repository gate (exit 0 allow, 1 block, 2 internal error; silent 0 outside a git repository).\n"

const pushGuardHelp = "Usage of findings push-guard:\n  tsp findings push-guard -- <git-args...>\nPass the raw arguments of a git invocation after `--`.\nExits 0 to allow (silent, or one warning line on stderr when not required), 1 to block, or 2 on internal error.\n"

func runFindings(args []string) int {
	if len(args) == 0 || (args[0] != "record" && args[0] != "check" && args[0] != "next" && args[0] != "coverage" && args[0] != "push-guard" && args[0] != "verdict") {
		fmt.Fprint(os.Stderr, findingsHelp)
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			return 0
		}
		return 2
	}
	if args[0] == "push-guard" {
		rest := args[1:]
		if len(rest) == 0 {
			fmt.Fprint(os.Stderr, pushGuardHelp)
			return 2
		}
		if rest[0] == "--" {
			msg, code := findings.PushGuard(rest[1:])
			fmt.Fprint(os.Stderr, msg)
			return code
		}
		fs := flag.NewFlagSet("findings push-guard", flag.ContinueOnError)
		fs.Usage = func() { fmt.Fprint(os.Stderr, pushGuardHelp) }
		if code, ok := parseFlags(fs, rest); !ok {
			return code
		}
		msg, code := findings.PushGuard(fs.Args())
		fmt.Fprint(os.Stderr, msg)
		return code
	}
	fs := flag.NewFlagSet("findings "+args[0], flag.ContinueOnError)
	cwd := fs.String("cwd", ".", "directory inside the repository")
	var timeout *time.Duration
	if args[0] != "coverage" {
		timeout = fs.Duration("timeout", 5*time.Minute, "cap for each suite run")
	}
	var suite, since, class, base, reason, id, decision string
	flags := args[1:]
	if args[0] == "verdict" {
		fs.StringVar(&reason, "reason", "", "why the finding is closed")
		if len(args) >= 3 {
			id, decision, flags = args[1], args[2], args[3:]
		}
	}
	asJSON := false
	if args[0] == "next" || args[0] == "coverage" {
		fs.BoolVar(&asJSON, "json", false, "print the answer as one JSON object")
	}
	if args[0] == "coverage" {
		fs.StringVar(&base, "base", "", "base branch or commit to compare against (default: what the branch adds to what other remote branches already hold, keeping integration branches and excluding descendants and its own remote copy; falls back to origin/HEAD, origin/main, origin/master, main, master)")
	}
	if args[0] == "record" {
		fs.StringVar(&suite, "suite", "", "test command: go test, pytest, node --test, jest, vitest run (also npx), cargo test (tests/ witnesses, not inline unit tests); default: inferred")
		fs.StringVar(&since, "since", "", "commit the round starts from (records <rev>..HEAD as one round); default: the parent of HEAD for a new loop; on an open loop it must name that round's base, else record without --since")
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
	if fs.NArg() != 0 || (timeout != nil && *timeout <= 0) {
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
	case "coverage":
		answer, covCode := findings.Coverage(*cwd, base)
		if !asJSON {
			fmt.Print(answer.Text())
			return covCode
		}
		body, err := json.Marshal(answer)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tsp findings:", err)
			return 2
		}
		if code := writeJSONDocument("tsp findings", os.Stdout, body); code != 0 {
			return code
		}
		return covCode
	default:
		out, code = findings.Check(*cwd, *timeout)
	}
	fmt.Print(out)
	return code
}
