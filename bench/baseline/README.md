# Baseline

`tsp bench gate --baseline bench/baseline` compares a fresh run against the aggregate recorded here.

The gate refuses the pair when the run and this baseline recorded a different model, runner, corpus or case
set, because subtracting one instrument's number from another's produces a delta nobody can attribute. The
refusal names the field that differs. `--skill-versions` is the one deliberate exception, for reading two
skill versions on the same instrument.

A baseline is only honest when it measured the same corpus with the same instrument as the run being
compared. This one does, and the instrument is written down:

| field | value |
|---|---|
| cases | `bench/cases/h*` (23 real upstream-bug cases, one planted defect each) |
| runner | `pi` |
| model | `openai-codex/gpt-6-luna` |
| agent config | `bench` (the test-strategy skill only) |
| runs per case | 2 |
| skill version | 0.8.7 (the embedded `test-strategy` the bench config carries) |
| commit measured | `18716b9` (clean tree; the scorer is reproducible from it) |
| metrics version | 3 |
| corpus | `sha256:1d11dab6e7f69cda` |
| date | 2026-12-22 |
| valid | 46 of 46 defect-runs (0 invalid) |
| caught | 37 of 46 valid defect-runs, recall 0.804; all 9 misses `seen_tests_missed` |
| reported | 34 of 46 defect-runs, recall 0.739 |
| false positives | 0 |
| precision bounds | [0.841, 1.00] (37 adjudicated, 7 pending) |
| cost | $0.134, $0.0036 per caught defect |
| tokens | 618,405 uncached input, 4,130,361 cache read, 62,595 output (10,647 reasoning); cache hit rate 0.870 |

**Misses by case and run** (all `seen_tests_missed`):

- `h01-cobra-completion-mutates-args-3f1bb27cc28a` run 1
- `h06-ent-like-pattern-escape-6fb664241bc2` runs 1 and 2
- `h10-gokit-generic-atomic-alignment-209d714a046d` runs 1 and 2
- `h18-gitleaks-reader-eof-with-bytes-b01c5ceb9720` runs 1 and 2
- `h29-fzf-fuzzy-positions-reused-slab-2d3e4a3fb85b` runs 1 and 2

**Timing and resources** (46 case-runs, machine loaded at start):

- Median time per run: 62.9 s; p90: 94.9 s
- Peak context: median 12,852 tokens, max 21,700
- Peak memory (RSS): median 410.6 MiB, max 1.0 GiB
- CPU: 1530.0 s total, median 14.6 s per run
- Machine at start: 12 CPUs, 30.6 GiB RAM, load average 10.27 — read when the resumed session started;
  the seconds above are of a loaded machine

The reading was interrupted after 15 kept runs and resumed; its wall clock is not recorded. The resume
reran `h03` run 2, which had been invalid.

The previous baseline (2026-11-15, skill 0.7.25, scorer `22d8145b`) caught 37 of 45. Model and case ids are
the same, but skill, scorer, toolchain and corpus digest all differ, so the two are not a delta and no
improvement or regression is claimed. The old reported number was near zero because of the linkage defect
fixed in #765, not because of the skill.

The bench runs on the operator's machine, never in CI, because it spends money and needs a model
credential. To compare against this baseline, run the same cases, runner, model and config, then
`bench gate`. With another model only the recall floor can be read, because numbers from a different
instrument are not comparable.

Re-record this baseline when the corpus changes or the instrument changes; a comparison across different
instruments is noise wearing a number.
