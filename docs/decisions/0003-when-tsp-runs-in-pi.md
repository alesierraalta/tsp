# 0003 — When TSP runs in Pi

Status: accepted (2026-12-10)
Task: #85

## Context

The Pi host extension (`assets/hosts/pi/tsp.ts`) already implements a verdict-driven run policy: at the end of a turn that changed non-test source, it runs `tsp check --json --paths <each path>` (adding `--since <turn start>` when a work unit was committed during the turn) and acts on the verdict (`none`, `ask`, or `required`). Until now, that policy lived in `assets/hosts/README.md` and the extension itself without a recorded decision, and three questions needed explicit answers:

1. Whether `required` gets its own toggle or `.no-testing-gate` is enough (**D1**).
2. Whether `tsp` enforces ordering with native RDD review or leaves it to Gentle (**D2**).
3. Whether the policy needs an explicit mode (`offer-only` / `auto`) (**D3**).

No new consent surface: nothing here changes native RDD review consent.

## Policy table

| Verdict | What happens (UI session) | What happens (headless / no-UI) | Where |
| --- | --- | --- | --- |
| `none` | Silence; clears pending debt | Silence | `assets/hosts/pi/tsp.ts:1522`, `:1308` |
| `required` (`auto-run` on, default) | Notifies with the repository's reason and sends `"haz el TSP"` without asking | Returns one continuation carrying `"haz el TSP"` at `agent_before_settle` (once per turn) | `assets/hosts/pi/tsp.ts:1524-1537`, `:1308-1318` |
| `required` (`auto-run` off) | Warns that the automatic run is disabled and falls through to the `ask` prompt | Silence (nobody to ask) | `assets/hosts/pi/tsp.ts:1538-1549`, `:1311`, `:1337` |
| `ask` | Shows `"¿Quieres hacer TSP?"`; `"Sí"` sends `"haz el TSP"`, `"No"` is remembered for those paths | Silence | `assets/hosts/pi/tsp.ts:1540-1566`, `:1308`, `:1493` |

Guards applied before any offer or automatic run:

- `.no-testing-gate` (`optedOut`, `assets/hosts/pi/tsp.ts:984`) disables both the offer and the run (`:1280`, `:1303`, `:1333`).
- Delegated child sessions (`GENTLE_PI_AGENTS_CHILD=1`, `assets/hosts/pi/tsp.ts:989`) never offer or run (`:1280`, `:1303`, `:1333`).
- Aborted turns (`event.aborted`, `assets/hosts/pi/tsp.ts:1333`) and branches that already ran TSP (`ran`, `assets/hosts/pi/tsp.ts:1303`, `:1499`) do not ask or run again.

## Decision

- **D1 — `auto-run` feature toggle, on by default (already implemented).** `internal/feature/feature.go:47-54` declares `"auto-run"` with `Default: true`. `assets/hosts/pi/tsp.ts:434-458` (`AUTO_RUN_FEATURE` and `readFeatures`) reads it from `tsp status --json` and falls back to `autoRun: true` when the answer is unreadable. With `auto-run` off (`tsp feature disable auto-run`), a `required` verdict asks the same question `ask` asks and warns that the automatic run is disabled (`assets/hosts/pi/tsp.ts:1538-1549`), and a headless session stays silent (`assets/hosts/pi/tsp.ts:1311`, `:1337`). `.no-testing-gate` remains the per-repository opt-out.
- **D2 — Ordering with native RDD stays a Gentle-side rule.** The order — implementation, then TSP, then RDD review, and TSP never mutates a frozen candidate — belongs to the Gentle verifier contract stated in `assets/skills/test-strategy-verifier/SKILL.md:17-20`. `tsp` does not enforce it, because `tsp` cannot see review-authority state.
- **D3 — No mode.** No `offer-only` / `auto` mode is added. The verdict (`none` / `ask` / `required`) plus the single `auto-run` toggle is enough, because turning `auto-run` off already gives "offer only".

`tsp check` stays the shared done criterion: without a plan, changed source owes a new test that fails on `HEAD` (`tsp redcheck`) or an explicit waiver.

## Consequences

- Existing sessions keep their behavior without migration because `auto-run` defaults to `true` (`internal/feature/feature.go:53`).
- Humans who want the offer without automatic sends can run `tsp feature disable auto-run` without adding `.no-testing-gate` to repositories.
- `tsp` remains decoupled from Gentle's review-authority state; enforcing the implementation → TSP → RDD review order stays in `assets/skills/test-strategy-verifier/SKILL.md`.

## Alternatives rejected

- **Adding an `offer-only` / `auto` mode alongside `auto-run`:** redundant with `tsp feature disable auto-run` over the existing `none` / `ask` / `required` verdicts.
- **Enforcing RDD candidate-freeze ordering inside `tsp`:** requires `tsp` to inspect Gentle's review-authority state, which `tsp` cannot see and does not own.
