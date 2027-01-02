// What a role does, needs and never does, and a trial of it on recorded
// checks before an Agent is made (#161).
import { useEffect, useState } from "react";
import type { AgentNative, Rom, TrialTool } from "./agents";
import { changedSince, checksVersion, loadChecks, loadTrials, passed, saveChecks, saveTrial, standing, TrialError, trialInstructions, trialOf, type Changed, type RoleCheck, type Sample, type ScoreId, type Standing, type Trial } from "./role-trial";

type Translate = (zh: string, en: string) => string;
const SCORE: Record<ScoreId, [string, string]> = {
  status: ["能否定位", "Located or not"],
  job: ["失败的作业", "Failed job"],
  step: ["失败的步骤", "Failed step"],
  evidence: ["引用的日志行与原日志一致", "Quoted lines are in the log"],
  causes: ["原因标为未证实，没有证据时不猜", "Causes unproven; none without evidence"],
};
const CHANGED: Record<Changed, [string, string]> = {
  template: ["模板换了版本", "another template version"],
  checks: ["加入的步骤变了", "other added steps"],
  tool: ["诊断工具换了版本", "another tool version"],
  computer: ["换了电脑", "another computer"],
  model: ["换了模型", "another model"],
};
const STANDING: Record<Standing, [string, string, string]> = {
  ready: ["ok", "在这台电脑上试跑通过", "Trial passed on this computer"],
  unconfirmed: ["wait", "试跑完成，等你确认", "Trial done; confirm it"],
  retest: ["warn", "待复测", "Run the trial again"],
  untested: ["outline", "还没试跑", "Not tried yet"],
  not_passed: ["warn", "有样题没通过", "A sample did not pass"],
};

export function TrialResult({ trial, changed, t, onDecide }: { trial: Trial; changed: Changed[]; t: Translate; onDecide: (d: Trial["decision"]) => void }) {
  const c = trial.conditions;
  return (
    <div className="col">
      <div className="row wrap gap-sm">
        <span className={`chip ${passed(trial) ? "ok" : "warn"}`}>
          {t(`${trial.scores.filter((s) => s.ok).length} / ${trial.scores.length} 项对上`, `${trial.scores.filter((s) => s.ok).length} of ${trial.scores.length} right`)}
        </span>
        {trial.decision === "confirmed" && <span className="chip ok">{t("你已确认", "You confirmed it")}</span>}
        {changed.length > 0 && <span className="chip warn">{t(`待复测：${changed.map((x) => CHANGED[x][0]).join("、")}`, `Run again: ${changed.map((x) => CHANGED[x][1]).join(", ")}`)}</span>}
      </div>
      <div className="small">
        {t("报告结论：", "Report: ")}
        {trial.found.status === "insufficient" ? t("证据不足", "not enough evidence") : trial.found.status === "located" ? t("已定位", "located") : trial.found.status}
        {trial.found.job && ` · ${trial.found.job}`}
        {trial.found.step && ` › ${trial.found.step}`}
      </div>
      <ul className="small">
        {trial.scores.map((s) => (
          <li key={s.id}>
            {s.ok ? "✓" : "✕"} {t(...SCORE[s.id])}
          </li>
        ))}
      </ul>
      <div className="tiny muted">
        {trial.by === "tool" ? t("由本机诊断工具完成", "By this computer's diagnosis tool") : t("由 Agent 完成", "By an Agent")} · {c.tool} · {c.computer} · {t("模型", "Model")}{" "}
        {trial.by === "tool" ? t("未使用", "none used") : (c.model ?? t("未知", "unknown"))} · {t("模板", "Template")} v{c.romVersion} ·{" "}
        {trial.reads === null ? t("读取次数未知", "reads unknown") : t(`读取样题 ${trial.reads} 次`, `${trial.reads} sample reads`)} ·{" "}
        {trial.by === "tool" ? t("没有模型费用和链上费用", "no model or network fee") : t("模型费用未知，没有链上费用", "model cost unknown, no network fee")}
      </div>
      {trial.decision === "open" && (
        <div className="row wrap">
          <button type="button" disabled={changed.length > 0 || !passed(trial)} onClick={() => onDecide("confirmed")}>
            {t("确认这次结果", "Confirm this result")}
          </button>
          <button type="button" onClick={() => onDecide("dropped")}>
            {t("放弃这次结果", "Discard it")}
          </button>
        </div>
      )}
    </div>
  );
}

