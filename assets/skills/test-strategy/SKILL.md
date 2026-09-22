---
name: test-strategy
description: "Trigger: haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Organic entry point for testing: infers scope and mode from repository state, builds or resumes a persisted test plan, and executes it through specialized testing skills."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.3.10"
  requires_rdd_plus: "0.3.8"
  scope: [common]
  auto_invoke: "Any request to test something: infer scope and mode from repo state, build or resume the persisted plan, execute it through specialized testing skills"
---

## Activation Contract

Load on ANY request to test something ("haz el testing", "test this") and on the strategic
questions. The phrase is the whole instruction: read repository state, infer mode and scope
from the state table, act. Never ask which mode; one question only if the target is ambiguous.

- **PLAN**: inventory → dispatch existing surfaces → rank → assign → persist; then EXECUTE unless
  asked for the plan only. **EXECUTE**: next pending target → sandbox → sibling → update the plan.

This skill decides WHICH targets and routes; siblings do the work.

## Tooling

This skill targets `rdd-plus 0.3.8`; `rdd-plus version` shows the installed build. Build with
`make build` (which writes `bin/rdd-plus`) and put that binary on `PATH`, or use the published
`go install github.com/alesierraalta/rdd-plus/cmd/rdd-plus@latest` fallback. Without the binary,
copy the template for `plan init`, apply
`plan check` by hand (table shape, findings as rows with `path:line`, existing evidence ids, and
pinning tests), and report that the gate was manual; use CodeGraph plus `git ls-files` for `doctor`.
At the end of every run, record process feedback with `rdd-plus feedback --template` (rule 14).

## Hard Rules

1. **Risk, not the file, is the unit of decision.** Rank qualitatively
   ([references/prioritization.md](references/prioritization.md)); no numeric scores or targets.
2. **Falsifiable evidence per selected risk**: before assigning a sibling, write the failure
   hypothesis — "if <invariant> breaks, this goes wrong" — and its oracle: mutation, contract,
   invariant, negative control, differential, metamorphic, or observed state. Coverage percentage
   is not evidence.
3. **Contract boundary that survives a refactor** ([references/altitude.md](references/altitude.md));
   doubles only at process boundaries.
4. **Legacy: characterization tests first**, labeled as such. **Bug: the reddening test first.**
   The two point in opposite directions: a characterization test asserts what the code does
   today, a reddening test asserts what the contract promises. Never let one stand in for the
   other (rule 13).
5. **The plan records every selected target.** Budget never deletes a row: every selected target
   keeps its row and target rung. Budget changes order and status only, as plan tooling enforces;
   de-scoping is `n/a` with a reason.
6. **Budget is proportional execution.** It decides order and how far the run goes today. Every
   selected target runs to its target rung unless an explicit user cap or testability defect stops
   it; report the remainder. With no cap, the default is every selected target.
7. **Routing is an instruction.** INVOKE the sibling (Skill tool, or read
   `~/.claude/skills/<name>/SKILL.md` and apply it inline where no Skill tool exists); what is
   forbidden is approximating it from memory.
8. **No claim without execution.** Every finding and every "works" carries an evidence record
   per [references/evidence.md](references/evidence.md); `razonado` items are hypotheses.
9. **Regression gate.** A diff is validated only when the existing suite is green and its
   blast-radius rows ran to target rung. Invoke `real-run-validation` only when the diff affects
   a critical user journey or the built artifact's wiring.
10. **RDD receipt.** Follow `_shared/test-receipt-contract.md`: derive a receipt from the evidence
    ledger only when a provider-issued lineage id exists; otherwise the ledger row is the record.
    Evidence is never authority.
11. **Findings persist with verdicts** (template "Findings"). Severity is the consequence class;
    state whether data is safe. Never re-propose a `rejected` or `wontfix` finding unless its
    cited-files fingerprint changed; cite the row when skipping.
12. **Persist before you report, in the shipped shape.** The plan is a set of tables, not a
    document you compose: create it with `rdd-plus plan init` (or copy
    [assets/test-plan-template.md](assets/test-plan-template.md) when the binary is absent) and
    fill its rows. Prose replaces no row, and every finding cell opens with `path:line`. When the
    plan is not `docs/testing/test-plan.md`, declare it so the Stop hook and `rdd-plus check` read
    it: write `.rdd-plus.json` at the worktree root.
    ```json
    {"planPath": "docs/testing/<name>.md"}
    ```
    A plan nobody declares is a plan nothing clears. The declaration is repository-local, so a
    scoped plan cannot silently become the default plan for another checkout. The final message is
    written only after the declared plan is on disk and `rdd-plus plan check` passes: it reports
    findings that are not rows, cite no location, cite an evidence id that does not exist, or
    settle without a pinning test. A finding that exists only in chat does not exist, and one
    nothing can parse is the same thing. Asking the user whether to fix something never replaces
    writing the row first. When the binary is absent, the Tooling section names the fallback for
    each call.
