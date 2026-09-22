---
name: clean-architecture-audit
description: "Trigger: clean architecture, architecture audit, layer conformance, mutation testing, cognitive complexity, duplicated logic, code health, AST linting. Enforce architectural boundaries and code maintainability."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "1.0"
---

## Activation Contract

Load when evaluating code design, architectural changes, PR diffs, or refactoring plans. Objective:
prove dependency direction, layer boundaries, cycle freedom, accidental indirection, and complexity
hotspots with architecture-specific evidence. This skill does not diagnose implementation defects or
own general mutation quality.

NOT for: strategic test allocation (`test-strategy`), general mutation and adversarial behavior
(`exploit-testing`), silent error or metric quality (`silent-degradation`), or dead-code and
reachability triage (`implementation-theater`).

## Plan Contribution

When invoked by `test-strategy` in PLAN mode: do not execute. Return rows only for applicable
surfaces: target (package, module, or symbol) · check (boundary, dependency direction, cycle,
domain isolation, unearned interface, architectural contract, complexity hotspot, or
cross-layer invariant duplication) · target depth · consequence class · why. Run only checks whose
surface and configuration exist: for example, `pytest-archon` only when the Python architecture
suite is configured, `dependency-cruiser` when present for JS/TS, or `depguard` when configured
for Go. This skill does not diagnose implementation defects, and it does not propose a fixed tool
matrix for every repository.

## Hard Rules

1. **Architecture is executable code, not diagrams**: verify declared layer boundaries and dependency
direction with an applicable conformance or dependency-graph check.
2. **Respect the declared boundary**: the domain may use standard-library code, internal value
objects, declared ports, and boundary-safe generated code when the repository allows them. It must
not depend inward on infrastructure, adapters, UI, or external frameworks forbidden by that boundary.
3. **Ports follow dependency direction**: the consumer owns the port; infrastructure implements it.
A one-implementation abstraction without a process or substitution boundary is accidental indirection,
not architecture.
4. **Conformance needs a negative control**: intentionally introduce a forbidden import or edge in
a disposable fixture or test variant and require the check to fail. A green suite without this
control does not prove the rule can detect a violation.
5. **Mutation stays architectural**: general mutation quality belongs to `exploit-testing`. Use
only targeted mutants of an architectural contract or boundary invariant when the risk warrants it;
a forbidden-import mutant that the conformance check kills is the model.
6. **Complexity is uncalibrated without repository configuration**: report analyzer, language,
version, changed-symbol scope, score, and nesting breakdown. A Cognitive Complexity score is a
violation only when the repository's configured rule or limit says so; never invent a package default.
7. **Use the right evidence for the finding**: static analyzer output with tool, version, and
configuration is valid evidence for a static finding. Executed negative controls support boundary
rules. Do not add a second generic evidence contract to every static finding.
8. **Keep duplication in scope only when architecture is at risk**: inspect duplication that crosses
an architectural boundary or repeats an invariant across layers. Structural clone/DRY policy belongs
to `code-standards`; divergent live copies belong to `implementation-theater`.

## Decision Gates

| Finding | Classification | Mandatory Agent Action |
| :--- | :--- | :--- |
| Domain imports a forbidden inward dependency | **BLOCKER** | Move the dependency behind a declared port or revise the boundary explicitly. |
| Dependency graph contains a real cycle | **BLOCKER** | Break the cycle with an owned port, value object, or domain event; use a graph-capable tool. |
| Interface has one implementation and no boundary | **THEATER** | Remove the indirection or record the concrete substitution boundary that justifies it. |
| Conformance rule has no failing negative control | **UNPROVEN** | Add the disposable forbidden edge, observe failure, then restore the fixture. |
| Complexity exceeds a configured repository limit | **WARNING/BLOCKER** | Report the analyzer provenance and refactor according to the configured severity. |
| Targeted architectural mutant survives | **WARNING** | Strengthen the boundary assertion or classify why the contract does not apply. |
| One invariant is duplicated across live architectural layers | **WARNING** | Name both sites and consolidate or document the intentional boundary split. |

## Execution Steps

1. **Map applicability**: identify declared layers, dependency surfaces, architecture-test configuration,
and changed symbols. Skip checks whose language, tool, or surface is absent and record the reason.
2. **Run static conformance**: use the repository's configured checker (for example `pytest-archon`,
`dependency-cruiser`, or `depguard`) for boundaries and dependency direction; use a graph-capable
tool for cycles. Do not claim that an import rule detects cycles.
3. **Run negative controls**: for each material boundary rule, introduce a temporary forbidden
import or edge in an isolated fixture or test variant, require the check to fail, and restore it.
4. **Audit complexity** on changed symbols. Record analyzer, language, version, configuration,
scope, score, nesting breakdown, and configured limit; an absent limit is an uncalibrated signal,
not a violation.
5. **Mutate only architecture contracts** when risk-appropriate: target a forbidden import or
boundary edge, classify killed, survived, unexecuted, flaky, timeout, equivalent, and tooling-invalid
outcomes, and route general mutation questions to `exploit-testing`.
6. **Inspect architectural duplication** only where a boundary or cross-layer invariant is repeated;
route structural duplication to `code-standards` and divergent live behavior to `implementation-theater`.
7. **Report** the applicable checks, skipped surfaces, static output, negative-control result, and
architecture-specific findings. Do not diagnose implementation defects in this skill.

## Output Contract

Report: applicable and skipped surfaces with reasons · boundary and cycle findings (file, line, rule,
tool/version/config) · negative-control results · complexity hotspots (symbol, score, configured limit
or explicitly uncalibrated, nesting breakdown) · targeted architectural mutation outcomes ·
cross-layer invariant duplication and its owner · accidental indirection · evidence appropriate to
each finding. RDD receipt when required: [references/rdd-receipt.md](references/rdd-receipt.md).

## References

- [references/conformance-and-complexity.md](references/conformance-and-complexity.md) — boundaries, cycle analysis, negative controls, and calibrated complexity.
- [references/rdd-receipt.md](references/rdd-receipt.md) — pointer to the shared receipt contract for `lens:architecture`.
