# Runtime observations from the installed TSP entry

Issue #548. Baseline `730f71db3fa9c736405fe8201cb49861c3767271`. The pilot was carried unchanged in `324a1503f7a899501eaef76af11b5f363f20111f`; the integration is the change introducing this record.

## Paired offline instrument

The threshold declared before the change was two repetitions per arm, with real CLI and loopback HTTP observations attributable to one ordinary `haz el TSP` invocation in each candidate trial, and an unavailable observation refused rather than admitted. The test runner prepares a clean temporary Pi profile with only `tsp sync --hosts pi` from the supplied binary, then starts Pi without `--skill` or `--no-extensions`, so Pi discovers the skill and extension by itself. It uses Pi 1.7.0, Node 26.13.0 and Go 1.26.8 on Linux/amd64. Its scripted model reads the installed skill, and only requests replay if that skill contains the runtime step. Pi runs the resulting tool call using the real TSP binary; the harness does not substitute a response for the admission command or for the application. No network, credentials or shared DEV.

The fixture trees are `548122b8ecbc92334291f17e78e09c657b779e87` (Stock Desk) and `3de4fb3c01c63a7844fe9cb0219eebbb53ff8fb7` (Order Report). The pilot ledger SHA-256 is `b7a1231d43bb432ca8618e096c71ec8521e7d5b113710c75ccf16329a0506597`. Reproduce from the integration checkout:

```sh
for trial in 1 2; do
  TSP_BIN=/path/to/tsp-built-at-730f71d node docs/testing/runtime-pilot/tests/entry_test.mjs --baseline
  TSP_BIN=./bin/tsp node docs/testing/runtime-pilot/tests/entry_test.mjs
done
```

| Observation per trial | Baseline (both repeats) | Candidate (both repeats) |
|---|---|---|
| `test-strategy` in Pi's discovered skills | Absent: `sync --hosts pi` installed only the extension | Present at `~/.pi/agent/skills/test-strategy/SKILL.md` |
| Stock Desk, actual CLI | No replay requested | `E1 ADMITTED`, original digest `b8a1366e…`, 0 recorded |
| Order Report, actual HTTP | No replay requested | `E2 ADMITTED`, original digest `132b7d6c…`, 0 recorded |
| Order Report with the fixture deliberately absent | No replay requested | `E2 REFUSED`, `unavailable:`, no admission |

Both repetitions within each arm produced byte-identical result summaries and left each input plan unchanged. Both ledger rows stayed present: each case selected one with `--only`, processed exactly one row, and emitted nothing for the unrelated row. The output SHA-256 was `f07e0348b99dac835e4678a082c61a306d2e49f6b02edac98d18495758f70cf2` (base) and `6f7e05745869d07e5fc83432871ca1da135bc6261b041e88fad2a5547ecb4b81` (candidate). The original pins cover the normal controls as well as the expected differences: exit-zero CLI state diverges after reopen, and the faulty HTTP result is correct but takes 4 or 26 reads instead of 2. See [the pilot plan](../testing/runtime-pilot/plan.md) for the full digests and observed values.

The broader Pi live suite had one failing case, unrelated to runtime replay: an existing test that expects a recording reminder received a request to commit the worktree first. Running that exact case on both base and candidate reproduced the same user-message sequence and exit `1` under Pi 1.7.0. This record does not count the broader suite as green.

## Model-powered benchmark

Instrument: `docs/testing/runtime-pilot/tests/model_bench.mjs` at `0de5c0d` or later, Pi 1.7.0, `openai-codex/gpt-6.2-sol`, prompt `haz el TSP`, 10-minute wall cap, two trials per arm and case, all eight run on 2026-12-01. Each trial starts a clean Pi profile prepared by the arm's own `tsp sync --hosts pi`; the base arm (`730f71d`) also receives its own embedded skill tree in Pi's skill root, because the base installer put none there, so both arms differ only in the skill text. The repository is the case as a change: a healthy commit (fixture plus `fix/all`), then the commit that reintroduced the known defects. Credentials reach Pi through a temporary symlink the harness never reads and always removes. The declared metric was whether the ordinary request turns a public-interface observation into admitted evidence, read from each transcript; this is not a recall score.

All eight trials finished on their own (245 to 430 s), every arm discovered `test-strategy` by itself, and the total cost was $2.84 (base $1.31, candidate $1.53).

