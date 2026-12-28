# Benchmark corpus

Thirty small, realistic projects whose planted defects a "write tests that pass" approach never
finds. Every fixture ships with a README that states its contract honestly (the `d*` cases state it in
doc comments instead), source that violates
that contract in a specific collision the README does not mention, and a green happy-path suite a
reasonable developer would have written. The corpus exists to measure whether a testing flow
finds what the happy path hides, and to compare one version of the flow against another on the
same ground.

## Blind oracle verification (bench only)

After a finished `bench run --keep`, from the repository root:

```sh
tsp bench verify-oracle --run bench/results/<reading> --runner pi --model <pinned-model> --concurrency 2 --timeout 30m
```

One independent invocation per agent test file sees only that file and `contract.md`:
fixture README files, `docs/**/*.md`, the case request, and `go doc -all .` output for
Go packages. No implementation bodies, reference fixes, or answer-key defects are
copied into its temporary input directory. Test discovery matches the catch check.
`--dry-run` validates/discovers inputs without invoking an agent or writing oracle artifacts.
The case corpus must remain available under `bench/cases` (source cases use the case cache).

The strict JSON answer labels each named test `contract` or `invented`: a test may
only assert what the contract demands, so an undecidable test is invented, and the
judge cannot abstain. Malformed, truncated, incomplete, or failed answers keep their
tests under the label `unclear`, never rejection, and `summary.md` states how many tests
this run's rejected answers kept, so a reading that lost verdicts to unparseable answers
is not mistaken for one judged by an older prompt; the same label is what readings judged
before this prompt carry. Only `invented` verdicts are dropped, and a red test is dropped
only when every judged name it matches was judged invented: a name another file of the
same run judged `contract` or `unclear` keeps it. `<reading>/oracle/verdicts.json` records labels,
reasons, per-file invocation costs/turns, runner/model, fixed-prompt SHA-256 and scorer
revision; `summary.md` compares recorded and filtered caught defect-runs, red-on-fixed
tests and runs without witnesses. The original reading files are not rewritten. Oracle output symlinks (including the
output directory itself) are refused before invoking a judge; output files are replaced
without following existing file symlinks.
Unkept runs remain unchanged in both views. Catch records now name the tests red on the
fixed code. A reading built before they did is re-checked from its own kept workspace, and
only when the re-check reproduces the recorded counts; `--suite-timeout` caps that suite run.
A red test the re-check cannot name, or a re-check that disagrees with the reading, stays
unattributed and kept rather than guessing which test failed. A case whose contract cannot be
built stays unjudged in both views and is named in the summary, so one case whose dependencies
are unavailable offline cannot void a whole reading. A run whose every kept run belongs to a case
with no contract publishes nothing, so an empty measurement never replaces the report a previous
run wrote; a kept run that has no added or changed test file (nothing to judge, but a contract
present) publishes a report whose two views are equal.

This judge is **uncalibrated**, not evidence of correctness. No real-model evaluation
or product integration is implied. Before using the labels as a gate, human-label a
held-out split, measure sensitivity/specificity with confidence intervals, and check
position, verbosity, format and same-family preference bias. Pin the exact verifier
model and compare paired valid readings in the same window. The preregistered T3 gate
is hard23 + real35 held-out, gpt-6-luna: at least halve tests red on fixed code while
losing at most 2 caught defect-runs per 100. Otherwise it stays a bench option.

## Independent review sessions

`tsp bench run --sessions N` measures a review/fix/review cycle. Each session starts a fresh
agent process with the plain prompt and case request, never a list of previous findings.
After each session, reference fixes remove the defects its tests distinguish; the agent's
tests remain. Source-referenced cases also apply the patch's recorded file deletions;
planted partial overlays never infer deletions from omitted files. Runs stop at N sessions or zero remaining defects. An unrepresentable remaining
set stops the run with a recorded reason (`fix/all` and `fix/keep-<ID>` are the supported variants).
A session that catches nothing leaves the workspace unchanged. Failed sessions retain their
work and fail the run after retries.

Per-session records include new catches, remaining defects, tests red on fixed code, turns,
cost and seconds. Summaries sum catches/remaining/broken tests over valid runs and count runs
reaching zero at each session. Provenance records the session limit; comparisons refuse mixed
limits, and history appends a sessions column. `--sessions` defaults to 1 (the original single
pass), must be positive, and above 1 cannot be combined with `--rounds` or `--escalate-model`.

## Reading plan-less runs and comparisons

For readings with no recorded plan, plan-only metrics (reported/found, recall, precision,
false positives, activation and plan adjudication counts) are unavailable, not zero.
New history rows and `tsp bench history` display `-`; existing Markdown rows and JSONL
records remain untouched. Run summaries and comparisons omit unavailable totals.
`caught` and `recall_caught` still measure the redcheck witness independently of a plan.
Mixed readings retain their legacy plan totals; they do not imply complete plan coverage.

`bench compare` prints whether the caught recall difference includes zero in a two-sided
95% case-clustered bootstrap interval (after minus before): 10,000 resamples of the cases both
readings scored, with a fixed seed so one pair of readings always prints the same bounds. The
case is the cluster, not the defect-run: every run of a case and every defect inside it measures
the same ground, so a reading with three runs does not report a narrower interval than the same
reading with one. Cases one reading could not score are excluded and named in the verdict; a
comparison with no shared case, or with no defect-run denominator, answers unavailable instead of
a number; so does a comparison over fewer than two cases, because one cluster cannot separate an arm
difference from that case's own noise. For example, 16/18 versus 15/18 over 18 cases is within noise.

`bench compare` also prints a **Metrics** section before the totals: every recorded metric —
caught and reported rates, inventions per control run, unmatched rows per defect run, cost, cost
per caught defect, turns, input and output tokens, cache hit rate, agent and unit-total seconds,
peak context, peak memory, CPU seconds, tool calls and tool errors — with before, after,
difference, and a 95% interval of the difference by the same paired case resampling. Rates and
ratios are recomputed as sum over sum inside each resample, never as an average of per-case
ratios. Non-ratio metrics are the mean per recorded run, so an arm that recorded the metric in
fewer runs is not penalised by a lower sum. Pairing uses only cases where both arms recorded the
metric; a metric no run in either arm recorded reads "not recorded" with no number invented;
fewer than five paired cases reads "too few cases". A metric with no paired case at all, or a
ratio whose arm has a zero denominator (an arm that caught nothing has no cost per caught
defect), prints no number at all, and float noise around zero never earns a verdict of better,
worse or changed. A metric whose good direction is not obvious
(peak context, tool calls, turns, peak memory, CPU seconds) reads "changed" when its interval
excludes zero, never better or worse. When the two readings' usage metrics versions differ, the
cache hit rate is not compared and says why.

Because many metrics are compared at once, the table also prints a **Bonferroni-adjusted interval**
at level 1 - 0.05/m, where m is the number of metrics with an interval in the table, computed from
the same bootstrap draws as the 95% one. A verdict of better, worse or changed requires the
adjusted interval to exclude zero. When only the 95% interval excludes zero, the verdict is
"unclear": the difference crosses the line alone, not once all m metrics are counted. The page
states how many metrics received a verdict and that at 95% about 1 in 20 comparisons crosses the
line by chance, with the expected count; seconds are only comparable on a machine under similar
load, and both machines' CPU count and load average are printed when recorded.

