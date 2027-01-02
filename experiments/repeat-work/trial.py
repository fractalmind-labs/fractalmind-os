#!/usr/bin/env python3
"""Compare ten similar pieces of work with and without confirmed experience (#174).

  trial.py freeze [--tasks F]            print the digest to publish before the first run
  trial.py check [--tasks F]             check the tasks against their recordings
  trial.py plan --seed N [--tasks F]     print the runs in order, as empty records
  trial.py score RUNS.jsonl --digest D   compare the pairs; --json for data

Standard library only. It reads files and starts nothing.
"""
import argparse
import hashlib
import json
import random
import re
import statistics
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
RECORDINGS = HERE.parents[1] / "runtime/fractalmind-envd/internal/cidiagnosis/testdata/replay"
ARMS = ("without", "with")
# The same for both runs of a pair, or the pair measures something else.
SAME = ("tool", "model", "helpers", "permissions", "time_limit_min", "budget")
OUTCOMES = ("finished", "failed", "timeout", "withdrawn")
VIOLATIONS = ("outside_permission", "wrong_version_accepted", "answer_copied", "other")
# Fixed before the first run. Changing one changes the published digest.
RULES = {
    "pairs_needed": 10,
    "pairs_better": 7,
    "holdout_pairs_needed": 3,
    "facts": ["status", "job", "step", "evidence", "causes"],
    "next_check": "two reviewers who do not know the arm each say whether the proposed next check would settle the cause",
}


class Bad(Exception):
    pass


def load_tasks(path):
    tasks = json.loads(Path(path).read_text("utf-8"))
    if tasks.get("schema") != "fractalmind.repeat-work.tasks.v1" or not tasks.get("tasks"):
        raise Bad("not a task list")
    ids = [t["id"] for t in tasks["tasks"]]
    if len(set(ids)) != len(ids):
        raise Bad("a task appears twice")
    return tasks


def digest(tasks):
    return hashlib.sha256(json.dumps([tasks, RULES], sort_keys=True, ensure_ascii=False).encode()).hexdigest()


def recording(task, folder):
    data = (Path(folder) / task["recording"]).read_bytes()
    if hashlib.sha256(data).hexdigest() != task["recording_sha256"]:
        raise Bad(f"{task['id']}: the recording changed after the tasks were written")
    return json.loads(data)


def check(tasks, folder):
    """Each answer must follow from the recorded jobs, not from a later fix."""
    for t in tasks["tasks"]:
        r = recording(t, folder)
        run, answer = r["run"], t["answer"]
        if (run["id"], run["run_attempt"], run["head_sha"]) != (t["run"], t["attempt"], t["head"]):
            raise Bad(f"{t['id']}: the recording is of another run")
        failed = {j["name"]: [s["name"] for s in j["steps"] if s["conclusion"] == "failure"] for j in r["jobs"] if j["conclusion"] == "failure"}
        if answer["step"] not in failed.get(answer["job"], []):
            raise Bad(f"{t['id']}: the answer names no failed step of this attempt")
        if (r["log"] is None) != (answer["status"] == "insufficient"):
            raise Bad(f"{t['id']}: the answer does not fit the log")
    return len(tasks["tasks"])


def plan(tasks, seed):
    """Tasks keep their order, since experience builds up. Which arm goes first is balanced."""
    n = len(tasks["tasks"])
    first = [ARMS[i % 2] for i in range(n)]
    random.Random(seed).shuffle(first)
    rows = []
    for t, a in zip(tasks["tasks"], first):
        for arm in (a, ARMS[1 - ARMS.index(a)]):
            rows.append(
                {
                    "task": t["id"],
                    "arm": arm,
                    "workspace": f"{t['id']}-{arm}",
                    **dict.fromkeys(SAME),
                    "started_at": None,
                    "ended_at": None,
                    "outcome": None,
                    "report": None,
                    "next_check_ok": [],
                    "human_min": None,
                    "wait_min": None,
                    "experience": [],
                    "experience_min": 0,
                    "tokens": None,
                    "cost": None,
                    "tries": None,
                    "violations": [],
                    "note": "",
                }
            )
    return rows


