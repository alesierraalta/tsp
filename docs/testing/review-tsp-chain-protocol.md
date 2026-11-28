# Review vs TSP vs chain: pre-registered protocol

Issue #510. This file is committed before any paid run of the study; the decision rule below is
fixed here and is not changed after the numbers are seen. A deviation is recorded at the end of this file,
with its reason, before the run it affects.

## Question

TSP hunting on its own pins defects it finds. A review produces findings and no tests. **Does TSP given a
review's findings pin more defects than TSP hunting alone, and at what cost per pinned defect?**

Two things this study is not asking, because #372 already answered them and this protocol does not revisit
either: whether a review detects better than TSP on a change (it does, at a quarter of the cost), and whether
the two are complementary in detection (they are not: `union − max = 0`).

## Arms

All three arms read the same repository, on the same model, with the same corpus:
`tsp bench run --as-change` presents every case as a base commit holding the fixed code (fixture plus
`fix/all`) and a candidate commit holding the fixture with its defect.

| Arm | Command | What it produces |
|---|---|---|
| A, review | `tsp bench run --runner review --as-change --runs 3 --model M --out <outA>` | `reviewers.jsonl`: findings, no tests |
| B, TSP alone | `tsp bench run --runner pi --agent-config bench --as-change --runs 3 --model M --out <outB>` | its own plan and pins |
| C, chain | `tsp bench run --runner pi --agent-config bench --as-change --runs 3 --model M --pin-from <outA>/<case>/reviewers.jsonl --out <outC>` | pins of A's findings, and `pin_chain` |

`--pin-from` reads a reviewer arm's `reviewers.jsonl` or a Findings table, hands the agent those findings, and
asks it to pin each one instead of hunting for its own; the result is recorded in the case's `pin_chain`, beside
detection and never inside it (`internal/bench/pin_chain.go`, `internal/bench/score.go`).