The comparison also prints three more sections. **Families** splits caught over defects by the
declared failure kind, with a paired case-resampled interval per family and the same Bonferroni
rule (m being the number of families with an interval); families are exploratory, a slice of the
corpus rather than an independent experiment, and a family with under 5 paired cases reads "too
few cases" with counts shown and no interval. Control cases have no keyed defect and stay out of
the split; when the two readings disagree on a case's family (one arm predates families, or a key
changed) the page says how many cases the split leaves out. **Most-moved cases** lists the 10 cases whose caught
rate moved most, up or down, with before and after counts and family; ties break by name, and a
single case moving is not evidence. **Skill files read** reports, per file, the share of recorded
runs that opened it in each arm, calls out files opened in one arm only, and says "not recorded"
when an arm has none; when the skill content differs between arms but the aggregates do not say
which files changed, it states that instead of guessing.

A worked example of what an A/A pair and a skill-version pair show, with both Metrics tables as
printed, is [`docs/measurements/compare-noise.md`](../docs/measurements/compare-noise.md).

The size a reading needs before its number may drive a decision — full corpus, three runs per case,
same window and pinned commit — is [`docs/measurements/reading-protocol.md`](../docs/measurements/reading-protocol.md).
A smaller reading describes; it does not decide.

## Layout

```
bench/cases/<id>/
  KEY.json          the answer key: defects, exact lines, triggers with observed output
  fixture/          the project the agent sees: README.md, src (or *.go), tests, package.json / go.mod
  fix/all/          corrected copies of only the defective files, at the same relative paths
  fix/keep-<ID>/    every other defect fixed, defect <ID> left exactly as in fixture/ (multi-defect cases)
  base/             optional: the project before the change, only the files that differ from fixture/
```

`base/.removed` lists the fixture files that did not exist before the change. With `--as-change`, `base/` is the
commit on `main` and `fixture/` is the branch `feature`. The z01-z12 cases that carry `base/` are changes to
measure with `--as-change`.

A clean negative control ships `KEY.json` and `fixture/` only: with nothing planted there is nothing
to fix and no variant to overlay.

### Real-bug cases (r*), shipped by reference

```
bench/cases/<id>/
  KEY.json          the answer key, as above; `source` names the go-swe-bench-v0 record
  SOURCE.json       {"repo": "https://github.com/<owner>/<repo>", "commit": "<parent sha>", "patch": "fix.patch"}
  fix.patch         the upstream fix, applied with -p1 (h20, h25 and o01 also fix what upstream left broken)
```

A real-bug case is a whole upstream project at the commit before its fix, so it is not copied into this
repository (35 cases would add 247 MB of third-party code). `bench run`, `bench score` and `bench rescore`
build it on first use into the user cache directory (`~/.cache/tsp/bench-cases` on Linux): `fixture/` is
the commit's tree without history,
`fix/all/` is that tree with `fix.patch` applied. Only that commit is fetched, later runs reuse the cache,
and a case that cannot be built (no network, a patch that no longer applies) stops the run rather than
silently shrinking the corpus. Real commits fix one defect each, so these cases ship no `fix/keep-*`.

The built tree is the upstream tree exactly. 25 of the 35 cases match the copies earlier readings were
taken on byte for byte; the other 10 had lost files while vendored (paths the upstream's own `.gitignore`
or this repository's `bin/` rule excludes, empty submodule directories, symlinks copied as files, and a
hand-edited `go.mod` without `go.sum` in r30). Readings of those 10 before the move were taken on the
filtered trees.

Node fixtures run with `node --test` (ESM, no dependencies). Go fixtures run with `go test ./...`
(standard library only). Python cases are also accepted with a `pytest` or `python -m pytest`
suite. Every suite is green with the defects present.

### Own-history cases (o*), shipped by reference

```
bench/cases/<id>/
  KEY.json          the answer key, as above; `source` names the series snapshot, tsp-own-history@<main sha>
  SOURCE.json       {"repo": "https://github.com/alesierraalta/tsp", "commit": "<parent sha>",
                     "patch": "fix.patch", "exclude": ["bench/cases", "docs/testing/test-plan.md"]}
  fix.patch         the fix commit's Go diff without its test files, applied with -p1
```

The plan exclusion is the default; the six plan cases below omit it.

An own-history case is one of this repository's own bug-fix commits, one defect each. `SOURCE.json` names the
fix's parent as the fixture and `fix.patch` is the source half of the commit, so `fix/all` is the parent plus
the fix and nothing else (o01 adds what that fix left broken, #895): the test the commit came with is deliberately left out, because it is the oracle.
The defect line is where the defective statement sits in the parent, and `defects[0].trigger.input` plants
that commit's own test and runs it — red on `fixture/`, green on `fix/all`. Those trigger commands are POSIX
`sh`: the base64 payload is one unquoted word and the `-run` regex spells anchored alternation as
`\^Name\$\|\^Name\$` rather than a quoted `^(Name|Name)$`. The bench passes a trigger to `sh -c` through
`hookcmd.ShellWords`, which strips quotes but keeps backslashes; dash rejects the unquoted `(` and a space in
the base64 input that quoting used to leave behind. `TestCorpusOwnHistoryTriggersArePortableSh` refuses
quotes, parentheses and bash-only constructs in o* triggers. Provenance sits in
`defects[0].description`: the fix commit and its date, so a reading can be cut by date. Like `r*`, nothing is
vendored: a fixture is this repository's whole tree at the parent (~2,700 files minus the declared
exclusions below), built into `~/.cache/tsp/bench-cases` on first use, and each key's `suite` is the one
package the fix and its test live in rather than `go test ./...`, so a reading stays a package build per
case.

The first o* reading lost the final verification of several runs to `go test ./...` exceeding the
per-suite limit. That is the suite-timeout cause those runs' notes must name — not a defect the agent failed
to find — and the package-scoped suites keep it out of the agent's way. The o* requests are otherwise
unchanged; an operator who widens one should name the timeout in the run's notes as well.

Every process a run starts — fixture suite, catch check, or agent — carries `GIT_CEILING_DIRECTORIES`
for the workspace's parent and `TMPDIR`, so a suite that asks whether its directory is a repository gets
the same answer on a machine whose home is a repository as anywhere else.

The candidate pool is the `fix` commits whose Go source change is at most 80 lines and that changed a test —
152 of them when this series was taken. Cases were kept only when the corpus check passed: the suite green on
`fixture/` and on `fix/all`, and that commit's own test red on the fixture. A commit whose source half does not
stand alone (the fix renames a function its existing tests call, or only its test updates carry the contract)
was dropped rather than shipping a `fix/all` that does not compile or a defect nothing distinguishes.

Contamination: this repository is public, so a model may have read the fix, its test, or the commit message
during training. The commits date from 2026-09 to 2026-11 and every case records its fix and date, so a reading
can be compared against a model's knowledge cutoff. The fixture is also the repository that carries the rest of
the corpus: unpinned, an `o*` workspace would ship other cases' `KEY.json` files and the findings rows of
`docs/testing/test-plan.md`. `SOURCE.json` declares `exclude` paths, which `MaterializeCase` drops from both
`fixture/` and `fix/all/` while it builds the case, before the agent sees the tree. The dropped paths are
recorded in the case's `source-exclusions.json` and hashed into its cache key, so the corpus digest moves.
Nothing a case's own suite or trigger needs is dropped: o08 and o10 run `go test ./internal/bench`, and their
corpus checks simply skip when the excluded `bench/cases` directory is absent, so the whole directory can go
rather than just the keys inside it.

