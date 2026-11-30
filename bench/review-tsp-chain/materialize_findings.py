#!/usr/bin/env python3
"""Materialize a review arm's findings as `reviewers.jsonl`, the file the chain arm consumes.

Usage: materialize_findings.py <arm A results root>

`--runner review` does not write `reviewers.jsonl`: it keeps the reviewer's answer in `result.json` as
`final_message`. The chain arm is handed a findings file per (case, run), so this writes one from each run's
answer, next to that run's own artifacts.

A run whose answer holds no finding gets no file: the chain then records the pair as nothing to pin, which is
what happened, instead of being handed an empty list and spending a run to say so. Standard library only.
"""
import glob
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))


def findings_object(text):
    """The last `{"findings": ...}` object in a text, which is how a model's prose and its answer arrive."""
    decoder = json.JSONDecoder()
    start = text.rfind('{"findings"')
    while start >= 0:
        try:
            obj, _ = decoder.raw_decode(text[start:])
        except ValueError:
            start = text.rfind('{"findings"', 0, start)
            continue
        return obj
    return None


def drop(path):
    """Remove a stale findings file, if one is there. A file that cannot be removed is reported, never ignored."""
    try:
        os.remove(path)
    except FileNotFoundError:
        return
    except OSError as e:
        print(f"could not remove stale {path}: {e}", file=sys.stderr)


def materialize(root, out=sys.stdout):
    written = skipped = missing = 0
    for path in sorted(glob.glob(os.path.join(root, "*", "*", "result.json"))):
        run_dir = os.path.dirname(path)
        target = os.path.join(run_dir, "reviewers.jsonl")
        try:
            with open(path) as f:
                result = json.load(f)
        except (OSError, ValueError) as e:
            print(f"unreadable {path}: {e}", file=sys.stderr)
            missing += 1
            continue
        answer = findings_object(result.get("final_message") or "")
        if answer is None:
            missing += 1
            drop(target)
            continue
        findings = answer.get("findings") or []
        if not findings:
            skipped += 1
            drop(target)
            continue
        try:
            with open(target, "w") as f:
                f.write(json.dumps({"findings": findings}, sort_keys=True) + "\n")
        except OSError as e:
            print(f"could not write {target}: {e}", file=sys.stderr)
            missing += 1
            continue
        written += 1
    print(f"materialize: {written} reviews with findings, {skipped} with none, {missing} with no readable answer",
          file=out)
    return written, skipped, missing


if __name__ == "__main__":
    if len(sys.argv) != 2:
        print("usage: materialize_findings.py <arm A results root>", file=sys.stderr)
        raise SystemExit(2)
    written, skipped, missing = materialize(sys.argv[1])
    if written == 0 and missing > 0:
        print("no review produced a readable answer: the chain arm has nothing to consume", file=sys.stderr)
        raise SystemExit(1)
