import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { inbox, type Todo, type Work } from "../src/v2/inbox";
import { PROGRESS_ASK, type AgentReport, type RequestKind } from "../src/run-receipts";
import { AppContext } from "../src/v2/store";
import { LangProvider } from "../src/v2/ui";
import { TodoList } from "../src/v2/todo-card";
import { projectOverview } from "../src/v2/projects";
import { assertSameGoal, loadDraft, saveDraft } from "../src/v2/receipts";
import { instructAgent } from "../src/okr-delivery";
import { agent, goal, hex, measured, member, NOW, ORG, run, snapshot, verified } from "./helpers/org-fixture";

const T0 = 900_000;
const at = (n: number) => T0 + n * 60_000;
const id = (c: string) => c.repeat(32);
const ME = hex("7");
const mine = (over: Record<string, unknown> = {}, runs?: any) => goal({ owner_human: ME, workspace_hash: Array(32).fill(1), ...over }, runs);
const ask = (rid: string, okrId: string, minute: number, kind: RequestKind = "goal", over: object = {}) => ({ id: rid, kind, okrId, agreementVersion: "1", summary: "", sentAtMs: at(minute), notified: true as boolean | null, ...over });
const said = (rid: string, state: any, minute: number, note = "", files: string[] = []) => ({ line: minute, request: rid, state, atMs: at(minute), note, files: files.map((path) => ({ path, present: true })) });
const report = (requests: any[], receipts: any[] = [], over: Partial<AgentReport> = {}): AgentReport => ({ checkedAtMs: at(30), sessionRunning: true, requests, receipts, ...over });
const view = (rows: any[], reports: [string, AgentReport | null][] = [], over: Record<string, unknown> = {}) =>
  ({
    snapshot: snapshot(rows),
    now: NOW,
    reachable: true,
    deviceProfile: "d",
    permission: { read: true, approve: true, operate: true },
    profile: { humanId: ME },
    okrTexts: new Map(),
    work: { reports: new Map(reports), decidedAtMs: new Map(), approvals: { rows: [], unavailableAgents: [], loadedAtMs: 1 } } as Work,
    ...over,
  }) as any;
const brief = (app: any) => inbox(app).items.map((i) => [i.kind, i.reasons.join("+")]);

test("four kinds of waiting stay apart, and one matter is one entry", () => {
  const a = mine(),
    b = mine(),
    c = mine({ metrics: [measured()] }, [run(2)]),
    d = mine({}, [run(4, false)]);
  const app = view(
    [a, b, c, d],
    [
      [a.okr.id, report([ask(id("a"), a.okr.id, 1)], [said(id("a"), "waiting_input", 5, "用哪个分支？")])],
      [b.okr.id, report([ask(id("b"), b.okr.id, 1)], [said(id("b"), "waiting_approval", 6, "要安装一个依赖")])],
      // The chain awaits verification and the Agent says it is done: one result.
      [c.okr.id, report([ask(id("c"), c.okr.id, 1)], [said(id("c"), "done", 7, "完成", ["out.md"])])],
    ],
  );
  const items = inbox(app).items;
  assert.deepEqual(items.map((i) => [i.kind, i.reasons]), [
    ["approve", ["action"]],
    ["answer", ["input"]],
    ["recover", ["unknown"]],
    ["accept", ["verify", "claimed"]],
  ]);
  assert.equal(new Set(items.map((i) => i.key)).size, 4);
  const answer = items.find((i) => i.kind === "answer")!;
  assert.deepEqual([answer.note, answer.to, answer.fact, answer.basis.request, answer.hostName, answer.ownerHuman], ["用哪个分支？", `okrs/${a.okr.id}/agent`, { atMs: at(5), source: "agent" }, id("a"), "mac-mini", ME]);
  assert.equal(items.at(-1)!.to, `okrs/${c.okr.id}/actions`);
  // The project counts the same entries.
  const o = projectOverview(app.snapshot, NOW, true, inbox(app));
  assert.deepEqual(new Set(o.projects.flatMap((p) => p.decisions!)), new Set(items.map((i) => i.key)));
  // The same facts read twice, or after a restart, are the same entries.
  assert.deepEqual(inbox(structuredClone(app)).items.map((i) => i.key), items.map((i) => i.key));
});

