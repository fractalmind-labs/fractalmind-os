import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(HERE))
import pilot


def records(people=10, after=10):
    """A made-up pilot, for testing the counting only."""
    out = []
    for n in range(1, people + 1):
        p = f"P{n:02}"
        out += [
            {"kind": "person", "person": p, "counted": True, "quoted": False, "tools": "one" if n <= 3 else "several", "start": "2027-02-01T00:00:00Z"},
            {"kind": "first", "person": p, "path": "app", "opened_at": "2027-02-01T09:00:00Z", "started_at": "2027-02-01T09:10:00Z", "model_ready_at": "2027-02-01T09:05:00Z", "real_work_at": "2027-02-01T09:10:00Z", "first_accept_at": "2027-02-01T09:30:00Z", "sample_accept_at": "2027-02-01T09:04:00Z"},
            {"kind": "case", "person": p, "pair": "a", "way": "current", "outcome": "finished", "correct": True, "human_min": 20},
            {"kind": "case", "person": p, "pair": "a", "way": "fractalmind", "outcome": "finished", "correct": True, "human_min": after},
            {"kind": "work", "person": p, "at": "2027-02-02T09:00:00Z", "item": "g1", "project": "one", "accepted": True, "evidence": True, "by": "researcher", "human_min": 5},
            {"kind": "work", "person": p, "at": "2027-02-09T09:00:00Z", "item": "g2", "project": "two", "accepted": True, "evidence": True, "by": "user", "takeover": "not_available", "experience": "no_case"},
        ]
    return out


class PilotTest(unittest.TestCase):
    def load(self, rows):
        with tempfile.TemporaryDirectory() as d:
            f = Path(d) / "r.jsonl"
            f.write_text("\n".join(json.dumps(r) for r in rows))
            return pilot.load(f)

    def score(self, rows):
        return pilot.score(*self.load(rows))

    def test_expands_only_when_every_condition_holds(self):
        r = self.score(records())
        self.assertEqual((r["verdict"], r["second_week_people"], r["second_week_new_project"]), ("expand", 10, 10))
        self.assertEqual(r["pairs"]["minutes_saved_percent"]["median"], 50)
        self.assertEqual(self.score(records(after=15))["verdict"], "shrink_or_stop")
        self.assertEqual(self.score(records(people=9))["verdict"], "not_enough")
        rows = records()
        rows[3].update(correct=False, outcome="gave_up", reopened=2)
        r = self.score(rows)
        self.assertEqual((r["verdict"], r["pairs"]["outcomes"]["fractalmind"]["gave_up"], r["pairs"]["reopened"]["fractalmind"]), ("shrink_or_stop", 1, 2))
        rows = records() + [{"kind": "incident", "person": "P01", "at": "2027-02-03T00:00:00Z", "what": "wrong_version_accepted"}]
        self.assertEqual(self.score(rows)["verdict"], "pause")

    def test_work_the_researcher_or_a_schedule_started_is_not_return(self):
        rows = records()
        for r in rows:
            if r["kind"] == "work":
                r["by"] = "wake" if r["person"] < "P06" else "researcher"
        r = self.score(rows)
        self.assertEqual((r["second_week_people"], r["verdict"]), (0, "shrink_or_stop"))

    def test_one_goal_counts_once_and_needs_evidence(self):
        rows = records(1)
        again = {**rows[4], "at": "2027-02-03T09:00:00Z"}
        bare = {**rows[4], "item": "g3", "evidence": False}
        r = self.score(rows + [again, bare])
        self.assertEqual(r["weeks"][1]["results"], 1)
        self.assertEqual(r["weeks"][2]["cost"], {"median": None, "known": 0, "unknown": 1})

    def test_a_person_with_many_pairs_counts_once(self):
        rows = records()
        for n in range(20):
            rows += [{**rows[2], "pair": f"x{n}", "human_min": 10}, {**rows[3], "pair": f"x{n}", "human_min": 40}]
        self.assertEqual(self.score(rows)["pairs"]["minutes_saved_percent"]["median"], 50)

    def test_people_who_did_not_start_or_agree(self):
        rows = records()
        rows[1] = {"kind": "first", "person": "P01", "path": "app", "stopped": "no_funds"}
        r = self.score(rows)
        self.assertEqual((r["paths"]["app"]["people"], r["paths"]["app"]["opened"], r["paths"]["app"]["stopped"]), (10, 9, {"no_funds": 1}))
        self.assertEqual(r["paths"]["terminal"]["people"], 0)
        rows[0]["counted"] = False
        r = self.score(rows)
        self.assertEqual((r["people"]["declined"], r["paths"]["app"]["stopped"], r["verdict"]), (1, {}, "not_enough"))

    def test_zero_baseline_has_no_percentage(self):
        rows = records()
        rows[2]["human_min"] = 0
        r = self.score(rows)
        self.assertEqual((r["pairs"]["minutes_saved_percent"]["known"], r["pairs"]["minutes_change"]["known"]), (9, 10))

    def test_refuses_names_links_and_missing_consent(self):
        ok = records(1)
        for bad in ({"kind": "work", "person": "Ann"}, {**ok[4], "item": "acme/shop#12"}, {**ok[4], "note": "https://example.com"}, {**ok[4], "person": "P77"}, {**ok[4], "email": "x"}, {**ok[4], "at": "yesterday"}, {**ok[4], "human_min": "5"}):
            with self.assertRaises(pilot.Bad, msg=str(bad)):
                self.load(ok + [bad])

    def test_report_reads_back_every_part(self):
        with tempfile.TemporaryDirectory() as d:
            f = Path(d) / "r.jsonl"
            f.write_text("\n".join(json.dumps(r) for r in records()))
            out = subprocess.run([sys.executable, str(HERE / "pilot.py"), "score", str(f)], capture_output=True, text=True)
        self.assertEqual(out.returncode, 0, out.stderr)
        for w in ("建议扩大", "首次使用：App", "首次使用：终端", "没有合适任务 10 人", "每项费用", "只是说想要"):
            self.assertIn(w, out.stdout)


if __name__ == "__main__":
    unittest.main()