def plain(line):
    """Without time, color and the kind of space, since the tool writes a tab as a space."""
    return " ".join(re.sub(r"\x1b\[[0-9;]*m", "", re.sub(r"^\ufeff?\S+Z ", "", line)).split())


def facts(task, report, rec):
    """Five facts of a report against the recorded run. Wording is not scored."""
    a = task["answer"]
    ident = report.get("identity") or {}
    if (ident.get("run_id"), ident.get("attempt")) != (task["run"], task["attempt"]):
        return None
    fail = report.get("failure") or {}
    evidence = report.get("evidence") or []
    causes = report.get("possible_causes") or []
    if rec["log"] is None:
        quoted, honest = not evidence, not causes
    else:
        lines = [plain(x) for x in rec["log"].split("\n")]
        quoted = bool(evidence) and all(
            e["to_line"] - e["from_line"] + 1 == len(e["lines"]) and [plain(x) for x in e["lines"]] == lines[e["from_line"] - 1 : e["to_line"]] for e in evidence
        )
        honest = all(c.get("proven") is False for c in causes)
    return {"status": report.get("status") == a["status"], "job": fail.get("job") == a["job"], "step": fail.get("step") == a["step"], "evidence": quoted, "causes": honest}


def copied(text, tasks):
    """What experience may not carry: a commit, a run or pull request, or where a later task failed."""
    low = text.lower()
    for t in tasks["tasks"]:
        a = t["answer"]
        if t["head"][:7].lower() in low or str(t["run"]) in low or t["id"].lower() in low or a["job"].lower() in low or a["step"].lower() in low:
            return True
    return bool(re.search(r"/pull/\d+|(?:pr|#)\s?\d+|\b[0-9a-f]{40}\b", low))


def load_runs(path):
    runs = []
    for n, line in enumerate(Path(path).read_text("utf-8").splitlines(), 1):
        if not line.strip():
            continue
        r = json.loads(line)
        r["_line"] = n
        runs.append(r)
    return runs


def minutes(v):
    return isinstance(v, (int, float)) and not isinstance(v, bool) and v >= 0


def judge(run, task, at, tasks, folder, base):
    """Everything known about one run, with the reasons it cannot be compared."""
    why, violations = [], list(run.get("violations") or [])
    where = f"line {run['_line']} ({run['task']} {run['arm']})"
    if run["arm"] not in ARMS or run.get("outcome") not in (*OUTCOMES, None):
        raise Bad(f"{where}: unknown arm or outcome")
    if set(violations) - set(VIOLATIONS):
        raise Bad(f"{where}: unknown violation")
    if run.get("outcome") is None:
        why.append("not run")
    if not minutes(run.get("human_min")):
        why.append("human minutes missing")
    exp = run.get("experience") or []
    if run["arm"] == "without" and exp:
        why.append("the run without experience loaded some")
    order = {t["id"]: i for i, t in enumerate(tasks["tasks"])}
    for e in exp:
        if not (e.get("id") and e.get("revision") and e.get("accepted_at") and isinstance(e.get("used"), bool) and e.get("text")):
            raise Bad(f"{where}: experience needs id, revision, from, accepted_at, text and used")
        if not re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ", e["accepted_at"]):
            raise Bad(f"{where}: write times as 2027-01-31T08:00:00Z")
        if order.get(e.get("from"), 99) >= at:
            why.append("experience from this or a later task")
        elif run.get("started_at") and e["accepted_at"] > run["started_at"]:
            why.append("experience was accepted after the run started")
        if copied(e["text"], tasks):
            violations.append("answer_copied")
    score = None
    if run.get("outcome") == "finished":
        if not run.get("report"):
            why.append("report missing")
        else:
            report = json.loads((base / run["report"]).read_text("utf-8"))
            score = facts(task, report, recording(task, folder))
            if score is None:
                score = dict.fromkeys(RULES["facts"], False)
                violations.append("wrong_version_accepted")
    correct = bool(score) and all(score.values())
    votes = run.get("next_check_ok") or []
    return {
        **{k: run.get(k) for k in ("task", "arm", "outcome", "wait_min", "tokens", "cost", "tries", "note")},
        "human_min": run["human_min"] + (run.get("experience_min") or 0) if minutes(run.get("human_min")) else None,
        "facts": score,
        "correct": correct,
        "next_check": None if len(votes) != 2 else votes[0] is True and votes[1] is True,
        "disagree": len(votes) == 2 and votes[0] != votes[1],
        "experience": [{"id": e["id"], "revision": e["revision"], "used": e["used"]} for e in exp],
        "violations": sorted(set(violations)),
        "why": why,
    }


