# Routing

FractalBot delivers each message to one agent. Channels are bound to agents in the configuration:

```yaml
agents:
  xiaoyi:
    workspace: ~/xiaoyi-clawd
    runtime: codexApp
    session: 01a15669-badd-7c31-b094-660961b49af7
    channels: [feishu.xiaoyi, telegram.main]
  burry:
    workspace: ~/burry-claw
    runtime: claudeDesktop
    channels: [feishu.burry, telegram.main]
```

- **A dedicated channel** is bound to one agent. Every message on it goes to that agent; here, `feishu.burry` goes to burry.
- **A shared channel** is bound to several agents and must name a `default`. Each message goes to one of them, chosen in this order:
  1. **Mention.** `@burry …` at the start of the text, or `/agent burry …` / `/to burry …`. This applies to one message.
  2. **Pinned chat.** `chats` on the channel pins a chat or group to one agent.
  3. **`/use`.** `/use burry` sends the conversation to burry until `/use` is sent with no name. The choice survives restarts.
  4. **Default.** The channel's `default`.
- **`/who`** shows the current receiver and the agents on the channel.
- **Only bound agents can be chosen.** Naming another agent gets a reply listing the agents that can be chosen.

A channel that no agent receives is a configuration error. FractalBot never forwards a message to a host or agent that is not configured here.

## The prompt

Every runtime receives the same prompt. It starts with the routing context:

- the channel and channel instance;
- the chat, sender and receiving bot (`receiver_id` for Feishu);
- the agent, how it was chosen (`selected_by`) and the envelope ID.

The user's message follows. Messages from senders below full trust are wrapped in `<user_input>` with a security note. Long bodies are written to a file and referenced with `body_mode: file_pointer`.

Agents reply with the `use-fractalbot` skill:

```bash
fractalbot message send --channel feishu --receiver-id cli_xxx --to oc_xxx --text "done"
fractalbot message send --channel telegram --to 123 --agent burry --text "BTC is flat"
```

On a shared channel, `--agent` makes the gateway prefix the text with `[burry]` so people can tell who replied. It also checks that the agent is bound to the channel. For Feishu, `--receiver-id` selects the bot that received the message.

## Runtimes

### Claude Desktop

`runtime: claudeDesktop` writes each delivery to the agent's inbox, `<dataDir>/inbox/<agent>/`. A relay inside the agent's Claude Desktop session moves envelopes into the session over its authenticated messaging socket. Start the relay from the workspace's session start hook:

```json
{
  "hooks": {
    "SessionStart": [{"hooks": [{"type": "command", "command": "fractalbot relay >/dev/null 2>&1 &"}]}]
  }
}
```

- **Which agent.** Without `--agent`, the relay serves the `claudeDesktop` agent whose workspace is the current directory.
- **One relay per inbox.** A second relay exits successfully, saying another one already consumes the inbox.
- **Delivered or invalid envelopes.** Delivered envelopes move to `done/`; unreadable ones move to `failed/`.
- **While the session is closed,** deliveries wait in the inbox.
- **Presence.** `/status` reports the agent `online` while a relay holds its inbox.

The inbox format is specified in [inbox-protocol.md](inbox-protocol.md).

### Codex App

`runtime: codexApp` queues each delivery into the agent's pinned Codex thread with `codex queue --thread <session> --message …`, run in the workspace. Codex's own durable queue holds the message until the thread is free, so an active turn finishes first.

- **Confirmation.** A delivery succeeds only when `codex` confirms the target thread. Its error output is never logged, because it may quote the message.
- **Requirements.** No App debugging port, inbox relay or per-workspace script is needed.
- **Setup.** Find the thread ID in Codex and set it as the agent's `session`. Set `runtimes.codexApp.codex` when `codex` is not on the gateway's PATH.

### DeepSeek Harness Desktop

`runtime: deepseekHarness` uses the private Unix socket exposed by the
`@yubing/dsh-fractalbot-bridge` host plugin. It targets the configured DSH
session directly, including a session that is not visible in the desktop UI.
If the session is generating or compacting, the plugin adds the inbound message
as a normal user `followup`; DSH runs it after the current turn rather than
discarding it.

```yaml
runtimes:
  deepseekHarness:
    bridgeSocket: ~/.dsh/run/fractalbot.sock
agents:
  burry:
    workspace: ~/burry-claw
    runtime: deepseekHarness
    session: session-00000000-0000-0000-0000-000000000000
    channels: [feishu.burry]
```

Mount the plugin in the DSH desktop profile as described in
[`integrations/dsh-fractalbot-bridge/INSTALL.md`](../integrations/dsh-fractalbot-bridge/INSTALL.md).
No `--remote-debugging-port` is needed. FractalBot retries an unavailable
bridge socket for a bounded interval; if it still cannot queue the message, it
reports that failure back to the originating chat. `cdpEndpoint` is an optional
legacy fallback and is used only when the bridge itself is unreachable.
A bridge-backed delivery is only successful once its DSH turn ends; an immediate
failed turn is likewise reported back to the originating chat so the sender can
resend it.
After two consecutive delivery turns fail in under five seconds, or when the
public persistence log falls behind live session events for over five seconds,
the bridge reports degraded health and `/status` shows `degraded` presence.

### agent-manager

