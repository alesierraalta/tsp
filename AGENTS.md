# Working on tsp

`tsp` is a Go command-line tool that makes coding agents test their changes. The agent does the thinking: it reads a contract, writes failing tests, fixes. `tsp` does what must not depend on a model: it runs the tests, records the defects they prove, checks the plan and blocks a push that skipped the work. This file is for changing `tsp` itself. For what users see, read `README.md`.

## Where things are

| Path | What it holds |
| --- | --- |
| `cmd/tsp/` | One file per command (`findings.go`, `plan.go`, `redcheck.go`...). Reads flags, calls a package, prints. `main.go` dispatches. |
| `internal/` | The logic, listed below. |
| `assets/skills/` | The instructions agents receive. They are product text, installed on the user's machine. Changing a sentence changes how agents behave: measure it. |
| `assets/hosts/pi/tsp.ts` | The Pi extension: when a round starts, the messages, the `git` wrapper. Its tests are in `tsp.test.mjs`. |
| `bench/cases/` | Benchmark projects with **defects planted on purpose**. Never fix code there. `KEY.json` lists the defects. |
| `docs/measurements/`, `docs/decisions/` | Why things are as they are. |
| `.claude/skills/` | Procedures for this repository: measuring a change, releasing, running tsp on itself. |

The round an agent runs: `findings record` stores the tests that fail without the fix, `findings next` says what is owed until nothing is, and the push guard refuses a push whose change no round covers.

### The big packages, file by file

- **`findings`** — the round. `record.go` is `findings record`; `findings.go` stores and reviews; `loop.go` is `findings next`; `planfollow.go` updates the plan's rows; `coverage*.go` decides whether a round covers the change; `pushguard*.go` reads a `git push` and blocks it; `locate.go` finds the repository and the change.
- **`plan`** — the test plan, a Markdown file. `plan.go` parses and checks it; `follow.go` and `settle.go` write a row's status; `add*.go` add rows; `gaps.go` and `techniques.go` say what is untested; `security_*.go` is the security section; `plan_lock_*.go` stops two writers.
- **`bench`** — two things. `redcheck*.go` is the product: it runs a change's tests with and without the fix and names those that fail only without it (`pertest.go` reads each runner's output, `env.go` prepares the environment). The rest is `tsp bench`: `run.go` and `staged.go` run agents on cases (`run_once.go` is one run of one case, step by step), `aggregate.go` totals the runs and `summary.go` prints them, `*_agent.go` is one file per agent, `score.go` and `oracle.go` grade, `compare*.go` compares two readings.
- **`surface`** — the inputs of each changed function and where they end up. `surface.go` runs the probe and reads the change, `gowalk.go` is Go, `jssurface.go` and `jswalk.go` JavaScript and TypeScript, `pysurface.go` Python.
- **`gate`** — the Stop hook: whether an agent may finish its turn.

### Every package

| Package | Answers |
| --- | --- |
| `admit` | Runs the commands of the plan's Evidence rows and records which held. |
| `arch` | Does the change import something the layers in `.tsp-arch.json` forbid? |
| `assets` | The embedded skills, as a file system. |
| `base` | Which commit is the change compared with? |
| `bench` | See above. |
| `buildinfo` | Which build is this? |
| `calibrate` | Would the testing notice a defect planted now? |
| `check` | `tsp check`: is the change tested, asked from the repository alone (CI)? |
| `ci` | Why is this CI slow, from the history of its runs? |
| `citation` | Reads `file:line` references. |
| `doctor` | Is tsp installed well, and what can this machine do? |
| `evidence` | Which rows of a plan's Evidence table count as observed? |
| `feature` | The optional features and whether they are on. |
| `feedback` | The agent's reports about tsp itself. |
| `filelock` | A file lock on each operating system. |
| `findings` | See above. |
| `garak` | Reads the reports of the garak LLM scanner. |
| `gate` | See above. |
| `gitdiff` | Which paths did this change touch? |
| `hookcmd` | Reads the command lines a host stores for its hooks. |
| `impact` | Who calls the changed code? |
| `lang` | Which languages is this repository made of, and how are they tested? |
| `manifest` | Which files may tsp write on a host? |
| `matrix` | Do the checks pass in every declared environment? |
| `mode` | Resolves `--mode` for `setup` and `doctor`. |
| `mutate` | Which changes to the code would no test notice? |
| `plan` | See above. |
| `probe` | Which environment settings never reach the program? |
| `quality` | Hygiene of the changed lines: length, repetition, comments. |
| `rehearse` | Does the change still pass once merged on the base? |
| `repair` | Brings a broken installation back. |
| `replay` | Do recorded inputs give the same output before and after? |
| `sanitize` | Removes personal data before anything is stored. |
| `scan` | Turns a scanner's results into findings. |
| `skilltree` | Is the installed copy of a skill the embedded one? |
| `state` | What tsp installed, per host. |
| `surface` | See above. |
| `sync` | Installs the skills and the hooks. |
| `telemetry` | The local record of what tsp did, without content. |
| `testlocale` | Tests about this repository: where tests go, this guide. |
| `testutil` | Helpers for tests. |
| `tui` | The interactive menu. |
| `update` | Is there a newer release? |
| `verify` | Checks a change with a reader that did not write it. |

## Checking a change

```bash
make build                               # bin/tsp
go test ./internal/<package>/            # what you touched
make vet                                 # formatting and vet, as CI
node --test assets/hosts/pi/tsp.test.mjs # when you touched the Pi extension
```

`internal/bench` and `internal/findings` take minutes: run one test with `-run` while you work, and the package once at the end. The whole suite is `make test`; CI runs it in parts.

Every change owes a round of tsp on itself: `.claude/skills/tsp-on-itself/SKILL.md`.

## Rules the code follows

- **A false "all good" is worse than a refusal.** What could not be judged is named, never counted as passed.
- **Exit codes are a contract.** Hooks, CI and agents branch on them; `--json` fields too. Change one only on purpose.
- **Messages are read by agents.** Each says what happened and the command that comes next.
- **Findings and state live outside the user's repository.** Following a round never makes its tree dirty.
- **Tests go through the public entry point**, one per rule.
- Go standard library only. `cmd/tsp` holds no logic a package could hold.
- Commits are `type(scope): subject (#issue)`; the pull request says `Closes #issue`.
