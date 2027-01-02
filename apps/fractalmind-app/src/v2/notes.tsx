// Organization memory (#50): what a person wrote down about results,
// decisions and facts, where it came from, and every version of it.
import { useCallback, useEffect, useRef, useState } from "react";
import { useApp } from "./store";
import { ago, Btn, Icon, shortId, useLang, useT, type Translate } from "./ui";
import { okrTitle } from "./model";
import { openLedger, SaveMemory } from "./memory";
import {
  BODY_LIMIT,
  changeNote,
  findNotes,
  newNote,
  noteLogicalId,
  noteProblems,
  NOTE_PREFIX,
  NOTE_TYPES,
  parseNote,
  parseNoteHistory,
  TITLE_LIMIT,
  type Note,
  type NoteChange,
  type NoteProblem,
  type NoteSource,
  type NoteText,
  type NoteType,
} from "../notes";
import type { OkrSnapshot } from "../domain";

const TYPE: Record<NoteType, [string, string]> = { result: ["成果", "Result"], decision: ["决定", "Decision"], fact: ["事实", "Fact"] };
const CHANGE: Record<NoteChange["kind"], [string, string]> = { created: ["保存", "Saved"], revised: ["修改", "Edited"], archived: ["归档", "Archived"], restored: ["恢复", "Restored"] };
const GOAL_STATE: [string, string][] = [
  ["草稿", "draft"],
  ["进行中", "active"],
  ["已暂停", "paused"],
  ["已达成", "achieved"],
  ["已归档", "archived"],
];
const PROBLEM: Record<NoteProblem, [string, string]> = {
  title: [`标题要填写，最多 ${TITLE_LIMIT} 字`, `Write a title of up to ${TITLE_LIMIT} characters`],
  text: [`内容要填写，最多 ${BODY_LIMIT} 字`, `Write the text, up to ${BODY_LIMIT} characters`],
  secret: ["请先去掉像是凭据的内容", "Remove what looks like a credential first"],
  source: ["成果需要选择一个已达成的目标", "A result needs a goal that was achieved"],
};

type Loaded = { rows: Note[]; unreadable: number };
async function loadNotes(app: ReturnType<typeof useApp>): Promise<Loaded> {
  const { rows, unreadable } = await (await openLedger(app, [1])).heads("evidence", NOTE_PREFIX);
  const parsed = rows.map((r) => parseNote(r.entry, r.logicalId));
  return { rows: parsed.filter((n): n is Note => !!n), unreadable: unreadable + parsed.filter((n) => !n).length };
}
/** undefined: reading; null: could not be read. The chain is the only copy, so
 * a cleared device reads the same list again. */
function useNotes() {
  const app = useApp();
  const [state, setState] = useState<Loaded | null | undefined>(undefined);
  const turn = useRef(0);
  const org = app.snapshot?.organization.objectId;
  const read = useCallback(async () => {
    const mine = ++turn.current;
    const next = await loadNotes(app).catch(() => null);
    if (mine === turn.current) setState(next);
  }, [app.profile, app.deviceProfile, app.snapshot]);
  useEffect(() => {
    setState(undefined);
    if (app.deviceProfile && org) void read();
    return () => {
      turn.current++;
    };
  }, [org, app.deviceProfile]);
  return { state, read };
}

export function NoteEditor({ value, onChange, problems }: { value: NoteText; onChange: (v: NoteText) => void; problems: NoteProblem[] }) {
  const t = useT();
  const touched = !!value.title || !!value.text;
  return (
    <div className="col">
      <div className="field full">
        <label htmlFor="note-title">{t("标题", "Title")}</label>
        <input id="note-title" className="input" maxLength={TITLE_LIMIT} value={value.title} onChange={(e) => onChange({ ...value, title: e.target.value })} />
      </div>
      <div className="field full">
        <label htmlFor="note-text">{t("内容", "Text")}</label>
        <textarea id="note-text" className="textarea" rows={4} maxLength={BODY_LIMIT} value={value.text} onChange={(e) => onChange({ ...value, text: e.target.value })} />
      </div>
      {touched && problems.length > 0 && (
        <div className="small" role="alert">
          {problems.map((p) => t(...PROBLEM[p])).join(t("；", "; "))}
        </div>
      )}
    </div>
  );
}

const goalSource = (r: OkrSnapshot): NoteSource => ({ kind: "goal", okrId: r.okr.id, version: String(r.okr.version), state: r.okr.state });

