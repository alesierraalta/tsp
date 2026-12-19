// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os/signal"
	"syscall"

	"github.com/alesierraalta/tsp/internal/admit"
	"github.com/alesierraalta/tsp/internal/base"
	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/buildinfo"
	"github.com/alesierraalta/tsp/internal/check"
	"github.com/alesierraalta/tsp/internal/citation"
	"github.com/alesierraalta/tsp/internal/doctor"
	"github.com/alesierraalta/tsp/internal/evidence"
	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/feedback"
	"github.com/alesierraalta/tsp/internal/findings"
	"github.com/alesierraalta/tsp/internal/gate"
	"github.com/alesierraalta/tsp/internal/hookcmd"
	"github.com/alesierraalta/tsp/internal/mode"
	"github.com/alesierraalta/tsp/internal/plan"
	"github.com/alesierraalta/tsp/internal/probe"
	"github.com/alesierraalta/tsp/internal/repair"
	"github.com/alesierraalta/tsp/internal/sanitize"
	"github.com/alesierraalta/tsp/internal/state"
	"github.com/alesierraalta/tsp/internal/sync"
	"github.com/alesierraalta/tsp/internal/telemetry"
	"github.com/alesierraalta/tsp/internal/tui"
	"github.com/alesierraalta/tsp/internal/update"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run
// finished, the report exists, and the consumer did not receive it. It is the number the benchmark returns
// for a record it could not persist, used here for the same fact — a document nobody got is not a document,
// and exit 0 would say it arrived.
const exitArtifact = bench.ExitArtifact

// writeJSONDocument delivers one already-encoded machine-readable document and reports whether the consumer
// received it. A document nobody got is not a document: every `--json` writer answers exitArtifact instead of
// the verdict the document would have carried, because a caller that reads a truncated report as a whole one
// acts on nothing. name is the prefix the failure carries on stderr, the one the command uses for its errors.
func writeJSONDocument(name string, w io.Writer, body []byte) int {
	if _, err := fmt.Fprintln(w, string(body)); err != nil {
		return jsonWriteFailed(name, err)
	}
	return 0
}

// jsonWriteFailed names the document a command could not deliver and answers the code that says so. It serves
// the writers that print to stdout and the one that writes the path `killmatrix --json` names.
func jsonWriteFailed(name string, err error) int {
	fmt.Fprintf(os.Stderr, "%s: the JSON report could not be written: %v\n", name, err)
	return exitArtifact
}

const usage = `usage: tsp <command> [flags]

commands:
  gate     Stop hook: read the hook payload on stdin, decide, log, emit feedback
  bind     store or remove this session's Stop-gate plan binding outside the repository
           (bind --session <id> --path <plan> --run <slug> [--cwd <dir>] [--config-dir <dir>],
            bind --unset --session <id> [--cwd <dir>] [--config-dir <dir>])
  setup    install and verify in one step: sync, run the doctor's checks, say whether the binary's
           directory is on PATH, and end on one line saying tsp is working (exit 0) or what is left
  sync     install the embedded skills into discovered hosts and wire the gate hook of every host
           that fires one (Claude Stop, Gemini AfterAgent, Codex Stop)
  uninstall remove the installed skills and unwire the Stop hook (--dry-run writes nothing,
           --orphans also removes recorded paths the manifest no longer ships, --force
           snapshots modified files to the central backup store, then removes them; a skill
           another tool owns is never removed)
  restore  copy a backup store entry back onto its original paths (--dry-run writes nothing,
            --id <backup-id> selects one; default is the latest backup)
  repair   bring a broken install back to what doctor reports healthy: re-sync drifted or
           missing managed skills and re-wire the Stop hook (--dry-run writes nothing,
           --force replaces modified managed files after backing them up)
  doctor   report installed skills, the hook wiring, and optional capabilities
  bench    run the testing skill against sealed-key fixtures and score it (run | score | history |
           compare | rescore | adjudicate | gate)
  plan     write the skeleton, check the contract, name what breadth is still owed, record a
           Findings or Evidence ledger row from flags, and admit every Evidence row
           (init | check | gaps | upgrade | add-finding | add-evidence | admit)
  check    say what this repository still owes, from git, the tests and a plan if one exists: no
           hook payload, no transcript, no host. Without a plan, changed source needs a new test that
           fails on HEAD's code (see redcheck; --suite names how to run it), a waiver
           recorded with --no-test-needed "<reason>", or a .no-testing-gate. --base <ref> judges the
           commit range a pull request carries instead of the working tree. --since <commit> also
           counts what that range changed, so a work unit already committed is still read. The
           verdict carries a gate level: a .tsp.json "gate" of never, ask or always wins, and with
           none declared a verified Gentle session (TSP_GENTLE_OBSERVATION) requires the run while
           every other caller asks. --json prints that level for a host, with the plan's still-open
           Findings rows as open_findings when the plan is what it consulted. Exit 1 when there is
           something to do, 4 when the --json document could not be written.
  redcheck run the tests added or changed since HEAD -- or since the commit --since names -- against
           that code and say which new tests fail there (defect witnesses) and which pass (they pin
           nothing). --since <rev> judges the tests the working tree changed against that commit
           instead of HEAD, the revision check --since reads, so a test committed with its work unit is
           still judged against the code before it. --falsify also runs the same tests with the working
           tree's source change as the candidate fix, names each test witness, wrong_reason,
           pins_nothing or inverted, then saves that source diff to
           <git-dir>/tsp/falsify/<UTC timestamp>.patch and restores the source files to HEAD; it judges
           against HEAD only, so --since is refused with it. --json prints one JSON object
           {test_files, red, pins_nothing, new_code, uncollected, exit} (or {error, exit} on failure) on
           stdout instead of text;
           new_code names the identifiers the changed tests reference and the base commit does not
           define, which is why such a package is a witness rather than unjudgeable.
           Exit 0 when at least one new test fails on the unmodified code, 1 when none does or none
           was added, 2 when nothing could be judged, 4 when the --json document could not be written
           ([--cwd <dir>] [--suite <test command>] [--timeout <duration>] [--since <rev>] [--falsify]
           [--json])
  verify   ask a second session, with no access to the writer's conversation, whether this change's
           tests mean anything: it freezes the candidate, hands over the diff, the plan and the
           check output, and accepts only a structured verdict. Exit 0 pinned, 1 findings,
           2 the verifier could not answer, 4 when the --json document could not be written
           (--session-cmd is required; --cwd, --base, --task,
           --include-untracked, --plan, --check-output, --redcheck-output, --timeout, --keep, --json)
  rehearse merge the committed change onto --base, alone and next to each --with ref, in throwaway
           worktrees, and judge each combination: clean, merge-conflict, suite-failure (--suite),
           refused-evidence (--plan rows replayed, never recorded) or unavailable. An uncommitted
           change is unavailable, never clean. --prs adds every open pull request into the same base
           (listed with gh, fetched as pull/N/head; those touching the change's files first, at most
           --max-prs, from --remote) and a pr-selection entry naming what was rehearsed and skipped.
           Exit 0 all clean, 1 a combination broke, 2 nothing broke but something could not be judged,
           4 when the --json document could not be written
           (--cwd, --only, --timeout, --json)
  findings record defect witnesses after a TSP run; check their state at the next review
           (record [--cwd <dir>] [--suite <test command>] [--timeout <duration>])
           (check [--cwd <dir>] [--timeout <duration>])
           (next [--cwd <dir>] [--timeout <duration>] [--json]: what the TSP loop owes now — fix, tsp,
            done or stop; exit 0 done, 1 fix or tsp, 2 cannot judge, 3 stop: the user decides,
            4 when the --json document could not be written)
           (verdict F<n> rejected|wontfix --reason <why> | verdict F<n> clear)
  probe    env [dir] [--json]: report undelivered environment settings (read-only)
           arch [--base <ref>] [--json]: refuse an import edge this repository does not allow,
           judged on the files the change touches
           quality [--base <ref>] [--json]: complexity and duplication on the lines a change adds
  status   report the local installation state and optional features
  update   check the Go module proxy for a newer release and install it through go install,
           printing the exact command when go is absent
  feature  list, enable, or disable an optional feature
  tui      interactive menu over status, feature toggles, and the sync dry-run plan
  feedback record an honest process report on the method itself, read all reports, or review pending reports
           (--template | --file <path> | --summary | --pending | --mark-reviewed <token>)
  telemetry the local usage ledger: report one host run, read back what tsp measured
           (record | reads one host event as JSON on stdin, validated against a closed allow-list;
            stats [--json] | reads the ledger back: counts, nonzero-exit rates, p50/p95, cache hit;
            export [--format jsonl|csv] | writes the ledger back verbatim or as flattened CSV)
  version  print the version

  killmatrix  revert each production hunk the change added and report the hunks no test kills.
           The instrument is pr-review's kill-matrix.py; the harness owns the scope, the exit code
           and the JSON it reads back. It measures pytest suites only: it appends its own junit
           flags to --test-cmd, so a Go, JS or Rust test command produces no report and exits 2.
           Exit 0 every hunk killed, 1 uncovered hunks, 2 cannot run,
           3 the matrix did not finish, 4 when the --json document could not be written
           (--base <ref>, --src <path> (repeatable), --test-cmd <cmd>, --tests <path>... (repeatable),
           --timeout <sec>, --jobs <n>, --budget <min>, --json <path>, --instrument <path>,
           --python <exe>).

  mutate   mutate the production source the change touched and report the mutants no test kills.
           The engine is external (gremlins for Go, mutmut for Python, Stryker for JavaScript);
           the harness owns the scope, the budget and the gate. Exit 0 no survivor at the threshold,
           1 survivors, 2 nothing was measured, 4 when the --json document could not be written
           (--cwd, --base, --max-mutants, --workers, --timeout, --fail-on-survivors, --json).

  replay   run recorded real inputs against the previous and the changed version and judge every difference:
           intended when the requirement names the input, unrequested otherwise. Declared noise (timestamps,
           ids) is removed first; a pattern that leaves no payload makes the input unavailable. Exit 0 no
           unrequested difference, 1 an unrequested difference or an intended change that did not happen,
           2 nothing could be judged, 4 when the --json document could not be written
           (--recording or "recording" in .tsp.json, --before, --after,
           --intended, --normalize (repeatable), --timeout, --cwd, --json).

  matrix   run the suite in every environment the project declares and name the one that fails. An environment
           that cannot be provisioned is unavailable, never passed; one environment runs once and the matrix is
           not applicable; the minimum package.json engines or go.mod declares is owed. Exit 0 every environment
           passed, 1 the suite failed in one, 2 one could not run or the declared minimum ran nowhere,
           4 when the --json document could not be written
           (--suite, --env name=path:<bin dir>|name=docker:<image> (repeatable) or "environments" in .tsp.json,
           --timeout, --cwd, --json).

  impact   list what depends on the symbols the change touched since --base, unchanged callers first, so a sweep
           probes them before its budget runs out. Uses the project's CodeGraph index when it has one, else a
           whole-word text search, and says which. --checked names the dependants already probed. Exit 0 every
           dependant checked, 1 some are unchecked, 2 the change could not be read, 4 when the --json
           document could not be written (--base, --checked, --cwd, --json).

  calibrate seed sealed defects into a throwaway worktree so a testing run can be measured against ground
           truth it never sees: applies K deterministic mutations, writes the answer key outside the tree
           with its sha256, and replays an existing key so two skill versions face identical mutants.
           Exit 0 measured or listed, 1 the seeder refused, 2 the invocation is incomplete
           (--root, --files, --count, --key-out, --seed, --list, --replay).

  scan     bring a scanner's real findings into the change: runs gitleaks when it is installed, or
           reads a SARIF report another tool wrote, and keeps only the files the change touched.
           Exit 0 nothing at the gated level, 1 findings, 2 nothing was scanned,
           4 when the --json document could not be written
           (--cwd, --base, --sarif, --level, --timeout, --json).

flags shared by gate, setup, sync, doctor, uninstall, feedback, repair:
  --config-dir <dir>   Claude config directory (default: ~/.claude)

flags for sync and setup:
  --hosts <a,b,...>    limit installation to named hosts (claude, opencode, gemini, antigravity,
                       codex); sync additionally accepts pi, the opt-in extension host (setup refuses it)
  --dry-run            print the plan and write nothing (sync only)

flags for setup and doctor:
  --mode <m>           harness mode: auto (default; resolves to standalone until a verified Gentle
                       runtime integration signal exists), standalone, or gentle (refused as
                       pending integration), resolved before any work runs

bench run [--cases <glob>] [--runner pi|claude|codex|agy] [--model <m>] [--runs N] [--rounds N] [--fix-loop] [--pin-from <file>] [--max-turns N] [--timeout 30m]
          [--max-cost-usd N] [--out <dir>] [--bench-dir <dir>] [--dry-run] [--keep]
          [--retries N] [--retry-delay 60s] [--agent-config bench|bench-all|product|none|<dir>] [--concurrency N]
          [--sessions N] [--prompt <instruction>] [--escalate-model <m>]
          (--cases accepts comma-separated patterns)
          (--sessions: independent reviews retaining tests and applying reference fixes between sessions;
           above 1 excludes explicit --rounds, --escalate-model and --fix-loop)
          (--prompt replaces every arm's instruction; --escalate-model retries from a fresh workspace
           when redcheck finds no witness; must differ from --model and excludes --rounds above 1 and --fix-loop)
          (--pin-from turns the run into the chain arm: the agent is handed that review's findings and asked to
           pin each with a test, recorded pinned, refuted or blocked in the plan's Pinning section and read in
           the run's pin_chain beside detection, never folded into it; excludes --sessions above 1)
          (--agent-config bench-all loads every embedded skill, pi only; product loads the bench config plus the
           tsp Pi extension as tsp sync --hosts pi installs it, pi only, and compare/gate refuse it against a
           bench reading; none is the bare baseline for pi, agy, claude and codex, and codex's only mode; agy accepts
           only bench or none)
          (--model is a name for claude and <provider>/<model>[:<thinking>] for pi; --runner pi
           builds a throwaway agent dir under --out unless --agent-config names one; default --out
           is unique per run with a -N suffix on a same-second collision, and explicit --out must
           be empty or absent)
bench score --case <dir> --workspace <ws>
bench score --case <dir> --plan <file> [--adjudication <path>|none]
bench history [--bench-dir <dir>]
bench compare [--skill-versions] <before-results> <after-results>
          (--skill-versions compares two skill versions on an otherwise identical instrument)
          (plan-less readings show - for plan-only metrics; caught remains meaningful.
           compare reports a 95% case-clustered bootstrap interval, because a case is the unit:
           repetitions of one case do not narrow it)
bench verify-oracle --run <reading> [--runner pi|claude|codex|agy] [--model <m>]
                   [--concurrency N] [--timeout d] [--dry-run]
  Blind post-hoc contract judge; requires kept workspaces. Writes only <reading>/oracle/.
bench rescore [--bench-dir <dir>] <results>
bench gate [--baseline <dir>] [--min-recall <f>] [--max-regression <f>] [--max-cost-usd <f>] [--skill-versions] <results>
           (refuses a run below a floor, above a ceiling, regressed against a baseline, or one that
            recorded no defect at all: a run that measured nothing is not a zero score. A baseline is
            only a baseline when it measured the same model, runner, corpus and cases; --skill-versions
            waves that one field through, deliberately)
bench adjudicate --run <results>/<case>/<run> [--plan <path>] --row <n> --verdict <defect|false_positive|out_of_scope>
          [--defect <id>] --by <who> --reason <why> [--replace] [--ts <RFC3339>]
bench adjudicate --run <results>/<case>/<run> [--plan <path>] (--show | --pending)
          (writes <run>/adjudication.json: the decisions a score applies, one per finding row. A row
           nobody decided stays pending and is never counted as a false positive. A score applies a
           record only when --adjudication names it: the workspace the subject wrote must not be able
           to supply the verdicts about its own findings)
plan init [--path <path>] [--force] [--micro] [--spec <file|->]
          (--spec reads a file or stdin; issue URLs are not fetched: gh issue view 123 | tsp plan init --spec -)
          (--micro writes the micro skeleton: header, Findings and Evidence ledger, for one small function)
pin [--path <path>] --findings <file>
           (one Pinning row per finding another reviewer produced, from a gentle-ai review artifact,
            the bench reviewers array, or a Findings table; the same review twice does not double it)
pin [--path <path>] --record <id> --test '<suite path> :: <test name>' [--timeout 5m]
pin [--path <path>] --block|--refute <id> --reason '<why>'
pin [--path <path>]
           (--record runs that test and refuses one that passes, because a witness that passes pins
            nothing; --block and --refute say why nothing was pinned; no action prints each pin and a
            summary line)
plan count [--path <path>] [--json]
           (prints {"findings":N,"evidence":M} for the plan: how much of it a run recorded)
plan check [--path <path>] [--report <file|->] [--pins] [--base <ref>] [--replay] [--replay-timeout <duration>]
           (a settled finding -- confirmed, fixed, gap-closed -- must cite an admitted Evidence row: a
            non-empty Admit, a sha256: Digest and a Mode. That rule is the check's own, so it holds with
            every flag below; admit a cited row with tsp plan admit --execute --record <id>, and demote a
            claim whose command cannot run to a Hypothesis or to Status open)
           (--replay: run finding reproductions in the plan directory; a passing command is refused)
           (--base: a row that says introduced must cite a file the change against <ref> touches; and a
            change that touches a path .tsp-contracts.json declares published owes one Consumers: line
            naming them, or none with the search that found none)
           (--pins: run the test each settled Findings row names as its witness; a witness that
            passes on this code pins nothing, so the row is refused)
           (--report: every production path:line the final report cites must be a Findings row; a defect
            named only in the report is lost to every reader of the plan)
plan gaps [--run <slug>] [--all] [--path <path>]
plan upgrade [--run <slug>] [--path <path>]
plan export [--path <path>] [--commit <sha>]
           (prints the Findings as Markdown for a pull request comment, naming the commit covered,
            default the short HEAD, and the plan's base name; it never posts anything)
plan add-finding --id <id> --location <path:line> --severity <class> --data-safe <yes|no> --evidence <ids>
           --status <open|confirmed|fixed|gap-closed|rejected|wontfix> [--test <suite :: name>] --verdict-by <who / date>
           --reason <why> [--fingerprint <digest>] [--reproduction <command>] [--path <path>]
           (writes one Findings row; refuses a row plan check would reject, and never writes an
            evidence row. A bad value exits 2; a plan that refuses the row exits 1)
           (swept = status done, fixed or closed; n/a, na, none and skipped leave the denominator)
plan settle --id <id> --status <open|confirmed|fixed|gap-closed|rejected|wontfix> [--test <suite :: name>]
           [--reason <why>] [--verdict-by <who / date>] [--path <path>]
           (rewrites one Findings row in place after its verdict changed, keeping the row's witness and reason
            unless given; a settled status owes a witness, rejected and wontfix owe the reason the defect stays;
            refuses an id the plan does not hold, an ambiguous id, and a row plan check would reject)
plan add-evidence --id <id> --claim <text> --executed <text> --observed <text> [--admit <command>] [--inputs <text>]
           [--normalize <regexp>] [--mutate '<old> => <new> @ <path>:<line>'] [--expect pass|fail]
           [--control <text>] [--reproduction <text>] [--label observado] [--path <path>]
           (writes one Evidence ledger row; refuses a row plan check rejects and an --admit, --normalize,
            --mutate or --expect that plan admit would refuse before running; never writes Digest or Mode, which
            plan admit --record pins. A row without --admit is recorded but admit reports it as no-admit-command.
            A bad value exits 2; a plan that refuses the row exits 1)
plan admit [--path <path>] [--execute] [--sandbox] [--sandbox-image <image>] [--timeout 120s] [--only <ids>] [--record <ids>]
           (dry run by default: --execute runs each admitted row's one command through sh -c;
            --record writes the freshly observed digest back into the named rows and requires
            --execute, because a dry run makes no observation to pin; exit 1 when any row is
            refused or a digest cannot be written)
check [--cwd .] [--path <path>] [--since <commit>] [--paths <path>] [--json]
status [--json]
update [--check]  --check only checks and refreshes the cache; it never installs
restore [--id <backup-id>] [--dry-run]   (default: the latest backup)
repair [--config-dir <dir>] [--dry-run] [--force]
feature list|enable|disable <id> [--preview]
--path: relative values resolve against the worktree root; absolute values are taken as given except in check, which refuses them, and check --base refuses a plan file altogether: a plan records a session, not a commit range. Without --path, use the plan declared in .tsp.json when there is one, else docs/testing/test-plan.md; the legacy .tpp.json and .rdd-plus.json names are still read
--run: a lowercase slug identifying the active run; plan gaps uses the declaration when omitted, while --all forces whole-document counts
feedback [--config-dir <dir>] [--template] [--file <path>] [--plan <path>] [--summary] [--pending] [--mark-reviewed <token>]
`

