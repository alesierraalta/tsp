---
name: test-strategy
description: "Trigger: haz el TSP, haz TSP, TSP, haz test stragety, haz test strategy, test-strategy, haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.7.32"
  requires_tsp: "0.9.8"
  requires_tpp: "0.5.1"
  scope: [common]
  auto_invoke: "Any request to test something: find the defects the green suite misses and pin each one with a failing test"
---

Goal: find the defects the existing green suite misses, and leave one test per defect in the
suite that is RED on today's code and would be GREEN once the defect is fixed. What a run leaves
behind is the suite it committed, not a regression net: a witness that stays local (a `testLocales/` directory, an
untracked file, a probe that only exists as a command someone ran) is not in the repository's suite,
so the run names the ones that stayed local instead of implying a wider net than it cast. Do not
change source code except the candidate fix you write for `tsp redcheck --falsify`, which the
command restores. A repair round (step 8) is the one other ask that edits source, and it ends with
the plan's rows settled rather than the code repaired and the ledger still pending. Spend turns on
probes and tests, not on prose: the one document a run writes is the plan, because it is the record a
later reader audits.

`tsp` is on PATH: confirm it with `tsp version`. Never probe with `command -v tsp` or `which` under `timeout`: `timeout` cannot run a shell builtin, so the probe fails and reads as "tsp is missing". Only when `tsp version` itself fails is TSP unavailable; say so in the report.

## Core Invariants

1. **No claim without execution**: every finding and every "works" carries an evidence record; a
   reasoned item stays an unverified hypothesis until it is executed.
2. **Regression gate**: a diff is validated only when the existing suite stays green and the
   blast-radius checks are verified.
3. **Layer sweep**: surfaces are probed across each architecture layer, not only where the change
   happens to live.

Work promise by promise. A pass over the code is not the unit of work: coverage of
promise × class is, and step 6 says when it is complete.

**Route special surfaces.** Look at what the code under test is made of (manifests, imports, directories). For each surface below that it actually has, read that skill's `SKILL.md` and apply its probes to that surface in steps 2-4; its defects are pinned the same way, one failing test each. Skip a row whose surface is absent and a skill that is not installed; plain logic needs none of them.
- RAG retrieval, vector search, embeddings, citations: `rag-audit-evaluator`
- LLM features, prompts, LLM judges: `llm-eval-design`; untrusted content reaching an LLM that holds tools: `llm-redteam`
- Agents that call tools and change state: `agent-eval`
- Terraform or other infrastructure as code: `iac-safe-auditor`
- Database schema, migrations, transactions: `database-persistence-testing`
- Queue, event or webhook consumers: `messaging-eventdriven-testing`
- An API, schema or payload that others consume: `contract-compat-testing`
- Files or durable state that must survive a kill or a full disk, CLIs, signal handlers: `crash-and-process-testing`
- Calls to remote dependencies (timeouts, retries, circuit breakers): `resilience-fault-injection`
- Authentication, permissions, parsing untrusted input, secrets: `appsec-adversarial-auditor`
- Screens, routes, or UI components a user sees (optional): `references/screen-flows.md`

