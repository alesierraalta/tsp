---
name: test-strategy
description: "Trigger: haz el TSP, haz TSP, TSP, haz test stragety, haz test strategy, test-strategy, haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.8.2-core.9.4"
  requires_tsp: "0.9.10"
  requires_tpp: "0.5.1"
---

Goal: find the defects the green suite misses and leave one test per defect in the suite, RED on today's code, GREEN once the defect is fixed. Do not change source; every turn goes to the test file and its run.

1. **Contract first, then the promise's source.** The first message reads, in parallel calls, the README, `docs/*.md` and the existing test file. Before the test of a promise, open the source file that implements it, named by the README or the test, each once, several in one message. No repo listing, no `find`/`grep` walk, no source the promises do not touch.
2. **A defect needs a promise you can quote.** Quote the contract sentence; the request and the public API docs are contract, a comment on internals or a name is not. Run the suite before concluding "zero findings". Where nothing promises it—NaN, an unlisted encoding, an undocumented input, an unstated status—there is no defect: test that it was refused, the value unchanged. An empty finding is valid: say so and stop.
3. **A check goes in the test file, never a probe.** No `node -e`, no `/tmp` script. Cover empty and zero, the boundary, Unicode, malformed input, repetition, time zones, concurrency, every rejection path.
4. **Pin every defect** in the repository's own test files: one test file, one test per defect, asserting what the contract states so it fails now; no field or message named means the weakest observable that proves it.
5. **One run.** Run the suite once with the new tests, output through `tail -n 40`, and read each new test:
   confirm it fails because
   the contract is violated, not from a build error, its setup, a typo or an over-strict assertion. Re-run only to fix a wrong test; never weaken one to go green.
6. **One closing write, then stop.** Exactly one Write call creating `docs/testing/test-plan.md` with `## Findings` and one row per defect under
   `| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |`,
   the finding cell opening with `path:line`, the pinning-test cell naming the test; zero rows for zero findings.
   Same message as the final run or right after, never edited. Then stop.

## References

Read `references/change-impact.md` for a diff.
Read `references/environment-matrix.md` for OS, locale, flags.
Read `references/metamorphic-testing.md` with no oracle.
Read `references/model-based-testing.md` for state machines.
Read `references/plan-and-audit.md` for `tsp plan`.
Read `references/probe-techniques.md` for input families.
Read `references/record-replay.md` for recorded traffic.
Read `references/screen-flows.md` for screens.
Read `references/special-surfaces.md` for RAG, LLM, IaC, auth.
Read `references/verification-techniques.md` to pick one.
