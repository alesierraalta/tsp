# Compatibility contract

What a script, a host integration and a later release may depend on, and what changing it costs.
This is the public boundary of tsp; everything in [internal/](../internal) is on the other side of it.
The promises below start at 1.0.0. Releases before it promised nothing here, so a 0.x surface that
this page does not name is not a contract, even when it has worked for a long time.

## Who is on the other side

| Party | Reads from tsp | Where it lives |
| --- | --- | --- |
| Host hooks and extensions (Claude Stop, Gemini AfterAgent, Codex Stop, OpenCode, Antigravity, Pi) | `tsp gate` on stdin, `check --json`, `redcheck --json`, `findings next --json`, `status --json`, `doctor --json`, and the exit code of each | `assets/hosts/` |
| CI and operator scripts | command names, flags, exit codes, `--json` documents | any repository |
| The operator | `.tsp.json`, `.tsp-arch.json`, `.tsp-contracts.json`, `.no-testing-gate`, environment variables, the state root | the worktree and the config directory |
| A later release | `state.json`, `telemetry/events.jsonl`, the plan Markdown, `.tsp-waiver.json`, `.tsp-verify.json` | the state root and the worktree |

The method behind this page is `contract-compat-testing`: name the boundary, run the real consumer,
and only then claim the surface is safe. The probes under [Verifying this contract](#verifying-this-contract)
are the ones a change to a listed surface must keep passing.

## What a version promises

Releases are git tags `v<major>.<minor>.<patch>`, published through the Go module proxy and the
install script. The class comes from the public compatibility of the change, never from commit
prefixes and never from diff size.

- **No release**: a change that ships nothing — tests, `docs/`, `odd/`, `.claude/`, CI — is not a
  release at all.
- **Patch** (1.0.x): a compatible fix. No stable surface listed here changes: no new command, flag,
  JSON field, declaration key or instruction, and the same output for the same input. The one
  exception is a security or data-loss defect in a surface, withdrawn as described under
  [Deprecation](#deprecation).
- **Minor** (1.x.0): a new public capability. A command, flag, JSON field, declaration key, accepted
  value, embedded skill, or instructions that add behaviour may appear; nothing listed here is
  removed or changed in meaning.
- **Major** (x.0.0): a breaking change. A removed or renamed command, flag, JSON field, declaration
  key or path, module path or skill name; a changed default that changes output; or instructions
  rewritten so a run stops producing what it produced. Everything removed here was deprecated first,
  on the schedule below.

That mapping is this project's convention, not a SemVer mandate: on the 0.x line a new capability and a
breaking change took the same bump, the next `0.(Y+1).0`.
1.0.0 is cut only when both halves of its gate hold — this page publishing the stable contract, and
the upgrade from the last 0.x stable release (`0.9.15`) verified on a staged install, where the new
binary's `tsp sync` and `tsp doctor` run over a config a 0.9.15 binary wrote.

## Stable surfaces

The module path `github.com/alesierraalta/tsp/cmd/tsp` is public, because `go install` names it, and
renaming it is breaking. There is no importable library API beside it: every other package lives under
`internal/`, which the compiler bars another module from importing.

### Commands and flags

The 31 dispatched names are the contract:

`probe` `gate` `bind` `setup` `sync` `uninstall` `restore` `repair` `doctor` `bench` `pin` `plan`
`check` `redcheck` `verify` `rehearse` `mutate` `replay` `matrix` `impact` `calibrate` `scan`
`findings` `status` `killmatrix` `update` `feature` `tui` `feedback` `telemetry` `version`

Within a major version these hold:

- A dispatched name stays dispatched, and the subcommands and flags its usage text documents stay
  accepted with the same meaning. Adding a name, subcommand or flag is a minor change.
- An invocation with no command, or with a name that is not in the table, prints the usage text on
  stderr and exits 2. `tsp help` is not a command and does the same.
- `--help` on a command that documents it prints that command's usage on stderr and exits 0.
- Arguments a command documents as positional keep their position and meaning.
- Nothing here promises that an undocumented flag is rejected, or that an undocumented flag keeps
  working: only what the usage text documents is stable.

### Exit codes

The exit code is the machine contract; the text is not. Codes a command's own usage text documents
are stable for that command:

| Code | Meaning | Named by |
| --- | --- | --- |
| 0 | clean, or done | every command |
| 1 | something was found and is owed: debt, findings, survivors, a broken combination, unchecked dependants, an unrequested difference, a failed environment, a refused row | `check`, `redcheck`, `probe`, `verify`, `rehearse`, `mutate`, `replay`, `matrix`, `impact`, `scan`, `killmatrix`, `findings record`, `plan add-finding`, `plan add-evidence`, `plan admit`, `doctor` |
| 2 | usage error, or nothing could be judged or measured | dispatch, and the commands above for their unjudgeable arm |
| 3 | the human decides: `stop`, or a commit is required first | `findings next` (stop), `findings record` (commit required), `killmatrix` (the matrix did not finish) |
| 4 | the run finished but its record could not be written | `bench run` only |

`tsp gate` always exits 0: a hook that failed a host's turn would be worse than a missed audit.

A command that documents no exit code returns 0 for success and a non-zero code for failure, but the
specific failure code is not a promise unless the table above names it. `plan count`, for example,
answers 1 for an unreadable declaration while `check` answers 2 for the same file. Scripts must branch
on the codes the table names and treat any other non-zero as failure.

### JSON documents

`--json` exists only where a command's usage text documents it, plus `doctor`, which the README
documents:

| Command | Document | Top-level keys |
| --- | --- | --- |
| `check --json` | one object | `decision`, `debt`, `reason`, `exit`, and `open_findings`, `unjudgeable`, `detail` when they apply |
| `redcheck --json` | one object | `test_files`, `red`, `pins_nothing`, `new_code`, `uncollected`, `exit`; `error` and `exit` on failure |
| `findings next --json` | one object | `next`, `round`, `max_rounds`, `reason`, `review`, `items`, `scope`, `rounds`, `message`, `notes`, `tree`, `lines`, `classes` |
| `plan count --json` | one object | `findings`, `evidence` |
| `status --json` | one object | `stateRoot`, `stateExists`, `installedVersion`, `availableVersion`, `features` |
| `doctor --json` | one object | `config_dir`, `mode`, `skills`, `hook_wired`, `hook_kind`, `hook_probed`, `capabilities`, `problems`, `healthy`, plus `hook_command`, `wired_binary`, `path_binary`, `binaries_differ`, `hosts`, `languages` when reported |
| `telemetry stats --json` | one object | `path`, `valid_lines`, `malformed_lines`, `groups` |
| `probe env --json` | one array | one object per row: `name`, `read_at`, `siblings`, `delivered_by` |
| `probe arch`, `probe quality`, `probe surface`, `impact`, `matrix`, `scan`, `replay`, `verify`, `rehearse`, `mutate`, `killmatrix --json` | one document | the shape that command's usage text and its own report describe |

`--json` output is one JSON document on stdout with nothing else on stdout; diagnostics go to stderr.
`mutate --json` and `killmatrix --json` take a path and write the document there instead, which is the
same document at the same shape.

### Additive JSON

Within a major version a JSON document may only grow:

- **Adding** a key is additive, whether at the top level or inside a row. Consumers must ignore keys
  they do not know.
- **Removing** a key, renaming it, changing its type, or changing the meaning of a value already
  present is breaking. So is removing a value from a closed set, or adding one to a set a consumer
  branches on; a set that may grow is documented as open on the command that prints it.
- A field that was optional may be **absent**. An empty list or an empty string is reported as the
  empty value, and `omitempty` fields disappear rather than becoming `null`. A consumer must read an
  absent optional key the same way it reads the empty value.
- `exit`, where a document carries it, always equals the process exit code of that run.
- The order of keys in an object, the order of rows in an array where the usage text does not fix it,
  and whitespace are never a contract.

### The repository declaration

`.tsp.json` at the worktree root is the canonical declaration, and one reader serves every command
that consults it. The loader fails closed: a key it does not know, a duplicated key, a non-object, or
a value the declaring command cannot use is an error naming the file, never a silent default.

| Key | Type | Read and validated by |
| --- | --- | --- |
| `planPath` | string, repo-relative | the plan commands, when `--path` is omitted |
| `run` | lowercase slug `[a-z0-9][a-z0-9-]{1,63}` | `plan gaps` |
| `sandboxImage` | one image reference, no whitespace | `plan admit --sandbox` |
| `gate` | `ask`, `always` or `never` | `check` and the gate, to decide who decides |
| `environments` | object: name to `path:<bin dir>` or `docker:<image>` | `matrix`, as the environments to run |
| `recording` | string, repo-relative path | `replay`, as its recorded inputs |

Each command accepts all six keys and judges the value of the ones it uses; the others pass through
untouched. A seventh key is refused by the reader, so a typo fails closed instead of reading as
"nothing declared".

Additive rule for the declaration: a new optional key is a minor change; a new required key, a removed
key, or a narrowed value set is breaking. The file names are part of the contract:

- `.tpp.json` and `.rdd-plus.json` are read-only legacy names, tried after `.tsp.json`.
- Two or more declaration files present at the root are refused, even when their contents match.
- tsp never renames, deletes, merges or rewrites a declaration file.

Other files at the worktree root are declarations too, each read by one command:

| File | Read by |
| --- | --- |
| `.no-testing-gate` | the gate and `check`: this repository does not owe the discipline (presence only, content ignored) |
| `.tsp-arch.json` | `probe arch`: allowed layers, imports and the edges it refuses; a closed shape, an unknown key is refused |
| `.tsp-contracts.json` | `plan check --base`: published paths that owe a `Consumers:` line; also closed |

### Environment variables

| Variable | Precedence and meaning |
| --- | --- |
| `TSP_HOME` | the state root, before `TPP_HOME`, before `RDD_PLUS_HOME`; default `<XDG config>/tsp` |
| `TSP_UPDATE_BASE_URL` | the update check's base URL, before `TPP_UPDATE_BASE_URL`, before `RDD_PLUS_UPDATE_BASE_URL` |
| `TSP_GENTLE_OBSERVATION` | set only by a verified Gentle session; makes an undeclared gate `required` |

Names beginning `TSP_BENCH_`, `TSP_RELEASE_`, `TSP_VERIFY_`, and the handshake the shipped Pi extension
sets (`TSP_RUN_ID`, `TSP_PROMPT`, `TSP_BIN`, `TSP_NO_SETUP`, `TSP_KILL_MATRIX`) belong to the release
tooling, the bench and the extension that ships with the same binary. They are not a public surface;
the extension and the CLI are one unit and move together.

### Embedded skills

`tsp sync` installs the skills embedded in the binary, so they ship with it. A skill's name, folder and
component ID are what a host resolves: an old name keeps resolving while its alias exists, and dropping
the alias is breaking. What a skill instructs is classified like any other surface — a clarification
that keeps behaviour is a fix, added instructions are a capability, and a rewrite that changes what a
run produces is breaking. The prose is not machine-parsed, so its exact words are not a contract; its
effect on a run is.

### Integrations and legacy aliases

Each alias keeps working with the new name winning when both are present. No alias is deprecated in
1.0.0; one that is later follows the same schedule as any other surface.

| Old name | Current name | What still happens |
| --- | --- | --- |
| `rdd-plus`, `tpp` binaries | `tsp` | `rdd-plus update` reaches the 0.3.20 bridge, `tpp update` the 0.5.1 bridge, and each installs `tsp` |
| Stop hook command `"<dir>/rdd-plus" gate` or `"<dir>/tpp" gate` | `"<dir>/tsp" gate` | `tsp sync` rewrites it with no duplicate entry; `tsp uninstall` removes it |
| `~/.config/tpp`, `~/.config/rdd-plus` state roots | `~/.config/tsp` | moved once as a whole tree, both old paths kept as symlink aliases; an existing `tsp` root wins, divergent legacy roots are refused, a failed move leaves the old root in use |
| `/tpp` in Pi | `/tsp` | the extension registers both names with one dispatch |
| Pi component `tpp` at `~/.pi/agent/extensions/tpp/index.ts` | unchanged, historical | `tsp sync --hosts pi` manages that path; the name is kept, not corrected away |
| `.tpp.json`, `.rdd-plus.json` | `.tsp.json` | read-only legacy names; two declarations at the root are refused |
| `TPP_HOME`, `RDD_PLUS_HOME` | `TSP_HOME` | fallbacks while the newer name is unset |
| `TPP_UPDATE_BASE_URL`, `RDD_PLUS_UPDATE_BASE_URL` | `TSP_UPDATE_BASE_URL` | fallbacks while the newer name is unset |

Hosts `sync` and `setup` accept: `claude`, `opencode`, `gemini`, `antigravity`, `codex`. `pi` is
accepted by `sync` only, because the Pi extension is opt-in; `setup --hosts pi` is a usage error. The
OpenCode snippet and Pi's settings hook are copies, not managed files, so an alias change there is a
re-copy the release notes must call out.

### Durable payloads

A payload written by one release and read by another moves under the same rules.

| Payload | Versioned how | Migration |
| --- | --- | --- |
| `<state root>/state.json` | `schemaVersion`, currently 1; a reader refuses a version it does not know | none needed inside 1.x; a later schema ships a reader that answers the old version or refuses it loudly |
| `<state root>/telemetry/events.jsonl` | `schema`, currently 1 per line, documented in [docs/telemetry.md](telemetry.md) | an unknown schema line is counted as malformed and reported, never dropped silently |
| the plan Markdown (`docs/testing/test-plan.md` by default) | its structure is a contract | `tsp plan upgrade` rewrites an older plan, and `plan check` names the row that does not hold |
| `.tsp-waiver.json` | unversioned object: `fingerprint`, `files`, `reason`, `recorded` | a reader ignores a key it does not know; a waiver covers only exactly the files it names, otherwise it is inert |
| `.tsp-verify.json` | unversioned object, read strictly | the verifier session writes it and tsp refuses an unknown key as malformed, so a new key is a change to both sides at once |

Two inputs are closed on purpose and refuse a key they do not know: `tsp telemetry record` (see
[docs/telemetry.md](telemetry.md)) and `.tsp-verify.json`. A typo in a producer must fail loudly rather
than be ignored, so such a shape gains a key only in a release that ships both the writer and the
reader. Everything tsp prints is the opposite: open, and additive.

## Not stable

None of this is a contract, and changing it is never a breaking change:

- Human text on stdout and diagnostics on stderr: wording, ordering, colours, counts of lines, and the
  usage prose itself. Parse `--json`, not this. A deprecation warning's exact wording is not stable
  either, only the three things it names.
- The plan's prose outside its structure, and doc pages including this one.
- Everything under `internal/`: its package layout and identifiers, since nothing outside this module
  can import them.
- Bench artifacts under a run's results directory and the keys of `adjudication.json` beyond what
  `bench adjudicate` itself reads back.
- Timings, timeouts, retry counts, default model names, cache file contents and log line formats.
- Which optional tools are detected (`gitleaks`, `semgrep`, `docker`, `gremlins`, `gh`, `pi`), and what
  each command degrades to when one is absent.

## Deprecation

A deprecated surface still works. It stops working only under the schedule below.

1. **Announce** in a minor release's notes and in the table below, naming the surface, its replacement
   and the earliest major that may remove it. When the surface is a command, subcommand, flag or
   environment variable, using it also prints one line on stderr naming the same three things. The
   wording of that line is not stable; a script must not parse it.
2. **Replace first.** The replacement is usable and documented in the release that announces the
   deprecation, and the old surface keeps behaving as it did apart from that warning line, so a
   consumer can move on its own schedule.
3. **Remove** no earlier than the next major: anything deprecated during 1.x may be removed in 2.0.0,
   never in a 1.x release. The removing release's notes name every removal.

The one exception is a security or data-loss defect in the surface itself: it may be withdrawn in a
patch release, with the reason in the release notes and in the table below. That is the only breaking
change a patch may carry.

No surface is deprecated in 1.0.0. This table fills in as surfaces are deprecated, and a row is deleted
only when the removal ships.

| Surface | Replacement | Since | Earliest removal |
| --- | --- | --- | --- |
| — | — | — | — |

## Migrating

- **Already on tsp.** Nothing to do: the default `<config root>/tsp` and the six declaration keys are
  the 1.0.0 surface, and 1.0.0 removes nothing a 0.9 release accepted.
- **From tpp or rdd-plus.** Follow [Upgrading from rdd-plus](../README.md#upgrading-from-rdd-plus): one
  bridge update, then `tsp sync` to rewrite the Stop hook, and the state tree moves itself on first
  use. Legacy names keep working; do not rename files to "finish" the migration.
- **A declaration that is refused.** The error names the file and the key. Rename `.tpp.json` or
  `.rdd-plus.json` to `.tsp.json` rather than keeping both, and remove a key the loader does not know
  instead of adding a second declaration to hide it.
- **A plan written by an older release.** `tsp plan upgrade`, then `tsp plan check`; the check names
  the row that still does not hold instead of passing it.
- **A host integration.** Re-run `tsp sync` (or re-copy the OpenCode snippet and Pi's settings hook,
  which are copies, not managed files). `tsp doctor` reports a hook or skill that drifted.

The 1.0.0 gate also requires the 0.9.15 upgrade to hold on a staged install; this page states what
1.0.0 promises, not that every 0.9 tree has been walked forward.

## Changing this contract

- The change that alters a listed surface updates this page, the README section that documents it, and
  the command's own usage text in the same pull request. A surface described in only one of the three
  is drift, not a contract.
- A change that breaks a listed surface needs a major version and a deprecation row that predates it.
- A repository that publishes tsp can declare this page and the README section that documents a
  surface in `.tsp-contracts.json`, so `plan check --base` demands a `Consumers:` line from any change
  that touches them. That declaration is not in tsp's own repository at 1.0.0; adding it is a separate
  change.

## Verifying this contract

Docs cannot test themselves; the CLI can. These are the probes this page was written against, and the
ones a change to a listed surface has to keep passing. Run them from a built tree (`make build`), with
`bin` on `PATH` for the blocks that call `tsp`:

```sh
./bin/tsp            >/dev/null 2>&1; echo $?   # 2, usage on stderr
./bin/tsp nope       >/dev/null 2>&1; echo $?   # 2
./bin/tsp probe --help >/dev/null 2>&1; echo $? # 0
./bin/tsp status --json     # stateRoot, stateExists, installedVersion, availableVersion, features
./bin/tsp plan count --json # findings, evidence
./bin/tsp probe env . --json; echo $?           # one array of rows; 1 when it has findings
```

The declaration rules, in a throwaway repository:

```sh
git init -q . && git commit -q --allow-empty -m base
printf '{"gate":"never","environments":{"a":"path:/bin"},"recording":"m.jsonl"}\n' > .tsp.json
tsp check --json; echo $?                 # 0: the declaration is read as a whole
tsp replay --before true --after true     # names m.jsonl, not "no recording source"
tsp matrix --suite true --json            # one environment declared, so the suite ran once
printf '{"gate":"never","bogus":1}\n' > .tsp.json && tsp check --json; echo $?   # 2: unknown field "bogus"
printf '{"gate":"never"}\n' > .tpp.json && tsp check --json; echo $?             # both at the root, 2
printf '{"layers":[],"bogus":1}\n' > .tsp-arch.json; tsp probe arch --cwd .; echo $?
# 2: .tsp-arch.json is not a valid declaration: unknown field "bogus"
```

And a legacy name on its own, in a second throwaway repository:

```sh
git init -q . && printf '{"gate":"never"}\n' > .tpp.json && tsp check --json; echo $?   # 0: read
```
