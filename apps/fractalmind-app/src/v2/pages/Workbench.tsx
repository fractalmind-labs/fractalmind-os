// App v2 (#75): Workbench, as in the prototype (view-workbench.js) — decisions
// first, then the first-result guide or the active goals with the focused
// goal, its current Run and its footprints.
import { isTauri } from "@tauri-apps/api/core";
import { useState } from "react";
import { useApp } from "../store";
import { go } from "../router";
import { useDialogs } from "../dialogs";
import { ago, Btn, Icon, shortId, useLang, useT, type Translate } from "../ui";
import { activeOkrs, COND, condOf, decisions, focusOkr, nav, okrTitle, type Cond } from "../model";
import { firstResult, isSample, PHASES, type FirstResult as Result, type GoalStage, type Phase } from "../first-result";
import { trustState } from "../../v2-model";
import type { OkrSnapshot } from "../../domain";
import { QuickTask } from "../quick-task";
import { ProjectsSection } from "./Projects";
import MapView from "../../MapView";

const pct = (v: number | null | undefined) => (v === null || v === undefined ? "—" : `${Math.round(v * 100)}%`);

export function CondBadge({ code }: { code: Cond }) {
  const t = useT();
  const [icon, zh, en] = COND[code];
  return (
    <span className={`cond c-${code}`}>
      <Icon name={icon} />
      {t(zh, en)}
    </span>
  );
}

const TRUST: Record<string, [string, string]> = {
  claimed: ["Agent 声明", "Claimed"],
  measured: ["已测量", "Measured"],
  verified: ["已验证", "Verified"],
  accepted: ["已验收", "Accepted"],
};
export function Trust({ level, stale }: { level: string | null; stale?: boolean }) {
  const t = useT();
  if (!level) return <span className="trust">{t("无数据", "No data")}</span>;
  return (
    <span
      className={`trust ${level}${stale ? " stale" : ""}`}
      title={t("可信度：Agent 声明 → 已测量 → 已验证 → 已验收", "Trust: claimed → measured → verified → accepted")}
    >
      <span className="steps">
        <i />
        <i />
        <i />
        <i />
      </span>
      {stale ? t("待更新", "Stale") : t(...TRUST[level])}
    </span>
  );
}

const RUN: [string, string, string, string][] = [
  ["muted", "clock", "排队", "Queued"],
  ["info", "play", "运行", "Running"],
  ["ok", "check", "成功", "Succeeded"],
  ["danger", "x", "失败", "Failed"],
  ["danger", "help", "需要确认", "Needs confirmation"],
  ["muted", "stop", "已取消", "Cancelled"],
];
export function RunState({ state }: { state: number }) {
  const t = useT();
  const [tone, icon, zh, en] = RUN[state] ?? RUN[0];
  return (
    <span className={`st ${tone}`}>
      <Icon name={icon} />
      {t(zh, en)}
    </span>
  );
}

function Decisions() {
  const app = useApp();
  const t = useT();
  const list = decisions(app);
  const head = (
    <div className="sec-h" id="decisions">
      <h2>
        {t("需要你决定", "Needs your decision")}
        {list.items.length > 0 && <span className="count">{list.items.length}</span>}
      </h2>
      <a className="small" href="#/governance">
        {t("全部审批", "All approvals")} →
      </a>
    </div>
  );
  if (list.unavailable)
    return (
      <section className="sec">
        {head}
        <div className="note warn">
          <Icon name="help" />
          <div>{t("还没有读到最新链上记录，待决定事项未知。", "Latest chain records not read yet; pending decisions unknown.")}</div>
        </div>
      </section>
    );
  if (!list.items.length)
    return (
      <section className="sec">
        {head}
        <div className="calm">
          <Icon name="check" />
          <span>{t("没有需要你决定的事项。Agent 在授权范围内继续推进。", "Nothing needs you right now. Agents keep working within their authority.")}</span>
        </div>
      </section>
    );
  return (
    <section className="sec">
      {head}
      <div className="decisions">
        {list.items.slice(0, 6).map(({ row, nav }) => (
          <DecisionCard key={row.okr.id} row={row} condition={nav.condition} t={t} />
        ))}
      </div>
    </section>
  );
}

