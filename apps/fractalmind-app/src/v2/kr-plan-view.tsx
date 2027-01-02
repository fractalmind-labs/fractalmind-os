// How a goal's key results depend on each other, which samples and rule they
// ask for, and what the records say about a wait, a drift or a stall (#49).
import { judge, krStatuses, STALL_RUNS, type Judgement, type KrPlan, type KrStatus } from "../kr-plan";
import type { OkrSnapshot } from "../domain";
import { dateTime, Icon, useLang, useT, type Translate } from "./ui";

const names = (krs: readonly number[], t: Translate) => krs.map((i) => `KR${i + 1}`).join(t("、", ", "));
const days = (ms: bigint) => {
  const d = Number(ms) / 86_400_000;
  return Number.isInteger(d) ? String(d) : d.toFixed(1);
};

export function krStateText(s: KrStatus, t: Translate): string | null {
  switch (s.state) {
    case "waiting":
      return t(`等待 ${names(s.waitingFor, t)} 通过验证`, `Waiting for ${names(s.waitingFor, t)} to be verified`);
    case "unlocked":
      return t("没有未完成的依赖，按顺序轮到它时开始", "Nothing it depends on is open; starts when its turn comes");
    case "later":
      return t("排在后面；没有写明依赖", "Later in the order; no dependency was stated");
    case "awaiting_verification":
      return t("测量已达到目标，等你验证", "Measured at the target; waiting for you to verify it");
    default:
      return null;
  }
}
function windowText(s: KrStatus, t: Translate): string | null {
  if (s.windowUnknown) return t("测量记录读取失败，样本数未知", "The samples could not be read; their number is unknown");
  const w = s.window;
  if (!w) return null;
  const span = days(w.spanMs);
  const count = Math.min(w.samples.length, w.needed);
  return w.progress !== null && !w.met
    ? t(`最近 ${w.needed} 次测量里有未达到目标的`, `One of the last ${w.needed} samples missed the target`)
    : t(`${span} 天内已有 ${count}/${w.needed} 次测量`, `${count}/${w.needed} samples within ${span} days`);
}

/** The lines under one KR. Nothing is shown when the goal states nothing. */
export function KrPlanLines({ row, index, plans, now }: { row: OkrSnapshot; index: number; plans?: readonly KrPlan[]; now: bigint }) {
  const t = useT();
  if (!plans || row.okr.state !== 1) return null;
  const status = krStatuses(row, plans, now)[index];
  const rule = plans[index]?.rule;
  const lines = [krStateText(status, t), windowText(status, t), rule && t(`验证规则 ${rule.name}，第 ${rule.version} 版`, `Verification rule ${rule.name}, version ${rule.version}`)].filter(Boolean);
  return lines.length ? <div className="small muted">{lines.join(" · ")}</div> : null;
}

export function judgementText(j: Judgement, t: Translate): string {
  const kr = names(j.krs, t);
  switch (j.reason) {
    case "dependency_unverified":
      return t(`${kr} 在等前面的结果通过验证。`, `${kr} waits for an earlier result to be verified.`);
    case "dependency_met":
      return t(`${kr} 没有在等依赖。`, `${kr} waits for no dependency.`);
    case "dependency_not_stated":
      return t(`${kr} 没有写明依赖，不能判断它在等什么。`, `${kr} states no dependency, so what it waits for is unknown.`);
    case "moved_away":
      return t(`${kr} 在远离目标：最好的一次是 ${j.basis.best}，最近一次是 ${j.basis.latest}。`, `${kr} is moving away from its target: the best sample was ${j.basis.best}, the latest is ${j.basis.latest}.`);
    case "not_moving_away":
      return t(`${kr} 没有远离目标。`, `${kr} is not moving away from its target.`);
    case "no_gain":
      return t(`${kr} 可能停滞：之后完成的 ${j.basis.runs} 次执行都没有更好的测量。`, `${kr} may be stalled: none of the ${j.basis.runs} Runs finished since brought a better sample.`);
    case "gained":
      return t(`${kr} 没有停滞。`, `${kr} is not stalled.`);
    case "not_started":
      return j.kind === "drift" ? t(`${kr} 还没有测量，是否偏离未知。`, `${kr} has no sample, so a drift is unknown.`) : t(`${kr} 还没有完成的执行，是否停滞未知。`, `${kr} has no finished Run, so a stall is unknown.`);
    case "records_unreadable":
      return j.kind === "drift" ? t("测量记录读取失败，是否偏离未知。", "The samples could not be read, so a drift is unknown.") : t("执行或测量记录读取失败，是否停滞未知。", "The Runs or samples could not be read, so a stall is unknown.");
    case "latest_sample_expired":
      return t(`${kr} 最近的测量已过期，是否偏离未知。`, `${kr}'s latest sample has expired, so a drift is unknown.`);
    case "too_few_samples":
      return t(`${kr} 只有一次测量，是否偏离未知。`, `${kr} has one sample, so a drift is unknown.`);
    case "too_few_runs":
      return t(`${kr} 之后只完成 ${j.basis.runs} 次执行，不到 ${STALL_RUNS} 次，是否停滞未知。`, `${kr} finished ${j.basis.runs} Runs since, fewer than ${STALL_RUNS}, so a stall is unknown.`);
  }
}
const KIND: Record<Judgement["kind"], [string, string]> = {
  dependency: ["依赖", "Dependency"],
  drift: ["偏离", "Drift"],
  stall: ["停滞", "Stall"],
};
const MARK: Record<Judgement["verdict"], [string, string, string]> = {
  yes: ["warn", "是", "Yes"],
  no: ["ok", "否", "No"],
  unknown: ["muted", "未知", "Unknown"],
};

/** Three questions with what each answer rests on. They start nothing. */
export function GoalSignals({ row, plans, now }: { row: OkrSnapshot; plans?: readonly KrPlan[]; now: bigint }) {
  const t = useT();
  const lang = useLang();
  const list = judge(row, plans, now);
  if (!list.length) return null;
  return (
    <section className="card mt-16" aria-label={t("进展判断", "Progress signals")}>
      <div className="card-h">
        <h2>{t("进展判断", "Progress signals")}</h2>
        <span className="small muted">{t(`截至 ${dateTime(Number(now), lang)}`, `As of ${dateTime(Number(now), lang)}`)}</span>
      </div>
      <div className="list">
        {list.map((j) => (
          <div className="item top" key={j.kind}>
            <span className={`chip ${MARK[j.verdict][0]}`}>
              {t(...KIND[j.kind])} · {t(MARK[j.verdict][1], MARK[j.verdict][2])}
            </span>
            <div className="grow">
              <div>{judgementText(j, t)}</div>
              {(j.basis.samples > 0 || j.basis.runs > 0 || j.sinceMs) && (
                <div className="small muted">
                  {t(`依据：${j.basis.samples} 次测量`, `Based on ${j.basis.samples} sample${j.basis.samples === 1 ? "" : "s"}`)}
                  {j.sinceMs && t(`，从 ${dateTime(Number(j.sinceMs), lang)} 起`, `, since ${dateTime(Number(j.sinceMs), lang)}`)}
                </div>
              )}
            </div>
          </div>
        ))}
      </div>
      <div className="note mt-8">
        <Icon name="info" />
        <div className="small">{t("只根据链上的执行和测量记录判断，不会自动暂停或重做。", "Judged only from Runs and samples on chain. It never pauses or redoes anything by itself.")}</div>
      </div>
    </section>
  );
}
