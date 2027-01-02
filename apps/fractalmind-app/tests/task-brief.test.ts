import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { act, create, type ReactTestRenderer } from "react-test-renderer";
import {
  applyReading,
  briefGaps,
  briefId,
  dropBrief,
  listBriefs,
  loadBrief,
  moveBrief,
  newBrief,
  nextAttempt,
  openBrief,
  parseQuickTask,
  updateBrief,
  type BriefForm,
  type PrReading,
} from "../src/v2/task-brief";
import OkrNew, { blank, draftInput, problems } from "../src/v2/pages/OkrNew";
import { QuickTask } from "../src/v2/quick-task";
import { projectOverview } from "../src/v2/projects";
import { normalizeDraft } from "../src/okr-draft";
import { ENFORCED_READ_ONLY } from "../src/enforcement";
import { Btn } from "../src/v2/ui";
import { AppContext } from "../src/v2/store";
import { agent, goal, hex, NOW, ORG, snapshot } from "./helpers/org-fixture";

const t = (zh: string) => zh;
const PR = { owner: "acme", repo: "web", number: 12 };
const LINK = "https://github.com/acme/web/pull/12";
const ASK = "查清这条 PR 为什么红了，先别改代码";
function memory() {
  const m = new Map<string, string>();
  return {
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    removeItem: (k: string) => void m.delete(k),
    key: (i: number) => [...m.keys()][i] ?? null,
    get length() {
      return m.size;
    },
  };
}
// Fixed samples of what a reader would return; no network in these tests.
const SHA = "1".repeat(40);
const read = (checks: [string, boolean][], headSha = SHA): PrReading => ({ state: "ok", headSha, checks: checks.map(([name, failed]) => ({ name, failed })) });
async function candidate(over: Parameters<typeof openBrief>[0] | object = {}, store = memory()) {
  const { id } = await openBrief({ organizationId: ORG, project: null, pr: PR, request: ASK, ...over }, blank(), t, store);
  return loadBrief(ORG, id, store)!;
}

test("one link and one sentence, in either order, and nothing guessed", () => {
  const ok = { pr: PR, request: ASK };
  assert.deepEqual(parseQuickTask(`${LINK} ${ASK}`), ok);
  assert.deepEqual(parseQuickTask(`${ASK}：${LINK}/checks?check_run_id=9。`), ok);
  assert.deepEqual(parseQuickTask(`${LINK}\n${LINK}/files ${ASK}`), ok);
  assert.deepEqual(parseQuickTask(ASK), { error: "no_link" });
  assert.deepEqual(parseQuickTask(LINK), { error: "no_request" });
  assert.deepEqual(parseQuickTask(`${LINK} https://github.com/acme/web/pull/13 x`), { error: "several_links" });
  assert.deepEqual(parseQuickTask(`${LINK} ${"长".repeat(200)}`), { error: "too_long" });
  for (const bad of ["http://github.com/acme/web/pull/12 x", "https://github.com.evil.io/acme/web/pull/12 x", "https://github.com/acme/../pull/12 x", "https://github.com/acme/web/issues/12 x"])
    assert.deepEqual(parseQuickTask(bad), { error: "no_link" }, bad);
});

test("the candidate names a failure point, evidence and unproven causes, and only reads", async () => {
  // A sentence that asks for more does not get more.
  for (const request of [ASK, "修好并合并这个 PR"]) {
    const f = await candidate({ request });
    assert.deepEqual(problems(f), {});
    const spec = normalizeDraft(draftInput(f, t));
    assert.match(spec.objective, /acme\/web\/pull\/12/);
    assert.match(spec.successCriteria, /定位至少 1 个失败点/);
    assert.match(spec.successCriteria, /原始依据/);
    assert.match(spec.successCriteria, /未证实/);
    assert.ok(spec.constraints.prohibitedActions.includes(ENFORCED_READ_ONLY));
    assert.ok(spec.constraints.prohibitedActions.some((p) => p.includes("推送代码")));
    assert.ok(spec.constraints.prohibitedActions.some((p) => p.includes("合并")));
    assert.equal(f.agentId, "");
  }
  // The longest accepted sentence still fits the signed record.
  const long = { owner: "a".repeat(39), repo: "r".repeat(100), number: 999999999 };
  const id = await briefId(ORG, long);
  const f = newBrief(blank(), id, { template: "github-pr-diagnosis", organizationId: ORG, project: null, request: "长".repeat(80), pr: long, attempt: 1, reading: null, checks: [] }, t);
  normalizeDraft(draftInput(f, t));
});

