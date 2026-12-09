---
name: test-strategy
description: "Trigger: haz el TSP, haz TSP, TSP, haz test stragety, haz test strategy, test-strategy, haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.8.2-core.9.2"
  requires_tsp: "0.9.10"
  requires_tpp: "0.5.1"
  scope: [common]
  auto_invoke: "Any request to test something: find the defects the green suite misses and pin each one with a failing test"
---

Goal: find the defects the green suite misses and leave one test per defect in the suite, RED on today's code,
GREEN once the defect is fixed. Do not change source; every turn goes to the test file and its run.

1. **Reads in one message.** The first working message reads the contract (README, `docs/*.md`, the
   public API docs: godoc or docstrings of exported names), the existing test file and the code under
   change, as parallel tool calls. No second read turn for a file you could have read then; never list
   the repo. What the request states about expected behaviour is contract too.
2. **A defect needs a promise you can quote.** Quote the contract sentence in the finding; a code
   comment on internals, a type, a name or a "reasonable expectation" is not a promise. When the
   request names a behaviour, test it and run the suite before concluding "zero findings". Where
   nothing promises it, NaN, an unlisted encoding, an input outside the documented form (a missing
   argument, an undocumented flag), a status or message never stated—there is no defect: test only
   what it promises (it was refused; the value did not change). Allowed behaviour is never a defect;
   a change breaking no promise has zero findings. An empty finding is valid: say so and stop.
3. **A check goes in the test file, never in a probe.** No `node -e`, no `/tmp` script, no throwaway
   run: the assertion belongs in the test file. Cover the classes a promise ranges over: empty and
   zero, the boundary and one past it, Unicode equivalence, malformed input, repetition, time zones,
   concurrency, every rejection path.
4. **Pin every defect** in the repository's own test files: one test file, one test per defect, each
   asserting the promised behaviour so it fails now. Assert only what the contract states; where it
   names no field, type or message, check the weakest observable that proves it (it rejects; the error
   names the item).
5. **One run.** Run the suite once with the new tests, output through `tail -n 40`, and read each new
   test's output; confirm it fails because
   the contract is violated, not from a build error, its own setup/mock, a typo, or an assertion
   stricter than the contract. A test that would also fail on a correct fix is wrong. Re-run only to
   fix a wrong test; never weaken one to go green.
6. **One closing write, then stop.** Write `docs/testing/test-plan.md`, created if absent, with
   `## Findings` and one row per defect under
   `| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |`,
   the finding cell opening with `path:line`, the pinning-test cell naming the test. One write, with
   the suite run (parallel calls) or the closing turn, never several calls. Zero defects, zero rows.
   Then stop: no cleanup, re-greps, re-runs.

## References

Read `references/change-impact.md` for a diff.
Read `references/environment-matrix.md` for OS, locale or flags.
Read `references/metamorphic-testing.md` with no oracle.
Read `references/model-based-testing.md` for state machines.
Read `references/plan-and-audit.md` for `tsp plan`/`tsp pin`.
Read `references/probe-techniques.md` for input families.
Read `references/record-replay.md` for recorded traffic.
Read `references/screen-flows.md` for screens.
Read `references/special-surfaces.md` for RAG, LLM, IaC, auth.
Read `references/verification-techniques.md` to pick one.
