// Confirmed methods (#172, #50): suggested from accepted work, checked and
// signed by a person, sent along with later work of the same project, and
// switched off, edited or restored as new versions.
import { RoleCheckDraft } from "./role-check-draft";
import { useCallback, useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { IndexedDbTransactionJournal, type SelfPayFeeQuote, type SelfPayTransactionOutcome } from "@fractalmind-labs/fractalmind-sdk";
import { useApp } from "./store";
import { ago, Btn, Icon, sui, useLang, useT, type Translate } from "./ui";
import { errorCode, errorText, session, useAgentLabel } from "./okr-flow";
import { projectKey, projectOverview, goalProject } from "./projects";
import { projectName } from "./pages/Projects";
import { RecordLedger, RecordLedgerError } from "../record-ledger";
import { reportHash } from "../ci-report";
import { awaitTransactionVisible } from "../transaction-visibility";
import type { NoteBody } from "../notes";
import type { TaskBody } from "../tasks";
import type { Review } from "../diagnosis-review";
import type { OkrSnapshot } from "../domain";
import {
  candidates,
  changeMemory,
  complete,
  experience,
  leaks,
  matchMemory,
  memoryLogicalId,
  MEMORY_PREFIX,
  newMemory,
  overridable,
  parseMemory,
  parseMemoryHistory,
  shareMemory,
  TEXT_FIELDS,
  TEXT_LIMIT,
  type Effect,
  type Experience,
  type Leak,
  type Match,
  type Memory,
  type MemoryBody,
  type MemoryChange,
  type MemoryText,
  type Skip,
  type Usage,
} from "../memory";

const transport = (c: string, a: Record<string, unknown>) => invoke(c, a);
const FIELD: Record<keyof MemoryText, [string, string]> = {
  title: ["名称", "Name"],
  when: ["什么时候用", "When to use it"],
  action: ["怎么做", "What to do"],
  except: ["什么时候不用（可留空）", "When not to (optional)"],
  recheck: ["怎样确认有效", "How to tell it worked"],
};
const LEAK: Record<Leak, [string, string]> = {
  secret: ["像是凭据的内容", "what looks like a credential"],
  commit: ["提交号或摘要", "a commit or digest"],
  link: ["链接", "a link"],
  number: ["PR、运行或其他长编号", "a PR, run or other long number"],
  person: ["邮箱地址", "an email address"],
  path: ["个人目录路径", "a personal directory path"],
};
const SKIP: Record<Skip, [string, string]> = {
  disabled: ["已停用", "switched off"],
  archived: ["已归档", "archived"],
  other_project: ["不属于这个项目", "not for this project"],
  other_kind: ["任务类型不同", "another kind of task"],
  other_repository: ["来自另一个仓库，需你确认", "from another repository; your call"],
  review_due: ["超过 90 天没有复核，需你确认", "not reviewed for 90 days; your call"],
};
const USED: Record<NonNullable<Usage["agent"]>, [string, string]> = {
  applied: ["Agent 说用了", "Agent says it used it"],
  skipped: ["Agent 说没有用", "Agent says it skipped it"],
  misfit: ["Agent 说不适用", "Agent says it did not fit"],
};
const EFFECT: Record<Effect, [string, string]> = {
  helped: ["有帮助", "Helped"],
  no_effect: ["没有影响", "No effect"],
  misled: ["带偏了", "Misled"],
};
const MEMORY_ERRORS: Record<string, [string, string]> = {
  state_changed: ["这条经验刚被改过，请重新读取。", "This method was just changed; read it again."],
  no_key: ["本设备还没有这个组织的数据密钥。", "This device does not have this organization's data key yet."],
};
export const memoryError = (e: unknown, t: Translate) => {
  const code = e instanceof RecordLedgerError ? e.code : errorCode(e);
  return MEMORY_ERRORS[code] ? t(...MEMORY_ERRORS[code]) : errorText(code, t);
};

export async function openLedger(app: ReturnType<typeof useApp>, actions: number[]) {
  const s = await session(app, actions);
  return new RecordLedger(s.chain, s.signer, s.grantId, s.organizationId, transport, new IndexedDbTransactionJournal());
}
type Loaded = { rows: Memory[]; unreadable: number };
async function loadMemories(app: ReturnType<typeof useApp>): Promise<Loaded> {
  const book = await openLedger(app, [1]);
  const { rows, unreadable } = await book.heads("evidence", MEMORY_PREFIX);
  const parsed = rows.map((r) => parseMemory(r.entry, book.organizationId, r.logicalId));
  return { rows: parsed.filter((m): m is Memory => !!m), unreadable: unreadable + parsed.filter((m) => !m).length };
}
/** undefined: reading; null: could not be read. */
export function useMemories(enabled = true) {
  const app = useApp();
  const [state, setState] = useState<Loaded | null | undefined>(undefined);
  const turn = useRef(0);
  const org = app.snapshot?.organization.objectId;
  const read = useCallback(async () => {
    const mine = ++turn.current;
    const next = await loadMemories(app).catch(() => null);
    if (mine === turn.current) setState(next);
  }, [app.profile, app.deviceProfile, app.snapshot]);
  // Another organization, or a locked device, shows nothing of the last one.
  useEffect(() => {
    setState(undefined);
    if (enabled && app.deviceProfile && org) void read();
    return () => {
      turn.current++;
    };
  }, [org, app.deviceProfile, enabled]);
  return { state, read };
}

/** Saves one revision: quote, then the signature on the button. */
export function SaveMemory({ body, base, label, onSaved, onCancel, logicalId = memoryLogicalId }: { body: () => MemoryBody | NoteBody | TaskBody; logicalId?: (id: string) => string; base: string; label: [string, string]; onSaved: () => void; onCancel?: () => void }) {
  const app = useApp();
  const t = useT();
  const [quote, setQuote] = useState<SelfPayFeeQuote | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const book = useRef<RecordLedger | null>(null);
  const settled = async (o: SelfPayTransactionOutcome) => {
    setQuote(null);
    if (o.status !== "confirmed") return setError(errorText(o.status === "failed" ? "simulation_failed" : "read_unavailable", t));
    await awaitTransactionVisible(book.current!.chain, o).catch(() => false);
    onSaved();
  };
  const run = async (work: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    try {
      await work();
    } catch (e) {
      setQuote(null);
      setError(memoryError(e, t));
    }
    setBusy(false);
  };
  return (
    <div>
      {error && (
        <div className="note warn" role="alert">
          <Icon name="alert" />
          <div>{error}</div>
        </div>
      )}
      <div className="row wrap">
        {quote ? (
          <Btn kind="primary" disabled={busy} label={busy ? t("正在签名…", "Signing…") : t(`签名保存 · 预计 ${sui(quote.estimatedGas)}`, `Sign and save · est. ${sui(quote.estimatedGas)}`)} onClick={() => void run(async () => settled(await book.current!.submit(quote)))} />
        ) : (
          <Btn
            kind="primary"
            disabled={busy}
            label={busy ? t("计算费用…", "Estimating…") : t(...label)}
            onClick={() =>
              void run(async () => {
                const value = body();
                book.current = await openLedger(app, [1, 3]);
                // The time limit moves with the clock; it is not another edit.
                const same = { ...value, reviewByMs: undefined };
                const q = await book.current.prepare({
                  requestId: `${logicalId === memoryLogicalId ? "memory" : "note"}:${value.id}:${base}:${(await reportHash(JSON.stringify(same))).slice(0, 32)}`,
                  kind: "evidence",
                  logicalId: logicalId(value.id),
                  expectedRevision: base,
                  value,
                  guard: async () => {},
                });
                if ("status" in q) await settled(q);
                else setQuote(q);
              })
            }
          />
        )}
        {onCancel && <Btn kind="ghost" disabled={busy} label={t("取消", "Cancel")} onClick={onCancel} />}
      </div>
    </div>
  );
}

/** The text as it will be kept, and what still has to go. */
export function MemoryEditor({ value, onChange }: { value: MemoryText; onChange: (v: MemoryText) => void }) {
  const t = useT();
  const found = leaks(value);
  return (
    <div className="col">
      {TEXT_FIELDS.map((k) => {
        const mine = [...new Set(found.filter((f) => f.field === k).map((f) => f.leak))];
        return (
          <div className="field full" key={k}>
            <label htmlFor={`m-${k}`}>{t(...FIELD[k])}</label>
            {k === "title" ? (
              <input id={`m-${k}`} className="input" maxLength={120} value={value[k]} onChange={(e) => onChange({ ...value, [k]: e.target.value })} />
            ) : (
              <textarea id={`m-${k}`} className="textarea" rows={2} maxLength={TEXT_LIMIT} value={value[k]} onChange={(e) => onChange({ ...value, [k]: e.target.value })} />
            )}
            {mine.length > 0 && (
              <div className="small" role="alert">
                {t("请先去掉：", "Remove first: ")}
                {mine.map((l) => t(...LEAK[l])).join(t("、", ", "))}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
const ready = (v: MemoryText) => complete(v) && !leaks(v).length;

/** After a diagnosis was accepted: what is worth keeping, one at a time. */
export function ExperienceDraft({ row, review }: { row: OkrSnapshot; review: Review }) {
  const app = useApp();
  const t = useT();
  const project = app.snapshot && goalProject(row, app.snapshot);
  const [open, setOpen] = useState(false);
  const [id, setId] = useState(() => crypto.randomUUID() as string);
  const [list, setList] = useState<MemoryText[]>(() => candidates(review, t));
  const [chosen, setChosen] = useState<number | null>(null);
  const [step, setStep] = useState<"edit" | "check">("edit");
  const [saved, setSaved] = useState(0);
  if (!project || !list.length) return saved ? <p className="small muted">{t(`已保存 ${saved} 条经验。`, `${saved} method(s) saved.`)}</p> : null;
  const value = chosen === null ? null : list[chosen];
  const drop = (n: number) => {
    setList(list.filter((_, i) => i !== n));
    setChosen(null);
    setStep("edit");
  };
  if (!open)
    return (
      <p className="small">
        {saved > 0 && t(`已保存 ${saved} 条经验。`, `${saved} method(s) saved.`)} <Btn size="sm" kind="ghost" icon="book" label={t(`看看能留下什么经验（${list.length}）`, `See what is worth keeping (${list.length})`)} onClick={() => setOpen(true)} />
      </p>
    );
  return (
    <div className="col mt-8">
      <div className="small muted">{t("下面是建议，没有保存就不会影响以后的工作。", "These are suggestions. Until saved they affect no later work.")}</div>
      {value === null ? (
        <div className="list">
          {list.map((c, n) => (
            <div className="item top" key={c.title}>
              <span className="grow">
                <span className="strong">{c.title}</span>
                <span className="small muted" style={{ display: "block" }}>
                  {c.action}
                </span>
              </span>
              <Btn size="sm" label={t("改写并保存", "Edit and save")} onClick={() => setChosen(n)} />
              <Btn size="sm" kind="ghost" label={t("不要", "Drop")} onClick={() => drop(n)} />
            </div>
          ))}
        </div>
      ) : step === "edit" ? (
        <>
          <MemoryEditor value={value} onChange={(v) => setList(list.map((c, i) => (i === chosen ? v : c)))} />
          <div className="row wrap">
            <Btn kind="primary" disabled={!ready(value)} why={t("填完必填项，并去掉标出的内容", "Fill in the required fields and remove what is marked")} label={t("下一步：预览", "Next: preview")} onClick={() => setStep("check")} />
            <Btn kind="ghost" label={t("返回", "Back")} onClick={() => setChosen(null)} />
          </div>
        </>
      ) : (
        <>
          <dl className="kv">
            {TEXT_FIELDS.filter((k) => value[k].trim()).map((k) => (
              <div key={k} style={{ display: "contents" }}>
                <dt>{t(...FIELD[k])}</dt>
                <dd>{value[k]}</dd>
              </div>
            ))}
            <dt>{t("只在", "Only for")}</dt>
            <dd>{t("本项目的同一仓库", "this project, same repository")}</dd>
            <dt>{t("来源", "Source")}</dt>
            <dd>{t(`这个目标第 ${review.revision} 次决定`, `this goal, decision ${review.revision}`)}</dd>
          </dl>
          <p className="small muted">{t("保存的就是上面这些，加密写入链上。原始日志、会话、凭据、签名和授权都不会带上。", "Exactly this is saved, encrypted on the chain. No raw logs, conversations, credentials, signatures or permissions go with it.")}</p>
          <SaveMemory
            base="0"
            label={["下一步：查看费用", "Next: see the fee"]}
            body={() => newMemory({ id, text: value, review, project: projectKey(project), nowMs: Date.now() })}
            onSaved={() => {
              setSaved(saved + 1);
              setId(crypto.randomUUID());
              drop(chosen!);
            }}
            onCancel={() => setStep("edit")}
          />
        </>
      )}
    </div>
  );
}

// ---- Sending it along ----

/** The methods for a goal about to go to an Agent. Those that fit are on;
 * a person can leave any out, and add one that only needs their word. */
export function useExperience(project: string | null, objective: string | null) {
  const app = useApp();
  const wanted = !!project && !!objective && /https:\/\/github\.com\//.test(objective);
  const { state } = useMemories(wanted);
  const [changed, setChanged] = useState<Record<string, boolean>>({});
  const matches: Match[] = wanted && state ? state.rows.map((memory) => matchMemory(memory, { project: project!, objective: objective!, nowMs: Date.now() })) : [];
  const on = (m: Match) => changed[m.memory.body.id] ?? m.fits;
  return {
    wanted,
    state,
    // Other projects' methods are not this task's business.
    matches: matches.filter((m) => m.fits || !["other_project", "other_kind", "archived"].includes(m.why)),
    on,
    toggle: (m: Match, v: boolean) => setChanged({ ...changed, [m.memory.body.id]: v }),
    /** Read again now: what was switched off or edited meanwhile is not sent
     * as it was. What cannot be read is not sent at all. */
    take: async (okrId: string): Promise<Experience | null> => {
      const ids = new Set(matches.filter((m) => on(m) && (m.fits || overridable(m.why as Skip))).map((m) => m.memory.body.id));
      if (!ids.size) return null;
      const fresh = await loadMemories(app).catch(() => null);
      const task = { project: project!, objective: objective!, nowMs: Date.now() };
      return experience(okrId, (fresh?.rows ?? []).filter((m) => ids.has(m.body.id)).map((m) => matchMemory(m, task)), task);
    },
  };
}
export function ExperiencePick({ use, disabled }: { use: ReturnType<typeof useExperience>; disabled?: boolean }) {
  const t = useT();
  if (!use.wanted) return null;
  if (use.state === null) return <p className="small muted">{t("读不到已保存的经验，这次不会附带。", "Saved methods cannot be read; none will be sent this time.")}</p>;
  if (!use.matches.length) return null;
  return (
    <div>
      <div className="label">{t("附带的经验", "Methods sent along")}</div>
      <div className="list">
        {use.matches.map((m) => (
          <div className="item top" key={m.memory.body.id}>
            <label className="check grow">
              <input type="checkbox" disabled={disabled || (!m.fits && !overridable(m.why))} checked={use.on(m) && (m.fits || overridable(m.why))} onChange={(e) => use.toggle(m, e.target.checked)} />
              <span>
                {m.memory.body.title} <span className="small muted">v{m.memory.revision}</span>
                <span className="small muted" style={{ display: "block" }}>
                  {m.fits ? (m.why === "same_repository" ? t("同一项目、同一仓库的失败检查", "Same project and repository, a failed check") : t("同类任务：失败检查", "Same kind of task: a failed check")) : t(...SKIP[m.why])}
                </span>
              </span>
            </label>
          </div>
        ))}
      </div>
      <p className="tiny muted">{t("只是做法建议。旧结论、验收和权限都不会带过去。", "Advice only. No earlier conclusion, acceptance or permission goes along.")}</p>
    </div>
  );
}
/** What went with this work, and what came of it. */
export function UsageList({ rows, onEffect }: { rows: Usage[]; onEffect?: (id: string, effect: Effect | null) => void }) {
  const t = useT();
  if (!rows.length) return null;
  return (
    <div className="mt-8">
      <div className="label">{t("这次附带的经验", "Methods sent with this work")}</div>
      <div className="list">
        {rows.map((u) => (
          <div className="item top" key={u.id}>
            <span className="grow">
              {u.title} <span className="small muted">v{u.revision}</span>
              <span className="small muted" style={{ display: "block" }}>
                {u.agent ? t(...USED[u.agent]) : t("Agent 没有说明是否用了", "The Agent did not say")}
                {u.note && ` · ${u.note}`}
              </span>
            </span>
            {onEffect ? (
              <select className="select" aria-label={t("你的判断", "Your judgement")} value={u.effect ?? ""} onChange={(e) => onEffect(u.id, (e.target.value || null) as Effect | null)}>
                <option value="">{t("不评价", "No judgement")}</option>
                {(Object.keys(EFFECT) as Effect[]).map((k) => (
                  <option key={k} value={k}>
                    {t(...EFFECT[k])}
                  </option>
                ))}
              </select>
            ) : (
              u.effect && <span className={`chip ${u.effect === "misled" ? "danger" : "outline"}`}>{t(...EFFECT[u.effect])}</span>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

// ---- Managing it ----

const STATE: Record<Memory["body"]["state"], [string, string, string]> = { active: ["ok", "在用", "In use"], disabled: ["muted", "已停用", "Off"], archived: ["outline", "已归档", "Archived"] };
const CHANGE: Record<MemoryChange["kind"], [string, string]> = {
  created: ["保存", "Saved"],
  revised: ["修改", "Edited"],
  disabled: ["停用", "Switched off"],
  enabled: ["重新启用", "Switched on"],
  archived: ["归档", "Archived"],
  restored: ["恢复旧版", "Earlier version restored"],
};
export function MemoryItem({ memory, onChanged }: { memory: Memory; onChanged: () => void }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const { sessions } = useAgentLabel();
  const [toRole, setToRole] = useState(false);
  const [mode, setMode] = useState<null | "revised" | "disabled" | "enabled" | "archived" | "restored" | "share">(null);
  const [text, setText] = useState<MemoryText>(memory.body);
  const [reason, setReason] = useState("");
  const [past, setPast] = useState<Memory[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [to, setTo] = useState<string>("");
  const [targets, setTargets] = useState<string[]>([]);
  const [fields, setFields] = useState<(keyof MemoryText)[]>([]);
  const [copyId] = useState(() => crypto.randomUUID() as string);
  const m = memory.body;
  const projects = app.snapshot ? projectOverview(app.snapshot, app.now, app.reachable).projects : [];
  const nameOf = (key: string) => {
    const p = projects.find((x) => x.key === key);
    return p ? projectName(p, sessions, t) : t("未知项目", "unknown project");
  };
  const [tone, zh, en] = STATE[m.state];
  const canEdit = !!app.permission?.approve;
  const history = async () => {
    try {
      const book = await openLedger(app, [1]);
      setPast(parseMemoryHistory(await book.history("evidence", memoryLogicalId(m.id)), book.organizationId, memoryLogicalId(m.id)));
      setFailed(false);
    } catch {
      setFailed(true);
    }
  };
  const start = (k: typeof mode) => {
    setMode(k);
    setReason("");
    setText(m);
    if (k === "restored" && !past) void history();
  };
  const earlier = (past ?? []).filter((v) => v.body.state === "active" && v.revision !== memory.revision);
  const source = m.sources[0];
  const needsReason = mode !== null && mode !== "share";
  const ok =
    mode === "share"
      ? targets.length > 0 && (["title", "when", "action", "recheck"] as const).every((k) => fields.includes(k))
      : !!reason.trim() && (mode !== "revised" || ready(text)) && (mode !== "restored" || !!to);
  return (
    <div className="item top">
      <div className="grow" style={{ minWidth: 0 }}>
        <div className="strong">{m.title}</div>
        <div className="small">{m.action}</div>
        <details
          onToggle={(e) => {
            if ((e.target as HTMLDetailsElement).open && !past) void history();
          }}
        >
          <summary className="small muted">
            v{memory.revision} · {t("项目", "Projects")} {m.projects.map(nameOf).join(t("、", ", "))} · {ago(memory.atMs, t, lang)}
          </summary>
          <dl className="kv">
            {(["when", "except", "recheck"] as const).filter((k) => m[k]).map((k) => (
              <div key={k} style={{ display: "contents" }}>
                <dt>{t(...FIELD[k])}</dt>
                <dd>{m[k]}</dd>
              </div>
            ))}
            <dt>{t("来源", "Source")}</dt>
            <dd>{source.kind === "diagnosis" ? <a href={`#/okrs/${source.okrId}`}>{t(`已接受的诊断，第 ${source.revision} 次决定，约定 v${source.agreementVersion}`, `An accepted diagnosis, decision ${source.revision}, agreement v${source.agreementVersion}`)}</a> : t(`从另一条经验 v${source.revision} 复制`, `Copied from another method, v${source.revision}`)}</dd>
          </dl>
          {failed && <div className="small muted">{t("读不到旧版本。", "Earlier versions cannot be read.")}</div>}
          {past?.map((v) => (
            <div className="small muted" key={v.revision}>
              v{v.revision} · {t(...CHANGE[v.body.change.kind])}
              {v.body.change.kind === "restored" && ` v${v.body.change.fromRevision}`} · {ago(v.atMs, t, lang)}
              {v.body.change.reason && ` · ${v.body.change.reason}`}
            </div>
          ))}
        </details>
        {toRole && <RoleCheckDraft memory={memory} projectNames={m.projects.map(nameOf)} onClose={() => setToRole(false)} />}
        {canEdit && mode === null && !toRole && (
          <div className="row wrap">
            {m.state !== "archived" && <Btn size="sm" kind="ghost" label={t("修改", "Edit")} onClick={() => start("revised")} />}
            {m.state === "active" && <Btn size="sm" kind="ghost" label={t("停用", "Switch off")} onClick={() => start("disabled")} />}
            {m.state === "disabled" && <Btn size="sm" kind="ghost" label={t("重新启用", "Switch on")} onClick={() => start("enabled")} />}
            {Number(memory.revision) > 1 && <Btn size="sm" kind="ghost" label={t("恢复旧版", "Restore a version")} onClick={() => start("restored")} />}
            {m.state === "active" && projects.length > m.projects.length && <Btn size="sm" kind="ghost" label={t("复制到其他项目", "Copy to other projects")} onClick={() => start("share")} />}
            {m.state === "active" && <Btn size="sm" kind="ghost" label={t("放进岗位模板", "Add to a role")} onClick={() => setToRole(true)} />}
            {m.state !== "archived" && <Btn size="sm" kind="ghost" label={t("归档", "Archive")} onClick={() => start("archived")} />}
          </div>
        )}
        {mode && (
          <div className="col mt-8">
            {mode === "revised" && <MemoryEditor value={text} onChange={setText} />}
            {mode === "restored" &&
              (earlier.length ? (
                <select className="select" aria-label={t("恢复到", "Restore to")} value={to} onChange={(e) => setTo(e.target.value)}>
                  <option value="">{t("选择版本", "Choose a version")}</option>
                  {earlier.map((v) => (
                    <option key={v.revision} value={v.revision}>
                      v{v.revision} · {v.body.title}
                    </option>
                  ))}
                </select>
              ) : (
                <div className="small muted">{t("没有读到可以恢复的版本。", "No version to restore was read.")}</div>
              ))}
            {mode === "share" && (
              <>
                <div className="small">{t("选择要带过去的内容和项目。来源目标和仓库不会写进副本。", "Choose what goes along and where. The copy does not name the source goal or repository.")}</div>
                {TEXT_FIELDS.filter((k) => m[k]).map((k) => (
                  <label className="check" key={k}>
                    <input type="checkbox" checked={fields.includes(k)} onChange={(e) => setFields(e.target.checked ? [...fields, k] : fields.filter((x) => x !== k))} />
                    <span>
                      {t(...FIELD[k])}：{m[k]}
                    </span>
                  </label>
                ))}
                {projects.filter((p) => !m.projects.includes(p.key)).map((p) => (
                  <label className="check" key={p.key}>
                    <input type="checkbox" checked={targets.includes(p.key)} onChange={(e) => setTargets(e.target.checked ? [...targets, p.key] : targets.filter((x) => x !== p.key))} />
                    {projectName(p, sessions, t)}
                  </label>
                ))}
              </>
            )}
            {mode === "archived" && <div className="small muted">{t("归档后不再使用，也不在这里显示。链上的历史不会被擦除。", "An archived method is no longer used or listed here. Its history on the chain is not erased.")}</div>}
            {needsReason && <input className="input" maxLength={500} aria-label={t("原因", "Reason")} placeholder={t("原因", "Reason")} value={reason} onChange={(e) => setReason(e.target.value)} />}
            {ok ? (
              <SaveMemory
                // Another choice needs another fee and signature.
                key={JSON.stringify([mode, reason, text, to, targets, fields])}
                base={mode === "share" ? "0" : memory.revision}
                label={["下一步：查看费用", "Next: see the fee"]}
                body={() =>
                  mode === "share"
                    ? shareMemory({ id: copyId, from: memory, fields, projects: targets, nowMs: Date.now() })
                    : changeMemory({ now: memory, kind: mode, reason, text, to: earlier.find((v) => v.revision === to), nowMs: Date.now() })
                }
                onSaved={() => {
                  setMode(null);
                  setPast(null);
                  onChanged();
                }}
                onCancel={() => setMode(null)}
              />
            ) : (
              <Btn kind="ghost" label={t("取消", "Cancel")} onClick={() => setMode(null)} />
            )}
          </div>
        )}
      </div>
      <span className={`st ${tone}`}>{t(zh, en)}</span>
    </div>
  );
}
/** The organization's methods; `project` shows one project's. */
export function MemoryList({ project }: { project?: string }) {
  const app = useApp();
  const t = useT();
  const { state, read } = useMemories();
  const [archived, setArchived] = useState(false);
  const all = (state?.rows ?? []).filter((m) => !project || m.body.projects.includes(project));
  const shown = all.filter((m) => archived || m.body.state !== "archived").sort((a, b) => b.atMs - a.atMs);
  const hidden = all.length - all.filter((m) => m.body.state !== "archived").length;
  if (project && !shown.length && !hidden) return null;
  return (
    <section className="sec" aria-label={t("经验", "Methods")}>
      <div className="sec-h">
        <h2>{t("经验", "Methods")}</h2>
        {app.deviceProfile && <Btn size="sm" kind="ghost" label={t("重新读取", "Read again")} onClick={() => void read()} />}
      </div>
      <div className="card">
        {!app.deviceProfile ? (
          <p className="small muted">{t("解锁设备后显示。", "Shown after unlocking this device.")}</p>
        ) : state === undefined ? (
          <p className="small muted">{t("正在读取…", "Reading…")}</p>
        ) : state === null ? (
          <p className="small muted">{t("读不到已保存的经验。", "Saved methods cannot be read.")}</p>
        ) : shown.length ? (
          <div className="list">
            {shown.map((m) => (
              <MemoryItem key={`${m.body.id}:${m.revision}`} memory={m} onChanged={() => void read()} />
            ))}
          </div>
        ) : (
          <p className="small muted">{t("还没有。接受一份诊断后，可以从中留下检查方法。", "None yet. After accepting a diagnosis you can keep its method.")}</p>
        )}
        {!!state?.unreadable && <p className="small muted">{t(`另有 ${state.unreadable} 条读不出来。`, `${state.unreadable} more cannot be read.`)}</p>}
        {hidden > 0 && <Btn size="sm" kind="ghost" label={archived ? t("隐藏已归档", "Hide archived") : t(`显示已归档（${hidden}）`, `Show archived (${hidden})`)} onClick={() => setArchived(!archived)} />}
      </div>
    </section>
  );
}
