#!/usr/bin/env python3
"""Analyze a review vs TSP vs chain reading (docs/testing/review-tsp-chain-protocol.md).

Usage: analyze_chain.py <arm B results dir: TSP alone> <arm C results dir: chain>

Reads <dir>/<case>/<run>/result.json for both arms, pairs them by case and run index, runs the protocol's
contamination gate before any number is computed, and prints the pinning measures with 95% bootstrap
intervals over cases and the verdict the decision rule gives. Standard library only.

Arm B pins through `caught`: the defects a test it wrote distinguishes. Arm C pins through
`pin_chain.defects`: the case defects its pinned findings pinned. Both count defects on the same case, which
is what makes them comparable; `caught` and `pin_chain` are never summed together.
"""
import glob
import gzip
import json
import os
import random
import re
import sys

RESAMPLES = 10_000
SEED = 510
# The protocol's floor: a point estimate under this is not a win even when its interval excludes zero.
THRESHOLD = 0.10
# The protocol's contamination limit: more than this share of pairs invalidates the reading.
CONTAMINATION_LIMIT = 0.10

USAGE = "usage: analyze_chain.py <arm B results dir: TSP alone> <arm C results dir: chain>"

# The bench may suffix an arm's output directory with the case's key hash, while the chain arm's root is named
# from the case directory itself. Both name the same case, so the key is the case without that suffix: pairing
# on the spelling would report every pair as unpaired, which is what happened before this line existed.
CASE_HASH = re.compile(r"-[0-9a-f]{12}$")


def case_key(name):
    return CASE_HASH.sub("", name)

# Operator config roots: a study workspace inside one of these has loaded something the arm was not given.
# Operator config roots: a study workspace inside one of these, or a transcript naming one of them, has
# loaded something the arm was not given. The criterion is the PATH, never a bare file or skill name: a fixture
# repository has its own CLAUDE.md and may well mention engram or rtk, and flagging that would refuse a clean
# reading for the repository's own contents - which is exactly what happened the first time this ran.
OPERATOR_ROOTS = ("~/.claude", "~/.pi", "~/.codex", "~/.agents")

# A case's row carries everything a resample needs: the two pin counts, the defects it holds, and both costs.
B_PIN, C_PIN, TOTAL, B_COST, C_COST = range(5)


def runs(root):
    """Every run of an arm, keyed by (case, run index). A run that cannot be read is reported, not guessed."""
    out = {}
    for path in glob.glob(os.path.join(root, "*", "*", "result.json")):
        case_dir, run_dir = os.path.split(os.path.dirname(path))
        try:
            with open(path) as f:
                r = json.load(f)
        except (OSError, ValueError) as e:
            print(f"unreadable {path}: {e}", file=sys.stderr)
            continue
        r["_dir"] = os.path.dirname(path)
        out[(case_key(os.path.basename(case_dir)), int(run_dir))] = r
    return out


def chain_defects(r):
    """The case defects arm C pinned, from the Pinning section the run wrote. Absent means it pinned nothing."""
    pins = r.get("pin_chain") or {}
    return len(pins.get("defects") or [])


def chain_disposition(r, name):
    return int((r.get("pin_chain") or {}).get(name) or 0)


def contamination(run_dir, r):
    """Why this run is contaminated, or the empty string. The gate is a check, never a guess."""
    ws = r.get("workspace") or ""
    for root in OPERATOR_ROOTS:
        base = os.path.expanduser(root)
        if ws == base or ws.startswith(base + os.sep):
            return "workspace inside " + root
    for path in glob.glob(os.path.join(run_dir, "transcript-*.jsonl.gz")):
        try:
            with gzip.open(path, "rt", errors="replace") as f:
                text = f.read()
        except OSError:
            continue
        for root in OPERATOR_ROOTS:
            # The trailing separator matters: `~/.pi` is a prefix of `~/.pi-lens`, which is a different
            # directory and not the agent config. A root matches as a directory, never as a string prefix.
            base = os.path.expanduser(root) + os.sep
            for line in text.splitlines():
                if base not in line:
                    continue
                # An inherited environment names those roots too (`PATH=...:~/.pi/agent/bin:...`), and that is
                # not the operator's instructions reaching the run. Only a line about the config itself counts.
                if "PATH=" in line or '"PATH":' in line:
                    continue
                return "transcript names " + root
    return ""


def bootstrap(cases, stat):
    """Percentile 95% interval over cases, resampling whole cases with all their runs."""
    rng = random.Random(SEED)
    values = []
    for _ in range(RESAMPLES):
        sample = [cases[rng.randrange(len(cases))] for _ in cases]
        v = stat(sample)
        if v is not None:
            values.append(v)
    if not values:
        return None
    values.sort()
    return values[int(0.025 * len(values))], values[int(0.975 * len(values)) - 1]


def excludes_zero(ci):
    return ci is not None and (ci[0] > 0 or ci[1] < 0)


def rate(index):
    def stat(sample):
        total = sum(c[TOTAL] for c in sample)
        return None if total == 0 else sum(c[index] for c in sample) / total
    return stat


def cost_per_pin(cost_index, pin_index):
    def stat(sample):
        pins = sum(c[pin_index] for c in sample)
        return None if pins == 0 else sum(c[cost_index] for c in sample) / pins
    return stat