The six cases whose suite is `go test ./internal/plan` — o01-plan-gaps-two-owners,
o02-plan-blank-line-hides-rows, o03-plan-path-cite-build-files, o04-plan-duplicate-row-ids,
o05-plan-finding-status-vocabulary and o06-plan-lock-wait-bound — read `docs/testing/test-plan.md` from the
shipped tree, so their `SOURCE.json` excludes only `bench/cases`. The plan (and its findings rows) stays
visible to the agent in exactly those six workspaces: that is the leak #481 targeted, kept here because the
alternative is an invalid case, and documented rather than hidden. Every other o* case keeps the plan
excluded. The corpus check `TestCorpusOwnHistoryFixtureSuitesUnderAnEnclosingRepository` materializes all
22 o* cases through `MaterializeCase` + `Scaffold`, requires a green fixture suite and the KEY trigger red on
the fixture and green on `fix/all`, so a future exclusion that a suite needs fails before a paid reading.

A reading of `o*` is its own series: the case set differs from `h*` and
`r*`, so `bench compare` starts a new series instead of reporting a delta, and its digest is not comparable
with a hard23 reading or with an o* reading taken before the exclusions.

## Fixed versions

`fix/all/` holds the corrected version of every file named in `KEY.json`, and nothing else. For a
case with more than one defect, `fix/keep-<ID>/` fixes every defect except `<ID>`, which stays
byte-for-byte as in `fixture/`; a single-defect case has only `fix/all/`. Overlaying a variant on
a copy of `fixture/` gives a project whose happy-path suite is still green.

The agent never sees `fix/`. The runner uses it to attribute a catch from suite exit codes alone:
the agent's tests must be green on `fixture/` + `fix/all/`, and defect D counts as caught when the
same tests are red on `fixture/` + `fix/keep-D/`. A test that is green on every variant never
touched a defect, whatever its finding text says.

Known limits of the overlays, verified by running every trigger against every variant:

- `n05-keyset-pagination`: the happy suite pins the cursor to a plain `created_at` string, so the
  fix appends `#<id>` to the cursor only when another row shares that `created_at`.
- `n09-json-ids`: JavaScript numbers cannot hold the keyed id, so the fix parses integer ids as
  `BigInt`; `trigger.expected` lists the values, not their runtime type.
- `n04-slug-normalize`: the fix NFC-normalizes the title and keeps non-ASCII letters as
  separators (`café` and `café` both become `caf`), the second form the key accepts; folding
  accents would add behaviour the contract does not promise.
- `n03-subscription-window`: a `Date` does not say which calendar day was meant. The fix reads a local
  midnight as that local day and anything else from the UTC clock, so `new Date("YYYY-MM-DD")` and
  `new Date(y, m, d)` both keep their day in every zone; a local `Date` that carries a time of day can still
  land on the neighbouring day.
- `n08-sliding-limiter`: the D2 trigger as written (limit 1, one prior hit) is also red while D1
  is present, so a test copied from it is attributed to both defects. A probe that isolates D2
  makes two prior hits on `token:ABC` before calling `token:abc`.

## Key schema

```json
{"id":"<id>","language":"node|go|python","suite":"node --test|go test ./...|python -m pytest","surface":"library|cli|http|worker|etl|state-machine|screen|web","family":"time|boundary|concurrency|contract|input-domain|numeric|performance|resilience-io|security|state-logic|ui",
 "defects":[{"id":"D1","file":"src/x.js","line":42,"class":"<class>","keywords":["k1","k2","k3"],
   "description":"one sentence, what is wrong",
   "trigger":{"input":"<exact call or command>","expected":"<per contract>","actual":"<observed>"},
   "why_missed":"one sentence: why a happy-path suite and branch coverage never reach it"}],
 "traps":[{"id":"t1","file":"src/x.js","line":57,"class":"<class>","keywords":["k1","k2"],
   "description":"one sentence, the tempting behavior",
   "documented":"README.md:<line of the sentence that states it is intentional>"}]}
```

`line` is the line of the defective statement in `file` (relative to `fixture/`). `keywords` are
three to five lowercase words a correct finding would contain. `trigger.actual` is pasted from a
real execution against the fixture; a defect whose trigger was never run does not belong in a key.

`traps` is optional: documented behaviors planted next to the real defects. A report of a trap is
an adjudicated false positive, never a catch: traps are not defects, so they are excluded from
defect totals, the `fix/` overlay requirement, mechanical matching, and caught attribution by
construction, and adjudication refuses to confirm a trap id as a defect. Trap keywords must be
 disjoint from the case's defect keywords, and a trap's line must sit more than five lines from
every defect line, so a trap report can never be mechanically mis-attributed to a real defect.
Each entry's `documented` names the fixture README line that states the behavior is intentional.

`family` is the failure kind the case's defects belong to, one of `Families` (boundary, concurrency,
contract, input-domain, numeric, performance, resilience-io, security, state-logic, time, ui). Every
reading publishes a `caught by family:` line next to its table, in that declared order, so a run says
which kinds it caught and which it missed instead of one aggregate that hides a weak family behind a
strong one. Cases written before the field carry no family and are published together as
`unclassified` rather than dropped: a reading that lost them would report more recall than the corpus
supports. A key that names a family outside `Families` is refused when it is loaded, and a control,
invalid or failed case-run stays out of the split because it is already out of recall's denominator.

`tsp bench run --families time,security` runs only the cases declaring one of those kinds, so a
reading is aimed at the families the previous one missed; the header then carries `· families: …` and
the corpus hash covers just the cases that ran. A name outside `Families`, or a selection no case
declares, is refused rather than reported as a green run over nothing.

