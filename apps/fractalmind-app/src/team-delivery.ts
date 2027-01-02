// One patch, made by one Agent and checked by another, for one person who
// stays responsible (#165). The chain's Runs say who did what; the person's
// decisions are revisions of one encrypted record. The state is worked out
// from both each time, so a restart, another device, a repeated message or a
// late report cannot change what came first or what was checked.
import { bytesToHex, type DirectRequest } from "@fractalmind-labs/fractalmind-sdk";
import type { Agent, Okr } from "./domain";
import type { Review } from "./diagnosis-review";
import type { LedgerHistory } from "./record-ledger";
import { GO_FORMAT, parseRepair, validRepairPath, type RepairReport } from "./repair";

export const DELIVERY_SCHEMA = "fractalmind.team-delivery.v1";
export const REVIEW_SCHEMA = "fractalmind.repair-review.v1";
export type Item = { id: string; check: string; paths?: string[] };
export type Plan = {
  id: string;
  okrId: string;
  agreementVersion: string;
  /** The goal's owner. Handing work out never changes this. */
  lead: string;
  executor: string;
  reviewer: string;
  repository: string;
  base: string;
  diagnosis: string;
  /** Where the first version may change files. */
  paths: string[];
  /** Where any version may. Rework can widen up to here and no further. */
  allowed: string[];
  items: Item[];
  rule: { name: string; version: number };
  limits: { versions: number; tries: number; calls: number; deadlineMs: number };
};
export type Role = "make" | "check";
export type Failure = { id: string; result: "failed" | "not_run"; detail: string; files: string[] };
export type Decision =
  | { kind: "start" }
  | { kind: "rework"; version: number; patchHash: string; reviewRun: string; failures: Failure[]; reason: string; paths: string[] }
  | { kind: "accept"; version: number; patchHash: string; reviewRun: string; tree: string; note: string }
  /** Another Agent takes a part. Only ever said by the person. */
  | { kind: "handover"; role: Role; to: string; reason: string }
  | { kind: "stop"; reason: string };
export type Entry = { decision: Decision; atMs: number; recordId: string; revision: string };

/** One signed request and its Run, as the chain has them. */
export type Step = {
  role: Role;
  version: number;
  attempt: number;
  /** Which Agent ran it, from the Run and not from the report. */
  agent: string;
  run: string | null;
  /** The Run's state; null while the message has no Run. */
  state: number | null;
  sentAtMs: number;
  endedAtMs: number | null;
  /** After this the request can no longer start. */
  deadlineMs: number;
  calls: number;
  body: string | null;
};
export type Checked = {
  status: "passed" | "failed" | "incomplete" | "blocked";
  reason: string;
  tree: string;
  items: { id: string; check: string; result: "passed" | "failed" | "not_run"; detail: string; files: string[] }[];
  environment: { os: string; arch: string; go: string; git: string };
  changed: string[];
  gaps: string[];
};
export class TeamDeliveryError extends Error {
  constructor(readonly code: "invalid_plan" | "invalid_report" | "other_version" | "not_allowed" | "invalid_history") {
    super(code);
  }
}

