// App v2 (#157): one reading of what Agents on this computer report, and of
// signed requests on the chain, shared by every view. Nothing is stored here:
// after a restart or an emptied cache the same sources give the same list.
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { invoke, isTauri } from "@tauri-apps/api/core";
import { AppContext, useApp } from "./store";
import { useAgentLabel } from "./okr-flow";
import { knownHome } from "./receipts";
import { NO_WORK, type Work } from "./inbox";
import { ChainReadSession } from "../chain";
import { readDirectApprovalQueue } from "../direct-approval-queue";
import { goalPullRequest } from "../ci-report";
import { reviewLogicalId } from "../diagnosis-review";
import { readRecordPointer } from "../record-pointer";
import { parseReport, type AgentReport } from "../run-receipts";

const EVERY_MS = 30_000;
export type WorkState = Work & { refresh: () => Promise<void> };

export function WorkProvider({ children }: { children: ReactNode }) {
  const app = useApp();
  const { local, sessions } = useAgentLabel();
  const [work, setWork] = useState<Work>(NO_WORK);
  const turn = useRef(0);
  const org = app.snapshot?.organization.objectId ?? "";
  const goals = (app.snapshot?.okrs.value ?? []).filter((r) => r.okr.state === 1 || r.okr.state === 2);
  const readable = !app.deviceProfile || !!app.permission?.read;
  const agents = app.snapshot?.agents.value ?? [];
  // Read again when any of these change, and on a timer.
  const scope = JSON.stringify([org, app.deviceProfile, readable, app.reachable, sessions.length, agents.map((a) => [a.id, a.version, a.revoked]), goals.map((r) => [r.okr.id, r.okr.version, app.okrTexts.has(r.okr.id)])]);
  const read = useCallback(async () => {
    const mine = ++turn.current;
    if (!app.profile || !app.snapshot || !readable) return setWork(NO_WORK);
    const homes = new Map<string, { home: string; name: string; okrs: string[] }>();
    if (isTauri() && app.deviceProfile)
      for (const r of goals) {
        const owner = agents.find((a) => a.id === r.okr.managed_agent);
        const here = owner?.runtime === "agent-manager-v1" ? knownHome(owner, local(owner)?.agent, localStorage) : null;
        if (!here) continue;
        const key = `${here.home}\n${here.name}`;
        homes.set(key, { ...here, okrs: [...(homes.get(key)?.okrs ?? []), r.okr.id] });
      }
    const reports = new Map<string, AgentReport | null>();
    const decidedAtMs = new Map<string, number>();
    const chain = new ChainReadSession(app.profile);
    const [, , approvals] = await Promise.all([
      Promise.all(
        [...homes.values()].map(async (h) => {
          const report = await (invoke("fm_agent_receipts", { home: h.home, agent: h.name }) as Promise<unknown>).then(parseReport).catch(() => null);
          for (const id of h.okrs) reports.set(id, report);
        }),
      ),
      Promise.all(
        goals
          .filter((r) => goalPullRequest(app.okrTexts.get(r.okr.id)?.objective ?? ""))
          .map(async (r) => {
            try {
              const { pointer } = await readRecordPointer(chain, org, "evidence", reviewLogicalId(r.okr));
              if (pointer) decidedAtMs.set(r.okr.id, Number((await chain.sdk.productRecord.getRecord(pointer.record_id)).created_at_ms));
            } catch {
              // Unknown: the entry stays until it is known to be decided.
            }
          }),
      ),
      app.reachable && app.snapshot.agents.value ? readDirectApprovalQueue(chain, org, agents.filter((a) => a.runtime === "bounded-process-v1" && !a.revoked)).catch(() => null) : null,
    ]);
    if (mine === turn.current) setWork({ reports, decidedAtMs, approvals });
  }, [scope]);
  useEffect(() => {
    // Another organization's or device's entries are gone at once.
    setWork(NO_WORK);
    void read();
    const timer = setInterval(() => {
      if (!document.hidden) void read();
    }, EVERY_MS);
    return () => {
      turn.current++;
      clearInterval(timer);
    };
  }, [read]);
  const value = useMemo(() => ({ ...app, work: { ...work, refresh: read } }), [app, work, read]);
  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}
