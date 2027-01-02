import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(HERE))
import bench  # noqa: E402
import launch  # noqa: E402

BUGGY = "def add(a, b):\n    return a - b\n"
GOOD = "def add(a, b):\n    return a + b\n"
TEST = "import unittest\nimport calc\n\nclass T(unittest.TestCase):\n    def test_add(self):\n        self.assertEqual(calc.add(1, 2), 3)\n\n    def test_zero(self):\n        self.assertEqual(calc.add(0, 0), 0)\n"


class Repository(unittest.TestCase):
    """A small repository with one fix, in place of this one."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name)
        self.root = self.tmp / "repo"
        (self.root / "m").mkdir(parents=True)
        self.git("init", "-q")
        (self.root / "m" / "calc.py").write_text(BUGGY)
        self.start = self.commit("start")
        (self.root / "m" / "calc.py").write_text(GOOD)
        (self.root / "m" / "test_calc.py").write_text(TEST)
        self.fix = self.commit("the secret fix")
        self.task = {"id": "t1", "tier": 3, "title": "Add", "statement": "add() subtracts.", "start": self.start, "fix": self.fix, "module": "m", "runner": "python", "tests": ["m/test_calc.py"], "packages": ["test_calc.py"], "must_pass": ["test_calc:T.test_add", "test_calc:T.test_zero"], "need_fix": 1}
        self.data = {"tasks": [self.task]}
        self.configs = json.loads((HERE / "configs.json").read_text())
        real = bench.git
        patch = mock.patch.object(bench, "git", lambda *a, cwd=self.root, binary=False: real(*a, cwd=cwd, binary=binary))
        patch.start()
        self.addCleanup(patch.stop)

    def git(self, *args):
        return subprocess.run(["git", "-c", "user.name=t", "-c", "user.email=t@localhost", *args], cwd=self.root, check=True, capture_output=True, text=True).stdout.strip()

    def commit(self, message):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", message)
        return self.git("rev-parse", "HEAD")

    def script(self, name, body):
        at = self.tmp / name
        at.write_text(f"#!{sys.executable}\n{body}")
        at.chmod(0o755)
        return str(at)


class Judging(Repository):
    def test_a_task_needs_its_fix(self):
        self.assertEqual(bench.measure(self.task), {"must_pass": self.task["must_pass"], "need_fix": 1})
        found = bench.check(self.task)
        self.assertEqual((found["before"]["failed_count"], found["after"]["passed"]), (1, True))

    def test_a_test_that_fails_gets_one_more_try(self):
        at = self.tmp / "w"
        bench.prepare(self.task, at, self.fix)
        answers = iter([{}, {name: True for name in self.task["must_pass"]}])
        with mock.patch.object(bench, "run_tests", lambda *_: next(answers)):
            self.assertTrue(bench.judge(self.task, at)["passed"])

    def test_the_workspace_holds_the_tests_and_not_the_fix(self):
        at = self.tmp / "w"
        bench.prepare(self.task, at)
        self.assertEqual((at / "m/calc.py").read_text(), BUGGY)
        self.assertEqual((at / "m/test_calc.py").read_text(), TEST)
        log = subprocess.run(["git", "log", "--all", "--format=%s"], cwd=at, capture_output=True, text=True).stdout
        self.assertEqual(log, "start\n")
        with self.assertRaises(bench.BenchError):
            bench.prepare(self.task, at)

    def test_changed_tests_are_put_back(self):
        at = self.tmp / "w"
        bench.prepare(self.task, at)
        (at / "m/test_calc.py").write_text("import unittest\n")
        verdict = bench.judge(self.task, at)
        self.assertFalse(verdict["passed"])
        self.assertEqual(verdict["tests_changed"], ["m/test_calc.py"])
        self.assertEqual(verdict["failed"], ["test_calc:T.test_add"])
        (at / "m/calc.py").write_text(GOOD)
        self.assertTrue(bench.judge(self.task, at)["passed"])

    def test_a_linked_test_cannot_write_elsewhere(self):
        at, other = self.tmp / "w", self.tmp / "other"
        bench.prepare(self.task, at)
        other.write_text("mine")
        (at / "m/test_calc.py").unlink()
        (at / "m/test_calc.py").symlink_to(other)
        bench.judge(self.task, at)
        self.assertEqual(other.read_text(), "mine")

    def test_code_that_does_not_load_fails(self):
        at = self.tmp / "w"
        bench.prepare(self.task, at)
        (at / "m/calc.py").write_text("def (")
        self.assertEqual(bench.judge(self.task, at)["failed_count"], 2)


class Running(Repository):
    def run_with(self, launcher, **limits):
        self.configs["limits"]["seconds"]["3"] = limits.get("seconds", 60)
        return bench.run(self.data, self.configs, "t1", "single", launcher)

    def test_outcomes(self):
        write = "import os, json, pathlib\nw = pathlib.Path(os.environ['BENCH_WORKSPACE'])\nusage = pathlib.Path(os.environ['BENCH_USAGE'])\n"
        fix = f"(w / 'm/calc.py').write_text({GOOD!r})\n"
        cases = {
            "none": write + fix + "usage.write_text(json.dumps({'tokens': 10, 'model': 'x'}))\n",
            "tests_failed": write,
            "over_budget": write + fix + "usage.write_text(json.dumps({'tokens': 10**9}))\n",
            "launcher_failed": "raise SystemExit(3)\n",
            "tests_changed": write + fix + "(w / 'm/test_calc.py').write_text('')\n",
            "repeated_work": write + "usage.write_text(json.dumps({'failure': 'repeated_work'}))\n",
        }
        for want, body in cases.items():
            with self.subTest(want):
                row = self.run_with(self.script("launcher", body))
                self.assertEqual(row["failure"], want)
                self.assertEqual(row["passed"], want == "none")

    def test_a_launcher_that_never_ends(self):
        row = self.run_with(self.script("launcher", "import time\ntime.sleep(60)\n"), seconds=1)
        self.assertEqual((row["failure"], row["passed"]), ("timeout", False))
        self.assertLess(row["seconds"], 20)

    def test_every_configuration_gets_the_same_task(self):
        prompts = {name: bench.prompt(self.task, c) for name, c in self.configs["configs"].items()}
        heads = {p.rsplit("\n\n", 1)[0] for p in prompts.values()}
        self.assertEqual(len(heads), 1)
        self.assertNotIn(self.fix, "".join(prompts.values()))


FAKE = """
import json, os, pathlib, sys
if '--version' in sys.argv:
    print('fake 1'); raise SystemExit
