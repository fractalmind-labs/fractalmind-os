// What the Agent itself reported about a goal (#153): each request and its
// answer, what is unconfirmed, and what needs checking. Reads the Agent's
// Home on this computer; nothing here is written to the chain.
import { useCallback, useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { useApp } from "./store";
import { ago, Btn, Icon, useLang, useT, type Translate } from "./ui";
import { useAgentLabel } from "./okr-flow";
import { instructAgent } from "../okr-delivery";
import {
  goalRun,
  newWorkForbidden,
  parseReport,
  type AgentReport,
  type CheckReason,
  type Contact,
  type Forbidden,
  type RequestView,
  type Stage,
  type StopView,
} from "../run-receipts";
import { bytesToHex } from "@fractalmind-labs/fractalmind-sdk";
import type { Agent, OkrSnapshot } from "../domain";

const STAGE: Record<Stage, [string, string, string, string]> = {
  written_only: ["warn", "alert", "已写入 Home，没有通知到 Agent", "Written to its Home; the Agent was not told"],
  send_unknown: ["warn", "help", "是否发出未知", "Unknown whether it was sent"],
  sent_unconfirmed: ["muted", "clock", "已发出，待确认", "Sent, not confirmed"],
  accepted: ["info", "check", "已接单，未报告开始", "Accepted, no progress reported"],
  working: ["info", "play", "执行中（Agent 声明）", "Working (Agent claimed)"],
  waiting_input: ["warn", "message", "等你补充", "Waiting for your input"],
  waiting_approval: ["warn", "lock", "等你授权", "Waiting for your approval"],
  waiting_dependency: ["muted", "clock", "等待依赖", "Waiting for a dependency"],
  claimed_done: ["ok", "check", "Agent 声明完成，待你核对", "Agent claims done; yours to verify"],
  failed: ["danger", "x", "Agent 报告失败", "Agent reported failure"],
  stopped: ["muted", "stop", "Agent 确认已停止", "Agent confirmed it stopped"],
  lost: ["danger", "help", "会话已不在，原任务待核对", "Session gone; check the original work"],
  check: ["danger", "help", "待核对", "Needs checking"],
};
const CHECK: Record<CheckReason, [string, string]> = {
  empty_note: ["完成回执没有说明", "The done receipt has no note"],
  no_files: ["完成回执没有列出产物", "The done receipt does not say which files it produced"],
  missing_files: ["列出的产物在 Home 里找不到", "A listed file is not in the Home"],
  missed_instruction: ["有补充说明没有得到处理结果", "An added instruction has no result"],
  done_while_stopping: ["完成与停止同时发生", "Done arrived together with the stop"],
  conflicting_end: ["有互相矛盾的结束回执", "The Agent reported conflicting endings"],
};
const FORBIDDEN: Record<Forbidden, [string, string]> = {
  goal_stopped: ["目标已不在进行中", "the goal is no longer active"],
  agent_revoked: ["Agent 授权已撤销", "the Agent's authority was revoked"],
  host_revoked: ["主机授权已撤销或到期", "the host's authority was revoked or has expired"],
  expired: ["执行约定已到期", "the agreement has expired"],
};
const PROCESS: Record<Exclude<StopView, "none">, [string, string]> = {
  waiting: ["停止通知已发出，Agent 还没有确认停下", "The stop was sent; the Agent has not confirmed it stopped"],
  session_ended: ["会话已结束，没有收到停止回执", "The session has ended, without a stop receipt"],
  confirmed: ["Agent 已确认停下", "The Agent confirmed it stopped"],
};

function StageChip({ stage, t }: { stage: Stage; t: Translate }) {
  const [tone, icon, zh, en] = STAGE[stage];
  return (
    <span className={`st ${tone}`}>
      <Icon name={icon} />
      {t(zh, en)}
    </span>
  );
}

export function ReceiptsView({ row, report }: { row: OkrSnapshot; report: AgentReport }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const run = goalRun(report, row.okr.id);
  const forbidden = app.snapshot ? newWorkForbidden(row, app.snapshot, app.now) : null;
  const contact = (c: Contact | null) =>
    c
      ? `${ago(c.atMs, t, lang, report.checkedAtMs)} · ${c.source === "session" ? t("来源：agent-manager 会话", "source: agent-manager session") : t("来源：Agent 回执", "source: Agent receipt")}`
      : t("没有记录", "none recorded");
  const line = (v: RequestView, title: string) => (
    <div className="item top" key={v.request.id}>
      <span className="grow">
        <span className="strong">{title}</span>
        <span className="small muted" style={{ display: "block" }}>
          {t("发出", "Sent")} {ago(v.request.sentAtMs, t, lang, report.checkedAtMs)}
          {v.note && <> · {v.note}</>}
        </span>
        {v.checks.map((c) => (
          <span className="small" style={{ display: "block" }} key={c}>
            {t(...CHECK[c])}
          </span>
        ))}
      </span>
      <StageChip stage={v.stage} t={t} />
    </div>
  );
  return (
    <div className="col">
      {run.goal ? (
        <div className="list">
          {line(run.goal, t("这个目标", "This goal"))}
          {run.instructions.map((v) => line(v, v.request.summary || t("补充说明", "Added instruction")))}
          {run.stop && line(run.stop, t("停止", "Stop"))}
        </div>
      ) : (
        <div className="muted small">{t("没有投递记录。重新投递后可以跟踪接单和进展。", "No delivery on record. Deliver it again to track acceptance and progress.")}</div>
      )}
      <dl className="kv">
        <dt>{t("最后连接", "Last contact")}</dt>
        <dd>{contact(run.lastContact)}</dd>
        <dt>{t("最后有效进展", "Last real progress")}</dt>
        <dd>{contact(run.lastProgress)}</dd>
        {forbidden && (
          <>
            <dt>{t("新动作", "New actions")}</dt>
            <dd>
              {t("链上已禁止：", "Forbidden on chain: ")}
              {t(...FORBIDDEN[forbidden])}
            </dd>
          </>
        )}
        {(forbidden || run.process !== "none") && run.goal && (
          <>
            <dt>{t("原进程", "Original process")}</dt>
            <dd>{run.process === "none" ? t("待确认停止，还没有发出停止通知", "Not confirmed stopped; no stop was sent") : t(...PROCESS[run.process])}</dd>
          </>
        )}
      </dl>
    </div>
  );
}

/** Where an Agent's Home was last seen here. A session that ended is no longer
 * discovered, and that is exactly when its receipts are needed. The path must
 * still hash to what the chain record pins. */
const homeKey = (agentId: string) => `fractalmind.agent-home.v1.${agentId}`;
export function knownHome(agent: Agent, seen: { home: string; name: string } | null | undefined, store: Pick<Storage, "getItem" | "setItem">) {
  const hash = bytesToHex(Uint8Array.from(agent.workspace_hash as ArrayLike<number>));
  try {
    if (seen) {
      store.setItem(homeKey(agent.id), JSON.stringify({ home: seen.home, name: seen.name, hash }));
      return { home: seen.home, name: seen.name || "main" };
    }
    const saved = JSON.parse(store.getItem(homeKey(agent.id)) ?? "null");
    if (saved && typeof saved.home === "string" && typeof saved.name === "string" && saved.hash === hash) return { home: saved.home, name: saved.name || "main" };
  } catch {
    // Without storage only a running session is known.
  }
  return seen ? { home: seen.home, name: seen.name || "main" } : null;
}

/** The goal page's card, for a goal owned by an agent-manager Agent. */
export function AgentReceipts({ row }: { row: OkrSnapshot }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const { local } = useAgentLabel();
  const owner = app.snapshot?.agents.value?.find((a) => a.id === row.okr.managed_agent) ?? null;
  const here = owner?.runtime === "agent-manager-v1" ? knownHome(owner, local(owner)?.agent, localStorage) : null;
  const home = here?.home ?? null;
  const name = here?.name ?? "main";
  const [report, setReport] = useState<AgentReport | null>(null);
  const [stale, setStale] = useState(false);
  const [message, setMessage] = useState("");
  const [sending, setSending] = useState(false);
  const [failed, setFailed] = useState(false);
  const turn = useRef(0);
  const read = useCallback(async () => {
    if (!home) return;
    const mine = ++turn.current;
    try {
      const next = parseReport(await invoke("fm_agent_receipts", { home, agent: name }));
      if (mine !== turn.current) return;
      setReport(next);
      setStale(false);
    } catch {
      // Keep what was read, and say that it is old.
      if (mine === turn.current) setStale(true);
    }
  }, [home, name]);
  useEffect(() => {
    setReport(null);
    void read();
    const timer = setInterval(() => void read(), 30_000);
    return () => {
      turn.current++;
      clearInterval(timer);
    };
  }, [read]);
  if (owner?.runtime !== "agent-manager-v1" || row.okr.state === 0) return null;
  return (
    <section className="card mt-16" aria-label={t("Agent 回执", "Agent receipts")}>
      <div className="card-h">
        <h2>{t("Agent 回执", "Agent receipts")}</h2>
        {home && <Btn kind="ghost" size="sm" label={t("核对原状态", "Check its state")} onClick={() => void read()} />}
      </div>
      {!home ? (
        <p className="small muted">
          {t("这个 Agent 不在这台电脑上，执行情况未知。请在它所在的电脑查看。", "This Agent is not on this computer, so its state is unknown. Look on its own computer.")}
        </p>
      ) : (
        <>
          {stale && (
            <div className="note warn">
              <Icon name="alert" />
              <div>
                {report
                  ? t(`现在读不到，下面是 ${ago(report.checkedAtMs, t, lang)}的状态。`, `Cannot be read now; this is the state from ${ago(report.checkedAtMs, t, lang)}.`)
                  : t("读不到这个 Agent 的回执，状态未知。", "This Agent's receipts cannot be read; its state is unknown.")}
              </div>
            </div>
          )}
          {report && <ReceiptsView row={row} report={report} />}
          {row.okr.state === 1 && (
            <div className="field mt-16">
              <label htmlFor="r-more">{t("补充说明", "Add an instruction")}</label>
              <textarea id="r-more" className="textarea" rows={2} maxLength={900} value={message} onChange={(e) => setMessage(e.target.value)} />
              {failed && <div className="small">{t("没有确认送达。先看上面的记录，再决定是否重发。", "Delivery was not confirmed. Check the records above before sending it again.")}</div>}
              <div className="card-f">
                <Btn
                  icon="send"
                  label={sending ? t("正在发送…", "Sending…") : t("发送并跟踪", "Send and track")}
                  disabled={sending || !message.trim()}
                  why={t("写下要补充的内容", "Write the instruction")}
                  onClick={async () => {
                    setSending(true);
                    setFailed(false);
                    const ok = await instructAgent({ okrId: row.okr.id, agreementVersion: row.okr.agreement_version, home, agent: name, text: message }).catch(() => false);
                    if (ok) setMessage("");
                    setFailed(!ok);
                    setSending(false);
                    void read();
                  }}
                />
              </div>
            </div>
          )}
        </>
      )}
    </section>
  );
}
