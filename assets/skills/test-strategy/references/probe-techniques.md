# Probe Techniques: Property, Cost/Work, and Sequence

Use these techniques when the contract makes a promise about a whole family of inputs, resource/work/retention budgets, or multi-step sequences.

## Property-Based Probes

When a promise holds for a whole family of inputs (relative order, round trip, never panics, parts summing to the whole, idempotence), do not pick the examples yourself: write it as a property test that generates many inputs (sizes, positions, values) with a seeded random loop or the language's fuzzer (`testing/quick`, `go test -fuzz`, `fast-check`) and asserts the property for each.

When the input must pass a validator first (checksum, signature, schema), build it with the code's own encoder or constructor and then perturb it. Pin the first counterexample as its own example test.

## Cost, Work, and Retention Probes

For a promise about cost, work or retention (I/O, allocations, comparisons, retries, entries kept) the probe must count the work directly at a size where the defect can show (hundreds to thousands of items, or a value big enough to accumulate error), never infer it from one correct output.

Then check that the counter moves: run it once at one item and once at thousands — if it reads the same (or zero) at both, the probe is not measuring the work: keep the measured value in a sink or an accumulated total so it cannot be optimized away.

## Sequence Promises

For a sequence promise, drive the whole sequence the contract describes — the defect often shows only on the third attempt, the second rollover or a late operation, not the first.
