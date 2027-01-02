// App v2 (#170): several projects on one workbench. Cards summarize; work
// happens after entering a project, whose page names its host, workspace and
// organization and links to the original goals.
import { useState } from "react";
import { useApp } from "../store";
import { go, type Route } from "../router";
import { ago, Btn, Empty, Icon, shortId, useLang, useT } from "../ui";
import { LIFE, lifeOf, okrTitle } from "../model";
import { useAgentLabel } from "../okr-flow";
import { QuickTask } from "../quick-task";
import { MemoryList } from "../memory";
import { matchLocal, type LocalSession } from "../local-agents";
import { projectFromRoute, projectKey, projectOverview, projectRoute, type Project } from "../projects";
import { shortId as shortAddress } from "../../display";
import type { OkrSnapshot } from "../../domain";

/** Whether this device may see the organization's work. Chain reads are public
 * in the web preview; a set-up device needs a current read grant. */
export function useReadable() {
  const app = useApp();
  return !app.deviceProfile || !!app.permission?.read;
}

/** The directory's name when its Agent runs on this computer; otherwise the
 * shortened workspace hash, never a guess from an Agent or repository name. */
export function projectName(p: Project, sessions: LocalSession[], t: (zh: string, en: string) => string) {
  const home = p.agents.map((a) => matchLocal(sessions, a)?.agent?.home).find(Boolean);
  return home?.split("/").filter(Boolean).at(-1) ?? `${t("工作区", "Workspace")} ${p.workspace.slice(0, 8)}`;
}

function HostLine({ p }: { p: Project }) {
  const t = useT();
  return (
    <span>
      {p.hostName ?? shortAddress(p.host)}
      {p.hostState !== "valid" && (
        <span className={`chip ${p.hostState === "invalid" ? "warn" : "outline"}`} style={{ marginLeft: 6 }}>
          {p.hostState === "invalid" ? t("主机资格失效", "Host no longer valid") : t("主机状态未知", "Host state unknown")}
        </span>
      )}
    </span>
  );
}

function DecisionChip({ n }: { n: number | null }) {
  const t = useT();
  if (n === null) return <span className="chip outline">{t("待决定未知", "Decisions unknown")}</span>;
  return n ? <span className="chip danger">{t(`${n} 项待决定`, `${n} to decide`)}</span> : null;
}

function ProjectCard({ p }: { p: Project }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const { sessions, label } = useAgentLabel();
  const open = () => go(projectRoute(p));
  return (
    <article className="card okr-card" role="link" tabIndex={0} onClick={open} onKeyDown={(e) => e.key === "Enter" && open()}>
      <div className="row between">
        <strong className="ellipsis">{projectName(p, sessions, t)}</strong>
        <DecisionChip n={p.decisions && p.decisions.length} />
      </div>
      <div className="small muted">
        <HostLine p={p} />
      </div>
      <div className="t">{p.current ? okrTitle(app, p.current.okr.id) : t("没有进行中的目标", "No active goal")}</div>
      <div className="row between small muted">
        <span>
          {t("负责", "Owner")} {p.owner ? label(p.owner) : "—"}
        </span>
        <span>
          {t("最近进展", "Last progress")} {p.progressAtMs ? ago(p.progressAtMs, t, lang) : p.incomplete ? t("未知", "unknown") : t("暂无", "none")}
        </span>
      </div>
      {p.incomplete > 0 && (
        <div className="tiny muted">{t(`${p.incomplete} 个目标的执行记录没有读到，状态未知`, `Runs of ${p.incomplete} goal(s) were not read; state unknown`)}</div>
      )}
    </article>
  );
}

function GoalRow({ row }: { row: OkrSnapshot }) {
  const app = useApp();
  const t = useT();
  const [tone, zh, en] = LIFE[lifeOf(row.okr.state)];
  return (
    <a className="item" href={`#/okrs/${row.okr.id}`}>
      <span className={`chip ${tone}`}>{t(zh, en)}</span>
      <span className="grow ellipsis">{okrTitle(app, row.okr.id)}</span>
      <Icon name="right" size="xs" />
    </a>
  );
}

const ALL = "all",
  WAITING = "waiting";
