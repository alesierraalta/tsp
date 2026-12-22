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
- Counts of pinned-linked defects and the caught-but-not-found split below are read from the
  rescored aggregate's own fields (`matched_by`, `finding_rows`, `catch.caught`) — exact, not an
  approximation. The after-column was re-run on 2026-12-22 after the pinning-cell matcher fix (a
  cell listing several tests now links each listed test): `core91` found 869 → 881, `core91b`
  866 → 875; `base` and `native6` are unchanged.

## The cause, with counts

The old rule linked a finding row to a defect only through the Evidence ledger rows the row
cites. Recent skills pin findings with a test in a pinning-test cell instead of citing ledger
rows, and where the plan ships no ledger every citation is dangling: the row is recorded
`unlinked:<kind>` and does not count as found, whatever it names.

Rescored with the current scorer:

- `core91`: 1015 finding rows name a defect outside the pinning-test cell and name in that cell a
  test the catch check recorded as catching that defect; they settle to 881 of 963 defect-runs
  (all 881 link as `pinned`). Before the fix the same rows were pending and `found` was 18.
- `core91b`: 1001 rows settle; 875 of 963 defect-runs are found, 873 of them through the pinned
  rule and 2 through the pre-existing ledger linkage. Before: `found` 22.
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
| core91 (672 runs) | 18/963 → 881/963 | 911/963 → 911/963 | 1189 → 174 | 1015 rows | 0.11 (72/642) → 0.11 (72/642) | 0.23 (7/30) → 0.23 (7/30) | none → unavailable [0.85, 1.00] |
| core91b (672 runs) | 22/963 → 875/963 | 903/963 → 903/963 | 1173 → 172 | 1001 rows | 0.11 (68/642) → 0.11 (68/642) | 0.10 (3/30) → 0.10 (3/30) | none → unavailable [0.85, 1.00] |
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

`core91` against `core91b`, same arm and corpus. After the fix: found 881 vs 875 (Δ6 defect-runs),
caught 911 vs 903 (Δ8), pending 174 vs 172, settled 1015 vs 1001 rows, unmatched 72 vs 68, inventions
7 vs 3. Before the fix found was 18 vs 22 (Δ4). The new `found` figure moves by a few defect-runs
between identical-arm readings; the pair shows run-to-run variation, not bias.

## native6 is not comparable

622 of 672 native runs left no plan at all, and no valid planned run recorded a findings table row
— the only rows in the reading are 3 inventions on controls. No kept native run produced a
findings table, so its `found` of 0/961 is an absence of measurement, not a measurement of
absence, and is not comparable with the skill arm's `found`.

## What remains caught but not found

`core91`: 30 of 911 caught defect-runs, read exactly from the rescored aggregate's own fields:

- no finding row at all: 4
- rows exist but no row names the defect: 21
- a row names the defect but linked no evidence (`unlinked:*`): 5

(An earlier reading of this split — 42 of 911 with a 0/18/24 breakdown from a script re-implementing
the matcher — is superseded: the pinning-cell matcher fix links 12 more defect-runs, and the split is
now read from the scorer's own output.)

`base`: 2 of 21 caught defect-runs — no finding row at all: 0; no row names the defect: 1; a row
names it but linked no evidence: 1.

## What these numbers do not prove

- `caught` was carried from the kept result, not recomputed; with workspaces kept, catch and found
  could be re-derived and differ.
- Settled-as-true is the linkage mechanism's verdict, not a human or model judgement; the upper
  precision bound is 1.00 by construction while pending rows remain.
- The caught-but-not-found split is read from the rescored aggregate's own fields; the earlier
  script approximation of the matcher is superseded (see the section above).
- The A/A pair shows variation of a few defect-runs; it does not prove the new `found` is unbiased.
- `base` has no control runs, so its invention rate is unavailable, not zero.
