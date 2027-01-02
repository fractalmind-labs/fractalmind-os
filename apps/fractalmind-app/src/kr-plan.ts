/** Dependencies, sample windows and named rules of a goal's key results (#49).
 *
 * They live in the encrypted specification. The chain still runs the KRs one
 * after another and lets only the owner's device verify one, so nothing here
 * can start, verify or accept anything. It can only ask for more first.
 * All KR numbers are zero-based, as they are on the chain. */
import type { Execution, Observation, Okr, OkrSnapshot } from "./domain";

export type KrRule = { name: string; version: number };
/** As a person or a file states it. */
export type KrPlanInput = {
  /** Absent: nobody stated it. Empty: stated as independent. */
  dependsOn?: number[];
  window?: { samples: number; spanMinutes: string };
  rule?: KrRule;
};
/** As the specification keeps it. */
export type KrPlan = {
  dependsOn?: number[];
  window?: { samples: number; spanMs: string };
  rule?: KrRule;
};
export class KrPlanError extends Error {
  constructor(readonly code: "invalid_input" | "dependency_cycle" | "dependency_order") {
    super(code);
  }
}
export const MAX_SAMPLES = 20;
const MAX_SPAN_MINUTES = 90 * 24 * 60;
const invalid = (): never => {
  throw new KrPlanError("invalid_input");
};
const integer = (v: unknown, min: number, max: number) =>
  typeof v === "number" && Number.isInteger(v) && v >= min && v <= max ? v : invalid();

/** An extra field is refused, not dropped: it may have meant something. */
const only = (v: unknown, keys: string) => !!v && typeof v === "object" && Object.keys(v).sort().join() === keys;

export function normalizeKrPlan(input: KrPlanInput, maxAgeMs: string): KrPlan {
  const out: KrPlan = {};
  if (input.dependsOn !== undefined) {
    if (!Array.isArray(input.dependsOn)) invalid();
    const list = input.dependsOn.map((d) => integer(d, 0, 2)).sort((a, b) => a - b);
    if (new Set(list).size !== list.length) invalid();
    out.dependsOn = list;
  }
  if (input.window !== undefined) {
    const w = input.window;
    if (!only(w, "samples,spanMinutes") || typeof w.spanMinutes !== "string" || !/^[1-9][0-9]{0,5}$/.test(w.spanMinutes)) invalid();
    const spanMs = integer(Number(w.spanMinutes), 1, MAX_SPAN_MINUTES) * 60_000;
    // The newest sample has its own, usually shorter, limit on the chain.
    if (BigInt(spanMs) < BigInt(maxAgeMs)) invalid();
    out.window = { samples: integer(w.samples, 2, MAX_SAMPLES), spanMs: String(spanMs) };
  }
  if (input.rule !== undefined) {
    const r = input.rule;
    if (!only(r, "name,version") || typeof r.name !== "string" || !/^[a-z0-9][a-z0-9._-]{0,63}$/.test(r.name)) invalid();
    out.rule = { name: r.name, version: integer(r.version, 1, 1_000_000) };
  }
  return out;
}
/** The stored plan as input, for editing and for the projection file. */
export function krPlanInput(plan: KrPlan): KrPlanInput {
  return {
    ...(plan.dependsOn === undefined ? {} : { dependsOn: [...plan.dependsOn] }),
    ...(plan.window === undefined
      ? {}
      : { window: { samples: plan.window.samples, spanMinutes: String(Number(plan.window.spanMs) / 60_000) } }),
    ...(plan.rule === undefined ? {} : { rule: { ...plan.rule } }),
  };
}

/** An order that puts every KR after what it depends on, or null for a cycle.
 * KRs that are free to move keep their given order. */
export function dependencyOrder(plans: readonly { dependsOn?: readonly number[] }[]): number[] | null {
  const order: number[] = [];
  while (order.length < plans.length) {
    const next = plans.findIndex((p, i) => !order.includes(i) && (p.dependsOn ?? []).every((d) => order.includes(d)));
    if (next < 0) return null;
    order.push(next);
  }
  return order;
}
/** The chain works through KRs by number, so a goal may only be signed when
 * that order already respects every dependency. */
export function checkDependencies(plans: readonly { dependsOn?: readonly number[] }[]) {
  if (plans.some((p) => p.dependsOn?.some((d) => d >= plans.length))) invalid();
  if (!dependencyOrder(plans)) throw new KrPlanError("dependency_cycle");
  if (plans.some((p, i) => p.dependsOn?.some((d) => d >= i))) throw new KrPlanError("dependency_order");
}
/** Puts KRs in an order the chain can run, and renumbers the dependencies. */
export function inDependencyOrder<T extends { dependsOn?: number[] }>(krs: T[]): T[] {
  if (krs.some((k) => k.dependsOn?.some((d) => d >= krs.length))) invalid();
  const order = dependencyOrder(krs);
  if (!order) throw new KrPlanError("dependency_cycle");
  return order.map((i) => ({
    ...krs[i],
    ...(krs[i].dependsOn === undefined ? {} : { dependsOn: krs[i].dependsOn!.map((d) => order.indexOf(d)).sort((a, b) => a - b) }),
  }));
}
/** What is left after one KR is removed. */
export function withoutKr<T extends { dependsOn?: number[] }>(krs: T[], removed: number): T[] {
  return krs
    .filter((_, i) => i !== removed)
    .map((k) => (k.dependsOn === undefined ? k : { ...k, dependsOn: k.dependsOn.filter((d) => d !== removed).map((d) => (d > removed ? d - 1 : d)) }));
}

