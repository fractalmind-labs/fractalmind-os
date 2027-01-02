// App v2 (#157): what waits for a person, from every source, as one list. The
// workbench, notifications, a project, a goal and a chat all show this list,
// so one request is one entry with one state everywhere. Facts only: each
// entry leads to the original task, where the action checks everything again.
import type { KrPlan } from "../kr-plan";
import { memberStatus, navigation, type OkrSnapshot, type OrganizationSnapshot } from "../domain";
import { directApprovalNeedsAttention, directApprovalStatus, type DirectApprovalQueue } from "../direct-approval-queue";
import { goalPullRequest } from "../ci-report";
import { goalRun, isProgressAsk, type AgentReport, type RequestView } from "../run-receipts";
import { agentProject, goalProject, projectKey } from "./projects";

/** What this device knows beyond the chain snapshot. */
export type Work = {
  /** Each goal's Agent receipts, read on this computer. null: not readable. */
  reports: ReadonlyMap<string, AgentReport | null>;
  /** When the goal's diagnosis was last accepted or returned, on chain. */
  decidedAtMs: ReadonlyMap<string, number>;
  /** Signed one-off requests. null: could not be read. undefined: not yet. */
  approvals: DirectApprovalQueue | null | undefined;
};
export const NO_WORK: Work = { reports: new Map(), decidedAtMs: new Map(), approvals: undefined };

export type TodoKind = "answer" | "approve" | "accept" | "recover";
export type Reason =
  | "input" // the Agent asks for information
  | "action" // the Agent asks to be allowed one thing
  | "signed_request" // a request on the chain beyond standing authority
  | "verify"
  | "acceptance"
  | "report" // a diagnosis to check
  | "claimed" // the Agent says it is done
  | "unknown"
  | "failed"
  | "permission"
  | "budget"
  | "expired"
  | "not_told" // written, but the Agent was not told
  | "no_answer"
  | "session_gone"
  | "contradiction";
export type Blocked = "no_grant" | "not_owner" | "revoked";
export type Todo = {
  /** The same request has the same key wherever it is shown. */
  key: string;
  kind: TodoKind;
  reasons: Reason[];
  okrId: string | null;
  agentId: string | null;
  project: string | null;
  hostName: string | null;
  ownerHuman: string;
  priority: number;
  /** The last thing that is known to have happened, and who says so. */
  fact: { atMs: number | null; source: "chain" | "agent" };
  /** What the person would decide about. */
  basis: { agreementVersion: string | null; kr: number | null; request: string | null; run: string | null };
  /** The Agent's own words. */
  note: string;
  /** Why this device cannot act on it, or null. */
  blocked: Blocked | null;
  to: string;
};
export type Inbox = {
  unavailable: "connection" | "okrs" | null;
  items: Todo[];
  /** Agents whose receipts or requests could not be read: the list may miss some. */
  partial: boolean;
};

const KINDS: TodoKind[] = ["approve", "answer", "recover", "accept"];
/** Sent this long ago without any receipt: worth a look. */
export const NO_ANSWER_MS = 10 * 60_000;

type View = { snapshot: OrganizationSnapshot | null; now: bigint; reachable: boolean; permission?: { approve: boolean; operate: boolean } | null; deviceProfile?: string | null; profile?: { humanId: string } | null; okrTexts?: ReadonlyMap<string, { objective?: string; plans?: readonly KrPlan[] }>; work?: Work | null };