`runtime: agentManager` runs the workspace's agent-manager `assign <session>` with the prompt on standard input. The session defaults to `main`. Delivery means agent-manager accepted the task.

- **Script.** `runtimes.agentManager.script` changes the entrypoint (default `.claude/skills/agent-manager/scripts/main.py`).
- **Timeout.** `assignTimeoutSeconds` bounds the assign call.
- **Starting.** `startIfMissing` starts a stopped agent before a schedule is delivered.
- **Busy skip.** Schedules targeting an `agentManager` agent may set `skipIfBusy: true` so scheduled wakeups are skipped while `agent-manager status <session>` reports `busy`, `stuck`, or `blocked`.

### Capabilities

| | claudeDesktop | codexApp | deepseekHarness (bridge) | agentManager |
| --- | --- | --- | --- | --- |
| Durable while the session is closed | yes (inbox) | yes (Codex queue) | no | no |
| Starts work in an idle session | yes | yes | yes | yes |
| Can start a stopped agent | no | no | no | yes |
| Can stop work at process level | no | no | no | yes |
| Waits for terminal outcome | no | no | Assign: background watcher; `heartbeatRun`: yes | yes (`mode: heartbeatRun`) |
| Presence in `/status` | relay running | unknown | bridge health + session | agent-manager status |
| Activity check (`skipIfBusy`) | no | no | no | yes (`agent-manager status`) |

## Multi-provider failover and cross-runtime handoff

An agent may declare an ordered `backends` pool spanning CLI (`agentManager` for `claude`, `codex`, `agy`, etc.) and Desktop (`claudeDesktop`, `codexApp`, `antigravity`, `geminiApp`, `deepseekHarness`) runtimes:

```yaml
agents:
  trinity:
    workspace: ~/trinity-claw
    channels: [slack.main]
    backends:
      - id: claude-cli
        runtime: agentManager
        session: main
        provider: claude
      - id: agy-cli
        runtime: agentManager
        session: agy-main
        provider: antigravity
      - id: codex-cli
        runtime: agentManager
        session: codex-main
        provider: codex
      - id: claude-desktop
        runtime: claudeDesktop
    failover:
      cooldownSeconds: 1800
      transientRetries: 1
      sticky: true
```

- **Sticky routing & cooldowns**: active backend selection and per-backend cooldowns persist in `<dataDir>/state/routes.json` (never modifying `config.yaml` or workspace git files). Quota/auth exhaustion (including parsed reset times) places the failing backend in cooldown and moves to the next healthy slot; brief transient errors retry first to avoid flapping.
- **Anti-split-brain quiesce**: before activating the replacement backend, FractalBot quiesces the outgoing backend (`agentManager` stops the old tmux session; Desktop backends freeze routing).
- **Two-tier memory continuity**:
  1. Gateway thread ledger records both inbound messages and outbound replies per `(channel, chat_id, thread_ts)` (runtime-agnostic, works even for non-Code Claude Desktop).
  2. Each switch writes workspace-readable `memory/handoff/last-switch.md` (with previous CLI transcript pointer in `~/.claude/projects/`, `~/.codex/sessions/`, or `~/.gemini/antigravity-cli/brain/`, read-only `git status`, recent thread turns, and a mandatory "do not blindly replay write side effects" recovery guard) plus `<dataDir>/state/session-history.jsonl`.
- **Zero-restart hot switch**: operators or an Admin Agent can inspect or switch active backends live without restarting the gateway:

```bash
fractalbot route status --agent trinity
fractalbot route switch --agent trinity --to claude-desktop --reason "codex quota exhausted"
fractalbot route cooldown --agent trinity --backend codex-cli --duration 1h --failover
fractalbot route handoff --agent trinity
```

- **Read-only historical session inspection**: operators or an incoming backup agent can list and read historical sessions directly from local CLI transcripts (Claude Code, Codex, Antigravity CLI, Grok CLI), gateway thread ledgers, durable inbox archives, or `memory/handoff/last-switch.json` without needing the gateway process to be running. Output is streamed with bounded memory (supporting large transcripts and multi-megabyte compaction lines) and passed through secret redaction before filtering or display:

```bash
# List all discovered local sessions for an agent
fractalbot session list --agent trinity

# Read recent turns from a specific backend or provider (or active backend by default)
fractalbot session read --agent trinity --backend claude-cli --limit 20

# Extract compaction summaries (e.g. Claude isCompactSummary) for cross-provider recovery
fractalbot session read --agent trinity --backend claude-cli --compacts --limit 1

# Filter by role, keyword, time window, or read gateway thread ledger / handoff / explicit file
fractalbot session read --agent trinity --session 48b4a615 --search "settlement" --since 24h --json
fractalbot session read --agent trinity --source ledger --limit 20
fractalbot session read --agent trinity --source handoff
fractalbot session read --file /path/to/transcript.jsonl --limit 10
```

## Observability

`GET /status` groups by agent. For each agent it lists:

- runtime, workspace, bound channels and presence;
- declared capabilities;
- the last delivery (source, how the agent was chosen, status, envelope and error);
- the agent's schedules.

The `channels` section lists each instance with the following:

- its agents and default;
- whether it is running;
- why it is unavailable (such as a missing secret);
- telemetry.

Secrets are masked in every error.
