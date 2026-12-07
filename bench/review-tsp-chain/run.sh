#!/usr/bin/env bash
# bench/review-tsp-chain/run.sh — launch the three arms of the review vs TSP vs chain protocol (#510,
# docs/testing/review-tsp-chain-protocol.md).
#
#   usage: run.sh <results-root> <model> [cases-glob] [jobs]
#
#          (default glob: the registered 24 cases; default jobs: 1)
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
# An arm's directory for a case is not named exactly like the case directory. A vendored case is written under
# its own name, but a case shipped by reference runs from the cache copy MaterializeCase builds, named
# <case>-<12 hex of the source digest> (internal/bench/source.go), and the run writes *that* name into the arm
# root (`ws := filepath.Join(opts.Out, name, run, "ws")`, name = filepath.Base(caseDir) in internal/bench/run.go).
# The arm root therefore holds both spellings for one corpus — 22 hashed and 3 not, for the registered 24 — and a
# launcher that assumes the plain name reads nothing for the hashed ones. arm_case_dir is the one place that
# resolves the layout, so the skip tests, the chain's findings path, the move of a finished pair and the summary
# counts all agree on where a case sits.
#
# A case is done when every run index 1..N of it holds a result.json that is neither `"failed": true` nor
# `"invalid": true`. Anything less leaves the case to run, so a relaunch never shrinks the reading to the runs
# that happened to survive: a failed or invalid result is re-run with its case, exactly as the bench rewrites
# all N runs of the one case it is given.
#
# A failed bench invocation does not abort the study (a failed run is excluded from the analysis, not fatal):
# it is counted, the study continues, the pool is not aborted, and the counts per arm are printed at the end.
#
# `jobs` is how many units run at once. The registered grid is 216 agent runs (24 cases x 3 runs x 3 arms) of
# 150-350 s each, which is ~15 h end to end, and the unit is independent of every other unit: each one
# scaffolds its own workspace and clones its own agent config, so running several at once changes wall clock
# and nothing else — the model is free here, so it changes no cost either. A unit is one case for arms A and B
# and one (case, run index) pair for arm C, exactly the invocations the sequential loop made. The unit lists
# are still built before anything runs, so the skip tests decide what enters the pool as they decided what the
# loop ran, and every count in the summary is read off the artifacts afterwards: the units are separate
# processes and keep no shared counter, so two units finishing at once cannot corrupt the summary.
#
# Analyze afterwards, exactly:
#
#   python3 bench/review-tsp-chain/analyze_chain.py "$root/B" "$root/C"
#
#   Every arm passes --bench-dir <root>/bench so the study writes its own history.jsonl instead of appending
#   rows to the repository's tracked bench/history.jsonl: 74 invocations would otherwise dirty a versioned file.

set -uo pipefail

usage="usage: run.sh <results-root> <model> [cases-glob] [jobs]  (default glob: the registered cases, default jobs: 1)"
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
jobs=${4-1}

[ -n "$root" ] || die "empty results root: $usage"
[ -n "$model" ] || die "empty model: $usage"

# `jobs` is the width of the pool, so it is a positive integer and nothing else: a count of units that is not a
# count (empty, negative, `4x`) would otherwise reach xargs as a flag or a width the study cannot honour.
case "$jobs" in
'' | *[!0-9]*) die "jobs must be a positive integer, got '$jobs': $usage" ;;
esac
[ "$jobs" -ge 1 ] || die "jobs must be a positive integer, got '$jobs': $usage"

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
command -v xargs >/dev/null 2>&1 || die "xargs is not on PATH; it is the pool the study's units run through"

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

printf 'run.sh: root %s, model %s, %d case(s) from %s, %d run(s) per arm, jobs %d\n' \
	"$root" "$model" "${#cases[@]}" "$pattern" "$runs_per_arm" "$jobs"

# result_ok <path>: that result.json exists and holds neither `"failed": true` nor `"invalid": true`. No JSON
# parser is available in POSIX sh, so this is a grep on the two booleans the analysis excludes a run by; it is
# deliberately strict — a result it cannot read, and a file that is not there, are not done.
result_ok() {
	[ -f "$1" ] && [ -r "$1" ] || return 1
	grep -qE '"(failed|invalid)":[[:space:]]*true' "$1" && return 1
	return 0
}