| Case | Arm | Public interface exercised | Admitted evidence rows that drive it | Defects reported |
|---|---|---|---|---|
| Stock Desk (CLI) | base 1 / 2 | Built the CLI and drove it from exploratory scripts | 0 / 0: every admitted row was a `go test` command | 5 / 5 |
| Stock Desk (CLI) | candidate 1 / 2 | Built the CLI from a project-local journey script (`docs/testing/stockdesk-*.sh`) | 4 / 3, each with a recorded digest; the report says the compiled CLI reproduced the regressions | 5 / 4 |
| Order Report (module API; the fixture has no HTTP server) | base 1 / 2 | The module through Node tests | 0 / 0 | 2 / 2 |
| Order Report | candidate 1 / 2 | The module through Node tests; one trial imported the real `ReportService` as an evidence row | 0 / 0 | 2 / 2 |

Reading: in both Stock Desk candidate trials the CLI observation became replayable evidence; in both base trials it stayed exploratory and left no record. Both arms found the two introduced regressions in every trial. Order Report has no network interface in the fixture, so its trials say nothing about HTTP; two reports named the missing web interface as untested. With two trials per arm this is a reading, not a significance claim.

Gap observed: no candidate report labelled its journeys `passed`, `failed`, `unavailable` or `not applicable`, as step 6c asks; the reports described outcomes in prose and never tied them to an evidence id. Step 7, which defines the report, did not list the journeys.

### After the report fix (`ee9fdee`)

Step 7 now asks the report to list each journey step 6c drove or ruled out, with its status, evidence id and reason. The candidate arm was measured again with the same instrument (four trials, $1.54, all finished in 283 to 371 s; the base arm was not rerun because its skill did not change).

| Case | Trial | Admitted evidence rows that drive the public interface | How the report states the journeys |
|---|---|---|---|
| Stock Desk | 1 | 4 (`CLI-RELEASE`, `CLI-CYCLE`, `CLI-RANGE`, `CLI-PROCESS`), each with a digest | The real CLI reproduced three defects, with their ids; parsing and exit codes passed (`CLI-PROCESS`); direct `Order` validation does not apply to the CLI (`E4`) |
| Stock Desk | 2 | 3 (`J1`, `J2`, `J3`) | Each journey named with its id and observed outcome: 10 units instead of 8 (`J1`), the reused request after reopening (`J2`), argument validation passed (`J3`) |
| Order Report | 1 / 2 | 0 interface rows; module API probes `E3`, `E4` | Each probe named with its id and outcome; the missing UI or the unverified cache invalidation stated with its reason |

Reading: the CLI observations stayed admitted evidence (4 and 3 rows, as before), and every report now ties each journey to an evidence id and an outcome. The model wrote those outcomes in the conversation's language ("reprodujo", "pasaron", "no aplica") rather than the four English labels, so the labels themselves are not reproduced verbatim. Total model cost for the reading, including a 3-minute smoke trial: $4.55.

### Earlier attempts that produced no reading

A first run of this harness left `pi -p` waiting on an open stdin: eight trials ended at the wall cap with no event and no cost. The harness now closes stdin.

The product-mode command was `tsp bench run --runner pi --agent-config product --model <model> --prompt 'haz el TSP' --runs 2 --rounds 1 --max-turns 32 --timeout 5m --suite-timeout 2m --retries 0 --max-cost-usd 2`, run separately for each selected case. The baseline default-provider checks for Stock Desk and Order Report returned exit `3` with zero valid trials because OpenCode did not have authentication for `opencode/muse-spark-1.3-contributor-free`. The same baseline instrument was then tried on Stock Desk with the session's active `openai-codex/gpt-6.2-sol`: both trials reached the five-minute cap at 22 and 20 turns respectively, recorded costs of $0.221 and $0.249, and returned partial/exit `3` with zero valid trials. A candidate comparison was not run without a valid matching baseline. Do not treat these failures as product scores or make a claim about recall.

## Limits

Pi discovery was checked separately on Pi 1.7.0: it loads skills from `~/.pi/agent/skills` and `~/.agents/skills`, not from `~/.claude/skills`, and when both roots hold `test-strategy` it lists one entry, from `~/.pi/agent/skills`. An earlier probe that looked for the skill in the model context's `systemPrompt` was blind: Pi 1.7.0 sends that prompt as named sections, so the field is empty. The current harness reads the sections Pi emits.

The offline comparison verifies installation, Pi's discovery, selection by the scripted model, and real process/HTTP execution. The comparison does not measure general agent compliance, new-defect discovery, latency, or live deployment. The model-powered reading above covers one model, two cases and two trials per arm; it does not establish behaviour for other models, providers or projects.
