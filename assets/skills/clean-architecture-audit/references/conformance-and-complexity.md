# Architecture Conformance and Cognitive Complexity

## 1. The Architectural Drift Problem

Architecture diagrams decay into aspiration unless the declared boundaries are executable and a
check can demonstrate that it rejects a forbidden edge.

### Core Layer Invariants (Clean / Hexagonal):

1. **Domain isolation**: the domain cannot import infrastructure, adapters, UI, or external
   frameworks forbidden by the repository's declared boundary. Standard-library code, internal
   value objects, declared ports, and boundary-safe generated code remain allowed when documented.
2. **Ports ownership**: the consumer owns the port interface (`domain/ports/` or
   `application/ports/`); concrete adapters in infrastructure implement that port.
3. **Dependency direction**: dependencies point toward the policy-owning layer. Analyze the actual
   module graph `G = (V, E)` with a graph-capable tool; an SCC with `|SCC| > 1` is a cycle, not a
   pytest import-boundary failure.

### Negative-control conformance

For every material import rule, introduce a temporary forbidden import or edge in an isolated
fixture or test variant and run the configured checker. The expected result is failure. Restore the
fixture afterward and record the tool, version, configuration, injected edge, and observed failure.
A green conformance suite without this negative control proves only that the current code passes; it
does not prove that the rule can detect architectural drift.

## 2. Cognitive Complexity vs Cyclomatic Complexity

### Why McCabe Fails at Maintainability:

McCabe Cyclomatic Complexity counts linearly independent paths and is blind to nesting. A flat
five-case `switch` and a five-level nested conditional can have the same path count while imposing
different review costs.

### Cognitive Complexity (Campbell, SonarSource):

Cognitive Complexity models human reading effort by adding structural costs and nesting penalties.
Report the analyzer's score and nesting breakdown rather than treating the score as portable across
languages or tools.

### Conditional Interpretation:

- First locate the repository's configured analyzer rule and limit. Record the analyzer, language,
  version, configuration path, changed-symbol scope, sample, and measurement conditions.
- If no repository limit exists, the score is an **uncalibrated signal**. Report it for comparison
  and investigation, but do not invent a threshold or classify it as a violation.
- A warning or blocker requires the configured rule and severity. Report the score, configured limit,
  provenance, tolerance, and nesting breakdown together; a score alone is not a decision.

## 3. Targeted Mutation of Architectural Contracts

General mutation quality belongs to `exploit-testing`. This skill keeps only mutants that test an
architectural contract or boundary invariant, such as temporarily allowing a forbidden import or
injecting that import into a conformance fixture.

Use this bounded protocol when the risk warrants it:

1. Select one changed boundary or invariant and the configured checker that should reject it.
2. Apply one disposable forbidden-edge mutant or fixture change.
3. Run the conformance check and record whether it killed the mutant; a green result is a failed
   negative control, not a kill.
4. Classify survivors as survived, unexecuted, flaky, timed out, equivalent, or tooling-invalid.
5. Restore the fixture and report the exact edge, checker, version, configuration, and output.

Do not use this document to require a general mutation score, mutate domain algorithms, or treat
unrelated survivors as architecture findings.
