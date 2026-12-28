// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"errors"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/buildinfo"
	"github.com/alesierraalta/tsp/internal/feedback"
	"github.com/alesierraalta/tsp/internal/telemetry"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
           Findings or Evidence ledger row from flags, import garak reports, and admit every Evidence row
           (init | check | gaps | upgrade | add-finding | add-evidence | admit | import-garak)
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
           (coverage [--cwd <dir>] [--base <ref>] [--json]: whether the last recorded round covers
            the committed production diff at HEAD against its base — covered, not_covered, unknown or
            nothing_to_cover; exit 0, 1, 2, 3; 4 when the --json document could not be written;
            uncommitted production changes are reported separately in uncommitted_files)
           (push-guard -- <git-args...>: decide whether a git invocation may proceed based on
            coverage and the repository gate; exit 0 allow, 1 block, 2 internal error)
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

  ci       read the last successful runs of a GitHub Actions workflow and say why it is slow: when it became
           slower and which job did, the job that decides the wait, a step that stalls at times, commits
           run twice and, from the logs of that job, a slow test or a cache that saves nothing. It reads through gh and changes nothing. Exit 0 read, 2 it could not be read,
           4 when the --json document could not be written
           (--workflow <file>, --runs <n>, --cwd, --json).
           compare: say whether the runs after a change are faster than those before it. Every attempt of
           each run counts, and each side needs 4. Exit 0 faster or slower, 1 it cannot be told, 2 it could
           not be read, 4 when the --json document could not be written
           (--before <runs>, --after <runs>: run numbers or branches separated by commas; --workflow, --cwd, --json).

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
           compare reports a Metrics table first: every declared metric with its unit, direction,
           before/after values, difference, a 95% paired case-clustered bootstrap interval and a
           Bonferroni-adjusted interval at level 1 - 0.05/m (m = metrics with an interval), because
           a case is the unit: repetitions of one case do not narrow it. Rates and ratios are
           sum over sum; non-ratio metrics are the mean per recorded run. A verdict of better,
           worse or changed requires the adjusted interval to exclude zero; when only the 95%
           interval does, the verdict is "unclear". The comparison also prints a per-family
           caught table, the 10 most-moved cases, and per-file skill reads.)
bench staged [--before-config bench|none|product|<dir>] [--after-config bench|none|product|<dir>]
             [--cases <glob>] [--runner pi|claude|codex|agy] [--model <m>] [--runs N]
             [--max-cost-usd N] [--out <dir>] [--bench-dir <dir>] [--dry-run] [--keep]
             [--concurrency N] [--durations <reading>] [--resume <dir>]
             (compares two configurations on the full corpus in stages: stage 1 runs one run per
              case in both arms and applies the first look at 99%; if it decides, no second-stage
              agent starts; only an undecided first look runs the remaining repetitions;
              both arms interleave through one worker pool; --max-cost-usd is a ceiling for
              both arms together; each arm is a normal reading in <dir>/before and <dir>/after;
              --replay <before> <after> applies the same rule to two finished readings)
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
plan import-garak --report <report.jsonl> [--hitlog <hitlog.jsonl>] [--write] [--json] [--path <path>]
           (reads garak 0.18.x report.jsonl and optional hitlog.jsonl without executing garak;
            produces one observed Evidence row citing the report digest and one Security coverage row
            of kind "attack class" per probe. Probes with fails > 0, any hitlog line, or 0 evaluated
            stay blocked (owed in plan gaps); clean probes are covered with "not found by these probes".
            Dry run by default; --write updates the plan atomically under the plan lock after plan check.
            Exit 0 on success, 1 on malformed/unsupported input or plan refusal, 2 on usage error,
            4 when --json output could not be written)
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
	{"ci", runCI},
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

// shellQuote renders s as one POSIX shell word, so a printed command still works when a path holds spaces.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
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

// gitOutput runs git in dir: the CLI side of the same question the stop gate asks through
// gate.Deps.Git, so the base package answers both with one implementation.
func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}

// waitDelayAfterKill is how long the output pipes may stay open once the shell is gone: the gap between the
// kill and the copy of its output finishing, so a row that hits its bound is still reported as one.
const waitDelayAfterKill = 2 * time.Second