func defaultConfigDir() string {
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".claude"
	}
	return filepath.Join(home, ".claude")
}

func main() {
	// A gentle-review bench run puts this binary on PATH as `claude`; as that shim it runs the real claude.
	if code, ok := bench.RunClaudeShim(); ok {
		os.Exit(code)
	}
	os.Exit(run(os.Args[1:]))
}

// telemetryBase names the build and the skill every ledger event is stamped with. It is read here
// because internal/telemetry imports neither buildinfo nor feedback.
func telemetryBase() telemetry.Base {
	return telemetry.Base{
		Version: buildinfo.Version,
		Commit:  buildinfo.Revision(),
		Skill:   feedback.EmbeddedSkillIdentity(),
	}
}

// run is the one dispatch: it reads the telemetry gate, times the subcommand, lets it exit exactly
// as it did before, and then makes the run's single telemetry write. The gate is read before the
// command runs, so `tsp feature enable telemetry` is not itself recorded. A telemetry failure never
// changes the exit code or stdout; it costs exactly one stderr line.
func run(args []string) int {
	gate := telemetry.Begin()
	started := time.Now()
	code := dispatch(args)
	elapsed := time.Since(started)
	name, rest := "", []string(nil)
	if len(args) > 0 {
		name, rest = args[0], args[1:]
	}
	// A bare invocation has no name to dispatch, but is still one run: the shared constructor gives
	// it the stable "unknown" name so its usage error, time and envelope reach the ledger too.
	command := telemetry.NewCommand(telemetryDocumentation, dispatchedCommandNames(), name, rest, code, elapsed)
	if err := gate.Flush(telemetryBase(), command); err != nil {
		fmt.Fprintln(os.Stderr, "tsp telemetry:", err)
	}
	return code
}

// dispatchedCommand is one entry of the one table dispatch and telemetry share: the name a run is
// recorded under and the arm it runs. Keeping them together is what makes a dispatched command always
// a known name, instead of a second hand list that can drift.
type dispatchedCommand struct {
	name string
	run  func([]string) int
}

var dispatchedCommands = []dispatchedCommand{
	{"probe", runProbe},
	{"gate", runGate},
	{"bind", runBind},
	{"setup", runSetup},
	{"sync", runSync},
	{"uninstall", runUninstall},
	{"restore", runRestore},
	{"repair", runRepair},
	{"doctor", runDoctor},
	{"bench", runBench},
	{"pin", runPin},
	{"plan", runPlan},
	{"check", runCheck},
	{"redcheck", runRedcheck},
	{"verify", runVerify},
	{"rehearse", runRehearse},
	{"mutate", runMutate},
	{"replay", runReplay},
	{"matrix", runMatrix},
	{"impact", runImpact},
	{"calibrate", runCalibrate},
	{"scan", runScan},
	{"findings", runFindings},
	{"status", runStatus},
	{"killmatrix", runKillmatrix},
	{"update", runUpdate},
	{"feature", runFeature},
	{"tui", runTUI},
	{"feedback", runFeedback},
	{"telemetry", runTelemetry},
	{"version", func([]string) int {
		fmt.Println(buildinfo.String())
		return 0
	}},
}

// dispatchedCommandNames answers the table's names in table order; command events use the same slice
// dispatch matches against.
func dispatchedCommandNames() []string {
	names := make([]string, 0, len(dispatchedCommands))
	for _, command := range dispatchedCommands {
		names = append(names, command.name)
	}
	return names
}

// dispatch is the subcommand table: one arm per command, no behavior of its own.
func dispatch(args []string) int {
	if len(args) < 1 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	for _, command := range dispatchedCommands {
		if command.name == args[0] {
			return command.run(args[1:])
		}
	}
	fmt.Fprint(os.Stderr, usage)
	return 2
}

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

// gitToplevel is the canonical root the gate will derive at stop time from the same directory,
// so what bind stores and what the hook reads name one repository.
func gitToplevel(dir string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = dir
	out, err := cmd.Output()
	root := strings.TrimSpace(string(out))
	if err != nil || root == "" {
		return "", errors.New("--cwd is not inside a git worktree")
	}
	return root, nil
}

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

func runFeature(args []string) int {
	if len(args) == 0 {
		return featureUsage("missing subcommand")
	}
	subcommand := args[0]
	switch subcommand {
	case "list":
		if len(args) != 1 {
			return featureUsage("list does not take an id or --preview")
		}
		features, err := currentFeatureStates()
		if err != nil {
			fmt.Fprintln(os.Stderr, "feature:", err)
			return 1
		}
		fmt.Println("ID\tTitle\tState")
		for _, item := range features {
			fmt.Printf("%s\t%s\t%s\n", item.ID, item.Title, enabledState(item.Enabled))
		}
		return 0
	case "enable", "disable":
		id, preview, ok := parseFeatureArgs(args[1:])
		if !ok || id == "" {
			return featureUsage("enable and disable require one feature id")
		}
		declaration, known := feature.Get(id)
		if !known {
			return unknownFeatureCLI(id)
		}
		if preview {
			text, err := feature.Preview(id)
			if err != nil {
				fmt.Fprintln(os.Stderr, "feature:", err)
				return 1
			}
			fmt.Println(text)
			return 0
		}
		enabled := subcommand == "enable"
		if _, err := feature.Set(id, enabled); err != nil {
			fmt.Fprintln(os.Stderr, "feature:", err)
			return 1
		}
		fmt.Printf("%s: %s\n", declaration.ID, enabledState(enabled))
		return 0
	default:
		return featureUsage(fmt.Sprintf("unknown subcommand %q", subcommand))
	}
}

func currentFeatureStates() ([]tui.FeatureRow, error) {
	declarations := feature.All()
	states := make([]tui.FeatureRow, 0, len(declarations))
	for _, declaration := range declarations {
		enabled, err := feature.Enabled(declaration.ID)
		if err != nil {
			return nil, err
		}
		states = append(states, tui.FeatureRow{ID: declaration.ID, Title: declaration.Title, Enabled: enabled})
	}
	return states, nil
}

func parseFeatureArgs(args []string) (string, bool, bool) {
	id := ""
	preview := false
	for _, arg := range args {
		switch arg {
		case "--preview":
			preview = true
		default:
			if strings.HasPrefix(arg, "-") || id != "" {
				return "", false, false
			}
			id = arg
		}
	}
	return id, preview, true
}

func featureUsage(reason string) int {
	fmt.Fprintf(os.Stderr, "feature: %s\nusage: tsp feature list|enable|disable <id> [--preview]\n", reason)
	return 2
}

func unknownFeatureCLI(id string) int {
	ids := make([]string, 0, len(feature.All()))
	for _, declaration := range feature.All() {
		ids = append(ids, declaration.ID)
	}
	fmt.Fprintf(os.Stderr, "feature: unknown id %q; known ids: %s\n", id, strings.Join(ids, ", "))
	return 2
}

func enabledState(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

// runTUI wires the interactive menu to the same sources the subcommands read. The guard runs before
// tui.Run: raw mode exists only on linux/darwin terminals, and a pipe cannot be driven key-per-key,
// so a non-TTY stdin or stdout (or any other OS) is refused with the non-interactive equivalents instead.
func runTUI(args []string) int {
	if len(args) > 0 {
		fmt.Fprintf(os.Stderr, "tui: unexpected argument %q\n", args[0])
		return 2
	}
	isTTY := tui.IsTerminal(os.Stdin) && tui.IsTerminal(os.Stdout)
	supportedOS := runtime.GOOS == "linux" || runtime.GOOS == "darwin"
	if !isTTY || !supportedOS {
		fmt.Fprintln(os.Stderr, "tui: needs an interactive terminal; use status, feature, or sync --dry-run instead")
		return 1
	}
	if err := tui.Run(os.Stdin, os.Stdout, tui.Deps{
		Status:     statusView,
		Features:   currentFeatureStates,
		SetFeature: feature.Set,
		Preview:    feature.Preview,
		SyncPlan:   syncPlan,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "tui:", err)
		return 1
	}
	return 0
}

func runSync(args []string) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	hostsFlag := fs.String("hosts", "", "comma-separated hosts to install into")
	dryRun := fs.Bool("dry-run", false, "print the plan and write nothing")
	force := fs.Bool("force", false, "replace files this tool installed that were modified afterwards, after backing them up")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	selected, err := parseSyncHostsAllowingPi(*hostsFlag, flagSet(fs, "hosts"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync:", err)
		return 2
	}
	code, _ := syncInstall(*configDir, flagSet(fs, "config-dir"), selected, sync.Options{DryRun: *dryRun, Force: *force})
	return code
}

// syncInstall is what sync and setup share: discover the hosts, narrow them to --config-dir and --hosts,
// add the opt-in Pi host only when --hosts named it (setup never can), run the planner, print its
// report, and return the exit code with the hosts it ran against.
func syncInstall(configDir string, explicitConfigDir bool, selected map[string]bool, opts sync.Options) (int, sync.Discovery) {
	discovery := discoverSync(configDir, explicitConfigDir)
	if explicitConfigDir {
		discovery.Hosts = filterSyncHosts(discovery.Hosts, map[string]bool{"claude": true})
	}
	if selected != nil {
		discovery.Hosts = filterSyncHosts(discovery.Hosts, selected)
		if selected["pi"] {
			home, homeErr := os.UserHomeDir()
			if homeErr != nil {
				discovery.Problems = append(discovery.Problems, fmt.Sprintf("the pi host needs a home directory: %v", homeErr))
			} else {
				discovery.Hosts = append(discovery.Hosts, sync.PiHost(home))
			}
		}
	}

	text, err := syncReport(discovery, opts)
	fmt.Print(text)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync:", err)
		return 1, discovery
	}
	// A sync that found no host installed nothing. Exit 0 would tell a scripted install (dotfiles, CI) it
	// succeeded, so it says how to proceed and exits 1, the code doctor uses for "action required".
	if len(discovery.Hosts) == 0 {
		fmt.Println("sync: nothing installed: no host found; install a host (Claude Code creates ~/.claude) or pass --config-dir <dir>")
		return 1, discovery
	}
	return 0, discovery
}

// shellQuote renders s as one POSIX shell word, so a printed command still works when a path holds spaces.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// runningBinaryDir is the directory of the binary that is executing, with symlinks resolved, so an update
// replaces the file PATH and the Stop hook actually run.
func runningBinaryDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe), nil
}

// discoverSync builds the host discovery sync runs against; an explicit --config-dir narrows the
// result to Claude, and a home directory that cannot be determined is a problem to report, not a
// failure, because discovery still answers with what it could see.
func discoverSync(configDir string, explicitConfigDir bool) sync.Discovery {
	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		home = ""
	}
	var discovery sync.Discovery
	if explicitConfigDir {
		discovery = sync.DiscoverHosts(home, configDir)
	} else {
		discovery = sync.DiscoverHosts(home)
	}
	if homeErr != nil {
		discovery.Problems = append(discovery.Problems, fmt.Sprintf("cannot determine home directory: %v", homeErr))
	}
	return discovery
}

// syncReport runs the sync planner over discovery and returns the classified report text: the one
// output path `sync` prints and the TUI's dry-run plan shows.
func syncReport(discovery sync.Discovery, opts sync.Options) (string, error) {
	bin, err := os.Executable()
	if err == nil {
		bin, _ = filepath.Abs(bin)
	}
	report, err := sync.SyncHosts(discovery.Hosts, bin, opts)
	report.LookedFor = discovery.LookedFor
	report.DiscoveryErrors = discovery.Problems
	report.ClaudeConfigDir = discovery.ClaudeConfigDir
	return report.String(), err
}

// syncPlan is the TUI's plan view: the dry-run planner only — writes nothing, forces nothing.
func syncPlan() (string, error) {
	return syncReport(discoverSync("", false), sync.Options{DryRun: true})
}

// parseSyncHosts reads --hosts for setup, which offers only the discovered skill hosts: setup's
// doctor pass and closing report are Claude-centered, so the opt-in Pi host stays a usage error
// there until setup itself learns what a Pi install means (the follow-up task owns that).
func parseSyncHosts(raw string, explicit bool) (map[string]bool, error) {
	return parseHostSelection(raw, explicit, nil)
}

// parseSyncHostsAllowingPi reads --hosts for sync, where naming pi opts into the extension host
// discovery never offers. The selection stays explicit: pi appears only when named, and only the
// hosts named are installed.
func parseSyncHostsAllowingPi(raw string, explicit bool) (map[string]bool, error) {
	return parseHostSelection(raw, explicit, []string{"pi"})
}

