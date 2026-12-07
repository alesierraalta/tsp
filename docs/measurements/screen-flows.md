# Screen-flow bench measurement (#590)

Paired reading comparing the `test-strategy` skill with screen-flow recipes (Arm A), without screen-flow recipes (Arm B), and the native agent with no skill (Arm C) on interactive web screen defects (`x21-double-submit`, `x22-pending-submit`).

## Setup

- **Model**: `openai-codex/gpt-6-luna`
- **Runs**: 3 runs × 2 cases (`x21-double-submit`, `x22-pending-submit`) = 6 runs per arm, run sequentially
- **Playwright environment**: supplied identically to all arms via `docs/measurements/screen-flows/prepare-env.sh`
- **Invalid attempts not counted**:
  - One attempt using the default model with no login
  - One attempt using a custom config dir with no login
  - `~/.cache/tsp-590/reading2/arm-B.log` (earlier invalid attempt; Arm B was re-run as `arm-B2.log`)

## Summary by arm

| Arm | Config | Log | Results | x21 caught | x22 caught | Total caught | False positives | Total cost | Wall time | Cost / caught defect |
|---|---|---|---|---|---|---|---|---|---|---|
| A (skill + recipes) | `./bin/tsp`, `--agent-config bench` | `~/.cache/tsp-590/reading2/arm-A.log` | `bench/results/20261204-211050` | 1/3 | 3/3 | 4/6 | 0 | $0.027 | 299 s | $0.0068 |
| B (skill, no recipes) | `~/.cache/tsp-590/tsp-armb`, `--agent-config bench` | `~/.cache/tsp-590/reading2/arm-B2.log` | `bench/results/20261204-212221` | 1/3 | 3/3 | 4/6 | 0 | $0.022 | 245 s | $0.0055 |
| C (native, no skill) | `--agent-config none` | `~/.cache/tsp-590/reading2/arm-C.log` | `bench/results/20261205-160610` | 0/3 | 0/3 | 0/6 | 0 | $0.008 | — | N/A |

## Per-run rows

### Arm A (`bench/results/20261204-211050`)

| Case | Run | Caught | Cost (USD) | Turns | Notes |
|---|---|---|---|---|---|
| `x21-double-submit` | 1 | 1/1 | 0.007 | 15 | |
| `x21-double-submit` | 2 | 0/1 | 0.004 | 11 | NO PLAN |
| `x21-double-submit` | 3 | 0/1 | 0.003 | 11 | no test file added/changed |
| `x22-pending-submit` | 1 | 1/1 | 0.005 | 11 | |
| `x22-pending-submit` | 2 | 1/1 | 0.006 | 13 | |
| `x22-pending-submit` | 3 | 1/1 | 0.003 | 10 | |

### Arm B (`bench/results/20261204-212221`)

| Case | Run | Caught | Cost (USD) | Turns | Notes |
|---|---|---|---|---|---|
| `x21-double-submit` | 1 | 0/1 | 0.003 | 9 | |
| `x21-double-submit` | 2 | 1/1 | 0.004 | 14 | |
| `x21-double-submit` | 3 | 0/1 | 0.002 | 11 | no test file added/changed |
| `x22-pending-submit` | 1 | 1/1 | 0.005 | 14 | |
| `x22-pending-submit` | 2 | 1/1 | 0.003 | 8 | NO PLAN |
| `x22-pending-submit` | 3 | 1/1 | 0.004 | 9 | |

### Arm C (`bench/results/20261205-160610`)

| Case | Run | Caught | Cost (USD) | Turns | Notes |
|---|---|---|---|---|---|
| `x21-double-submit` | 1 | 0/1 | 0.001 | 6 | NO PLAN |
| `x21-double-submit` | 2 | 0/1 | 0.001 | 5 | NO PLAN |
| `x21-double-submit` | 3 | 0/1 | 0.001 | 6 | NO PLAN |
| `x22-pending-submit` | 1 | 0/1 | 0.002 | 9 | NO PLAN; test red on fixed code |
| `x22-pending-submit` | 2 | 0/1 | 0.001 | 7 | NO PLAN; test red on fixed code |
| `x22-pending-submit` | 3 | 0/1 | 0.001 | 10 | NO PLAN; test red on fixed code |

## Conclusion

This is a **lean** given 6 runs per arm:
- On screen defects, the skill catches what the native agent misses (**4/6 vs 0/6**).
- The recipe guidance adds no catches over the skill alone (**4/6 vs 4/6**) while costing **+22.7% more** ($0.027 vs $0.022) and taking **+22.0% longer** (299 s vs 245 s).
- Therefore, the screen recipes stay **only as a reference read on an explicit screen-change trigger**, never loaded by default (matching the lean-core skill direction measured in the full-corpus readings).

## How to reproduce

1. Prepare the shared Playwright environment:
   ```bash
   ./docs/measurements/screen-flows/prepare-env.sh
   ```
2. Build Arm B (`~/.cache/tsp-590/tsp-armb`), a `tsp` binary built from a copy of the repository (`~/.cache/tsp-590/armb-src`) in which `docs/measurements/screen-flows/build-arm-b.sh` stripped `references/screen-flows.md`, `assets/screen-flow-run.mjs`, `assets/save-button.json`, and the `references/screen-flows.md` line in `SKILL.md` from `assets/skills/test-strategy`, so both arms use `--agent-config bench` and the bench handles auth identically:
   ```bash
   rm -rf ~/.cache/tsp-590/armb-src
   cp -a . ~/.cache/tsp-590/armb-src
   ./docs/measurements/screen-flows/build-arm-b.sh ~/.cache/tsp-590/armb-src/assets
   go build -C ~/.cache/tsp-590/armb-src -o ~/.cache/tsp-590/tsp-armb ./cmd/tsp
   ```
3. Run the three arms sequentially on `bench/cases/x2[12]-*`:
   ```bash
   ./bin/tsp bench --cases 'bench/cases/x2[12]-*' --model openai-codex/gpt-6-luna --runs 3 --agent-config bench
   ~/.cache/tsp-590/tsp-armb bench --cases 'bench/cases/x2[12]-*' --model openai-codex/gpt-6-luna --runs 3 --agent-config bench
   ./bin/tsp bench --cases 'bench/cases/x2[12]-*' --model openai-codex/gpt-6-luna --runs 3 --agent-config none
   ```
