# Compatibility contract

What a script, a host integration and a later release may depend on, and what changing it costs.
This is the public boundary of tsp; everything in [internal/](../internal) is on the other side of it.
The promises below start at 1.0.0. Releases before it promised nothing here, so a 0.x surface that
this page does not name is not a contract, even when it has worked for a long time.

## Who is on the other side

| Party | Reads from tsp | Where it lives |
| --- | --- | --- |
| Host hooks: Claude Stop, Gemini AfterAgent, Codex Stop, and Pi's Stop hook (payload read from the pi-hooks package, never watched firing) | `tsp gate` on stdin, and the exit code | `assets/hosts/`, wired by `tsp sync` |
| The Pi extension | `check --json`, `redcheck --json`, `findings next --json`, `findings push-guard -- <git-args...>`, `status --json`, `doctor --json`, and the exit code of each | `assets/hosts/pi/` |
| Hosts that take skills only: OpenCode, Antigravity | the embedded skills `tsp sync` writes; neither fires a hook, so neither runs `tsp gate` | `assets/skills/` |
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
renaming it is breaking. Two other trees are importable and carry no stability promise of their own:
`github.com/alesierraalta/tsp/assets` publishes the embedded skills and host adapters as an
`embed.FS`, and `tools/complexity` and `tools/mutants` are `package main` commands run from this
repository. Everything else lives under `internal/`, which the compiler bars another module from
importing.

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
| 1 | something was found and is owed: debt, findings, survivors, a broken combination, unchecked dependants, an unrequested difference, a failed environment, a refused row, a blocked push | `check`, `redcheck`, `probe`, `verify`, `rehearse`, `mutate`, `replay`, `matrix`, `impact`, `scan`, `killmatrix`, `findings record`, `findings push-guard`, `plan add-finding`, `plan add-evidence`, `plan admit`, `plan import-garak`, `doctor` |
| 2 | usage error, or nothing could be judged or measured | dispatch, and the commands above for their unjudgeable arm (`findings push-guard` returns 2 on internal error) |
| 3 | the human decides: `stop`, a commit is required first, or nothing to cover | `findings next` (stop), `findings record` (commit required), `findings coverage` (nothing to cover), `killmatrix` (the matrix did not finish) |
| 4 | the machine-readable document could not be written | every `--json` command, `bench score`, `bench adjudicate` and `bench run`'s record; see below |

`tsp gate` always exits 0: a hook that failed a host's turn would be worse than a missed audit.

Every writer of a machine-readable document answers 4 when its document did not reach the consumer,
whatever verdict the document would have carried, and names the failed write on stderr: a caller that
received nothing must not read an ordinary code as delivery. That covers every `--json` command above,
`bench score`, `bench adjudicate` and `bench run`'s record. `killmatrix --json <path>` writes to the file
it names instead of stdout and answers 4 when that file cannot be written. Text output is not part of
this contract: a human reading a terminal can see that nothing arrived.

A command that documents no exit code returns 0 for success and a non-zero code for failure, but the
specific failure code is not a promise unless the table above names it. `plan count`, for example,
answers 1 for an unreadable declaration while `check` answers 2 for the same file. Scripts must branch
on the codes the table names and treat any other non-zero as failure.

### JSON documents

`--json` exists only on these commands: the ones whose usage text documents it, plus `doctor` and
`status`, which the README documents:

| Command | Document | Top-level keys |
| --- | --- | --- |
| `check --json` | one object | `decision`, `debt`, `reason`, `exit`, and `open_findings`, `unjudgeable`, `detail` when they apply |
| `redcheck --json` | one object | `test_files`, `red`, `pins_nothing`, `new_code`, `uncollected`, `exit`; `error` and `exit` on failure |
| `findings next --json` | one object | `next`, `round`, `max_rounds`, `reason`, `review`, `items`, `scope`, `rounds`, `message`, `notes`, `tree`, `lines`, `classes` |
| `findings coverage --json` | one object | `state`, `exit`, `gate`, `gate_reason`, `uncovered_files`, `uncommitted_files`, `waiver`, `opt_out`, `reason`, `message`, and `base`, `merge_base`, `branch`, `round`, `waiver_reason` when they apply |
| `plan count --json` | one object | `findings`, `evidence` |
| `plan import-garak --json` | one object | `written`, `plan_path`, `report_path`, `report_sha256`, `hitlog_path`, `hitlog_sha256`, `garak_version`, `run_id`, `summary`, `evidence`, `coverage` |
| `status --json` | one object | `stateRoot`, `stateExists`, `installedVersion`, `availableVersion`, `features` |
| `doctor --json` | one object | `config_dir`, `mode`, `skills`, `hook_wired`, `hook_kind`, `hook_probed`, `capabilities`, `problems`, `healthy`, plus `hook_command`, `wired_binary`, `path_binary`, `binaries_differ`, `hosts`, `languages` when reported |
| `telemetry stats --json` | one object | `path`, `valid_lines`, `malformed_lines`, `groups` |
| `probe env --json` | one array | one object per row: `name`, `read_at`, `siblings`, `delivered_by` |
| `probe arch`, `probe quality`, `probe surface`, `impact`, `matrix`, `scan`, `replay`, `verify`, `rehearse`, `mutate`, `killmatrix --json` | one document | the shape that command's usage text and its own report describe |

`--json` output is one JSON document on stdout with nothing else on stdout; diagnostics go to stderr.
`mutate --json` is a boolean like the others and prints that object on stdout. `killmatrix --json
<path>` is the exception: it takes a file path and writes the same document there instead of printing
it.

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

### The production-source vocabulary

Which files `check` counts as production source — the extensions and the deploy manifests the README's
host section lists, and the test, fixture, vendored and build trees it excludes — is not a surface of
its own: it is the input to the decision. The decision's shape stays where this page puts it (`decision`
keeps its closed set, and exit 1 still means something is owed), but growing the vocabulary **does**
change the verdict and the exit code for the inputs it newly counts: a change that touched only
`.github/workflows/ci.yml` answered `{"decision":"none"}` with exit 0 before #684 and answers
`{"decision":"ask"}` with exit 1 after it. That is not "the same output for the same input", so a
release that grows the vocabulary is a **minor** release, named in its release notes, like any other new
accepted input. Narrowing the vocabulary is governed like a listed surface: it turns a judged change
back into that silence, so it needs the deprecation schedule above.

### The repository declaration

`.tsp.json` at the worktree root is the canonical declaration. One reader serves every command that
consults it — among them `check`, the plan commands, `matrix` and `replay` — so the file is judged the
same way wherever it is read. It fails closed: a key it does not know, a key declared twice, a
non-object, a value of the wrong type, a value out of range, or a second declaration beside it is an
error naming the file, never a silent default.

| Key | Type | Value judged by |
| --- | --- | --- |
| `planPath` | string, repo-relative, inside the worktree | the reader, for every command |
| `run` | lowercase slug `[a-z0-9][a-z0-9-]{1,63}` | the reader, for every command |
| `sandboxImage` | one image reference, no whitespace | the reader, for every command |
| `gate` | `ask`, `always` or `never` | the reader, for every command |
| `environments` | object: name to `path:<bin dir>` or `docker:<image>` | `matrix`, when it runs |
| `recording` | string, repo-relative path | `replay`, when it runs |

The reader validates the four keys it resolves even for a command that never consults them: a `run`
that is not a slug refuses `check` as surely as it refuses `plan gaps`, and a `planPath` that escapes
the worktree refuses both. A declaration a command cannot fully read is not one it will act on.

Additive rule for the declaration: a new optional key is a minor change; a new required key, a removed
key, or a narrowed value set is breaking. The file names belong to the same contract, for the same
reason:

- `.tpp.json` and `.rdd-plus.json` are read-only legacy names, tried after `.tsp.json`; every command
  that reads the declaration accepts them, `matrix` and `replay` included.
- Two or more declaration files present at the root are refused, even when their contents match, by
  every command that reads the declaration.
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
| `TSP_GENTLE_OBSERVATION` | a mode signal the Pi extension passes to the one child process it spawns, read before its pre-rename name `TPP_GENTLE_OBSERVATION`; with no declared gate it decides which mode that process reports. It is not authentication: any process that can set an environment variable can set it |