func parseHostSelection(raw string, explicit bool, extraKnown []string) (map[string]bool, error) {
	if !explicit {
		return nil, nil
	}
	selected := map[string]bool{}
	known := append(sync.KnownHosts(), extraKnown...)
	knownSet := make(map[string]bool, len(known))
	for _, name := range known {
		knownSet[name] = true
	}
	for _, value := range strings.Split(raw, ",") {
		name := strings.TrimSpace(value)
		if !knownSet[name] {
			return nil, fmt.Errorf("unknown host %q; known hosts: %s", name, strings.Join(known, ", "))
		}
		selected[name] = true
	}
	return selected, nil
}

// commaList splits a comma-separated flag value, so an empty flag selects nothing (and a misspelled name is
// refused by the reader that knows the accepted values, not here).
func commaList(raw string) []string {
	var out []string
	for _, value := range strings.Split(raw, ",") {
		if name := strings.TrimSpace(value); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func filterSyncHosts(hosts []sync.Host, selected map[string]bool) []sync.Host {
	filtered := make([]sync.Host, 0, len(hosts))
	for _, host := range hosts {
		if selected[host.Name] {
			filtered = append(filtered, host)
		}
	}
	return filtered
}

// runUninstall takes the installation off the machine: state decides what was installed, so no
// discovery runs here. An explicit --config-dir only redirects the hook unwire; without it the
// recorded host directory wins, because that is where the gate was wired. A modified file stops
// the whole run before anything is deleted (exit 1 naming --force), so a refusal never leaves a
// half-uninstalled tree.
func runUninstall(args []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	dryRun := fs.Bool("dry-run", false, "print the plan and write nothing")
	orphans := fs.Bool("orphans", false, "also remove recorded assets the manifest no longer ships")
	force := fs.Bool("force", false, "snapshot modified files to the central backup store, then remove them")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "uninstall: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	// The flag carries a default for --help, but only an explicit value may override what state
	// recorded: the default would unwire ~/.claude while the gate lives wherever sync installed it.
	explicitConfigDir := ""
	if flagSet(fs, "config-dir") {
		explicitConfigDir = *configDir
	}
	report, err := sync.Uninstall(sync.UninstallOptions{
		DryRun:    *dryRun,
		Orphans:   *orphans,
		Force:     *force,
		ConfigDir: explicitConfigDir,
	})
	fmt.Print(report.String())
	if err != nil {
		fmt.Fprintln(os.Stderr, "uninstall:", err)
		return 1
	}
	return 0
}

// runRestore puts a backup store entry back on disk. There is no --config-dir: the manifest
// records absolute original paths, so the store alone decides where the bytes land. Exit 1 is
// operational (no backup, unknown id, a refused path, a failed write), 2 is a usage mistake.
func runRestore(args []string) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	id := fs.String("id", "", "backup id to restore (default: the latest backup)")
	dryRun := fs.Bool("dry-run", false, "print the plan and write nothing")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "restore: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	report, err := sync.Restore(*id, *dryRun)
	// A report from a run that failed before it planned anything says nothing worth printing;
	// a partial apply still shows the files that did land, beside the error naming the one that
	// did not.
	if err == nil || len(report.Restored) > 0 {
		fmt.Print(report.String())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "restore:", err)
		return 1
	}
	return 0
}

// runRepair takes a broken install back to what doctor reports healthy. Exit 1 is operational
// (the running binary cannot be resolved, settings cannot be read, the sync fails), 2 is a
// usage mistake; a dry run and an already-healthy install both exit 0.
func runRepair(args []string) int {
	fs := flag.NewFlagSet("repair", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	dryRun := fs.Bool("dry-run", false, "print the plan and write nothing")
	force := fs.Bool("force", false, "replace files this tool installed that were modified afterwards, after backing them up")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "repair: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	report, err := repair.Run(repair.Options{
		DryRun:    *dryRun,
		Force:     *force,
		ConfigDir: *configDir,
	})
	if text := report.String(); text != "" {
		fmt.Print(text)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "repair:", err)
		return 1
	}
	return 0
}

func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	modeFlag := fs.String("mode", mode.Auto, "harness mode: auto, standalone, or gentle")
	asJSON := fs.Bool("json", false, "machine-readable output")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	// Resolve before inspecting anything: a mode this build cannot run must be refused at the
	// flag, with the reason, rather than answered with a report from a different contract.
	runMode, err := mode.Resolve(*modeFlag, mode.VerifiedGentleSignal())
	if err != nil {
		fmt.Fprintln(os.Stderr, "doctor:", err)
		return 2
	}
	report := doctorReport(*configDir, runMode)
	// The doctor's verdict answers for the hosts it reports: an extension that is there and wrong
	// is not healthy. The setup path shares doctorReport but stays Claude-centered (it refuses
	// --hosts pi), so its verdict must not change here.
	if problems := doctor.HostProblems(report.Hosts); len(problems) > 0 {
		report.Problems = append(report.Problems, problems...)
		report.Healthy = false
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return jsonWriteFailed("doctor", err)
		}
	} else {
		fmt.Print(report.String())
	}
	if report.Healthy {
		return 0
	}
	return 1
}

// selfDir is the directory put first on a spawned agent's PATH, so the agent runs this build when the
// skill tells it to call `tsp plan init`.
// The returned func removes whatever was staged for the run and must be called when the run ends.
func selfDir() (string, func()) {
	exe, err := os.Executable()
	if err != nil {
		return "", func() {}
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	dir, cleanup, err := agentBinDir(exe)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tsp: %v; the agent will run whatever tsp is on PATH\n", err)
		return filepath.Dir(exe), func() {}
	}
	return dir, cleanup
}

// agentBinDir returns a directory whose `tsp` is exe. The agent calls `tsp` by name, so a build saved under
// another name would otherwise lose to the installed one without a word; such a build gets a directory of its
// own holding a `tsp` link to it, removed by the returned func.
func agentBinDir(exe string) (string, func(), error) {
	stem, ext := filepath.Base(exe), ""
	if e := filepath.Ext(stem); strings.EqualFold(e, ".exe") {
		stem, ext = strings.TrimSuffix(stem, e), ".exe"
	}
	if strings.EqualFold(stem, "tsp") {
		return filepath.Dir(exe), func() {}, nil
	}
	dir, err := os.MkdirTemp("", "tsp-agent-bin-")
	if err != nil {
		return "", nil, fmt.Errorf("cannot stage %s as tsp: %w", exe, err)
	}
	cleanup := func() { os.RemoveAll(dir) }
	if err := os.Symlink(exe, filepath.Join(dir, "tsp"+ext)); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("cannot stage %s as tsp: %w", exe, err)
	}
	return dir, cleanup, nil
}

func runCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	cwd := fs.String("cwd", ".", "directory inside the repository to check")
	path := fs.String("path", "", "plan file relative to the repository root")
	suite := fs.String("suite", "", "command that runs the changed tests when there is no plan (default: their Go packages, pytest on changed .py tests, or node --test on them)")
	suiteRunner := fs.String("suite-runner", "", "runner a --suite wrapper executes, so its output is read test by test instead of as one whole-suite result ("+strings.Join(bench.SuiteRunners(), ", ")+"); a wrapper's report must name each test's file, so only go test and pytest can read one, and the other names apply when the --suite command already is that runner")
	waive := fs.String("no-test-needed", "", "record in "+check.WaiverName+" that the change needs no new test, with this reason; with --base it covers the range's files, otherwise the tree; editing the code again voids it")
	base := fs.String("base", "", "check the commit range <base>...HEAD instead of the working tree: what CI does, where the tree holds HEAD and nothing looks changed; the plan document is not consulted for a range")
	since := fs.String("since", "", "count the paths this commit range changed as part of this change, so a work unit already committed still owes what it owes; the ref must resolve to a commit")
	asJSON := fs.Bool("json", false, "print the verdict as one JSON object {decision, reason, exit} instead of text: the decision is none, ask or required, and error when the check could not answer")
	// One path per occurrence, never a comma-split list: a changed file may itself carry a comma in
	// its name, and folding it into a joined value would name paths that do not exist — the check
	// would then answer "nothing to check" while the change really owes a test.
	var named []string
	fs.Func("paths", "answer only for these paths, one --paths per path (never a comma-separated list), relative to --cwd: whether they owe a test, or a TSP run while none is on record for the branch, ignoring the plan's remaining targets", func(v string) error {
		if p := strings.TrimSpace(v); p != "" {
			named = append(named, p)
		}
		return nil
	})
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if flagSet(fs, "no-test-needed") && strings.TrimSpace(*waive) == "" {
		return refuseCheck(*asJSON, "check: --no-test-needed needs a reason")
	}
	if flagSet(fs, "paths") && flagSet(fs, "no-test-needed") {
		return refuseCheck(*asJSON, "check: --paths answers for one change; --no-test-needed records a waiver for the whole change")
	}
	if flagSet(fs, "paths") && flagSet(fs, "suite") {
		return refuseCheck(*asJSON, "check: --paths answers for one change; --suite runs the changed tests for the whole change")
	}
	if flagSet(fs, "suite-runner") {
		if !flagSet(fs, "suite") {
			return refuseCheck(*asJSON, "check: --suite-runner declares how to read the --suite wrapper's output: pass --suite too")
		}
		if err := bench.ValidateSuiteRunner(*suite, *suiteRunner); err != nil {
			return refuseCheck(*asJSON, "check: "+err.Error())
		}
	}
	if flagSet(fs, "since") && flagSet(fs, "no-test-needed") {
		return refuseCheck(*asJSON, "check: --since reads a commit range; --no-test-needed records a waiver for the change in the tree")
	}
	if flagSet(fs, "json") && flagSet(fs, "no-test-needed") {
		return refuseCheck(*asJSON, "check: --json reports a verdict; --no-test-needed records a waiver and reports none")
	}
	if flagSet(fs, "since") && strings.TrimSpace(*since) == "" {
		return refuseCheck(*asJSON, "check: --since names no ref: pass the commit this work unit started from")
	}
	if flagSet(fs, "paths") && len(named) == 0 {
		return refuseCheck(*asJSON, "check: --paths names no path: pass one --paths per path")
	}
	if flagSet(fs, "path") {
		if err := plan.ValidatePlanPath("--path", *path); err != nil {
			return refuseCheck(*asJSON, err.Error())
		}
	}
	// A --cwd that cannot be read hands git a directory it cannot stand in, and git's failure is
	// answered "not a git repository: nothing to check" at exit 0 — a false diagnosis and, worse, the
	// exit the verifier reads as "this change owes no test" for a tree that may well be changed. So
	// the directory is validated here, before git is asked about a tree it never stood in. A directory
	// that exists but is not a repository keeps its answer: there, git was read and found nothing.
	if info, err := os.Stat(*cwd); err != nil || !info.IsDir() {
		return refuseCheck(*asJSON, fmt.Sprintf("check: --cwd %s is not a directory: name an existing directory inside the repository", *cwd))
	}
	res := check.Run(*cwd, check.Deps{PlanPath: *path, Suite: *suite, SuiteRunner: strings.TrimSpace(*suiteRunner), Waive: strings.TrimSpace(*waive), Paths: named, Base: strings.TrimSpace(*base), Since: strings.TrimSpace(*since), TSPRun: func(root string) (bool, error) {
		ran, err := findings.HasRound(root)
		if err != nil && findings.NoRecord(err) {
			return false, fmt.Errorf("%w: %v", check.ErrNoRecord, err)
		}
		return ran, err
	}})
	noteCheck(res)
	if *asJSON {
		return printCheckVerdict(res)
	}
	fmt.Println(strings.TrimRight(res.Text, "\n"))
	return res.Exit
}

// noteCheck records the check's content-free shape: the decision, the reason category and the counts
// it already computed. It never runs when the check never reached a verdict: a refused invocation
// has no result to describe.
func noteCheck(res check.Result) {
	telemetry.Note(telemetry.Event{Kind: telemetry.KindCheck, Check: &telemetry.Check{
		Decision:    res.Gate,
		Exit:        res.Exit,
		Reason:      res.ReasonCode,
		Suite:       res.Suite,
		Runners:     res.Runners,
		Languages:   res.Languages,
		Files:       res.Changed,
		Lines:       res.ChangedLines,
		TestFiles:   res.TestFiles,
		Red:         res.Red,
		PinsNothing: res.PinsNothing,
		NewCode:     res.NewCode,
		Waiver:      res.Waiver,
		OptOut:      res.OptOut,
	}})
}

// refuseCheck answers a run the flags made impossible. --json promised one object, so a caller that
// reads the check programmatically gets the refusal in that shape instead of prose it cannot parse:
// a rejected flag that reads as "no verdict" is exactly how a typo becomes silence.
func refuseCheck(asJSON bool, msg string) int {
	if asJSON {
		return printCheckVerdict(check.Result{Exit: 2, Reason: msg})
	}
	fmt.Fprintln(os.Stderr, msg)
	return 2
}

// printCheckVerdict answers a host that reads the decision instead of the prose: one object and the
// exit the decision implies, so the caller never parses a sentence to learn whether to ask, run or
// stay silent. A check that reached no verdict reports "error", which is outside the three levels a
// repository can declare.
func printCheckVerdict(res check.Result) int {
	verdict := struct {
		Decision string `json:"decision"`
		Debt     string `json:"debt"`
		Reason   string `json:"reason"`
		// Unjudgeable and Detail are additive: they name a suite that ran but yielded no per-test outcome, and
		// carry the failure text that says why. The fields above keep the values hosts already parse, so an
		// unjudgeable verdict is never confused with a plain ask while nothing a host reads today changes.
		Unjudgeable bool   `json:"unjudgeable,omitempty"`
		Detail      string `json:"detail,omitempty"`
		// OpenFindings is the plan's own open rows, so a host that reports "open findings" reads them from here
		// instead of re-parsing the plan; a verdict that consulted no plan carries no field at all.
		OpenFindings []string `json:"open_findings,omitempty"`
		Exit         int      `json:"exit"`
	}{Decision: res.Gate, Reason: res.Reason, Exit: res.Exit, OpenFindings: res.OpenFindings, Unjudgeable: res.Unjudgeable}
	if res.Unjudgeable {
		// The cause alone, never the verdict text around it: a host reads why the suite could not be judged.
		verdict.Detail = strings.TrimSpace(res.Cause)
	}
	if verdict.Decision == "" {
		verdict.Decision = "error"
	}
	// Nothing owed means nothing to show a human: the quiet sentence the check prints when it found no
	// production source to answer for is its own words, not a debt.
	if line := check.DebtLine(res.Text); !strings.Contains(line, "nothing to check") {
		verdict.Debt = line
	}
	if verdict.Reason == "" {
		verdict.Reason = firstLine(res.Text)
	}
	body, err := json.Marshal(verdict)
	if err != nil {
		fmt.Fprintln(os.Stderr, "check: the verdict could not be encoded: "+err.Error())
		return 2
	}
	if code := writeJSONDocument("check", os.Stdout, body); code != 0 {
		return code
	}
	return res.Exit
}

// firstLine is the first line that carries something, which is the verdict's own wording.
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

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

