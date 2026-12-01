# Runtime reproduction pilot — two projects

Issue #548. Scope: a local CLI and a loopback HTTP service, no shared environment. The reference variants
are the existing corpus fixtures at `730f71d`, and the corresponding `fix/all` overlays. The recipes
copy the checked-in trees; they do not depend on Git history or rewrite the corpus.

## Request

Turn written intent into repeatable runtime evidence: exercise a repeated operation and a correct
response that does more work than the public contract allows. Compare known faulty and healthy
versions, retain clean controls, and refuse a missing observation.

- Stock Desk — [operations contract](../../../bench/cases/f32-stock-desk/fixture/docs/operations.md):
  “Dispatch request identifiers are scoped to an order's fulfillment cycle.” The README also says
  that releasing does not restock goods already shipped.
- Order Report — [report contract](../../../bench/cases/n20-batched-query-amplification/fixture/README.md):
  a listing performs one repository read for the rows plus one batched read for the items.

## Request criteria

| Id | Criterion (one line) | Disposition | Source | Reason |
|---|---|---|---|---|
| C1 | Repeat and reopen through the built CLI; detect wrong inventory or shipments despite exit zero | covered | E1 | Repeat and rejection controls pass for both variants |
| C2 | Compare identical HTTP payloads and catch excessive work at a larger input size | covered | E2 | The clean repeated-count control passes for both variants |

## Real-run recipes

| Journey | Start command | Data setup | Sample requests | Expected observable |
|---|---|---|---|---|
| Stock Desk fulfillment | `bash docs/testing/runtime-pilot/tests/stock-desk/probe_test.sh` | Fresh desk per scenario | Receive, reserve, dispatch twice, release, reopen and dispatch the same request ID | No duplicate shipment within a cycle; after reopening, the same ID ships in the new cycle; release returns only unshipped stock. |
| Order Report listing | `node docs/testing/runtime-pilot/tests/order-report/probe_test.mjs` | Seeded synthetic orders in a loopback service | HTTP listing on small and larger datasets | Both versions produce the right payload; only the fix satisfies the two-read budget at both sizes. |

## Findings

No new product findings are claimed here: both faults are controlled versions of existing corpus cases.

| Id | Finding (path:line, one line) | Severity (consequence class) | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status | Verdict by / date | Reason | Cited-files fingerprint at verdict | Causality (`introduced` / `pre-existing` / `unknown`) | Reproduction |
|---|---|---|---|---|---|---|---|---|---|---|---|

## Evidence ledger

| Id | Claim | Executed | Admit | Inputs and parameters | Observed | Digest | Normalize | Mode | Mutate | Expect | Mutation or negative control → result | Reproduction | Label (`observado` / `razonado`, literal) |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| E1 | Stock Desk preserves fulfillment-cycle and inventory rules through its CLI | Built and ran the same CLI sequences over the fixture and fix/all overlay | bash docs/testing/runtime-pilot/tests/stock-desk/probe_test.sh | f32-stock-desk at 730f71d; repeated request, partial release and reopen; repeat and rejection controls | Both exit zero; faulty: availability 10 and new-cycle shipped 0; fixed: availability 8 and new-cycle shipped 2 | sha256:b8a1366eb28a21ad0c4890c93844bcfe79de311b65d73274116e83a6712edd78 |  | host |  |  | In-cycle repeat and unknown-order rejection match on both variants | Run the CLI recipe from the repository root | observado |
| E2 | Order Report obeys the documented two-read budget with the same HTTP payload | Drove real HTTP on loopback using ReportService from both staged variants | node docs/testing/runtime-pilot/tests/order-report/probe_test.mjs | n20-batched-query-amplification at 730f71d; 3 and 25 synthetic orders | Both return HTTP 200 and the expected payload; faulty: 4 and 26 reads; fixed: 2 and 2 reads | sha256:132b7d6ceba7adcc0a2eb3b5bf0594f7c52aaa2cc5a48a8e447fb8c186a3ebd3 |  | host |  |  | Two status-count reads share one repository read on both variants | Run the HTTP recipe from the repository root | observado |
