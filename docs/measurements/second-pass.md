# Second pass over unchanged code: benchmark and product readings (#761)

Answer: the second pass finds more defects, but only where a change hides several. With one defect
it changes nothing measurable and still costs about 40% more. It stays off by default. Enable it
(`tsp feature enable second-pass`) for large or risky changes.

## Setup

Both readings used model `gpt-6-luna`, one run per case and arm, paired by case, on the non-LLM
corpus.

- **Reading 1 (benchmark)**: one round against two rounds (`tsp bench run --rounds 2`), 224 paired
  cases (214 with defects, 10 controls).
- **Reading 2 (product path)**: Pi extension with the findings loop on, `second-pass` off against
  on, 223 valid paired cases (213 with defects, 10 controls).

## Reading 1: benchmark (one round vs two)

| measure | 1 round | 2 rounds |
|---|---|---|
| caught (defect-runs) | 219 / 321 | 263 / 321 |
| cost (USD) | $0.561 | $1.044 |
| agent minutes | 184 | 360 |
| turns | 2217 | 4119 |
| tests red on the fixed code | 51 | 71 |
| control false positives | 0 | 0 |

Per defect case (214): two rounds were better on 47, worse on 10, equal on 157 (sign-flip
p < 0.001). Inside the two-round arm, 229 defects were caught after round 1 and 263 after round 2
(+34 gained, 0 lost, 33 cases improved).

## Reading 2: product path (feature off vs on)

| measure | off | on |
|---|---|---|
| caught (defect-runs) | 233 / 319 | 260 / 319 |
| cost (USD) | $1.064 | $1.570 |
| agent minutes | 450 | 626 |
| turns | 4608 | 6127 |
| tests red on the fixed code | 37 | 58 |
| control false positives | 0 | 0 |

Per defect case (213): `on` was better on 35, worse on 15, equal on 163 (sign-flip p = 0.0040). In
the `on` arm, 232 defects were caught before the second pass and 28 after (27 in round 2 and 1 in
round 3 or later), so both arms were equal before the pass ran (232 and 233).

## Split by defect count and origin

Reading 1 (1 round -> 2 rounds):

| slice | cases | 1 round | 2 rounds |
|---|---:|---:|---:|
| one defect per case | 107 | 75 / 107 | 79 / 107 |
| several defects per case | 107 | 144 / 214 | 184 / 214 |
| real upstream bugs (families h, o, r; one defect each) | 79 | 51 / 79 | 54 / 79 |

Reading 2 (`off` -> `on`):

| slice | cases | off | on | cost (off -> on) |
|---|---:|---:|---:|---:|
| one defect per case | 107 | 79 / 107 | 79 / 107 | $0.702 -> $0.984 |
| several defects per case | 106 | 154 / 212 | 181 / 212 | $0.342 -> $0.545 |
| real upstream bugs (families h, o, r; one defect each) | 79 | 53 / 79 | 54 / 79 | $0.616 -> $0.867 |

*(Slice costs cover defect cases only and exclude the 10 controls.)*

## Limits

- One run per case, so single cases vary a lot: in reading 2, 19 of the 35 better cases and 12 of
  the 15 worse cases differ only because of the first pass.
- No comparison with other ways of spending the same money (for example, more turns or a second
  independent run).
- A case scores only its labelled defects, so extra real defects found in the upstream cases would
  not show.
- The additional red-on-fixed tests passed in the agent's own workspace and were not adjudicated.
- Two controls in the `on` arm have findings awaiting adjudication (0 in `off`).
- One model only (`gpt-6-luna`).
- Two pairs were excluded in reading 2: one timeout and one fixture with a red suite, both in the
  `off` arm.
- The binaries were built before four defects of the feature were fixed (#752). No run was found
  where one of them applied, but findings registries were not stored, so this cannot be fully
  excluded.

## Decision

Keep `second-pass` off by default. Turn it on with `tsp feature enable second-pass` for large or
risky changes where more than one defect is likely to hide.
