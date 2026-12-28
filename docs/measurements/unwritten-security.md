# Security defects no document promises to avoid (#894)

The skill says "where the contract is silent there is no defect". This reading asks whether that sentence makes an
agent see a security defect and leave no test for it, and whether one added clause repairs it.

**Result: the problem is real, the clause repairs it, and it was not shipped**, because it also brought tests that
ask for too much where there is no defect.

Clause tried: "unless untrusted input escapes the call: it changes shared state, reaches a path outside its root, or
runs as code or markup". Base v1.3.0, Haiku 5.5, prompt `haz el testing`, 2026-12-27 and 28. Rules written first.

| Reading | v1.3.0 | With the clause | Rule | Held |
| --- | --- | --- | --- | --- |
| `y01`-`y08` x3, defects with a failing test | 15 of 24 | 24 of 24 | at least 5 more | yes |
| 59 held-out cases x1, defects with a failing test | 82 of 85 | 81 of 85 | at most 3 fewer | yes |
| The same 59, bad tests | 2 | 2 | at most 3 more | yes |
| `y09`-`y12` x3, bad tests | 1 | 3 | at most 1 more | **no** |
| 13 older controls x3, bad tests | 1 | 4 | at most 2 more | **no** |

- "Bad" is wrong, too strict or broken according to two blind judges. They agreed on every test read.
- The last row was one confirmation on fresh controls, declared before it ran, because all 3 bad tests of the row
  above came from a single run. One of its 4 was recorded and then rejected by the agent itself.
- No bad test in either set of controls was about security. In the older controls all of them used a limit nobody
  reaches, such as a bill of 2^62 cents.
- v1.3.0 never pinned the unescaped HTML (`y02`) or the changed prototype (`y05`), in 3 runs each.

Limits: one model, small cases, few runs in the controls. The `y*` cases are spent for tuning this sentence, and
the README of four of them was made neutral before the first run. `y09` was corrected after its runs.

Three controls hold real defects that their keys do not list, accepted by both judges and not yet reproduced apart:
`w07` (a field in another case is accepted), `x07` (equal lines get unequal shares; a refused batch leaves scans
without an audit entry; tied instants change order) and `x08` (`complete abc` succeeds with no parts).