Names beginning `TSP_BENCH_`, `TSP_RELEASE_` and `TSP_VERIFY_`, and the handshake the shipped Pi
extension sets (`TSP_RUN_ID`, `TSP_PROMPT`, `TSP_BIN`, `TSP_KILL_MATRIX`) belong to the release
tooling, the bench and the extension that ships with the same binary. They are not a public surface;
the extension and the CLI are one unit and move together.

### The installer

`install.sh` at the repository root is surface too: it is what a new machine runs first, so a change to
it can never be read as internal. It is Linux only, on `amd64` or `arm64`, and it needs `curl` or
`wget` plus `sha256sum` or `shasum`. What it reads:

| Variable | Meaning |
| --- | --- |
| `TSP_VERSION` | the release to install; default: whatever `releases/latest` redirects to. It must start with `v` and a digit and use only letters, digits, `.`, `_` and `-`, so `v1junk` passes this test and fails later at the download, which names the version and the architecture |
| `TSP_INSTALL_DIR` | where the binary lands; default `$HOME/.local/bin` |
| `TSP_NO_SETUP` | `1` installs and stops; anything else runs `tsp setup` at the end |
| `TSP_RELEASE_BASE_URL` | where the assets are fetched from; default `https://github.com/alesierraalta/tsp/releases/download` |

It downloads `tsp_<version>_linux_<arch>.tar.gz` and `checksums.txt` from `<base>/<version>/`, requires
exactly one checksum line for that archive, verifies SHA-256, and refuses a mismatch, a missing or
duplicate checksum, or an archive without a regular `tsp`. It then installs to `TSP_INSTALL_DIR`
through a staged file and prints the `PATH` line when that directory is not on it, runs `tsp version`,
and runs `tsp setup` unless `TSP_NO_SETUP=1`.

Stable here: the four variable names, the asset names the release workflow ships, the checksum
verification, the default install directory and the final `tsp version` / `tsp setup` steps. Renaming
an asset or dropping the checksum breaks every first install, which makes it a major change, not a
cleanup.

### Embedded skills

`tsp sync` installs the skills embedded in the binary, so they ship with it. A skill's name, folder and
component ID are what a host resolves: an old name keeps resolving while its alias exists, and dropping
the alias is breaking. What a skill instructs is classified like any other surface — a clarification
that keeps behaviour is a fix, added instructions are a capability, and a rewrite that changes what a
run produces is breaking. The prose is not machine-parsed, so its exact words are not a contract; its
effect on a run is.

### Integrations and legacy aliases

An alias keeps working, and the current name wins when both are present — except at the worktree root,
where two declaration files are refused instead of one being chosen. No alias is deprecated in 1.0.0;
one that is later follows the same schedule as any other surface.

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
| `.tsp-verify.json` | unversioned object, written and never read by tsp | the verdict `tsp verify` publishes for a human or a host to read; its keys are output, not input |
| `verdict.json` | unversioned object, read strictly | the verifier session writes it into the package and tsp refuses an unknown key there as malformed |

Two inputs are closed on purpose and refuse a key they do not know: `tsp telemetry record` (see
[docs/telemetry.md](telemetry.md)) and the verifier's `verdict.json`. A typo in a producer must fail
loudly rather than be ignored, so such a shape gains a key only in a release that ships the writer and
the reader together. Everything tsp prints is the opposite: open, and additive.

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
ones a change to a listed surface has to keep passing. Run them from a built tree (`make build`), in a
throwaway directory with a fresh home, so none of them reads or writes the operator's state:

```sh
TSP=$PWD/bin/tsp                    # built by `make build` in the checkout
S=$(mktemp -d) && cd "$S" && export HOME=$S/home TSP_HOME=$S/state && mkdir -p "$HOME"
git init -q repo && cd repo
git -c user.name=probe -c user.email=probe@example.invalid commit -q --allow-empty -m base

"$TSP"            >/dev/null 2>&1; echo $?   # 2, usage on stderr
"$TSP" nope       >/dev/null 2>&1; echo $?   # 2
"$TSP" probe --help >/dev/null 2>&1; echo $? # 0
"$TSP" status --json     # stateRoot, stateExists, installedVersion, availableVersion, features
"$TSP" probe env . --json; echo $?           # one array of rows; 1 when it has findings
"$TSP" mutate --json > mutate.json; echo $?  # 0 on this tree, and mutate.json is the document
head -c 1 mutate.json; echo                   # {
```

