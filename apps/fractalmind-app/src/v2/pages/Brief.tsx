// App v2 (#173): the daily brief of the chosen projects.
import { useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { IndexedDbTransactionJournal } from "@fractalmind-labs/fractalmind-sdk";
import { useApp } from "../store";
import { ago, Btn, Empty, Icon, useLang, useT } from "../ui";
import { okrTitle } from "../model";
import { inbox } from "../inbox";
import { addDays, dailyBrief, dayOf, loadPrefs, savePrefs, type BriefPrefs, type ProjectBrief } from "../daily-brief";
import { session, useAgentLabel } from "../okr-flow";
import { projectName, useReadable } from "./Projects";
import { projectOverview, projectRoute } from "../projects";
import { todoReason, todoTitle } from "../todo-card";
import { parseHistory, reviewLogicalId, type Review } from "../../diagnosis-review";
import { goalPullRequest } from "../../ci-report";
import { NOTE_PREFIX, parseNoteHistory, type Note } from "../../notes";
import { MEMORY_PREFIX, parseMemoryHistory, type Memory } from "../../memory";
import { RecordLedger } from "../../record-ledger";

type Private = { reviews: Map<string, Review[] | null>; memories: Memory[] | null; notes: Note[] | null };
/** Decisions and methods, decrypted for this page and dropped with it. */
export function usePrivate(allGoals = false) {
  const app = useApp();
  const [state, setState] = useState<Private | null | undefined>(undefined);
  const turn = useRef(0);
  const org = app.snapshot?.organization.objectId;
  const goals = (app.snapshot?.okrs.value ?? []).filter((r) => r.okr.state !== 0 && (allGoals || goalPullRequest(app.okrTexts.get(r.okr.id)?.objective ?? "")));
  const scope = JSON.stringify([org, app.deviceProfile, app.permission?.read, goals.map((r) => r.okr.id), [...(app.work?.decidedAtMs ?? [])]]);
  useEffect(() => {
    const mine = ++turn.current;
    setState(undefined);
    if (!app.deviceProfile || !app.permission?.read) return setState(null);
    void (async () => {
      try {
        const s = await session(app, [1]);
        const book = new RecordLedger(s.chain, s.signer, s.grantId, s.organizationId, (c, a) => invoke(c, a), new IndexedDbTransactionJournal());
        const reviews = new Map<string, Review[] | null>();
        for (const r of goals)
          reviews.set(
            r.okr.id,
            await book
              .history("evidence", reviewLogicalId(r.okr))
              .then((h) => parseHistory(h, r.okr.id).reviews)
              .catch(() => null),
          );
        const memories = await book
          .heads("evidence", MEMORY_PREFIX)
          .then(async ({ rows, unreadable }) => {
            if (unreadable) throw new Error("incomplete");
            const all: Memory[] = [];
            for (const r of rows) all.push(...parseMemoryHistory(await book.history("evidence", r.logicalId), s.organizationId, r.logicalId));
            return all;
          })
          .catch(() => null);
        const notes = await book
          .heads("evidence", NOTE_PREFIX)
          .then(async ({ rows, unreadable }) => {
            if (unreadable) throw new Error("incomplete");
            const all: Note[] = [];
            for (const r of rows) all.push(...parseNoteHistory(await book.history("evidence", r.logicalId), r.logicalId));
            return all;
          })
          .catch(() => null);
        if (mine === turn.current) setState({ reviews, memories, notes });
      } catch {
        if (mine === turn.current) setState(null);
      }
    })();
    return () => {
      turn.current++;
    };
  }, [scope]);
  return state;
}

const LESSON = {
  created: ["新确认", "Newly confirmed"],
  revised: ["修改", "Edited"],
  disabled: ["停用", "Switched off"],
  enabled: ["重新启用", "Switched on"],
  archived: ["归档", "Archived"],
  restored: ["恢复旧版", "Restored"],
} as const;

export function ProjectBriefCard({ b, zone, name }: { b: ProjectBrief; zone: string; name: string }) {
  const app = useApp();
  const t = useT();
  const time = (ms: number) => new Intl.DateTimeFormat("en-GB", { timeZone: zone, hour: "2-digit", minute: "2-digit" }).format(ms);
  const row = (key: string, to: string, title: string, note: string, tone = "outline", chip?: string) => (
    <a className="item top" key={key} href={`#/${to}`}>
      <span className="grow" style={{ minWidth: 0 }}>
        <span className="todo-text">{title}</span>
        <span className="small muted todo-text" style={{ display: "block" }}>
          {note}
        </span>
      </span>
      {chip && <span className={`chip ${tone}`}>{chip}</span>}
    </a>
  );
  const quiet = !b.delivered.length && !b.updated.length && !b.returned.length && !b.waiting.length && !b.lessons.length && !b.uses.length;
  return (
    <section className="card mt-16" aria-label={name}>
      <div className="card-h">
        <h2>
          <a href={`#/${projectRoute(b.project)}`}>{name}</a>
        </h2>
        <span className="small muted">{b.project.hostName ?? t("主机未知", "host unknown")}</span>
      </div>
      <div className="list">
        {b.delivered.map((d) =>
          row(d.key, d.to, okrTitle(app, d.okrId), `${time(d.atMs)} · ${d.kind === "goal" ? t("目标已验收", "goal accepted") : t("诊断已接受，目标还没有完成", "diagnosis accepted; the goal is not complete")}${d.returns ? ` · ${t(`退回 ${d.returns} 次后通过`, `after ${d.returns} return(s)`)}` : ""}`, "ok", t("成果", "Delivered")),
        )}
        {b.updated.map((d) => row(d.key, d.to, okrTitle(app, d.okrId), `${time(d.atMs)} · ${t("之前已计为成果，不重复计数", "counted before, not again")}`, "outline", t("更新", "Updated")))}
        {b.returned.map((d) => row(d.key, d.to, okrTitle(app, d.okrId), `${time(d.atMs)} · ${t("已退回补交", "returned for more")}`, "warn", t("退回", "Returned")))}
        {b.waiting.map((w) =>
          row(w.item.key, w.item.to, todoTitle(w.item, app, t), `${t(...todoReason(w.item))}${w.isNew ? "" : ` ${w.sinceDay ? t(`自 ${w.sinceDay} 起`, `since ${w.sinceDay}`) : t("起始时间未知", "start unknown")}`}`, w.item.kind === "recover" ? "danger" : "info", w.isNew ? t("新待办", "New") : t("仍在等", "Still waiting")),
        )}
        {b.progress
          .filter((p) => !b.waiting.some((w) => w.item.okrId === p.okrId) && !b.delivered.some((d) => d.okrId === p.okrId))
          .map((p) =>
            row(
              `p:${p.okrId}`,
              p.to,
              okrTitle(app, p.okrId),
              p.state === "moved" ? t("当天有新记录，继续执行", "New records that day; work continues") : p.state === "still" ? t("当天没有新的链上进展", "No new progress on the chain that day") : t("执行记录没有读到，进展未知", "Runs were not read; progress unknown"),
              "outline",
              t("进行中", "Active"),
            ),
          )}
        {b.lessons.map((l) => row(l.key, "memory", l.title, `v${l.revision}`, "outline", `${t("经验", "Method")} · ${t(LESSON[l.change][0], LESSON[l.change][1])}`))}
        {b.uses.map((u) =>
          row(
            u.key,
            u.to,
            u.title,
            `v${u.revision} · ${u.applied ? t("Agent 说用了", "Agent says it used it") : t("附带了，没有确认使用", "sent along; use not confirmed")}${u.helped ? ` · ${t("你标为有帮助", "you marked it helpful")}` : u.misled ? ` · ${t("你标为带偏了", "you marked it misleading")}` : ""}`,
            "outline",
            t("引用经验", "Method used"),
          ),
        )}
      </div>
      {quiet && !b.progress.length && <p className="small muted">{t("当天没有记录。", "No records that day.")}</p>}
      <p className="tiny muted mt-8">
        {t("工具次数", "Tool calls")}：{b.toolCalls.runs || !b.toolCalls.unknownGoals ? `${b.toolCalls.known}${t(`（${b.toolCalls.runs} 次已结算执行）`, ` (${b.toolCalls.runs} settled runs)`)}` : t("未知", "unknown")}
        {b.toolCalls.unknownGoals > 0 && t(`，另有 ${b.toolCalls.unknownGoals} 个目标没有计量`, `, ${b.toolCalls.unknownGoals} more goal(s) not metered`)}
        {" · "}
        {t("模型用量和费用未知，没有回传", "model use and cost unknown, not reported")}
      </p>
    </section>
  );
}

export default function BriefPage() {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const readable = useReadable();
  const { sessions } = useAgentLabel();
  const org = app.snapshot?.organization.objectId ?? "";
  const local = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  const [prefs, setPrefs] = useState<BriefPrefs>(() => loadPrefs(org, localStorage, local));
  const [back, setBack] = useState(0);
  const [editing, setEditing] = useState(false);
  const own = usePrivate();
  useEffect(() => {
    setPrefs(loadPrefs(org, localStorage, local));
    setBack(0);
  }, [org]);
  if (!readable || !app.snapshot) return <Empty icon="lock" title={t("本设备没有查看此组织的有效授权", "This device has no current grant to view this organization")} />;
  const nowMs = Math.floor(app.wallMs / 1000) * 1000;
  const day = addDays(dayOf(nowMs, prefs.zone), -back);
  const all = projectOverview(app.snapshot, app.now, app.reachable).projects;
  const brief = dailyBrief({
    snapshot: app.snapshot,
    now: app.now,
    nowMs,
    reachable: app.reachable,
    inbox: inbox(app),
    day,
    zone: prefs.zone,
    chosen: prefs.chosen,
    reviews: own?.reviews ?? new Map(app.snapshot.okrs.value?.filter((r) => goalPullRequest(app.okrTexts.get(r.okr.id)?.objective ?? "")).map((r) => [r.okr.id, null])),
    memories: own?.memories ?? null,
  });
  const change = (next: BriefPrefs) => {
    setPrefs(next);
    savePrefs(org, next, localStorage);
  };
  const n = brief.totals;
  return (
    <>
      <div className="page-h">
        <div>
          <h1>{brief.isToday ? t("今日简报", "Today's brief") : t("每日简报", "Daily brief")}</h1>
          <p className="muted">
            {app.snapshot.organization.name} · {day} · {prefs.zone}
          </p>
          <p className="tiny muted">
            {t("最后同步", "Last synced")} {ago(brief.syncedAtMs, t, lang)}
            {own === undefined && ` · ${t("正在读取验收和经验…", "reading decisions and methods…")}`}
          </p>
        </div>
        <div className="row wrap">
          <Btn size="sm" kind="ghost" icon="left" label={t("前一天", "Day before")} disabled={back >= 30} onClick={() => setBack(back + 1)} />
          <Btn size="sm" kind="ghost" label={t("后一天", "Day after")} disabled={back === 0} onClick={() => setBack(back - 1)} />
          <Btn size="sm" label={t("选择项目和时区", "Projects and time zone")} onClick={() => setEditing(!editing)} />
        </div>
      </div>
      {editing && (
        <section className="card">
          <div className="field">
            <label htmlFor="b-zone">{t("时区", "Time zone")}</label>
            <select id="b-zone" className="select" value={prefs.zone} onChange={(e) => change({ ...prefs, zone: e.target.value })}>
              {[...new Set([prefs.zone, local, "UTC", ...Intl.supportedValuesOf("timeZone")])].map((z) => (
                <option key={z}>{z}</option>
              ))}
            </select>
          </div>
          {all.map((p) => (
            <label className="check" key={p.key}>
              <input
                type="checkbox"
                checked={!prefs.chosen || prefs.chosen.includes(p.key)}
                onChange={(e) => {
                  const now = prefs.chosen ?? all.map((x) => x.key);
                  const next = e.target.checked ? [...now, p.key] : now.filter((k) => k !== p.key);
                  change({ ...prefs, chosen: all.every((x) => next.includes(x.key)) ? null : next });
                }}
              />
              {projectName(p, sessions, t)} · {p.hostName ?? t("主机未知", "host unknown")}
            </label>
          ))}
        </section>
      )}
      <p>
        {t(`交付 ${n.delivered} 项成果`, `${n.delivered} result(s) delivered`)}
        {t("，", ", ")}
        {brief.waitingKnown ? t(`${n.waiting} 项在等你（${n.newWaiting} 项是新的，${n.blocked} 项异常）`, `${n.waiting} waiting for you (${n.newWaiting} new, ${n.blocked} problem(s))`) : t("待办数量未知", "number waiting unknown")}
        {t("，", ", ")}
        {own?.memories ? t(`新确认 ${n.lessons} 条经验，采用 ${n.applied} 条，${n.helped} 条有帮助`, `${n.lessons} method(s) confirmed, ${n.applied} used, ${n.helped} helpful`) : t("经验未知", "methods unknown")}
        {t("。", ".")}
      </p>
      {!brief.isToday && <p className="small muted">{t("待办是现在仍未解决的；当时已解决的无法重建。", "What waits is what is still open now; what was resolved since cannot be rebuilt.")}</p>}
      {(brief.partial || !app.reachable) && (
        <div className="note warn">
          <Icon name="help" />
          <div>{t("有些记录没有读到，下面的数量可能偏少。", "Some records were not read, so the counts below may be low.")}</div>
        </div>
      )}
      {brief.projects.length ? (
        brief.projects.map((b) => <ProjectBriefCard key={b.project.key} b={b} zone={prefs.zone} name={projectName(b.project, sessions, t)} />)
      ) : (
        <Empty title={t("没有选中的项目", "No project chosen")} />
      )}
    </>
  );
}
