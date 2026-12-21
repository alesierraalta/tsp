# Plan, Ledger, Audit, Rehearsal, and Repair

Use this reference when an audit-grade plan/ledger (`tsp plan`), request criteria tracking, real-run journey admission, integration rehearsal, or a repair round is requested.

## TSP Availability & Core Invariants

`tsp` is on PATH: confirm it with `tsp version`. Never probe with `command -v tsp` or `which` under `timeout`: `timeout` cannot run a shell builtin, so the probe fails and reads as "tsp is missing". Only when `tsp version` itself fails is TSP unavailable; say so in the report.

1. **No claim without execution**: every finding and every "works" carries an evidence record; a reasoned item stays an unverified hypothesis until it is executed.
2. **Regression gate**: a diff is validated only when the existing suite stays green and the blast-radius checks are verified.
3. **Layer sweep**: surfaces are probed across each architecture layer, not only where the change happens to live.

What a run leaves behind is the suite it committed, not a regression net: a witness that stays local (a `testLocales/` directory, an untracked file, a probe that only exists as a command someone ran) is not in the repository's suite, so the run names the ones that stayed local instead of implying a wider net than it cast. Do not change source code except the candidate fix you write for `tsp redcheck --falsify`, which the command restores.

To verify a pinning test mechanically, write the candidate fix in the source, run `tsp redcheck --falsify` (never revert by hand: the command restores the source), and count only tests it names `witness`; a `wrong_reason` test is not a witness.

## Request Criteria & Published Contracts

- Treat the plan's `## Request` or the issue text pasted by the operator as promises; probe every acceptance criterion. Write one `## Request criteria` row per criterion: disposition `covered`, `blocked`, or `na`; `covered` names the Finding or Evidence row answering it in Source, while `blocked` and `na` require a reason.
- What the change publishes: `.tsp-contracts.json` at the repository root declares the paths other people consume (a CLI flag or output, a config key, an HTTP response, a stored schema, an export), the same convention as `.tsp-arch.json`.

## 6a. Technique Decisions

Every promise gets one decision per technique in `references/verification-techniques.md`, written in the plan's `Technique decisions` table as `applied` or `not-applicable` **with its reason**: a bare label is not a decision somebody can read, and `tsp plan gaps` refuses a row that carries no reason. Every promise decides all six techniques: a promise that decides some and omits the rest is refused too, because an omission and an inapplicable technique read the same. Read the criteria before choosing: applying a technique whose criteria the promise does not meet spends runs on a check that cannot fail for the right reason, and the controls on the bench measure that over-application as well as the catches. When the written requirement states no expected result for a promise, the row is `open-question` with `-` in the Technique cell, and the operator is asked: never write a test that asserts a guessed value, because it enforces a rule nobody wrote. `tsp plan gaps` counts an open question as owed, so a run that lists one cannot report its coverage as complete.

## 6b. Chaining: Pin What Another Reviewer Found

When a reviewer produced findings (a native review, another agent, a bug report), hand them to the plan and try to pin each with a test that fails now: `tsp pin --findings <the review's findings file>` adds one row per finding, `tsp pin --record <id> --test '<suite path> :: <test name>'` records the test and **runs it** — it is refused when the test passes, so a pin is only a pin when it fails on this code — and `tsp pin --block <id> --reason` or `--refute <id> --reason` says why one could not be pinned. Never report a pin you did not record.

## 6c. Run Applicable Journeys Through the Real Interface

Take each changed or requested user-visible promise from its written contract; use the diff only to locate the public surface. For an applicable journey, use `real-run-validation` when installed and drive the built CLI, running service, or other real public interface. Do not stop at reading code or at a green suite. Reuse an existing project recipe or the plan's `Real-run recipes`; otherwise write the start command, isolated data, requests, and expected result there (or in the evidence row's Inputs and parameters on a micro plan). Make a normal observation and the relevant failure, retry, or boundary the contract calls for. For a cost or performance promise, measure the documented budget separately from response correctness. Never invent a budget. Prefer temporary state and loopback; a shared DEV or production environment is not required and is never targeted without explicit permission.

Before reporting, record the contract, candidate revision (and whether it is dirty), command, actual outcome, and evidence ID in the plan. For reproducible observations, use `tsp plan admit` with `--execute --only <ids>` scoped to the journeys driven in this run. Each Admit cell takes one bare command; put multi-step setup in a bounded project-local script. Record a new digest only for a new observation using `--record <ids>`; replay an existing digest without re-recording it. Review the recipe before running it: do not auto-execute unrelated ledger entries. Report each journey as `passed`, `failed`, `unavailable`, or `not applicable` with its reason. A product mismatch is `failed`; missing permission, tooling, data, a safe target, or an unexercised required budget is `unavailable` for that claim, not a pass. Use `not applicable` only when no affected promise requires that interface. A recipe that reproduces a known failure proves the observation, not that the defective variant passed. No second user request is needed to do this step.

