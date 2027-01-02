// One patch from an accepted diagnosis (#164). Accepting a diagnosis starts
// nothing; this asks again, for one repository, one commit and named paths.
// The patch is made by this computer's envd in a throwaway copy. It is not an
// on-chain run, signs nothing and reaches no remote.
import { bytesToHex } from "@fractalmind-labs/fractalmind-sdk";
import type { Okr } from "./domain";
import type { CiReport } from "./ci-report";
import type { Outdated, Review } from "./diagnosis-review";

export const REPAIR_SCHEMA = "fractalmind.repair.v1";
/** What this computer can enforce. Any other repair can only be advised on. */
export const GO_FORMAT = "go-format";
export type RepairRequest = { repository: string; clone: string; base: string; paths: string[]; kind: typeof GO_FORMAT };
export type RepairCheck = { name: string; result: "passed" | "failed" | "not_run"; detail: string };
export type RepairReport = {
  status: "patched" | "no_change" | "advice_only" | "blocked";
  reason: string;
  repository: string;
  base: string;
  paths: string[];
  kind: string;
  patch: { hash: string; bytes: number; text: string | null } | null;
  files: { path: string; before: string; after: string }[];
  checks: RepairCheck[];
  gaps: string[];
  copy: string | null;
  calls: number;
  endedAtMs: number;
};
/** A repair this device asked for, kept to find its copy again. */
export type KeptRepair = { reviewRecord: string; copy: string; request: Omit<RepairRequest, "clone">; atMs: number };

const SHA = /^[0-9a-f]{40}$/;
const HASH = /^[0-9a-f]{64}$/;
const COPY = /^(?:0x[0-9a-f]{64}|local-[0-9a-f]{16})$/;
// Left-to-right marks and control characters could make a path or a line read as another.
const HIDDEN = /[\u0000-\u0008\u000b-\u001f\u007f\u200e\u200f\u202a-\u202e\u2066-\u2069]/;

