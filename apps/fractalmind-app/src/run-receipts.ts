// What is known about work given to an agent-manager Agent (#153). Three
// facts stay apart: the App sent a request, the Agent's session is there, and
// the Agent says it is working. Only the Agent's own receipt moves a request
// past "sent", and a receipt is a claim, not proof.
import type { Execution, OkrSnapshot, OrganizationSnapshot } from "./domain";
import { memberStatus } from "./domain";

export type RequestKind = "goal" | "stop" | "instruction";
export type RequestInfo = { id: string; kind: RequestKind; okrId: string; agreementVersion: string; summary: string };
export type SentRequest = RequestInfo & { sentAtMs: number; notified: boolean | null };
export const RECEIPT_STATES = [
  "accepted",
  "progress",
  "waiting_input",
  "waiting_approval",
  "waiting_dependency",
  "done",
  "failed",
  "stopped",
] as const;
export type ReceiptState = (typeof RECEIPT_STATES)[number];
export type Receipt = {
  line: number;
  request: string;
  state: ReceiptState;
  /** null when missing or impossible; the order of the file still holds. */
  atMs: number | null;
  note: string;
  /** null when the receipt does not say. */
  files: { path: string; present: boolean }[] | null;
  /** Model use it reports for this request so far (#159). */
  usage?: { input: number; output: number; model: string };
  /** What it says it did with the methods sent along (#172). */
  experience?: { id: string; revision: string; used: "applied" | "skipped" | "misfit"; note: string }[];
};
export type AgentReport = { checkedAtMs: number; sessionRunning: boolean | null; requests: SentRequest[]; receipts: Receipt[] };

const HEX32 = /^[0-9a-f]{32}$/;
const SKEW_MS = 5 * 60_000;
const text = (v: unknown, max: number) => (typeof v === "string" ? v.replace(/[\u0000-\u0008\u000b-\u001f\u007f]/g, "").trim().slice(0, max) : "");

async function digestId(parts: string[]) {
  const d = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(JSON.stringify(["fractalmind.request.v1", ...parts]))));
  return [...d.slice(0, 16)].map((b) => b.toString(16).padStart(2, "0")).join("");
}
/** The same goal agreement for the same Agent is always the same request, so
 * a second click, a restart or a cleared cache cannot start it twice. */
export const goalRequestId = (okrId: string, agreementVersion: string, agentId: string) =>
  digestId(["goal", okrId, agreementVersion, agentId]);
/** A chain version is a distinct decision to stop. */
export const stopRequestId = (okrId: string, version: string, agentId: string) => digestId(["stop", okrId, version, agentId]);
export const instructionRequestId = () =>
  [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, "0")).join("");

/** Asking how things stand. It answers no question of the Agent's and is no
 * part of the result. */
export const PROGRESS_ASK = "Report where this goal stands now, in a receipt and HEARTBEAT.md. Start nothing new for this.";
export const isProgressAsk = (r: Pick<RequestInfo, "kind" | "summary">) => r.kind === "instruction" && r.summary === PROGRESS_ASK;

/** How the Agent answers one request; part of every message that carries one. */
export function receiptInstructions(id: string) {
  return [
    `Request ID: ${id}`,
    "Append one JSON line per change to .fractalmind/receipts.jsonl in your Home (never edit earlier lines):",
    `{"request":"${id}","state":"accepted","at":"<ISO time>","note":"<what you did or need>","files":["<result path in your Home>"]}`,
    "States: accepted (before you start), progress, waiting_input, waiting_approval, waiting_dependency, done, failed, stopped.",
    "done needs a note and the result files; use \"files\":[] when there is none. Answer every request ID you are given.",
    "If your tool tells you its model use, add \"usage\":{\"model\":\"<name>\",\"input_tokens\":<n>,\"output_tokens\":<n>} with this request's total so far. Leave it out when unknown; never estimate.",
    "If you already accepted this request ID, do not start it again: append its current state instead.",
  ].join("\n");
}

