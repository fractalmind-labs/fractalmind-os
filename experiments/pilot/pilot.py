#!/usr/bin/env python3
"""Count the two-week pilot with ten developers (#158).

  pilot.py check RECORDS.jsonl          find records that cannot be counted
  pilot.py score RECORDS.jsonl          report; --json for data

Standard library only. It reads one local file and sends nothing.
"""
import argparse
import json
import re
import statistics
import sys
from datetime import datetime, timedelta
from pathlib import Path

# Fixed before the first participant starts.
GOALS = {"people": 10, "second_week": 5, "minutes_saved": 30, "first_accept": 90, "sample_minutes": 5}
KINDS = {
    "person": {"person", "counted", "quoted", "tools", "projects", "own_host", "device", "network", "app_version", "start"},
    "first": {"person", "path", "opened_at", "started_at", "model_ready_at", "real_work_at", "first_accept_at", "sample_accept_at", "stopped", "note"},
    "case": {"person", "pair", "way", "first", "outcome", "correct", "human_min", "wait_min", "reopened", "cost", "note"},
    "work": {"person", "at", "item", "project", "accepted", "evidence", "by", "human_min", "cost", "tries", "takeover", "experience", "note"},
    "incident": {"person", "at", "what", "note"},
    "interview": {"person", "need", "answer", "basis"},
}
PICK = {
    "tools": ("one", "several"),
    "path": ("app", "terminal"),
    "stopped": ("not_started", "not_paired", "no_funds", "no_model", "install", "other", None),
    "way": ("current", "fractalmind"),
    "outcome": ("finished", "failed", "gave_up", "timeout"),
    "by": ("user", "wake", "rework", "researcher"),
    "takeover": ("yes", "no", "not_available", "no_case"),
    "experience": ("yes", "no", "not_available", "no_case"),
    "what": ("outside_permission", "repeated_effect", "wrong_version_accepted"),
    "need": ("own_host_always_on", "shared_checks"),
    "answer": ("yes", "no", "unsure"),
    "basis": ("did_it", "said_it"),
}
REQUIRED = {
    "person": ("counted", "tools", "start"),
    "first": ("path",),
    "case": ("pair", "way", "outcome"),
    "work": ("at", "item", "project", "accepted", "evidence", "by"),
    "incident": ("at", "what"),
    "interview": ("need", "answer", "basis"),
}
# A record names nobody and no code: the key list stays with the researcher.
PRIVATE = re.compile(r"@|https?://|github\.com|\b(?:gh[pousr]_|sk-|suiprivkey)|\b[\w.-]+/[\w.-]+#\d+|/(?:Users|home)/", re.I)


class Bad(Exception):
    pass


def when(v):
    if v is None:
        return None
    return datetime.strptime(v, "%Y-%m-%dT%H:%M:%SZ")


def number(v):
    return isinstance(v, (int, float)) and not isinstance(v, bool) and v >= 0


def load(path):
    rows = []
    for n, line in enumerate(Path(path).read_text("utf-8").splitlines(), 1):
        if not line.strip():
            continue
        try:
            r = json.loads(line)
            kind = r.pop("kind")
            unknown = set(r) - KINDS[kind]
            if unknown:
                raise Bad(f"unknown field {sorted(unknown)[0]}")
            if not re.fullmatch(r"P\d\d", str(r.get("person"))):
                raise Bad("person must be a number such as P01, never a name")
            for k in REQUIRED[kind]:
                if r.get(k) is None:
                    raise Bad(f"{k} is missing")
            for k, allowed in PICK.items():
                if k in r and r[k] not in allowed:
                    raise Bad(f"{k} must be one of {', '.join(map(str, allowed))}")
            for k, v in r.items():
                if k in ("start", "at") or k.endswith("_at"):
                    when(v)
                if isinstance(v, str) and PRIVATE.search(v):
                    raise Bad(f"{k} holds a link, address, path, repository or key. Use a label")
            for k in ("accepted", "evidence", "counted", "quoted", "correct", "first"):
                if r.get(k) is not None and not isinstance(r[k], bool):
                    raise Bad(f"{k} must be true or false")
            for k in ("human_min", "wait_min", "cost"):
                if r.get(k) is not None and not number(r[k]):
                    raise Bad(f"{k} must be a number, or null when unknown")
        except KeyError as e:
            raise Bad(f"line {n}: unknown or missing kind {e}") from None
        except (Bad, ValueError, AttributeError) as e:
            raise Bad(f"line {n}: {e}") from None
        rows.append({"kind": kind, **r})
    people = {r["person"]: r for r in rows if r["kind"] == "person"}
    if len(people) != sum(r["kind"] == "person" for r in rows):
        raise Bad("a person is listed twice")
    lost = {r["person"] for r in rows} - set(people)
    if lost:
        raise Bad(f"{sorted(lost)[0]} has records but no person line, so there is no consent")
    return people, rows