# arm_case_dir <arm-root> <case-name>: the directory an arm wrote for that case, in $arm_case_path.
#
# The exact name and every <case-name>-* sibling are candidates, and the case resolves only when exactly one of
# them is a directory: the arm root holds one directory per case it ran, whichever spelling the case is written
# under. Zero candidates means the arm has not run that case. Two or more means the reading cannot say which
# directory holds it — a stale cache copy beside a fresh one, or a hand-made one — and this returns 2 having
# named the case and every candidate, because pinning the chain from the wrong directory must never be silent.
arm_case_dir() {
	local root=$1 name=$2 found=() dir
	arm_case_path=
	if [ -d "$root/$name" ]; then
		found+=("$root/$name")
	fi
	# A glob that matches nothing arrives literally when nullglob is off, which it is in a pool unit's fresh
	# bash; `[ -d ]` drops that word, so the count below is the same either way.
	for dir in "$root/$name"-*; do
		[ -d "$dir" ] && found+=("$dir")
	done
	case ${#found[@]} in
	0) return 1 ;;
	1)
		arm_case_path="${found[0]}"
		return 0
		;;
	esac
	printf 'run.sh: %s: %d directories in %s hold this case:\n' "$name" "${#found[@]}" "$root" >&2
	for dir in "${found[@]}"; do
		printf 'run.sh:   %s\n' "$dir" >&2
	done
	printf 'run.sh: refusing to guess which one holds it: one case must resolve to one directory\n' >&2
	return 2
}

# arm_case_or_die <arm-root> <case-name>: as arm_case_dir, except that an ambiguous name stops the study. Every
# caller in this script's own flow wants that: a reading built on a guessed directory is not a reading.
arm_case_or_die() {
	local status=0
	arm_case_dir "$1" "$2" || status=$?
	[ "$status" -ne 2 ] || exit 2
	return "$status"
}

# arm_done <arm-root> <case-name> <runs-per-arm>: every run index 1..N of that case already holds a result the
# study may count. A case with no directory is not done, and a failed or invalid run is not done: skipping it
# would silently shrink the reading.
arm_done() {
	local run=1 case_dir
	arm_case_or_die "$1" "$2" || return 1
	case_dir=$arm_case_path
	while [ "$run" -le "$3" ]; do
		result_ok "$case_dir/$run/result.json" || return 1
		run=$((run + 1))
	done
	return 0
}

# pair_done <chain-root> <case-name> <run>: arm C's unit is one (case, run index) pair, whose output sits one
# level shallower than a whole-corpus arm's, so the same test is asked of that one result.
pair_done() {
	local case_dir
	arm_case_or_die "$1" "$2" || return 1
	case_dir=$arm_case_path
	result_ok "$case_dir/$3/result.json"
}