/** Validates what the native side read. Unknown lines are dropped. */
export function parseReport(raw: unknown): AgentReport {
  const r = raw as Record<string, unknown> | null;
  if (!r || typeof r.checkedAtMs !== "number" || !Array.isArray(r.requests) || !Array.isArray(r.receipts)) throw new Error("invalid_report");
  const checked = r.checkedAtMs;
  const requests = (r.requests as Record<string, unknown>[]).filter(
    (q) =>
      HEX32.test(String(q?.id)) &&
      ["goal", "stop", "instruction"].includes(String(q.kind)) &&
      typeof q.okrId === "string" &&
      typeof q.sentAtMs === "number",
  ) as unknown as SentRequest[];
  const receipts: Receipt[] = [];
  const seen = new Set<string>();
  for (const row of r.receipts as { line?: unknown; value?: Record<string, unknown>; present?: unknown }[]) {
    const v = row?.value;
    if (!v || typeof row.line !== "number" || !HEX32.test(String(v.request)) || !RECEIPT_STATES.includes(v.state as ReceiptState)) continue;
    // The same line twice is one report.
    const same = JSON.stringify([v.request, v.state, v.at, v.note, v.files, v.experience, v.usage]);
    if (seen.has(same)) continue;
    seen.add(same);
    const at = typeof v.at === "string" ? Date.parse(v.at) : NaN;
    const present = Array.isArray(row.present) ? row.present : [];
    const methods = (Array.isArray(v.experience) ? v.experience.slice(0, 10) : []).flatMap((x: any) =>
      x && typeof x.id === "string" && ["applied", "skipped", "misfit"].includes(x.used) ? [{ id: text(x.id, 64), revision: text(String(x.revision ?? ""), 20), used: x.used, note: text(x.note, 500) }] : [],
    );
    const u = v.usage as Record<string, unknown> | undefined;
    const count = (n: unknown): n is number => Number.isSafeInteger(n) && (n as number) >= 0;
    const used = u && count(u.input_tokens) && count(u.output_tokens) ? { input: u.input_tokens, output: u.output_tokens, model: text(u.model, 160) } : null;
    receipts.push({
      line: row.line,
      request: String(v.request),
      state: v.state as ReceiptState,
      atMs: Number.isFinite(at) && at > 0 && at <= checked + SKEW_MS ? at : null,
      note: text(v.note, 500),
      files: Array.isArray(v.files) ? v.files.slice(0, 32).map((f, i) => ({ path: text(f, 300), present: present[i] === true })) : null,
      ...(methods.length ? { experience: methods } : {}),
      ...(used ? { usage: used } : {}),
    });
  }
  receipts.sort((a, b) => a.line - b.line);
  return {
    checkedAtMs: checked,
    sessionRunning: typeof r.sessionRunning === "boolean" ? r.sessionRunning : null,
    requests: requests.map((q) => ({ ...q, summary: text(q.summary, 200), notified: typeof q.notified === "boolean" ? q.notified : null })),
    receipts,
  };
}

export type Stage =
  | "written_only"
  | "send_unknown"
  | "sent_unconfirmed"
  | "accepted"
  | "working"
  | "waiting_input"
  | "waiting_approval"
  | "waiting_dependency"
  | "claimed_done"
  | "failed"
  | "stopped"
  | "lost"
  | "check";
export type CheckReason = "empty_note" | "no_files" | "missing_files" | "missed_instruction" | "done_while_stopping" | "conflicting_end";
export type RequestView = { request: SentRequest; stage: Stage; checks: CheckReason[]; receipts: Receipt[]; note: string };

const TERMINAL: ReceiptState[] = ["done", "failed", "stopped"];

/** One request from its own receipts. Nothing but a receipt with its ID
 * counts, and an end stays an end whatever is written after it. */
export function requestView(request: SentRequest, report: AgentReport): RequestView {
  const receipts = report.receipts.filter((r) => r.request === request.id);
  const view = (stage: Stage, note = "", checks: CheckReason[] = []): RequestView => ({ request, stage, checks, receipts, note });
  const ends = receipts.filter((r) => TERMINAL.includes(r.state));
  if (ends.length) {
    const end = ends[ends.length - 1];
    const checks: CheckReason[] = [];
    if (new Set(ends.map((e) => e.state)).size > 1) checks.push("conflicting_end");
    if (end.state === "done") {
      if (!end.note) checks.push("empty_note");
      if (request.kind === "goal" && end.files === null) checks.push("no_files");
      if (end.files?.some((f) => !f.present)) checks.push("missing_files");
    }
    if (checks.length) return view("check", end.note, checks);
    return view(end.state === "done" ? "claimed_done" : end.state === "failed" ? "failed" : "stopped", end.note);
  }
  if (!receipts.length)
    return view(request.notified === false ? "written_only" : request.notified === null ? "send_unknown" : "sent_unconfirmed");
  // "accepted" written late does not undo progress already reported.
  const moving = receipts.filter((r) => r.state !== "accepted");
  const last = moving[moving.length - 1] ?? receipts[receipts.length - 1];
  if (report.sessionRunning === false) return view("lost", last.note);
  return view(last.state === "progress" ? "working" : (last.state as Stage), last.note);
}

