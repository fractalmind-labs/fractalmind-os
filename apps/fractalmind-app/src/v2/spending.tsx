// App v2 (#159): tool calls, model use and network fees of one goal, apart.
import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { IndexedDbTransactionJournal, type TransactionJournalEntry } from "@fractalmind-labs/fractalmind-sdk";
import { useApp } from "./store";
import { Btn, Icon, shortId, sui, useT } from "./ui";
import { session } from "./okr-flow";
import { nav } from "./model";
import { NativeExecutionResults } from "../execution-results";
import { budgetChange, feeSpending, loadWarn, modelSpending, saveWarn, toolSpending, type Control, type Spending } from "../spending";
import type { Agent, OkrSnapshot } from "../domain";

const CONTROL: Record<Control, [string, string, string]> = {
  before: ["ok", "执行前可拦截", "Stopped before it is exceeded"],
  after: ["muted", "只能事后统计", "Counted afterwards only"],
  unknown: ["warn", "无法限制，用量未知", "Not limited; use unknown"],
};
const STOP: Record<string, [string, string]> = {
  budget: ["额度用完，不再开始新动作", "the limit is reached; nothing new starts"],
  expired: ["执行约定已到期", "the agreement has expired"],
  permission: ["执行资格已失效", "the authority to run is no longer valid"],
  failed: ["最近一次执行失败", "the last run failed"],
  stopped: ["已请求停止", "a stop was requested"],
  unknown: ["有结果未知，先核对，不重复执行", "an outcome is unknown; check it first, nothing is repeated"],
  paused: ["负责人已暂停", "paused by the owner"],
};