text = sys.stdin.read()
cwd = os.getcwd()
at = pathlib.Path(os.environ['CLAUDE_CONFIG_DIR']) / 'projects' / 'p'
at.mkdir(parents=True, exist_ok=True)
row = lambda i, n, where: json.dumps({'cwd': where, 'message': {'id': i, 'model': 'm', 'usage': {'input_tokens': n, 'output_tokens': 1, 'cache_read_input_tokens': 500}}})
(at / 'a.jsonl').write_text('\\n'.join([row('1', %d, cwd), row('1', %d, cwd), row('2', 7, '/elsewhere'), 'broken']))
(pathlib.Path(cwd) / 'm/calc.py').write_text(%r)
(pathlib.Path(cwd).parent / 'notes' / 'text').write_text(text)
org = os.environ.get('REPO_ROOT')
if org and os.environ.get('SEEN'):
    import subprocess
    am, tm = [l.split()[i].strip(',') for l in text.splitlines() if l.startswith('Managers') for i in (2, 5)]
    out = [subprocess.run([sys.executable, am, 'list'], capture_output=True, text=True).stdout, subprocess.run([sys.executable, tm, 'list'], capture_output=True, text=True).stdout]
    pathlib.Path(os.environ['SEEN']).write_text(json.dumps(out))
