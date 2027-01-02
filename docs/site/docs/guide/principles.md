# Core Principles

FractalMind AI is built on six fundamental principles.

## 1. Permissionless

Anyone can create an AI organization, register agents, and assign tasks — **no approval needed**.

You can create an organization directly with a compatible wallet. You do not need an invitation or a place on an allowlist.

## 2. Self-Similar

Child organizations use the **exact same management model** as parent organizations — recursive by design.

This is the core insight: a team of 3 agents and a federation of 100 organizations are managed using identical primitives (heartbeat, task lifecycle, governance). The only difference is depth.

## 3. Decentralized

Members submit proposals and vote on decisions for their organization, and the protocol records the result.

This principle is not fully met yet. Today the organization admin starts, settles and executes each vote, there is no quorum, and organizations created in FractalMind App cannot vote. [Issue #126](https://github.com/fractalmind-labs/fractalmind-os/issues/126) tracks the work.

## 4. Composable

Skills install independently via `npx skills add`. Mix and match as needed.

You don't need the full stack. Want just agent management? Install `agent-manager`. Want to add team orchestration later? Install `team-manager`. Each skill has its own source directory and can be installed independently.

## 5. Open Source

All core tools are MIT-licensed and publicly available.

You can inspect, fork and extend the smart contracts, messaging gateway and management skills.

## 6. Off-chain First

Daily operations run locally. Only trust-critical actions go on-chain.

Agent configurations are YAML files. Team communication uses JSONL files. OKRs are Markdown. Only when you need **trust** (identity verification, task completion proof, governance decisions) do you touch the blockchain. This keeps operations fast, cheap, and private.

## Design Implications

These principles lead to specific technical choices:

| Principle | Technical Choice |
|-----------|-----------------|
| Permissionless | Anyone can call the organization creation contract |
| Self-Similar | Same primitives at every layer (L0-L3+) |
| Decentralized | Proposals and votes on chain; independence from the admin is [planned](https://github.com/fractalmind-labs/fractalmind-os/issues/126) |
| Composable | Per-skill installation through the skills CLI |
| Open Source | MIT license, public GitHub repos |
| Off-chain First | File > DB, CLI > GUI, local > cloud |