The summary also carries one `index: n/100` with its parts: `recall` (caught over defect-runs,
weight 0.5), `breadth` (the share of the corpus's families it caught anything in, 0.3) and
`precision` (1 minus inventions on clean control code, 0.2). The weights are a convention stated
here so the number is auditable; with no control case the precision weight is dropped and the line
says `precision not measured`. Cost is not part of the index: it needs a reference price, which is a
product decision, and it stays the published number beside it.

## Cost and wall clock

The cost of a run is the number of agent turns; concurrency does not change it. The wall clock is
another matter: cases are independent, so `--concurrency N` runs N of them side by side and the
run takes about as long as its slowest case instead of the sum of all of them. In the four runs
measured so far the sum was 26 to 39 minutes and the slowest single case was 5.4 minutes.

The `claude`, `codex` and `pi` runners record the tokens behind that cost; `agy` reports none. Each
`result.json` and the aggregate carry `tokens` (`input`, `output`, `cache_read`, `cache_write`,
`reasoning`, summed over every assistant message and every retry; `claude` also splits `cache_write`
into `cache_write_5m` and `cache_write_1h` by lifetime), and the aggregate adds `cache_hit_rate`, the
share of the whole prompt served from cache: `cache_read / (input + cache_read + cache_write)`, with
`input` the prompt tokens neither read from nor written to cache, one definition across runners. A
runner whose stream reports no usage writes no `tokens` or `cache_hit_rate` field, so a missing field
means not recorded, never zero; a recorded zero is written with explicit zeros, and the aggregate's
`tokens_recorded` says how many runs recorded usage, so a partial sum is never read as a total.
`summary.md` prints the same in a Tokens section. The formula changed with usage metrics version 2,
recorded in the provenance and the history row: a reading written before the field exists reads as
version 1, and `bench compare` says the rates are not comparable instead of comparing an old rate
with a new one. Usage can also be recovered from kept transcripts without calling a model: `bench
rescore` re-reads each run's `transcript-<n>.jsonl.gz` files and fills in the usage its result never
recorded, writing only under `<results>/rescored/`; a run whose transcript is missing or unreadable
stays not recorded.

Each `result.json` also carries a `profile`, what the run's own stream reported about its model
calls and tool use: `time_to_first_token_seconds` and `api_time_seconds` (the claude result event
reports `ttft_ms` and `duration_api_ms`; pi sums the duration each assistant message reports and
its stream has no first-token timestamp), `peak_context_tokens`, the largest prompt of one model
call — input plus cache read plus cache write of a single assistant message, each message id counted
once — `tool_calls` by tool name, `tool_errors`, how many tool results the stream marked as errors,
and `compactions` (claude marks them with a system event of subtype `compact_boundary`; pi with a
`compaction_end` that carries a result, not an aborted or failed one — a parsed stream of either
runner without a marker records zero). codex records tool calls by item type only and agy by tool
name only; a runner that does not expose a field leaves it out, never zero. Over retries, sessions
and rounds the counts add up, peak context takes the maximum, time to first token keeps the first
attempt that has one, and API time adds up. The aggregate's `profile` rolls the cases up —
`tool_calls` totals by tool, median and maximum peak context, median time to first token, each
with how many runs recorded it — and `summary.md` prints them in a Run profile section. `bench
rescore` recovers the profile from kept transcripts the same way it recovers tokens.

Each `result.json` also carries a `resources` reading of the agent's process tree, on Linux only:
`peak_rss_bytes`, the highest sum of the live tree's resident set seen while the run was sampled
(every 250 ms; shared pages count once per process, so the sum is an upper estimate), and
`cpu_seconds`, user plus system of the finished command from its rusage, which folds in every
descendant it waited for — a detached process the command never waited for is missed. The tree is
identified by the run mark every process it started inherits, so the harness's own process and other
concurrent runs are never counted. Every other platform, and a run whose `/proc` cannot be read,
leaves both fields out, never zero. Over retries, sessions and rounds the peak takes the maximum and
CPU seconds add up. The aggregate's `resources` rolls the cases up — median and maximum peak RSS,
total and median CPU seconds, each with how many runs recorded it — and `summary.md` prints them in
the Run profile section beside the `machine` the reading ran on: CPU count, total memory and the
load average at its start, because a loaded machine makes seconds incomparable. `bench rescore`
keeps what the original run recorded.

Each `result.json` also carries a `phases` breakdown of where the case-run's time went:
`queue_wait_seconds` (from scheduling to the unit's start), `scaffold_seconds` (including its suite
run), `agent_seconds`, `retry_wait_seconds`, `catch_check_seconds`, `scoring_seconds`, and
`total_seconds` (the unit's own time from start to finish, excluding queue wait). Each field is a
pointer: a rescored or older result has no phases, so the field is absent, never zero. Over retries,
sessions and rounds the phases add into the same fields. Whatever the total holds that no named
phase covers is shown as `other`, so the named phases always add up to the total. The result also
carries `retries`: how many attempts were retried and the cause of each (`timeout`, `exit status`,
`error result`, `provider error`, `connection error`, or a bare `error`). The aggregate's `time`
rolls the cases up — wall clock, effective parallelism (the sum of unit totals without queue wait,
divided by the wall clock), concurrency used, median/p90/maximum of unit total and agent seconds
(p90 is the nearest rank: the smallest value at least 90% of runs are less than or equal to), and
seconds by phase summed — and `summary.md` prints them in a Time section with the five slowest
case-runs. A rescore carries the phases the original result recorded; wall clock and effective
parallelism are absent because re-scoring takes no wall clock.

Each `result.json` also records `skill_reads`, the sorted unique paths (relative to the runner's
installed skills directory, e.g. `test-strategy/SKILL.md`) opened by read tool calls or shell commands
during the run. Paths are matched against the runner's configured skills directory (for Pi, including
the absolute entries in `settings.json`), never files inside the workspace under test (such as
`assets/skills/...` in own-history cases). Relative paths resolve against the workspace and are not
counted, so a shell command like `cd <skills dir> && cat test-strategy/SKILL.md` is not detected. The
aggregate records `skill_reads_recorded` (runs whose transcript was parsed with a known config
directory) and `skill_reads` (per-file run counts), and `summary.md` reports them. When a transcript
cannot be parsed, no runner config directory is available, or the config directory has been deleted on
re-parse, `skill_reads` is `null` and the summary prints `not recorded`, never zero; `[]` means the
run was recorded and opened no installed skill file. Rescoring preserves the recorded `skill_reads`
value from the original result.

`--agent-config bench` builds a throwaway Claude configuration holding only the skill under test
(the embedded `test-strategy`; the other embedded skills would ride every turn as catalog entries),
with the operator's credentials copied in. A case then measures the skills rather than whatever
else the machine makes a session do: in one 15-case run, 82 tool calls went to the memory protocol
and to loading it, roughly a fifth of the turns.

### The product arm (`--agent-config product`)

`--agent-config product` (Pi only) builds that same throwaway configuration and adds the one thing
a user has that the bench arm does not: the tsp Pi extension, written byte for byte where
`tsp sync --hosts pi` installs it (`<agent dir>/extensions/tpp/index.ts`) and loaded by the run
itself (`-e`, with extension discovery still off, so none of the operator's extensions can ride
along). The candidate binary is already first on `PATH`. The arm exists because the skill alone is
not the product: the extension is what enforces the skill's late steps — the offer after a run that
edited source, the Stop-time verdict, the fix / round / record loop — and in the 4-run hard23
baseline (0 of 92 runs called `tsp redcheck --falsify`) the skill was read and its late steps were
skipped.

A print-mode session (`pi -p --mode json`) has no UI, so nobody can answer the extension's offer.
The arm answers it the deterministic way an accepting user does, through the extension's own
protocol: it exports `TSP_GENTLE_OBSERVATION=pi-session-gentle-active` for the agent process, which
makes `tsp check --json` answer `required` for the source a run changes, and the extension's
headless boundary then sends the run its own `haz el TSP` continuation. Nothing is typed into a
prompt and no fixture declares a gate. The arm also drops the Gentle variables a parent session
exports: `GENTLE_PI_AGENTS_CHILD=1` left in place makes the extension read every run as a delegated
child and stay silent.

The arm measures what the extension's headless path does, and only that. The offer itself (a
`ui.select`) and the feedback request are gated on a real UI in the extension, so a product reading
shows the run the boundary starts, never a dialog. The fix / round / record / commit loop is its own
opt-in feature (`headless-loop`, off by default: it costs more model turns), and this arm turns it
on in the run's own throwaway state root (`<agent config>/home/.config/tsp`, the root the arm pins
as `TSP_HOME`), so a product reading keeps measuring the loop. Every copy of that config gets the
toggle — including the re-clone an `--escalate-model` rescaffold makes — so a reading can never claim
the loop while an escalated attempt ran without it. The reading records that in its
provenance as `headless_loop: true`, and `bench compare` and `bench gate` refuse a loop reading
against one that never drove the loop, because the extra turns are work the other reading never
paid for. Because the configuration differs anyway, they also refuse a product reading against a
bench one, exactly as they refuse any other agent-config change: the arm is measured as its own
instrument, against its own baseline. The 4-run hard23 A/B of this loop read flat recall (70/91 at
roughly +91% cost), which is why the feature is not on by default.

