import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { act, create, type ReactTestRenderer } from "react-test-renderer";
import { changeTask, newTask, parseTask, parseTaskHistory, sortTasks, taskDraft, taskLogicalId, TASK_PREFIX, type Task, type TaskBody } from "../src/tasks";
import { NewTask, ranText } from "../src/v2/tasks";
import { talks } from "../src/v2/pages/Agents";
import { AppContext } from "../src/v2/store";
import { LangProvider } from "../src/v2/ui";
import type { MessageOkrSource } from "../src/message-okr-source";
import { device, fakeChain, ORG } from "./helpers/ledger-fixture";
import { hex } from "./helpers/org-fixture";

const zh = (a: string) => a;
const source = (over: Partial<MessageOkrSource> = {}): MessageOkrSource => ({
  schema: "fractalmind.okr-message-source.v1",
  network: "testnet",
  chainIdentifier: "4c78adac",
  organizationId: ORG,
  managedAgentId: hex("b"),
  managedVersion: "1",
  membershipId: hex("c"),
  messageId: hex("d"),
  messageRecordId: hex("e"),
  permissionId: hex("f"),
  permissionVersion: "2",
  authorHumanId: hex("2"),
  authorDevice: hex("3"),
  createdAtMs: "1000",
  action: "file.write",
  requestHash: "ab".repeat(32),
  request: { message: "把结果写进 docs/RESULT.md\n别改其他文件", task: "{\"path\":\"docs/RESULT.md\"}", bounds: { paths: {}, max_calls: "3" } } as MessageOkrSource["request"],
  ...over,
});
const run = (state: number) => ({ id: hex("9"), state });

async function desk(c = fakeChain()) {
  const d = await device(c);
  const prepare = (body: TaskBody, base: string) =>
    d.ledger.prepare({ requestId: `${body.id}:${base}:${body.change.kind}:${d.ledger.signer.device.address}`, kind: "evidence", logicalId: taskLogicalId(body.id), expectedRevision: base, value: body, guard: async () => {} }) as Promise<any>;
  const save = async (body: TaskBody, base: string) => assert.equal((await d.ledger.submit(await prepare(body, base))).status, "confirmed");
  const list = async () => (await d.ledger.heads("evidence", TASK_PREFIX)).rows.map((r) => parseTask(r.entry, r.logicalId, ORG)!);
  const versions = async (id: string) => parseTaskHistory(await d.ledger.history("evidence", taskLogicalId(id)), taskLogicalId(id), ORG);
  return { c, prepare, save, list, versions };
}

test("one message makes one task, whichever device turns it and however often", async () => {
  const one = await desk();
  const draft = taskDraft(source(), run(2));
  assert.equal(draft.text.title, "把结果写进 docs/RESULT.md");
  assert.ok(draft.text.text.includes("别改其他文件") && draft.text.text.includes('{"path"'));
  await one.save(newTask(draft.source, draft.text), "0");

  const two = await desk(one.c);
  await assert.rejects(two.prepare(newTask(draft.source, { title: "另一份", text: "x" }), "0"), (e: any) => e.code === "state_changed");
  const [task, ...more] = await two.list();
  assert.equal(more.length, 0);
  assert.deepEqual(task.body.source, draft.source);
  // Another message is another task.
  const other = taskDraft(source({ messageId: hex("7") }), null);
  await two.save(newTask(other.source, other.text), "0");
  assert.equal((await one.list()).length, 2);
});

