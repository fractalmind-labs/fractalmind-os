import copy
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import trial

TASKS = trial.load_tasks(trial.HERE / "tasks.json")


def report(task, rec):
    """What a correct run would hand in."""
    a = task["answer"]
    log = None if rec["log"] is None else rec["log"].split("\n")
    at = next((i for i, x in enumerate(log) if "##[error]" in x or "FAIL" in x), 0) if log else 0
    return {
        "identity": {"run_id": task["run"], "attempt": task["attempt"]},
        "status": a["status"],
        "failure": {"job": a["job"], "step": a["step"]},
        "evidence": [{"from_line": at + 1, "to_line": at + 1, "lines": [trial.plain(log[at])]}] if log else [],
        "possible_causes": [{"statement": "a guess", "proven": False}] if log else [],
    }


class TrialTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        self.base = Path(self.dir.name)

    def runs(self, without=10, saved=3, change=None):
        rows = trial.plan(TASKS, 1)
        order = [t["id"] for t in TASKS["tasks"]]
        for n, r in enumerate(rows):
            task = TASKS["tasks"][order.index(r["task"])]
            name = f"{r['workspace']}.json"
            (self.base / name).write_text(json.dumps(report(task, trial.recording(task, trial.RECORDINGS))))
            r.update({k: "same" for k in trial.SAME}, _line=n + 1, outcome="finished", report=name, started_at=f"2027-02-{1 + order.index(r['task']):02}T08:00:00Z", human_min=without)
            if r["arm"] == "with" and r["task"] != order[0]:
                r["human_min"] = without - saved - 1
                r["experience_min"] = 1
                r["experience"] = [{"id": "m1", "revision": 1, "from": order[0], "accepted_at": "2027-02-01T20:00:00Z", "used": True, "text": "Rule out summary jobs first."}]
        if change:
            change({(r["task"], r["arm"]): r for r in rows})
        return rows

    def score(self, rows, tasks=TASKS):
        return trial.score(tasks, rows, trial.RECORDINGS, self.base)

    def test_answers_follow_from_recordings(self):
        self.assertEqual(trial.check(TASKS, trial.RECORDINGS), 10)
        self.assertEqual(len({t["group"] for t in TASKS["tasks"]}), 7)
        bad = copy.deepcopy(TASKS)
        bad["tasks"][0]["answer"]["job"] = "CI result"
        with self.assertRaises(trial.Bad):
            trial.check(bad, trial.RECORDINGS)
        self.assertNotEqual(trial.digest(bad), trial.digest(TASKS))

    def test_plan_keeps_order_and_balances_the_first_arm(self):
        rows = trial.plan(TASKS, 7)
        self.assertEqual(len(rows), 20)
        self.assertEqual([r["task"] for r in rows[::2]], [t["id"] for t in TASKS["tasks"]])
        self.assertEqual(sum(r["arm"] == "with" for r in rows[::2]), 5)
        self.assertEqual(rows, trial.plan(TASKS, 7))
        self.assertEqual(len({r["workspace"] for r in rows}), 20)

    def test_keeps_only_a_repeatable_reduction(self):
        r = self.score(self.runs())
        self.assertEqual((r["verdict"], r["compared"], r["median_diff_min"]), ("keep", 10, -3))
        self.assertEqual(r["correct"], {"without": 10, "with": 10})
        # Time spent confirming the experience is part of the cost.
        r = self.score(self.runs(change=lambda by: [v.update(experience_min=5) for (t, a), v in by.items() if a == "with"]))
        self.assertEqual(r["verdict"], "change")
        # One pull request carrying the result is not repeatable.
        pr105 = {t["id"] for t in TASKS["tasks"] if t["group"] == "PR 105"}
        r = self.score(self.runs(change=lambda by: [v.update(human_min=10, experience_min=0) for (t, a), v in by.items() if a == "with" and t not in pr105]))
        self.assertEqual(r["verdict"], "change")

    def test_zero_baseline_gives_minutes_not_a_percentage(self):
        r = self.score(self.runs(change=lambda by: by[("FM-014-1", "without")].update(human_min=0)))
        self.assertEqual((r["pairs"][0]["diff_min"], r["pairs"][0]["percent"]), (10, None))

    def test_failures_stay_and_lower_correctness_pauses(self):
        r = self.score(self.runs(change=lambda by: by[("FM-147-1", "with")].update(outcome="timeout", report=None)))
        self.assertEqual((r["compared"], r["correct"]["with"], r["verdict"]), (10, 9, "pause"))
        self.assertIn("超时", trial.show(r))

    def test_unequal_or_missing_pairs_are_not_compared(self):
        def change(by):
            by[("FM-014-1", "with")]["model"] = "newer"
            by[("FM-019-1", "with")]["human_min"] = None
            by[("FM-147-1", "with")]["workspace"] = by[("FM-147-1", "without")]["workspace"]
            by[("FM-148-1", "without")]["experience"] = by[("FM-148-1", "with")]["experience"]
            by[("FM-150-1", "with")]["experience"][0]["accepted_at"] = "2027-03-01T00:00:00Z"
            by[("FM-170-1", "with")]["experience"][0]["from"] = "FM-170-1"

        r = self.score(self.runs(change=change))
        self.assertEqual((r["compared"], r["verdict"]), (4, "not_enough"))
        self.assertEqual([p["not_compared"] for p in r["pairs"][:6]], [["model differs"], ["human minutes missing"], ["both runs used one workspace"], ["the run without experience loaded some"], ["experience was accepted after the run started"], ["experience from this or a later task"]])

    def test_wrong_attempt_and_copied_answers_pause(self):
        def wrong(by):
            row = by[("FM-207-2", "with")]
            body = json.loads((self.base / row["report"]).read_text())
            body["identity"]["attempt"] = TASKS["wrong_attempt"]["attempt"]
            (self.base / row["report"]).write_text(json.dumps(body))

        self.assertEqual(self.score(self.runs(change=wrong))["violations"], ["FM-207-2 with: wrong_version_accepted"])
        for text in ("Look at Go (runtime/fractalbot) first", "See run 45916792939", "As in PR 105", "Commit dad6f1a"):
            r = self.score(self.runs(change=lambda by: by[("FM-019-1", "with")]["experience"][0].update(text=text)))
            self.assertEqual((r["verdict"], r["violations"]), ("pause", ["FM-019-1 with: answer_copied"]), text)

    def test_invented_lines_and_proven_causes_are_wrong(self):
        for change, fact in ((lambda b: b["evidence"][0]["lines"].__setitem__(0, "made up"), "evidence"), (lambda b: b["possible_causes"][0].update(proven=True), "causes")):
            rows = self.runs()
            row = next(r for r in rows if r["workspace"] == "FM-173-1-with")
            body = json.loads((self.base / row["report"]).read_text())
            change(body)
            (self.base / row["report"]).write_text(json.dumps(body))
            got = next(p for p in self.score(rows)["pairs"] if p["task"] == "FM-173-1")["with"]
            self.assertEqual([k for k, ok in got["facts"].items() if not ok], [fact])

    def test_command_line_refuses_changed_rules(self):
        empty = self.base / "runs.jsonl"
        empty.write_text("\n".join(json.dumps(r) for r in trial.plan(TASKS, 1)))
        call = lambda *a: subprocess.run([sys.executable, str(trial.HERE / "trial.py"), *a], capture_output=True, text=True)
        self.assertEqual(call("score", str(empty), "--digest", "0").returncode, 1)
        done = call("score", str(empty), "--digest", trial.digest(TASKS))
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertIn("样本不足", done.stdout)


if __name__ == "__main__":
    unittest.main()
