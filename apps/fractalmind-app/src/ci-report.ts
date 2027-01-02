// The CI diagnosis report (#155) as the App accepts it (#156): strictly
// parsed, whoever wrote it. Its statements are claims until something else
// confirms them; `ci-source.ts` reads GitHub for that.
import { bytesToHex } from "@fractalmind-labs/fractalmind-sdk";

export const CI_REPORT_SCHEMA = "fractalmind.ci-diagnosis.v1";
export const MAX_REPORT_BYTES = 32 * 1024;
export type CiIdentity = {
  repository: string;
  pullRequest: number;
  prHead: string;
  runHead: string;
  /** The commit the job checked out; null when its log does not say. */
  checked: string | null;
  workflow: string;
  runId: number;
  attempt: number;
  jobId: number;
};
export type CiReport = {
  status: "located" | "insufficient" | "no_failure" | "blocked";
  reason: string;
  identity: CiIdentity;
  failure: { job: string; stepNumber: number; step: string } | null;
  evidence: { id: string; fromLine: number; toLine: number; logHash: string; lines: string[] }[];
  causes: { statement: string; proven: boolean; evidence: string[] }[];
  toVerify: string[];
  gaps: string[];
  observedAtMs: number | null;
};

const SHA = /^[0-9a-f]{40}$/;
const REPO = /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})\/(?!\.{1,2}$)[A-Za-z0-9._-]{1,100}$/;
type Json = Record<string, unknown>;
const object = (v: unknown): Json => {
  if (!v || typeof v !== "object" || Array.isArray(v)) throw new Error("invalid_report");
  return v as Json;
};
// Control and direction characters could make a line read as something else.
const text = (v: unknown, max: number, required = false) => {
  if (v === undefined || v === null) v = "";
  if (typeof v !== "string" || v.length > max) throw new Error("invalid_report");
  const clean = v.replace(/[\u0000-\u0008\u000b-\u001f\u007f\u202a-\u202e\u2066-\u2069]/g, "");
  if (required && !clean.trim()) throw new Error("invalid_report");
  return clean;
};
const int = (v: unknown, min = 1) => {
  if (!Number.isSafeInteger(v) || (v as number) < min) throw new Error("invalid_report");
  return v as number;
};
const rows = (v: unknown, max: number) => {
  if (v === undefined || v === null) return [];
  if (!Array.isArray(v) || v.length > max) throw new Error("invalid_report");
  return v;
};
const sha = (v: unknown) => {
  if (typeof v !== "string" || !SHA.test(v)) throw new Error("invalid_report");
  return v;
};

/** Throws for anything that is not a complete report of one check. */
export function parseCiReport(raw: unknown): CiReport {
  const v = object(raw);
  if (v.schema !== CI_REPORT_SCHEMA || !["located", "insufficient", "no_failure", "blocked"].includes(String(v.status))) throw new Error("invalid_report");
  const i = object(v.identity);
  if (typeof i.repository !== "string" || !REPO.test(i.repository)) throw new Error("invalid_report");
  const f = v.failure ? object(v.failure) : null;
  const evidence = rows(v.evidence, 32).map((e) => {
    const o = object(e);
    const fromLine = int(o.from_line),
      toLine = int(o.to_line);
    const lines = rows(o.lines, 200).map((l) => text(l, 2000));
    if (toLine < fromLine || !lines.length) throw new Error("invalid_report");
    return { id: text(o.id, 32, true), fromLine, toLine, logHash: text(o.log_sha256, 128), lines };
  });
  const observed = Date.parse(text(v.observed_at, 64));
  return {
    status: v.status as CiReport["status"],
    reason: text(v.reason, 64),
    identity: {
      repository: i.repository,
      pullRequest: int(i.pull_request),
      prHead: sha(i.pr_head_sha),
      runHead: sha(i.run_head_sha),
      checked: i.checked_sha ? sha(i.checked_sha) : null,
      workflow: text(i.workflow, 200),
      runId: int(i.run_id),
      attempt: int(i.attempt),
      jobId: int(i.job_id ?? 0, 0),
    },
    failure: f ? { job: text(f.job, 300, true), stepNumber: int(f.step_number ?? 0, 0), step: text(f.step, 300) } : null,
    evidence,
    causes: rows(v.possible_causes, 16).map((c) => {
      const o = object(c);
      return { statement: text(o.statement, 1000, true), proven: o.proven !== false, evidence: rows(o.evidence, 32).map((x) => text(x, 32)) };
    }),
    toVerify: rows(v.to_verify, 32).map((x) => text(x, 500)),
    gaps: rows(v.gaps, 32).map((x) => text(x, 500)),
    observedAtMs: Number.isFinite(observed) ? observed : null,
  };
}

/** What a person decides on is exactly these bytes. */
export async function reportHash(body: string) {
  return bytesToHex(new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(body))));
}

const PR_LINK = /https:\/\/github\.com\/([A-Za-z0-9][A-Za-z0-9-]{0,38}\/[A-Za-z0-9._-]{1,100})\/pull\/([1-9][0-9]{0,8})(?![0-9])/g;
/** The one pull request a goal is about, or null. */
export function goalPullRequest(objective: string): { repository: string; number: number } | null {
  const found = [...objective.matchAll(PR_LINK)].map((m) => ({ repository: m[1], number: Number(m[2]) }));
  return new Set(found.map((f) => `${f.repository.toLowerCase()}#${f.number}`)).size === 1 ? found[0] : null;
}

/** Tells the Agent where its report goes, so that it can be checked. */
export function reportInstructions(requestId: string, pr: { repository: string; number: number }) {
  return [
    "",
    `Write the diagnosis as JSON to .fractalmind/reports/${requestId}.json (schema ${CI_REPORT_SCHEMA}) and list that file in your done receipt.`,
    `Where envd is installed: envd diagnose-ci -repo ${pr.repository} -pr ${pr.number} > .fractalmind/reports/${requestId}.json`,
    "FractalMind reads the same check on GitHub itself. Name the exact run, attempt, job and step; mark causes \"proven\": false unless the records prove them.",
  ].join("\n");
}