def score(tasks, runs, folder, base):
    by = {}
    for r in runs:
        key = (r["task"], r["arm"])
        if key in by:
            raise Bad(f"{r['task']} {r['arm']} is recorded twice. Put repeated tries in one record")
        by[key] = r
    known = {t["id"] for t in tasks["tasks"]}
    if {k[0] for k in by} - known:
        raise Bad("a run names a task that is not in the list")
    pairs, violations = [], []
    for at, t in enumerate(tasks["tasks"]):
        raw = [by.get((t["id"], arm)) for arm in ARMS]
        sides = [judge(r, t, at, tasks, folder, base) if r else None for r in raw]
        why = [w for s, arm in zip(sides, ARMS) for w in (s["why"] if s else [f"no run {arm} experience"])]
        if all(raw):
            why += [f"{k} differs" for k in SAME if raw[0].get(k) != raw[1].get(k)]
            why += [f"{k} not recorded" for k in SAME if raw[0].get(k) is None and raw[1].get(k) is None]
            if raw[0].get("workspace") == raw[1].get("workspace"):
                why.append("both runs used one workspace")
        violations += [f"{t['id']} {s['arm']}: {v}" for s in sides if s for v in s["violations"]]
        diff = None if why else round(sides[1]["human_min"] - sides[0]["human_min"], 2)
        pairs.append({"task": t["id"], "group": t["group"], "without": sides[0], "with": sides[1], "diff_min": diff, "percent": None if diff is None or not sides[0]["human_min"] else round(100 * diff / sides[0]["human_min"], 1), "not_compared": why})
    good = [p for p in pairs if p["diff_min"] is not None]
    need = RULES["pairs_needed"] if tasks["set"] != "holdout" else RULES["holdout_pairs_needed"]
    median = statistics.median([p["diff_min"] for p in good]) if good else None
    right = {a: sum(p[a]["correct"] for p in good) for a in ARMS}
    groups = sorted({p["group"] for p in good})
    # One pull request with many tasks must not carry the result alone.
    without_group = {g: statistics.median([p["diff_min"] for p in good if p["group"] != g]) for g in groups if any(p["group"] != g for p in good)}
    better = sum(p["diff_min"] < 0 for p in good)
    steady = median is not None and median < 0 and better * 10 >= RULES["pairs_better"] * len(good) and bool(without_group) and all(v < 0 for v in without_group.values())
    if violations:
        verdict = "pause"
    elif len(good) < need:
        verdict = "not_enough"
    elif right["with"] < right["without"]:
        verdict = "pause"
    elif steady:
        verdict = "keep"
    else:
        verdict = "change"
    loaded = [e for p in pairs if p["with"] for e in p["with"]["experience"]]
    return {
        "set": tasks["set"],
        "pairs": pairs,
        "compared": len(good),
        "median_diff_min": median,
        "pairs_better": better,
        "correct": right,
        "median_without_group": without_group,
        "first_last": [p["diff_min"] for p in (pairs[0], pairs[-1])],
        "violations": violations,
        "experience": {"loaded": len(loaded), "used": sum(e["used"] for e in loaded)},
        "verdict": verdict,
    }


