# Revert path and failure signal (#518)

## Metric and acceptance rule

The metric is the exit classification of `plan check --path <plan> --base HEAD~1` over fresh
repositories. A plan that declares a risk trigger must be refused unless it carries both a `## Revert`
and a `## Signal` section with real content, and the refusal must name the trigger. A plan with no
`Risk:` line and no mechanical contract trigger must be byte-identical to the baseline.

## Paired reading

Baseline: `d830cccf60ad4ce7e5a90f2bdfe355066c4eadfe`. Candidate: the #518 worktree on the same base.
Both binaries were built with `make build` on the same Linux machine; no model is involved.

| Scenario | Baseline | Candidate |
| --- | --- | --- |
| `Risk: data` with no sections | 0 | 1, names `data` |
| `Risk: security` with no sections | 0 | 1, names `security` |
| `Risk: concurrency` with no sections | 0 | 1, names `concurrency` |
| `Risk: delivery` with no sections | 0 | 1, names `delivery` |
| `Risk: data` with both sections | 0 | 0, stdout and stderr byte-identical |
| No `Risk:` line at all | 0 | 0, stdout and stderr byte-identical |
| `Risk: none` | 0 | 0, stdout and stderr byte-identical |
| `Risk: banana` | 0 | 1, names `banana` |
| `Risk: data` with a placeholder-only `## Revert` | 0 | 1, names `Revert` |
| `Risk: data` with a comment-only `## Revert` | 0 | 1, names `Revert` |
| Contract path changed, no `Risk:` line, no sections | 0 | 1, names `contract` |

The four declared triggers behave identically, the two low-risk shapes keep their old verdict byte for
byte, and the contract trigger fires from the repository declaration rather than from the plan's own
word — the one trigger that cannot be dropped by leaving the line out. The last two rows are the first
review's own findings measured the same way: guidance text and a placeholder are both refused as
answers, and the two corrections that keep a declaration enforceable (single JSON value, a path that
names a real directory) have their unit regressions.

A `#` line counts as an answer unless it is a Markdown heading, so an issue reference or a command
comment answers a section while a heading never does. The first review's rejection (R2-002) was exactly
this: the blanket rule discarded real content, and the heading-only rule replaced it.

## What this does not prove

Only `contract` has a mechanical oracle. `data`, `security`, `concurrency` and `delivery` are read from
the plan's own `Risk:` line, so a plan that omits the line makes no claim and is not refused; the
checker cannot yet detect a migration, a permission change or a concurrency change from the change
itself. It also does not judge whether the stated revert path or signal is any good, only that the plan
wrote one with content.