1. **Harvest the promises, from four sources, not one.** A promise is anything the code says it
   will do; every sentence and every name that makes a claim is a probe waiting to happen.
   - The contract: README, specs, doc comments, the documented examples and their stated limits. Treat the plan's `## Request` or the issue text pasted by the operator as promises; probe every acceptance criterion. Write one `## Request criteria` row per criterion: disposition `covered`, `blocked`, or `na`; `covered` names the Finding or Evidence row answering it in Source, while `blocked` and `na` require a reason.
   - What the change publishes: `.tsp-contracts.json` at the repository root declares the paths other
     people consume (a CLI flag or output, a config key, an HTTP response, a stored schema, an export),
     the same convention as `.tsp-arch.json`. When a reviewed path — a file the change against `--base`
     touches, or a path a Findings row cites — sits under one of those declarations, the plan carries
     one document-level line: `Consumers: <who the change reaches>`, or
     `Consumers: none — <the search that found none>`. A bare `none` is refused, because the search is
     what makes the claim reviewable. `tsp plan check --base <ref>` refuses the plan without the line
     and names the reviewed paths that triggered it; a repository that declares no contract owes
     nothing.
   - Every line that asserts something: names that claim a behaviour (`sorted`, `unique`,
     `cached`, `safe`, `idempotent`, `atomic`, `bounded`), comments, type aliases, validation
     branches, and the branches the code does not take. A name that lies is a defect, so treat
     each name as a promise and probe it.
   - The failure classes in step 2: each is a promise the code makes implicitly ("never leaks",
     "never panics", "at most one", "never empty").
   - The evidence this session already has: the diff, the bug report, the log line that started
     the work. A change is a promise list: everything the changed code touches inherits its
     promises, including the callers nobody named.
   When the branch or the working tree has a change against its base, **read that diff first**, before any
   sweep: `git diff --stat origin/main...HEAD` (or the repository's base branch) and `git diff HEAD` for work
   not committed yet. A defect this work introduced sits on a changed line or in code that calls it without
   having been edited, so run `tsp impact --base <base>` next: it lists every caller of the changed code, and
   the callers the change did not edit are probed first, against the contract they state, then the changed
   files, then the rest of the surface. Record which base you read, and if git cannot answer for the workspace, say so and sweep as usual.
   Keep the list as `path:line — promise` while you work; the plan records what you concluded,
   not the narration of how you got there.

2. **Attack every promise by every class it can break in**, not just the documented examples:
   empty and zero, boundaries (exact limit, one past it), non-ASCII and Unicode equivalence
   (composed vs decomposed, case folding like ß/İ), quoting and embedded separators or newlines,
   malformed input, large magnitude or many repetitions (float drift, growth), repeated
   application (idempotence, round trip, parts summing to the whole), time zones and DST,
   concurrency, and every error, rejection and exit-status path. Batch many probes into one
   command (`node --input-type=module -e '...'`, a scratch `go test`) so one turn checks many
   inputs. Prefix every command with `timeout 20` and give tests a timeout
   (`node --test --test-timeout=5000`, `go test -timeout 30s`): a defect that hangs, even in a
   synchronous loop, must fail fast.
   **Resources must not grow.** Whatever the code holds — memory, open files or sockets,
   goroutines or threads, temp files, cache or index entries, connection slots, subscriptions —
   must not grow with repetition or with failures. Drive the same operation N times and then 2N
   and compare a measured quantity (RSS, `/proc/self/fd`, live goroutines, files left behind,
   entries kept): the marginal growth must be zero, and a leak shows as a number that keeps
   climbing. Measure at a size where a leak is visible (thousands, not three), keep the results
   reachable so nothing is collected before you measure, and drive the path that fails too: a
   leak on the error path counts the same as one on the happy path.
   **Load must not degrade the answer.** For a promise about throughput, latency, capacity or
   isolation, run the same correct workload at 1× and at 10× concurrency and check the promise
   still holds: same answer, no error, no growth, latency inside the bound the contract states.
   If the contract states no bound, the probe is "no wrong answer and no growth" — never a
   number you invented.
   When a promise holds for a whole family of inputs (relative order, round trip, never panics,
   parts summing to the whole, idempotence), do not pick the examples yourself: write it as a
   property test that generates many inputs (sizes, positions, values) with a seeded random loop or
   the language's fuzzer (`testing/quick`, `go test -fuzz`, `fast-check`) and asserts the property
   for each. When the input must pass a validator first (checksum, signature, schema), build it
   with the code's own encoder or constructor and then perturb it. Pin the first counterexample as
   its own example test.
   Code under test usually hides more than one defect: after you pin one, keep probing every
   remaining promise and every public operation (each exported function, each command path).
   An invariant ("never", "always", "at most") must hold after every operation that changes
   state, including refunds, undo, reset and retries: drive each one and check it afterwards.
   For equality, dedupe and lookup promises assert the relation (equivalent inputs give equal
   results, `f(a) === f(b)`), not one fixed output value.
   For a promise about cost, work or retention (I/O, allocations, comparisons, retries, entries
   kept) the probe must count the work directly at a size where the defect can show (hundreds to
   thousands of items, or a value big enough to accumulate error), never infer it from one correct
   output. Then check that the counter moves: run it once at one item and once at thousands — if it
   reads the same (or zero) at both, the probe is not measuring the work: keep the measured value
   in a sink or an accumulated total so it cannot be optimized away. For a sequence promise, drive
   the whole sequence the contract describes — the defect often shows only on the third attempt,
   the second rollover or a late operation, not the first.
   **A probe you cannot falsify proves nothing.** Before you accept that a promise holds, name the
   input or the state that would have made the probe fail. If you cannot name it, the probe is
   blind: it will report success on broken code. A probe that passes both a value that satisfies
   the promise and one that violates it measured nothing, and so did a counter that reads the same
   at every size.

3. **The oracle is the contract, never today's output.** If a probe's result differs from what the
   contract promises, that is a defect. If you only know what the code does now, it is not a test.
   Existing tests show today's behaviour too: never copy their expected messages or values as the
   oracle for a promise the contract states differently or not at all.

4. **Pin every defect** in the repository's own test files: one test per defect, asserting the
   promised behaviour, so it fails now. Assert only what the contract states: when it does not name
   a field, type or message, check the weakest observable that proves the promise (it rejects; the
   error mentions the item), never a name you invented. A test pins the whole rule, so it asserts
   every effect the rule promises, and for a rule about a rejection it also asserts that the
   rejected input changed nothing it was supposed to leave alone (stored state, counters, files).
   The test must pass on any correct fix. Run the suite once at the end to see those tests red and
   the rest green; never delete or weaken a test to make the suite green.
   Write the candidate fix in the source and run `tsp redcheck --falsify`; count only the tests it
   names `witness`. A `wrong_reason` test is not a witness — fix the test or report the defect
   unpinned. The command restores the source it read as the fix, so never revert by hand.

5. **Sweep, and say what is left.** A pinned defect is one cell of the matrix, not the end of the
   pass: after each pin, go back over the promises you listed and the classes you have not yet
   driven and probe those. Each sweep starts from what is still unprobed, never from the start.

6. **Stop when the matrix is covered, not when the suite is green.** The sweep is complete when
   every promise is either pinned by a test for every class that applies to it, or explicitly ruled
   out with the reason it cannot happen here (the surface is absent, the contract forbids the
   input, the operation has no state). A green suite is not evidence of coverage: it only says the
   tests you wrote pass. When a class is left unprobed, say so instead of calling the work done.

6a. **Decide, per promise, which technique applies, and record why the others do not.** Every promise from
    step 1 gets one decision per technique in `references/verification-techniques.md`, written in the plan's
    `Technique decisions` table as `applied` or `not-applicable` **with its reason**: a bare label is not a
    decision somebody can read, and `tsp plan gaps` refuses a row that carries no reason. Every promise decides all six techniques: a promise that decides some and omits the rest is refused too, because an omission and an inapplicable technique read the same. Read the criteria before
    choosing: applying a technique whose criteria the promise does not meet spends runs on a check that cannot fail
    for the right reason, and the controls on the bench measure that over-application as well as the catches. When
    the written requirement states no expected result for a promise, the row is `open-question` with `-` in the
    Technique cell, and the operator is asked: never write a test that asserts a guessed value, because it enforces
    a rule nobody wrote. `tsp plan gaps` counts an open question as owed, so a run that lists one cannot report
    its coverage as complete.

6b. **Chaining: pin what another reviewer found.** When a reviewer produced findings (a native review,
   another agent, a bug report), hand them to the plan and try to pin each with a test that fails now:
   `tsp pin --findings <the review's findings file>` adds one row per finding, `tsp pin --record <id>
   --test '<suite path> :: <test name>'` records the test and **runs it** — it is refused when the test
   passes, so a pin is only a pin when it fails on this code — and `tsp pin --block <id> --reason` or
   `--refute <id> --reason` says why one could not be pinned. Never report a pin you did not record.

6c. **Run applicable journeys through the real interface.** On this same TSP invocation, take each
    changed or requested user-visible promise from its written contract; use the diff only to locate
    the public surface. For an applicable journey, use `real-run-validation` when installed and drive
    the built CLI, running service, or other real public interface. Do not stop at reading code or at
    a green suite. Reuse an existing project recipe or the plan's `Real-run recipes`; otherwise write
    the start command, isolated data, requests, and expected result there (or in the evidence row's
    Inputs and parameters on a micro plan). Make a normal observation and the relevant failure, retry, or boundary the
    contract calls for. For a cost or performance promise, measure the documented budget separately
    from response correctness. Never invent a budget. Prefer temporary state and loopback; a shared
    DEV or production environment is not required and is never targeted without explicit permission.

    Before reporting, record the contract, candidate revision (and whether it is dirty), command,
    actual outcome, and evidence ID in the plan. For reproducible observations, use `tsp plan admit`
    with `--execute --only <ids>` scoped to the journeys driven in this run. Each Admit cell takes
    one bare command; put multi-step setup in a bounded project-local script. Record a new digest only
    for a new observation using `--record <ids>`; replay an existing digest without re-recording it.
    Review the recipe before running it: do not auto-execute unrelated ledger entries. Report each
    journey as `passed`, `failed`, `unavailable`, or `not applicable` with its reason. A product
    mismatch is `failed`; missing permission, tooling, data, a safe target, or an unexercised required
    budget is `unavailable` for that claim, not a pass. Use `not applicable` only when no affected
    promise requires that interface. A recipe that reproduces a known failure proves the observation,
    not that the defective variant passed. No second user request is needed to do this step.

6d. **Rehearse the integration.** A change that passes on its own branch can still break once it lands next
    to other work. When the change is committed and has a base it will merge into, run `tsp rehearse` with
    `--base <upstream>` and `--suite '<suite command>'`, `--plan` with the plan path so the change's admitted evidence
    is replayed in each combination, and `--prs` so every open pull request into the same base is rehearsed
    (add `--with <ref>` for a branch that has no pull request). It merges the change onto the base, alone and
    next to each of them, in throwaway worktrees, and judges each combination: `clean`, `merge-conflict`,
    `suite-failure`, `refused-evidence` (a pinned observation no longer holds there) or `unavailable`.
    Report every combination that is not clean with its detail and the pull request it involves, and the
    `pr-selection` line saying which pull requests were rehearsed and which were skipped. `unavailable` is
    never a pass: an uncommitted change, a missing `gh`, or a combination that could not be built is reported
    as such, and the change is not called ready on that combination. A worktree protects the checkout, not
    the host: the suite and evidence can execute code from a companion. Use `--prs` only if all selected PR
    code is trusted for local execution; otherwise use `--with` only for trusted refs and mark the remaining
    combinations unavailable. Without a base (a repository with no upstream), say why rehearsal does not apply.

7. **Finish by writing the plan, then the short list.** The plan is the record a later reviewer and
   `tsp plan gaps` read, so it is written before the chat summary: `tsp plan init` when the
   repository has none (`--micro` for a single function), one `tsp plan add-finding` row per
   defect — `--id`, `--location path:line`, `--severity`, `--data-safe`, `--evidence`, `--status`,
   `--verdict-by`, `--reason`, plus `--test` for a settled status — and `tsp plan check` then
   `tsp plan gaps` until nothing is owed. A settled row (`confirmed`, `fixed`, `gap-closed`) is accepted
   only over an evidence row that was run and recorded: `tsp plan admit --execute --record <id>` writes
   the `Digest` and `Mode` that `plan check` reads back, and `open` is the honest status for a claim
   whose command cannot run. Then report in the chat: each defect as `path:line` plus
   the test that pins it, the cells that stayed unprobed with their reason, which witnesses
   stayed local instead of landing in the suite, and each journey step 6c drove or ruled out, with its status
   (`passed`, `failed`, `unavailable` or `not applicable`), its evidence id and its reason, and the
   rehearsal's verdict for each combination step 6d ran. A run that leaves no plan leaves nothing to audit.
   Every defect the chat report names is already a Findings row: a defect that lives only in the
   report is lost to every reader of the plan. Before sending the report, write it to a temporary
   file outside the repository (or pipe it) and run `tsp plan check --report <file>` (`--report -`
   for stdin); fix every citation it names by adding the row or removing it from the report.
   Attach a bare, single-line `--reproduction` command to every confirmed finding; it must fail
   on the code exhibiting the defect. Run `tsp plan check --replay` before reporting, and resolve
   every refused reproduction. Rows without one are reported as unproven.
   A row that names a `Pinning test` claims that test fails on this code: `tsp plan check --pins`
   runs each one and refuses a row whose test passes, because a witness that passes pins nothing.
   On a change, say whether each defect came with it: `--causality introduced` for a line this work
   changed, `pre-existing` for one already there, and `tsp plan check --base <ref>` refuses an
   `introduced` finding whose file the change does not touch.

8. **A repair round is a different ask, and it settles the rows it fixes.** When the operator asks to
   fix the defects this run recorded, the work is the repair, not another pass: change the source so
   each defect is gone, run the witness that pinned it (it has to pass now, and a witness that still
   fails says the repair did not hold), then rewrite each row in place with
   `tsp plan settle --id <id> --status fixed` — the row keeps the witness it already names unless
   `--test` names a different one — or `tsp plan settle --id <id> --status wontfix --reason '<why>'`
   when the defect will not be repaired. Close with `tsp plan check --pins`: a `confirmed` row whose
   witness now passes is refused there, which is the check saying a repair landed without settling its
   row. The no-source-change rule in step 4 covers the run that finds and pins defects; a repair round
   is the one other ask that edits source, and it ends with the rows settled, never with the code fixed
   and the plan still reporting the defects as pending.
