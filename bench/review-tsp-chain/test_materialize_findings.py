"""Tests for materialize_findings.py: the chain arm is handed what the review actually answered."""
import contextlib
import io
import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import materialize_findings  # noqa: E402


def run(root, case="c00", n=1, final_message=None, findings=None, stale=False):
    d = os.path.join(root, case, str(n))
    os.makedirs(d, exist_ok=True)
    if findings is not None:
        final_message = json.dumps({"findings": findings})
    with open(os.path.join(d, "result.json"), "w") as f:
        json.dump({"final_message": final_message}, f)
    if stale:
        with open(os.path.join(d, "reviewers.jsonl"), "w") as f:
            f.write('{"findings":[{"location":"old"}]}\n')
    return d


def materialize(root):
    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        written, skipped, missing = materialize_findings.materialize(root)
    return written, skipped, missing, out.getvalue()


class Materialize(unittest.TestCase):
    def test_an_answer_with_findings_becomes_the_file_the_chain_reads(self):
        root = tempfile.mkdtemp()
        d = run(root, findings=[{"location": "a.go:3", "claim": "breaks"}])
        self.assertEqual(materialize(root)[:3], (1, 0, 0))
        with open(os.path.join(d, "reviewers.jsonl")) as f:
            self.assertEqual(json.load(f)["findings"][0]["location"], "a.go:3")

    def test_an_answer_with_no_finding_writes_nothing_and_clears_a_stale_file(self):
        # A pair the review found nothing in must read as nothing to pin, not as an empty list handed over.
        root = tempfile.mkdtemp()
        d = run(root, findings=[], stale=True)
        self.assertEqual(materialize(root)[:3], (0, 1, 0))
        self.assertFalse(os.path.exists(os.path.join(d, "reviewers.jsonl")))

    def test_prose_around_the_answer_does_not_confuse_it(self):
        root = tempfile.mkdtemp()
        run(root, final_message='I looked hard.\n{"findings": [{"location": "b.go:9", "claim": "x"}]}\nDone.')
        self.assertEqual(materialize(root)[:3], (1, 0, 0))

    def test_a_run_with_no_answer_is_counted_not_guessed(self):
        root = tempfile.mkdtemp()
        run(root, final_message=None)
        self.assertEqual(materialize(root)[:3], (0, 0, 1))

    def test_several_runs_of_one_case_each_get_their_own_file(self):
        root = tempfile.mkdtemp()
        run(root, n=1, findings=[{"location": "a", "claim": "one"}])
        run(root, n=2, findings=[{"location": "b", "claim": "two"}])
        self.assertEqual(materialize(root)[:3], (2, 0, 0))
        for n, want in ((1, "a"), (2, "b")):
            with open(os.path.join(root, "c00", str(n), "reviewers.jsonl")) as f:
                self.assertEqual(json.load(f)["findings"][0]["location"], want)


if __name__ == "__main__":
    unittest.main()
