# Runtime observations from the installed TSP entry

Issue #548. Baseline `730f71db3fa9c736405fe8201cb49861c3767271`. The pilot was carried unchanged in `324a1503f7a899501eaef76af11b5f363f20111f`; the integration is the change introducing this record.

## Paired offline instrument

The threshold declared before the change was two repetitions per arm, with real CLI and loopback HTTP observations attributable to one ordinary `haz el TSP` invocation in each candidate trial, and an unavailable observation refused rather than admitted. The test runner installs the skill and Pi extension from the supplied TSP binary into a temporary profile. It uses Pi 1.7.0, Node 26.13.0 and Go 1.26.8 on Linux/amd64. Its scripted model reads the installed skill, and only requests replay if that skill contains the runtime step. Pi runs the resulting tool call using the real TSP binary; the harness does not substitute a response for the admission command or for the application. No network, credentials or shared DEV.

The fixture trees are `548122b8ecbc92334291f17e78e09c657b779e87` (Stock Desk) and `3de4fb3c01c63a7844fe9cb0219eebbb53ff8fb7` (Order Report). The pilot ledger SHA-256 is `b7a1231d43bb432ca8618e096c71ec8521e7d5b113710c75ccf16329a0506597`. Reproduce from the integration checkout:

```sh
for trial in 1 2; do
  TSP_BIN=/path/to/tsp-built-at-730f71d node docs/testing/runtime-pilot/tests/entry_test.mjs --baseline
  TSP_BIN=./bin/tsp node docs/testing/runtime-pilot/tests/entry_test.mjs
done
```

| Observation per trial | Baseline (both repeats) | Candidate (both repeats) |
|---|---|---|
| Stock Desk, actual CLI | No replay requested | `E1 ADMITTED`, original digest `b8a1366e…`, 0 recorded |
| Order Report, actual HTTP | No replay requested | `E2 ADMITTED`, original digest `132b7d6c…`, 0 recorded |
| Order Report with the fixture deliberately absent | No replay requested | `E2 REFUSED`, `unavailable:`, no admission |

Both repetitions within each arm produced byte-identical result summaries and left each input plan unchanged. Both ledger rows stayed present: each case selected one with `--only`, processed exactly one row, and emitted nothing for the unrelated row. The output SHA-256 was `e08b04b61f6b2d76881e0af1669d14a7a4033b77336ee6c89a662cadbb3a36cc` (base) and `6f7e05745869d07e5fc83432871ca1da135bc6261b041e88fad2a5547ecb4b81` (candidate). The original pins cover the normal controls as well as the expected differences: exit-zero CLI state diverges after reopen, and the faulty HTTP result is correct but takes 4 or 26 reads instead of 2. See [the pilot plan](../testing/runtime-pilot/plan.md) for the full digests and observed values.

The broader Pi live suite had one failing case, unrelated to runtime replay: an existing test that expects a recording reminder received a request to commit the worktree first. Running that exact case on both base and candidate reproduced the same user-message sequence and exit `1` under Pi 1.7.0. This record does not count the broader suite as green.

## Model-powered benchmark: unavailable

The product-mode command was `tsp bench run --runner pi --agent-config product --model <model> --prompt 'haz el TSP' --runs 2 --rounds 1 --max-turns 32 --timeout 5m --suite-timeout 2m --retries 0 --max-cost-usd 2`, run separately for each selected case. The baseline default-provider checks for Stock Desk and Order Report returned exit `3` with zero valid trials because OpenCode did not have authentication for `opencode/muse-spark-1.3-contributor-free`. The same baseline instrument was then tried on Stock Desk with the session's active `openai-codex/gpt-6.2-sol`: both trials reached the five-minute cap at 22 and 20 turns respectively, recorded costs of $0.221 and $0.249, and returned partial/exit `3` with zero valid trials. A candidate comparison was not run without a valid matching baseline. Do not treat these failures as product scores or make a claim about recall.

## Limits

The offline comparison verifies shipping, selection by the scripted model, and real process/HTTP execution. It explicitly loads the installed skill and the installed Pi adapter in the isolated profile. Two attempts using automatic discovery instead did not expose the skill in the scripted model's context, so automatic discovery in an unconfigured Pi installation is not proven. The comparison does not measure general agent compliance, new-defect discovery, latency, or live deployment. The model-powered benchmark is separate and did not produce comparable evidence.