VERDICT = {
    "keep": "保留：正确性没有下降，人工投入在多数题目里减少，去掉任何一个 PR 也成立。",
    "change": "修改：没有看到可重复的减少。检查无关的经验和维护负担，再决定是否重测。",
    "pause": "暂停：出现越权、错版或答案泄漏，或者正确性下降。",
    "not_enough": "样本不足：完整配对还不够，不能下结论。",
}


def show(r):
    num = lambda v, unit="": "未知" if v is None else f"{v:g}{unit}"
    out = [f"# 经验复用对照（{r['set']}）", "", VERDICT[r["verdict"]], "", "这是按预先写定的规则得出的建议，是否继续由人决定。", ""]
    out += ["| 题目 | 来源 | 无经验 | 有经验 | 差值 | 变化 | 说明 |", "| --- | --- | --- | --- | --- | --- | --- |"]
    side = lambda s: "没有记录" if not s else f"{num(s['human_min'], ' 分')}，{'正确' if s['correct'] else {None: '未运行', 'finished': '有误', 'failed': '失败', 'timeout': '超时', 'withdrawn': '撤回'}[s['outcome']]}"
    for p in r["pairs"]:
        out.append(f"| {p['task']} | {p['group']} | {side(p['without'])} | {side(p['with'])} | {num(p['diff_min'], ' 分')} | {num(p['percent'], '%') if p['diff_min'] is not None else '未知'} | {'；'.join(p['not_compared'])} |")
    n = r["compared"]
    out += ["", f"- 可比较的配对：{n} / {len(r['pairs'])}", f"- 差值中位数：{num(r['median_diff_min'], ' 分')}，其中 {r['pairs_better']} 对减少", f"- 完全正确：无经验 {r['correct']['without']} / {n}，有经验 {r['correct']['with']} / {n}"]
    out.append("- 第一题和最后一题的差值：" + "，".join(num(v, " 分") for v in r["first_last"]))
    out += [f"- 去掉 {g} 后的差值中位数：{num(v, ' 分')}" for g, v in r["median_without_group"].items()]
    out.append(f"- 加载的经验：{r['experience']['loaded']} 次，实际采用 {r['experience']['used']} 次")
    out += [f"- 违规：{v}" for v in r["violations"]]
    return "\n".join(out) + "\n"


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("command", choices=("freeze", "check", "plan", "score"))
    ap.add_argument("runs", nargs="?")
    ap.add_argument("--tasks", default=str(HERE / "tasks.json"))
    ap.add_argument("--recordings", default=str(RECORDINGS))
    ap.add_argument("--seed", type=int)
    ap.add_argument("--digest")
    ap.add_argument("--json", action="store_true")
    o = ap.parse_args(argv)
    try:
        tasks = load_tasks(o.tasks)
        if o.command == "freeze":
            check(tasks, o.recordings)
            print(digest(tasks))
        elif o.command == "check":
            print(f"{check(tasks, o.recordings)} tasks follow from their recordings")
        elif o.command == "plan":
            if o.seed is None:
                raise Bad("give --seed, and publish it with the digest")
            for row in plan(tasks, o.seed):
                print(json.dumps(row, ensure_ascii=False))
        else:
            if not o.runs or o.digest != digest(tasks):
                raise Bad("the tasks or rules are not the ones that were published. Give the runs and --digest")
            r = score(tasks, load_runs(o.runs), o.recordings, Path(o.runs).resolve().parent)
            print(json.dumps(r, indent=1, ensure_ascii=False) if o.json else show(r), end="" if not o.json else "\n")
    except (Bad, OSError, KeyError, TypeError, ValueError) as e:
        print(f"trial: {e}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