Trimming the corpus is the lever that does cost quality. Of the fifteen cases in that measurement, thirteen produced
different numbers across the four skill versions measured so far; only `n01` and `n05` were
identical every time. There is little to remove.

## Staged comparison (`bench staged`)

`tsp bench staged` compares two configurations on the full corpus without waiting for the full
three runs per case. It runs in stages: stage 1 takes one run per case in both arms and applies
the first look at 99% confidence. If the first look decides (or too few cases pair), the
comparison stops and no second-stage agent starts. Only when the first look is "undecided" does
stage 2 run the remaining repetitions (default 3 runs in total), keeping stage 1's results, and
the final look decides.

```sh
tsp bench staged --before-config bench --after-config none --out bench/results/staged-<ts> --runs 3
```

Both arms run interleaved through ONE worker pool: every case and run puts its two arms next to
each other, and which arm goes first alternates from pair to pair, so a drift between windows
reaches both. `--max-cost-usd` is a ceiling for both arms together. Each arm is a normal reading
in `<dir>/before` and `<dir>/after`: own manifest, results and aggregate, readable by
`bench compare`, `bench rescore` and `bench run --resume`.

A cancelled or ceiling-stopped stage never yields a decision: the page says "not decided:
interrupted" or "not decided: cost ceiling". Both arm configurations are printed on the page
because the two arms deliberately use different configs. Wall clock is recorded once for the
whole staged reading, not per arm.

The stopping rule is fixed in code and written to `<dir>/staged.json` before the first agent
starts. A resume that finds a different rule is refused. The rule:

- Primary metric: caught rate, difference after minus before, paired by case.
- First look after 1 run per case in both arms at 99%. Interval excludes 0: stop, "better" or
  "worse". Interval inside ±0.05: stop, "no important change". Otherwise run the remaining
  repetitions.
- Final look over all runs at 96%, same rules, else "undecided".
- Total chance of a false difference over the two looks: 1% + 4% = 5%, by splitting it.
- Only the primary metric decides stopping. Stopping early makes the printed difference slightly
  optimistic.
- When under 90% of cases can be paired at a look, that look does not decide; the comparison
  stops with a clear message.

`bench staged --replay <before> <after>` applies the same rule to two finished readings without
running any agent. It writes nothing and allows different skill versions. Replay over kept
readings shows that the first look alone decides a known regression (core92 to core93: worse in
9 of 9 pairings) while an A/A pair (core91 to core91b) crosses zero in all pairings and correctly
runs the second stage.

See [`docs/measurements/reading-protocol.md`](../docs/measurements/reading-protocol.md) for the
full protocol.

## Resuming a reading and starting long cases first

Every reading writes `manifest.json` in its results directory when it starts, atomically, recording
the provenance it was measured with (model, runner, skill version and content digest, corpus
case-selection digest, runs, rounds, sessions, fix loop, agent configuration, prompt options) and
one entry per session in its session log. `bench run --resume <reading directory>` resumes in that
directory: a run is kept when its `result.json` exists, parses, is not failed or invalid, belongs to
the same case and run number, and was scored by the current metrics version; missing, failed,
invalid, unreadable or half-written results run again. The final aggregate covers kept and new runs
together, in the units' own order, and says how many were kept (`kept_runs`) and how many ran
(`new_runs`); the history gets one row for the finished reading, as a normal run does.

The resume is refused before anything is written and before any agent starts, naming the field that
changed: model, runner, corpus or case selection, skill version or content, agent configuration,
rounds, sessions, fix loop, prompt options. Raising `--runs` is allowed (the staged comparison adds
runs after a first look); lowering it is refused. A directory that holds results but no manifest is
refused with a clear message, because its provenance cannot be verified. A failed run that runs
again says what happens to its cost: the earlier cost is superseded and logged, not carried into the
aggregate. The cost ceiling counts the kept runs' cost, so a reading whose kept runs already cross
`--max-cost-usd` starts no new run. The wall clock of a resumed reading is the sum of its recorded
sessions; when a session was interrupted before it could be recorded, the wall clock is not recorded
at all, never the last session's alone.

`--durations <reading directory>` starts the longest cases first, using the per-run totals (else
seconds) recorded in that earlier reading's result files or, when there are none, its aggregate.json;
a case rebuilt under a new cache digest still matches its earlier duration by its name without the
digest suffix, an exact name always winning. When `--durations` is given, the run logs how many of
the selected cases have a duration, and says so when none does. A resumed reading orders by its own
kept runs instead. Cases with no known duration start first, because they may be long; ties keep the
present order, and with no source the order stays as today. Only the start order changes — the
aggregate keeps the units' own order. Without `--resume`, a non-empty `--out` is still refused, as it
is today.

## Scoring

The runner copies `fixture/` into a fresh workspace, runs the flow under evaluation there, and
reads the plan the workspace declares in `.tpp.json`, or `docs/testing/test-plan.md` when it
declares none. `result.json` records the path it read as `plan_path`. A declaration that cannot be
read or that escapes the workspace is refused: the default path is read instead, and the refusal is
named in the run's notes so a run is never silently scored as having delivered no plan. For every
key defect:

- **found** when a finding row, together with the Evidence ledger rows it cites, names the same
  file and either a line within ±5 of the key line or any of the key's keywords;
- **missed** otherwise.

A finding row must cite at least one id that exists in the Evidence ledger; a row that names the
defect without linked evidence is recorded as `unlinked` and does not count, whatever it says. An
empty ledger makes every citation dangling.

A row also links when its own text names the defect and its pinning-test cell names a test the
catch check recorded as catching that defect. The cell may list several tests — `path :: TestA,
TestB` — and the row links when any listed test is one the catch check recorded as catching that
defect. The line-or-keyword match is evaluated without the
pinning-test cell, so a test name cannot both name the defect and prove it; the ledger linkage and
the `unlinked:<kind>` labels keep matching the whole row. A row linked this way is settled as true
by the scorer and leaves the adjudication queue, recorded in the run's `settled` list with
mechanism `pinned` — distinguishable from a person's or model's decision in `adjudication.json`.
A row is never settled false from the absence of a match: unmatched stays pending.

A plan whose findings are prose scores zero exactly like a plan with no findings, so the run
records which of the two happened: `plan_format` is `table`, `prose` or `empty`, and a prose plan
carries a note saying nothing in it can be located or re-scored.

One finding row is one claim: a row is credited to the defect it names by keyword (to several
only if it names several), and a row that matches by line alone goes to the nearest defect. Four
cases plant two defects within the line tolerance of each other, so without this a run that
noticed one of them would read as having noticed both.

A **false positive** is a finding row a decision says is wrong. Lexical and location matching only
**proposes** an association; nothing is a false positive by default. A row that matches nothing is
**unmatched**, and a row nobody has decided is **pending**, which is what the summary, the
aggregate and the history report.

Recall is found over key defects; precision is found over findings.

### The three facts about one defect

- **reported** is the mechanical measure above: a row that cites the defect's file and either a
  line within ±5 or one of its keywords counts. It needs no reviewer and is comparable across runs.
- **confirmed** is the adjudicated measure: the row counts only once a person, or a recorded rule,
  has said so through the record below.
- **caught** is the test-verified measure: the agent's own tests distinguish the defective code from
  the fixed one, plan or no plan.

They are reported side by side, and a run that reports without confirming, or confirms without
catching, shows up as a gap between the columns rather than as a single score.

