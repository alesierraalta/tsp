# Runtime probe evidence

The opt-in probes use the existing corpus at the pilot baseline `730f71d`: the pristine
`fixture/` tree and the corresponding `fix/all/` overlay. Both execute checked-in code from
a temporary copy; neither uses Git history or executes text from a corpus key.

| Recipe | Written intent | Faulty version | Fixed version and clean controls |
|---|---|---|---|
| [Stock Desk CLI](../../../bench/cases/f32-stock-desk/fixture/docs/operations.md) | Repeating a dispatch ID in one cycle has no extra effect; a new cycle has its own request namespace; release returns only unshipped stock. | Exit 0, but release leaves 10 available instead of 8. Reopening and reusing the request ID ships 0 instead of 2 in the new cycle. | The same lifecycle leaves 8 after release and ships 2 in the reopened cycle. An in-cycle replay consumes once on both variants; releases of an unknown order are rejected on both. |
| [Order Report service](../../../bench/cases/n20-batched-query-amplification/fixture/README.md) | Read the repository twice to list orders with items, regardless of the listing size. | HTTP 200 and correct payload, but 4 reads for 3 rows and 26 reads for 25 rows. | HTTP 200 and the same payload with 2 reads at both sizes. Two consecutive status counts share one read on both variants. |

## Direct replay

```sh
bash docs/testing/runtime-pilot/tests/stock-desk/probe_test.sh
node docs/testing/runtime-pilot/tests/order-report/probe_test.mjs
```

See the case arguments in the CLI probe and the exact loopback requests in the HTTP probe.
Run from the root of the repository. Exit 0 means the expected RED/GREEN comparison and clean
controls matched; exit 1 means an observation contradicts the expected matrix; exit 2 means
the recipe could not run or retrieve an observation. Neither 1 nor 2 is a pass. Without both
observations the TSP ledger cannot admit the evidence.

Stdlib-only Go and Node.js; no shared environment. The HTTP comparison measures number of
repository reads, not wall-clock latency or capacity. The observed outputs are pinned in
[the TSP plan](plan.md) rather than copied as transcripts.