# case_produced <arm-root> <case>: the arm left at least one readable result for that case. Read from the
# artifacts rather than from the exit code, because a bench run can exit non-zero and still have written most
# of its cases, and the counts are meant to say what exists.
case_produced() {
	local path
	arm_case_or_die "$1" "$2" || return 1
	for path in "$arm_case_path"/*/result.json; do
		[ -f "$path" ] && return 0
	done
	return 1
}

# arm_cases <arm-root>: the <run> <failed> counts over the globbed cases of one whole-corpus arm, left in
# $arm_ran and $arm_failed. A variable rather than printed text, so the counts are read in this shell: an
# ambiguous case stops the study here too, and a count taken in a subshell would drop that stop on the floor.
arm_cases() {
	local dir
	arm_ran=0
	arm_failed=0
	for dir in "${cases[@]}"; do
		if case_produced "$1" "$(basename "$dir")"; then
			arm_ran=$((arm_ran + 1))
		else
			arm_failed=$((arm_failed + 1))
		fi
	done
}

# --- the pool ----------------------------------------------------------------------------------------------

# run_ab <arm> <case-name> <case-dir>: one unit of the A/B pool, one case of one arm. The two arms share no
# artifact — A writes <root>/A, B writes <root>/B — so they are pooled together; the unit is the same invocation
# the sequential loop made, flags and all.
run_ab() {
	local arm=$1 case_name=$2 dir=$3 arm_root tmp bench_exit=0 tmp_case=0 dest
	arm_root="$root/$arm"
	tmp=$(mktemp -d) || {
		printf 'arm %s: %s: no temporary output dir could be created\n' "$arm" "$case_name"
		return 0
	}
	trap 'rm -rf -- "$tmp"' RETURN EXIT
	case "$arm" in
	A)
		printf 'arm A: %s: tsp bench run --runner review --as-change --model %s --runs %d --cases %s --out %s --bench-dir %s\n' \
			"$case_name" "$model" "$runs_per_arm" "$dir" "$tmp" "$root/bench"
		tsp bench run --runner review --as-change --model "$model" --runs "$runs_per_arm" \
			--cases "$dir" --out "$tmp" --bench-dir "$root/bench"
		bench_exit=$?
		;;
	B)
		printf 'arm B: %s: tsp bench run --runner pi --agent-config bench --as-change --model %s --runs %d --cases %s --out %s --bench-dir %s\n' \
			"$case_name" "$model" "$runs_per_arm" "$dir" "$tmp" "$root/bench"
		tsp bench run --runner pi --agent-config bench --as-change --model "$model" --runs "$runs_per_arm" \
			--cases "$dir" --out "$tmp" --bench-dir "$root/bench"
		bench_exit=$?
		;;
	esac
	# Recorded, not fatal, and never `set -e`: a case the bench fails still leaves the earlier cases' runs on
	# disk, and the counts come from what exists rather than from one exit status.
	if [ "$bench_exit" -ne 0 ]; then
		printf 'arm %s: %s: bench exited %d; its output is kept in %s and the pool continues with the other units\n' \
			"$arm" "$case_name" "$bench_exit" "$tmp"
		return 0
	fi
	mkdir -p "$arm_root" || {
		printf 'arm %s: %s: %s could not be created; its output is kept in %s\n' \
			"$arm" "$case_name" "$arm_root" "$tmp"
		return 0
	}
	arm_case_dir "$tmp" "$case_name" || tmp_case=$?
	if [ "$tmp_case" -eq 0 ]; then
		dest="$arm_root/$(basename "$arm_case_path")"
		if [ -d "$dest" ]; then
			if ! mv "$dest" "$tmp/stale-$(basename "$arm_case_path")"; then
				printf 'arm %s: %s: the stale record at %s could not be moved aside; its output is kept in %s\n' \
					"$arm" "$case_name" "$dest" "$tmp"
				return 0
			fi
			printf 'arm %s: %s: stale record from an earlier launch moved to %s\n' \
				"$arm" "$case_name" "$tmp/stale-$(basename "$arm_case_path")"
		fi
		if mv "$arm_case_path" "$dest"; then
			return 0
		fi
	fi
	printf 'arm %s: %s: %s could not be moved to %s; its output is kept in %s\n' \
		"$arm" "$case_name" "${arm_case_path:-$tmp/$case_name}" "$arm_root" "$tmp"
	return 0
}

# run_chain <case-name> <run> <case-dir> <findings>: one (case, run index) pair of arm C, exactly the invocation
# the sequential loop made, with its output moved from <tmp>/<case>/1 to <root>/C/<case>/<run>.
run_chain() {
	local case_name=$1 run=$2 dir=$3 findings=$4 tmp bench_exit=0 tmp_case=0
	tmp=$(mktemp -d) || {
		printf 'arm C: %s run %d: no temporary output dir could be created\n' "$case_name" "$run"
		return 0
	}
	trap 'rm -rf -- "$tmp"' RETURN EXIT
	printf 'arm C: %s run %d: tsp bench run --runner pi --agent-config bench --as-change --model %s --cases %s --runs 1 --pin-from %s --out %s --bench-dir %s\n' \
		"$case_name" "$run" "$model" "$dir" "$findings" "$tmp" "$root/bench"
	tsp bench run --runner pi --agent-config bench --as-change --model "$model" --cases "$dir" --runs 1 \
		--pin-from "$findings" --out "$tmp" --bench-dir "$root/bench"
	bench_exit=$?
	if [ "$bench_exit" -ne 0 ]; then
		printf 'arm C: %s run %d: bench exited %d; its output is kept in %s and the pair counts as failed\n' \
			"$case_name" "$run" "$bench_exit" "$tmp"
		return 0
	fi
	mkdir -p "$root/C/$case_name" || {
		printf 'arm C: %s run %d: %s could not be created; its output is kept in %s\n' \
			"$case_name" "$run" "$root/C/$case_name" "$tmp"
		return 0
	}
	# A pair that is not done but already holds a directory here is a stale record from an earlier launch (an
	# invalid or failed result). Plain `mv` would put the fresh run *inside* that directory, which leaves the
	# stale result.json as the pair's record and nests one level deeper on every relaunch; the stale record is
	# moved into this invocation's evidence dir rather than deleted, because deleting a study's artifacts is not
	# this script's decision. Each pair is its own unit, so two units of the same case never contend for this
	# path: they hold different run indices.
	if [ -d "$root/C/$case_name/$run" ]; then
		if ! mv "$root/C/$case_name/$run" "$tmp/stale-$case_name-$run"; then
			printf 'arm C: %s run %d: the stale record at %s/%s could not be moved aside; its output is kept in %s\n' \
				"$case_name" "$run" "$root/C/$case_name" "$run" "$tmp"
			return 0
		fi
		printf 'arm C: %s run %d: stale record from an earlier launch moved to %s\n' \
			"$case_name" "$run" "$tmp/stale-$case_name-$run"
	fi
	# The temp root has the same naming behaviour as every other arm root — this bench writes the case's own
	# directory name — so the pair's directory is resolved there too instead of assumed to be <tmp>/<case>.
	arm_case_dir "$tmp" "$case_name" || tmp_case=$?
	if [ "$tmp_case" -eq 0 ]; then
		if mv "$arm_case_path/1" "$root/C/$case_name/$run"; then
			return 0
		fi
	fi
	# The per-pair output dir is left in place: its aggregate.json, summary.md and workspace are the evidence
	# that the pair ran, and deleting a study's own artifacts is not this script's decision. No directory at
	# all is the bench having written nothing, which the same message reports.
	printf 'arm C: %s run %d: %s could not be moved to %s/%s; its output is kept in %s\n' \
		"$case_name" "$run" "${arm_case_path:-$tmp/$case_name}" "$root/C/$case_name" "$run" "$tmp"
	return 0
}

# A unit is one shell command line and runs in a fresh bash: its functions and the three values every unit reads
# are exported, so a unit stays a call instead of a re-quoting of the bench command line.
export root model runs_per_arm
export -f run_ab run_chain arm_case_dir

# pool <unit>... — run every unit through `jobs` concurrent shells. -0 keeps a unit line one argument whatever
# spacing its paths carry, -n 1 gives each unit one process, and -P is the width. An empty list starts nothing
# rather than one command with no arguments. The pool's own exit status is ignored on purpose: a unit reports
# its bench exit itself, an exit code of 255 from a unit would otherwise stop xargs mid-corpus, and the counts
# come from the artifacts rather than from the pool.
pool() {
	[ "$#" -gt 0 ] || return 0
	printf '%s\0' "$@" | xargs -0 -n 1 -P "$jobs" bash -c
	return 0
}

# --- arms A and B: one unit per case, listed first and run together -------------------------------------------
#
# The list is built before the pool runs, so the skip test still decides what enters it, and the invocation that
# already finished is still the one left out. A's units are listed before B's to keep the arm order the study
# reads its output in.

mkdir -p "$root/bench" || die "$root/bench could not be created"

ab_units=()
a_skip=0
b_skip=0
for arm in A B; do
	for dir in "${cases[@]}"; do
		case_name=$(basename "$dir")
		if arm_done "$root/$arm" "$case_name" "$runs_per_arm"; then
			if [ "$arm" = A ]; then
				a_skip=$((a_skip + 1))
			else
				b_skip=$((b_skip + 1))
			fi
			printf 'arm %s: %s: skipped (already done)\n' "$arm" "$case_name"
			continue
		fi
		ab_units+=("run_ab $arm $(printf '%q' "$case_name") $(printf '%q' "$dir")")
	done
done
pool ${ab_units[@]+"${ab_units[@]}"}
arm_cases "$root/A"
a_run=$arm_ran
a_failed=$arm_failed
arm_cases "$root/B"
b_run=$arm_ran
b_failed=$arm_failed

# --- arm C: chain, one unit per (case, run index), listed only after A and B finished ----------------------

c_skip=0
c_done=0
c_units=()
c_keys=()

# `--runner review` does not write reviewers.jsonl: its answer lives in each run's result.json as
# final_message. The chain is handed one findings file per pair, so it is materialized here from what arm A
# actually answered. Skipping this is what left arm C with 72 pairs and nothing to pin in the first run.
if [ -d "$root/A" ]; then
	python3 "$(dirname "$0")/materialize_findings.py" "$root/A" || die "the chain arm has no findings to consume: arm A produced no readable answer in $root/A"
fi

# C's list is built here, after both pools, and not beside A's: a C unit pins that pair's reviewers.jsonl, which
# an A unit still in flight would not have written yet. The list is built before its pool runs, so the skip test
# and the "nothing to pin" test decide what enters it exactly as they decided what the loop ran.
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
		# Arm A's directory for the case is resolved the same way, not assumed: this is the lookup that made
		# the first run of the study report all 72 pairs nothing to pin while every reviewers.jsonl sat one
		# hashed directory away from where the launcher looked.
		findings=
		if arm_case_or_die "$root/A" "$case_name"; then
			findings="$arm_case_path/$run/reviewers.jsonl"
		fi
		# `-s` covers both "the review wrote no file" and "the review wrote an empty one": neither holds a
		# finding, and the protocol records that pair as nothing to pin rather than pinning air.
		if [ ! -s "$findings" ]; then
			c_skip=$((c_skip + 1))
			printf 'arm C: %s run %d: nothing to pin (%s missing or empty)\n' "$case_name" "$run" \
				"${findings:-no directory under $root/A}"
			run=$((run + 1))
			continue
		fi
		c_units+=("run_chain $(printf '%q' "$case_name") $run $(printf '%q' "$dir") $(printf '%q' "$findings")")
		c_keys+=("$case_name $run")
		run=$((run + 1))
	done
done
pool ${c_units[@]+"${c_units[@]}"}

# A pair's count comes from its artifact, like the whole-corpus arms': an enqueued pair whose result.json is on
# disk with neither `"failed": true` nor `"invalid": true` ran, and one without it did not. The units are
# separate processes and keep no counter to hand back, and a count read off the artifacts afterwards cannot be
# corrupted by two units finishing at once.
c_run=0
for key in ${c_keys[@]+"${c_keys[@]}"}; do
	if pair_done "$root/C" "${key%% *}" "${key##* }"; then
		c_run=$((c_run + 1))
	fi
done
c_failed=$(( ${#c_keys[@]} - c_run ))

# --- summary -----------------------------------------------------------------------------------------------

printf '\nsummary (%d case(s) from %s, model %s)\n' "${#cases[@]}" "$pattern" "$model"
printf 'arm A (review): cases run %d, skipped %d, failed %d (one invocation per case)\n' \
	"$a_run" "$a_skip" "$a_failed"
printf 'arm B (tsp):    cases run %d, skipped %d, failed %d (one invocation per case)\n' \
	"$b_run" "$b_skip" "$b_failed"
printf 'arm C (chain):  pairs run %d, skipped %d, already done %d, failed %d (one invocation per case and run index)\n' \
	"$c_run" "$c_skip" "$c_done" "$c_failed"
printf 'analyze: python3 bench/review-tsp-chain/analyze_chain.py %q %q\n' "$root/B" "$root/C"
