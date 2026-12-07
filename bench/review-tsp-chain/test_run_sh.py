"""Tests for run.sh: an arm names a case's directory itself, and the launcher reads that name.

The defect these hold down. `bench/cases/` directories are hashless, but a case shipped by reference runs from
the cache copy MaterializeCase builds, named `<case>-<12 hex of the source digest>` (internal/bench/source.go),
and the run writes *that* name into the arm root (`ws := filepath.Join(opts.Out, name, run, "ws")`, name =
filepath.Base(caseDir) in internal/bench/run.go). A launcher that assumed the plain name found no directory for
the hashed cases, so it re-ran 22 of 24 finished cases on every launch, counted each re-run's exit 3 as a
failure, and looked for arm C's `reviewers.jsonl` at a path nothing ever wrote: all 72 pairs came back
`nothing to pin` and the chain arm produced no data.

`tsp` is faked here and names its output the way the real bench does, so the naming rule is exercised without a
model, a network or a workspace: `<out>/<case>/<run>/result.json` for a vendored case, and
`<out>/<case>-<digest>/<run>/result.json` for one shipped by reference.
"""
import hashlib
import json
import os
import shutil
import subprocess
import tempfile
import textwrap
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
RUN = os.path.join(HERE, "run.sh")
MODEL = "fake/model"
RUNS = 3

FAKE_TSP = textwrap.dedent(
    """\
    #!/usr/bin/env bash
    # A stand-in for `tsp bench run`: it appends its invocation to FAKE_TSP_LOG and writes one result.json per
    # run under the directory name the real bench writes — the case's own name for a vendored case, and
    # <name>-<12 hex of SOURCE.json> for a case shipped by reference (which is what MaterializeCase builds).
    set -uo pipefail
    log=${FAKE_TSP_LOG:-/dev/null}
    out= cases= runs=1 runner= pin=
    while [ $# -gt 0 ]; do
    \tcase $1 in
    \t--out) out=$2; shift 2 ;;
    \t--cases) cases=$2; shift 2 ;;
    \t--runs) runs=$2; shift 2 ;;
    \t--runner) runner=$2; shift 2 ;;
    \t--pin-from) pin=$2; shift 2 ;;
    \t--agent-config | --model | --bench-dir) shift 2 ;;
    \t*) shift ;;
    \tesac
    done
    name=$(basename "${cases%/}")
    dir_name=$name
    if [ -f "$cases/SOURCE.json" ]; then
    \tdir_name="$name-$(sha256sum "$cases/SOURCE.json" | cut -c1-12)"
    fi
    printf '%s %s %s %s %s\\n' "$runner" "$name" "$dir_name" "${pin:-none}" "$out" >>"$log"
    if [ -d "$out" ] && [ -n "$(ls -A "$out" 2>/dev/null)" ]; then
    \tprintf 'bench run: results directory %q is not empty; refusing to overwrite or share an existing run\\n' "$out" >&2
    \texit 2
    fi
    if [ -n "$pin" ] && [ ! -s "$pin" ]; then
    \tprintf 'fake tsp: nothing to pin from %s\\n' "$pin" >&2
    \texit 3
    fi
    run=1
    while [ "$run" -le "$runs" ]; do
    \tmkdir -p "$out/$dir_name/$run"
    \tmessage='no answer'
    \tif [ "$runner" = review ]; then
    \t\tmessage='Looked. {\\"findings\\": [{\\"location\\": \\"a.go:1\\", \\"claim\\": \\"breaks\\"}]}'
    \tfi
    \tprintf '{"failed": false, "invalid": false, "final_message": "%s"}\\n' "$message" \\
    \t\t>"$out/$dir_name/$run/result.json"
    \trun=$((run + 1))
    done
    printf '{"cases": 1}\\n' >"$out/aggregate.json"
    printf '# fake aggregate\\n' >"$out/summary.md"
    exit 0
    """
)


def make_case(cases_root, name, by_reference):
    """One bench case: KEY.json, plus SOURCE.json when it is shipped by reference and runs from a cache copy."""
    d = os.path.join(cases_root, name)
    os.makedirs(d)
    with open(os.path.join(d, "KEY.json"), "w") as f:
        json.dump({"id": name, "request": "do the thing", "defects": []}, f)
    if by_reference:
        with open(os.path.join(d, "SOURCE.json"), "w") as f:
            json.dump({"repo": "example/repo", "commit": "0" * 40, "patch": "fix.patch"}, f)
    return d


def cache_name(case_dir):
    """The directory name the bench writes for a case: `<name>-<12 hex of the source digest>`."""
    name = os.path.basename(case_dir)
    with open(os.path.join(case_dir, "SOURCE.json"), "rb") as f:
        return name + "-" + hashlib.sha256(f.read()).hexdigest()[:12]