function DecisionCard({ row, condition, t }: { row: OkrSnapshot; condition: string; t: Translate }) {
  const app = useApp();
  const title = okrTitle(app, row.okr.id);
  const kind =
    condition === "verification" || condition === "acceptance"
      ? (["acceptance", "seal", "ok", "待你验收", "Awaiting your acceptance"] as const)
      : condition === "unknown" || condition === "failed"
        ? (["confirmation", "help", "danger", "需要确认", "Needs confirmation"] as const)
        : (["boundary", "alert", "warn", "触及边界", "At the boundary"] as const);
  const body: Record<string, [string, string]> = {
    verification: ["KR 已达标，等待验证者核验。", "A KR reached its target and awaits verification."],
    acceptance: ["指标达标不等于完成：你检查证据后才构成验收。", "Reaching the metric is not completion: acceptance needs your review."],
    unknown: ["有一次执行的结果未知：查询原交易并确认后才能继续，不会重放。", "A run's outcome is unknown: query the original transaction and confirm; nothing is replayed."],
    failed: ["最近一次执行失败，需要你决定重试或调整。", "The last run failed; decide whether to retry or adjust."],
    budget: ["预算已用完，Agent 不能再预留花费。", "The budget is used up; the Agent cannot reserve more."],
    permission: ["执行资格失效（主机或 Agent 记录变化），需要重新确认。", "Execution authority is no longer valid (host or Agent changed); confirm again."],
    expired: ["执行约定已到期。", "The execution agreement has expired."],
  };
  return (
    <article className={`decision k-${kind[0]}`}>
      <div className="d-top">
        <span className={`chip ${kind[2]}`}>
          <Icon name={kind[1]} />
          {t(kind[3], kind[4])}
        </span>
        <span className="row gap-sm">
          <span className={`prio P${row.okr.priority}`}>P{row.okr.priority}</span>
        </span>
      </div>
      <div className="d-title">{title}</div>
      <div className="d-body">
        <div>{t(...(body[condition] ?? ["需要你处理。", "Needs your attention."]))}</div>
      </div>
      <div className="d-actions">
        <Btn label={t("去处理", "Review")} kind="primary" size="sm" onClick={() => go(`okrs/${row.okr.id}`)} />
      </div>
    </article>
  );
}

