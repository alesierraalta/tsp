# Lean Core (`test-strategy` 0.8.0) Benchmark Measurements

All readings use `openai-codex/gpt-6-luna` via `--runner pi`, 3 runs per case, concurrency 3, 672 case-runs per arm.
Results are stored under `~/.cache/tsp-full/results-<arm>` with logs at `~/.cache/tsp-full/full-<arm>.log`.

## Summary Comparison

| Arm | Model | Runs | Caught (defect-runs) | Unique defects | Cost (USD) | Cost / caught defect | Inconclusive | False positives |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `native` | `openai-codex/gpt-6-luna` | 672 | 453/959 | 196/320 | $1.460 | $0.00322 | 189 | 0 |
| `native2b` | `openai-codex/gpt-6-luna` | 672 | 502/959 | 209/320 | $1.493 | $0.00297 | 167 | 0 |
| `native3` | `openai-codex/gpt-6-luna` | 672 | 491/959 | 214/320 | $1.552 | $0.00316 | 178 | 0 |
| `native4` | `openai-codex/gpt-6-luna` | 672 | 497/957 | 205/319 | $1.544 | $0.00311 | 179 | 0 |
| `current` (0.7.x) | `openai-codex/gpt-6-luna` | 672 | 645/959 | 272/320 | $3.271 | $0.00507 | 81 | 0 |
| `leancore2b` (0.8.0-core.2) | `openai-codex/gpt-6-luna` | 672 | 799/958 | 294/320 | $1.718 | $0.00215 | 8 | 0 |
| `leancore2c` (0.8.0-core.2 repeat) | `openai-codex/gpt-6-luna` | 672 | 783/960 | 292/320 | $1.910 | $0.00244 | 12 | 0 |

Total cost of lean-core v2 is still about **1.1–1.2x native** ($1.718–$1.910 vs $1.460–$1.552), while **cost per caught defect is lower** ($0.00215–$0.00244 vs $0.00297–$0.00322) and total catches are ~1.6x native (783–799 vs 453–502) and well above published 0.7.x (645/959 at $3.271). Why the total is higher, and the decision to judge by cost per catch: [cost-vs-native.md](cost-vs-native.md). The `tsp redcheck --falsify` procedure left the default path in the measured skill and now lives in `references/plan-and-audit.md`.

## Per-Family Readings (`native2b`, `native3` vs `leancore2b`)

From `git show 1b2c6bd6:docs/measurements/lean-core-families.md` (case-level `caught/total` and `cost_usd` per failure family):

| Family | `native2b` | `native3` | `leancore2b` (`0.8.0-core.2`) | Native Spread | `v2 > max(native) + spread`? |
| --- | --- | --- | --- | --- | --- |
| boundary | 42/57 ($0.12) | 43/57 ($0.14) | 53/57 ($0.13) | 1 | YES (53 > 44) |
| concurrency | 22/48 ($0.11) | 23/48 ($0.12) | 31/48 ($0.15) | 1 | YES (31 > 24) |
| contract | 58/84 ($0.19) | 49/84 ($0.22) | 72/84 ($0.24) | 9 | YES (72 > 67) |
| input-domain | 46/69 ($0.18) | 46/69 ($0.18) | 59/69 ($0.18) | 0 | YES (59 > 46) |
| numeric | 14/24 ($0.03) | 14/24 ($0.03) | 23/24 ($0.04) | 0 | YES (23 > 14) |
| performance | 22/33 ($0.04) | 19/33 ($0.04) | 29/33 ($0.06) | 3 | YES (29 > 25) |
| resilience-io | 62/87 ($0.22) | 63/87 ($0.23) | 79/87 ($0.21) | 1 | YES (79 > 64) |
| security | 38/99 ($0.26) | 37/99 ($0.26) | 91/99 ($0.29) | 1 | YES (91 > 39) |
| state-logic | 57/108 ($0.24) | 63/108 ($0.24) | 93/108 ($0.28) | 6 | YES (93 > 69) |
| time | 21/33 ($0.06) | 20/33 ($0.06) | 32/33 ($0.07) | 1 | YES (32 > 22) |
| unknown (clean) | 0/30 ($0.04) | 0/30 ($0.04) | 0/30 ($0.07) | 0 | N/A (0-defect cases) |
| **TOTAL** | **382/672 ($1.49)** | **377/672 ($1.55)** | **562/672 ($1.72)** | — | — |

## Reproduction Commands

```bash
# Native baseline
TMPDIR=/tmp/tsp-full-native timeout 8h tsp bench run --runner pi --model openai-codex/gpt-6-luna --agent-config none --runs 3 --concurrency 3 --out "$HOME/.cache/tsp-full/results-native"

# Lean-core v2 (0.8.0)
TMPDIR=/tmp/tsp-full-leancore2b timeout 8h tsp bench run --runner pi --model openai-codex/gpt-6-luna --agent-config bench --runs 3 --concurrency 3 --out "$HOME/.cache/tsp-full/results-leancore2b"
```