export type HostUsage = { runId: string; input: number; output: number; model: string };
export function SpendingView({ s, stop, onModel, reading }: { s: Spending; stop: string | null; onModel?: () => void; reading?: boolean }) {
  const t = useT();
  const { tools, model, fees } = s;
  const head = (label: string, control: Control) => (
    <div className="row between wrap">
      <span className="strong">{label}</span>
      <span className={`chip ${CONTROL[control][0]}`}>{t(CONTROL[control][1], CONTROL[control][2])}</span>
    </div>
  );
  return (
    <div className="col">
      {stop && STOP[stop] && (
        <div className="note warn">
          <Icon name="pause" />
          <div>
            {t("现在停着：", "Stopped now: ")}
            {t(...STOP[stop])}
          </div>
        </div>
      )}
      <div>
        {head(t("工具次数", "Tool calls"), tools.control)}
        {tools.why === "not_metered" ? (
          <div className="small">{t(`约定写明上限 ${tools.limit}，但这个 Agent 不回报次数，已用未知。`, `The agreement states a limit of ${tools.limit}, but this Agent reports no count; used is unknown.`)}</div>
        ) : tools.why === "not_read" ? (
          <div className="small">{t(`上限 ${tools.limit}。账目没有读到，已用未知。`, `Limit ${tools.limit}. The ledger was not read; used is unknown.`)}</div>
        ) : (
          <>
            <dl className="kv">
              <dt>{t("上限", "Limit")}</dt>
              <dd>{String(tools.limit)}</dd>
              <dt>{t("已用", "Used")}</dt>
              <dd>{String(tools.spent)}</dd>
              <dt>{t("在途预留", "Set aside for runs")}</dt>
              <dd>{String(tools.reserved)}</dd>
              <dt>{t("还能用", "Available")}</dt>
              <dd>{tools.available === null ? t("核对中，账目与执行记录还不一致", "being checked; the ledger and the runs do not agree yet") : String(tools.available)}</dd>
            </dl>
            {tools.inFlight.map((r) => (
              <div className="small muted" key={r.runId}>
                Run {shortId(r.runId)} · {t(`预留 ${r.reserved}`, `${r.reserved} set aside`)}
                {r.reconcile ? ` · ${t("结果未知，先核对", "outcome unknown; check first")}` : r.stopping ? ` · ${t("已请求停止", "stop requested")}` : ""}
              </div>
            ))}
            {tools.state === "near" && <div className="small">{t("接近上限。", "Close to the limit.")}</div>}
            {tools.state === "reached" && <div className="small">{t("已到上限，不再开始新动作。", "The limit is reached; nothing new starts.")}</div>}
          </>
        )}
      </div>
      <div>
        {head(t("模型用量", "Model use"), model.control)}
        {model.reported ? (
          <div className="small">
            {t(`输入 ${model.reported.input}，输出 ${model.reported.output} 个 token`, `${model.reported.input} tokens in, ${model.reported.output} out`)}
            {model.reported.models.length > 0 && ` · ${model.reported.models.join(t("、", ", "))}`}
            {" · "}
            {model.reported.source === "host" ? t("主机记录", "recorded by the Host") : model.reported.source === "agent" ? t("Agent 声明", "Agent claimed") : t("主机记录与 Agent 声明", "recorded by the Host and claimed by the Agent")}
          </div>
        ) : (
          <div className="small">{t("没有回传，用量未知。", "Nothing was reported; use is unknown.")}</div>
        )}
        {model.missing > 0 && <div className="small muted">{t(`有 ${model.missing} 次工作没有回传用量。`, `${model.missing} piece(s) of work reported no use.`)}</div>}
        <div className="tiny muted">{t("在做完后才知道，正在进行的部分可能超出；这里不能提前停止它。没有可靠单价，所以不换算金额。", "Known only afterwards, so work in progress may go further; it cannot be stopped from here. There is no reliable price, so no amount is shown.")}</div>
        {onModel && <Btn size="sm" kind="ghost" disabled={reading} label={reading ? t("正在读取…", "Reading…") : t("从执行结果读取用量", "Read use from run results")} onClick={onModel} />}
      </div>
      <div>
        {head(t("链上手续费", "Network fees"), "before")}
        {fees ? (
          <>
            <div className="small">
              {t(`实际 ${sui(String(fees.actual))}，共 ${fees.transactions} 笔`, `Actual ${sui(String(fees.actual))} in ${fees.transactions} transaction(s)`)}
              {fees.failed > 0 && t(`，其中 ${fees.failed} 笔失败也收费`, `, of which ${fees.failed} failed and was charged too`)}
            </div>
            {fees.pending.count > 0 && <div className="small">{t(`另有 ${fees.pending.count} 笔结果未知，当时估算 ${sui(String(fees.pending.estimated))}，不计入实际。`, `${fees.pending.count} more with an unknown outcome, estimated at ${sui(String(fees.pending.estimated))}; not counted as actual.`)}</div>}
          </>
        ) : (
          <div className="small">{t("读不到本设备的交易记录，费用未知。", "This device's transaction records cannot be read; fees are unknown.")}</div>
        )}
        <div className="tiny muted">{t("只含本设备签的交易，每笔签名前都会显示估算。其他设备的费用不在内。", "Only transactions signed on this device; each shows its estimate before you sign. Other devices' fees are not included.")}</div>
      </div>
    </div>
  );
}

