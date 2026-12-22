# Route Special Surfaces

Look at what the code under test is made of (manifests, imports, directories). For each surface below that it actually has, read that skill's `SKILL.md` and apply its probes to that surface; its defects are pinned the same way, one failing test each. Skip a row whose surface is absent and a skill that is not installed; plain logic needs none of them.

- RAG retrieval, vector search, embeddings, citations: `rag-audit-evaluator`
- LLM features, prompts, LLM judges: `llm-eval-design`; untrusted content reaching an LLM that holds tools: `llm-redteam` (includes the garak probe catalog in its references)
- Agents that call tools and change state: `agent-eval`
- Terraform or other infrastructure as code: `iac-safe-auditor`
- Database schema, migrations, transactions: `database-persistence-testing`
- Queue, event or webhook consumers: `messaging-eventdriven-testing`
- An API, schema or payload that others consume: `contract-compat-testing`
- Files or durable state that must survive a kill or a full disk, CLIs, signal handlers: `crash-and-process-testing`
- Calls to remote dependencies (timeouts, retries, circuit breakers): `resilience-fault-injection`
- Authentication, permissions, parsing untrusted input, secrets: `appsec-adversarial-auditor`
- Screens, routes, or UI components a user sees: assert rendered markup, labels, visible state, and order through the component or renderer's public surface in the suite (no browser required); for optional live screen-flow recipes against a running stack, read `references/screen-flows.md`
