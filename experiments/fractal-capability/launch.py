#!/usr/bin/env python3
"""Runs one configuration with Claude Code, agent-manager and team-manager.

    bench.py run TASK CONFIG --launcher "python3 .../launch.py --model MODEL"

The top Agent is the same command in all three configurations. In a team and in
a nested organization it also gets agents/ and teams/ files and the two
managers, with a tmux server of its own. Needs tmux and a signed-in `claude`.
"""
import argparse
import json
import os
import shlex
import signal
import subprocess
import sys
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
SKILLS = HERE.parents[1] / "skills" / "coordination"
SKILL_DIRS = {"agent-manager": SKILLS / "agent-manager-skill" / "agent-manager", "team-manager": SKILLS / "team-manager-skill" / "team-manager"}
FLAGS = ["--dangerously-skip-permissions", "--disallowedTools", "WebSearch,WebFetch"]


def organization(config, root, workspace, model, launcher):
    """The agents/ and teams/ files of one configuration. Returns the top Agent's id."""
    (root / "agents").mkdir(parents=True)
    (root / "teams").mkdir()
    skills = root / ".agents" / "skills"
    skills.mkdir(parents=True)
    for name, at in SKILL_DIRS.items():
        (skills / name).symlink_to(at)
    for member in config["members"]:
        args = "".join(f"  - {json.dumps(a)}\n" for a in ["--model", model, *FLAGS])
        (root / "agents" / f"{member['id']}.md").write_text(
            f"---\nname: {member['name']}\ndescription: {member['role']}\nworking_directory: {workspace}\nlauncher: {launcher}\nlauncher_args:\n{args}---\n\n{member['duty']}\n"
        )
    for team in config.get("teams", []):
        rows = "".join(f"  - employee_id: {m}\n    role: {'lead' if m == team['lead'] else 'member'}\n" for m in team["members"])
        (root / "teams" / f"{team['name']}.md").write_text(
            f"---\nname: {team['name']}\ndescription: {team['name']}\nlead_agent: {team['lead']}\nmembers:\n{rows}working_directory: {workspace}\n---\n\nThe lead splits the work, members do their part, the lead checks the whole.\n"
        )
    return config["top"]


def usage(home, workspace, seen=None):
    """Every model turn whose working directory is this workspace, whichever
    Agent made it. A turn written twice counts once."""
    turns, workspace = {}, os.path.realpath(workspace)
    for path in Path(home).glob("projects/**/*.jsonl"):
        for line in path.read_text(errors="replace").splitlines():
            try:
                entry = json.loads(line)
            except ValueError:
                continue
            at = os.path.realpath(entry.get("cwd") or "/")
            message = entry.get("message") or {}
            if (at == workspace or at.startswith(workspace + os.sep)) and isinstance(message, dict) and message.get("usage"):
                turns[message.get("id") or entry.get("uuid")] = (message.get("model"), message["usage"])
    kinds = ("input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens", "output_tokens")
    by_kind = {k: sum(int(u.get(k) or 0) for _, u in turns.values()) for k in kinds}
    return {"tokens": by_kind["input_tokens"] + by_kind["cache_creation_input_tokens"] + by_kind["output_tokens"], "by_kind": by_kind, "models": sorted({m for m, _ in turns.values() if m}), "turns": len(turns)}


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--model", required=True)
    parser.add_argument("--claude", default="claude")
    parser.add_argument("--poll", type=float, default=10)
    args = parser.parse_args()
    config = json.loads((HERE / "configs.json").read_text())["configs"][os.environ["BENCH_CONFIG"]]
    workspace, limit = Path(os.environ["BENCH_WORKSPACE"]), int(os.environ["BENCH_TOKENS"])
    home = Path(os.environ.get("CLAUDE_CONFIG_DIR") or Path.home() / ".claude")
    failure = None
    with tempfile.TemporaryDirectory(prefix="bench-org-") as tmp:
        root = Path(tmp) / "org"
        env = dict(os.environ)
        text = Path(os.environ["BENCH_PROMPT"]).read_text()
        if config["agents"] > 1:
            organization(config, root, workspace, args.model, args.claude)
            # Its own tmux server, so that two runs cannot reach each other.
            (Path(tmp) / "tmux").mkdir(mode=0o700)
            env.update(REPO_ROOT=str(root), TMUX_TMPDIR=str(Path(tmp) / "tmux"))
            env.pop("TMUX", None)
            text += f"\nManagers: python3 {SKILL_DIRS['agent-manager']}/scripts/main.py and python3 {SKILL_DIRS['team-manager']}/scripts/main.py, both with --help.\n"
        for name in ("BENCH_USAGE", "BENCH_PROMPT", "BENCH_TASK"):
            env.pop(name, None)
        command = [*shlex.split(args.claude), "-p", "--model", args.model, *FLAGS]
        top = subprocess.Popen(command, cwd=workspace, env=env, stdin=subprocess.PIPE, text=True, start_new_session=True)

        def stop(*_):
            try:
                os.killpg(top.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            if config["agents"] > 1:
                subprocess.run(["tmux", "kill-server"], env=env, capture_output=True, check=False)

        signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))
        deadline = time.time() + int(os.environ["BENCH_SECONDS"])
        try:
            top.stdin.write(text)
            top.stdin.close()
            while top.poll() is None:
                if usage(home, workspace)["tokens"] > limit:
                    failure = "over_budget"
                    break
                if time.time() > deadline:
                    failure = "timeout"
                    break
                time.sleep(args.poll)
        finally:
            stop()
        top.wait()
    spent = usage(home, workspace)
    version = subprocess.run([*shlex.split(args.claude), "--version"], capture_output=True, text=True, check=False).stdout.strip()
    Path(os.environ["BENCH_USAGE"]).write_text(json.dumps({**spent, "model": args.model, "tool": version, "interventions": 0, "failure": failure, "skills": "this repository"}))
    return 0 if failure or top.returncode == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