const ID = /^0x[0-9a-f]{64}$/;
const HASH = /^[0-9a-f]{64}$/;
const SHA = /^[0-9a-f]{40}$/;
const NAME = /^[a-z0-9][a-z0-9._-]{0,63}$/;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const HIDDEN = /[\u0000-\u0008\u000b-\u001f\u007f\u200e\u200f\u202a-\u202e\u2066-\u2069]/g;
/** Steps each request may take. A check takes two and one for each item. */
export const MAKE_CALLS = 30;
export const checkCalls = (plan: Pick<Plan, "items">) => plan.items.length + 2;
const within = (p: string, roots: readonly string[]) => roots.some((r) => p === r || p.startsWith(`${r}/`));
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export function validPlan(p: Plan): Plan {
  const paths = (list: unknown, max: number) => Array.isArray(list) && list.length > 0 && list.length <= max && new Set(list).size === list.length && list.every((x) => typeof x === "string" && validRepairPath(x));
  const int = (v: unknown, min: number, max: number) => typeof v === "number" && Number.isInteger(v) && v >= min && v <= max;
  const named = Array.isArray(p?.items) ? [...new Set(p.items.flatMap((i) => i?.paths ?? []))] : [];
  if (
    !p ||
    !UUID.test(p.id) ||
    ![p.okrId, p.lead, p.executor, p.reviewer, p.diagnosis].every((x) => ID.test(x)) ||
    !/^[1-9][0-9]{0,19}$/.test(p.agreementVersion) ||
    // The maker's word about its own patch is not a check.
    p.executor === p.reviewer ||
    !/^[A-Za-z0-9][A-Za-z0-9-]{0,38}\/[A-Za-z0-9._-]{1,100}$/.test(p.repository) ||
    !SHA.test(p.base) ||
    !paths(p.paths, 16) ||
    !paths(p.allowed, 16) ||
    !p.paths.every((x) => within(x, p.allowed)) ||
    !Array.isArray(p.items) ||
    p.items.length < 1 ||
    p.items.length > 16 ||
    new Set(p.items.map((i) => i.id)).size !== p.items.length ||
    !p.items.every((i) => NAME.test(i.id) && NAME.test(i.check) && (i.paths === undefined ? ![GO_FORMAT, "scope"].includes(i.check) : paths(i.paths, 16))) ||
    named.length < 1 ||
    named.length > 16 ||
    !NAME.test(p.rule?.name) ||
    !int(p.rule.version, 1, 1_000_000) ||
    !int(p.limits?.versions, 1, 5) ||
    !int(p.limits.tries, 1, 3) ||
    !int(p.limits.calls, MAKE_CALLS + checkCalls(p), 1000) ||
    !int(p.limits.deadlineMs, 1, Number.MAX_SAFE_INTEGER)
  )
    throw new TeamDeliveryError("invalid_plan");
  return p;
}
/** What every patch of this kind is checked for. */
export const standardItems = (allowed: string[], formatted: string[]): Item[] => [
  { id: "applies", check: "applies" },
  { id: "scope", check: "scope", paths: allowed },
  { id: "format", check: GO_FORMAT, paths: formatted },
];

export type Unfit = "missing" | "revoked" | "not_confirmed" | "not_enforced" | "same_agent";
/** Whether an Agent can take a part. An Agent's own claims are never asked. */
export function unfit(agents: readonly Agent[] | null | undefined, id: string, other?: string): Unfit | null {
  const a = agents?.find((x) => x.id === id);
  return !a ? "missing" : a.revoked ? "revoked" : !a.control_confirmed ? "not_confirmed" : a.runtime !== "bounded-process-v1" ? "not_enforced" : id === other ? "same_agent" : null;
}

/** Everyone who was given this part, in order. The last one has it now. */
export const assigned = (plan: Plan, entries: readonly Entry[], role: Role): string[] => [role === "make" ? plan.executor : plan.reviewer, ...entries.flatMap((e) => (e.decision.kind === "handover" && e.decision.role === role ? [e.decision.to] : []))];

/** The same step always has the same message token. Sending twice finds the
 * first request instead of starting another round. */
export async function stepToken(plan: Plan, step: Pick<Step, "role" | "agent" | "version" | "attempt">): Promise<string> {
  const bytes = new TextEncoder().encode(JSON.stringify([DELIVERY_SCHEMA, plan.id, step.role, step.agent, step.version, step.attempt]));
  const hex = bytesToHex(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)));
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20, 32)].join("-");
}
const place = (plan: Plan, p: string) => `github.com/${plan.repository}@${plan.base}/${p}`;
export function makeRequest(plan: Plan, version: number, paths: string[], returned?: Extract<Decision, { kind: "rework" }>): DirectRequest {
  const items = returned?.failures.map((f) => `${f.id}: ${f.detail}`).join("; ");
  return {
    message: returned ? `Version ${version}. Version ${returned.version} (patch ${returned.patchHash}) was returned. ${returned.reason} Failed: ${items}. Check: ${returned.reviewRun}.`.slice(0, 1200) : `Version ${version}. Put the Go files at these paths in gofmt's format.`,
    task: JSON.stringify({ kind: "repair_patch", type: GO_FORMAT, repository: plan.repository, base_sha: plan.base, paths }),
    bounds: { paths: { "repair.patch": paths.map((p) => place(plan, p)) }, max_calls: String(MAKE_CALLS) },
  };
}
const MAX_PATCH = 12 * 1024;
export function checkRequest(plan: Plan, version: number, patch: { hash: string; text: string }): DirectRequest {
  const named = [...new Set(plan.items.flatMap((i) => i.paths ?? []))];
  return {
    message: `Check version ${version} against rule ${plan.rule.name}@${plan.rule.version}.`,
    task: JSON.stringify({ kind: "repair_review", repository: plan.repository, base_sha: plan.base, version, patch_sha256: patch.hash, patch: patch.text, rule: plan.rule, items: plan.items }),
    bounds: { paths: { "repair.review": named.map((p) => place(plan, p)) }, max_calls: String(checkCalls(plan)) },
  };
}
/** A signed task holds 16 KiB, and the patch has to fit with the rest. */
export function fits(plan: Plan, version: number, patch: { hash: string; text: string | null }): patch is { hash: string; text: string } {
  return !!patch.text && new TextEncoder().encode(patch.text).length <= MAX_PATCH && new TextEncoder().encode(checkRequest(plan, version, patch as { hash: string; text: string }).task!).length <= 16384;
}