def both(stat_a, stat_b):
    """The difference of two statistics, or None when either is undefined on this resample."""
    def stat(sample):
        x, y = stat_a(sample), stat_b(sample)
        return None if x is None or y is None else x - y
    return stat


def fmt(x):
    return "n/a" if x is None else f"{x:.3f}"


def fmt_ci(ci):
    return "n/a" if ci is None else f"[{ci[0]:.3f}, {ci[1]:.3f}]"


def main(b_root, c_root):
    b_runs, c_runs = runs(b_root), runs(c_root)
    keys = sorted(set(b_runs) | set(c_runs))

    unpaired = sum(1 for k in keys if (k in b_runs) != (k in c_runs))
    pairs = [k for k in keys if k in b_runs and k in c_runs]

    contaminated, clean = 0, []
    for k in pairs:
        why = contamination(b_runs[k]["_dir"], b_runs[k]) or contamination(c_runs[k]["_dir"], c_runs[k])
        if why:
            contaminated += 1
            print(f"contaminated {k[0]} run {k[1]}: {why}", file=sys.stderr)
        else:
            clean.append(k)

    print(f"pairs read {len(pairs)}, considered {len(clean)}")
    print(f"unpaired {unpaired}")
    print(f"contamination: {contaminated} excluded")
    if pairs and contaminated / len(pairs) > CONTAMINATION_LIMIT:
        print(f"refused: {contaminated} of {len(pairs)} pairs contaminated; over "
              f"{CONTAMINATION_LIMIT:.0%} invalidates the reading, so it is rerun and no number is reported")
        return 2

    excluded, valid = 0, []
    for k in clean:
        b, c = b_runs[k], c_runs[k]
        if b.get("failed") or b.get("invalid") or c.get("failed") or c.get("invalid"):
            excluded += 1
            continue
        valid.append(k)
    print(f"excluded {excluded} failed")

    nothing_to_pin = sum(1 for k in valid if not c_runs[k].get("pin_chain"))
    print(f"nothing to pin {nothing_to_pin}")

    by_case = {}
    for k in valid:
        b, c = b_runs[k], c_runs[k]
        row = by_case.setdefault(k[0], [0, 0, 0, 0.0, 0.0])
        row[B_PIN] += int(b.get("caught") or 0)
        row[C_PIN] += chain_defects(c)
        row[TOTAL] += int(b.get("total") or 0)
        row[B_COST] += float(b.get("cost_usd") or 0.0)
        row[C_COST] += float(c.get("cost_usd") or 0.0)
    if not by_case:
        print("no valid pair: nothing to report")
        return 1
    cases = [tuple(v) for v in by_case.values()]

    rate_b, rate_c = rate(B_PIN), rate(C_PIN)
    b_rate, c_rate = rate_b(cases), rate_c(cases)
    diff = None if b_rate is None or c_rate is None else c_rate - b_rate
    diff_ci = bootstrap(cases, both(rate_c, rate_b))
    print(f"cases: {len(cases)}, defects in valid runs: {sum(c[TOTAL] for c in cases)}")
    print(f"pinned  B (TSP)   {fmt(b_rate)} {fmt_ci(bootstrap(cases, rate_b))}")
    print(f"pinned  C (chain) {fmt(c_rate)} {fmt_ci(bootstrap(cases, rate_c))}")
    print(f"C - B             {fmt(diff)} {fmt_ci(diff_ci)}")

    dispositions = {name: sum(chain_disposition(c_runs[k], name) for k in valid)
                    for name in ("pinned", "refuted", "blocked", "open")}
    print("dispositions: " + ", ".join(f"{n} {v}" for n, v in dispositions.items()))

    k_b, k_c = cost_per_pin(B_COST, B_PIN)(cases), cost_per_pin(C_COST, C_PIN)(cases)
    if k_b is None or k_c is None:
        print("cost per pinned defect US$: no pinned defect")
        k_diff, k_ci = None, None
    else:
        k_diff = k_c - k_b
        k_ci = bootstrap(cases, both(cost_per_pin(C_COST, C_PIN), cost_per_pin(B_COST, B_PIN)))
        print(f"cost per pinned defect US$: B {fmt(k_b)}, C {fmt(k_c)} (C - B {fmt(k_diff)} {fmt_ci(k_ci)})")

    rule1 = diff is not None and diff >= THRESHOLD and excludes_zero(diff_ci)
    rule1_neg = diff is not None and diff <= -THRESHOLD and excludes_zero(diff_ci)
    rule2 = k_diff is not None and k_diff < 0 and excludes_zero(k_ci)
    print(f"rule 1 (chain pins more): {'holds' if rule1 else 'does not hold'}")
    print(f"rule 2 (chain cheaper per guard): {'holds' if rule2 else 'does not hold'}")

    if rule1:
        verdict = "chain pins more"
    elif rule1_neg:
        verdict = "TSP alone pins more"
    elif rule2:
        verdict = "equivalent pinning, chain cheaper per guard"
    else:
        verdict = "equivalent"
    print(f"verdict: {verdict}")
    return 0


if __name__ == "__main__":
    if len(sys.argv) != 3:
        print(USAGE, file=sys.stderr)
        raise SystemExit(2)
    raise SystemExit(main(sys.argv[1], sys.argv[2]))