export function sourceText(s: NoteSource, goals: OkrSnapshot[], title: (id: string) => string, t: Translate): string {
  if (s.kind === "person") return t("由人写下，没有链上来源", "Written by a person, with no source on the chain");
  const goal = goals.find((g) => g.okr.id === s.okrId);
  const name = goal ? title(s.okrId) : t(`目标 ${shortId(s.okrId, 8)}（本机没有读到）`, `Goal ${shortId(s.okrId, 8)} (not read on this device)`);
  if (s.kind === "run") return t(`${name} · 执行 ${shortId(s.runId, 8)}`, `${name} · run ${shortId(s.runId, 8)}`);
  if (s.kind === "record") return t(`${name} · 第 ${s.revision} 次决定`, `${name} · decision ${s.revision}`);
  const then = t(...(GOAL_STATE[s.state] ?? ["未知", "unknown"]));
  const moved = goal && String(goal.okr.version) !== s.version;
  return t(`${name} · 保存时${then}，v${s.version}${moved ? `；现在是 v${goal.okr.version}` : ""}`, `${name} · ${then} when saved, v${s.version}${moved ? `; now v${goal.okr.version}` : ""}`);
}

/** Writing one. Opening this keeps nothing; only the signature does. */
export function NewNote({ goal, onSaved, onCancel }: { goal: OkrSnapshot | null; onSaved: () => void; onCancel: () => void }) {
  const app = useApp();
  const t = useT();
  const goals = (app.snapshot?.okrs.value ?? []).filter((r) => r.okr.state !== 0);
  const [id] = useState(() => crypto.randomUUID() as string);
  const [type, setType] = useState<NoteType>(goal?.okr.state === 3 ? "result" : "fact");
  const [okrId, setOkrId] = useState(goal?.okr.id ?? "");
  const [text, setText] = useState<NoteText>({ title: goal ? okrTitle(app, goal.okr.id).slice(0, TITLE_LIMIT) : "", text: "" });
  const from = goals.find((g) => g.okr.id === okrId);
  const sources: NoteSource[] = from ? [goalSource(from)] : [{ kind: "person" }];
  const problems = noteProblems({ type, sources, ...text });
  return (
    <div className="card col">
      <div className="row wrap">
        <div className="field">
          <label htmlFor="note-type">{t("类型", "Kind")}</label>
          <select id="note-type" className="select" value={type} onChange={(e) => setType(e.target.value as NoteType)}>
            {NOTE_TYPES.map((k) => (
              <option key={k} value={k}>
                {t(...TYPE[k])}
              </option>
            ))}
          </select>
        </div>
        <div className="field grow">
          <label htmlFor="note-source">{t("来源", "Source")}</label>
          <select id="note-source" className="select" value={okrId} onChange={(e) => setOkrId(e.target.value)}>
            <option value="">{t("由我写下，没有链上来源", "Written by me, no source on the chain")}</option>
            {goals
              .filter((g) => type !== "result" || g.okr.state === 3)
              .map((g) => (
                <option key={g.okr.id} value={g.okr.id}>
                  {okrTitle(app, g.okr.id)} · {t(...GOAL_STATE[g.okr.state])}
                </option>
              ))}
          </select>
        </div>
      </div>
      <NoteEditor value={text} onChange={setText} problems={problems} />
      <p className="small muted">
        {t(
          "只会保存上面这些，加密写入链上。日志、对话和回执不会自动变成记忆，也不会发给 Agent。保存后的历史不能擦除。",
          "Exactly this is saved, encrypted on the chain. Logs, messages and receipts never become memory by themselves, and no Agent is sent it. Its history cannot be erased later.",
        )}
      </p>
      {problems.length ? (
        <Btn kind="ghost" label={t("取消", "Cancel")} onClick={onCancel} />
      ) : (
        <SaveMemory key={JSON.stringify([type, okrId, text])} logicalId={noteLogicalId} base="0" label={["下一步：查看费用", "Next: see the fee"]} body={() => newNote({ id, type, sources, ...text })} onSaved={onSaved} onCancel={onCancel} />
      )}
    </div>
  );
}