const PHASE: Record<Phase, [string, string]> = {
  prepare: ["接入准备", "Set up"],
  start: ["开始工作", "Start work"],
  verify: ["待验证", "Verify"],
  accept: ["待你验收", "Your acceptance"],
  done: ["首个成果", "First result"],
};
/** What the leading goal waits for, and the button that goes there. */
const GOAL_STEP: Record<GoalStage, [title: [string, string], body: [string, string], action: [string, string]]> = {
  draft: [
    ["把草稿分配给 Agent", "Assign the draft to an Agent"],
    ["草稿还没有开始。选择 Agent 并确认执行约定后才会推进。", "A draft has not started. Choose an Agent and confirm the agreement to begin."],
    ["去分配", "Assign"],
  ],
  paused: [
    ["继续已暂停的目标", "Resume the paused goal"],
    ["重新分配并确认约定后继续；之前的记录会保留。", "Assign it again and confirm the agreement; earlier records are kept."],
    ["查看目标", "Open goal"],
  ],
  assigned: [
    ["已分配，等待 Agent 开始", "Assigned; waiting for the Agent to start"],
    ["还没有链上执行记录。Agent 没收到时可以重新投递。", "No Run is recorded yet. Deliver the goal again if the Agent did not get it."],
    ["查看投递", "See delivery"],
  ],
  queued: [
    ["已发出，等待主机开始", "Sent; waiting for the host to start"],
    ["命令已准备，还没有开始执行的回执。", "The command is prepared; there is no start receipt yet."],
    ["查看执行", "See the Run"],
  ],
  running: [
    ["Agent 正在执行", "The Agent is working"],
    ["完成后会在这里提示你核对证据。", "When it finishes, evidence to check appears here."],
    ["查看执行", "See the Run"],
  ],
  progress: [
    ["已有进展，等待下一次执行", "Measured progress; waiting for the next Run"],
    ["最近的测量还没有达到目标。", "The latest measurement is below the target."],
    ["查看目标", "Open goal"],
  ],
  blocked: [
    ["执行停下了，需要你处理", "Work stopped and needs you"],
    ["执行失败、约定到期或触及边界。处理后再继续。", "A Run failed, or the agreement expired or reached a limit. Resolve it to go on."],
    ["去处理", "Resolve"],
  ],
  check: [
    ["先核对这个目标的状态", "Check this goal's state first"],
    ["有一次执行或记录还不能确认，核对前不算完成。", "A Run or record is not confirmed yet; until then it is not a result."],
    ["去核对", "Check"],
  ],
  evidence: [
    ["执行成功，还缺少证据", "The Run succeeded; evidence is missing"],
    ["Agent 说完成不算证据：需要对应这次执行的测量记录。", "An Agent's own report is not evidence: a measurement of this Run is needed."],
    ["查看执行", "See the Run"],
  ],
  verify: [
    ["核对证据", "Check the evidence"],
    ["测量已达标。核对证据后，关键结果才算已验证。", "The measurement meets the target. A key result is verified once you check its evidence."],
    ["去核对", "Check"],
  ],
  accept: [
    ["验收这个成果", "Accept this result"],
    ["关键结果都已验证。由你接受后，才是第一个真实成果。", "Every key result is verified. It becomes your first real result when you accept it."],
    ["去验收", "Accept"],
  ],
};

/** From setup to the first result a person accepted (#151): the phases, and
 * the one next step that the organization's own records call for. */