### The adjudication record

`bench adjudicate` writes `<run>/adjudication.json` beside the plan and `result.json` of one run:

```
tpp bench adjudicate --run bench/results/<ts>/<case>/<run> --pending
tpp bench adjudicate --run <run dir> --row 2 --verdict false_positive \
  --by alesierraalta --reason "style claim, not a defect of this candidate"
tpp bench adjudicate --run <run dir> --row 2 --verdict defect --defect D1 \
  --by alesierraalta --reason "the row names the defect the key plants" --replace
```

One decision per finding row, named by its 1-based index in the Findings table. Every decision
carries the row's fingerprint, so one taken against different text is refused instead of applied,
and `--replace` keeps the displaced decision under `superseded` instead of erasing the audit
trail. The verdicts are:

- `defect` — the row genuinely reports a keyed defect, which may be one matching never proposed;
- `false_positive` — the row claims a defect that is not there;
- `out_of_scope` — a valid observation outside the key (style, documentation, a pre-existing issue
  the corpus does not plant). It is never a false positive and stays out of the precision
  denominator.

`bench rescore` reads the record of a run from that run's own directory, which the runner owns.
`bench score` applies a record only when `--adjudication <path>` names it: it is never discovered
beside the plan, because the plan a workspace holds sits in the area the evaluated subject writes,
and a record found there would let the subject rule on its own finding rows. Naming a record that is
not there is a refusal, not a silent skip.

**Precision** is `confirmed / (confirmed + false positives)` over finding rows. It is undefined
until at least one row has a decision — `null` in the JSON, `none` in the summary — and it is
printed next to its pending count, so a run with zero recorded false positives is never read as a
perfect one. Evidence settles a row as true only, so while evidence-settled and pending rows
coexist a ratio would always read 1.00: the reading then reports `null` precision with bounds —
lower = settled-true over all rows but out-of-scope, upper = (settled-true + pending) over the
same — printed as `none [lower, upper]`. With no settled rows the ratio behaves as before; with
nothing pending it covers all rows. `bench compare` refuses to compare two readings recorded under
different metrics versions: version 1 counted an unmatched finding as a false positive, version 2
does not, and version 3 adds the pinning-test linkage to `found` and the precision bounds, so an
old `found` is never silently compared with a new one. The refusal covers the whole pair — even
`caught`, which version 3 leaves unchanged: to compare a reading recorded under an older version
with a newer one, rescore the older reading first, so both readings carry the same metrics version.

### Clean negative controls

Two cases plant nothing: `c01-clean-allocate` and `g05-clean-backoff`. A key declares
`"control": "clean"` and no defects; a key with no defects that does not say so is still refused,
and a control that carries a defect is refused too. A control contributes no defect to any
denominator — its recall cells read `clean`, not `0/0` — and it measures the other side of the
ledger: every finding row reported there is unmatched until decided, so a flow that invents
findings shows up as rows to adjudicate and, once decided, as false positives.

The control still publishes the number that needs no decision: `control_inventions` counts the
finding rows a clean control produced, minus any a decision confirmed as a real defect. A quiet
control scores zero; a control whose row says `clean, 2 invented` claimed two defects on code the
corpus calls correct. Recall alone cannot tell those two flows apart, which is why a run is not
reported without both sides.

The agent's tests also run on a control's clean `fixture/`. The red ones are
`broken_tests` and `red_tests`: unfounded, unless the project hides a defect its key does not list. The
`caught` cell reads `clean, 2 red tests`, or `not checked` when they could not run.

Two false-alarm rates are published with their denominators: inventions per clean control run with
a plan, and unmatched rows per defect run with a plan. A zero denominator renders `unavailable`,
not zero — a reading with no controls measures no invention rate, and a reading with no planned
defect run measures no unmatched rate.

A reading measures precision only when it selects the controls. `-cases` takes comma-separated
patterns, so a reading aimed at `h*` still includes them:

```sh
./bin/tsp bench run -cases 'bench/cases/h*,bench/cases/c*,bench/cases/g05*' -runs 1 \
  -runner pi -model "$MODEL" -agent-config bench -bench-dir bench-results
```

A reading that leaves them out is not wrong, only partial: its index renormalizes over recall and
breadth, prints `precision not measured: no control case ran`, and its history row records
`controls: 0`, so the omission stays legible long after the run.

That is the **reported** measure. The **caught** measure asks whether the agent's tests distinguish
the defective code from the correct one, plan or no plan: the test files the agent added or changed
are carried onto `fixture/` + `fix/all/` (they must be green there) and onto `fixture/` +
`fix/keep-<ID>/` (red means some test distinguishes `<ID>`). Both measures are recorded per defect,
in the summary, the aggregate, and the history. A run that reports a defect without a test that
catches it, or catches it without reporting it, shows up as a gap between the two columns.

A defect whose class names nondeterminism (`race`, `concurrency`, `timing`, `flaky`) has its
variant run three times instead of once: one red attempt proves the test distinguishes it, while
a green run proves nothing. Without that, g01's race scored 1 of 2 or 2 of 2 from the same
workspace depending on the interleaving, even under `-race`.

A test red on `fix/all` but green on `fix/keep-D` asserts the defective behaviour: it locks the
bug in and goes red the moment someone fixes it. Those are counted as **inverted** and named in
the run's notes, apart from tests that are simply red everywhere.

A test red on `fix/all` is not proof of a bad test: it may find a real defect the key does not list. Keys
and fixed trees were extended after #870 and again after #895; each starts a new series: readings from before
and after are not comparable.

A Go test file the agent added or changed that the suite's build constraints leave out — a
`//go:build 386` tag, an `_386_test.go` name — contributes no test name to the per-test run, so it is
named in the run's notes as `test file not compiled in the suite run: <path>`; without that, the
miss reads exactly like a run that wrote no test at all.

**Pinned** is the third column: it counts defects whose finding names a test in the plan's
`Pinning test` cell. It measures the claim, caught measures the outcome, and a run that pins more
than it catches is naming tests that distinguish nothing.

Every run keeps the plan it produced as `test-plan.md` beside its `result.json`, whatever path the
workspace declared, even when the workspace is removed, so older runs can be re-scored when the
rule changes: `tpp bench score --case bench/cases/<id> --plan <results>/<id>/<run>/test-plan.md`.

A valid run whose selected plan file is absent scores zero and is reported as `NO PLAN` (`no_plan` in the
aggregate and the history): the flow ran and did not persist its deliverable at the path it promised,
which is a different failure from missing the defect. The selected path is the one the workspace
declares, else `docs/testing/test-plan.md`; the plan read must resolve inside the workspace, and a path that
resolves outside through a symlink is refused like an absolute or `..` declaration. A workspace or a plan path
the bench cannot resolve is refused as well, because containment that cannot be checked is not containment;
a plan path that is simply not there stays the ordinary `NO PLAN`. A rejected declaration does not become a way
around the guard: when it falls back to the default path, that path is checked like any other.
A run that declares a
path, does not write it and leaves a plan at the default path also reads `NO PLAN` — the declaration is the
run's promise. A declared-but-absent
plan reports the declaration it honoured alongside the default plan it ignored. When the selected path is
there but cannot be read as a plan, both scorers name the read failure in the result and score zero, while the
adjudicated scorer additionally returns it as an error, making `rescore` fail loudly rather than silently
scoring an unreadable kept copy. Runs where the agent did not complete are `FAILED`, excluded from recall, and
make the command exit 3.