def ratio(n, d):
    return {"n": n, "of": d, "percent": round(100 * n / d, 1) if d else None}


def middle(values):
    v = [x for x in values if x is not None]
    return {"median": round(statistics.median(v), 1) if v else None, "known": len(v), "unknown": len(values) - len(v)}


def minutes_between(a, b):
    a, b = when(a), when(b)
    return None if a is None or b is None or b < a else (b - a).total_seconds() / 60


def score(people, rows):
    """Everything is counted per person, and only for people who agreed."""
    inside = {p for p, r in people.items() if r["counted"]}
    get = lambda kind: [r for r in rows if r["kind"] == kind and r["person"] in inside]
    firsts = {}
    for r in get("first"):
        if (r["person"], r["path"]) in firsts:
            raise Bad(f"{r['person']} has two first records for one path")
        firsts[(r["person"], r["path"])] = r
    paths = {}
    for path in PICK["path"]:
        f = [r for (_, p), r in firsts.items() if p == path]
        ready = [r for r in f if r.get("model_ready_at") and r.get("real_work_at")]
        paths[path] = {
            "opened": sum(bool(r.get("opened_at")) for r in f),
            "people": len(f),
            "open_to_start_min": middle([minutes_between(r.get("opened_at"), r.get("started_at")) for r in f]),
            "ready_to_accept": ratio(sum(bool(r.get("first_accept_at")) for r in ready), len(ready)),
            "sample_min": middle([minutes_between(r.get("opened_at"), r.get("sample_accept_at")) for r in f]),
            "stopped": {k: sum(r.get("stopped") == k for r in f) for k in PICK["stopped"] if k and any(r.get("stopped") == k for r in f)},
        }

    pairs = {}
    for r in get("case"):
        key = (r["person"], r["pair"])
        if r["way"] in pairs.setdefault(key, {}):
            raise Bad(f"{r['person']} {r['pair']}: two records for one way")
        pairs[key][r["way"]] = r
    whole = {k: v for k, v in pairs.items() if len(v) == 2}
    saved, minutes, per_person = [], [], {}
    for (person, _), v in whole.items():
        a, b = v["current"].get("human_min"), v["fractalmind"].get("human_min")
        if a is None or b is None:
            continue
        minutes.append(b - a)
        if a:
            per_person.setdefault(person, []).append(100 * (a - b) / a)
    # One person with many pairs counts once.
    saved = [statistics.median(v) for v in per_person.values()]
    graded = {k: v for k, v in whole.items() if all(x.get("correct") is not None for x in v.values())}
    correct = {w: ratio(sum(v[w]["correct"] and v[w]["outcome"] == "finished" for v in graded.values()), len(graded)) for w in PICK["way"]}

    seen, results = set(), []
    for r in sorted(get("work"), key=lambda r: r["at"]):
        if r["accepted"] and r["evidence"] and (r["person"], r["item"]) not in seen:
            seen.add((r["person"], r["item"]))
            results.append(r)
    week = lambda r: (when(r["at"]) - when(people[r["person"]]["start"])) // timedelta(days=7) + 1
    weekly = {}
    for w in (1, 2):
        active = {r["person"] for r in get("work") if week(r) == w}
        done = [r for r in results if week(r) == w]
        weekly[w] = {"active": len(active), "results": len(done), "per_person": round(len(done) / len(active), 2) if active else None, "human_min": middle([r.get("human_min") for r in done]), "cost": middle([r.get("cost") for r in done])}
    own = [r for r in results if week(r) == 2 and r["by"] == "user"]
    first_projects = {}
    for r in get("work"):
        if week(r) == 1:
            first_projects.setdefault(r["person"], set()).add(r["project"])
    used = lambda field: {k: len({r["person"] for r in get("work") if r.get(field) == k}) for k in PICK[field]}
    incidents = [{k: r.get(k) for k in ("person", "at", "what")} for r in get("incident")]
    out = {
        "people": {"agreed": len(inside), "declined": len(people) - len(inside), "one_tool": sum(people[p]["tools"] == "one" for p in inside), "several_tools": sum(people[p]["tools"] == "several" for p in inside)},
        "paths": paths,
        "pairs": {"whole": len(whole), "half": len(pairs) - len(whole), "people": len({p for p, _ in whole}), "graded": len(graded), "correct": correct, "minutes_saved_percent": middle(saved), "minutes_change": middle(minutes), "outcomes": {w: {k: sum(r["way"] == w and r["outcome"] == k for r in get("case")) for k in PICK["outcome"]} for w in PICK["way"]}, "reopened": {w: sum(r.get("reopened") or 0 for r in get("case") if r["way"] == w) for w in PICK["way"]}},
        "weeks": weekly,
        "second_week_people": len({r["person"] for r in own}),
        "second_week_new_project": len({r["person"] for r in own if r["project"] not in first_projects.get(r["person"], set())}),
        "by": {k: sum(r["by"] == k for r in results) for k in PICK["by"]},
        "takeover": used("takeover"),
        "experience": used("experience"),
        "needs": {n: {b: {a: sum((r["need"], r["basis"], r["answer"]) == (n, b, a) for r in get("interview")) for a in PICK["answer"]} for b in PICK["basis"]} for n in PICK["need"]},
        "incidents": incidents,
    }
    cut = out["pairs"]["minutes_saved_percent"]["median"]
    both = correct["fractalmind"]["percent"], correct["current"]["percent"]
    gaps = []
    if len(inside) < GOALS["people"]:
        gaps.append(f"同意统计的人只有 {len(inside)} 位，需要 {GOALS['people']} 位")
    if len(per_person) < GOALS["people"]:
        gaps.append(f"有完整用时对照的只有 {len(per_person)} 位")
    if None in both:
        gaps.append("没有盲评过的对照")
    tests = {"second_week": out["second_week_people"] >= GOALS["second_week"], "minutes": cut is not None and cut >= GOALS["minutes_saved"], "correct": None not in both and both[0] >= both[1]}
    out["tests"], out["gaps"] = tests, gaps
    out["verdict"] = "pause" if incidents else "not_enough" if gaps else "expand" if all(tests.values()) else "shrink_or_stop"
    return out


