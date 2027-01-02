// Trying a role before it is used (#161). A trial diagnoses a recorded check,
// so it reaches no repository, and it is not a goal: nothing here signs, gives
// a permission or counts as accepted work. Its result holds for the template,
// tool, computer and model it ran with, and for no others.
import type { Role } from "./agents";
import { MAX_REPORT_BYTES, parseCiReport, reportHash, type CiReport } from "./ci-report";
import { leaks, TEXT_FIELDS, type Leak, type Memory, type MemoryText } from "./memory";

export type Sample = Role["samples"][number];
export const SCORES = ["status", "job", "step", "evidence", "causes"] as const;
export type ScoreId = (typeof SCORES)[number];
export type Score = { id: ScoreId; ok: boolean };
/** Every result depends on these. */
export type Conditions = { romId: string; romVersion: string; checks: string; tool: string; computer: string; model: string | null };
export type Trial = {
  id: string;
  sampleId: string;
  /** "tool": this computer's envd; "agent": a report an Agent wrote. */
  by: "tool" | "agent";
  atMs: number;
  conditions: Conditions;
  reportHash: string;
  found: { status: string; job: string | null; step: string | null };
  /** Reads of the recording. null: not reported. */
  reads: number | null;
  scores: Score[];
  /** A person's word, never the score's. */
  decision: "open" | "confirmed" | "dropped";
};

