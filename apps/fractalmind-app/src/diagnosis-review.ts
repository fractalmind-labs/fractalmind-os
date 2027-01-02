// Reviewing one CI diagnosis (#156). Four kinds of fact stay apart: what the
// Agent claims, what the Host read from the original system, what this App
// read and found equal, and what a person accepted. A decision is about one
// report of one check attempt under one agreement; anything newer needs a new
// decision. Accepting starts no repair, authorizes no merge and completes no KR.
import type { Okr } from "./domain";
import { goalPullRequest, parseCiReport, reportHash, type CiReport } from "./ci-report";
import { CI_METHOD, type CiReading } from "./ci-source";
import type { LedgerHistory } from "./record-ledger";
import type { Usage } from "./memory";

export const REVIEW_SCHEMA = "fractalmind.diagnosis-review.v1";
export const reviewLogicalId = (okr: Pick<Okr, "logical_id">) => `okr-${okr.logical_id}-diagnosis`;
/** A reading older than this is taken again before anything is signed. */
export const READING_MAX_AGE_MS = 5 * 60_000;

/** One delivered report. "host": the signed result of a Host's own read-only
 * reading; "agent": a file the Agent wrote. */
export type Submission = {
  source: "host" | "agent";
  /** The Agent request or the chain Run that it answers. */
  ref: string;
  atMs: number;
  hash: string;
  report: CiReport;
  raw: unknown;
};
/** null: this text is not a diagnosis report. */
export async function submission(input: Pick<Submission, "source" | "ref" | "atMs"> & { body: string }): Promise<Submission | null> {
  try {
    const raw = JSON.parse(input.body);
    return { source: input.source, ref: input.ref, atMs: input.atMs, hash: await reportHash(input.body), report: parseCiReport(raw), raw };
  } catch {
    return null;
  }
}

export const ITEMS = ["goal", "identity", "failure", "evidence", "causes"] as const;
export type ItemId = (typeof ITEMS)[number];
export type Level = "claimed" | "observed" | "verified" | "person";
export type Finding = "match" | "mismatch" | "missing" | "unchecked";
export type ReviewItem = { id: ItemId; level: Level; finding: Finding };

/** `personSawLog`: the person opened the cited log lines on GitHub. This App
 * cannot: GitHub serves logs only to a signed-in reader. */
export function reviewItems(s: Submission, reading: CiReading | null, objective: string | null, personSawLog = false): ReviewItem[] {
  const { identity: id, failure, evidence, causes } = s.report;
  const unverified: Level = s.source === "host" ? "observed" : "claimed";
  const o = reading?.state === "ok" ? reading : null;
  const checked = (ok: boolean | null, id: ItemId): ReviewItem =>
    ok === null ? { id, level: unverified, finding: "unchecked" } : { id, level: ok ? "verified" : unverified, finding: ok ? "match" : "mismatch" };
  const pr = objective === null ? null : goalPullRequest(objective);
  const job = o?.failed.find((j) => j.id === id.jobId);
  return [
    checked(pr && pr.number === id.pullRequest && pr.repository.toLowerCase() === id.repository.toLowerCase() ? true : objective === null ? null : false, "goal"),
    checked(o && o.runInPr && o.runHead === id.runHead, "identity"),
    !failure
      ? { id: "failure", level: unverified, finding: "missing" }
      : checked(o && !!job && job.name === failure.job && (!failure.step || job.steps.some((x) => x.name === failure.step && x.number === failure.stepNumber)), "failure"),
    !evidence.length
      ? { id: "evidence", level: unverified, finding: "missing" }
      : personSawLog
        ? { id: "evidence", level: "person", finding: "match" }
        : { id: "evidence", level: unverified, finding: "unchecked" },
    // A cause is never verified here; it only has to be marked as unproven.
    causes.some((c) => c.proven) ? { id: "causes", level: "claimed", finding: "mismatch" } : { id: "causes", level: "claimed", finding: "unchecked" },
  ];
}