const journal = () => new IndexedDbTransactionJournal();
export function SpendingCard({ row }: { row: OkrSnapshot }) {
  const app = useApp();
  const t = useT();
  const [entries, setEntries] = useState<TransactionJournalEntry[] | null>(null);
  const [host, setHost] = useState<HostUsage[]>([]);
  const [reading, setReading] = useState(false);
  const [warn, setWarn] = useState(() => loadWarn(row.okr.id));
  const owner = app.snapshot?.agents.value?.find((a) => a.id === row.okr.managed_agent);
  const address = app.device.session.state === "unlocked" ? app.device.session.device.address : null;
  const chainId = app.profile?.chainIdentifier;
  useEffect(() => {
    let live = true;
    setEntries(null);
    if (!address || !chainId || !app.profile) return;
    void journal()
      .list(JSON.stringify([app.profile.network, chainId, address]))
      .then((rows) => live && setEntries(rows))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [address, chainId, app.profile?.network, row.okr.version]);
  useEffect(() => setHost([]), [row.okr.id, address]);
  if (row.okr.state === 0) return null;
  const metered = owner?.runtime === "bounded-process-v1";
  const s: Spending = { tools: toolSpending(row, owner?.runtime, warn), model: modelSpending(row, app.work?.reports.get(row.okr.id), host), fees: feeSpending(row, entries) };
  const condition = nav(app, row)?.condition ?? null;
  async function read() {
    if (!owner) return;
    setReading(true);
    try {
      const c = await session(app, [1]);
      const results = new NativeExecutionResults(c.chain, c.signer, c.grantId, c.organizationId, (x, a) => invoke(x, a));
      const found: HostUsage[] = [];
      for (const e of (row.executions.value ?? []).filter((x) => x.run.result_record).slice(0, 20)) {
        const r = await results.read(e.run.id, owner.id).catch(() => null);
        const note = (r?.response as { result?: { model_note?: { model?: unknown; input_tokens?: unknown; output_tokens?: unknown } } } | null)?.result?.model_note;
        if (note && Number.isSafeInteger(note.input_tokens) && Number.isSafeInteger(note.output_tokens))
          found.push({ runId: e.run.id, input: note.input_tokens as number, output: note.output_tokens as number, model: String(note.model ?? "") });
      }
      setHost(found);
    } catch {
      // Still unknown, and shown so.
    }
    setReading(false);
  }
  return (
    <section className="card mt-16" aria-label={t("费用", "Spending")}>
      <div className="card-h">
        <h2>{t("费用", "Spending")}</h2>
        <span className="tiny muted">{t(`约定 v${row.okr.agreement_version}`, `agreement v${row.okr.agreement_version}`)}</span>
      </div>
      <SpendingView s={s} stop={condition && STOP[condition] ? condition : null} onModel={metered && app.deviceProfile ? () => void read() : undefined} reading={reading} />
      {metered && (
        <div className="row wrap small mt-8">
          <label htmlFor="sp-warn">{t("用到多少时提醒", "Remind me at")}</label>
          <select
            id="sp-warn"
            className="select"
            value={warn}
            onChange={(e) => {
              setWarn(Number(e.target.value));
              saveWarn(row.okr.id, Number(e.target.value));
            }}
          >
            {[...new Set([50, 60, 70, 80, 90, 95, warn])].sort((a, b) => a - b).map((n) => (
              <option key={n} value={n}>
                {n}%
              </option>
            ))}
          </select>
          <span className="muted">{t("只影响本设备的提醒，不改上限。", "Only this device's reminder; the limit stays.")}</span>
        </div>
      )}
      <p className="tiny muted mt-8">{t("要补额度，先暂停目标，再用新上限重新分配并签名。", "To add to the limit, pause the goal, then assign it again with a new limit and sign.")}</p>
    </section>
  );
}

/** Beside the signature of a new agreement: the old limit, the new one and
 * what is already used. */
export function BudgetChange({ row, agent, limit }: { row: OkrSnapshot; agent: Agent; limit: string }) {
  const t = useT();
  const c = budgetChange(row, agent.runtime, limit);
  if (!c) return null;
  return (
    <div className={`note ${c.blocked ? "warn" : ""}`}>
      <Icon name={c.blocked ? "alert" : "wallet"} />
      <div className="small">
        {t(`工具次数上限：原约定 ${c.from}，新约定 ${c.to || "—"}。`, `Tool call limit: ${c.from} before, ${c.to || "—"} now. `)}
        {c.spent !== null ? t(`已用 ${c.spent}，包含在新上限内。`, `${c.spent} already used, counted in the new limit.`) : t("已用未知。", "Used is unknown.")}
        {c.blocked === "below_used" && ` ${t("新上限不能低于已用。", "The new limit cannot be below what is used.")}`}
        {c.blocked === "unsettled" && ` ${t("还有在途预留，先核对原执行。", "Calls are still set aside; check the original run first.")}`}
        {c.blocked === "invalid" && ` ${t("请填写大于零的整数。", "Enter a whole number above zero.")}`}
      </div>
    </div>
  );
}
/** One line for a card: only what is measured, and only when it matters. */
export function BudgetChip({ row, runtime }: { row: OkrSnapshot; runtime: string | undefined }) {
  const t = useT();
  const s = toolSpending(row, runtime, loadWarn(row.okr.id));
  if (s.state !== "near" && s.state !== "reached") return null;
  return <span className={`chip ${s.state === "reached" ? "danger" : "warn"}`}>{s.state === "reached" ? t("额度用完", "Limit reached") : t(`额度剩 ${s.available ?? "?"}`, `${s.available ?? "?"} calls left`)}</span>;
}
