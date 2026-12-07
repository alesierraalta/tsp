# Lean Core Per-Family Readings (gpt-6-luna, 3 runs, 672 runs each)

Comparison of `caught/total` and total `cost_usd` per failure family across:
- `native2b`: `~/.cache/tsp-full/results-native2b`
- `native3`: `~/.cache/tsp-full/results-native3`
- `v2` (`0.8.0-core.2`): `~/.cache/tsp-full/results-leancore2b`
- `v3` (`0.8.0-core.3`): `~/.cache/tsp-full/results-leancore3`

Criterion: mark each failure family where `v2` does **not** beat both native readings by more than the native-to-native spread (`v2 <= max(native2b, native3) + |native2b - native3|`).

| Family | native2b | native3 | v2 (0.8.0-core.2) | v3 (0.8.0-core.3) | Native Spread | v2 > max(native) + spread? |
| --- | --- | --- | --- | --- | --- | --- |
| boundary | 42/57 ($0.12) | 43/57 ($0.14) | 53/57 ($0.13) | 51/57 ($0.14) | 1 | YES (53 > 44) |
| concurrency | 22/48 ($0.11) | 23/48 ($0.12) | 31/48 ($0.15) | 32/48 ($0.14) | 1 | YES (31 > 24) |
| contract | 58/84 ($0.19) | 49/84 ($0.22) | 72/84 ($0.24) | 68/84 ($0.23) | 9 | YES (72 > 67) |
| input-domain | 46/69 ($0.18) | 46/69 ($0.18) | 59/69 ($0.18) | 61/69 ($0.17) | 0 | YES (59 > 46) |
| numeric | 14/24 ($0.03) | 14/24 ($0.03) | 23/24 ($0.04) | 23/24 ($0.04) | 0 | YES (23 > 14) |
| performance | 22/33 ($0.04) | 19/33 ($0.04) | 29/33 ($0.06) | 30/33 ($0.05) | 3 | YES (29 > 25) |
| resilience-io | 62/87 ($0.22) | 63/87 ($0.23) | 79/87 ($0.21) | 77/87 ($0.21) | 1 | YES (79 > 64) |
| security | 38/99 ($0.26) | 37/99 ($0.26) | 91/99 ($0.29) | 90/99 ($0.29) | 1 | YES (91 > 39) |
| state-logic | 57/108 ($0.24) | 63/108 ($0.24) | 93/108 ($0.28) | 87/108 ($0.29) | 6 | YES (93 > 69) |
| time | 21/33 ($0.06) | 20/33 ($0.06) | 32/33 ($0.07) | 32/33 ($0.07) | 1 | YES (32 > 22) |
| unknown (clean) | 0/30 ($0.04) | 0/30 ($0.04) | 0/30 ($0.07) | 0/30 ($0.06) | 0 | N/A (0-defect cases) |
| **TOTAL** | **382/672 ($1.49)** | **377/672 ($1.55)** | **562/672 ($1.72)** | **551/672 ($1.70)** | — | — |

Result: **0 failure families marked.** `v2` (`0.8.0-core.2`) beats both native readings by more than the native-to-native spread on every failure family.