/** One sample is the default, and a goal without a window does not mention it. */
export function withWindow<T extends KrPlanInput>(kr: T, window: KrPlanInput["window"]): T {
  const next = { ...kr };
  if (window) next.window = window;
  else delete next.window;
  return next;
}

type Metric = Okr["metrics"][number];
/** 0 at the baseline or worse, 1 at the target or better. */
function reached(metric: Metric, current: bigint): number {
  const base = BigInt(metric.baseline),
    target = BigInt(metric.target);
  const done = target > base ? current - base : base - current,
    whole = target > base ? target - base : base - target;
  return done <= 0n ? 0 : done >= whole ? 1 : Number((done * 1_000_000n) / whole) / 1_000_000;
}
export type WindowState = {
  needed: number;
  spanMs: bigint;
  /** Separate Runs measured inside the window, newest first. */
  samples: Observation[];
  /** All of the newest `needed` samples are at the target. */
  met: boolean;
  /** The lowest of the newest `needed` samples; null while there are too few. */
  progress: number | null;
  /** When a met window stops being met unless a new sample arrives. */
  validUntilMs: bigint | null;
};
/** Samples count only under the agreement that produced the current evidence.
 * Older ones may have measured another goal text or another boundary. */
function samplesOf(okr: Okr, index: number, observations: readonly Observation[]): Observation[] {
  const metric = okr.metrics[index];
  const current = observations.find((o) => o.okr_id === okr.id && Number(o.kr_index) === index && o.evidence_id === metric?.evidence_id);
  if (!current) return [];
  const seen = new Set<string>();
  return observations
    .filter((o) => o.okr_id === okr.id && Number(o.kr_index) === index && o.agreement_version === current.agreement_version)
    .sort((a, b) => {
      const d = BigInt(b.sampled_at_ms) - BigInt(a.sampled_at_ms) || BigInt(b.recorded_at_ms) - BigInt(a.recorded_at_ms);
      return d > 0n ? 1 : d < 0n ? -1 : a.id.localeCompare(b.id);
    })
    .filter((o) => !seen.has(o.run_id) && seen.add(o.run_id));
}
export function sampleWindow(okr: Okr, index: number, window: NonNullable<KrPlan["window"]>, observations: readonly Observation[], now: bigint): WindowState {
  const spanMs = BigInt(window.spanMs),
    metric = okr.metrics[index];
  const samples = samplesOf(okr, index, observations).filter((o) => BigInt(o.sampled_at_ms) <= now && now - BigInt(o.sampled_at_ms) <= spanMs);
  const counted = samples.slice(0, window.samples);
  const enough = counted.length === window.samples;
  const progress = enough ? Math.min(...counted.map((o) => reached(metric, BigInt(o.current)))) : null;
  return {
    needed: window.samples,
    spanMs,
    samples,
    met: progress === 1,
    progress,
    validUntilMs: enough ? BigInt(counted[counted.length - 1].sampled_at_ms) + spanMs : null,
  };
}

export type KrState =
  | "verified"
  /** At its target and, where one is set, through its window. Not verified. */
  | "awaiting_verification"
  | "current"
  /** What it depends on is verified; the chain has not reached it. */
  | "unlocked"
  | "waiting"
  /** Later in the order, and nobody stated what it depends on. */
  | "later";
export type KrStatus = { state: KrState; waitingFor: number[]; window: WindowState | null; windowUnknown: boolean };

export function krStatuses(row: OkrSnapshot, plans: readonly KrPlan[] | undefined, now: bigint): KrStatus[] {
  const { okr } = row,
    next = Number(okr.next_kr),
    observations = row.observations.value;
  return okr.metrics.map((metric, i) => {
    const plan = plans?.[i];
    const window = plan?.window && observations ? sampleWindow(okr, i, plan.window, observations, now) : null;
    const windowUnknown = !!plan?.window && !observations;
    const waitingFor = (plan?.dependsOn ?? []).filter((d) => !okr.metrics[d]?.verified);
    const fresh = metric.current !== null && BigInt(metric.sampled_at_ms) <= now && now - BigInt(metric.sampled_at_ms) <= BigInt(metric.max_age_ms);
    const state: KrState = metric.verified
      ? "verified"
      : i === next
        ? fresh && reached(metric, BigInt(metric.current!)) === 1 && !windowUnknown && (!window || window.met)
          ? "awaiting_verification"
          : "current"
        : waitingFor.length
          ? "waiting"
          : plan?.dependsOn
            ? "unlocked"
            : "later";
    return { state, waitingFor, window, windowUnknown };
  });
}