test("each missing piece has its own next step", async () => {
  const f = await candidate({ project: undefined });
  assert.deepEqual(briefGaps(f.brief), ["project", "name_check"]);
  const placed = moveBrief(f, null, blank(), t);
  const after = (r: PrReading) => applyReading(placed, r, t).form;
  assert.deepEqual(briefGaps(after({ state: "no_access" }).brief), ["no_access"]);
  assert.deepEqual(briefGaps(after(read([["build", false]])).brief), ["no_failures"]);
  // One failure is the obvious choice; several are the person's.
  const one = after(read([["build", true], ["lint", false]]));
  assert.deepEqual(one.brief.checks, ["build"]);
  assert.deepEqual(briefGaps(one.brief), []);
  assert.match(one.criteria[0], /111111111111.*build/);
  const several = after(read([["build", true], ["lint", true]]));
  assert.deepEqual(briefGaps(several.brief), ["choose_check"]);
  assert.deepEqual(briefGaps(updateBrief(several, { checks: ["lint"] }, t).brief), []);
});

test("edits survive, a new commit clears old choices, another project starts over", async () => {
  let f = await candidate({ project: "p/1" });
  f = { ...f, objective: "我自己写的目标", days: "3" } as BriefForm;
  f = applyReading(f, read([["build", true]]), t).form;
  assert.equal(f.objective, "我自己写的目标");
  assert.match(f.criteria[0], /build/);
  const same = applyReading(f, read([["build", true]]), t);
  assert.equal(same.newCommit, false);
  const next = applyReading(f, read([["build", true], ["lint", true]], "2".repeat(40)), t);
  assert.equal(next.newCommit, true);
  assert.deepEqual(next.form.brief.checks, []);
  assert.match(next.form.criteria[0], /222222222222/);
  assert.equal(next.form.days, "3");
  const moved = moveBrief({ ...f, agentId: hex("e"), paths: "secret" }, "p/2", blank(), t);
  assert.equal(moved.brief.project, "p/2");
  assert.equal(moved.brief.reading, null);
  assert.deepEqual([moved.agentId, moved.paths, moved.brief.checks.length], ["", ".", 0]);
  assert.ok(!JSON.stringify(moved).includes("build"));
  assert.match(moved.objective, /acme\/web\/pull\/12/);
  assert.equal(moved.logicalId, f.logicalId);
});

