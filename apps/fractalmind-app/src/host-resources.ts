import type { VerifiedHostObservation } from "./host-signatures";

/** One sample of a Host's own counters, from its signed heartbeat (#51). It
 * describes the moment it was taken. */
export type HostResources = {
  sampledAtMs: number;
  /** Busy share of all cores over cpuWindowMs, 0 to 100. null: not measured. */
  cpuPercent: number | null;
  cpuWindowMs: number | null;
  memoryTotal: number;
  memoryUsed: number;
};
/** A Host samples every 30 s. Later than this, a sample says how it was. */
export const SAMPLE_VALID_MS = 90_000;
/** About two hours of reads every 30 s. */
export const KEEP = 240;
const WINDOW = 5 * 60_000;

const whole = (v: unknown, max = Number.MAX_SAFE_INTEGER): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0 && v <= max;

/** null: absent, or not a sample of this heartbeat. Never a reason to doubt
 * the heartbeat itself, and never replaced by a guess. */
export function hostResources(value: unknown, observedAtMs: number): HostResources | null {
  if (!value || typeof value !== "object") return null;
  const r = value as Record<string, unknown>;
  const cpu = r.cpu_permille === undefined ? null : r.cpu_permille;
  if (
    !whole(r.sampled_at_ms, observedAtMs) ||
    observedAtMs - r.sampled_at_ms > 60_000 ||
    !whole(r.memory_total_bytes) ||
    r.memory_total_bytes === 0 ||
    !whole(r.memory_available_bytes, r.memory_total_bytes) ||
    (cpu !== null && (!whole(cpu, 1000) || !whole(r.cpu_window_ms, WINDOW) || r.cpu_window_ms === 0))
  )
    return null;
  return {
    sampledAtMs: r.sampled_at_ms,
    cpuPercent: cpu === null ? null : (cpu as number) / 10,
    cpuWindowMs: cpu === null ? null : (r.cpu_window_ms as number),
    memoryTotal: r.memory_total_bytes,
    memoryUsed: r.memory_total_bytes - r.memory_available_bytes,
  };
}
export const memoryPercent = (r: HostResources) => (r.memoryUsed / r.memoryTotal) * 100;
/** Whether it may be called the present. */
export const isCurrent = (r: HostResources, online: boolean, nowMs: number) => online && nowMs - r.sampledAtMs >= -5000 && nowMs - r.sampledAtMs < SAMPLE_VALID_MS;

type Store = Pick<Storage, "getItem" | "setItem">;
/** The samples this device has read, so that a Host that went away still shows
 * its last one. Only verified samples get in. Losing them loses nothing else. */
export class ResourceLog {
  private readonly rows = new Map<string, HostResources[]>();
  private readonly key: string;
  constructor(
    scope: { network: string; organizationId: string },
    private readonly store: Store | null,
  ) {
    this.key = `fractalmind.app.host-resources.v1:${JSON.stringify([scope.network, scope.organizationId])}`;
    try {
      const saved = JSON.parse(store?.getItem(this.key) ?? "{}") as Record<string, unknown>;
      for (const [address, list] of Object.entries(saved)) {
        if (!/^0x[0-9a-f]{64}$/.test(address) || !Array.isArray(list)) continue;
        const good = list.filter(
          (r): r is HostResources =>
            !!r && whole(r.sampledAtMs) && whole(r.memoryTotal) && r.memoryTotal > 0 && whole(r.memoryUsed, r.memoryTotal) && (r.cpuPercent === null || (typeof r.cpuPercent === "number" && r.cpuPercent >= 0 && r.cpuPercent <= 100)),
        );
        if (good.length) this.rows.set(address, good.slice(-KEEP));
      }
    } catch {
      /* A damaged copy is the same as none. */
    }
  }
  add(observations: VerifiedHostObservation[]): boolean {
    let changed = false;
    for (const o of observations) {
      const r = o.state === "verified" ? o.resources : null;
      if (!r) continue;
      const list = this.rows.get(o.address) ?? [];
      // Another entry or a slower read can bring an older sample.
      if (list.length && list[list.length - 1].sampledAtMs >= r.sampledAtMs) continue;
      this.rows.set(o.address, [...list, r].slice(-KEEP));
      changed = true;
    }
    if (changed)
      try {
        this.store?.setItem(this.key, JSON.stringify(Object.fromEntries(this.rows)));
      } catch {
        /* Kept for this session only. */
      }
    return changed;
  }
  series(address: string): HostResources[] {
    return this.rows.get(address) ?? [];
  }
}

/** Points of one line per stretch without a gap. A time without samples is
 * left open instead of being joined up. */
export function trend(samples: HostResources[], value: (r: HostResources) => number | null, size: { width: number; height: number }): string[] {
  const from = samples[0]?.sampledAtMs,
    span = (samples.at(-1)?.sampledAtMs ?? 0) - (from ?? 0);
  if (from === undefined || span <= 0) return [];
  const lines: string[][] = [[]];
  let last: number | null = null;
  for (const r of samples) {
    const v = value(r);
    if (v === null || (last !== null && r.sampledAtMs - last > SAMPLE_VALID_MS)) lines.push([]);
    if (v === null) continue;
    last = r.sampledAtMs;
    lines.at(-1)!.push(`${(((r.sampledAtMs - from) / span) * size.width).toFixed(1)},${((1 - Math.min(100, Math.max(0, v)) / 100) * size.height).toFixed(1)}`);
  }
  return lines.filter((l) => l.length > 1).map((l) => l.join(" "));
}