test("an entry goes once it was dealt with, and a question about progress does not deal with it", () => {
  const g = mine();
  const asked = [said(id("a"), "waiting_input", 5, "用哪个分支？")];
  const first = ask(id("a"), g.okr.id, 1);
  const after = (extra: any[], receipts = asked) => brief(view([g], [[g.okr.id, report([first, ...extra], receipts)]]));
  assert.deepEqual(after([]), [["answer", "input"]]);
  assert.deepEqual(after([ask(id("e"), g.okr.id, 25, "instruction", { summary: PROGRESS_ASK })]), [["answer", "input"]]);
  // Written to the Home but never typed in: still unanswered, and a problem.
  assert.deepEqual(after([ask(id("e"), g.okr.id, 8, "instruction", { notified: false })]).sort(), [["answer", "input"], ["recover", "not_told"]]);
  assert.deepEqual(after([ask(id("e"), g.okr.id, 25, "instruction")]), []);
  // It went on by itself.
  assert.deepEqual(after([], [...asked, said(id("a"), "progress", 9, "用了 main")]), []);

  // A diagnosis: decided on any device, by the chain's record of it.
  const d = mine();
  const done = report([ask(id("d"), d.okr.id, 1)], [said(id("d"), "done", 10, "交了", [`.fractalmind/reports/${id("d")}.json`])]);
  const texts = new Map([[d.okr.id, { objective: "https://github.com/a/b/pull/1" }]]);
  const pending = view([d], [[d.okr.id, done]], { okrTexts: texts });
  assert.deepEqual(brief(pending), [["accept", "report"]]);
  assert.equal(inbox(pending).items[0].to, `okrs/${d.okr.id}/diagnosis`);
  const decided = (minute: number) => ({ ...pending, work: { ...pending.work, decidedAtMs: new Map([[d.okr.id, at(minute)]]) } });
  assert.deepEqual(brief(decided(12)), []);
  assert.deepEqual(brief(decided(9)), [["accept", "report"]]);
});

test("what went wrong is told apart, and nothing unknown reads as nothing to do", () => {
  const g = mine();
  const one = (r: AgentReport | null) => brief(view([g], [[g.okr.id, r]]));
  const first = ask(id("a"), g.okr.id, 1);
  assert.deepEqual(one(report([{ ...first, notified: false }])), [["recover", "not_told"]]);
  assert.deepEqual(one(report([first])), [["recover", "no_answer"]]);
  assert.deepEqual(one(report([first], [], { checkedAtMs: at(5) })), []);
  assert.deepEqual(one(report([first], [said(id("a"), "progress", 3)], { sessionRunning: false })), [["recover", "session_gone"]]);
  assert.deepEqual(one(report([first], [said(id("a"), "done", 3)])), [["recover", "contradiction"]]);
  // A delivery of an earlier agreement asks for nothing any more.
  assert.deepEqual(one(report([{ ...first, agreementVersion: "0" }], [said(id("a"), "waiting_input", 3, "?")])), []);
  const lost = inbox(view([g], [[g.okr.id, null]]));
  assert.deepEqual([lost.items.length, lost.partial], [0, true]);
  const queue = inbox(view([g], [], { work: { reports: new Map(), decidedAtMs: new Map(), approvals: null } }));
  assert.equal(queue.partial, true);
  assert.equal(inbox(view([g], [], { reachable: false })).unavailable, "connection");
  assert.equal(inbox({ ...view([g]), snapshot: snapshot(null) }).unavailable, "okrs");
});

test("another organization, a withdrawn grant or someone else's goal cannot be acted on", () => {
  const g = mine({ metrics: [verified()], next_kr: "1" }, [run(2)]);
  const app = view([g]);
  assert.deepEqual(inbox(app).items.map((i) => i.blocked), [null]);
  assert.equal(inbox({ ...app, permission: { approve: false, operate: true } }).items[0].blocked, "no_grant");
  assert.equal(inbox({ ...app, permission: null }).items[0].blocked, "no_grant");
  assert.equal(inbox({ ...app, profile: { humanId: hex("8") } }).items[0].blocked, "not_owner");
  const other = { ...app, snapshot: { ...app.snapshot, organization: { ...app.snapshot.organization, objectId: hex("f") } } };
  assert.deepEqual(inbox(other).items, []);

  const row = (over: Record<string, unknown> = {}) =>
    ({
      managed: agent(),
      permission: { version: "1", revoked: false, managed_version: "1", membership_id: hex("c"), expires_at_ms: "9000000" },
      message: { id: hex("5"), org_id: ORG, human_id: ME, permission_version: "1", managed_version: "1", expires_at_ms: "9000000", created_at_ms: "900000" },
      approval: { id: hex("6"), state: 0, expires_at_ms: "9000000" },
      executionId: null,
      run: { value: null },
      ...over,
    }) as any;
  const signed = (rows: any[], over: Record<string, unknown> = {}) => inbox(view([], [], { work: { reports: new Map(), decidedAtMs: new Map(), approvals: { rows, unavailableAgents: [], loadedAtMs: 1 } }, ...over })).items;
  assert.deepEqual(signed([row()]).map((i) => [i.key, i.kind, i.blocked, i.to]), [[`approval:${hex("6")}`, "approve", null, "governance"]]);
  // Decided on another device, or used up: gone after the next read.
  assert.deepEqual(signed([row({ approval: { id: hex("6"), state: 2, expires_at_ms: "9000000" } })]), []);
  const gone = { ...snapshot([]), memberships: { value: [member({ revoked: true })] } };
  assert.equal(signed([row()], { snapshot: gone })[0].blocked, "revoked");
});

