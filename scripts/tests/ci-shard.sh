#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=../ci-shard.sh
source "$script_dir/ci-shard.sh"

chunk="TestPaddingLine0123456789abcdefghijklmnopqrstuvwxyz0123456789"
block=""
for _ in $(seq 1 100); do
  block+="${chunk}"$'\n'
done

big="TestTargetFirst"$'\n'
while [ "${#big}" -lt 1200000 ]; do
  big+="$block"
done

fails=0
for _ in $(seq 1 20); do
  if ! has_line "$big" "TestTargetFirst"; then
    fails=$((fails + 1))
  fi
done
if [ "$fails" -ne 0 ]; then
  echo "tests/ci-shard: has_line missed first-line match in ${#big}-byte list ($fails/20 failures)" >&2
  exit 1
fi

if has_line "$big" "TestMissingName"; then
  echo "tests/ci-shard: has_line matched absent name" >&2
  exit 1
fi

if ! has_line $'-flag\nother' "-flag"; then
  echo "tests/ci-shard: has_line failed on leading-dash name" >&2
  exit 1
fi

if has_line "$big" "TestTarget"; then
  echo "tests/ci-shard: has_line matched partial line" >&2
  exit 1
fi

echo "tests/ci-shard: ok (${#big} bytes, 20/20 first-line hits, missing/dash/partial checks passed)"
