#!/usr/bin/env bash
# Replay the Stock Desk operations contract through the built CLI.
set -euo pipefail

unavailable() { printf 'unavailable: %s\n' "$*" >&2; exit 2; }
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../../.." && pwd -P)"
source_dir="${RUNTIME_PILOT_CASES:-$root/bench/cases}/f32-stock-desk"
contract=bench/cases/f32-stock-desk/fixture/docs/operations.md
go_cmd="${GO:-go}"
command -v "$go_cmd" >/dev/null || unavailable "Go tool not found: $go_cmd"
[ -d "$source_dir/fixture" ] && [ -d "$source_dir/fix/all" ] || unavailable "Stock Desk variants not found"
work="$(mktemp -d /tmp/runtime-pilot-stock-desk.XXXXXX)" || unavailable "could not create scratch"
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export GOCACHE="$work/go-cache" GOPATH="$work/go-path" GOFLAGS=-mod=mod \
	GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local

for variant in defective fixed; do
	tree="$work/$variant"
	# Setup failures are "could not run" (exit 2), never an observation that contradicts the matrix.
	mkdir "$tree" || unavailable "could not create $tree"
	cp -a "$source_dir/fixture/." "$tree/" || unavailable "could not copy the fixture for $variant"
	if [ "$variant" = fixed ]; then
		cp -a "$source_dir/fix/all/." "$tree/" || unavailable "could not apply the fix/all overlay"
	fi
	if ! (cd "$tree" && "$go_cmd" build -o "$tree/stockdesk" ./cmd/stockdesk) >"$work/build.log" 2>&1; then
		cat "$work/build.log" >&2
		unavailable "Go build failed for $variant"
	fi
done

checks=0
failures=0

observe() {
	local variant="$1" scenario="$2" contract_out="$3" known_out="$4" want_rc="$5" want_err="$6"
	shift 6
	local output error status=0 verdict
	"$work/$variant/stockdesk" "$@" >"$work/stdout" 2>"$work/stderr" || status=$?
	case "$status" in
	126|127) unavailable "could not execute Stock Desk CLI for $variant (exit $status)" ;;
	esac
	# Retain final newlines with a delimiter that the CLI never emits.
	output="$(cat "$work/stdout"; printf '\037')"; output="${output%$'\037'}"
	error="$(cat "$work/stderr"; printf '\037')"; error="${error%$'\037'}"
	verdict=GREEN
	if [ -n "$contract_out" ] && [ -z "$output" ]; then
		verdict=MISSING
	elif [ "$status" != "$want_rc" ] || [ "$output" != "$contract_out" ] || [ "$error" != "$want_err" ]; then
		verdict=RED
	fi
	printf '%s %s verdict=%s exit=%s stdout=%q stderr=%q\n' "$variant" "$scenario" "$verdict" "$status" "$output" "$error"
	checks=$((checks + 1))
	if [ "$verdict" = MISSING ] || [ "$status" != "$want_rc" ] || [ "$output" != "$known_out" ] || [ "$error" != "$want_err" ]; then
		failures=$((failures + 1))
	fi
}

printf 'recipe=stock-desk contract=%s variants=fixture,fix/all\n' "$contract"
lifecycle=(receive:widget:10 reserve:a:widget:5 dispatch:a:req:2 dispatch:a:req:2 order:a
           release:a balance:widget reopen:a:4 dispatch:a:req:2 order:a balance:widget)
correct=$'remaining=3 shipped=2 cycle=1\n8\nremaining=2 shipped=2 cycle=2\n4\n'
faulty=$'remaining=3 shipped=2 cycle=1\n10\nremaining=4 shipped=0 cycle=2\n6\n'
observe defective lifecycle "$correct" "$faulty" 0 "" "${lifecycle[@]}"
observe fixed lifecycle "$correct" "$correct" 0 "" "${lifecycle[@]}"

for variant in defective fixed; do
	once=$'remaining=3 shipped=2 cycle=1\n5\n'
	observe "$variant" repeat-control "$once" "$once" 0 "" \
		receive:x:10 reserve:a:x:5 dispatch:a:r:2 dispatch:a:r:2 order:a balance:x
	observe "$variant" rejected-release-control "" "" 1 $'order not found\n' release:missing
done

printf 'checks=%d mismatched=%d\n' "$checks" "$failures"
if [ "$failures" -ne 0 ]; then printf 'RESULT FAIL\n'; exit 1; fi
printf 'RESULT PASS\n'