func runRedcheck(args []string) int {
	fs := flag.NewFlagSet("redcheck", flag.ContinueOnError)
	cwd := fs.String("cwd", ".", "directory inside the repository to check")
	suite := fs.String("suite", "", "test command: go test, pytest, node --test, jest, vitest run (also npx), cargo test (tests/ witnesses, not inline unit tests); default: Go packages, changed Python/Node files, or package.json test runner")
	timeout := fs.Duration("timeout", 5*time.Minute, "cap for each suite run")
	since := fs.String("since", "", "judge the tests the working tree changed against this commit instead of HEAD: the commit the work unit started from, so a test committed with its unit is still judged against the code before it (the range `tsp check --since` reads)")
	falsify := fs.Bool("falsify", false, "run the changed tests again with the working tree's source change as the candidate fix, name each test witness, wrong_reason, pins_nothing or inverted, save that source diff under <git-dir>/tsp/falsify/, and restore the source files to HEAD")
	asJSON := fs.Bool("json", false, "print one JSON object {test_files, red, pins_nothing, new_code, uncollected, exit} (or {error, exit} on failure) on stdout instead of text")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if flagSet(fs, "since") && strings.TrimSpace(*since) == "" {
		if *asJSON {
			return printRedcheckError("redcheck: --since names no ref: pass the commit this work unit started from", 2)
		}
		fmt.Println("tsp redcheck: --since names no ref: pass the commit this work unit started from")
		return 2
	}
	if *falsify {
		if *asJSON {
			return printRedcheckError("redcheck: --json cannot be combined with --falsify", 2)
		}
		// Falsify judges the working tree's candidate fix against HEAD and restores the source to HEAD, so a
		// --since revision would name a base it never judges: silently answering about HEAD is the
		// typo-as-answer the blank --since check above refuses, so the combination is refused the same way.
		if strings.TrimSpace(*since) != "" {
			fmt.Println("tsp redcheck: --falsify judges the working tree's candidate fix against HEAD and restores the source to HEAD, so it cannot take --since: drop one of the two")
			return 2
		}
		return runFalsify(*cwd, *suite, *timeout)
	}
	// The TSP run and the check that follows it judge the same revision: --since names the base both read,
	// and the text path names that revision instead of assuming HEAD.
	base := strings.TrimSpace(*since)
	judge := bench.RedCheck
	if base != "" {
		judge = func(dir, suite string, timeout time.Duration) (bench.RedCheckReport, error) {
			return bench.RedCheckAt(dir, suite, base, timeout)
		}
	} else {
		base = "HEAD"
	}
	rep, err := judge(*cwd, *suite, *timeout)
	if err != nil {
		if *asJSON {
			return printRedcheckError(err.Error(), 2)
		}
		fmt.Println("tsp redcheck:", err)
		return 2
	}
	if *asJSON {
		return printRedcheckJSON(rep)
	}
	if len(rep.TestFiles) == 0 {
		fmt.Printf("tsp redcheck: no test file was added or changed since %s, so no defect is pinned.\n", base)
		return 1
	}
	fmt.Println("tsp redcheck:", rep.Suite)
	for _, name := range rep.Red {
		fmt.Println("fails on the unmodified code:", name)
	}
	for _, name := range rep.PinsNothing {
		fmt.Println("passes on the unmodified code:", name)
	}
	for _, u := range rep.Uncollected {
		fmt.Printf("could not collect: %s (%s)\n", u.File, u.Reason)
	}
	switch {
	case len(rep.Red) == 0 && len(rep.PinsNothing) == 0:
		fmt.Println("no new test was found in the changed files, so no defect is pinned.")
		return 1
	case len(rep.Red) == 0:
		fmt.Println("no new test fails on the unmodified code, so none of them pins a defect: change the input or setup until a test fails for the reason the contract names, or report the defect as unconfirmed.")
		return 1
	case len(rep.PinsNothing) > 0:
		fmt.Printf("%d new test(s) pass on the unmodified code: keep them only as checks of promises the code keeps; they are not evidence of a defect.\n", len(rep.PinsNothing))
		return 0
	}
	fmt.Println("every new test fails on the unmodified code.")
	return 0
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func printRedcheckJSON(rep bench.RedCheckReport) int {
	code := 0
	if len(rep.TestFiles) == 0 || len(rep.Red) == 0 {
		code = 1
	}
	payload := struct {
		TestFiles   []string            `json:"test_files"`
		Red         []string            `json:"red"`
		PinsNothing []string            `json:"pins_nothing"`
		NewCode     []string            `json:"new_code"`
		Uncollected []bench.Uncollected `json:"uncollected"`
		Exit        int                 `json:"exit"`
	}{
		TestFiles:   nonNilSlice(rep.TestFiles),
		Red:         nonNilSlice(rep.Red),
		PinsNothing: nonNilSlice(rep.PinsNothing),
		NewCode:     nonNilSlice(rep.NewCode),
		Uncollected: nonNilSlice(rep.Uncollected),
		Exit:        code,
	}
	return writeRedcheckJSON(payload, code)
}

func printRedcheckError(msg string, code int) int {
	return writeRedcheckJSON(struct {
		Error string `json:"error"`
		Exit  int    `json:"exit"`
	}{Error: msg, Exit: code}, code)
}

func writeRedcheckJSON(v any, code int) int {
	body, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tsp redcheck: encode json:", err)
		return 2
	}
	if wrote := writeJSONDocument("tsp redcheck", os.Stdout, body); wrote != 0 {
		return wrote
	}
	return code
}

// runFalsify prints the green half's verdict per changed test, then what it saved and restored. The exit code
// is the one an agent acts on: 0 when at least one witness exists, 1 when none does, 2 when nothing could be
// judged or the restore could not be proven.
func runFalsify(cwd, suite string, timeout time.Duration) int {
	rep, err := bench.Falsify(cwd, suite, timeout)
	if rep.Suite != "" {
		fmt.Println("tsp redcheck --falsify:", rep.Suite)
	}
	for _, v := range rep.Verdicts {
		fmt.Printf("%s: %s\n", v.Verdict, v.Test)
	}
	for _, u := range rep.Uncollected {
		fmt.Printf("could not collect: %s (%s)\n", u.File, u.Reason)
	}
	for _, note := range rep.Notes {
		fmt.Println(note)
	}
	// A patch path is only reported when the save landed: the working tree is the fix's only copy until then, so
	// naming a path that holds nothing would invite an agent to revert the source by hand and lose it.
	if rep.Patch != "" {
		fmt.Println("saved the candidate fix:", rep.Patch)
	}
	if len(rep.Restored) > 0 {
		fmt.Println("restored source files:", strings.Join(rep.Restored, ", "))
	}
	// Left is read from git status after the restore, never from the files the restore meant to change.
	if len(rep.Left) > 0 {
		fmt.Println("still changed:", strings.Join(rep.Left, ", "))
	}
	if err != nil {
		fmt.Println("tsp redcheck --falsify:", err)
		return 2
	}
	if len(rep.TestFiles) == 0 {
		fmt.Println("tsp redcheck --falsify: no test file was added or changed since HEAD, so no defect is pinned.")
		return 1
	}
	witnesses := 0
	for _, v := range rep.Verdicts {
		if v.Verdict == bench.FalsifyWitness {
			witnesses++
		}
	}
	if witnesses == 0 {
		fmt.Println("no test is a witness: none is red on HEAD's code and green with the candidate fix.")
		return 1
	}
	fmt.Printf("%d witness(es): only tests named witness are evidence of a defect.\n", witnesses)
	return 0
}

// flagSet reports whether the operator passed the named flag, which is how an explicit empty value is
// told apart from an absent one.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		set = set || f.Name == name
	})
	return set
}

// feedbackRepeatWindow is how close in time a report may follow an identical-looking last report before
// the operator is told it may be a duplicate submission.
const feedbackRepeatWindow = 30 * time.Minute

