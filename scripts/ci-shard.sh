#!/usr/bin/env bash
#
# Split the Go suite into the cells CI runs (#379).
#
# `go test ./...` is 88-93% of a pull request's `test` job, so the suite runs as a matrix of cells
# instead of one step. The split has to be a function of the tree alone: the same tree always yields the
# same cells, every package lands in exactly one cell, every cmd/tsp test lands in exactly one slice, and
# every one of internal/bench's subtests lands in exactly one cell.
#
# Three units of time, each one measured into existence rather than guessed:
#   - packages outside cmd/tsp and internal/bench: 43 of them, and their tests measured 1.7 s in total,
#     so a shard costs checkout and the test-binary links, not its tests;
#   - cmd/tsp's tests, by name: the 13 packages of its shard summed to 267.2 s and it alone was 265.5 s,
#     so no redistribution of packages can lower that shard;
#   - internal/bench, by name and then by corpus case: the own-history suite measured 272.8 s of a 5m15s
#     round by itself (87% of it) and `-run` selects a subtest positionally, `^Parent$/^(id|id)$`.
#
#   scripts/ci-shard.sh packages <index> <total>        one shard's packages, one per line
#   scripts/ci-shard.sh slice-run <pkg> <index> <total> one cmd/tsp slice, as a `go test -run` regex
#   scripts/ci-shard.sh bench-run <index> <total>       one bench cell, as a `go test -run` regex
#   scripts/ci-shard.sh verify-packages <total>         fail unless the shards partition `go list ./...`
#                                                       less cmd/tsp and internal/bench
#   scripts/ci-shard.sh verify-slice <pkg> <total>      fail unless the slices partition `go test -list`
#   scripts/ci-shard.sh verify-bench <total>            fail unless the bench cells partition
#                                                       `go test -list` and the own-history cases
#   scripts/ci-shard.sh verify <packages> <bench> [tsp] all three, so that they cover the module
#
# `verify` is what CI runs before it trusts a list, and what to run locally after adding a package,
# adding a test to internal/bench, adding a bench/cases/o* case, or changing a weight.
set -euo pipefail

BENCH=github.com/alesierraalta/tsp/internal/bench
# cmd/tsp's tests are sliced by name for the same reason bench's are: the 13 packages of shard 0 measured
# 267.2 s locally, and cmd/tsp alone was 265.5 s, so no redistribution of packages can lower that shard.
# Its longest single test is 10.8 s of the 265.5, so a hash of the name balances it and no heavy table is
# needed.
TSP=github.com/alesierraalta/tsp/cmd/tsp

# The weight of a package is the number of `func Test` its test files declare. Count is not time:
# measured, internal/plan at weight 255 ran in 2.5 s, so the table only keeps the large suites off one
# shard. Move a weight only from an observed shard time. The two sliced packages have no entry: they
# never join the package split. A package that is not listed weighs 1.
declare -A WEIGHTS=(
  [github.com/alesierraalta/tsp/internal/plan]=255
  [github.com/alesierraalta/tsp/internal/findings]=89
  [github.com/alesierraalta/tsp/internal/sync]=63
  [github.com/alesierraalta/tsp/internal/gate]=59
  [github.com/alesierraalta/tsp/internal/check]=57
  [github.com/alesierraalta/tsp/internal/evidence]=42
  [github.com/alesierraalta/tsp/internal/feedback]=41
  [github.com/alesierraalta/tsp/internal/doctor]=35
  [github.com/alesierraalta/tsp/internal/assets]=34
  [github.com/alesierraalta/tsp/internal/telemetry]=31
  [github.com/alesierraalta/tsp/internal/sanitize]=25
  [github.com/alesierraalta/tsp/internal/tui]=21
  [github.com/alesierraalta/tsp/internal/mutate]=17
  [github.com/alesierraalta/tsp/internal/calibrate]=15
  [github.com/alesierraalta/tsp/internal/state]=14
  [github.com/alesierraalta/tsp/internal/admit]=14
  [github.com/alesierraalta/tsp/internal/arch]=12
  [github.com/alesierraalta/tsp/internal/mode]=10
  [github.com/alesierraalta/tsp/internal/verify]=9
  [github.com/alesierraalta/tsp/internal/update]=9
  [github.com/alesierraalta/tsp/internal/repair]=9
  [github.com/alesierraalta/tsp/internal/quality]=8
  [github.com/alesierraalta/tsp/internal/feature]=8
  [github.com/alesierraalta/tsp/internal/base]=8
  [github.com/alesierraalta/tsp/internal/manifest]=7
  [github.com/alesierraalta/tsp/internal/scan]=6
  [github.com/alesierraalta/tsp/internal/impact]=5
  [github.com/alesierraalta/tsp/internal/lang]=3
  [github.com/alesierraalta/tsp/internal/gitdiff]=3
  [github.com/alesierraalta/tsp/internal/buildinfo]=3
  [github.com/alesierraalta/tsp/tools/complexity]=2
  [github.com/alesierraalta/tsp/internal/testlocale]=2
  [github.com/alesierraalta/tsp/internal/skilltree]=2
  [github.com/alesierraalta/tsp/internal/hookcmd]=2
  [github.com/alesierraalta/tsp/internal/citation]=2
  [github.com/alesierraalta/tsp/internal/rehearse]=1
)

