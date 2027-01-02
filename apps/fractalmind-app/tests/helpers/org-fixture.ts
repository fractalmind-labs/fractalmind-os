// One organization's chain snapshot for view-model and view tests: a valid
// host and Agent, and goals built from overrides.
import type { Agent, Execution, OkrSnapshot, OrganizationSnapshot } from "../../src/domain";

export const hex = (n: string) => `0x${n.repeat(64).slice(0, 64)}`;
export const ORG = hex("a");
export const NOW = 1_000_000n;
const HOST = hex("b");

export const member = (over: Record<string, unknown> = {}) => ({
  id: hex("c"),
  org_id: ORG,
  name: "mac-mini",
  host_address: HOST,
  coordinator_binding: hex("d"),
  version: "1",
  revoked: false,
  expires_at_ms: "9000000",
  ...over,
});
export const agent = (over: Record<string, unknown> = {}) =>
  ({
    id: hex("e"),
    org_id: ORG,
    membership_id: hex("c"),
    host_address: HOST,
    runtime: "agent-manager-v1",
    instance_id: "tmux-1",
    control_confirmed: true,
    revoked: false,
    version: "1",
    workspace_hash: Array(32).fill(1),
    ...over,
  }) as unknown as Agent;
export const metric = (over: Record<string, unknown> = {}) => ({
  baseline: "0",
  target: "10",
  weight: "1",
  max_age_ms: "500000",
  current: null,
  sampled_at_ms: "0",
  run_id: null,
  evidence_id: null,
  verified: false,
  verification_id: null,
  ...over,
});
/** A metric a person could verify, or has. */
export const measured = (over: Record<string, unknown> = {}) =>
  metric({ current: "10", sampled_at_ms: "900000", run_id: hex("1"), evidence_id: hex("2"), ...over });
export const verified = () => measured({ verified: true, verification_id: hex("3") });

export const run = (state: number, settled = true) =>
  ({
    run: { id: hex("1"), state, updated_at_ms: "900000", expires_at_ms: "9000000", stop_requested: false, scope: "control" },
    claim: { settled, spent: "1", reserved: "1" },
    contract: { agreement_version: "1", kr_index: "0" },
  }) as unknown as Execution;

let sequence = 0;
export function goal(over: Record<string, unknown> = {}, executions: Execution[] | null = []): OkrSnapshot {
  sequence += 1;
  return {
    okr: {
      id: `0x${sequence.toString(16).padStart(64, "0")}`,
      org_id: ORG,
      logical_id: `00000000-0000-4000-8000-${sequence.toString(16).padStart(12, "0")}`,
      state: 1,
      version: "1",
      agreement_version: "1",
      priority: 1,
      deadline_ms: "9000000",
      metrics: [metric()],
      next_kr: "0",
      managed_agent: hex("e"),
      managed_version: "1",
      membership_id: hex("c"),
      membership_version: "1",
      budget_asset: "TOOL_CALLS",
      budget_limit: "20",
      expires_at_ms: "9000000",
      acceptance_record: null,
      accepted_by_human: null,
      accepted_at_ms: "0",
      activated_at_ms: "1",
      ...over,
    } as unknown as OkrSnapshot["okr"],
    budget: { value: { asset: "TOOL_CALLS", spent: 0n, reserved: 0n } },
    executions: { value: executions },
    observations: { value: [] },
  };
}
export const accepted = (over: Record<string, unknown> = {}) =>
  goal({ state: 3, metrics: [verified()], next_kr: "1", acceptance_record: hex("4"), accepted_by_human: hex("5"), accepted_at_ms: "950000", ...over });

export function snapshot(okrs: OkrSnapshot[] | null, over: Record<string, unknown> = {}): OrganizationSnapshot {
  const m = member();
  return {
    organization: { objectId: ORG, name: "Test", isActive: true },
    clockMs: NOW,
    loadedAtMs: 0,
    okrs: { value: okrs },
    memberships: { value: [m] },
    agents: { value: [agent()] },
    bindings: { value: [{ id: hex("d"), org_id: ORG, revoked: false }] },
    hosts: { value: [{ address: HOST, history: [m], current: { value: m } }] },
    ...over,
  } as unknown as OrganizationSnapshot;
}
