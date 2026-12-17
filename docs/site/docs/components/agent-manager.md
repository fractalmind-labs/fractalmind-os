# agent-manager

> Local agent lifecycle adapter via tmux + Python.

**Source**: [agent-manager-skill](https://github.com/fractalmind-labs/fractalmind-os/tree/main/skills/coordination/agent-manager-skill)
**Language**: Python
**Status**: Stable
**Install**: `npx skills add fractalmind-labs/fractalmind-os --skill agent-manager`

## What It Does

agent-manager is the local execution adapter for individual AI agents:

- **Start/Stop**: Launch agents in tmux sessions
- **Monitor**: Check agent health and status
- **Heartbeat**: Periodic health checks with configurable frequency
- **Schedule**: Cron-based task scheduling
- **Assign**: Give tasks to specific agents

## Key Design

- **Zero server**: Uses tmux sessions, no HTTP API needed
- **File-based config**: Agent definitions in Markdown files with YAML frontmatter
- **Cron-friendly**: Heartbeats and schedules via system crontab
- **Observable**: Attach to any agent session in real-time

## Usage

Follow [Quick Start](/guide/quick-start) to install the skill and configure your worker. Run these commands from the project root. Replace `EMP_0001` with the ID of your configured worker.

```bash
python3 .agents/skills/agent-manager/scripts/main.py doctor --deep
python3 .agents/skills/agent-manager/scripts/main.py list
python3 .agents/skills/agent-manager/scripts/main.py start EMP_0001
python3 .agents/skills/agent-manager/scripts/main.py status EMP_0001
```

When the worker is ready, pass a task over standard input.

```bash
python3 .agents/skills/agent-manager/scripts/main.py assign EMP_0001 <<'TASK'
Review the setup instructions in README.md and suggest one clarification.
TASK
python3 .agents/skills/agent-manager/scripts/main.py monitor EMP_0001 --follow
```

## Agent Configuration

Define each worker in a file such as `agents/EMP_0001.md`. This example uses the Codex CLI.

```markdown
---
name: reviewer
description: Review local project documentation
working_directory: ${REPO_ROOT}
launcher: codex
---

Review files in this project. Ask before editing files or running commands.
```

## Where It Fits

For local-only workflows, agents and operators may invoke agent-manager directly according to local policy. For remote privileged workflows, target envd validates authority first and then invokes the bounded adapter:

```
application -> signed intent -> target envd -> agent-manager -> tmux agent
```

agent-manager does not define protocol capabilities, validate remote authority, or turn relay/channel identity into node control. Its JSON operations must remain typed and bounded; arbitrary remote shell is outside the canonical contract.

## Related Components

- [team-manager](/components/team-manager) — builds on agent-manager for team coordination
- [okr-manager](/components/okr-manager) — integrated via heartbeat
- [fractalbot](/components/fractalbot) — routes messages to agents
