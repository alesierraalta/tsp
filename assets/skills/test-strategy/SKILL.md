---
name: test-strategy
description: "Trigger: haz el testing, testea esto, prueba esto, test this, test the app, test my change, test strategy, what to test. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.6.0-lean.2"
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
   Bound every run in time (`node --test --test-timeout=5000`, `go test -timeout 30s`, a timeout
   option on each test that could loop): a defect that hangs must fail fast, not block you.
3. **The oracle is the contract, never today's output.** If a probe's result differs from what the
   contract promises, that is a defect. If you only know what the code does now, it is not a test.
4. **Pin every defect** in the repository's own test files: one test per defect, asserting the
   promised behaviour, so it fails now. Run the suite once at the end to see those tests red and
   the rest green; never delete or weaken a test to make the suite green.
5. **Finish** with a short list: each defect as `path:line` plus the test that pins it.