/** envd's own rule for a path. It checks again; this explains sooner. */
export function validRepairPath(p: string) {
  return (
    !!p &&
    p !== "." &&
    new TextEncoder().encode(p).length <= 512 &&
    !/[\\:,"\t\r\n]/.test(p) &&
    !HIDDEN.test(p) &&
    p.split("/").every((s) => !!s && s !== "." && s !== ".." && s.toLowerCase() !== ".git" && !s.startsWith("-") && !/[. ]$/.test(s))
  );
}

/** What kind of repair a report calls for. null: nothing this computer can
 * enforce, so an Agent may only advise. */
export function repairKind(report: CiReport): typeof GO_FORMAT | null {
  const lines = report.evidence.flatMap((e) => e.lines);
  return report.status === "located" && lines.some((l) => /\bgofmt\b/.test(l)) ? GO_FORMAT : null;
}
/** The files the log names, under the folder in the job's name. A person
 * confirms or changes them: a log's paths are often relative to another folder. */
export function suggestedPaths(report: CiReport): string[] {
  const folder = /\(([A-Za-z0-9._/-]+)\)\s*$/.exec(report.failure?.job ?? "")?.[1] ?? "";
  const named = report.evidence.flatMap((e) => e.lines).map((l) => l.replace(/^\S+Z /, "").trim()).filter((l) => /^[A-Za-z0-9._/-]+\.go$/.test(l));
  return [...new Set(named.map((n) => (folder && !n.startsWith(`${folder}/`) ? `${folder}/${n}` : n)))].filter(validRepairPath).slice(0, 16);
}

export type Obstacle = "not_accepted" | "not_owner" | "not_active" | "expired" | "outdated" | "unsupported";
/** Why a repair cannot start from this review now. */
export function repairObstacles(input: { review: Review; okr: Pick<Okr, "state" | "expires_at_ms" | "deadline_ms">; owner: boolean; outdated: Outdated[]; nowMs: number }): Obstacle[] {
  const { review, okr, owner, outdated, nowMs } = input;
  const out: Obstacle[] = [];
  if (review.decision.decision !== "accepted") out.push("not_accepted");
  if (!owner) out.push("not_owner");
  if (okr.state !== 1) out.push("not_active");
  const until = [okr.expires_at_ms, okr.deadline_ms].map(Number).filter((n) => n > 0);
  if (until.some((n) => nowMs >= n)) out.push("expired");
  // Not being able to read GitHub counts too: the source may have moved.
  if (outdated.length) out.push("outdated");
  if (!repairKind(review.report)) out.push("unsupported");
  return out;
}

export class RepairError extends Error {
  constructor(
    readonly code: "invalid_request" | "invalid_report" | "other_repair" | "patch_changed",
  ) {
    super(code);
  }
}
/** The request a person confirmed, tied to the commit the diagnosis is about. */
export function repairRequest(review: Review, clone: string, paths: string[]): RepairRequest {
  const kind = repairKind(review.report);
  const clean = [...new Set(paths.map((p) => p.trim().replace(/^\.\//, "").replace(/\/+$/, "")).filter(Boolean))];
  const at = clone.trim();
  if (!kind || review.decision.decision !== "accepted" || !/^(?:\/|~\/)/.test(at) || HIDDEN.test(at) || !clean.length || clean.length > 16 || !clean.every(validRepairPath)) throw new RepairError("invalid_request");
  return { repository: review.report.identity.repository, clone: at, base: review.decision.binding.runHead, paths: clean, kind };
}

/** Strict: a report of another repository, commit or scope is refused. */
export function parseRepair(body: string, asked: Omit<RepairRequest, "clone">): RepairReport {
  let report: RepairReport;
  try {
    const v = JSON.parse(body);
    const text = (x: unknown, max: number) => {
      if (typeof x !== "string" || x.length > max) throw new Error();
      return x.replace(new RegExp(HIDDEN, "g"), "");
    };
    const list = (x: unknown, max: number): any[] => {
      if (!Array.isArray(x) || x.length > max) throw new Error();
      return x;
    };
    const match = (x: unknown, re: RegExp) => {
      if (typeof x !== "string" || !re.test(x)) throw new Error();
      return x;
    };
    if (v.schema !== REPAIR_SCHEMA || v.pushed !== false || v.merged !== false || !["patched", "no_change", "advice_only", "blocked"].includes(v.status)) throw new Error();
    const files = list(v.files, 50).map((f) => ({ path: text(f.path, 512), before: match(f.before_sha256, HASH), after: match(f.after_sha256, HASH) }));
    report = {
      status: v.status,
      reason: text(v.reason ?? "", 64),
      repository: text(v.task.repository, 200),
      base: match(v.task.base_sha, SHA),
      paths: list(v.task.paths, 16).map((p) => text(p, 512)),
      kind: text(v.task.type, 64),
      patch: v.patch ? { hash: match(v.patch.sha256, HASH), bytes: Number(v.patch.bytes), text: v.patch.text ? String(v.patch.text) : null } : null,
      files,
      checks: list(v.checks, 16).map((c) => {
        if (!["passed", "failed", "not_run"].includes(c.result)) throw new Error();
        return { name: text(c.name, 64), result: c.result, detail: text(c.detail, 500) };
      }),
      gaps: list(v.gaps, 16).map((g) => text(g, 500)),
      copy: v.copy ? match(v.copy, COPY) : null,
      calls: Number.isSafeInteger(v.tool_calls_used) ? v.tool_calls_used : 0,
      endedAtMs: Date.parse(v.ended_at) || 0,
    };
    const inside = (p: string) => report.paths.some((a) => p === a || p.startsWith(`${a}/`));
    if ((report.status === "patched") !== !!report.patch || !!report.patch !== files.length > 0 || !files.every((f) => inside(f.path))) throw new Error();
  } catch {
    throw new RepairError("invalid_report");
  }
  if (report.repository.toLowerCase() !== asked.repository.toLowerCase() || report.base !== asked.base || report.kind !== asked.kind || [...report.paths].sort().join("\n") !== [...asked.paths].sort().join("\n")) throw new RepairError("other_repair");
  return report;
}
export async function checkPatch(text: string, hash: string): Promise<string> {
  const got = bytesToHex(new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text))));
  if (got !== hash) throw new RepairError("patch_changed");
  return text;
}
/** Every check that did not pass, so that none of them reads as done. */
export const unproven = (r: RepairReport) => r.checks.filter((c) => c.result !== "passed");

const KEY = "fractalmind.v2.repairs.v1";
/** Names of copies on this computer. The copy's own report is the record. */
export function loadRepairs(store?: Pick<Storage, "getItem">): KeptRepair[] {
  try {
    const rows = JSON.parse((store ?? localStorage).getItem(KEY) ?? "[]");
    return Array.isArray(rows) ? rows.filter((r) => r && typeof r.reviewRecord === "string" && COPY.test(r.copy) && SHA.test(r.request?.base) && Array.isArray(r.request.paths)) : [];
  } catch {
    return [];
  }
}
export function saveRepairs(rows: KeptRepair[], store?: Pick<Storage, "setItem">) {
  try {
    (store ?? localStorage).setItem(KEY, JSON.stringify(rows.slice(0, 50)));
  } catch {
    // The copy stays on the computer and envd can still list it by name.
  }
}