import time
time.sleep(%d)
"""


class Launching(Repository):
    def launch(self, config, tokens=5, sleep=0, limit=None):
        home = self.tmp / "home"
        claude = self.script("claude", FAKE % (tokens, tokens, GOOD, sleep))
        env = {"CLAUDE_CONFIG_DIR": str(home), "SEEN": str(self.tmp / "seen")}
        if limit:
            self.configs["limits"]["tokens"]["3"] = limit
        with mock.patch.dict(os.environ, env):
            return bench.run(self.data, self.configs, "t1", config, f"{sys.executable} {HERE / 'launch.py'} --model m --claude {claude} --poll 0.1")

    def test_one_agent(self):
        row = self.launch("single")
        self.assertTrue(row["passed"], row)
        # Once per turn, only this workspace, and cache reads apart.
        self.assertEqual((row["tokens"], row["tool"], row["model"]), (6, "fake 1", "m"))

    def test_over_budget_is_stopped(self):
        row = self.launch("single", tokens=100, sleep=60, limit=50)
        self.assertEqual(row["failure"], "over_budget")
        self.assertLess(row["seconds"], 30)

    def test_the_managers_read_the_organizations(self):
        for config, teams in (("team", ["main"]), ("nested", ["a", "b"])):
            with self.subTest(config):
                self.assertTrue(self.launch(config)["passed"])
                agents, listed = json.loads((self.tmp / "seen").read_text())
                for i in range(1, 8):
                    self.assertIn(f"agent-emp-000{i}(", agents)
                for team in teams:
                    self.assertIn(team, listed)


class Scoring(unittest.TestCase):
    def setUp(self):
        self.data = {"tasks": [{"id": f"t{i}", "tier": 3} for i in range(8)]}
        self.configs = json.loads((HERE / "configs.json").read_text())

    def rows(self, **rates):
        return [
            {"task": r["task"], "config": r["config"], "repeat": r["repeat"], "passed": (ok := r["repeat"] <= rates[r["config"]]), "failure": "none" if ok else "tests_failed", "tokens": 10, "cost_usd": None, "seconds": 1, "interventions": 0, "model": "m", "tool": "t", "digest": bench.digest()}
            for r in bench.plan(self.data, self.configs, 1)
        ]

    def verdict(self, rows, **kw):
        return bench.score(self.data, self.configs, rows, **kw)["verdict"]

    def test_the_three_verdicts(self):
        self.assertEqual(self.verdict(self.rows(single=1, team=1, nested=3)), "supported on these tasks")
        self.assertEqual(self.verdict(self.rows(single=2, team=1, nested=2)), "not supported on these tasks")
        # Better than one Agent, and no better than a flat team of the same size.
        self.assertEqual(self.verdict(self.rows(single=1, team=3, nested=3)), "no clear difference on these tasks")

    def test_incomplete_or_mixed_runs_decide_nothing(self):
        rows = self.rows(single=1, team=1, nested=3)
        self.assertIn("not decided", self.verdict(rows[:-1]))
        rows[0]["model"] = "other"
        self.assertIn("not decided", self.verdict(rows))

    def test_rules_changed_after_publication(self):
        rows = self.rows(single=1, team=1, nested=3)
        bench.score(self.data, self.configs, rows, bench.digest())
        with self.assertRaises(bench.BenchError):
            bench.score(self.data, self.configs, rows, "0" * 64)
        with self.assertRaises(bench.BenchError):
            bench.score(self.data, self.configs, rows + rows[:1])

    def test_spread_is_over_repeats(self):
        table = bench.score(self.data, self.configs, self.rows(single=1, team=2, nested=3))["table"]["3"]
        self.assertEqual(table["single"]["pass_rate"], {"mean": 0.333, "sd": 0.577, "n": 3})
        self.assertEqual(table["single"]["failures"], {"tests_failed": 16})


class Published(unittest.TestCase):
    def test_the_list_is_complete(self):
        data, configs = bench.load()
        self.assertEqual([sum(t["tier"] == n for t in data["tasks"]) for n in (1, 2, 3)], [8, 8, 8])
        for t in data["tasks"]:
            self.assertTrue(t["must_pass"] and t["need_fix"] and t["tests"], t["id"])
        self.assertEqual({c["agents"] for n, c in configs["configs"].items() if n != "single"}, {7})


if __name__ == "__main__":
    unittest.main()
