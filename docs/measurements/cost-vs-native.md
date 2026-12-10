# TSP vs the native agent: cost per defect caught

## Decision (owner, 2026-12-07)

TSP is judged against the native agent (same model, `--agent-config none`) by **defects caught and cost per defect caught**, not by total cost.
Matching the native agent's total cost is not a target, and neither is a balance between cost and catches. The aim is the most complete search for defects.

- A change that adds cost has to pay for itself in catches. For example, 10% more cost for 2% more catches is not worth it, because cost per catch rises.
- Catches should come first from deterministic tools (fuzzers, mutation, race detectors, property and metamorphic drivers) that the `tsp` binary runs. They find defects without spending model turns.

## Reading

Both arms used `openai-codex/gpt-6-luna` through `--runner pi`, 3 runs per case and concurrency 3 (672 case-runs per arm). The readings are in `~/.cache/tsp-full/results-<arm>`.

| Arm | Caught (defect-runs) | Total cost | Turns | Cost per catch |
| --- | --- | --- | --- | --- |
| `leancore2b` (`0.8.0-core.2`) | 799/958 | $1.7183 | 5,433 | $0.00215 |
| `native3` | 491/959 | $1.5519 | 4,933 | $0.00316 |

The lean core catches 1.63x as many defects as the native agent at about 32% lower cost per catch. Its total cost is 10.7% higher.

## Why the total is higher

The figures in this section and the next come from the transcripts of the two arms above, without new model calls.
Both arms are billed at the same rates: $0.10/M input tokens, $0.01/M cache-read tokens and $0.50/M output tokens.

- Each turn costs the same in both arms ($0.000316 for the lean core vs $0.000315 for native), so the gap comes from the number of turns.
- In 666 of 667 runs, the lean core's first action is reading `SKILL.md`, whose body is 1,330 tokens.
- Without that turn, the lean core uses 7.25 turns per run vs 7.34 for native. It also runs its first test just as early (turn 4.97 vs 4.92).
- So the extra cost is the cost of the skill itself: the turn that reads it, plus its text carried on every later turn.

## Ways to cut cost, and what each saves

Each saving is measured against the lean core's $1.7183. None of these changes was tried with a real model run.

| Change | Saving | Lean core total after | Note |
| --- | --- | --- | --- |
| Stop at the last new failing test | $0.098 | $1.6205 | Removes the final report turn in 250 of 274 shortened runs |
| Skill cut to 500 tokens | $0.105 | $1.6128 | Effect on catches unknown; the rule cuts in core.3 and core.4 lost catches |
| Both of the above | $0.200 | $1.518 | Below native, with both risks above |
| No re-reading of unchanged files | $0.019 | $1.699 | |
| Reference guides read only on their trigger | $0.004 | $1.714 | Only 28 runs read a `references/*.md` file |
| Skill placed in the first prompt instead of read with a tool call | $0.081 | $1.6371 | The merged first call gets no cache discount |
| Compression that keeps every rule (1,330 → 1,235 tokens) | $0.017 | ~$1.70 | Lower limit is about 600 words of body |
| Opening of the prompt reused from the cache in every run, skill included | $0.157 | $1.5616 | Upper bound; still above native |

The provider reuses the opening of the prompt (the system prompt and tools) at exactly 1,280 tokens for the lean core and 1,024 for native.
It does so in only about 0.5% of first calls, although runs start within seconds of each other.

## Corrections to earlier notes

- The figure "4–14 turns after the first red", from the lean-core cost-driver notes, counted Go build errors as failing tests. The lean core actually takes 1.3 turns on average after the last failing test, and that turn is mostly the final report.
- The reference file that every run read was `SKILL.md` itself, not a `references/*.md` guide.

## What could change this verdict

A change to the skill has to be measured in paired runs. Both arms run at the same time, with the same model, cases and number of runs.
It is reported as cost per catch, together with the number of catches.

## Shipped result: 0.8.2 (core.9.1), owner decision 2026-12-10

Model claude-haiku-5-5, full corpus of 224 cases × 3 runs, native arm `--agent-config none` run at the same time, paired.
Bootstrap 95% CI over cases, 2000 resamples, seed 622. Ratio is skill $/catch ÷ native $/catch, computed per
reading from the paired runs' `result.json` cost and caught counts: below 1 the skill pays less per catch, and a
CI crossing 1 counts as parity. Ratios come from unrounded totals, so a ratio of the rounded $/catch shown can
differ in the third decimal. Catches count caught defect-runs; reading 1 pairs 960 defect-runs per arm,
reading 2 pairs 960 over 223 cases (h03 drops: every native run was invalid).