// runFeedback is the destination the gate's Stop offer never had: --template hands the operator a
// fillable report, --file records it, and review actions read or acknowledge a pending snapshot.
func runFeedback(args []string) int {
	fs := flag.NewFlagSet("feedback", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	template := fs.Bool("template", false, "print a fillable skeleton and write nothing")
	file := fs.String("file", "", "submit the report written in this file")
	plan := fs.String("plan", "", "repository-relative plan path the report is about")
	summary := fs.Bool("summary", false, "read the all-history summary without moving the review cursor")
	pending := fs.Bool("pending", false, "print reports appended since the review cursor")
	markReviewed := fs.String("mark-reviewed", "", "acknowledge the exact review snapshot token")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	fileSet := flagSet(fs, "file")
	if fileSet && *file == "" {
		fmt.Fprintln(os.Stderr, "feedback: --file requires a path")
		return 2
	}
	markReviewedSet := flagSet(fs, "mark-reviewed")
	if markReviewedSet && strings.TrimSpace(*markReviewed) == "" {
		fmt.Fprintln(os.Stderr, "feedback: --mark-reviewed requires a non-empty token")
		return 2
	}
	if (*pending || markReviewedSet) && (*template || fileSet || *summary || flagSet(fs, "plan")) {
		fmt.Fprintln(os.Stderr, "feedback: --pending and --mark-reviewed cannot be combined with --template, --file, --plan, or --summary")
		return 2
	}
	actions := 0
	for _, active := range []bool{*template, fileSet, *summary, *pending, markReviewedSet} {
		if active {
			actions++
		}
	}
	if actions > 1 {
		fmt.Fprintln(os.Stderr, "feedback: choose only one action")
		return 2
	}
	switch {
	case *template:
		// A skeleton --file would refuse is three calls spent learning what one can say: with feedback
		// disabled there is no retrospective to record, and asking for the template is not an error.
		if enabled, err := feature.Enabled("feedback"); err != nil || !enabled {
			fmt.Println("feedback is disabled, so there is nothing to record: skip the retrospective. Enable it with: tsp feature enable feedback")
			return 0
		}
		fmt.Print(feedback.Template(feedback.Report{
			TS:    time.Now().UTC().Format(time.RFC3339),
			Repo:  feedback.RepoRoot("."),
			Plan:  *plan,
			Skill: feedback.EmbeddedSkillIdentity(),
			Build: buildinfo.String(),
		}))
		return 0
	case fileSet:
		raw, err := os.ReadFile(*file)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		r, err := feedback.Parse(string(raw))
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 2
		}
		if *plan != "" {
			r.Plan = *plan
		}
		if strings.TrimSpace(r.Plan) == "" {
			r.Plan = feedback.NotGiven
		}
		if r.Plan == feedback.NotGiven {
			fmt.Fprintln(os.Stderr, "feedback: warning: the report names no plan (plan: (not given)), so it cannot be joined to the plan it graded; pass --plan <path>. It was recorded anyway")
		}
		// Read before recording: once the report lands, it is the last report it would be compared with.
		repeats, _ := feedback.Repeats(*configDir, r, feedbackRepeatWindow)
		if err := feedback.Record(*configDir, r); err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		if repeats {
			fmt.Fprintf(os.Stderr, "feedback: warning: this report repeats the repository, plan and verdict of the last report, recorded within %s; it was recorded anyway\n", feedbackRepeatWindow)
		}
		recordedRepo := r.Repo
		if r.Repo != "" {
			recordedRepo = "repo-unsealed"
			if key, err := sanitize.LoadKey(*configDir); err == nil {
				recordedRepo = key.ID("repo", r.Repo)
			}
			if resolved, ok := sanitize.Resolve(sanitize.TelemetryDir(*configDir), recordedRepo); ok {
				recordedRepo = resolved
			} else {
				recordedRepo += " (local map unavailable)"
			}
		}
		fmt.Printf("recorded %s feedback for %s\n", r.Verdict, recordedRepo)
		return 0
	case *pending:
		batch, err := feedback.Pending(*configDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		fmt.Printf("run feedback: %d report(s)\n", batch.SnapshotCount)
		if batch.Initialized {
			fmt.Printf(
				"first-use review baseline established: %d existing report(s); historical reports were not included\n",
				batch.BaselineCount,
			)
			fmt.Println("no pending reports")
			return 0
		}
		if len(batch.Reports) == 0 {
			fmt.Println("no pending reports")
			return 0
		}
		for _, report := range batch.Reports {
			fmt.Printf(
				"ts: %s\nrepo: %s\nplan: %s\nskill: %s\nbuild: %s\npaid: %s\ncost: %s\nreason: %s\nverdict: %s\nguess: %s\nfreeform: %s\n\n",
				report.TS, report.Repo, report.Plan, report.Skill, report.Build, report.Paid, report.Cost,
				report.Reason, report.Verdict, report.Guess, report.Freeform,
			)
		}
		fmt.Printf("review token: %s\n", batch.Token)
		return 0
	case markReviewedSet:
		mark, err := feedback.MarkReviewed(*configDir, *markReviewed)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		fmt.Printf("marked %d new report(s) as reviewed\n", mark.NewlyReviewed)
		return 0
	default:
		_ = *summary // --summary and no flags are the same cheapest path to the answer
		out, err := feedback.Summary(*configDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		fmt.Print(out)
		pendingCount, err := feedback.PendingCount(*configDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		fmt.Printf("\npending review: %d report(s) since the review cursor; read them with `tsp feedback --pending`\n", pendingCount)
		return 0
	}
}

func runPlan(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	path := fs.String("path", "", "plan file")
	run := fs.String("run", "", "active run slug (gaps and upgrade)")
	all := fs.Bool("all", false, "count every row (gaps only)")
	force := fs.Bool("force", false, "replace an existing plan (init only)")
	micro := fs.Bool("micro", false, "write the micro plan skeleton for one small function (init only)")
	spec := fs.String("spec", "", "request file or - for stdin (init only); issue URLs are not fetched: gh issue view 123 | tsp plan init --spec -")
	id := fs.String("id", "", "row id for add-finding, add-evidence and settle; omitted, the next free F or E number is taken")
	location := fs.String("location", "", "the `path:line` the finding cites (add-finding)")
	severity := fs.String("severity", "", "consequence class (add-finding)")
	dataSafe := fs.String("data-safe", "", "whether data is safe (add-finding)")
	evidence := fs.String("evidence", "", "Evidence ledger ids the finding cites (add-finding)")
	test := fs.String("test", "", "pinning test, required when the status is confirmed or fixed (add-finding, settle)")
	status := fs.String("status", "", "one of "+plan.FindingsStatusList+" (add-finding, settle)")
	verdictBy := fs.String("verdict-by", "", "who settled it and when (add-finding, settle)")
	reason := fs.String("reason", "", "why the verdict stands (add-finding, settle)")
	fingerprint := fs.String("fingerprint", "", "cited-files fingerprint at verdict, default - (add-finding)")
	causality := fs.String("causality", "", "whether the defect came with the change: introduced, pre-existing, or unknown, the default (add-finding)")
	claim := fs.String("claim", "", "what the observation establishes (add-evidence)")
	executed := fs.String("executed", "", "what was executed, as prose a human reads (add-evidence)")
	admitCommand := fs.String("admit", "", "the one bare command plan admit runs for this row (add-evidence)")
	inputs := fs.String("inputs", "", "inputs and parameters (add-evidence)")
	observedText := fs.String("observed", "", "what was observed (add-evidence)")
	report := fs.String("report", "", "a final report to compare with the Findings table, or - for stdin (check only): every production path:line it cites must be a Findings row")
	jsonOut := fs.Bool("json", false, "machine-readable output (count only)")
	baseRef := fs.String("base", "", "check only: a finding that says introduced must cite a file this change against <ref> touches")
	replay := fs.Bool("replay", false, "run finding reproductions (check only)")
	replayTimeout := fs.Duration("replay-timeout", 60*time.Second, "timeout for each reproduction (check only)")
	pins := fs.Bool("pins", false, "run the test each settled Findings row names as its witness (check only): a witness that passes on this code pins nothing and is refused")
	normalize := fs.String("normalize", "", "Go regexp for the part of the output that moves, such as a time (add-evidence)")
	mutate := fs.String("mutate", "", "falsifiability claim: '<old> => <new> @ <path>:<line>' (add-evidence)")
	expect := fs.String("expect", "", "pass (default) or fail for a test observed red (add-evidence)")
	control := fs.String("control", "", "mutation or negative control and its result, as prose (add-evidence)")
	reproduction := fs.String("reproduction", "", "reproduction command (add-finding) or how to reproduce the observation (add-evidence)")
	label := fs.String("label", "observado", "the row's label; the ledger holds only observado rows (add-evidence)")
	execute := fs.Bool("execute", false, "run each admitted command; the default is a dry run (admit only)")
	timeout := fs.Duration("timeout", 120*time.Second, "bound one command; 0 leaves it unbounded (admit only)")
	only := fs.String("only", "", "comma-separated evidence ids to admit; empty means every row (admit only)")
	record := fs.String("record", "", "comma-separated evidence ids whose freshly observed digest is written into the plan (admit only; requires --execute)")
	sandbox := fs.Bool("sandbox", false, "observe each command inside a container instead of on this machine, with memory, cpu, process, storage and output bounds the container must confirm (admit only; requires --execute, docker and cgroup v2)")
	sandboxImage := fs.String("sandbox-image", sandboxImageDefault, "image the sandbox runs in (admit only; see --sandbox); sandboxImage in the repository declaration overrides this default, which is pulled on first use")
	commit := fs.String("commit", "", "commit the export covers; the default is the short HEAD of the repository (export only)")
	if code, ok := parseFlags(fs, args[1:]); !ok {
		return code
	}
	if flagSet(fs, "spec") && args[0] != "init" {
		fmt.Fprintln(os.Stderr, "plan: --spec is only valid with init")
		return 2
	}
	if *all && flagSet(fs, "run") {
		fmt.Fprintln(os.Stderr, "plan gaps: --run and --all cannot combine")
		return 2
	}
	if *all && args[0] != "gaps" {
		fmt.Fprintln(os.Stderr, "plan: --all is only valid with gaps")
		return 2
	}
	if flagSet(fs, "run") {
		if err := plan.ValidateRun("--run", *run); err != nil {
			fmt.Fprintln(os.Stderr, "plan:", err)
			return 2
		}
	}
	root := feedback.RepoRoot(".")
	var err error
	var declaredRun string
	effectivePath := *path
	if flagSet(fs, "path") {
		effectivePath, err = plan.ResolveFromRoot(root, "--path", *path)
		if err == nil {
			declaredRun, err = plan.DeclaredRun(root, nil)
		}
	} else {
		effectivePath, declaredRun, err = plan.Resolve(root, nil)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan:", err)
		return 1
	}
	switch args[0] {
	case "admit":
		// The image is the flag when it was asked for, else the repository's sandboxImage declaration,
		// else nothing: resolveSandboxImage only reads the declaration on this path, so an admit that
		// runs on this machine cannot be refused by a declaration it does not use.
		image, err := resolveSandboxImage(root, *sandbox, flagSet(fs, "sandbox-image"), *sandboxImage)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan:", err)
			return 1
		}
		// Only --record rewrites the plan, and only an executed run records: that pair is the write this
		// refusal guards. A --record without --execute stays runPlanAdmit's usage error (exit 2).
		if *execute && *record != "" && refuseIgnoredPlanWrite(root, "admit", effectivePath) {
			return 1
		}
		return runPlanAdmit(effectivePath, *execute, *timeout, *only, *record, *sandbox, image)
	case "gaps":
		selectedRun := declaredRun
		if *all {
			selectedRun = ""
		} else if flagSet(fs, "run") {
			selectedRun = *run
		}
		g, err := plan.GapsInFileForRun(effectivePath, selectedRun)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan gaps:", err)
			return 1
		}
		fmt.Print(g.Report())
		if g.Any() {
			return 1
		}
		return 0
	case "upgrade":
		if refuseIgnoredPlanWrite(root, "upgrade", effectivePath) {
			return 1
		}
		selectedRun := ""
		if flagSet(fs, "run") {
			selectedRun = *run
		}
		changed, err := plan.Upgrade(effectivePath, selectedRun)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan upgrade:", err)
			return 1
		}
		fmt.Printf("upgraded %s: %d table(s) changed\n", effectivePath, changed)
		return 0
	case "init":
		if refuseIgnoredPlanWrite(root, "init", effectivePath) {
			return 1
		}
		initPlan := plan.Init
		if *micro {
			initPlan = plan.InitMicro
		}
		shown := effectivePath
		if rel, err := filepath.Rel(root, effectivePath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			shown = filepath.ToSlash(rel)
		}
		var initErr error
		if flagSet(fs, "spec") {
			var data []byte
			if *spec == "-" {
				data, initErr = io.ReadAll(os.Stdin)
			} else if data, initErr = os.ReadFile(*spec); errors.Is(initErr, os.ErrNotExist) {
				initErr = fmt.Errorf("--spec names a request file, or - for stdin; %q is not a file (pass text through stdin: printf '%%s\\n' '<request>' | tsp plan init --spec -)", *spec)
			}
			if initErr == nil {
				if data == nil {
					data = []byte{}
				}
				initErr = plan.InitRequest(effectivePath, shown, *force, *micro, data)
			}
		} else {
			initErr = initPlan(effectivePath, shown, *force)
		}
		if err := initErr; err != nil {
			fmt.Fprintln(os.Stderr, "plan init:", err)
			return 1
		}
		action := "init"
		if *micro {
			action = "micro"
		}
		notePlan(action, effectivePath, nil)
		fmt.Printf("wrote %s\n", effectivePath)
		return 0
	case "export":
		covered := *commit
		if !flagSet(fs, "commit") {
			out, err := exec.Command("git", "-C", root, "rev-parse", "--short", "HEAD").Output()
			if err != nil {
				fmt.Fprintln(os.Stderr, "plan export: no commit to name: pass --commit <sha>")
				return 1
			}
			covered = strings.TrimSpace(string(out))
		}
		out, err := plan.ExportFile(effectivePath, covered)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan export:", err)
			return 1
		}
		fmt.Print(out)
		return 0
	case "check":
		problems, err := plan.CheckChange(effectivePath, *baseRef)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan check:", err)
			return 1
		}
		if *report != "" {
			unrecorded, err := unrecordedReportCitations(effectivePath, *report)
			if err != nil {
				fmt.Fprintln(os.Stderr, "plan check:", err)
				return 1
			}
			problems = append(problems, unrecorded...)
		}
		if *pins {
			problems = append(problems, pinProblems(effectivePath)...)
		}
		if *baseRef != "" {
			problems = append(problems, causalityProblems(effectivePath, *baseRef)...)
		}
		var unproven []string
		if *replay {
			if *replayTimeout <= 0 {
				fmt.Fprintln(os.Stderr, "plan check: --replay-timeout must be positive")
				return 2
			}
			replayProblems, reports := replayFindings(effectivePath, *replayTimeout)
			problems = append(problems, replayProblems...)
			unproven = reports
		}
		notice := ""
		if data, readErr := os.ReadFile(effectivePath); readErr == nil {
			notice = plan.RequestNotice(string(data))
		}
		for _, p := range problems {
			fmt.Fprintf(os.Stderr, "%s: %s\n", effectivePath, p)
		}
		for _, p := range unproven {
			fmt.Printf("%s: %s\n", effectivePath, p)
		}
		if notice != "" {
			fmt.Println(notice)
		}
		problemCount := len(problems)
		notePlan("check", effectivePath, &problemCount)
		if len(problems) != 0 {
			return 1
		}
		fmt.Printf("%s: well formed\n", effectivePath)
		return 0
	case "count":
		// A machine-readable count of the plan's rows, for the hosts that ask whether a run recorded anything
		// (#398): the plan is what every later reader sees.
		data, err := os.ReadFile(effectivePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan count:", err)
			return 1
		}
		_, findingsRows := plan.Table(string(data), "Findings")
		_, evidenceRows := plan.Table(string(data), "Evidence ledger")
		if *jsonOut {
			out, _ := json.Marshal(map[string]int{"findings": len(findingsRows), "evidence": len(evidenceRows)})
			return writeJSONDocument("plan count", os.Stdout, out)
		}
		fmt.Printf("%d finding(s), %d evidence row(s)\n", len(findingsRows), len(evidenceRows))
		return 0
	case "add-finding":
		// A flag the row cannot be built without is a usage error, not a plan-side refusal: nothing has
		// been read yet, and the operator still holds the whole command on the line. --test is conditional
		// on the status and is answered by the plan package, which also knows whether the table carries
		// the column at all.
		for _, req := range []struct{ flag, value string }{
			{"location", *location}, {"severity", *severity}, {"data-safe", *dataSafe},
			{"evidence", *evidence}, {"status", *status}, {"verdict-by", *verdictBy}, {"reason", *reason},
		} {
			if strings.TrimSpace(req.value) == "" {
				fmt.Fprintf(os.Stderr, "plan add-finding: --%s is required\n", req.flag)
				return 2
			}
		}
		if refuseIgnoredPlanWrite(root, "add-finding", effectivePath) {
			return 1
		}
		line, rowID, err := plan.AddFindingID(effectivePath, plan.Finding{
			ID: *id, Location: *location, Severity: *severity, DataSafe: *dataSafe,
			Evidence: *evidence, Test: *test, Status: *status, VerdictBy: *verdictBy,
			Reason: *reason, Fingerprint: *fingerprint, Causality: *causality, Reproduction: *reproduction,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan add-finding:", err)
			// The package owns the vocabulary, so it owns the split: a value it refuses is a malformed
			// invocation (2), anything else is the plan refusing the row (1).
			if errors.Is(err, plan.ErrUsage) {
				return 2
			}
			return 1
		}
		notePlan("add-finding", effectivePath, nil)
		fmt.Printf("added %s to %s at line %d\n", rowID, effectivePath, line)
		return 0
	case "settle":
		// The row is named, not discovered. A value the vocabulary does not carry is a malformed invocation
		// (2); an id the plan does not hold is the plan's refusal (1), and the plan is left byte-identical.
		if strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "plan settle: --id is required")
			return 2
		}
		if strings.TrimSpace(*status) == "" {
			fmt.Fprintln(os.Stderr, "plan settle: --status is required")
			return 2
		}
		if refuseIgnoredPlanWrite(root, "settle", effectivePath) {
			return 1
		}
		line, err := plan.Settle(effectivePath, plan.SettleEdit{
			ID: *id, Status: *status, Test: *test, Reason: *reason, VerdictBy: *verdictBy,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan settle:", err)
			if errors.Is(err, plan.ErrUsage) {
				return 2
			}
			return 1
		}
		notePlan("settle", effectivePath, nil)
		fmt.Printf("settled %s in %s at line %d\n", *id, effectivePath, line)
		return 0
	case "add-evidence":
		for _, req := range []struct{ flag, value string }{
			{"claim", *claim}, {"executed", *executed}, {"observed", *observedText},
		} {
			if strings.TrimSpace(req.value) == "" {
				fmt.Fprintf(os.Stderr, "plan add-evidence: --%s is required\n", req.flag)
				return 2
			}
		}
		// The Admit cell is held to the checks plan admit runs before spawning anything, so a row this writes is
		// never one admit refuses for its command. A row without --admit is still an observation, recorded for a
		// human to read; admit reports it as no-admit-command.
		if strings.TrimSpace(*admitCommand) != "" {
			if reason, detail := admitCommandProblem(*id, *admitCommand); reason != "" {
				fmt.Fprintf(os.Stderr, "plan add-evidence: --admit: %s [%s]\n", detail, reason)
				return 2
			}
		}
		if refuseIgnoredPlanWrite(root, "add-evidence", effectivePath) {
			return 1
		}
		line, rowID, err := plan.AddEvidenceID(effectivePath, plan.Evidence{
			ID: *id, Claim: *claim, Executed: *executed, Admit: *admitCommand, Inputs: *inputs,
			Observed: *observedText, Normalize: *normalize, Mutate: *mutate, Expect: *expect,
			Control: *control, Reproduction: *reproduction, Label: *label,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan add-evidence:", err)
			if errors.Is(err, plan.ErrUsage) {
				return 2
			}
			return 1
		}
		notePlan("add-evidence", effectivePath, nil)
		fmt.Printf("added %s to %s at line %d\n", rowID, effectivePath, line)
		return 0
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
}

// runPlanAdmit decides every row of the plan's Evidence ledger. Without --record it reads the plan and
// writes nothing; with it, the freshness of the observation is pinned into the named rows by rewriting
// the plan file in one pass.
//
// Exit 0 when no row was refused, 1 when at least one was or a digest could not be written, 2 on a
// usage error. --record without --execute is a usage error because recording pins an observation this
// run made: a dry run makes none, and a pinned value nobody observed is the failure this flag exists
// to prevent.
// resolveSandboxImage answers the image --sandbox runs in: the flag when it was set, else the
// repository's sandboxImage declaration, else the flag's own default. The declaration is read only
// when the sandbox was asked for and the flag was not, so a broken declaration never refuses an admit
// that runs on this machine or one where the operator already chose the image.
func resolveSandboxImage(root string, sandbox, flagSet bool, value string) (string, error) {
	if flagSet || !sandbox {
		return value, nil
	}
	declared, err := plan.DeclaredSandboxImage(root, nil)
	if err != nil {
		return "", err
	}
	if declared == "" {
		return value, nil
	}
	return declared, nil
}

func runPlanAdmit(path string, execute bool, timeout time.Duration, only, record string, sandbox bool, sandboxImage string) int {
	root := feedback.RepoRoot(".")
	code := admit.Run(admit.Request{
		Path:    path,
		Execute: execute,
		Timeout: timeout,
		Only:    strings.Split(only, ","),
		Record:  strings.Split(record, ","),
		Sandbox: sandbox,
		Image:   sandboxImage,
		Dir:     root,
	}, admit.Deps{
		Run:           runShell,
		SandboxRunner: sandboxRunner,
		Replay:        admit.Replay,
		Out:           os.Stdout,
		Err:           os.Stderr,
	})
	// An admitted run is the moment a base is trustworthy: the evidence executed against this
	// checkout, so the upstream ref and commit it ran on are recorded for the stop gate's drift
	// check. A dry run executes nothing and a refused row admitted nothing — both record nothing —
	// and a record that cannot be resolved or written stays absent rather than guessed.
	if code == 0 && execute {
		if rec, ok := base.Capture(gitOutput, root); ok {
			_ = base.Save(root, rec)
		}
	}
	notePlan("admit", path, nil)
	return code
}

// notePlan records a plan command's content-free result: the action and the row/problem counts that
// can be read from the document. A count from a document that could not be read stays absent.
func notePlan(action, path string, problems *int) {
	body := &telemetry.Plan{Action: action}
	if problems != nil {
		body.Problems = telemetry.Count(*problems)
	}
	if data, err := os.ReadFile(path); err == nil {
		_, findingsRows := plan.Table(string(data), "Findings")
		_, evidenceRows := plan.Table(string(data), "Evidence ledger")
		body.Findings = telemetry.Count(len(findingsRows))
		body.Evidence = telemetry.Count(len(evidenceRows))
	}
	telemetry.Note(telemetry.Event{Kind: telemetry.KindPlan, Plan: body})
}

// gitOutput runs git in dir: the CLI side of the same question the stop gate asks through
// gate.Deps.Git, so the base package answers both with one implementation.
func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}

// refuseIgnoredPlanWrite stops a subcommand that would write the plan at a path git keeps out of version
// control, and reports whether it did. A plan git ignores can never reach a pull request, so a write there
// records evidence no reviewer will ever see; naming the path and refusing turns that silence into a
// refusal the operator can act on — unignore the path, or git add -f the plan the way the field had to
// discover alone. check-ignore answers yes only when a rule matches the path and nothing has staged it,
// so a force-added plan writes like any other; a tracked path, a path outside a repository, or a missing
// git answers no and leaves the write alone, the same fail-open rule check's ignoredPlanWarning uses. The
// check runs from the working directory, the base the plan path is resolved against; the message names the
// path the way plan init's header does — repository-relative inside the repository, absolute outside it.
func refuseIgnoredPlanWrite(root, sub, path string) bool {
	if err := exec.Command("git", "check-ignore", "-q", "--", path).Run(); err != nil {
		return false
	}
	shown := path
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		shown = filepath.ToSlash(rel)
	}
	fmt.Fprintf(os.Stderr, "plan %s: git ignores %s: the run's evidence cannot be versioned; unignore the path or git add -f %s\n", sub, shown, shown)
	return true
}

// waitDelayAfterKill is how long the output pipes may stay open once the shell is gone: the gap between the
// kill and the copy of its output finishing, so a row that hits its bound is still reported as one.
const waitDelayAfterKill = 2 * time.Second

// runShell runs one admitted command through `sh -c`, so quoting, word splitting, and redirection
// behave the way the ledger's shell commands intend, and points both streams at one buffer so the
// observation is the single stream a row's digest is pinned against. This runs an arbitrary shell
// command, which is exactly why the dry run is the default: --execute is the operator's decision. The
// deadline is classified first, so a command killed by its own timeout is reported as a timeout and
// never as a generic command failure.
func runShell(ctx context.Context, dir, command string) (string, error) {
	// pi-lens-ignore: go-command-injection -- running the operator's command is this function's purpose, and the dry run is the default
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	processGroup(cmd)
	// A bytes.Buffer is served through an operating-system pipe whose copy finishes only at end of file, and
	// the deadline ends the shell, not a descendant that inherited the write end: without WaitDelay that
	// descendant keeps Run blocked past --timeout and no timeout line is ever printed.
	cmd.WaitDelay = waitDelayAfterKill
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	// The row is over, so what the shell left behind is reaped here rather than left running past it.
	defer killGroup(cmd)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return buf.String(), fmt.Errorf("run %q: %w", command, context.DeadlineExceeded)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return buf.String(), fmt.Errorf("run %q: the command left a process holding its output, so the row's one stream never closed: %w", command, err)
	}
	return buf.String(), err
}

