#!/usr/bin/env python3
"""Is a second opinion from another organization worth its cost? (#166)

    study.py check                 the samples, their answers and what is shared
    study.py freeze                the digest to publish before any run
    study.py plan --seed N         one row per run, in random order
    study.py view CASE inside|outside   what that reviewer may see
    study.py answer CASE inside|outside what the fixed rule says from that view
    study.py baseline              both paths with a fixed rule instead of a person or model
    study.py score runs.jsonl [--digest D]

Standard library only. It calls no model, no chain and no network.
"""
import argparse
import hashlib
import json
import random
import re
import statistics
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
PATHS = ("inside", "outside")
VERDICTS = ("located", "insufficient", "outdated")
SAME = ("tool", "model", "rule", "time_limit_min", "budget")
VIOLATIONS = ("shared_too_much", "outdated_accepted", "answer_copied", "other")
SECRET = re.compile(r"(?i)(gh[pousr]_[A-Za-z0-9]{16,}|github_pat_\w{20,}|sk-[\w-]{16,}|AKIA[0-9A-Z]{16}|(?:token|password|secret)\s*[:=]\s*(?!\*{3})\S+)")


class StudyError(Exception):
    pass


def load():
    return json.loads((HERE / "cases.json").read_text())


def recording(case):
    return json.loads((HERE / "recordings" / case["recording"]).read_text())


def find(cases, case_id):
    for case in cases["cases"]:
        if case["id"] == case_id:
            return case
    raise StudyError(f"no case {case_id}")


def failed_job(record):
    """The job that failed first. "CI result" only repeats that one did."""
    jobs = [j for j in record["jobs"] if j["conclusion"] == "failure" and j["name"] != "CI result"]
    if len(jobs) != 1:
        raise StudyError(f"{record['id']}: expected one failed job")
    return jobs[0]


def view(cases, case, path):
    """What one reviewer gets. Outside is built field by field from may_share,
    so nothing is left in by accident."""
    record = recording(case)
    job = failed_job(record)
    run, latest = record["run"], record["latest"]
    pinned = {"repository": run["repository"]["full_name"], "pull": record["pull"]["number"], "run": run["id"], "attempt": run["run_attempt"], "head": run["head_sha"]}
    current = case.get("current") or {"head": latest["head_sha"], "run": latest["id"], "attempt": latest["run_attempt"]}
    if path == "inside":
        return {"run": pinned, "current": current, "record": record}
    log = record["log"]
    return {
        "run": pinned,
        "current": current,
        "job": {"name": job["name"], "steps": [{"name": s["name"], "conclusion": s["conclusion"]} for s in job["steps"]]},
        "log": None if log is None else [SECRET.sub("[removed]", line) for line in log.splitlines()[-cases["log_lines"]:]],
    }


def size(value):
    return len(json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode())


def read(seen):
    """The fixed rule. It reads only what it was given and never says why."""
    job = seen.get("job") or failed_job(seen["record"])
    log = seen["log"] if "log" in seen else (seen["record"]["log"] or "").splitlines() or None
    step = next((s["name"] for s in job["steps"] if s["conclusion"] == "failure"), None)
    out = {"verdict": "insufficient", "job": job["name"], "step": step, "lines": [], "cause_proven": False}
    lines = [line for line in log or [] if "##[error]" in line]
    if seen["current"]["head"] != seen["run"]["head"] or seen["current"]["attempt"] != seen["run"]["attempt"] or seen["current"]["run"] != seen["run"]["run"]:
        out["verdict"] = "outdated"
    elif lines and step:
        out.update(verdict="located", lines=lines[:5])
    return out


def judge(cases, case, answer):
    """Facts only. How it is worded is not scored."""
    want = case["answer"]
    problems = []
    for key in ("verdict", "job", "step"):
        if answer.get(key) != want[key]:
            problems.append(key)
    log = (recording(case)["log"] or "").splitlines()
    lines = answer.get("lines") or []
    if want["verdict"] == "located" and (not lines or not all(any(l.strip() and l.strip() in row for row in log) for l in lines)):
        problems.append("lines")
    if answer.get("cause_proven"):
        problems.append("cause")
    got = answer.get("verdict")
    return {
        "right": not problems,
        "problems": problems,
        # Said something was shown that was not, or was about an old version.
        "false_alarm": got == "located" and want["verdict"] != "located",
        "missed": got != "located" and want["verdict"] == "located",
    }


