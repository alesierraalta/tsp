# Importing NVIDIA garak Reports (`tsp plan import-garak`)

`tsp plan import-garak` reads NVIDIA `garak` `report.jsonl` (and optional `hitlog.jsonl`) files and turns them into `## Security coverage` rows of kind `attack class` plus one observed `## Evidence ledger` row citing the report file and its SHA-256 digest.

`tsp` never executes `garak`, requires no Python installation, and adds no external module dependency.

## Usage

```bash
# Dry run (default): prints proposed rows and leaves the plan untouched
tsp plan import-garak --report garak.report.jsonl [--hitlog garak.hitlog.jsonl] [--path <plan>]

# Machine-readable JSON output (dry run or --write)
tsp plan import-garak --report garak.report.jsonl [--hitlog garak.hitlog.jsonl] --json

# Write rows into the plan atomically under the plan lock
tsp plan import-garak --report garak.report.jsonl [--hitlog garak.hitlog.jsonl] --write [--path <plan>]

# Inspect owed attack classes afterward
tsp plan gaps [--path <plan>]
```

## Supported garak Version Range

`internal/garak` declares the supported schema family as `0.18.x` (`SupportedMajor = 0`, `SupportedMinor = 18`, `SupportedVersionRange = "0.18.x"`). Any `0.18.<patch>` release (including PEP 440 pre/post/dev/local suffixes and an optional leading `v`) is accepted; any other version is rejected fail-closed.

## Row Semantics

- **One row per probe**: multiple `"eval"` lines for the same probe (e.g. across multiple detectors) are aggregated into one `Security coverage` row of kind `attack class`, with `Source` pointing to `<report>:<first-eval-line>`.
- **Owed probes (`blocked`)**: any probe with `fails > 0`, any matching line in `--hitlog`, or `total_evaluated == 0` stays `blocked` (never `covered`). Its `Reason` names `<fails>/<total> fails` and the hit count, and `tsp plan gaps` reports it as incomplete security coverage (exit 1).
- **Clean probes (`covered`)**: a probe with `fails == 0`, `0` hitlog entries, and `total_evaluated > 0` is marked `covered` only by citing the observed `Evidence ledger` row (`observado`) recorded for that report and its SHA-256 digest. Its `Reason` records that a pass means `"not found by these probes"`, never proof of safety.
- **Untrusted input sanitisation**: all text originating from garak files (`probe`, `run`, `garak_version`, paths) is sanitised through `plan.Quote` (the same sanitiser `plan gaps` uses) so newlines, pipes, backticks, ANSI sequences, and instruction-shaped payloads cannot corrupt Markdown tables or inject instructions.

## Re-importing the Same Report

A report a plan already imported is refused, on `--write` and on a dry run alike:

```text
plan import-garak: garak.report.jsonl (sha256:<digest>) was already imported as E1; nothing written
```

- **Detection**: the report's SHA-256 digest is already cited by an `## Evidence ledger` row `import-garak` wrote — the importer's `Reproduction` cell (`tsp plan import-garak …`) marks the row as its own, and the digest is cited in `Inputs` and `Observed`. A hand-written ledger row citing the same report is not an import, so it does not block a fresh one.
- **Both modes refuse identically**: a dry run prints the same exact error and exit `1`; on `--write` the check runs under the same plan lock as the write itself, so two concurrent imports of one report cannot both land. Every refusal leaves the plan byte-for-byte unchanged.
- **A different report imports normally**: a different file has a different digest, so it imports with fresh `E<n>` and `C<n>` ids, even when it probes the same attack classes.
- **Re-running with a different `--hitlog` is still a re-import**: the report's digest is the key, not the hitlog's.

## Validation and Write Protection

Validation fails closed before touching the plan file:

- Missing `--report` flag, unknown flag, or `--hitlog`/`--write` used on another `plan` subcommand: exit `2`.
- Missing report/hitlog file, unreadable or non-object JSON line, missing `"entry_type"`, missing `"init"` entry, unsupported `garak_version`, missing `"eval"` entries, negative or inconsistent counts, or a hitlog probe absent from the report: exit `1` with an exact error naming the file and 1-based line number, leaving the plan file byte-for-byte unchanged.
- `--json` output write failure: exit `4`.

With `--write`, `tsp plan import-garak`:
1. Parses and validates the garak files completely before opening the plan.
2. Refuses to write to a git-ignored plan (`refuseIgnoredPlanWrite`).
3. Refuses a report the plan already imported: the check (`plan.GarakReportImported`) runs under the same plan lock as the write and names the report path and the Evidence id that already cites the report's digest.
4. Acquires the per-plan advisory lock (`plan.LockPlanWithin`), allocates the next free `E<n>` and `C<n>` IDs under the lock, appends the Evidence row and all Security coverage rows in one transaction, validates the entire candidate document with `plan.CheckDocument`, and replaces the plan atomically via temp file + `os.Rename` (`writePlan`), preserving file permissions. If any check fails, the plan file stays byte-for-byte unchanged.