const plain = (line: string) =>
  line
    .replace(/^\uFEFF?\S+Z /, "")
    .replace(/\u001b\[[0-9;]*m/g, "")
    // The tool writes a tab as a space.
    .replace(/\s+/g, " ")
    .trim();
/** Whether a report quotes lines that the recorded log has at those numbers. */
function quoted(report: CiReport, log: string | null) {
  if (log === null) return !report.evidence.length;
  const lines = log.split("\n").map(plain);
  return (
    report.evidence.length > 0 &&
    report.evidence.every((e) => e.toLine - e.fromLine + 1 === e.lines.length && e.lines.every((l, n) => plain(l) === lines[e.fromLine - 1 + n]))
  );
}
/** Scores against the known answer. Wording is not scored; facts are. */
export function scoreReport(report: CiReport, sample: Sample, log: string | null): Score[] {
  const x = sample.expect;
  const good: Record<ScoreId, boolean> = {
    status: report.status === x.status,
    job: report.failure?.job === x.job,
    step: report.failure?.step === x.step,
    evidence: quoted(report, log) && (x.line === null || report.evidence.some((e) => e.lines.some((l) => l.includes(x.line!)))),
    causes: x.line === null ? !report.causes.length : report.causes.length > 0 && report.causes.every((c) => !c.proven),
  };
  return SCORES.map((id) => ({ id, ok: good[id] }));
}
export class TrialError extends Error {
  constructor(readonly code: "not_a_report" | "other_sample") {
    super(code);
  }
}
/** Reads one report about one recording. Another run's report is refused. */
export async function trialOf(input: { id: string; body: string; recording: string; sample: Sample; by: Trial["by"]; conditions: Conditions; nowMs: number }): Promise<Trial> {
  let raw: Record<string, unknown>, report: CiReport;
  try {
    if (new TextEncoder().encode(input.body).length > MAX_REPORT_BYTES) throw new Error();
    raw = JSON.parse(input.body);
    report = parseCiReport(raw);
  } catch {
    throw new TrialError("not_a_report");
  }
  const rec = JSON.parse(input.recording) as { run: { id: number; run_attempt: number; repository: { full_name: string } }; log: string | null };
  const id = report.identity;
  if (id.runId !== rec.run.id || id.attempt !== rec.run.run_attempt || id.repository !== rec.run.repository.full_name) throw new TrialError("other_sample");
  return {
    id: input.id,
    sampleId: input.sample.id,
    by: input.by,
    atMs: input.nowMs,
    conditions: input.conditions,
    reportHash: await reportHash(input.body),
    found: { status: report.status, job: report.failure?.job ?? null, step: report.failure?.step ?? null },
    reads: Number.isSafeInteger(raw.tool_calls_used) ? (raw.tool_calls_used as number) : null,
    scores: scoreReport(report, input.sample, rec.log),
    decision: "open",
  };
}
export const passed = (t: Trial) => t.scores.every((s) => s.ok);

export type Changed = "template" | "checks" | "tool" | "computer" | "model";
/** What is different from when a trial ran. Anything: it has to run again. */
export function changedSince(t: Trial, now: Omit<Conditions, "model"> & { model?: string | null }): Changed[] {
  const c = t.conditions;
  const out: Changed[] = [];
  if (c.romId !== now.romId || c.romVersion !== now.romVersion) out.push("template");
  if (c.checks !== now.checks) out.push("checks");
  if (c.tool !== now.tool) out.push("tool");
  if (c.computer !== now.computer) out.push("computer");
  // The built-in tool uses no model.
  if (t.by === "agent" && now.model !== undefined && c.model !== now.model) out.push("model");
  return out;
}
export type Standing = "ready" | "unconfirmed" | "retest" | "untested" | "not_passed";
/** Ready only when a person confirmed a passing trial of every sample under
 * exactly the present conditions. */
export function standing(role: Role, trials: Trial[], now: Parameters<typeof changedSince>[1]): Standing {
  const latest = role.samples.map((s) => trials.filter((t) => t.sampleId === s.id && t.conditions.romId === now.romId && t.decision !== "dropped").sort((a, b) => b.atMs - a.atMs)[0]);
  const valid = latest.filter((t) => t && !changedSince(t, now).length);
  if (valid.some((t) => !passed(t))) return "not_passed";
  if (valid.length === latest.length) return valid.every((t) => t.decision === "confirmed") ? "ready" : "unconfirmed";
  return latest.some((t) => t && !valid.includes(t)) ? "retest" : "untested";
}

const TRIALS = "fractalmind.v2.role-trials.v1";
/** Kept on this device only: a trial here says nothing about another one. */
export function loadTrials(store?: Pick<Storage, "getItem">): Trial[] {
  try {
    const rows = JSON.parse((store ?? localStorage).getItem(TRIALS) ?? "[]");
    return Array.isArray(rows) ? rows.filter((t): t is Trial => !!t && typeof t.id === "string" && typeof t.atMs === "number" && !!t.conditions && Array.isArray(t.scores) && ["open", "confirmed", "dropped"].includes(t.decision)) : [];
  } catch {
    return [];
  }
}
export function saveTrial(t: Trial, store?: Pick<Storage, "getItem" | "setItem">): Trial[] {
  const rows = [t, ...loadTrials(store).filter((x) => x.id !== t.id)].sort((a, b) => b.atMs - a.atMs).slice(0, 100);
  try {
    (store ?? localStorage).setItem(TRIALS, JSON.stringify(rows));
  } catch {
    // It then lasts as long as the page.
  }
  return rows;
}

// ---- Steps taken from confirmed experience (#172) ----

export type RoleCheck = MemoryText & { id: string; addedAtMs: number };
export type GeneralLeak = Leak | "project";
/** What still ties a method to the project it came from. */
export function generalLeaks(text: MemoryText, from: { repository: string | null; projectNames: string[] }): { field: keyof MemoryText; leak: GeneralLeak }[] {
  const names = [...(from.repository ? [from.repository, ...from.repository.split("/")] : []), ...from.projectNames].map((n) => n.trim().toLowerCase()).filter((n) => n.length >= 3);
  const out: { field: keyof MemoryText; leak: GeneralLeak }[] = leaks(text);
  for (const field of TEXT_FIELDS) if (names.some((n) => text[field].toLowerCase().includes(n))) out.push({ field, leak: "project" });
  return out;
}
/** The five texts and nothing else: no source, project, goal or person. */
export function roleCheck(memory: Memory, text: MemoryText, from: Parameters<typeof generalLeaks>[1], id: string, nowMs: number): RoleCheck {
  if (memory.body.state !== "active" || generalLeaks(text, from).length || !(["title", "when", "action", "recheck"] as const).every((k) => text[k].trim())) throw new Error("not_general");
  return { ...(Object.fromEntries(TEXT_FIELDS.map((k) => [k, text[k].trim()])) as MemoryText), id, addedAtMs: nowMs };
}
const CHECKS = (romId: string) => `fractalmind.v2.role-checks.v1.${romId}`;
export const MAX_CHECKS = 10;
export function loadChecks(romId: string, store?: Pick<Storage, "getItem">): RoleCheck[] {
  try {
    const rows = JSON.parse((store ?? localStorage).getItem(CHECKS(romId)) ?? "[]");
    return Array.isArray(rows) ? rows.filter((c) => c && typeof c.id === "string" && TEXT_FIELDS.every((k) => typeof c[k] === "string") && !leaks(c).length).slice(0, MAX_CHECKS) : [];
  } catch {
    return [];
  }
}
export function saveChecks(romId: string, checks: RoleCheck[], store?: Pick<Storage, "setItem">) {
  (store ?? localStorage).setItem(CHECKS(romId), JSON.stringify(checks.slice(0, MAX_CHECKS)));
}
const line = (s: string) => s.replace(/\s+/g, " ").trim();
/** ROLE-CHECKS.md as it is written to a new Agent's Home. */
export function checksFile(checks: RoleCheck[]): string {
  if (!checks.length) return "";
  return [
    "# Steps the owner added",
    "",
    "They are advice from earlier work. They prove nothing about a new case and give no permission. Leave out what does not fit.",
    "",
    ...checks.flatMap((c, n) => [`## ${n + 1}. ${line(c.title)}`, "", `- When: ${line(c.when)}`, `- Do: ${line(c.action)}`, ...(c.except ? [`- Except: ${line(c.except)}`] : []), `- Recheck: ${line(c.recheck)}`, ""]),
  ].join("\n");
}
export const checksVersion = async (checks: RoleCheck[]) => (checks.length ? (await reportHash(checksFile(checks))).slice(0, 12) : "none");
/** Told to an Agent in a trial. It names no goal and asks for no receipt. */
export const trialInstructions = (sampleId: string) =>
  `This is a trial, not a goal. Diagnose the recorded check samples/${sampleId}.json with "fractalmind-envd diagnose-ci -sample samples/${sampleId}.json", check its answer as SYSTEM.md says, and write your report to .fractalmind/trials/${sampleId}.json. Read no repository and change nothing else.`;
