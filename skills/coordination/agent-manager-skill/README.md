# Agent Manager (agent-manager)

Simple, installation-agnostic agent lifecycle management using **tmux + Python**.

Manage multiple AI agents without running a server, wiring HTTP APIs, or pulling in heavy dependencies.

![agent-manager demo](assets/demo.svg)

## Why agent-manager?

Managing multiple AI agents is deceptively complex:

- Each agent needs its own long-running process
- You need a reliable way to start/stop/monitor them
- Scheduling (cron) should keep working even if you move the skill around

**agent-manager** solves this with a tiny architecture: **tmux sessions + a single Python CLI**.

**Advantages:**

- **Zero dependencies** beyond `tmux` + `python3`
- **Cross-platform** (where tmux runs)
- **Cron-friendly**: `schedule sync` writes crontab entries calling the installed `main.py` by absolute path

## Highlights

- 🚀 Simple agent lifecycle management
- 📅 Scheduled task execution via cron
- 🔧 Installation-agnostic design
- 🎯 Zero dependencies beyond tmux + Python

## Installation

### Via skills CLI (recommended)

```bash
# Run from the project where your agent will use the skill
npx skills add fractalmind-labs/fractalmind-os --skill agent-manager

# Add -g for a user-level install, or replace codex with claude-code
```

### Manual installation

```bash
git clone https://github.com/fractalmind-labs/fractalmind-os.git
cd fractalmind-os/skills/coordination/agent-manager-skill
cp -r agent-manager ~/.claude/skills/agent-manager
```

## Usage

After installation, restart your agent session and ask it to use `agent-manager`.
To inspect the installed skill directly:

```bash
cat .agents/skills/agent-manager/SKILL.md
```

The legacy `.agent/skills/` and `.claude/skills/` locations remain supported.

## Quick Start

```bash
# From your repository root (where `agents/` lives)
cd your-project

# If installed with npx skills:
python3 .agents/skills/agent-manager/scripts/main.py list
# Legacy installations:
python3 .agent/skills/agent-manager/scripts/main.py list
python3 .claude/skills/agent-manager/scripts/main.py list

# If installed (global):
python3 ~/.claude/skills/agent-manager/scripts/main.py list
# (or, if you use `~/.agent/skills/` instead of `~/.claude/skills/`)
python3 ~/.agent/skills/agent-manager/scripts/main.py list

# Sanity check your setup
python3 .agents/skills/agent-manager/scripts/main.py doctor

# Start / monitor / stop
python3 .agents/skills/agent-manager/scripts/main.py start EMP_0001
python3 .agents/skills/agent-manager/scripts/main.py status EMP_0001
python3 .agents/skills/agent-manager/scripts/main.py monitor EMP_0001 --follow
python3 .agents/skills/agent-manager/scripts/main.py stop EMP_0001

# Optional: keep all agents in one shared tmux session (tabs/windows)
python3 .agents/skills/agent-manager/scripts/main.py start EMP_0001 --tmux-layout windows
tmux attach -t agent-manager
# (Optional) Customize the shared session name via: $AGENT_MANAGER_TMUX_GROUP_SESSION

# Optional: isolate tmux names when several workspaces share one tmux server.
# Add `namespace: my-project` to root AGENTS.md frontmatter, or set:
AGENT_MANAGER_NAMESPACE=my-project python3 .agent/skills/agent-manager/scripts/main.py list

# If you want to run the CLI from a cloned copy of this repo:
REPO_ROOT="$PWD/your-project" python3 agent-manager/scripts/main.py doctor
```

### Command Path Parity (Docs Baseline)

To avoid path drift across docs and runbooks, define one CLI alias and reuse it:

```bash
# Installed skill path (pick one that exists in your environment)
CLI="python3 .agents/skills/agent-manager/scripts/main.py"
# CLI="python3 .claude/skills/agent-manager/scripts/main.py"

# If running from a cloned repo (not installed):
# CLI="python3 agent-manager/scripts/main.py"

$CLI doctor
$CLI list
$CLI status EMP_0001
```

## Getting Started

See `examples/getting-started.md` for a 2-minute end-to-end walkthrough.

## Scenario Config Examples

See [examples/agent-configs/README.md](examples/agent-configs/README.md) for six ready-to-adapt agent YAML templates:

