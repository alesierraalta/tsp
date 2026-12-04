# Probing for tsp: `tsp version`, not `command -v` under `timeout`

Real-project runs (pi, `openai-codex/gpt-6-luna`) on VeneCode-v2 `019fd26` and fintec `5fd20224` showed agents running
`timeout 20 command -v tsp`. `timeout` cannot execute a shell builtin, so the probe failed with
`timeout: failed to execute process` and the agent reported "tsp is not installed" and tested without it.

SKILL.md now says to confirm tsp with `tsp version`. A/B, 3 runs per repository per arm, both arms concurrent:

| Arm | Runs | Runs that executed a tsp command | Cost | Seconds |
|---|---|---|---|---|
| Without the line | 6 | 2 | $0.027 | 373 |
| With the line | 6 | 4 | $0.026 | 358 |

Small sample; kept because it raises tsp use at equal cost and removes a probe that cannot work.

## Re-measurement with 0.9.7: the line does not change the habit

The first reading (2 → 4 runs that used tsp) was noise. With 0.9.7 installed, same repositories and commits, 3 runs per
repository per arm, both arms concurrent:

| Arm | Runs | Runs that executed a tsp command | Runs that ran `tsp version` | Cost | Seconds |
|---|---|---|---|---|---|
| The line above (0.9.7) | 6 | 3 | 0 | $0.041 | 354 |
| Plus a workflow step 0: "Run `tsp version` as your first command" | 6 | 3 | 0 | $0.041 | 412 |

Every agent read SKILL.md as its first action and still probed with `timeout 20 command -v tsp`; no run in either arm
ran `tsp version`. The step-0 variant was rejected. The line stays because it is correct and costs nothing, but it is
not credited with any effect. The probe habit belongs to the model, so the fix has to come from outside the skill text.
