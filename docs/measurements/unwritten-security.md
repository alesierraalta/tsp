# Security defects no document promises to avoid (#894)

The skill says "where the contract is silent there is no defect". This reading asks whether that sentence makes an
agent see a security defect and leave no test for it, and whether one added clause repairs it.

**Result: the problem is real and a clause repairs it.** A first wording was not shipped, because it also brought
tests that ask for too much where there is no defect (reading 1). A second wording, on new cases, did not, and is
the one the skill carries (reading 2).

## Reading 1: first wording, not shipped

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

## Reading 2: second wording, shipped

"One exception needs no promise: input from outside the program that takes effect beyond the result of the call (a
file outside its directory, shared state, a command, a query, a header, markup), unless a document allows it." The
same sentence closes the instruction of `tsp findings next`. Base v1.3.0, 2026-12-27 and 28, rules written first.

| Reading | v1.3.0 | With the sentence | Rule | Held |
| --- | --- | --- | --- | --- |
| `k01`-`k06` x3, undocumented defects caught, Haiku 5.5 | 12 of 21 | 18 of 21 | together with the next row, p < 0.05 | yes (11 up, 1 down, p = 0.006) |
| The same, gpt-6-luna | 5 of 21 | 9 of 21 | | |
| The documented defects of the same cases, both models | 45 of 54 | 45 of 54 | no loss | yes |
| `k07`, `k08` (no defects), bad tests, both models | 1 | 1 | no growth | yes |
| 24 ordinary cases x1, defects caught, gpt-6-luna | 49 | 50 | no loss | yes |
| The same 24, bad tests, three blind passes | 5, 5, 4 | 2, 1, 1 | no growth | yes |
| The 17 controls of reading 1 x3, bad tests, Haiku 5.5, three blind passes | 3, 2, 2 | 0, 1, 0 | at most 2 more | yes |

- The last row was added because reading 1 failed there with an almost equal sentence. Its two rows gave 2 bad tests
  against 7 on the same 17 projects; this one gives 2 against 0. Both are few runs, so a small cost there is not
  excluded.
- The tests that stay red on those projects with the sentence are real defects their keys do not list: 3 or 4 with
  v1.3.0, 6 or 7 with the sentence.

Limits: two models, small cases. The `k*` cases are spent for tuning this sentence.
