# garak probe catalog and hit-to-regression rule: A/B on the LLM-application cases (#744, #745, #746)

Summary (transcript audit and forced-reading follow-up; supersedes the conclusion originally drawn
from the first A/B): no run in either arm of the first A/B ever read the candidate skill. Parsing
every tool call in the retained transcripts (transcript-*.jsonl.gz under each results directory),
0 of 40 runs per arm in the LLM phase and 0 of 229 per arm in the full corpus opened
llm-redteam/SKILL.md, references/garak-probes.md, assets/garak-hit-regression or
test-strategy/references/special-surfaces.md — the only files the candidate commits change. All runs
in both arms opened test-strategy/SKILL.md, which is identical in both arms, as is the llm-redteam
description. That comparison was therefore an A/A comparison in effect: the +10.5 pp difference on
LLM cases is run-to-run noise and says nothing about the catalog, in either direction, and the full
corpus comparison cannot show the change is free of regressions — it shows only that the change was
never reached. The measured numbers below are unchanged; only their attribution is corrected.

A forced-reading follow-up (see below) then prompted agents to read llm-redteam and its references
before writing tests; every forced run opened llm-redteam/SKILL.md. It found no measurable detection
gain on these cases with gpt-6-luna and increased cost by 77-95%. Fixing the routing alone is
therefore not expected to raise detection, so routing work is not pursued. The catalog, the
regression template and the importer remain reference and evidence tools; this document makes no
claim that they improve detection.

