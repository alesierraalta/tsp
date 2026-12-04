# Probing for tsp: `tsp version`, not `command -v` under `timeout`

Real-project runs (pi, `openai-codex/gpt-6-luna`) on VeneCode-v2 `019fd26` and fintec `5fd20224` showed agents running
`timeout 20 command -v tsp`. `timeout` cannot execute a shell builtin, so the probe failed with
`timeout: failed to execute process` and the agent reported "tsp is not installed" and tested without it.

SKILL.md now says to confirm tsp with `tsp version`.

## Readings

Earlier tables on this page (a 2 → 4 gain, then "no measurable effect") are withdrawn. Every arm's copied pi config
kept `settings.json` pointing at the same original skill directory, so each arm read the same SKILL.md and the
differences were noise.

Valid reading on 0.9.7: pi, `openai-codex/gpt-6-luna`, VeneCode-v2 `019fd26` and fintec `5fd20224`, 3 runs per
repository per arm, the four arms concurrent. Each run's transcript was checked for the SKILL.md path it read, and
6 of 6 runs in every arm read their own arm's skill.

| Skill text | Runs that executed a tsp command | Runs that said tsp is missing | Cost | Seconds |
|---|---|---|---|---|
| Original, no line | 1 of 6 | 2 | $0.033 | 286 |
| **The line above (shipped in 0.9.7)** | **6 of 6** | 0 | $0.037 | 319 |
| Line plus a workflow step 0 "Run `tsp version` first" | 6 of 6 | 0 | $0.041 | 350 |
| Installed version stated as a fact, instead of the line | 6 of 6 | 0 | $0.048 | 438 |

The shipped line takes tsp use from 1 of 6 to 6 of 6 for about 12% more cost and time. The two alternatives reach
the same use and cost more, so they are not adopted.

Lesson for future readings: when an arm copies a pi config, rewrite `settings.json` → `skills` to the arm's own
directory, and check in each transcript which SKILL.md was read before reading any result.