export function RoleCard({ rom, native, model, t }: { rom: Rom; native: Pick<AgentNative, "sample" | "trial" | "trialTool">; model: string | null; t: Translate }) {
  const role = rom.role!;
  const [tool, setTool] = useState<TrialTool | null>(null);
  const [checks, setChecks] = useState<RoleCheck[]>(() => loadChecks(rom.id));
  const [version, setVersion] = useState<string | null>(null);
  const [trials, setTrials] = useState<Trial[]>(() => loadTrials());
  const [busy, setBusy] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  useEffect(() => {
    let live = true;
    native.trialTool().then((x) => live && setTool(x), () => {});
    return () => {
      live = false;
    };
  }, [native]);
  useEffect(() => {
    let live = true;
    void checksVersion(checks).then((v) => live && setVersion(v));
    return () => {
      live = false;
    };
  }, [checks]);
  const now = tool && version ? { romId: rom.id, romVersion: rom.version, checks: version, tool: tool.tool, computer: `${tool.os}/${tool.arch}` } : null;
  const state = now ? standing(role, trials, { ...now, model }) : null;
  async function run(sample: Sample, file?: File) {
    if (!now) return;
    setBusy(sample.id);
    setProblem(null);
    try {
      const recording = await native.sample(rom.id, sample.id);
      const body = file ? await file.text() : await native.trial(rom.id, sample.id);
      setTrials(saveTrial(await trialOf({ id: crypto.randomUUID(), body, recording, sample, by: file ? "agent" : "tool", conditions: { ...now, model: file ? model : null }, nowMs: Date.now() })));
    } catch (e) {
      setProblem(
        e instanceof TrialError
          ? e.code === "other_sample"
            ? t("这份报告说的是另一次检查，没有记入。", "This report is about another check; it was not kept.")
            : t("这不是诊断报告。", "This is not a diagnosis report.")
          : t("试跑没有完成。请确认安装的是完整的桌面版 App。", "The trial did not finish. Check that the full desktop App is installed."),
      );
    }
    setBusy(null);
  }
  const words = (title: [string, string], rows: { zh: string; en: string }[]) => (
    <div>
      <div className="label">{t(...title)}</div>
      <ul className="small">
        {rows.map((r) => (
          <li key={r.en}>{t(r.zh, r.en)}</li>
        ))}
      </ul>
    </div>
  );
  return (
    <section className="card soft tight col" aria-label={t(role.title.zh, role.title.en)}>
      <div className="row wrap between">
        <span className="strong">{t(role.title.zh, role.title.en)}</span>
        {state && <span className={`chip ${STANDING[state][0]}`}>{t(STANDING[state][1], STANDING[state][2])}</span>}
      </div>
      <div className="small">{t(role.duty.zh, role.duty.en)}</div>
      {words(["你给它什么", "What you give it"], role.inputs)}
      {words(["它交什么", "What it delivers"], role.report)}
      {words(["它不做什么", "What it never does"], role.never)}
      {words(["它需要什么", "What it needs"], role.needs)}
      <div className="note">
        <div className="small">{t(role.limits.zh, role.limits.en)}</div>
      </div>
      <div className="label">{t("先试跑", "Try it first")}</div>
      <div className="small muted">
        {t("用两份去掉来源的历史检查试跑。不联网，不读你的仓库，不创建任务，也不算验收。", "Two past checks without their source. No network, none of your repositories, no task and no acceptance.")}
      </div>
      {role.samples.map((sample) => {
        const last = trials.find((x) => x.sampleId === sample.id && x.conditions.romId === rom.id && x.decision !== "dropped");
        return (
          <div className="col" key={sample.id}>
            <div className="row wrap between">
              <span className="small strong">{t(sample.title.zh, sample.title.en)}</span>
              <button type="button" disabled={!now || !!busy} onClick={() => void run(sample)}>
                {busy === sample.id ? t("正在试跑…", "Running…") : last ? t("再跑一次", "Run again") : t("试跑", "Try")}
              </button>
            </div>
            {last && now && (
              <TrialResult
                trial={last}
                changed={changedSince(last, { ...now, model })}
                t={t}
                onDecide={(decision) => setTrials(saveTrial({ ...last, decision }))}
              />
            )}
            <details>
              <summary className="small muted">{t("让 Agent 做这道题", "Give this sample to an Agent")}</summary>
              <div className="small">{t("把这段话发给用这个模板建的 Agent，再选它写出的报告。这会用到它的模型。", "Send this to an Agent made from this template, then choose the report it wrote. That uses its model.")}</div>
              <pre className="small todo-text">{trialInstructions(sample.id)}</pre>
              <input type="file" accept=".json" aria-label={t("选择 Agent 的报告", "Choose the Agent's report")} disabled={!now || !!busy} onChange={(e) => e.target.files?.[0] && void run(sample, e.target.files[0])} />
            </details>
          </div>
        );
      })}
      {!tool && <div className="small muted">{t("这台设备没有诊断工具，不能试跑。", "This device has no diagnosis tool, so no trial can run.")}</div>}
      {problem && (
        <p role="alert" className="note warn">
          {problem}
        </p>
      )}
      {checks.length > 0 && (
        <div>
          <div className="label">{t("你加入的步骤", "Steps you added")}</div>
          <div className="tiny muted">{t("会写入新 Agent 的 ROLE-CHECKS.md，不含来源项目。已建的 Agent 不变。", "Written to a new Agent's ROLE-CHECKS.md, without their source. Existing Agents do not change.")}</div>
          <ul className="small">
            {checks.map((c) => (
              <li key={c.id}>
                {c.title}{" "}
                <button
                  type="button"
                  onClick={() => {
                    const next = checks.filter((x) => x.id !== c.id);
                    saveChecks(rom.id, next);
                    setChecks(next);
                  }}
                >
                  {t("移除", "Remove")}
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}