/** Strict: the report must be about this patch, base, rule and these items. */
export function parseCheck(body: string, plan: Plan, version: number, patchHash: string): Checked {
  let out: Checked;
  let about: unknown[];
  try {
    const v = JSON.parse(body);
    const text = (x: unknown, max: number) => {
      if (typeof x !== "string" || x.length > max) throw new Error();
      return x.replace(HIDDEN, "");
    };
    const list = (x: unknown, max: number): any[] => {
      if (!Array.isArray(x) || x.length > max) throw new Error();
      return x;
    };
    if (v.schema !== REVIEW_SCHEMA || !["passed", "failed", "incomplete", "blocked"].includes(v.status)) throw new Error();
    about = [v.task.repository, v.task.base_sha, v.task.version, v.task.patch_sha256, v.task.rule, list(v.task.items, 16).map((i) => ({ id: i.id, check: i.check, ...(i.paths ? { paths: i.paths } : {}) }))];
    out = {
      status: v.status,
      reason: text(v.reason ?? "", 64),
      tree: text(v.tree ?? "", 40),
      items: list(v.items, 16).map((i) => {
        if (!["passed", "failed", "not_run"].includes(i.result)) throw new Error();
        return { id: text(i.id, 64), check: text(i.check, 64), result: i.result, detail: text(i.detail, 500), files: list(i.files ?? [], 20).map((f) => text(f, 512)) };
      }),
      environment: { os: text(v.environment.os, 64), arch: text(v.environment.arch, 64), go: text(v.environment.go, 64), git: text(v.environment.git, 64) },
      changed: list(v.changed, 50).map((f) => text(f, 512)),
      gaps: list(v.gaps, 16).map((g) => text(g, 500)),
    };
  } catch {
    throw new TeamDeliveryError("invalid_report");
  }
  if (!same(about, [plan.repository, plan.base, version, patchHash, plan.rule, plan.items.map((i) => ({ id: i.id, check: i.check, ...(i.paths ? { paths: i.paths } : {}) }))])) throw new TeamDeliveryError("other_version");
  // The word at the top has to follow from the items below it.
  const r = out.items.map((i) => i.result);
  const should = r.includes("failed") ? "failed" : r.includes("not_run") ? "incomplete" : "passed";
  if (out.status === "blocked" ? r.length > 0 : out.status !== should || !same(out.items.map((i) => [i.id, i.check]), plan.items.map((i) => [i.id, i.check])) || (out.status === "passed" && !SHA.test(out.tree))) throw new TeamDeliveryError("invalid_report");
  return out;
}

export type Need =
  | "reviewer_unfit"
  | "executor_unfit"
  | "make_failed"
  | "nothing_changed"
  | "outcome_unknown"
  | "patch_too_long"
  | "check_not_possible"
  | "checks_disagree"
  | "reviewer_lost"
  | "executor_lost"
  | "versions_used"
  | "calls_used"
  | "deadline"
  | "not_active"
  | "report_refused";
export type Version = {
  n: number;
  paths: string[];
  patch: RepairReport["patch"];
  files: RepairReport["files"];
  make: Step | null;
  checks: { step: Step; result: Checked | null; refused: string | null }[];
  decision: Entry | null;
};
export type State = {
  phase: "make" | "making" | "check" | "checking" | "rework" | "accept" | "person" | "accepted" | "stopped";
  need: Need | null;
  versions: Version[];
  /** The next signed request, when one is due. */
  next: { role: Role; agent: string; version: number; attempt: number; paths: string[] } | null;
  executor: string;
  reviewer: string;
  /** Of the version that failed: what the person is asked to send back. */
  failures: Failure[];
  calls: number;
};
type Facts = { okr?: Pick<Okr, "state" | "agreement_version">; unfit: (agent: string, role: Role) => Unfit | null; nowMs: number };

