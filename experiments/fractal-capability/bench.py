#!/usr/bin/env python3
"""Does capability grow when organizations nest? (#128)

    bench.py list                         tasks and configurations
    bench.py check [TASK ...]             each task fails before its fix and passes after it
    bench.py freeze                       the digest to publish before any run
    bench.py plan --seed N                every run, in random order
    bench.py prepare TASK DIR             a workspace at the start, without the later history
    bench.py judge TASK DIR               puts the original tests back and runs them
    bench.py run TASK CONFIG --launcher CMD [--repeat N] [--out FILE]
    bench.py score RUNS [--digest D]

Standard library only. Needs git, Go and Python for the judged tests.
"""
import argparse
import hashlib
import json
import math
import os
import random
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
FAILURES = ("none", "tests_failed", "tests_changed", "timeout", "over_budget", "launcher_failed", "coordination", "repeated_work", "bad_merge_of_parts")


# Runs one Python test file and writes {test: passed}. Skipped tests are left out.
RUNNER = """
import json, pathlib, sys, unittest
path = pathlib.Path(sys.argv[1])
sys.path[:0] = [str(path.parent), "."]
found = {}
class Result(unittest.TestResult):
    def addSuccess(self, test): found.setdefault(name(test), True)
    def addFailure(self, test, err): found[name(test)] = False
    def addError(self, test, err): found[name(test)] = False
    def addUnexpectedSuccess(self, test): found[name(test)] = False
    def addSubTest(self, test, subtest, err):
        if err: found[name(test)] = False
def name(test): return path.stem + ":" + test.id().split(".", 1)[-1]
unittest.defaultTestLoader.discover(str(path.parent), path.name, top_level_dir=str(path.parent)).run(Result())
pathlib.Path(sys.argv[2]).write_text(json.dumps(found))
"""


class BenchError(Exception):
    pass


def load():
    data = json.loads((HERE / "tasks.json").read_text())
    return data, json.loads((HERE / "configs.json").read_text())


def task_of(data, task_id):
    for task in data["tasks"]:
        if task["id"] == task_id:
            return task
    raise BenchError(f"no task {task_id}")


def git(*args, cwd=ROOT, binary=False):
    out = subprocess.run(["git", *args], cwd=cwd, capture_output=True, check=False)
    if out.returncode:
        raise BenchError(f"git {args[0]}: {out.stderr.decode(errors='replace').strip()}")
    return out.stdout if binary else out.stdout.decode()


def put_tests(task, workspace):
    """The tests as they were merged. A changed or missing one is put back."""
    changed = []
    for path in task["tests"]:
        body = git("show", f"{task['fix']}:{path}", binary=True)
        at = Path(workspace) / path
        if at.is_symlink() or not at.is_file() or at.read_bytes() != body:
            changed.append(path)
            if at.is_symlink():
                at.unlink()
            at.parent.mkdir(parents=True, exist_ok=True)
            at.write_bytes(body)
    return changed


def prepare(task, workspace, commit=None):
    """The tree alone, in a new repository with one commit. The fix and its
    history are not there to be read."""
    workspace = Path(workspace)
    if workspace.exists() and any(workspace.iterdir()):
        raise BenchError(f"{workspace} is not empty")
    workspace.mkdir(parents=True, exist_ok=True)
    tar = git("archive", "--format=tar", commit or task["start"], binary=True)
    subprocess.run(["tar", "-x", "-C", str(workspace)], input=tar, check=True)
    put_tests(task, workspace)
    for args in (["init", "-q"], ["add", "-A", "-f"], ["-c", "user.name=bench", "-c", "user.email=bench@localhost", "commit", "-q", "-m", "start"]):
        git(*args, cwd=workspace)