The declaration, read by every command that consults it. A refusal exits 2 and names the same reason
wherever it is read, so `refuses` prints only what fails:

```sh
refuses() { pattern=$1; shift; out=$("$@" 2>&1); code=$?
  printf '%s\n' "$out" | grep -q "$pattern" && [ "$code" = 2 ] || printf 'FAIL %s -> %s: %s\n' "$*" "$code" "$out"; }

printf '{"gate":"never","environments":{"a":"path:/bin"},"recording":"m.jsonl"}\n' > .tsp.json
"$TSP" check --json; echo $?                 # 0: declared cleanly

printf '{"gate":"never"}\n' > .tpp.json    # the legacy name beside it
refuses 'multiple declarations' "$TSP" check --json
refuses 'multiple declarations' "$TSP" matrix --suite true --json
refuses 'multiple declarations' "$TSP" replay --before true --after true
rm .tpp.json

printf '{"gate":"never","environments":{"a":"path:/bin"},"recording":"m.jsonl","bogus":1}\n' > .tsp.json
refuses 'unknown field.*bogus' "$TSP" check --json
refuses 'unknown field.*bogus' "$TSP" matrix --suite true --json
refuses 'unknown field.*bogus' "$TSP" replay --before true --after true

printf '{"run":"BAD SLUG"}\n' > .tsp.json
refuses 'must be a valid run slug' "$TSP" check --json      # check never reads run, and still refuses it
```

`matrix` and `replay` read their own keys from that same declaration, legacy name included:

```sh
printf '{"environments":{"a":"path:/bin"}}\n' > .tpp.json && rm .tsp.json
"$TSP" matrix --suite true --json > /dev/null; echo $?   # 0: the declared environment ran
printf '{"recording":"m.jsonl"}\n' > .tpp.json
"$TSP" replay --before true --after true   # names m.jsonl, not "no recording source declared"
```

Every `--json` writer answers 4 when its document is lost, and none of them reports a verdict the
consumer never received (Linux, where `/dev/full` exists):

```sh
rm .tpp.json && printf '{"gate":"never"}\n' > .tsp.json   # back to one clean declaration
"$TSP" probe env . --json > /dev/full; echo $?    # 4: write /dev/stdout: no space left on device
"$TSP" doctor --json      > /dev/full; echo $?    # 4, same reason
"$TSP" status --json      > /dev/full; echo $?    # 4, same
"$TSP" check --json       > /dev/full; echo $?    # 4, same
"$TSP" mutate --json      > /dev/full; echo $?    # 4, same
"$TSP" redcheck --json    > /dev/full; echo $?    # 4, same
"$TSP" findings next --json > /dev/full; echo $?  # 4, same
"$TSP" telemetry stats --json > /dev/full; echo $?  # 4, same
```

And the sibling declarations, each closed:

```sh
printf '{"layers":[],"bogus":1}\n' > .tsp-arch.json; "$TSP" probe arch --cwd .; echo $?
# 2: .tsp-arch.json is not a valid declaration: json: unknown field "bogus"
```

What the check judges is the input to the decision, and the two answers a manifest change moves between
are the probe (see [The production-source vocabulary](#the-production-source-vocabulary)):

```sh
cd "$S" && git init -q manifests && cd manifests      # a fresh repository, no declaration
M="git -c user.name=probe -c user.email=probe@example.invalid"
$M commit -q --allow-empty -m base
mkdir -p .github/workflows && printf 'on: push\n' > .github/workflows/ci.yml
"$TSP" check --json; echo $?   # {"decision":"ask",...,"exit":1} and 1: what runs owes a test
$M add -A && $M commit -qm manifest
printf 'note: nothing that ships\n' > data.yml
"$TSP" check --json; echo $?   # {"decision":"none",...,"exit":0} and 0: a data file ships nothing
```
