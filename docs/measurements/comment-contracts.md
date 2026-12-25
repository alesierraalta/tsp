# Contracts stated only in doc comments (#842)

Measured 2026-12-24 with `claude-bridge/claude-haiku-5-5`. The acceptance rule was written before the confirmation runs.

## Question

The skill accepted only a promise written in a README, spec, docs or issue. In a project without them the agent could see a defect, describe it, and end with "zero defects" because a code comment was not a promise. Does accepting the doc comment of an exported function or type fix that without inventing findings?

## Reading

Both arms ran the same binary except for one sentence of `SKILL.md` step 2, with the same explicit prompt and alternating order. The instructions were those of skill 0.8.11; 0.8.12 changed only version numbers.

| Cases | Runs per arm | Measure | Before | After |
| --- | --- | --- | --- | --- |
| `d01`-`d07`, contract only in doc comments | 56 | runs that pinned no defect | 8 | 0 (Fisher, two-sided, p = 0.006) |
| same | 56 | defects caught | 73 of 88 | 88 of 88 |
| `d08`-`d10`, controls | 24 | false findings, broken tests | 0, 0 | 0, 0 |
| 40 documented cases | 80 | defects caught | 157 of 162 | 157 of 162 |
| same | 80 | false findings | 0 | 0 |
| same | 80 | tests still red on the fixed code | 38 | 37 |

Half of the `d*` runs used `--agent-config product` and half `bench` (the skill without the Pi extension): 4 empty runs each before, 0 each after. Median time: 28 s before and 34 s after on `d*`, 72 s and 76 s on the documented cases.

## Rule

Accept only with fewer empty runs at p < 0.05, no more false findings or broken tests on the controls, and on the documented cases at least 97% of the catches, no more false findings and at most 2 more broken tests. All met.

An earlier rule asked for a gain of 30 points and was not met: the starting rate was 85%, not the 25% a single toy project had suggested. That first reading (3 runs per case) is not counted above.

## What this does not prove

- One model. The cases are small and were written for this question, so 88 of 88 is not a rate to expect elsewhere.
- Nothing about stale comments: no case has a comment that contradicts correct code.
- Nothing about TSP against an agent without it.

Ten results from a launch that was interrupted after 40 seconds were excluded; they had counted as empty runs of the "before" arm.
