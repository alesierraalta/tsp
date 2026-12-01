#!/usr/bin/env bash
# A successful build is not an observation when the host refuses to run its binary.
set -euo pipefail

case_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
real_go="$(command -v go)"
scratch="$(mktemp -d -t tsp-stockdesk-exec-test.XXXXXX)"
trap 'rm -rf -- "$scratch"' EXIT

# Keep the wrapper in Bash so the test itself does not need executable temporary storage.
pilot_go() {
	"$PILOT_REAL_GO" "$@" || return
	if [ "$#" -ge 3 ] && [ "$1" = build ] && [ "$2" = -o ]; then
		case "$PILOT_EXEC_STATUS" in
		126) chmod a-x "$3" ;;
		127) mv -- "$3" "$3.unavailable" ;;
		esac
	fi
}
export -f pilot_go

expected_stdout='recipe=stock-desk contract=bench/cases/f32-stock-desk/fixture/docs/operations.md variants=fixture,fix/all'
for exec_status in 126 127; do
	status=0
	GO=pilot_go PILOT_REAL_GO="$real_go" PILOT_EXEC_STATUS="$exec_status" bash "$case_dir/probe_test.sh" \
		>"$scratch/stdout" 2>"$scratch/stderr" || status=$?
	expected_stderr="unavailable: could not execute Stock Desk CLI for defective (exit $exec_status)"
	if [ "$status" != 2 ] || ! cmp -s "$scratch/stdout" <(printf '%s\n' "$expected_stdout") ||
		! cmp -s "$scratch/stderr" <(printf '%s\n' "$expected_stderr"); then
		printf 'expected unavailable after host exit %s, got exit %s\n' "$exec_status" "$status" >&2
		cat "$scratch/stdout" "$scratch/stderr" >&2
		exit 1
	fi
	printf 'stock-desk host exit %s: unavailable (exit 2)\n' "$exec_status"
done