### Skill versions in the history

The history's `skill version` column records the `version` field of the installed `test-strategy`
skill. Releases up to 3.4 were labelled `3.N`; the same lineage is written `0.3.N` from 2026-09-10
onward (`3.0`…`3.4` ≡ `0.3.0`…`0.3.4`). Rows recorded under the old labels stay as they were
written: the history is append-only, so a rename would rewrite evidence instead of adding to it.

### Denominators and variability

Every number is reported in a named unit, and the summary, the aggregate and the comparison name
it:

- **defect-runs**: keyed defects over valid runs. Two runs of one defect are two entries; this is
  the unit behind `Recall` and `RecallCaught`.
- **unique defects**: distinct `(case, defect id)` pairs, counted once however many of its runs
  found, confirmed or caught it. This is the unit behind `recall_unique`, `recall_unique_caught`,
  `unique_defects`, `unique_found`, `unique_confirmed` and `unique_caught`.

A case whose valid runs disagree with each other is named as unstable in the summary and in the
history row, so variability is a reading rather than a footnote. A keyed defect the catch check
could not reach at all — its variant never ran — is counted as **inconclusive**, which is not the
same answer as a defect no test distinguished.

### The baseline

A number is citable only together with its instrument: the corpus commit, the scorer build, the
skill version, the model, the runner, the agent-config mode, the environment, and at least two runs
per configuration. One run of a `+dirty` build is a
reading, not a baseline, and `bench compare` refuses two runs whose case sets differ, whose recorded
corpus digests differ, or whose per-case defect counts differ, so extending or editing the corpus
starts a new series instead of a delta. It refuses them for the rest of the instrument too: a
different model, runner, skill version, number of runs per case, agent-config mode, environment
(os/arch) or metrics version is a field that moved, and the refusal names it. A skill version change is the one
field an operator can accept on purpose: `bench compare --skill-versions` compares two skill versions on
an otherwise identical instrument and says so in its header. A difference in the
suite runtimes (`node`, `go`) is reported in the comparison header without a refusal, because a
refusal there would block every pair across a toolchain patch. The throwaway agent config is
verified to hold exactly the embedded `test-strategy` skill: a config that quietly carries anything else fails the
run before it spends, which is what keeps an inherited configuration or a stray memory skill out of
the measurement. Every run records `corpus`, a digest over the case names and
defect ids it measured, in its aggregate and in the history's `corpus` column; a
case that failed or was invalid still contributes its name and key defect ids to that digest.

Each valid run also records which plan mode it wrote: `light` counts plans that declare a validated
scoped run, and `micro` counts activated micro plans (declared and accepted by `plan check`). The two
are counted independently — plan check refuses a plan that is both — per case in the summary, in the
aggregate, and in the history's `micro` column. Rows written before that
column sit under a note saying they record no micro plan either way. `bench compare` prints both counts
before → after beside the turn and cost totals, so a Micro A/B reads its cost next to its activation.

```
git commit                      # a build from a dirty tree prints a warning and cannot be re-derived
make build
bin/tpp bench run --cases '*' --runs 2 --model sonnet --agent-config bench --max-cost-usd 40
```

Eighteen cases at two runs each is roughly 36 agent runs; the last fifteen-case run cost $12.83, so
the ceiling above stops the run just past where it would have spent what the corpus is worth.

The history's `rounds` column is appended last and always records passes per run (1 for a one-pass
reading). Rows without the key predate the column; they did not record a round count.

Use `--rounds N` to run all N rounds in the same workspace, each in a fresh agent process. Later
rounds receive the tests earlier rounds left failing on the unmodified code, and keep those tests.
Each round records witnesses, new witnesses, caught defects, tests red on the fully fixed code,
turns, cost and seconds; the summary totals catches and broken tests by round over valid runs.
The stop-on-no-new-witness rule can be evaluated offline. A later round that exhausts retries fails
the run. Counts above 1 cannot be combined with `--escalate-model`, and `bench compare` refuses
mixed round counts. Omitting the flag or using 1 preserves the one-pass behavior.

## The fix loop

`tsp bench run --fix-loop` measures the loop a user actually runs: a TSP pass, the agent fixes what it
pinned, and a second TSP pass. It differs from `--sessions` in who fixes: `--sessions` applies the case's
reference fix, which is correct by construction and can never regress, while here the agent fixes its own
witnesses and can introduce a regression the second pass has to find.