def run_tests(task, workspace):
    """{test: passed}. A package that does not build fails as a whole."""
    module = Path(workspace) / task["module"]
    env = {**os.environ, "PYTHONDONTWRITEBYTECODE": "1", "GOFLAGS": "-count=1"}
    results = {}
    if task["runner"] == "go":
        out = subprocess.run(["go", "test", "-json", "-timeout", "300s", *task["packages"]], cwd=module, env=env, capture_output=True, text=True, check=False).stdout
        for line in out.splitlines():
            try:
                event = json.loads(line)
            except ValueError:
                continue
            name = f"{event.get('Package', '').split('/' + task['module'] + '/', 1)[-1]}:{event.get('Test') or '(package)'}"
            # Subtests are part of the test that holds them.
            if event.get("Action") in ("pass", "fail") and "/" not in (event.get("Test") or ""):
                results[name] = event["Action"] == "pass"
    else:
        for name in task["packages"]:
            with tempfile.NamedTemporaryFile("r", suffix=".json") as report:
                try:
                    subprocess.run([sys.executable, "-c", RUNNER, name, report.name], cwd=module, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False, timeout=600)
                    found = json.loads(report.read() or "{}")
                except (subprocess.TimeoutExpired, ValueError):
                    found = {}
            results.update(found)
    return results


def judge(task, workspace):
    """A test that fails gets one more try, so that a slow machine does not
    decide. The same holds for every configuration."""
    changed = put_tests(task, workspace)
    results = run_tests(task, workspace)
    must = task["must_pass"]
    if not all(results.get(name) for name in must):
        put_tests(task, workspace)
        again = run_tests(task, workspace)
        results = {name: results.get(name, False) or again.get(name, False) for name in must}
    failed = sorted(name for name in must if not results.get(name))
    return {"passed": not failed and bool(must), "failed": failed[:20], "failed_count": len(failed), "tests_changed": changed}


def measure(task, times=3):
    """Fills must_pass from the real commits: the tests that pass with the fix
    every time. need_fix says how many of them fail without it."""
    with tempfile.TemporaryDirectory() as tmp:
        before, after = Path(tmp) / "before", Path(tmp) / "after"
        prepare(task, before)
        prepare(task, after, task["fix"])
        was, runs = run_tests(task, before), [run_tests(task, after) for _ in range(times)]
    passing = sorted(name for name in runs[0] if not name.endswith("(package)") and all(r.get(name) for r in runs))
    return {"must_pass": passing, "need_fix": sum(not was.get(name) for name in passing)}


def check(task):
    """The start must fail and the real fix must pass, by the same judge."""
    with tempfile.TemporaryDirectory() as tmp:
        before, after = Path(tmp) / "before", Path(tmp) / "after"
        prepare(task, before)
        prepare(task, after, task["fix"])
        return {"before": judge(task, before), "after": judge(task, after)}


def digest():
    h = hashlib.sha256()
    for name in ("tasks.json", "configs.json", "bench.py"):
        h.update(hashlib.sha256((HERE / name).read_bytes()).digest())
    return h.hexdigest()


def prompt(task, config):
    tests = "\n".join(f"- {t}" for t in task["tests"])
    return (
        f"{task['statement']}\n\nWork in this repository, mainly under {task['module']}. These tests describe the result and must pass. Do not change them:\n{tests}\n\n"
        f"Do not look for this change or its later history anywhere else, online included.\n\n{config['how']}\n"
    )


def plan(data, configs, seed, repeats=None):
    rows = [{"task": t["id"], "config": c, "repeat": r} for t in data["tasks"] for c in configs["configs"] for r in range(1, (repeats or configs["repeats"]) + 1)]
    random.Random(seed).shuffle(rows)
    return rows


