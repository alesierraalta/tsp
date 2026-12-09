#!/usr/bin/env bash
#
# Split the Go suite into the cells CI runs (#379).
#
# `go test ./...` is 88-93% of a pull request's `test` job, so the suite runs as a matrix of cells
# instead of one step. The split has to be a function of the tree alone: the same tree always yields the
# same cells, every package lands in exactly one cell, and every one of internal/bench's tests lands in
# exactly one slice.
#
# Two dimensions, because a package is not a fine enough unit of time. Measured on the four-job round:
# internal/bench alone took 7m10s of a 7m15s round, 96% of the critical path, so bench cannot stay one
# cell; its top-level tests are sliced by name. The rest of the module ran 33 s to 2m59s per shard, so
# packages stay the unit there.
#
#   scripts/ci-shard.sh packages <index> <total>   one shard's packages, one per line
#   scripts/ci-shard.sh bench-run <index> <total>  one bench slice, as a `go test -run` regex
#   scripts/ci-shard.sh verify-packages <total>    fail unless the shards partition `go list ./...`
#                                                  less internal/bench
#   scripts/ci-shard.sh verify-bench <total>       fail unless the bench slices partition
#                                                  `go test -list` exactly
#   scripts/ci-shard.sh verify <packages> <bench>  both, and that they cover the module between them
#
# `verify` is what CI runs before it trusts a list, and what to run locally after adding a package,
# adding a test to internal/bench, or changing a weight.
set -euo pipefail

BENCH=github.com/alesierraalta/tsp/internal/bench

