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
   - Accepted `assert` `check` values: `textVisible`, `elementHidden`, `ariaPressed` under both runners, and `requestCount` and `disabledWhilePending` only under `screen-flow-run.mjs` (see "Which runner accepts which check").
   - See `assets/save-button.json` for a complete example.
3. **Mandatory variants for action promises (S2):** When the promise involves an action (e.g., saving, submitting, deleting), the recipe covers the cases that break in practice:
   - **Normal use:** happy-path completion and expected visible feedback.
   - **Repeated rapid clicks:** multiple clicks in quick succession (one request or one record, control disabled while pending).
   - **Double submit:** e.g., Enter + click or two submits before completion.
   - **Reload mid-flow:** navigating/reloading while the action is in flight or immediately after.
   - **Injected 4xx/5xx:** where the screen calls an API, the error state and user-visible message.

## Which runner accepts which check

Two runners read the same recipe format, and they do not accept the same checks:

- **The legacy shared runner** (PR Review's `flow-run.mjs`) accepts only `textVisible`, `elementHidden`, and `ariaPressed`.
- **`screen-flow-run.mjs`** (this skill, `#588`) accepts those three plus `requestCount` and `disabledWhilePending`. A recipe that uses only the shared three still runs under it, so the legacy list stays the floor and never a ceiling.

A request count and a disabled-while-pending state are therefore assertable where `screen-flow-run.mjs` runs, and stay open debt where it does not:

- Still drive these variants either way, so screenshots and the runner's captured network failures exist.
- Where only the legacy runner is available, record the request count and the disabled while pending state in the plan as open debt naming the variant, or assert them through the API or the data the change writes.
- Never mark them covered by a `textVisible` assert.

## Unstated expectations and open debt (S3, S4)

- **Open questions (S3):** An expectation the request does not state (such as exact error copy, post-save redirect, or disabled-state behavior) becomes an open question in the plan's `## Open questions` section, never a guessed assertion.
- **Open debt (S4):** Record each recipe in the plan as open debt using `tsp plan add-finding` with `--status open` (pointing to `docs/testing/flows/<promise>.json`) until a run's evidence closes it.

## Running recipes with `screen-flow-run.mjs`

This capability is **optional**. When a project declares a target, run a recipe against it:

1. **Declare the target** in `docs/testing/screen-target.json`:
   ```json
   {
     "url": "https://dev.example.com",
     "shared": true,
     "account": { "storageState": "docs/testing/.auth/storageState.json" }
   }
   ```
   - With no declared target, the runner refuses and names `screen-target.json` and its fields.
   - Recipes that write data declare `"writes": ["<what it creates>"]`; on `shared: true` without `account.storageState`, the runner refuses.
   - Playwright is resolved from `node_modules` or `npm root -g` (never installed); if absent, the runner reports `unavailable` / `unmeasured`.
2. **Run and record.** The runner command *is* the evidence row's `Admit` cell, and admission runs it:
   ```bash
   node assets/screen-flow-run.mjs --target docs/testing/screen-target.json --recipe docs/testing/flows/<promise>.json --out docs/testing/flows/out/<promise>
   tsp plan admit --execute --record <evidence id>
   ```
   The runner outputs `report.json`, screenshots per assertion, a screen-grouped plain text report, and `sha256:<digest>` on the last line, which is the digest of the `report.json` those artifacts make. The pin admission writes is a different number: it is over the command's normalized stdout, as every Evidence row's `Digest` is. `--execute` runs the row's command twice, the second run being the stability probe, so a row is only re-runnable when the recipe is read-only and cheap.
3. **Asserting request count and disabled while pending:** `screen-flow-run.mjs` supports `requestCount` (`{ method, path, equals }`) and `disabledWhilePending` assertions in addition to `textVisible`, `elementHidden`, and `ariaPressed`. Both read only a window of the run: from the screenshot step named by `since`, otherwise from the previous `requestCount`/`disabledWhilePending` assert, otherwise from the screen load. A variant that follows earlier actions on the same screen sets `since` to the screenshot taken just before it (`"since": "normal-after"` in `assets/save-button.json`), so its count covers its own clicks and nothing earlier; `disabledWhilePending` passes only when every click in that window left the control disabled.

## Stage 2: recipes after the change is merged (S1–S4)

Stage 2 runs a change's recipes against the deployed stack once the change is merged. The contract below says where those recipes are and how a run maps back to plan rows. **No command in this tool reads a merged revision's recipes today**: this is what a producer has to satisfy, and every part of it is the plan mechanics already documented here, not an importer that writes rows.

**Where the recipes are (S1).** A recipe is committed at `docs/testing/flows/<promise>.json`, so the merged commit is what names it: a run reads the recipe from that revision of the repository, never from a working copy. The recipe's `id` identifies the promise across revisions, and its `claim_ids` name the claims it covers.

**How a run maps back to rows (S2).** A recipe with no passing run owes two plan entries, not one: an open finding that records the gap as debt, and the single Evidence row that answers it, whose `Admit` is the runner command and whose `Observed` carries the run's report path (`docs/testing/flows/out/<promise>/report.json`); the finding cites that Evidence row by its ID. The recipe's own `claim_ids` name the promised behavior the run covers, and they are not the plan row's ID: nothing requires the recipe `id` or its `claim_ids` to equal the ID of the row that answers it, so a reader goes from the merged recipe to the row through the promise the recipe names, never through an assumed equality. None of this is automated today: nothing reads a merged revision's recipes and writes or resolves rows, so a producer hands an existing row its observation by hand.

The pin is the one part that cannot be copied from the producer. `Digest` is the `sha256:` of the admitted command's normalized stdout, written by `tsp plan admit --execute --record <id>`; the `sha256:` line the runner prints last is the digest of `report.json`, which records the screenshot paths exactly as the `--out` argument spells them, so it moves when `--out` is written differently (another directory, or absolute instead of relative). An admit that checks such a pasted value refuses it as `digest-mismatch`, and `--record` overwrites the cell instead of honouring it. Recording also means **executing**: `--execute` runs the recipe again, twice. A read-only recipe can pay that. A recipe that writes to a shared environment must not be re-run to earn a pin, so its row keeps the report path as its observation and stays unadmitted. That external report can be cited when the run is reviewed, but citing it does not admit the row: `plan check` still refuses a settled finding whose cited row has no `Digest`, and a reviewer accepting the run is not a substitute for admission. The row stays open and unadmitted until a supported handoff exists that records an observation the plan itself can check; a digest typed in from the producer is not one.

**Unmeasured is not green (S3).** A recipe that did not run leaves its row unpinned, and `plan check` refuses a settled finding whose cited row has no `Digest` or no `Admit`, naming the cell and the one command that fills it. A change that touched a screen and left zero recipes owes a gap, recorded as open debt, and a run that could not drive a browser is reported `unavailable`/`unmeasured` rather than passed.

**Neither side is required (S4).** A project with no Stage 2 keeps its recipe rows open, and Stage 2 keeps working for flows TSP did not write: a recipe that uses only the shared three checks runs under either runner, so a legacy flow needs no change to be run after a merge.

## What this does not cover yet

The default screen probe and the `ui` bench family assert browserless rendered output (markup, labels, visible state, and order) through the project's own suite, while `screen-flow-run.mjs` above remains opt-in against an already-running target. This does not yet cover:

- **A real browser** in the default bench or browserless screen probe.
- **Viewport profiles** (responsive breakpoints, mobile/tablet/desktop layout checks).
- **Accessibility** (WCAG audits, keyboard focus order, screen-reader semantics beyond explicit markup assertions).
- **Recorded flows from a deployed environment** (capturing or importing live production/staging sessions into recipes or plan rows).
