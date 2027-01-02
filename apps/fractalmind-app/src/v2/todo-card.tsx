// One entry of the shared inbox (#157): why work stopped, who waits, the last
// known fact, what the decision is about, and the way to the original task.
import { useApp } from "./store";
import { go } from "./router";
import { ago, Btn, Icon, shortId, useLang, useT } from "./ui";
import { inbox, type Blocked, type Reason, type Todo, type TodoKind } from "./inbox";
import { okrTitle } from "./model";
import { useAgentLabel } from "./okr-flow";

const KIND: Record<TodoKind, [css: string, icon: string, tone: string, zh: string, en: string]> = {
  answer: ["pairing", "message", "info", "待你回答", "Your answer"],
  approve: ["boundary", "lock", "warn", "待你授权", "Your approval"],
  accept: ["acceptance", "seal", "ok", "待你验收", "Your acceptance"],
  recover: ["confirmation", "alert", "danger", "异常，先核对", "Problem to check"],
};
const REASON: Record<Reason, [string, string]> = {
  input: ["Agent 缺少信息，停下来等你补充。", "The Agent needs information and has stopped."],
  action: ["Agent 想做一个需要你同意的动作。", "The Agent wants to do something that needs your consent."],
  signed_request: ["Agent 申请一次常驻权限以外的动作。", "The Agent requests one action beyond its standing authority."],
  verify: ["一个关键结果已达标，等你核对证据。", "A key result reached its target; its evidence awaits your check."],
  acceptance: ["关键结果都已验证，等你确认整体成果。", "Every key result is verified; the overall result awaits you."],
  report: ["诊断报告已交来，等你核对。", "A diagnosis report arrived and awaits your check."],
  claimed: ["Agent 说做完了，还没有人核对。", "The Agent says it is done; nobody has checked."],
  unknown: ["有一次执行的结果未知。先查原交易，不会重放。", "A run's outcome is unknown. Query the original transaction; nothing is replayed."],
  failed: ["最近一次执行失败，需要你决定重试或调整。", "The last run failed; decide whether to retry or adjust."],
  permission: ["执行资格失效，需要重新确认。", "The authority to run is no longer valid; confirm it again."],
  budget: ["预算已用完，不能再开始新动作。", "The budget is used up; nothing new can start."],
  expired: ["执行约定已到期。", "The agreement has expired."],
  not_told: ["目标已写入，但没有通知到 Agent。", "The goal was written, but the Agent was not told."],
  no_answer: ["发出后一直没有接单回执。", "It was sent, and no receipt has come."],
  session_gone: ["Agent 的会话已不在，原任务状态未知。", "The Agent's session is gone; the original work's state is unknown."],
  contradiction: ["Agent 的回执前后不一致，需要核对。", "The Agent's receipts do not fit together; check them."],
};
const ACTION: Record<TodoKind, [string, string]> = {
  answer: ["去回答", "Answer"],
  approve: ["去授权", "Decide"],
  accept: ["去验收", "Check"],
  recover: ["去核对", "Check"],
};
const BLOCKED: Record<Blocked, [string, string]> = {
  no_grant: ["本设备没有所需权限，只能查看。", "This device lacks the needed permission; view only."],
  not_owner: ["只有目标负责人能处理。", "Only the goal's owner can act on it."],
  revoked: ["主机资格已失效，原申请不能再批准。", "The host is no longer valid; the request cannot be approved."],
};
export const todoReason = (i: Todo): [string, string] => REASON[i.reasons[0]];

