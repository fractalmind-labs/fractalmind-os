// Tasks made from a direct message (#52): kept with where they came from, tied
// to no goal. Nothing here sends a message or starts a Run.
import { useCallback, useEffect, useRef, useState } from "react";
import { useApp } from "./store";
import { ago, Btn, Icon, shortId, useLang, useT, type Translate } from "./ui";
import { openLedger, SaveMemory } from "./memory";
import { agentName } from "../display";
import { changeTask, newTask, parseTask, parseTaskHistory, sortTasks, TASK_PREFIX, TASK_TEXT, TASK_TITLE, taskLogicalId, taskReady, type Task, type TaskChange, type TaskSource, type TaskText } from "../tasks";

const CHANGE: Record<TaskChange["kind"], [string, string]> = { created: ["创建", "Created"], edited: ["修改", "Edited"], done: ["完成", "Done"], dropped: ["不做了", "Dropped"], reopened: ["重新打开", "Reopened"] };
const ACTION: Record<TaskSource["action"], [string, string]> = { ask: ["提问", "question"], status: ["查询状态", "status request"], "file.read": ["读取文件", "file read"], "file.write": ["修改文件", "file change"] };
/** What had already happened, so that nobody asks for it a second time. */
const RAN: Record<number, [string, string]> = {
  0: ["原请求已准备执行，结果会留在原消息里。", "The original request was prepared to run; its result stays with the message."],
  1: ["原请求正在执行，结果会留在原消息里。", "The original request was running; its result stays with the message."],
  2: ["原请求已经执行成功，这个任务不会再执行它。", "The original request was carried out. This task does not run it again."],
  3: ["原请求执行失败。", "The original request failed."],
  4: ["原请求的结果还不确定。先核实，再决定要不要重做。", "The original request's outcome is not known. Check it before asking again."],
  5: ["原请求已取消，没有执行。", "The original request was cancelled and did not run."],
};
export const ranText = (run: TaskSource["run"], t: Translate) => t(...(run ? RAN[run.state] : (["转为任务时，原请求还没有执行记录。", "The original request had no Run when it became a task."] as [string, string])));

type Loaded = { rows: Task[]; unreadable: number };
async function loadTasks(app: ReturnType<typeof useApp>): Promise<Loaded> {
  const book = await openLedger(app, [1]);
  const { rows, unreadable } = await book.heads("evidence", TASK_PREFIX);
  const parsed = rows.map((r) => parseTask(r.entry, r.logicalId, book.organizationId));
  return { rows: sortTasks(parsed.filter((x): x is Task => !!x)), unreadable: unreadable + parsed.filter((x) => !x).length };
}

export function TaskEditor({ value, onChange }: { value: TaskText; onChange: (v: TaskText) => void }) {
  const t = useT();
  return (
    <div className="col">
      <div className="field full">
        <label htmlFor="task-title">{t("标题", "Title")}</label>
        <input id="task-title" className="input" maxLength={TASK_TITLE} value={value.title} onChange={(e) => onChange({ ...value, title: e.target.value })} />
      </div>
      <div className="field full">
        <label htmlFor="task-text">{t("要做什么", "What to do")}</label>
        <textarea id="task-text" className="textarea" rows={4} maxLength={TASK_TEXT} value={value.text} onChange={(e) => onChange({ ...value, text: e.target.value })} />
      </div>
    </div>
  );
}

export function TaskSourceLine({ source }: { source: TaskSource }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const agent = app.snapshot?.agents.value?.find((a) => a.id === source.managedAgentId);
  return (
    <div className="small muted">
      {t("来自与", "From a message to")} {agent ? agentName(agent) : shortId(source.managedAgentId, 8)} {t("的消息", "")} · {t(...ACTION[source.action])} · {ago(Number(source.createdAtMs), t, lang)} · <span className="mono">{shortId(source.messageId, 8)}</span>
      <div>{ranText(source.run, t)}</div>
    </div>
  );
}