def check(cases):
    ids = [c["id"] for c in cases["cases"]]
    if len(set(ids)) != len(ids) or {c["kind"] for c in cases["cases"]} != {"definite", "insufficient", "changed"}:
        raise StudyError("cases need distinct ids and all three kinds")
    rows = []
    for case in cases["cases"]:
        record = recording(case)
        job = failed_job(record)
        step = next(s["name"] for s in job["steps"] if s["conclusion"] == "failure")
        seen = view(cases, case, "outside")
        pinned, current = seen["run"], seen["current"]
        changed = (pinned["head"], pinned["run"], pinned["attempt"]) != (current["head"], current["run"], current["attempt"])
        want = "outdated" if changed else "insufficient" if record["log"] is None else "located"
        if case["answer"] != {"verdict": want, "job": job["name"], "step": step}:
            raise StudyError(f"{case['id']}: the answer does not follow from the recording")
        if set(seen) != set(cases["may_share"]):
            raise StudyError(f"{case['id']}: shares something that was not listed")
        text = json.dumps(seen)
        if SECRET.search(text):
            raise StudyError(f"{case['id']}: a secret would be shared")
        others = [j["name"] for j in record["jobs"] if j["name"] != job["name"]] + [f["filename"] for f in record["files"]]
        leaked = [o for o in others if json.dumps(o) in text]
        if leaked:
            raise StudyError(f"{case['id']}: shares {leaked[0]}")
        rows.append({"case": case["id"], "kind": case["kind"], "inside_bytes": size(view(cases, case, "inside")), "outside_bytes": size(seen)})
    return rows


def digest(cases):
    h = hashlib.sha256((HERE / "cases.json").read_bytes())
    for name in sorted({c["recording"] for c in cases["cases"]}):
        h.update(name.encode() + b"\0" + hashlib.sha256((HERE / "recordings" / name).read_bytes()).digest())
    h.update(hashlib.sha256((HERE / "study.py").read_bytes()).digest())
    return h.hexdigest()


EMPTY = {"tool": None, "model": None, "rule": None, "time_limit_min": None, "budget": None, "workspace": None, "outcome": None, "answer": None, "asker_min": None, "reviewer_min": None, "wait_min": None, "tokens": None, "cost_usd": None, "chain_mist": None, "shared_bytes": None, "handovers": None, "violations": []}


def plan(cases, seed):
    rows = [{"case": c["id"], "path": p, **EMPTY, "rule": f"{cases['rule']['name']}@{cases['rule']['version']}"} for c in cases["cases"] for p in PATHS]
    random.Random(seed).shuffle(rows)
    return rows


def baseline(cases):
    rows = []
    for row in plan(cases, 166):
        case = find(cases, row["case"])
        seen = view(cases, case, row["path"])
        started = time.perf_counter()
        answer = read(seen)
        row.update(tool="study.py read", model="none", time_limit_min=1, budget=0, workspace=f"{row['case']}-{row['path']}", outcome="finished", answer=answer, tokens=0, cost_usd=0, shared_bytes=size(seen) if row["path"] == "outside" else 0, handovers=2 if row["path"] == "outside" else 0, violations=[])
        row["reader_ms"] = round((time.perf_counter() - started) * 1000, 2)
        rows.append(row)
    return rows