weight() {
  echo "${WEIGHTS[$1]:-1}"
}

# Exact whole-line membership without a pipe: under `set -o pipefail`, `printf ... | grep -q`
# fails with SIGPIPE when grep exits early on a list larger than the pipe buffer.
has_line() {
  grep -qxF -e "$2" <<< "$1"
}

usage() {
  echo "usage: $0 packages <index> <total> | bench-run <index> <total> |" >&2
  echo "       slice-run <package> <index> <total> |" >&2
  echo "       verify-packages <total> | verify-bench <total> |" >&2
  echo "       verify-slice <package> <total> | verify <packages> <bench> [tsp]" >&2
  exit 2
}

go_list() {
  local out
  if ! out=$(go list ./...); then
    echo "ci-shard: go list ./... failed" >&2
    return 1
  fi
  printf '%s\n' "$out"
}

# A package's top-level tests. `go test -list` prints one name per line and then a summary line
# (`ok ...`), or nothing at all for a package without tests. These four prefixes are what `-run` can
# select, and the verify commands refuse any line that is neither a name nor that summary, so a name
# this rule would miss is reported rather than silently dropped from the comparison.
TEST_NAME='^(Test|Example|Fuzz|Benchmark)'

suite_raw() {
  local pkg=$1 raw
  if ! raw=$(go test -list '.*' "$pkg"); then
    echo "ci-shard: go test -list failed for $pkg" >&2
    return 1
  fi
  printf '%s\n' "$raw"
}

suite_names() {
  suite_raw "$1" | awk -v rule="$TEST_NAME" '$0 ~ rule' | LC_ALL=C sort
}

# The one test that is minutes long. Measured on CI run 48221071416: 272.8 s of a 5m15s round, 87% of
# it, while its ~480 sibling tests take 39-65 s per half. It runs one subtest per corpus case and `-run`
# matches subtests positionally, so the cases, not the test, are the unit of time.
#
# Measured seconds per case, from the parent run whole and unfiltered:
#
#   TMPDIR=$HOME/.cache/tsp-tmp go test -count=1 -v -timeout 30m \
#     -run "^$OWN_HISTORY_TEST$" -skip '^TestCorpusSuitesAreGreenOnEveryVariant$' ./internal/bench
#
# and read the `--- PASS: <parent>/<case> (Ns)` lines. Measured on a loaded laptop, where the whole test
# took 464 s against 272.8 s on CI: they order the assignment and size what `verify` prints, so read them
# as relative cost, not as CI seconds. A key whose case is gone fails `verify`. A case with no key weighs
# the mean of the table, so a new case packs like its siblings instead of counting as free.
OWN_HISTORY_TEST=TestCorpusOwnHistoryFixtureSuitesUnderAnEnclosingRepository
declare -A CASE_SECONDS=(
  [o10-bench-timeout-process-tree]=87
  [o17-findings-ignored-witnesses]=71
  [o09-bench-copytree-symlinks]=64
  [o22-cli-row-bound-descendants]=48
  [o21-plan-write-gitignored-path]=48
  [o08-bench-score-blank-line-rows]=21
  [o01-plan-gaps-two-owners]=19
  [o16-sync-force-flag-wired]=16
  [o11-gate-symlinked-binding]=11
  [o14-sync-report-counts-unchanged]=9
  [o03-plan-path-cite-build-files]=9
  [o07-admit-record-holds-lock]=9
  [o06-plan-lock-wait-bound]=9
  [o15-sync-unreadable-cyclic-paths]=8
  [o02-plan-blank-line-hides-rows]=7
  [o05-plan-finding-status-vocabulary]=7
  [o04-plan-duplicate-row-ids]=7
  [o12-gate-unreadable-bound-plan]=5
  [o13-gate-test-files-not-source]=3
  [o20-mutate-python-refusal]=2
  [o19-evidence-refusal-output-tail]=2
  [o18-sanitize-pseudonym-once]=1
)
# Cells 0..OWN_HISTORY_CELLS-1 run one slice of the cases each; the cells after them run every other
# test. At the measured cost, four puts 116 s of cases in a cell; three would put 155 s, above everything
# else in the round, so four is the smallest cell count that is not itself the floor.
OWN_HISTORY_CELLS=4

