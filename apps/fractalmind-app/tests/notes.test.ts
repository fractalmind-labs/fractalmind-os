import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { renderToStaticMarkup } from "react-dom/server";
import { changeNote, findNotes, newNote, noteLogicalId, noteProblems, NOTE_PREFIX, parseNote, parseNoteHistory, type Note, type NoteBody, type NoteSource } from "../src/notes";
import { NoteEditor, sourceText } from "../src/v2/notes";
import { LangProvider } from "../src/v2/ui";
import { MEMORY_PREFIX } from "../src/memory";
import { device, fakeChain } from "./helpers/ledger-fixture";
import { goal, hex } from "./helpers/org-fixture";

const uuid = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const achieved: NoteSource = { kind: "goal", okrId: hex("a"), version: "5", state: 3 };
const PERSON: NoteSource[] = [{ kind: "person" }];
const zh = (a: string) => a;

async function library(c = fakeChain()) {
  const d = await device(c);
  const save = async (body: NoteBody, base: string) => {
    const q = (await d.ledger.prepare({ requestId: `${body.id}:${base}:${body.change.kind}:${d.ledger.signer.device.address}`, kind: "evidence", logicalId: noteLogicalId(body.id), expectedRevision: base, value: body, guard: async () => {} })) as any;
    assert.equal((await d.ledger.submit(q)).status, "confirmed");
  };
  const heads = async () => (await d.ledger.heads("evidence", NOTE_PREFIX)).rows.map((r) => parseNote(r.entry, r.logicalId)!);
  const versions = async (id: string) => parseNoteHistory(await d.ledger.history("evidence", noteLogicalId(id)), noteLogicalId(id));
  return { c, save, heads, versions };
}

test("a result needs an accepted goal; the rest may say that only a person stands behind it", () => {
  const text = { title: "首个成果", text: "三份报告都已验收。" };
  assert.deepEqual(noteProblems({ type: "result", sources: [achieved], ...text }), []);
  assert.deepEqual(noteProblems({ type: "result", sources: PERSON, ...text }), ["source"]);
  assert.deepEqual(noteProblems({ type: "result", sources: [{ ...achieved, state: 1 } as NoteSource], ...text }), ["source"]);
  assert.deepEqual(noteProblems({ type: "fact", sources: PERSON, ...text }), []);
  assert.deepEqual(noteProblems({ type: "fact", sources: [], ...text }), ["source"]);
  assert.deepEqual(noteProblems({ type: "fact", sources: PERSON, title: " ", text: "x".repeat(4001) }), ["title", "text"]);
  assert.deepEqual(noteProblems({ type: "fact", sources: PERSON, title: "t", text: "token ghp_abcdefghijklmnopqrstuvwxyz0123456789" }), ["secret"]);
  assert.throws(() => newNote({ id: uuid(1), type: "fact", sources: PERSON, title: "t", text: "token ghp_abcdefghijklmnopqrstuvwxyz0123456789" }), /has_secret/);
});

test("written, edited, archived and brought back; another device with nothing cached reads the same", async () => {
  const one = await library();
  await one.save(newNote({ id: uuid(1), type: "result", sources: [achieved], title: " 首个成果 ", text: "已验收。" }), "0");
  await one.save(newNote({ id: uuid(2), type: "decision", sources: PERSON, title: "签名只在自有主机", text: "公共 CI 不签名。" }), "0");
  let now = (await one.heads()).find((n) => n.body.id === uuid(1))!;
  assert.equal(now.body.title, "首个成果");
  assert.throws(() => changeNote({ now, kind: "revised", reason: " ", text: { title: "a", text: "b" } }), /reason_needed/);
  await one.save(changeNote({ now, kind: "revised", reason: "补充数字", text: { title: "首个成果", text: "三份报告已验收。" } }), now.revision);

  const two = await library(one.c);
  now = (await two.heads()).find((n) => n.body.id === uuid(1))!;
  assert.deepEqual([now.revision, now.body.text, now.body.change], ["2", "三份报告已验收。", { kind: "revised", reason: "补充数字", fromRevision: "1" }]);
  // Where it came from survives every edit.
  assert.deepEqual(now.body.sources, [achieved]);

  await two.save(changeNote({ now, kind: "archived", reason: "过时" }), now.revision);
  const gone = (await two.heads()).find((n) => n.body.id === uuid(1))!;
  assert.equal(findNotes([gone], { text: "", type: null, archived: false }).length, 0);
  assert.equal(findNotes([gone], { text: "", type: null, archived: true }).length, 1);
  assert.throws(() => changeNote({ now: gone, kind: "revised", reason: "x", text: { title: "a", text: "b" } }), /archived/);
  // Archiving erased nothing.
  assert.deepEqual((await two.versions(uuid(1))).map((n) => [n.revision, n.body.text]), [["3", "三份报告已验收。"], ["2", "三份报告已验收。"], ["1", "已验收。"]]);

  const first = (await two.versions(uuid(1))).at(-1)!;
  await two.save(changeNote({ now: gone, kind: "restored", reason: "仍然有用", to: first }), gone.revision);
  const back = (await one.heads()).find((n) => n.body.id === uuid(1))!;
  assert.deepEqual([back.revision, back.body.state, back.body.text, back.body.change.fromRevision], ["4", "active", "已验收。", "1"]);
  assert.throws(() => changeNote({ now: back, kind: "restored", reason: "x" }), /invalid_note/);
});