- Code review agent
- Documentation generator agent
- Test runner agent
- Deployment assistant agent
- Monitoring and alert agent
- Data analysis agent

## Demo

The screenshot above shows a real run of:

- `list` (see configured agents + status)
- `start` (launches an agent into `tmux`)
- `status` (quick runtime + heartbeat snapshot)
- `monitor` (captures output from the tmux pane)
- `stop` (kills the agent's tmux session)

Want an animated GIF instead? You can record it with tools like `termttogif` (or any terminal recorder) and replace `assets/demo.svg`.

## Path & Repo Root Resolution

- Repo root is resolved in this priority order: `$REPO_ROOT` → git superproject (submodule-safe) → git toplevel → parent-walk fallback.
- `schedule sync` writes crontab entries that call the *installed* `main.py` absolute path (so cron keeps working regardless of where the skill is installed).
- Set a workspace namespace with `namespace: my-project` in root `AGENTS.md` frontmatter or the `AGENT_MANAGER_NAMESPACE` environment variable. The environment variable wins. Namespaced sessions use `my-project--main` and `my-project--agent-emp-0001`; when unset, legacy names are unchanged.

## Skills Resolution

When injecting agent skills into the system prompt, `agent-manager` searches for `SKILL.md` in the following locations (first match wins):

1) `<repo>/.agents/skills/<skill>/SKILL.md`
2) `<repo>/.agent/skills/<skill>/SKILL.md`
3) `<repo>/.claude/skills/<skill>/SKILL.md`
4) `~/.agents/skills/<skill>/SKILL.md`
5) `~/.agent/skills/<skill>/SKILL.md`
6) `~/.claude/skills/<skill>/SKILL.md`

## Documentation

See [agent-manager/SKILL.md](agent-manager/SKILL.md) for complete documentation.

For CLI refactor progress and migration notes, see [agent-manager/docs/cli-modularization-plan.md](agent-manager/docs/cli-modularization-plan.md).
For heartbeat serviceization notes, see [agent-manager/docs/heartbeat-serviceization.md](agent-manager/docs/heartbeat-serviceization.md).

For operational SOPs and failure handling checklists, see [agent-manager/docs/runbook-checklist.md](agent-manager/docs/runbook-checklist.md).
For heartbeat observability and SLO metrics, see [agent-manager/docs/heartbeat-observability.md](agent-manager/docs/heartbeat-observability.md).
For local team-chat skill mounting and team rollout steps, see [docs/team-chat-skill-install.md](docs/team-chat-skill-install.md).

## Testing

```bash
# Full suite
python3 -m unittest discover -s agent-manager/scripts/tests -p 'test_*.py' -v

# Integration matrix suite (with flaky-control retries + artifacts)
python3 agent-manager/scripts/tests/run_integration_suite.py \
  --attempts 2 \
  --pattern 'test_integration_*.py' \
  --artifact-dir .artifacts/integration
```

## Requirements

- Python 3.x
- tmux
- Agents defined under `agents/` (supports `agents/EMP_0001.md` and `agents/EMP_0001/AGENTS.md`)

## Codex Launcher Notes

When using `launcher: codex` with cron schedules, `agent-manager` will best-effort auto-dismiss Codex's first-run/upgrade model selection prompt to keep scheduled jobs non-interactive.

To run an agent's CLI on another machine, add `remote: {ssh: user@host}` to the agent file; `working_directory` is then a path on that host and the tmux session stays local. See "Remote hosts" in `agent-manager/SKILL.md`.

For provider-specific startup overrides, use a flat `launcher_config` mapping in the agent file. Providers adapt the same field differently; for Codex, each entry becomes a `-c key=value` override.

Reserved `main` agents default to the bundled skill prompt at `agent-manager/.codex/main-codex-model.md` when `launcher: codex` is used and no explicit `launcher_config.model_instructions_file` override is provided in the workspace agent config.

## Features

- 🚀 Simple agent lifecycle management (start/stop/monitor)
- 📅 Scheduled task execution via cron (`schedule list`, `schedule sync`, `schedule run`)
- 💓 Heartbeat observability (`heartbeat trace --since/--until`, `heartbeat slo`)
- 🔧 Installation-agnostic (works from any location)
- 🎯 Zero dependencies beyond tmux + Python
- 💡 Dynamic path resolution (submodule-safe repo root detection)

## License

MIT
