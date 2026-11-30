# Reading cadence

A verdict from another model, another binary and another corpus says nothing about today. This file is how
the harness keeps a series instead of a memory: when a reading is due, what the row records, and what the
row refuses to claim.

## When a reading is due

A new reading is made when any of these changes, because each one can move the number without anything
about the harness improving:

- the runner or its prompt;
- the matcher or the scoring rule;
- TSP's recording path (`plan check --report`, `pin --record`, admit);
- the model, or the provider behind the same model name;
- the corpus, its digest or its case set.

A reading is also due after a release that touches any of the above, and on a fixed calendar interval when
nothing changed, so a provider that quietly degrades behind a stable model name is visible. The row records
the calendar reading as well as the change-driven one.

## What the row records

| Field | Why it is there |
|---|---|
| Date | The only way to order two readings of the same instrument. |
| Binary commit | A verdict belongs to the build that produced it. |
| Model | A reading on one model does not transfer; the row names it. |
| Corpus and case set | The pair is only comparable inside one series. |
| Pinned rate per arm, with its interval | The measure the decision rule reads. |
| The paired difference with its interval | The number the rule acts on, never one arm alone. |
| Verdict the registered rule gives | `chain pins more`, `equivalent`, or the rule that fired. |
| What the reading refuses to claim | The limit that keeps the verdict honest. |

Cost and time per case-run are recorded when the arms actually spend money. A free model's zero is a fact
about the instrument, not about cost per pinned defect, and the row says which one it is.

## The ledger

One row per reading, appended and never rewritten. A reading that cannot be compared with the previous one
is recorded with the field that changed and starts a new series; it is never pooled, because a difference
between instruments is not a trend.

| Date | Study | Binary | Model | Corpus | Arm A | Arm B | Paired difference (95%) | Verdict | Refuses to claim |
|---|---|---|---|---|---|---|---|---|---|
| 2026-11-30 | review vs TSP vs chain (#510) | `2c14e1b6` | `opencode-go/hy4-flash-free` | `510-hy4-r1`: 24 cases, 72 paired slots | TSP alone pins 1.000 [1.000, 1.000] | chain pins 0.967 [0.893, 1.000] | −0.033 [−0.107, 0.000] | equivalent by the registered rule | a chain advantage: TSP alone is at the ceiling, so this corpus cannot show one |

The first row is the study's reading, reanalysed with the corrected pair accounting: 72 paired slots, 5
excluded by the contamination gate, 67 retained, 6 with nothing to pin. The study, its protocol and the
analyzer that produced this number are still on their own branches: `bench/review-tsp-chain/` arrives with
the pre-registered study, so a reader on `main` finds the numbers here and the machinery there. The row is
corrected, not replaced, when the study merges.

## What this does not do

It does not run the study, schedule anything, or gate delivery: it is the place a reading is written down
and the rule that says when one is owed. A verdict is evidence for a decision, never the decision.