# The weight of a package is the number of `func Test` its test files declare. Count is not time:
# measured, internal/plan at weight 255 ran in 2.5 s while cmd/tsp's 325 and a package's own compile
# dominate its shard. Treat the table as a tie-break that keeps the large suites off one shard, not as a
# clock, and move a weight only from an observed shard time. internal/bench has no entry: it never joins
# the package split, its tests are sliced by name instead. A package that is not listed weighs 1.
declare -A WEIGHTS=(
  [github.com/alesierraalta/tsp/cmd/tsp]=325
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

usage() {
  echo "usage: $0 packages <index> <total> | bench-run <index> <total> |" >&2
  echo "       verify-packages <total> | verify-bench <total> | verify <packages> <bench>" >&2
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

# internal/bench's top-level tests, sorted. `go test -list` prints one name per line and then a summary
# line (`ok ...`), or nothing at all for a package without tests. These four prefixes are what `-run`
# can select, and `verify_bench` refuses any line that is neither a name nor that summary, so a name
# this rule would miss is reported rather than silently dropped from the comparison below.
BENCH_NAME='^(Test|Example|Fuzz|Benchmark)'

bench_raw() {
  local raw
  if ! raw=$(go test -list '.*' ./internal/bench); then
    echo "ci-shard: go test -list failed for $BENCH" >&2
    return 1
  fi
  printf '%s\n' "$raw"
}

bench_names() {
  bench_raw | awk -v rule="$BENCH_NAME" '$0 ~ rule' | LC_ALL=C sort
}

# Measured seconds of the top-level tests that dominate internal/bench, from a `-v` run:
#
#   TMPDIR=$HOME/.cache/tsp-tmp go test -count=1 -v -timeout 20m \
#     -run "$(scripts/ci-shard.sh bench-run 0 3)" \
#     -skip '^TestCorpusSuitesAreGreenOnEveryVariant$' ./internal/bench
#
# and read the `--- PASS: TestX (Ns)` lines. Refresh the number from an observed slice time, never from a
# guess. Measured on a loaded laptop: TestCorpusOwnHistory... took 286.3 s while the other 116 tests of its
# slice summed to ~17 s, and CI's whole slice 0 was 285.7 s — the count-based split it replaced had put
# 121 tests in a cell whose time was almost entirely this one. A name listed here that `go test -list`
# no longer prints fails `verify`, so the table cannot rot into a stale reservation.
declare -A HEAVY=(
  [TestCorpusOwnHistoryFixtureSuitesUnderAnEnclosingRepository]=286
)

# Assignment, in two parts. The heavy tests take slices 0..H-1, longest first to the least loaded of
# them, because a test that is minutes long cannot share a cell with anything: it sets the round's floor
# whether or not it has company. Every other test goes to `cksum(name) % (total - H)`, offset past the
# heavy slices. The hash is a function of the name alone, so adding or deleting one test moves that test
# and nothing else — position round-robin over sorted names moved all 481 of them when one name that
# sorted early was added. Prints `slice<TAB>name` lines; reads the sorted names on stdin.
bench_assign() {
  local total=$1 names=$2 name count rest stale=0
  for name in "${!HEAVY[@]}"; do
    if ! printf '%s\n' "$names" | grep -qxF "$name"; then
      echo "ci-shard: HEAVY names $name, which go test -list $BENCH does not print:" >&2
      echo "  refresh the table from a -v run instead of reserving a slice for a test that is gone" >&2
      stale=1
    fi
  done
  [ "$stale" -eq 0 ] || return 1
  count=${#HEAVY[@]}
  if [ "$count" -gt "$total" ]; then
    echo "ci-shard: HEAVY holds $count tests but there are only $total bench slices" >&2
    return 1
  fi
  rest=$((total - count))
  {
    for name in "${!HEAVY[@]}"; do printf '%s %s\n' "${HEAVY[$name]}" "$name"; done \
      | LC_ALL=C sort -k1,1nr -k2,2 \
      | awk -v limit="$count" '
          {
            slice = 0
            for (i = 1; i < limit; i++) if (load[i] < load[slice]) slice = i
            load[slice] += $1
            print slice, $2
          }'
    if [ "$rest" -gt 0 ]; then
      printf '%s\n' "$names" \
        | grep -vxF -f <(for name in "${!HEAVY[@]}"; do printf '%s\n' "$name"; done) \
        | while IFS= read -r name; do
            printf '%s %s\n' "$(( $(printf '%s' "$name" | cksum | cut -d' ' -f1) % rest + count ))" "$name"
          done || true
    fi
  }
}

# One slice of the assignment above, sorted.
bench_slice() {
  bench_assign "$2" "$1" | awk -v want="$3" '$1 == want { print $2 }' | LC_ALL=C sort
}

# Longest processing time first: the heaviest package goes to the least loaded shard, so the shards end
# up within one heavy package of each other. Ties go to the lowest index and the list is sorted, so the
# result does not depend on the order `go list` happens to print. Reads the package list on stdin.
split_from() {
  local total=$1
  awk -v skip="$BENCH" '$0 != skip && NF' \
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
  local index=$1 total=$2 names slice
  if ! names=$(bench_names); then return 1; fi
  if [ -z "$names" ]; then
    echo "ci-shard: go test -list printed no test for $BENCH" >&2
    return 1
  fi
  slice=$(bench_slice "$names" "$total" "$index")
  if [ -z "$slice" ]; then
    echo "ci-shard: bench slice $index of $total has no tests: $total slices are more than $BENCH allows" >&2
    return 1
  fi
  # Anchored, so a test whose name is a prefix of another cannot pull the other into its slice.
  printf '^(%s)$\n' "$(printf '%s\n' "$slice" | paste -sd '|' -)"
}

verify_packages() {
  local total=$1 full expected actual missing extra duplicates
  if ! full=$(go_list); then return 1; fi
  if ! printf '%s\n' "$full" | grep -qxF "$BENCH"; then
    echo "ci-shard: $BENCH is not in go list ./...: the bench slices would cover nothing" >&2
    return 1
  fi
  expected=$(printf '%s\n' "$full" | awk -v skip="$BENCH" '$0 != skip' | LC_ALL=C sort)
  actual=$(printf '%s\n' "$full" | split_from "$total" | awk '{ print $3 }' | LC_ALL=C sort)
  if [ "$actual" != "$expected" ]; then
    echo "ci-shard: the $total package shards are not a partition of go list ./... less $BENCH:" >&2
    missing=$(comm -23 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    extra=$(comm -13 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    [ -z "$missing" ] || { echo "  in no shard:" >&2; printf '  %s\n' $missing >&2; }
    [ -z "$extra" ] || { echo "  in no package list, or in a shard twice:" >&2; printf '  %s\n' $extra >&2; }
    return 1
  fi
  duplicates=$(printf '%s\n' "$actual" | uniq -d)
  if [ -n "$duplicates" ]; then
    echo "ci-shard: these packages are in more than one shard:" >&2
    printf '  %s\n' $duplicates >&2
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
  echo "ci-shard: $total package shards partition all $(printf '%s\n' "$actual" | wc -l) packages of go list ./... less $BENCH" >&2
}

verify_bench() {
  local total=$1 raw names actual expected slice i missing extra duplicates count unaccounted assignment seconds name
  if ! raw=$(bench_raw); then return 1; fi
  names=$(printf '%s\n' "$raw" | awk -v rule="$BENCH_NAME" '$0 ~ rule' | LC_ALL=C sort)
  if [ -z "$names" ]; then
    echo "ci-shard: go test -list printed no test for $BENCH" >&2
    return 1
  fi
  # The slices are compared to the names, so a name the rule drops would drop out of both sides and
  # still look like a partition. Every line -list printed has to be a name or the `ok` summary, or the
  # comparison proves nothing about the line it left out.
  unaccounted=$(printf '%s\n' "$raw" | awk -v rule="$BENCH_NAME" '$0 !~ rule && $0 !~ /^ok[[:space:]]/ && NF')
  if [ -n "$unaccounted" ]; then
    echo "ci-shard: go test -list printed lines that are neither a test name nor the ok summary:" >&2
    printf '  %s\n' "$unaccounted" >&2
    return 1
  fi
  expected=$(printf '%s\n' "$names")
  if ! assignment=$(bench_assign "$total" "$names"); then return 1; fi
  actual=""
  for ((i = 0; i < total; i++)); do
    slice=$(printf '%s\n' "$assignment" | awk -v want="$i" '$1 == want { print $2 }' | LC_ALL=C sort)
    if [ -z "$slice" ]; then
      echo "ci-shard: bench slice $i of $total has no tests: $total slices are more than $BENCH allows" >&2
      return 1
    fi
    actual+="$slice"$'\n'
  done
  actual=$(printf '%s' "$actual" | LC_ALL=C sort)
  if [ "$actual" != "$expected" ]; then
    echo "ci-shard: the $total bench slices are not a partition of go test -list $BENCH:" >&2
    missing=$(comm -23 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    extra=$(comm -13 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") || true)
    if [ -n "$missing" ]; then
      echo "  in no slice:" >&2
      printf '  %s\n' $missing >&2
    fi
    duplicates=$(printf '%s\n' "$actual" | uniq -d)
    if [ -n "$duplicates" ]; then
      echo "  in more than one slice:" >&2
      printf '  %s\n' $duplicates >&2
    fi
    if [ -n "$extra" ] && [ -z "$duplicates" ]; then
      echo "  listed by go test -list but not by any name rule:" >&2
      printf '  %s\n' $extra >&2
    fi
    return 1
  fi
  for ((i = 0; i < total; i++)); do
    count=$(printf '%s\n' "$assignment" | awk -v want="$i" '$1 == want { print $2 }' | wc -l)
    seconds=0
    while IFS= read -r name; do
      seconds=$((seconds + ${HEAVY[$name]:-0}))
    done < <(printf '%s\n' "$assignment" | awk -v want="$i" '$1 == want { print $2 }')
    printf 'ci-shard: bench slice %d: %d tests, %d s of measured heavy time\n' "$i" "$count" "$seconds" >&2
  done
  echo "ci-shard: $total bench slices partition all $(printf '%s\n' "$expected" | wc -l) tests of $BENCH" >&2
}

verify() {
  verify_packages "$1" || return 1
  verify_bench "$2" || return 1
  echo "ci-shard: $1 package shards and $2 bench slices cover go list ./... exactly: every package and every $BENCH test runs in exactly one cell" >&2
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
  verify)
    [ "$#" -eq 3 ] || usage
    is_count "$2" && [ "$2" -gt 0 ] || usage
    is_count "$3" && [ "$3" -gt 0 ] || usage
    verify "$2" "$3"
    ;;
  *)
    usage
    ;;
esac
