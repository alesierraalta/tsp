---
name: rdd-plus-verifier
description: "Trigger: the active gentle-ai-verify agent reviews a candidate in a repository with RDD Plus installed."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.1.0"
  scope: [common]
  auto_invoke: "When this skill is actually loaded by the active gentle-ai-verify agent reviewing a candidate in a repository with RDD Plus installed, run the permitted verifier-scoped preflight and report its advisory evidence."
---

# Verifier-Scoped RDD Plus Integration

This is a verifier-only, read-only, advisory integration. It applies only when this skill is actually loaded by the active `gentle-ai-verify` agent reviewing a candidate in a repository with RDD Plus installed. It does not activate when the verifier is omitted, and it does not replace native RDD review, consent, receipts, delivery authority, or writer self-verification.

## Permitted Preflight

When the verifier task explicitly permits repository preflight commands, run exactly this command from the verifier's candidate worktree before ordinary review:

```text
rdd-plus check --cwd .
```

Do not install, build, or download RDD Plus. If the `rdd-plus` binary is unavailable, do not run the preflight; report the unavailable or environmental condition separately. Do not substitute another command.

Interpret an exit code of `0` only as “rdd-plus reported no outstanding repository obligation.” It is not proof that the candidate is tested or verified. On a nonzero exit, preserve a bounded summary of the observed output and exit result as a separate evidence item, continue ordinary verifier work, and never silently mark the candidate successful. If the command failed because the environment or binary was unavailable, report that separately from repository obligations.

## Read-Only Boundaries

- Do not run `plan init`, `plan admit --execute`, or `plan add-finding`.
- Do not record evidence, edit source files, or perform arbitrary repository mutation.
- The parent or writer owns plan and evidence writes and command authorization.
- Do not invoke another verifier or `subagent_run`.
- Do not alter native provider-owned review prompts.

Do not claim that this skill was loaded or executed merely because it appears in the available-skills list. Record actual skill invocation and command evidence only.

## Compact Handoff

Keep the parent handoff compact and report only:

- actual skill invocation or execution evidence;
- command attempted, or that it was not run because the binary was unavailable;
- binary availability;
- observed exit result and a bounded output summary;
- how the advisory result informed ordinary verifier review.

Native verifier review remains authoritative. Do not carry the full verifier context into the parent handoff.