export function inbox(app: View): Inbox {
  const s = app.snapshot;
  if (!app.reachable) return { unavailable: "connection", items: [], partial: false };
  if (!s?.okrs.value) return { unavailable: "okrs", items: [], partial: false };
  const work = app.work ?? NO_WORK;
  const org = s.organization.objectId;
  const found = new Map<string, Todo>();
  let partial = work.approvals === null || !!work.approvals?.unavailableAgents.length;
  const me = app.profile?.humanId;
  const cannot = (row: OkrSnapshot | null, needsOwner: boolean, right: "approve" | "operate"): Blocked | null =>
    app.deviceProfile && !app.permission?.[right] ? "no_grant" : needsOwner && me && row && row.okr.owner_human !== me ? "not_owner" : null;
  const add = (t: Todo) => {
    const same = found.get(t.key);
    if (!same) return void found.set(t.key, t);
    // Two sources for one matter: one entry, with both reasons. The chain's
    // version of what to decide on stays.
    for (const r of t.reasons) if (!same.reasons.includes(r)) same.reasons.push(r);
    if (!same.note) same.note = t.note;
    if ((t.fact.atMs ?? 0) > (same.fact.atMs ?? 0)) same.fact = t.fact;
  };
  for (const row of s.okrs.value) {
    const { okr } = row;
    if (okr.org_id !== org) continue;
    const ref = goalProject(row, s);
    const member = s.memberships.value?.find((m) => m.id === okr.membership_id);
    const base = {
      okrId: okr.id,
      agentId: okr.managed_agent ?? null,
      project: ref && projectKey(ref),
      hostName: member?.name ?? null,
      ownerHuman: okr.owner_human,
      priority: okr.priority,
      note: "",
      to: `okrs/${okr.id}`,
    };
    const nav = navigation(row, s, app.now, app.reachable, app.okrTexts?.get(okr.id)?.plans);
    const runs = row.executions.value ?? [];
    const last = [...runs].sort((a, b) => Number(BigInt(b.run.updated_at_ms) - BigInt(a.run.updated_at_ms)))[0];
    const chain = (kind: TodoKind, reason: Reason, kr: number | null): Todo => ({
      ...base,
      key: `${okr.id}:${kind}`,
      kind,
      reasons: [reason],
      fact: { atMs: last ? Number(last.run.updated_at_ms) : Number(okr.activated_at_ms) || null, source: "chain" },
      basis: { agreementVersion: okr.agreement_version, kr, request: null, run: last?.run.id ?? null },
      to: `okrs/${okr.id}/actions`,
      blocked: cannot(row, kind === "accept", "approve"),
    });
    const next = Number(okr.next_kr);
    if (nav.condition === "verification") add(chain("accept", "verify", next));
    else if (nav.condition === "acceptance") add(chain("accept", "acceptance", null));
    else if (["unknown", "failed", "permission", "budget", "expired"].includes(nav.condition)) add(chain("recover", nav.condition as Reason, null));

    if (okr.state !== 1 || !work.reports.has(okr.id)) continue;
    const report = work.reports.get(okr.id);
    if (!report) {
      partial = true;
      continue;
    }
    const run = goalRun(report, okr.id);
    const views = [run.goal, ...run.instructions].filter((v): v is RequestView => !!v);
    // Only the current agreement's delivery can ask for anything.
    if (run.goal && run.goal.request.agreementVersion !== okr.agreement_version) continue;
    const sentAfter = (atMs: number | null, id: string) => atMs !== null && run.instructions.some((v) => v.request.id !== id && !isProgressAsk(v.request) && v.request.sentAtMs > atMs && v.request.notified !== false);
    for (const v of views) {
      const end = v.receipts.at(-1);
      const at = end?.atMs ?? v.request.sentAtMs;
      const agent = (kind: TodoKind, reason: Reason, perRequest: boolean): Todo => ({
        ...base,
        key: perRequest ? `${okr.id}:${kind}:${v.request.id}` : `${okr.id}:${kind}`,
        kind,
        reasons: [reason],
        note: v.note,
        fact: { atMs: at, source: end ? "agent" : "chain" },
        basis: { agreementVersion: v.request.agreementVersion, kr: null, request: v.request.id, run: null },
        to: `okrs/${okr.id}/${reason === "report" ? "diagnosis" : "agent"}`,
        blocked: cannot(row, kind === "accept", kind === "accept" ? "approve" : "operate"),
      });
      switch (v.stage) {
        case "waiting_input":
          // Answered already: the Agent has the next word.
          if (!sentAfter(at, v.request.id)) add(agent("answer", "input", true));
          break;
        case "waiting_approval":
          if (!sentAfter(at, v.request.id)) add(agent("approve", "action", true));
          break;
        case "claimed_done": {
          if (v !== run.goal && !(goalPullRequest(app.okrTexts?.get(okr.id)?.objective ?? "") && v.receipts.some((r) => r.files?.some((f) => f.path.includes(".fractalmind/reports/"))))) break;
          // Decided since, on any device, or sent back.
          if ((work.decidedAtMs.get(okr.id) ?? 0) >= at || sentAfter(at, v.request.id)) break;
          add(agent("accept", goalPullRequest(app.okrTexts?.get(okr.id)?.objective ?? "") ? "report" : "claimed", false));
          break;
        }
        case "check":
          if (!sentAfter(at, v.request.id)) add(agent("recover", "contradiction", false));
          break;
        case "failed":
          if (!sentAfter(at, v.request.id)) add(agent("recover", "failed", false));
          break;
        case "lost":
          add(agent("recover", "session_gone", false));
          break;
        case "written_only":
          add(agent("recover", "not_told", false));
          break;
        case "send_unknown":
        case "sent_unconfirmed":
          if (report.checkedAtMs - v.request.sentAtMs > NO_ANSWER_MS) add(agent("recover", "no_answer", false));
          break;
      }
    }
  }
  for (const r of work.approvals?.rows ?? []) {
    if (r.message.org_id !== org || !directApprovalNeedsAttention(r, app.now)) continue;
    const ref = agentProject(r.managed);
    const status = directApprovalStatus(r, app.now);
    const member = s.memberships.value?.find((m) => m.id === r.managed.membership_id);
    add({
      key: `approval:${r.approval.id}`,
      kind: status === "pending" ? "approve" : "recover",
      reasons: [status === "pending" ? "signed_request" : "unknown"],
      okrId: null,
      agentId: r.managed.id,
      project: ref && projectKey(ref),
      hostName: member?.name ?? null,
      ownerHuman: r.message.human_id,
      priority: 1,
      fact: { atMs: Number(r.message.created_at_ms), source: "chain" },
      basis: { agreementVersion: null, kr: null, request: r.message.id, run: r.executionId },
      note: "",
      blocked: member && memberStatus(member, app.now) !== "valid" ? "revoked" : cannot(null, false, "approve"),
      to: "governance",
    });
  }
  return {
    unavailable: null,
    partial,
    items: [...found.values()].sort((a, b) => a.priority - b.priority || KINDS.indexOf(a.kind) - KINDS.indexOf(b.kind) || (a.fact.atMs ?? 0) - (b.fact.atMs ?? 0) || a.key.localeCompare(b.key)),
  };
}