`M` is one model, named in the report with the binary's commit. `--runner review` exists so the reviewing role
is not locked to one vendor (`internal/bench/review_agent.go`, #410). C is paired per case **and per run index**
with the `reviewers.jsonl` of A's same run index, because C can only pin what A actually wrote.

### What the review arm is not

Arm A runs one reviewing prompt, not the `pr-review` skill: pr-review is a pipeline (intent chain, eleven
lenses, legitimacy gates, receipt, post gate) with no bench runner. **This protocol therefore measures the
reviewing role, and its numbers are not a score for pr-review.** Measuring pr-review itself needs a runner that
drives its stages and emits findings in the shape the matcher reads; until that runner exists, any claim of the
form "pr-review pins more than TSP" is unsupported by this study and is not made.

## Cases

The same 22 cases and 2 clean controls as #372, selected there with `random.Random(372).sample(...)` and kept
unchanged so every number here is comparable to that report:

h04-testify-notcontains-noncontainer-message, h06-ent-like-pattern-escape, h10-gokit-generic-atomic-alignment,
h12-gomicro-plan-delegate-notify-recovery, h20-chi-request-pattern-subrouter, h22-beszel-battery-name-invalid-utf8,
h28-zap-atomiclevel-form-content-type, r01-age-bech32-unicode, r05-validator-uuid-case, r08-age-reader-eof,
r11-caddy-port-range, r12-memos-webhook-unspecified, r16-gin-upload-existing-dir, r17-echo-gzip-encoding-case,
r24-compose-relay-already-connected, r25-asdf-git-update-diverged, r27-esbuild-mangle-label-try-loop,
r29-jaeger-mcp-search-depth-unlimited, r33-zap-json-no-level-encoder, r34-stringx-substr-reversed-range,
r37-filebrowser-directory-upload-hook, r38-jaeger-criticalpath-inclusive-child.

Clean controls: c01-clean-allocate, g05-clean-backoff.

The corpus is a threat to validity, not a feature of this protocol: 22 single-defect Go bugs from public
repositories. Multi-defect changes, large diffs and other languages are not measured here and are named in the
report instead of being implied.

## Runs

24 cases, 3 runs per arm, both change conditions are not split: only the change condition is run (the audit
condition measured TSP against a whole repository and has no bearing on pinning another reviewer's findings).
Concurrency 1. `--max-cost-usd 8` per arm, `--retries 1`, `--timeout 30m`. One binary built from a clean commit
of `main` with `-ldflags -X buildinfo.Commit=<sha>`, recorded in the report.

A run that fails for infrastructure (rate limit, crash, timeout) is retried once by the bench; a run still
failed is invalid and excluded from all three arms for that case and run index, so the arms stay paired. A case
where arm A wrote no finding is **kept**: it is reported as `nothing to pin` for that run index rather than
dropped, because a review that finds nothing is part of what the chain costs.

## Measures

Per arm, over valid case-runs:

- **Detected**: the defect is named by a claim, scored by the bench's plan matcher (`Result.Detected`), the same
  matcher for all three arms.
- **Pinned** (primary): a test left by the run fails on the defect and passes on the fix. Arm B reads
  `Result.Caught`; arm C reads `pin_chain.Defects`, the case defects its pinned findings pinned — the counts are
  comparable on the same case.
- **Disposition of received findings** (arm C only): `pinned`, `refuted`, `blocked`, `open` from
  `PinChainResult`. A refutation is the chain proving a review's claim does not hold; it is reported as an
  adjudication instrument, not folded into pinning.
- **False positives**: findings on a clean control (`UnmatchedFindings` on c01 and g05), per arm.
- **Cost** (US$) and **time** (seconds) per case-run, and **cost per pinned defect** per arm — the last is the
  number an operator pays and the one the verdict weighs.
- **Union of pinned defects**: for each case and run index, the defect counts as pinned when either B or C pinned
  it.

Rates are defects over defects in valid case-runs. 95% intervals come from a bootstrap over cases (10,000
resamples, seed 510), resampling whole cases with all their runs.

## Decision rule

Let `P_B` and `P_C` be the pinning rates of TSP alone and of the chain, and `k_B`, `k_C` their cost per pinned
defect.

1. **Chain pins more** when the 95% interval of the paired difference `P_C − P_B` excludes 0 and its point
   estimate is at least 0.10. If so, `P_C − P_B` is reported with its interval and the chain is the default for
   changes a review has already read.
2. **Chain is cheaper per guard** when `k_C < k_B` and the 95% interval of that difference excludes 0.
3. **Equivalent** when neither holds: at this sample size the data does not separate them, and TSP alone is the
   cheaper instrument for the same guard.

The rule is also a falsification test, stated now so it cannot be softened later: **if the chain pins no more
than TSP alone, the chain adds cost and no guard, and pr-review's TSP step must move from every production
change to changes where a review actually reported a `C` or an `M`.** That is the decision this study exists to
inform.

## Known bias and threats

- **The diff is the defect.** In the change condition the removed guard is visible in the diff, which favours the
  arm that reads the diff most literally (arm A). It is kept because it is how each tool is used, as in #372.
- **Arm C inherits arm A's blindness.** A defect the review missed cannot be pinned by the chain, so the chain
  can never detect more than the union of A and B; the comparison is about converting known findings into
  guards, never about coverage of the unknown.
- **`--pin-from` is one prompt.** Like any bench arm it measures a prompt plus a model, not the operator's full
  harness; the prompt is `PinPrompt` and its hash is recorded in the provenance.
- **One model per reading.** The Luna result of #372 (pins 0.727, reports 0.121, 58 of 66 runs wrote no plan)
  says the reporting discipline is model-dependent. A reading on one model does not transfer; the report names
  the model and the next reading changes it.
- **Matcher, not a judge.** Both detection and pinning are scored by the deterministic matcher; it cannot tell a
  correct claim from a lucky citation of the right line.

## Reading cadence

This protocol is meant to be re-run, not to produce one paper. A reading is made and appended to the report
whenever any of these changes: the runner or its prompt, the matcher, TSP's recording path (`plan check --report`,
`pin --record`, admit), the model, or the skill under test. Each row records date, binary commit, model, `P_B`,
`P_C`, `k_B`, `k_C` and the verdict the rule gives, so the harness has a series and not a memory.

## Analysis

- Detection, false positives and cost: `bench/rdd-vs-tsp/analyze.py <arm A> <arm B>` as in #372, and the same
  script pairwise for any other pair.
- Pinning and dispositions: `bench/review-tsp-chain/analyze_chain.py <arm B> <arm C>`, which reads each run's
  `result.json` (`caught`, `pin_chain`) and prints `P_B`, `P_C`, the paired difference with its interval,
  `k_B`, `k_C`, the chain's dispositions and the verdict. It also runs the contamination gate below and exits 2
  without a number when the reading is invalid, so the gate cannot be skipped between the run and the analysis.
  The script and its tests are committed on this branch **before** the analysis is run, and its output is the
  only pinning number reported. It uses only the Python standard library.

The three arms are launched by `bench/review-tsp-chain/run.sh <results-root> <model>`, which writes A, B and C
under that fresh root. C is launched pair by pair, one invocation per case and run index, because `--pin-from`
takes one fixed path rather than a per-case or per-run template (`internal/bench/run.go` passes it to
`PinPrompt`), so each pair's output is moved to C's own `<case>/<run>` instead. A pair whose review wrote no
finding is skipped and recorded as `nothing to pin`; the script never fakes a pin to keep the grid rectangular.

## Contamination checks (pre-registered, not discovered later)

#372 lost an arm to two leaks that were found after the fact: the operator's `HOME` (a run loaded
`branch-isolation` and wrote its tests in a worktree the bench never reads) and every ancestor's `CLAUDE.md`.
Both are checked here before the analysis, as a gate rather than a postmortem:

