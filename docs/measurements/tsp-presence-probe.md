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