/** A judgement states what it rests on and when. `unknown` names what is
 * missing; it is never a quiet "no". */
export type Judgement = {
  kind: "dependency" | "drift" | "stall";
  verdict: "yes" | "no" | "unknown";
  reason:
    | "dependency_unverified"
    | "dependency_met"
    | "dependency_not_stated"
    | "moved_away"
    | "not_moving_away"
    | "no_gain"
    | "gained"
    | "not_started"
    | "records_unreadable"
    | "latest_sample_expired"
    | "too_few_samples"
    | "too_few_runs";
  krs: number[];
  /** Records it counted. */
  basis: { samples: number; runs: number; best: string | null; latest: string | null };
  sinceMs: string | null;
  asOfMs: string;
};
/** Three finished Runs without a better sample: enough to ask, never a proof. */
export const STALL_RUNS = 3;

export function judge(row: OkrSnapshot, plans: readonly KrPlan[] | undefined, now: bigint): Judgement[] {
  const { okr } = row,
    index = Number(okr.next_kr),
    metric = okr.metrics[index],
    asOfMs = now.toString();
  const none = { samples: 0, runs: 0, best: null, latest: null };
  const out: Judgement[] = [];
  const later = okr.metrics.map((_, i) => i).filter((i) => i > index);
  if (okr.state !== 1 || !metric) return out;
  if (later.length) {
    const held = later.filter((i) => (plans?.[i]?.dependsOn ?? []).some((d) => !okr.metrics[d].verified));
    const unstated = later.filter((i) => !plans?.[i]?.dependsOn);
    out.push({
      kind: "dependency",
      verdict: held.length ? "yes" : unstated.length ? "unknown" : "no",
      reason: held.length ? "dependency_unverified" : unstated.length ? "dependency_not_stated" : "dependency_met",
      krs: held.length ? held : unstated.length ? unstated : later,
      basis: none,
      sinceMs: null,
      asOfMs,
    });
  }
  const say = (kind: "drift" | "stall", verdict: Judgement["verdict"], reason: Judgement["reason"], basis: Judgement["basis"] = none, sinceMs: string | null = null) =>
    out.push({ kind, verdict, reason, krs: [index], basis, sinceMs, asOfMs });
  const observations = row.observations.value,
    executions = row.executions.value;

  const samples = observations ? samplesOf(okr, index, observations) : [];
  const score = (o: Observation) => reached(metric, BigInt(o.current));
  const best = samples.reduce<Observation | null>((b, o) => (!b || score(o) >= score(b) ? o : b), null);
  const seen = { samples: samples.length, runs: 0, best: best?.current ?? null, latest: samples[0]?.current ?? null };
  if (!observations) say("drift", "unknown", "records_unreadable");
  else if (!samples.length) say("drift", "unknown", "not_started");
  else if (now < BigInt(samples[0].sampled_at_ms) || now - BigInt(samples[0].sampled_at_ms) > BigInt(metric.max_age_ms)) say("drift", "unknown", "latest_sample_expired", seen);
  else if (samples.length < 2) say("drift", "unknown", "too_few_samples", seen);
  else if (score(samples[0]) < score(best!)) say("drift", "yes", "moved_away", seen, best!.sampled_at_ms);
  else say("drift", "no", "not_moving_away", seen);

  if (!observations || !executions) return say("stall", "unknown", "records_unreadable"), out;
  // Stopped and unconfirmed Runs say nothing about the approach.
  const finished = executions
    .filter((e: Execution) => Number(e.contract.kr_index) === index && e.contract.agreement_version === okr.agreement_version && e.claim.settled && (e.run.state === 2 || e.run.state === 3))
    .sort((a, b) => (BigInt(a.run.updated_at_ms) < BigInt(b.run.updated_at_ms) ? -1 : 1));
  if (!finished.length) return say("stall", "unknown", "not_started"), out;
  // The Run that first reached the best value, in the order they finished.
  const values = finished.map((e) => samples.find((o) => o.run_id === e.run.id)).map((o) => (o ? score(o) : 0));
  let gained = -1,
    top = 0;
  values.forEach((v, i) => {
    if (v > top) {
      top = v;
      gained = i;
    }
  });
  const since = finished.length - 1 - gained;
  const counted = { ...seen, runs: since };
  const sinceMs = gained >= 0 ? finished[gained].run.updated_at_ms : finished[0].run.created_at_ms;
  if (top === 1 || since === 0) say("stall", "no", "gained", counted);
  else if (since >= STALL_RUNS) say("stall", "yes", "no_gain", counted, sinceMs);
  else say("stall", "unknown", "too_few_runs", counted, sinceMs);
  return out;
}
