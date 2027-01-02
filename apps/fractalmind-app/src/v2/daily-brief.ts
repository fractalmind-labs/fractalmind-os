// App v2 (#173): one day of several projects, rebuilt from records each time
// it is opened. Nothing is kept, so a brief can never show what this device may
// no longer read. Every line comes from one record and leads back to it. A
// missing record is counted as missing, never as zero.
import type { OkrSnapshot, OrganizationSnapshot } from "../domain";
import type { Review } from "../diagnosis-review";
import type { Memory } from "../memory";
import type { Inbox, Todo } from "./inbox";
import { projectOverview, type Project } from "./projects";

const formats = new Map<string, Intl.DateTimeFormat>();
/** The calendar day of a moment in a time zone, as YYYY-MM-DD. */
export function dayOf(ms: number, zone: string) {
  let f = formats.get(zone);
  if (!f) formats.set(zone, (f = new Intl.DateTimeFormat("en-CA", { timeZone: zone, year: "numeric", month: "2-digit", day: "2-digit" })));
  return f.format(ms);
}
export function addDays(day: string, n: number) {
  const d = new Date(`${day}T12:00:00Z`);
  d.setUTCDate(d.getUTCDate() + n);
  return d.toISOString().slice(0, 10);
}
export const validZone = (zone: string) => {
  try {
    new Intl.DateTimeFormat("en", { timeZone: zone });
    return true;
  } catch {
    return false;
  }
};

export type Line = { key: string; okrId: string; atMs: number; to: string };
export type Delivered = Line & { kind: "goal" | "diagnosis"; /** Rounds sent back before this. */ returns: number; rounds: number };
export type Waiting = { item: Todo; /** First known on this day; otherwise carried over. */ isNew: boolean; sinceDay: string | null };
export type Progress = { okrId: string; to: string; state: "moved" | "still" | "unknown"; atMs: number | null };
export type Lesson = { key: string; id: string; title: string; revision: string; change: Memory["body"]["change"]["kind"]; atMs: number };
export type LessonUse = { key: string; id: string; title: string; revision: string; okrId: string; to: string; /** The Agent says it used it. */ applied: boolean; /** A person judged that it helped. */ helped: boolean; misled: boolean };
export type Amount = { known: bigint; unknownGoals: number; runs: number };
export type ProjectBrief = {
  project: Project;
  delivered: Delivered[];
  /** Accepted again, or a further diagnosis of a goal counted before. */
  updated: Line[];
  returned: Line[];
  waiting: Waiting[];
  progress: Progress[];
  lessons: Lesson[];
  uses: LessonUse[];
  toolCalls: Amount;
  /** Records of this project that were not read. */
  missing: number;
};
export type Brief = {
  day: string;
  zone: string;
  isToday: boolean;
  syncedAtMs: number;
  projects: ProjectBrief[];
  /** What waits now is known; what waited at the end of a past day is not. */
  waitingKnown: boolean;
  partial: boolean;
  totals: { delivered: number; waiting: number; newWaiting: number; blocked: number; lessons: number; applied: number; helped: number };
};
export type BriefInput = {
  snapshot: OrganizationSnapshot;
  now: bigint;
  nowMs: number;
  reachable: boolean;
  inbox: Inbox;
  day: string;
  zone: string;
  /** Project keys a person chose. null: all. */
  chosen: string[] | null;
  /** Diagnosis decisions per goal. null: could not be read. */
  reviews: ReadonlyMap<string, Review[] | null>;
  /** Every version of every method. null: could not be read. */
  memories: Memory[] | null;
};

const once = <T extends { key: string }>(rows: T[]) => [...new Map(rows.map((r) => [r.key, r])).values()];