A journey whose contract needs an external dependency — an identity provider such as Keycloak, a database, a
queue, an object store, a mail sink, a third-party API — is never left `unavailable` or `not applicable`
because the dependency is not already running. Run the REAL service in a disposable local instance: pinned image
or binary version, synthetic seed config, loopback only, torn down after the run. Reuse the project's existing
fixture or write the recipe into `Real-run recipes`; a missing fixture is a gap to close, not a reason to skip,
and a mock or fake of the dependency is not a real run. `unavailable` is only for a real dependency that
cannot run locally at all, and it names what was tried and the blocker. Never real credentials, and never a
shared DEV or production target; prefer the `docker-test-containers` skill for the disposable instance.

Measure the disposable instance, not just the journey: record its startup time to readiness and the disk before
and after with `docker system df` — teardown leaves no container, volume or image left behind (delta zero).
Start every run from one pinned image reused across runs, never a new tag built per run, label the test
containers `ephemeral=1` with `--rm` and trap teardown per `docker-test-containers`, and wait on readiness,
never a fixed sleep. A leftover container, volume or image is a defect to clean and fix, not an accepted cost.

## 6d. Rehearse the Integration

When the change is committed and has a base it will merge into, run `tsp rehearse` with `--base <upstream>` and `--suite '<suite command>'`, `--plan` with the plan path so the change's admitted evidence is replayed in each combination, and `--prs` so every open pull request into the same base is rehearsed (add `--with <ref>` for a branch that has no pull request). It merges the change onto the base, alone and next to each of them, in throwaway worktrees, and judges each combination: `clean`, `merge-conflict`, `suite-failure`, `refused-evidence` (a pinned observation no longer holds there) or `unavailable`. Report every combination that is not clean with its detail and the pull request it involves, and the `pr-selection` line saying which pull requests were rehearsed and which were skipped. `unavailable` is never a pass: an uncommitted change, a missing `gh`, or a combination that could not be built is reported as such, and the change is not called ready on that combination. A worktree protects the checkout, not the host: the suite and evidence can execute code from a companion. Use `--prs` only if all selected PR code is trusted for local execution; otherwise use `--with` only for trusted refs and mark the remaining combinations unavailable. Without a base (a repository with no upstream), say why rehearsal does not apply.

## 6e. Unrelated Real Failures (Pre-existing Diagnosis)

When a run uncovers a real failure that is unrelated to the current change, never dismiss it with a bare `pre-existing`, `preexistente`, or `base-only` label. Diagnose why it exists, check whether it came from an unseen change relative to a prior TSP run, triage whether an issue should be tracked, and record the backed diagnostic in `## Pre-existing diagnostics`:

1. **Prove unrelated on base and real defect.** Reproduce the failure against the base revision (e.g. a clean base worktree or `git show` / base checkout) and confirm it violates a real contract or breaks a real test rather than local setup noise. Record the observed command and output with `tsp plan add-evidence`.
2. **Diagnose the root cause.** Trace the concrete mechanism and origin using `git blame`, `git log -S`, or `git log -L` on the failing code path. State the technical reason the defect exists (commit, condition, broken invariant), never a bare causality label.
3. **Cross-check prior TSP runs (unseen-change validation).** Inspect prior TSP artifacts before classifying:
   - `docs/testing/test-plan.md` (existing `## Findings`, `rejected`/`wontfix` rows, `## Execution log`, baseline and finding fingerprints),
   - `~/.config/tsp/reviews/<repo>/INDEX.tsv` when present,
   - prior unchecked `tsp impact` dependants and commits landed since the last TSP run.
   Classify `Prior TSP check` using the closed vocabulary with concrete `--prior-tsp-evidence`:
   - `unseen-change`: a commit or code path changed after or outside the last TSP run's fingerprint/scope.
   - `not-in-prior-run`: a prior TSP run existed, was checked, and did not cover this surface or file.
   - `no-prior-run`: no prior TSP plan or review index exists for this repository.
   - `already-known`: already captured in a prior TSP plan or review (cite the prior row ID, commit, or fingerprint).