class Launcher(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="run-sh-")
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.bin = os.path.join(self.tmp, "bin")
        os.makedirs(self.bin)
        tsp = os.path.join(self.bin, "tsp")
        with open(tsp, "w") as f:
            f.write(FAKE_TSP)
        os.chmod(tsp, 0o700)
        self.log = os.path.join(self.tmp, "invocations.log")
        self.cases = os.path.join(self.tmp, "cases")
        os.makedirs(self.cases)
        self.plain = make_case(self.cases, "c01-clean-allocate", by_reference=False)
        self.hashed = make_case(self.cases, "r34-stringx-substr-reversed-range", by_reference=True)
        self.hashed_dir = cache_name(self.hashed)
        self.root = os.path.join(self.tmp, "results")

    # launch runs the launcher once and returns its process and the tsp invocations it made, each as
    # (runner, case, directory the bench wrote, pin-from, out).
    def launch(self, cases=None, root=None):
        root = root or self.root
        open(self.log, "w").close()
        env = dict(os.environ)
        env["PATH"] = self.bin + os.pathsep + env.get("PATH", "")
        env["FAKE_TSP_LOG"] = self.log
        pattern = ",".join(cases if cases is not None else [self.plain, self.hashed])
        proc = subprocess.run(
            ["bash", RUN, root, MODEL, pattern, "1"],
            env=env,
            capture_output=True,
            text=True,
        )
        with open(self.log) as f:
            calls = [line.split() for line in f if line.strip()]
        return proc, calls

    def arm_dir(self, arm, case_dir):
        """Where the bench wrote a case into an arm root: its own name, or the cache name for one by reference."""
        name = self.hashed_dir if case_dir is self.hashed else os.path.basename(case_dir)
        return os.path.join(self.root, arm, name)

    def c_dir(self, case_dir):
        """Where arm C keeps a case: the launcher moves each pair's output to <root>/C/<case>/<run> itself."""
        return os.path.join(self.root, "C", os.path.basename(case_dir))

    def test_a_case_shipped_by_reference_is_done_after_one_launch(self):
        # The whole defect in one test: the hashed case must be launched once, and a second launch must find
        # every case of every arm already on disk instead of re-running it.
        proc, calls = self.launch()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(len(calls), 2 * 2 + 2 * RUNS, calls)  # A and B per case, C per pair
        self.assertIn(self.hashed_dir, {c[2] for c in calls})

        proc, calls = self.launch()
        self.assertEqual(calls, [], "a relaunch re-ran a case whose directory is named <case>-<digest>")
        self.assertIn("arm A (review): cases run 2, skipped 2, failed 0", proc.stdout)
        self.assertIn("arm B (tsp):    cases run 2, skipped 2, failed 0", proc.stdout)
        self.assertIn("pairs run 0, skipped 0, already done 6, failed 0", proc.stdout)

    def test_a_deleted_run_re_enqueues_exactly_that_case(self):
        self.launch()
        shutil.rmtree(os.path.join(self.arm_dir("A", self.hashed), "2"))

        proc, calls = self.launch()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual([(c[0], c[2]) for c in calls], [("review", self.hashed_dir)], calls)
        # One case skipped in arm A, both in arm B, and every pair of arm C: the one case A re-ran is the only
        # unit this launch ran.
        self.assertEqual(proc.stdout.count("skipped (already done)"), 1 + 2 + 2 * RUNS, proc.stdout)
        self.assertIn("arm A (review): cases run 2, skipped 1, failed 0", proc.stdout)

    def test_a_pair_without_findings_is_nothing_to_pin_while_its_siblings_run(self):
        # A pair's findings are whatever arm A answered on that run; an answer holding no finding leaves no
        # reviewers.jsonl, which the protocol records as nothing to pin — and only for that pair.
        self.launch()
        with open(os.path.join(self.arm_dir("A", self.hashed), "2", "result.json"), "w") as f:
            json.dump({"failed": False, "invalid": False, "final_message": "I looked and found nothing."}, f)
        for run in (1, 2, 3):
            shutil.rmtree(os.path.join(self.c_dir(self.hashed), str(run)))

        proc, calls = self.launch()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(sorted(c[2] for c in calls), [self.hashed_dir, self.hashed_dir], calls)
        self.assertIn("nothing to pin", proc.stdout)
        self.assertIn(f"arm C: {os.path.basename(self.hashed)} run 2: nothing to pin", proc.stdout)
        self.assertIn("pairs run 2, skipped 1, already done 3, failed 0", proc.stdout)
        self.assertFalse(os.path.exists(os.path.join(self.c_dir(self.hashed), "2")))

    def test_two_directories_for_one_case_stop_the_study_naming_both(self):
        # Pinning from the wrong directory must never be silent: a case that resolves to two directories is an
        # error about which directory holds it, not a choice between them.
        exact = os.path.join(self.root, "A", self.hashed_dir)
        os.makedirs(exact)
        os.makedirs(os.path.join(self.root, "A", os.path.basename(self.hashed)))

        proc, calls = self.launch()
        self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(calls, [], "the study ran a unit before deciding which directory holds the case")
        self.assertIn(self.hashed_dir, proc.stderr)
        self.assertIn(os.path.join(self.root, "A", os.path.basename(self.hashed)), proc.stderr)
        self.assertIn(exact, proc.stderr)
        self.assertIn("refusing to guess", proc.stderr)

    def test_run_ab_removes_temp_dir_after_moving_results(self):
        tmpdir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, tmpdir, ignore_errors=True)
        env = os.environ.copy()
        env["TMPDIR"] = tmpdir
        env["PATH"] = f"{self.bin}:{env['PATH']}"
        env["FAKE_TSP_LOG"] = self.log
        proc = subprocess.run(
            ["bash", RUN, self.root, MODEL, os.path.join(self.cases, "*")],
            env=env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertTrue(os.path.exists(os.path.join(self.arm_dir("A", self.hashed), "1", "result.json")))
        self.assertEqual(os.listdir(tmpdir), [], f"leaked temp directories: {os.listdir(tmpdir)}")


if __name__ == "__main__":
    unittest.main()