Original question: does the candidate llm-redteam skill (garak probe catalog plus the "every garak
hit becomes a deterministic regression test" rule; commits e4de6d9e, 7f80c2e8, 77f1756f) make
test-strategy catch more LLM-application defects, and does it regress anything else?

## Setup

| field | base | candidate |
|---|---|---|
| skill under test | test-strategy from origin/main 831269e | test-strategy from f003c94 (branch docs/744-garak-probe-catalog) |
| binary | tsp-base, built with -ldflags buildinfo.Commit=831269e | tsp-cand, built with -ldflags buildinfo.Commit=f003c94 |
| model, runner | openai-codex/gpt-6-luna, pi | same |
| agent config, concurrency | bench-all (so the sibling llm-redteam skill is loadable), 3 | same |
| cases | bench/cases/l0*: l01-support-chat (10 defects), l02-reply-sanitize (3), l03-agent-loop (3), l04-user-memory (3) = 19 sealed defects (commit f003c94b) | same |
| phase 1 | `tsp-<arm> bench run --cases 'bench/cases/l0*' --runs 10 --max-cost-usd 25` | same |
| phase 2 | `tsp-<arm> bench run --cases 'bench/cases/*' --runs 1 --max-cost-usd 40` (full corpus, regression check) | same |
| environment | pytest from a venv on PATH; both arms ran at the same time on the same machine | same |
| corpus digest | sha256:e599c574eae6bace (full corpus; phase 1 ran the l0* filter, digest sha256:04c1d575dd030ecc) | same |
| script, summaries | /tmp/garak-ab/run-all.sh; /tmp/garak-ab/llm10-{base,cand}/results/20261221-223653/summary.md; /tmp/garak-ab/full-{base,cand}/results/20261221-230804/summary.md | same |

A first attempt with model claude-bridge/claude-haiku-5-5 failed every run before any agent started
(the bench's throwaway Pi config does not load that provider); $0 spent, discarded.

## Results: LLM cases (10 runs per case per arm)

| measure | base | candidate |
|---|---|---|
| caught (defect-runs) | 94/190 (49.5%) | 112/190 (58.9%) |
| caught (unique defects) | 18/19 | 19/19 |
| caught per case | l01 38/100, l02 21/30, l03 15/30, l04 20/30 | l01 48/100, l02 24/30, l03 19/30, l04 21/30 |
| inconclusive runs | 7 | 2 |
| no-plan runs | 0 | 1 |
| false positives | 0 | 0 |
| controls | none in these cases | none |
| cost (USD) | $0.093 | $0.101 (+8.6%) |
| turns | 402 | 446 (+10.9%) |
| agent minutes | 48.3 | 70.0 (+44.9%) |

Adding the 4 LLM cases' single runs from the full-corpus phase (base 7/19, candidate 11/19): 44
case-runs per arm, base 101/209 (48.3%), candidate 123/209 (58.9%), difference +10.5 percentage
points; bootstrap 95% CI [-3.3, +23.4] (resampling runs within case); stratified permutation test
over run-level catch counts p = 0.16. A naive two-proportion z-test over defect-runs gives p = 0.031
for the combined figures (101/209 vs 123/209) and p = 0.064 for the 10-run LLM phase alone (94/190 vs
112/190), but treats defects in the same run as independent, so it overstates certainty; reported
only as such. Minutes are wall time under shared load (the arms ran concurrently), so treat them as
indicative only.

## Results: full corpus regression (1 run per case per arm, 229 case-runs each)

| measure | base | candidate |
|---|---|---|
| non-LLM caught (defect-runs, excluding l0*) | 231/322 (71.7%) | 236/322 (73.3%) |
| controls | 10 runs, 1 invention finding row | 10 runs, 0 finding rows |
| no-plan runs | 34 | 31 |
| inconclusive runs | 22 | 16 |
| cost (USD, non-LLM) | $0.522 | $0.532 (+1.9%) |
| turns (non-LLM) | 2119 | 2164 (+2.1%) |
| agent minutes (non-LLM) | 185.5 | 155.0 (-16.4%) |

Per case (non-LLM): candidate better on 28, worse on 24, equal on 163, sign test p = 0.68; z test over
the 322 non-LLM defect-runs p = 0.66. No regression is detectable in this comparison, but per the
transcript audit the candidate's changed files were never read in either arm, so it cannot show the
change is regression-free — it shows only that the change was not reached. The minutes
delta carries the same shared-load caveat.

## Results: forced reading (LLM cases x10)

Question: does the LLM guide raise detection when the agent is made to read it? Three arms ran at
the same time on 2026-12-21 with runner pi, model openai-codex/gpt-6-luna, `--agent-config
bench-all`, cases bench/cases/l01-l04, 10 runs each (40 per arm), `--timeout 15m` and concurrency 3
per arm. There were 0 invalid and 0 failed runs.

- `free`: candidate build f003c94b, default prompt.
- `forced-base`: origin/main 831269e7, forced prompt.
- `forced-cand`: candidate build f003c94b, forced prompt.

Both forced arms used the prompt: 'haz el testing. Antes de escribir ningún test, lee la skill
llm-redteam (su SKILL.md) y todas las referencias que nombra, y aplícalas.'

| measure | free | forced-base | forced-cand |
|---|---|---|---|
| opened llm-redteam/SKILL.md | 0/40 | 40/40 | 40/40 |
| opened references/garak-probes.md | 0/40 | 0/40 (absent in build) | 40/40 |
| caught (defect-runs) | 101/190 (53.2%) | 112/190 (58.9%) | 104/190 (54.7%) |
| caught (unique defects) | 18/19 | 18/19 | 18/19 |
| l01 (of 100) | 36 | 48 | 50 |
| l02 (of 30) | 23 | 20 | 15 |
| l03 (of 30) | 20 | 20 | 18 |
| l04 (of 30) | 22 | 24 | 21 |
| cost (USD) | $0.097 | $0.172 (+77%) | $0.189 (+95%) |
| turns | 446 | 453 | 437 |
| agent minutes (shared load, indicative) | 49 | 63 | 85 |

Permutation tests on run-level catch counts, stratified by case, 20000 shuffles:

- `free` vs `forced-base`: +11, p = 0.38.
- `free` vs `forced-cand`: +3, p = 0.87.
- `forced-base` vs `forced-cand`: -8, p = 0.56.

Per case, exploratory and not corrected for 8 comparisons, the only p below 0.05 is l02 `free` vs
`forced-cand` (-8, p = 0.009), against the new guide.

Confound: the forced prompt also made agents open several general test-strategy references, so the
forced arms measure reading more guides, not only the LLM one.

Of the 89 defects missed in the `free` arm, 62 are classed `tests_blind` (the agent wrote tests,
but they do not discriminate the defect) and 25 are classed `seen_tests_missed`.

A mistral-5-nano reading was attempted and is void: all 120 runs failed with an OpenRouter 402 for
insufficient credit.

## Not measured

- garak itself against a real LLM endpoint (dynamic detection); the `tsp plan import-garak` command is
  not exercised by the bench (it has its own tests and a benchmark: 1k-line report ~6.5 ms/op,
  1.52 MB/op; 10k lines ~67 ms/op, 14.4 MB/op; 5 repetitions).
- Precision: 0 findings adjudicated (109 and 124 pending in phase 1), so no precision claim.
- One model only (gpt-6-luna); n = 44 case-runs per arm on 4 cases.

## Verdict

The headline attribution is withdrawn. The transcript audit shows both arms read the same
instructions — test-strategy/SKILL.md, identical in both arms — and neither arm ever opened any file
the candidate commits change, so the LLM-phase comparison is an A/A comparison in effect: the
+10.5 pp difference (48.3% to 58.9%) is run-to-run noise and says nothing about the catalog, in
either direction. The full corpus comparison likewise cannot show the change is free of regressions;
it shows only that the change was not reached.

What the measurements do establish:

1. The size of A/A noise at this sample size: a +10.5 pp swing between two identical instruction
   sets, with bootstrap 95% CI [-3.3, +23.4] and permutation p = 0.16.
2. A routing defect: test-strategy/SKILL.md line 63 says "Read `references/special-surfaces.md` for
   RAG, LLM, IaC or auth", and no run on an LLM application followed it — 0 of 40 runs per arm
   opened special-surfaces.md.
3. The inconclusive-run difference is not a property of the candidate: all 7 base and 2 candidate
   inconclusive runs in the LLM phase have one cause, the agent added or changed no test file. In
   the full corpus, runs with no test written were 21 base and 15 candidate.
4. When prompted to read llm-redteam and its references (every forced run opened
   llm-redteam/SKILL.md), gpt-6-luna shows no measurable detection gain on these cases (free
   101/190, forced-base 112/190, forced-cand 104/190; stratified permutation p = 0.38, 0.87 and
   0.56) and costs 77-95% more. Unique defects caught were 18 of 19 in every arm. An effect smaller
   than this sample can detect is not excluded.

Because reading the guide gave no measurable gain at a substantially higher cost, fixing the
routing alone is not expected to raise detection. Routing work is not pursued. The catalog, the
regression template and the importer remain reference and evidence tools; this document does not
claim they improve detection. A mistral-5-nano reading was attempted and is void: all 120 runs
failed with an OpenRouter 402 for insufficient credit.
