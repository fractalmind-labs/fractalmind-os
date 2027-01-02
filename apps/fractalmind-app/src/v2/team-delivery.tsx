// App v2 (#165): one patch, made by one Agent and checked by another, for the
// person who stays responsible. Each request, return and acceptance is theirs
// to confirm; nothing here moves on by itself.
import { useEffect, useMemo, useRef, useState } from "react";
import type { SelfPayTransactionOutcome } from "@fractalmind-labs/fractalmind-sdk";
import type { Agent, Okr } from "../domain";
import type { Outdated, Review } from "../diagnosis-review";
import { checkPatch, repairKind, repairObstacles, suggestedPaths, validRepairPath } from "../repair";
import { accept, deliveryState, handOver, rework, standardItems, suggestedRework, TeamDeliveryError, unfit, validPlan, type Decision, type Need, type Plan, type Role, type State } from "../team-delivery";
import type { DeliveryApi, Loaded, Pending, Prepared, Sending, Stage } from "../team-delivery-source";
import { dateTime, Btn, Icon, sui, useLang, useT, type Translate } from "./ui";

const ROLE: Record<Role, [string, string]> = { make: ["执行者", "Maker"], check: ["复核者", "Reviewer"] };
const PHASE: Record<State["phase"], [string, string]> = {
  make: ["等你把任务发给执行者", "Waiting for you to send it to the maker"],
  making: ["执行者正在做", "The maker is working"],
  check: ["等你发去复核", "Waiting for you to send it for review"],
  checking: ["正在独立复核", "Under independent review"],
  rework: ["复核没有通过，等你退回", "The review failed; yours to return"],
  accept: ["复核通过，等你验收", "The review passed; yours to accept"],
  person: ["停在这里，需要你处理", "Stopped here; it needs you"],
  accepted: ["你已验收", "You accepted it"],
  stopped: ["已停止，没有交付", "Stopped; nothing was delivered"],
};
const NEED: Record<Need, [string, string]> = {
  reviewer_unfit: ["复核者现在不能工作：已撤销、没有确认控制，或不能强制约束。", "The reviewer cannot work now: it was revoked, is not confirmed, or cannot be enforced."],
  executor_unfit: ["执行者现在不能工作：已撤销、没有确认控制，或不能强制约束。", "The maker cannot work now: it was revoked, is not confirmed, or cannot be enforced."],
  make_failed: ["执行者没有做出补丁，已试过允许的次数。", "The maker produced no patch within the allowed tries."],
  nothing_changed: ["执行者说没有需要改的地方。", "The maker says nothing needed changing."],
  outcome_unknown: ["结果不明。请先在那台电脑上核实，不会自动重试。", "The outcome is unknown. Check on that computer first; nothing is retried by itself."],
  patch_too_long: ["补丁太长，不能发去复核。请缩小范围重新开始。", "The patch is too long to send for review. Start again with a smaller scope."],
  check_not_possible: ["有检查项没有运行，所以不算通过。", "Some checks did not run, so this is not a pass."],
  checks_disagree: ["两次复核结论不同，所以不算通过。", "Two reviews disagree, so this is not a pass."],
  reviewer_lost: ["复核者没有给出结论，已试过允许的次数。", "The reviewer gave no verdict within the allowed tries."],
  executor_lost: ["执行者没有接收，已试过允许的次数。", "The maker did not take it within the allowed tries."],
  versions_used: ["已到允许的版本数，仍未通过。", "The allowed versions are used up and it still fails."],
  calls_used: ["剩余步数不够再走一步。", "The steps left are not enough for the next part."],
  deadline: ["已过截止时间。", "The deadline has passed."],
  not_active: ["目标不在进行中，或约定已变更。", "The goal is not active, or its agreement changed."],
  report_refused: ["交回的报告不完整，或不是这个任务的，没有采用。", "The report was incomplete or about another task, and was not used."],
};
const ITEM: Record<string, [string, string]> = {
  applies: ["能套用到基准提交", "Applies to the base commit"],
  scope: ["只改允许的路径", "Changes only allowed paths"],
  format: ["Go 格式", "Go format"],
};
const RESULT: Record<string, [string, string, string]> = {
  passed: ["ok", "通过", "Passed"],
  failed: ["danger", "没有通过", "Failed"],
  not_run: ["muted", "没有运行", "Not run"],
  incomplete: ["warn", "不完整", "Incomplete"],
  blocked: ["warn", "没有结论", "No verdict"],
};
const STAGE: Record<Stage, [string, string]> = {
  permission: ["先允许和这个 Agent 直接沟通：只读状态，7 天", "First allow direct contact with this Agent: status only, for 7 days"],
  message: ["保存任务", "Save the task"],
  approval: ["申请这一次的准确范围", "Ask for this exact scope"],
  decision: ["只批准这一次", "Approve this once"],
  capability: ["给出这一次的执行权限", "Give authority for this once"],
  run: ["签名这次执行", "Sign this run"],
  send: ["交给 Agent", "Hand it to the Agent"],
  wait: ["已交出，等结果", "Handed over; waiting for the result"],
  over: ["这次请求已失效，请重新读取", "This request is no longer valid; read again"],
};
const ERRORS: Record<string, [string, string]> = {
  invalid_plan: ["请检查路径和两个 Agent：路径在仓库内、不重复，最多 16 个，两个 Agent 不能相同。", "Check the paths and the two Agents: paths inside the repository, no repeats, at most 16; two different Agents."],
  not_allowed: ["现在不能这样做，请重新读取。", "This cannot be done now; read again."],
  invalid_history: ["协作记录读不通，没有采用。", "The record of this work does not add up and was not used."],
  failed: ["链上没有成功，没有任何变化。", "It failed on chain; nothing changed."],
  unknown: ["交易结果不明，请稍后重新读取，不要重复操作。", "The outcome is unknown; read again later and do not repeat it."],
  state_changed: ["情况刚刚变化，请重新读取。", "Something just changed; read again."],
};
const errorOf = (e: unknown, t: Translate) => {
  const code = e && typeof e === "object" && "code" in e ? String(e.code) : "";
  return ERRORS[code] ? t(...ERRORS[code]) : t("没有完成，请稍后重新读取。", "Not completed; read again shortly.");
};
const lines = (s: string) => [...new Set(s.split("\n").map((x) => x.trim().replace(/^\.\//, "").replace(/\/+$/, "")).filter(Boolean))];
const folder = (p: string) => (p.includes("/") && /\.[A-Za-z0-9]+$/.test(p) ? p.slice(0, p.lastIndexOf("/")) : p);
export const LIMITS = { versions: 3, tries: 2, calls: 200, days: 7 };

type Props = {
  review: Review;
  okr: Okr;
  agents: readonly Agent[];
  label: (a: Agent) => string;
  outdated: Outdated[];
  /** What the start relies on, read again just before signing. */
  recheck: () => Promise<{ okr: Okr; outdated: Outdated[]; owner: boolean }>;
  /** With signing, or only to read: a device that may only read still sees it. */
  api: (sign: boolean) => Promise<DeliveryApi>;
  nowMs?: () => number;
  newId?: () => string;
};
export function TeamDeliveryCard({ review, okr, agents, label, outdated, recheck, api, nowMs = Date.now, newId = () => crypto.randomUUID() }: Props) {
  const t = useT();
  const lang = useLang();
  const [data, setData] = useState<Loaded | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState<{ what: string; value: Pending; after: () => Promise<void> } | null>(null);
  const [stage, setStage] = useState<{ key: string; stage: Stage } | null>(null);
  const sending = useRef<{ key: string; value: Sending } | null>(null);
  const live = useRef(true);
  useEffect(() => () => void (live.current = false), []);

  const fit = (agent: string) => unfit(agents, agent);
  const stateOf = (d: Loaded, now: Pick<Okr, "state" | "agreement_version"> = okr): State | null => (d.saved ? deliveryState(d.saved.plan, d.saved.entries, d.steps, { okr: now, unfit: fit, nowMs: nowMs() }) : null);
  const state = useMemo(() => (data ? stateOf(data) : null), [data, agents, okr]);
  const read = async () => {
    const d = await (await api(false)).load();
    if (live.current) setData(d);
    return d;
  };
  const wrap = async (work: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    await work().catch((e) => live.current && setError(errorOf(e, t)));
    if (live.current) setBusy(false);
  };
  useEffect(() => void wrap(async () => void (await read())), [review.recordId]);

  /** Shows the fee first. Something already settled is not signed again. */
  const offer = async (what: string, value: Prepared, after: () => Promise<void>) => {
    if (typeof value !== "string") return setPending({ what, value, after });
    await settle(value, after);
  };
  const settle = async (status: SelfPayTransactionOutcome["status"], after: () => Promise<void>) => {
    if (status !== "confirmed") throw new Coded(status);
    await after();
  };
  const sign = () =>
    wrap(async () => {
      const p = pending!;
      setPending(null);
      await settle(await p.value.submit(), p.after);
    });
  const again = async () => void (await read());

  const begin = (plan: Plan) =>
    wrap(async () => {
      validPlan(plan);
      const client = await api(true);
      const guard = async () => {
        const now = await recheck();
        if (repairObstacles({ review, okr: now.okr, owner: now.owner, outdated: now.outdated, nowMs: nowMs() }).length || unfit(agents, plan.executor) || unfit(agents, plan.reviewer, plan.executor)) throw new TeamDeliveryError("not_allowed");
      };
      await guard();
      await offer(t("签名开始", "Sign to start"), await client.decide(plan, "0", { kind: "start" }, guard), async () => {
        setOpen(false);
        await again();
      });
    });
  /** The decision is worked out again from fresh facts before it is signed. */
  const decide = (what: string, choose: (plan: Plan, s: State) => Decision) =>
    wrap(async () => {
      const client = await api(true);
      const d = await read();
      const plan = d.saved!.plan;
      const decision = choose(plan, stateOf(d)!);
      const guard = async () => {
        const fresh = await client.load();
        if (fresh.revision !== d.revision || JSON.stringify(choose(plan, stateOf(fresh)!)) !== JSON.stringify(decision)) throw new TeamDeliveryError("not_allowed");
      };
      await offer(what, await client.decide(plan, d.revision, decision, guard), again);
    });

  const key = state?.next ? JSON.stringify(state.next) : "";
  /** The same sender for every stage: only it holds the signed command. */
  const sender = async () => {
    if (sending.current?.key !== key) sending.current = { key, value: await (await api(true)).open(data!.saved!.plan, data!.saved!.entries, state!) };
    return sending.current.value;
  };
  const look = async () => {
    const at = await (await sender()).stage();
    if (at === "wait" || at === "over") {
      setStage(null);
      sending.current = null;
      await read();
    } else setStage({ key, stage: at });
  };
  const advance = () =>
    wrap(async () => {
      const s = await sender();
      if (stage?.stage === "send") {
        await s.send().catch((e) => {
          // The answer was lost, the Run was not: only it is read from here on.
          if ((e as { code?: string })?.code !== "command_outcome_unknown") throw e;
        });
        setStage(null);
        sending.current = null;
        return again();
      }
      await offer(t(...STAGE[stage!.stage]), await s.prepare(), look);
    });

  const blocked = repairObstacles({ review, okr, owner: true, outdated, nowMs: nowMs() });
  if (data && !data.saved && (blocked.length || !repairKind(review.report))) return null;
  const name = (id: string) => {
    const a = agents.find((x) => x.id === id);
    return a ? label(a) : `${id.slice(0, 8)}…`;
  };
  return (
    <section className="mt-16" aria-label={t("两个 Agent 协作", "Two Agents")}>
      {!data && busy && <p className="small muted">{t("正在读取协作记录…", "Reading the record of this work…")}</p>}
      {data && !state && !open && <Btn size="sm" disabled={busy} label={t("让一个 Agent 修、另一个复核…", "Have one Agent fix it and another check…")} onClick={() => setOpen(true)} />}
      {data && !state && open && !pending && <Start {...{ review, okr, agents, label, busy, nowMs, newId }} onStart={(p) => void begin(p)} onCancel={() => setOpen(false)} />}
      {state && data?.saved && (
        <div className="col">
          <div className="row wrap">
            <span className="strong grow">{t(...PHASE[state.phase])}</span>
            <Btn size="sm" kind="ghost" disabled={busy} label={busy ? t("正在处理…", "Working…") : t("重新读取", "Read again")} onClick={() => void wrap(again)} />
          </div>
          {state.need && (
            <div className="note warn">
              <Icon name="alert" />
              <div>{t(...NEED[state.need])}</div>
            </div>
          )}
          <p className="small muted" style={{ overflowWrap: "anywhere" }}>
            {t("负责人是你，不会改变", "You are responsible; that does not change")} · {t(...ROLE.make)} {name(state.executor)} · {t(...ROLE.check)} {name(state.reviewer)} · {t(`第 ${state.versions.length} 版，最多 ${data.saved.plan.limits.versions} 版`, `version ${state.versions.length} of at most ${data.saved.plan.limits.versions}`)} · {t(`已用 ${state.calls} 步，最多 ${data.saved.plan.limits.calls} 步`, `${state.calls} of ${data.saved.plan.limits.calls} steps used`)} · {t("截止", "until")} {dateTime(data.saved.plan.limits.deadlineMs, lang)}
          </p>
          <Versions state={state} plan={data.saved.plan} name={name} />
          {!pending && state.next && (
            <div className="col">
              <p className="small">
                {state.next.role === "make"
                  ? t(`请 ${name(state.next.agent)} 做第 ${state.next.version} 版，只改：`, `Ask ${name(state.next.agent)} for version ${state.next.version}, changing only:`)
                  : t(`请 ${name(state.next.agent)} 用自己的仓库副本复核第 ${state.next.version} 版，检查：`, `Ask ${name(state.next.agent)} to check version ${state.next.version} in its own clone, looking at:`)}{" "}
                <span className="mono" style={{ overflowWrap: "anywhere" }}>
                  {(state.next.role === "make" ? state.next.paths : [...new Set(data.saved.plan.items.flatMap((i) => i.paths ?? []))]).join("、")}
                </span>
              </p>
              <div className="row wrap">
                {stage?.key === key ? (
                  <Btn kind="primary" size="sm" disabled={busy} label={t(...STAGE[stage.stage])} onClick={() => void advance()} />
                ) : (
                  <Btn kind="primary" size="sm" disabled={busy} label={data.steps.some((x) => x.state === null && x.role === state.next!.role && x.version === state.next!.version && x.attempt === state.next!.attempt) ? t("接着发送", "Go on sending") : state.next.attempt > 1 ? t(`再发一次（第 ${state.next.attempt} 次）`, `Send again (try ${state.next.attempt})`) : t("准备发送", "Prepare to send")} onClick={() => void wrap(look)} />
                )}
              </div>
              <p className="small muted">{t("发送分几步签名，每一步先显示链上费用。从保存任务起 5 分钟内要发完。没有模型费用。", "Sending takes a few signatures, each with its network fee shown first. Finish within 5 minutes of saving the task. There is no model fee.")}</p>
            </div>
          )}
          {!pending && state.phase === "rework" && <Return key={state.versions.length} plan={data.saved.plan} state={state} busy={busy} onReturn={(reason, paths) => void decide(t("签名退回", "Sign the return"), (p, s) => rework(p, s, reason, paths))} />}
          {!pending && state.phase === "accept" && <Accept n={state.versions.length} busy={busy} onAccept={(note) => void decide(t("签名验收", "Sign the acceptance"), (_, s) => accept(s, note))} />}
          {!pending && !["accepted", "stopped"].includes(state.phase) && (
            <Change
              plan={data.saved.plan}
              state={state}
              agents={agents}
              label={label}
              busy={busy}
              onHandOver={(role, to, reason) => void decide(t("签名换 Agent", "Sign the change of Agent"), (p, s) => handOver(p, s, role, to, reason, unfit(agents, to)))}
              onStop={(reason) => void decide(t("签名停止", "Sign the stop"), () => ({ kind: "stop", reason }))}
            />
          )}
          {state.phase === "accepted" && <Accepted state={state} />}
        </div>
      )}
      {pending && (
        <div className="row wrap">
          <Btn kind="primary" size="sm" disabled={busy} label={t(`${pending.what} · 预计 ${sui(pending.value.fee)}`, `${pending.what} · est. ${sui(pending.value.fee)}`)} onClick={() => void sign()} />
          <Btn kind="ghost" size="sm" disabled={busy} label={t("取消", "Cancel")} onClick={() => setPending(null)} />
        </div>
      )}
      {error && (
        <div className="note warn" role="alert">
          <Icon name="alert" />
          <div>
            {error} {!data && <Btn size="sm" kind="ghost" disabled={busy} label={t("重新读取", "Read again")} onClick={() => void wrap(again)} />}
          </div>
        </div>
      )}
    </section>
  );
}
class Coded extends Error {
  constructor(readonly code: string) {
    super(code);
  }
}

function Pick({ id, text, value, agents, label, onChange }: { id: string; text: string; value: string; agents: readonly Agent[]; label: (a: Agent) => string; onChange: (v: string) => void }) {
  const t = useT();
  return (
    <>
      <label className="label" htmlFor={id}>
        {text}
      </label>
      <select id={id} className="select" value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">{t("请选择", "Choose")}</option>
        {agents.map((a) => (
          <option key={a.id} value={a.id}>
            {label(a)}
          </option>
        ))}
      </select>
    </>
  );
}

function Start({ review, okr, agents, label, busy, nowMs, newId, onStart, onCancel }: { review: Review; okr: Okr; agents: readonly Agent[]; label: (a: Agent) => string; busy: boolean; nowMs: () => number; newId: () => string; onStart: (p: Plan) => void; onCancel: () => void }) {
  const t = useT();
  const able = agents.filter((a) => !unfit(agents, a.id));
  const first = useMemo(() => suggestedPaths(review.report), [review.recordId]);
  const [executor, setExecutor] = useState("");
  const [reviewer, setReviewer] = useState("");
  const [paths, setPaths] = useState(first.join("\n"));
  const [allowed, setAllowed] = useState([...new Set(first.map(folder))].join("\n"));
  const [agreed, setAgreed] = useState(false);
  if (able.length < 2)
    return (
      <div className="note warn">
        <Icon name="alert" />
        <div>
          {t(
            `需要两个不同的、执行端能强制约束的 Agent，现在有 ${able.length} 个。缺少独立复核者，不能开始。`,
            `This needs two different Agents whose Host enforces limits; there are ${able.length}. Without an independent reviewer it cannot start.`,
          )}{" "}
          <Btn size="sm" kind="ghost" label={t("关闭", "Close")} onClick={onCancel} />
        </div>
      </div>
    );
  const until = [nowMs() + LIMITS.days * 24 * 3_600_000, ...[okr.expires_at_ms, okr.deadline_ms].map(Number).filter((n) => n > 0)];
  const edit = (set: (v: string) => void) => (v: string) => (set(v), setAgreed(false));
  const start = () => {
    const wide = lines(allowed);
    onStart({
      id: newId(),
      okrId: okr.id,
      agreementVersion: okr.agreement_version,
      lead: okr.owner_human,
      executor,
      reviewer,
      repository: review.report.identity.repository,
      base: review.decision.binding.runHead,
      diagnosis: review.recordId,
      paths: lines(paths),
      allowed: wide,
      items: standardItems(wide, wide),
      rule: { name: "go-format", version: 1 },
      limits: { versions: LIMITS.versions, tries: LIMITS.tries, calls: LIMITS.calls, deadlineMs: Math.min(...until) },
    });
  };
  return (
    <div className="col">
      <p className="small">{t("一个 Agent 生成补丁，另一个在自己的仓库副本里重新检查。没通过就由你退回，通过了也要你验收。负责人一直是你。", "One Agent makes the patch and another checks it again in its own clone. You return it when it fails, and it still needs your acceptance when it passes. You stay responsible throughout.")}</p>
      <p className="small muted" style={{ overflowWrap: "anywhere" }}>
        {review.report.identity.repository} @ <span className="mono">{review.decision.binding.runHead}</span>
      </p>
      <Pick id="team-executor" text={t("谁来做", "Who makes it")} value={executor} agents={able.filter((a) => a.id !== reviewer)} label={label} onChange={edit(setExecutor)} />
      <Pick id="team-reviewer" text={t("谁来复核", "Who checks it")} value={reviewer} agents={able.filter((a) => a.id !== executor)} label={label} onChange={edit(setReviewer)} />
      <label className="label" htmlFor="team-paths">
        {t("第一版可以改哪里，每行一个", "Where the first version may change files, one per line")}
      </label>
      <textarea id="team-paths" className="input" rows={3} value={paths} disabled={busy} onChange={(e) => edit(setPaths)(e.target.value)} />
      <label className="label" htmlFor="team-allowed">
        {t("返工最多可以改到哪里，复核也检查这些地方", "The widest a rework may go; the review looks at all of it")}
      </label>
      <textarea id="team-allowed" className="input" rows={3} value={allowed} disabled={busy} onChange={(e) => edit(setAllowed)(e.target.value)} />
      <dl className="small">
        <dt className="strong">{t("复核什么", "What is checked")}</dt>
        <dd>{t("能套用到这个提交、只改允许的路径、这些路径下的 Go 文件都符合 gofmt。不运行测试。", "It applies to this commit, changes only allowed paths, and every Go file there is in gofmt's format. No tests are run.")}</dd>
        <dt className="strong">{t("到哪里为止", "Limits")}</dt>
        <dd>
          {t(
            `最多 ${LIMITS.versions} 版，每一步最多发 ${LIMITS.tries} 次，共 ${LIMITS.calls} 步，最长 ${LIMITS.days} 天。到了就停下来交给你。`,
            `At most ${LIMITS.versions} versions, ${LIMITS.tries} sends for each part, ${LIMITS.calls} steps in all and ${LIMITS.days} days. Then it stops and comes to you.`,
          )}
        </dd>
      </dl>
      <label className="check">
        <input type="checkbox" checked={agreed} disabled={busy || !executor || !reviewer || !lines(paths).length || !lines(allowed).length} onChange={(e) => setAgreed(e.target.checked)} />
        {t("我同意按以上分工和范围开始", "I agree to start with these roles and this scope")}
      </label>
      <div className="row wrap">
        <Btn kind="primary" size="sm" disabled={busy || !agreed} label={busy ? t("正在核对…", "Checking…") : t("下一步：查看费用", "Next: see the fee")} onClick={start} />
        <Btn kind="ghost" size="sm" disabled={busy} label={t("取消", "Cancel")} onClick={onCancel} />
      </div>
    </div>
  );
}

/** Every version with its own checks. An old report stays under its version. */
export function Versions({ state, plan, name }: { state: State; plan: Plan; name: (id: string) => string }) {
  const t = useT();
  const lang = useLang();
  const shown = state.versions.filter((v) => v.make);
  if (!shown.length) return null;
  return (
    <div className="list">
      {[...shown].reverse().map((v) => (
        <div className="item top" key={v.n}>
          <details className="grow" style={{ minWidth: 0 }} open={v.n === shown.at(-1)!.n}>
            <summary>
              <span className="strong">{t(`第 ${v.n} 版`, `Version ${v.n}`)}</span>{" "}
              <span className="small muted">
                {v.patch ? t(`改了 ${v.files.length} 个文件`, `${v.files.length} files changed`) : t("还没有补丁", "no patch yet")} · {name(v.make!.agent)}
                {v.decision?.decision.kind === "rework" && ` · ${t("已退回", "returned")}`}
                {v.decision?.decision.kind === "accept" && ` · ${t("已验收", "accepted")}`}
              </span>
            </summary>
            {v.patch && (
              <p className="tiny muted mono" style={{ overflowWrap: "anywhere" }}>
                SHA-256 {v.patch.hash}
              </p>
            )}
            {v.patch?.text && (
              <details>
                <summary className="small">{t("查看差异", "See the difference")}</summary>
                <pre className="mono small" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
                  {v.patch.text}
                </pre>
              </details>
            )}
            {v.checks.map((c) => (
              <div key={`${c.step.agent}-${c.step.attempt}`} className="small mt-8">
                <div>
                  {t(...ROLE.check)} {name(c.step.agent)} · {t(`第 ${c.step.attempt} 次`, `try ${c.step.attempt}`)} ·{" "}
                  {c.result ? (
                    <span className={`st ${RESULT[c.result.status][0]}`}>{t(RESULT[c.result.status][1], RESULT[c.result.status][2])}</span>
                  ) : c.refused ? (
                    t("报告没有采用", "report not used")
                  ) : c.step.endedAtMs === null ? (
                    t("没有结果", "no result")
                  ) : (
                    t("没有报告", "no report")
                  )}
                  {c.step.endedAtMs !== null && <span className="muted"> · {dateTime(c.step.endedAtMs, lang)}</span>}
                </div>
                {c.result?.items.map((i) => (
                  <div key={i.id} style={{ overflowWrap: "anywhere" }}>
                    <span className={`st ${RESULT[i.result][0]}`}>{t(RESULT[i.result][1], RESULT[i.result][2])}</span> {ITEM[i.id] ? t(...ITEM[i.id]) : i.id}
                    {i.files.length > 0 && <span className="mono muted">：{i.files.join("、")}</span>}
                  </div>
                ))}
                {c.result && (
                  <div className="tiny muted" style={{ overflowWrap: "anywhere" }}>
                    {t("规则", "Rule")} {plan.rule.name} {plan.rule.version} · {c.result.environment.os}/{c.result.environment.arch} · {c.result.environment.go} · Git {c.result.environment.git}
                    {c.result.tree && ` · tree ${c.result.tree.slice(0, 12)}`}
                  </div>
                )}
              </div>
            ))}
            {v.decision?.decision.kind === "rework" && (
              <p className="small" style={{ overflowWrap: "anywhere" }}>
                {t("退回原因：", "Returned because: ")}
                {v.decision.decision.reason}
              </p>
            )}
          </details>
        </div>
      ))}
    </div>
  );
}

function Return({ plan, state, busy, onReturn }: { plan: Plan; state: State; busy: boolean; onReturn: (reason: string, paths: string[]) => void }) {
  const t = useT();
  const [reason, setReason] = useState("");
  const [paths, setPaths] = useState(() => suggestedRework(plan, state).join("\n"));
  const chosen = lines(paths);
  const inside = chosen.length > 0 && chosen.every((p) => validRepairPath(p) && plan.allowed.some((a) => p === a || p.startsWith(`${a}/`)));
  return (
    <div className="col">
      <p className="small">{t(`退回给执行者，会附上第 ${state.versions.length} 版的编号、没通过的项和复核记录。`, `The return names version ${state.versions.length}, the items that failed and the review.`)}</p>
      <label className="label" htmlFor="team-reason">
        {t("为什么退回", "Why it goes back")}
      </label>
      <input id="team-reason" className="input" maxLength={500} value={reason} disabled={busy} onChange={(e) => setReason(e.target.value)} />
      <label className="label" htmlFor="team-rework">
        {t("下一版可以改哪里", "Where the next version may change files")}
      </label>
      <textarea id="team-rework" className="input" rows={3} value={paths} disabled={busy} onChange={(e) => setPaths(e.target.value)} />
      {!inside && <p className="small muted">{t("只能在开始时允许的路径之内。", "Only inside the paths allowed at the start.")}</p>}
      <div className="row wrap">
        <Btn kind="primary" size="sm" disabled={busy || !reason.trim() || !inside} label={t("退回返工：查看费用", "Return it: see the fee")} onClick={() => onReturn(reason, chosen)} />
      </div>
    </div>
  );
}
function Accept({ n, busy, onAccept }: { n: number; busy: boolean; onAccept: (note: string) => void }) {
  const t = useT();
  const [note, setNote] = useState("");
  return (
    <div className="col">
      <p className="small">{t(`只验收第 ${n} 版这个补丁。不会推送、合并，也不会把关键结果记为完成。`, `This accepts only the patch of version ${n}. It pushes and merges nothing and completes no key result.`)}</p>
      <label className="label" htmlFor="team-note">
        {t("备注（可不填）", "Note (optional)")}
      </label>
      <input id="team-note" className="input" maxLength={1000} value={note} disabled={busy} onChange={(e) => setNote(e.target.value)} />
      <div className="row wrap">
        <Btn kind="primary" size="sm" disabled={busy} label={t(`验收第 ${n} 版：查看费用`, `Accept version ${n}: see the fee`)} onClick={() => onAccept(note)} />
      </div>
    </div>
  );
}

/** Giving a part to another Agent, or stopping. Both need a reason. */
function Change({ plan, state, agents, label, busy, onHandOver, onStop }: { plan: Plan; state: State; agents: readonly Agent[]; label: (a: Agent) => string; busy: boolean; onHandOver: (role: Role, to: string, reason: string) => void; onStop: (reason: string) => void }) {
  const t = useT();
  const [mode, setMode] = useState<"handover" | "stop" | null>(null);
  const [to, setTo] = useState("");
  const [reason, setReason] = useState("");
  const role: Role = state.versions.at(-1)?.patch ? "check" : "make";
  const others = agents.filter((a) => {
    try {
      return !!handOver(plan, state, role, a.id, "-", unfit(agents, a.id));
    } catch {
      return false;
    }
  });
  if (!mode)
    return (
      <div className="row wrap">
        {others.length > 0 && <Btn size="sm" kind="ghost" disabled={busy} label={role === "make" ? t("换执行者…", "Change the maker…") : t("换复核者…", "Change the reviewer…")} onClick={() => setMode("handover")} />}
        <Btn size="sm" kind="ghost" disabled={busy} label={t("停止协作…", "Stop this…")} onClick={() => setMode("stop")} />
      </div>
    );
  return (
    <div className="col">
      {mode === "handover" ? (
        <>
          <p className="small">{t("已经交来的补丁和结论会保留。换过之后，不再等原来的 Agent。", "Patches and verdicts already in stay. After the change, the earlier Agent is no longer waited for.")}</p>
          <Pick id="team-to" text={t(...ROLE[role])} value={to} agents={others} label={label} onChange={setTo} />
        </>
      ) : (
        <p className="small">{t("停止后不再发送新请求，这次协作算没有交付。已经在做的那一步不会被打断。", "After stopping, nothing more is sent and nothing counts as delivered. A step already under way is not interrupted.")}</p>
      )}
      <label className="label" htmlFor="team-why">
        {t("原因", "Reason")}
      </label>
      <input id="team-why" className="input" maxLength={500} value={reason} disabled={busy} onChange={(e) => setReason(e.target.value)} />
      <div className="row wrap">
        <Btn size="sm" kind={mode === "stop" ? "danger" : "primary"} disabled={busy || !reason.trim() || (mode === "handover" && !to)} label={t("查看费用", "See the fee")} onClick={() => (mode === "stop" ? onStop(reason.trim()) : onHandOver(role, to, reason))} />
        <Btn size="sm" kind="ghost" disabled={busy} label={t("取消", "Cancel")} onClick={() => setMode(null)} />
      </div>
    </div>
  );
}
function Accepted({ state }: { state: State }) {
  const t = useT();
  const v = state.versions.at(-1)!;
  const save = async () => {
    const url = URL.createObjectURL(new Blob([await checkPatch(v.patch!.text!, v.patch!.hash)], { type: "text/x-patch" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = `delivery-v${v.n}.patch`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  return (
    <div className="row wrap">
      <span className="small muted grow">{t("补丁没有推送或合并，怎么用由你决定。", "The patch was not pushed or merged; how to use it is up to you.")}</span>
      {v.patch?.text && <Btn size="sm" icon="download" label={t("保存补丁", "Save the patch")} onClick={() => void save()} />}
    </div>
  );
}
