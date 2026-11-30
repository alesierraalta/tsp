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

## Boundaries

- This page states a size. It adds no flag, gate or threshold: `bench run` and `bench compare` keep the
  contract they have.
- Calibration rows in `docs/testing/test-plan.md` measure the skill against hand-planted defects. They
  are not bench readings and this protocol does not govern them.
- The first reading taken at this size is `docs/measurements/reading-2026-11-29.md` (#526). The page before
  it, `reading-2026-11-28.md`, records a run that lost 44% of its case-runs to connection timeouts and is
  descriptive only.