export type Binding = {
  okrId: string;
  agreementVersion: string;
  specRecord: string;
  specRevision: string;
  repository: string;
  pullRequest: number;
  /** The PR's newest commit when this was decided. */
  prHead: string;
  runHead: string;
  checked: string | null;
  runId: number;
  attempt: number;
  jobId: number;
  reportHash: string;
  source: Submission["source"];
  ref: string;
  method: typeof CI_METHOD;
  readAtMs: number | null;
};
export type GoalPin = Pick<Okr, "id" | "agreement_version" | "spec_record" | "spec_revision" | "state">;
export function bindingOf(s: Submission, okr: GoalPin, reading: CiReading | null): Binding {
  const { identity: id } = s.report;
  return {
    okrId: okr.id,
    agreementVersion: okr.agreement_version,
    specRecord: okr.spec_record,
    specRevision: okr.spec_revision,
    repository: id.repository,
    pullRequest: id.pullRequest,
    prHead: reading?.state === "ok" ? reading.prHead : id.prHead,
    runHead: id.runHead,
    checked: id.checked,
    runId: id.runId,
    attempt: id.attempt,
    jobId: id.jobId,
    reportHash: s.hash,
    source: s.source,
    ref: s.ref,
    method: CI_METHOD,
    readAtMs: reading?.state === "ok" ? reading.readAtMs : null,
  };
}

export type Outdated = "new_commit" | "rerun" | "agreement_changed" | "new_report" | "unreadable";
/** Why a conclusion does not stand for the present. Empty: it does. */
export function outdated(b: Pick<Binding, "runHead" | "attempt" | "agreementVersion" | "specRecord" | "reportHash">, now: { okr: GoalPin; reading: CiReading | null; latestHash: string | null }): Outdated[] {
  const out: Outdated[] = [];
  if (now.reading?.state !== "ok") out.push("unreadable");
  else {
    if (now.reading.prHead !== b.runHead) out.push("new_commit");
    if (now.reading.latestAttempt !== b.attempt) out.push("rerun");
  }
  if (now.okr.agreement_version !== b.agreementVersion || now.okr.spec_record !== b.specRecord) out.push("agreement_changed");
  if (now.latestHash && now.latestHash !== b.reportHash) out.push("new_report");
  return out;
}

export type Returned = { item: ItemId | "other"; reason: string };
export type Decision = {
  schema: typeof REVIEW_SCHEMA;
  decision: "accepted" | "returned";
  binding: Binding;
  items: ReviewItem[];
  returned: Returned[];
  note: string;
  reviewerHuman: string;
  effects: { startsRepair: false; authorizesMerge: false; completesKr: false };
  /** The report decided on, so that it stays readable without the Home. */
  report: unknown;
  /** The methods that went with this work and what came of them (#172). They
   * were advice: the facts above were collected again without them. */
  experience?: Usage[];
};
export type Review = { recordId: string; revision: string; atMs: number; device: string; decision: Decision; report: CiReport };

const text = (v: unknown, max: number): v is string => typeof v === "string" && v.length <= max;
/** Decisions of this goal, newest first. A body this version cannot read is
 * counted, not hidden. */
export function parseHistory(history: LedgerHistory, okrId: string): { reviews: Review[]; unreadable: number } {
  const reviews: Review[] = [];
  let unreadable = 0;
  for (const e of history.entries) {
    try {
      const d = e.value as Decision;
      const ok =
        d?.schema === REVIEW_SCHEMA &&
        ["accepted", "returned"].includes(d.decision) &&
        d.binding?.okrId === okrId &&
        // The chain says who wrote it; the body cannot name someone else.
        d.reviewerHuman === e.writerHuman &&
        /^[0-9a-f]{64}$/.test(d.binding.reportHash) &&
        text(d.note, 4096) &&
        Array.isArray(d.items) &&
        d.items.every((i) => ITEMS.includes(i?.id)) &&
        Array.isArray(d.returned) &&
        d.returned.every((r) => text(r?.reason, 1000) && [...ITEMS, "other"].includes(r.item)) &&
        (d.experience === undefined ||
          (Array.isArray(d.experience) && d.experience.every((u) => text(u?.id, 64) && text(u.revision, 20) && text(u.recordId, 66) && text(u.title, 1000) && text(u.note, 500))));
      if (!ok) throw new Error();
      reviews.push({ recordId: e.recordId, revision: e.revision, atMs: e.createdAtMs, device: e.writerDevice, decision: d, report: parseCiReport(d.report) });
    } catch {
      unreadable += 1;
    }
  }
  return { reviews, unreadable };
}

