import type { Agent, Membership } from "./domain";
import type { ToolLimits } from "./enforcement";

/** An Agent's readiness, checked by its own agent-manager in the environment a
 * delivered goal runs in (#152). A result describes one host, instance,
 * workspace, authority and launch configuration at one time, and is not used
 * for anything else. Kept in memory only. */
export type CheckId = "config" | "runtime" | "workspace" | "tool" | "login" | "model";
export type CheckStatus = "ok" | "failed" | "unknown";
export type Check = { id: CheckId; status: CheckStatus; code: string; atMs: number };
export type PreflightReport = {
  checkedAtMs: number;
  fingerprint: string | null;
  account: string | null;
  tool: string | null;
  version: string | null;
  toolLimits: ToolLimits;
  checks: Check[];
};
export type Preflight = PreflightReport & { scope: string };

export const PREFLIGHT_VALID_MS = 10 * 60_000;
const IDS: CheckId[] = ["config", "runtime", "workspace", "tool", "login", "model"];
const LIMITS: ToolLimits[] = ["read_only", "workspace_write", "bypassed", "unknown"];

export class PreflightError extends Error {
  constructor(readonly code: "unsupported" | "invalid_report" | "not_run") {
    super(code);
  }
}

const optional = (v: unknown, pattern: RegExp) => {
  if (v === null) return null;
  if (typeof v !== "string" || !pattern.test(v)) throw new PreflightError("invalid_report");
  return v;
};
export function parsePreflight(text: string, nowMs = Date.now()): PreflightReport {
  let v: Record<string, unknown>;
  try {
    v = JSON.parse(text);
  } catch {
    throw new PreflightError("invalid_report");
  }
  const at = typeof v?.checked_at === "string" ? Date.parse(v.checked_at) : NaN;
  if (
    v?.schema !== "agent-manager.preflight.v1" ||
    !Number.isFinite(at) ||
    at > nowMs + 60_000 ||
    !LIMITS.includes(v.tool_limits as ToolLimits) ||
    !Array.isArray(v.checks) ||
    !v.checks.length ||
    v.checks.length > IDS.length
  )
    throw new PreflightError("invalid_report");
  const checks = (v.checks as Record<string, unknown>[]).map((c) => {
    if (
      !IDS.includes(c?.id as CheckId) ||
      !["ok", "failed", "unknown"].includes(c.status as string) ||
      typeof c.code !== "string" ||
      !/^[a-z_]{2,32}$/.test(c.code) ||
      (c.status === "ok") !== (c.code === "ok")
    )
      throw new PreflightError("invalid_report");
    return { id: c.id as CheckId, status: c.status as CheckStatus, code: c.code, atMs: at };
  });
  if (new Set(checks.map((c) => c.id)).size !== checks.length) throw new PreflightError("invalid_report");
  return {
    checkedAtMs: at,
    fingerprint: optional(v.fingerprint, /^[0-9a-f]{64}$/),
    account: optional(v.account, /^[0-9a-f]{16}$/),
    tool: optional(v.tool, /^[a-z-]{1,32}$/),
    version: optional(v.version, /^[\w.+-]{1,48}$/),
    toolLimits: v.tool_limits as ToolLimits,
    checks,
  };
}

/** The chain facts a result belongs to. Any change makes it unusable. */
export function preflightScope(agent: Agent, member: Membership | null | undefined) {
  return JSON.stringify([
    agent.org_id,
    agent.id,
    agent.version,
    agent.instance_id,
    agent.host_address,
    Array.from(agent.workspace_hash as ArrayLike<number>),
    member?.id ?? null,
    member?.version ?? null,
    member?.revoked ?? null,
  ]);
}

/** Folds a repeated check into the earlier result. If the configuration
 * changed in between, nothing of the earlier result is kept; if only the
 * signed-in account did, what was learned with the old one is dropped. */
export function mergePreflight(before: Preflight | null, next: Preflight): Preflight {
  if (!before || before.scope !== next.scope || !next.fingerprint || before.fingerprint !== next.fingerprint) return next;
  const switched = next.account !== null && before.account !== null && next.account !== before.account;
  const redone = new Set(next.checks.map((c) => c.id));
  const kept = before.checks.filter((c) => !redone.has(c.id) && !(switched && (c.id === "model" || c.id === "login")));
  return {
    ...next,
    account: next.account ?? before.account,
    version: next.version ?? before.version,
    checks: [...kept, ...next.checks].sort((a, b) => IDS.indexOf(a.id) - IDS.indexOf(b.id)),
  };
}

export type Gate = "ready" | "ready_with_unknowns" | "failed" | "needs_check";
/** Whether a result lets a goal start now. A failed or unusable result never
 * does; a check that could not be made is shown, not treated as a pass. */
export function preflightGate(result: Preflight | null | undefined, scope: string, nowMs: number): Gate {
  if (!result || result.scope !== scope || !result.fingerprint) return result?.scope === scope && failedChecks(result).length ? "failed" : "needs_check";
  if (failedChecks(result).length) return "failed";
  const fresh = (c: Check) => nowMs - c.atMs < PREFLIGHT_VALID_MS && c.atMs <= nowMs + 60_000;
  const required: CheckId[] = ["runtime", "workspace", "tool", "login"];
  if (!required.every((id) => result.checks.some((c) => c.id === id && fresh(c)))) return "needs_check";
  return result.checks.some((c) => c.status === "unknown") ? "ready_with_unknowns" : "ready";
}
export const failedChecks = (r: PreflightReport) => r.checks.filter((c) => c.status === "failed").map((c) => c.id);

type Invoke = (command: string, args: Record<string, unknown>) => Promise<unknown>;
export async function runPreflight(
  invoke: Invoke,
  input: { home: string; agent: string; scope: string; only?: CheckId[]; modelTrial?: boolean },
): Promise<Preflight> {
  let text: unknown;
  try {
    text = await invoke("fm_agent_preflight", {
      home: input.home,
      agent: input.agent,
      // "config" is not a check of its own; fixing it needs the whole run.
      only: input.only?.includes("config") ? [] : (input.only ?? []),
      modelTrial: input.modelTrial ?? false,
    });
  } catch (e) {
    const code = e instanceof Error ? e.message : String(e);
    throw new PreflightError(code === "PreflightUnsupported" || code === "AgentManagerMissing" ? "unsupported" : "not_run");
  }
  if (typeof text !== "string") throw new PreflightError("invalid_report");
  return { ...parsePreflight(text), scope: input.scope };
}
