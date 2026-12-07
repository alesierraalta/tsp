"""Tests for analyze_chain.py: the decision rule of docs/testing/review-tsp-chain-protocol.md on synthetic
readings."""
import contextlib
import gzip
import io
import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import analyze_chain  # noqa: E402

MODEL = "openai-codex/gpt-6-luna"
HOME = os.path.expanduser("~")


def write_run(root, case, run, caught=0, defects=None, total=1, cost=0.01, workspace=None,
              failed=False, invalid=False, transcript=None, pin_chain=True):
    """One run of one arm. `defects` is the chain arm's pin_chain.defects; None means the run got no findings."""
    d = os.path.join(root, case, str(run))
    os.makedirs(d, exist_ok=True)
    r = {"total": total, "caught": caught, "detected": 0, "unmatched_findings": 0,
         "cost_usd": cost, "seconds": 1, "failed": failed, "invalid": invalid,
         "workspace": workspace if workspace is not None else os.path.join(tempfile.gettempdir(), "study", case)}
    if pin_chain:
        r["pin_chain"] = {"pinned": len(defects or []), "refuted": 0, "blocked": 0, "open": 0,
                          "defects": defects or []}
    with open(os.path.join(d, "result.json"), "w") as f:
        json.dump(r, f)
    if transcript is not None:
        with gzip.open(os.path.join(d, "transcript-1.jsonl.gz"), "wt") as f:
            f.write(json.dumps({"type": "system", "model": MODEL}) + "\n")
            if isinstance(transcript, dict):
                f.write(json.dumps(transcript) + "\n")
            else:
                f.write(json.dumps({"type": "assistant", "text": transcript}) + "\n")
    return d


def reading(pattern, **kw):
    """pattern: list of (b_caught, c_defects) per case, one run each."""
    b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
    for i, (x, y) in enumerate(pattern):
        case = f"c{i:02d}"
        write_run(b, case, 1, caught=x, pin_chain=False, **kw)
        write_run(c, case, 1, defects=["d"] * y, **kw)
    return b, c


def verdict(b, c):
    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        code = analyze_chain.main(b, c)
    lines = out.getvalue().splitlines()
    # A refused reading prints no verdict on purpose, so this stays empty rather than raising.
    return code, next((line for line in lines if line.startswith("verdict:")), ""), out.getvalue()


class DecisionRule(unittest.TestCase):
    def test_a_chain_that_pins_what_tsp_alone_misses_is_better_at_pinning(self):
        code, v, text = verdict(*reading([(0, 1)] * 20))
        self.assertEqual(code, 0)
        self.assertIn("chain pins more", v)
        self.assertIn("pinned  B (TSP)", text)

    def test_the_registered_rule_is_a_falsification_test(self):
        # The protocol says so in its own words: a chain that pins no more than TSP alone is cost without
        # guard, and the verdict has to say it rather than round it into "complementary".
        code, v, _ = verdict(*reading([(1, 1)] * 20))
        self.assertEqual(code, 0)
        self.assertIn("equivalent", v)

    def test_a_chain_that_pins_less_than_tsp_alone_is_not_called_equivalent_by_luck(self):
        code, v, _ = verdict(*reading([(1, 0)] * 20))
        self.assertEqual(code, 0)
        self.assertIn("TSP alone pins more", v)

    def test_a_small_pinning_gain_below_the_registered_threshold_does_not_win(self):
        # 1 extra pin in 20 cases is 0.05, under the protocol's 0.10 floor, so it cannot be called a win even
        # if the interval happens to exclude zero.
        pattern = [(0, 1)] + [(0, 0)] * 19
        _, v, _ = verdict(*reading(pattern))
        self.assertNotIn("chain pins more", v)


class Cost(unittest.TestCase):
    def test_a_chain_that_pins_the_same_for_less_is_reported_cheaper_per_guard(self):
        b = tempfile.mkdtemp()
        c = tempfile.mkdtemp()
        for i in range(20):
            case = f"c{i:02d}"
            write_run(b, case, 1, caught=1, cost=0.50, pin_chain=False)
            write_run(c, case, 1, defects=["d"], cost=0.05)
        code, v, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("cheaper per guard", v)
        self.assertIn("cost per pinned defect", text)

    def test_cost_per_pinned_defect_is_not_a_division_by_zero(self):
        b = tempfile.mkdtemp()
        c = tempfile.mkdtemp()
        write_run(b, "c00", 1, caught=0, pin_chain=False)
        write_run(c, "c00", 1, defects=[])
        code, v, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("no pinned defect", text)


class Pairing(unittest.TestCase):
    def test_a_failed_run_is_dropped_from_both_arms_so_the_pairing_holds(self):
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        write_run(b, "c00", 1, caught=1, pin_chain=False)
        write_run(c, "c00", 1, defects=["d"])
        write_run(b, "c01", 1, caught=1, pin_chain=False)
        write_run(c, "c01", 1, defects=["d"], failed=True)
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("excluded 1 failed", text)
        self.assertIn("cases: 1", text)

    def test_a_case_the_chain_never_saw_is_reported_as_unpaired_not_silently_dropped(self):
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        write_run(b, "c00", 1, caught=1, pin_chain=False)
        write_run(c, "c00", 1, defects=["d"])
        write_run(b, "c01", 1, caught=1, pin_chain=False)
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("unpaired 1", text)

    def test_a_run_that_got_no_findings_is_counted_rather_than_read_as_a_failure(self):
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        write_run(b, "c00", 1, caught=1, pin_chain=False)
        write_run(c, "c00", 1, defects=["d"])
        write_run(b, "c01", 1, caught=1, pin_chain=False)
        write_run(c, "c01", 1, pin_chain=False)  # arm A wrote no finding: nothing to pin
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("nothing to pin 1", text)