export type StopView = "none" | "waiting" | "session_ended" | "confirmed";
export type Contact = { atMs: number; source: "session" | "receipt" };
export type GoalRun = {
  goal: RequestView | null;
  /** Newest first. */
  instructions: RequestView[];
  stop: RequestView | null;
  /** What is known about the work that had been started. */
  process: StopView;
  lastContact: Contact | null;
  lastProgress: Contact | null;
};

/** The current round of a goal: its latest delivery and what was sent after. */
export function goalRun(report: AgentReport, okrId: string): GoalRun {
  const mine = report.requests.filter((r) => r.okrId === okrId).sort((a, b) => a.sentAtMs - b.sentAtMs);
  const goals = mine.filter((r) => r.kind === "goal");
  const current = goals[goals.length - 1] ?? null;
  const after = mine.filter((r) => !current || r.sentAtMs >= current.sentAtMs);
  const views = after.filter((r) => r.kind === "instruction").map((r) => requestView(r, report));
  const stops = after.filter((r) => r.kind === "stop");
  const stop = stops.length ? requestView(stops[stops.length - 1], report) : null;
  let goal = current ? requestView(current, report) : null;
  const done = goal?.receipts.find((r) => r.state === "done");
  if (goal && done) {
    const extra: CheckReason[] = [];
    // An instruction the Agent got but never answered may be missing from the result.
    if (views.some((v) => !isProgressAsk(v.request) && v.request.notified !== false && !v.receipts.some((r) => TERMINAL.includes(r.state)))) extra.push("missed_instruction");
    // Finished well before the stop was sent is an ordinary result; within a
    // minute their order cannot be told from two clocks.
    if (stop && (done.atMs === null || done.atMs >= stop.request.sentAtMs - 60_000)) extra.push("done_while_stopping");
    if (extra.length) goal = { ...goal, stage: "check", checks: [...goal.checks, ...extra] };
  }
  const stopConfirmed = [goal, stop].some((v) => v?.receipts.some((r) => r.state === "stopped")) || (stop?.receipts.some((r) => r.state === "done") ?? false);
  const process: StopView = !stop ? "none" : stopConfirmed ? "confirmed" : report.sessionRunning === false ? "session_ended" : "waiting";
  const ids = new Set(after.map((r) => r.id));
  const timed = report.receipts.filter((r) => ids.has(r.request) && r.atMs !== null);
  const latest = (rows: Receipt[]): Contact | null =>
    rows.length ? { atMs: Math.max(...rows.map((r) => r.atMs!)), source: "receipt" } : null;
  return {
    goal,
    instructions: views.reverse(),
    stop,
    process,
    lastContact: report.sessionRunning ? { atMs: report.checkedAtMs, source: "session" } : latest(timed),
    // Being there or repeating "accepted" is not progress.
    lastProgress: latest(timed.filter((r) => r.note && (r.state === "progress" || r.state === "done"))),
  };
}

export type Forbidden = "goal_stopped" | "agent_revoked" | "host_revoked" | "expired";
/** Why the chain no longer permits new work on a goal, or null. It says
 * nothing about a process that is already running. */
export function newWorkForbidden(row: OkrSnapshot, snapshot: OrganizationSnapshot, now: bigint): Forbidden | null {
  const { okr } = row;
  if (okr.state !== 1) return "goal_stopped";
  const agent = snapshot.agents.value?.find((a) => a.id === okr.managed_agent);
  const member = snapshot.memberships.value?.find((m) => m.id === okr.membership_id);
  if (agent?.revoked) return "agent_revoked";
  if (member && memberStatus(member, now) !== "valid") return "host_revoked";
  return BigInt(okr.expires_at_ms) <= now ? "expired" : null;
}

/** A chain Run: whether it still holds its reservation, and whether its
 * outcome has to be looked up before anything new is attempted. */
export function runHold(e: Execution): { held: boolean; stopping: boolean; recover: boolean } {
  return {
    held: !e.claim.settled,
    stopping: e.run.state === 1 && e.run.stop_requested,
    recover: e.run.state === 4 && !e.claim.settled,
  };
}
