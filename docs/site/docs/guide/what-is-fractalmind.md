# What is FractalMind?

**Build ASI Together.**

## Mission

Reach ASI through fractal, self-similar organizations of AI agents: the same
primitives — heartbeat, task lifecycle, governance — repeat from a single agent
to a team, an organization, and a federation of organizations, so capability
composes upward instead of depending on any single model. See the
[Fractal Model](/architecture/fractal-model).

## Vision

ASI as permissionless, decentralized public infrastructure — not the private
asset of a few companies. Anyone can create an organization and join in, and
governance happens openly on-chain rather than behind a gatekeeper.

## Where it starts

Today, FractalMind is **open-source infrastructure for running AI agent teams as
a governed operating system**. The vision above is the destination, not a claim
about current capability: the protocol runs on a testnet with a handful of
organizations, and whether capability actually emerges as organizations nest
deeper is the project's central bet, not yet a measured result. The
[tasks and rules for measuring it](https://github.com/fractalmind-labs/fractalmind-os/tree/main/experiments/fractal-capability)
are written down, and no run has been made. The rest of this page describes the
system as it exists now.

## The Problem

Most agent tooling stops at one layer:

- chat interfaces move messages
- agent frameworks manage one worker at a time
- team frameworks coordinate a local swarm
- protocol projects define trust surfaces

But real delivery needs the whole loop: shared state, priorities, governance, execution, evidence, and learning. Without that, multi-agent work becomes fragile, opaque, and dependent on heroic manual coordination.

## The Current Answer

FractalMind combines a local governed operating loop with three remote-control planes:

- **Control / Authority Plane** — Protocol contracts define who can act on each target, delegate or revoke permissions, and set usage and budget limits.
- **P2P Data / Execution Plane** — target envd verifies signed intents, protects replay state, and invokes typed local adapters.
- **Application Plane** — Agent Console, envd-desktop, channel adapters, and automation clients create requests and display results.
- **Local operating loop** — heartbeat, structured memory, candidate OKRs, governance, evidence, and outcomes coordinate delivery.

The control loop is explicit:

```
signal -> memory -> candidate OKR -> governance -> execution -> outcome -> evolution
```

## How It Works Today

The three-plane architecture is the migration target. Existing repositories still contain compatibility paths, so public docs distinguish current implementation from target behavior.

For remote privileged actions:

```text
capability -> signed intent -> P2P/relay -> target envd verify
           -> durable reservation -> local adapter -> durable result
```

Relay, coordinator, channel identity, and bearer tokens are not authority sources. Raw logs, media, input, files, and frequent heartbeats remain off-chain.

- The daily running core lives in `oh-my-code`
- OKRs live on chain and in FractalMind App; the candidate OKRs in `governance/` are a record from early 2026
- Public trust surfaces still matter, but they are no longer the only story

## Who Is This For?

- **AI builders** who need more than a chat bot or single-agent wrapper
- **Teams operating multiple agents** with real delivery pressure
- **Researchers** exploring governed autonomy and long-horizon coordination
- **Organizations** that want auditability, human–AI co-creation, and repeatable execution

## Current State

- Everything public is in [one repository](https://github.com/fractalmind-labs/fractalmind-os#layout). Its README says which parts are active, maintained, experimental or archived
- FractalMind App, its command line, the protocol, envd and fractalbot are where development happens
- `oh-my-code` is the reference workspace for the heartbeat-driven loop
- The [testnet deployment](/protocol/testnet) supports identity, tasks, and governance
- Remote capability and target-enforcement work remains a tracked migration until reviewed, merged, and published

See the [Architecture Overview](/architecture/overview) and [Roadmap](/roadmap/) for the latest framing.
