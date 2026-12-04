# Screen Flow Recipes (Optional)

Screen flow recipes capture user-facing behavior in PR Review's `flow-run.mjs` format so a real browser run can verify it against an already-running stack.

## When a change owes screen flows (S5, S6)

- **Optional (S6):** Nothing here is required for a project with no screens or no target environment.
- **Diff-gated (S5):** Only write recipes when the diff touches a screen, route, or component a user sees. A change that touches no screen writes no recipe.

## Target environments

TSP never starts the whole application locally. Recipes target an environment already running the real stack:
- **DEV**
- **A per-PR preview**
- **Only the frontend locally against the DEV backend**

## Deriving recipes from the request (S1, S2)

1. **One recipe per promised behavior (S1):** For each screen promise in the request, write one JSON recipe named after the promise at `docs/testing/flows/<promise>.json`.
2. **Format:** Use the exact step format that PR Review's `flow-run.mjs` executes:
   - Top-level keys: `id` (string), `claim_ids` (string array), `steps` (array of step objects).
   - Accepted step `type` values: `goto`, `click`, `fill`, `press`, `waitFor`, `hover`, `scroll`, `wait`, `screenshot`, `assert`.
   - Accepted `assert` `check` values: `textVisible`, `elementHidden`, `ariaPressed`.
   - See `assets/save-button.json` for a complete example.
3. **Mandatory variants for action promises (S2):** When the promise involves an action (e.g., saving, submitting, deleting), the recipe covers the cases that break in practice:
   - **Normal use:** happy-path completion and expected visible feedback.
   - **Repeated rapid clicks:** multiple clicks in quick succession (one request or one record, control disabled while pending).
   - **Double submit:** e.g., Enter + click or two submits before completion.
   - **Reload mid-flow:** navigating/reloading while the action is in flight or immediately after.
   - **Injected 4xx/5xx:** where the screen calls an API, the error state and user-visible message.

## What the flow format cannot assert yet

`flow-run.mjs` only supports `textVisible`, `elementHidden`, and `ariaPressed` assertions. It cannot assert **request/record counts** or **disabled while pending**.

- Still drive these variants in the recipe so screenshots and `flow-run`'s captured network failures exist.
- Record the request/record count and disabled-while-pending state in the plan as open debt naming the variant, to be closed by the opt-in runner's request count (`#588`) or by an assertion through the API or the data the change writes.
- Never mark them covered by a `textVisible` assert.

## Unstated expectations and open debt (S3, S4)

- **Open questions (S3):** An expectation the request does not state (such as exact error copy, post-save redirect, or disabled-state behavior) becomes an open question in the plan's `## Open questions` section, never a guessed assertion.
- **Open debt (S4):** Record each recipe in the plan as open debt using `tsp plan add-finding` with `--status open` (pointing to `docs/testing/flows/<promise>.json`) until a run's evidence closes it.

## Execution (future / other work)

This capability is **optional** and currently writes recipes only. Execution is handled separately by:
- **#588:** opt-in local/target runner (not yet available)
- **#589:** PR Review stage 2 integration (not yet available)
