---
name: real-run-validation
description: "Trigger: terminé una implementación, validar que funciona de verdad, prueba real, ejercitar end-to-end, real-run, prove it runs. After finishing an implementation, drive the real code with real inputs and observe behavior — not just trust asserts."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "1.0"
---

# Real-Run Validation

## Activation Contract

Run after finishing an implementation that touches product source, BEFORE
declaring it done or opening a PR. Green unit tests are necessary but not
sufficient: asserts prove the cases the author imagined; a real run reveals
what actually happens. Skip only for pure docs/comment/test-only diffs (no
runtime surface to drive).

## Hard Rules

- Exercise the REAL built artifact (installed module / running service / real
  CLI), never a mock or reimplementation.
- Use representative, synthetic, disposable inputs — a plausible payload, file,
  or request — not `foo`/`bar` placeholders. Never use real secrets, tenants, or
  production data unless separately authorized.
- Before execution, resolve and record the actual artifact identity (import path,
  binary path, or service build) so the run proves this checkout runs, not an
  editable install elsewhere.
- Before execution, confirm the target is local, ephemeral, or explicitly authorized.
  Shared, remote, staging, production, and multi-tenant targets require explicit
  authorization and the applicable safety gate.
- OBSERVE and report actual outputs and side effects; do not infer success
  from exit code alone.
- Explicitly probe at least one contract-relevant failure or rejection path where
  applicable, and confirm it fails as intended — fail-closed, not silently.
- State plainly what was validated vs what was NOT reachable this way.
- Never invent output. If you cannot run it, say so and stop.
- Evidence: every finding carries an executed evidence record per
  `~/.claude/skills/test-strategy/references/evidence.md`; no finding from reading alone.
- Keep throwaway drivers in bounded, owned scratch paths, never in the repo diff;
  remove owned scratch artifacts after retaining required evidence and report skipped
  or ambiguous cleanup.

## Plan Contribution

When invoked by `test-strategy` in PLAN mode: do not execute. Return target rows for the plan:
target (journey or runtime surface) · check (real-artifact drive: happy path plus one failure
path) · target depth · consequence class · why. Cover the two or three critical journeys the business cannot lose and the changed runtime
surfaces whose consequence warrants a real run. Also fill the plan's "Real-run recipes" table
for every journey you contribute (start command, data setup, sample requests, expected
observable); EXECUTE reuses it instead of rediscovering ports, seeds, and codes.

## Decision Gates — how to drive by runtime surface

| Surface | How to drive it |
|---------|-----------------|
| Library / pure function | Throwaway driver script that imports the real module; run round-trip + failure case (see `assets/driver_template.py`) |
| HTTP endpoint / API | Real request (curl / http client) against the running service; inspect status + body |
| CLI | Invoke the built binary with real args; check stdout/stderr/exit + effect |
| DB / migration | Apply, then query to confirm the observable state changed |
| UI / flow | Drive the actual flow (the `run` skill); screenshot or read resulting state |

## Execution Steps

1. Identify the runtime surface of the change (table above) and confirm the target safety boundary.
2. Build/install, then resolve and record the artifact identity so the driver hits THIS checkout
   (right venv/deps, import path, binary path, or service build).
3. Write a minimal driver with synthetic representative inputs covering: happy path (exact
   round-trip / expected effect) AND at least one applicable contract-relevant failure path.
4. Run it. Capture verbatim output.
5. Compare each observed behavior against the intended contract.
6. Report the observation table; flag any mismatch as a defect, not a nit.
7. Remove only owned scratch artifacts from bounded paths after retaining required evidence;
   report ambiguous or skipped cleanup. Keep all drivers out of the commit.

## Output Contract

Return a compact table: behavior tested → observed result → matches contract?
State the two validation layers explicitly (deterministic tests vs observed
real run), and name anything the real run could not exercise.

## References

- `assets/driver_template.py` — starter driver: real inputs, happy + failure path.
