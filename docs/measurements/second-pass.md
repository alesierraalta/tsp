# Second pass over unchanged code: benchmark and product readings (#761)

Answer: the second pass finds more defects, but only where a change hides several. With one defect
it changes nothing measurable and still costs about 40% more. On changes inside a large project, it
caught 50 of 72 defects against 30 with one pass, at 1.8 times the cost (reading 4). By default it
now turns on automatically only for large changes (at least 300 changed production lines across at
least 2 production files with unnamed files left); `tsp feature enable second-pass` forces it on
every change, and `tsp feature disable second-pass` turns it off even on large changes.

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

## Reading 3: naming the files without a finding (#917)

Measured 2026-12-26 and 2026-12-27 with `openai-codex/gpt-6-luna` on tsp 1.2.0. The rules were written before the runs.

In large code the agent opens 6 to 19 files, pins one or two defects and stops. On 57 tuning cases, 2 runs each, 1.2.0
caught 88% of the planted defects under 150 source lines, 64% from 150 to 1500 and 36% above.

"Real" adds the planted defects caught and the distinct real ones the case keys do not list. "Unfounded" tests stay red on
the fixed code and ask for something no document promises, or are wrong. A blind judge read each red test three times.

| 8 large tuning cases, 3 runs | Real | Unfounded | Cost |
| --- | --- | --- | --- |
| Off | 53 | 2 | x1 |
| Second pass that names the files and asks for the broken sentence | 73 | 5 | x2.5 |

Not in the table, each against its own pairs: the old message added 8 unfounded tests against 2 and few defects; naming the
files without asking for the sentence left 29; naming 12 files instead of 40 lost most of the gain.

| 18 other large cases, 2 runs (32 pairs with defects) | Real | Unfounded | Cost |
| --- | --- | --- | --- |
| Off | 50 | 4 | x1 |
| Same second pass | 58 | 15 | x2.1 |

The second table is the one that counts, and it did not pass its rule: p = 0.057 where the rule asked for less than 0.05,
and 0.34 more unfounded tests per run where it allowed 0.3. The four runs on defect-free cases reported nothing. Most of
the unfounded tests ask for sensible checks that no document promises, such as refusing an incomplete header.

It ships inside this optional feature by the maintainer's decision, not as a proven gain. The runs tested whole projects;
naming only the files of a branch's change was added for real use and has not been measured.

## Reading 4: changes inside a large project (#929)

Measured with the tsp v1.3.0 binary and `gpt-6-luna`, on 12 cases, 2 runs per arm, with the explicit prompt. The project
before the change was on `main` and the change on a branch. The second pass named only the files the branch changed. The
rule was written before the data.

| 12 changes, 2 runs (72 defect-runs) | Direct request, no TSP | TSP, one pass | TSP, second pass |
| --- | --- | --- | --- |
| Defects caught | 21 | 30 | 50 |
| Caught, 6 cases kept as an exam (of 36) | 12 | 15 | 25 |
| Caught, other 6 cases (of 36) | 9 | 15 | 25 |
| Tests red on the correct code | 14 | 5 | 8 |
| Judged bad, three blind passes | - | 2 / 3 / 3 | 5 / 5 / 4 |
| Cost per arm (USD) | 0.074 | 0.267 | 0.484 |

The exam cases are z02, z03, z05, z07, z10 and z12. Paired by case and run, the second pass was better than one pass 17
times and worse once (p < 0.001). One pass was better than the direct request 9 times and worse twice (p = 0.065).

The rule was to recommend the second pass for large changes only if p < 0.05, bad tests per run grew by at most 0.3 and
cost by at most x2.5. Every condition holds: the cost is x1.8.

Limits: one model, 2 runs, cases written by one model, and every change adds 480 to 700 lines.

## Decision

When `second-pass` is unset (the default), the loop enables it automatically only for large changes
(at least 300 changed production lines across at least 2 production files while unnamed changed files
remain), avoiding the +40% cost on small changes where reading 2 found no gain. Run
`tsp feature enable second-pass` to always run it, or `tsp feature disable second-pass` to turn it
off even on large changes.
