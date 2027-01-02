// App v2 (#170): the organization's work grouped by project. A project is a
// working directory on one host, as the chain records it: organization, host
// address and workspace hash. Names never decide membership, so two
// repositories or Agents with the same name stay apart. Facts only; nothing
// here authorizes an action.
import { bytesToHex } from "@fractalmind-labs/fractalmind-sdk";
import { memberStatus, type Agent, type OkrSnapshot, type OrganizationSnapshot } from "../domain";
import { decisionFacts } from "../v2-model";

export type ProjectRef = { organizationId: string; host: string; workspace: string };
export type Project = ProjectRef & {
  key: string;
  hostName: string | null;
  /** From the chain membership. Whether the host is running is not known here. */
  hostState: "valid" | "invalid" | "unknown";
  agents: Agent[];
  /** Every goal recorded for this workspace, active ones first. */
  goals: OkrSnapshot[];
  current: OkrSnapshot | null;
  /** The current goal's Agent, or the only Agent here. */
  owner: Agent | null;
  /** The last recorded result: a measurement, a finished Run or an acceptance.
   * Connections and heartbeats are not progress. */
  progressAtMs: number | null;
  /** Goal IDs that wait for a person. null: not known now. */
  decisions: string[] | null;
  /** Goals whose Runs or measurements could not be read. */
  incomplete: number;
};
export type ProjectOverview = {
  projects: Project[];
  /** Goals with no recorded workspace (such as drafts). Never guessed. */
  unassigned: OkrSnapshot[];
  unassignedDecisions: number | null;
  /** Sections that could not be read, so the list may be incomplete. */
  missing: ("okrs" | "agents" | "memberships")[];
  /** When the shown records were read from the chain. */
  syncedAtMs: number;
};

const HEX32 = /^[0-9a-f]{64}$/;
const ADDRESS = /^0x[0-9a-f]{64}$/;
export const projectKey = (p: ProjectRef) => `${p.organizationId}/${p.host}/${p.workspace}`;
export const projectRoute = (p: ProjectRef) => `projects/${projectKey(p)}`;
export function projectFromRoute(parts: string[]): ProjectRef | null {
  const [, organizationId, host, workspace] = parts;
  return ADDRESS.test(organizationId ?? "") && ADDRESS.test(host ?? "") && HEX32.test(workspace ?? "")
    ? { organizationId, host, workspace }
    : null;
}

const workspaceOf = (bytes: ArrayLike<number> | null | undefined) =>
  bytes?.length === 32 ? bytesToHex(Uint8Array.from(bytes)) : null;

export function agentProject(agent: Agent): ProjectRef | null {
  const workspace = workspaceOf(agent.workspace_hash);
  return workspace ? { organizationId: agent.org_id, host: agent.host_address, workspace } : null;
}
/** A goal's project comes from its signed agreement: the workspace hash and
 * the host of its membership. Missing either, it has no project. */
export function goalProject(row: OkrSnapshot, snapshot: Pick<OrganizationSnapshot, "memberships">): ProjectRef | null {
  const workspace = workspaceOf(row.okr.workspace_hash);
  const host = snapshot.memberships.value?.find((m) => m.id === row.okr.membership_id)?.host_address;
  return workspace && host ? { organizationId: row.okr.org_id, host, workspace } : null;
}

function progressAt(row: OkrSnapshot) {
  const times = [
    ...(row.observations.value ?? []).map((o) => Number(o.recorded_at_ms)),
    ...(row.executions.value ?? []).filter((e) => e.run.state === 2).map((e) => Number(e.run.updated_at_ms)),
    Number(row.okr.accepted_at_ms),
  ].filter((n) => Number.isFinite(n) && n > 0);
  return times.length ? Math.max(...times) : null;
}

export function projectOverview(snapshot: OrganizationSnapshot, now: bigint, reachable: boolean): ProjectOverview {
  const org = snapshot.organization.objectId;
  const okrs = (snapshot.okrs.value ?? []).filter((r) => r.okr.org_id === org);
  const agents = (snapshot.agents.value ?? []).filter((a) => a.org_id === org && !a.revoked);
  const facts = decisionFacts(snapshot, now, reachable);
  const waiting = facts.unavailable ? null : new Set(facts.items.map((d) => d.row.okr.id));
  const map = new Map<string, Project>();
  const project = (ref: ProjectRef) => {
    const key = projectKey(ref);
    let p = map.get(key);
    if (!p) {
      const host = snapshot.hosts.value?.find((h) => h.address === ref.host);
      const member = host?.current.value;
      p = {
        ...ref,
        key,
        hostName: member?.name?.trim() || host?.history.at(-1)?.name?.trim() || null,
        hostState: !host || host.current.failure ? "unknown" : member && memberStatus(member, now) === "valid" ? "valid" : "invalid",
        agents: [],
        goals: [],
        current: null,
        owner: null,
        progressAtMs: null,
        decisions: waiting && [],
        incomplete: 0,
      };
      map.set(key, p);
    }
    return p;
  };
  for (const agent of agents) {
    const ref = agentProject(agent);
    if (ref) project(ref).agents.push(agent);
  }
  const unassigned: OkrSnapshot[] = [];
  for (const row of okrs) {
    const ref = goalProject(row, snapshot);
    if (!ref) {
      unassigned.push(row);
      continue;
    }
    const p = project(ref);
    p.goals.push(row);
    if (waiting?.has(row.okr.id)) p.decisions!.push(row.okr.id);
    if (!row.executions.value || !row.observations.value) p.incomplete += 1;
    const at = progressAt(row);
    if (at !== null && at > (p.progressAtMs ?? 0)) p.progressAtMs = at;
  }
  for (const p of map.values()) {
    const rank = (r: OkrSnapshot) => (r.okr.state === 1 ? 0 : r.okr.state === 2 ? 1 : r.okr.state === 0 ? 2 : 3);
    p.goals.sort((a, b) => rank(a) - rank(b) || a.okr.priority - b.okr.priority);
    p.current = p.goals.find((r) => r.okr.state === 1) ?? null;
    p.owner =
      agents.find((a) => a.id === p.current?.okr.managed_agent) ?? (!p.current && p.agents.length === 1 ? p.agents[0] : null);
  }
  const projects = [...map.values()].sort(
    (a, b) =>
      (b.decisions?.length ?? 0) - (a.decisions?.length ?? 0) ||
      Number(!!b.current) - Number(!!a.current) ||
      (b.progressAtMs ?? 0) - (a.progressAtMs ?? 0) ||
      a.key.localeCompare(b.key),
  );
  return {
    projects,
    unassigned,
    unassignedDecisions: waiting && unassigned.filter((r) => waiting.has(r.okr.id)).length,
    missing: (["okrs", "agents", "memberships"] as const).filter((k) => !snapshot[k].value),
    syncedAtMs: snapshot.loadedAtMs,
  };
}
