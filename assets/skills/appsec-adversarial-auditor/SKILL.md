---
name: appsec-adversarial-auditor
description: "Trigger: security audit, appsec testing, vulnerability test, IDOR, BOLA, SSRF, SAST, DAST, fuzzing, OWASP, secrets leak. Audit code and run adversarial security probes."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "1.0"
---

## Activation Contract

Load to AUDIT AND PROBE code and APIs for adversarial security flaws in these owned classes:
- Horizontal object authorization (BOLA/IDOR), vertical/function authorization (BFLA), and property-level authorization.
- Injection (SQL, NoSQL, command, and template) with safe reproduction.
- SSRF with redirect, alternate-encoding, and DNS-rebinding probes against an owned callback.
- Secret exposure in source and full history.
- Parser/deserializer crashes under bounded fuzzing and security-relevant state-machine violations.

Route LLM-app attacks (prompt injection/crescendo) to `ai-evals-auditor`; infrastructure misconfiguration to `iac-safe-auditor`; load/DoS campaigns to `runtime-reliability-testing`; and package supply-chain decisions to `dependency-legitimacy`.

NOT for: authoring unconstrained offensive exploits, routine stylistic linting (`pr-review`), or non-adversarial unit tests (`no-excess-tests`).

## Preflight Safety Gate

| Target | Requirement |
|---|---|
| Local isolated: throwaway worktree or ephemeral container, synthetic identities and data, no shared network, credentials, or tenants | Proceed. The sandbox is the authorization; record it in the plan. |
| Shared, remote, staging with real data, multi-tenant, or production | All items in `~/.claude/skills/exploit-testing/references/safety-gate.md` (security subsection) are required. An ephemeral container alone is not authorization here; if any item is missing, stop at planning and report the gap. |

## Plan Contribution

When invoked by `test-strategy` in PLAN mode: do not execute. Return target rows for the plan:
target (path or surface) · check (this skill's domain check: authorization boundary, taint sink,
secret exposure, parser crash-freedom, or stateful invariant) · target rung or depth · consequence
class · why. Cover every check this skill would run on this codebase, including cheap static ones
(Semgrep and Gitleaks). Route package supply-chain checks to `dependency-legitimacy`.

## Hard Rules

1. **Falsifiable security claims**: every probe starts with an explicit failure hypothesis: *"If authorization on <endpoint> fails to enforce tenant isolation, this probe turns RED (403/404/AssertionError)"*. Probes that cannot fail provide zero assurance.
2. **Dual-persona authorization**: for each endpoint handling tenant/user-scoped data, use authorized synthetic identities to probe horizontal BOLA/IDOR, vertical member-to-admin escalation (read/write/delete/bulk/export), and property-level role/owner changes. Never use real secrets or cross-tenant exposure; if the target cannot provide safe identities or isolation, record the surface as unreachable. For every denial, verify no state mutation and no resource data in the response body.
3. **Falsifiability verification**: mutation or a controlled bypass where meaningful; otherwise a contract/invariant, negative-control, differential, metamorphic, or observed-state check. Do not require mutation or a named production line for every probe.
4. **Isolated sandboxing**: dynamic attacks against databases or servers run only in ephemeral containers (`docker-test-containers`). No unconstrained denial-of-service against shared environments.
5. **Standardized severity (C/M/N)** per [references/severity.md](references/severity.md): classify at the sink, name it `file:line`, otherwise the finding is a hypothesis.
6. **Evidence**: every finding carries an executed evidence record per `~/.claude/skills/test-strategy/references/evidence.md`; no finding from reading alone.

## Decision Gates

| Security Focus | Technique & Tool | Target Vector / Invariant |
| :--- | :--- | :--- |
| **Authorization** | Dual-Persona Testing (`assets/dual-persona-auth-test.py`) | Horizontal BOLA/IDOR, vertical BFLA, property-level role/owner controls; denied requests do not mutate or disclose |
| **Static Taint Analysis** | Semgrep (`assets/semgrep-rules.yaml`) | SQL/NoSQL/command/template injection and SSRF sinks |
| **Secret Leaks** | Gitleaks on history, diff, and worktree | High-entropy tokens, private keys, API keys; findings require rotation |
| **Parsers & Deserializers** | Coverage-Guided Fuzzing (`f.Fuzz`, `Hypothesis`) | Bounded crash-freedom and round-trip invariance (`decode(encode(x)) == x`) |
| **Stateful Logic (Finance/Auth)** | Model-Based PBT (`RuleBasedStateMachine`) | Conservation laws (mass balance, non-negative funds, monotonic states) |

## Execution Steps

1. **Map attack surface**: exposed endpoints, input parameters, DTO schemas, trust boundaries, and sinks.
2. **Scan static sinks and secrets**: Semgrep with security rulesets and custom taint queries; scan repository history with `gitleaks detect --source .`, the diff with `gitleaks detect --source . --log-opts origin/main..HEAD`, and the worktree with `gitleaks detect --no-git --source .`. Findings are rotation incidents, not merely review notes.
3. **Dual-persona authorization probes**: synthetic owner/member/admin identities in isolated fixtures; probe cross-tenant read/write/delete, member-to-admin read/write/delete/bulk/export, and role/owner property changes. Assert the declared denial contract, unchanged state, and a non-disclosing response body.
4. **Fuzzing invariants for parsers**: bounded arbitrary byte streams into untrusted deserializers; prove crash-freedom and absence of uncaught panics / OOM loops.
5. **Synthesize and triage**: tag each finding with C/M/N severity, CWE/OWASP identifier, observed reproduction payload, and its evidence record.

## Output Contract

1. **Security posture summary**: evaluated boundaries and overall risk level.
2. **Falsifiable claims table**: Level | Claim | Observed result (`observado`) | Falsifiability evidence.
3. **Findings (C/M/N)**: CWE/OWASP, path:line, minimal reproduction payload, remediation diff, evidence record.
4. **Testability and blind spots**: surfaces not exercised dynamically, with rationale.
5. **RDD receipt** when required: [references/rdd-receipt.md](references/rdd-receipt.md).

## References

- [references/attack-vectors.md](references/attack-vectors.md) — BOLA, SSRF bypasses, security invariant design.
- [references/severity.md](references/severity.md) — C/M/N classes and the sink rule.
- [references/rdd-receipt.md](references/rdd-receipt.md) — receipt contract for `lens:security`.
- [assets/semgrep-rules.yaml](assets/semgrep-rules.yaml) — Semgrep taint rules for SQLi and SSRF.
- [assets/dual-persona-auth-test.py](assets/dual-persona-auth-test.py) — dual-persona authorization harness.
- Sibling skills: `test-strategy` · `dependency-legitimacy` · `docker-test-containers` · `exploit-testing` · `ai-evals-auditor` · `iac-safe-auditor` · `runtime-reliability-testing`.