export function NoteItem({ note, onChanged, loadPast }: { note: Note; onChanged: () => void; loadPast?: () => Promise<Note[]> }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const [mode, setMode] = useState<null | "revised" | "archived" | "restored">(null);
  const [text, setText] = useState<NoteText>({ title: note.body.title, text: note.body.text });
  const [reason, setReason] = useState("");
  const [to, setTo] = useState("");
  const [past, setPast] = useState<Note[] | null>(null);
  const [failed, setFailed] = useState(false);
  const n = note.body;
  const goals = app.snapshot?.okrs.value ?? [];
  const canEdit = !!app.permission?.approve;
  const history = async () => {
    try {
      setPast(await (loadPast ? loadPast() : openLedger(app, [1]).then(async (book) => parseNoteHistory(await book.history("evidence", noteLogicalId(n.id)), noteLogicalId(n.id)))));
      setFailed(false);
    } catch {
      setFailed(true);
    }
  };
  const start = (k: NonNullable<typeof mode>) => {
    setMode(k);
    setReason("");
    setTo("");
    setText({ title: n.title, text: n.text });
    if (k === "restored" && !past) void history();
  };
  const earlier = (past ?? []).filter((v) => v.revision !== note.revision && v.body.state === "active");
  const choices = n.state === "archived" ? [note, ...earlier] : earlier;
  const problems = mode === "revised" ? noteProblems({ ...n, ...text }) : [];
  const ready = !!mode && !!reason.trim() && !problems.length && (mode !== "restored" || !!to);
  return (
    <div className="item top">
      <div className="grow" style={{ minWidth: 0 }}>
        <div className="strong">
          <span className="chip outline">{t(...TYPE[n.type])}</span> {n.title}
        </div>
        <div className="small" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
          {n.text}
        </div>
        {n.sources.map((s, i) => (
          <div className="small muted" key={i}>
            {"okrId" in s ? <a href={`#/okrs/${s.okrId}`}>{sourceText(s, goals, (id) => okrTitle(app, id), t)}</a> : sourceText(s, goals, (id) => okrTitle(app, id), t)}
          </div>
        ))}
        <details
          onToggle={(e) => {
            if ((e.target as HTMLDetailsElement).open && !past) void history();
          }}
        >
          <summary className="small muted">
            v{note.revision} · {ago(note.atMs, t, lang)} · {t("写入者", "Writer")} <span className="mono">{shortId(note.writerHuman, 6)}</span>
          </summary>
          {failed && <div className="small muted">{t("读不到旧版本。", "Earlier versions cannot be read.")}</div>}
          {past?.map((v) => (
            <div className="small muted" key={v.revision}>
              v{v.revision} · {t(...CHANGE[v.body.change.kind])} · {ago(v.atMs, t, lang)}
              {v.body.change.reason && ` · ${v.body.change.reason}`}
              {v.revision !== note.revision && (v.body.title !== n.title || v.body.text !== n.text) && (
                <div style={{ whiteSpace: "pre-wrap" }}>
                  {v.body.title} — {v.body.text}
                </div>
              )}
            </div>
          ))}
        </details>
        {canEdit && mode === null && (
          <div className="row wrap">
            {n.state === "active" && <Btn size="sm" kind="ghost" label={t("修改", "Edit")} onClick={() => start("revised")} />}
            {(n.state === "archived" || Number(note.revision) > 1) && <Btn size="sm" kind="ghost" label={n.state === "archived" ? t("恢复", "Restore") : t("恢复旧版", "Restore a version")} onClick={() => start("restored")} />}
            {n.state === "active" && <Btn size="sm" kind="ghost" label={t("归档", "Archive")} onClick={() => start("archived")} />}
          </div>
        )}
        {mode && (
          <div className="col mt-8">
            {mode === "revised" && <NoteEditor value={text} onChange={setText} problems={problems} />}
            {mode === "restored" && (
              <select className="select" aria-label={t("恢复到", "Restore to")} value={to} onChange={(e) => setTo(e.target.value)}>
                <option value="">{past || n.state === "archived" ? t("选择版本", "Choose a version") : t("正在读取…", "Reading…")}</option>
                {choices.map((v) => (
                  <option key={v.revision} value={v.revision}>
                    v{v.revision} · {v.body.title}
                  </option>
                ))}
              </select>
            )}
            {mode === "archived" && (
              <div className="small muted">
                {t("归档只是不再列出。内容和全部历史仍加密保存在链上，有读取权限的设备仍能打开，不能擦除。", "Archiving only takes it off the list. The text and its history stay encrypted on the chain, devices that may read can still open them, and they cannot be erased.")}
              </div>
            )}
            <input className="input" maxLength={500} aria-label={t("原因", "Reason")} placeholder={t("原因", "Reason")} value={reason} onChange={(e) => setReason(e.target.value)} />
            {ready ? (
              <SaveMemory
                key={JSON.stringify([mode, reason, text, to])}
                logicalId={noteLogicalId}
                base={note.revision}
                label={["下一步：查看费用", "Next: see the fee"]}
                body={() => changeNote({ now: note, kind: mode, reason, text, to: choices.find((v) => v.revision === to) })}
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
      {n.state === "archived" && <span className="st muted">{t("已归档", "Archived")}</span>}
    </div>
  );
}

/** Accepted results, and what was written down about them or anything else. */
export function Notes({ draft, onDraft }: { draft: OkrSnapshot | "new" | null; onDraft: (d: OkrSnapshot | "new" | null) => void }) {
  const app = useApp();
  const t = useT();
  const { state, read } = useNotes();
  const [text, setText] = useState("");
  const [type, setType] = useState<NoteType | "">("");
  const [archived, setArchived] = useState(false);
  const all = state?.rows ?? [];
  const shown = findNotes(all, { text, type: type || null, archived });
  const hidden = all.filter((n) => n.body.state === "archived").length;
  return (
    <section className="sec" aria-label={t("组织记忆", "Organization memory")}>
      <div className="sec-h">
        <h2>{t("组织记忆", "Organization memory")}</h2>
        {app.deviceProfile && <Btn size="sm" kind="ghost" label={t("重新读取", "Read again")} onClick={() => void read()} />}
        {app.deviceProfile && <Btn size="sm" icon="plus" label={t("写一条", "Write one")} disabled={!app.permission?.approve} why={t("本设备没有审批权限", "This device may not approve")} onClick={() => onDraft("new")} />}
      </div>
      {draft && app.deviceProfile && (
        <NewNote
          key={draft === "new" ? "new" : draft.okr.id}
          goal={draft === "new" ? null : draft}
          onCancel={() => onDraft(null)}
          onSaved={() => {
            onDraft(null);
            void read();
          }}
        />
      )}
      <div className="card">
        {!app.deviceProfile ? (
          <p className="small muted">{t("解锁设备后显示。", "Shown after unlocking this device.")}</p>
        ) : state === undefined ? (
          <p className="small muted">{t("正在读取…", "Reading…")}</p>
        ) : state === null ? (
          <p className="small muted">{t("读不到组织记忆。这不表示没有。", "Organization memory cannot be read. That does not mean there is none.")}</p>
        ) : (
          <>
            {all.length > 0 && (
              <div className="row wrap">
                <input className="input" style={{ maxWidth: 260 }} type="search" aria-label={t("查找", "Find")} placeholder={t("查找", "Find")} value={text} onChange={(e) => setText(e.target.value)} />
                <select className="select" style={{ maxWidth: 140 }} aria-label={t("类型", "Kind")} value={type} onChange={(e) => setType(e.target.value as NoteType | "")}>
                  <option value="">{t("全部类型", "All kinds")}</option>
                  {NOTE_TYPES.map((k) => (
                    <option key={k} value={k}>
                      {t(...TYPE[k])}
                    </option>
                  ))}
                </select>
              </div>
            )}
            {shown.length ? (
              <div className="list">
                {shown.map((n) => (
                  <NoteItem key={`${n.body.id}:${n.revision}`} note={n} onChanged={() => void read()} />
                ))}
              </div>
            ) : (
              <p className="small muted">{all.length > hidden ? t("没有符合的记忆。", "Nothing matches.") : t("还没有。可以从已验收的成果写起。", "None yet. An accepted result is a good place to start.")}</p>
            )}
          </>
        )}
        {!!state?.unreadable && (
          <p className="small muted">
            <Icon name="alert" /> {t(`另有 ${state.unreadable} 条读不出来。`, `${state.unreadable} more cannot be read.`)}
          </p>
        )}
        {hidden > 0 && <Btn size="sm" kind="ghost" label={archived ? t("隐藏已归档", "Hide archived") : t(`显示已归档（${hidden}）`, `Show archived (${hidden})`)} onClick={() => setArchived(!archived)} />}
      </div>
    </section>
  );
}
