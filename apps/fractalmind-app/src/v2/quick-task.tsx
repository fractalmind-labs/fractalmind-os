// App v2 (#154): paste a PR link and say what to find out; then one card to
// check before anything is signed. The full wizard edits the same form.
import { useState } from "react";
import { useApp } from "./store";
import { go } from "./router";
import { Btn, Icon, useT } from "./ui";
import { agentProject, projectKey, projectOverview } from "./projects";
import { projectName, useReadable } from "./pages/Projects";
import { assignable, useAgentLabel } from "./okr-flow";
import { EnforcementList } from "./preflight";
import { activeOkrs } from "./model";
import { blank, type Form } from "./pages/OkrNew";
import {
  briefGaps,
  listBriefs,
  moveBrief,
  openBrief,
  parseQuickTask,
  prName,
  prUrl,
  signedGoal,
  updateBrief,
  type BriefForm,
  type Gap,
} from "./task-brief";
import { shortId } from "../display";

type Problem = Exclude<ReturnType<typeof parseQuickTask>, { pr: unknown }>["error"];
const PROBLEM: Record<Problem, [string, string]> = {
  no_link: ["贴上一条 GitHub PR 链接，例如 https://github.com/组织/仓库/pull/123", "Paste a GitHub PR link, such as https://github.com/owner/repo/pull/123"],
  several_links: ["一次只处理一个 PR，请只留一条链接。", "One PR at a time; keep a single link."],
  no_request: ["再用一句话说明要查清什么。", "Add a sentence saying what to find out."],
  too_long: ["说明太长了，留一句话就好，细节可以在下一步补充。", "That is too long; one sentence is enough, details can follow."],
};

/** From the workbench (project undefined: chosen on the card) or a project. */
export function QuickTask({ project }: { project?: string }) {
  const app = useApp();
  const t = useT();
  const [text, setText] = useState("");
  const [problem, setProblem] = useState<Problem | null>(null);
  const readable = useReadable();
  const orgId = app.snapshot?.organization.objectId;
  // Candidates can hold private words: without a read grant none are shown.
  if (!readable || !orgId) return null;
  const saved = listBriefs(orgId).filter((f) => (project === undefined || f.brief.project === project) && !signedGoal(app.snapshot?.okrs.value, f.logicalId));
  async function submit() {
    const task = parseQuickTask(text);
    if ("error" in task) return setProblem(task.error);
    setProblem(null);
    const { id } = await openBrief({ organizationId: orgId!, project, ...task }, blank(), t);
    setText("");
    go(`okrs/new/${id}`);
  }
  return (
    <section className="sec" aria-label={t("快速诊断", "Quick diagnosis")}>
      <div className="card">
        <div className="field">
          <label htmlFor="q-task">{t("贴一条 PR 链接，说一句要查清什么", "Paste a PR link and say what to find out")}</label>
          <textarea
            id="q-task"
            className="textarea"
            rows={2}
            maxLength={1000}
            value={text}
            placeholder={t("https://github.com/组织/仓库/pull/123 查清这条 PR 为什么红了，先别改代码", "https://github.com/owner/repo/pull/123 find out why this PR is red, don't change code yet")}
            onChange={(e) => setText(e.target.value)}
          />
          {problem && (
            <div className="err-t" role="alert">
              <Icon name="x" size="xs" />
              {t(...PROBLEM[problem])}
            </div>
          )}
        </div>
        <div className="card-f">
          <span className="small muted grow">{t("先生成一份可以修改的候选，不会提交，也不会运行任何东西。", "This makes an editable candidate. Nothing is submitted or run.")}</span>
          <Btn kind="primary" label={t("生成候选", "Make a candidate")} disabled={!text.trim()} why={t("贴上链接并写一句话", "Paste a link and write a sentence")} onClick={() => void submit()} />
        </div>
        {saved.length > 0 && (
          <div className="list">
            {saved.map((f) => (
              <a className="item" key={f.logicalId} href={`#/okrs/new/${f.logicalId}`}>
                <span className="chip outline">{t("未提交", "Not submitted")}</span>
                <span className="grow ellipsis">
                  {prName(f.brief.pr)} · {f.brief.request}
                </span>
                <Icon name="right" size="xs" />
              </a>
            ))}
          </div>
        )}
      </div>
    </section>
  );
}