test("nothing is sent for a goal that changed, and the same text twice is one instruction", async () => {
  const shown = { agreement_version: "2", managed_agent: hex("e") };
  const now = (over: object = {}) => async () => ({ state: 1, agreement_version: "2", managed_agent: hex("e"), ...over });
  await assertSameGoal(now(), shown);
  for (const over of [{ state: 2 }, { agreement_version: "3" }, { managed_agent: hex("1") }]) await assert.rejects(assertSameGoal(now(over), shown), { message: "stale_goal" });
  await assert.rejects(assertSameGoal(async () => Promise.reject(new Error("offline")), shown), /offline/);

  const kept = new Map<string, string>();
  const store = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) };
  saveDraft(ORG, "g", { id: id("a"), text: "用 main" }, store);
  assert.deepEqual(loadDraft(ORG, "g", store), { id: id("a"), text: "用 main" });
  assert.equal(loadDraft(hex("f"), "g", store), null);
  const ids: string[] = [];
  const native = async (_c: string, a: any) => (ids.push(a.request.id), true);
  for (let i = 0; i < 2; i++) await instructAgent({ okrId: hex("9"), agreementVersion: "2", home: "/h", agent: "main", text: "用 main", requestId: loadDraft(ORG, "g", store)!.id, native });
  assert.deepEqual(ids, [id("a"), id("a")]);
  saveDraft(ORG, "g", { id: id("b"), text: "" }, store);
  assert.equal(loadDraft(ORG, "g", store), null);
});

test("all four kinds on one screen: why, who, when, where, and one way on", async () => {
  const long = "很长".repeat(200);
  const rows = [mine(), mine(), mine({ metrics: [measured()] }, [run(2)]), mine({}, [run(4, false)])];
  const [a, b] = rows;
  const app = {
    ...view(rows, [
      [a.okr.id, report([ask(id("a"), a.okr.id, 1)], [said(id("a"), "waiting_input", 5, long)])],
      [b.okr.id, report([ask(id("b"), b.okr.id, 1)], [said(id("b"), "waiting_approval", 6, "要安装一个依赖")])],
    ]),
    wallMs: Date.now(),
    device: { session: { state: "locked" } },
  };
  const draw = async (props: object, value = app) => {
    let r: any;
    await act(async () => {
      r = create(h(AppContext.Provider, { value }, h(LangProvider, { value: "zh" }, h(TodoList, props))));
    });
    return r;
  };
  const r = await draw({});
  const text = JSON.stringify(r.toJSON());
  for (const w of ["待你回答", "待你授权", "待你验收", "异常，先核对", "Agent 说：", "Test", "mac-mini", "工作区", "负责人", "最后事实", "（Agent 声明）", "去回答", "去授权", "去验收", "去核对"]) assert.ok(text.includes(w), w);
  const cards = r.root.findAllByType("article");
  assert.equal(cards.length, 4);
  assert.deepEqual(cards.map((c: any) => c.props["data-key"]), inbox(app).items.map((i: Todo) => i.key));
  // One action per card, and long words wrap inside it.
  for (const c of cards) assert.equal(c.findAllByType("button").length, 1);
  assert.ok(r.root.findAll((n: any) => n.type === "div" && String(n.props.className).includes("todo-note")).length === 2);
  assert.ok(JSON.stringify((await draw({ limit: 2 })).toJSON()).includes("还有 "));
  const view_only = JSON.stringify((await draw({}, { ...app, permission: null })).toJSON());
  assert.ok(view_only.includes("本设备没有所需权限") && !view_only.includes("去授权"));
  assert.ok(JSON.stringify((await draw({}, { ...app, reachable: false })).toJSON()).includes("待决定事项未知"));
});
