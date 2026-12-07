---
name: test-strategy
description: "Trigger: haz el TSP, haz TSP, TSP, haz test stragety, haz test strategy, test-strategy, haz el testing, testea esto, prueba esto, test this, test the app, test my change, run the testing, calibra el testing, calibrate the testing, test strategy, what to test, where to start testing, test planning, testing priorities, test altitude, low coverage, legacy code testing, test plan for the app, testing roadmap, plan de testing, roadmap de pruebas. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.8.0-core.3"
  requires_tsp: "0.9.8"
  requires_tpp: "0.5.1"
  scope: [common]
  auto_invoke: "Any request to test something: find the defects the green suite misses and pin each one with a failing test"
---

Find defects the green suite misses and leave one failing test per defect. Do not edit source code or write plan/doc files.

1. **Read the contract once.** Search first to locate the contract and target code; read the contract section of README/spec and only relevant line ranges of target source and existing tests (not whole files or unrelated modules).
2. **Probe every promise and public operation** (each export/command) before running the suite. Attack all input classes: empty/zero, boundaries (limit, limit+1), non-ASCII/Unicode (NFC vs NFD, case folding ß/İ), quoting/separators/newlines, malformed input, large magnitude/repetitions (drift, growth), idempotence/round-trip/part-sum, time zones/DST, concurrency, and every error/rejection/exit-status path.
   - Batch probes in one bounded command (`timeout 20 ...`, `go test -timeout 30s`, `node --test --test-timeout=5000`).
   - Check invariants after every state-changing operation (refunds, undo, reset, retries, rejected inputs must leave state unchanged).
   - Assert relations for equality/dedupe/lookup (`f(a) === f(b)`), not one fixed output.
   - Concurrency: run with the language's race detector and repeat bursts enough to reproduce; assert contract promises, not host-trivial properties.
3. **The oracle is the contract**, never current output or existing expectations.
4. **Pin every defect** in repo test files: one test per defect asserting the weakest observable the contract promises (never invented names/wording). Run the suite once: new tests red, existing green. Confirm each new test fails because the contract is violated—not build/import error, own setup/mock, typo, or an assertion stricter than the contract; fix it if it would also fail on a correct fix.
5. **Stop.** Once new tests are confirmed red for the right reason and the existing suite is green, stop—do not re-read, re-run, or keep probing. List each defect (`path:line` + test) and any unprobed class with its reason.

For specialized surfaces, UI, audit plans, or advanced techniques, see `references/README.md` (never for plain single-module library/CLI logic).