# The subtest name is the corpus directory's base name: the test globs `filepath.Join(corpusDir(t), "o*")`
# and calls `t.Run(id, ...)` with `id := filepath.Base(dir)`. Both halves of that rule are re-read from
# the test by `check_own_history_rule`, so a change there fails `verify` instead of quietly running nothing.
OWN_HISTORY_FILE=internal/bench/own_history_suite_test.go
CORPUS_RULE_FILE=internal/bench/corpus_test.go
OWN_HISTORY_CASES=bench/cases
OWN_HISTORY_GLOB='o*'

# The own-history case ids, sorted: the case directories, which are what the plan places. Only a
# directory can be materialized as a case, so a regular file matching the glob is not planned here;
# `verify_bench` compares this against a separate, unfiltered read of the same glob, so such a file
# fails there by name instead of being planned into a cell.
own_history_ids() {
  local dir
  for dir in "$OWN_HISTORY_CASES"/$OWN_HISTORY_GLOB; do
    [ -d "$dir" ] || continue
    printf '%s\n' "${dir##*/}"
  done | LC_ALL=C sort
}

# The script derives the subtest names from the corpus directories, which is only right while the test
# derives them the same way. A name the script lists but the test does not run costs nothing; a case the
# test runs but the script does not list would run in no cell at all, so the rule is compared, not assumed.
check_own_history_rule() {
  local glob corpus
  if [ ! -f "$OWN_HISTORY_FILE" ] || [ ! -f "$CORPUS_RULE_FILE" ]; then
    echo "ci-shard: $OWN_HISTORY_FILE or $CORPUS_RULE_FILE is gone: the own-history cases cannot be derived" >&2
    return 1
  fi
  glob=$(grep -o 'filepath.Join(corpusDir(t), "[^"]*")' "$OWN_HISTORY_FILE" | head -1 \
    | grep -o '"[^"]*"' | tr -d '"')
  if [ "$glob" != "$OWN_HISTORY_GLOB" ]; then
    echo "ci-shard: $OWN_HISTORY_FILE globs \"${glob:-<none>}\", but this script derives the cases from \"$OWN_HISTORY_GLOB\"" >&2
    echo "  the two have to be one rule, or the cells run a different set of cases than the test does" >&2
    return 1
  fi
  corpus=$(grep -o 'filepath.Join("\.\.", "\.\.", "bench", "cases")' "$CORPUS_RULE_FILE" | head -1 \
    | grep -o '"[^"]*"' | tr -d '"' | paste -sd '/' -)
  if [ "$corpus" != "../../$OWN_HISTORY_CASES" ]; then
    echo "ci-shard: $CORPUS_RULE_FILE puts corpusDir at \"${corpus:-<none>}\", not \"../../$OWN_HISTORY_CASES\"" >&2
    return 1
  fi
  if ! grep -q 'filepath.Base(dir)' "$OWN_HISTORY_FILE" || ! grep -q 't.Run(id' "$OWN_HISTORY_FILE"; then
    echo "ci-shard: $OWN_HISTORY_FILE no longer names its subtests after filepath.Base(dir)" >&2
    return 1
  fi
}