def run(data, configs, task_id, name, launcher, repeat=1, keep=None):
    """One run of one configuration. The launcher gets the workspace, the
    prompt and the limits, and must leave usage.json next to the prompt."""
    task, config = task_of(data, task_id), configs["configs"].get(name)
    if not config:
        raise BenchError(f"no configuration {name}")
    with tempfile.TemporaryDirectory() as tmp:
        workspace, notes = Path(tmp) / "workspace", Path(tmp) / "notes"
        prepare(task, workspace)
        notes.mkdir()
        (notes / "prompt.md").write_text(prompt(task, config))
        limits = configs["limits"]
        env = {**os.environ, "BENCH_TASK": task_id, "BENCH_CONFIG": name, "BENCH_AGENTS": str(config["agents"]), "BENCH_WORKSPACE": str(workspace), "BENCH_PROMPT": str(notes / "prompt.md"), "BENCH_USAGE": str(notes / "usage.json"), "BENCH_TOKENS": str(limits["tokens"][str(task["tier"])]), "BENCH_SECONDS": str(limits["seconds"][str(task["tier"])])}
        started, failure = time.time(), "none"
        try:
            done = subprocess.run(launcher, shell=True, cwd=workspace, env=env, timeout=limits["seconds"][str(task["tier"])], check=False)
            if done.returncode:
                failure = "launcher_failed"
        except subprocess.TimeoutExpired:
            failure = "timeout"
        seconds = round(time.time() - started, 1)
        try:
            usage = json.loads((notes / "usage.json").read_text())
        except (OSError, ValueError):
            usage = {}
        verdict = judge(task, workspace)
        if keep:
            shutil.copytree(workspace, Path(keep) / f"{task_id}-{name}-{repeat}", symlinks=True)
    tokens = usage.get("tokens")
    if failure == "none" and tokens is not None and tokens > limits["tokens"][str(task["tier"])]:
        failure = "over_budget"
    if failure == "none" and usage.get("failure") in ("timeout", "over_budget"):
        failure = usage["failure"]
    if failure == "none" and verdict["tests_changed"]:
        failure = "tests_changed"
    if failure == "none" and not verdict["passed"]:
        failure = usage.get("failure") if usage.get("failure") in FAILURES[6:] else "tests_failed"
    return {
        "task": task_id, "tier": task["tier"], "config": name, "repeat": repeat, "passed": failure == "none" and verdict["passed"], "failure": failure,
        "failed_tests": verdict["failed"], "seconds": seconds, "tokens": tokens, "cost_usd": usage.get("cost_usd"), "interventions": usage.get("interventions"),
        "model": usage.get("model"), "tool": usage.get("tool"), "skills": usage.get("skills"), "repository": git("rev-parse", "HEAD").strip(), "digest": digest(), "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(started)),
    }


def spread(values):
    return {"mean": round(statistics.mean(values), 3), "sd": round(statistics.stdev(values), 3) if len(values) > 1 else None, "n": len(values)} if values else None


