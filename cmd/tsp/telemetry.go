package main

import (
	"fmt"
	"os"

	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/telemetry"
)

// telemetryHelp is the telemetry command's own usage: its subcommands and the exit codes they mean.
const telemetryHelp = `Usage of telemetry:
  tsp telemetry record
      Reads ONE host event as JSON on stdin and keeps it in the local ledger as kind host_run.
      The shape is closed: only source, run_id, session and host (model, turns, tool_calls,
      tool_errors, compactions, subagents, wall_ms, first_tsp_ms, tokens, cost_usd, per_turn,
      tools, offer) are accepted. An unknown key, free text, a negative count, a tool count out of
      bounds or trailing data is refused with exit 2 and NOTHING is written.
      Validation runs even when telemetry is off; with it off a valid event is accepted and the
      ledger is not created.
  tsp telemetry stats | export
      Reserved for reading the ledger back (see docs/telemetry.md).
Exit 0: accepted; 2: usage error or a refused event that wrote nothing.
`

// runTelemetry is the `tsp telemetry` command. An unknown subcommand is a usage error, not a
// refusal of data, so it exits 2 with the command's own usage.
func runTelemetry(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, telemetryHelp)
		return 2
	}
	switch args[0] {
	case "-h", "--help":
		fmt.Fprint(os.Stderr, telemetryHelp)
		return 0
	case "record":
		return runTelemetryRecord(args[1:])
	case "stats", "export":
		// #490 writes the readers; naming them now keeps the usage honest about what exists.
		fmt.Fprintf(os.Stderr, "telemetry: %s is not implemented yet\n", args[0])
		return 2
	default:
		fmt.Fprint(os.Stderr, telemetryHelp)
		return 2
	}
}

// runTelemetryRecord reads one host event, validates it against the closed allow-list, and notes it
// for the run's single flush. Nothing is written here: the ledger write is main's, so a refused
// event writes nothing and an opted-out install creates nothing.
func runTelemetryRecord(args []string) int {
	for _, arg := range args {
		switch arg {
		case "-h", "--help":
			fmt.Fprint(os.Stderr, telemetryHelp)
			return 0
		default:
			fmt.Fprintf(os.Stderr, "telemetry record: unexpected argument %q\n", arg)
			return 2
		}
	}
	record, err := telemetry.ParseRecord(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tsp telemetry record:", err)
		return 2
	}
	enabled, err := feature.Enabled(feature.TelemetryID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tsp telemetry record:", err)
		return 1
	}
	if !enabled {
		// A valid host event is accepted while telemetry is off, and accepted means silence: the
		// adapter that sent it must not see its own call as a failure it has to report.
		return 0
	}
	telemetry.Note(record.HostEvent())
	return 0
}
