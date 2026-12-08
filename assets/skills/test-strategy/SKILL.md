---
name: test-strategy
description: "Trigger: haz el TSP, haz TSP, TSP, haz test stragety, haz test strategy, test-strategy, haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.8.2-core.8"
  requires_tsp: "0.9.10"
  requires_tpp: "0.5.1"
  scope: [common]
  auto_invoke: "Any request to test something: find the defects the green suite misses and pin each one with a failing test"
---

Goal: find the defects the existing green suite misses, and leave one test per defect in the
suite that is RED on today's code and would be GREEN once the defect is fixed. Do not change
source code. Spend turns on probes and tests, not on documents or plan files.

1. **Read the contract once.** Read the README/spec, the target source files (only the lines you need, never whole-file dumps), and their
   existing tests—no repo-wide listings or unrelated files. Write down (in your head, not a file)
   every promise the contract makes.
2. **Probe each promise across its input classes**, not just the documented examples: empty and
   zero, boundaries (exact limit, one past it), non-ASCII and Unicode equivalence (composed vs
   decomposed, case folding like ß/İ), quoting and embedded separators or newlines, malformed
   input, large magnitude or many repetitions (float drift, growth), repeated application
   (idempotence, round trip, parts summing to the whole), time zones and DST, concurrency, and
   every error, rejection and exit-status path.
   Batch many probes into one bounded command (`timeout 20 node --input-type=module -e '...'`,
   a scratch `go test -timeout 30s`, `node --test --test-timeout=5000`) so one turn checks many
   inputs and a hang fails fast.
   Feed every matching pack from this skill's `assets/inputs/` directory in one bounded probe (do not read packs yourself—never Read, cat or ls a pack or the reader). Packs: `keys` (object/JSON keys), `numbers` (ints/floats/NaN/bounds), `paths` (traversal/separators/dots), `shell` (metacharacters/quotes), `text` (empty/whitespace/newlines), `unicode` (NFC/NFD/case-folding/RTL), `urls` (schemes/ports/IPv6/userinfo).
   Node: `const {inputs} = await import('<skill base dir>/assets/inputs/read.mjs'); for (const s of inputs('urls')) ...` | Go: paste `assets/inputs/inputs.go.txt` (or `os.ReadFile("<skill base dir>/assets/inputs/urls.txt")`).
   Keep tool output small: pipe suites/probes through `tail -n 40`, print only failures and counts, never print whole files or whole suite logs.
   Send each probe input through every operation that shares the same guard, parser or normaliser, and
   compare verdicts: two paths that disagree is a defect.
   Go code with shared state or goroutines: run `go test -race -count=20 -timeout 60s` on the package once.
   Code under test usually hides more than one defect: after you pin one, keep probing every
   remaining promise and every public operation (each exported function, each command path).
   An invariant ("never", "always", "at most") must hold after every operation that changes
   state, including refunds, undo, reset, retries, and rejected inputs (a rejected input must
   leave state unchanged). Drive each one and check state afterwards.
   For equality, dedupe and lookup promises assert the relation (equivalent inputs give equal
   results, `f(a) === f(b)`), not one fixed output value.
   For concurrency promises, run with the language's race detector when available and repeat the
   concurrent burst enough times that the failure reproduces; assert what the contract promises,
   not a property that holds trivially on the host.
3. **The oracle is the contract, never today's output.** If a probe's result differs from what the
   contract promises, that is a defect. Never copy existing test expectations or current output as
   the oracle; if you only know what the code does now, it is not a test.
   - A defect needs a promise you can quote from the contract the user owns (README, spec, docs, issue); quote that sentence in the finding. A code comment, type, name or "reasonable expectation" is not a promise.
   - When the contract is silent on an input (NaN, values past the language's number range, an unlisted encoding) or on the exact form of a refusal (status code, message), test only what is promised (it was refused / it did not change state), never the unstated detail.
   - Behaviour the docs explicitly allow is never a defect.
4. **Pin every defect** in the repository's own test files: one test per defect, asserting the
   promised behaviour, so it fails now. Assert only what the contract states: when it does not name
   a field, type or message, check the weakest observable that proves the promise (it rejects; the
   error mentions the item), never a name you invented. The test must pass on any correct fix.
   Run the suite once at the end to see those tests red and the rest green; never delete or weaken
   a test to make the suite green. Read each new test's failure output and confirm it fails because
   the contract is violated—not from a build/import error, its own setup/mock, a typo, or an
   assertion stricter than the contract (exact wording, capacity, unpromised ordering). A test
   that would also fail on a correct fix is wrong and must be fixed before stopping.
5. **Finish** once the suite has been run with the new tests (planned red/green): write a short list—each defect as `path:line` plus the test that pins it, and any class left unprobed with its reason—and stop. No cleanup, re-greps, or re-runs after that unless a new test failed for the wrong reason.

## References (read only when explicitly triggered; never for plain single-module library/CLI logic)

- Read `references/probe-techniques.md` when the contract promises a property over a family of inputs, a cost/work/retention budget, or a multi-step sequence.
- Read `references/special-surfaces.md` when the code has RAG, LLM/agent, IaC, DB, queue/webhook, API contract, crash/process, remote dependency, or auth/security surfaces.
- Read `references/screen-flows.md` when the change includes screens, routes, or UI components a user sees.
- Read `references/verification-techniques.md` when choosing between verification techniques (model-based, record-replay, metamorphic, environment matrix, change impact).
- Read `references/model-based-testing.md` when the code is a stateful system with transitions, invariants, or a state machine.
- Read `references/record-replay.md` when testing against captured traffic, golden fixtures, or recorded responses.
- Read `references/metamorphic-testing.md` when there is no simple oracle and equivalent/transformed inputs must yield related outputs.
- Read `references/environment-matrix.md` when behavior depends on OS, runtime version, locale, timezone, or feature flags.
- Read `references/change-impact.md` when scoping probes to a diff or blast radius.
- Read `references/plan-and-audit.md` when an audit-grade `tsp plan` ledger, request criteria table, `tsp pin` chaining, `tsp plan admit` real-run journey, `tsp rehearse`, or a repair round is requested.
