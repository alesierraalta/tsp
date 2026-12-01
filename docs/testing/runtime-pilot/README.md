# Replay runtime evidence across projects

These reference projects exercise an actual CLI and an HTTP entry point against two written contracts. The normal `haz el TSP` flow now asks for an applicable real-interface check before reporting; it uses project-local recipes and the existing evidence ledger, not the pilot paths hard-coded in TSP. It needs no shared deployment or credentials.

## Check the normal entry offline

From the repository root, build TSP and run the installed-entry check with `pi` on `PATH`:

```sh
make build
TSP_BIN=./bin/tsp node docs/testing/runtime-pilot/tests/entry_test.mjs
```

This prepares a clean Pi profile with only `tsp sync --hosts pi` and uses a scripted model. Pi must list `test-strategy` from `~/.pi/agent/skills` by itself, with no `--skill`, and the real TSP binary runs the local CLI and loopback HTTP recipes. An intentionally absent fixture must yield a refused observation. This checks delivery and execution of the routing instructions, not whether an unscripted model follows them.

## Replay the pilot directly

From the repository root, with the repository's Go toolchain and Node.js 18 or newer:

```sh
make build
./bin/tsp plan check --path docs/testing/runtime-pilot/plan.md
./bin/tsp plan admit --path docs/testing/runtime-pilot/plan.md --execute --timeout 90s
```

The last command must admit both evidence rows. A missing command, failed recipe, or changed evidence must not be reported as a successful replay. Use the individual recipe commands in [the plan](plan.md) to see the observations behind a row. A recipe's exit 0 means the **comparison** matched: the known defect was detected, the corrected build met its contract, and clean controls stayed green. It does not mean the defective version passed.

The focused regression checks below cover host execution denial or missing binaries (`126` and `127`), and a truncated HTTP `500`. Both expect the recipes to report unavailable (exit `2`). The Stock Desk check honors `TMPDIR` and does not execute a wrapper from it.

```sh
bash docs/testing/runtime-pilot/tests/stock-desk/exec_unavailable_test.sh
node docs/testing/runtime-pilot/tests/order-report/error_stream_test.mjs
```

| Project | Entry point | What distinguishes the versions |
|---|---|---|
| Stock Desk | Built Go CLI | The same request within a cycle is idempotent. After reopening an order, a reused request ID is a new dispatch; releasing stock never returns units already shipped. |
| Order Report | Loopback HTTP adapter backed by the real Node service code | The response remains correct on both versions, but the read count grows with the input on the defective version. The contract is two repository reads, not a latency threshold. |

The probe commands use trusted local scripts and checked-in fixtures. They build or run copies in temporary directories, using synthetic data and a loopback-only server. Replay is in host mode; it is not a security sandbox and should not run untrusted recipes. The pilot measures reproducibility on these two known problems, not TSP's discovery rate, browser behavior, production latency, or live deployment settings.

## Reuse in another project

1. Quote the issue or documentation that specifies the expected effect or budget. A commit can show where to test; it cannot establish the expected behavior.
2. Supply one bounded local recipe that asserts actual output or state through the project's entry point. Prove that the same assertion fails on a faulty version and passes on a healthy version with clean controls.
3. Add an observed row to an existing test plan with `tsp plan add-evidence`, record its digest with `plan admit --execute --record <id>`, then replay without `--record`. Do not re-record a changed digest until you have explained the change.

See [the plan](plan.md) for intent and expected results and [probe details](t1-evidence.md) for the cases and controls.
