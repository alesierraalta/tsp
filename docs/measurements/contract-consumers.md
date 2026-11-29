# Published contract consumers (#517)

## Metric and acceptance rule

The metric is the exit classification of `plan check --path <plan> --base HEAD~1` over five fresh
repositories. The change must refuse a plan that reviews a declared published contract without a
`Consumers:` line, name the reviewed path, and leave every other plan byte-identical in stdout,
stderr and exit code. A protocol that refuses more than that would be a regression, so the three
negative controls are part of the reading, not a courtesy.

## Paired reading

Baseline: `d830cccf60ad4ce7e5a90f2bdfe355066c4eadfe`. Candidate: the #517 worktree on the same base,
with the `.tsp-contracts.json` rule. Both binaries were built with `make build` on the same Linux
machine; no model is involved.

Each scenario is its own repository, committed as `base` then `change`, and both binaries ran the
same command with the same `--base`.

| Scenario | Baseline | Candidate |
| --- | --- | --- |
| Declared contract touched, no `Consumers:` line | 0, well formed | 1, names `internal/plan/plan.go` |
| Same, `Consumers: none — searched …` | 0 | 0, stdout and stderr byte-identical |
| Same, bare `Consumers: none` | 0 | 1 |
| Change outside every declared contract path | 0 | 0, stdout and stderr byte-identical |
| No `.tsp-contracts.json` at all | 0 | 0, stdout and stderr byte-identical |
| Unrelated plan carrying a stray bare `Consumers: none` | 0 | 0, stdout and stderr byte-identical |
| Declaration whose only path names nothing | 0, silently inert | 1, names the declaration |

The rule fires only on a change that reaches a declared contract path. In a repository that declares
none, `plan check` is unchanged, which is what makes the declaration opt-in rather than a migration.
The last two rows are the first review's own findings measured the same way: a plan that owes no line
keeps its old verdict even when it carries a malformed one, and a declaration the checker cannot
enforce is named instead of quietly turning the gate off.

## What this does not prove

This does not prove the consumer list is complete or correct: the check reads the shape of the line,
never whether the named consumers are the real ones. It also does not prove anything about changes
reviewed without `--base`, where the reviewed set falls back to the working tree and the plan's own
citations.
