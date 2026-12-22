# What the A/A pair and the skill-version pair show

Two real comparisons of 672-run readings, printed by `bench compare` with the Metrics,
Families, Most-moved cases and Skill files read sections.

## The readings

| reading | date (from aggregate `ts`) | skill version | skills digest |
|---|---|---|---|
| core91 | 2026-12-09T06:35:09Z | 0.8.2-core.9.1 | sha256:4423462d74850af4 |
| core91b | 2026-12-10T01:21:15Z | 0.8.2-core.9.1 | sha256:4423462d74850af4 |
| core92 | 2026-12-09T10:00:43Z | 0.8.2-core.9.2 | sha256:58cc8c9410566ff8 |
| core93 | 2026-12-09T13:17:40Z | 0.8.2-core.9.3 | sha256:14793aa2c7456170 |

- **core91 vs core91b** is an A/A pair: the same skill version and digest, two readings taken
  about 19 hours apart. It measures run-to-run noise plus whatever drifted between the two
  windows.
- **core92 vs core93** is a skill-version change: different skill versions and digests, two
  readings taken about 3 hours apart.

## core91 vs core91b (A/A pair) — Metrics table

| metric | unit | direction | before | after | diff | 95% interval | adj. interval | cases | runs | verdict |
|---|---|---|---|---|---|---|---|---|---|---|
| caught rate | caught/defects | higher is better | 0.946 | 0.938 | -0.008 | [-0.024, +0.007] | [-0.030, +0.013] | 214 | 1284 | within noise |
| reported rate | found/defects | higher is better | 0.019 | 0.023 | +0.004 | [-0.001, +0.011] | [-0.002, +0.014] | 214 | 1284 | within noise |
| inventions per control run | rows/run | lower is better | 0.233 | 0.100 | -0.133 | [-0.333, 0] | [-0.467, 0] | 10 | 60 | within noise |
| unmatched rows per defect run | rows/run | lower is better | 0.112 | 0.106 | -0.006 | [-0.034, +0.022] | [-0.045, +0.033] | 214 | 1284 | within noise |
| cost | USD | lower is better | $0.0112 | $0.0110 | -$0.0002 | [-$0.0010, +$0.0003] | [-$0.0015, +$0.0004] | 224 | 1344 | within noise |
| cost per caught defect | USD/caught | lower is better | $0.0075 | $0.0077 | +$0.0002 | [+$0.0000, +$0.0004] | [-$0.0001, +$0.0005] | 214 | 1284 | unclear |
| turns | turns | neutral | 10.653 | 10.723 | +0.070 | [-0.100, +0.235] | [-0.168, +0.295] | 224 | 1344 | within noise |
| agent seconds | s | lower is better | 38.592 | 39.816 | +1.224 | [+0.058, +2.415] | [-0.362, +2.956] | 224 | 1344 | unclear |

8 of 17 metrics received a verdict. Two read "unclear": cost per caught defect and agent seconds.
Both cross the 95% line but not the Bonferroni-adjusted line. No metric reads better or worse.

## core92 vs core93 (skill-version change) — Metrics table

| metric | unit | direction | before | after | diff | 95% interval | adj. interval | cases | runs | verdict |
|---|---|---|---|---|---|---|---|---|---|---|
| caught rate | caught/defects | higher is better | 0.955 | 0.859 | -0.096 | [-0.125, -0.069] | [-0.136, -0.058] | 212 | 1272 | worse |
| reported rate | found/defects | higher is better | 0.021 | 0.009 | -0.011 | [-0.023, -0.001] | [-0.029, +0.001] | 212 | 1272 | unclear |
| inventions per control run | rows/run | lower is better | 0.067 | 0.033 | -0.033 | [-0.100, 0] | [-0.133, 0] | 10 | 60 | within noise |
| unmatched rows per defect run | rows/run | lower is better | 0.083 | 0.329 | +0.245 | [+0.179, +0.314] | [+0.156, +0.340] | 212 | 1272 | worse |
| cost | USD | lower is better | $0.0128 | $0.0111 | -$0.0016 | [-$0.0032, -$0.0006] | [-$0.0041, -$0.0003] | 222 | 1332 | better |
| cost per caught defect | USD/caught | lower is better | $0.0086 | $0.0086 | -$0.0000 | [-$0.0011, +$0.0007] | [-$0.0017, +$0.0009] | 212 | 1272 | within noise |
| turns | turns | neutral | 13.068 | 11.751 | -1.317 | [-1.688, -0.961] | [-1.827, -0.821] | 222 | 1332 | changed |
| agent seconds | s | lower is better | 41.587 | 41.399 | -0.188 | [-1.421, +1.003] | [-2.050, +1.454] | 222 | 1332 | within noise |

8 of 17 metrics received a verdict. Caught rate and unmatched rows read "worse" (both intervals
exclude zero); cost reads "better"; turns read "changed"; reported rate reads "unclear".

## Families that moved in the second pair

In core92 vs core93, the `contract` and `security` families read "worse" (both the 95% and the
adjusted interval exclude zero). The `concurrency`, `performance` and `resilience-io` families
read "unclear". Families are exploratory: a family is a slice of the corpus, not an independent
experiment.

## Why "unclear" exists

When many metrics are compared at once, some will cross the 95% line by chance. At 95% confidence
about 1 in 20 comparisons crosses by chance; with 8 metrics that is an expected 0.4 false crossings.
The Bonferroni adjustment raises the interval level to 1 - 0.05/m, where m is the number of metrics
with an interval in the table (here 8, giving level 0.9938). A verdict of better, worse or changed
requires the adjusted interval to exclude zero. When only the 95% interval excludes zero, the
verdict is "unclear": the difference crosses the line alone, not once all m metrics are counted.

## What this does not prove

- Resampling cases does not cover drift between two time windows. The A/A pair was taken about
  19 hours apart; a difference between them could be time drift, not noise.
- One A/A pair is one example. A single pair cannot calibrate the false-positive rate of the
  verdict rule.
- These readings have no tokens, memory or CPU recorded (the runners predate those fields), so
  those metrics read "not recorded" and are absent from the comparison.
- Skill reads are not recorded in these readings either, so the Skill files read section says
  "not recorded".