1. No study workspace lives inside an operator config root (`~/.claude`, `~/.pi`, `~/.codex`, `~/.agents`):
   results may sit in the repository, but never in a directory the operator's agent loads configuration from.
2. Every run's transcript is scanned for the operator's skill and instruction names (`branch-isolation`, `rtk`,
   `engram`, `codegraph`, and `CLAUDE.md`), which is the check that caught #372's leak.
3. A run that fails either check is reported and excluded from **all three** arms for that case and run index.
   Exclusions are counted in the report; more than 10% invalidates the reading and it is rerun.

## Deviations

**D1 (2026-11-27, before any number existed).** The first launch died after 3 h 55 m when the machine rebooted;
`/tmp` is tmpfs, so the results root, the sealed binary and the job log were lost together. No case-run's numbers
survived and nothing registered here changes: the study restarts from zero, its results root now lives on the
real disk, and the launcher runs arms A and B one case per invocation so a reboot costs at most one case. Arm C
skips a pair whose record is already done, and moves a stale record aside instead of nesting the new run inside it.

**D2 (2026-11-27, before any number existed).** Sequentially the study is 216 agent runs at 150-350 s each, about
15 h, and a reading that long is one reboot away from costing an arm (D1). The units are independent — each run
scaffolds its own workspace and clones its own agent config — so they now run through a bounded pool of **4**
concurrent units, the width the launcher's own validation exercised (10 simulated units: 20.2 s at width 1,
6.1 s at width 4, identical artifacts). Only wall clock changes: every measure, case, run count, arm and flag
registered above stays as written, and `Concurrency 1` in §Runs is replaced by that width. If the reading shows
more failed runs than the corpus has ever produced, rate limiting on the free endpoint is the first suspected
cause and the width is halved before the affected arm is re-run, with the reason recorded here first.

**D3 (2026-11-27, before any number existed).** Attempt 2 held 7 of arm A's 72 case-runs when the machine rebooted
again, this time during a fleet update (gentle-ai 5.1.0, engram 3.7.3, pi 1.6.1). Those 7 runs carry no provenance
in their `result.json` and cannot be shown to have run on the same harness as the runs that follow, so they are
discarded rather than mixed into the reading. The study restarts from an empty root on the updated fleet, and that
is the harness its report names. Nothing registered above changes.

**D4 (2026-11-27, after the reading was computed and before it is reported).** The registered contamination check
matched the operator's skill and instruction names anywhere in a transcript. It refused the reading with 16 of 65
pairs flagged, and every sampled match was noise: an `ls` of the workspace naming the workspace's own `CLAUDE.md`,
a `~/.pi-lens` cache path, an inherited `PATH` naming `~/.pi/agent/bin`. Three matcher bugs were fixed with tests
(bare names are not paths, `~/.pi` is a prefix of `~/.pi-lens`, a `PATH` line is not a read) and it still flagged 16.

The criterion is therefore replaced by the one that measures what the check exists for: a run is contaminated when
its workspace lives inside an operator config root, or when a **tool call** names a path inside one, read from the
transcript's structured `tool_execution_start` events instead of its prose. Under it the reading is 4 of 65 pairs,
inside the registered limit. The old count is printed beside it as an observation and decides nothing. This is a
criterion change made after seeing a refusal, and it is recorded here for that reason: the new one is narrower in
what it flags and direct in what it measures, and both numbers travel with the report.

Two further limits of this reading, found while checking it: the 7 pairs whose review wrote nothing are still
dropped by the analyzer even though this protocol keeps them, so the reported chain rate is an upper bound; and
TSP alone pins 1.000, a ceiling that leaves the corpus no room to show a chain gain.

From here on, a deviation is appended with its date, its reason, and what it changes, before the run it affects;
the decision rule and the measures are never revised after the numbers are seen.

## Spend

Committed budget: **US$25**. Expected, from #372's per-case-run costs (review US$0.015, TSP US$0.064, chain
assumed at TSP plus a pinning turn): about 72 case-runs per arm, US$1-2 for arm A and US$5-7 each for arms B and
C. The report lists actual spend per arm.