const finished = (s: Step) => s.state === 2 || s.state === 3 || s.state === 5;
/** It can neither start nor is it running. */
const lost = (s: Step, nowMs: number) => s.state === 3 || s.state === 5 || ((s.state === null || s.state === 0) && nowMs >= s.deadlineMs);

export function deliveryState(plan: Plan, entries: readonly Entry[], steps: readonly Step[], facts: Facts): State {
  const calls = steps.reduce((n, s) => n + s.calls, 0);
  const versions: Version[] = [];
  const who = { make: assigned(plan, entries, "make"), check: assigned(plan, entries, "check") };
  const now = { make: who.make.at(-1)!, check: who.check.at(-1)! };
  const out = (phase: State["phase"], more: Partial<State> = {}): State => ({ phase, need: null, versions, next: null, failures: [], calls, executor: now.make, reviewer: now.check, ...more });
  const person = (need: Need, more: Partial<State> = {}) => out("person", { need, ...more });
  const due = (role: Role, version: number, paths: string[]): State => {
    const attempt = of(role, version).filter((s) => s.agent === now[role]).length + 1;
    if (facts.unfit(now[role], role)) return person(role === "make" ? "executor_unfit" : "reviewer_unfit");
    if (facts.okr && (facts.okr.state !== 1 || facts.okr.agreement_version !== plan.agreementVersion)) return person("not_active");
    if (facts.nowMs >= plan.limits.deadlineMs) return person("deadline");
    if (calls + (role === "make" ? MAKE_CALLS : checkCalls(plan)) > plan.limits.calls) return person("calls_used");
    return out(role, { next: { role, agent: now[role], version, attempt, paths } });
  };
  // By who was given the part first, then by attempt. An Agent that was never
  // given the part has no say, whatever it sends.
  const of = (role: Role, version: number) =>
    steps.filter((s) => s.role === role && s.version === version && who[role].includes(s.agent)).sort((a, b) => who[role].indexOf(a.agent) - who[role].indexOf(b.agent) || a.attempt - b.attempt);
  const again = (s: Step) => s.agent !== now[s.role] || s.attempt < plan.limits.tries;
  // Saved but not sent yet: the same request goes on until it expires.
  const unsent = (s: Step) => s.state === null && s.agent === now[s.role] && facts.nowMs < s.deadlineMs;
  const resume = (s: Step, paths: string[]) => out(s.role, { next: { role: s.role, agent: s.agent, version: s.version, attempt: s.attempt, paths } });
  const closing = entries.find((e) => e.decision.kind === "stop");

  let paths = plan.paths;
  for (let n = 1; ; n++) {
    const makes = of("make", n);
    const v: Version = { n, paths, patch: null, files: [], make: makes.at(-1) ?? null, checks: [], decision: null };
    versions.push(v);
    const halt = (s: State): State => (closing ? out("stopped") : s);
    const m = v.make;
    if (!m) return halt(due("make", n, paths));
    if (m.agent !== now.make && !finished(m)) return halt(due("make", n, paths));
    if (m.state === 4) return halt(person("outcome_unknown"));
    if (lost(m, facts.nowMs)) return halt(again(m) ? due("make", n, paths) : person(m.state === 3 ? "make_failed" : "executor_lost"));
    if (unsent(m)) return halt(resume(m, paths));
    if (!finished(m)) return halt(out("making"));
    let report: RepairReport;
    try {
      report = parseRepair(m.body ?? "", { repository: plan.repository, base: plan.base, paths, kind: GO_FORMAT });
    } catch {
      return halt(person("report_refused"));
    }
    if (report.status === "no_change") return halt(person("nothing_changed"));
    if (report.status !== "patched" || !report.patch) return halt(person("make_failed"));
    v.patch = report.patch;
    v.files = report.files;

    for (const step of of("check", n)) {
      const row: Version["checks"][number] = { step, result: null, refused: null };
      if (finished(step) && step.body)
        try {
          row.result = parseCheck(step.body, plan, n, report.patch.hash);
        } catch (e) {
          row.refused = e instanceof TeamDeliveryError ? e.code : "invalid_report";
        }
      v.checks.push(row);
    }
    v.decision = entries.find((e) => (e.decision.kind === "rework" || e.decision.kind === "accept") && e.decision.version === n && e.decision.patchHash === report.patch!.hash) ?? null;
    // What the person decided stands. A report that comes in later for the same
    // version is kept with it and changes nothing.
    if (v.decision?.decision.kind === "accept") return out("accepted");
    if (v.decision?.decision.kind === "rework") {
      paths = v.decision.decision.paths;
      continue;
    }

    const verdicts = v.checks.flatMap((c) => (c.result && c.result.status !== "blocked" ? [c.result] : []));
    const last = v.checks.at(-1);
    if (new Set(verdicts.map((r) => r.status)).size > 1) return halt(person("checks_disagree"));
    const verdict = verdicts.at(-1);
    if (verdict?.status === "passed") return halt(out("accept"));
    if (verdict) {
      const failures = verdict.items.filter((i) => i.result !== "passed").map((i) => ({ id: i.id, result: i.result as Failure["result"], detail: i.detail, files: i.files }));
      // Another patch cannot supply a check that nobody here can run.
      if (verdict.status === "incomplete") return halt(person("check_not_possible", { failures }));
      if (n >= plan.limits.versions) return halt(person("versions_used", { failures }));
      if (facts.nowMs >= plan.limits.deadlineMs) return halt(person("deadline", { failures }));
      if (calls + MAKE_CALLS + checkCalls(plan) > plan.limits.calls) return halt(person("calls_used", { failures }));
      return halt(out("rework", { failures }));
    }
    if (!fits(plan, n, report.patch)) return halt(person("patch_too_long"));
    if (!last) return halt(due("check", n, paths));
    const given = last.step.agent !== now.check;
    if (last.refused === "invalid_report" && !given) return halt(person("report_refused"));
    if (last.step.state === 4) return halt(person("outcome_unknown"));
    // Waiting for one Agent stops once the part was given to another.
    if (given || last.refused || last.result?.status === "blocked" || lost(last.step, facts.nowMs)) return halt(again(last.step) ? due("check", n, paths) : person("reviewer_lost"));
    return halt(unsent(last.step) ? resume(last.step, paths) : out("checking"));
  }
}