VERDICT = {
    "expand": "建议扩大：三项条件都达到了。",
    "shrink_or_stop": "建议缩减或停止：样本够了，但条件没有全部达到。",
    "pause": "先暂停扩量：出现了越权、重复副作用或错版验收。",
    "not_enough": "样本不足，不能当作通过。",
}


def show(r):
    num = lambda v, unit="": "未知" if v is None else f"{v:g}{unit}"
    part = lambda x: f"{x['n']} / {x['of']}（{num(x['percent'], '%')}）"
    mid = lambda x, unit="": f"{num(x['median'], unit)}（{x['known']} 条已知，{x['unknown']} 条未知）"
    yes = lambda b: "达到" if b else "未达到"
    p, d = r["pairs"], r["people"]
    out = ["# 两周试点结果", "", VERDICT[r["verdict"]], "", "这是按预先写定的条件得出的建议，由人决定。"]
    out += [f"- 缺口：{g}" for g in r["gaps"]] + [f"- {i['at']} {i['person']}：{i['what']}" for i in r["incidents"]]
    out += ["", "## 扩大条件", "", "| 条件 | 结果 | 是否达到 |", "| --- | --- | --- |"]
    out.append(f"| 第二周至少 {GOALS['second_week']} 人主动再验收一项 | {r['second_week_people']} 人 | {yes(r['tests']['second_week'])} |")
    out.append(f"| 人工用时降幅中位数至少 {GOALS['minutes_saved']}% | {mid(p['minutes_saved_percent'], '%')} | {yes(r['tests']['minutes'])} |")
    out.append(f"| 正确率不降低 | 现在 {part(p['correct']['current'])}，FractalMind {part(p['correct']['fractalmind'])} | {yes(r['tests']['correct'])} |")
    out += ["", "## 参与者", "", f"同意统计 {d['agreed']} 人，不同意 {d['declined']} 人。单一工具 {d['one_tool']} 人，多种工具 {d['several_tools']} 人。"]
    for path, name in (("app", "App"), ("terminal", "终端")):
        f = r["paths"][path]
        out += ["", f"## 首次使用：{name}", "", f"- 记录 {f['people']} 人，打开 {f['opened']} 人", f"- 打开到开跑：{mid(f['open_to_start_min'], ' 分')}", f"- 模型可用并开始真实任务后，完成首次验收：{part(f['ready_to_accept'])}" + (f"，目标 {GOALS['first_accept']}%" if path == "app" else "")]
        if path == "app":
            out.append(f"- 打开到示例验收：{mid(f['sample_min'], ' 分')}，目标 {GOALS['sample_minutes']} 分")
        if f["stopped"]:
            out.append("- 没走完的原因：" + "，".join(f"{k} {v} 人" for k, v in f["stopped"].items()))
    out += ["", "## 对照", "", f"- 完整对照 {p['whole']} 对，来自 {p['people']} 人；只有一半的 {p['half']} 对，不比较", f"- 人工分钟变化：{mid(p['minutes_change'], ' 分')}"]
    for w, name in (("current", "现在的做法"), ("fractalmind", "FractalMind")):
        o = p["outcomes"][w]
        out.append(f"- {name}：完成 {o['finished']}，失败 {o['failed']}，放弃 {o['gave_up']}，超时 {o['timeout']}，重开 {p['reopened'][w]} 次")
    out += ["", "## 真实工作", "", "| 周 | 活跃个人组织 | 带证据的验收成果 | 每个组织 | 每项人工分钟 | 每项费用 |", "| --- | --- | --- | --- | --- | --- |"]
    out += [f"| {w} | {x['active']} | {x['results']} | {num(x['per_person'])} | {mid(x['human_min'])} | {mid(x['cost'])} |" for w, x in r["weeks"].items()]
    b = r["by"]
    out += ["", f"- 发起方式：用户 {b['user']}，自动唤醒 {b['wake']}，返工 {b['rework']}，研究者安排 {b['researcher']}", f"- 第二周主动带来另一个项目：{r['second_week_new_project']} 人"]
    for field, name in (("takeover", "接手另一种工具的任务"), ("experience", "沿用确认过的经验")):
        x = r[field]
        out.append(f"- {name}：做过 {x['yes']} 人，没做 {x['no']} 人，功能不可用 {x['not_available']} 人，没有合适任务 {x['no_case']} 人")
    out += ["", "## 访谈", "", "| 需求 | 实际做过 | 只是说想要 |", "| --- | --- | --- |"]
    for n, name in (("own_host_always_on", "自有机器持续在线"), ("shared_checks", "团队共享验证策略")):
        cell = lambda basis: "，".join(f"{w} {r['needs'][n][basis][a]}" for a, w in (("yes", "是"), ("no", "否"), ("unsure", "不确定")))
        out.append(f"| {name} | {cell('did_it')} | {cell('said_it')} |")
    return "\n".join(out) + "\n"


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("command", choices=("check", "score"))
    ap.add_argument("records")
    ap.add_argument("--json", action="store_true")
    o = ap.parse_args(argv)
    try:
        people, rows = load(o.records)
        r = score(people, rows)
    except (Bad, OSError) as e:
        print(f"pilot: {e}", file=sys.stderr)
        return 1
    print(f"{len(rows)} records from {len(people)} people can be counted" if o.command == "check" else json.dumps(r, indent=1, ensure_ascii=False) if o.json else show(r))
    return 0


if __name__ == "__main__":
    sys.exit(main())
