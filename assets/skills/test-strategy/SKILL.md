---
name: test-strategy
description: "Trigger: haz el testing, testea esto, prueba esto, test this, test the app, test my change, test strategy, what to test. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.6.0-lean.4f3"
  scope: [common]
---

Goal: find the defects the existing green suite misses, and leave one test per defect in the
suite that is RED on today's code and would be GREEN once the defect is fixed. Do not change
source code. Spend turns on probes and tests, not on documents.

1. **Read the contract once.** README, doc comments, the source files, the existing tests. Write
   down (in your head, not a file) every promise the contract makes.
2. **Probe each promise across its input classes**, not just the documented examples: empty and
   zero, boundaries (exact limit, one past it), non-ASCII and Unicode equivalence (composed vs
   decomposed, case folding like ß/İ), quoting and embedded separators or newlines, malformed
   input, large magnitude or many repetitions (float drift, growth), repeated application
   (idempotence, round trip, parts summing to the whole), time zones and DST, concurrency, and
   every error, rejection and exit-status path. Batch many probes into one command
   (`node --input-type=module -e '...'`, a scratch `go test`) so one turn checks many inputs.
   Prefix every command with `timeout 20` and give tests a timeout (`node --test --test-timeout=5000`,
   `go test -timeout 30s`): a defect that hangs, even in a synchronous loop, must fail fast.
   Code under test usually hides more than one defect: after you pin one, keep probing every
   remaining promise and every public operation (each exported function, each command path).
   An invariant ("never", "always", "at most") must hold after every operation that changes
   state, including refunds, undo, reset and retries: drive each one and check it afterwards.
   For equality, dedupe and lookup promises assert the relation (equivalent inputs give equal
   results, `f(a) === f(b)`), not one fixed output value.
3. **The oracle is the contract, never today's output.** If a probe's result differs from what the
   contract promises, that is a defect. If you only know what the code does now, it is not a test.
4. **Pin every defect** in the repository's own test files: one test per defect, asserting the
   promised behaviour, so it fails now. Assert only what the contract states: when it does not name
   a field, type or message, check the weakest observable that proves the promise (it rejects; the
   error mentions the item), never a name you invented. The test must pass on any correct fix. Run the suite once at the end to see those tests red and
   the rest green; never delete or weaken a test to make the suite green.
5. **Record, then finish.** Before writing anything, verify each candidate claim: a finding must be
   behavior the contract or suite promises and the reference implementation fixes. Drop claims the
   README only documents as an input precondition, and drop claims where the shipped fix would keep
   the same behavior. As your last write, create `docs/testing/test-plan.md` holding only this
   two tables, one finding row per pinned defect and one evidence row per finding (no other
   sections, no prose):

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
