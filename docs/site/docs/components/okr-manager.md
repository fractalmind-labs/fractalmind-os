# okr-manager

> OKR lifecycle management for AI agents.

**Source**: [okr-manager-skill](https://github.com/fractalmind-labs/fractalmind-os/tree/main/skills/coordination/okr-manager-skill)
**Language**: Skill (Markdown-based)
**Status**: Stable
**Install**: `npx skills add fractalmind-labs/fractalmind-os --skill okr-manager`

## What It Does

okr-manager gives AI agents the ability to autonomously manage Objectives and Key Results:

- **Create OKRs**: With quality gates ensuring measurability and accountability
- **Track progress**: Status markers, dependency chains, priority levels
- **Heartbeat audit**: Automatic OKR review during agent heartbeats
- **Report status**: Formatted progress reports for humans

For an organization registered on-chain with FractalMind, `OKR.md` is a versioned projection. Local edits are unsubmitted proposals; an authorized device must explicitly submit them with current version checks. Record baseline/current/target, unit/scale/direction, freshness and evidence. Measured progress, KR verification and final human acceptance are distinct; a file edit cannot grant permission or mark the chain Objective achieved. See the skill's [projection example](https://github.com/fractalmind-labs/fractalmind-os/blob/main/skills/coordination/okr-manager-skill/examples/sui-projection.md).

## Quality Gates

Every OKR must pass quality checks before creation:

- Objective is outcome-oriented (not task-oriented)
- Success criteria are measurable and binary-verifiable
- Each KR has status markers (`PENDING`, `IN PROGRESS`, `COMPLETE`)
- Dependencies between KRs are explicit
- Deliverables are specified
- Priority and owner are assigned

## Usage

Restart your agent session after installation and ask it to use `okr-manager`.

The skill guides the agent through OKR operations:

```markdown
## Create a new OKR

### Objective
Build a complete documentation site for the protocol.

### Key Results
KR1: Architecture docs covering all 9 modules — PENDING
KR2: SDK API reference with examples — PENDING
KR3: Deploy to GitHub Pages — PENDING
```

## Configuration

Supports multiple languages and custom markers:

```yaml
language: en  # or zh, ja
status_markers:
  pending: "PENDING"
  in_progress: "IN PROGRESS"
  complete: "COMPLETE"
priority_markers:
  p0: "P0"
  p1: "P1"
```

## Where It Fits

okr-manager is **independent** — it doesn't depend on other skills but is commonly used with:

- **agent-manager**: OKR review during heartbeat cycles
- **team-manager**: Team-level OKR tracking
- **team-chat**: OKR progress shared via team messages

## Related Components

- [agent-manager](/components/agent-manager) — heartbeat integration
- [team-manager](/components/team-manager) — team-level goals