export function useInbox() {
  return inbox(useApp());
}
export function todoTitle(i: Todo, app: Parameters<typeof okrTitle>[0], t: (zh: string, en: string) => string) {
  return i.okrId ? okrTitle(app, i.okrId) : t("Agent 的单次申请", "An Agent's one-off request");
}
export function TodoCard({ item }: { item: Todo }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const { label } = useAgentLabel();
  const [css, icon, tone, zh, en] = KIND[item.kind];
  const agent = app.snapshot?.agents.value?.find((a) => a.id === item.agentId);
  const b = item.basis;
  const mine = app.profile?.humanId === item.ownerHuman;
  return (
    <article className={`decision k-${css}`} data-key={item.key}>
      <div className="d-top">
        <span className={`chip ${tone}`}>
          <Icon name={icon} />
          {t(zh, en)}
        </span>
        <span className={`prio P${item.priority}`}>P{item.priority}</span>
      </div>
      <div className="d-title todo-text">{todoTitle(item, app, t)}</div>
      <div className="d-body">
        {item.reasons.map((r) => (
          <div key={r}>{t(...REASON[r])}</div>
        ))}
        {item.note && (
          <div className="todo-text todo-note">
            {t("Agent 说：", "Agent says: ")}
            {item.note}
          </div>
        )}
        {/* Same-named projects and Agents stay apart by organization, host and workspace. */}
        <div className="tiny muted todo-text">
          {app.snapshot?.organization.name} · {item.hostName ?? t("主机未知", "host unknown")}
          {item.project && (
            <>
              {" · "}
              {t("工作区", "workspace")} {item.project.split("/")[2].slice(0, 8)}
            </>
          )}
          {" · "}
          {agent ? label(agent) : t("Agent 未知", "Agent unknown")} · {t("负责人", "owner")} {mine ? t("你", "you") : shortId(item.ownerHuman)}
        </div>
        <div className="tiny muted">
          {t("最后事实", "Last fact")} {item.fact.atMs ? ago(item.fact.atMs, t, lang) : t("时间未知", "time unknown")}
          {item.fact.source === "agent" ? t("（Agent 声明）", " (Agent claimed)") : t("（链上或发送记录）", " (chain or send record)")}
          {b.agreementVersion && ` · ${t("约定", "agreement")} v${b.agreementVersion}`}
          {b.kr !== null && ` · KR${b.kr + 1}`}
          {b.run && ` · Run ${shortId(b.run)}`}
        </div>
        {item.blocked && <div className="small">{t(...BLOCKED[item.blocked])}</div>}
      </div>
      <div className="d-actions">
        <Btn label={item.blocked ? t("查看", "View") : t(...ACTION[item.kind])} kind={item.blocked ? "ghost" : "primary"} size="sm" onClick={() => go(item.to)} />
      </div>
    </article>
  );
}

/** The list with its unknown, partial and empty states. */
export function TodoList({ project, limit }: { project?: string; limit?: number }) {
  const t = useT();
  const list = useInbox();
  if (list.unavailable)
    return (
      <div className="note warn">
        <Icon name="help" />
        <div>{t("还没有读到最新链上记录，待决定事项未知。", "Latest chain records not read yet; pending decisions unknown.")}</div>
      </div>
    );
  const items = list.items.filter((i) => !project || i.project === project);
  const shown = items.slice(0, limit ?? items.length);
  return (
    <>
      {list.partial && (
        <div className="note warn" style={{ marginBottom: 12 }}>
          <Icon name="help" />
          <div>{t("部分 Agent 的回执或申请没有读到，下面可能不完整。", "Some Agents' receipts or requests could not be read; this may be incomplete.")}</div>
        </div>
      )}
      {items.length ? (
        <div className="decisions">
          {shown.map((i) => (
            <TodoCard key={i.key} item={i} />
          ))}
        </div>
      ) : (
        !list.partial && (
          <div className="calm">
            <Icon name="check" />
            <span>{t("没有需要你决定的事项。Agent 在授权范围内继续推进。", "Nothing needs you right now. Agents keep working within their authority.")}</span>
          </div>
        )
      )}
      {shown.length < items.length && (
        <p className="small">
          <a href="#/governance">{t(`还有 ${items.length - shown.length} 项`, `${items.length - shown.length} more`)} →</a>
        </p>
      )}
    </>
  );
}