13. **Every confirmed finding leaves a pinning test in the suite, asserting the CORRECT
    behaviour.** A probe in the scratchpad proves the defect once; a test in the repository's own
    suite proves it on every run. The assertion states what the contract promises, so the test is
    RED on today's code and GREEN once the defect is fixed, in that order. Run it both ways and
    record which run was which. Two failures look like compliance and are not: a test that passes
    either way pins nothing, and a test that asserts the defective output is a characterization
    test (rule 4) that turns red the day someone fixes the bug, so it defends the defect instead
    of demanding its repair. Promote through `no-excess-tests`, name it in the finding row, and
    label any characterization test as such in its own name. Promoted tests keep only needed
    one-line intent, the characterization label, and the evidence ledger id; restating or stale
    comments are cut. A finding whose probe was never promoted stays `open`, reason `not pinned`.

14. **Retrospective.** At the end of every run, including blocked or partial runs, write to a
`mktemp` scratch file outside the repository: run `rdd-plus feedback --template`, fill only its
existing fields (`ts`, `repo`, `plan`, `skill`, `build`, `paid`, `cost`, `reason`, `verdict`, and
optional `guess`/`freeform`), then submit with `rdd-plus feedback --file`. Use the skill that
actually ran, including `breakcheck <version>` when applicable; add no parser fields.

## Beta retrospective

Keep the retrospective out of chat: acknowledge it only after the write succeeds; if storage is
uncertain, say so. It reports the method, not ground truth, a readiness vote, or an automatic change.

## Decision Gates

**State → mode and scope** (read state first, always)

| State found | Action |
|---|---|
| No declared plan (`.rdd-plus.json` absent or has no `planPath`) | PLAN the blast radius when the change is bounded (a scoped run), the whole app when it is not, then EXECUTE the first rows, same run |
| Plan exists but predates the template (missing sections or `Baseline:`) | Migrate it: add the missing sections empty, record the baseline (`assets/fingerprint.sh`), treat the tree as changed, then EXECUTE |
| Plan exists, fingerprint unchanged | EXECUTE from the first `pending` row |
| Plan exists, files differ from the plan baseline | Refresh rows in that diff's blast radius, rank first, EXECUTE |
| Plan exists, baseline diff is large or structural | PLAN refresh (keep statuses), then EXECUTE |
| User says "plan only" / "solo el plan" | PLAN, stop |
| User says "calibra el testing" | CALIBRATE ([references/calibration.md](references/calibration.md)) |
| Monorepo with several apps, none named | Ask one question: which app |

**A bounded run plans scoped.** When the trigger is bounded — the operator names one area, file or
module to test, or the diff is confined to one or two files — and it touches none of the classes
below, the run may plan the blast radius instead of the whole app and say so in the plan header:
`Light: <blast radius> · touches <classes>`. Skipped layers keep their row with `n/a` and a reason
in the `Scope` cell; the "Not testing, on purpose" table names what a full run would have added;
and inside the scope nothing is reduced ([references/ordering.md](references/ordering.md)).

Refused, and planned in full, when the trigger is unbounded or touches authentication or
authorization; secrets, credentials or PII; persistence, schema or migrations; money, rounding or
totals; or the public contract — a signature, a format, or documented semantics. A defect fix that
restores the documented contract is eligible. Also refused for a structural diff (renames, a moved
package, a changed interface) or a scope a plan already covers, which is resumed instead.

Scope: a diff means its blast radius first, closed by the regression gate (rule 9); a clean
tree on main means the whole app. A scope may keep its own plan beside another scope's — for
example `docs/testing/test-plan-reports.md` beside an existing `test-plan.md` — closing against
`plan check` on its own path.

**Verdict per target**: probe · pin · none (`n/a`), profiles in
[references/prioritization.md](references/prioritization.md). **Routing** by need: full table in
[references/ordering.md](references/ordering.md); `exploit-testing` owns adversarial probing.

## Execution Steps

**Always first**: resolve and read the declared plan (`docs/testing/test-plan.md` when the declaration has no `planPath`),
`git status`, the diff against main, and the test runner. Pick mode and scope from the state table; state the inference in one line.

