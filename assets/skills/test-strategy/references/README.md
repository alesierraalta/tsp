# Test Strategy References

Read only when explicitly triggered; never for plain single-module library/CLI logic.

- Read `references/probe-techniques.md` when the contract promises a property over a family of inputs, a cost/work/retention budget, or a multi-step sequence.
- Read `references/special-surfaces.md` when the code has RAG, LLM/agent, IaC, DB, queue/webhook, API contract, crash/process, remote dependency, or auth/security surfaces.
- Read `references/screen-flows.md` when the change includes screens, routes, or UI components a user sees.
- Read `references/verification-techniques.md` when choosing between verification techniques (model-based, record-replay, metamorphic, environment matrix, change impact).
- Read `references/model-based-testing.md` when the code is a stateful system with transitions, invariants, or a state machine.
- Read `references/record-replay.md` when testing against captured traffic, golden fixtures, or recorded responses.
- Read `references/metamorphic-testing.md` when there is no simple oracle and equivalent/transformed inputs must yield related outputs.
- Read `references/environment-matrix.md` when behavior depends on OS, runtime version, locale, timezone, or feature flags.
- Read `references/change-impact.md` when scoping probes to a diff or blast radius.
- Read `references/plan-and-audit.md` when an audit-grade `tsp plan` ledger, request criteria table, `tsp pin` chaining, `tsp plan admit` real-run journey, `tsp rehearse`, or a repair round is requested.
