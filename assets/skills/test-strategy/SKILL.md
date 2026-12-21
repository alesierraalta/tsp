---
name: test-strategy
description: "Trigger: haz el TSP, haz TSP, TSP, haz test stragety, haz test strategy, test-strategy, haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.8.7"
  requires_tsp: "1.1.3"
  requires_tpp: "0.5.1"
  scope: [common]
  auto_invoke: "Any request to test something: find the defects the green suite misses and pin each one with a failing test"
---

Goal: find the defects the green suite misses, and leave one test per defect in the suite that is
RED on today's code and would be GREEN once the defect is fixed. Do not change source code; spend
every turn on the test file and its run.

1. **Contract in one call.** `cat README.md docs/*.md 2>/dev/null` first, plus a spec file only
   when the README names one. Never re-read them file by file, never list the repository: the
   promises are your only oracle. Append the probe to that same shell call:
   ```sh
   { if [ -z "$(git status --porcelain 2>/dev/null)" ]; then tsp probe surface --base "$(git rev-parse --verify HEAD^ 2>/dev/null || git hash-object -t tree --stdin </dev/null)"; else tsp probe surface; fi || :; } 2>/dev/null | awk '/ unguarded$/ && ++n <= 30'
   ```
   Unguarded rows are candidate targets, not defects; write a test only if step 2's quoted contract warrants it.
2. **A defect needs a promise you can quote.** Quote the contract sentence (README, spec, docs,
   issue) in the finding; a code comment, a type, a name or a "reasonable expectation" is not a
   promise. Where the contract is silent—NaN, an unlisted encoding, an input outside the documented
   form (a missing argument, an undocumented flag), a status or message it never states—there is no
   defect: test only what it promises (it was refused; the value did not
   change). Allowed behaviour is never a defect. A change that breaks no promise has zero
   findings: an empty finding is valid, so say so and stop.
3. **A check goes in the test file, never in a probe.** No `node -e`, no `/tmp` script, no
   throwaway run: the assertion belongs in the test file. Read once the lines a promise lives in,
   with their tests, and cover the classes it ranges over: empty and zero, the boundary and one
   past it, Unicode equivalence, malformed input, repetition and idempotence, time zones,
   concurrency, every rejection path.
4. **Pin every defect** in the repository's own test files: every test for the quoted promises
   goes into one test file, one test per defect, each asserting the promised behaviour so it fails
   now. Assert only what the contract states; where it names no field, type or message, check the
   weakest observable that proves the promise (it rejects; the error names the item).
5. **One run.** Run the suite once with the new tests, output through `tail -n 40`, and read each
   new test's failure output; confirm it fails because
   the contract is violated—not from a build error, its own setup/mock, a typo, or an assertion
   stricter than the contract (exact wording, capacity, unpromised ordering). A test that would
   also fail on a correct fix is wrong. Re-run only to fix a test that failed because the test was
   wrong; never weaken a test to make the suite green.
6. **Record, then stop.** In `docs/testing/test-plan.md`, created if absent, write `## Findings`
   and one row per defect under
   `| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |`,
   the finding cell opening with `path:line`, the pinning-test cell naming the failing test. Zero
   defects is zero rows. For a real failure unrelated to the current change, do not dismiss it as
   bare `pre-existing`: follow `references/plan-and-audit.md` §6e to diagnose it and record a backed
   diagnostic. Then stop: no cleanup, re-greps or re-runs.

## References

Read `references/change-impact.md` for a diff.
Read `references/environment-matrix.md` for OS, locale or flags.
Read `references/metamorphic-testing.md` with no direct oracle.
Read `references/model-based-testing.md` for a state machine.
Read `references/plan-and-audit.md` for `tsp plan`, `tsp pin`, or unrelated real failures (§6e).
Read `references/probe-techniques.md` for a family of inputs.
Read `references/record-replay.md` for captured traffic.
Read `references/screen-flows.md` for screens.
Read `references/special-surfaces.md` for RAG, LLM, IaC or auth.
Read `references/verification-techniques.md` to pick one.