export function dailyBrief(i: BriefInput): Brief {
  const on = (ms: number) => Number.isFinite(ms) && ms > 0 && dayOf(ms, i.zone) === i.day;
  const today = dayOf(i.nowMs, i.zone);
  const overview = projectOverview(i.snapshot, i.now, i.reachable, i.inbox);
  const projects = overview.projects.filter((p) => !i.chosen || i.chosen.includes(p.key));
  const out = projects.map((project): ProjectBrief => {
    const delivered: Delivered[] = [],
      updated: Line[] = [],
      returned: Line[] = [],
      progress: Progress[] = [],
      uses: LessonUse[] = [];
    const toolCalls: Amount = { known: 0n, unknownGoals: 0, runs: 0 };
    let missing = 0;
    for (const row of project.goals) {
      const { okr } = row;
      const to = `okrs/${okr.id}`;
      const past = i.reviews.get(okr.id);
      if (past === null) missing += 1;
      const reviews = [...new Map((past ?? []).map((r) => [r.recordId, r])).values()].sort((a, b) => a.atMs - b.atMs);
      const accepted = reviews.filter((r) => r.decision.decision === "accepted");
      const achievedAt = okr.acceptance_record && okr.accepted_by_human ? Number(okr.accepted_at_ms) : 0;
      // A goal is one result however many rounds it took, on the day it was
      // first accepted.
      const firstAt = Math.min(...[accepted[0]?.atMs, achievedAt || undefined].filter((x): x is number => !!x));
      if (on(firstAt)) {
        const before = reviews.filter((r) => r.atMs <= firstAt);
        delivered.push({ key: `done:${okr.id}`, okrId: okr.id, atMs: firstAt, to: achievedAt === firstAt ? to : `${to}/diagnosis`, kind: achievedAt === firstAt ? "goal" : "diagnosis", returns: before.filter((r) => r.decision.decision === "returned").length, rounds: Math.max(1, before.length) });
      }
      for (const r of accepted) if (r.atMs !== firstAt && on(r.atMs)) updated.push({ key: `again:${r.recordId}`, okrId: okr.id, atMs: r.atMs, to: `${to}/diagnosis` });
      if (achievedAt && achievedAt !== firstAt && on(achievedAt)) updated.push({ key: `again:${okr.id}`, okrId: okr.id, atMs: achievedAt, to });
      for (const r of reviews) {
        if (!on(r.atMs)) continue;
        if (r.decision.decision === "returned") returned.push({ key: `back:${r.recordId}`, okrId: okr.id, atMs: r.atMs, to: `${to}/diagnosis` });
        for (const u of r.decision.experience ?? [])
          uses.push({ key: `use:${r.recordId}:${u.id}`, id: u.id, title: u.title, revision: u.revision, okrId: okr.id, to: `${to}/diagnosis`, applied: u.agent === "applied", helped: u.effect === "helped", misled: u.effect === "misled" });
      }
      const unread = !row.executions.value || !row.observations.value;
      if (unread) missing += 1;
      // Spending of Runs that ended on this day. Only envd counts tool calls.
      const agent = i.snapshot.agents.value?.find((a) => a.id === okr.managed_agent);
      const worked = okr.state === 1 || on(Number(okr.activated_at_ms));
      if (unread || (agent?.runtime !== "bounded-process-v1" && worked)) toolCalls.unknownGoals += 1;
      const runs = new Map((row.executions.value ?? []).map((e) => [e.run.id, e]));
      for (const e of runs.values())
        if (e.claim.settled && on(Number(e.run.updated_at_ms))) {
          toolCalls.known += BigInt(e.claim.spent);
          toolCalls.runs += 1;
        }
      if (okr.state === 1) {
        const at = lastProgress(row, reviews);
        progress.push({ okrId: okr.id, to, state: unread ? "unknown" : at !== null && on(at) ? "moved" : "still", atMs: at });
      }
    }
    const waiting = i.inbox.items
      .filter((x) => x.project === project.key)
      .map((item): Waiting => {
        const since = item.fact.atMs ? dayOf(item.fact.atMs, i.zone) : null;
        return { item, isNew: since === i.day, sinceDay: since };
      })
      // On a past day, what only came up later is not part of it.
      .filter((w) => i.day >= today || !w.sinceDay || w.sinceDay <= i.day);
    const lessons = (i.memories ?? [])
      .filter((m) => m.body.projects.includes(project.key) && on(m.atMs))
      .map((m): Lesson => ({ key: `m:${m.recordId}`, id: m.body.id, title: m.body.title, revision: m.revision, change: m.body.change.kind, atMs: m.atMs }));
    return { project, delivered, updated: once(updated), returned: once(returned), waiting, progress, lessons: once(lessons), uses: once(uses), toolCalls, missing };
  });
  const sum = (f: (p: ProjectBrief) => number) => out.reduce((n, p) => n + f(p), 0);
  return {
    day: i.day,
    zone: i.zone,
    isToday: i.day === today,
    syncedAtMs: overview.syncedAtMs,
    projects: out,
    waitingKnown: !i.inbox.unavailable,
    partial: i.inbox.partial || i.memories === null || overview.missing.length > 0 || out.some((p) => p.missing > 0),
    totals: {
      delivered: sum((p) => p.delivered.length),
      waiting: sum((p) => p.waiting.length),
      newWaiting: sum((p) => p.waiting.filter((w) => w.isNew).length),
      blocked: sum((p) => p.waiting.filter((w) => w.item.kind === "recover").length),
      lessons: new Set(out.flatMap((p) => p.lessons.filter((l) => l.change === "created").map((l) => l.id))).size,
      applied: sum((p) => p.uses.filter((u) => u.applied).length),
      helped: sum((p) => p.uses.filter((u) => u.helped).length),
    },
  };
}
function lastProgress(row: OkrSnapshot, reviews: Review[]) {
  const times = [
    ...(row.observations.value ?? []).map((o) => Number(o.recorded_at_ms)),
    ...(row.executions.value ?? []).filter((e) => e.run.state === 2).map((e) => Number(e.run.updated_at_ms)),
    ...reviews.map((r) => r.atMs),
  ].filter((n) => Number.isFinite(n) && n > 0);
  return times.length ? Math.max(...times) : null;
}

/** What a person chose for an organization: only keys and a time zone. */
export type BriefPrefs = { zone: string; chosen: string[] | null };
const key = (organizationId: string) => `fractalmind.v2.brief-prefs.v1.${organizationId}`;
export function loadPrefs(organizationId: string, store: Pick<Storage, "getItem">, fallback: string): BriefPrefs {
  try {
    const v = JSON.parse(store.getItem(key(organizationId)) ?? "null");
    return {
      zone: typeof v?.zone === "string" && validZone(v.zone) ? v.zone : fallback,
      chosen: Array.isArray(v?.chosen) ? v.chosen.filter((x: unknown) => typeof x === "string" && x.startsWith(`${organizationId}/`)) : null,
    };
  } catch {
    return { zone: fallback, chosen: null };
  }
}
export function savePrefs(organizationId: string, prefs: BriefPrefs, store: Pick<Storage, "setItem">) {
  try {
    store.setItem(key(organizationId), JSON.stringify(prefs));
  } catch {
    // The choice then lasts as long as the page.
  }
}
