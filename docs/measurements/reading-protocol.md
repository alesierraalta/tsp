# The reading protocol: the size a measurement needs before it decides

A **reading** is one run of the bench corpus. It can be any size, and a small one is often all a
question needs. This page is about the other kind: a reading whose number is allowed to change a
decision. The corpus holds 209 cases; the readings that decided recent changes ran 5, 23 and 35 of
them with one run each, and nothing said which sizes may decide and which may only describe.

The instrument answers a case-level question. `bench compare` prints a 95% case-clustered bootstrap
interval: 10,000 resamples of the cases both readings scored, the case as the cluster, so repeated runs
of one case widen the denominator without narrowing the interval (`internal/bench/reading.go`,
`internal/bench/run.go` on `Aggregate.Caught`). A protocol that ignored the unit would grow the sample
and shrink the interval while learning nothing, which is the failure this page exists to prevent.

## A decision reading

| requirement | value | why |
|---|---|---|
| cases | every case of the corpus; no `--families` subset | a subset answers for itself, not for the corpus |
| runs per case | at least 3 | one valid run cannot report instability; `UniqueCounts.Unstable` needs two or more |
| arms | both measured in the same window, same model, same runner, same `--agent-config`, same rounds and sessions | the interval is conditional on the model; the window is not in the provenance, so it is stated here |
| binary | pinned by commit, named on the page | a later commit is a different treatment |
| corpus | one digest, identical on both arms | `bench compare` already refuses two corpora |
| unit | the case | `bench compare` resamples cases; defect-runs and runs inside a case are one cluster |
| shared cases | equal to the corpus count for a corpus-wide claim | a case one arm could not score is excluded and named; the claim shrinks to the shared cases |
| decision rule | the case-clustered interval excludes zero | anything that includes zero is "within noise", however large the denominator |

`--runs` above 1 is not what makes a reading decisive: it is what makes instability visible. A reading
with 3 runs per case over 35 cases has 35 clusters, and its interval is as wide as 35 cases deserve.

## What a decision page reports

- the corpus digest, case count, runs per case and defect-runs
- reported and caught over defect-runs, plus the unique-defect view
- the case-clustered interval when two arms are compared, with the shared and excluded case counts
- the `Unstable` cases: the corpus's own flip noise, which bounds what a one-case difference can mean
- controls: runs measured and inventions found (0 findings on two controls is not a precision figure)
- cost in USD, turns and tokens
- the adjudication backlog, and precision stated as unavailable until it is resolved
- one sentence naming the decision the reading supports, and one naming what it does not

## What a reading does not transfer to

- **Another model.** The interval is conditional on the model that produced the runs.
- **Another binary, prompt or skill version.** That is the treatment under test, not the instrument.
- **Another corpus, or a subset of its cases.** A gain measured on a selection is a statement about
  the selection.
- **A later window.** Nothing here separates a real change from drift; the cadence and the trend log
  belong to #516, and they record readings rather than resize them.

## Cost of the size

Recorded readings put a case-run near US$0.005 (85 cases × 2 runs = US$0.29 on 2026-10-20 in
`bench/history.jsonl`). A full-corpus decision reading is therefore about 627 case-runs, one to three
dollars, and hours of wall clock rather than minutes. A cheaper reading is allowed; it must say on its
page that it is descriptive and cannot carry a decision.

## The staged reading

A full-corpus reading at three runs per case takes about three hours per arm. The staged reading
(`bench staged`) shortens the wait without losing the ability to decide: it takes one run per case
in both arms, looks at the paired difference, and only runs the remaining repetitions when the first
look does not decide.

### When to use it

Use `bench staged` when you need to compare two configurations (before and after) on the full
corpus and want the answer sooner than a full three-run reading. It is the right tool when the
first look is expected to decide (a known regression, a clear improvement) or when the cost of the
second stage is a concern.

### The rule

The stopping rule is fixed in code and written to `<dir>/staged.json` before the first agent
starts. A resume that finds a different rule is refused.

