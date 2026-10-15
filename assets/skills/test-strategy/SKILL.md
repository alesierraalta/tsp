---
name: test-strategy
description: "Trigger: haz el testing, testea esto, prueba esto, test this, test the app, test my change, test strategy, what to test. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.6.0-lean.11f"
  scope: [common]
---

Goal: find the defects the existing green suite misses, and leave one test per defect in the
suite that is RED on today's code and would be GREEN once the defect is fixed. Do not change
source code. Spend turns on probes and tests, not on documents.

1. **Read the contract once.** README, doc comments, the source files, the existing tests. Write
   down (in your head, not a file) every promise the contract makes.
2. **Probe each promise across its input classes**, not just the documented examples: empty and
   zero, boundaries (exact limit, one past it), different spellings of what the contract treats as
   the same input, characters that are special in the data's format, malformed input, large
   magnitude or many repetitions, repeated application (idempotence, round trip), anything that
   depends on the clock or the environment, concurrency, and every error, rejection and
   exit-status path. Batch many probes into one command
   (`node --input-type=module -e '...'`, a scratch `go test`) so one turn checks many inputs.
   Prefix every command with `timeout 20` and give tests a timeout (`node --test --test-timeout=5000`,
   `go test -timeout 30s`): a defect that hangs, even in a synchronous loop, must fail fast.
   Code under test usually hides more than one defect: after you pin one, keep probing every
   remaining promise and every public operation (each exported function, each command path).
   An invariant ("never", "always", "at most") must hold after every operation that changes
   state, not only the main one: drive each state-changing operation the API exposes and check it
   afterwards. When the contract says two inputs are equivalent, assert the relation between
   their results, not one fixed output value.
   For a promise about cost, work or retention (I/O, allocations, comparisons, retries, entries
   kept) the probe must count the work directly at a size where the defect can show (hundreds to
   thousands of items, or a value big enough to accumulate error), never infer it from one correct
   output. Then check that the counter moves: run it once at one item and once at thousands — if it
   reads the same (or zero) at both, the probe is not measuring the work: keep the measured value
   in a sink or an accumulated total so it cannot be optimized away. For a sequence promise, drive
   the whole sequence the contract describes — the defect often shows only on the third attempt,
   the second rollover or a late operation, not the first.
3. **The oracle is the contract, never today's output.** If a probe's result differs from what the
   contract promises, that is a defect. If you only know what the code does now, it is not a test.
4. **Pin every defect** in the repository's own test files: one test per defect, asserting the
   promised behaviour, so it fails now. Assert only what the contract states: when it does not name
   a field, type or message, check the weakest observable that proves the promise (it rejects; the
   error mentions the item), never a name you invented. The test must pass on any correct fix. Run the suite once at the end to see those tests red and
   the rest green; never delete or weaken a test to make the suite green.
   Prove each new test can go green before you keep it: copy the repository to a `mktemp -d`
   directory, make the smallest change there that satisfies the promise, and run the test in the
   copy. A test still red on a correct fix is wrong, not the code: its input is not in the class the
   contract names, its harness never reaches the assertion, or it asserts more than the promise;
   rewrite it and repeat. When a test simulates a dependency's failure, build that failure the way the
   dependency itself reports it (its error types, constructors or helpers), never an ad-hoc value.
5. **Record, then finish.** Before writing anything, verify each candidate claim: a finding must be
   behavior the contract or suite promises. Drop claims about input the contract only states as a
   precondition, and drop claims about behavior any correct implementation would share. As your
   last write, create `docs/testing/test-plan.md` holding only these two tables, one finding row per
   pinned defect and one evidence row per finding (no other sections, no prose):

   ```
   ## Findings

   | ID | Location | Defect | Data safe | Evidence | Pinning test |
   |---|---|---|---|---|---|
   | F1 | src/file.js:12 | what the contract promises and what the code does instead | yes | E1 | tests/file.test.js :: test name |

   ## Evidence ledger

   | ID | Command | Result |
   |---|---|---|
   | E1 | the command that showed it red | the failing assertion it printed |
   ```

   Then reply with the same rows as a short list.
