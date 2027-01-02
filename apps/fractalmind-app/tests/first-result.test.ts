import test from "node:test";
import assert from "node:assert/strict";
import { createElement } from "react";
import { act, create, type ReactTestInstance } from "react-test-renderer";
import { acceptedResult, executableAgents, firstResult, goalStage } from "../src/v2/first-result";
import { decode, encode } from "../src/v2/snapshot-cache";
import { AppContext, type AppState } from "../src/v2/store";
import { okrLogicalId } from "../src/v2/pages/OkrNew";
import Workbench from "../src/v2/pages/Workbench";
import type { OkrSnapshot, OrganizationSnapshot } from "../src/domain";
import { accepted, agent, goal, hex, measured, member, metric, NOW, run, snapshot, verified } from "./helpers/org-fixture";

const result = (s: OrganizationSnapshot, reachable = true) => firstResult({ snapshot: s, now: NOW, reachable })!;
const stage = (row: OkrSnapshot) => goalStage(row, snapshot([row]), NOW, true);

test("only an Agent that can execute on a valid host counts as ready", () => {
  const ready = (agents: unknown[], over = {}) => executableAgents(snapshot([], { agents: { value: agents }, ...over }), NOW)?.length;
  assert.equal(ready([agent()]), 1);
  assert.equal(ready([agent({ runtime: "bounded-process-v1" })]), 1);
  assert.equal(ready([agent({ control_confirmed: false, runtime: "tmux-observe" })]), 0);
  assert.equal(ready([agent({ revoked: true })]), 0);
  // The host was revoked, expired, or joined again under another membership.
  const host = (m: unknown) => ({ hosts: { value: [{ address: member().host_address, history: [], current: { value: m } }] } });
  assert.equal(ready([agent()], host(null)), 0);
  assert.equal(ready([agent()], host(member({ expires_at_ms: "1" }))), 0);
  assert.equal(ready([agent()], host(member({ id: hex("9") }))), 0);
  assert.equal(ready([agent()], { bindings: { value: [{ id: hex("d"), revoked: true }] } }), 0);
  // An Agent of another, invalid host does not borrow the valid one.
  assert.equal(ready([agent({ host_address: hex("8"), membership_id: hex("7") })]), 0);
  // A host whose current membership was not read is unknown, not absent.
  const failed = { hosts: { value: [{ address: member().host_address, history: [], current: { value: null, failure: "x" } }] } };
  assert.equal(ready([agent()], failed), undefined);
});

test("nothing short of a person's acceptance is a first result", () => {
  const cases: [string, OkrSnapshot[], string, string | undefined][] = [
    ["no goal", [], "start", undefined],
    ["draft only", [goal({ state: 0, managed_agent: null })], "start", "draft"],
    ["assigned, not picked up (or only the Agent says so)", [goal()], "start", "assigned"],
    ["queued", [goal({}, [run(0, false)])], "start", "queued"],
    ["running", [goal({}, [run(1, false)])], "start", "running"],
    ["run succeeded without evidence", [goal({}, [run(2)])], "verify", "evidence"],
    ["outcome unknown", [goal({}, [run(4, false)])], "verify", "check"],
    ["measured, not verified", [goal({ metrics: [measured()] }, [run(2)])], "verify", "verify"],
    ["verified, waiting for a person", [goal({ metrics: [verified()], next_kr: "1" }, [run(2)])], "accept", "accept"],
    ["returned for more work", [goal({ state: 2, metrics: [measured()] }, [run(2)])], "start", "paused"],
    ["failed", [goal({}, [run(3)])], "start", "blocked"],
    ["achieved state without its records", [goal({ state: 3, metrics: [verified()], next_kr: "1" })], "verify", "check"],
    ["archived draft", [goal({ state: 4 })], "start", undefined],
  ];
  for (const [name, okrs, phase, at] of cases) {
    const r = result(snapshot(okrs));
    assert.equal(r.status, "open", name);
    assert.equal(r.phase, phase, name);
    assert.equal(r.goal?.stage, at, name);
  }
  assert.equal(stage(goal({ metrics: [measured({ current: "4" })] }, [run(2)])), "progress");
});

test("the goal nearest to acceptance leads, and a draft waits for setup", () => {
  const near = goal({ metrics: [measured()] }, [run(2)]);
  assert.equal(result(snapshot([goal({ state: 0 }), near, goal()])).goal?.id, near.okr.id);
  const noAgent = result(snapshot([goal({ state: 0 })], { agents: { value: [] } }));
  assert.deepEqual([noAgent.phase, noAgent.agent], ["prepare", false]);
});