| Reading | Catches (native vs skill) | $/catch (native vs skill) | Ratio | 95% CI |
| --- | --- | --- | --- | --- |
| 1: native5/core91 | 782 vs 908 | $0.008182 vs $0.008270 | 1.011 | [0.945, 1.076] |
| 2: native9/core91b (223 cases) | 810 vs 900 | $0.00882 vs $0.00819 | 0.928 | [0.739, 1.128] |
| 2, controls excluded | | | 1.029 | [0.853, 1.168] |
| Pooled | | | 0.967 | [0.848, 1.076] |
| Pooled, controls excluded | | | 1.033 | [0.933, 1.115] |

Variants measured and rejected, each paired against its own native at the same time:

| Variant | Ratio | 95% CI | Note |
| --- | --- | --- | --- |
| core.8 | 1.243 | | |
| core.9.2 | 1.167 | [1.020, 1.358] | |
| core.9.3 | 1.132 | [1.009, 1.253] | |
| core.9.4 | 1.131 | [1.002, 1.272] | 770 vs 870 catches (native vs skill) |

Cause per variant:

- core.9.2: reading all the source up front made the first read about 2.7× longer.
- core.9.3: banning source reads lost catches.
- core.9.4: promise-scoped reads recovered the catches but took 13.2 turns per run against native's 9.3.
- All variants: loading the skill is a fixed turn of about 2750 cache-write tokens, 43-47% of the cost gap in
  core.9.3 and core.9.4; core.9.4's SKILL.md, 21% shorter than core.9.3's, measured the same first-turn
  cache write (6885 and 6886 tokens).

Control rows in reading 2: core91b 3, native 0.

- Two u08-clean-pager rows: Encode accepts year 10000 and Decode refuses it, which the README documents; accepted as noise. Native invented 3 and 8 control rows in other readings.
- One x07-shipment-tracking row: the row cites the handler comment "a batch that fails validation stores nothing", which is the comment in the fixture the measuring binary carried. Since #629, main's fixture documents that a batch refused part-way keeps the scans before the refusal (`internal/api/handlers_events.go:35-39`, `docs/operations.md:78-82`). So the row matched the fixture it was measured on, and the fixture on main no longer makes that promise. No new fixture issue is needed.

Decision, as the owner ruled it on 2026-12-10: ship core.9.1 as 0.8.2.

## Shipped result: 0.8.3 (core.10), owner rule 2026-12-07

Change from 0.8.2: the first shell call also runs `tsp probe surface` against `HEAD^` (or the empty tree) and keeps at most 30 unguarded rows. These are candidate targets; a test still needs a quoted contract.

The subset pairs 76 cases × 3 runs. The full corpus pairs 224 cases, with 671 runs per arm after dropping one invalid skill run. Ratio is skill $/catch ÷ native $/catch.

| Reading | Catches (native vs skill) | $/catch (native vs skill) | Total cost (native vs skill) | Ratio | 95% CI |
| --- | --- | --- | --- | --- | --- |
| Subset: native10/core10 | 236 vs 287 | $0.012744 vs $0.008447 | | 0.663 | [0.422, 1.007] |
| Subset, controls excluded | | | | 0.954 | [0.839, 1.090] |
| Full corpus: native11/core10b | 817/962 vs 897/962 | | $6.7026 vs $7.0436 | 0.957 | [0.832, 1.082] |
| Full corpus, controls excluded | | | | 1.035 | [0.946, 1.120] |

Against each reading's own native:

| Version | Catch rate ratio | $/run ratio |
| --- | --- | --- |
| 0.8.3 | 1.098 | 1.051 |
| 0.8.2 pooled | 1.136 | 1.098 |

The probe ran in 301 of 671 skill runs and printed unguarded rows in 134. In 211 of 897 catches, the run's probe rows named the defect file.

Control rows: 5 vs 0 in the subset and 5 vs 1 in the full corpus (native vs skill).

- Native: four x07-shipment-tracking rows on export `period` answers and one x09-window-matrix row on a negative-era date.
- Skill: one u08-clean-pager row on a year-10000 round trip whose refusal the README documents.

Decision: ship as 0.8.3. Catches meet or exceed native, cost per catch is at parity (the CI crosses 1), and the skill invents no more control rows than native.
