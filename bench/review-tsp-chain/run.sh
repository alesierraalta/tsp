#!/usr/bin/env bash
# bench/review-tsp-chain/run.sh — launch the three arms of the review vs TSP vs chain protocol (#510,
# docs/testing/review-tsp-chain-protocol.md).
#
#   usage: run.sh <results-root> <model> [cases-glob]      (default glob: bench/cases/*)
#
# What it runs, into <results-root>:
#
#   arm A, review   <root>/A   tsp bench run --runner review --as-change --model M --runs 3 --cases <one case dir>
#   arm B, TSP      <root>/B   tsp bench run --runner pi --agent-config bench --as-change --model M --runs 3
#                              --cases <one case dir>
#   arm C, chain    <root>/C   tsp bench run --runner pi --agent-config bench --as-change --model M
#                              --cases <one case dir> --runs 1 --pin-from <that pair's reviewers.jsonl>
#
# A and B run one invocation per case, not one per corpus, because a launch has to survive a reboot: the first
# launch of this study died after 3h55m when the machine rebooted with its results in /tmp (tmpfs) and every arm
# was lost mid-corpus. One invocation per case bounds that loss to the case in flight, and a relaunch into the
# same root skips what is already on disk.
#
# The pairing rule, and why C is not one invocation. The protocol pairs C with A per case **and per run
# index**: C can only pin what the review actually wrote on that same run. But `--pin-from` is one fixed
# path, not a template — internal/bench/run.go hands it to PinPrompt(opts.PinFrom) once per run with no case
# or run index substituted into it — so a single `--runs 3` invocation of C would pin run 1's findings three
# times over every case. C therefore runs pair by pair: one invocation per (case, run index) with `--runs 1`
# and that pair's findings file, and the pair's output is moved from <tmp>/<case>/1 to <root>/C/<case>/<run>
# so the run index in C is A's run index rather than a constant 1.
#
# A pair whose review wrote no finding (missing or empty <root>/A/<case>/<run>/reviewers.jsonl) is skipped and
# reported as `nothing to pin`, which is what the protocol records for it: the script never invents an empty
# pin file to keep the grid rectangular.
#
# A case is done when every run index 1..N of it holds a result.json that is neither `"failed": true` nor
# `"invalid": true`. Anything less leaves the case to run, so a relaunch never shrinks the reading to the runs
# that happened to survive: a failed or invalid result is re-run with its case, exactly as the bench rewrites
# all N runs of the one case it is given.
#
# A failed bench invocation does not abort the study (a failed run is excluded from the analysis, not fatal):
# it is counted, the study continues, and the counts per arm are printed at the end.
#
# Analyze afterwards, exactly:
#
#   python3 bench/review-tsp-chain/analyze_chain.py "$root/B" "$root/C"
#
#   Every arm passes --bench-dir <root>/bench so the study writes its own history.jsonl instead of appending
#   rows to the repository's tracked bench/history.jsonl: 74 invocations would otherwise dirty a versioned file.

set -uo pipefail

usage="usage: run.sh <results-root> <model> [cases-glob]  (default glob: bench/cases/*)"
runs_per_arm=3

die() {
	printf 'run.sh: %s\n' "$*" >&2
	exit 2
}

