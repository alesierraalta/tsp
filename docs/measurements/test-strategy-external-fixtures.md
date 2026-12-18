# Bench reading: test-strategy skill text changes (#705/#711) — bounded regression check

Status: reading
Date: 2026-12-18
Change: skill text changes for #705/#711 (test-strategy disposable local fixtures + startup-time/disk measurement rule), skill version 0.8.7 unchanged. Before build: commit `a8e14aa5fec4ae21a4e4d7488428ef4bad186618`; after build: origin/main `9a9d8e87` (after #705..#714). #706 (Pi closing-report prompt) and #713 (docker-test-containers tmpfs recipe fix) were merged in the same span but are not exercised by this bench instrument: `--agent-config bench` embeds only test-strategy.

## Question

Did the #705/#711 skill text changes measurably regress bench defect recall on the three cases the bench instrument can see? This was a procedure/cleanup rule, not a defect-detection optimization, so the bounded question is regression, not improvement. No threshold was pre-declared before this follow-up reading — the change's declared metric/threshold belonged to the procedure change, not to bench recall — so the outcome is reported as no measurable regression, not as a pass against an invented threshold.

## Instrument

| field | value |
| --- | --- |
| command | `bench run --cases 'bench/cases/c01*,bench/cases/f01*,bench/cases/h01*' --runs 2 --runner pi --model openai-codex/gpt-6-luna --agent-config bench --concurrency 3 --max-cost-usd 10` (identical on both sides) |
| commit / version | before `a8e14aa5fec4ae21a4e4d7488428ef4bad186618`, after `9a9d8e87` (origin/main); skill version 0.8.7 both sides |
| runs per configuration | 2 |
| cases | 3: c01-clean-allocate, f01-renewal-calendar, h01-cobra-completion-mutates-args-3f1bb27cc28a; 6 case-runs per side, 0 failed, 0 invalid |
| environment | linux/amd64 |
| bench only: corpus digest, model, runner, agent-config | corpus digest `sha256:37eba5f894020047` both sides; model `openai-codex/gpt-6-luna`; runner `pi`; agent-config `bench` |

Instrument failure before this reading: a run with `claude-haiku-5-5` failed all 6 runs per side (`Model access is disabled for claude-haiku-5-5 in this workspace`), cost $0. That is not a result and no reading is taken from it.

## Result

`bench compare`, before -> after:

| measure | before | after |
| --- | --- | --- |
| caught defect-runs | 5/6 | 6/6 |
| caught unique defects | 3/3 | 3/3 |
| reported defect-runs | 0/6 | 0/6 |
| pinned (defect-runs) | 0 | 0 |
| false positives | 0 | 0 |
| turns | 62 | 59 |
| cost (USD) | $0.011 | $0.011 |
| precision | none (0 adjudicated, 5 pending) | none (0 adjudicated, 6 pending) |
| light runs / micro runs | 0 / 0 | 0 / 0 |

Per case, both sides identical unless noted: c01-clean-allocate reported clean both sides (planted no defect); f01-renewal-calendar reported 0/2, caught 2/2; h01-cobra-completion-mutates-args-3f1bb27cc28a reported 0/1, caught 1/1.

`bench compare` verdict line: the caught difference 5/6 vs 6/6 is within noise (95% case-clustered bootstrap interval: +0.000 to +0.500 over 2 cases).

## Verdict

No measurable regression. The single delta — one more caught defect-run (h01 run #2, 5/6 -> 6/6) — sits inside the noise band the delta had to clear (95% case-clustered bootstrap interval +0.000 to +0.500 over 2 cases), and unique-defect recall, reported, pinned, false positives, turns and cost are unchanged or equal within the same band. Because no bench-recall threshold was declared before this reading, this is not claimed as a pass against a threshold; it is a bounded regression check that found no regression. No improvement is claimed: the change was a procedure/cleanup rule, not a defect-detection optimization.

## What this does not prove

- Only 3 of 219 bench cases, 2 runs per side, one model (`openai-codex/gpt-6-luna`), one runner (`pi`), one environment (linux/amd64).
- It does not exercise external-dependency fixtures, Docker cleanup/startup measurement, the docker-test-containers recipe (#713), or the Pi closing message (#706) — `--agent-config bench` embeds only test-strategy, and the other merged changes are outside this instrument.
- Reported and pinned stayed 0 on both sides, so this reading says nothing about reporting or pinning behavior.
- The +1 caught defect-run (h01 run #2) is inside noise, not a signal.
- No wall-clock speed measurement from bench beyond turns.
- The separate measured fixture run numbers (volumes 12 -> 13 defect, fixed 12 -> 12, startup 1.313 s) are not part of this bench reading.

Risk: a future claim that #705/#711 "improved" detection would overread this reading; the evidence supports only "no measurable regression on 3 cases," and the #706/#713 changes remain unexercised by this instrument.
