# team-manager

> Multi-agent team orchestration with lead-based coordination.

**Source**: [team-manager-skill](https://github.com/fractalmind-labs/fractalmind-os/tree/main/skills/coordination/team-manager-skill)
**Language**: Python
**Status**: Stable
**Install**: `npx skills add fractalmind-labs/fractalmind-os --skill team-manager`

## What It Does

team-manager is the **L1 management layer** — it coordinates multiple agents working together:

- **Team creation**: Define teams with a lead and members
- **Lead-based coordination**: One agent coordinates the rest
- **Task assignment**: Distribute work across team members
- **Progress monitoring**: Track team-level task completion
- **Visual workflows**: Define workflows with Mermaid diagrams

## Key Design

- **Lead pattern**: Every team has a lead agent who makes assignment decisions
- **Depends on agent-manager**: Uses agent-manager for individual agent operations
- **Team files**: Markdown with YAML frontmatter in `teams/*.md`
- **Workflow-driven**: Mermaid diagrams define task flow

## Usage

First follow [Quick Start](/guide/quick-start) for `agent-manager`. Create two worker files with different names in `agents/EMP_0001.md` and `agents/EMP_0002.md`. Check that both appear in the worker list.

Install Team Manager in the same project. Its team file reader needs PyYAML. Use an existing Python environment or create a local one.

```bash
npx skills add fractalmind-labs/fractalmind-os --skill team-manager
python3 -m venv .venv
source .venv/bin/activate
python3 -m pip install pyyaml
```

Create and inspect the team. Pass the member IDs as separate arguments, including the lead. These commands work with stopped workers.

```bash
python3 .agents/skills/team-manager/scripts/main.py create code-review \
  --lead EMP_0001 --members EMP_0001 EMP_0002
python3 .agents/skills/team-manager/scripts/main.py show code-review
python3 .agents/skills/team-manager/scripts/main.py status code-review
```

Review the workflow in `teams/code-review.md`. Once both workers are running and ready, send the task on standard input.

```bash
python3 .agents/skills/team-manager/scripts/main.py assign code-review <<'TASK'
Review the setup instructions in README.md. Report any missing prerequisites.
TASK
```

## Where It Fits

```
agent-manager (L0: individual agents)
       │
       ▼
team-manager (L1: team coordination)
       │
       ├── team-chat (async messaging between members)
       └── okr-manager (team-level goal tracking)
```

## Related Components

- [agent-manager](/components/agent-manager) — dependency for agent operations
- [team-chat](/components/team-chat) — messaging between team members
- [okr-manager](/components/okr-manager) — team-level OKR tracking
