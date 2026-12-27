---
name: ci-speedup
description: "Trigger: el CI tarda mucho, acelerar el CI, CI lento, pruebas en paralelo en CI, repartir la suite, speed up CI, slow CI, slow pipeline, shard the tests, parallelize CI. Shorten CI one measured pull request at a time, proving that no test was lost."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "1.0.0"
  scope: [common]
  auto_invoke: "Making CI or a slow test pipeline faster"
---

## Activation Contract

Load when someone wants CI, or the test step of a pipeline, to take less time. The deliverable is a ranked list of
improvements and one pull request for each, with the time measured before and after.

NOT for: making the product faster (`runtime-reliability-testing`), or deciding which tests deserve to exist
(`no-excess-tests`).

## Hard Rules

1. **Never gain time by testing less.** No test removed, skipped, narrowed, retried until green or moved out of the
   required checks. If that is the only gain left, report it as a decision for a human.
2. **Measure real runs, never the workflow file.** What a file enables and what a run does differ: a cache that is on
   can have never saved anything.
3. **Only the job that ends last shortens the wait.** Rank by the critical path. Speeding up any other job saves runner
   minutes, which is a different gain: name it as such.
4. **One improvement per pull request**, so its time and its risk can be read alone and reverted alone.
5. **An estimate is not a result.** Report both, apart. A gain inside the spread of the runs before it is no gain:
   close that pull request and say so.
6. Merge nothing unless you were told to.

## Execution Steps

1. **Baseline.** Read the times of every run there is, fifty or more when the history has them, and compare like with
   like: the same workflow and about the same tests. For each: total time, wait for a runner, sum of all jobs, and
   seconds per job and per step. Give the median, the mean and the worst. A step whose mean is far above its median
   stalls now and then: that is time people wait, and a median hides it. Leave out cancelled runs, but look at why they
   were cancelled. On GitHub, `gh api repos/<o>/<r>/actions/runs/<id>/jobs` gives `created_at`, `started_at` and
   `completed_at` of every job and step, and `.../actions/jobs/<job>/logs` the log.
2. **Inventory.** List by name the tests CI runs today, and count them (`go test -list`, `pytest --collect-only -q`,
   `vitest list`, or
   the names in the run's report, the skipped and todo ones included; a list of files is not enough). This is what every pull request is held to.
3. **Find.** Start at the longest step of the last job to end, and read its log down to seconds per test
   (`--durations=0` in pytest, `-json` in go test, when the log has none).

   | Look for | Remedy |
   |---|---|
   | A test that waits in real time: a sleep, a pause between calls, a timeout | a fake clock, and an assertion on the waits it now skips |
   | A runner that goes through the files one at a time | more workers in the same job |
   | A suite or package that fills a job with real work | split by measured seconds, never by number of tests |
   | Steps in a row that need nothing from each other | separate jobs |
   | A cache that never restores: a warning or `cache not found` in every log | a key on a file that exists |
   | Tools downloaded on every run, more so when that step stalls | a cache, a prepared image, or dropping what nobody uses |
   | The same commit tested twice: by two workflows, or by push and by pull request | one of them, if a human agrees |
   | A long wait for a runner | not more jobs: they would wait too |

   A split repeats the setup in every part and cannot go below the longest single test, so look at the first two rows
   before it. Before running tests together, look in the failed runs for tests that already fail at random: running
   them in parallel makes them worse, so they are fixed first. A suite set to run serially was set so by someone: find
   what the tests share before changing it.
4. **Rank.** For each: seconds saved from the total, change in runner minutes, risk, and the evidence for each. Order by
   gain; when two gains differ by less than the spread of the baseline, the lower risk goes first. Say which estimates
   overlap: savings do not add up. Private repositories usually pay every job rounded up to a minute, so many short jobs
   can cost more than one.
5. **Change one**, on its own branch from the base.
6. **Prove it** (next section), then measure at least two runs of the pull request and write both times in it.
7. **Rank again** before the next one: the critical path has moved, and old estimates with it. Stop when the best one
   left is inside the spread.

## Risk

The evidence decides the risk, not the size of the diff.

| Risk | When |
|---|---|
| Low | Same tests, each in a clean job of its own; a cache keyed on everything that changes its content; a fake clock that also asserts the waits |
| Medium | A fake clock over a wait that protects something, such as the delay after a wrong password; or tests that share a file, a port, a database or global state now run at the same time |
| High | CI chooses what to run from the changed files; a cache can hold test results; a required check changes name |

For tests that now run together, repeat them several times in another order before publishing; when they cannot run
locally, the runs of the draft pull request are the repetitions.

## What Every Pull Request Proves

- **Same tests.** The names that ran after are the names of the inventory: none missing, none twice. With a split, a step
  in CI computes that and fails, so a test added later cannot fall between two parts.
- **Red still blocks.** On a draft pull request that is never merged, break one test inside the part you changed; when the
  change is to a test, break the code that test protects. The *required* check must fail, not only the job. Close it
  after reading. A repository with no required check gets the whole run red, and that gap in the report.
- **The required check waits for the new jobs.** A job that is not in the `needs` of the required one, or not in the
  branch rules, can fail and still let a merge through.
- **The right thing ran.** Test results are not read from a cache, and a missing tool fails instead of skipping its tests.

## Output Contract

A table with one row per improvement: what, seconds saved (estimated, then measured), runner minutes, risk with its
evidence, pull request. Then the total before and after with the number of runs behind each, what was tried and
dropped, and what is left that needs a human to decide.
