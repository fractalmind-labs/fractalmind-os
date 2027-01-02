// A task on its own (#52): one direct message that a person decided to keep as
// work to do, tied to no goal. Its record ID is the message's own ID, so one
// message makes one task on every device, however often it is turned. Making,
// changing or finishing a task sends nothing to an Agent and runs nothing.
import type { LedgerEntry, LedgerHistory } from "./record-ledger";
import type { MessageOkrSource } from "./message-okr-source";

export const TASK_SCHEMA = "fractalmind.task.v1";
export const TASK_PREFIX = "task-";
export const taskLogicalId = (messageId: string) => `${TASK_PREFIX}${messageId}`;
export const TASK_TITLE = 120;
export const TASK_TEXT = 6000;

export type TaskText = { title: string; text: string };
export type TaskState = "open" | "done" | "dropped";
/** The original on the chain. It is checked before this is made, and a message
 * there never changes, so its IDs and hash are enough to find it again. */
export type TaskSource = {
  organizationId: string;
  managedAgentId: string;
  managedVersion: string;
  messageId: string;
  messageRecordId: string;
  requestHash: string;
  action: MessageOkrSource["action"];
  authorHumanId: string;
  createdAtMs: string;
  /** What had already come of the message when it became a task. */
  run: { id: string; state: number } | null;
};
export type TaskChange = { kind: "created" | "edited" | "done" | "dropped" | "reopened"; reason: string };
export type TaskBody = TaskText & { schema: typeof TASK_SCHEMA; id: string; state: TaskState; source: TaskSource; change: TaskChange };
export type Task = { revision: string; recordId: string; atMs: number; writerHuman: string; body: TaskBody };

const OBJECT = /^0x[0-9a-f]{64}$/;
const HASH = /^[0-9a-f]{64}$/;
const COUNT = /^[1-9][0-9]{0,19}$/;
const CHANGES = ["created", "edited", "done", "dropped", "reopened"];
const STATES = ["open", "done", "dropped"];

export const taskReady = (v: TaskText) => !!v.title.trim() && v.title.length <= TASK_TITLE && !!v.text.trim() && v.text.length <= TASK_TEXT;

function check(b: TaskBody): TaskBody {
  const s = b?.source;
  if (
    b?.schema !== TASK_SCHEMA ||
    !OBJECT.test(b.id) ||
    !STATES.includes(b.state) ||
    typeof b.title !== "string" ||
    typeof b.text !== "string" ||
    !taskReady(b) ||
    s?.messageId !== b.id ||
    ![s.organizationId, s.managedAgentId, s.messageRecordId, s.authorHumanId].every((v) => OBJECT.test(v)) ||
    !HASH.test(s.requestHash) ||
    !COUNT.test(s.managedVersion) ||
    !COUNT.test(s.createdAtMs) ||
    !["ask", "status", "file.read", "file.write"].includes(s.action) ||
    !(s.run === null || (OBJECT.test(s.run?.id) && Number.isInteger(s.run.state) && s.run.state >= 0 && s.run.state <= 5)) ||
    !CHANGES.includes(b.change?.kind) ||
    typeof b.change.reason !== "string" ||
    b.change.reason.length > 500
  )
    throw new Error("invalid_task");
  return b;
}

/** What a message has to offer a task, from the source already checked against
 * the chain. The Agent's reply stays with the message: it is not a fact. */
export function taskDraft(message: MessageOkrSource, run: TaskSource["run"]): { source: TaskSource; text: TaskText } {
  const words = message.request.message.trim();
  const detail = message.request.task?.trim();
  const first = words.split("\n")[0].trim();
  return {
    source: {
      organizationId: message.organizationId,
      managedAgentId: message.managedAgentId,
      managedVersion: message.managedVersion,
      messageId: message.messageId,
      messageRecordId: message.messageRecordId,
      requestHash: message.requestHash,
      action: message.action,
      authorHumanId: message.authorHumanId,
      createdAtMs: message.createdAtMs,
      run,
    },
    text: {
      title: [...first].length > 60 ? `${[...first].slice(0, 59).join("")}…` : first,
      text: (detail && detail !== words ? `${words}\n\n${detail}` : words).slice(0, TASK_TEXT),
    },
  };
}
export const newTask = (source: TaskSource, text: TaskText): TaskBody =>
  check({ schema: TASK_SCHEMA, id: source.messageId, title: text.title.trim(), text: text.text.trim(), state: "open", source, change: { kind: "created", reason: "" } });

/** The next revision. Where it came from never changes. */
export function changeTask(now: Task, change: { kind: "edited"; text: TaskText } | { kind: "done" | "dropped" | "reopened"; reason: string }): TaskBody {
  const open = now.body.state === "open";
  if ((change.kind === "reopened") === open) throw new Error("invalid_task");
  if (change.kind === "edited") return check({ ...now.body, title: change.text.title.trim(), text: change.text.text.trim(), change: { kind: "edited", reason: "" } });
  const reason = change.reason.trim();
  // Giving up on something, or taking it up again, needs a word on why.
  if (change.kind !== "done" && !reason) throw new Error("reason_needed");
  return check({ ...now.body, state: change.kind === "reopened" ? "open" : change.kind, change: { kind: change.kind, reason } });
}

/** One stored revision, or null when it is not a task of this organization. */
export function parseTask(e: LedgerEntry, logicalId: string, organizationId: string): Task | null {
  try {
    const body = check(e.value as TaskBody);
    if (taskLogicalId(body.id) !== logicalId || body.source.organizationId !== organizationId) return null;
    return { revision: e.revision, recordId: e.recordId, atMs: e.createdAtMs, writerHuman: e.writerHuman, body };
  } catch {
    return null;
  }
}
export const parseTaskHistory = (h: LedgerHistory, logicalId: string, organizationId: string) =>
  h.entries.map((e) => parseTask(e, logicalId, organizationId)).filter((x): x is Task => !!x);
export const sortTasks = (tasks: Task[]) => [...tasks].sort((a, b) => Number(a.body.state !== "open") - Number(b.body.state !== "open") || b.atMs - a.atMs || a.body.id.localeCompare(b.body.id));