/** The patch to check next, with its text. */
export const patchOf = (s: State) => s.versions.at(-1)?.patch ?? null;

/** What sending a failed version back says and allows. The person may change
 * the reason and the paths; the paths stay inside what was first allowed. */
export function rework(plan: Plan, state: State, reason: string, paths?: string[]): Extract<Decision, { kind: "rework" }> {
  const v = state.versions.at(-1);
  const check = v?.checks.find((c) => c.result?.status === "failed");
  if (state.phase !== "rework" || !v?.patch || !check?.step.run) throw new TeamDeliveryError("not_allowed");
  const next = paths ?? suggestedRework(plan, state);
  if (!reason.trim() || reason.length > 500 || !next.length || next.length > 16 || new Set(next).size !== next.length || !next.every((p) => validRepairPath(p) && within(p, plan.allowed))) throw new TeamDeliveryError("not_allowed");
  return { kind: "rework", version: v.n, patchHash: v.patch.hash, reviewRun: check.step.run, failures: state.failures, reason: reason.trim(), paths: next };
}
/** The version's own paths and the files that failed, if they are allowed. */
export function suggestedRework(plan: Plan, state: State): string[] {
  const had = state.versions.at(-1)?.paths ?? plan.paths;
  const more = [...new Set(state.failures.flatMap((f) => f.files))].filter((f) => within(f, plan.allowed) && !within(f, had));
  return [...had, ...more].slice(0, 16);
}
export function accept(state: State, note: string): Extract<Decision, { kind: "accept" }> {
  const v = state.versions.at(-1);
  const check = v?.checks.filter((c) => c.result?.status === "passed").at(-1);
  if (state.phase !== "accept" || !v?.patch || !check?.step.run || note.length > 1000) throw new TeamDeliveryError("not_allowed");
  return { kind: "accept", version: v.n, patchHash: v.patch.hash, reviewRun: check.step.run, tree: check.result!.tree, note: note.trim() };
}

/** Gives a part to another Agent while its work is not in. What is already
 * there stays: a patch keeps its maker, a verdict keeps counting. */