/** The workbench section. Hidden while there is nothing to tell apart. */
export function ProjectsSection() {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const readable = useReadable();
  const { sessions } = useAgentLabel();
  const [filter, setFilter] = useState(ALL);
  if (!app.snapshot || !readable) return null;
  const o = projectOverview(app.snapshot, app.now, app.reachable);
  if (!o.projects.length && !o.unassigned.length && !o.missing.length) return null;
  const shown = o.projects.filter((p) => filter === ALL || (filter === WAITING ? !!p.decisions?.length : p.key === filter));
  return (
    <section className="sec" aria-label={t("项目", "Projects")}>
      <div className="sec-h">
        <h2>
          {t("项目", "Projects")} <span className="muted num">{o.projects.length}</span>
        </h2>
        <span className="row gap-sm">
          <span className="tiny muted">
            {t("最后同步", "Last synced")} {ago(o.syncedAtMs, t, lang)}
          </span>
          {o.projects.length > 1 && (
            <select
              className="select"
              aria-label={t("筛选项目", "Filter projects")}
              // A project that is gone (or of another organization) is no filter.
              value={filter === WAITING || o.projects.some((p) => p.key === filter) ? filter : ALL}
              onChange={(e) => setFilter(e.target.value)}
            >
              <option value={ALL}>{t("全部项目", "All projects")}</option>
              <option value={WAITING}>{t("等我决定的", "Waiting for me")}</option>
              {o.projects.map((p) => (
                <option key={p.key} value={p.key}>
                  {projectName(p, sessions, t)} · {p.hostName ?? shortAddress(p.host)}
                </option>
              ))}
            </select>
          )}
        </span>
      </div>
      {(!app.reachable || o.missing.length > 0) && (
        <div className="note warn" style={{ marginBottom: 12 }}>
          <Icon name="help" />
          <div>
            {app.reachable
              ? t("部分链上记录没有读到，项目列表可能不完整。", "Some chain records were not read; this list may be incomplete.")
              : t("连接中断：显示的是上次同步的记录，待决定数量未知。", "Not connected: these are the last synced records; decisions are unknown.")}
          </div>
        </div>
      )}
      <div className="okr-grid">
        {shown.map((p) => (
          <ProjectCard key={p.key} p={p} />
        ))}
      </div>
      {filter === ALL && o.unassigned.length > 0 && (
        <div className="card mt-12">
          <div className="card-h">
            <h2>{t("未归属项目的目标", "Goals without a project")}</h2>
            <DecisionChip n={o.unassignedDecisions} />
          </div>
          <p className="small muted">
            {t("链上还没有记录工作区（例如草稿）。分配给 Agent 后归入对应项目。", "No workspace is recorded for these yet (such as drafts). Assigning one to an Agent places it in a project.")}
          </p>
          <div className="list">
            {o.unassigned.map((r) => (
              <GoalRow key={r.okr.id} row={r} />
            ))}
          </div>
        </div>
      )}
    </section>
  );
}

export default function ProjectPage({ route }: { route: Route }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const readable = useReadable();
  const { sessions, label } = useAgentLabel();
  const ref = projectFromRoute(route.parts);
  const back = (
    <a className="back" href="#/workbench">
      <Icon name="left" size="sm" />
      {t("工作台", "Workbench")}
    </a>
  );
  if (!readable)
    return (
      <>
        {back}
        <Empty icon="lock" title={t("本设备没有查看此组织的有效授权", "This device has no current grant to view this organization")} />
      </>
    );
  if (!app.snapshot) return null;
  const o = projectOverview(app.snapshot, app.now, app.reachable);
  const p = ref && o.projects.find((x) => x.key === projectKey(ref));
  // The link names its organization, so after switching it opens nothing
  // rather than the same workspace under another organization.
  if (!p)
    return (
      <>
        {back}
        <Empty title={t("该项目不在当前组织", "This project is not in the current organization")} />
      </>
    );
  const waiting = p.goals.filter((r) => p.decisions?.includes(r.okr.id));
  return (
    <>
      {back}
      <div className="page-h">
        <div className="grow">
          <h1>{projectName(p, sessions, t)}</h1>
          <p className="small muted">
            {app.snapshot.organization.name} · <HostLine p={p} /> · <span className="mono">{shortId(p.workspace)}</span>
          </p>
          <p className="tiny muted">
            {t("最后同步", "Last synced")} {ago(o.syncedAtMs, t, lang)}
            {p.incomplete > 0 && ` · ${t(`${p.incomplete} 个目标的执行记录没有读到`, `Runs of ${p.incomplete} goal(s) were not read`)}`}
          </p>
        </div>
      </div>
      <section className="sec">
        <div className="sec-h">
          <h2>{t("需要你决定", "Needs your decision")}</h2>
        </div>
        {p.decisions === null ? (
          <div className="note warn">
            <Icon name="help" />
            <div>{t("还没有读到最新链上记录，待决定事项未知。", "Latest chain records not read yet; pending decisions unknown.")}</div>
          </div>
        ) : waiting.length ? (
          <div className="card">
            <div className="list">
              {waiting.map((r) => (
                <div className="item" key={r.okr.id}>
                  <span className="grow ellipsis">{okrTitle(app, r.okr.id)}</span>
                  <Btn size="sm" kind="primary" label={t("去处理", "Review")} onClick={() => go(`okrs/${r.okr.id}`)} />
                </div>
              ))}
            </div>
          </div>
        ) : (
          <div className="calm">
            <Icon name="check" />
            <span>{t("这个项目没有需要你决定的事项。", "Nothing in this project needs you.")}</span>
          </div>
        )}
      </section>
      <QuickTask key={p.key} project={p.key} />
      <MemoryList key={`m:${p.key}`} project={p.key} />
      <section className="sec">
        <div className="sec-h">
          <h2>{t("目标", "Goals")}</h2>
          <span className="small muted">{p.goals.length}</span>
        </div>
        <div className="card">
          <div className="list">
            {p.goals.map((r) => (
              <GoalRow key={r.okr.id} row={r} />
            ))}
            {!p.goals.length && <div className="small muted">{t("这个项目还没有目标。", "No goals in this project yet.")}</div>}
          </div>
        </div>
      </section>
      <section className="sec">
        <div className="sec-h">
          <h2>Agents</h2>
        </div>
        <div className="card">
          <div className="list">
            {p.agents.map((a) => (
              <div className="item" key={a.id}>
                <span className="grow ellipsis">{label(a)}</span>
                <span className="tiny muted mono">{shortId(a.id)}</span>
              </div>
            ))}
            {!p.agents.length && <div className="small muted">{t("原来的 Agent 已不在此组织。", "Its Agent is no longer in this organization.")}</div>}
          </div>
        </div>
      </section>
    </>
  );
}