test("an edit made on an older version does not overwrite a newer one", async () => {
  const one = await library();
  await one.save(newNote({ id: uuid(1), type: "fact", sources: PERSON, title: "a", text: "1" }), "0");
  const two = await library(one.c);
  const [old] = await two.heads();
  await one.save(changeNote({ now: old, kind: "revised", reason: "r", text: { title: "a", text: "2" } }), "1");
  await assert.rejects(two.save(changeNote({ now: old, kind: "revised", reason: "r", text: { title: "a", text: "3" } }), "1"), /state_changed/);
  assert.equal((await two.heads())[0].body.text, "2");
});

test("what is not a valid note is not shown as one", () => {
  const good = newNote({ id: uuid(1), type: "fact", sources: PERSON, title: "a", text: "b" });
  const entry = (value: unknown) => ({ recordId: hex("1"), revision: "1", writerHuman: hex("2"), writerDevice: hex("3"), createdAtMs: 1, value });
  assert.ok(parseNote(entry(good), noteLogicalId(uuid(1))));
  assert.equal(parseNote(entry(good), noteLogicalId(uuid(2))), null);
  for (const change of [null, { ...good, schema: "x" }, { ...good, type: "method" }, { ...good, state: "deleted" }, { ...good, sources: [{ kind: "goal", okrId: "javascript:alert(1)", version: "1", state: 3 }] }, { ...good, sources: [null] }, { ...good, change: undefined }, { ...good, text: 5 }])
    assert.equal(parseNote(entry(change), noteLogicalId(uuid(1))), null);
  // Methods and notes never appear in each other's list.
  assert.ok(!NOTE_PREFIX.startsWith(MEMORY_PREFIX) && !MEMORY_PREFIX.startsWith(NOTE_PREFIX));
});

test("finding by words, kind and goal", () => {
  const note = (n: number, over: Partial<NoteBody>): Note => ({ revision: "1", recordId: hex("1"), atMs: n, writerHuman: hex("2"), writerDevice: hex("3"), body: { ...newNote({ id: uuid(n), type: "fact", sources: PERSON, title: `t${n}`, text: "Move 升级前先迁移" }), ...over } });
  const list = [note(1, {}), note(2, { type: "decision", text: "证书变更要上报" }), note(3, { sources: [achieved] })];
  const ids = (q: Partial<Parameters<typeof findNotes>[1]>) => findNotes(list, { text: "", type: null, archived: false, ...q }).map((n) => n.atMs);
  assert.deepEqual(ids({}), [3, 2, 1]);
  assert.deepEqual(ids({ text: "move  迁移" }), [3, 1]);
  assert.deepEqual(ids({ type: "decision" }), [2]);
  assert.deepEqual(ids({ okrId: hex("a") }), [3]);
});

test("the source says what it was then, and whether it has moved on", () => {
  const row = goal({ id: hex("a"), version: "6" });
  const text = (s: NoteSource, rows = [row]) => sourceText(s, rows, () => "目标甲", zh);
  assert.equal(text(achieved), "目标甲 · 保存时已达成，v5；现在是 v6");
  assert.equal(text({ ...achieved, version: "6" } as NoteSource), "目标甲 · 保存时已达成，v6");
  assert.match(text(achieved, []), /本机没有读到/);
  assert.match(text(PERSON[0]), /没有链上来源/);
});

test("the editor says what is wrong only once something was typed", () => {
  const html = (value: { title: string; text: string }) => renderToStaticMarkup(h(LangProvider, { value: "zh" }, h(NoteEditor, { value, onChange: () => {}, problems: noteProblems({ type: "fact", sources: PERSON, ...value }) })));
  assert.ok(!html({ title: "", text: "" }).includes('role="alert"'));
  assert.ok(html({ title: "a", text: "" }).includes("内容要填写"));
  let value = { title: "a", text: "" };
  let tree: ReturnType<typeof create>;
  act(() => void (tree = create(h(LangProvider, { value: "zh" }, h(NoteEditor, { value, onChange: (v) => (value = v), problems: [] })))));
  act(() => tree!.root.findByType("textarea").props.onChange({ target: { value: "b" } }));
  assert.deepEqual(value, { title: "a", text: "b" });
});