function FirstResult({ result }: { result: Result }) {
  const app = useApp();
  const t = useT();
  const dialogs = useDialogs();
  const native = isTauri();
  const unlocked = !!app.deviceProfile;
  const notNative = t("需要在桌面 App 中操作", "Needs the desktop App");
  const unlockFirst = t("请先解锁本设备", "Unlock this device first");
  const { goal } = result;
  let next: { title: string; body: string; action: React.ReactNode };
  if (result.phase === "prepare" && !result.host)
    next = {
      title: t("把这台电脑设为执行主机", "Use this computer as an execution host"),
      body: t("一次确认：本机运行 Host 与 Coordinator 后台服务，Agent 在这里执行。", "One confirmation: this computer runs the Host and Coordinator service, and Agents run here."),
      action: (
        <Btn
          label={t("设为执行主机", "Use this computer")}
          size="sm"
          kind="primary"
          disabled={!native || !unlocked}
          why={!native ? notNative : unlockFirst}
          onClick={() => dialogs.open({ kind: "host-setup" })}
        />
      ),
    };
  else if (result.phase === "prepare")
    next = {
      title: t("新建或导入可执行的 Agent", "Create or import an Agent that can work"),
      body: t("仅观察、已撤销或主机已失效的 Agent 不能接任务。", "Observe-only or revoked Agents, and Agents on an invalid host, cannot take work."),
      action: (
        <span className="row gap-sm">
          <Btn label={t("导入已有", "Import")} size="sm" disabled={!unlocked} why={unlockFirst} onClick={() => dialogs.open({ kind: "agent-import" })} />
          <Btn
            label={t("新建 Agent", "New Agent")}
            size="sm"
            kind="primary"
            disabled={!native}
            why={notNative}
            onClick={() => dialogs.open({ kind: "agent-create" })}
          />
        </span>
      ),
    };
  else if (!goal)
    next = {
      title: t("创建第一个 OKR", "Create your first OKR"),
      body: t("写下目标和可量化的 KR，分配给 Agent，确认边界后开始。", "Write the goal and measurable KRs, assign an Agent, confirm limits, then start."),
      action: (
        <Btn
          label={t("新建 OKR", "New OKR")}
          size="sm"
          kind="primary"
          disabled={!native}
          why={notNative}
          onClick={() => dialogs.open({ kind: "okr-create" })}
        />
      ),
    };
  else {
    const [title, body, action] = GOAL_STEP[goal.stage];
    next = {
      title: t(...title),
      body: `${okrTitle(app, goal.id)} · ${t(...body)}`,
      action: <Btn label={t(...action)} size="sm" kind="primary" onClick={() => go(`okrs/${goal.id}`)} />,
    };
  }
  const at = PHASES.indexOf(result.phase);
  return (
    <section className="card accent" aria-label={t("第一个成果", "First result")}>
      <div className="card-h">
        <h2>
          <Icon name="sparkle" size="sm" />
          {t("拿到你的第一个成果", "Get to your first result")}
        </h2>
      </div>
      {result.status === "unverified" ? (
        <div className="note warn">
          <Icon name="help" />
          <div>
            {t(
              "待核对：还没有读到最新的链上记录，暂时不能判断进度。已有的成果不会丢失。",
              "To be checked: the latest chain records were not read, so progress is unknown. Existing results are not lost.",
            )}
          </div>
        </div>
      ) : (
        <>
          <ol className="row wrap gap-sm small" style={{ listStyle: "none", margin: 0, padding: 0 }}>
            {PHASES.map((p, i) => (
              <li key={p} className={`chip ${i < at ? "ok" : i === at ? "info" : "outline"}`} aria-current={i === at ? "step" : undefined}>
                {i < at && <Icon name="check" size="xs" />}
                {t(...PHASE[p])}
              </li>
            ))}
          </ol>
          <div className="list mt-12">
            <div className="item top">
              <div className="grow">
                <div className="strong">{next.title}</div>
                <div className="small muted">{next.body}</div>
              </div>
              {next.action}
            </div>
          </div>
        </>
      )}
      {result.samples.total > 0 && (
        <p className="tiny muted mt-8">
          {t(
            `示例另计：${result.samples.accepted}/${result.samples.total} 个已验收，不算真实成果。`,
            `Samples are counted apart: ${result.samples.accepted}/${result.samples.total} accepted; none is a real result.`,
          )}
        </p>
      )}
    </section>
  );
}

function FocusCard({ row }: { row: OkrSnapshot }) {
  const app = useApp();
  const t = useT();
  const n = nav(app, row);
  const texts = app.okrTexts.get(row.okr.id) as { krTitles?: string[] } | undefined;
  const code = n ? condOf(n.condition) : "unknown";
  return (
    <section className="card" aria-label={okrTitle(app, row.okr.id)}>
      <div className="card-h">
        <h2 className="row gap-sm">
          <span className={`prio P${row.okr.priority}`}>P{row.okr.priority}</span>
          {okrTitle(app, row.okr.id)}
          {isSample(row.okr) && <span className="chip outline">{t("示例", "Sample")}</span>}
        </h2>
        <span className="row gap-sm">
          <CondBadge code={code} />
          <Btn label={t("详情", "Details")} size="sm" kind="ghost" onClick={() => go(`okrs/${row.okr.id}`)} />
        </span>
      </div>
      <div className="row between small mt-4">
        <span className="muted">{t("实测达成度", "Measured progress")}</span>
        <span className="strong">{pct(n?.progress)}</span>
      </div>
      <div className="bar mt-4">
        <i style={{ width: `${Math.round((n?.progress ?? 0) * 100)}%` }} />
      </div>
      <div className="list mt-12">
        {row.okr.metrics.map((m, i) => {
          const trust = trustState(row.okr, i, app.now);
          return (
            <div className="item" key={i}>
              <span className={`chip ${i === Number(row.okr.next_kr) ? "info" : "outline"}`}>KR{i + 1}</span>
              <span className="grow ellipsis">{texts?.krTitles?.[i] ?? t(`结果 ${i + 1}`, `Result ${i + 1}`)}</span>
              <span className="small muted mono">
                {m.current ?? "—"} / {m.target}
              </span>
              <Trust level={trust.level} stale={trust.stale} />
            </div>
          );
        })}
      </div>
      {n && (
        <div className="mt-12">
          <MapView focus={row} nav={n} t={t} onDetails={() => go(`okrs/${row.okr.id}`)} />
        </div>
      )}
    </section>
  );
}

