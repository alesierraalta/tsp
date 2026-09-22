# Building the ranked list from evidence

Inventory first, then rank the risks you can name. The list is qualitative: do not assign
numeric scores or pretend that a number makes weak evidence precise.

## Inventory: know what exists before ranking

Use CodeGraph (`codegraph_explore`, or the read-only CLI `codegraph files`, `codegraph query`,
`codegraph callers`) to enumerate HTTP routes, CLI commands, scheduled jobs and queue consumers,
migrations, ports and adapters, public library APIs, and critical user journeys. Record the
inventory in the plan before ranking.

A target missing from the inventory cannot be ranked and is a silent gap. If reachability is
uncertain, route the target to `implementation-theater` before treating it as an anti-priority.

## Rank with four signals

For every ranked target, write one short, evidence-backed rationale for each signal. Name the
source or observation; write `unknown` when the repository does not establish it rather than
inventing confidence.

- **Consequence:** state what fails if the invariant is wrong: money, data integrity, permission
  or tenant boundary, silently wrong output, visible error, or cosmetic behavior.
- **Blast radius:** state which callers, routes, adapters, jobs, or journeys depend on the target;
  use CodeGraph's transitive callers when available.
- **Churn and past defects:** state the relevant recent changes, fixes, or defect history from
  `git log`; absence of history is evidence of nothing, not evidence of safety.
- **Existing evidence:** state the current contract, invariant, negative control, mutation result,
  observed state, or the precise gap. A coverage percentage alone is not evidence.

Example rationale:

> Consequence: a stale total changes a customer charge; blast radius: three callers and the
> checkout journey; churn/past defects: two recent fixes in the adapter; existing evidence: the
> happy path is pinned but the rounding boundary has no negative control.

Order targets qualitatively by the combined case made by those four rationales. Choose the
smallest probe that can change the decision, and route it to the sibling that owns the technique.
Do not create a formula, a universal ordering, or a numeric threshold.

## Evidence and verdicts

| Verdict | Profile | Action |
|---|---|---|
| **Probe** | Consequence or credible history is meaningful, while existing evidence leaves a falsifiable gap | Route to the assigned sibling and climb to the target rung. |
| **Pin** | A focused contract or invariant needs a durable test and the probe is proportionate | Pin the behavior at the surviving boundary. |
| **None** | Evidence is adequate, the consequence is low, or the probe cannot change a decision | Keep the row, record the reason, and use status `n/a`. |

Budget orders rows and sets how far execution gets today; it never removes a row or changes its
target rung. An explicit user cap leaves the remainder `pending`; a testability defect is
`blocked` with the smallest change that would open it. De-scoping is `n/a` with a reason.

## Anti-priorities: name them, do not silently drop them

Getters, setters, dataclasses and value objects with no logic; one-line passthroughs; pure config
mapping; type-checker guarantees; framework behavior; generated code; and code scheduled for
deletion are candidates for `none` only when the row records why.

**Code with no callers is not an automatic anti-priority.** First route uncertain reachability to
`implementation-theater` and check dynamic or public entry paths: routes, reflection, plugins,
jobs, or external consumers. Exclude it only when that check finds no reachable contract; otherwise
rank the reachable behavior normally.

Writing the reason matters: a reviewer can distinguish an intentional exclusion from a silent gap,
and the next run can reopen it when the inventory or cited-files fingerprint changes.

## The coverage trap

Coverage counts execution, not an assertion that would fail on a defect. When someone asks for a
coverage number, translate the request into the risk question: which ranked invariant would go red
under a mutation or negative control? Report coverage as context if needed, never as the decision.
