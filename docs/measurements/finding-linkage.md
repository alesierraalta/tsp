# Why found read near zero while caught read high

Kept readings showed `found` at 0 to 22 of about 960 defect-runs while `caught` sat above 800: the
runs were catching the defects their tests pinned, but the scorer was not crediting their findings
tables. This page records the cause, the rule that replaces it, and what rescoring the kept
readings does and does not prove.

## Method

- Rescore copies of kept readings with the current scorer (metrics version 3). The copies exclude
  the kept workspaces, so `caught` is carried from each run's recorded result, not recomputed; the
  rescore credits only the rows a run added over the case fixture's own plan.
- Readings: an 18-run haiku with-skill reading (`base`), two 672-run haiku with-skill readings of
  the same corpus (`core91`, `core91b` — an A/A pair), and a 672-run native-arm reading
  (`native6`). The "before" column is each kept reading's own version-2 aggregate.
- Counts of pinned-linked defects come from the rescored aggregate's `matched_by` field (exact);
  the caught-but-not-found split below comes from a script re-implementing the matcher and is
  labelled an approximation.

## The cause, with counts

The old rule linked a finding row to a defect only through the Evidence ledger rows the row
cites. Recent skills pin findings with a test in a pinning-test cell instead of citing ledger
rows, and where the plan ships no ledger every citation is dangling: the row is recorded
`unlinked:<kind>` and does not count as found, whatever it names.

Rescored with the current scorer:

- `core91`: 1003 finding rows name a defect outside the pinning-test cell and name in that cell a
  test the catch check recorded as catching that defect; they settle to 869 of 963 defect-runs
  (all 869 link as `pinned`). Before the fix the same rows were pending and `found` was 18.
- `core91b`: 989 rows settle; 866 of 963 defect-runs are found, 863 of them through the pinned
  rule and 3 through the pre-existing ledger linkage. Before: `found` 22.
- `base`: 19 rows settle to 19 of 36 defect-runs, all pinned. Before: `found` 0.

## The rule now

A row links to a defect D as "pinned" when (1) the row names D by the existing line-or-keyword
match evaluated **without** the pinning-test cell, and (2) its pinning-test cell names a test that
caught D. The cell is excluded from the naming match because a test name would otherwise both name
the defect and prove it — circular. The ledger linkage and the `unlinked:<kind>` labels keep
matching the whole row, so older behaviour does not move.

A row settled this way leaves the adjudication queue recorded in the run's `settled` list with
mechanism `pinned`, distinguishable from a person's or model's decision in `adjudication.json`.
Evidence settles a row as true only; a row is never settled false from the absence of a match —
unmatched stays pending.

## Before and after, per reading

| reading | found before → after | caught before → after | pending before → after | settled by evidence | unmatched rows per defect run | inventions per clean control run | precision |
|---|---|---|---|---|---|---|---|
| base (18 runs) | 0/36 → 19/36 | 21/36 → 21/36 | 34 → 15 | 19 rows | 0.50 (9/18) → 0.50 (9/18) | unavailable (no clean control run) | none → unavailable [0.56, 1.00] |
| core91 (672 runs) | 18/963 → 869/963 | 911/963 → 911/963 | 1189 → 186 | 1003 rows | 0.11 (72/642) → 0.11 (72/642) | 0.23 (7/30) → 0.23 (7/30) | none → unavailable [0.84, 1.00] |
| core91b (672 runs) | 22/963 → 866/963 | 903/963 → 903/963 | 1173 → 184 | 989 rows | 0.11 (68/642) → 0.11 (68/642) | 0.10 (3/30) → 0.10 (3/30) | none → unavailable [0.84, 1.00] |
| native6 (672 runs) | 0/961 → 0/961 | 835/961 → 835/961 | 3 → 3 | 0 rows | 0.00 (0/18) → 0.00 (0/18) | 0.10 (3/30) → 0.10 (3/30) | none → none (0 adjudicated, 3 pending) |

Notes on the table:

- `caught` is carried from the kept result in these rescores (no workspaces in the copies), so
  caught before = after by construction. It is not evidence that the catch check is unchanged.
- The before false-alarm rates are computed from the kept readings' per-case fields with the same
  denominators; the version-2 aggregate did not record the rates themselves. The rates do not move
  under the linkage change — they measure different things.
- Precision: evidence settles a row as true only, so while settled and pending rows coexist a
  ratio would always read 1.00. The reading instead reports `null` precision with bounds: lower =
  settled-true over all rows except out-of-scope, upper = (settled-true + pending) over the same.
  With no settled rows the ratio behaves as before (native6); with nothing pending it covers all
  rows.

## The A/A pair

`core91` against `core91b`, same arm and corpus. After the fix: found 869 vs 866 (Δ3 defect-runs),
caught 911 vs 903 (Δ8), pending 186 vs 184, settled 1003 vs 989 rows, unmatched 72 vs 68, inventions
7 vs 3. Before the fix found was 18 vs 22 (Δ4). The new `found` figure moves by a few defect-runs
between identical-arm readings; the pair shows run-to-run variation, not bias.

## native6 is not comparable

622 of 672 native runs left no plan at all, and no valid planned run recorded a findings table row
— the only rows in the reading are 3 inventions on controls. No kept native run produced a
findings table, so its `found` of 0/961 is an absence of measurement, not a measurement of
absence, and is not comparable with the skill arm's `found`.

## What remains caught but not found

`core91`: 42 of 911 caught defect-runs (approximation — a script re-implementing the matcher, not
the Go code):

- no finding row at all: 0
- rows exist but none names the defect outside the pinning-test cell: 18 — e.g. `f37-shared-quota`
  run 1, D1 (`admission.go:14`): the run's rows describe the store.go symptom and never cite
  `admission.go` or hit D1's keywords outside the pin cell.
- a row names the defect but its pinning cell names no test that caught it: 24 — e.g.
  `w06-webhook-relay` run 2, D2 (`unlinked:line`). One inspected example, `f10-batch-labels` run 1,
  D2, actually fails for a different reason: the row's own citation (`batch.go:24-32`) supplies the
  other defect's keyword "batch", so the row credits to D1 by keyword and D2's line match is
  dropped — a pre-existing crediting rule, not the linkage change.

`base`: 2 of 21 caught defect-runs — one pinning-cell case (`w06-webhook-relay` run 2, D2) and one
where the script's matcher disagrees with the scorer (`p04-org-bulk-settings` run 2, D1), an
approximation artifact.

## What these numbers do not prove

- `caught` was carried from the kept result, not recomputed; with workspaces kept, catch and found
  could be re-derived and differ.
- Settled-as-true is the linkage mechanism's verdict, not a human or model judgement; the upper
  precision bound is 1.00 by construction while pending rows remain.
- The caught-but-not-found split is a script approximation of the matcher; the `f10` example shows
  where it diverges from the scorer.
- The A/A pair shows variation of a few defect-runs; it does not prove the new `found` is unbiased.
- `base` has no control runs, so its invention rate is unavailable, not zero.
