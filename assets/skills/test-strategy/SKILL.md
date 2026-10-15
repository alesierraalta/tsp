---
name: test-strategy
description: "Trigger: haz el testing, testea esto, prueba esto, test this, test the app, test my change, test strategy, what to test. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.6.0-lean.9"
  scope: [common]
---

Find the defects the green suite misses; leave one test per defect in the suite, RED now and GREEN
once fixed. Do not change source code. Read several files per command; batch probes.

1. **Contract first.** README, doc comments, source, existing tests: list every promise in your head.
2. **Probe each promise across input classes**, not just the examples: empty/zero, exact limit and
   one past it, non-ASCII and Unicode (composed vs decomposed, case folding), separators and
   newlines, malformed input, large magnitude or many repetitions, repeated application (idempotence,
   round trip, parts sum to whole), time zones/DST, concurrency, every error and exit path. Prefix
   commands with `timeout 20`; give tests a timeout. After one defect, keep probing the other
   promises and public operations. An invariant ("never", "at most") must hold after every
   state-changing operation (refund, undo, reset, retry). For equality/lookup assert the relation
   `f(a) == f(b)`. For cost or retention promises count the work at hundreds-thousands of items;
   check the counter moves between 1 and thousands, keeping the value in a sink. For sequences drive
   the whole sequence (third attempt, second rollover, late operation).
3. **The oracle is the contract, never today's output.**
4. **Pin each defect** in the repo's own tests, asserting only what the contract states (weakest
   observable that proves it; never a name you invented); it must pass on any correct fix. Run the
   suite once at the end; never weaken a test to make it green.
5. **Finish** with each defect as `path:line` plus its pinning test.