function RunCard({ row }: { row: OkrSnapshot }) {
  const t = useT();
  const runs = row.executions.value ?? [];
  const current = runs.find((r) => r.run.state === 1 || r.run.state === 0) ?? null;
  return (
    <section className="card">
      <div className="card-h">
        <h2>
          <Icon name="play" size="sm" />
          {t("当前执行", "Current run")}
        </h2>
        <a className="small" href={`#/okrs/${row.okr.id}`}>
          {t("全部", "All")} →
        </a>
      </div>
      {row.executions.value === null ? (
        <div className="muted small">{t("执行记录读取失败，状态未知。", "Runs could not be read; unknown.")}</div>
      ) : current ? (
        <div className="row between">
          <span className="row">
            <span className="run-id">{shortId(current.run.id)}</span>
            <RunState state={current.run.state} />
          </span>
          <span className="small muted">KR{Number(current.contract.kr_index) + 1}</span>
        </div>
      ) : (
        <div className="muted small">{t("当前没有进行中的 Run", "No run in progress")}</div>
      )}
      <div className="divider" />
      <div className="col" style={{ gap: 0 }}>
        {runs
          .filter((r) => r !== current)
          .slice(0, 4)
          .map((r) => (
            <div className="run-row" key={r.run.id}>
              <span className="run-id">{shortId(r.run.id)}</span>
              <span className="grow ellipsis">KR{Number(r.contract.kr_index) + 1}</span>
              <RunState state={r.run.state} />
            </div>
          ))}
        {runs.length <= (current ? 1 : 0) && <div className="muted small">{t("暂无历史 Run", "No earlier runs")}</div>}
      </div>
    </section>
  );
}

function FeedCard({ row }: { row: OkrSnapshot }) {
  const t = useT();
  const lang = useLang();
  const items = (row.observations.value ?? [])
    .map((o) => ({ at: Number(o.recorded_at_ms), kr: Number(o.kr_index), current: o.current }))
    .sort((a, b) => b.at - a.at)
    .slice(0, 7);
  return (
    <section className="card">
      <div className="card-h">
        <h2>
          <Icon name="pulse" size="sm" />
          {t("执行足迹", "Footprints")}
        </h2>
        <span className="tiny muted">{t("只记录进展、阻塞与决定", "Progress, blockers and decisions only")}</span>
      </div>
      <div className="feed">
        {items.map((x, i) => (
          <div className="ev" key={i}>
            <span className="e-ico">
              <Icon name="trend" />
            </span>
            <div className="grow">
              <div className="e-t">
                {t(`KR${x.kr + 1} 测得 ${x.current}`, `KR${x.kr + 1} measured ${x.current}`)}
              </div>
              <div className="e-s">{ago(x.at, t, lang)}</div>
            </div>
          </div>
        ))}
        {!items.length && <div className="muted small">{t("暂无记录", "Nothing yet")}</div>}
      </div>
    </section>
  );
}

