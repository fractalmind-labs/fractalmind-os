// What an organization chose to remember besides methods (#50): a result, a
// decision or a fact, in a person's words, with where it came from. One note
// is one encrypted record whose revisions are edits. Nothing becomes a note by
// itself: no log, message or receipt is kept until a person writes and signs
// it. A note is not evidence, an approval or a permission, and no Agent is
// sent one.
import { withoutSecrets } from "./handoff";
import type { LedgerEntry, LedgerHistory } from "./record-ledger";

export const NOTE_SCHEMA = "fractalmind.note.v1";
export const NOTE_PREFIX = "note-";
export const noteLogicalId = (id: string) => `${NOTE_PREFIX}${id}`;
export const NOTE_TYPES = ["result", "decision", "fact"] as const;
export type NoteType = (typeof NOTE_TYPES)[number];
export const TITLE_LIMIT = 120;
export const BODY_LIMIT = 4000;

/** Chain objects, so that any authorized device can look them up again. */
export type NoteSource =
  | { kind: "goal"; okrId: string; version: string; state: number }
  | { kind: "run"; okrId: string; runId: string }
  | { kind: "record"; okrId: string; recordId: string; revision: string }
  /** Nothing on the chain stands behind it but the writer. */
  | { kind: "person" };
export type NoteChange = { kind: "created" | "revised" | "archived" | "restored"; reason: string; fromRevision: string | null };
export type NoteText = { title: string; text: string };
export type NoteBody = NoteText & {
  schema: typeof NOTE_SCHEMA;
  id: string;
  type: NoteType;
  state: "active" | "archived";
  sources: NoteSource[];
  change: NoteChange;
};
export type Note = { revision: string; recordId: string; atMs: number; writerHuman: string; writerDevice: string; body: NoteBody };

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
const OBJECT = /^0x[0-9a-f]{64}$/;
const COUNT = /^(0|[1-9][0-9]{0,19})$/;
const CHANGES = ["created", "revised", "archived", "restored"];

export const hasSecret = (t: NoteText) => withoutSecrets(t.title) !== t.title || withoutSecrets(t.text) !== t.text;
export type NoteProblem = "title" | "text" | "secret" | "source";
export function noteProblems(input: { type: NoteType; sources: NoteSource[] } & NoteText): NoteProblem[] {
  const out: NoteProblem[] = [];
  if (!input.title.trim() || input.title.length > TITLE_LIMIT) out.push("title");
  if (!input.text.trim() || input.text.length > BODY_LIMIT) out.push("text");
  if (hasSecret(input)) out.push("secret");
  // A result is something a person accepted, not something someone reports.
  if (!input.sources.length || (input.type === "result" && !input.sources.some((s) => s.kind === "goal" && s.state === 3))) out.push("source");
  return out;
}

function validSource(s: NoteSource): boolean {
  switch (s?.kind) {
    case "person":
      return true;
    case "goal":
      return OBJECT.test(s.okrId) && COUNT.test(s.version) && Number.isInteger(s.state) && s.state >= 0 && s.state <= 4;
    case "run":
      return OBJECT.test(s.okrId) && OBJECT.test(s.runId);
    case "record":
      return OBJECT.test(s.okrId) && OBJECT.test(s.recordId) && COUNT.test(s.revision);
    default:
      return false;
  }
}
function check(n: NoteBody): NoteBody {
  const c = n?.change;
  if (
    n?.schema !== NOTE_SCHEMA ||
    !UUID.test(n.id) ||
    !NOTE_TYPES.includes(n.type) ||
    !["active", "archived"].includes(n.state) ||
    typeof n.title !== "string" ||
    typeof n.text !== "string" ||
    !Array.isArray(n.sources) ||
    n.sources.length > 10 ||
    !n.sources.every(validSource) ||
    !CHANGES.includes(c?.kind) ||
    typeof c.reason !== "string" ||
    c.reason.length > 500 ||
    !(c.fromRevision === null || COUNT.test(c.fromRevision))
  )
    throw new Error("invalid_note");
  const problems = noteProblems(n).filter((p) => n.state === "active" || p !== "secret");
  // Archiving must stay possible whatever it says.
  if (problems.length) throw new Error(problems.includes("secret") ? "has_secret" : "invalid_note");
  return n;
}

export function newNote(input: { id: string; type: NoteType; sources: NoteSource[] } & NoteText): NoteBody {
  return check({ schema: NOTE_SCHEMA, id: input.id, type: input.type, state: "active", title: input.title.trim(), text: input.text.trim(), sources: input.sources, change: { kind: "created", reason: "", fromRevision: null } });
}
/** The next revision. What it came from does not change with an edit. */
export function changeNote(input: { now: Note; kind: "revised" | "archived" | "restored"; reason: string; text?: NoteText; to?: Note }): NoteBody {
  const { now, kind } = input;
  const reason = input.reason.trim();
  if (!reason) throw new Error("reason_needed");
  const change = (fromRevision: string): NoteChange => ({ kind, reason, fromRevision });
  if (kind === "archived") {
    if (now.body.state === "archived") throw new Error("archived");
    return check({ ...now.body, state: "archived", change: change(now.revision) });
  }
  if (kind === "restored") {
    // An archived note comes back as it was, or as an earlier version.
    const to = input.to ?? now;
    if (to.body.id !== now.body.id || BigInt(to.revision) > BigInt(now.revision) || (to.revision === now.revision && now.body.state === "active")) throw new Error("invalid_note");
    return check({ ...to.body, state: "active", change: change(to.revision) });
  }
  if (now.body.state === "archived") throw new Error("archived");
  if (!input.text) throw new Error("invalid_note");
  return check({ ...now.body, title: input.text.title.trim(), text: input.text.text.trim(), change: change(now.revision) });
}

/** One stored revision, or null when it is not a note of this organization. */
export function parseNote(e: LedgerEntry, logicalId: string): Note | null {
  try {
    const body = check(e.value as NoteBody);
    if (noteLogicalId(body.id) !== logicalId) return null;
    return { revision: e.revision, recordId: e.recordId, atMs: e.createdAtMs, writerHuman: e.writerHuman, writerDevice: e.writerDevice, body };
  } catch {
    return null;
  }
}
export const parseNoteHistory = (h: LedgerHistory, logicalId: string) => h.entries.map((e) => parseNote(e, logicalId)).filter((n): n is Note => !!n);

export function findNotes(notes: Note[], query: { text: string; type: NoteType | null; okrId?: string | null; archived: boolean }): Note[] {
  const words = query.text.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return notes
    .filter((n) => query.archived || n.body.state !== "archived")
    .filter((n) => !query.type || n.body.type === query.type)
    .filter((n) => !query.okrId || n.body.sources.some((s) => "okrId" in s && s.okrId === query.okrId))
    .filter((n) => words.every((w) => `${n.body.title}\n${n.body.text}`.toLowerCase().includes(w)))
    .sort((a, b) => b.atMs - a.atMs || a.body.id.localeCompare(b.body.id));
}