test("an accepted result is rebuilt from history", () => {
  assert.equal(result(snapshot([accepted()])).status, "done");
  const archived = snapshot([accepted({ state: 4 })]);
  assert.equal(result(archived).status, "done");
  // From the chain alone: no cache involved, and a cached copy agrees.
  assert.equal(result(decode(encode(archived))).status, "done");
  // Later host or Agent changes, or a lost connection, do not undo it.
  assert.equal(result(snapshot([accepted()], { agents: { value: [] }, hosts: { value: [] } }), false).status, "done");
  assert.equal(acceptedResult(accepted({ metrics: [verified(), measured()] }).okr), false);
  assert.equal(acceptedResult(accepted({ metrics: [metric({ verified: true })] }).okr), false);
});

test("failed reads are to be checked, never a new user", () => {
  assert.equal(result(snapshot(null)).status, "unverified");
  assert.equal(result(snapshot([], { hosts: { value: null } })).status, "unverified");
  assert.equal(result(snapshot([], { agents: { value: null } })).status, "unverified");
  assert.equal(result(snapshot([goal()]), false).status, "unverified");
  assert.equal(firstResult({ snapshot: null, now: NOW, reachable: true }), null);
});

test("samples and other organizations never complete the first result", () => {
  const sample = accepted({ logical_id: okrLogicalId({ logicalId: "00000000-0000-4000-8000-000000000001", sample: true }) });
  const r = result(snapshot([sample]));
  assert.deepEqual([r.status, r.phase, r.samples], ["open", "start", { total: 1, accepted: 1 }]);
  assert.equal(result(snapshot([accepted({ org_id: hex("f") })])).status, "open");
  assert.equal(okrLogicalId({ logicalId: "x" }), "x");
});

const text = (node: ReactTestInstance | string): string =>
  typeof node === "string" ? node : node.children.map(text).join("");
function workbench(ctx: test.TestContext, s: OrganizationSnapshot, reachable = true) {
  const location = { hash: "" };
  const before = Object.getOwnPropertyDescriptor(globalThis, "location");
  Object.defineProperty(globalThis, "location", { configurable: true, value: location });
  const app = {
    snapshot: s,
    reachable,
    now: NOW,
    wallMs: Number(NOW),
    okrTexts: new Map(),
    deviceProfile: "test",
  } as unknown as AppState;
  let view!: ReturnType<typeof create>;
  act(() => {
    view = create(createElement(AppContext.Provider, { value: app }, createElement(Workbench)));
  });
  ctx.after(() => {
    act(() => view.unmount());
    if (before) Object.defineProperty(globalThis, "location", before);
    else delete (globalThis as { location?: unknown }).location;
  });
  const guide = () => view.root.findAllByProps({ "aria-label": "第一个成果" })[0];
  return {
    location,
    guide,
    all: () => text(view.root),
    step: () => text(guide().findByProps({ "aria-current": "step" })),
    click(label: string) {
      const b = guide().findAllByType("button").find((x) => text(x) === label);
      assert.ok(b && !b.props.disabled, label);
      act(() => b.props.onClick());
    },
  };
}

test("the workbench leads from a draft to acceptance, one goal all the way", (ctx) => {
  const draft = goal({ state: 0 });
  const a = workbench(ctx, snapshot([draft]));
  assert.equal(a.step(), "开始工作");
  a.click("去分配");
  assert.equal(a.location.hash, `#/okrs/${draft.okr.id}`);

  // An active goal keeps the guide and its own card; it is not asked to
  // create another goal.
  const ready = goal({ metrics: [verified()], next_kr: "1" }, [run(2)]);
  const b = workbench(ctx, snapshot([ready]));
  assert.equal(b.step(), "待你验收");
  assert.match(b.all(), /进行中的目标/);
  assert.doesNotMatch(text(b.guide()), /创建第一个 OKR/);
  b.click("去验收");
  assert.equal(b.location.hash, `#/okrs/${ready.okr.id}`);

  const c = workbench(ctx, snapshot([accepted()]));
  assert.equal(c.guide(), undefined);
});

test("the workbench says what it could not read, and counts samples apart", (ctx) => {
  const a = workbench(ctx, snapshot(null));
  assert.match(text(a.guide()), /待核对/);
  assert.doesNotMatch(text(a.guide()), /设为执行主机/);
  const sample = accepted({ logical_id: "sample-00000000-0000-4000-8000-000000000001" });
  const b = workbench(ctx, snapshot([sample]));
  assert.match(text(b.guide()), /示例另计：1\/1 个已验收，不算真实成果/);
  assert.match(text(b.guide()), /创建第一个 OKR/);
});