export type Obstacle = "not_active" | "not_owner" | "not_located" | "stale" | "mismatch" | "unchecked" | "missing" | "log_not_seen" | "decided" | "old_reading";
/** What prevents accepting this report now. Empty: a person may decide. */
export function obstacles(input: {
  okr: GoalPin;
  owner: boolean;
  s: Submission;
  items: ReviewItem[];
  reading: CiReading | null;
  latestHash: string | null;
  reviews: Review[];
  nowMs: number;
}): Obstacle[] {
  const { s, items, reading } = input;
  const out = new Set<Obstacle>();
  if (input.okr.state !== 1) out.add("not_active");
  if (!input.owner) out.add("not_owner");
  if (s.report.status !== "located") out.add("not_located");
  const stale = outdated(bindingOf(s, input.okr, reading), { okr: input.okr, reading, latestHash: input.latestHash });
  if (stale.some((x) => x !== "unreadable")) out.add("stale");
  if (reading?.state === "ok" && input.nowMs - reading.readAtMs > READING_MAX_AGE_MS) out.add("old_reading");
  for (const i of items) {
    if (i.finding === "mismatch") out.add("mismatch");
    if (i.finding === "missing") out.add("missing");
    if (i.finding === "unchecked" && i.id === "evidence") out.add("log_not_seen");
    else if (i.finding === "unchecked" && i.id !== "causes") out.add("unchecked");
  }
  const last = input.reviews[0];
  if (last && last.decision.binding.reportHash === s.hash && last.decision.binding.agreementVersion === input.okr.agreement_version) out.add("decided");
  return [...out];
}

export class DiagnosisReviewError extends Error {
  constructor(readonly code: "not_acceptable" | "already_decided" | "invalid_reason") {
    super(code);
  }
}
export function decide(input: Parameters<typeof obstacles>[0] & { decision: "accepted" | "returned"; returned: Returned[]; note: string; humanId: string; experience?: Usage[] }): Decision {
  const blocked = obstacles(input);
  const returned = input.decision === "returned" ? input.returned.map((r) => ({ item: r.item, reason: r.reason.trim() })) : [];
  if (blocked.includes("decided")) throw new DiagnosisReviewError("already_decided");
  if (input.decision === "accepted" ? blocked.length : blocked.includes("not_active") || blocked.includes("not_owner")) throw new DiagnosisReviewError("not_acceptable");
  if (input.decision === "returned" && (!returned.length || returned.length > 8 || returned.some((r) => !r.reason || r.reason.length > 1000))) throw new DiagnosisReviewError("invalid_reason");
  return {
    schema: REVIEW_SCHEMA,
    decision: input.decision,
    binding: bindingOf(input.s, input.okr, input.reading),
    items: input.items,
    returned,
    note: input.note.trim().slice(0, 4096),
    reviewerHuman: input.humanId,
    effects: { startsRepair: false, authorizesMerge: false, completesKr: false },
    report: input.s.raw,
    ...(input.experience?.length ? { experience: input.experience.slice(0, 10) } : {}),
  };
}
/** Two presses on one decision are one request to the chain. */
export async function decisionRequestId(d: Decision, baseRevision: string) {
  const { readAtMs: _, ...binding } = d.binding;
  return `diagnosis:${d.binding.okrId}:${baseRevision}:${(await reportHash(JSON.stringify([d.decision, binding, d.returned, d.note, ...(d.experience ? [d.experience] : [])]))).slice(0, 32)}`;
}
/** One returned decision is one instruction to the Agent, however often sent. */
export const returnRequestId = async (recordId: string) => (await reportHash(`fractalmind.return.v1:${recordId}`)).slice(0, 32);

const NAMES: Record<Returned["item"], string> = {
  goal: "the pull request this goal is about",
  identity: "commit, run and attempt",
  failure: "failing job and step",
  evidence: "log evidence",
  causes: "possible causes",
  other: "other",
};
/** What the Agent that wrote the report receives. The short form leads, since
 * only it is kept as the request's summary. */
export function returnMessage(r: Review): string {
  const { binding: b, returned, note } = r.decision;
  return [
    `Diagnosis returned: ${returned.map((x) => `${NAMES[x.item]}: ${x.reason}`).join("; ")}`,
    "",
    `Decision ${r.revision} on report ${b.reportHash.slice(0, 16)} (agreement v${b.agreementVersion}).`,
    `It was about ${b.repository}#${b.pullRequest}, run ${b.runId} attempt ${b.attempt}, commit ${b.runHead.slice(0, 12)}. The PR's newest commit was ${b.prHead.slice(0, 12)}.`,
    ...(note ? [`Note: ${note}`] : []),
    "Write a new report for the newest commit and attempt. Keep the earlier file as it is. Do not repair, push, re-run or merge anything.",
  ].join("\n");
}