**PLAN**

1. Inventory surfaces and entry points with CodeGraph when `rdd-plus doctor` reports it
   available, otherwise with `git ls-files` plus grep: routes, handlers, CLIs, migrations,
   workers, IaC, RAG/LLM surfaces, new dependencies, ports/adapters, and critical journeys.
2. Dispatch only sisters whose surface exists in that inventory: security
   `appsec-adversarial-auditor`; runtime and faults `runtime-reliability-testing`; persistence
   `database-persistence-testing`; architecture `clean-architecture-audit`; IaC
   `iac-safe-auditor`; RAG/LLM `rag-audit-evaluator` or `ai-evals-auditor`; and e2e
   `real-run-validation` only for a critical journey or built-artifact wiring. Also route
   `breakcheck` for a bounded adversarial campaign on one candidate before RDD;
   `dependency-legitimacy` for a new third-party package; `implementation-theater` when
   reachability is uncertain; and `silent-degradation` when no oracle or quality measure exists.
   Use `python-testing-patterns` or `go-testing` for language-idiomatic construction when the
   repository is Python or Go. A layer with no surface stays `n/a` with a reason.
   Assigned-but-never-invoked remains an open routing gap; the router ranks sibling contributions
   and never invents them.
3. Rank ([references/prioritization.md](references/prioritization.md)).
4. Per target, record altitude, target rung L1–L5, failure hypothesis ("if <invariant> breaks,
   this goes wrong"), and oracle before assigning a sibling; then record sibling skill and verdict.
5. Layer matrix (one row per layer plus sandbox); name anti-priorities with reasons. Use only
   `pending`, `in progress`, `done`, `blocked`, and `n/a`; a layer without a surface is `n/a` with
   its reason. `plan gaps` counts a row as swept when its status reads `done`, `fixed` or `closed`,
   and `n/a`, `na`, `none` and `skipped` leave the breadth denominator — marking a layer out of
   scope is a recorded decision, never a silent omission.
6. Record the baseline (`assets/fingerprint.sh`: repo fingerprint; per-finding cited-files fingerprint)
   and persist to the declared plan path (or `docs/testing/test-plan.md` when no path is declared).
   Create it with `rdd-plus plan init --path <plan>`, which writes
   [assets/test-plan-template.md](assets/test-plan-template.md) with every table in place; rows
   start `pending`, and `none` verdict rows start `n/a`. Close with `rdd-plus plan check` (rule 12).

**EXECUTE**

1. Pick the first `pending` row, or the one the user names.
2. Sandbox: throwaway worktree or ephemeral container; environment proof; probes in scratchpad
   or gitignored `testLocales/`.
3. Invoke the assigned sibling (read its `SKILL.md` and apply it inline where no Skill tool
   exists); it climbs to the target rung without reduction.
4. Promote the reddening probe into the suite through `no-excess-tests`, asserting the promised
   behaviour, then run it twice: RED on the current code, GREEN with the minimal fix or the
   mutation reverted. If the first run is green, the assertion is pointing at the defect instead
   of the contract: rewrite it before promoting. Those two runs are one evidence row, and the
   test's identity goes in the finding (rule 13).
5. Update the plan: row status, rung, evidence ledger, findings, testability blocks with the
   minimal change that opens them. Write the file, run `rdd-plus plan check` until it passes,
   then report the delta (rule 12).

## Output Contract

This describes the CHAT REPLY, never the file: the plan's structure is
[assets/test-plan-template.md](assets/test-plan-template.md) and nothing else.

Return: inferred mode and scope (one line); plan path and delta; ranked table; layer matrix;
not-testing list; routing ledger (per sibling: `contributed rows` / `invoked` / `skipped` +
reason; an `invoked` entry says how it ran — the Skill tool, or `inline: <path to its SKILL.md>` where
the harness has none — because nothing in the plan tells an inline run from a skipped one;
assigned-but-never-invoked is an open gap); evidence ledger; findings with verdicts and
precision, each confirmed one naming its pinning test; execution ratio (done / rows excluding
`n/a`) and the ordered remainder.

## References

- [references/prioritization.md](references/prioritization.md) · [references/altitude.md](references/altitude.md) ·
  [references/ordering.md](references/ordering.md) (stop rules, full routing) · [references/evidence.md](references/evidence.md) ·
  [references/calibration.md](references/calibration.md) (`assets/seed-mutants.py`) ·
  [assets/test-plan-template.md](assets/test-plan-template.md).
