# TSP (Test Strategy Planning)

<p align="center">
  <a href="https://github.com/Gentleman-Programming/gentle-ai">
    <img width="320" src="https://raw.githubusercontent.com/Gentleman-Programming/gentle-ai/main/docs/assets/brand/built-with-gentle-ai.png" alt="Built with Gentle-AI" />
  </a>
</p>

To install: [paste this prompt into your agent](#install-with-an-agent). It installs tsp, runs the
checks, and reports how it ended — you do not run anything by hand.

A deterministic companion for the testing discipline in Claude Code. It complements gentle-ai; it
does not replace it. gentle-ai owns the review lifecycle (frozen candidate, refuter, receipts).
TSP owns what happens before that: a testing flow the model runs and a set of Go binaries
that keep it honest.

The split is deliberate. The model does the creative work: enumerating the classes of a contract,
imagining the inputs nobody expects, writing the probe. The binaries do the deterministic work:
installing the skills, wiring the hook that keeps them invoked, and reporting what the
environment can do so a skill degrades explicitly instead of failing on a tool it assumed.

For benchmark review/fix/review cycles, use `tsp bench run --sessions N`: independent
sessions keep the agent's tests and apply reference fixes for caught defects between reviews.
See [benchmark sessions](bench/README.md#independent-review-sessions) for records and constraints.

## Install with an agent

Paste one of these prompts into an agent that has a shell. The prompt is short on purpose: `tsp setup`
does the install and the checking itself, so the agent only has to run it, read how it ended, and
report the last line. Every refusal it is told to respect is a real check in the installer.

| You use | Prompt | What you get |
|---|---|---|
| Gentle AI (gentle-ai and engram installed) | [With Gentle AI](#with-gentle-ai) | tsp's testing discipline, plus Gentle AI's native review lifecycle with receipts (RDD) after it, and Engram memory across sessions |
| Neither | [Without Gentle AI](#without-gentle-ai) | tsp's testing discipline on its own. Without gentle-ai there is no native review lifecycle and no receipts; without engram the plan file is the only memory across sessions |
| Pi | [As a Pi extension](#as-a-pi-extension) | The same install, plus Pi's native `/tsp` command |

tsp works the same in all three: the difference is what else is on the machine, not how tsp behaves.

### Without Gentle AI

```text
Set up TSP on this machine and prove it works.

1. Run: curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh | sh
   It verifies the release checksum, installs the binary to ~/.local/bin, and runs tsp setup.
2. Report the exit code and the last three lines. It is done only when the exit code is 0 and the last
   line reads "tsp is installed and working: ...".
3. If the shell cannot find tsp afterwards, add the export PATH line the installer printed to the
   profile file it names, then open a new shell.
4. If setup exits 1 with "nothing installed: no host found", stop and tell me: this machine has no
   agent config directory yet, so my agent CLI has to exist first. Then run tsp setup again. Do not
   create a config directory by hand to make the check pass.
5. If the checksum does not match, the system is not Linux, or the architecture has no release
   binary, stop and report which one it was. Do not skip the checksum, pick another version, or use
   sudo.
6. On macOS, or when no Linux binary fits this machine, use Go instead:
   go install github.com/alesierraalta/tsp/cmd/tsp@latest
   "$(go env GOPATH)/bin/tsp" setup
Report every command you ran and how each one ended.
```

### With Gentle AI

```text
Set up TSP on this machine and prove it works.

1. Run: curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh | sh
   It verifies the release checksum, installs the binary to ~/.local/bin, and runs tsp setup.
2. Report the exit code and the last three lines. It is done only when the exit code is 0 and the last
   line reads "tsp is installed and working: ...".
3. Gentle AI is already installed here. In the setup output, confirm gentle-ai and engram are listed
   as present, and tell me what the native review lifecycle adds on top of tsp's testing discipline.
4. If setup exits 1 with "nothing installed: no host found", stop and tell me which agent config
   directory is missing, then run tsp setup again once it exists. Do not create it by hand.
5. If the checksum does not match, the system is not Linux, or the architecture has no release
   binary, stop and report which one it was. Do not skip the checksum, pick another version, or use
   sudo.
6. On macOS, or when no Linux binary fits this machine, use Go instead:
   go install github.com/alesierraalta/tsp/cmd/tsp@latest
   "$(go env GOPATH)/bin/tsp" setup
Report every command you ran and how each one ended.
```

### As a Pi extension

Pi is never discovered: `setup` leaves it alone and only `sync --hosts pi` installs it.

```text
Set up TSP on this machine and add its Pi extension.

1. Run: curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh | sh
   It verifies the release checksum, installs the binary to ~/.local/bin, and runs tsp setup.
2. Then run: tsp sync --hosts pi
   That installs the extension and the skills Pi discovers; it is the one command that targets Pi.
3. Report the exit code and last lines of both commands, and confirm the files it wrote at
   ~/.pi/agent/extensions/tpp/index.ts and ~/.pi/agent/skills/test-strategy/SKILL.md.
4. If a command refuses, report its exact message. Do not pass --force, and do not copy files into
   the Pi directories by hand.
Report every command you ran and how each one ended.
```

### Then, in a repository

Setup changes the machine, not a repository. Once it is done, this is what a project needs:

```text
In this repository, run tsp check and tell me what the tests still owe: which changed production
files have no test, and what the plan is missing. Change nothing yet.
```

## Probe undelivered environment settings

Run `tsp probe env [dir]` (default: current directory), or add `--json` for an array
of `{name, read_at, siblings, delivered_by}`. The read-only probe finds uppercase literal
Python, Node and Go environment reads (`os.getenv`, `os.environ`, their `from os import`
forms, `process.env`, `os.Getenv`, `os.LookupEnv`) missing from deployment artifacts when a
setting with the same first underscore-separated token (`APP_` for `APP_MODE`) is deployed;
a lone word such as a Dockerfile `RUN` or a comment's `API` is not a deployed setting. In a source file that
reads the environment (including bare `process.env` or `os.environ` references), all
uppercase string literals containing an underscore also count as reads, covering
settings helpers. Unrelated files retain direct literal-read matching only. Findings include source
`path:line` locations and delivery paths, sorted by setting name.

Deployment artifacts are files under `deploy/`, `infra/`, `k8s/`, `helm/`,
`.github/workflows/`, plus `Dockerfile*`, `docker-compose*`, `*.tf`, `Procfile`,
`.env.example`, `.env.sample`, and `.env.template` at any depth. Tests, dependency
folders, Git internals, virtual environments and directories the probe may not read are
skipped; real `.env` files are never opened. This is a literal-text heuristic, not a proof of runtime delivery.
Exit codes: **1** findings, **0** clean (no text output; JSON prints `[]`), **2** usage
errors (stderr only), **4** when the `--json` document could not be written.

### Code hygiene inside the change

`tsp probe quality [--cwd <dir>] [--base <ref>] [--max-complexity N] [--dup-window N] [--max-function-lines N] [--max-file-lines N]`
asks the same kind of question about the change itself: it scores every Go function the change touches
with the E63 rule, flags functions over `--max-function-lines` (default 80; exact via `go/ast` for Go, heuristic and marked `(max N, heuristic)` / `"heuristic": true` for other recognized source languages), flags any recognized
source file over `--max-file-lines` (default 800) when the change adds lines to it, and reports blocks
copied inside the change. `--base` compares that ref with the working tree, so the probe runs before you
commit.

```
$ tsp probe quality --base main
cmd/tsp/main.go:263 complexity — runProbe scores 27 over the bar of 15: split it or name why it stays
internal/quality/score.go:111 duplication — this 6-line block also appears at internal/quality/score.go:78: keep one of them
```

Two rules keep the report short enough to act on. Only lines the change touches are measured, so a
five-year-old file you edited once does not return its whole history. And the probe names what it
cannot measure instead of reporting clean: `*_test.go` files are not measured (the bar governs
shipped code), and a change that touches only a language with no adapter exits **2** with the reason:

```
$ tsp probe quality
probe quality: quality probe unusable: the change touched no language this probe measures (no adapter for python (1 file(s)))
```

Exit codes: **1** findings, **0** clean, **2** nothing measurable or usage error, **4** when the
`--json` document could not be written. JSON is available with `--json`. Dead code is listed under
`not_checked`: counting references over a whole program is not implemented here, and a wrong "dead"
claim would cost more than a missing one.

### Architecture the change must not bend

`tsp probe arch [--cwd <dir>] [--base <ref>] [--rules <file>]` reads its rules from JSON, by default
`.tsp-arch.json` at the repository root, and reports the import edges a change *added* that the
declaration refuses:

```json
{
  "layers": [
    {"name": "analyzers", "paths": ["internal/quality/"], "imports": ["example.com/m/internal/quality"]},
    {"name": "bench", "paths": ["internal/bench/"], "imports": ["example.com/m/internal/bench"]}
  ],
  "forbid": [
    {"from": "analyzers", "to": "bench", "why": "a probe answers about one change; the experiment harness must not be how a review is judged"}
  ]
}
```

A layer matches by repository path (who the importer is) or by import prefix (what is imported), so the
rule reads the same whether a file moved or a package was renamed. The `why` is carried into the
finding, because a rule nobody remembers the reason for gets deleted the first time it is inconvenient.

```
$ tsp probe arch --base main
internal/mutate/mutate.go:26 forbidden-edge analyzers must not import bench (example.com/m/internal/bench): a probe answers about one change; the experiment harness must not be how a review is judged
```

Only edges whose import line is inside the change are blamed: an edge that was already there is
pre-existing debt, and failing every pull request for it is how a gate gets turned off. A declaration
that names a layer nobody declared is refused (a typo must not silently disable a rule), and so is a
rule nobody could satisfy: a rule whose destination layer points at `internal/gate/` in a repository
without that package would judge no edge and pass every change, so the probe names the layer, and the
selector when there is one, and exits 2 instead of reporting a clean run. Each side is judged by the
matcher that resolves it — a source by `paths` in either language, a destination by `imports` for Go
and by `paths` for JavaScript or TypeScript — against the repository's own tree, never against the
files one change happens to touch. The source layer must include code the probe can judge. For a Go
rule, every destination `imports` selector inside this module's namespace must match a package with
regular non-test Go source: a document, test file, link or similarly named package does not count. A
selector outside that namespace — a standard-library or external package, or a package of a local nested
module that declares its own `go.mod` — is kept rather than called missing, because this checkout has no
authority over it, and `vendor/modules.txt` is read when present because a vendored dependency is
resolved locally. A Go rule with no destination
`imports` selector is unmeasurable too. For JavaScript and TypeScript, only the destination's `paths`
are used; an inactive `imports` list does not invalidate the rule. Cycles are named under `not_checked`:
the Go toolchain already refuses an import cycle, so a cycle a build accepts
cannot exist, and reporting one would be an opinion. Exit codes are the probe's usual **1** findings,
**0** clean, **2** nothing measurable, **4** when the `--json` document could not be written — a
repository without a declaration exits 2, because "no rule was enforced" is not "the architecture is
clean". JavaScript and TypeScript imports are read without a parser — `from`, `require` and dynamic `import` are matched per line — so a cycle between two of them is not reported, and a specifier inside a comment counts at worst as one extra line.

### Input-to-sink surface of a change

`tsp probe surface [--cwd <dir>] [--base <ref>] [--json]` lists, for each Go, JavaScript/TypeScript or
Python function a change touches, every input and its origin (`param`, `receiver`, `http`, `env`, `cli`,
`io`), the sensitive sinks it reaches (filesystem path, exec, SQL, network/URL, template/HTML,
deserialization, regex construction, arithmetic accumulation/division, case/locale, time zone, and
input-bounded loop or allocation), and whether a guard appears between them — with an empty `verdict`
field left for the model or reviewer. Every language reuses the same row model, the same eleven sink
kinds and the same exit codes; the report names the languages it `measured` and the extensions it
`skipped`, and a file an extractor reads is never listed in both. Test files are excluded the way the
gate excludes them: Go skips `*_test.go` only, while JavaScript, TypeScript and Python skip `*.test.*`,
`*.spec.*`, `*.d.ts`, `test_*.py`, `*_test.py`, and anything under a directory the gate excludes —
`test`, `tests`, `spec`, `__tests__`, `e2e`, fixture, dependency and build trees — at any depth, so
`src/build/x.js` is skipped too. An excluded file is not a `skipped` extension, and a change that touches
only them exits **2**.

Go rows come from `go/ast` and carry no fidelity. JavaScript/TypeScript and Python rows are read
heuristically — a tokenizer for the first two, an indentation scan of `def` bodies for the last — and say
so on every row:

```
$ tsp probe surface --base main
handler.go:18 Handle path(http) -> filesystem-path [os.ReadFile] unguarded
app.js:6 handle req.query.file(http) -> filesystem-path [fs.readFileSync] heuristic, unguarded
loader.py:5 Loader.read request.args(http) -> filesystem-path [open] heuristic, guarded (containment-check)
```

Exit codes follow the other probes: **1** when unguarded input-to-sink rows exist, **0** when none do,
**2** when nothing is measurable (no git repo, no changed Go, JavaScript/TypeScript or Python source
file, or a usage error), and **4** when the `--json` document could not be written. It is strictly
read-only and never writes to the scanned tree.

**What it cannot see.** Every extractor is intra-procedural, so none of them tracks taint across a
function call, and guard detection is syntactic — it records prior validating/sanitizing calls or guarding
`if`/`switch` checks, and neither a guard's polarity nor its strength is modelled: a sink inside
`if (p.includes('..'))` reads as guarded, in Go as in every other language, so whether a guard is
sufficient for the sink is left in the empty `verdict`. On top of that, each fidelity has its own blind
spot. `go/ast` follows neither interface dispatch nor reflection nor aliasing through pointers, maps and
struct fields. The JavaScript/TypeScript tokenizer drops comments, strings and regex literals and reads
template interpolations — `${...}` wherever it sits, a return type or a parameter default included — but
JSX, decorators, prototype patching and aliasing through object properties are not tracked, and the file
is read as text rather than resolved, so a sink assembled across statements is missed. Only function,
arrow and method bodies are walked, so expressions outside a function — top-level statements, class
field initializers (``field = `${fs.readFileSync(req.query.a)}` ``) and computed class member keys —
yield no rows. Taint does not
cross a function boundary either, so a nested arrow or function that reads its enclosing function's
parameter is not followed, a template hole included: the sink in
``const outer = (req) => () => `${fs.readFileSync(req.query.p)}` `` sits in a function whose parameter
list is empty, and the walk of `outer` skips it, so no row names that sink.
Walking the functions of a very large generated file, with arrows nested inside arrows, is quadratic in
that nesting. The Python indentation scan drops comments, docstrings and string literals and reads
f-string expressions, but statements at module level — outside any `def` — are not measured at all, and
generated code, a decorator that replaces a body, attribute aliasing across objects, and code a
`lambda` or `exec` builds at runtime are not tracked. Python is read by indentation, never parsed, so a
file whose syntax does not disturb the indentation — an unbalanced parenthesis, say — is measured as if
it were valid. A changed source file an extractor cannot read — a JavaScript file whose string never
closes, a Go file that does not parse — is named under `not_checked` with its reason
(`app/broken.js: could not be read (unterminated string); not measured`), and the rest of the change is
measured as usual; when no file is readable at all, the exit-**2** message repeats each name and reason.
Extensions no extractor reads stay listed under `skipped`.

### What the change publishes

A repository that publishes a surface — a CLI flag or output, a config key, an HTTP response, a stored
schema, an export — can declare the paths that cover it in `.tsp-contracts.json` at the worktree root,
the same convention as `.tsp-arch.json`:

```json
{"contracts":[{"paths":["internal/plan/"],"publishes":"plan check refusals"}]}
```

When a *reviewed* path is under a declared one, the plan owes one document-level line:
`Consumers: <who the change reaches>`, or `Consumers: none — <the search that found none>`. Reviewed
means the files the change touched (`tsp plan check --base <ref>`) plus the paths the plan's Findings
rows cite as `path:line`. Every other spelling is refused: a bare `none`, an empty `Consumers:` line,
an unknown placeholder (`-`, `n/a`, `tbd`) and a second `Consumers:` line.

```
$ tsp plan check --base main
docs/testing/test-plan.md: Consumers: missing for the published contract internal/plan/ (plan check refusals); the change reviews internal/plan/contracts.go: name them or state none with the search that found none
```

An absent `.tsp-contracts.json`, or one whose list is empty, affects no plan: no new refusal and no
new column, exactly as before. A declaration the checker cannot read is a named problem rather than a
silent pass, the way a typo in `.tsp-arch.json` is.

## How it works

Four pictures of the same system: the pieces, the decision the gate takes at every Stop, the testing
flow a model runs, and how an installation stays current. The prose sections below are the
reference; these diagrams only show how the pieces fit.

### The pieces

```mermaid
flowchart LR
    subgraph machine[Your machine]
        tsp[tsp binary]
        subgraph hosts[Agent hosts]
            claude[Claude Code<br/>~/.claude]
            others[OpenCode · Gemini · Codex]
        end
        skills[Embedded skills<br/>test-strategy, exploit-testing,<br/>real-run-validation, ...]
    end
    subgraph repo[Your repository]
        plan[docs/testing/test-plan.md<br/>or the plan .tsp.json declares]
        tests[Pinning tests and probes]
    end
    tsp -- "tsp sync installs" --> skills
    skills --> claude
    skills --> others
    tsp -- "wires the Stop hook" --> claude
    claude -- "model runs the skills" --> plan
    claude --> tests
    tsp -- "plan check · gaps · admit · export" --> plan
```

The model does the creative work (classes of a contract, probes, pinning tests); the binary does the
deterministic work (installing, wiring, checking the plan, replaying evidence).

### What the gate decides at every Stop

```mermaid
flowchart TD
    stop([End of a turn: Stop hook runs tsp gate]) --> repo{Inside a git repo<br/>with at most 20 000 status entries?}
    repo -- no --> quiet([Stay silent])
    repo -- yes --> optout{.no-testing-gate<br/>at the repo root?}
    optout -- yes --> quiet
    optout -- no --> loop{Turn already continuing<br/>because of a Stop hook?}
    loop -- yes --> quiet
    loop -- no --> bound{This session bound to a plan<br/>and run with tsp bind?}
    bound -- no --> unbound([Stay silent;<br/>the log records session_plan_unbound])
    bound -- yes --> ran{test-strategy or exploit-testing<br/>invoked in this session's transcript?}
    ran -- no --> quiet
    ran -- yes --> owed{Does the bound plan still owe<br/>layers or ranked targets?}
    owed -- no --> done([Say the plan owes nothing])
    owed -- yes --> ask2([Name the surfaces left unexamined<br/>and offer feedback on the run])
```

Nothing fires from a file's mtime or another chat's worktree: without an explicit `tsp bind` for
this session, the Stop sends no plan notice at all. It is a reminder, never an approval gate, with
one exception: a bound session that ran the discipline and edited a test file no Findings row
records is sent back once, in the same session, to record it. That refusal rides the hook's JSON
(`decision: "block"`), not its exit code, so every path still exits 0 and a host that cannot read
the JSON ends the turn instead of breaking it. Each decision is one line in the telemetry log.

### Plan audits are opt-in, per session

The Stop hook sends no plan notices across chats by default. No working-tree entry, no fresh source
mtime, and no worktree-wide `.tsp.json` declaration proves this session authored a change — so an
unbound stop audits nothing and the log says why (`session_plan_unbound`). Automatic auditing
starts only when this session is bound, from inside the worktree where it runs:

```sh
tsp bind --session <host session ID> --path docs/testing/test-plan.md --run <slug>
tsp bind --unset --session <host session ID>    # remove the record when the session ends
```

| Topic | Decision |
|---|---|
| The record | outside the repository, beside the gate log: a `bindings/` directory at 0700 holding one 0600 file per pair of canonical worktree root and exact session ID, named by a hash — no raw session ID in a filename |
| What the Stop gate reads | only this session's binding, from the environment or that stored file; when both exist they must agree or the gate audits nothing. `.tsp.json`'s `planPath` is never a Stop fallback — it still drives `tsp check` and every `plan *` command, which need no session at all |
| Scope of one record | one exact session in one worktree: two sessions in the same checkout bind independently and each audits its own plan and run; a record never applies to another session or another checkout |
| Stale records | nothing removes a record implicitly; `tsp bind --unset --session <id>` is the housekeeping when a session or worktree retires |
| `TESTING_GATE_LOG` | keep it absolute: `bind` and the Stop hook derive the binding directory from the log path, and a relative path resolves against each process's working directory — bind and Stop would then look in different places and find nothing |
| Concurrent sessions | the binding scopes plan auditing, not source edits: two sessions sharing one working tree still race on files. When the host exposes no session ID, give each chat its own worktree and rely on `tsp check` / `tsp plan gaps` there |
| Base drift | a successful `plan admit --execute` records the checkout's upstream ref and commit beside the gate log (never inside the repository). When the bound audit later finds that ref moved, the Stop emits one `tsp: base drift:` line naming both commits — the model and the operator hear it, because the evidence was validated on the recorded commit, not the tip CI checks out. A dry run, a refused row, a detached HEAD, or a stable ref records nothing and adds nothing |

### The testing flow a model runs

```mermaid
flowchart TD
    ask([Operator: haz test strategy / haz el testing]) --> strategy[test-strategy reads the repo state]
    strategy --> size{How big is the change?}
    size -- "whole app or a wide diff" --> full[Full plan<br/>tsp plan init]
    size -- "one bounded area" --> light[Light plan<br/>Light: blast radius · touches classes]
    size -- "one small function" --> micro[Micro plan<br/>tsp plan init --micro]
    full --> execute
    light --> execute
    micro --> execute
    execute[Execute: probes, real runs, mutations,<br/>pinning tests observed red then green] --> ledger[Evidence ledger rows<br/>tsp plan add-evidence writes them,<br/>tsp plan admit replays and pins them]
    ledger --> findings[Findings rows<br/>tsp plan add-finding]
    findings --> check{tsp plan check}
    check -- breach --> execute
    check -- well formed --> gaps{tsp plan gaps}
    gaps -- owed --> execute
    gaps -- nothing owed --> close([Report, and for someone else's PR:<br/>tsp plan export as a PR comment])
```

### Installing and staying current

```mermaid
flowchart TD
    new([New machine]) --> choice{Go toolchain?}
    choice -- no --> bin[one-line installer<br/>checksum verified, installs to ~/.local/bin]
    choice -- yes --> goinstall[go install cmd/tsp@latest]
    bin --> setup[tsp setup<br/>skills into every host, Stop hook into Claude]
    goinstall --> setup
    setup --> doctor{tsp doctor}
    doctor -- "action required" --> setup
    doctor -- healthy --> use([Ready])
    old([Machine already running<br/>rdd-plus 0.3.x]) --> bridge[rdd-plus update<br/>moves it to the 0.3.20 bridge]
    bridge --> bridge2[rdd-plus update<br/>installs tpp beside rdd-plus]
    bridge2 --> tspbridge[tpp update<br/>installs tsp, points tpp at it]
    tspbridge --> migrate[tsp sync<br/>legacy hooks rewired,<br/>state moved to ~/.config/tsp]
    migrate --> doctor
```

Staying current later is one command, not a reinstall: binary users re-run the one-liner, and Go users
run `tsp update`.

## Install

### Linux (no Go required)

```sh
curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh | sh
```

Or with wget:

```sh
wget -qO- https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh | sh
```

The installer downloads the latest Linux release binary for amd64 or arm64, verifies its SHA-256,
installs it to `~/.local/bin`, prints its version, and runs `tsp setup`. It prints the exact PATH
line to add to `~/.profile` if needed. Downloads require curl or wget, tar, and sha256sum (or shasum).

| Environment variable | Default | Purpose |
|---|---|---|
| `TSP_VERSION` | latest release | Pin a release, for example `v0.7.0` |
| `TSP_INSTALL_DIR` | `~/.local/bin` | Choose the binary directory |
| `TSP_NO_SETUP` | `0` | Set to `1` to skip setup |

When piping to sh, pass variables to sh, for example:

```sh
curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh | TSP_VERSION=v0.7.0 sh
```

Requirements: the binary needs git; Python 3/pytest, Node.js, and Cargo are needed only for the
suites they run. Go is required only for the Go installation/update path below. On a minimal image,
install them first, for example `sudo apt-get install -y curl git ca-certificates` (Debian, Ubuntu)
or `sudo apk add curl git` (Alpine).

`tsp setup` installs the skills into the agent hosts it finds (Claude Code at `~/.claude`, Codex at
`~/.codex`, Gemini CLI at `~/.gemini`, Anti-Gravity at `~/.gemini/antigravity`, OpenCode at
`~/.config/opencode`), so install your agent first. A `~/.gemini` that holds only Anti-Gravity's
tree is agy, not the Gemini CLI, and setup does not install a second copy for a host that is not
there. With none of them present setup exits 1 and says so; the binary stays installed, and
running `tsp setup` again after installing the agent finishes the job. Pi is never discovered: Pi
users also run `tsp sync --hosts pi` to install the Pi extension.

```mermaid
flowchart LR
    setup[tsp setup] --> scan{Which hosts exist?}
    scan -- "~/.claude" --> claude["Claude Code<br/>skills + Stop hook"]
    scan -- "~/.codex" --> codex["Codex<br/>skills"]
    scan -- "~/.gemini" --> gemini["Gemini CLI<br/>skills"]
    scan -- "~/.gemini/antigravity" --> agy["Anti-Gravity<br/>skills"]
    scan -- "~/.config/opencode" --> oc["OpenCode<br/>skills"]
    scan -- none --> stop["exit 1<br/>nothing installed: no host found"]
    pisync["tsp sync --hosts pi"] --> pi["Pi<br/>/tsp extension, never discovered"]
```

Binary users: re-run the Linux one-liner to update. `tsp update` still uses `go install`; without
Go it prints the command to run instead of installing.

### With Go

The module declares Go 1.26; Go 1.21+ toolchains fetch it automatically with `GOTOOLCHAIN=auto`.

```sh
go install github.com/alesierraalta/tsp/cmd/tsp@latest
tsp setup     # sync, then doctor's checks, then one line saying tsp works (exit 0) or what is left
```

If `tsp` is not found, run `"$(go env GOPATH)/bin/tsp" setup` and add the PATH line it prints.

`tsp setup` is the one-step path: it runs the same sync as `tsp sync`, the same checks as `tsp doctor`
against the directory it just wrote, and ends on `tsp is installed and working: <N> skills in <hosts>,
Stop hook wired to <binary>` with exit 0. A failing sync (including a machine with no host yet) stops it
with sync's exit code; a doctor problem ends it on `setup: not finished:` naming that problem, with exit 1.
When the binary's directory is not on `PATH` it prints the exact `export PATH=...` line to add; that is a
warning, not a failure, because the Stop hook calls the absolute path. Run it from the binary you intend
to keep: the hook records the path of the binary that ran it.

### Modes: `setup` and `doctor` share `--mode auto|standalone|gentle`

Run the mode you mean; it is resolved before any work runs, so a mode this build cannot honor stops
at the flag instead of reporting under another contract:

```sh
tsp setup                      # auto: standalone, gentle only with a verified Gentle signal
tsp doctor --mode standalone   # always the standalone contract
tsp doctor --mode gentle       # refused (exit 2, "pending integration") without that signal
tsp doctor --mode turbo        # refused (exit 2) naming auto, standalone, gentle
```

| `--mode` | Runs under |
|---|---|
| `auto` (default) | `gentle` when the verified Gentle signal is active, `standalone` otherwise — so outside the Pi extension `auto` is standalone, even with gentle-ai installed |
| `standalone` | always standalone |
| `gentle` | gentle under that same signal; otherwise refused as `pending integration` (exit 2) |

The only signal `auto` and `gentle` accept is `TSP_GENTLE_OBSERVATION=pi-session-gentle-active`, and
only in the environment of the single `tsp doctor` child the Pi extension spawns (through
`execFile`'s env — no `process.env` mutation, no file), so it is process-scoped. The pre-rename
`TPP_GENTLE_OBSERVATION` is read only while the TSP variable is absent, and an explicit invalid TSP
value fails closed. It is a session UX observation, not authentication or security authority: any
process can set an environment variable, nothing here verifies identity or trust, and it may steer
only which mode this process selects and reports — never anything else.

Step by step, for a person who wants to see each part:

```sh
tmp=$(mktemp -d)
tsp sync --config-dir "$tmp/cfg" --dry-run     # rehearse: the plan, writing nothing
tsp sync --config-dir "$tmp/cfg"               # rehearse into a throwaway Claude directory
tsp doctor --config-dir "$tmp/cfg"             # must exit 0 with verdict: healthy
tsp sync      # installs skills into every discovered host; wires the Stop hook only for Claude
tsp doctor    # verifies the install and lists optional capabilities
```

To prove the hook answers without waiting for a real session, hand the gate the payload its host would.
In a throwaway git repository:

```sh
printf '%s' "{\"session_id\":\"install-check\",\"transcript_path\":\"$tmp/transcript.jsonl\",\"cwd\":\"$tmp/repo\",\"hook_event_name\":\"Stop\",\"stop_hook_active\":false}" \
  | TESTING_GATE_LOG="$tmp/gate.jsonl" tsp gate
```

It exits 0 and leaves one line in `$tmp/gate.jsonl` reading `"skipped":"session_plan_unbound"`: with
no `tsp bind` for that session the gate audits nothing and prints no Stop payload — the answer every
unbound session gets. The gate always exits 0: it grades the turn and never breaks it.

`sync` installs the embedded skills into every host it finds: `~/.claude/skills`,
`~/.config/opencode/skills`, `~/.gemini/skills`, and `~/.codex/skills`. Discovery never offers Pi —
the Pi extension is the explicit `--hosts pi` opt-in described below. The Stop hook is wired only
where its transport is known—Claude Code's `~/.claude/settings.json`; OpenCode, Gemini, Anti-Gravity, and Codex
receive skills but their transports are documented rather than wired. Claude's sync merges into
`~/.claude/settings.json`: every existing hook and setting is preserved, the gate is added once,
and running it again changes nothing. A file modified after tsp installed it is not replaced
by default; pass `--force` to replace it after tsp snapshots the edited file in the central
backup store described below. tsp reads the author from `SKILL.md` frontmatter `metadata.author`,
falling back to a top-level `author`; a UTF-8 BOM, leading blank lines, delimiters with trailing
spaces, inline `#` comments and quoted values are all accepted, and a folded or literal block
scalar counts as no author. A same-named skill whose author is non-empty and differs from tsp's
embedded skill (compared trimmed and case-insensitively) is treated as another tool's skill, even when
`state.json` records that tsp installed it earlier: the author is evidence about who owns the
directory now, so it wins over an older record (another tool replaced tsp's copy). It is reported
as `<name>: another tool's skill (author <author>), left alone`, is never replaced (even with
`--force`), is not counted as `modified since install` in the hosts block (the block counts it as
`N another tool's skill` instead), and does not make `tsp doctor` unhealthy; `tsp uninstall` leaves
the whole directory alone too, with or without `--force` or `--orphans`. To switch to tsp's copy,
remove the other tool's directory and run `tsp sync`. When `state.json` records that tsp installed
the skill earlier, the line carries a suffix explaining the situation: `<name>: another tool's skill
(author <author>), left alone; tsp installed it earlier: remove the directory and run tsp sync to
restore tsp's copy` (the same text in `tsp sync`, `tsp sync --force` and `tsp doctor`), so a user
who renamed the author learns why updates stopped. A `SKILL.md` with no `author` field is not
foreign: it stays subject to the normal rules, so an unrecorded copy is backed up and replaced by
`sync`, and a recorded copy edited on disk reads `modified` in `sync` and
`installed, differs from the embedded version` in `doctor` (replaced only with `--force`, after a
backup). Edit skills in `assets/skills` in the repository, never in an installed copy: an edit made
on disk is skipped by sync and replaced by `--force`, so nothing else holds it. `tsp doctor` counts
the skills that no longer match the build and names the remedy. It also reports the Pi host's
extension state by content and `pi --version` against the tested 1.5.0, so an extension that is
present but older reads as `stale`, not healthy. A path under the skills directory that sync cannot read, or a symlink
back to an enclosing folder, is reported once as a user path and left alone; an unreadable skills
directory itself still aborts the run. An unparseable `settings.json` aborts the run before anything is
written. Use `--config-dir` to target another Claude directory, `--hosts` to narrow installation,
and `--dry-run` to see the plan. Without an explicit `--config-dir`, commands resolve the directory
in this order: `CLAUDE_CONFIG_DIR`, then `PI_CODING_AGENT_DIR`, then `~/.claude`; empty values are
ignored, and a ledger that lives under a different directory is reached with `--config-dir`.

### The Pi extension (opt-in)

The TSP core is shared: the Pi extension is a thin adapter over the same binaries — `/tsp check`,
`/tsp feedback --summary`, and `/tsp doctor` run the CLI documented here, and
`/tsp last` shows in full what the chat shortened. It adds no skills and
duplicates nothing of Gentle's: ODD, Engram memory, and the review lifecycle remain Gentle's
(gentle-ai / gentle-pi), and the extension never calls review authority.

| Command | Behavior |
|---|---|
| `tsp sync --hosts pi` | The explicit opt-in, and the only way Pi is ever installed — discovery never offers it. It installs the `tpp` extension component at `~/.pi/agent/extensions/tpp/index.ts`, the path Pi loads, and the embedded skills at `~/.pi/agent/skills/`, the skill root Pi discovers on a normal request (it wins over a same-named skill in `~/.agents/skills`). A pi-only sync writes no hook settings. Once the extension is installed, `tsp doctor` reports Pi skills that are missing or differ from this build. |
| `tsp setup --hosts pi` | Refused as a usage error (exit 2): setup's install and doctor pass are Claude-centered; only `sync` accepts `pi`. |
| `tsp doctor` | Checks the selected Claude config directory — skill drift, hook wiring per host, capabilities — and names the stacks in the current repository with the tools each one needs but this machine cannot run. When `.pi` exists in the home holding the selected config directory it also reports the Pi host's extension by content — `absent` (not installed), `up-to-date`, `stale`, `broken` (no `export default`) or `unreadable` — with the command that restores it, and `pi --version` beside the 1.5.0 this build was tested with; the line never reads a file that merely exists as up-to-date, and an extension that is there and wrong (stale, broken, unreadable) fails the verdict instead of leaving it healthy. |
| `tsp repair` | Re-syncs the managed skills and re-wires Claude's Stop hook, and re-syncs a `stale`, `broken` or `unreadable` Pi extension; an absent extension is the opt-in default and stays absent. |
| `tsp uninstall` | Removes an unrecorded Pi extension that matches the shipped copy; one that differs is refused without `--force`, which snapshots it to the backup store first. |

Load the extension (`pi --extension <path>/tsp.ts`, or let Pi load it from
`~/.pi/agent/extensions/`) and Pi gains a native `/tsp` command; `/tpp` remains the compatibility alias. After a run that edited source code, the extension asks the scoped check (`tsp check --json --paths`, one flag per path, `--since` the commit the turn started from, so a work unit committed before the turn ended is still answered for) what that source owes and who decides: `none` ends the turn in silence, `required` runs the test-strategy skill on its own, and only `ask` shows the question "¿Quieres hacer TSP?" in the chat — a plan target open from earlier work, or a run that only wrote a report, asks nothing; "Sí" runs the same thing and "No" is remembered for those files (details in `assets/hosts/README.md`, policy in [Who decides when TSP runs](#who-decides-when-tsp-runs)). The run itself is not the chat's: both paths spawn one bounded child Pi (`pi -p --mode json`, an explicit tool allowlist, the installed test-strategy skill and no ambient one, its own worktree as `cwd`, a wall-clock timeout, and the session's environment minus secrets and foreign git state), and the parent then runs `tsp redcheck --json --since` and `tsp check --json --since` for itself — never reading the child's prose — and sends one bounded summary (tests added, witnesses, witnesses on new code, verdict, open findings) plus any pending question it interrupted; it books the branch's round with `tsp findings record` and clears the status line. Dependency trees (`node_modules/`, `vendor/`, `.venv/`, `venv/`, `site-packages/`, `dist-packages/`, and `__pypackages__/`) are excluded from production source and tests. Test files never trigger it (`*.test.*`, `*.spec.*`, `x_test.go`, `test_x.py`, `x_test.py`, and anything under `tests/`, `__tests__/`, `testdata/`, `e2e/` or `spec/`), nor does a TSP run or a loop's fix run, an aborted run, a delegated subagent session (`GENTLE_PI_AGENTS_CHILD=1`), or a repository with `.no-testing-gate`. A session without a UI is never asked: a `required` verdict reaches the agent as one continuation at the actionable boundary, and with the automatic run on that run starts; the loop that follows it (fix / round / record, and the commit request that unlocks it) is a separate opt-in, `tsp feature enable headless-loop` — off by default because it costs more model turns — capped at twice the loop's round limit, and with it off a headless session stops after the TSP run. Because the loop judges commits and refuses an uncommitted tree, a headless session that left its tests uncommitted is asked to commit them (with the fix they pin, naming only the change's tests and tracked source), once per settle, and a request the agent did not answer ends the loop; the headless loop also stops after twice its own round bound (ten when its answer carries none) of fix/round/record/commit continuations, and records on the session why it stopped. A headless run keeps the loop's answer as a `tsp-loop` session entry and any failed review as a `tsp-loop-error` entry (command, exit code, tail of the output), since it has no status line or chat to read them from. A TSP run is one whose agent loads the installed test-strategy skill, or whose prompt is exactly "haz el TSP"; a message that only mentions tsp, or reading the repository's own copy of the skill, is not one. The loop's own fix, round and feedback messages count only as the exact text the extension sent, so a user's message that merely starts like one is the user's own. When a TSP run ends, the extension runs `tsp findings record` and then `tsp findings next --json`, shows the review, the answer and its notes in the chat (a session without a UI takes the same decision and renders none of it), and drives the loop: `fix` sends the agent the findings to settle ("The TSP loop found defects to settle.") and asks `next` again when that fix run ends, and a fix run that leaves the same answer over the same tree ends the loop with a warning instead of sending the same fix again; `tsp` sends "haz el TSP — round N …", a round aimed only at what the last fix changed; `done` and `stop` end the loop with a notice that asks the agent to tell the user what the run found, what it changed, and what remains (see [Loop until the change converges](#loop-until-the-change-converges)). A `tsp` without `findings next` (its answer is the subcommand's usage text) falls back to `tsp findings check`; a `next` that fails to judge — a diagnostic, or no answer at all — is shown as an error rather than read as that fallback, so a crashed judgment never ends the loop in silence. Each TSP run is still followed by the template `tsp feedback --template` prints, asking the agent to record its feedback on that run with `tsp feedback --file`, so each TSP run in Pi is asked for a report `tsp feedback --summary` and `--pending` read back; the loop's next message waits until that feedback run ends, an aborted turn or the user's own message drops it, and whether the agent submits the report is not checked. A TSP run the session delegated to a child Pi is asked for too: a subagent (`GENTLE_PI_AGENTS_CHILD=1`) has nobody to answer, so instead of asking it leaves one record under `$PI_CODING_AGENT_DIR/tsp/delegated-runs/` named after the session that owns the chat and the run (`<parent session>~<child session>.<run id>.json`, one per run of that child, the `~` being a character no id can hold so an owner is read exactly and never as a prefix of a longer id), and the session that owns the chat — told which session it is by `GENTLE_PI_TSP_PARENT_SESSION`, which that session puts in its own environment for the processes it spawns — asks with this same `tsp feedback --template` request the first time an interactive settle finds that record, and with nothing else: the child ran and booked its own run in its own worktree, so the parent is sent no review, no fix, no round, no commit request and no closing line for it. The record is dropped only once that request has gone out — or in that same turn, without any request, when the agent submitted the report itself, because that report already answers it — so a headless settle leaves it for the interactive settle of the same session, a `tsp` that cannot print the template leaves it for a later one, and with the `feedback` feature off it is dropped without being remembered, so switching feedback back on offers the runs that follow instead of an old one; nothing else in the spool can arm anything, because an entry that is not a plain file (a symlink, a FIFO, a device) is never opened and is swept, and so are a record too large to be one (over 4 KiB), one that does not parse, a half-written `.tmp`, a name in the older dot form, which cannot say which session owns it, and another directory's record once it is old enough; a record the reader would refuse is never written in the first place, and a directory in the spool is not a record at all and is left untouched. Nothing is sent while feedback is disabled; a `tsp` that cannot print the template is shown as a warning instead, and the feedback run triggers no review, no TSP question and no further request. Edits made through a shell command are not seen. This was watched in a live Pi 1.3.0 session. `/tsp check` keeps a quoted argument whole, so `/tsp check --suite "npm test"` reaches the CLI as one value. The Pi Stop hook is a separate,
**not verified** surface: its payload contract was read from the pi-hooks package and nobody has
watched it fire here, so merging `assets/hosts/pi/settings.stop-hook.json` into Pi's settings is
ready to test, not working.

While a TSP run, loop turn, or isolated child is active in Pi, the extension kills any new
descendant process whose resident memory exceeds the smaller of 8 GB and half of total RAM
(`TSP_MEMORY_CEILING_MB` overrides it in whole MB above zero); processes that were already
running when the run started, and anything they start, are left alone. This runs on Linux via
`/proc` only; where `/proc` is missing or unreadable, nothing is watched, nothing fails, and
nothing is printed.

### Upgrading from rdd-plus

An existing TPP install moves over with `tpp update` (bridge
`go install github.com/alesierraalta/tpp/cmd/tpp@v0.5.1`), which installs `tsp` and points `tpp` at it.

TSP was previously called tpp (test planning process), and rdd-plus until 0.4.0. The old names keep working, and the new
ones win when both are present:

- An rdd-plus 0.3.x install reaches tpp through `rdd-plus update`: the 0.3.20 bridge release installs
  `tpp` beside it. Then use the TPP bridge above and run `tsp`.
- `tsp sync` rewrites legacy Stop hooks wired to `"<dir>/rdd-plus" gate` or `"<dir>/tpp" gate`
  into `"<dir>/tsp" gate`, with no duplicate entry; `tsp uninstall` removes legacy hooks too.
- The first default-root resolution moves an existing `~/.config/tpp` or `~/.config/rdd-plus` tree
  (state, backups, update cache) to `~/.config/tsp`, retaining both old paths as symlink aliases.
  An existing TSP root wins; divergent legacy roots are not merged, and a failed move leaves the old root in use.
- `.tsp.json` is the canonical repository declaration; `.tpp.json` and `.rdd-plus.json` remain
  read-only legacy names. Its optional `gate` key — `ask`, `always` or `never` — decides whether a
  finished change runs TSP on its own, asks, or stays quiet (see
  [Who decides when TSP runs](#who-decides-when-tsp-runs)). If any two or three are present, tsp refuses them even when contents match.
  No declaration file is automatically renamed, deleted, merged or rewritten.
- `TSP_UPDATE_BASE_URL` is canonical for the update check; `TPP_UPDATE_BASE_URL` and then
  `RDD_PLUS_UPDATE_BASE_URL` are legacy fallbacks while the newer name is unset. `RDD_PLUS_HOME` is read when
  `TSP_HOME` and `TPP_HOME` are unset.
- The OpenCode snippet and Pi's settings hook are copies, not managed files: re-copy
  `assets/hosts/opencode/tsp.ts` and the `tsp gate` hook from
  `assets/hosts/pi/settings.stop-hook.json`. The Pi extension is different: `tsp sync --hosts pi`
  manages `~/.pi/agent/extensions/tpp/index.ts` and the skills under `~/.pi/agent/skills/`.

### State and safety

Keep the local state at `<config root>/state.json`; the default is `~/.config/tsp/state.json`.
`TSP_HOME`, then `TPP_HOME`, then `RDD_PLUS_HOME` selects an explicit root. It records installed
hosts, components, and files. Keep it local-only.
Feedback reports and their private review-cursor sidecar live under the selected
`<config-dir>/telemetry` (default `~/.claude/telemetry`); `--config-dir` selects this store, separately
from TSP_HOME's local installation state. Classify paths as managed (installed by tsp), modified-by-the-user (never overwrite without
`--force`; always snapshot first), or foreign (never write or delete). Store backups at
`<config root>/backups/<timestamp>/{manifest.json, files/…}`.

Opt into feedback with `tsp feature enable feedback`. Use `--preview` to see one anonymized
record and the two local-only files never publishable. While feedback is off, `tsp feedback --file`
refuses and the Stop hook stops offering it. The publish guard (`publish-guard`, on by default on
Unix; no-op on Windows) installs a session-local POSIX `sh` `git` wrapper under
`<state root>/git-wrapper/<hash>/git` (one directory per configuration, embedding the `tsp` path
and whether Gentle was observed) and places that directory first on the Pi session's `PATH`. Before
any `git push` or non-builtin subcommand (potential alias), it runs `tsp findings push-guard -- <git-args...>`,
blocking uncovered or unverified commits when TSP is required (exit 1) and printing one warning
line otherwise (exit 0); common built-in commands exec the real `git` unchanged. Toggle it with
`tsp feature disable publish-guard` / `tsp feature enable publish-guard`. Known limits: invoking
`git` by absolute path (such as `/usr/bin/git`), `env -i`, `git subtree push`, `git send-pack`,
pushes made from a git hook (git prepends its own exec directory to `PATH`), pushes outside the
session, and Windows. The first `tsp feedback --pending` establishes a baseline
now at that exact report snapshot, so existing reports are not treated as pending. Later calls show
appended reports and one exact snapshot token; review the full batch before acknowledging that token
with `tsp feedback --mark-reviewed <token>`. Reports appended after that snapshot remain pending.
`tsp feedback --summary` is all-history and cursor-neutral. Opt into the headless loop with
`tsp feature enable headless-loop`: without a UI, a TSP run then keeps going (fix, round, record, and the commit
request) up to twice the loop's round limit. It is off by default because the hard23 A/B read flat recall at +91%
cost. Opt into the one-time second pass with `tsp feature enable second-pass`: after round 1 of a loop,
`tsp findings next` answers `tsp` once over the unchanged code (listing the open recorded witnesses, and up to 40 source
files of the branch's change, or of the repository when the branch changes none, that no finding names) before asking for
any fix and also when round 1 found nothing. It stays off by default: it pays off in large changes that hide several
defects, costs about twice as much and leaves more tests to discard; on changes inside a large project it caught 50
of 72 defects against 30 with one pass at 1.8 times the cost, so it is recommended for large changes (see [docs/measurements/second-pass.md](docs/measurements/second-pass.md)). Opt into usage telemetry with `tsp feature enable telemetry`: tsp then appends one local JSON line per
run and per host report to `<state root>/telemetry/events.jsonl` — counts, durations, versions, flag names and
salted pseudonyms, never code, prompts, finding text, flag values, positional arguments or paths. It is off by
default, and while it is off nothing is written and no telemetry directory is created. The envelope, every
field, the closed input a host may send, and the no-content rule are in [docs/telemetry.md](docs/telemetry.md).
The interactive TUI now exists as `tsp tui`, and the lifecycle commands `update`, `uninstall`, `restore`,
and `repair` are documented in the Commands table below.

## Commands

Every command in this table also has a caller that is not a human — a host hook, a CI step, a script,
or a later release. What that caller may rely on, and what changing it costs, is the contract in
[docs/compatibility.md](docs/compatibility.md): the stable command and flag names, the exit codes, the
`--json` documents and their additive-only rule, the repository declaration, the environment variables,
the legacy aliases and durable payloads, and the deprecation schedule that protects them.

| Command | What it does |
|---|---|
| `tsp gate` | The Stop hook. Reads the hook payload on stdin, logs one line, and audits the plan and run named by this session's binding — stays silent without an exact binding. Always exits 0. |
| `tsp bind --session <id> --path <plan> --run <slug>` / `tsp bind --unset --session <id>` | Stores or removes this session's Stop-gate binding outside the repository: a 0700 directory beside the gate log, one 0600 file per (canonical worktree root, exact session), named by a hash. |
| `tsp setup [--hosts <a,b>] [--config-dir <dir>] [--mode <m>]` | Installs and verifies in one step: the same sync as `tsp sync`, the same checks as `tsp doctor` on the directory it wrote, and a PATH check that prints the `export PATH=...` line when the binary's directory is missing. `--hosts` accepts only discovered skill hosts — `pi` is a usage error here; only `sync` accepts it. Ends on `tsp is installed and working: ...` with exit 0, or reports the sync/doctor failure. |
| `tsp sync [--dry-run] [--force] [--hosts <a,b>]` | Installs the embedded skills into discovered hosts and wires Claude's Stop hook. `--dry-run` prints the plan and writes nothing; `--force` replaces modified managed files after snapshotting them. `--hosts` narrows to the named hosts; naming `pi` is the only way the Pi extension is installed (see [The Pi extension](#the-pi-extension-opt-in)) and installs only that file. Idempotent. |
| `tsp doctor [--mode <m>] [--config-dir <dir>] [--json]` | Reports installed skills (and whether they drift from the embedded version), whether the hook is wired, and which optional tools are on PATH with what degrades without each — against the selected Claude config directory. When `.pi` exists in the home holding the selected config directory it reports the Pi extension by content (`absent` (not installed), `up-to-date`, `stale`, `broken`, `unreadable`) with the restoring command, and `pi --version` against the tested 1.5.0, so the host line reports the extension's state by content, never its existence, and a `stale`, `broken` or `unreadable` extension fails the verdict instead of leaving a healthy report beside a wrong host. `--mode` per [Modes](#modes-setup-and-doctor-share---mode-autostandalonegentle); `--json` for machines. Exit 1 when git, a skill, the hook, or a Pi extension that is there and wrong is missing, 4 the `--json` document could not be written. |
| `tsp status [--json]` | Reports local installation state, features, and available version — the cached result after `update` has checked, or `unknown (no update check yet)` before the first check. |
| `tsp feature list\|enable\|disable <id> [--preview]` | Lists or toggles optional features; preview without changing state. |
| `tsp feedback [--template | --file <path> | --summary | --pending | --mark-reviewed <token>] [--config-dir <dir>]` | Records or reads local run feedback. `--summary` is all-history and cursor-neutral, and ends with the pending count since the review cursor (zero before the first `--pending` baseline); `tsp status` prints the same count only when it is above zero. The first `--pending` call establishes a baseline now at the current snapshot; later calls print pending reports, the snapshot total, and one exact snapshot token. Review the full batch before acknowledging that token; reports appended after that snapshot remain pending. The cursor is a private sidecar under the selected feedback telemetry directory. |
| `tsp telemetry record` | Reads ONE host event as JSON on stdin and keeps it in the local usage ledger as kind `host_run` (see [docs/telemetry.md](docs/telemetry.md)). The shape is closed: an unknown key, free text, a negative count, an out-of-bounds `tools` or `per_turn`, or trailing data is refused with exit 2 and nothing is written. Validation runs even while the `telemetry` feature is off; a valid event is then accepted and the ledger is not created. A telemetry write never changes a command's exit code or stdout — a failure costs exactly one `tsp telemetry:` stderr line. |
| `tsp telemetry stats [--json]` / `tsp telemetry export [--format jsonl\|csv]` | Reads the usage ledger back: per tsp and skill version, command counts, nonzero-exit rates, p50/p95 durations, check decisions, blocked rate, host tokens, prompt-cache hit, turns and tool calls per run, and tokens per pinned red test; or exports every event verbatim or as flattened CSV for correlation elsewhere. Works while the feature is off. |
| `tsp tui` | Interactive menu over the status report, feature toggles (list, enable/disable, preview), and the sync dry-run plan. Needs an interactive terminal on Linux or macOS; elsewhere it refuses and points at `status`, `feature`, and `sync --dry-run`. |
| `tsp update [--check]` | Checks the Go module proxy for a newer release and installs it with `go install github.com/alesierraalta/tsp/cmd/tsp@<tag>` (prints the command when `go` is absent); `--check` only refreshes the offline cache. |
| `tsp uninstall [--dry-run] [--orphans] [--force] [--config-dir <dir>]` | Removes managed assets and unwires the Stop hook; never touches foreign files. Modified content needs `--force` (snapshot first); `--orphans` also removes assets the manifest no longer ships; `--dry-run` writes nothing. An unrecorded Pi extension that matches the shipped copy is removed as a managed asset; one that differs is refused without `--force`, which snapshots it first. |
| `tsp restore [--id <backup-id>] [--dry-run]` | Copies a backup store entry back onto its original paths (default: the latest backup). |
| `tsp repair [--config-dir <dir>] [--dry-run] [--force]` | Brings a broken install back to what `doctor` reports healthy (missing/drifted managed skills and Stop hook re-wire) and re-syncs a `stale`, `broken` or `unreadable` Pi extension; an absent extension is the opt-in default and stays absent. A healthy install is a no-op. |
| `tsp plan` | Writes the plan skeleton, checks the contract, names the breadth still owed, and records one Findings or Evidence ledger row from flags. `add-finding` writes a Findings row and `add-evidence` an Evidence ledger row; each refuses a row the checker would reject, and `add-evidence` never writes `Digest` or `Mode`, which `plan admit --record` pins. `settle` rewrites one existing Findings row in place — its status, witness and reason — and refuses a row the checker would reject. |
| `tsp plan admit` | Reads the plan's Evidence ledger and decides every row. A dry run by default: `--execute` runs each admitted row's one command through `sh -c` twice, so a pin is only recorded over an output that held still, `--sandbox` observes it in a container with the tree mounted read-only and no network (it needs docker; the image is `--sandbox-image`, else `sandboxImage` in the repository declaration, else the alpine default, pulled on first use) and replays a declared `Mutate` edit against a writable copy of the tree, where the command must go red under the edit and green once the file is put back (a cell may hold a survey of edits separated by ` ;; `, each replayed on its own copy; an edit prefixed `~ ` is declared equivalent and must stay green, or the row is refused as `mutation-not-equivalent`; an admitted survey prints `N killed, M equivalent`; an edit whose own text contains ` ;; ` cannot be expressed), a row whose `Expect` cell is `fail` pins a test observed red (only an exit from 1 to 125 qualifies, so a missing command (127) is never pinned as red; a zero exit is refused as `expected-failure-passed`), a zero exit whose output shows a skipped Go test (`--- SKIP:`) or a run where no package had a test to run is refused as `tests-not-run`, a command that fails or times out is refused with the last 20 lines of its output, `--only <ids>` narrows the run, `--timeout` bounds one command, and `--record <ids>` writes the observed digest into the plan together with the mode it was observed in. Exit 1 when a row is refused. |
| `tsp plan export [--path <plan>] [--commit <sha>]` | Prints the plan's Findings as Markdown for a pull request comment: one row per finding with its location, severity, status, pinning test and the evidence that re-observes it (the Admit command, the digest shortened to 12 hex, and `Expect: fail` when declared), headed by the commit covered (default the short HEAD) and the plan's base name, never its directory. Every cell is sanitised like the gaps report's quotes. It never posts: `tsp plan export --path <plan> \| gh pr comment <n> -F -` is the operator's call. |
| `tsp plan import-garak --report <report.jsonl> [--hitlog <hitlog.jsonl>] [--write] [--json] [--path <plan>]` | Reads an NVIDIA `garak` `report.jsonl` (and optional `hitlog.jsonl`) into `Security coverage` rows of kind `attack class` plus one observed `Evidence ledger` row citing the report and its SHA-256 digest. A dry run by default; `--write` appends the rows atomically under the plan lock. Any probe with failures or hitlog entries stays owed (`blocked`, never `covered`), and a clean probe records that a pass means "not found by these probes" rather than proof of safety; `tsp` never runs `garak`. See [docs/garak-import.md](docs/garak-import.md). |
| `tsp feedback` | Records one honest process report about the testing method itself, or reads the reports back. `--template` prints a fillable skeleton, `--file <path>` records it, `--summary` (the default) answers whether the method is earning its keep. |
| `tsp version` | Prints the version. |

Additional commands:

| Command | What it does |
|---|---|
| `tsp check [--cwd <dir>] [--path <plan>] [--since <commit>] [--suite <cmd>] [--suite-runner <runner>] [--json]` | Says what the repository still owes from git, tests, and an optional plan. `--since` also counts the paths a commit range changed, so a work unit that was committed before the check runs is still answered for. `--suite` names the command that runs the changed tests; `--suite-runner` declares the runner it executes, so its per-test report is read instead of the whole run being one result, and only a test a changed test file defines can witness the change. A wrapper's report must name each test with its file, and only `go test` and `pytest` reports do, so a wrapper may declare one of those two; the other names (`node --test`, `jest`, `npx jest`, `vitest run`, `npx vitest run`, `cargo test`) apply only when the `--suite` command already is that runner. tsp never guesses a wrapper's runner. With `--suite`, the tree the suite runs in carries its own git repository, so a wrapper that starts with `git rev-parse --show-toplevel` works there and never touches the operator's worktree, index or branches; a repository the parent environment names is ignored. `--json` prints one verdict object — `decision`, `debt`, `reason`, `exit`, and `open_findings` when the verdict is the plan's (the plan's `## Findings` rows still `open`, as `<id>: <finding>`) — where `decision` is `none`, `ask` or `required`: the policy the repository declares in `.tsp.json` (see [Who decides when TSP runs](#who-decides-when-tsp-runs)). A suite that ran but named no usable per-test outcome keeps those fields and adds `"unjudgeable": true` with `detail`, the cause alone, so it is never mistaken for a plain `ask` while an unreadable repository, a cut run or a suite command that cannot even start keeps its ordinary error and its own text. |
| `tsp check --base <ref>` | The same question for the commit range `<ref>...HEAD`, which is the candidate CI has: the tests are run against `<ref>`'s code, so a test that only passes because the change is next to it pins nothing. |
| `tsp rehearse --base <ref> [--suite <cmd>] [--plan <path>] [--with <ref>]... [--prs] [--json]` | Rehearses how the committed change integrates: it merges the change onto `<ref>`, alone and next to each `--with` ref and, with `--prs`, each open pull request into the same base (listed with `gh`, fetched as `pull/N/head`, the ones touching the change's files first, at most `--max-prs`). Each combination is built in a throwaway worktree, run through the suite, and has the plan's evidence replayed (never recorded), then judged `clean`, `merge-conflict`, `suite-failure`, `refused-evidence` or `unavailable`; a `pr-selection` entry names what was rehearsed and skipped. An uncommitted change, a missing `gh` or a combination that cannot be built is `unavailable`, never clean. The worktrees do not replace the operator's checkout, but are not a sandbox: suite and evidence commands run on the host. The repository's hooks and merge drivers do not run; its checkout filters (Git LFS) do, as in any clone. Rehearse only code trusted for local execution. Exit 0 all clean, 1 a combination broke, 2 nothing broke but something could not be judged, 4 the `--json` document could not be written. |
| `tsp redcheck [--since <rev>] [--suite <cmd>] [--falsify] [--json]` | Runs added or changed tests against HEAD's code to identify defect witnesses. `--since` judges the tests the working tree changed against that commit instead of HEAD, so a test committed with its work unit is still judged against the code before it — the same revision `tsp check --since` reads. `--falsify` also runs them with the working tree's source change as the candidate fix and names each test `witness` (red at HEAD, green with the fix), `wrong_reason` (red both), `pins_nothing` (green at HEAD) or `inverted` (green at HEAD, red with the fix); it saves that source diff to `<git-dir>/tsp/falsify/<UTC timestamp>.patch` and restores exactly those source files to HEAD, never the tests; `--falsify` judges against HEAD only, so combining it with `--since` is a usage error (exit 2), and without `--json` the text names the revision it judged — HEAD, or the commit `--since` names. Without `--suite`, changed tests are grouped by runner — Go packages, Python files under the repository's virtual environment (a symlinked environment is used when it resolves to a virtual environment), and Node files under `node --test` or the package's test runner — and each group is judged with its own runner, results merged into one report; a changed test file with no known runner (such as `.sh`) is listed in `uncollected` with that reason. A file is a test when the repository's path rule says so — tests under `test/`, `tests/`, `__tests__/` or `spec/`, Go/Ruby/JS/TS test names, pytest-named Python files, and test-like shell scripts (`test-*.sh`, `*_test.sh`, `*.bats`) — except documents/data, fixture/snapshot directories, pytest-disabled Python helpers under a test directory (honouring a repository's `python_files` setting), non-test-like shell scripts and Rust `tests/**/mod.rs`. Support files are staged for the tests but never listed in `test_files` or `uncollected`, and JS/TS helpers under a test directory stay tests. A pytest file that fails to collect does not discard the files that do collect: those are judged and the failures are named in `uncollected` with their reason; when nothing can be judged the run fails with exit 2. A run whose changed tests were all skipped fails with exit 2 naming the count and most common skip reason (a mixed run lists an all-skipped file in `uncollected`); a linked worktree without its own Python environment uses the main worktree's at the same relative path and names it when a run fails; a missing Node module is named as dependencies not installed. A Python `ImportError` or `ModuleNotFoundError` for a name or module the base tree does not define and the working tree does define is reported in `new_code`, as Go build failures on new packages are, while its file stays in `uncollected` with its own reason; any other import failure stays uncollected too. When a Go package does not build on the base code because of changed test files the compiler names, but the change itself builds and passes it, those files are set aside (left out, not restored to their old version) and the rest of the package is judged: each is listed in `uncollected` with the compiler's first line, and is neither red nor `pins_nothing`. The package stays in `new_code` when the rest does not build without them, does not pass on the change without them, holds no new test, or when a file to set aside declares `TestMain` or `init`; a file broken on the new code too is never set aside. This costs at most five more runs of the suite (the change's own, three on the base, one control), and applies only to `go test` package suites, not file lists or declared wrappers. `findings record` without witnesses names what was not judged as red or green. `--suite` names the command that runs the changed tests, in the tree being judged, whose git answers about that tree alone; it takes a runner directly (`go test`, pytest, `node --test`, jest and `vitest run`, also through `npx`, or `cargo test`) and declares no runner for a wrapper script, so a wrapper here is one whole-suite result and the changed tests cannot be judged — pass the runner itself, or judge the wrapper with `tsp check --suite-runner`. `--json` prints one JSON object on stdout (`test_files`, `red`, `pins_nothing`, `new_code` — the identifiers, or Python names and modules, the changed tests reference and the base commit does not define, which is why such a package or import is a witness rather than unjudgeable — `uncollected`, `exit`, or `error` and `exit` on failure) instead of text. Exit 0 at least one witness, 1 none, 2 nothing could be judged (a mixed result with one witness exits 0 and with only tests that pin nothing exits 1, while naming the uncollected files), 4 the `--json` document could not be written. Every changed test file is listed; one the run could not judge is also in `uncollected` with its reason (a helper that declares no test is not), and nothing judged exits 2. A JavaScript test file that imports a module or export the change adds is named in `new_code`. A test git ignores is never a witness on its own: it is in `uncollected` as not covered, and `findings record` leaves it out of the round and names it. A changed file that only a custom `python_files`, jest or vitest pattern may select is named in `uncollected` and not judged. A test name an ignored file may also hold takes its verdict from a run without the ignored files. |
| `tsp mutate [--base <ref>] [--fail-on-survivors <n>]` | Mutates the production source the change touched and reports the mutants no test kills; the engine (gremlins) stays external, the scope, budget and gate stay here. Exit 0 no survivor at the threshold, 1 survivors, 2 nothing measured, 4 the `--json` document could not be written. |
| `tsp replay --before <cmd> --after <cmd> [--recording <file>] [--intended <file>] [--normalize <re>]...` | Runs every recorded real input (one JSON object per line; `--recording`, or `"recording"` in `.tsp.json`) against the previous and the changed version and judges each: `same`, `intended` (the requirement names it in `--intended`), `unrequested`, `intended-missing`, or `unavailable` (a version could not answer, no recording source is declared, or a noise pattern left no payload). `--normalize` removes instrument noise only. Exit 0 no unrequested difference, 1 an unrequested difference or a missing intended change, 2 nothing could be judged, 4 the `--json` document could not be written. |
| `tsp matrix --suite <cmd> [--env name=path:<bin dir>\|name=docker:<image>]...` | Runs the suite in every environment the project declares (`--env`, or `"environments"` in `.tsp.json`) and reports each one's runtime and `pass`, `fail` or `unavailable` (it could not be provisioned or could not start the suite). Reads the declared range from `package.json` `engines.node` or the `go.mod` `go` directive and owes its minimum: when no environment runs it, the matrix is `unavailable`. One environment runs once and the matrix is `not applicable`. A `docker:` environment runs without network on a read-only mount; nothing changes the operator's toolchain. Exit 0 every environment passed, 1 the suite failed in one, 2 one could not run or the minimum ran nowhere, 4 the `--json` document could not be written. |
| `tsp impact --base <ref> [--checked <file>]` | Lists what depends on the symbols the change touches since `<ref>` (the function around every changed Go, JavaScript/TypeScript or Python line): every caller, the ones the diff did not touch first (`unchanged`), then public ones; test files are never dependants. Callers come from the project's CodeGraph index when it has one, else a whole-word text search, and the report names which. `--checked` names the dependants already probed (`path:name`; a bare name only when unique), and the report lists checked and unchecked apart. Exit 0 every dependant checked, 1 some unchecked, 2 the change or some symbol's callers could not be read, 4 the `--json` document could not be written. |
| `tsp ci [--workflow <file>] [--runs <n>] [--json]` | Reads the last runs of a GitHub Actions workflow through `gh` and says why it is slow: the run where it became slower and the job behind it, the job that decides the wait, a step that stalls at times, and commits run twice. From the last three logs of the deciding job it also names a test that takes a fifth of it or more, a cache that is never restored, and one restored while the packages are downloaded anyway. A log cannot say whether a slow test works or waits, and many runners print no time per test: then it says so. It only reads. With fewer than 20 runs it says that it cannot tell. Exit 0: read; 2: it could not be read |
| `tsp ci compare --before <runs> --after <runs> [--workflow <file>] [--json]` | Says whether a change made CI `faster` or `slower`, or that it `cannot tell`. `<runs>` are run numbers or branches, separated by commas, and every attempt counts: run the same commit again to have more. It shows every time, how often runs of the same CI would differ as much, the attempts that failed or were cancelled, and whether the runs before come from unusually slow days. Each side needs 4 runs. Exit 0: faster or slower; 1: it cannot be told; 2: it could not be read |
| `tsp scan [--base <ref>] [--sarif <report>] [--level <l>]` | Brings a scanner's real findings into the change: runs gitleaks when installed and semgrep beside it when it is too, or reads any SARIF report, keeps only the files the change touched, and gates at `--level` (default `warning`). Exit 0 nothing at that level, 1 findings, 2 nothing scanned, 4 the `--json` document could not be written. |
| `tsp findings record\|check\|next\|coverage\|verdict` | Records defect witnesses, checks their state at the next review, answers what the TSP loop owes next, reports whether the last round covers the committed production diff at HEAD (listing uncommitted production files separately), or records a verdict. |
| `tsp probe env [dir] [--json]` | Reports undelivered environment settings (read-only). |
| `tsp probe quality [--cwd <dir>] [--base <ref>] [--max-complexity N] [--dup-window N] [--max-function-lines N] [--max-file-lines N]` | Reports complexity (Go), function length (Go exact, other source languages heuristic), file length (all source languages), and copied blocks (all source languages) inside the lines a change touches, and names what it cannot measure. Exit 0 clean, 1 findings, 2 nothing measurable, 4 the `--json` document could not be written. |
| `tsp probe arch [--cwd <dir>] [--base <ref>] [--rules <file>]` | Reports the import edges a change added that `.tsp-arch.json` refuses, and refuses a rule naming a layer by a selector that matches no path here, so a vacuous rule is unmeasurable instead of clean. Exit 0 clean, 1 findings, 2 nothing measurable, 4 the `--json` document could not be written. |
| `tsp probe surface [--cwd <dir>] [--base <ref>] [--json]` | Lists, for the Go, JavaScript/TypeScript and Python functions a change touches, each input and its origin, the sensitive sinks reached, and whether a guard appears between them, with an empty verdict for the model; heuristic rows say so in their `fidelity` field. Exit 0 no unguarded rows, 1 unguarded rows, 2 nothing measurable, 4 the `--json` document could not be written. |
| `tsp plan upgrade [--run <slug>] [--path <path>]` | Upgrades a plan to the current contract. |
| `tsp bench adjudicate` | Records or shows decisions for finding rows; undecided rows stay pending. |

## Who decides when TSP runs

A change that owes a test is not automatically a run. The repository decides, and the check reports
that decision:

| `.tsp.json` `gate` | Decision | What a host does |
|---|---|---|
| `never` | `none` | Nothing. The debt is still named in the check's text and in `--json`'s `debt`, so a report can show it. |
| `always` | `required` | Runs TSP without asking. |
| `ask` | `ask` | Asks the human, once, naming the debt. |

Without a declaration the runtime decides: a verified Gentle session (`TSP_GENTLE_OBSERVATION`, set by
the Pi extension and only under a live Gentle session) is `required`, because that harness exists to run
the discipline; anywhere else the decision is `ask`, because nothing there can authorize a run on the
human's behalf. The exit follows the decision — `required` and `ask` both exit 1, `none` exits 0 — so a
Stop hook, a CI step and an interactive host all read the same verdict. A request the check cannot
answer (a `--since` that does not resolve, a declaration it cannot read) exits 2 and is never reported
as a debt.

`never` is the repository saying the discipline does not apply here; `.no-testing-gate` says the same
for the older Stop gate and the offer. `always` is the repository saying it does, which is what a
harness already spends its turns on.

`never` turns every debt into exit 0, and one the check could not judge is a debt like any other: `--json`
still prints `"unjudgeable": true` with the cause alone in `detail`, and `debt` reads the line `ask` would
print. What changes is the gate's answer, not the cause: `decision` is `none`, `exit` is 0, and `reason`
names the declaration that decided it (`gate never is declared in .tsp.json`), so a host that reports what
could not be judged still reads it from the verdict rather than from the exit.

## How the gate decides

At the end of every turn the gate audits only when all of these hold:

- the working directory is inside a git repository with at most 20 000 status entries (a home
  directory has hundreds of thousands; a project never does);
- the repository has no `.no-testing-gate` file at its root;
- the turn is not already continuing because of a previous Stop hook;
- this session carries an exact binding — `tsp bind`'s stored record or the binding environment —
  naming this session, this worktree, a plan and a run; the worktree's `.tsp.json` declaration, a
  working-tree entry and a fresh source mtime are never a substitute;
- `test-strategy` or `exploit-testing` was actually invoked in this session (a name in the
  available-skills listing does not count; a Skill call or a read of its `SKILL.md` does).

Without the binding the stop is silence with `session_plan_unbound` in the telemetry: the gate
never derives authorship from mtimes and never asks another chat's session to run the discipline.
When the audit runs, the feedback names the surfaces the bound run left unexamined. It is a
reminder, not an approval gate.

Telemetry: every decision appends one JSON line to `~/.claude/telemetry/testing-gate.jsonl`
(override with `TESTING_GATE_LOG`), so the invocation rate is measurable over time. Its `repo`, `session`
and `plan` fields are pseudonyms, not names.

### Verifying a change blindly

The writer is the worst judge of its own tests: a session that wrote a test believes it. `tsp verify`
freezes the candidate in a throwaway read-only worktree and asks a **second** session what the first
one's tests actually prove, with no path to the writer's conversation. The second session gets five
documents — the diff, the plan, the `check` output, the `redcheck` output, and the task — and answers
with a verdict document only.

```
tsp verify --session-cmd "claude -p 'read the package and write verdict.json'" --task "what I was asked to do"
```

| Verdict | Meaning | Exit |
|---|---|---|
| `pinned` | the tests fail on the code the change started from and name the defect | 0 |
| `unpinned` | the tests pass on that code, so they pin nothing | 1 |
| `insufficient` | the change cannot be judged from what was handed over | 1 |

`--json` prints that report on stdout; a document that could not be written there exits 4, whatever
verdict it carried.

An unusable answer is never published: a malformed `verdict.json`, an unknown verdict word, a finding
without a file, a positive line, a claim and evidence, or `unpinned` with no findings at all all exit 2
— *a rejection without evidence is an opinion*. The published artifact is `.tsp-verify.json` beside
the package, which names the base commit and records `blind: true`.

**The RDD flow uses the same artifact.** If your harness already freezes the candidate and admits a
verdict (gentle-ai's receipt-driven review does), there is no reason to run a second model:

```
tsp verify --publish <package dir> --base <commit the verdict is about>
```

TSP reads the host's `verdict.json` with exactly the rules it applies to a session it ran itself, and
publishes the same `.tsp-verify.json`. One judgement, one artifact, two ways to obtain it; neither flow
needs the other installed.

### What the tests do not kill

`tsp verify` says whether the tests pin *the* defect. `tsp mutate` says where the change is unpinned
at all: it mutates the production source the change touched and reports every mutant the tests fail
to kill. The engine is external and per stack — [gremlins](https://github.com/go-gremlins/gremlins)
for Go today — and the harness owns the four things a project should not have to relearn: the scope is
the changed packages, the budget refuses a change too wide to pay for *before* the expensive run, the
result is normalized to `file:line`, and the gate is the survivor count rather than the engine's own
efficacy percentage.

```
tsp mutate --base origin/main            # the commit range CI has
tsp mutate                                # the working tree
```

| Exit | Meaning |
|---|---|
| 0 | no mutant survived at the threshold (`--fail-on-survivors`, default 0) |
| 1 | at least one mutant survived: a test does not pin what the change does |
| 2 | nothing was measured — no engine for this stack, or a change above `--max-mutants` |
| 4 | the `--json` document could not be written |

### Calibration: does the testing still find what is there?

`tsp calibrate` answers the one question a testing report cannot: whether the testing finds defects
that are known to be there. It seeds K deterministic mutations into a throwaway worktree (`calib-*`),
writes the answer key outside the tree with its sha256, and replays an existing key so two skill
versions face identical mutants. The agent that runs the testing never reads the key.

```
tsp calibrate --root ../rdd-plus-worktrees/calib-2026-11-27 --files internal/plan/settle.go,cmd/tsp/main.go --list
tsp calibrate --root ../rdd-plus-worktrees/calib-2026-11-27 --files internal/plan/settle.go,cmd/tsp/main.go \
              --count 5 --seed 1 --key-out /tmp/calib-key.json
tsp calibrate --root ../rdd-plus-worktrees/calib-2026-11-27 --replay /tmp/calib-key.json
```

The operators are the script's, in Go: a comparison flips, `&&`/`||` swap, a single-line `if`
negates, `return true|false` flips, and `if err != nil` becomes `if false`. A candidate that does not
parse is reverted; a run that cannot reach `--count` valid seeds reverts every seed and refuses, so
the worktree is never left half-seeded.

| Exit | Meaning |
|---|---|
| 0 | seeded, listed, or replayed |
| 1 | the seeder refused: not a `calib-*`/`skilltest-*` worktree, a key inside it, too few sites, or a line that moved |
| 2 | the invocation is incomplete (missing `--root`, `--files` or `--key-out`) |

Exit 2 is the point. A mutation run that measured nothing and a mutation run that found nothing look
identical from the outside, and only one of them says the tests are worth something; the tool never
reports the second when it means the first. `--fail-on-survivors -1` publishes the survivors and gates
nothing, which is how a repository learns its current number without turning the tool off.

`go install github.com/go-gremlins/gremlins/cmd/gremlins@latest` puts the Go engine on `PATH`.
Each stack declares its own engine once, and a missing declaration is an exit 2 naming the file to edit
instead of a message from inside the engine. Python uses `mutmut` (`[mutmut]` / `source_paths` in
`setup.cfg`, or `[tool.mutmut]` in `pyproject.toml`). JavaScript and TypeScript use Stryker
(`stryker.conf.json` naming its test runner, plugins and mutate globs; a local
`node_modules/.bin/stryker` is preferred over `npx`)
of passing a stack it cannot measure.

### Real findings from real scanners

A security review done by the same model that wrote the code is an opinion with a deadline. `tsp scan`
brings a scanner's findings into the change, with the scope and the gate kept here:

```
tsp scan                        # gitleaks (secrets) and semgrep (rules) over the changed files
tsp scan --sarif report.sarif   # a report another tool already wrote
```

Structured results arrive as SARIF — the format semgrep, gitleaks, trivy and CodeQL all emit — so a
scanner needs no adapter to be useful. Only findings on files the change touched survive: a report is
about a repository, the answer is about a change.

| Exit | Meaning |
|---|---|
| 0 | nothing at the gated level (`--level`, default `warning`) |
| 1 | a finding reaches that level |
| 2 | nothing was scanned: no engine installed, an unreadable report, or an unknown `--level` |
| 4 | the `--json` document could not be written |

`semgrep` is a second engine, not a replacement: with it installed the scan reads secrets **and** rules
over the same changed files, and the report names both. Without it the scan still runs and prints
`semgrep is not installed, so only secrets were scanned`, because a clean report that stayed silent
about the rule engine would read as a clean rules pass.

The default gate is `warning`, not `error`, because the scanners disagree about severity: gitleaks
reports a leaked credential with no level at all, and SARIF's own default for a missing level is
warning. Gating at `error` would let a real secret through; gating at `warning` blocks it and still
leaves `note`-level advice readable.

### Running the gate in CI

`tsp check --base origin/main` asks the same question in CI that the Stop gate asks at the end of a
turn, and exits non-zero when the answer is a debt: a production source file changed in the range and
no test came with it, or the tests that came cannot run against the code the range started from. The
flag matters because the working tree in CI *is* `HEAD`: a check that read `git status` there would
find nothing changed and pass every pull request. `tsp check` reads the tree by default and the range
when you name one; `--paths` is refused alongside `--base`, because a per-path answer is about a tree.
A waiver is not: a range can warrant no test exactly as a working tree can, so
`tsp check --base origin/main --no-test-needed "the release number is not a behaviour"` records
`.tsp-waiver.json` for the range, you commit it with the change, and the CI check then answers
`no test is required for this range` and names the reason instead of demanding a witness it cannot get.
A waiver written for other files covers nothing. A plan file is refused there too,
and never consulted: a plan records the session that wrote it, so an unfinished target in the
repository's plan would otherwise block every unrelated pull request. The range's answer is whether its
own tests pin anything. This repository runs it on its own pull requests in
`.github/workflows/testing-gate.yml`.

## Skills

The embedded skills live under `assets/skills/`. `test-strategy` is the entry point ("haz test
strategy"; aliases: "haz test strategy" and "haz el testing"): it finds the defects the existing green
suite misses and leaves one test per defect that is red on today's code and green once the defect
is fixed; what it leaves behind is the suite it committed, so it names any witness kept local (an
untracked file, a `testLocales/` directory, a probe that only ran as a command) rather than implying
a regression net the repository does not have. It works promise by promise, harvested from four sources: the
contract, every name and comment that asserts a behaviour (a name that lies is a defect), the
implicit promises of the failure classes, and the evidence the session already has (the diff, the bug
report, the log line). Each promise is attacked across its input classes, with two classes a green
suite never reaches: resources must not grow (memory, open files, goroutines, temp files, cache
entries, measured over N and 2N repetitions, including the failure path), and load must not degrade
the answer (the same workload at 1× and 10× concurrency). Family-wide promises (order, round trip,
never panics) become property tests with generated inputs, and inputs that must pass a validator are
built with the code's own encoder before perturbing them. A probe it cannot falsify proves nothing,
so every probe names the input that would have made it fail, and the work stops when
promise × class is covered — not when the suite is green — reporting the cells left unprobed and
why. It writes no plan file:
the tests are the deliverable, and `tsp redcheck` says which new tests actually fail on the unmodified
code (`go test`, `node --test`, pytest, Jest, `vitest run` and `cargo test` are read test by test). This lean version replaced the plan-driven skill
after the benchmark showed most of that skill's cost was ceremony; `tsp check` without a plan asks for
one such failing test, and `tsp plan` and the Stop gate remain for anyone who keeps a plan.
The other skills are specialized and invoked by name.

### Track findings between reviews

After a TSP run, commit the witness tests and the changes they cover, then run `tsp findings record`.
At the next review, run `tsp findings check`. Both accept `--cwd` and `--timeout`; record also accepts
`--suite` (`go test`, pytest, `node --test`, `jest`, `npx jest`, `vitest run`,
`npx vitest run`, or `cargo test`). Cargo witnesses must be in recognized test files
(such as integration tests under `tests/`), not inline unit tests in production files
like `src/lib.rs`: copying those files over HEAD would also copy source edits.
A failing inline Rust unit test is reported with a request to move it to `tests/`.
Jest/Vitest names include their describe ancestors; skipped/ignored tests are not outcomes.
An unreadable per-test report falls back to a whole-suite result, never a defect witness.
A wrapper script is one whole-suite result too: declare the runner it executes with `tsp check --suite-runner`
when the check judges it, since tsp never guesses what a script runs.
The registry lives outside the repository, under
TSP's state directory, separately for each branch; detached HEAD is refused.

A witness is judged against the code the round started from, not the code it ended with: `record`
runs the test files the range touched on the base commit, so a witness is a test that fails there
and passes with the change. The registry records fixes, not breakage. A test the range did not
touch is never collected, so breaking one pins nothing, and a test that does not compile on the
base aborts the record with `the changed tests could not be run test by test`. The shape it expects
is a base commit that holds the defect, then a commit that fixes it together with the test that
pins it.

`record --class <familia>` also remembers, for the repository rather than the branch, which class of
defect those witnesses belong to. The classes are the bench families: `boundary`, `concurrency`,
`contract`, `input-domain`, `numeric`, `performance`, `resilience-io`, `security`, `state-logic`,
`time` and `ui`. A name outside them is refused, and a record without `--class` remembers nothing: a class is
declared, never guessed. The `ui` family covers browserless visible output — markup, labels, visible
state, and order produced by code and asserted by the project's own suite; it does not yet cover a
real browser, viewport profiles, accessibility, or recorded flows from a deployed environment. The
memory lives in `~/.config/tsp/memory/<repo>.json`, one file per
repository (worktrees of one clone share it). It is knowledge about this repository, never evidence
about a branch: `tsp findings next` and `tsp bench` read it, and the registry never contains it.

Close a finding with `tsp findings verdict F1 rejected --reason "<why>"` or
`tsp findings verdict F1 wontfix --reason "<why>"`. `tsp findings verdict F1 clear` removes
the decision. A finding with a verdict schedules no suite run and its outcome never affects
the report, counts or exit code; if its test executes because another active finding shares
the suite, that outcome is ignored.
If a closed finding's test body changes, check drops the verdict, computes the status again, and
notes `(verdict dropped: test changed)` on the finding's line. A test that was removed keeps its
verdict: removing an invented test is how a rejection ends.

Check reports `open`, `fixed`, or `regressed`. A weakened test is `test-changed`, a deleted
test is `missing`, and an unreadable suite is `unknown`; these need review, never count as fixes.
Its summary counts newly fixed, still open, new and regressed findings. Check tracks existing
witnesses; telling an agent what to do next is `tsp findings next`, below.

Check exits 0 when nothing remains unresolved (including an empty registry), 1 for unresolved
findings, and 2 when it cannot judge a finding (a suite does not build or times out), or the
registry cannot be read. Record exits 0 for recorded or refreshed witnesses, 1 for
none, and 2 for errors. Re-recording a failing witness refreshes its body fingerprint rather
than allocating another id. In a round after a fix, when
every new test was judged and passed, the no-witness answer says the new tests found no defect in the fix.

### Loop until the change converges

`record` numbers the registry on its own, so the plan's `F1` and the registry's `F1` need not be one
finding. `next` and `check` keep the plan current by witness instead: a Findings row whose pinning test
cell names the judged test by exact file and name (`path :: name`; several may share a cell, and then
all must agree) has its Status cell set to `fixed`, `rejected`, or back to `open` from `fixed`. Only
that cell changes, and only when the whole status is one agents write (`Open`, `Open (red)`, `fixed`; case
and emphasis aside): a row closed any other way or carrying a note is not overwritten. A read-only plan or
one resolving outside the repository is not written. The answer that wrote
rows names them in one line (`plan updated: docs/testing/test-plan.md F1, F2 fixed`). A row is not
moved into a breach `plan check` did not already report. When such a row contradicts the verdict, the
answer names it with its `tsp plan settle` command, or says why `settle` would refuse it.
`plan settle` itself refuses only a breach its own change would add, and settles a `rejected` row on a
table with no Reason column, printing the reason instead. A missing or unreadable plan is left alone.

One TSP pass is not the end: the fix can break what the pass did not test. `tsp findings next`
answers what the loop TSP → fix → TSP owes now, so the loop stops on a rule the tool computes, not
on the model's judgement. Run it after `tsp findings record`:

- `fix` (exit 1): a finding is open, new, regressed or needs review, a rejected finding's test is
  still in the suite, a suite did not run test by test, any other test in the suites the loop ran
  fails, or a gate below found something. A failure older than the loop holds it too: the loop
  cannot tell it from one the change caused. Compare what each witness asserts with the contract
  (README, doc comments, the public API): when the contract promises it, fix the source; when it
  does not, run `tsp findings verdict F<n> rejected --reason "<why>"` and remove that test. A
  failing test that is not a finding is fixed in the source, never edited or removed. Never edit a
  witness test to make it pass; `wontfix`, a check waiver and `.no-testing-gate` are the user's
  decisions, not the agent's.
- `tsp` (exit 1): everything is settled, but the last fix changed source no round has attacked. The
  next round attacks only that change and what it affects (the answer supplies a
  `git --literal-pathspecs diff <since> <base> -- <paths>` command with every argument quoted, so a
  filename is neither a shell program nor Git pathspec magic); every
  earlier finding is reviewed again anyway, so a regression anywhere still shows. With the opt-in
  `second-pass` feature enabled, `tsp findings next` also answers `tsp` once right after round 1
  (`scope: null`, before any fix and also when round 1 found nothing), listing the open recorded witnesses
  and the source files without a finding, so the agent looks for defects they do not cover and treats finding none as a valid result.
- `done` (exit 0): the last round ran on exactly the current code, everything it and earlier rounds
  found is settled, every test in the suites the loop ran passes (a witness the user kept as
  `wontfix` is named in the notes instead, and so is a recorded suite that now runs no test), and the
  gates over the change since
  the commit the loop started from are clean: what `tsp check` owes for the source it changed (a
  repository that declares `gate never` or carries `.no-testing-gate` is not held to it),
  `tsp probe quality` on non-test files, and `tsp probe arch`. A gate that cannot measure is listed
  as not measured, never as clean. A project with no `.tsp-arch.json` never asked for `tsp probe arch`
  and gets no line about it. The answer ends with `nothing is owed` unless something was not measured
  or a plan row is left out of date.
- a suite that could not collect every input leaves the change it never reached unjudged: `next`
  names it in the notes (`not measured: no recorded suite collected <file>: <reason>`) and answers
  with an `unjudged` item, so the loop stays open instead of claiming convergence.
- `stop` (exit 3): the loop hands the decision to the user — 5 rounds ran and the last fix is still
  unattacked, two fixes in a row settled nothing, a finding regressed twice, or a test failed again
  after a fix had made it pass.
- exit 2: no round is recorded, the working tree has uncommitted changes (commit them, then record
  or ask `next` again), the commit changed while `next` judged it (ask again), the commits a round
  recorded are gone (amended, rebased or pruned; the next record starts a new loop), a `--since`
  revision is not a commit, is not an ancestor of `HEAD`, has no commits before `HEAD`, or does not
  name the open round's base (record without `--since`), or a registry cannot be read.

`--json` prints the same answer as one object (`next`, `round`, `max_rounds`, `reason`, `review`,
`items`, `scope`, `rounds`, `message`, `notes`, `tree`, `lines`, and `classes` when a record declared
one) for a host; the Pi extension
drives the loop from it, and `lines` carries the review's line for every finding. The loop's state
lives in the branch's registry. The loop judges commits, never a working tree: `tsp findings record`
refuses a dirty tree with exit `3` (`commit required`, no round recorded), distinct from exit `2`
(error), ignoring only TSP's own resolved plan path (`docs/testing/test-plan.md` or the declared
`planPath`) when it is a regular `.md` or `.markdown` file, neither production source nor a test
file, and untracked or modified (a gitignored local `.tpp.json` declaring such a Markdown plan is
accepted). In Pi,
that refusal produces one warning in the UI and one commit request to the agent;
a second dirty refusal stops the loop and names the paths that are still uncommitted. `next` refuses to judge a tree that changed or a commit that
moved while it ran. Round one records `HEAD` against its parent;
`tsp findings record --since <rev>` names another base when a round starts elsewhere: that commit
itself, stored as its id, recording `<rev>..HEAD` as one round. By default a branch is judged by what
it adds to what other branches of `origin` already hold: a branch cut from `origin/dev` answers only
for its own commits, its own `origin/<branch>` copy never counts as already held, and a branch that
`origin/dev` later merges in owes nothing new for those merged commits. Integration branches always
count: the remote's default branch and `origin`'s `main`, `master`, `dev`, `develop`, `development`
and `trunk` when present (an integration branch's own remote copy still does not count for itself).
A non-integration remote branch that merely descends from the branch or from its own remote copy
never counts (the first push of a new branch still counts a commit already held under another
remote branch name); a stacked child whose parent is on the remote and still an ancestor owes only
its own commits. When a parent has advanced past the child's fork, or another remote branch diverges from
the branch, it is treated conservatively as not holding those commits so the branch owes more rather
than less. A repository working directly on its default branch keeps the default-branch comparison,
`tsp findings coverage --base <ref>` still compares against the named ref, and when no other remote
branch can be read the default base is kept. Nothing-to-cover answers still name the base compared
with. A round whose suites all ran no test, as `findings next` sees them, covers nothing in a repository that
has tests: `coverage` answers unknown and names the suite. An open round's base is fixed: a
`--since` that does not name it is refused before any suite runs, naming that base, and the round is
recorded without `--since`; a new loop, a closed loop and one whose commits are gone still accept
`--since`. Every later round is judged against the commit it was asked to attack, so a
fix that was committed is the round, and a source change committed after that round owes another
focused round. Recording again never moves a round: a fix recorded before `next` was asked still owes
its focused round, and source committed together with a later round's own tests is source that round
never attacked. The suggested diff command is `git --literal-pathspecs diff <since> <base> -- <paths>`
with every argument quoted, so a filename is neither a shell program nor a Git pathspec. The loop makes no commit, moves no ref and leaves the
index alone: committing the round is the caller's step, and a repository holding a submodule is
judged like any other. A commit a round recorded and the repository no longer holds (amended,
rebased or pruned) ends the loop honestly, and the next record starts a new one.
`next` reruns every suite a round recorded and the gates, including after `done` or `stop`: an
unchanged commit alone never proves that verdicts, suites or results are unchanged. A record on the
same commit keeps the round's history and includes new suites and findings. Recovery and relapse
belong to the same test **and suite**; `go test .`, `go test -count=1 .` and `go test -count=3 .`
name the same finding, the newest command supplied is the one stored, and every command a round
recorded still runs, so a failure that only the third iteration shows is still caught. `tree` names
the commit an answer judged; Pi uses it with the fix message for its no-change guard. A verdict
survives removal of its test, so rejecting an invented witness and deleting it settles the finding
in either order.

What is measured and what is not: on hard23, a second TSP pass after the agent's own fix found
real defects in 7 of 56 runs, including regressions the fix introduced, while repeating passes over
unchanged code found nothing new and multiplied the tests that fail on correct code — which is why
later rounds attack only the last fix. A later 2026-12-22 bench reading (`tsp bench run --rounds 2`)
on 214 non-LLM cases caught more defects (229 to 263 of 321 inside the two-round runs) while also
raising agent time, cost and red-on-fixed tests (51 to 71). A paired product-path reading (Pi
extension, `second-pass` off vs on) on 213 non-LLM defect cases caught more defects overall (233 to
260 of 319, p = 0.0040) but only where a change hides several (154 to 181 of 212); with one defect
it was flat (79 to 79 of 107) and cost about 40% more ($0.616 to $0.867 on the 79 real upstream
cases). On changes inside a large project it caught 50 of 72 defects against 30 with one pass at 1.8 times the cost.
`second-pass` stays opt-in and off by default; enable it for large or risky changes (see
[docs/measurements/second-pass.md](docs/measurements/second-pass.md)). Rounds 3 and later and the stop rule itself have not been
measured. The loop re-runs only the suites its rounds wrote tests in; the rest of the project's
tests are not re-run by it.

`breakcheck` is an explicitly invoked bounded adversarial campaign for one candidate between the Verifier and RDD; it reports evidence and a readiness disposition, not a score.

## Development

```sh
go test ./...           # unit, integration (real git repositories), and differential tests
make test               # the same suite, plus the measure-change skill's shell selftest
go run ./tools/mutants  # 23 literal mutants on the gate; every one must be killed
make build              # bin/tsp
node --test assets/hosts/pi/tsp.test.mjs  # the Pi extension's pure surface
```

Integration tests build the CLI once and drive it with real repositories in temporary
directories; they are skipped under `-short`. The differential test compares the Go gate with the
original Node hook only when `node` and the legacy `~/.claude/hooks/testing-gate.mjs` exist;
it is skipped otherwise.

CI runs that suite on every pull request and on every push to `main`, with `node` installed so the
benchmark's JavaScript cases run instead of skipping, and it runs
`node --test assets/hosts/pi/tsp.test.mjs` for the Pi extension. It checks `gofmt`, `go vet`, the build,
`make skill-selftest` and the tests of the whole module — the same commands `make vet`, `make build` and
`make test` run locally, except that CI runs the module's tests in parallel cells rather than as one
`go test ./...`. The corpus and release workflows also install Python 3 and `pytest==9.2.0` so
`TestCorpusSuitesAreGreenOnEveryVariant` runs the Python corpus cases.

`.github/workflows/ci.yml` spreads the suite over sixteen cells because testing is nearly all of a
round: three shards of the small packages, three slices each of `cmd/tsp`'s and `internal/findings`' tests, six cells of
`internal/bench`, and the `checks` job for gofmt, vet, the build and the non-Go suites. Three packages
measured too heavy to be one cell — `cmd/tsp` took 265.5 s of its shard's 267.2 s, `internal/findings` 366 s of 402 s, and `internal/bench`
was 96% of a whole round — so their test names are the unit. One bench test,
`TestCorpusOwnHistoryFixtureSuitesUnderAnEnclosingRepository`, was 272.8 s of a 5m15s round by itself and
runs one subtest per corpus case, so those cases are spread over four cells with
`-run '^Parent$/^(case|case)$'`, longest measured case first onto the least loaded cell, so the four
cells sit at 116 s each of the 464 s it took locally. Every other test of the three packages goes by a hash of
its name, so adding or deleting one moves only that test; adding a case re-runs the longest-first pass and
can move other cases, and its seconds go into `CASE_SECONDS`.

The job named `test` that branch protection requires is the one that passes only when every cell and
every other check passed. `scripts/ci-shard.sh` owns the split: `scripts/ci-shard.sh packages <index> 3`,
`scripts/ci-shard.sh slice-run github.com/alesierraalta/tsp/cmd/tsp <index> 3` and
`scripts/ci-shard.sh bench-run <index> 6` print what one cell runs, and `scripts/ci-shard.sh verify 3 6 3 3`
proves the cells are a partition of `go list ./...`, of `go test -list ./internal/bench` down to the
own-history cases, and of `go test -list` for `cmd/tsp` and `internal/findings` — run it after adding a package, adding a test,
adding a `bench/cases/o*` case, or changing a weight or a measured case's seconds.

## Pending

- The plan baseline fingerprint (`assets/skills/test-strategy/assets/fingerprint.sh`) is still shell.
  It will become a subcommand.
- Replaying a ledger row's mutation before a finding is accepted, and `status --next-transition`,
  are the next binaries.

## Plan

The structure of `docs/testing/test-plan.md` is a contract, and deriving it from prose every
session is where compliance goes wrong: in one 15-case benchmark, three runs wrote their findings
as prose sections instead of the template's tables, and every one of those had never opened the
template.

For both `check` and `plan`, a relative `--path` is resolved against the worktree root. An absolute
`--path` is taken as given, except in `check`, which refuses it as a usage error. This is the same
relative resolution and containment rule used for the `planPath` declaration in `.tsp.json`.

For manual `tsp check` and `tsp plan *` commands, an explicit `--path` wins, then `planPath` in
`.tsp.json` at the worktree root, then `docs/testing/test-plan.md`. Declare a scoped plan like
this:

```json
{"planPath": "docs/testing/test-plan-redis-stream-pool.md"}
```

The same file declares the image `tsp plan admit --sandbox` runs in when the default does not
satisfy the rows (the default is the alpine Go image, which has no `git` and no `bash`):

```json
{"sandboxImage": "golang:1.26"}
```

An explicit `--sandbox-image` still wins over the declaration, and the declaration wins over the
default. The sandbox itself is the same whatever the image: read-only root, a tmpfs at `/tmp` where
`HOME` and `XDG_CACHE_HOME` point, and no network.

Every sandboxed observation is also bounded: 4 GiB of memory with no swap, 2 CPUs, 1024 processes,
4096 open files, 64 MiB of shared memory, a 1 GiB `/tmp` and 8 MiB of combined output. The tmpfs
mounts are memory, so they count against the 4 GiB. Before the row's command starts, the container
reads its own cgroup v2 limits, mounts and tmpfs sizes and prints them on one line, which is removed
from the output before it is digested, so existing pins still match. A limit the runtime did not apply
(no cgroup v2, a memory or cpu controller missing, a rootless setup without delegation) refuses the row
as `sandbox-bounds-unverified` and names the limit; the command never runs. Output above the bound
refuses it as `sandbox-output-limit`. A run that hits the output bound or `--timeout` has its
container removed by name, so nothing keeps running after the row is over.

A replay no longer writes to a bind mount of the staged copy: the copy is mounted read-only at `/src`
and each run works on its own 2 GiB tmpfs copy at `/w`. Each of the two runs starts from the staged
tree, so the run after the edit is put back no longer sees files the run under the edit wrote. A
staged tree that does not fit in the workspace is refused as `sandbox-bounds-unverified`. These bounds
apply to `tsp plan admit --sandbox` only; they do not sandbox `tsp scan` or agent activity.

A malformed, unreadable or unusable declaration fails closed for these manual commands; it never
silently falls back to the default. The Stop-hook gate ignores the declaration (`.tsp.json` or a
legacy name): it audits only the plan
and run bound to the exact session, and stays silent without a valid binding.

```
tsp plan init                # write the skeleton, tables and all; never overwrites silently
# Freeze a request from a file or stdin (issue URLs are not fetched):
tsp plan init --spec request.txt
gh issue view 123 | tsp plan init --spec -
# Fill one Request criteria row per acceptance criterion: covered cites a Finding or Evidence id;
# blocked and na require a reason. plan check validates the citations.
tsp plan check               # exit 1 and name every breach of the contract
tsp plan check --report r.md # also exit 1 for each production path:line the report cites that no Findings row records
tsp plan check --pins        # also exit 1 for each settled row whose named test passes on this code
tsp plan check --replay      # run reproduction commands in the plan directory; passing commands are refused
tsp plan check --replay --replay-timeout 30s # bound each reproduction (default 60s)
tsp plan count --json        # {"findings":N,"evidence":M}: how much of the plan a run recorded
tsp pin --findings review.json # one Pinning row per finding another reviewer produced
tsp pin --record P1 --test 'x_test.go :: TestX'  # runs it; a test that passes pins nothing and is refused
tsp pin --block P2 --reason 'needs a fixture this repository does not have'
tsp plan check --base main    # also exit 1 for an introduced finding on an untouched file, and for a
                              # change under a declared contract with no Consumers: line
tsp plan add-evidence ...    # write one Evidence ledger row; Digest and Mode stay for plan admit --record
tsp plan add-finding ... --reproduction 'go test ./...' # optional single-line command that fails on the defect
tsp plan settle --id F1 --status fixed # a repaired finding stops reading confirmed once its witness passes
```

New `add-evidence`, `add-finding` and `import-garak` rows without an explicit `--id` take the next
number plus a random 4-character lowercase base36 suffix (`E83-k3f9`, `F12-a0zq`), so rows added on
two branches from the same base do not collide after a merge. Old bare ids such as `E1` and `F1`
remain valid, and a command that takes an existing id (`--evidence`, `settle --id`, `plan admit
--only`/`--record`) resolves a bare id to the unique suffixed row with that number when no exact match
exists; the full id is written.

`check` reports a Findings section that is not a table, a finding that cites no `path:line`, a
finding citing an evidence id that is not in the ledger, a settled finding that names no pinning
test, a `razonado` row sitting in the evidence ledger, and an `n/a` layer row without a reason in
its `Scope` cell when the plan declares `Light:`. It says nothing about whether the testing was
good; it says the plan can be located, honoured, and re-scored.

`fixed` is written by `tsp plan settle` once the repair lands and the witness passes; a row is never
hand-edited. `plan check --pins` refuses a `confirmed` row whose witness now passes, because that
witness no longer pins a defect.

A plan may also include the template's `Security candidates` table. Its dispositions are separate
from Findings statuses: `confirmed` requires a recorded boundary violation and observed ledger
evidence; `blocked` requires a missing fact and a safe validation step; `rejected` cites observed
refuting evidence. `plan check` validates the record and references, not whether an observation
actually proves the claim. Existing plans without this table remain valid.

A candidate's disposition is its author's claim, so the template carries a separate, optional
`Candidate reviews` table: one row per review of an existing candidate, naming the reviewer and an
explicit `attested` independence declaration, the refutation attempt and the effective controls that
were evaluated. A `confirmed` or `rejected` review cites an executed, observed Evidence ledger row
that is decisive; a `blocked` review names the specific blocker still to be resolved. A candidate
keeps its own disposition whether or not it is reviewed, and a review confirmation never replaces
the author's disposition. `plan check` validates the recorded structure and references — duplicate
sections or ids, malformed tables, dangling candidate or evidence references, and an outcome without
its required evidence are refused — but an attestation and a table cannot mechanically prove that
the reviewer was independent or that the evidence proves the claim. Test verification is a different
instrument: `tsp verify` freezes the candidate and asks a second session for a verdict artifact,
whereas a review row is a plan record a human reads.

A plan may also carry the template's optional `Security coverage` table, one row per surface,
boundary, subsystem or attack class the audit considered. `Source` is the `path:line` that locates
the work, and `Disposition` is `covered`, `blocked`, `excluded` or `deferred`. A `covered` row cites
an executed, observed Evidence ledger row: coverage without observed evidence is refused rather than
counted. `blocked` and `deferred` state why the work is not covered and stay owed in `plan gaps`;
`excluded` states why the item is not applicable, so a reasoned exclusion leaves the denominator the
way an `n/a` layer does. The section is optional, and existing plans without it keep their behaviour.

A plan may declare itself scoped. A bounded change — one target inside one or two files, touching
none of the classes the skill's boundary list forbids — plans its blast radius instead of the whole
app, and says so in one header line: `Light: <blast radius> · touches <classes>`. Every layer the
run did not touch keeps its row with status `n/a` and states why in the `Scope` cell, and the "Not
testing, on purpose" table names what a full run would have added. Execution is unchanged: the
target climbs to its target rung through its sibling, every confirmed finding leaves a pinning test
and an evidence row, and the run closes on `plan check`. The declaration is the half a binary can
check; whether the change was really bounded stays with the run and the plan's reader.

## Hosts

The decisions live in Go; only the transport is per host. That split is what lets the same rules
serve more than one agent, and it is why `check` exists:

```
tsp check          # exit 1 and say what this repository owes: plan gaps, or without a plan a new test failing on HEAD
tsp check --suite "npm test"   # the command that runs the changed tests, when it cannot be inferred
tsp check --suite "sh run-suite.sh" --suite-runner pytest   # a wrapper, and the runner it executes
tsp check --no-test-needed "comment-only change"   # waive this change, with a reason a reviewer can read
tsp check --paths src/retry.go --paths src/backoff.go   # answer for the source this work touched, one --paths per path, not for the whole repository
```

Without a plan, changed production source is settled by a new test that fails on HEAD's code (the
witness `tsp redcheck` finds), by a waiver for this change, or by `.no-testing-gate` at the repository
root. `tsp check --no-test-needed "<reason>"` records the waiver in `.tsp-waiver.json`: the reason and a
fingerprint of the changed production files. Commit it with the change so the reviewer sees why there
is no test; editing the code again voids it, and it is refused when a plan exists. How to run the changed
tests is inferred for Go (`go test` on their packages), Python (`<interpreter> -m pytest` on the changed
`.py` tests) and Node (`node --test`). The Python interpreter is that of the repository's virtual
environment nearest the changed tests (a directory holding `pyvenv.cfg`), else `python3`, and the printed
suite names it. That environment outlives the copy it judges: the judged tree is extracted from a revision, so it
carries no `.venv` of its own, while the interpreter's editable installs (`.pth`) can pin the checkout or worktree
they were installed from, as an inherited `PYTHONPATH` can too. So a Python suite on a judged copy runs with the
copy's own import roots first on `PYTHONPATH` — the tree root, every `src` directory, and the directory and `src` of
every `pyproject.toml`, `setup.py` or `setup.cfg` the tree declares, at any depth — and its packages are the names
the tops of those roots expose: a package with an `__init__.py`, a PEP 420 namespace directory, or a module beside a
root, never a `types.py` inside one of them, never a test tree, and never a name python already owns as a standard
module. The roots are prepended in path order, so when two subtrees expose the same top-level name the earlier path
wins; the choice stays inside the judged tree rather than the environment. A src layout installed editable from the
checkout
is therefore judged on the copy's code. What no ordering settles is still checked: before the suite runs, each of
those names is resolved with the interpreter the suite runs, and one that resolves outside the copy — a PEP 660
finder another distribution installed, a namespace portion another checkout contributes — makes the change
unjudgeable with the foreign path named. A PEP 420 namespace directory merges with every same-named directory on the
interpreter's `sys.path`, so an unrelated same-named directory on an inherited `PYTHONPATH` also appears as an
outside namespace portion and makes the change unjudgeable, even if that directory holds no code the tree imports.
The probe makes no claim when it cannot start, exits non-zero, times out, or prints an unparseable answer; the suite
then runs unprobed rather than being refused, so the check covers only a probe that completes normally. Never a
verdict computed from code the tree does not hold. A bare `pytest` console script gets the `PYTHONPATH` prepend and
the probe when the script PATH resolves has a shebang naming a python interpreter (an absolute interpreter path or a
simple `/usr/bin/env python3`), because the suite and probe then share that interpreter. A `pytest` script without
such a shebang, or a wrapper suite such as `uv run pytest`, `uv run python -m pytest`, or any other wrapper, is not
probed and gets no prepend: the interpreter and the environment it builds are the wrapper's. A repository with no
environment is judged by `python3`, and an import that interpreter cannot
perform is answered as `the judged copy has no environment of its own` with the remedy (`--suite`, for example
`uv run pytest`) instead of the bare `ImportError`. A test file pytest cannot import is reported as `could not collect: <file> (<reason>)`
and is never counted as a witness; the tests that did collect are still judged. When `package.json`'s `scripts.test` starts with
`jest` or `vitest` (optionally through `npx`), infer `npx jest` or `npx vitest run`
on the changed files instead. Other runners, including Cargo, need `--suite`. When the tests cannot be run one
by one, check fails instead of guessing, and `--json` names it with `"unjudgeable": true` plus the cause alone
in `detail` rather than a bare `ask`: the field marks a suite that ran and named no usable per-test outcome, so an
unreadable repository or a cut run keeps the ordinary error it always had.

A project's own wrapper script can be the suite: `--suite "sh run-suite.sh"` runs it as written in the tree
being judged. That tree is given its own git repository, so a wrapper that asks `git rev-parse --show-toplevel`
(or runs other read-only git questions) works, both from a plain checkout and from a linked worktree, and the
answers name the judged tree, never yours; the repository is built only when you supply `--suite`, since a
built-in runner never asks git where it is. Nothing tsp creates there is registered in your repository, so no
worktree, index or branch changes, and nothing is left behind. The check and the suite also ignore a repository
the parent environment names: `GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, and the variables naming an object
store, common directory or namespace are dropped, and the repository is the one `--cwd` names. Nothing that says
*how* git behaves is dropped: a CI-supplied config (`GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_n`, `GIT_CONFIG_VALUE_n`,
which is how `safe.directory` arrives), `GIT_CONFIG_GLOBAL` and `GIT_CEILING_DIRECTORIES` stay as they are. Because the wrapper
hides which runner it uses, tsp does not guess: the suite stays one whole-suite result unless the caller declares
it with `--suite-runner <runner>` (one of `go test`, `pytest`, `node --test`, `jest`, `npx jest`, `vitest run`,
`npx vitest run`, `cargo test`). Declaring the runner a `--suite` command already names changes nothing: the
command is the built-in runner for every one of those names, and keeps the reporter flag it needs. The words must
be the runner's own, as written: a prefixed, `env`-wrapped or path-qualified spelling (`env CI=1 go test`,
`./env go test`, `./pytest`, `node_modules/.bin/jest`, `/usr/bin/pytest`, `npx --yes jest`,
`node --no-warnings --test`) is a wrapper, because a script the change can rewrite is never the runner whose
output it imitates. A node command that names one of node's own reporters — `--test-reporter` as `tap`, `spec`,
`dot`, `junit` or `lcov`, in the `=` or the separate-value form — runs as written, because node refuses a second
reporter; any other value names a file in the judged tree, so that command is run exactly as origin/main runs it and
the run is unjudgeable rather than read through it. `-m pytest` counts as built-in only after a bare `python`,
`python3` or `python3.N`: a path to an interpreter is a wrapper like any other. Python may import a tree's own
module in place of pytest or its internals, so a tree whose root holds a shadowing entry is refused before the
command runs: `python3 -m pytest` puts the working directory first on `sys.path`, and a wrapper's pytest and the
tests it collects import from that same root. The guard follows the report rather than the spelling, so every run
whose output is read as pytest's from that root takes it — the built-in `-m pytest` and a declared
`--suite-runner pytest` wrapper alike. The bare `pytest` console script whose resolved shebang names a Python
interpreter also takes the guard when tsp puts the tree's roots on `PYTHONPATH`: the script's own directory is still
first on `sys.path`, but the tree root follows on `PYTHONPATH` and could stand in for the runner. A bare `pytest`
script whose interpreter tsp cannot name gets no prepend and is read as the report without the guard: python puts
only the script's own directory, not the tree root, first on `sys.path`, so the tree's module never stands in for it,
and its own words run as written, a repeated `--suite-runner pytest` included. A `pytest` or `_pytest`
entry is refused in every form CPython's finder resolves for that name — the source module (`pytest.py`),
sourceless bytecode (`pytest.pyc`), an extension module
(`pytest.so`, `pytest.pyd`, and a build's tagged forms such as `pytest.cpython-314-x86_64-linux-gnu.so` or
`pytest.abi3.so`), and a `pytest/` or `_pytest/` package, even without `__init__.py`, which is conservative and
can only make the change unjudgeable, never settle it. Its text is then never read as pytest's report, and the
cause names the tree and the entry: a `_pytest` entry takes over the runner's internals, a `pytest` entry the
runner itself. Which spellings count as built-in does not change: `python3 -mpytest` and `python3 -B -m pytest`
are still wrappers.
Only a wrapper reads the declaration
differently, and only `go test` and `pytest` reports
name each test together with its file,
so a wrapper must declare one of those two and print its per-test report itself: `go test -json`, or `go test -v`
for the text report; `pytest -rA` (one `PASSED`/`FAILED` line per test) or `-v`. Declaring `node --test`, `jest`,
`npx jest`, `vitest run`, `npx vitest run` or `cargo test` for a wrapper is refused at the flag, because their
reports name no file and no witness could be tied to the change's test files; those names are declarations for a
`--suite` command that already is that runner.
A witness can only be a test a changed test file defines: the wrapper's report is judged against the test files
this change added or modified, an untouched test never witnesses it, and a changed test the report does not name
leaves the run unjudgeable rather than being read as new or as pinning nothing; a parametrized pytest name
(`test_x[case]`) counts as the test the file defines. Renaming a test that already failed at base is read as a
witness by both the built-in and the declared path: a complete report names the old test at base and the new one
after, and the check cannot tell a rename from a new test, so it does not pretend to. A wrapper that filters its
own output (`grep`, `tail`) therefore has to keep the tests it added, or the check cannot judge the change. Because
the report has to tie a test back to its file, only `go test` and pytest reports carry enough for a wrapper;
the other runners' reports name no file, so a wrapper around them stays unjudgeable. The script is the one the
judged tree holds, so a wrapper you edited but did not commit is not the one that runs. `--suite-runner` without
`--suite`, or a runner tsp cannot read, is refused at the flag.

Production source is `.ts .tsx .js .jsx .mjs .cjs .py .go .rs .java .rb .php .cs .swift .kt .scala .ex
.exs .sql`, outside test and spec names and outside test, fixture, vendored, build and `.claude`
directories; a migration on its own is production source, and it owes its test like any other change.
A shell script (`.sh`, `.bash`) is production source too, and so is the YAML that decides what ships or
runs: any `.yml`/`.yaml` under `.github/workflows/` or `.github/actions/`, `.gitlab-ci.yml`, a compose
file (`docker-compose*.yml`, `compose*.yaml`), and any `.yml`/`.yaml` under a `deploy`, `deployment`,
`deployments`, `k8s`, `kubernetes`, `helm`, `charts`, `ansible`, `playbooks`, `.circleci` or `.buildkite`
tree. A name that would mark source as a test does not shadow a manifest — `docker-compose.test.yml` is the
file compose runs for tests, so it is the change, not a test. Every other YAML is not: a data file or a
fixture that happens to end in `.yml` or `.yaml` ships nothing, and neither does a manifest quoted under
`testdata/`, `docs/`, `examples/` or `samples/`, so the rule is the path and the extension alone never
makes one production source. A deleted or renamed production path is a change like an edit: a rename counts
both its old and new names, and deleting only tests or documentation stays quiet. A changed gitlink
(submodule) is not production source in the parent and owes no parent test; `tsp check` and `tsp findings
coverage` report it once with a line naming the submodule and saying TSP must run inside it, plus the
additive `submodules` JSON field, and the Pi extension notifies once per session for each submodule and
state without offering a parent run. Out of scope, and answered "nothing to check" today: an executable with no
extension (nothing here reads a shebang), a root `deployment.yaml` or `kustomization.yaml` outside those
trees, Azure and Bitbucket pipelines, `.gitlab/ci/*.yml`, and a `Dockerfile`, `Makefile` or `Jenkinsfile`.

`--paths` answers the question a host asks after a run ends: does the production source this work
touched owe a test? Pass one `--paths` per path (`tsp check --paths a.go --paths b.go`); the value
is never split on commas, and a name that is neither a file nor a changed path is refused (exit 2)
naming the path, so a legacy comma-joined list fails loudly instead of answering "nothing to
check". It reads the tree instead of running the suite: a source change with no test owes one, and a
test file changed beside the source settles that test but not the TSP run itself, because the agent
that wrote the code wrote that test too. Until a TSP round is on record for the branch (`tsp findings
record` books one, even a round that pins nothing), a tested change still owes "no TSP run is on record
for this branch", so a host asks once per branch rather than never. A path that is not production source — a report, a document, a note —
owes nothing. A plan's remaining targets stay out of that answer: how much of a run's agenda is still
open is progress, not this change's debt.

It reads no hook payload, no transcript and no host configuration, so anything that can run a
command can use it: another agent, a Makefile, a pre-push script, CI. What a host integration adds
on top is knowing what THIS session did, which the repository cannot tell you.

| Host | Status |
|---|---|
| Claude Code | verified: `sync` wires the Stop hook, `gate` reads its payload and answers in its schema, `doctor` runs the wired command and requires exit zero |
| Anything that runs a command | verified: `check`, `plan init`, `plan check`, `plan gaps` need no host at all |
| Gemini CLI | verified on this machine: `sync` wires the gate onto `AfterAgent` in `~/.gemini/settings.json` (the same payload shape as Claude's `Stop`), leaving other hooks untouched, and `doctor` reports it as `wired: AfterAgent hook in settings.json`. Its output schema is not exercised here: the gate writes what the host reads, and nothing has watched `AfterAgent` fire |
| Pi | opt-in extension: `tsp sync --hosts pi` installs it and Pi exposes a native `/tsp` command with `/tpp` compatibility alias (`check`, `feedback --summary`, `doctor`); its dispatch and the TSP offer are tested in CI (`assets/hosts/pi/tsp.test.mjs`), and the offer is exercised against a live Pi 1.5.0 session by `assets/hosts/pi/live/run.mjs` ([docs/pi-live-proof.md](docs/pi-live-proof.md)). The native Pi Stop hook is **not verified** — payload contract read from the pi-hooks package, never watched firing |
| Anti-Gravity (`agy`) | skills only: `sync` installs into `~/.gemini/antigravity/skills`, which is where `agy` reads them; no Stop hook is wired, because `agy` reads hooks from `~/.gemini/antigravity-cli/hooks` and TSP does not write them yet |
| Codex CLI | written, not yet trusted: `sync` adds the gate to `Stop` in `~/.codex/hooks.json` beside the hooks already there, and `doctor` says so. The Codex CLI records a `trusted_hash` per hook and runs nothing it has not trusted, so the entry fires only after you approve it there; TSP does not synthesise the hash |
| OpenCode | skills only: the plugin is installed and inert on purpose — its `session.idle` path ran an unbound repository-wide check, so it stays quiet until a session-scoped binding exists. Manual `tsp check` from a shell is unaffected |

Nothing above is a promise about a host that is not listed as verified. A hook that looks wired and
never answers is the failure this project keeps finding, so a host counts as supported when its
command has been run and its exit code checked, not when its configuration file has been written.

## The two questions at the Stop

The gate asks one question, and only for a session explicitly bound to a plan: the discipline ran
and stopped halfway. A session that never loaded it, or carries no binding, hears nothing from the
Stop; `tsp check` is the answer to "what does this repository owe" that needs no session at all.

Covering a diff and reporting as though the surface were covered is the failure that survives
every green check: the depth work succeeds, the breadth work is never started, and the summary
reads as complete. The plan makes it detectable, because a layer the plan assigned carries an
owner and a status: `Security | appsec-adversarial-auditor | ... | pending` after the run means
assigned and never invoked.

```
tsp plan gaps                # exit 1 and name every layer still owed, with its owner
```

`plan gaps` reads the layer matrix's status cells. A row counts as swept when its status reads
`done`, `fixed` or `closed`, and `n/a`, `na`, `none` and `skipped` leave the denominator entirely:
marking a layer out of scope is a decision the plan records, not a silent omission. The `Skill`
cell only labels the rows still owed, so a row with no owner still has to be swept. When the plan
carries a `Security coverage` table, the same report adds its ratio and names every blocked or
deferred row, and it refuses to read a malformed table (a population without an id, a row without its
`path:line` source) as complete, so an incomplete security audit cannot exit as complete.

Nothing verifies that an assigned sibling was really invoked — the cell is what the check has, and
that is deliberate, because the check must run with no host and no transcript. So the routing
ledger in the reply says how each sibling ran: through a Skill tool, or `inline: <path to its
SKILL.md>` where the harness has none. Without that line an inline run and a skipped one look
identical in the plan.

At the Stop the same check runs by itself. The model is told which surfaces went unexamined and
asked to say so plainly in its final message rather than let depth read as coverage, and the
operator gets one line in their own terminal offering feedback on the run, so the offer does not
depend on the model remembering to make it. It is a reminder, not an approval gate, and a
`.no-testing-gate` file silences it.

## Run feedback

The most valuable artifact a run can hand back is an honest report on the method itself: what
paid off, what was ceremony, where a rule had to be reverse-engineered, and whether it earned its
keep. The gate offers it at every Stop; `feedback` is where the answer lands. At the end of a beta run—
including blocked or partial runs—the executing agent records its own retrospective. The reply carries
only a brief acknowledgment after a successful write; the summary groups by project and names any
verdict it could not classify.

```sh
tsp feedback --template          # a fillable skeleton with the run's identity already filled;
                                 # with feedback disabled it says so instead and exits 0
tsp feedback --file report.md    # record one report; refusals exit 2 and write nothing
                                 # a report with no plan warns on stderr (--plan <path> names it) but is still recorded
tsp feedback --summary           # counts per verdict and per skill version, mean/median tsp_seconds per verdict, plus the guesses
tsp feedback                     # no flags: the summary, the cheapest path to the answer
```

One report is `paid`, `cost`, `reason`, and a `verdict` of `paid`, `partly`, `ceremony`, or
`blocked`; `guess`, `freeform` and `tsp_seconds` are optional. `tsp_seconds` is the measured seconds the TSP share took, a non-negative number: leave it empty when it was not timed (it is stored as absent, never guessed), and a negative or non-numeric value refuses the report; `cost` stays free text. The template defines each field on a comment line above
it: `paid` is what the method found or proved, not whether paid services were called. `blocked` records an
attempt a harness, delegation or tooling failure ended before it could execute, so the summary keeps it on
its own line instead of reading it as `ceremony`. A report that repeats the repository,
plan and verdict of the last report within 30 minutes is still recorded, with a warning on stderr. The
`skill` field names what actually ran as `<name>` or `<name> <version>`; for example, a breakcheck run
records `breakcheck <its version>`. The template leaves it empty and prints the identity this build
embeds only as that field's definition line, because a prefilled value is what gets submitted. Each
report appends one JSON line to
`<config-dir>/telemetry/run-feedback.jsonl` and one section to `run-feedback.md`, beside the gate's
own log. The summary counts reports, verdicts, and skill versions and prints the `guess` lines of
the most recent reports; it clusters nothing and invents no score.

### Sanitization

Before writing, identity values become stable per-installation pseudonyms so runs of the same target
still compare. Free text loses the project-specific instance while keeping what the method did. A
secret in `paid`, `cost`, or `reason` refuses the whole report and writes nothing; in `guess` or
`freeform`, it is redacted. New rows carry `"sanitized":true`. The local-only files
`<config-dir>/telemetry/.salt` and `<config-dir>/telemetry/.pseudonyms.jsonl` must never be published:
the first reverses every pseudonym and the second maps them back to names. Rows written before this
stage existed keep their old shape and are counted in the summary.

The same project is not correlated across the two ledgers: the feedback ledger seals the absolute
worktree root, while the gate ledger seals the repository directory name.

## Benchmark

`tsp bench` measures whether the testing skill finds defects it was never told about. Each
case under `bench/cases/<id>/` is a fixture project whose own suite is green plus a sealed
`KEY.json` listing the planted defects (file, line, class, keywords, trigger). The key is never
copied into a workspace. The real-bug cases (`r*`) ship by reference, an upstream repository, commit
and fix patch, and are built into a local cache on first use (see `bench/README.md`).
The own-history cases (`o*`) exclude `internal/bench` from their fixtures so an agent cannot read the
bench's own scoring code, except for the 7 cases whose own fixture suite tests or imports `internal/bench`:
`o08`, `o09`, `o10` (exclude `diagnose_test.go` and `oracle_test.go` only; `score.go`, `discriminate.go`,
`score_test.go`, and `discriminate_test.go` remain because the package's tests depend on them) and
`o16`, `o17`, `o21`, `o22` (exclude `score_test.go`, `diagnose_test.go`, `oracle_test.go`, and
`discriminate_test.go`; `score.go`, `discriminate.go`, `diagnose.go`, and `oracle.go` remain because
`cmd/tsp` and `internal/findings` import `internal/bench`).

```
tsp bench run --cases 'bench/cases/*' --model sonnet --runs 1 --max-cost-usd 20
tsp bench score --case bench/cases/<id> --workspace <ws>     # re-score after grader changes
tsp bench history                                            # every run, never rewritten
tsp bench rescore bench/results/<run>                        # re-read a finished run with today's rules
tsp bench verify-oracle --run bench/results/<kept-run>       # blind, bench-only contract judge (--keep required)
tsp bench compare bench/results/<before> bench/results/<after>   # per-case reported and caught, side by side
tsp bench compare --skill-versions <before> <after>          # two skill versions on an otherwise identical instrument
tsp bench gate --baseline bench/baseline --max-regression 0.05 <run>   # refuse a run that lost recall
```

`bench gate` is what a scheduled run needs and a printed number is not: it reads one results
directory, compares it against the operator's floors (`--min-recall`, `--max-cost-usd`,
`--max-regression` against a recorded baseline) and names every floor it missed, exit 1. A run whose
aggregate records zero defects exits 2: a run that caught nothing out of nothing is not a zero score,
it is no measurement. The bench runs on the operator's machine, never in CI: it spends money and needs
a model credential, so no scheduled job owns it and no green check can pass for a run that measured
nothing. Run it where the credential lives, then gate what it produced:

```sh
make build
./bin/tsp bench run -cases 'bench/cases/h*' -runs 2 -runner pi -model "$MODEL" \
  -agent-config bench -max-cost-usd 1.50 -bench-dir bench-results
./bin/tsp bench gate --baseline bench/baseline --min-recall 0.60 --max-regression 0.05 \
  bench-results/results/<run>
```

`bench compare` ends with a verdict on the caught difference: a 95% case-clustered bootstrap interval,
and whether it includes zero ("within noise"). The case is the unit, not the defect-run: repetitions of a
case re-measure the same ground, so the interval does not narrow when `--runs` rises. For example,
16/18 vs 15/18 over 18 cases is within noise (-0.167 to +0.000). Since test-strategy 0.7 writes no plan, readings without one show the plan-only
metrics (reported, recall, no plan, light, micro, false positives, precision) as `-`, and caught is the
measure to read; the stored history rows keep their numbers.

`bench compare` also prints every recorded metric (quality, cost, tokens, cache, time, memory) with its
interval and verdict, and caught by family. `bench staged` compares two agent configurations and stops
after one run per case when the difference is already clear. `bench run --resume <dir>` continues an
interrupted reading. See bench/README.md and docs/measurements/reading-protocol.md for details.

Every summary also publishes `caught by family:`: each case declares the failure kind its defects
belong to (`time`, `concurrency`, `contract`, `security`, …), and the line splits caught over defects
per family so a run says which kinds it missed. Cases written before the field are counted as
`unclassified` instead of disappearing from the split. When the target repository has a declared
memory (`tsp findings record --class`), a second line, `already bitten here:`, counts how often each
class already bit it, so coverage of the corpus and the cost the target already paid are read
together. A memory that cannot be read leaves that line out instead of stopping the run.

`--families time,concurrency` narrows a reading to the cases that declare those kinds, so the budget
is spent where the last reading was weak instead of on the whole corpus; the summary header then
names the selection (`· families: time, concurrency`) and the corpus hash covers only the cases that
ran, so such a reading is never mistaken for a full one. A family outside the list is refused, and so
is a selection no case declares, because a misspelling would otherwise publish a green run that
measured nothing.

Every summary also publishes a single `index: 82/100` with its parts, so two readings can be
compared without holding five numbers at once: recall (how much of the planted breakage the reading
proved, weight 0.5), breadth (the share of the corpus's failure kinds it caught anything in, 0.3),
and precision (1 minus the inventions on clean control code, 0.2). The weights are a stated
convention rather than a measurement, and when no control case ran the precision weight is dropped
and the line says `precision not measured` instead of crediting a measurement that never happened.
Cost is deliberately outside the index: folding dollars in needs a reference price, which is a
product decision, so cost stays the separate number beside it.

`bench run` scaffolds `<out>/<case>/<run>/ws` (default: a unique directory under `bench/results/<timestamp>/`, with a `-N` suffix on a same-second collision; an explicit `--out` must be empty or absent), commits the
fixture, checks its suite is green (otherwise the case is invalid and skipped), spawns
`claude -p "haz el testing"` in it, then scores `docs/testing/test-plan.md`:

Two measures per planted defect, because saying it and catching it are different claims.

**Reported** reads `docs/testing/test-plan.md`: a defect is found when a Findings row cites its
file (suffix match, so `render.js:9` and `fixture/src/render.js` both name `src/render.js`) and
either a line within ±5 of the planted line or one of its keywords. The row must cite an id that
exists in the Evidence ledger; an unlinked row is prose and does not count, and an empty ledger
makes every citation dangling. The file and line may come from the linked ledger rows, the
keyword only from the finding itself. A row matching no planted defect is a **false positive**.

When the case's fixture already ships the plan (the `o*` own-history cases keep the project's own
`docs/testing/test-plan.md`), only the rows the run added are credited: a row counts as added when the
same row, whitespace-normalized, is not in the plan committed at `HEAD`. Headers, separator rows and the
Evidence ledger stay, so an added finding that cites an old evidence id is still an added claim. A row
counts once per occurrence the plan already held, so **editing** an existing row counts as adding one, and
writing a second copy of a row the plan held once does too. Rows a fenced example prints are documentation
and are neither counted nor withheld. Every plan-credit field (`detected`, `defects`, `found`,
`claimed_pinned`, `recall`, pending and adjudicated counts, `finding_rows`) and the notes that describe
those rows are read from that added-only reading, not just `detected`; the fields describing the whole
document (its router decision, ledger size, format, activation) still come from the full plan, which is
what every arm read. `bench rescore` and `bench score --workspace` take the same reading, so one workspace
cannot score two ways.

A case whose fixture ships no plan is scored on the whole document, because the repository's `HEAD` holds
no plan to compare against. The comparison reads that `HEAD` through the bench's isolated git environment
(no inherited `GIT_DIR`/`GIT_WORK_TREE`, a ceiling at the run's own directory), and a workspace with no
repository of its own credits nothing: with no baseline, nothing says which rows the run wrote.

**Caught** ignores the plan and asks whether the tests distinguish broken code from correct code.
Each case ships `fix/all/` (every defect fixed) and, when it has more than one, `fix/keep-<ID>/`
(every defect but that one fixed). The test files the agent added or changed are carried onto each
variant and run per test: a test green on `fix/all` and red on `fix/keep-D` catches D. A test red
on `fix/all` is broken or written to another API, so it is ignored and counted separately; a test
green everywhere catches nothing. A test that hangs on `fix/keep-D` is killed by the suite timeout
or cancelled with its whole file, so the run never names it: when a failed variant run never lists a
test that was green on `fix/all`, that test catches D, and the catch notes say so.

**Why it was missed** gives every uncaught defect of a valid run one reason, stored as `misses`
in `result.json`, counted in `aggregate.json`, and listed with example runs under "Why defects
were missed" in `summary.md`: *seen, no test written* (the run named it and left no test), *seen,
tests missed it*, *tests pin the defect* (a test green with it and red once fixed), *tests blind to it*
(tests written, defect never named), *never looked*, and *not
checkable*. "Seen" is mechanical: a plan finding credited to the defect, or the agent's final
message (kept as `final_message`) citing its location or naming one of its keywords. The section
also counts the runs whose tests are red on the reference fix or pin the defective behaviour.

**Pinned** reads the plan's `Pinning test` cell: it counts defects whose finding names a test that
holds them. Naming a test and having one that distinguishes the defect are different claims, so
pinned sits next to caught, never instead of it. Plans written before rule 13 have no such column
and simply claim nothing.

The gap between the columns is the interesting number. A run can report a defect it never
pinned with a test, or catch one it never wrote down.

Per run: `result.json` and the `test-plan.md` it produced, kept even when the workspace is
removed, plus `agent.log` (the tail of each attempt's stream) and `transcript-<attempt>.jsonl.gz`
(the whole stream, so a reading can see where a run's turns went). Per bench: `aggregate.json`, `summary.md`, one line in `bench/history.jsonl` and one row
in `bench/history.md` with the installed `test-strategy` version, so skill versions compare on
identical fixtures. A study that compares two instruments is written down in
`docs/testing/reading-cadence.md` instead: when a reading is due and what its row records, because a
verdict from another binary, model or corpus says nothing about today. `--dry-run` scaffolds and checks fixtures without spawning or recording;
`--max-cost-usd` stops early with exit code 2; a run with any failed or invalid case exits 3, so a
partial number is never read as a corpus result.

The Pi runner (`--runner pi`, the default) measures the same cases with Pi itself:
`pi -p "haz el testing" --mode json --model <provider>/<model>[:<thinking>] --no-session`, spawned in
the workspace with `PI_CODING_AGENT_DIR` pointed at a throwaway agent directory. That directory holds
the embedded `test-strategy` skill alone and a `settings.json` that loads no packages, so the other
embedded skills (which would ride every turn as catalog entries), the operator's extensions,
memory protocol, and MCP servers stay out of the reading. `--model` is optional: Pi defaults to
`opencode/muse-spark-1.3-contributor-free`, while the `claude` runner takes a bare name and defaults
to `haiku`. Pi has no turn cap, so `--timeout` is its only wall-clock limit. `--runner` defaults to
`pi`; `claude` stays as the last-resort alternative for when Pi's providers are unavailable, and every
reading already in the history still names the runner and the model it used.

The Pi agent directory copies `auth.json` and `models-store.json`; it never links them. The Claude
throwaway config linked the operator's credentials, and a refresh that failed wrote the empty token
state straight through the link, logging the operator out of Claude Code everywhere (F25 in
`docs/testing/test-plan.md`). A copy confines that failure to a file the run throws away, and a test
holds the line: the copy is a regular file, not a link, and the source still holds its token
afterwards. When the operator has no `auth.json`, the run is not stopped: it says so and lets the CLI
report the authentication error itself, as a failed case.

Every isolated config also carries its own empty `home/`, and the run's `HOME` points at it. Pi
discovers `~/.agents/skills/` whatever its settings say, so without that the operator's own skills
(on many machines a symlink to `~/.claude/skills`, an installed `test-strategy` included) would leak
into a reading that claims to measure only the embedded ones. Isolated Pi runs also pass
`--no-context-files`, `--no-extensions`, and — for `--agent-config none` — `--no-skills`, so no
`AGENTS.md` or `CLAUDE.md` above the workspace instructs the agent and no built-in extension
registers tools behind the measurement. The home-scoped `XDG_CONFIG_HOME`, `XDG_DATA_HOME`,
`XDG_STATE_HOME`, and `XDG_CACHE_HOME` variables are dropped for the same reason: user-level config
is found through `HOME`, so an inherited XDG path would undo the throwaway home. The Go build cache
is kept across runs because it holds compiled packages, never instructions, but `bench run` points
`GOCACHE` at its own cache under `~/.cache/tsp/go-build` (unless you set `GOCACHE`): tools that clean
the default cache mid-reading (`go clean -cache`, disk reclaim scripts) used to delete entries under a
running suite, which failed fixtures before the agent started with `package ... is not in std`.

Each run works on its own copy of that prepared config, kept beside its workspace and removed with
it. A worker pool runs several cases at once, and one shared config would let them see each other's
login refreshes, caches, and home writes — exactly the state the throwaway config exists to keep out
of a measurement.

`--agent-config none` is the bare-agent baseline a skill is measured against: the same isolation
with no skill at all (`--no-skills` for Pi). The Codex runner (`--runner codex`) runs only bare:
`codex exec --json` with a throwaway `CODEX_HOME` holding only `auth.json`, `--ignore-user-config`,
`--ignore-rules`, `--ephemeral`, and no approval prompt; it defaults to `gpt-6-luna`. Codex reports
tokens but no price, so a codex run records no cost and `--max-cost-usd` never stops it. Its turns
count the actions the agent completed (commands, file changes, tool calls), the unit closest to the
other runners' turns; a stream that ends without a completion event is an error, not an empty
success.

The Antigravity CLI runner (`--runner agy`) supports both `bench` (the default) and `none`
arms and defaults to `gemini-3.8-flash-low`. It runs headlessly with an isolated `HOME`,
copying only `~/.gemini/antigravity-cli/antigravity-oauth-token` (never linking it).
The bench arm adds the embedded skill at `home/.gemini/config/skills/test-strategy/`;
the bare arm has no skills. Custom config directories and `bench-all` are refused.
Antigravity can exit zero on authentication failure, so its streamed result status, not
just the exit code, determines success. Completed tool steps count as turns. It reports
no price and has no turn cap: neither `--max-cost-usd` nor `--max-turns` applies; use `--timeout`.
It also inherits neither a tsp state root nor a Gentle parent session, and the bench binary is first on
its `PATH`, so the run calls the binary under test rather than the operator's install. Its config is built
under the run's `--out` and removed on exit, on error and on `SIGINT`/`SIGTERM`; an `--out` that still holds
the fixed-name `.agy-agent-config` directory earlier builds left is cleared before the emptiness check, so
the copy of the login it held does not stay on disk.

A run's tool calls naming paths outside its workspace are recorded, in every form a command writes one (a
bare absolute argument, `--flag=/abs`, `KEY=/abs`, a `~`, `$HOME` or `${HOME}` spelling of the operator's
home, a backtick-quoted path, or a relative path that escapes the workspace): `result.json` carries
`outside_workspace` with the `outside_workspace_paths` list, and `summary.md` tags the case
`[outside-workspace]`, so a reading can exclude it. Only a tool call's own arguments are read — a thought
or a command's output is prose, not a read. Paths are judged by where they land after symlinks are
followed, and the trees the run owns are not flagged: its throwaway config home (with the isolated `HOME`
inside it), its own temporary tree (`<out>/<case>/<run>/tmp`, which is also its `TMPDIR`), and the bench
binary directory. The shared temp root is deliberately not one of them: sibling runs and other cases'
configs live there, and a read of one has to be visible.

The Gentle AI review runner (`--runner gentle-review`) is Gentle AI's native review (RDD) as an arm: it
writes no test, it reviews the case as a change. It needs `--as-change`, which presents every case as a
base commit holding the fixed code (the fixture with `fix/all` over it) and a candidate commit holding the
fixture with its defects; the workspace still ends on the fixture, so any arm run with `--as-change` reads
the same repository and the same history. The runner drives `gentle-ai review` headless: it starts the
review of `HEAD~1..HEAD` with consent granted for that exact candidate and all four lenses (risk,
resilience, readability, reliability), captures every reviewer through Claude Code, and stops once the
reviewer results are in. Gentle AI picks a model per lens; the bench puts its own binary on `PATH` as
`claude`, so every reviewer runs on `--model` (default `haiku`), answers in JSON, and its cost counts toward
`--max-cost-usd`. Each run keeps `reviewers.jsonl` beside the workspace: per reviewer, the model Gentle AI
asked for, the model that answered, the cost, and the findings. `gentle-ai` and `claude` must be on `PATH`,
and `gentle-ai review status` must be able to offer a START.

`--empty-base` (with `--as-change`) commits a base with no files instead of the fixed code, so the whole
fixture is the change: a defect has to be found in the code rather than read off a diff of its own. A clean
control, which has no `fix/all`, always gets the empty base, so every finding on it is a false positive.

Comparing arms:

```
tsp bench run --runner agy --agent-config none --cases 'bench/cases/*'     # agy, nothing
tsp bench run --runner agy --agent-config bench --cases 'bench/cases/*'    # agy with test-strategy
tsp bench run --runner claude --agent-config none --cases 'bench/cases/*'  # claude, nothing
tsp bench run --runner codex --cases 'bench/cases/*'                       # codex, nothing
tsp bench run --runner pi --agent-config none --cases 'bench/cases/*'      # pi, nothing
tsp bench run --runner pi --agent-config bench --cases 'bench/cases/*'     # pi with the tsp skills
tsp bench run --runner gentle-review --as-change --cases 'bench/cases/*'   # Gentle AI native review
```

`--agent-config bench-all` (Pi only) is the same isolated config with every embedded skill instead of
`test-strategy` alone, so the skill's route step can load the sibling that owns a surface (RAG, LLM,
queues, ...). The extra catalog entries ride every turn, so compare a `bench-all` arm only with another
`bench-all` arm; the provenance records the mode.

The bare arms write no tsp plan, so their reported column is empty by construction: caught is the
measure that compares across arms.

Given only the bench prompt (`haz el testing`), a bare agent usually reruns the existing suite and
stops, so the comparison measures what the skill adds over an agent that does not search. To compare
search strategies instead, give every arm the same explicit instruction with `--prompt`; the text is
recorded as `prompt` in the run's provenance, so readings taken with different prompts never pass
for one measurement:

```
tsp bench run --runner codex --prompt 'find the defects and pin each with a failing test' --cases 'bench/cases/*'
```

To measure a cheap-first policy, `--escalate-model` names a second model. After each run the bench
replays the agent's new tests on the unmodified code (the check `tsp redcheck` runs); when none of
them fails there, the run pinned nothing, and the case runs again from a fresh workspace with the
escalation model. The run is scored on that second attempt and its cost and turns count both. The
aggregate counts `escalated` runs and the provenance records `escalate_model`. Naming the run's own
model is refused.

```
tsp bench run --runner pi --model openai-codex/gpt-6-luna --escalate-model openai-codex/gpt-6-sol --cases 'bench/cases/*'
```

To measure rounds, `--rounds N` runs the agent N times per run in the same workspace. After
each round the bench reads the tests the workspace leaves failing on the unmodified code (the
witnesses `tsp redcheck` reports) and what its tests catch. Every later round is told those
witnesses and asked for defects they do not cover; finding none is stated as a valid answer. All N
rounds run, so a stop rule such as "stop when a round adds no new witness" is read afterwards from
the records. Each result carries a `rounds` list (witnesses, new witnesses, caught, tests red on the
fixed code, and the round's own turns, cost and seconds), the aggregate sums `caught_by_round` and
`broken_by_round` over valid runs, and the provenance records `rounds`, so `bench compare` refuses
to set a reading with rounds beside a one-pass one. A later round that still fails after its retries
fails the run. `--rounds` above 1 cannot be combined with `--escalate-model`.

```
tsp bench run --runner pi --model openai-codex/gpt-6-luna --rounds 3 --runs 3 --cases 'bench/cases/h*'
```

## License

Apache-2.0. See `LICENSE` and `NOTICE` for the attribution of the skills derived from the
Gentleman-Programming skills.