/** Opened from a conversation. A message that is already a task opens it. */
export function NewTask({ draft, onSaved, onCancel, find }: { draft: { source: TaskSource; text: TaskText }; onSaved: () => void; onCancel: () => void; find?: () => Promise<Task | null> }) {
  const app = useApp();
  const t = useT();
  const [text, setText] = useState(draft.text);
  const [existing, setExisting] = useState<Task | null | undefined | "unknown">(undefined);
  const id = taskLogicalId(draft.source.messageId);
  const look = async () => {
    setExisting(undefined);
    const read = find ?? (async () => {
      const book = await openLedger(app, [1]);
      const history = await book.history("evidence", id, 1);
      const task = parseTaskHistory(history, id, book.organizationId)[0] ?? null;
      // Something is there that cannot be read: it is not for this to replace.
      if (!task && history.revision !== "0") throw new Error("unreadable");
      return task;
    });
    setExisting(await read().catch(() => "unknown" as const));
  };
  useEffect(() => void look(), [id]);
  return (
    <section className="card col" aria-label={t("转为任务", "Turn into a task")}>
      <div className="card-h">
        <h2>{t("转为任务", "Turn into a task")}</h2>
      </div>
      <TaskSourceLine source={draft.source} />
      {existing === undefined ? (
        <p className="small muted">{t("正在查看这条消息是否已经是任务…", "Checking whether this message is a task already…")}</p>
      ) : existing === "unknown" ? (
        <>
          <p className="small">{t("读不到现有的任务，先不创建，免得重复。", "Existing tasks cannot be read, so none is made, to avoid a second one.")}</p>
          <div className="row">
            <Btn label={t("重试", "Try again")} onClick={() => void look()} />
            <Btn kind="ghost" label={t("取消", "Cancel")} onClick={onCancel} />
          </div>
        </>
      ) : existing ? (
        <>
          <p>
            {t("这条消息已经是任务：", "This message is a task already: ")}
            <span className="strong">{existing.body.title}</span>
          </p>
          <div className="row">
            <Btn kind="primary" label={t("查看任务", "See the task")} onClick={onSaved} />
          </div>
        </>
      ) : (
        <>
          <TaskEditor value={text} onChange={setText} />
          <p className="small muted">{t("任务不属于任何目标。保存它不会发给 Agent，也不会执行。", "The task belongs to no goal. Saving it sends nothing to an Agent and runs nothing.")}</p>
          {taskReady(text) ? (
            <SaveMemory key={JSON.stringify(text)} logicalId={taskLogicalId} base="0" label={["下一步：查看费用", "Next: see the fee"]} body={() => newTask(draft.source, text)} onSaved={onSaved} onCancel={onCancel} />
          ) : (
            <Btn kind="ghost" label={t("取消", "Cancel")} onClick={onCancel} />
          )}
        </>
      )}
    </section>
  );
}

