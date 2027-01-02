// What a goal costs, in three units that are never added up (#159): tool
// calls, model tokens and network fees. Each says who measured it and whether
// it can be stopped beforehand. What nobody reported is unknown, not zero, and
// no price is ever made up.
import type { TransactionJournalEntry } from "@fractalmind-labs/fractalmind-sdk";
import type { Execution, OkrSnapshot } from "./domain";
import { enforcement } from "./enforcement";
import type { AgentReport } from "./run-receipts";

/** Who keeps to a limit: "before" stops the next action, "after" only counts. */
export type Control = "before" | "after" | "unknown";
export type InFlight = { runId: string; reserved: bigint; /** The outcome must be looked up before anything new. */ reconcile: boolean; stopping: boolean };
export type ToolSpending = {
  asset: string;
  control: Control;
  limit: bigint;
  /** null: nothing measures it, or it was not read. */
  spent: bigint | null;
  reserved: bigint | null;
  available: bigint | null;
  inFlight: InFlight[];
  state: "ok" | "near" | "reached" | "unknown";
  why: "not_read" | "not_metered" | null;
};
export type ModelSpending = {
  control: "after" | "unknown";
  /** null: nothing was reported at all. */
  reported: { input: number; output: number; models: string[]; source: "agent" | "host" | "both" } | null;
  /** Work whose use was not reported. */
  missing: number;
};
export type FeeSpending = {
  /** Fees of this device only, in MIST. */
  actual: bigint;
  transactions: number;
  /** Sent, without a known outcome. Their estimate is not a cost yet. */
  pending: { count: number; estimated: bigint };
  failed: number;
} | null;
export type Spending = { tools: ToolSpending; model: ModelSpending; fees: FeeSpending };

export const DEFAULT_WARN = 80;
const big = (v: string | bigint) => BigInt(v);

/** Runs once each, whatever was read twice. */
const unique = (rows: Execution[]) => [...new Map(rows.map((e) => [e.run.id, e])).values()];

export function toolSpending(row: OkrSnapshot, runtime: string | undefined, warnPercent = DEFAULT_WARN): ToolSpending {
  const { okr } = row;
  const limit = big(okr.budget_limit);
  const control: Control = enforcement(runtime ?? "").tool_calls === "host" ? "before" : "unknown";
  const base = { asset: okr.budget_asset, control, limit, spent: null, reserved: null, available: null, inFlight: [], state: "unknown" as const };
  // The chain's ledger only moves for Runs of a Host that counts. For any
  // other Agent its zero means that nobody counted.
  if (control !== "before") return { ...base, why: "not_metered" };
  if (!row.budget.value || !row.executions.value) return { ...base, why: "not_read" };
  const { spent, reserved } = row.budget.value;
  const inFlight = unique(row.executions.value)
    .filter((e) => !e.claim.settled)
    .map((e) => ({ runId: e.run.id, reserved: big(e.claim.reserved), reconcile: e.run.state === 4, stopping: e.run.stop_requested }));
  const committed = spent + reserved;
  const available = committed >= limit ? 0n : limit - committed;
  const consistent = inFlight.reduce((n, r) => n + r.reserved, 0n) === reserved;
  return {
    ...base,
    spent,
    // Reserved calls are set aside, not used.
    reserved,
    // A ledger and its Runs read at different moments give no number to plan on.
    available: consistent ? available : null,
    inFlight,
    state: !available ? "reached" : committed * 100n >= limit * BigInt(warnPercent) ? "near" : "ok",
    why: null,
  };
}

/** `host`: usage found in signed results, by Run. */
export function modelSpending(row: OkrSnapshot, report: AgentReport | null | undefined, host: { runId: string; input: number; output: number; model: string }[] = []): ModelSpending {
  const mine = (report?.requests ?? []).filter((r) => r.okrId === row.okr.id);
  const said = mine.map((r) => (report?.receipts ?? []).filter((x) => x.request === r.id && x.usage).at(-1)?.usage ?? null);
  const runs = [...new Map(host.map((h) => [h.runId, h])).values()];
  const all = [...said.filter((u): u is NonNullable<typeof u> => !!u), ...runs];
  const finished = unique(row.executions.value ?? []).filter((e) => [2, 3, 4].includes(e.run.state)).length;
  const agentRows = all.length - runs.length;
  return {
    control: all.length ? "after" : "unknown",
    reported: all.length
      ? {
          // Each receipt carries its request's total, so the last one counts.
          input: all.reduce((n, u) => n + u.input, 0),
          output: all.reduce((n, u) => n + u.output, 0),
          models: [...new Set(all.map((u) => u.model).filter(Boolean))],
          source: agentRows && runs.length ? "both" : runs.length ? "host" : "agent",
        }
      : null,
    missing: said.filter((u) => !u).length + Math.max(0, finished - runs.length),
  };
}

/** Whether an attempt on this device was for this goal. */
export const feeOf = (row: OkrSnapshot) => {
  const ids = [row.okr.id, `okr-draft:${row.okr.org_id}:${row.okr.logical_id}`, ...(row.executions.value ?? []).map((e) => e.run.id)];
  return (e: Pick<TransactionJournalEntry, "requestId">) => ids.some((id) => e.requestId.includes(id));
};
export function feeSpending(row: OkrSnapshot, entries: TransactionJournalEntry[] | null): FeeSpending {
  if (!entries) return null;
  const mine = [...new Map(entries.filter(feeOf(row)).map((e) => [e.digest, e])).values()];
  const known = mine.filter((e) => e.status !== "pending" && e.actualGas !== undefined);
  const pending = mine.filter((e) => !known.includes(e));
  return {
    // A failed transaction is charged too. Some calls return more than they cost.
    actual: known.reduce((n, e) => n + big(e.actualGas!), 0n),
    transactions: known.length,
    pending: { count: pending.length, estimated: pending.reduce((n, e) => n + big(e.estimatedGas), 0n) },
    failed: mine.filter((e) => e.status === "failed").length,
  };
}

/** What a new agreement would change, for a person to confirm (#159). */
export function budgetChange(row: OkrSnapshot, runtime: string | undefined, nextLimit: string): { from: bigint; to: bigint; spent: bigint | null; blocked: "invalid" | "below_used" | "unsettled" | null } | null {
  if (row.okr.state === 0) return null;
  const from = big(row.okr.budget_limit);
  const valid = /^[1-9][0-9]{0,18}$/.test(nextLimit);
  const to = valid ? big(nextLimit) : 0n;
  const ledger = row.budget.value;
  const metered = enforcement(runtime ?? "").tool_calls === "host";
  return {
    from,
    to,
    // Counted calls stay on the goal, whoever takes it next.
    spent: ledger && (metered || ledger.spent > 0n) ? ledger.spent : null,
    blocked: !valid ? "invalid" : !ledger ? null : ledger.reserved > 0n ? "unsettled" : to < ledger.spent ? "below_used" : null,
  };
}

// The reminder is this device's own; it limits and permits nothing.
const warnKey = (okrId: string) => `fractalmind.v2.budget-warning.v1.${okrId}`;
export function loadWarn(okrId: string, store?: Pick<Storage, "getItem">): number {
  try {
    const n = Number((store ?? localStorage).getItem(warnKey(okrId)));
    return Number.isInteger(n) && n >= 10 && n <= 100 ? n : DEFAULT_WARN;
  } catch {
    return DEFAULT_WARN;
  }
}
export function saveWarn(okrId: string, percent: number, store?: Pick<Storage, "setItem">) {
  try {
    (store ?? localStorage).setItem(warnKey(okrId), String(percent));
  } catch {
    // It then lasts as long as the page.
  }
}