// probeHook runs the wired Stop command the way Claude Code does, with an empty payload on
// stdin, and requires it to exit zero. Matching the command string proves nothing: a binary that
// needs a subcommand looks identical to one that does not. The command is read by the one splitter the
// rest of the tool reads commands with, so a command it cannot read is refused here instead of run as a
// fragment.
func probeHook(command string) error {
	fields, err := hookcmd.ShellWords(command)
	if err != nil || len(fields) == 0 {
		return fmt.Errorf("cannot read the wired command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the command is the one the host's own settings file wires
	cmd := exec.CommandContext(ctx, fields[0], fields[1:]...)
	cmd.Stdin = strings.NewReader("{}")
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	return cmd.Run()
}

func runBench(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "run":
		return runBenchRun(args[1:])
	case "score":
		return runBenchScore(args[1:])
	case "history":
		return runBenchHistory(args[1:])
	case "compare":
		return runBenchCompare(args[1:])
	case "verify-oracle":
		return runBenchVerifyOracle(args[1:])
	case "rescore":
		return runBenchRescore(args[1:])
	case "adjudicate":
		return runBenchAdjudicate(args[1:])
	case "gate":
		return runBenchGate(args[1:])
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
}

// configModeFor names the agent configuration a run measured with: a throwaway directory holding only
// the embedded skills, the operator's own configuration, or a directory the operator chose. The
// provenance records it because the three are not the same instrument.
func configModeFor(runner, agentConfig string) string {
	switch {
	case agentConfig == "bench":
		return bench.ConfigBench
	case agentConfig == bench.ConfigBenchAll:
		return bench.ConfigBenchAll
	case agentConfig == bench.ConfigProduct:
		// The bench config plus the tsp Pi extension installed as a user installs it: the product arm.
		return bench.ConfigProduct
	case agentConfig == "none", runner == bench.RunnerCodex:
		// Codex runs only bare: the embedded skills target the hosts tsp installs into, not codex.
		return bench.ConfigNone
	case runner == bench.RunnerReview:
		// A reviewer must read the change with no skill and no operator configuration: the arm exists to compare a
		// reviewer against a test-writing run, not against this machine's instructions (#410).
		return bench.ConfigNone
	case agentConfig != "":
		return bench.ConfigCustom
	case runner == bench.RunnerPi || runner == bench.RunnerAgy:
		// A Pi run always gets a throwaway config; the runner exists so a reading is not shaped by
		// the operator's packages, extensions, memory protocol, or MCP servers.
		return bench.ConfigBench
	default:
		return bench.ConfigInherited
	}
}

func runBenchRun(args []string) (exitCode int) {
	fs := flag.NewFlagSet("bench run", flag.ContinueOnError)
	cases := fs.String("cases", "bench/cases/*", "glob of case directories (each with fixture/ and KEY.json)")
	runner := fs.String("runner", bench.RunnerPi, "agent runner: pi (default), codex (bare baseline only), agy, claude (last resort), or gentle-review (Gentle AI native review of the change; needs --as-change)")
	model := fs.String("model", "", "model for the agent runs; empty uses the runner's default ("+
		bench.DefaultModel(bench.RunnerPi)+" for pi, "+bench.DefaultModel(bench.RunnerAgy)+" for agy, "+bench.DefaultModel(bench.RunnerClaude)+" for claude)")
	escalateModel := fs.String("escalate-model", "", "rerun a case with this model, from a fresh workspace, when the first run left no new test failing on the unmodified code (tsp redcheck found no witness); cost and turns count both attempts; recorded in the provenance")
	runs := fs.Int("runs", 1, "runs per case")
	families := fs.String("families", "", "comma-separated failure families to run, aiming the budget at the kinds earlier readings missed (boundary, concurrency, contract, input-domain, numeric, performance, resilience-io, security, state-logic, time, ui); empty runs every case")
	emptyBase := fs.Bool("empty-base", false, "with --as-change, commit an empty base so the whole fixture is the change and a defect is found in the code rather than read off its own diff; a clean control always gets an empty base")
	recordNudge := fs.Bool("record-nudge", false, "ask a run once to record what it found when it changed a test and the plan holds no finding: the plan is what every later reader sees (#398)")
	asChange := fs.Bool("as-change", false, "present every case as a change: a base commit with the fixed code (fixture plus fix/all) and a candidate commit with the fixture, so a review arm and a test arm read the same repository; required by --runner gentle-review")
	rounds := fs.Int("rounds", 1, "rounds per run: the agent runs again in the same workspace up to N times, every later round told the tests earlier rounds left failing on the unmodified code and asked for defects they do not cover; each round is recorded, and the provenance records the rounds")
	sessions := fs.Int("sessions", 1, "independent review sessions per run; apply reference fixes for caught defects between sessions, retaining tests")
	fixLoop := fs.Bool("fix-loop", false, "measure the loop a user runs: round 1, then the agent fixes what round 1's tests pinned (test files it touches restored, source committed), then round 2 runs twice from the same fixed workspace, once plain and once told what `tsp findings check` reports")
	pinFrom := fs.String("pin-from", "", "chain arm: hand the agent another review's findings file (a reviewer arm's reviewers.jsonl, or a Findings table) and ask it to pin every finding with a test instead of hunting for its own; recorded in the case's pin_chain, beside detection, never inside it")
	prompt := fs.String("prompt", "", "instruction every arm receives instead of the bench prompt (\""+bench.Prompt+"\"); recorded in the provenance")
	maxTurns := fs.Int("max-turns", 70, "agent turn cap per run")
	timeout := fs.Duration("timeout", 30*time.Minute, "agent wall-clock cap per run")
	suiteTimeout := fs.Duration("suite-timeout", 10*time.Minute, "fixture suite cap")
	maxCost := fs.Float64("max-cost-usd", 0, "stop when the cumulative cost reaches this (0 = no ceiling)")
	out := fs.String("out", "", "results directory (default: unique directory under <bench-dir>/results/<timestamp>; must be empty or non-existent if given)")
	benchDir := fs.String("bench-dir", "bench", "benchmark directory holding history.jsonl and history.md")
	dryRun := fs.Bool("dry-run", false, "scaffold and check fixtures, spawn no agent, write no history")
	keep := fs.Bool("keep", false, "keep workspaces after scoring")
	retries := fs.Int("retries", 1, "retries per case on infrastructure failures (exit status, error result)")
	retryDelay := fs.Duration("retry-delay", 60*time.Second, "pause before a retry")
	workers := fs.Int("concurrency", 1, "cases to run side by side; the wall clock shortens, the cost does not")
	agentConfig := fs.String("agent-config", "", "agent config directory; \"bench\" builds a throwaway one holding only the skill under test (test-strategy) (the default for --runner pi or agy); \"bench-all\" builds the same with every embedded skill, so the skill under test can load the siblings it routes to (pi only); \"product\" builds the bench config plus the tsp Pi extension installed as tsp sync --hosts pi installs it, so the arm runs the product a user runs (pi only); \"none\" builds one with no skill at all, the bare-agent baseline (pi, agy, claude and codex; the only mode for codex)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if !bench.KnownRunner(*runner) {
		fmt.Fprintf(os.Stderr, "bench run: unknown runner %q: use %s, %s, %s or %s\n", *runner, bench.RunnerPi, bench.RunnerCodex, bench.RunnerAgy, bench.RunnerClaude)
		return 2
	}
	if *runner == bench.RunnerCodex && *agentConfig != "" && *agentConfig != "none" {
		fmt.Fprintf(os.Stderr, "bench run: --runner codex runs only bare; use --agent-config none or omit it\n")
		return 2
	}
	if *agentConfig == bench.ConfigBenchAll && *runner != bench.RunnerPi {
		fmt.Fprintf(os.Stderr, "bench run: --agent-config bench-all needs --runner pi\n")
		return 2
	}
	if *agentConfig == bench.ConfigProduct && *runner != bench.RunnerPi {
		fmt.Fprintf(os.Stderr, "bench run: --agent-config product needs --runner pi: the tsp extension is the Pi host adapter\n")
		return 2
	}
	if *runner == bench.RunnerAgy && *agentConfig != "" && *agentConfig != "bench" && *agentConfig != "none" {
		fmt.Fprintln(os.Stderr, "bench run: --runner agy takes --agent-config bench or none")
		return 2
	}
	if *model == "" {
		*model = bench.DefaultModel(*runner)
	}
	if *sessions < 1 {
		fmt.Fprintf(os.Stderr, "bench run: --sessions must be at least 1, got %d\n", *sessions)
		return 2
	}
	roundsSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "rounds" {
			roundsSet = true
		}
	})
	if *sessions > 1 && (roundsSet || *escalateModel != "") {
		fmt.Fprintln(os.Stderr, "bench run: --sessions above 1 cannot be combined with --rounds or --escalate-model")
		return 2
	}
	if *rounds < 1 {
		fmt.Fprintf(os.Stderr, "bench run: --rounds must be at least 1, got %d\n", *rounds)
		return 2
	}
	if *rounds > 1 && *escalateModel != "" {
		fmt.Fprintln(os.Stderr, "bench run: --rounds above 1 cannot be combined with --escalate-model: both rerun the agent and their costs would mix")
		return 2
	}
	if *escalateModel != "" && *escalateModel == *model {
		fmt.Fprintf(os.Stderr, "bench run: --escalate-model must differ from --model (%s): the rerun would pay twice for one model\n", *model)
		return 2
	}
	// The fix loop already runs round 2 and already fixes with the agent: the modes that do either would mix their
	// costs and their rounds with the loop's, and the pair would no longer say what the loop measured.
	if *fixLoop && *rounds > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --rounds above 1: the loop already runs a second round, twice")
		return 2
	}
	if *fixLoop && *sessions > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --sessions above 1: the loop fixes with the agent, not with a reference fix")
		return 2
	}
	if *fixLoop && *escalateModel != "" {
		fmt.Fprintln(os.Stderr, "bench run: --fix-loop cannot be combined with --escalate-model: both rerun the agent and their costs would mix")
		return 2
	}
	// The chain answers one review's findings in the plan its run writes. Independent sessions run one workspace
	// several times over, and the pin step is scored once, after them: the pair would measure neither.
	if *pinFrom != "" && *sessions > 1 {
		fmt.Fprintln(os.Stderr, "bench run: --pin-from cannot be combined with --sessions above 1: the chain answers one review's findings in the plan of one run")
		return 2
	}
	explicitOut := *out != ""
	// A config directory an earlier agy run built under a fixed name holds a copy of the login and nothing removed
	// it. Clearing it before the emptiness check is what lets a rerun into that directory proceed.
	if err := removeLegacyBenchConfig(*out); err != nil {
		fmt.Fprintln(os.Stderr, "bench config:", err)
		return 1
	}
	resolvedOut, err := resolveBenchOutDir(*benchDir, *out, time.Now())
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench run: %v\n", err)
		return 2
	}
	*out = resolvedOut
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfgDir, skillFile := *agentConfig, filepath.Join(defaultConfigDir(), "skills", "test-strategy", "SKILL.md")
	var ownedCfgDir string
	defer func() {
		if err := cleanupOwnedBenchConfig(ownedCfgDir, os.Stderr); err != nil && exitCode == 0 {
			exitCode = 1
		}
	}()
	switch {
	case configModeFor(*runner, *agentConfig) == bench.ConfigNone:
		// The bare baseline: the operator's login, an empty home, and no skill, AGENTS.md or user config.
		from := bench.DefaultPiConfigDir()
		if *runner == bench.RunnerCodex {
			from = bench.DefaultCodexConfigDir()
		} else if *runner == bench.RunnerAgy {
			from = bench.DefaultAgyConfigDir()
		} else if *runner == bench.RunnerClaude {
			from = defaultConfigDir()
		}
		if *runner == bench.RunnerPi || *runner == bench.RunnerCodex || *runner == bench.RunnerClaude || *runner == bench.RunnerAgy {
			var err error
			cfgDir, err = allocOwnedBenchConfig(*out, "."+*runner+"-none-config")
			if err != nil {
				fmt.Fprintln(os.Stderr, "bench config:", err)
				return 1
			}
			ownedCfgDir = cfgDir
		} else {
			cfgDir = filepath.Join(*out, "."+*runner+"-none-config")
			if abs, err := filepath.Abs(cfgDir); err == nil {
				cfgDir = abs
			}
		}
		if err := bench.WriteNoneConfig(cfgDir, *runner, from); err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		skillFile = ""
	case *runner == bench.RunnerAgy:
		from := bench.DefaultAgyConfigDir()
		var err error
		cfgDir, err = allocOwnedBenchConfig(*out, ".agy-agent-config")
		if err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		ownedCfgDir = cfgDir
		if err := bench.WriteBenchAgyConfig(cfgDir, from); err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		if _, err := os.Stat(filepath.Join(from, bench.AgyAuthFile)); err != nil {
			fmt.Fprintf(os.Stderr, "bench config: no %s in %s; the run will report the authentication error itself\n", bench.AgyAuthFile, from)
		}
		if abs, err := filepath.Abs(cfgDir); err == nil {
			cfgDir = abs
		}
		skillFile = bench.AgySkillFile(cfgDir)
	case *runner == bench.RunnerPi && (cfgDir == "" || cfgDir == "bench" || cfgDir == bench.ConfigBenchAll || cfgDir == bench.ConfigProduct):
		// A Pi run always gets a throwaway config: the runner exists so a reading is not shaped by
		// the operator's packages, extensions, memory protocol, or MCP servers, and so no credential
		// is shared by link. It is built under the results directory, which the run owns and git
		// ignores, rather than beside the Claude one in bench/.
		from := bench.DefaultPiConfigDir()
		write := bench.WriteBenchPiConfig
		switch cfgDir {
		case bench.ConfigBenchAll:
			// Every embedded skill, so the skill under test can load the siblings it routes a surface to.
			write = bench.WriteBenchAllPiConfig
		case bench.ConfigProduct:
			// The same config plus the tsp extension, installed as `tsp sync --hosts pi` installs it: the arm
			// measures the product a user runs, not the skill alone.
			write = bench.WriteBenchProductPiConfig
		}
		var err error
		cfgDir, err = allocOwnedBenchConfig(*out, ".pi-agent-config")
		if err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		ownedCfgDir = cfgDir
		if err := write(cfgDir, from); err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		if _, err := os.Stat(filepath.Join(from, bench.PiAuthFile)); err != nil {
			// Nothing to copy and nothing to link: the run stays alive and reports the authentication
			// failure itself, with the CLI's own message, instead of failing here for a wrong reason.
			fmt.Fprintf(os.Stderr, "bench config: no %s in %s; the run will report the authentication error itself\n", bench.PiAuthFile, from)
		}
	case cfgDir == "bench":
		// A throwaway configuration holding only the skill under test, so the run measures it
		// and not the operator's global instructions, memory protocol, or MCP servers.
		cfgDir = filepath.Join(*benchDir, ".agent-config")
		if err := bench.WriteBenchConfig(cfgDir, defaultConfigDir()); err != nil {
			fmt.Fprintln(os.Stderr, "bench config:", err)
			return 1
		}
		if abs, err := filepath.Abs(cfgDir); err == nil {
			cfgDir = abs
		}
	}
	if cfgDir != "" && skillFile != "" && *runner != bench.RunnerAgy {
		skillFile = filepath.Join(cfgDir, "skills", "test-strategy", "SKILL.md")
	}
	// What this repository has already been bitten by travels with the reading: the corpus says what the bench covers,
	// the memory says what the target pays for. A memory that cannot be read never stops a reading.
	var prior []bench.Prior
	if classes, err := findings.ClassMemory(""); err == nil {
		for _, c := range classes {
			prior = append(prior, bench.Prior{Name: c.Name, Count: c.Count})
		}
	}
	if *emptyBase && !*asChange {
		fmt.Fprintln(os.Stderr, "bench run: --empty-base shapes the change --as-change presents, so it needs --as-change")
		return 2
	}
	if *runner == bench.RunnerGentleReview && !*asChange {
		fmt.Fprintln(os.Stderr, "bench run: --runner gentle-review reviews a change, so it needs --as-change")
		return 2
	}
	if ctx.Err() != nil {
		return 1
	}
	binDir, unstage := selfDir()
	defer unstage()
	agg, code := bench.Run(bench.Options{
		Context:   ctx,
		CasesGlob: *cases, Model: *model, EscalateModel: *escalateModel, Rounds: *rounds, Sessions: *sessions, FixLoop: *fixLoop, AsChange: *asChange, EmptyBase: *emptyBase, RecordNudge: *recordNudge, PinFrom: *pinFrom, Runner: *runner, Runs: *runs, Prompt: *prompt, MaxTurns: *maxTurns,
		Families:     commaList(*families),
		Prior:        prior,
		Timeout:      *timeout,
		SuiteTimeout: *suiteTimeout, MaxCostUSD: *maxCost, Out: *out, BenchDir: *benchDir,
		SkillFile: skillFile,
		ConfigDir: cfgDir, BinDir: binDir, Workers: *workers, ConfigMode: configModeFor(*runner, *agentConfig),
		DryRun: *dryRun, Keep: *keep, Retries: *retries, RetryDelay: *retryDelay, Log: os.Stdout,
	})
	if len(agg.Cases) == 0 && !explicitOut {
		if ownedCfgDir != "" {
			_ = os.RemoveAll(ownedCfgDir)
		}
		_ = os.RemoveAll(*out)
	}
	// The results line is a promise about a file: a run that matched no case, or one whose record could not be
	// written, has no summary to point at, and the operator is sent to a path that does not exist.
	summaryPath := filepath.Join(*out, "summary.md")
	if _, err := os.Stat(summaryPath); err == nil {
		fmt.Printf("results: %s\n", summaryPath)
	}
	if ctx.Err() != nil && code == 0 {
		code = 1
	}
	return code
}

