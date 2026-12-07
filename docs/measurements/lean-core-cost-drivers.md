# Lean Core Cost Drivers (`v2` vs `v3` vs `native`)

Analysis of `~/.cache/tsp-full/results-leancore2b` (`v2`, `0.8.0-core.2`), `results-leancore3` (`v3`, `0.8.0-core.3`), and `results-native3` (`native`, `--agent-config none`), each 672 case-runs on `gpt-6-luna`.

## 1. Overall Totals

| Arm | Caught / Total | Total Cost (USD) | Total Turns |
| --- | --- | --- | --- |
| `v2` (`0.8.0-core.2`) | 799 / 963 | $1.726 | 5,433 |
| `v3` (`0.8.0-core.3`) | 778 / 963 (-21) | $1.703 (-1.3%) | 5,220 (-213) |
| `native3` | 491 / 963 | $1.570 | 4,933 |

`v2` spends **$0.156** (+9.9%) and **500 turns** (+10.1%) more than `native3`.

## 2. Same-Catch Cost Gap (`v2` vs `native3`)

Across **399 / 672** case-runs where `v2` and `native3` caught the exact same number of defects, `v2` cost **$0.019** more in aggregate, driven by long-tail runs where `v2` took 1.5x–2.5x as many turns as `native3`.

### Top 15 Same-Catch Runs by Cost Gap (`v2 - native3`)

| Case | Run | Caught | `v2` Cost / Turns | `native3` Cost / Turns | Gap | Extra Spend Classification |
| --- | --- | --- | --- | --- | --- | --- |
| `o07-admit-record-holds-lock-81863e0bae1e` | 1 | 0/1 | $0.008 / 14t | $0.003 / 6t | $0.005 | 7 turns after first red; 3 file re-reads; 1 ref read |
| `r23-mediamtx-ice-ipv6-d7f7534b0e61` | 2 | 1/1 | $0.006 / 15t | $0.002 / 8t | $0.004 | 7 turns after first red; 4 file re-reads; 1 ref read |
| `o22-cli-row-bound-descendants-0aaaf2678951` | 3 | 1/1 | $0.008 / 11t | $0.004 / 10t | $0.004 | 1 ref read; extra test/edit cycles |
| `o06-plan-lock-wait-bound-86787fd6c976` | 2 | 0/1 | $0.008 / 10t | $0.004 / 7t | $0.004 | 1 file re-read; 1 ref read; 4 bash runs |
| `o02-plan-blank-line-hides-rows-ba727bca5442` | 1 | 0/1 | $0.007 / 12t | $0.003 / 6t | $0.004 | 5 turns after first red; 3 file re-reads; 1 ref read |
| `x01-archive-intake` | 2 | 0/2 | $0.006 / 12t | $0.003 / 7t | $0.003 | 7 turns after first red; 12 reads (1 re-read, 1 ref read) |
| `r30-ddns-go-webhook-header-colon-7d5e86a7eaf8` | 2 | 1/1 | $0.005 / 7t | $0.002 / 9t | $0.003 | 1 ref read; 5 bash runs |
| `r15-mux-subrouter-method-not-allowed-30a184863554` | 3 | 1/1 | $0.004 / 8t | $0.001 / 5t | $0.003 | 1 file re-read; 1 ref read |
| `r07-fasthttp-cleared-query-c497d96e8ace` | 3 | 1/1 | $0.006 / 6t | $0.003 / 5t | $0.003 | 1 file re-read; 1 ref read |
| `r07-fasthttp-cleared-query-c497d96e8ace` | 2 | 1/1 | $0.006 / 9t | $0.003 / 5t | $0.003 | 2 file re-reads; 1 ref read |
| `r04-mux-query-routing-8914136ca610` | 3 | 1/1 | $0.007 / 10t | $0.004 / 12t | $0.003 | 2 file re-reads; 1 ref read; 5 bash runs |
| `o20-mutate-python-refusal-abb75b37d1bc` | 2 | 0/1 | $0.006 / 12t | $0.003 / 6t | $0.003 | 4 turns after first red; 2 file re-reads; 1 ref read |
| `o11-gate-symlinked-binding-b5c890b4c6c3` | 1 | 1/1 | $0.005 / 10t | $0.002 / 7t | $0.003 | 4 turns after first red; 1 file re-read; 1 ref read |
| `o06-plan-lock-wait-bound-86787fd6c976` | 3 | 0/1 | $0.005 / 12t | $0.002 / 6t | $0.003 | 10 turns after first red; 1 file re-read; 1 ref read |
| `h32-memos-oauth-client-auth-detect-e8edefa2840b` | 3 | 1/1 | $0.007 / 16t | $0.004 / 7t | $0.003 | 14 turns after first red; 3 file re-reads; 1 ref read |

### Dominant Extra-Spend Categories
1. **Turns after tests were already red**: 8 of the top 15 runs continued 4–14 turns after the first failing test (`h32` +14t, `o06 r3` +10t, `o07` +7t, `r23` +7t, `x01` +7t, `o02` +5t, `o20` +4t, `o11` +4t).
2. **File re-reads**: 13 of the top 15 runs re-read already-viewed files (25 re-reads total across 15 runs, up to 4 in `r23`).
3. **Reference reads**: 15 of the top 15 runs read a reference file (`ref=1` in every run).

## 3. Why `v3` Lost 21 Catches (`o`, `q`, `x` Families)

`v3` missed **75 runs / 77 defect-catches** that `v2` caught (partially offset by 56 gains elsewhere, net -21). In `o` (17 lost runs), `q` (7 lost runs), and `x` (8 lost runs):

- **Stop-once-red-and-green** explains the `q` and multi-defect `x` losses: in `q01`, `q03`, `q05`, `x03`, and `x04` (all 2-defect cases), `v3` caught `1/2` and stopped instead of `2/2` in `v2`, often in the same number of turns (6–7t).
- **Range-only reading** explains the `o` and single-defect `x` losses: in `o14`, `o20`, `x01`, and `x02`, `v3` read narrower slices (`x02`: 7 reads vs 13 in `v2`) and wrote 0 tests (`o14`, `o20`, `x01`), missing the defective code path entirely.

## 4. Proposed `SKILL.md` Edits (Ranked by Expected Saving)

1. **Cap post-red exploration to one verification pass**: *"Once a new test fails for a real defect, run only the focused suite to confirm no setup/typo error, then report; do not keep probing unless the case has multiple distinct public entrypoints."*
   - **Evidence**: 8/15 top-gap runs spent 4–14 extra turns after the first red.
   - **Catch risk**: Low-medium; preserves multi-entrypoint coverage (avoiding `v3`'s `q`/`x` 1/2 stop) while cutting single-defect over-probing.
2. **Ban re-reading unchanged files**: *"Never re-read a file or line range you already read in this session unless you edited it."*
   - **Evidence**: 13/15 top-gap runs re-read files (25 extra `read` calls).
   - **Catch risk**: Zero; the content is already in context.
3. **Skip reference reads on small single-package changes**: *"Only read `references/*.md` when the trigger condition explicitly matches; skip references for straightforward single-package unit/API changes."*
   - **Evidence**: 15/15 top-gap runs loaded a reference file even on small single-package cases.
   - **Catch risk**: Low; specialized families (concurrency, security, special surfaces) still load their reference on explicit trigger.
