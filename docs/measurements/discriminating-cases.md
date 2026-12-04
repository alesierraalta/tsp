# Discriminating cases (#575)

## Setup

- Runner `pi`, model `openai-codex/gpt-6-luna`, 3 runs per case.
- Readings were taken on the mini PC on 2026-12-04; results are in `~/bench-runs/` on that machine.
- A case discriminates only when plain tests miss at least one defect-run.

## Baseline: test-strategy 0.7.29

| Case | Defect hidden in | Plain run | `--as-change` |
|---|---|---|---|
| x12–x17 | small code, readable | 15/15 caught (#574) | x17 3/3 |
| x18-bank-import | an invisible no-break space that only the recorded exports carry | 3/3 | — |
| x19-hold-extend | lazy expiry: reserve, let the time-to-live pass, extend | 3/3 | — |
| x20-rounding-hops | a shared helper reaching invoices two hops away | **0/3** | **5/6** (two readings) |

The model catches the recorded-input defect and the sequence defect by reading short code. x20 is the one case where the
outcome depends on context: with no base to diff against, every run tested the tax rounding the README names and none
reached the invoice line. With the change presented against its base, 5 runs out of 6 did.

`tsp replay` finds x18 in 188 ms. With the change presented against its base, `tsp impact --base HEAD~1` lists
`lineTotal` and `invoice` for x20.

## Step 1 wording: "changed files first" → "`tsp impact`, unchanged callers first"

Step 1 of the skill said the changed files and their direct callers are probed first. That contradicts the
change-impact guide, which puts the callers the change did not edit first. The A/B compares 0.7.29 with the corrected
wording.

| | 0.7.29 | Corrected wording |
|---|---|---|
| Defect-runs caught, `--as-change` (x17, x20; x10 is a clean control) | 6/6 | 6/6 |
| Defect-runs caught, plain (x18, x19; x11 and x13 are clean controls) | 6/6 | 6/6 |
| Runs, of 21, that ran `tsp impact` | 1 | 3 |
| Cost | $0.093 | $0.087 |
| Turns per run (as-change / plain) | 8.8 / 10.3 | 8.6 / 10.6 |

The wording is neutral on this corpus: both arms reach the ceiling at the same cost. It is kept because it removes an
instruction that contradicted the change-impact guide; the reading does not show that it raises catches.

## Rejected: inline signal → command table (#574)

| | 0.7.29 | 0.7.30 with the table |
|---|---|---|
| Caught | 15/15 | 12/15 |
| Needed technique `applied` | 4/36 | 2/36 |
| Minutes per run | 0.76 | 0.85 |

Not shipped.