test("the same source is one candidate and one goal; organizations stay apart", async () => {
  const store = memory();
  const first = await openBrief({ organizationId: ORG, project: null, pr: PR, request: ASK }, blank(), t, store);
  const again = await openBrief({ organizationId: ORG, project: "p/1", pr: { ...PR, owner: "Acme" }, request: "别的说法" }, blank(), t, store);
  assert.deepEqual(again, { id: first.id, existed: true });
  assert.equal(loadBrief(ORG, first.id, store)!.brief.request, ASK);
  assert.match(first.id, /^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  const other = await openBrief({ organizationId: hex("f"), project: null, pr: PR, request: ASK }, blank(), t, store);
  assert.notEqual(other.id, first.id);
  assert.equal(listBriefs(ORG, store).length, 1);
  assert.equal(loadBrief(hex("f"), first.id, store), null);
  // After signing, a second goal takes its own number.
  assert.equal(await nextAttempt([goal({ logical_id: first.id })], ORG, PR), 2);
  dropBrief(loadBrief(ORG, first.id, store)!, store);
  assert.equal(listBriefs(ORG, store).length, 0);
});

test("from a project to the card, all fields and back, with nothing called", async () => {
  const g = globalThis as any;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.localStorage = memory();
  g.location = { hash: "" };
  let calls = 0;
  g.window = { __TAURI_INTERNALS__: { invoke: async () => (calls++, null) } };
  const s = snapshot([goal({ state: 0, managed_agent: null, membership_id: null, workspace_hash: [] })]);
  const project = projectOverview(s, NOW, true).projects[0].key;
  const app = { snapshot: s, now: NOW, reachable: true, deviceProfile: null, permission: null, okrTexts: new Map(), refresh() {} } as any;
  const render = async (el: any, value = app) => {
    let r!: ReactTestRenderer;
    await act(async () => void (r = create(h(AppContext.Provider, { value }, el))));
    return r;
  };
  const press = (r: ReactTestRenderer, words: string) =>
    act(async () => r.root.findAllByType(Btn).find((b) => b.props.label === words)!.props.onClick());

  const quick = await render(h(QuickTask, { project }));
  await act(async () => quick.root.findByProps({ id: "q-task" }).props.onChange({ target: { value: `${LINK} ${ASK}` } }));
  await press(quick, "生成候选");
  // The goal ID is a digest, computed outside this thread.
  await act(async () => {
    for (let i = 0; i < 400 && !g.location.hash; i++) await new Promise((r) => setTimeout(r, 5));
  });
  const id = g.location.hash.split("/").at(-1);
  assert.match(g.location.hash, /^#\/okrs\/new\//);

  // The candidate is listed, but not on a device that may not read.
  assert.ok(JSON.stringify((await render(h(QuickTask, { project }))).toJSON()).includes(ASK));
  assert.equal((await render(h(QuickTask, { project }), { ...app, deviceProfile: "d", permission: null })).toJSON(), null);

  const page = await render(h(OkrNew, { id }));
  assert.equal(page.root.findByProps({ id: "b-project" }).props.value, project);
  assert.ok(JSON.stringify(page.toJSON()).includes("填写要查的检查名称"));
  await act(async () => page.root.findByProps({ id: "b-check" }).props.onChange({ target: { value: "build" } }));
  await act(async () => page.root.findByProps({ id: "b-agent" }).props.onChange({ target: { value: agent().id } }));
  await act(async () => page.root.findByProps({ id: "b-goal" }).props.onChange({ target: { value: "只看构建" } }));
  // This Agent cannot enforce read-only, so the button only saves a draft.
  assert.ok(JSON.stringify(page.toJSON()).includes("保存为草稿"));
  await press(page, "详细模式");
  assert.equal(page.root.findByProps({ id: "w-title" }).props.value, "只看构建");
  await act(async () => page.root.findByProps({ id: "w-title" }).props.onChange({ target: { value: "只看构建和测试" } }));
  await press(page, "回到确认卡");
  assert.equal(page.root.findByProps({ id: "b-goal" }).props.value, "只看构建和测试");
  assert.equal(page.root.findByProps({ id: "b-check" }).props.value, "build");
  assert.equal(page.root.findByProps({ id: "b-agent" }).props.value, agent().id);

  // Reopened after a restart it is the same; another organization sees nothing.
  const restarted = await render(h(OkrNew, { id }));
  assert.equal(restarted.root.findByProps({ id: "b-goal" }).props.value, "只看构建和测试");
  const elsewhere = { ...s, organization: { ...s.organization, objectId: hex("f") } };
  const other = await render(h(OkrNew, { id }), { ...app, snapshot: elsewhere });
  assert.ok(JSON.stringify(other.toJSON()).includes("不在当前组织"));
  // Once signed, the same candidate leads to its goal.
  const done = goal({ logical_id: id });
  const signed = await render(h(OkrNew, { id }), { ...app, snapshot: snapshot([done]) });
  assert.ok(JSON.stringify(signed.toJSON()).includes("已经有一个目标"));
  await press(signed, "打开这个目标");
  assert.equal(g.location.hash, `#/okrs/${done.okr.id}`);
  await press(restarted, "删除候选");
  assert.equal(listBriefs(ORG, g.localStorage).length, 0);
  assert.equal(calls, 0);
});