- **Primary metric**: caught rate, difference after minus before, paired by case over cases valid
  in both arms.
- **First look**: after 1 run per case in both arms, at 99% confidence. If the interval excludes
  zero, stop with "better" or "worse". If the interval is inside ±0.05, stop with "no important
  change". Otherwise run the remaining repetitions (default 3 runs in total).
- **Final look**: over all runs at 96% confidence, same rules, else "undecided".
- **Total false-difference chance**: 1% + 4% = 5%, by splitting it, which holds however the looks
  are correlated.
- **Only the primary metric decides stopping.** The other metrics print through the Metrics table
  for information. Stopping early makes the printed difference slightly optimistic.
- **Too many failed or invalid runs**: when under 90% of the cases can be paired at a look, that
  look does not decide; the comparison stops with a clear message instead of spending more.

### The command

```sh
tsp bench staged --before-config bench --after-config none --out <dir> --runs 3
```

Both arms run interleaved through ONE worker pool: every case and run puts its two arms next to
each other, and which arm goes first alternates from pair to pair, so a drift between windows
reaches both. With `--durations`, order the pairs longest first. `--max-cost-usd` is a ceiling for
both arms together. Each arm is a normal reading in `<dir>/before` and `<dir>/after`: own manifest,
results and aggregate, readable by `bench compare`, `bench rescore` and `bench run --resume`.

The comparison runs in **stages**. Stage 1 runs run 1 of every case in both arms, then applies the
first look. If the first look decides ("better", "worse" or "no important change") or too few cases
pair, the comparison stops: no second-stage agent starts. Only when the first look is "undecided"
does stage 2 run repetitions 2..N, keeping stage 1's results, and the final look decides.

A cancelled or ceiling-stopped stage never yields a decision: the page says "not decided:
interrupted" or "not decided: cost ceiling" instead. Both arm configurations are printed on the
page because the two arms deliberately use different configs (that is the A/B test). Wall clock and
effective parallelism are recorded once for the whole staged reading, not per arm: both arms run in
one window, so an arm's own effective parallelism is not measured.

Running the same command on an existing `<dir>` resumes both arms.

### Resuming

`bench staged` with the same `--out` directory resumes: kept valid runs are reused, missing or
failed ones run again, and a changed stopping rule is refused. Each arm's manifest is checked
like a normal `bench run --resume`.

### The replay table

`bench staged --replay <before> <after>` applies the same rule to two finished readings without
running any agent. It uses run 1 as the first look and also prints the decision with every other
pairing of before run i with after run j as the first look. It writes nothing and allows different
skill versions.

Replay over kept readings shows how many runs each outcome saves:

| pairing | first look (99%) | runs saved |
|---|---|---|
| core92 → core93 (known regression) | worse in 9 of 9 pairings | 2 of 3 runs per case |
| core91 → core93 | worse in 9 of 9 pairings | 2 of 3 runs per case |
| core91 → core91b (A/A pair) | crosses zero in 9 of 9 pairings | 0 of 3 (second stage runs) |
| core91 → core92 | crosses zero in 9 of 9 pairings | 0 of 3 (second stage runs) |

### Limits

- Few pairs: the rule is validated on readings with 3 runs per case over the full corpus.
- All from one model and one corpus: the interval is conditional on the model that produced the
  runs.
- A true change under about 5 points usually needs the second stage: the first look's interval is
  too wide to exclude zero for small differences.
- Small panels were rejected: a 42-case panel missed the core92 to core93 regression that the
  full corpus catches at one run per case.

## Boundaries

- This page states a size. It adds no flag, gate or threshold: `bench run` and `bench compare` keep the
  contract they have.
- Calibration rows in `docs/testing/test-plan.md` measure the skill against hand-planted defects. They
  are not bench readings and this protocol does not govern them.
- The first reading taken at this size is `docs/measurements/reading-2026-11-29.md` (#526). The page before
  it, `reading-2026-11-28.md`, records a run that lost 44% of its case-runs to connection timeouts and is
  descriptive only.
