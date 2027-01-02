// App v2 (#151): how far the current organization is from its first accepted
// result. Every fact comes from the chain snapshot, so an emptied cache or an
// archived result rebuilds the same answer, and another organization's records
// never count. Nothing here authorizes an action.
import type { KrPlan } from "../kr-plan";
import { memberStatus, navigation, type Agent, type Okr, type OkrSnapshot, type OrganizationSnapshot } from "../domain";

/** Goals made only to try the flow. The marker is part of the immutable chain
 * ID, so every device separates them the same way. Goals created before it
 * existed cannot be told apart and count as real work. */
export const SAMPLE_PREFIX = "sample-";
export const isSample = (okr: Pick<Okr, "logical_id">) => okr.logical_id.startsWith(SAMPLE_PREFIX);

const CONTROLLABLE = new Set(["bounded-process-v1", "agent-manager-v1"]);

/** Accepted by a person on recorded, verified evidence. Archiving keeps these
 * records, so an archived result still counts; archived drafts do not. */
export function acceptedResult(okr: Okr) {
  return (
    (okr.state === 3 || okr.state === 4) &&
    Boolean(okr.acceptance_record) &&
    Boolean(okr.accepted_by_human) &&
    okr.metrics.length > 0 &&
    okr.metrics.every((m) => m.current !== null && m.evidence_id && m.run_id && m.verified && m.verification_id)
  );
}

type Facts = Pick<OrganizationSnapshot, "hosts" | "agents" | "bindings">;
/** An Agent that can be given work now: controllable, and on a host whose
 * current membership and Coordinator binding are valid. null: not readable. */
export function executableAgents(s: Facts, now: bigint): Agent[] | null {
  if (!s.hosts.value || !s.agents.value || !s.bindings.value) return null;
  const out: Agent[] = [];
  let unreadable = false;
  for (const agent of s.agents.value) {
    if (agent.revoked || !agent.control_confirmed || !CONTROLLABLE.has(agent.runtime)) continue;
    const host = s.hosts.value.find((h) => h.address === agent.host_address);
    if (host?.current.failure) {
      unreadable = true;
      continue;
    }
    const member = host?.current.value;
    if (!member || member.id !== agent.membership_id || memberStatus(member, now) !== "valid") continue;
    const binding = s.bindings.value.find((b) => b.id === member.coordinator_binding);
    if (binding && !binding.revoked) out.push(agent);
  }
  return !out.length && unreadable ? null : out;
}

function validHost(s: Facts, now: bigint): boolean | null {
  if (!s.hosts.value) return null;
  if (s.hosts.value.some((h) => h.current.value && memberStatus(h.current.value, now) === "valid")) return true;
  return s.hosts.value.some((h) => h.current.failure) ? null : false;
}

/** One goal's place on the way to acceptance. */
export type GoalStage =
  | "draft"
  | "paused"
  | "assigned" // the agreement is signed; no Run on chain yet
  | "queued"
  | "running"
  | "progress" // measured below target; waiting for the next Run
  | "blocked" // failed, stopped, or an agreement limit was reached
  | "check" // an outcome or a record could not be confirmed
  | "evidence" // a Run succeeded, but no measurement backs it
  | "verify"
  | "accept";
// The furthest goal leads the guide.
const ORDER: GoalStage[] = [
  "draft",
  "paused",
  "blocked",
  "assigned",
  "queued",
  "running",
  "progress",
  "check",
  "evidence",
  "verify",
  "accept",
];

export function goalStage(row: OkrSnapshot, s: OrganizationSnapshot, now: bigint, reachable: boolean, plans?: readonly KrPlan[]): GoalStage {
  const nav = navigation(row, s, now, reachable, plans);
  switch (nav.condition) {
    case "draft":
    case "paused":
    case "queued":
    case "running":
      return nav.condition;
    case "ready":
      return row.executions.value?.length || row.okr.metrics.some((m) => m.current !== null) ? "progress" : "assigned";
    case "measurement":
      return "evidence";
    case "verification":
      return "verify";
    case "acceptance":
      return "accept";
    case "failed":
    case "stopped":
    case "budget":
    case "permission":
    case "expired":
      return "blocked";
    default:
      return "check";
  }
}

export type Phase = "prepare" | "start" | "verify" | "accept" | "done";
export const PHASES: Phase[] = ["prepare", "start", "verify", "accept", "done"];
const PHASE_OF: Record<GoalStage, Phase> = {
  draft: "start",
  paused: "start",
  assigned: "start",
  queued: "start",
  running: "start",
  progress: "start",
  blocked: "start",
  check: "verify",
  evidence: "verify",
  verify: "verify",
  accept: "accept",
};
export type FirstResult = {
  /** "unverified": the records needed to answer were not read. Never shown as
   * a new user. */
  status: "open" | "done" | "unverified";
  phase: Phase;
  host: boolean | null;
  agent: boolean | null;
  /** The real goal nearest to acceptance, and what it waits for. */
  goal: { id: string; stage: GoalStage } | null;
  samples: { total: number; accepted: number };
};

export function firstResult(app: {
  snapshot: OrganizationSnapshot | null;
  now: bigint;
  reachable: boolean;
  okrTexts?: ReadonlyMap<string, { plans?: readonly KrPlan[] }>;
}): FirstResult | null {
  const s = app.snapshot;
  if (!s) return null;
  const orgId = s.organization?.objectId;
  const rows = s.okrs.value?.filter((r) => r.okr.org_id === orgId) ?? null;
  const samples = (rows ?? []).filter((r) => isSample(r.okr));
  const real = (rows ?? []).filter((r) => !isSample(r.okr));
  const agents = executableAgents(s, app.now);
  const base = {
    host: validHost(s, app.now),
    agent: agents && agents.length > 0,
    samples: { total: samples.length, accepted: samples.filter((r) => acceptedResult(r.okr)).length },
  };
  // History is enough: later host or Agent changes do not undo a result.
  if (real.some((r) => acceptedResult(r.okr))) return { ...base, status: "done", phase: "done", goal: null };
  // An achieved goal without its records is unconfirmed, not a result; an
  // archived one without a result is no longer on the way to it.
  const goal =
    real
      .filter((r) => r.okr.state !== 4)
      .map((r) => ({ id: r.okr.id, stage: r.okr.state === 3 ? ("check" as const) : goalStage(r, s, app.now, app.reachable, app.okrTexts?.get(r.okr.id)?.plans) }))
      .sort((a, b) => ORDER.indexOf(b.stage) - ORDER.indexOf(a.stage))[0] ?? null;
  // A draft or paused goal needs a host and an Agent before it can go on.
  const waiting = !goal || goal.stage === "draft" || goal.stage === "paused";
  if (!rows || !app.reachable || (waiting && (base.host === null || base.agent === null)))
    return { ...base, status: "unverified", phase: goal ? PHASE_OF[goal.stage] : "prepare", goal };
  const ready = base.host && base.agent;
  return { ...base, status: "open", phase: waiting ? (ready ? "start" : "prepare") : PHASE_OF[goal.stage], goal };
}