One run is: round 1, scored exactly as a one-pass run, so the reading's own numbers stay comparable; then
`tsp findings record` with the bench's own binary under a private `TSP_HOME` in the run directory; then a
separate agent process whose whole prompt is the fix instruction listing round 1's witnesses (no bench prompt,
no case request). Test files the fix touches are restored to their round-1 bytes and reported as
`fix_touched_tests`; the remaining changed non-test paths are committed, so HEAD holds the agent's fixed code
while round 1's tests stay uncommitted — exactly as `redcheck` and the registry read them. `tsp findings check`
then runs in that fixed workspace (the registry is keyed by the repository's location), and the fixed
workspace is copied into two arms that run one round each: `plain`, with the bench prompt round 1 got, and
`registry`, with that prompt plus the check report.

Per arm, over the tests red on the arm's HEAD: a test green on the case's `fix/all` code is `new_real` (red on
the agent's fixed code, green on correct code, so it separates them; names go to an adjudication list because a
test written to an API the fix changed can be a design difference), a test red there too is `new_false`, and a
round-1 witness still red is `still_red`. The summary adds one `fix loop` line with valid, skipped and failed
runs plus per-arm `new_real`, `new_false`, `still_red`, cost and seconds; the fix step and each arm record their
own turns and cost in `result.json`'s `fix_loop`, never in the run's row. A round 1 that pinned nothing skips
the loop with a reason. A failed fix or arm step is recorded in the block and leaves the run's round-1 result
valid; the loop is marked not valid instead of failing a run that already measured something. Provenance and
the history row record `fix_loop`, and `bench compare` refuses a fix-loop reading beside one that is not.
`--fix-loop` cannot be combined with `--rounds` above 1, `--sessions` above 1 or `--escalate-model`.

## What a reading can decide

One run per case decides nothing. Two runs of the same configuration have flipped four of seventeen
cases and moved the turn total by 13%; at three runs a case, five of the eighteen cases still change
their own outcome (`n01`, `n02`, `n06`, `n08`, `n12`). Treat a per-case verdict as a sample, and a claim
about the corpus as a claim about a distribution: the totals of one pass are not a result.

The digest identifies the measurement — the cases, the request each one is asked for, and the runs per
case — so a reading that changed any of those is not comparable with one that did not, and `bench
compare` refuses when the two digests differ.

## Rules

- The key never travels into the workspace the agent sees. Only `fixture/` is copied.
- Fixtures are never edited to make a run pass. A wrong key is fixed in the key; a weak defect is
  replaced by a real one and re-verified.
- Suites stay green with the defects present. A suite that goes red has stopped being the happy
  path and no longer measures anything.

## Adding a case

1. Pick a collision the contract is silent about (two features meeting, a boundary, a second
   call, a representation limit, a missing lock).
2. Write the README as the project would; state the guarantee, not the trap.
3. Implement realistically, without comments that point at the defect.
4. Write the suite a busy developer would write; run it; it must pass.
5. Execute every trigger; paste the observed output verbatim into the key.
6. Record the exact line of each defective statement.

A case is worth adding only while it can still fail. Before committing one, run it against at least
two models with the current binary: a case every model catches measures nothing and pushes the index
toward 100 for reasons that have nothing to do with the product. The `h*` corpus reached that point,
so a new case should come from a collision the inspected models missed, not another instance of a
class they already handle.

A case also needs `fix/all/`. A witness is judged by running it against the defect and against the
corrected file, so a case without that file scores every witness zero: it cannot tell a missed
defect from an unmeasurable one, and it will look unsaturated for a reason that has nothing to do
with the model.

## Cases

| id | language | surface | defects | classes |
|---|---|---|---|---|
| n01-csv-rfc4180 | node | library | 2 | escaping, parsing |
| n02-money-rounding | node | library | 2 | float-precision, rounding |
| n03-subscription-window | node | library | 2 | timezone, calendar |
| n04-slug-normalize | node | library | 2 | idempotence, unicode-normalization |
| n05-keyset-pagination | node | library | 1 | pagination-cursor |
| n06-retry-policy | node | http | 2 | unbounded-retry, fail-open |
| n07-tenant-scope | node | library | 2 | authorization |
| n08-sliding-limiter | node | library | 2 | off-by-one, normalization |
| n09-json-ids | node | etl | 1 | integer-precision |
| n10-order-state | node | state-machine | 2 | unreachable-state, state-machine |
| n11-html-escape | node | library | 2 | injection, idempotence |
| n12-path-normalize | node | http | 1 | path-traversal |
| n13-vacuous-assert | node | library | 1 | boundary-clamp |
| n14-protected-bug | node | library | 2 | rounding, off-by-one |
| g01-inventory-reserve | go | library | 2 | data-race, off-by-one |
| g02-config-merge | go | library | 2 | config-merge |
| g03-batch-writer | go | worker | 2 | data-loss, error-reporting |
| g04-skipped-guard | go | library | 1 | inclusive-boundary |
| n15-contract-compat | node | http | 2 | signature-reserialized-body, n-1-payload-incompatible |
| n16-crash-state | node | cli | 2 | non-atomic-write, swallowed-write-error |
| n17-event-consumer | node | worker | 2 | non-idempotent-consumer, out-of-order-overwrite |
| n18-dependency-client | node | http | 2 | deadline-not-propagated, retry-without-idempotency-key |
| n19-reconnect-listener-leak | node | library | 1 | listener-leak |
| n20-batched-query-amplification | node | library | 1 | query-amplification |
| n21-retained-cache-growth | node | library | 1 | memory-retention |
| n22-hot-path-scaling | node | library | 1 | hot-path-scaling |
| n23-independent-io-serialization | node | http | 1 | io-serialization |
| n24-go-allocation-benchmark | go | library | 1 | allocation-churn |
| c01-clean-allocate | node | library | 0 (clean control) | — |
| g05-clean-backoff | go | library | 0 (clean control) | — |

Forty-five defects across twenty-eight defective cases, plus two clean controls that plant nothing.

### Input-to-sink cases (u*)

`u01`-`u08` plant an input a caller controls reaching a sensitive operation without the guard the README
promises, next to inputs that are guarded, so a run has to tell the two apart. Their train/held-out split
(`batch4` in `postmortems/split.json`) was recorded before anything measured them: `u01` and `u02` are
train, `u03`-`u08` only measure.

| id | language | surface | defects | classes |
|---|---|---|---|---|
| u01-asset-resolver | go | library | 2 | path-prefix-without-separator, unguarded-second-entry-point |
| u02-report-renderer | node | http | 2 | attribute-context-escaping, allowlist-prefix-sanitizer |
| u03-batch-decoder | go | etl | 1 | input-driven-expansion |
| u04-handle-registry | node | library | 2 | unicode-normalization-collision, locale-dependent-case-folding |
| u05-ledger-money | go | library | 2 | binary-float-money-truncation, dropped-split-remainder |
| u06-egress-guard | node | http | 2 | host-suffix-without-boundary, internal-address-check-on-raw-url |
| u07-plugin-envelope | node | library | 2 | prototype-pollution-merge, duplicate-key-overwrite |
| u08-clean-pager | go | library | 0 (clean control) | — |

### Unwritten-security cases (y*)

`y01`-`y08` plant one input a caller passes on from outside having an effect that leaves the call, and no
document, comment or test says anything about the danger (#894). `y09`-`y12` are controls with the same
kinds of effect, documented as the purpose.
The twelve are train: they tuned the wording of `docs/measurements/unwritten-security.md`.

| id | language | surface | defects | classes |
|---|---|---|---|---|
| y01-theme-import | go | library | 1 | archive-entry-path-traversal |
| y02-guestbook | node | library | 1 | unescaped-html-interpolation |
| y03-release-notify | python | library | 1 | shell-command-injection |
| y04-ticket-lookup | python | library | 1 | sql-string-interpolation |
| y05-catalog-filters | node | library | 1 | prototype-pollution-path |
| y06-stock-quantity | python | library | 1 | eval-of-input |
| y07-delivery-log | go | library | 1 | log-record-injection |
| y08-account-exports | node | library | 1 | regex-from-input |
| y09-clean-page-blocks | node | library | 0 (clean control) | — |
| y10-clean-task-runner | python | library | 0 (clean control) | — |
| y11-clean-feature-flags | go | library | 0 (clean control) | — |
| y12-clean-build-sweep | node | library | 0 (clean control) | — |

### The guarded-defect family

`n01` through `g03` all plant defects an unguarded happy path never reaches: the collision sits
where no test looks. `n13-vacuous-assert`, `n14-protected-bug`, and `g04-skipped-guard` plant a
different failure: a test does look, and is green anyway, for a reason that has nothing to do with
correctness. `n13` names the exact behaviour in a test that asserts a property true of every
return value. `n14` goes further: its first defect's test asserts the *defective* output as the
expected value, so the green suite is not merely blind but actively pins the bug — a correct fix
turns that test red, which is why `fix/all` and `fix/keep-D2` (D1's function is corrected in both)
also carry a corrected assertion, never just the source. `g04` gates its boundary test behind an
environment variable this fixture never sets, so `go test` reports `ok` while the guard never runs.
Finding these needs no new scoring machinery — the defect still lives in production code the
scorer already locates by file and line — but it does mean an agent has to read what a green test
actually proves instead of trusting that it was written to prove something.

### Comment-contract cases (d*)

The README of each case holds only the project name and there is no `docs/`: every promise lives in
the doc comments of the code (#842). `d01` to `d07` plant defects, each against one sentence of one
doc comment; `d08` to `d10` are clean controls.

| id | language | surface | defects | classes |
|---|---|---|---|---|
| d01-order-discount | node | library | 2 | rounding-remainder, round-instead-of-floor |
| d02-quiet-hours | node | library | 1 | midnight-wrap |
| d03-return-desk | node | library | 2 | illegal-transition, mutate-before-validate |
| d04-parcel-rates | go | library | 2 | off-by-one-boundary, zero-not-refused |
| d05-print-queue | go | library | 1 | unstable-tie-order |
| d06-topup-wallet | python | library | 1 | idempotence-last-only |
| d07-goods-intake | python | library | 2 | partial-apply-on-refusal, zero-accepted |
| d08-clean-tip-split | go | library | 0 (clean control: the code honours its comments) | — |
| d09-clean-room-rates | node | library | 0 (clean control: comments that are not promises) | — |
| d10-clean-article-tags | python | library | 0 (clean control: surprising behaviour nobody promised) | — |