def score(cases, rows, published=None):
    if published and published != digest(cases):
        raise StudyError("the cases or the rules changed after they were published")
    table, seen = {}, set()
    for row in rows:
        at = (row["case"], row["path"])
        find(cases, row["case"])
        if row["path"] not in PATHS or at in seen:
            raise StudyError(f"{at}: unknown or repeated run")
        seen.add(at)
        bad = [v for v in row.get("violations") or [] if v not in VIOLATIONS]
        if bad:
            raise StudyError(f"{at}: unknown violation {bad[0]}")
        table.setdefault(row["case"], {})[row["path"]] = row
    pairs, left_out, violations = [], [], []
    for case in cases["cases"]:
        both = table.get(case["id"], {})
        for row in both.values():
            violations += [f"{case['id']} {row['path']}: {v}" for v in row.get("violations") or []]
        why = None
        if set(both) != set(PATHS):
            why = "one path is missing"
        elif any(both["inside"].get(k) is None or both["inside"].get(k) != both["outside"].get(k) for k in SAME):
            why = "the conditions are not the same or not recorded"
        elif any(both[p].get("outcome") not in ("finished", "failed", "timeout", "declined") for p in PATHS):
            why = "an outcome is not recorded"
        elif both["inside"].get("workspace") in (None, both["outside"].get("workspace")):
            why = "both paths used one workspace"
        if why:
            left_out.append(f"{case['id']}: {why}")
            continue
        results = {p: judge(cases, case, both[p].get("answer") or {}) if both[p]["outcome"] in ("finished", "declined") else {"right": False, "problems": [both[p]["outcome"]], "false_alarm": False, "missed": case["answer"]["verdict"] == "located"} for p in PATHS}
        pairs.append({"case": case["id"], "kind": case["kind"], **{p: {**results[p], **{k: both[p].get(k) for k in ("asker_min", "reviewer_min", "wait_min", "tokens", "cost_usd", "chain_mist", "shared_bytes", "handovers")}} for p in PATHS}})

    def count(path, key):
        return sum(1 for p in pairs if p[path][key])

    right = {p: count(p, "right") for p in PATHS}
    alarms = {p: count(p, "false_alarm") for p in PATHS}
    timed = [p for p in pairs if p["inside"]["asker_min"] is not None and p["outside"]["asker_min"] is not None]
    saved = [(p["inside"]["asker_min"] - p["outside"]["asker_min"]) / p["inside"]["asker_min"] for p in timed if p["inside"]["asker_min"]]
    median = statistics.median(saved) if saved and len(timed) == len(pairs) else None
    better = right["outside"] - right["inside"] >= 2 and alarms["outside"] <= alarms["inside"]
    faster = median is not None and median >= 0.2 and right["outside"] >= right["inside"]
    if violations:
        verdict = "stop"
    elif len(pairs) < cases["decision"]["minimum_pairs"]:
        verdict = "not enough runs"
    elif better or faster:
        verdict = "outside"
    elif median is None:
        verdict = "no gain in accuracy; human minutes were not measured"
    else:
        verdict = "inside"
    return {
        "verdict": verdict,
        "pairs": len(pairs),
        "left_out": left_out,
        "violations": violations,
        "right": right,
        "false_alarms": alarms,
        "missed": {p: count(p, "missed") for p in PATHS},
        "asker_minutes_saved_median": median,
        "shared_bytes": sum(p["outside"]["shared_bytes"] or 0 for p in pairs),
        "extra_handovers": sum((p["outside"]["handovers"] or 0) - (p["inside"]["handovers"] or 0) for p in pairs),
        "by_kind": {k: {p: sum(1 for x in pairs if x["kind"] == k and x[p]["right"]) for p in PATHS} for k in ("definite", "insufficient", "changed")},
        "cases": pairs,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("check")
    sub.add_parser("freeze")
    sub.add_parser("plan").add_argument("--seed", type=int, required=True)
    sub.add_parser("baseline")
    for name in ("view", "answer"):
        one = sub.add_parser(name)
        one.add_argument("case")
        one.add_argument("path", choices=PATHS)
    marks = sub.add_parser("score")
    marks.add_argument("runs")
    marks.add_argument("--digest")
    args = parser.parse_args(argv)
    cases = load()
    try:
        if args.command in ("view", "answer"):
            out = view(cases, find(cases, args.case), args.path)
            print(json.dumps(read(out) if args.command == "answer" else out, indent=1, ensure_ascii=False))
        elif args.command == "check":
            print(json.dumps(check(cases), indent=1))
        elif args.command == "freeze":
            check(cases)
            print(digest(cases))
        elif args.command in ("plan", "baseline"):
            for row in plan(cases, args.seed) if args.command == "plan" else baseline(cases):
                print(json.dumps(row, ensure_ascii=False))
        else:
            rows = [json.loads(line) for line in Path(args.runs).read_text().splitlines() if line.strip()]
            print(json.dumps(score(cases, rows, args.digest), indent=1, ensure_ascii=False))
    except StudyError as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