export function handOver(plan: Plan, state: State, role: Role, to: string, reason: string, unfit: Unfit | null): Extract<Decision, { kind: "handover" }> {
  const v = state.versions.at(-1);
  const done = ["accepted", "stopped", "accept"].includes(state.phase) || (role === "make" ? !!v?.patch && state.phase !== "rework" : !!v?.checks.some((c) => c.result && c.result.status !== "blocked") && state.phase !== "rework");
  if (done || unfit || !ID.test(to) || to === state.executor || to === state.reviewer || !reason.trim() || reason.length > 500) throw new TeamDeliveryError("not_allowed");
  return { kind: "handover", role, to, reason: reason.trim() };
}

export const deliveryLogicalId = (okr: Pick<Okr, "logical_id">, review: Pick<Review, "recordId">) => `okr-${okr.logical_id}-delivery-${review.recordId.slice(2, 18)}`;
export type Saved = { schema: typeof DELIVERY_SCHEMA; plan: Plan; decision: Decision };
/** Oldest first. The plan is fixed by the first revision; a later revision
 * with another plan, or by anyone but the lead, makes the record unusable. */
export function parseDelivery(history: LedgerHistory, okr: Pick<Okr, "id" | "owner_human">): { plan: Plan; entries: Entry[] } | null {
  if (!history.entries.length) return null;
  if (history.truncated) throw new TeamDeliveryError("invalid_history");
  let plan: Plan | null = null;
  const entries: Entry[] = [];
  try {
    for (const e of [...history.entries].reverse()) {
      const v = e.value as Saved;
      const d = v?.decision;
      if (v?.schema !== DELIVERY_SCHEMA || v.plan.okrId !== okr.id || v.plan.lead !== okr.owner_human || e.writerHuman !== v.plan.lead) throw new Error();
      plan ??= validPlan(v.plan);
      const fixed = (x: { version: number; patchHash: string; reviewRun: string }) => Number.isInteger(x.version) && HASH.test(x.patchHash) && ID.test(x.reviewRun);
      const closed = entries.some((x) => x.decision.kind === "accept" || x.decision.kind === "stop");
      const ok =
        same(v.plan, plan) &&
        !closed &&
        (entries.length === 0
          ? d.kind === "start"
          : d.kind === "rework"
            ? fixed(d) && d.version < plan!.limits.versions && typeof d.reason === "string" && Array.isArray(d.failures) && Array.isArray(d.paths) && d.paths.length > 0 && d.paths.every((p) => validRepairPath(p) && within(p, plan!.allowed)) && !entries.some((x) => x.decision.kind === "rework" && x.decision.version >= d.version)
            : d.kind === "accept"
              ? fixed(d) && SHA.test(d.tree) && typeof d.note === "string"
              : d.kind === "handover"
                ? ["make", "check"].includes(d.role) && ID.test(d.to) && typeof d.reason === "string" && !([...assigned(plan, entries, "make"), ...assigned(plan, entries, "check")].includes(d.to))
                : d.kind === "stop" && typeof d.reason === "string");
      if (!ok) throw new Error();
      entries.push({ decision: d, atMs: e.createdAtMs, recordId: e.recordId, revision: e.revision });
    }
  } catch {
    throw new TeamDeliveryError("invalid_history");
  }
  return { plan: plan!, entries };
}

/** Everything that happened, in the order the chain has it. */
export type Event = { atMs: number; step: Step } | { atMs: number; entry: Entry };
/** The state after each event. A repeated event changes nothing, and the end
 * does not depend on the order in which the Runs are read. */
export function replay(plan: Plan, events: readonly Event[], unfit: Facts["unfit"] = () => null): State[] {
  const steps = new Map<string, Step>();
  const entries = new Map<string, Entry>();
  return events.map((e) => {
    if ("step" in e) {
      const key = `${e.step.role}:${e.step.agent}:${e.step.version}:${e.step.attempt}`;
      const had = steps.get(key);
      // A Run never goes back, so an older reading of it is not news.
      if (!had || (e.step.state ?? -1) >= (had.state ?? -1)) steps.set(key, e.step);
    } else entries.set(e.entry.recordId, e.entry);
    return deliveryState(plan, [...entries.values()].sort((a, b) => Number(BigInt(a.revision) - BigInt(b.revision))), [...steps.values()], { unfit, nowMs: e.atMs });
  });
}