[ $# -ge 2 ] || die "$usage"

# The protocol's corpus: 22 seeded defects plus 2 clean controls, the same cases as #372. It is the default because
# `bench/cases/*` selects all 209 cases of the bench: nine days of runs, and not the registered reading.
REGISTERED_CASES='bench/cases/h04-testify-notcontains-noncontainer-message*,bench/cases/h06-ent-like-pattern-escape*,bench/cases/h10-gokit-generic-atomic-alignment*,bench/cases/h12-gomicro-plan-delegate-notify-recovery*,bench/cases/h20-chi-request-pattern-subrouter*,bench/cases/h22-beszel-battery-name-invalid-utf8*,bench/cases/h28-zap-atomiclevel-form-content-type*,bench/cases/r01-age-bech32-unicode*,bench/cases/r05-validator-uuid-case*,bench/cases/r08-age-reader-eof*,bench/cases/r11-caddy-port-range*,bench/cases/r12-memos-webhook-unspecified*,bench/cases/r16-gin-upload-existing-dir*,bench/cases/r17-echo-gzip-encoding-case*,bench/cases/r24-compose-relay-already-connected*,bench/cases/r25-asdf-git-update-diverged*,bench/cases/r27-esbuild-mangle-label-try-loop*,bench/cases/r29-jaeger-mcp-search-depth-unlimited*,bench/cases/r33-zap-json-no-level-encoder*,bench/cases/r34-stringx-substr-reversed-range*,bench/cases/r37-filebrowser-directory-upload-hook*,bench/cases/r38-jaeger-criticalpath-inclusive-child*,bench/cases/c01-clean-allocate*,bench/cases/g05-clean-backoff*'

root=$1
model=$2
pattern=${3:-$REGISTERED_CASES}

[ -n "$root" ] || die "empty results root: $usage"
[ -n "$model" ] || die "empty model: $usage"

# A study resumes into the root it was launched into, so an existing root is not refused: a launcher that
# refuses to resume makes every reboot start the corpus over. What the old refusal protected against — a stale
# artifact standing in for a run this launch never made — is now decided per case by arm_done, which reads the
# result.json of every run index rather than the mere presence of a directory. A root holding none of the arm
# directories is still refused: that is some other study's directory, not this one's layout. An existing
# non-directory is refused because the arms need to mkdir inside it.
if [ -d "$root" ]; then
	if [ ! -d "$root/A" ] && [ ! -d "$root/B" ] && [ ! -d "$root/C" ]; then
		first_entry=$(find "$root" -mindepth 1 -maxdepth 1 -print -quit)
		if [ -n "$first_entry" ]; then
			die "refusing to start: $root is not empty and holds no arm directory (A, B, C); a study resumes into its own root"
		fi
	fi
elif [ -e "$root" ]; then
	die "refusing to start: $root exists and is not a directory"
fi

command -v tsp >/dev/null 2>&1 || die "tsp is not on PATH; build it from a clean commit of main and put it there"

shopt -s nullglob
# `--cases` takes a comma-separated list of globs (`internal/bench/run.go` splits on ","), so the pattern the
# study passes is split the same way here and every piece is expanded on its own. A single glob still works.
matches=()
IFS=',' read -r -a pieces <<<"$pattern"
for piece in "${pieces[@]}"; do
	# shellcheck disable=SC2206 # each piece is a glob on purpose: it is expanded here, per case.
	matches+=( $piece )
done
cases=()
for dir in ${matches[@]+"${matches[@]}"}; do
	if [ -d "$dir" ] && [ -f "$dir/KEY.json" ]; then
		cases+=("$dir")
	fi
done

[ ${#cases[@]} -gt 0 ] || die "no case directories (a directory holding KEY.json) match $pattern"
if [ ${#cases[@]} -ne 24 ]; then
	printf 'warning: %d cases selected, the protocol registers 24: this reading is a pilot, not the registered corpus\n' \
		"${#cases[@]}" >&2
fi

mkdir -p "$root/A" "$root/B" "$root/C" || die "could not create the arm directories under $root"

printf 'run.sh: root %s, model %s, %d case(s) from %s, %d run(s) per arm\n' \
	"$root" "$model" "${#cases[@]}" "$pattern" "$runs_per_arm"

# result_ok <path>: that result.json exists and holds neither `"failed": true` nor `"invalid": true`. No JSON
# parser is available in POSIX sh, so this is a grep on the two booleans the analysis excludes a run by; it is
# deliberately strict — a result it cannot read, and a file that is not there, are not done.
result_ok() {
	[ -f "$1" ] && [ -r "$1" ] || return 1
	grep -qE '"(failed|invalid)":[[:space:]]*true' "$1" && return 1
	return 0
}

# arm_done <arm-root> <case-name> <runs-per-arm>: every run index 1..N of that case already holds a result the
# study may count. A failed or invalid run is not done: skipping it would silently shrink the reading.
arm_done() {
	local run=1
	while [ "$run" -le "$3" ]; do
		result_ok "$1/$2/$run/result.json" || return 1
		run=$((run + 1))
	done
	return 0
}

# pair_done <chain-root> <case-name> <run>: arm C's unit is one (case, run index) pair, whose output sits one
# level shallower than a whole-corpus arm's, so the same test is asked of that one result.
pair_done() {
	result_ok "$1/$2/$3/result.json"
}

# case_produced <arm-root> <case>: the arm left at least one readable result for that case. Read from the
# artifacts rather than from the exit code, because a bench run can exit non-zero and still have written most
# of its cases, and the counts are meant to say what exists.
case_produced() {
	local path
	for path in "$1/$2"/*/result.json; do
		[ -f "$path" ] && return 0
	done
	return 1
}

# arm_cases <arm-root>: "<run> <failed>" over the globbed cases of one whole-corpus arm.
arm_cases() {
	local ran=0 failed=0 dir
	for dir in "${cases[@]}"; do
		if case_produced "$1" "$(basename "$dir")"; then
			ran=$((ran + 1))
		else
			failed=$((failed + 1))
		fi
	done
	printf '%d %d' "$ran" "$failed"
}

# --- arm A: review -----------------------------------------------------------------------------------------

mkdir -p "$root/bench" || die "$root/bench could not be created"

a_skip=0
for dir in "${cases[@]}"; do
	case_name=$(basename "$dir")
	if arm_done "$root/A" "$case_name" "$runs_per_arm"; then
		a_skip=$((a_skip + 1))
		printf 'arm A: %s: skipped (already done)\n' "$case_name"
		continue
	fi
	printf 'arm A: %s: tsp bench run --runner review --as-change --model %s --runs %d --cases %s --out %s --bench-dir %s\n' \
		"$case_name" "$model" "$runs_per_arm" "$dir" "$root/A" "$root/bench"
	tsp bench run --runner review --as-change --model "$model" --runs "$runs_per_arm" \
		--cases "$dir" --out "$root/A" --bench-dir "$root/bench"
	a_exit=$?
	# Recorded, not fatal, and never `set -e`: a case the bench fails still leaves the earlier cases' runs on
	# disk, and the counts come from what exists rather than from one exit status.
	if [ "$a_exit" -ne 0 ]; then
		printf 'arm A: %s: bench exited %d; the loop continues with the next case\n' "$case_name" "$a_exit"
	fi
done
read -r a_run a_failed <<<"$(arm_cases "$root/A")"

# --- arm B: TSP alone --------------------------------------------------------------------------------------

b_skip=0
for dir in "${cases[@]}"; do
	case_name=$(basename "$dir")
	if arm_done "$root/B" "$case_name" "$runs_per_arm"; then
		b_skip=$((b_skip + 1))
		printf 'arm B: %s: skipped (already done)\n' "$case_name"
		continue
	fi
	printf 'arm B: %s: tsp bench run --runner pi --agent-config bench --as-change --model %s --runs %d --cases %s --out %s --bench-dir %s\n' \
		"$case_name" "$model" "$runs_per_arm" "$dir" "$root/B" "$root/bench"
	tsp bench run --runner pi --agent-config bench --as-change --model "$model" --runs "$runs_per_arm" \
		--cases "$dir" --out "$root/B" --bench-dir "$root/bench"
	b_exit=$?
	if [ "$b_exit" -ne 0 ]; then
		printf 'arm B: %s: bench exited %d; the loop continues with the next case\n' "$case_name" "$b_exit"
	fi
done
read -r b_run b_failed <<<"$(arm_cases "$root/B")"

# --- arm C: chain, one invocation per (case, run index) ----------------------------------------------------

c_run=0
c_skip=0
c_done=0
c_failed=0

for dir in "${cases[@]}"; do
	case_name=$(basename "$dir")
	run=1
	while [ "$run" -le "$runs_per_arm" ]; do
		if pair_done "$root/C" "$case_name" "$run"; then
			c_done=$((c_done + 1))
			printf 'arm C: %s run %d: skipped (already done)\n' "$case_name" "$run"
			run=$((run + 1))
			continue
		fi
		findings="$root/A/$case_name/$run/reviewers.jsonl"
		# `-s` covers both "the review wrote no file" and "the review wrote an empty one": neither holds a
		# finding, and the protocol records that pair as nothing to pin rather than pinning air.
		if [ ! -s "$findings" ]; then
			c_skip=$((c_skip + 1))
			printf 'arm C: %s run %d: nothing to pin (%s missing or empty)\n' "$case_name" "$run" "$findings"
			run=$((run + 1))
			continue
		fi
		tmp=$(mktemp -d) || {
			c_failed=$((c_failed + 1))
			printf 'arm C: %s run %d: no temporary output dir could be created\n' "$case_name" "$run"
			run=$((run + 1))
			continue
		}
		printf 'arm C: %s run %d: tsp bench run --runner pi --agent-config bench --as-change --model %s --cases %s --runs 1 --pin-from %s --out %s --bench-dir %s\n' \
			"$case_name" "$run" "$model" "$dir" "$findings" "$tmp" "$root/bench"
		tsp bench run --runner pi --agent-config bench --as-change --model "$model" --cases "$dir" --runs 1 \
			--pin-from "$findings" --out "$tmp" --bench-dir "$root/bench"
		c_exit=$?
		if [ "$c_exit" -ne 0 ]; then
			c_failed=$((c_failed + 1))
			printf 'arm C: %s run %d: bench exited %d; its output is kept in %s and the pair counts as failed\n' \
				"$case_name" "$run" "$c_exit" "$tmp"
			run=$((run + 1))
			continue
		fi
		mkdir -p "$root/C/$case_name" || {
			c_failed=$((c_failed + 1))
			printf 'arm C: %s run %d: %s could not be created; its output is kept in %s\n' \
				"$case_name" "$run" "$root/C/$case_name" "$tmp"
			run=$((run + 1))
			continue
		}
		# A pair that is not done but already holds a directory here is a stale record from an earlier launch (an
		# invalid or failed result). Plain `mv` would put the fresh run *inside* that directory, which leaves the
		# stale result.json as the pair's record and nests one level deeper on every relaunch; the stale record
		# is moved into this invocation's evidence dir rather than deleted, because deleting a study's artifacts
		# is not this script's decision.
		if [ -d "$root/C/$case_name/$run" ]; then
			if ! mv "$root/C/$case_name/$run" "$tmp/stale-$case_name-$run"; then
				c_failed=$((c_failed + 1))
				printf 'arm C: %s run %d: the stale record at %s/%s could not be moved aside; its output is kept in %s\n' \
					"$case_name" "$run" "$root/C/$case_name" "$run" "$tmp"
				run=$((run + 1))
				continue
			fi
			printf 'arm C: %s run %d: stale record from an earlier launch moved to %s\n' \
				"$case_name" "$run" "$tmp/stale-$case_name-$run"
		fi
		if mv "$tmp/$case_name/1" "$root/C/$case_name/$run"; then
			c_run=$((c_run + 1))
		else
			c_failed=$((c_failed + 1))
			printf 'arm C: %s run %d: %s/1 could not be moved to %s/%s; its output is kept in %s\n' \
				"$case_name" "$run" "$tmp/$case_name" "$root/C/$case_name" "$run" "$tmp"
		fi
		# The per-pair output dir is left in place: its aggregate.json, summary.md and workspace are the
		# evidence that the pair ran, and deleting a study's own artifacts is not this script's decision.
		run=$((run + 1))
	done
done

# --- summary -----------------------------------------------------------------------------------------------

printf '\nsummary (%d case(s) from %s, model %s)\n' "${#cases[@]}" "$pattern" "$model"
printf 'arm A (review): cases run %d, skipped %d, failed %d (one invocation per case)\n' \
	"$a_run" "$a_skip" "$a_failed"
printf 'arm B (tsp):    cases run %d, skipped %d, failed %d (one invocation per case)\n' \
	"$b_run" "$b_skip" "$b_failed"
printf 'arm C (chain):  pairs run %d, skipped %d, already done %d, failed %d (one invocation per case and run index)\n' \
	"$c_run" "$c_skip" "$c_done" "$c_failed"
printf 'analyze: python3 bench/review-tsp-chain/analyze_chain.py %q %q\n' "$root/B" "$root/C"