export default function Workbench() {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const dialogs = useDialogs();
  const [focusId, setFocusId] = useState<string | null>(null);
  const active = activeOkrs(app);
  const focus = focusOkr(app, focusId);
  const first = firstResult(app);
  const guide = first && first.status !== "done" ? first : null;
  const running = active.filter((r) => {
    const n = nav(app, r);
    return n && condOf(n.condition) === "on_track";
  }).length;
  const dateLine = new Intl.DateTimeFormat(lang === "en" ? "en" : "zh-CN", { weekday: "long", month: "long", day: "numeric" }).format(
    app.wallMs,
  );
  return (
    <>
      <div className="page-h">
        <div>
          <h1>{t("工作台", "Workbench")}</h1>
          <p className="muted">
            {dateLine} ·{" "}
            {t(`${active.length} 个进行中的目标 · ${running} 个自主推进中`, `${active.length} active goals · ${running} progressing autonomously`)}
          </p>
        </div>
        <div className="row">
          <Btn
            label={t("新建 OKR", "New OKR")}
            icon="plus"
            kind="primary"
            disabled={!isTauri()}
            why={t("需要在桌面 App 中操作", "Needs the desktop App")}
            onClick={() => dialogs.open({ kind: "okr-create" })}
          />
        </div>
      </div>
      {!app.snapshot ? (
        <div className="card">
          <div className="empty">
            <div className="ico">
              <Icon name="refresh" size="lg" className="spin" />
            </div>
            <h3>{t("正在读取组织", "Reading the organization")}</h3>
          </div>
        </div>
      ) : (
        <>
          <Decisions />
          {guide && (
            <section className="sec">
              <FirstResult result={guide} />
            </section>
          )}
          {!active.length && !guide && (
            <section className="sec">
              <section className="card">
                <div className="empty">
                  <div className="ico">
                    <Icon name="target" size="lg" />
                  </div>
                  <h3>{t("没有进行中的目标", "No active goals")}</h3>
                  <p className="small">
                    {t("创建 OKR 并确认执行边界后，Agent 会在授权范围内自主推进。", "Create an OKR and confirm its limits; Agents then work autonomously within them.")}
                  </p>
                  <div className="row center mt-8">
                    <Btn label={t("查看候选", "View candidates")} onClick={() => go("okrs")} />
                  </div>
                </div>
              </section>
            </section>
          )}
          <QuickTask />
          <ProjectsSection />
          {active.length > 0 && (
            <section className="sec">
              <div className="sec-h">
                <h2>{t("进行中的目标", "Active goals")}</h2>
                <span className="small muted">{active.length}/3 ACTIVE</span>
              </div>
              <div className="okr-tabs" role="tablist">
                {active.map((r) => {
                  const n = nav(app, r);
                  return (
                    <button
                      className="okr-tab"
                      role="tab"
                      key={r.okr.id}
                      aria-selected={focus?.okr.id === r.okr.id}
                      onClick={() => setFocusId(r.okr.id)}
                    >
                      <span className="row between">
                        <span className="row gap-sm">
                          <span className={`prio P${r.okr.priority}`}>P{r.okr.priority}</span>
                          <CondBadge code={n ? condOf(n.condition) : "unknown"} />
                        </span>
                        <span className="pct">{pct(n?.progress)}</span>
                      </span>
                      <span className="t">{okrTitle(app, r.okr.id)}</span>
                    </button>
                  );
                })}
                {active.length < 3 && (
                  <button className="okr-tab add" disabled={!isTauri()} onClick={() => dialogs.open({ kind: "okr-create" })}>
                    <Icon name="plus" />
                    <span>{t("新建 OKR", "New OKR")}</span>
                  </button>
                )}
              </div>
            </section>
          )}
          {focus && focus.okr.state === 1 && (
            <section className="sec" style={{ marginTop: 14 }}>
              <FocusCard row={focus} />
              <div className="grid-2 mt-16">
                <RunCard row={focus} />
                <FeedCard row={focus} />
              </div>
            </section>
          )}
        </>
      )}
    </>
  );
}
