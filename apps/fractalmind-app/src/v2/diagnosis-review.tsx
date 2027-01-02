// The diagnosis card of a goal (#156): which check the report is about, which
// of its facts were confirmed and by whom, and what accepting it does.
import { useCallback, useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { IndexedDbTransactionJournal, type SelfPayFeeQuote, type SelfPayTransactionOutcome } from "@fractalmind-labs/fractalmind-sdk";
import { useApp } from "./store";
import { ago, Btn, Icon, sui, useLang, useT, type Translate } from "./ui";
import { errorCode, errorText, session, useAgentLabel } from "./okr-flow";
import { knownHome } from "./receipts";
import { goalPullRequest } from "../ci-report";
import { readCi, type CiReading } from "../ci-source";
import {
  decide,
  decisionRequestId,
  DiagnosisReviewError,
  ITEMS,
  obstacles,
  outdated,
  parseHistory,
  returnMessage,
  returnRequestId,
  reviewItems,
  reviewLogicalId,
  submission,
  type Decision,
  type ItemId,
  type Obstacle,
  type Outdated,
  type Returned,
  type Review,
  type ReviewItem,
  type Submission,
} from "../diagnosis-review";
import { usage, type Effect, type Usage } from "../memory";
import { parseReport } from "../run-receipts";
import { ExperienceDraft, UsageList } from "./memory";
import { RepairCard } from "./repair-card";
import { TeamDeliveryCard } from "./team-delivery";
import { NativeDelivery } from "../team-delivery-source";
import { NativeExecutionResults } from "../execution-results";
import { instructAgent } from "../okr-delivery";
import { RecordLedger, RecordLedgerError } from "../record-ledger";
import { awaitTransactionVisible } from "../transaction-visibility";
import type { OkrSnapshot } from "../domain";

const ITEM: Record<ItemId, [string, string]> = {
  goal: ["是这个目标的 PR", "It is this goal's PR"],
  identity: ["提交、运行和重跑编号", "Commit, run and attempt"],
  failure: ["失败的作业和步骤", "Failing job and step"],
  evidence: ["日志依据", "Log evidence"],
  causes: ["可能原因", "Possible causes"],
};
const WHY: Record<Obstacle, [string, string]> = {
  not_active: ["目标不在进行中。", "The goal is not active."],
  not_owner: ["只有目标负责人能决定。", "Only the goal's owner can decide."],
  not_located: ["报告没有定位到失败点。", "The report does not locate a failure."],
  stale: ["报告已不是当前版本。", "The report is no longer current."],
  mismatch: ["有内容与原记录不符。", "Something differs from the original record."],
  unchecked: ["有内容还没有核对。", "Something has not been checked."],
  missing: ["缺少证据。", "Evidence is missing."],
  log_not_seen: ["先在 GitHub 上看过日志行。", "Look at the log lines on GitHub first."],
  decided: ["这份报告已有结论。", "This report has been decided."],
  old_reading: ["核对结果已过 5 分钟，请重新核对。", "The check is over 5 minutes old; check again."],
};
const STALE: Record<Outdated, [string, string]> = {
  new_commit: ["PR 有更新的提交", "The PR has a newer commit"],
  rerun: ["检查重跑过", "The check was re-run"],
  agreement_changed: ["约定已变更", "The agreement changed"],
  new_report: ["有更新的报告", "There is a newer report"],
  unreadable: ["现在读不到 GitHub，是否仍是当前版本未知", "GitHub cannot be read now; whether it is current is unknown"],
};
const UNREADABLE: Record<Exclude<CiReading, { state: "ok" }>["why"], [string, string]> = {
  no_access: ["读不到这次检查。App 目前只能独立核对公开仓库。", "This check cannot be read. The App can only check public repositories itself for now."],
  rate_limited: ["GitHub 暂时限制了读取次数，稍后再核对。", "GitHub is limiting reads for now; check again later."],
  unavailable: ["GitHub 没有回应，稍后再核对。", "GitHub did not answer; check again later."],
  wrong_record: ["GitHub 上的记录与报告所指不是同一次检查。", "The record on GitHub is not the check the report names."],
};
const REVIEW_ERRORS: Record<string, [string, string]> = {
  not_acceptable: ["状态刚刚变化，没有接受。请看下面的说明。", "The state just changed, so nothing was accepted. See below."],
  already_decided: ["这份报告已有结论。", "This report has been decided."],
  invalid_reason: ["至少选一项，并写下要补充什么。", "Choose at least one item and say what is missing."],
  state_changed: ["另一台设备刚做了决定，或授权有变化。请重新核对。", "Another device just decided, or authority changed. Check again."],
  too_large: ["内容太长，无法保存。", "This is too long to save."],
  no_key: ["本设备还没有这个组织的数据密钥。", "This device does not have this organization's data key yet."],
  history: ["读不到以前的决定，所以现在不能作新决定。", "Earlier decisions cannot be read, so no new one can be made now."],
};
const reviewError = (e: unknown) => (e instanceof DiagnosisReviewError || e instanceof RecordLedgerError ? e.code : errorCode(e));

function ItemState({ i, t }: { i: ReviewItem; t: Translate }) {
  const [tone, icon, zh, en] =
    i.finding === "mismatch"
      ? i.id === "causes"
        ? ["danger", "x", "声称已证实，没有依据", "Claimed proven, without support"]
        : ["danger", "x", "与原记录不符", "Differs from the record"]
      : i.finding === "missing"
        ? ["danger", "help", "缺失", "Missing"]
        : i.level === "verified"
          ? ["ok", "check", "已独立核对", "Independently checked"]
          : i.level === "person"
            ? ["ok", "eye", "你看过原日志", "You saw the original log"]
            : i.id === "causes"
              ? ["muted", "info", "推断，未证实", "Inferred, unproven"]
              : i.level === "observed"
                ? ["info", "server", "主机读自原系统，App 未核对", "Read by the Host; not checked by the App"]
                : ["warn", "message", "只是 Agent 声明", "Only the Agent's claim"];
  return (
    <span className={`st ${tone}`}>
      <Icon name={icon} />
      {t(zh, en)}
    </span>
  );
}
const runUrl = (r: Submission["report"]["identity"]) => `https://github.com/${r.repository}/actions/runs/${r.runId}${r.jobId ? `/job/${r.jobId}` : `/attempts/${r.attempt}`}`;

/** One report's facts. Also used for an earlier decision, which has its own. */
export function ReportFacts({ report, items }: { report: Submission["report"]; items: ReviewItem[] }) {
  const t = useT();
  const id = report.identity;
  const detail: Record<ItemId, React.ReactNode> = {
    goal: `${id.repository}#${id.pullRequest}`,
    identity: (
      <>
        {t("提交", "commit")} <span className="mono">{id.runHead.slice(0, 12)}</span> · {id.workflow} {t("运行", "run")} {id.runId} · {t(`第 ${id.attempt} 次`, `attempt ${id.attempt}`)}
      </>
    ),
    failure: report.failure ? `${report.failure.job}${report.failure.step ? ` › ${report.failure.step}` : ""}` : t("没有定位到", "not located"),
    evidence: report.evidence.length ? (
      <details>
        <summary>{t(`${report.evidence.length} 段日志`, `${report.evidence.length} log excerpts`)}</summary>
        {report.evidence.map((e) => (
          <div key={e.id}>
            <div className="muted">{t(`第 ${e.fromLine}–${e.toLine} 行`, `Lines ${e.fromLine}–${e.toLine}`)}</div>
            <pre className="mono small" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
              {e.lines.join("\n")}
            </pre>
          </div>
        ))}
      </details>
    ) : (
      t("没有日志依据", "no log evidence")
    ),
    causes: report.causes.length ? report.causes.map((c) => c.statement).join(" ") : t("没有提出", "none given"),
  };
  return (
    <div className="list">
      {items.map((i) => (
        <div className="item top" key={i.id}>
          <span className="grow" style={{ minWidth: 0 }}>
            <span className="strong">{t(...ITEM[i.id])}</span>
            <span className="small muted" style={{ display: "block", overflowWrap: "anywhere" }}>
              {detail[i.id]}
            </span>
          </span>
          <ItemState i={i} t={t} />
        </div>
      ))}
    </div>
  );
}

export function ReviewHistory({ reviews, unreadable, current, delivery, keep }: { reviews: Review[]; unreadable: number; current: (r: Review) => Outdated[]; delivery: (r: Review) => React.ReactNode; keep?: (r: Review) => React.ReactNode }) {
  const t = useT();
  const lang = useLang();
  if (!reviews.length && !unreadable) return null;
  return (
    <div className="mt-16">
      <div className="label">{t("以前的决定", "Earlier decisions")}</div>
      <div className="list">
        {reviews.map((r, n) => {
          const old = current(r);
          const b = r.decision.binding;
          return (
            <div className="item top" key={r.recordId}>
              <span className="grow" style={{ minWidth: 0 }}>
                <details>
                  <summary>
                    <span className="strong">{r.decision.decision === "accepted" ? t("已接受诊断", "Diagnosis accepted") : t("已退回补交", "Returned")}</span>{" "}
                    <span className="small muted">
                      {t(`第 ${r.revision} 次决定`, `decision ${r.revision}`)} · {b.runHead.slice(0, 12)} · {t(`第 ${b.attempt} 次运行`, `attempt ${b.attempt}`)} · {t("约定", "agreement")} v{b.agreementVersion} · {ago(r.atMs, t, lang)}
                    </span>
                  </summary>
                  <ReportFacts report={r.report} items={r.decision.items} />
                </details>
                {r.decision.returned.map((x) => (
                  <span className="small" style={{ display: "block", overflowWrap: "anywhere" }} key={x.item}>
                    {x.item === "other" ? t("其他", "Other") : t(...ITEM[x.item])}：{x.reason}
                  </span>
                ))}
                {r.decision.note && <span className="small muted" style={{ display: "block", overflowWrap: "anywhere" }}>{r.decision.note}</span>}
                <UsageList rows={r.decision.experience ?? []} />
                {n === 0 && r.decision.decision === "returned" && delivery(r)}
                {n === 0 && r.decision.decision === "accepted" && keep?.(r)}
              </span>
              <span className={`st ${old.length ? "muted" : "ok"}`}>
                <Icon name={old.length ? "clock" : "check"} />
                {old.length ? (old[0] === "unreadable" ? t("是否当前未知", "May be out of date") : t("仅历史", "History only")) : t("仍是当前版本", "Still current")}
              </span>
            </div>
          );
        })}
      </div>
      {unreadable > 0 && <div className="small muted">{t(`另有 ${unreadable} 条记录读不出来。`, `${unreadable} more records cannot be read.`)}</div>}
    </div>
  );
}

const transport = (c: string, a: Record<string, unknown>) => invoke(c, a);
export function DiagnosisReview({ row }: { row: OkrSnapshot }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const { local, label } = useAgentLabel();
  const objective = app.okrTexts.get(row.okr.id)?.objective ?? null;
  const pr = objective === null ? null : goalPullRequest(objective);
  const owner = app.snapshot?.agents.value?.find((a) => a.id === row.okr.managed_agent) ?? null;
  const here = owner?.runtime === "agent-manager-v1" ? knownHome(owner, local(owner)?.agent, localStorage) : null;
  const [found, setFound] = useState<Submission[] | null>(null);
  const [sent, setSent] = useState<{ ids: Map<string, boolean | null>; running: boolean | null }>({ ids: new Map(), running: null });
  const [history, setHistory] = useState<{ revision: string; reviews: Review[]; unreadable: number } | null>(null);
  const [reading, setReading] = useState<CiReading | null>(null);
  const [used, setUsed] = useState<Usage[]>([]);
  const [effects, setEffects] = useState<Record<string, Effect | null>>({});
  const [sawLog, setSawLog] = useState(false);
  const [mode, setMode] = useState<"view" | "return">("view");
  const [reasons, setReasons] = useState<Partial<Record<Returned["item"], string>>>({});
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [quote, setQuote] = useState<{ quote: SelfPayFeeQuote; decision: Decision } | null>(null);
  const ledger = useRef<RecordLedger | null>(null);
  const turn = useRef(0);
  const isOwner = app.profile?.humanId === row.okr.owner_human;
  const logicalId = reviewLogicalId(row.okr);

  const reports = useCallback(async (): Promise<Submission[]> => {
    if (!app.profile || !app.snapshot || !owner) return [];
    if (here) {
      const raw = (await invoke("fm_agent_receipts", { home: here.home, agent: here.name })) as {
        sessionRunning?: unknown;
        requests?: { id: string; kind: string; okrId: string; sentAtMs: number; notified: boolean | null }[];
        reports?: { request: string; body: string }[];
        experience?: { request: string; record: unknown }[];
      };
      const mine = new Map((raw.requests ?? []).filter((r) => r.okrId === row.okr.id).map((r) => [r.id, r]));
      setSent({ ids: new Map([...mine].map(([k, r]) => [k, r.notified])), running: typeof raw.sessionRunning === "boolean" ? raw.sessionRunning : null });
      // The newest delivery of this goal decides which methods went with it.
      const goalRequest = [...mine.values()].filter((r) => r.kind === "goal").sort((a, b) => b.sentAtMs - a.sentAtMs)[0];
      const receipts = parseReport(raw).receipts.filter((r) => mine.has(r.request));
      setUsed(usage((raw.experience ?? []).find((e) => e.request === goalRequest?.id)?.record, receipts));
      const all = await Promise.all((raw.reports ?? []).filter((r) => mine.has(r.request)).map((r) => submission({ source: "agent", ref: r.request, atMs: mine.get(r.request)!.sentAtMs, body: r.body })));
      return all.filter((s): s is Submission => !!s).sort((a, b) => b.atMs - a.atMs);
    }
    if (owner.runtime !== "bounded-process-v1" || !app.deviceProfile) return [];
    const s = await session(app, [1]);
    const results = new NativeExecutionResults(s.chain, s.signer, s.grantId, s.organizationId, transport);
    const runs = [...(row.executions.value ?? [])].filter((e) => e.run.state === 2 && e.run.result_record).sort((a, b) => Number(BigInt(b.run.updated_at_ms) - BigInt(a.run.updated_at_ms)));
    const out: Submission[] = [];
    for (const e of runs.slice(0, 5)) {
      const r = await results.read(e.run.id, owner.id);
      const body = (r.response as { result?: unknown } | null)?.result;
      const one = body ? await submission({ source: "host", ref: e.run.id, atMs: Number(e.run.updated_at_ms), body: JSON.stringify(body) }) : null;
      if (one) out.push(one);
    }
    return out;
  }, [app.profile, app.deviceProfile, app.snapshot, owner?.id, here?.home, here?.name, row]);

  const decisions = useCallback(async () => {
    const s = await session(app, [1]);
    const reader = new RecordLedger(s.chain, s.signer, s.grantId, s.organizationId, transport, new IndexedDbTransactionJournal());
    const h = await reader.history("evidence", logicalId);
    return { revision: h.revision, ...parseHistory(h, row.okr.id) };
  }, [app.profile, app.deviceProfile, app.snapshot, logicalId]);

  /** Everything again from its source: report, decisions and GitHub. */
  const check = useCallback(async () => {
    const mine = ++turn.current;
    setBusy(true);
    const [list, past] = await Promise.all([reports().catch(() => null), decisions().catch(() => null)]);
    const subject = list?.[0]?.report.identity ?? past?.reviews[0]?.report.identity;
    const read = subject ? await readCi(subject) : null;
    if (mine !== turn.current) return null;
    setFound(list);
    setHistory(past);
    setReading(read);
    setBusy(false);
    return { list, past, read };
  }, [reports, decisions]);
  const unlocked = !!app.deviceProfile;
  useEffect(() => {
    if (!pr || !unlocked || row.okr.state === 0) return;
    setSawLog(false);
    setQuote(null);
    setError(null);
    void check();
    return () => {
      turn.current++;
    };
  }, [row.okr.id, row.okr.version, pr?.repository, pr?.number, unlocked, here?.home]);

  if (!pr || row.okr.state === 0) return null;
  const latest = found?.[0] ?? null;
  const items = latest ? reviewItems(latest, reading, objective, sawLog) : [];
  const nowMs = Date.now();
  const judged = used.map((u) => ({ ...u, effect: effects[u.id] ?? null }));
  const blocked = latest && history ? obstacles({ okr: row.okr, owner: isOwner, s: latest, items, reading, latestHash: latest.hash, reviews: history.reviews, nowMs }) : [];
  const currentOf = (r: Review): Outdated[] =>
    // The reading is of the newest report's check; another run is older.
    latest && r.decision.binding.runId !== latest.report.identity.runId
      ? ["new_report"]
      : outdated(r.decision.binding, { okr: row.okr, reading, latestHash: latest?.hash ?? null });

  /** Whether an accepted diagnosis still stands, from the chain and GitHub. */
  async function recheck(r: Review) {
    const fresh = await check();
    const s = await session(app, [1]);
    const okr = await s.chain.sdk.okr.getOkr(row.okr.id);
    const newest = fresh?.list?.[0];
    const moved = !!newest && newest.report.identity.runId !== r.decision.binding.runId;
    return { okr, owner: okr.owner_human === app.profile!.humanId, outdated: moved ? (["new_report"] as Outdated[]) : outdated(r.decision.binding, { okr, reading: fresh?.read ?? null, latestHash: newest?.hash ?? null }) };
  }
  async function prepare(kind: "accepted" | "returned") {
    setError(null);
    const seen = latest?.hash;
    // What was on the screen may be old by now; decide on what is there.
    const fresh = await check();
    if (!fresh) return;
    setBusy(true);
    try {
      const s = fresh.list?.[0];
      if (!fresh.past) return setError("history");
      if (!s || s.hash !== seen) throw new DiagnosisReviewError("not_acceptable");
      const sign = await session(app, [1, 3]);
      const okr = await sign.chain.sdk.okr.getOkr(row.okr.id);
      const decision = decide({
        okr,
        owner: okr.owner_human === app.profile!.humanId,
        s,
        items: reviewItems(s, fresh.read, objective, sawLog),
        reading: fresh.read,
        latestHash: s.hash,
        reviews: fresh.past.reviews,
        nowMs: Date.now(),
        decision: kind,
        returned: Object.entries(reasons).flatMap(([item, reason]) => (reason?.trim() ? [{ item: item as Returned["item"], reason }] : [])),
        note: kind === "accepted" ? note : "",
        humanId: app.profile!.humanId,
        experience: judged,
      });
      const book = new RecordLedger(sign.chain, sign.signer, sign.grantId, sign.organizationId, transport, new IndexedDbTransactionJournal());
      ledger.current = book;
      // GitHub answers few anonymous reads per hour; one is good for 15 s.
      let held = fresh.read;
      const q = await book.prepare({
        requestId: await decisionRequestId(decision, fresh.past.revision),
        kind: "evidence",
        logicalId,
        expectedRevision: fresh.past.revision,
        value: decision,
        guard: async () => {
          const now = await sign.chain.sdk.okr.getOkr(row.okr.id);
          if (now.version !== okr.version || now.agreement_version !== decision.binding.agreementVersion) throw new RecordLedgerError("state_changed");
          // A return stays right when the PR moved on; an acceptance does not.
          if (kind === "returned") return;
          if (!held || Date.now() - held.readAtMs > 15_000) held = await readCi(s.report.identity);
          const newest = (await reports().catch(() => null))?.[0]?.hash ?? null;
          if (!newest || outdated(decision.binding, { okr: now, reading: held, latestHash: newest }).length) throw new DiagnosisReviewError("not_acceptable");
        },
      });
      if ("status" in q) await settled(q, book);
      else setQuote({ quote: q, decision });
    } catch (e) {
      setError(reviewError(e));
    } finally {
      setBusy(false);
    }
  }
  async function settled(outcome: SelfPayTransactionOutcome, book: RecordLedger) {
    setQuote(null);
    if (outcome.status !== "confirmed") return setError(outcome.status === "failed" ? "simulation_failed" : "read_unavailable");
    await awaitTransactionVisible(book.chain, outcome).catch(() => false);
    void app.work?.refresh();
    const next = await check();
    setBusy(true);
    setMode("view");
    setReasons({});
    setNote("");
    const last = next?.past?.reviews[0];
    if (last?.decision.decision === "returned") await tell(last);
  }
  async function tell(r: Review) {
    if (!here) return;
    setBusy(true);
    await instructAgent({
      okrId: row.okr.id,
      agreementVersion: r.decision.binding.agreementVersion,
      home: here.home,
      agent: here.name,
      text: returnMessage(r),
      requestId: await returnRequestId(r.recordId),
      reportOn: pr!,
    }).catch(() => false);
    await reports().then((l) => setFound(l)).catch(() => {});
    setBusy(false);
  }
  async function sign() {
    if (!quote || !ledger.current) return;
    setBusy(true);
    setError(null);
    try {
      await settled(await ledger.current.submit(quote.quote), ledger.current);
    } catch (e) {
      setQuote(null);
      setError(reviewError(e));
    }
    setBusy(false);
  }
  const words = (code: string) => (REVIEW_ERRORS[code] ? t(...REVIEW_ERRORS[code]) : errorText(code, t));
  return (
    <section className="card mt-16" aria-label={t("诊断报告", "Diagnosis report")}>
      <div className="card-h">
        <h2>{t("诊断报告", "Diagnosis report")}</h2>
        {unlocked && <Btn kind="ghost" size="sm" disabled={busy} label={busy ? t("正在核对…", "Checking…") : t("重新核对", "Check again")} onClick={() => void check()} />}
      </div>
      {!unlocked ? (
        <p className="small muted">{t("解锁设备后查看报告和以前的决定。", "Unlock the device to see the report and earlier decisions.")}</p>
      ) : !latest ? (
        <p className="small muted">
          {busy && !found
            ? t("正在读取…", "Reading…")
            : found === null || (!here && owner?.runtime === "agent-manager-v1")
              ? t("这里读不到负责的 Agent 交来的报告。请在它所在的电脑查看。", "The owning Agent's report cannot be read here. Look on its own computer.")
              : t("还没有收到报告。", "No report yet.")}
        </p>
      ) : (
        <>
          <ReportFacts report={latest.report} items={items} />
          <p className="small muted mt-8">
            {reading?.state === "ok"
              ? t(`App 于${ago(reading.readAtMs, t, lang, nowMs)}从 GitHub 读取核对。`, `The App read GitHub ${ago(reading.readAtMs, t, lang, nowMs)} to check this.`)
              : reading
                ? t(...UNREADABLE[reading.why])
                : ""}{" "}
            <a href={runUrl(latest.report.identity)} target="_blank" rel="noreferrer">
              {t("在 GitHub 打开这次检查", "Open this check on GitHub")}
            </a>
          </p>
          {outdated({ runHead: latest.report.identity.runHead, attempt: latest.report.identity.attempt, agreementVersion: row.okr.agreement_version, specRecord: row.okr.spec_record, reportHash: latest.hash }, { okr: row.okr, reading, latestHash: latest.hash })
            .filter((x) => x !== "unreadable")
            .map((x) => (
              <div className="note warn" key={x}>
                <Icon name="alert" />
                <div>{t(...STALE[x])}{t("，这份报告只能当历史看。", ", so this report is history only.")}</div>
              </div>
            ))}
          {error && (
            <div className="note warn" role="alert">
              <Icon name="alert" />
              <div>{words(error)}</div>
            </div>
          )}
          <UsageList rows={judged} onEffect={isOwner && !blocked.includes("decided") ? (id, e) => setEffects({ ...effects, [id]: e }) : undefined} />
          {isOwner && history && row.okr.state === 1 && !blocked.includes("decided") && (
            <Decide
              {...{ t, items, blocked, busy, mode, setMode, reasons, setReasons, note, setNote, sawLog, setSawLog }}
              hasLog={latest.report.evidence.length > 0}
              quote={quote?.quote ?? null}
              kind={quote?.decision.decision ?? null}
              onPrepare={(k) => void prepare(k)}
              onSign={() => void sign()}
              onCancel={() => setQuote(null)}
            />
          )}
          {!history && !busy && <p className="small muted">{words("history")}</p>}
        </>
      )}
      {history && (
        <ReviewHistory
          reviews={history.reviews}
          unreadable={history.unreadable}
          current={currentOf}
          keep={(r) =>
            isOwner && (
              <>
                <ExperienceDraft row={row} review={r} />
                <RepairCard review={r} okr={row.okr} owner={isOwner} outdated={currentOf(r)} recheck={() => recheck(r)} />
                <TeamDeliveryCard
                  review={r}
                  okr={row.okr}
                  agents={app.snapshot?.agents.value ?? []}
                  label={label}
                  outdated={currentOf(r)}
                  recheck={() => recheck(r)}
                  api={async (sign) => new NativeDelivery(await session(app, sign ? [1, 2, 3] : [1]), row.okr, r, transport, new IndexedDbTransactionJournal())}
                />
              </>
            )
          }
          delivery={(r) => <ReturnDelivery r={r} sent={sent.ids} running={sent.running} here={!!here} busy={busy} active={row.okr.state === 1} onTell={() => void tell(r)} />}
        />
      )}
    </section>
  );
}

/** Whether the Agent that wrote the report was told, and what else can be done. */
function ReturnDelivery({ r, sent, running, here, busy, active, onTell }: { r: Review; sent: Map<string, boolean | null>; running: boolean | null; here: boolean; busy: boolean; active: boolean; onTell: () => void }) {
  const t = useT();
  const [id, setId] = useState<string | null>(null);
  useEffect(() => {
    void returnRequestId(r.recordId).then(setId);
  }, [r.recordId]);
  if (!id || !active) return null;
  const state = sent.get(id);
  if (state === true) return <span className="small muted">{t("已通知原 Agent，等它补交新报告。", "The Agent was told; waiting for its new report.")}</span>;
  return (
    <span className="small" style={{ display: "block" }}>
      {!here
        ? t("原 Agent 不在这台电脑上，还没有通知它。", "The Agent is not on this computer and has not been told.")
        : state !== undefined
          ? t("已写入它的 Home，没有确认通知到。看它的回执，或换 Agent。", "Written to its Home, but not confirmed as received. See its receipts, or change the Agent.")
          : running === false
            ? t("原 Agent 的会话已结束，还没有通知它。", "The Agent's session has ended; it has not been told.")
            : t("还没有通知原 Agent。", "The Agent has not been told yet.")}{" "}
      {here && state === undefined && running !== false && <Btn size="sm" kind="ghost" icon="send" disabled={busy} label={t("通知原 Agent", "Tell the Agent")} onClick={onTell} />}
      {(!here || running === false || state !== undefined) && t("要换 Agent，先暂停目标，再分配给另一个；交接记录会带上没完成的补充项。", "To change the Agent, pause the goal and assign another; the handoff record carries what is still open.")}
    </span>
  );
}

type DecideProps = {
  t: Translate;
  items: ReviewItem[];
  blocked: Obstacle[];
  busy: boolean;
  mode: "view" | "return";
  setMode: (m: "view" | "return") => void;
  reasons: Partial<Record<Returned["item"], string>>;
  setReasons: (r: Partial<Record<Returned["item"], string>>) => void;
  note: string;
  setNote: (s: string) => void;
  sawLog: boolean;
  setSawLog: (b: boolean) => void;
  hasLog: boolean;
  quote: SelfPayFeeQuote | null;
  kind: Decision["decision"] | null;
  onPrepare: (k: Decision["decision"]) => void;
  onSign: () => void;
  onCancel: () => void;
};
/** The decision itself. It always says what accepting does not do. */
export function Decide(p: DecideProps) {
  const { t, blocked, busy, quote } = p;
  const chosen = Object.keys(p.reasons) as Returned["item"][];
  const effect = (
    <p className="small muted">
      {t(
        "接受只表示认可这份诊断，仅对这个提交、这次运行和当前约定有效。不会开始修复，不授权合并，也不会把关键结果记为完成。",
        "Accepting only approves this diagnosis, for this commit, run attempt and agreement. It starts no repair, authorizes no merge and completes no key result.",
      )}
    </p>
  );
  if (quote)
    return (
      <div className="mt-16">
        {p.kind === "accepted" && effect}
        <div className="row wrap">
          <Btn
            kind="primary"
            disabled={busy}
            label={
              busy
                ? t("正在签名…", "Signing…")
                : p.kind === "accepted"
                  ? t(`签名接受 · 预计 ${sui(quote.estimatedGas)}`, `Sign acceptance · est. ${sui(quote.estimatedGas)}`)
                  : t(`签名退回 · 预计 ${sui(quote.estimatedGas)}`, `Sign return · est. ${sui(quote.estimatedGas)}`)
            }
            onClick={p.onSign}
          />
          <Btn kind="ghost" disabled={busy} label={t("取消", "Cancel")} onClick={p.onCancel} />
        </div>
      </div>
    );
  if (p.mode === "return")
    return (
      <div className="col mt-16">
        <div className="label">{t("哪些项需要补充", "What needs more")}</div>
        {[...ITEMS, "other" as const].map((id) => (
          <div key={id}>
            <label className="check">
              <input
                type="checkbox"
                checked={id in p.reasons}
                onChange={(e) => {
                  const next = { ...p.reasons };
                  if (e.target.checked) next[id] = "";
                  else delete next[id];
                  p.setReasons(next);
                }}
              />
              {id === "other" ? t("其他", "Other") : t(...ITEM[id])}
            </label>
            {id in p.reasons && (
              <input
                className="input"
                maxLength={1000}
                aria-label={t("原因和要补充的内容", "Reason and what to add")}
                placeholder={t("原因和要补充的内容", "Reason and what to add")}
                value={p.reasons[id]}
                onChange={(e) => p.setReasons({ ...p.reasons, [id]: e.target.value })}
              />
            )}
          </div>
        ))}
        <div className="row wrap">
          <Btn
            kind="primary"
            disabled={busy || !chosen.length || chosen.some((c) => !p.reasons[c]?.trim())}
            why={t("选出要补充的项并写明原因", "Choose the items and give a reason for each")}
            label={t("下一步：查看费用", "Next: see the fee")}
            onClick={() => p.onPrepare("returned")}
          />
          <Btn kind="ghost" disabled={busy} label={t("取消", "Cancel")} onClick={() => p.setMode("view")} />
        </div>
      </div>
    );
  return (
    <div className="col mt-16">
      {p.hasLog && (
        <label className="check">
          <input type="checkbox" checked={p.sawLog} onChange={(e) => p.setSawLog(e.target.checked)} />
          {t("我在 GitHub 上看过所引用的日志行，内容一致", "I saw the cited log lines on GitHub and they match")}
        </label>
      )}
      {effect}
      {blocked.length > 0 && <div className="small">{blocked.map((b) => t(...WHY[b])).join(" ")}</div>}
      <div className="row wrap">
        <Btn kind="primary" disabled={busy || blocked.length > 0} why={blocked[0] && t(...WHY[blocked[0]])} label={t("接受这份诊断", "Accept this diagnosis")} onClick={() => p.onPrepare("accepted")} />
        <Btn kind="ghost" disabled={busy} label={t("退回补交", "Return for more")} onClick={() => p.setMode("return")} />
      </div>
    </div>
  );
}