func runBenchScore(args []string) int {
	fs := flag.NewFlagSet("bench score", flag.ContinueOnError)
	caseDir := fs.String("case", "", "case directory holding KEY.json")
	ws := fs.String("workspace", "", "workspace to score")
	planFile := fs.String("plan", "", "plan file to score, such as the test-plan.md a run keeps beside result.json")
	adjFlag := fs.String("adjudication", "", "adjudication record to apply; named here or not at all, never discovered beside the plan (none is the same as omitting it)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if *caseDir == "" || (*ws == "") == (*planFile == "") {
		fmt.Fprintln(os.Stderr, "bench score needs --case and exactly one of --workspace or --plan")
		return 2
	}
	built, err := bench.MaterializeCase(*caseDir, bench.DefaultCaseCache())
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return 1
	}
	*caseDir = built
	key, err := bench.LoadKey(*caseDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return 1
	}
	adj, err := scoreAdjudication(*adjFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	var res bench.Result
	if *planFile != "" {
		res, err = bench.ScorePlanFileWithAdjudication(*planFile, key, adj)
	} else {
		res, err = bench.ScoreWorkspaceWithAdjudication(*ws, key, adj)
		if err == nil {
			res.Catch = bench.Discriminate(*caseDir, *ws, key, 10*time.Minute)
			res.Caught = res.Catch.Count()
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return 1
	}
	if err := enc.Encode(res); err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		return exitArtifact
	}
	return 0
}

// scoreAdjudication resolves the record a score applies. The record has authority over the score, so it is
// applied only when the caller names it here. It is deliberately never discovered beside the plan: the plan a
// workspace holds sits in the area the evaluated subject writes, and a record found there would let the subject
// rule on its own finding rows — closing them as out of scope, leaving the precision denominator, and reporting
// a run that invented findings as one with none. `bench rescore` reads the record of a run from that run's own
// directory, which the runner owns, and names it explicitly.
func scoreAdjudication(flagValue string) (*bench.Adjudication, error) {
	switch flagValue {
	case "", "none":
		return nil, nil
	default:
		loaded, err := bench.LoadAdjudication(flagValue)
		if err != nil {
			return nil, err
		}
		return &loaded, nil
	}
}

// adjudicateInput is one invocation of `bench adjudicate`, parsed and checked before any file is read.
type adjudicateInput struct {
	runDir   string
	planPath string
	row      int
	verdict  string
	defect   string
	by       string
	reason   string
	ts       string
	replace  bool
	show     bool
	pending  bool
	helped   bool // the invocation asked for help: the usage was the whole answer
}

// parseFlags parses a subcommand's flags. Asking for help is answered, not refused: the usage the flag
// package already printed is the whole reply, so -h and --help exit 0, while any other parse error is a
// usage error and exits 2. ok is false whenever the command must stop here.
func parseFlags(fs *flag.FlagSet, args []string) (code int, ok bool) {
	err := fs.Parse(args)
	switch {
	case err == nil:
		return 0, true
	case errors.Is(err, flag.ErrHelp):
		return 0, false
	}
	return 2, false
}

func runBenchAdjudicate(args []string) int {
	in, code := parseAdjudicate(args)
	if code != 0 || in.helped {
		return code
	}
	switch {
	case in.show:
		return adjudicateShow(in)
	case in.pending:
		return adjudicatePending(in)
	default:
		return adjudicateRecord(in)
	}
}

// parseAdjudicate keeps every refusal about the invocation's own values here: an unknown verdict or a
// missing actor is a usage error (exit 2), while a row the plan does not have is the data's refusal.
func parseAdjudicate(args []string) (adjudicateInput, int) {
	fs := flag.NewFlagSet("bench adjudicate", flag.ContinueOnError)
	var in adjudicateInput
	fs.StringVar(&in.runDir, "run", "", "results directory of one case run: it holds result.json and the kept test-plan.md")
	fs.StringVar(&in.planPath, "plan", "", "plan file to decide against (default: <run>/test-plan.md)")
	fs.IntVar(&in.row, "row", 0, "1-based Findings row to decide")
	fs.StringVar(&in.verdict, "verdict", "", "defect | false_positive | out_of_scope")
	fs.StringVar(&in.defect, "defect", "", "keyed defect id, required for verdict defect")
	fs.StringVar(&in.by, "by", "", "who decided")
	fs.StringVar(&in.reason, "reason", "", "why, in one line")
	fs.StringVar(&in.ts, "ts", "", "decision timestamp in RFC3339 (default: now, UTC)")
	fs.BoolVar(&in.replace, "replace", false, "displace the decision already standing for the row")
	fs.BoolVar(&in.show, "show", false, "print the record and the rows it decides")
	fs.BoolVar(&in.pending, "pending", false, "print the finding rows still undecided")
	if code, ok := parseFlags(fs, args); !ok {
		in.helped = code == 0
		return in, code
	}
	if in.runDir == "" {
		fmt.Fprintln(os.Stderr, "bench adjudicate: --run <dir> is required")
		return in, 2
	}
	if in.planPath == "" {
		in.planPath = filepath.Join(in.runDir, "test-plan.md")
	}
	if in.show || in.pending {
		if in.show && in.pending {
			fmt.Fprintln(os.Stderr, "bench adjudicate: --show and --pending are two different readings; pass one")
			return in, 2
		}
		return in, 0
	}
	return in, checkDecisionValues(in)
}

// checkDecisionValues refuses an invocation whose values the record would reject anyway, so the
// operator hears about it before anything is written.
func checkDecisionValues(in adjudicateInput) int {
	problems := []string{}
	switch in.verdict {
	case bench.VerdictDefect:
		if in.defect == "" {
			problems = append(problems, "--defect <id> is required for verdict defect")
		}
	case bench.VerdictFalsePositive, bench.VerdictOutOfScope:
		if in.defect != "" {
			problems = append(problems, "--defect belongs to verdict defect only")
		}
	default:
		problems = append(problems, fmt.Sprintf("--verdict %q is not defect, false_positive or out_of_scope", in.verdict))
	}
	if in.row < 1 {
		problems = append(problems, "--row <n> is required, 1-based")
	}
	if strings.TrimSpace(in.by) == "" {
		problems = append(problems, "--by <who> is required: a decision without an author is not auditable")
	}
	if strings.TrimSpace(in.reason) == "" {
		problems = append(problems, "--reason <why> is required")
	}
	if in.ts != "" {
		if _, err := time.Parse(time.RFC3339, in.ts); err != nil {
			problems = append(problems, "--ts must be RFC3339, such as 2026-09-17T12:00:00Z")
		}
	}
	if len(problems) > 0 {
		fmt.Fprintln(os.Stderr, "bench adjudicate: "+strings.Join(problems, "; "))
		return 2
	}
	return 0
}

// loadAdjudication reads the record of the run the invocation names. It is read from the run's own
// directory rather than from beside the plan: the plan can be named anywhere, including the workspace
// the evaluated subject wrote, while the run directory is the runner's. A missing file means nothing is
// decided yet; a malformed one is a refusal, because a record that cannot be read must not be replaced.
func loadAdjudication(in adjudicateInput) (*bench.Adjudication, error) {
	path := filepath.Join(in.runDir, bench.AdjudicationFile)
	record, err := bench.LoadAdjudication(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return &record, nil
}

// adjudicateRunInfo is the identity a decision is recorded under: the case and run the result.json
// names. It is read rather than inferred from the path, so a moved directory cannot relabel a record.
type adjudicateRunInfo struct {
	Case string `json:"case"`
	Run  int    `json:"run"`
}

func adjudicateRecord(in adjudicateInput) int {
	info, code := readAdjudicateRun(in)
	if code != 0 {
		return code
	}
	plan, err := os.ReadFile(in.planPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	fingerprint, err := bench.FindingRowFingerprint(string(plan), in.row)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	record, err := loadAdjudication(in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	if record == nil {
		record = &bench.Adjudication{Case: info.Case, Run: info.Run}
	}
	if record.Case != info.Case || record.Run != info.Run {
		fmt.Fprintf(os.Stderr, "adjudicate: the record decides case %q run %d, not case %q run %d\n", record.Case, record.Run, info.Case, info.Run)
		return 1
	}
	ts := in.ts
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}
	decision := bench.Decision{Row: in.row, RowFingerprint: fingerprint, Verdict: in.verdict, Defect: in.defect, By: in.by, TS: ts, Reason: in.reason}
	if err := record.Decide(decision, in.replace); err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	if err := record.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	if err := writeAdjudication(filepath.Join(in.runDir, bench.AdjudicationFile), *record); err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return exitArtifact
	}
	rows := bench.FindingRowsText(string(plan))
	fmt.Printf("row %d %s: %s\n%s\n", in.row, shortFingerprint(fingerprint), in.verdict, rows[in.row-1])
	return 0
}

func adjudicateShow(in adjudicateInput) int {
	record, err := loadAdjudication(in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	if record == nil {
		fmt.Println("no decisions recorded")
		return 0
	}
	fmt.Printf("case %s run %d\n", record.Case, record.Run)
	for _, d := range record.Decisions {
		fmt.Printf("row %d %s %s by %s at %s: %s\n", d.Row, shortFingerprint(d.RowFingerprint), d.Verdict, d.By, d.TS, d.Reason)
	}
	if len(record.Superseded) > 0 {
		fmt.Println("superseded:")
		for _, d := range record.Superseded {
			fmt.Printf("row %d %s %s by %s at %s: %s\n", d.Row, shortFingerprint(d.RowFingerprint), d.Verdict, d.By, d.TS, d.Reason)
		}
	}
	return 0
}

func adjudicatePending(in adjudicateInput) int {
	record, err := loadAdjudication(in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	decided := map[int]bool{}
	if record != nil {
		for _, d := range record.Decisions {
			decided[d.Row] = true
		}
	}
	plan, err := os.ReadFile(in.planPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	rows := bench.FindingRowsText(string(plan))
	pending := 0
	for i := range rows {
		row := i + 1
		if decided[row] {
			continue
		}
		pending++
		fingerprint, err := bench.FindingRowFingerprint(string(plan), row)
		if err != nil {
			fmt.Fprintln(os.Stderr, "adjudicate:", err)
			return 1
		}
		fmt.Printf("row %d %s %s\n", row, shortFingerprint(fingerprint), rows[i])
	}
	if pending == 0 {
		fmt.Println("no pending rows")
	}
	return 0
}

// readAdjudicateRun reads the case and run the directory's result.json names, and refuses a directory
// whose result cannot be read: deciding a run nobody can identify would produce a record the scorer
// refuses anyway.
func readAdjudicateRun(in adjudicateInput) (adjudicateRunInfo, int) {
	var info adjudicateRunInfo
	data, err := os.ReadFile(filepath.Join(in.runDir, "result.json"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return info, 1
	}
	if err := json.Unmarshal(data, &info); err != nil {
		fmt.Fprintf(os.Stderr, "adjudicate: result.json: %v\n", err)
		return info, 1
	}
	if info.Case == "" || info.Run < 1 {
		fmt.Fprintf(os.Stderr, "adjudicate: result.json names case %q run %d; a record needs both\n", info.Case, info.Run)
		return info, 1
	}
	return info, 0
}

// writeAdjudication writes the record so a reader sees either the whole file or the one before it: a
// half-written decision is an audit trail that lies.
func writeAdjudication(path string, record bench.Adjudication) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".adjudication-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func shortFingerprint(fingerprint string) string {
	if len(fingerprint) <= 12 {
		return fingerprint
	}
	return fingerprint[:12]
}

func runBenchVerifyOracle(args []string) int {
	fs := flag.NewFlagSet("bench verify-oracle", flag.ContinueOnError)
	run := fs.String("run", "", "finished reading directory (requires --keep)")
	runner := fs.String("runner", bench.RunnerPi, "verifier runner: pi, claude, codex, agy")
	model := fs.String("model", "", "verifier model; empty uses runner default")
	workers := fs.Int("concurrency", 1, "test files judged side by side")
	timeout := fs.Duration("timeout", 30*time.Minute, "verifier wall-clock cap per attempt")
	suiteTimeout := fs.Duration("suite-timeout", 10*time.Minute, "cap per suite run when a red test name is recovered from the reading")
	dry := fs.Bool("dry-run", false, "validate inputs without agents or writing artifacts")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 || !bench.KnownRunner(*runner) || *workers < 1 || *timeout <= 0 {
		fmt.Fprintln(os.Stderr, "verify-oracle: invalid arguments, runner, concurrency or timeout")
		return 2
	}
	report, err := bench.VerifyOracle(*run, bench.Options{Runner: *runner, Model: *model, Workers: *workers, Timeout: *timeout, SuiteTimeout: *suiteTimeout, Retries: 1, RetryDelay: 60 * time.Second, DryRun: *dry, Log: os.Stdout})
	if err != nil {
		fmt.Fprintln(os.Stderr, strings.ReplaceAll(err.Error(), "\n", " "))
		return 2
	}
	if !*dry {
		fmt.Print(report.Summary())
	}
	return 0
}

func runBenchRescore(args []string) int {
	fs := flag.NewFlagSet("bench rescore", flag.ContinueOnError)
	benchDir := fs.String("bench-dir", "bench", "benchmark directory holding cases/ and the history")
	suiteTimeout := fs.Duration("suite-timeout", 10*time.Minute, "cap per suite run")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "bench rescore needs one results directory")
		return 2
	}
	results := fs.Arg(0)
	lookup := func(name string) (string, error) {
		dir := filepath.Join(*benchDir, "cases", name)
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			dir = filepath.Join(*benchDir, "cases", bench.CaseID(name))
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return "", fmt.Errorf("no case directory %s", dir)
		}
		return bench.MaterializeCase(dir, bench.DefaultCaseCache())
	}
	agg, err := bench.Rescore(results, lookup, *suiteTimeout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rescore:", err)
		return 1
	}
	_ = bench.AppendHistory(*benchDir, bench.HistoryEntry{
		TS: agg.TS, Out: agg.Out, Model: agg.Model, Cases: len(agg.Cases), Defects: agg.Defects,
		Found: agg.Found, Recall: agg.Recall, Caught: agg.Caught, RecallCaught: agg.RecallCaught,
		FalsePositives: agg.FalsePositives, Failed: agg.Failed, Invalid: agg.Invalid, NoPlan: agg.NoPlan,
		Kind: bench.KindRescore, RunTS: agg.RunTS, SourceRun: results, SkillVersion: agg.SkillVersion,
		Corpus: agg.Corpus, Families: agg.Families, LightActivated: agg.LightActivated,
		MicroActivated: agg.MicroActivated, Runs: agg.Runs,
		Rounds: max(1, agg.Provenance.Rounds), Sessions: max(1, agg.Provenance.Sessions),
		Index: bench.HistoryIndex(agg),
	})
	fmt.Print(bench.Summary(agg))
	return 0
}

func runBenchCompare(args []string) int {
	var opts bench.CompareOptions
	var dirs []string
	for _, a := range args {
		if a == "--skill-versions" {
			opts.SkillVersions = true
			continue
		}
		dirs = append(dirs, a)
	}
	if len(dirs) != 2 {
		fmt.Fprintln(os.Stderr, "bench compare needs two result directories: [--skill-versions] <before> <after>")
		return 2
	}
	cmp, err := bench.CompareWith(dirs[0], dirs[1], opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "compare:", err)
		return 1
	}
	fmt.Print(cmp.Markdown())
	return 0
}

func runBenchHistory(args []string) int {
	fs := flag.NewFlagSet("bench history", flag.ContinueOnError)
	benchDir := fs.String("bench-dir", "bench", "benchmark directory")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	data, err := os.ReadFile(filepath.Join(*benchDir, "history.md"))
	if err != nil {
		fmt.Println("no benchmark history yet")
		return 0
	}
	fmt.Print(bench.RenderHistory(string(data)))
	return 0
}

// sandboxImageDefault is the smallest official Go image that satisfies this module's `go 1.26` directive. It
// is a default and not a decision: the image a row needs is the image its command needs, so --sandbox-image
// and the repository's sandboxImage declaration exist, and the default only spares the common case a flag.
// The default itself stays on the alpine image: changing it would move every existing sandbox pin at once.
const sandboxImageDefault = "golang:1.26-alpine"