test("finished, reopened and edited, with the source and every version kept", async () => {
  const d = await desk();
  const draft = taskDraft(source(), null);
  await d.save(newTask(draft.source, draft.text), "0");
  const now = async () => (await d.list())[0];
  await d.save(changeTask(await now(), { kind: "done", reason: "" }), "1");
  assert.throws(() => changeTask({ ...({} as Task), body: { ...draft.text, state: "done" } } as Task, { kind: "edited", text: draft.text }), /invalid_task/);
  const closed = await now();
  assert.equal(closed.body.state, "done");
  assert.throws(() => changeTask(closed, { kind: "reopened", reason: " " }), /reason_needed/);
  await d.save(changeTask(closed, { kind: "reopened", reason: "还缺一节" }), "2");
  await d.save(changeTask(await now(), { kind: "edited", text: { title: "补一节", text: "补上安装说明" } }), "3");
  const last = await now();
  assert.deepEqual([last.revision, last.body.state, last.body.title], ["4", "open", "补一节"]);
  assert.deepEqual(last.body.source, draft.source);
  assert.deepEqual((await d.versions(hex("d"))).map((v) => v.body.change.kind), ["edited", "reopened", "done", "created"]);
  // A second device with an older copy cannot overwrite it.
  await assert.rejects(d.prepare(changeTask({ ...last, revision: "3" }, { kind: "done", reason: "" }), "3"), (e: any) => e.code === "state_changed");
});

test("a record that is not this message's task, or is of another organization, is not shown as one", () => {
  const draft = taskDraft(source(), run(3));
  const body = newTask(draft.source, draft.text);
  const entry = (value: unknown) => ({ recordId: hex("4"), revision: "1", writerHuman: hex("2"), writerDevice: hex("3"), createdAtMs: 1, value });
  assert.ok(parseTask(entry(body), taskLogicalId(hex("d")), ORG));
  assert.equal(parseTask(entry(body), taskLogicalId(hex("7")), ORG), null);
  assert.equal(parseTask(entry(body), taskLogicalId(hex("d")), hex("8")), null);
  for (const bad of [{ ...body, state: "running" }, { ...body, title: "" }, { ...body, source: { ...body.source, run: { id: "x", state: 2 } } }, { ...body, source: { ...body.source, messageId: hex("7") } }, null])
    assert.equal(parseTask(entry(bad), taskLogicalId(hex("d")), ORG), null);
  assert.deepEqual(sortTasks([{ atMs: 3, body: { ...body, state: "done" } }, { atMs: 1, body }, { atMs: 2, body }] as Task[]).map((t) => t.atMs), [2, 1, 3]);
});

test("a task says what had already been done, and never offers to do it again", () => {
  assert.ok(ranText(run(2), zh).includes("不会再执行"));
  assert.ok(ranText(run(4), zh).includes("先核实"));
  assert.ok(ranText(null, zh).includes("还没有执行记录"));
});

test("a message that is a task already opens that one; when it cannot tell, it makes none", async () => {
  const draft = taskDraft(source(), run(2));
  const made: Task = { revision: "1", recordId: hex("4"), atMs: 1, writerHuman: hex("2"), body: newTask(draft.source, draft.text) };
  const app = { snapshot: { organization: { objectId: ORG }, agents: { value: [] } }, now: 2000, wallMs: 2000 } as any;
  const show = async (find: () => Promise<Task | null>) => {
    let tree!: ReactTestRenderer;
    await act(async () => {
      tree = create(h(LangProvider, { value: "zh" } as any, h(AppContext.Provider, { value: app }, h(NewTask, { draft, find, onSaved: () => {}, onCancel: () => {} }))));
    });
    return JSON.stringify(tree.toJSON());
  };
  const known = await show(async () => made);
  assert.ok(known.includes("已经是任务") && !known.includes("下一步"));
  const blind = await show(async () => {
    throw new Error("offline");
  });
  assert.ok(blind.includes("先不创建") && !blind.includes("下一步"));
  const fresh = await show(async () => null);
  assert.ok(fresh.includes("下一步：查看费用") && fresh.includes("不会发给 Agent"));
});

test("only an instance whose tools the Host checks is offered a conversation with permissions", () => {
  const agent = { runtime: "bounded-process-v1", control_confirmed: true, instance_id: `native-${"a".repeat(64)}` };
  assert.equal(talks(agent), true);
  assert.equal(talks({ ...agent, control_confirmed: false }), false);
  assert.equal(talks({ ...agent, runtime: "agent-manager-v1" }), false);
});
