#!/usr/bin/env bash
#
# Split `go list ./...` into the package shards CI runs (#379).
#
# `go test ./...` is 88-93% of a pull request's `test` job, so the suite runs as a matrix of shards
# instead of one step. The split has to be a function of the package list alone: the same tree always
# yields the same shards, every package lands in exactly one of them, and the packages that dominate
# the suite are spread across shards instead of collected in whichever shard holds internal/bench.
#
#   scripts/ci-shard.sh packages <index> <total>   the packages of one shard, one per line
#   scripts/ci-shard.sh verify <total>             fail unless the shards partition go list ./...
#
# `packages` prints the package list a shard runs; `verify` is what CI runs before it trusts one, and
# what to run locally after adding a package or changing a weight.
set -euo pipefail

# The weight of a package is the size of its suite: the number of `func Test` its test files declare.
# Test count is not seconds, but it is the one weight that is reproducible on any machine and it ranks
# the package list the way the clock does — internal/bench (485) and cmd/tsp (325) hold a third of the
# suite between them and no other package is close, so they land in different shards. A package that
# is not listed weighs 1, which spreads the small suites by count.
#
# If a shard ever runs long, time the run and move a weight: the balance changes only through this
# table, and `verify` re-proves the partition after every edit.
declare -A WEIGHTS=(
  [github.com/alesierraalta/tsp/internal/bench]=485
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
  echo "usage: $0 packages <index> <total> | verify <total>" >&2
  exit 2
}

# Longest processing time first: the heaviest package goes to the least loaded shard, so the shards end
# up within one heavy package of each other. Ties go to the lowest index and the package list is sorted,
# so the result does not depend on the order `go list` happens to print.
split() {
  local total=$1
  go list ./... \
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
  local index=$1 total=$2 list
  list=$(split "$total" | awk -v want="$index" '$1 == want { print $3 }' | LC_ALL=C sort)
  if [ -z "$list" ]; then
    echo "ci-shard: shard $index of $total has no packages: $total shards are more than the split allows" >&2
    return 1
  fi
  printf '%s\n' "$list"
}

verify() {
  local total=$1 expected actual duplicates
  expected=$(go list ./... | LC_ALL=C sort)
  actual=$(split "$total" | awk '{ print $3 }' | LC_ALL=C sort)
  if [ "$actual" != "$expected" ]; then
    echo "ci-shard: the shards of $total are not a partition of go list ./...:" >&2
    comm -3 <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") >&2 || true
    return 1
  fi
  duplicates=$(printf '%s\n' "$actual" | uniq -d)
  if [ -n "$duplicates" ]; then
    echo "ci-shard: these packages are in more than one shard:" >&2
    printf '%s\n' "$duplicates" >&2
    return 1
  fi
  split "$total" \
    | awk -v total="$total" '
        { packages[$1]++; load[$1] += $2 }
        END {
          for (shard = 0; shard < total; shard++) {
            if (packages[shard] == 0) {
              printf "ci-shard: shard %d of %d has no packages\n", shard, total > "/dev/stderr"
              exit 1
            }
            printf "ci-shard: shard %d: %d packages, weight %d\n", shard, packages[shard], load[shard] > "/dev/stderr"
          }
        }'
  echo "ci-shard: $total shards partition all $(printf '%s\n' "$actual" | wc -l) packages of go list ./..." >&2
}

is_count() {
  case "$1" in
    '' | *[!0-9]*) return 1 ;;
    *) return 0 ;;
  esac
}

case "${1:-}" in
  packages)
    [ "$#" -eq 3 ] || usage
    is_count "$2" && is_count "$3" || usage
    [ "$3" -gt 0 ] || usage
    [ "$2" -lt "$3" ] || { echo "ci-shard: shard index $2 is not below the shard count $3" >&2; exit 2; }
    shard_packages "$2" "$3"
    ;;
  verify)
    [ "$#" -eq 2 ] || usage
    is_count "$2" && [ "$2" -gt 0 ] || usage
    verify "$2"
    ;;
  *)
    usage
    ;;
esac
