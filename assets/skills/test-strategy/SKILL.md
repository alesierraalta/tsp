---
name: test-strategy
description: "Trigger: haz el TSP, haz TSP, TSP, haz test stragety, haz test strategy, test-strategy, haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.10.0"
  requires_tsp: "1.4.0"
  requires_tpp: "0.5.1"
  scope: [common]
  auto_invoke: "Any request to test something: find the defects the green suite misses and pin each one with a failing test"
---

Find the defects the existing suite does not detect, and leave one test per defect in the suite that is
RED on today's code and GREEN once the defect is fixed. Do not change source code.

1. **Read the contract and all the code under test.** The contract is the user's request, the README, docs,
   spec, issue and the doc comment of an exported function or type: every promise in them, one by one,
   against the code that has to keep it.
2. **List every suspect** before the first test, not only the first: `path:line`, the promise it breaks, and an
   input for which the broken code and correct code give different results. Try inputs and run code as often
   as you need.
3. **Pin every defect** in the repository's own test files, one failing test each. A defect needs a promise
   you can quote; where the contract is silent there is no defect. One exception needs no promise: input from
   outside the program that takes effect beyond the result of the call (a file outside its directory, shared
   state, a command, a query, a header, markup), unless a document allows it. Assert only what that promise says,
   on an input a caller can really send: no exact wording, format or limit it does not state.
4. **Run the suite and read each failure**; confirm it fails because
   the contract is violated, not from its own setup, a build error or a stricter assertion; fix or remove a
   test that a correct fix would leave red.

**Record.** In `docs/testing/test-plan.md`, created if absent, write `## Findings`
and one row per defect under
`| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |`,
the finding cell opening with `path:line`, the pinning-test cell naming the failing test. Zero
defects is zero rows.

## References

Read `references/change-impact.md` for a diff.
Read `references/environment-matrix.md` for OS, locale or flags.
Read `references/metamorphic-testing.md` with no direct oracle.
Read `references/model-based-testing.md` for a state machine.
Read `references/plan-and-audit.md` for `tsp plan` or `tsp pin`.
Read `references/probe-techniques.md` for a family of inputs.
Read `references/record-replay.md` for captured traffic.
Read `references/screen-flows.md` for screens.
Read `references/special-surfaces.md` for RAG, LLM, IaC or auth.
Read `references/verification-techniques.md` to pick one.
