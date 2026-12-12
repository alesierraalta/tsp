#!/usr/bin/env bash
#
# Upgrade smoke check: a real 0.9.15 install upgraded in place to a candidate build (S3, #668).
#
#   scripts/verify-upgrade.sh <old-tsp> <candidate-tsp>
#   scripts/verify-upgrade.sh --old <old-tsp> --new <candidate-tsp>
#   make verify-upgrade OLD=<old-tsp> NEW=<candidate-tsp>
#
# <old-tsp> is a binary built from v0.9.15; <candidate-tsp> is the build under test. In the release
# cycle the candidate is the 1.0.0 binary, so this script is run again once that binary exists. The
# two builds must report different versions: two copies of one build would upgrade nothing.
#
# Everything happens inside one disposable mktemp sandbox: HOME, XDG config/data/state/cache, TMPDIR,
# the working directory and every tsp state path point there, and each tsp/git call runs under
# `env -i` with only those values, so no user file is read or written and nothing inherited (TSP_HOME,
# CLAUDE_CONFIG_DIR, a real ~/.pi, ...) reaches the run. It never uses the network and never passes a
# version, a forced write or any other bypass: the two builds are used exactly as they are.
#
# What it exercises:
#   1. the old binary is installed at <sandbox>/install/tsp and syncs the claude and pi hosts into an
#      empty HOME whose Claude settings already hold user-owned keys; headless-loop is enabled;
#   2. the same installed path is replaced by the candidate binary (the upgrade), and the candidate's
#      sync runs over that install, followed by `doctor --json`;
#   3. the old state.json (hosts, feature toggles), the user's settings and one Stop gate, and the Pi
#      extension and skills survive, and the candidate's doctor still calls the install healthy;
#   4. `check --json` on a disposable git fixture yields the same documented decision and exit from
#      both builds, read through jq and never through prose;
#   5. a negative control removes the Stop hook from a copy of the install and requires the same
#      assertions and the doctor to report the breakage, so a passing run cannot be vacuous.
#
# Only documented machine-readable fields are asserted: `doctor --json`, `check --json` and
# state.json. Human-readable output is never matched.
#
# Exit codes: 0 every check passed, 1 a check failed, 2 usage or setup error.
set -euo pipefail

usage() {
    cat <<'TEXT'
usage: scripts/verify-upgrade.sh <old-tsp> <candidate-tsp>
       scripts/verify-upgrade.sh --old <old-tsp> --new <candidate-tsp>
       make verify-upgrade OLD=<old-tsp> NEW=<candidate-tsp>

<old-tsp> is a binary built from v0.9.15; <candidate-tsp> is the build under test
(the 1.0.0 binary once it exists). Both must be executable, different files,
and report different versions.

Runs the old sync in a throwaway HOME, replaces the installed binary in place
with the candidate, then runs the candidate's sync and doctor. Asserts the old
state, the user's settings and Stop gate, and the Pi extension and skills
survive; compares `check --json` on a disposable git fixture across both builds;
and ends with a negative control that must fail. No network, no user files, no
version or force bypass. See the header of this file for the full contract.

Exit codes: 0 all checks passed, 1 a check failed, 2 usage or setup error.
TEXT
}

die() {
    printf 'verify-upgrade: %s\n' "$*" >&2
    exit 2
}

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

