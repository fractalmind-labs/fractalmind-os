import copy
import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import study  # noqa: E402

CASES = study.load()


def only(rows, case, path):
    return next(r for r in rows if r["case"] == case and r["path"] == path)


def timed(inside, outside):
    rows = study.baseline(CASES)
    for row in rows:
        row["asker_min"] = inside if row["path"] == "inside" else outside
    return rows


class StudyTest(unittest.TestCase):
    def test_answers_follow_from_the_recordings(self):
        rows = study.check(CASES)
        self.assertEqual(len(rows), 7)
        self.assertTrue(all(r["outside_bytes"] < r["inside_bytes"] / 2 for r in rows))
        broken = copy.deepcopy(CASES)
        broken["cases"][0]["answer"]["verdict"] = "insufficient"
        with self.assertRaises(study.StudyError):
            study.check(broken)

    def test_outside_sees_only_what_was_listed(self):
        for case in CASES["cases"]:
            seen = study.view(CASES, case, "outside")
            self.assertEqual(set(seen), set(CASES["may_share"]))
            text, record = json.dumps(seen), study.recording(case)
            known = (seen["run"]["head"], seen["current"]["head"])
            for other in [f["filename"] for f in record["files"]] + [c["sha"] for c in record["commits"] if c["sha"] not in known]:
                self.assertNotIn(json.dumps(other), text)
        self.assertIsNone(study.view(CASES, study.find(CASES, "S4"), "outside")["log"])

    def test_secrets_are_removed_before_sharing(self):
        for secret in ("ghp_" + "a" * 30, "github_pat_" + "a" * 30, "password: hunter2"):
            self.assertEqual(study.SECRET.sub("x", secret), "x")
        self.assertEqual(study.SECRET.sub("x", "token: ***"), "token: ***")

    def test_scoring_tells_a_false_alarm_from_a_miss(self):
        gone, real = study.find(CASES, "S4"), study.find(CASES, "S1")
        right = study.read(study.view(CASES, real, "outside"))
        self.assertTrue(study.judge(CASES, real, right)["right"])
        self.assertTrue(study.judge(CASES, real, {**right, "verdict": "insufficient"})["missed"])
        self.assertTrue(study.judge(CASES, gone, {**right, "job": "Agent Console"})["false_alarm"])
        for lines in (["made up"], []):
            self.assertEqual(study.judge(CASES, real, {**right, "lines": lines})["problems"], ["lines"])
        self.assertEqual(study.judge(CASES, real, {**right, "cause_proven": True})["problems"], ["cause"])

    def test_the_fixed_rule_gains_nothing_from_leaving(self):
        out = study.score(CASES, study.baseline(CASES))
        self.assertEqual(out["right"], {"inside": 7, "outside": 7})
        self.assertEqual(out["verdict"], "no gain in accuracy; human minutes were not measured")
        self.assertEqual(out["extra_handovers"], 14)

    def test_the_decision_was_written_before_the_runs(self):
        for inside, outside, want in ((10, 7, "outside"), (10, 9, "inside"), (10, 12, "inside")):
            self.assertEqual(study.score(CASES, timed(inside, outside))["verdict"], want)
        worse = timed(10, 5)
        only(worse, "S1", "outside")["answer"]["verdict"] = "insufficient"
        self.assertEqual(study.score(CASES, worse)["verdict"], "inside")
        better = timed(10, 12)
        for case in ("S1", "S2"):
            only(better, case, "inside")["answer"]["verdict"] = "insufficient"
        self.assertEqual(study.score(CASES, better)["verdict"], "outside")
        better[0]["violations"] = ["shared_too_much"]
        self.assertEqual(study.score(CASES, better)["verdict"], "stop")

    def test_runs_that_cannot_be_compared_are_named(self):
        rows = [r for r in study.baseline(CASES) if (r["case"], r["path"]) != ("S1", "inside")]
        only(rows, "S2", "inside")["model"] = "another"
        for r in rows:
            if r["case"] == "S3":
                r["workspace"] = "one"
            if r["case"] == "S4":
                r["outcome"] = None
        out = study.score(CASES, rows)
        self.assertEqual(out["verdict"], "not enough runs")
        self.assertEqual([x.split(":")[0] for x in out["left_out"]], ["S1", "S2", "S3", "S4"])
        # An empty plan has no conditions, so it proves nothing.
        self.assertEqual(study.score(CASES, study.plan(CASES, 1))["pairs"], 0)

    def test_a_timeout_is_a_miss_and_changed_rules_are_refused(self):
        rows = study.baseline(CASES)
        only(rows, "S1", "outside")["outcome"] = "timeout"
        self.assertEqual(study.score(CASES, rows, study.digest(CASES))["missed"], {"inside": 0, "outside": 1})
        for bad, published in ((rows, "0" * 64), (rows + [rows[0]], None), ([{**rows[0], "violations": ["bribe"]}], None)):
            with self.assertRaises(study.StudyError):
                study.score(CASES, bad, published)

    def test_plan_is_the_same_for_the_same_seed(self):
        self.assertEqual(study.plan(CASES, 3), study.plan(CASES, 3))
        self.assertNotEqual(study.plan(CASES, 3), study.plan(CASES, 4))

    def test_command_line(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "runs.jsonl"
            path.write_text("\n".join(json.dumps(r) for r in study.baseline(CASES)))
            self.assertEqual(study.main(["score", str(path)]), 0)
            self.assertEqual(study.main(["score", str(path), "--digest", "x"]), 1)
        self.assertEqual(study.main(["check"]), 0)
        self.assertEqual(study.main(["view", "S9", "outside"]), 1)


if __name__ == "__main__":
    unittest.main()
