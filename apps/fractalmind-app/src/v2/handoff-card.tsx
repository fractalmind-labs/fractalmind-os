// A paused goal changes hands (#171): first whether the earlier Agent really
// stopped, then the record a person checks, then the usual assignment with its
// own readiness check, fee and signature.
import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { bytesToHex } from "@fractalmind-labs/fractalmind-sdk";
import { useApp } from "./store";
import { Btn, Icon, useT } from "./ui";
import { AssignFlow, useAgentLabel } from "./okr-flow";
import { knownHome } from "./receipts";
import { usePreflight } from "./preflight";
import { goalRun, parseReport, type AgentReport } from "../run-receipts";
import { draftHandoff, editHandoff, handoffGate, handoffMissing, parseHandoffs, type Handoff, type HandoffGate, type Workspace } from "../handoff";
import type { Agent, OkrSnapshot } from "../domain";

const WHY: Record<Extract<HandoffGate, { ok: false }>["why"], [string, string]> = {
  pause_first: ["先暂停目标，再换 Agent。", "Pause the goal before changing its Agent."],
  not_here: ["原 Agent 不在这台电脑上，或读不到它的记录。是否还在执行未知，现在只能查看。请在它所在的电脑上交接。", "The earlier Agent is not on this computer or its records cannot be read. Whether it still works is unknown, so this is view-only. Hand over on its own computer."],
  unknown: ["不知道原 Agent 是否还在执行，现在只能查看。", "It is not known whether the earlier Agent still works, so this is view-only."],
  still_running: ["原 Agent 的会话还在，也没有确认停下。等它确认，或在终端里结束它，再重新检查。", "The earlier Agent's session is there and it has not confirmed it stopped. Wait for it, or end it in its terminal, then check again."],
  ask_person: ["原 Agent 的会话已结束，但没有停止回执。请确认它没有留下还在运行的命令。", "The earlier Agent's session ended without a stop receipt. Confirm that it left no command running."],
  uncommitted: ["原工作区有没提交的改动，另一个工作区看不到。先提交，再重新检查。", "The earlier workspace has uncommitted changes that the other one cannot see. Commit them, then check again."],
};
const BASIS: Record<Handoff["stop"], [string, string]> = {
  confirmed: ["原 Agent 已确认停下", "The earlier Agent confirmed it stopped"],
  ended: ["原 Agent 已报告结束", "The earlier Agent reported an end"],
  never_started: ["原 Agent 没有收到过这个目标", "The earlier Agent never received this goal"],
  person_confirmed: ["会话已结束，你确认没有遗留进程", "The session ended and you confirmed nothing is left running"],
};
const list = (s: string) => s.split("\n").map((x) => x.trim()).filter(Boolean);

/** The earlier Agent's records and workspace, read on demand. */
export function useEarlierWork(agent: Agent | null) {
  const { local } = useAgentLabel();
  const here = agent ? knownHome(agent, local(agent)?.agent, localStorage) : null;
  const [state, setState] = useState<{ report: AgentReport; handoffs: unknown; workspace: Workspace } | null>(null);
  const [reading, setReading] = useState(false);
  const read = async () => {
    if (!here) return;
    setReading(true);
    try {
      const [raw, workspace] = await Promise.all([
        invoke("fm_agent_receipts", { home: here.home, agent: here.name }) as Promise<{ handoffs?: unknown }>,
        invoke("fm_agent_workspace", { home: here.home }) as Promise<Workspace>,
      ]);
      setState({ report: parseReport(raw), handoffs: raw.handoffs, workspace });
    } catch {
      setState(null);
    }
    setReading(false);
  };
  useEffect(() => {
    setState(null);
    void read();
  }, [here?.home, here?.name]);
  return { here, state, reading, read };
}

export function HandoffHistory({ records }: { records: Handoff[] }) {
  const t = useT();
  const [copied, setCopied] = useState(false);
  if (!records.length) return null;
  return (
    <div>
      <div className="row between">
        <span className="label">{t("交接记录", "Handoff records")}</span>
        <Btn
          size="sm"
          kind="ghost"
          icon="copy"
          label={copied ? t("已复制", "Copied") : t("复制全部（JSON）", "Copy all (JSON)")}
          onClick={() => void navigator.clipboard?.writeText(JSON.stringify(records, null, 2)).then(() => setCopied(true), () => {})}
        />
      </div>
      {records.map((h) => (
        <div className="small" key={h.createdAt + h.to.agentId}>
          {h.createdAt.slice(0, 16).replace("T", " ")} · {h.from.tool ?? t("未知工具", "unknown tool")} {h.from.version ?? ""} → {h.to.tool ?? t("未知工具", "unknown tool")} {h.to.version ?? ""} ·{" "}
          {t(`${h.checkpoints.length} 个检查点，${h.next.length} 项待办`, `${h.checkpoints.length} checkpoints, ${h.next.length} to do`)}
        </div>
      ))}
    </div>
  );
}

