---
name: real-run-validation
description: "Trigger: terminé una implementación, validar que funciona de verdad, prueba real, ejercitar end-to-end, real-run, prove it runs. After finishing an implementation, drive the real code with real inputs and observe behavior — not just trust asserts."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "1.2.1"
---

# Real-Run Validation

## Activation Contract

Run after an implementation that changes wiring, packaging, configuration, an entry
point, or a user journey, BEFORE declaring it done or opening a PR. Green unit tests
prove the cases the author imagined; a real run reveals what actually happens.
Record "not applicable: <reason>" instead of running when the diff is docs/comment/
test-only, or is pure logic whose unit test already exercises the real artifact.

## Hard Rules

- Target safety first: state the target (host, environment, data set) before running.
  Never run against production or shared environments or with real credentials. Use
  synthetic data only, and start the target with an isolated HOME
  (`HOME=$(mktemp -d)`) and no cloud profile or credential variables. `env -i` alone is
  not enough when HOME still points at the operator's: SDKs such as boto3 read
  `~/.aws/credentials` and can reach real services at startup. If only an unsafe target
  exists, stop and report it.
- External dependencies run for real, never as a stand-in: a journey that needs an
  external service (identity provider such as Keycloak, database, queue, object store,
  mail sink, third-party API) starts the REAL service in a disposable local instance —
  pinned image or binary version, synthetic seed config, loopback only, torn down after —
  prefer the `docker-test-containers` skill, and
  a missing fixture is a gap to close, not a reason to report the journey unverified;
  a mock or fake of the dependency is not a real run. Mark `unavailable` / `not applicable`
  only when the real dependency cannot run locally at all, naming what was tried and the
  blocker. Never real credentials, never a shared DEV or production target.
  Measure the disposable instance while it runs: record its startup time to readiness and
  `docker system df` before and after — teardown leaves no container, volume or image left behind
  (delta zero). Start from one pinned image reused across runs (never a new tag per run),
  label test containers `ephemeral=1` with `--rm` and trap teardown per `docker-test-containers`,
  and wait on readiness, never a fixed sleep. A leftover container, volume or image is a defect
  to clean and fix, not an accepted cost.
- Exercise the REAL built artifact (installed module / built binary / running
  service), never a mock or reimplementation, and never the source tree shadowing it.
- Prove artifact identity before the run: print which build actually executed (installed
  dist version plus the module's import path; binary path plus `--version`; image digest).
  A path inside the source checkout when an installed build was intended is a defect in
  the run, not a pass.
- Use representative synthetic inputs (a plausible payload, file, or request), not
  `foo`/`bar` placeholders.
- OBSERVE and report actual outputs and side effects; do not infer success from exit
  code alone.
- Run a negative control at the real boundary: one input the contract must reject
  (bad input, tamper, wrong auth), observed rejected fail-closed.
- Final evidence comes from a clean re-run in a fresh environment (new venv/HOME/temp
  dir), not from a session that accumulated state.
- State plainly what was validated vs what was NOT reachable this way.
- Never invent output. If you cannot run it, say so and stop.
- Evidence: every finding carries an executed evidence record per
  `~/.claude/skills/test-strategy/SKILL.md` (invariant 1); no finding from reading alone.
- Put throwaway drivers in a scratchpad/temp dir, never in the repo diff. Remove them only after previewing the exact owned path and explicitly confirming destructive deletion; retain rollback/inspection artifacts when required and report skipped ambiguous items.

## Plan Contribution

When invoked by `test-strategy` in PLAN mode: do not execute. Return target rows for the plan:
target (journey or runtime surface) · check (real-artifact drive: happy path plus one failure
path) · target depth · consequence class · why. Cover the two or three journeys the business
cannot lose and every runtime surface the change touches.
Also fill the plan's "Real-run recipes" table for every journey you contribute (start command, data setup, sample requests, expected observable); EXECUTE reuses it instead of rediscovering ports, seeds, and codes.

## Decision Gates — how to drive by runtime surface

| Surface | How to drive it |
|---------|-----------------|
| Library / pure function | Throwaway driver script that imports the real module; run round-trip + failure case (see `assets/driver_template.py`) |
| HTTP endpoint / API | Real request (curl / http client) against the running service; inspect status + body |
| CLI | Invoke the built binary with real args; check stdout/stderr/exit + effect |
| DB / migration | Apply, then query to confirm the observable state changed |
| External service (IdP, DB, queue, object storage, mail, third-party API) | The real service in a disposable local instance (pinned version, synthetic seed config, loopback only, torn down after; `docker-test-containers`) — record the startup time to readiness and the `docker system df` before/after, then drive the journey against it, never against a mock or a shared target |
| UI / flow | Drive the actual flow (the `run` skill); screenshot or read resulting state |
| CI workflow / trigger | Reproduce the trigger→workflow relationship in an isolated repository or fork with the same default-branch wiring; read the run log, inputs and artifacts |
| Deployed configuration | Start the real artifact through its real factory with the deployment's rendered configuration; observe the effect of the setting |

## Conditional Surfaces — reproduce the condition, not just the code

When a delivery or environment change (Risk item 5) depends on a CI trigger, deployment,
rendered configuration, identity or permission, name the claim (which run fires, which setting
takes effect, which principal is allowed). Demonstrate it BEFORE merge in an isolated
environment that reproduces that condition. This applies even to workflow-only diffs and
when the risk was identified from the diff rather than declared by the author.

- For `workflow_run`, GitHub requires the triggered workflow file on the default branch.
  Merely placing that file on a temporary branch does not test the trigger. Reproduce the
  default-branch and triggering-workflow relationship, then inspect the event, run log and
  observable effect rather than just the exit status.
- Startup is part of the condition. Start the real artifact through its real factory or entry
  point, with the deployment's rendered configuration, so the values the environment would
  inject are actually present. Never production data, never production credentials, and never
  a hand-written config that only resembles the rendered one.
- When no safe equivalent exists, or the claim can only be observed through an admin-only
  setting, report it as unverified and say which prerequisite blocked it. A sandbox run never
  proves live settings.

## Execution Steps

1. Identify the runtime surface of the change (table above).
2. Build/install into a fresh env so the driver hits the REAL artifact, then print its
   identity. Record the isolated HOME, environment, and identity check in the recipe so
   EXECUTE starts the target the same way.
3. Write a minimal driver with synthetic inputs covering: happy path (exact
   round-trip / expected effect) AND the negative control.
4. Run it, then repeat in a fresh env for the final evidence. Capture verbatim output.
5. Compare each observed behavior against the intended contract.
6. Report the observation table; flag any mismatch as a defect, not a nit.
7. Preview scratchpad cleanup and explicitly confirm deletion of only the owned driver/artifacts within a bounded target; retain rollback/inspection artifacts and report ambiguous or skipped items. Keep all drivers out of the commit.

## Output Contract

Return a compact table: behavior tested → observed result → matches contract?
Include the artifact identity line and the target. State the two validation layers explicitly (deterministic tests vs observed
real run), and name anything the real run could not exercise. For a conditional surface, record
which repository and exact candidate commit the run validates, the condition and how the
environment matched it, the observed result with a run/log or artifact reference, and any
unverified prerequisites. A run that did not exercise the condition is not a pass.

## References

- `assets/driver_template.py` — starter driver: identity proof, synthetic input, happy path + negative control.