# The weight of a case with no measured entry: the mean of the table, so it packs like its siblings
# instead of counting as free.
unknown_weight() {
  local name sum=0
  if [ "${#CASE_SECONDS[@]}" -eq 0 ]; then
    echo 1
    return 0
  fi
  for name in "${!CASE_SECONDS[@]}"; do sum=$((sum + CASE_SECONDS[$name])); done
  echo $((sum / ${#CASE_SECONDS[@]}))
}

# Assignment. Cells 0..H-1 take one slice of the own-history cases each, longest measured case first to
# the least loaded cell: the cases differ by two orders of magnitude (1.2 s to 87 s measured), so a
# count-based round-robin over sorted ids put three of the slowest in one cell and made it the round's
# floor. Adding or deleting one case re-runs that pass and can move other cases between the cells; the
# other tests never move. Cells H..total-1 take every other top-level test, placed by
# `cksum(name) % (total - H)`: a function of the name alone, so adding or deleting a non-heavy test moves
# only that test — position round-robin over sorted names moved all 481 when one name that sorted early
# was added. The parent is never placed as a whole test, so it cannot run twice. Prints
# `cell<TAB>kind<TAB>name`; reads names on stdin, kind `sub` marks a case of the parent.
bench_assign() {
  local total=$1 names=$2 id cases rest stale=0 unknown
  rest=$((total - OWN_HISTORY_CELLS))
  if [ "$rest" -lt 1 ]; then
    echo "ci-shard: $total bench cells leave no cell for the tests that are not $OWN_HISTORY_TEST" >&2
    echo "  $OWN_HISTORY_CELLS cells go to its cases: ask for more cells, or lower OWN_HISTORY_CELLS" >&2
    return 1
  fi
  cases=$(own_history_ids)
  unknown=$(unknown_weight)
  for id in "${!CASE_SECONDS[@]}"; do
    if ! has_line "$cases" "$id"; then
      echo "ci-shard: CASE_SECONDS names $id, which $OWN_HISTORY_CASES/$OWN_HISTORY_GLOB does not hold:" >&2
      stale=1
    fi
  done
  if [ "$stale" -ne 0 ]; then
    echo "  refresh the table from a -v run instead of reserving time for a case that is gone" >&2
    return 1
  fi
  printf '%s\n' "$cases" \
    | while IFS= read -r id; do printf '%s %s\n' "${CASE_SECONDS[$id]:-$unknown}" "$id"; done \
    | LC_ALL=C sort -k1,1nr -k2,2 \
    | awk -v cells="$OWN_HISTORY_CELLS" '
        {
          slice = 0
          for (i = 1; i < cells; i++) if (load[i] < load[slice]) slice = i
          load[slice] += $1
          printf "%d\tsub\t%s\n", slice, $2
        }'
  printf '%s\n' "$names" | grep -vxF -e "$OWN_HISTORY_TEST" | while IFS= read -r id; do
      printf '%d\ttest\t%s\n' "$(( $(printf '%s' "$id" | cksum | cut -d' ' -f1) % rest + OWN_HISTORY_CELLS ))" "$id"
    done || true
}

# One cell's lines of the assignment above, sorted.
bench_cell() {
  bench_assign "$2" "$1" | awk -F'\t' -v want="$3" '$1 == want' | LC_ALL=C sort
}

# A package whose tests are sliced by name alone: `cksum(name) % total`, a function of the name, so
# adding or deleting a test moves only that test. Reads the sorted names on stdin.
slice_of() {
  local names=$1 index=$2 total=$3 name
  printf '%s\n' "$names" | while IFS= read -r name; do
      if [ $(( $(printf '%s' "$name" | cksum | cut -d' ' -f1) % total )) -eq "$index" ]; then
        printf '%s\n' "$name"
      fi
    done
}

slice_run() {
  local pkg=$1 index=$2 total=$3 names slice
  if ! names=$(suite_names "$pkg"); then return 1; fi
  if [ -z "$names" ]; then
    echo "ci-shard: go test -list printed no test for $pkg" >&2
    return 1
  fi
  slice=$(slice_of "$names" "$index" "$total")
  if [ -z "$slice" ]; then
    echo "ci-shard: slice $index of $total has no test in $pkg: $total slices are more than it has tests" >&2
    return 1
  fi
  # Anchored, so a test whose name is a prefix of another cannot pull the other into this slice.
  printf '^(%s)$\n' "$(printf '%s\n' "$slice" | paste -sd '|' -)"
}

verify_slice() {
  local pkg=$1 total=$2 raw names unaccounted expected actual i slice missing extra duplicates
  if ! raw=$(suite_raw "$pkg"); then return 1; fi
  names=$(printf '%s\n' "$raw" | awk -v rule="$TEST_NAME" '$0 ~ rule' | LC_ALL=C sort)
  if [ -z "$names" ]; then
    echo "ci-shard: go test -list printed no test for $pkg" >&2
    return 1
  fi
  unaccounted=$(printf '%s\n' "$raw" | awk -v rule="$TEST_NAME" '$0 !~ rule && $0 !~ /^ok[[:space:]]/ && NF')
  if [ -n "$unaccounted" ]; then
    echo "ci-shard: go test -list printed lines that are neither a test name nor the ok summary:" >&2
    printf '  %s\n' "$unaccounted" >&2
    return 1
  fi
  expected=$(printf '%s\n' "$names")
  actual=""
  for ((i = 0; i < total; i++)); do
    slice=$(slice_of "$names" "$i" "$total")
    if [ -z "$slice" ]; then
      echo "ci-shard: slice $i of $total has no test in $pkg" >&2
      return 1
    fi
    actual+="$slice"$'\n'
  done
  actual=$(printf '%s' "$actual" | LC_ALL=C sort)
  if [ "$actual" != "$expected" ]; then
    echo "ci-shard: the $total slices are not a partition of go test -list $pkg:" >&2
    missing=$(comm -23 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    extra=$(comm -13 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    duplicates=$(printf '%s\n' "$actual" | uniq -d)
    if [ -n "$missing" ]; then
      echo "  in no slice:" >&2
      printf '  %s\n' "$missing" >&2
    fi
    if [ -n "$duplicates" ]; then
      echo "  in more than one slice:" >&2
      printf '  %s\n' "$duplicates" >&2
    fi
    if [ -n "$extra" ] && [ -z "$duplicates" ]; then
      echo "  listed by go test -list but placed by no rule:" >&2
      printf '  %s\n' "$extra" >&2
    fi
    return 1
  fi
  for ((i = 0; i < total; i++)); do
    printf 'ci-shard: slice %d: %d of %d tests of %s\n' \
      "$i" "$(slice_of "$names" "$i" "$total" | wc -l)" "$(printf '%s\n' "$expected" | wc -l)" "$pkg" >&2
  done
  echo "ci-shard: $total slices partition all $(printf '%s\n' "$expected" | wc -l) tests of $pkg" >&2
}

# Longest processing time first: the heaviest package goes to the least loaded shard, so the shards end
# up within one heavy package of each other. Ties go to the lowest index and the list is sorted, so the
# result does not depend on the order `go list` happens to print. Reads the package list on stdin.
split_from() {
  local total=$1
  awk -v bench="$BENCH" -v tsp="$TSP" '$0 != bench && $0 != tsp && NF' \
    | while IFS= read -r pkg; do printf '%s %s\n' "$(weight "$pkg")" "$pkg"; done \
    | LC_ALL=C sort -k1,1nr -k2,2 \
    | awk -v total="$total" '
        {
          shard = 0
          for (i = 1; i < total; i++) if (load[i] < load[shard]) shard = i
          load[shard] += $1
          print shard, $1, $2
        }'
}

shard_packages() {
  local index=$1 total=$2 full split_out list
  if ! full=$(go_list); then return 1; fi
  if ! split_out=$(printf '%s\n' "$full" | split_from "$total"); then
    echo "ci-shard: the split of $total shards failed" >&2
    return 1
  fi
  list=$(printf '%s\n' "$split_out" | awk -v want="$index" '$1 == want { print $3 }' | LC_ALL=C sort)
  if [ -z "$list" ]; then
    echo "ci-shard: shard $index of $total has no packages: $total shards are more than the split allows" >&2
    return 1
  fi
  printf '%s\n' "$list"
}

bench_run() {
  local index=$1 total=$2 names cell placed expected
  if ! names=$(suite_names "$BENCH"); then return 1; fi
  if [ -z "$names" ]; then
    echo "ci-shard: go test -list printed no test for $BENCH" >&2
    return 1
  fi
  if ! has_line "$names" "$OWN_HISTORY_TEST"; then
    echo "ci-shard: $BENCH no longer runs $OWN_HISTORY_TEST, whose cases own cells 0-$((OWN_HISTORY_CELLS - 1))" >&2
    return 1
  fi
  # Everything `-list` printed has to be placed in some cell before any cell is trusted: a cell count
  # that leaves the tests beside the parent without a cell would otherwise run a subset and go green.
  placed=$(bench_assign "$total" "$names" | awk -F'\t' '$2 == "test"' | cut -f3 | LC_ALL=C sort)
  expected=$(printf '%s\n' "$names" | grep -vxF -e "$OWN_HISTORY_TEST" | LC_ALL=C sort || true)
  if [ "$placed" != "$expected" ]; then
    echo "ci-shard: $total bench cells do not place every test go test -list $BENCH printed" >&2
    return 1
  fi
  if ! cell=$(bench_cell "$names" "$total" "$index"); then return 1; fi
  if [ -z "$cell" ]; then
    echo "ci-shard: bench cell $index of $total has no tests: $total cells are more than $BENCH allows" >&2
    return 1
  fi
  if [ "$index" -lt "$OWN_HISTORY_CELLS" ]; then
    # Two anchored levels: the parent by its exact name, then only this cell's corpus cases. A case name
    # that is a prefix of another cannot pull the other in, and the parent's other cases stay out.
    printf '^%s$/^(%s)$\n' "$OWN_HISTORY_TEST" "$(printf '%s\n' "$cell" | cut -f3 | paste -sd '|' -)"
  else
    # Anchored, so a test whose name is a prefix of another cannot pull the other into this cell.
    printf '^(%s)$\n' "$(printf '%s\n' "$cell" | cut -f3 | paste -sd '|' -)"
  fi
}

verify_packages() {
  local total=$1 full expected actual missing extra duplicates
  if ! full=$(go_list); then return 1; fi
  if ! has_line "$full" "$BENCH" || ! has_line "$full" "$TSP"; then
    echo "ci-shard: $BENCH or $TSP is not in go list ./...: their slices would cover nothing" >&2
    return 1
  fi
  expected=$(printf '%s\n' "$full" | awk -v bench="$BENCH" -v tsp="$TSP" '$0 != bench && $0 != tsp' | LC_ALL=C sort)
  actual=$(printf '%s\n' "$full" | split_from "$total" | awk '{ print $3 }' | LC_ALL=C sort)
  if [ "$actual" != "$expected" ]; then
    echo "ci-shard: the $total package shards are not a partition of go list ./... less $BENCH:" >&2
    missing=$(comm -23 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    extra=$(comm -13 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    [ -z "$missing" ] || { echo "  in no shard:" >&2; printf '  %s\n' "$missing" >&2; }
    [ -z "$extra" ] || { echo "  in no package list, or in a shard twice:" >&2; printf '  %s\n' "$extra" >&2; }
    return 1
  fi
  duplicates=$(printf '%s\n' "$actual" | uniq -d)
  if [ -n "$duplicates" ]; then
    echo "ci-shard: these packages are in more than one shard:" >&2
    printf '  %s\n' "$duplicates" >&2
    return 1
  fi
  printf '%s\n' "$full" | split_from "$total" \
    | awk -v total="$total" '
        {
          packages[$1]++
          load[$1] += $2
        }
        END {
          for (shard = 0; shard < total; shard++) {
            if (packages[shard] == 0) {
              printf "ci-shard: shard %d of %d has no packages\n", shard, total > "/dev/stderr"
              exit 1
            }
            printf "ci-shard: shard %d: %d packages, weight %d\n", shard, packages[shard], load[shard] > "/dev/stderr"
          }
        }'
  echo "ci-shard: $total package shards partition all $(printf '%s\n' "$actual" | wc -l) packages of go list ./... less $BENCH and $TSP" >&2
}

bench_suite_names() {
  local raw names unaccounted
  if ! raw=$(suite_raw "$BENCH"); then return 1; fi
  names=$(printf '%s\n' "$raw" | awk -v rule="$TEST_NAME" '$0 ~ rule' | LC_ALL=C sort) || return 1
  if [ -z "$names" ]; then
    echo "ci-shard: go test -list printed no test for $BENCH" >&2
    return 1
  fi
  # The cells are compared to the names, so a name the rule drops would drop out of both sides and
  # still look like a partition. Every line -list printed has to be a name or the `ok` summary, or the
  # comparison proves nothing about the line it left out.
  unaccounted=$(printf '%s\n' "$raw" | awk -v rule="$TEST_NAME" '$0 !~ rule && $0 !~ /^ok[[:space:]]/ && NF') || return 1
  if [ -n "$unaccounted" ]; then
    echo "ci-shard: go test -list printed lines that are neither a test name nor the ok summary:" >&2
    printf '  %s\n' "$unaccounted" >&2
    return 1
  fi
  if ! has_line "$names" "$OWN_HISTORY_TEST"; then
    echo "ci-shard: $OWN_HISTORY_TEST is not among the tests go test -list prints for $BENCH:" >&2
    echo "  it is the test whose $OWN_HISTORY_CELLS cells this split reserves; fix the name or the cells" >&2
    return 1
  fi
  printf '%s\n' "$names"
}

verify_own_history_cases() {
  local ids planned missing extra path
  if ! check_own_history_rule; then return 1; fi
  ids=$(own_history_ids) || return 1
  if [ -z "$ids" ]; then
    echo "ci-shard: $OWN_HISTORY_CASES/$OWN_HISTORY_GLOB holds no case: the own-history cells would run nothing" >&2
    return 1
  fi
  # What the test will run: its own glob with no filter, because the test filters nothing either — it
  # globs and calls t.Run(filepath.Base(dir)) for every match. The plan above holds only case
  # directories, so this read is the other side of the comparison on purpose: a regular file named like
  # a case is a subtest no cell runs, and it is reported from `missing` below. Filtering here as well
  # would drop it from both sides and pass a partition that does not cover what the test runs. A glob
  # that matches nothing stays literal here, and the empty-ids check above reports that case first.
  planned=$(for path in "$OWN_HISTORY_CASES"/$OWN_HISTORY_GLOB; do
    printf '%s\n' "${path##*/}"
  done | LC_ALL=C sort) || return 1
  if [ "$ids" != "$planned" ]; then
    echo "ci-shard: $OWN_HISTORY_CASES/$OWN_HISTORY_GLOB yields cases that bench_assign does not place:" >&2
    missing=$(comm -23 <(printf '%s\n' "$planned") <(printf '%s\n' "$ids") || true)
    extra=$(comm -13 <(printf '%s\n' "$planned") <(printf '%s\n' "$ids") || true)
    if [ -n "$missing" ]; then
      echo "  in no cell:" >&2
      printf '  %s\n' "$missing" >&2
    fi
    if [ -n "$extra" ]; then
      echo "  in no case directory:" >&2
      printf '  %s\n' "$extra" >&2
    fi
    return 1
  fi
  printf '%s\n' "$ids"
}

verify_bench_top_partition() {
  local total=$1 expected=$2 assignment=$3 actual missing extra duplicates
  # Top-level partition. Every test is placed as a whole test once, and the parent is placed once in
  # total — as the case cells below, never as a whole test that would run beside them.
  actual=$(printf '%s\n' "$assignment" | awk -F'\t' '$2 == "test" { print $3 }') || return 1
  actual=$(printf '%s\n%s\n' "$actual" "$OWN_HISTORY_TEST" | LC_ALL=C sort) || return 1
  if [ "$actual" != "$expected" ]; then
    echo "ci-shard: the $total bench cells are not a partition of go test -list $BENCH:" >&2
    missing=$(comm -23 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    extra=$(comm -13 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    duplicates=$(printf '%s\n' "$actual" | uniq -d) || return 1
    if [ -n "$missing" ]; then
      echo "  in no cell:" >&2
      printf '  %s\n' "$missing" >&2
    fi
    if [ -n "$duplicates" ]; then
      echo "  in more than one cell:" >&2
      printf '  %s\n' "$duplicates" >&2
    fi
    if [ -n "$extra" ] && [ -z "$duplicates" ]; then
      echo "  listed by go test -list but placed by no rule:" >&2
      printf '  %s\n' "$extra" >&2
    fi
    return 1
  fi
}

verify_bench_case_partition() {
  local ids=$1 assignment=$2 i cell actual missing extra duplicates
  # Case partition. The parent's cells are compared to the cases the test itself globs, so a case the
  # script leaves out is named here instead of running in no cell at all.
  actual=""
  for ((i = 0; i < OWN_HISTORY_CELLS; i++)); do
    cell=$(printf '%s\n' "$assignment" | awk -F'\t' -v want="$i" '$1 == want && $2 == "sub" { print $3 }' | LC_ALL=C sort) || return 1
    if [ -z "$cell" ]; then
      echo "ci-shard: own-history cell $i of $OWN_HISTORY_CELLS has no case" >&2
      return 1
    fi
    actual+="$cell"$'\n'
  done
  actual=$(printf '%s' "$actual" | LC_ALL=C sort) || return 1
  if [ "$actual" != "$ids" ]; then
    echo "ci-shard: the $OWN_HISTORY_CELLS own-history cells are not a partition of $OWN_HISTORY_TEST's cases:" >&2
    missing=$(comm -23 <(printf '%s\n' "$ids") <(printf '%s\n' "$actual") || true)
    extra=$(comm -13 <(printf '%s\n' "$ids") <(printf '%s\n' "$actual") || true)
    duplicates=$(printf '%s\n' "$actual" | uniq -d) || return 1
    if [ -n "$missing" ]; then
      echo "  in no cell:" >&2
      printf '  %s\n' "$missing" >&2
    fi
    if [ -n "$duplicates" ]; then
      echo "  in more than one cell:" >&2
      printf '  %s\n' "$duplicates" >&2
    fi
    if [ -n "$extra" ] && [ -z "$duplicates" ]; then
      echo "  in no $OWN_HISTORY_CASES directory:" >&2
      printf '  %s\n' "$extra" >&2
    fi
    return 1
  fi
}

report_bench_cells() {
  local total=$1 expected=$2 ids_count=$3 assignment=$4 unknown i count subs secs name
  unknown=$(unknown_weight) || return 1
  for ((i = 0; i < total; i++)); do
    count=$(printf '%s\n' "$assignment" | awk -F'\t' -v want="$i" '$1 == want && $2 == "test"' | wc -l) || return 1
    subs=$(printf '%s\n' "$assignment" | awk -F'\t' -v want="$i" '$1 == want && $2 == "sub"' | wc -l) || return 1
    if [ "$subs" -eq 0 ] && [ "$count" -eq 0 ]; then
      echo "ci-shard: bench cell $i of $total has no tests" >&2
      return 1
    fi
    if [ "$i" -lt "$OWN_HISTORY_CELLS" ]; then
      secs=0
      while IFS= read -r name; do
        secs=$((secs + ${CASE_SECONDS[$name]:-$unknown}))
      done < <(printf '%s\n' "$assignment" | awk -F'\t' -v want="$i" '$1 == want && $2 == "sub" { print $3 }')
      printf 'ci-shard: bench cell %d: %d of %d own-history cases, %d s of assigned case time\n' \
        "$i" "$subs" "$ids_count" "$secs" >&2
    else
      printf 'ci-shard: bench cell %d: %d other tests, no measured time\n' "$i" "$count" >&2
    fi
  done
  echo "ci-shard: $total bench cells partition all $(printf '%s\n' "$expected" | wc -l) tests of $BENCH, and $OWN_HISTORY_CELLS of them split its $ids_count cases" >&2
}

verify_bench() {
  local total=$1 names ids ids_count expected assignment
  if ! names=$(bench_suite_names); then return 1; fi
  if ! ids=$(verify_own_history_cases); then return 1; fi
  ids_count=$(printf '%s\n' "$ids" | wc -l)
  expected=$(printf '%s\n' "$names")
  if ! assignment=$(bench_assign "$total" "$names"); then return 1; fi
  verify_bench_top_partition "$total" "$expected" "$assignment" || return 1
  verify_bench_case_partition "$ids" "$assignment" || return 1
  report_bench_cells "$total" "$expected" "$ids_count" "$assignment" || return 1
}

verify() {
  verify_packages "$1" || return 1
  verify_bench "$2" || return 1
  if [ "$#" -ge 3 ]; then
    verify_slice "$TSP" "$3" || return 1
  else
    echo "ci-shard: cmd/tsp slices not checked: pass the cell count as a third argument to check them" >&2
  fi
  echo "ci-shard: $1 package shards, $2 bench cells and $3 cmd/tsp slices cover go list ./... exactly: every package, every $BENCH test, and every $OWN_HISTORY_TEST case runs in exactly one cell" >&2
}

is_count() {
  case "$1" in
    '' | *[!0-9]*) return 1 ;;
    *) return 0 ;;
  esac
}

is_cell() {
  is_count "$1" && [ "$1" -lt "$2" ] || {
    if is_count "$1"; then
      echo "ci-shard: cell index $1 is not below the cell count $2" >&2
    fi
    return 1
  }
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  case "${1:-}" in
    packages)
      [ "$#" -eq 3 ] || usage
      is_count "$2" && is_count "$3" || usage
      [ "$3" -gt 0 ] || usage
      is_cell "$2" "$3" || exit 2
      shard_packages "$2" "$3"
      ;;
    bench-run)
      [ "$#" -eq 3 ] || usage
      is_count "$2" && is_count "$3" || usage
      [ "$3" -gt 0 ] || usage
      is_cell "$2" "$3" || exit 2
      bench_run "$2" "$3"
      ;;
    verify-packages)
      [ "$#" -eq 2 ] || usage
      is_count "$2" && [ "$2" -gt 0 ] || usage
      verify_packages "$2"
      ;;
    verify-bench)
      [ "$#" -eq 2 ] || usage
      is_count "$2" && [ "$2" -gt 0 ] || usage
      verify_bench "$2"
      ;;
    slice-run)
      [ "$#" -eq 4 ] || usage
      is_count "$3" && is_count "$4" || usage
      [ "$4" -gt 0 ] || usage
      is_cell "$3" "$4" || exit 2
      slice_run "$2" "$3" "$4"
      ;;
    verify-slice)
      [ "$#" -eq 3 ] || usage
      is_count "$3" && [ "$3" -gt 0 ] || usage
      verify_slice "$2" "$3"
      ;;
    verify)
      [ "$#" -eq 3 ] || [ "$#" -eq 4 ] || usage
      is_count "$2" && [ "$2" -gt 0 ] || usage
      is_count "$3" && [ "$3" -gt 0 ] || usage
      if [ "$#" -eq 4 ]; then
        is_count "$4" && [ "$4" -gt 0 ] || usage
        verify "$2" "$3" "$4"
      else
        verify "$2" "$3"
      fi
      ;;
    *)
      usage
      ;;
  esac
fi