old_bin=""
new_bin=""
while [[ $# -gt 0 ]]; do
    case $1 in
        -h|--help) usage; exit 0 ;;
        --old) [[ $# -ge 2 ]] || die "--old needs a path"; old_bin=$2; shift 2 ;;
        --new) [[ $# -ge 2 ]] || die "--new needs a path"; new_bin=$2; shift 2 ;;
        -*) die "unknown flag: $1" ;;
        *)
            if [[ -z $old_bin ]]; then old_bin=$1
            elif [[ -z $new_bin ]]; then new_bin=$1
            else die "unexpected argument: $1"
            fi
            shift
            ;;
    esac
done
[[ -n $old_bin && -n $new_bin ]] || { usage >&2; exit 2; }
[[ -x $old_bin ]] || die "not an executable file: $old_bin"
[[ -x $new_bin ]] || die "not an executable file: $new_bin"
old_bin=$(readlink -f -- "$old_bin")
new_bin=$(readlink -f -- "$new_bin")
[[ $old_bin != "$new_bin" ]] || die "the old and the candidate binary are the same file: this would not upgrade anything"

sandbox=$(mktemp -d "${TMPDIR:-/tmp}/tsp-upgrade.XXXXXX")
# Only the directory this run created is ever removed, and only while it still looks like one.
cleanup() {
    if [[ -n ${sandbox:-} && -d $sandbox && $sandbox == */tsp-upgrade.* ]]; then
        rm -rf -- "$sandbox"
    fi
}
trap cleanup EXIT

home_dir="$sandbox/home"
work_dir="$sandbox/work"
install_dir="$sandbox/install"
mkdir -p "$home_dir/.claude" "$work_dir" "$install_dir" "$sandbox/tmp" "$sandbox/config" \
    "$sandbox/cache" "$sandbox/data" "$sandbox/state"
[[ $home_dir == "$sandbox"/* && $home_dir != "${HOME:-}" ]] ||
    die "the sandbox HOME is not isolated: $home_dir"

command -v jq >/dev/null || die "jq is required to read the machine-readable output"
git_dir=$(cd "$(dirname "$(command -v git)")" && pwd -P) || die "git is required"
iso_path="$git_dir:/usr/bin:/bin"
state_file="$sandbox/config/tsp/state.json"
install="$install_dir/tsp"
cp -- "$old_bin" "$install"
chmod +x "$install"

# sandbox_run is the only way anything under the sandbox is executed: no inherited environment.
sandbox_run() {
    env -i \
        HOME="$home_dir" \
        PATH="$iso_path" \
        TMPDIR="$sandbox/tmp" \
        XDG_CONFIG_HOME="$sandbox/config" \
        XDG_CACHE_HOME="$sandbox/cache" \
        XDG_DATA_HOME="$sandbox/data" \
        XDG_STATE_HOME="$sandbox/state" \
        TZ=UTC LANG=C LC_ALL=C \
        "$@"
}

# binary_version reads the first field of `tsp version` (the version; the revision beside it may
# change without an upgrade). Nothing is pinned to a literal: the two builds are compared to each
# other, so the same check holds for the 0.9.15 -> 1.0.0 release and for any later pair.
binary_version() {
    local out
    out=$(sandbox_run "$1" version 2>/dev/null) || return 1
    out=${out%%$'\n'*}
    printf '%s' "${out%%[[:space:]]*}"
}

old_version=$(binary_version "$old_bin") || die "cannot read the old binary's version: $old_bin"
new_version=$(binary_version "$new_bin") || die "cannot read the candidate's version: $new_bin"
[[ -n $old_version && -n $new_version ]] || die "a binary reports an empty version"
[[ $old_version != "$new_version" ]] ||
    die "both binaries report version $old_version: two copies of one build are not an upgrade"

# ok runs one assertion function; its own non-zero exit fails the run with what it checked.
ok() {
    local what=$1
    shift
    "$@" || fail "$what"
    printf 'ok: %s\n' "$what"
}

# runs succeeds only when the command exits 0; its combined output is printed on failure.
runs() {
    local what=$1
    shift
    local out
    if ! out=$("$@" 2>&1); then
        printf 'FAIL: %s\n%s\n' "$what" "$out" >&2
        exit 1
    fi
    printf 'ok: %s\n' "$what"
}

# capture writes a command's stdout to a file and its exit code to capture_exit, so a non-zero
# exit can be a contract answer (check) instead of a crash. stderr is kept beside the file.
capture_exit=0
capture() {
    local file=$1
    shift
    capture_exit=0
    "$@" >"$file" 2>"$file.err" || capture_exit=$?
}

# runs_into is capture for a command that must succeed, keeping stdout pure for jq.
runs_into() {
    local file=$1 what=$2
    shift 2
    capture "$file" "$@"
    if [[ $capture_exit -ne 0 ]]; then
        printf 'FAIL: %s (exit %d)\n' "$what" "$capture_exit" >&2
        cat "$file.err" >&2
        exit 1
    fi
    printf 'ok: %s\n' "$what"
}

settings_ok() { # <home> <installed binary>
    local file=$1/.claude/settings.json
    [[ -s $file ]] || return 1
    jq -e --arg install "$2" '
        .model == "opus"
        and .env.USER_SETTING == "kept"
        and (.permissions.allow == ["Bash(ls:*)"])
        and (.hooks.PreToolUse | length == 1)
        and (.hooks.PreToolUse[0].matcher == "Bash")
        and ([.hooks.PreToolUse[].hooks[].command] == ["echo user-owned-hook"])
        and (.hooks.Stop | length == 1)
        and (.hooks.Stop[0].hooks | length == 1)
        and (.hooks.Stop[0].hooks[0].type == "command")
        and (.hooks.Stop[0].hooks[0].command == ("\"" + $install + "\" gate"))
    ' "$file" >/dev/null
}

state_ok() { # <state.json>
    [[ -s $1 ]] || return 1
    jq -e '
        (.schemaVersion | type == "number")
        and (.hosts.claude.configDir | type == "string")
        and (.hosts.pi.configDir | type == "string")
        and (.features["headless-loop"].enabled == true)
    ' "$1" >/dev/null
}

state_version_ok() { # <state.json> <version the syncing build reports>
    [[ -s $1 ]] || return 1
    jq -e --arg version "$2" '.installedVersion == $version' "$1" >/dev/null
}

pi_ok() { # <home>
    local -a extensions
    [[ -d $1/.pi/agent/skills ]] || return 1
    mapfile -t extensions < <(find "$1/.pi/agent/extensions" -mindepth 2 -maxdepth 2 -name index.ts 2>/dev/null)
    [[ ${#extensions[@]} -gt 0 && -s ${extensions[0]} ]] || return 1
    grep -q 'export default' "${extensions[0]}" || return 1
    [[ $(find "$1/.pi/agent/skills" -mindepth 2 -maxdepth 2 -name SKILL.md | wc -l) -gt 0 ]]
}

doctor_ok() { # <doctor.json> <claude config dir>
    [[ -s $1 ]] || return 1
    jq -e --arg cfg "$2" '
        .healthy == true
        and .hook_wired == true
        and .hook_probed == true
        and .config_dir == $cfg
        and (.problems | length == 0)
        and (.skills | length > 0)
        and ([.skills[] | select(.installed != true or .matches != true)] | length == 0)
        and (([.hosts[] | select(.name == "pi")] | length) == 1)
        and ((.hosts[] | select(.name == "pi"))
             | .extension_state == "up-to-date"
               and .skills_drifted == 0
               and .skills_present > 0)
    ' "$1" >/dev/null
}

check_json_ok() { # <check.json> <process exit>
    [[ -s $1 ]] || return 1
    jq -e --argjson code "$2" '
        (.decision | IN("none", "ask", "required"))
        and (.reason | type == "string")
        and (.exit == $code)
    ' "$1" >/dev/null
}

# 1. A user-owned settings.json, then the old binary installs into the isolated HOME.
cat > "$home_dir/.claude/settings.json" <<'JSON'
{
  "model": "opus",
  "permissions": {"allow": ["Bash(ls:*)"]},
  "env": {"USER_SETTING": "kept"},
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "echo user-owned-hook"}]}
    ]
  }
}
JSON
cd "$work_dir"
printf 'old: %s\n' "$(sandbox_run "$install" version)"
runs "0.9.15 sync installs claude and pi" \
    sandbox_run "$install" sync --config-dir "$home_dir/.claude" --hosts claude,pi
ok "0.9.15 wrote its state" test -s "$state_file"
ok "0.9.15 state records version $old_version" state_version_ok "$state_file" "$old_version"
ok "0.9.15 preserved the user's settings and wired one Stop gate" \
    settings_ok "$home_dir" "$install"
ok "0.9.15 installed the Pi extension and skills" pi_ok "$home_dir"
runs "0.9.15 enables the headless-loop toggle" sandbox_run "$install" feature enable headless-loop
runs_into "$sandbox/doctor-old.json" "0.9.15 doctor is healthy" \
    sandbox_run "$install" doctor --json --config-dir "$home_dir/.claude"
ok "0.9.15 doctor reports a healthy install (healthy=$(jq -r .healthy "$sandbox/doctor-old.json"))" \
    doctor_ok "$sandbox/doctor-old.json" "$home_dir/.claude"

# 2. The upgrade is the installed path being replaced, exactly as a package upgrade does it.
cp -- "$new_bin" "$install.tmp"
mv -- "$install.tmp" "$install"
printf 'new: %s\n' "$(sandbox_run "$install" version)"
runs "candidate sync upgrades the same install" \
    sandbox_run "$install" sync --config-dir "$home_dir/.claude" --hosts claude,pi
ok "state survives the upgrade" state_ok "$state_file"
ok "candidate state records version $new_version" state_version_ok "$state_file" "$new_version"
ok "settings and the single Stop gate survive the upgrade" settings_ok "$home_dir" "$install"
ok "Pi extension and skills survive the upgrade" pi_ok "$home_dir"
runs_into "$sandbox/doctor-new.json" "candidate doctor is healthy" \
    sandbox_run "$install" doctor --json --config-dir "$home_dir/.claude"
ok "candidate doctor reports a healthy upgraded install (healthy=$(jq -r .healthy "$sandbox/doctor-new.json"))" \
    doctor_ok "$sandbox/doctor-new.json" "$home_dir/.claude"

# 3. The documented JSON contract on a disposable fixture: one changed Go file, judged by both builds.
fixture="$work_dir/fixture"
mkdir -p "$fixture"
printf 'package fixture\n\nfunc Add(a, b int) int { return a + b }\n' > "$fixture/add.go"
sandbox_run git -C "$fixture" init -q
sandbox_run git -C "$fixture" -c user.email=smoke@example.invalid -c user.name=smoke \
    add add.go
sandbox_run git -C "$fixture" -c user.email=smoke@example.invalid -c user.name=smoke \
    commit -qm "fixture base"
printf 'package fixture\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Sub(a, b int) int { return a - b }\n' \
    > "$fixture/add.go"
capture "$sandbox/check-old.json" sandbox_run "$old_bin" check --json --cwd "$fixture"
old_check_exit=$capture_exit
capture "$sandbox/check-new.json" sandbox_run "$install" check --json --cwd "$fixture"
new_check_exit=$capture_exit
old_check=$(jq -c '{decision, exit}' "$sandbox/check-old.json")
new_check=$(jq -c '{decision, exit}' "$sandbox/check-new.json")
ok "check --json contract holds for 0.9.15 ($old_check)" check_json_ok "$sandbox/check-old.json" "$old_check_exit"
ok "check --json contract holds for the candidate ($new_check)" check_json_ok "$sandbox/check-new.json" "$new_check_exit"
[[ $old_check == "$new_check" ]] ||
    fail "the candidate's check decision or exit differs from 0.9.15's ($old_check != $new_check)"
jq -e '.decision != "none"' "$sandbox/check-new.json" >/dev/null ||
    fail "the fixture was not judged: the plain copy still answered none"
printf 'ok: check --json answers the same decision and exit from both builds (%s)\n' "$new_check"

# 4. Negative control: break a copy of the install and require the checks to fail on it.
negative="$sandbox/negative-home"
cp -a "$home_dir" "$negative"
jq 'del(.hooks.Stop)' "$home_dir/.claude/settings.json" > "$negative/.claude/settings.json"
if settings_ok "$negative" "$install"; then
    fail "negative control: the settings check passed on an install with no Stop hook"
fi
capture "$sandbox/doctor-negative.json" \
    sandbox_run "$install" doctor --json --config-dir "$negative/.claude"
negative_exit=$capture_exit
jq -e '.hook_wired == false' "$sandbox/doctor-negative.json" >/dev/null ||
    fail "negative control: the candidate doctor did not see the removed Stop hook"
[[ $negative_exit -ne 0 ]] || fail "negative control: the candidate doctor exited 0 on a broken install"
if doctor_ok "$sandbox/doctor-negative.json" "$negative/.claude"; then
    fail "negative control: the doctor check passed on an install it had just called unhealthy"
fi
printf 'ok: negative control: a removed Stop hook fails the same checks\n'

printf 'verify-upgrade: %s -> %s: all checks passed\n' "$old_bin" "$new_bin"