4. **Issue triage (human-confirmation gate).** Check whether the defect is already tracked before deciding:
   - Search existing issues with `gh issue list --state all --search "<keywords>"` (when `gh` and a remote are available) and inspect `rejected`/`wontfix` rows in the plan.
   - Classify `Issue decision` using the closed vocabulary with concrete `--issue-evidence`:
     - `create-issue`: real, untracked defect. Record the duplicate search result and proposed issue title/summary. **Never execute `gh issue create` automatically**: present the root cause, prior-TSP result, and proposed issue to the human and wait for explicit confirmation before opening any GitHub issue.
     - `already-tracked`: cite the existing issue (`#N` or URL) and the search/lookup output.
     - `wontfix`: cite the recorded `wontfix` decision, plan row, or explicit technical rationale.
     - `not-an-issue`: explain with concrete evidence why no issue should be opened.
5. **Record and verify mechanically.** Execute in order:
   - `tsp plan add-evidence ...` (record the base reproduction / diagnostic observation),
   - `tsp plan add-finding ... --causality pre-existing --evidence <id>`,
   - `tsp plan add-diagnostic --finding <id> --root-cause "<why>" --prior-tsp <status> --prior-tsp-evidence "<detail>" --issue-decision <decision> --issue-evidence "<detail>" --evidence <id> --backing "<detail>"`.
   Then run `tsp plan check --base <ref>` and `tsp plan gaps`. Both fail closed if any `pre-existing` finding lacks a valid row in `## Pre-existing diagnostics` or carries placeholders (`-`, `TBD`, `TODO`, `N/A`, `none`, `unknown`, `revisado`, or bare `pre-existing` as `Root cause`). Bare `tsp plan check` (no `--base`) does not gate this: it validates the diagnostic rows that exist but reports `well formed` when a `pre-existing` finding has no row, so the gates are `tsp plan check --base <ref>` and `tsp plan gaps`.

## 7. Finish by Writing the Plan

The plan is the record a later reviewer and `tsp plan gaps` read, so it is written before the chat summary: `tsp plan init` when the repository has none (`--micro` for a single function), one `tsp plan add-finding` row per defect — `--id`, `--location path:line`, `--severity`, `--data-safe`, `--evidence`, `--status`, `--verdict-by`, `--reason`, plus `--test` for a settled status — and `tsp plan check` then `tsp plan gaps` until nothing is owed. A settled row (`confirmed`, `fixed`, `gap-closed`) is accepted only over an evidence row that was run and recorded: `tsp plan admit --execute --record <id>` writes the `Digest` and `Mode` that `plan check` reads back, and `open` is the honest status for a claim whose command cannot run.

Then report in the chat: each defect as `path:line` plus the test that pins it, the cells that stayed unprobed with their reason, which witnesses stayed local instead of landing in the suite, and each journey step 6c drove or ruled out, with its status (`passed`, `failed`, `unavailable` or `not applicable`), its evidence id and its reason, and the rehearsal's verdict for each combination step 6d ran.

Every defect the chat report names is already a Findings row: a defect that lives only in the report is lost to every reader of the plan. Before sending the report, write it to a temporary file outside the repository (or pipe it) and run `tsp plan check --report <file>` (`--report -` for stdin); fix every citation it names by adding the row or removing it from the report.

Attach a bare, single-line `--reproduction` command to every confirmed finding; it must fail on the code exhibiting the defect. Run `tsp plan check --replay` before reporting, and resolve every refused reproduction. Rows without one are reported as unproven.

A row that names a `Pinning test` claims that test fails on this code: `tsp plan check --pins` runs each one and refuses a row whose test passes, because a witness that passes pins nothing.

On a change, say whether each defect came with it: `--causality introduced` for a line this work changed, `pre-existing` for one already there. `tsp plan check --base <ref>` refuses an `introduced` finding whose file the change does not touch, and both `tsp plan check --base <ref>` and `tsp plan gaps` refuse a `pre-existing` finding that has no valid row in `## Pre-existing diagnostics` (recorded with `tsp plan add-diagnostic` per §6e).

## 8. Repair Round

When the operator asks to fix the defects this run recorded, the work is the repair, not another pass: change the source so each defect is gone, run the witness that pinned it (it has to pass now, and a witness that still fails says the repair did not hold), then rewrite each row in place with `tsp plan settle --id <id> --status fixed` — the row keeps the witness it already names unless `--test` names a different one — or `tsp plan settle --id <id> --status wontfix --reason '<why>'` when the defect will not be repaired. Close with `tsp plan check --pins`: a `confirmed` row whose witness now passes is refused there, which is the check saying a repair landed without settling its row. The no-source-change rule covers the run that finds and pins defects; a repair round is the one other ask that edits source, and it ends with the rows settled, never with the code fixed and the plan still reporting the defects as pending.
