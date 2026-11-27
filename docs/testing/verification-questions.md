# The questions a change has to answer

A map, not a plan. Every question below is one a reviewer or a test run has to be able to answer about a change,
whoever answers it. A question with no owner is the only kind of gap this document recognises: a weak answer in a
question that has an owner is a severity matter for that owner, and a question nobody asks is invisible no matter
how many lenses or skills are installed.

Owners were determined by reading the artifacts, not by reputation: the lenses and gates of the `pr-review` skill,
the surface router and failure families of the TSP `test-strategy` skill and its bench, and the native review
lifecycle. Each row names where it was found, so a reader can check the claim instead of trusting it.

## The four families

They are not interchangeable, and none of them substitutes for another: a decision instrument produces a verdict,
an evidence instrument produces a run, a permanence instrument produces a guard that fails on its own, and a meta
instrument decides whether the other three are still worth anything.

| Family | The question it asks | What it produces |
|---|---|---|
| Decision | Do I accept this? | verdict, accountability |
| Evidence | Can I prove it works? | tests, mutations, outputs |
| Permanence | What is left when I leave? | a guard that fails by itself |
| Meta | Is the thing that judges still working? | calibration, cost, drift |

## The fifteen questions

### Decision — do I accept this?

| # | Question | Who answers it today | State |
|---|---|---|---|
| 1 | What exactly was asked for? | `pr-review` §3h intent chain, the vault spec, linked issues | solid |
| 2 | Was that built, and only that? | §3h proportionality, sibling comparison, visible strings | solid |
| 3 | Does it break what already worked? | the suite, TSP pins, the blast radius of the changed symbols | partial: the blast radius is inferred, never enumerated |
| 4 | Is it safe? | appsec surface skill, security lens | solid |
| 5 | Does the data survive? | persistence and data-integrity surface skills | solid for durability |
| 6 | Is it maintainable? | `implementation-theater`, shared-asset and readability lenses | solid |

### Evidence — can I prove it works?

| # | Question | Who answers it today | State |
|---|---|---|---|
| 7 | What happens with hostile input, and in each failure class? | TSP's promise harvest, ten failure families in the bench | solid |
| 8 | Do the tests prove anything? | vacuous-test check, mutation controls, test-quality lens | the strongest in the set |
| 9 | **Is what the user sees still correct?** | `pr-review` stage 2, on deployed DEV, post-merge | **no owner in the engine** |
| 10 | What happens in the real world: load, kill -9, network down, disk full? | runtime, resilience, crash and messaging surface skills | partial: triggered by surface classification, never by consequence |
| 11 | Who else depends on this? | contract-compatibility skill, the other-side-of-the-contract lens | partial: consumers outside the repository are never enumerated |
| 12 | How is it reverted, and how would we know it failed? | stage 2 after merge, the resilience lens | weak, and late |

### Permanence — what is left when I leave?

| # | Question | Who answers it today | State |
|---|---|---|---|
| 13 | What is left behind? | TSP pins: a test that fails today and passes on the fix | solid, for code only |

### Meta — is the thing that judges still worth anything?

| # | Question | Who answers it today | State |
|---|---|---|---|
| 14 | Did the evidence really run, and does the same input give the same verdict? | `plan admit` can mint a digest of canonical output; `plan check` requires none of it; the review gate verifies the artifact's shape | **gap** |
| 15 | Is the harness still working? | one bench study, run once; no cadence, no trend | **gap** |

## The five gaps

### 9 — What the user sees

No failure family in the bench is visual, no surface in the skill's router is a screen, and the engine mentions no
browser. The review side is not idle: its frontend lane walks the claimed flow on deployed DEV with real
interaction, three viewport profiles, a frontend↔backend contract matrix, error-state injection and recorded flows,
and writes one small executable script per claim.

Those scripts land in `/tmp/pr-review-<pr>/frontend/claims/` and die with the review. **They are tests without a
home**: the lane proves the claim, then throws the proof away, and the next change to the same screen starts over.

What would close it: one bench case whose defect is visible, scored by the same matcher as every other case; a
screen surface in the router, so a UI change routes somewhere instead of nowhere; and the claim script treated as
the seed of a test that stays in the suite. The corpus then grows the way the code corpus did, one real defect at a
time.

### 14 — Did it run

The engine can prove execution: `tsp plan admit --execute --record` runs the declared command, writes a `sha256:`
digest of its canonical output, and refuses a row whose two observations disagree. `tsp plan check` requires none
of those columns, so a hand-written ledger passes. The review side says so itself: its gate verifies the report's
shape and head stamp, "not that the command really ran".

What would close it: `plan check` refusing a claim without an admitted digest, and the review accepting nothing
less. It is a contract change for anyone with an existing plan, so it needs its own issue and its own tests.

### 15 — Is the harness still working

One study exists. It measured what a review and TSP detect on 22 real defects, and it is already a month of
releases old. A verdict from another model, another binary and another corpus says nothing about today, and no
series exists to show drift.

What would close it: the pre-registered study re-run on a fixed cadence (a release that changes the runner, the
matcher, the recording path or the model), one row per reading, cost and recall kept together.

### 11 — Who else depends on this

The lens infers consumers by reading imports. A consumer that is not in the repository — another service, a mobile
client, someone's script — appears nowhere, and the change ships as if it were private.

What would close it: a consumer inventory per published contract, and a gate that refuses a contract change that
does not name its consumers.

### 12 — Revert and signal

Revert plans and failure signals are inspected after merge, on dev. For a data or contract change they are part of
the change, not an audit of it.

What would close it: for high-risk changes, the revert path and the signal that it went wrong, required before
merge and named in the report.

## Reading order

9 is the one that adds a dimension the engine does not have at all. 14 is the one that hardens every other answer,
because it decides whether an answer is evidence or a claim. 15 is the one that keeps the first two honest over
time. 11 and 12 are cheap rules with a real cost when missing, and neither needs new machinery.

## What this document does not do

It does not rank by severity of any particular defect, does not promise dates, and does not decide priorities: it
names who answers each question today so the next choice is made with the whole set in view instead of the loudest
gap.