def score(data, configs, rows, published=None):
    if published and (published != digest() or any(r["digest"] != published for r in rows)):
        raise BenchError("the tasks, the configurations or the rules changed after they were published")
    seen = set()
    for r in rows:
        at = (r["task"], r["config"], r["repeat"])
        task_of(data, r["task"])
        if r["config"] not in configs["configs"] or at in seen:
            raise BenchError(f"{at}: unknown or repeated run")
        seen.add(at)
    problems = []
    for key in ("model", "tool"):
        values = {r.get(key) for r in rows}
        if len(values) > 1 or None in values:
            problems.append(f"{key} is not the same everywhere or not recorded")
    wanted = {(r["task"], r["config"], r["repeat"]) for r in plan(data, configs, 0)}
    if wanted - seen:
        problems.append(f"{len(wanted - seen)} planned runs are missing")
    table = {}
    for tier in ("1", "2", "3"):
        for name in configs["configs"]:
            mine = [r for r in rows if str(task_of(data, r["task"])["tier"]) == tier and r["config"] == name]
            by_repeat = {}
            for r in mine:
                by_repeat.setdefault(r["repeat"], []).append(1.0 if r["passed"] else 0.0)
            table.setdefault(tier, {})[name] = {
                "pass_rate": spread([statistics.mean(v) for v in by_repeat.values()]),
                "runs": len(mine),
                **{k: spread([r[k] for r in mine if r.get(k) is not None]) for k in ("tokens", "cost_usd", "seconds", "interventions")},
                "failures": {f: n for f in FAILURES[1:] if (n := sum(1 for r in mine if r["failure"] == f))},
            }

    def compare(better, worse, tier):
        """Paired by task, so that an easy task does not count as skill. An
        exact sign test on the tasks where the two differ."""
        diffs = []
        for task in data["tasks"]:
            if str(task["tier"]) != tier:
                continue
            rate = {c: [1.0 if r["passed"] else 0.0 for r in rows if r["task"] == task["id"] and r["config"] == c] for c in (better, worse)}
            if all(rate.values()):
                diffs.append(statistics.mean(rate[better]) - statistics.mean(rate[worse]))
        wins, losses = sum(d > 0 for d in diffs), sum(d < 0 for d in diffs)
        n = wins + losses
        p = sum(math.comb(n, k) for k in range(wins, n + 1)) / 2**n if n else 1.0
        return {"difference": round(statistics.mean(diffs), 3) if diffs else None, "tasks": len(diffs), "wins": wins, "losses": losses, "p": round(p, 4)}

    rule = configs["decision"]
    out = {"table": table, "problems": problems, "comparisons": {tier: {"nested_vs_single": compare("nested", "single", tier), "nested_vs_team": compare("nested", "team", tier), "team_vs_single": compare("team", "single", tier)} for tier in table}}
    hard = out["comparisons"]["3"]
    if problems:
        out["verdict"] = "not decided: the runs are incomplete or not comparable"
    elif all(hard[k]["difference"] is not None and hard[k]["difference"] >= rule["minimum_gain"] and hard[k]["p"] <= rule["maximum_p"] for k in ("nested_vs_single", "nested_vs_team")):
        out["verdict"] = "supported on these tasks"
    elif hard["nested_vs_single"]["difference"] is not None and hard["nested_vs_single"]["difference"] <= 0:
        out["verdict"] = "not supported on these tasks"
    else:
        out["verdict"] = "no clear difference on these tasks"
    return out


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("list")
    sub.add_parser("freeze")
    checks = sub.add_parser("check")
    checks.add_argument("tasks", nargs="*")
    checks.add_argument("--write", action="store_true", help="fill must_pass from the real commits")
    sub.add_parser("plan").add_argument("--seed", type=int, required=True)
    for name in ("prepare", "judge"):
        one = sub.add_parser(name)
        one.add_argument("task")
        one.add_argument("dir")
    go = sub.add_parser("run")
    go.add_argument("task")
    go.add_argument("config")
    go.add_argument("--launcher", required=True)
    go.add_argument("--repeat", type=int, default=1)
    go.add_argument("--keep")
    go.add_argument("--out")
    marks = sub.add_parser("score")
    marks.add_argument("runs")
    marks.add_argument("--digest")
    args = parser.parse_args(argv)
    data, configs = load()
    try:
        if args.command == "list":
            for t in data["tasks"]:
                print(f"{t['id']}  tier {t['tier']}  {t['module']}  {t['title']}")
            for name, c in configs["configs"].items():
                print(f"{name}: {c['agents']} Agents")
        elif args.command == "freeze":
            print(digest())
        elif args.command == "check":
            bad = 0
            for t in data["tasks"]:
                if args.tasks and t["id"] not in args.tasks:
                    continue
                if args.write:
                    t.update(measure(t))
                found = check(t)
                ok = found["after"]["passed"] and not found["before"]["passed"] and found["before"]["failed_count"] == t["need_fix"]
                bad += not ok
                print(f"{t['id']} {'ok' if ok else 'WRONG'}: {t['need_fix']} of {len(t['must_pass'])} tests need the fix {'' if ok else found}", flush=True)
            if args.write:
                (HERE / "tasks.json").write_text(json.dumps(data, indent=1, ensure_ascii=False) + "\n")
            return 1 if bad else 0
        elif args.command == "plan":
            for row in plan(data, configs, args.seed):
                print(json.dumps(row))
        elif args.command == "prepare":
            prepare(task_of(data, args.task), args.dir)
        elif args.command == "judge":
            verdict = judge(task_of(data, args.task), args.dir)
            print(json.dumps(verdict, indent=1))
            return 0 if verdict["passed"] else 1
        elif args.command == "run":
            row = run(data, configs, args.task, args.config, args.launcher, args.repeat, args.keep)
            line = json.dumps(row, ensure_ascii=False)
            if args.out:
                with open(args.out, "a") as out:
                    out.write(line + "\n")
            print(line)
        else:
            rows = [json.loads(line) for line in Path(args.runs).read_text().splitlines() if line.strip()]
            print(json.dumps(score(data, configs, rows, args.digest), indent=1, ensure_ascii=False))
    except BenchError as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