// sandboxRunner returns a runner that observes one command inside a container. mount is how the container sees
// dir, and it is what decides how narrow the confinement is: with a read-only mount a write lands on the mount
// instead of the working tree, while a replay's writable mount is a copy this tool owns and never the tree the
// user is looking at. The network is gone in both. It is the only confinement this tool offers, and the command
// inside it is still arbitrary code.
//
// The invocation was measured rather than guessed, and three of its parts are load-bearing:
//   - `--tmpfs /tmp:exec`: Docker mounts a tmpfs noexec by default, and Go then dies with
//     `fork/exec ...: permission denied`, which reads like a repository permission bug rather than a sandbox one.
//   - a writable `GOCACHE`: the build cache is written on every run, and the image's own cache directory sits
//     behind --read-only. `GOTMPDIR` was measured unnecessary.
//   - `-v <dir>:/w:<mount>` with `-w /w`: the command needs the tree, and the tree is the thing that must not
//     change.
//   - `--quiet`: an image pulled on first use prints its progress into the same buffer as the command, so the
//     first run's output would differ from the second and every row would read as unstable.
//   - a writable user home: `--read-only` covers /root, so HOME and XDG_CACHE_HOME both point at the
//     tmpfs at /tmp and the two directories are created before the row's command runs. Without this a
//     row that writes a per-user cache (the plan lock) or a HOME config refuses in the sandbox and
//     only in it, and the operator had to set env by hand to admit it.
//
// `--read-only` and `--network none` do not change whether a command passes; they are exactly the isolation this
// mode claims, so they are asserted here rather than relied on to make anything work.
//
// Every observation also runs under sandboxDefaults: memory, cpu, pids, open files, shared memory, /tmp and
// a replay's workspace are bounded, the container confirms those bounds before the row's command starts, and
// output above the bound or a passed deadline stops the run and removes its container (sandbox_bounds.go).
func sandboxRunner(image, mount string) admit.Runner {
	return func(ctx context.Context, dir, command string) (string, error) {
		return runSandboxWithin(ctx, dir, image, mount, command, sandboxDefaults, sandboxContainerPaths, "docker")
	}
}

// sandboxArgs is docker's full argument vector for one observation, split out from the run above so the
// confinement and the environment are testable without a container: what the row's command sees inside
// the sandbox is a property of this vector alone. A dir that is not absolute is refused here, before
// docker starts, because the mount path is the tree the container is given.
func sandboxArgs(dir, image, mount, command string) ([]string, error) {
	return sandboxArgsWithin(dir, image, mount, command, sandboxDefaults, sandboxContainerPaths, sandboxContainerName())
}

// sandboxRefusal names why a sandboxed command produced no observation. Three of these are about the sandbox
// and not about the row, and they are told apart by the text Docker and the container emit, because neither
// reports a machine-readable code for them. That is a heuristic and it is declared as one: naming the common
// failures is worth more than a generic command-failed that sends the reader to the row, as long as what the
// reader is told is what was observed. One more needs no heuristic at all: a docker that never started arrives
// as an *exec.Error, and reading that as a failing command would send the reader to the row for a machine that
// has no container runtime.
//
// One failure has no signal at all and is not invented here: a command that needs a service on this machine
// fails inside the container with an empty stderr, which is indistinguishable from a test that simply failed.
func sandboxRefusal(image, output string, err error) error {
	// A sandbox that never started is about the sandbox, not about the row: exec reports a binary it could not
	// find or start as an *exec.Error, and a docker that ran and failed as an *exec.ExitError, so the two are
	// told apart by type rather than by reading a message.
	var start *exec.Error
	if errors.As(err, &start) {
		return evidence.Refusal{
			Reason: evidence.ReasonMisconfigured,
			Detail: fmt.Sprintf("the sandbox could not start: %v; every row is observed in a container in this mode, so check that docker is installed and on PATH", err),
		}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 125 {
		return evidence.Refusal{
			Reason: evidence.ReasonMisconfigured,
			Detail: fmt.Sprintf("the sandbox could not start a container: %v; docker run itself failed, so check that the daemon is reachable and that the image %q can be pulled (its own message is above)", err, image),
		}
	}
	switch {
	case strings.Contains(output, "Read-only file system"):
		return evidence.Refusal{
			Reason: evidence.ReasonSandboxReadOnly,
			Detail: "the command tried to write inside the working tree, which the sandbox mounts read-only; a row that writes is not admissible in this mode, and the write did not reach this machine",
		}
	case strings.Contains(output, "fork/exec") && strings.Contains(output, "permission denied"):
		return evidence.Refusal{
			Reason: evidence.ReasonMisconfigured,
			Detail: "the container could not execute the binary it built: this sandbox's own configuration mounts a tmpfs without exec, which is not a statement about the row",
		}
	case strings.Contains(output, "no such host"), strings.Contains(output, "bad address"),
		strings.Contains(output, "network is unreachable"), strings.Contains(output, "dial tcp"),
		strings.Contains(output, "connection refused"), strings.Contains(output, "Temporary failure in name resolution"):
		return evidence.Refusal{
			Reason: evidence.ReasonNoNetwork,
			Detail: "the command needed the network, which the sandbox removes; a row that reaches out or dials a service is not admissible in this mode",
		}
	}
	return err
}

// admitCommandProblem is evidence.CheckAdmitCommand under a name runPlan's --evidence flag does not shadow.
func admitCommandProblem(id, admit string) (reason, detail string) {
	return evidence.CheckAdmitCommand(id, admit)
}

// runBenchGate refuses to call a run good when it measured nothing, lost recall it used to have, or
// spent more than the operator allowed. Every floor is the operator's: the package only compares.
func runBenchGate(args []string) int {
	gate, results, err := parseGateArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench gate:", err)
		return 2
	}
	verdict, err := bench.Judge(results, gate)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench gate:", err)
		return 2
	}
	for _, reason := range verdict.Reasons {
		fmt.Println("bench gate:", reason)
	}
	if !verdict.Passed {
		return 1
	}
	fmt.Printf("bench gate: recall %.3f over %d defect(s), cost %.4f\n", verdict.Recall, verdict.Defects, verdict.CostUSD)
	return 0
}

// parseGateArgs reads the floors an operator set and the one run they judge. Every floor is optional
// except the run itself, because a gate with no threshold still refuses a run that measured nothing.
func parseGateArgs(args []string) (bench.Gate, string, error) {
	var gate bench.Gate
	var results string
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if flag == "--skill-versions" {
			gate.SkillVersions = true
			continue
		}
		if flag != "--baseline" && flag != "--min-recall" && flag != "--max-regression" && flag != "--max-cost-usd" {
			if results != "" {
				return gate, "", fmt.Errorf("takes one results directory, got %q and %q", results, flag)
			}
			results = flag
			continue
		}
		if i+1 >= len(args) {
			return gate, "", fmt.Errorf("%s needs a value", flag)
		}
		value := args[i+1]
		i++
		if flag == "--baseline" {
			gate.BaselineDir = value
			continue
		}
		number, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return gate, "", fmt.Errorf("%s needs a number, got %q", flag, value)
		}
		switch flag {
		case "--min-recall":
			gate.MinRecall = number
		case "--max-regression":
			gate.MaxRegression = number
		case "--max-cost-usd":
			gate.MaxCostUSD = number
		}
	}
	if results == "" {
		return gate, "", errors.New("needs a results directory: [--baseline <dir>] [--min-recall <f>] [--max-regression <f>] [--max-cost-usd <f>] [--skill-versions] <results>")
	}
	return gate, results, nil
}

// unrecordedReportCitations reads the report (a file, or - for stdin) and the plan, and names every production
// path:line the report cites that no Findings row records.
func unrecordedReportCitations(planPath, reportPath string) ([]string, error) {
	var data []byte
	var err error
	if reportPath == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(reportPath)
	}
	if err != nil {
		return nil, fmt.Errorf("read report: %w", err)
	}
	planText, err := os.ReadFile(planPath)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range plan.UnrecordedCitations(string(planText), string(data)) {
		out = append(out, fmt.Sprintf("report cites %s:%d, which no Findings row records: add it with tsp plan add-finding or drop it from the report", c.Path, c.First))
	}
	return out, nil
}

// pinProblems runs the test each settled Findings row names as its witness and refuses the row whose test passes:
// a pinning test that passes on the defective code is a check of nothing, and a row that claims one claims more
// than it has (#385). A witness that cannot be run is named rather than counted as red.
func pinProblems(planPath string) []string {
	data, err := os.ReadFile(planPath)
	if err != nil {
		return []string{"read the plan: " + err.Error()}
	}
	header, rows := plan.Table(string(data), "Findings")
	testCol, statusCol := findingsColumn(header, "pinning test"), findingsColumn(header, "status")
	if testCol < 0 || statusCol < 0 {
		return nil
	}
	root := witnessRoot(planPath)
	var problems []string
	for _, r := range rows {
		if len(r) <= testCol || len(r) <= statusCol {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(r[statusCol]))
		if status != "confirmed" && status != "fixed" {
			continue
		}
		cell := strings.Trim(strings.TrimSpace(r[testCol]), "`")
		if cell == "" || cell == "-" || cell == "—" {
			continue
		}
		id := ""
		if len(r) > 0 {
			id = strings.Trim(strings.TrimSpace(r[0]), "`")
		}
		argv, err := witnessCommand(root, cell)
		if err != nil {
			problems = append(problems, fmt.Sprintf("finding %s names the witness %s, which cannot be run: %v", id, cell, err))
			continue
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		unrunnable := strings.Contains(string(out), "build failed") || strings.Contains(string(out), "cannot find package") || strings.Contains(string(out), "no such file")
		switch {
		case unrunnable:
			problems = append(problems, fmt.Sprintf("finding %s names the witness %s, which cannot be run: %s", id, cell, firstLine(string(out))))
		case status == "confirmed" && err == nil:
			// A confirmed defect is still on this code, so its witness has to fail: one that passes pins nothing.
			// The row stays refused either way, and the remedy is the one writer that may move its verdict: a
			// repaired defect is settled to fixed, a status the vocabulary carries, unlike the "unconfirmed"
			// this message used to name (#509).
			problems = append(problems, fmt.Sprintf("finding %s claims %s as its witness, but it passes on this code, so it pins nothing: if the defect was repaired, settle the row with `tsp plan settle --id %s --status fixed`; otherwise make the test fail for the reason the finding names", id, cell, id))
		case status == "fixed" && err != nil:
			// A fixed defect is gone, so its witness has to pass: one that fails says the repair did not hold.
			problems = append(problems, fmt.Sprintf("finding %s is fixed, but its witness %s fails on this code: the repair did not hold, or the row names the wrong test", id, cell))
		}
	}
	return problems
}

// findingsColumn finds a Findings column by its header, so a row can be read without depending on its position.
func findingsColumn(header []string, name string) int {
	for i, h := range header {
		lower := strings.ToLower(strings.TrimSpace(h))
		if lower == name || strings.HasPrefix(lower, name+" ") || strings.HasPrefix(lower, name+" (") {
			return i
		}
	}
	return -1
}

// witnessCommand is the argument vector that runs one witness named as "<test file> :: <test name>". The test name
// travels as one argument, never through a shell.
// witnessRoot is where a row's repository-relative witness runs from. Every row in this repository
// names its witness from the repository root, so the plan's own directory is the wrong place to look:
// resolving there reports every row unrunnable and the check can never run one. A relative plan path
// is relative to the directory the command runs in; an absolute one is anchored at its git root.
func witnessRoot(planPath string) string {
	if !filepath.IsAbs(planPath) {
		return "."
	}
	dir := filepath.Dir(planPath)
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output(); err == nil {
		if root := strings.TrimSpace(string(out)); root != "" {
			return root
		}
	}
	return dir
}

func witnessCommand(root, cell string) ([]string, error) {
	parts := strings.Split(cell, "::")
	if len(parts) != 2 {
		return nil, fmt.Errorf("a witness is written as <test file> :: <test name>")
	}
	path := strings.Trim(strings.TrimSpace(parts[0]), "`")
	name := strings.Trim(strings.TrimSpace(parts[1]), "`")
	if _, err := os.Stat(filepath.Join(root, path)); err != nil {
		return nil, fmt.Errorf("no such file")
	}
	switch filepath.Ext(path) {
	case ".go":
		return []string{"go", "test", "-count=1", "-timeout", "120s", "-run", "^" + regexp.QuoteMeta(name) + "$", "./" + filepath.ToSlash(filepath.Dir(path))}, nil
	case ".py":
		return []string{"python3", "-m", "pytest", "-q", path + "::" + name}, nil
	case ".js", ".mjs", ".cjs", ".ts":
		return []string{"node", "--test", "--test-name-pattern", name, path}, nil
	}
	return nil, fmt.Errorf("no known runner for %s", filepath.Ext(path))
}

func replayFindings(path string, timeout time.Duration) (problems, unproven []string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return []string{"read the plan: " + err.Error()}, nil
	}
	header, rows := plan.Table(string(data), "Findings")
	reproCol, statusCol := findingsColumn(header, "reproduction"), findingsColumn(header, "status")
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		id := strings.Trim(strings.TrimSpace(row[0]), "`")
		command := ""
		if reproCol >= 0 && reproCol < len(row) {
			command = strings.TrimSpace(strings.Trim(strings.TrimSpace(row[reproCol]), "`"))
		}
		if command == "" || command == "-" || command == "—" {
			if statusCol >= 0 && statusCol < len(row) {
				switch strings.ToLower(strings.TrimSpace(row[statusCol])) {
				case "confirmed", "fixed", "gap-closed":
					unproven = append(unproven, fmt.Sprintf("finding %s has no reproduction, so its claim is unproven", id))
				}
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the command is the reproduction the plan row itself claims; it is read from the plan, never from a request
		cmd := exec.CommandContext(ctx, "sh", "-c", command)
		// A reproduction is written the way a row is: from the repository root, not from the plan's own
		// directory, which is where a relative command would not find what it names.
		cmd.Dir = witnessRoot(path)
		// The reproduction runs what a row claims, so its deadline ends the whole group it started: a descendant
		// holding the output open would otherwise outlive the check.
		processGroup(cmd)
		err := cmd.Run()
		timedOut := ctx.Err() != nil
		cancel()
		switch {
		case timedOut:
			problems = append(problems, fmt.Sprintf("finding %s reproduction timed out: %s", id, command))
		case err == nil:
			problems = append(problems, fmt.Sprintf("finding %s reproduction passes, so its claim is not demonstrated: %s", id, command))
		default:
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() == 127 {
				problems = append(problems, fmt.Sprintf("finding %s reproduction could not start %q: %v", id, command, err))
			}
		}
	}
	return
}

// causalityProblems reads every row that claims its defect came with the change and refuses the one whose file the
// change does not touch: a defect on an untouched file was already there, and calling it introduced blocks a merge
// for something this change did not do (#402).
func causalityProblems(planPath, base string) []string {
	data, err := os.ReadFile(planPath)
	if err != nil {
		return []string{"read the plan: " + err.Error()}
	}
	header, rows := plan.Table(string(data), "Findings")
	causalityCol, findCol := findingsColumn(header, "causality"), findingsColumn(header, "finding")
	if causalityCol < 0 || findCol < 0 {
		return nil
	}
	root := filepath.Dir(planPath)
	out, err := exec.Command("git", "-C", root, "diff", "--name-only", base+"...HEAD").Output()
	if err != nil {
		return []string{fmt.Sprintf("--base %s: the change could not be read: %v", base, err)}
	}
	touched := string(out)
	var problems []string
	for _, r := range rows {
		if len(r) <= causalityCol || len(r) <= findCol {
			continue
		}
		if !strings.EqualFold(strings.Trim(strings.TrimSpace(r[causalityCol]), "`"), "introduced") {
			continue
		}
		id := strings.Trim(strings.TrimSpace(r[0]), "`")
		cites := citation.Extract(r[findCol])
		if len(cites) == 0 {
			continue
		}
		file := cites[0].Path
		found := false
		for _, line := range strings.Split(touched, "\n") {
			if citation.SamePath(strings.TrimSpace(line), file) {
				found = true
				break
			}
		}
		if !found {
			problems = append(problems, fmt.Sprintf("finding %s says introduced, but %s is not touched by the change against %s: a defect on an untouched file was already there", id, file, base))
		}
	}
	return problems
}

// resolveBenchOutDir returns a unique results directory for a bench run. When
// explicitOut is empty, it atomically claims <benchDir>/results/<stamp> (or
// <stamp>-N on collision). When explicitOut is given, it refuses any
// non-empty directory so an existing run is never overwritten or shared.
func resolveBenchOutDir(benchDir, explicitOut string, now time.Time) (string, error) {
	if explicitOut != "" {
		entries, err := os.ReadDir(explicitOut)
		if err != nil {
			if os.IsNotExist(err) {
				return explicitOut, nil
			}
			return "", fmt.Errorf("read results directory %q: %w", explicitOut, err)
		}
		if len(entries) > 0 {
			return "", fmt.Errorf("results directory %q is not empty; refusing to overwrite or share an existing run", explicitOut)
		}
		return explicitOut, nil
	}

	resultsRoot := filepath.Join(benchDir, "results")
	if err := os.MkdirAll(resultsRoot, 0o755); err != nil {
		return "", fmt.Errorf("create results root %q: %w", resultsRoot, err)
	}
	base := bench.Stamp(now)
	for i := 0; ; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		candidate := filepath.Join(resultsRoot, name)
		err := os.Mkdir(candidate, 0o755)
		if err == nil {
			return candidate, nil
		}
		if !os.IsExist(err) {
			return "", fmt.Errorf("create results directory %q: %w", candidate, err)
		}
	}
}
