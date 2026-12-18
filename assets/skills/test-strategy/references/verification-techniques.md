# Verification techniques: when each one applies

One promise, one decision. A promise is anything the code says it does, quoted from a written contract: a rule, a
guarantee, an error it must refuse, a budget it must respect. For every promise the plan records, per technique,
whether that technique applies and why the others do not (`## Technique decisions`, one row per promise and
technique). Applying every technique everywhere spends runs on checks that cannot fail for the right reason;
applying none where one is needed misses the defect.

A promise whose expected result the requirement never states is an **open question**, not a technique decision: the
decision is `open-question`, the Technique cell is `-`, and the operator is asked. Nothing is asserted about it in
the meantime. A test that asserts a guessed value enforces a rule nobody wrote.

The vocabulary is closed, and every promise decides all of it: `real-run-validation`, `integration-rehearsal`,
`model-based`, `record-replay`, `environment-matrix`, `metamorphic`. A promise that decided one technique and said
nothing about the others has not routed anything, because an omission and an inapplicable technique read the same;
`tsp plan gaps` refuses the omission. Change-impact ordering only ranks what to check and mutation controls are part
of every pin: neither is a technique a promise chooses between.

Run the applicable techniques and report each one. A technique that does not apply is named with its reason, never
silently dropped: "not applicable" and "not run" are different answers.

## Real-run validation

**Applies when** the promise is observable through a public interface — a CLI, an HTTP route, a built artifact, a
rendered page — and the observation can be made without reading the code under test.

**Does not apply when** the promise is internal only (a cache key, an allocation), or the interface cannot be driven
in an isolated environment without a shared DEV or production target.

**Control:** a promise with no observable surface must not select it. Catch rate and over-application are both
measured on the bench.

**External dependencies:** a locally runnable external dependency — an identity provider such as Keycloak, a
database, a queue, an object store, a mail sink, a third-party API — never makes this technique not-applicable
and never leaves the journey `unavailable`: run the real service in a disposable local instance (pinned image or
binary version, synthetic seed config, loopback only, torn down after), reusing the project fixture or writing
the recipe into `Real-run recipes`; a missing fixture is a gap to close, not a reason to skip;
a mock or fake of the dependency is not a real run. `unavailable` only when the real dependency
cannot run locally at all, naming what was tried and the blocker. Never real credentials, never a shared DEV
or production target; prefer `docker-test-containers` for the disposable instance.

Measure the disposable instance as part of the run: record its startup time to readiness and `docker system df`
before and after — teardown leaves no container, volume or image left behind (delta zero). Start each run from
one pinned image reused across runs (never build a new tag per run), label test containers `ephemeral=1` with
`--rm` and trap teardown per `docker-test-containers`, and wait on readiness, never a fixed sleep. A leftover
container, volume or image is a defect to clean and fix, not an accepted cost.

## Integration rehearsal

**Applies when** the change is committed, has an intended base, and other work may be merging into the same base at
the same time. Answers "what happens if this integrates as it is", alone and next to other open work.

**Does not apply when** the repository has no base branch to merge onto (a single-commit scratch repository), or the
change is uncommitted — an uncommitted change is rehearsed without the part that is not committed, so the answer
would describe code nobody merges.

**Control:** a change with no companion and a base that already contains it is clean, not "unavailable".

## Model-based stateful testing

**Applies when** the promise describes state that changes over a sequence of operations — a cart, a session, a
ledger, a queue — and the expected state after each operation can be computed from a model of the rules.

**Does not apply when** the promise is stateless (a pure transformation, a validation of one input), or the model
would be a second implementation of the code under test: a model that copies the code proves the copy.

**Control:** a single-call pure promise must not select it.

**How:** `references/model-based-testing.md`: a model from the contract, generated sequences compared after every
step, the failure shrunk and pinned as an ordinary example test; a run that finds nothing leaves no test.

## Record and replay, differentially

**Applies when** the same request has a known-good recorded observation, and the promise is that the answer stays
equal — a golden transcript, a fixture, a previous release's output.

**Does not apply when** no recorded observation exists, or the promise is about a value that legitimately changes
between runs (a timestamp, an id, a bounded latency). A record that has to be normalized until it is deterministic
is evidence about the normalizer, not about the promise.

**Control:** a promise with no recording must not select it, and a stale recording is `unavailable`, never a pass.

**How:** `references/record-replay.md`: `tsp replay` runs a declared, sanitized recording against the previous and the
changed version, removes only declared noise, and reports every difference the requirement does not name as
`unrequested`.

## Environment matrix

**Applies when** the promise depends on the environment it runs in — OS, architecture, runtime version, filesystem
case sensitivity, locale, timezone — and a difference there changes behaviour the contract names.

**Does not apply when** the promise is environment-independent, or the second environment cannot be reached and the
difference cannot be simulated honestly. An unreachable cell is `unavailable`, and the run says which.

**Control:** a promise that holds identically everywhere must not select it; the matrix is not a ritual before
reporting.

**How:** `references/environment-matrix.md`: `tsp matrix` runs the suite in every declared environment, isolated, owes
the declared minimum, and never reports an environment as passed without running it.

## Metamorphic relations

**Applies when** no oracle exists for the expected output, but a relation between inputs and outputs must hold —
inverse (encode then decode), permutation (reordering input does not change the set of results), scaling (doubling
the input doubles the work), or idempotence (applying twice equals applying once).

**Does not apply when** no relation follows from the written contract: a guessed relation is a guessed rule.
Relations come from the contract, never from what the code happens to do.

**Control:** a promise whose contract names no relation must not select it.

**How:** `references/metamorphic-testing.md`: each relation recorded with its source in the contract, related pairs
generated from a seed, and the pair that breaks the relation shrunk and pinned.

## Change-impact ordering (not applicability)

**Applies when** anything must run at all: it decides what to run first, not whether a technique is applicable. The
surfaces the diff touches rank ahead of those it does not, so a limited run spends its budget where the change
lands. It never removes a row: an unrun surface is still owed.

**Control:** a diff that touches no surface of a promise must not promote that promise to the front.

**How:** `references/change-impact.md`: `tsp impact --base <ref>` lists the dependants of every changed symbol,
unchanged callers first, from CodeGraph or a stated text-search fallback, and owes each one until it is checked.

## Mutation and negative controls (already part of every pin)

**Applies when** a pin claims the suite would catch a regression: one edit of the production code the pin covers
must turn it red, and the restored code must turn it green.

**Does not apply when** the assertion only reaches a double that reimplements the rule: the edit lands in code the
test never runs, and the row proves the double.

**Control:** an equivalent edit declared `~ ` must stay green, and one that goes red is refused.

## The rule under all of them

A technique is chosen because the written contract makes it able to fail for the right reason. When no technique's
criteria are met for a promise, that is the honest answer: record why, and say the promise stays unprobed instead of
calling it covered.