class ContaminationGate(unittest.TestCase):
    def test_a_run_that_loaded_an_operator_skill_is_excluded(self):
        # 1 of 20 is under the protocol's 10% limit: reported and excluded, the reading still stands.
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        for i in range(20):
            case = f"c{i:02d}"
            write_run(b, case, 1, caught=1, pin_chain=False)
            write_run(c, case, 1, defects=["d"])
        write_run(c, "c00", 1, defects=["d"],
                  transcript={"type": "tool_execution_start", "toolName": "read", "args": {"path": os.path.join(HOME, ".claude", "skills", "branch-isolation", "SKILL.md")}})
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("contamination: 1 excluded", text)

    def test_a_fixture_listing_its_own_claude_md_is_not_contamination(self):
        # A workspace has its own CLAUDE.md, and an `ls` in the transcript names it. Only the operator's config
        # path is evidence that the operator's instructions reached the run.
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        for i in range(20):
            case = f"c{i:02d}"
            write_run(b, case, 1, caught=1, pin_chain=False)
            write_run(c, case, 1, defects=["d"], transcript="ls -la: -rw-r--r-- 1 ale ale 3135 CLAUDE.md")
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("contamination: 0 excluded", text)

    def test_an_inherited_path_naming_the_root_is_not_contamination(self):
        # Every pi run inherits PATH with ~/.pi/agent/bin in it; that says nothing about what it read.
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        for i in range(20):
            case = f"c{i:02d}"
            write_run(b, case, 1, caught=1, pin_chain=False)
            write_run(c, case, 1, defects=["d"],
                      transcript="PATH=/usr/bin:" + os.path.join(HOME, ".pi", "agent", "bin") + ":/usr/local/bin")
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("contamination: 0 excluded", text)

    def test_a_directory_that_merely_starts_with_a_root_is_not_contamination(self):
        # `~/.pi-lens` is not `~/.pi`: a prefix match refused a clean reading once already.
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        for i in range(20):
            case = f"c{i:02d}"
            write_run(b, case, 1, caught=1, pin_chain=False)
            write_run(c, case, 1, defects=["d"],
                      transcript="cache at " + os.path.join(HOME, ".pi-lens", "projects", "x.json"))
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("contamination: 0 excluded", text)

    def test_a_transcript_naming_the_operator_config_is_contamination(self):
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        for i in range(20):
            case = f"c{i:02d}"
            write_run(b, case, 1, caught=1, pin_chain=False)
            write_run(c, case, 1, defects=["d"])
        write_run(c, "c00", 1, defects=["d"],
                  transcript={"type": "tool_execution_start", "toolName": "read", "args": {"path": os.path.join(HOME, ".claude", "skills", "x", "SKILL.md")}})
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("contamination: 1 excluded", text)

    def test_more_than_a_tenth_contaminated_refuses_the_reading(self):
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        for i in range(4):
            case = f"c{i:02d}"
            write_run(b, case, 1, caught=1, pin_chain=False)
            write_run(c, case, 1, defects=["d"],
                      transcript={"type": "tool_execution_start", "toolName": "read", "args": {"path": os.path.join(HOME, ".agents", "engram", "protocol.md")}})
        code, _, text = verdict(b, c)
        self.assertEqual(code, 2)
        self.assertIn("invalidates the reading", text)

    def test_a_workspace_inside_an_agent_config_root_is_contamination(self):
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        for i in range(20):
            case = f"c{i:02d}"
            write_run(b, case, 1, caught=1, pin_chain=False)
            write_run(c, case, 1, defects=["d"])
        write_run(c, "c00", 1, defects=["d"], workspace=os.path.join(HOME, ".claude", "study", "c00"))
        code, _, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("contamination: 1 excluded", text)

class CaseIdentity(unittest.TestCase):
    def test_a_case_pairs_whatever_suffix_the_arm_wrote(self):
        # The bench may suffix an output directory with the case's key hash, and the chain arm's own root is
        # named from the case directory. Both are the same case, so pairing must not depend on the spelling.
        b, c = tempfile.mkdtemp(), tempfile.mkdtemp()
        for i in range(20):
            case = f"c{i:02d}"
            write_run(b, case + "-b7f1a2c3d4e5", 1, caught=0, pin_chain=False)
            write_run(c, case, 1, defects=["d"])
        code, v, text = verdict(b, c)
        self.assertEqual(code, 0)
        self.assertIn("unpaired 0", text)
        self.assertIn("cases: 20", text)
        self.assertIn("chain pins more", v)


if __name__ == "__main__":
    unittest.main()
