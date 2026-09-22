# Evidence contract — no claim without execution

A testing skill reports what it ran and saw. Reading code creates a hypothesis, never a finding.
This contract applies to every sibling routed by `test-strategy`.

## Rules

1. **Two labels, one privilege.** Every conclusion is `observado` (executed and seen) or
   `razonado` (inferred). Only `observado` may be reported as a defect or as "works". List
   `razonado` items under Hypotheses with the probe that would settle each one.

2. **Keep one ledger row per observed conclusion.** The existing evidence-id scheme is `E<n>`;
   findings cite an id that exists in the ledger, and `rdd-plus plan check` validates those
   references. Keep that scheme unchanged. Each row retains:
   - **Claim / oracle:** one falsifiable sentence, such as "if <invariant> breaks, this goes red".
   - **Executed:** the exact command, test id, or driver path that ran.
   - **Inputs and parameters:** exact values, not descriptions.
   - **Observed:** a verbatim excerpt of output, with the full output saved in the scratchpad or
     gitignored `testLocales/`.
   - **Mutation or negative-control result:** what changed, where, and whether the probe went red
     or stayed green.
   - **Reproduction:** the smallest input or sequence that shows the behavior.
   - **Label:** the literal `observado`.

3. **Record both test directions.** A reddening test is FAIL_TO_PASS: it fails on the defective
   version and passes after the fix. The existing suite is PASS_TO_PASS. Record both for each
   finding; a green probe that stays green under its mutation or negative control is decoration,
   not evidence.

4. **Promote the probe.** Every observed defect names the promoted test as `suite/path :: test
   name` in its finding row. The evidence row records RED on current code followed by GREEN once
   fixed. A test that copies the defective output is characterization, not the pinning test.
   A finding without a promoted test remains `open`, reason `not pinned`.

5. **Quote output and state limits.** Trim output to a short verbatim excerpt; never paraphrase it.
   Never report a defect from reading alone.

## CLI-owned admission and replay

The machine cells `Admit`, `Digest`, `Mode`, and `Mutate` are owned by the `rdd-plus` CLI. It
admits a single exact command, records a stable output digest and observation mode, and validates
or replays a precise mutation with restoration. Use the CLI's admission/replay commands rather
than reproducing those mechanics in prose or hand-editing their values. The human-facing
`Mutation or negative control → result` cell still records what the probe actually did.

## Record template

| Claim | Executed | Inputs and parameters | Observed | Mutation or negative control → result | Reproduction | Label |
|---|---|---|---|---|---|---|

## Example

| Claim | Executed | Inputs and parameters | Observed | Mutation or negative control → result | Reproduction | Label |
|---|---|---|---|---|---|---|
| If a value exactly at the limit is rejected, the boundary probe goes red | `pytest tests/test_limits.py::test_at_limit -q` | `limit=100`, `value=100` | `1 passed in 0.02s` | `>=` → `>` at `src/limits.py:42` → `1 failed: assert accepted is True` | `accept(100)` with `limit=100` | observado |

The mutation or negative-control result separates a test from decoration: the same probe must go
red when the claimed invariant is falsified.