export function TaskItem({ task, onChanged }: { task: Task; onChanged: () => void }) {
  const app = useApp();
  const t = useT();
  const lang = useLang();
  const [mode, setMode] = useState<null | "edited" | "done" | "dropped" | "reopened">(null);
  const [text, setText] = useState<TaskText>({ title: task.body.title, text: task.body.text });
  const [reason, setReason] = useState("");
  const b = task.body;
  const start = (k: NonNullable<typeof mode>) => {
    setMode(k);
    setReason("");
    setText({ title: b.title, text: b.text });
  };
  const ready = mode === "edited" ? taskReady(text) && (text.title.trim() !== b.title || text.text.trim() !== b.text) : mode === "done" || !!reason.trim();
  return (
    <div className="item top">
      <div className="grow" style={{ minWidth: 0 }}>
        <div className="strong">{b.title}</div>
        <div className="small" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
          {b.text}
        </div>
        <TaskSourceLine source={b.source} />
        <div className="small muted">
          {t(...CHANGE[b.change.kind])} · {ago(task.atMs, t, lang)}
          {b.change.reason && ` · ${b.change.reason}`}
        </div>
        {!!app.permission?.approve && mode === null && (
          <div className="row wrap">
            {b.state === "open" ? (
              <>
                <Btn size="sm" label={t("完成", "Done")} onClick={() => start("done")} />
                <Btn size="sm" kind="ghost" label={t("修改", "Edit")} onClick={() => start("edited")} />
                <Btn size="sm" kind="ghost" label={t("不做了", "Drop")} onClick={() => start("dropped")} />
              </>
            ) : (
              <Btn size="sm" kind="ghost" label={t("重新打开", "Reopen")} onClick={() => start("reopened")} />
            )}
          </div>
        )}
        {mode && (
          <div className="col mt-8">
            {mode === "edited" ? (
              <TaskEditor value={text} onChange={setText} />
            ) : (
              <input className="input" maxLength={500} aria-label={t("说明", "Note")} placeholder={mode === "done" ? t("结果是什么（可留空）", "What came of it (optional)") : t("原因", "Reason")} value={reason} onChange={(e) => setReason(e.target.value)} />
            )}
            {ready ? (
              <SaveMemory
                key={JSON.stringify([mode, reason, text])}
                logicalId={taskLogicalId}
                base={task.revision}
                label={["下一步：查看费用", "Next: see the fee"]}
                body={() => changeTask(task, mode === "edited" ? { kind: mode, text } : { kind: mode, reason })}
                onSaved={() => {
                  setMode(null);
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
      <span className={`st ${b.state === "open" ? "info" : "muted"}`}>{b.state === "open" ? t("待做", "To do") : b.state === "done" ? t("已完成", "Done") : t("不做了", "Dropped")}</span>
    </div>
  );
}

export function Tasks() {
  const app = useApp();
  const t = useT();
  const [state, setState] = useState<Loaded | null | undefined>(undefined);
  const [closed, setClosed] = useState(false);
  const turn = useRef(0);
  const org = app.snapshot?.organization.objectId;
  const read = useCallback(async () => {
    const mine = ++turn.current;
    const next = await loadTasks(app).catch(() => null);
    if (mine === turn.current) setState(next);
  }, [app.profile, app.deviceProfile, app.snapshot]);
  useEffect(() => {
    setState(undefined);
    if (app.deviceProfile && org) void read();
    return () => {
      turn.current++;
    };
  }, [org, app.deviceProfile]);
  // A workbench with none says nothing about them; one that cannot tell does.
  if (!app.deviceProfile || state === undefined || (state && !state.rows.length && !state.unreadable)) return null;
  const rows = state?.rows ?? [];
  const shown = rows.filter((x) => closed || x.body.state === "open");
  const hidden = rows.filter((x) => x.body.state !== "open").length;
  return (
    <section className="sec" aria-label={t("任务", "Tasks")}>
      <div className="sec-h">
        <h2>{t("任务", "Tasks")}</h2>
        <Btn size="sm" kind="ghost" label={t("重新读取", "Read again")} onClick={() => void read()} />
      </div>
      <div className="card">
        {!state ? (
          <p className="small muted">{t("读不到任务。这不表示没有。", "Tasks cannot be read. That does not mean there are none.")}</p>
        ) : shown.length ? (
          <div className="list">
            {shown.map((x) => (
              <TaskItem key={`${x.body.id}:${x.revision}`} task={x} onChanged={() => void read()} />
            ))}
          </div>
        ) : (
          <p className="small muted">{t("没有待做的任务。", "Nothing left to do.")}</p>
        )}
        {!!state?.unreadable && (
          <p className="small muted">
            <Icon name="alert" /> {t(`另有 ${state.unreadable} 条读不出来。`, `${state.unreadable} more cannot be read.`)}
          </p>
        )}
        {hidden > 0 && <Btn size="sm" kind="ghost" label={closed ? t("隐藏已结束的", "Hide closed") : t(`显示已结束的（${hidden}）`, `Show closed (${hidden})`)} onClick={() => setClosed(!closed)} />}
      </div>
    </section>
  );
}