export function HandoffFlow({ row, from, to, limit, paths, onAssigned }: { row: OkrSnapshot; from: Agent; to: Agent; limit: string; paths: string[]; onAssigned: () => void }) {
  const app = useApp();
  const t = useT();
  const { label } = useAgentLabel();
  const earlier = useEarlierWork(from);
  const before = usePreflight(from),
    after = usePreflight(to);
  const [confirmed, setConfirmed] = useState(false);
  const [text, setText] = useState<{ checkpoints: string; open: string; next: string } | null>(null);
  const [record, setRecord] = useState<Handoff | null>(null);
  const hash = bytesToHex(Uint8Array.from(from.workspace_hash as ArrayLike<number>));
  const sameWorkspace = from.host_address === to.host_address && hash === bytesToHex(Uint8Array.from(to.workspace_hash as ArrayLike<number>));
  const run = earlier.state ? goalRun(earlier.state.report, row.okr.id) : null;
  const gate = handoffGate({ okrState: row.okr.state, run, report: earlier.state?.report ?? null, personConfirmed: confirmed, sameWorkspace, workspace: earlier.state?.workspace ?? null });
  const words = app.okrTexts.get(row.okr.id);
  const draft =
    run && earlier.state
      ? draftHandoff({
          row,
          run,
          objective: words?.objective ?? "",
          krTitles: words?.krTitles ?? [],
          from: { agentId: from.id, tool: before.result?.tool ?? null, version: before.result?.version ?? null },
          to: { agentId: to.id, tool: after.result?.tool ?? null, version: after.result?.version ?? null },
          workspace: earlier.state.workspace,
          workspaceHash: hash,
          sameWorkspace,
          stop: gate.ok ? gate.basis : "person_confirmed",
        })
      : null;
  const shown = draft && (text ?? { checkpoints: draft.checkpoints.join("\n"), open: draft.open.join("\n"), next: draft.next.join("\n") });
  const final = draft && shown ? editHandoff(draft, { checkpoints: list(shown.checkpoints), open: list(shown.open), next: list(shown.next) }) : null;
  const missing = final && handoffMissing(final);
  // Fixed once the person goes on: what they checked is what is delivered.
  if (record) return <AssignFlow okrId={row.okr.id} agent={to} budgetLimit={limit} allowedPaths={paths} handoff={record} onAssigned={onAssigned} />;
  const area = (key: "checkpoints" | "open" | "next", zh: string, en: string) => (
    <div className="field full">
      <label htmlFor={`h-${key}`}>{t(zh, en)}</label>
      <textarea id={`h-${key}`} className="textarea" rows={3} value={shown![key]} onChange={(e) => setText({ ...shown!, [key]: e.target.value })} />
    </div>
  );
  return (
    <div className="col">
      <div className="small">
        {label(from)} → <strong>{label(to)}</strong>
      </div>
      {gate.ok ? (
        <div className="calm">
          <Icon name="check" />
          <span>{t(...BASIS[gate.basis])}</span>
        </div>
      ) : (
        <div className="note warn">
          <Icon name="alert" />
          <div>
            <div>{t(...WHY[gate.why])}</div>
            {gate.why === "ask_person" && (
              <label className="check mt-4">
                <input type="checkbox" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} />
                {t("我已检查，没有遗留的进程", "I checked; nothing is left running")}
              </label>
            )}
            <Btn size="sm" kind="ghost" disabled={earlier.reading || !earlier.here} label={t("重新检查", "Check again")} onClick={() => void earlier.read()} />
          </div>
        </div>
      )}
      {draft && final && (
        <div className="form-grid">
          <div className="field full small">
            {t("工作区", "Workspace")} {sameWorkspace ? t("不变", "unchanged") : t("不同，新 Agent 要先取得这个提交", "differs; the new Agent must get this commit first")} ·{" "}
            <span className="mono">{draft.workspace.commit?.slice(0, 12) ?? t("没有 git 提交", "no git commit")}</span>
            {!!draft.workspace.uncommitted && ` · ${t(`${draft.workspace.uncommitted} 处未提交`, `${draft.workspace.uncommitted} uncommitted`)}`}
            <br />
            {t("预算", "Budget")} {draft.budget.spent ?? t("已用未知", "used unknown")} / {draft.budget.limit} {draft.budget.asset}{" "}
            {t("（换 Agent 不会清零）", "(not reset by changing Agents)")}
          </div>
          {area("checkpoints", "已完成（原 Agent 声明，每行一条）", "Done (claimed by the earlier Agent, one per line)")}
          {area("open", "未决事项", "Open items")}
          {area("next", "下一步", "Next steps")}
          {draft.evidence.length > 0 && (
            <div className="field full">
              <span className="label">{t("产物", "Files")}</span>
              {draft.evidence.map((e) => (
                <div className="small mono" key={e.path}>
                  {e.path} {!e.present && t("（找不到）", "(not found)")}
                </div>
              ))}
            </div>
          )}
          <div className="field full small muted">
            {t("不会带上对话、凭据、旧审批或授权。新 Agent 会重新自检，需要时重新请你批准。", "No conversation, credential, earlier approval or permission is passed on. The new Agent is checked again and asks you again when it needs approval.")}
          </div>
        </div>
      )}
      <div className="row">
        <Btn
          kind="primary"
          disabled={!gate.ok || !final || !!missing}
          why={
            !gate.ok
              ? t("先确认原 Agent 已停下", "First confirm that the earlier Agent stopped")
              : missing === "next"
                ? t("写下至少一项下一步", "Write at least one next step")
                : t("目标内容还没有读到", "The goal's text has not been read yet")
          }
          label={t("下一步：检查新 Agent", "Next: check the new Agent")}
          onClick={() => setRecord(final)}
        />
      </div>
      {earlier.state && <HandoffHistory records={parseHandoffs(earlier.state.handoffs, row.okr.id)} />}
    </div>
  );
}