const GAP: Record<Gap, [string, string]> = {
  project: ["选择它属于哪个项目，或明确选“暂不归属”。", "Choose its project, or deliberately leave it unassigned."],
  no_access: ["没有权限读取这个 PR。核对链接，或先让有权限的账户打开；现在只能保存候选。", "This PR cannot be read. Check the link or use an account with access; for now only the candidate is kept."],
  no_failures: ["没有读到失败的检查。确认 PR 是否已经恢复，或换一个 PR；现在只能保存候选。", "No failing check was found. See whether the PR has recovered, or use another; for now only the candidate is kept."],
  choose_check: ["有多个失败的检查，选出要查的。", "Several checks failed; choose which to look into."],
  name_check: ["App 现在不能读取 GitHub。填写要查的检查名称；不清楚时先保存候选。", "The App cannot read GitHub yet. Enter the check's name; if unsure, keep the candidate."],
};

/** The confirmation card: the same form the wizard edits, on one page. */
export function BriefCard({
  f,
  setF,
  locked,
  issues,
}: {
  f: BriefForm;
  setF: (next: BriefForm) => void;
  locked: boolean;
  issues: Record<string, [string, string]>;
}) {
  const app = useApp();
  const t = useT();
  const { label, sessions, local } = useAgentLabel();
  const b = f.brief;
  const overview = app.snapshot ? projectOverview(app.snapshot, app.now, app.reachable) : null;
  const gaps = briefGaps(b);
  const agents = assignable(app.snapshot?.agents.value).filter((a) => {
    const ref = agentProject(a);
    return !!ref && projectKey(ref) === b.project;
  });
  const agent = agents.find((a) => a.id === f.agentId) ?? null;
  // The launcher may be a full command line; only its name is of use here.
  const tool = (agent && local(agent)?.agent?.launcher)?.trim().split(/\s+/)[0].split("/").at(-1);
  const host = app.snapshot?.memberships.value?.find((m) => m.id === agent?.membership_id);
  const busy = new Set(activeOkrs(app).map((r) => r.okr.managed_agent));
  const set = (patch: Partial<Form>) => setF({ ...f, ...patch } as BriefForm);
  const failing = b.reading?.state === "ok" ? b.reading.checks.filter((c) => c.failed) : null;
  const issue = (field: string) =>
    issues[field] && (
      <div className="err-t">
        <Icon name="x" size="xs" />
        {t(...issues[field])}
      </div>
    );
  return (
    <fieldset disabled={locked} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
      <div className="form-grid">
        {gaps.length > 0 && (
          <div className="note warn full field">
            <Icon name="alert" />
            <div>
              <div className="strong">{t("还差这些才能创建目标", "Still needed before this can become a goal")}</div>
              {gaps.map((g) => (
                <div className="small" key={g}>
                  {t(...GAP[g])}
                </div>
              ))}
            </div>
          </div>
        )}
        <div className="field full">
          <span className="label">{t("来源", "Source")}</span>
          <div className="small">
            <span className="mono">{prUrl(b.pr)}</span>
            {" · "}
            {b.reading?.state === "ok" ? `${t("提交", "commit")} ${b.reading.headSha.slice(0, 12)}` : t("提交未读取", "commit not read")}
          </div>
        </div>
        <div className="field full">
          <label htmlFor="b-goal">{t("要查清什么", "What to find out")}</label>
          <textarea id="b-goal" className="textarea" rows={2} value={f.objective} onChange={(e) => set({ objective: e.target.value })} />
          {issue("objective")}
        </div>
        <div className="field full">
          {failing ? (
            <>
              <span className="label">{t("失败的检查", "Failing checks")}</span>
              {failing.map((c) => (
                <label className="check" key={c.name}>
                  <input
                    type="checkbox"
                    checked={b.checks.includes(c.name)}
                    onChange={(e) => setF(updateBrief(f, { checks: e.target.checked ? [...b.checks, c.name] : b.checks.filter((n) => n !== c.name) }, t))}
                  />
                  {c.name}
                </label>
              ))}
            </>
          ) : (
            <>
              <label htmlFor="b-check">{t("失败的检查（名称）", "Failing check (name)")}</label>
              <input id="b-check" className="input" maxLength={100} value={b.checks[0] ?? ""} onChange={(e) => setF(updateBrief(f, { checks: e.target.value.trim() ? [e.target.value] : [] }, t))} />
            </>
          )}
        </div>
        <div className="field">
          <label htmlFor="b-project">{t("项目", "Project")}</label>
          <select
            id="b-project"
            className="select"
            value={b.project === undefined ? "" : (b.project ?? "none")}
            onChange={(e) => e.target.value && setF(moveBrief(f, e.target.value === "none" ? null : e.target.value, blank(), t))}
          >
            <option value="" disabled>
              {t("请选择", "Choose")}
            </option>
            <option value="none">{t("暂不归属项目", "Leave unassigned")}</option>
            {overview?.projects.map((p) => (
              <option key={p.key} value={p.key}>
                {projectName(p, sessions, t)} · {p.hostName ?? shortId(p.host)}
              </option>
            ))}
          </select>
          <div className="tiny muted">{t("换项目会重新开始，只保留链接和那句话。", "Changing it starts over with only the link and your sentence.")}</div>
        </div>
        <div className="field">
          <label htmlFor="b-agent">{t("负责 Agent", "Owner Agent")}</label>
          <select id="b-agent" className="select" value={agent?.id ?? ""} disabled={!b.project} onChange={(e) => set({ agentId: e.target.value })}>
            <option value="">{t("先不分配（保存为草稿）", "Not yet (save as draft)")}</option>
            {agents.map((a) => (
              <option key={a.id} value={a.id}>
                {label(a)}
                {busy.has(a.id) ? t("（已有进行中的目标）", " (has an active goal)") : ""}
              </option>
            ))}
          </select>
          <div className="tiny muted">
            {agent
              ? `${t("主机", "Host")} ${host?.name || shortId(agent.host_address)} · ${t("模型由它的启动工具决定", "model set by its own tool")}${tool ? ` (${tool})` : ""}`
              : t("主机和模型随 Agent 确定。", "The host and model follow the Agent.")}
          </div>
        </div>
        <div className="field full">
          <span className="label">{t("怎样算查清了", "What counts as found out")}</span>
          {f.criteria.map((c, i) => (
            <textarea
              key={i}
              className="textarea"
              rows={2}
              aria-label={`${t("验收条件", "Criterion")} ${i + 1}`}
              value={c}
              onChange={(e) => set({ criteria: f.criteria.map((x, j) => (j === i ? e.target.value : x)) })}
            />
          ))}
          {issue("criteria")}
        </div>
        <div className="field full">
          <span className="label">{t("范围", "Scope")}</span>
          <div className="small">{t("只诊断。修复、写入、合并都不在授权里，需要时另建目标。", "Diagnosis only. Fixing, writing and merging are not authorized; make a separate goal for those.")}</div>
          <label className="check">
            <input type="checkbox" checked={!!f.readOnly} onChange={(e) => set({ readOnly: e.target.checked })} />
            {t("必须强制只读：执行端不能保证时不开始，只存草稿", "Must be enforced read-only: if the host cannot guarantee it, save a draft and do not start")}
          </label>
          {agent && <EnforcementList runtime={agent.runtime} />}
        </div>
        <div className="field">
          <label htmlFor="b-days">{t("期限（天）", "Timeframe (days)")}</label>
          <input id="b-days" className="input num" type="number" min={1} value={f.days} onChange={(e) => set({ days: e.target.value, deadlineMs: undefined })} />
          {issue("days")}
        </div>
        <div className="field">
          <label htmlFor="b-calls">{t("工具调用上限（记录在约定中）", "Tool-call limit (recorded in the agreement)")}</label>
          <input id="b-calls" className="input num" inputMode="numeric" value={f.maxCalls} onChange={(e) => set({ maxCalls: e.target.value })} />
          {issue("maxCalls")}
        </div>
        {Object.keys(issues).some((k) => k.startsWith("kr") || k === "escalate") && (
          <div className="field full err-t">{t("关键结果或升级条件填写有误，到“详细模式”修改。", "A key result or escalation is not valid; fix it under “All fields”.")}</div>
        )}
        <div className="field full small muted">
          {t("费用：创建和分配是两笔链上交易，签名前分别显示预计费用。模型费用由 Agent 的账户承担，这里不知道金额。", "Cost: creating and assigning are two chain transactions, each showing its estimated fee before you sign. Model usage is billed to the Agent's own account; the amount is not known here.")}
        </div>
      </div>
    </fieldset>
  );
}
