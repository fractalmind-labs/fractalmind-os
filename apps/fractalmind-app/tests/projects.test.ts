import test from "node:test";
import assert from "node:assert/strict";
import { createElement } from "react";
import { act, create, type ReactTestInstance } from "react-test-renderer";
import { projectFromRoute, projectOverview, projectRoute } from "../src/v2/projects";
import { decisionFacts } from "../src/v2-model";
import { decode, encode } from "../src/v2/snapshot-cache";
import { AppContext, type AppState } from "../src/v2/store";
import { parseRoute } from "../src/v2/router";
import ProjectPage, { ProjectsSection } from "../src/v2/pages/Projects";
import type { OkrSnapshot, OrganizationSnapshot } from "../src/domain";
import { agent, goal, hex, measured, member, NOW, ORG, run, snapshot } from "./helpers/org-fixture";

// Two hosts with the same repository path and the same Agent name.
const SAME = Array(32).fill(1);
const A = member({ name: "mac" });
const B = member({ id: hex("21"), host_address: hex("22"), name: "linux" });
const agentA = agent();
const agentB = agent({ id: hex("23"), membership_id: B.id, host_address: B.host_address });
const on = (m: typeof A, a: typeof agentA, over = {}, runs: Parameters<typeof goal>[1] = []) =>
  goal({ membership_id: m.id, managed_agent: a.id, workspace_hash: SAME, ...over }, runs);
const host = (m: typeof A, current: unknown = { value: m }) => ({ address: m.host_address, history: [m], current });
function two(okrs: OkrSnapshot[] | null, over: Record<string, unknown> = {}) {
  return snapshot(okrs, {
    memberships: { value: [A, B] },
    agents: { value: [agentA, agentB] },
    hosts: { value: [host(A), host(B)] },
    ...over,
  });
}
const overview = (s: OrganizationSnapshot, reachable = true) => projectOverview(s, NOW, reachable);

test("same repository and Agent names on two hosts are two projects", () => {
  const a = on(A, agentA),
    b = on(B, agentB, { metrics: [measured()] }, [run(2)]);
  const o = overview(two([a, b]));
  assert.equal(o.projects.length, 2);
  const byHost = new Map(o.projects.map((p) => [p.host, p]));
  assert.deepEqual(byHost.get(A.host_address)!.goals, [a]);
  assert.deepEqual(byHost.get(B.host_address)!.goals, [b]);
  assert.equal(byHost.get(B.host_address)!.owner?.id, agentB.id);
  // The one that waits for a person comes first.
  assert.equal(o.projects[0].host, B.host_address);
});

test("the overview adds up to the detail, each goal once", () => {
  const rows = [
    on(A, agentA, { metrics: [measured()] }, [run(2)]),
    on(A, agentA, { state: 2 }),
    on(B, agentB, {}, [run(3)]),
    goal({ state: 0, workspace_hash: [], membership_id: null, managed_agent: null }),
  ];
  const s = two(rows);
  const o = overview(s);
  const listed = [...o.projects.flatMap((p) => p.goals), ...o.unassigned].map((r) => r.okr.id);
  assert.deepEqual([...listed].sort(), rows.map((r) => r.okr.id).sort());
  const counted = o.projects.reduce((n, p) => n + p.decisions!.length, 0) + o.unassignedDecisions!;
  assert.equal(counted, decisionFacts(s, NOW, true).items.length);
  assert.deepEqual(o.unassigned, [rows[3]]);
  // A cached copy rebuilds the same projects.
  assert.deepEqual(overview(decode(encode(s))).projects.map((p) => p.key), o.projects.map((p) => p.key));
});

test("a goal without a recorded workspace or host is never guessed into one", () => {
  const noHost = on(A, agentA, { membership_id: hex("77") });
  const noWorkspace = on(A, agentA, { workspace_hash: [] });
  const o = overview(two([noHost, noWorkspace]));
  assert.equal(o.unassigned.length, 2);
  assert.ok(o.projects.every((p) => !p.goals.length));
});

test("one unreadable or invalid project does not block another", () => {
  const a = on(A, agentA);
  a.executions = { value: null, failure: "rpc" };
  const b = on(B, agentB);
  b.observations = { value: [{ recorded_at_ms: "800000" }] as never };
  const o = overview(two([a, b], { hosts: { value: [host(A, { value: null, failure: "rpc" }), host(B)] } }));
  const pa = o.projects.find((p) => p.host === A.host_address)!,
    pb = o.projects.find((p) => p.host === B.host_address)!;
  assert.deepEqual([pa.hostState, pa.incomplete, pa.progressAtMs], ["unknown", 1, null]);
  assert.deepEqual([pb.hostState, pb.incomplete, pb.progressAtMs], ["valid", 0, 800000]);
  // Offline: decisions are unknown, not zero. A failed section is named.
  assert.ok(overview(two([a, b]), false).projects.every((p) => p.decisions === null));
  assert.deepEqual(overview(two(null)).missing, ["okrs"]);
});

test("records of another organization never appear", () => {
  const other = on(A, agentA, { org_id: hex("f") });
  const o = overview(two([other], { agents: { value: [agent({ org_id: hex("f") })] } }));
  assert.deepEqual([o.projects.length, o.unassigned.length], [0, 0]);
});

const text = (node: ReactTestInstance | string): string => (typeof node === "string" ? node : node.children.map(text).join(""));
function render(ctx: test.TestContext, element: React.ReactElement, over: Partial<AppState>) {
  const location = { hash: "" };
  const before = Object.getOwnPropertyDescriptor(globalThis, "location");
  Object.defineProperty(globalThis, "location", { configurable: true, value: location });
  const base = { reachable: true, now: NOW, wallMs: Number(NOW), okrTexts: new Map(), deviceProfile: null, permission: null };
  const tree = (o: Partial<AppState>) =>
    createElement(AppContext.Provider, { value: { ...base, ...over, ...o } as unknown as AppState }, element);
  let view!: ReturnType<typeof create>;
  act(() => {
    view = create(tree({}));
  });
  ctx.after(() => {
    act(() => view.unmount());
    if (before) Object.defineProperty(globalThis, "location", before);
    else delete (globalThis as { location?: unknown }).location;
  });
  return { view, location, all: () => view.root.children.map(text).join(""), update: (o: Partial<AppState>) => act(() => view.update(tree(o))) };
}

test("cards enter the project, and the filter narrows to one", (ctx) => {
  const a = on(A, agentA),
    b = on(B, agentB);
  const f = render(ctx, createElement(ProjectsSection), {
    snapshot: two([a, b]),
    okrTexts: new Map([[a.okr.id, { objective: "Goal A" }], [b.okr.id, { objective: "Goal B" }]]) as never,
  });
  const cards = () => f.view.root.findAllByProps({ role: "link" });
  assert.equal(cards().length, 2);
  const key = projectRoute({ organizationId: ORG, host: B.host_address, workspace: "01".repeat(32) }).slice("projects/".length);
  act(() => f.view.root.findByType("select").props.onChange({ target: { value: key } }));
  assert.equal(cards().length, 1);
  assert.match(f.all(), /Goal B/);
  act(() => cards()[0].props.onClick());
  assert.equal(f.location.hash, `#/projects/${key}`);
});

test("losing the grant or switching organization leaves no title or count", (ctx) => {
  const a = on(A, agentA, { metrics: [measured()] }, [run(2)]);
  const s = two([a]);
  const texts = new Map([[a.okr.id, { objective: "Private goal" }]]) as never;
  const permission = { read: true, operate: true, approve: true, manageHosts: true, expiresAtMs: null };
  const route = parseRoute(`#/${projectRoute({ organizationId: ORG, host: A.host_address, workspace: "01".repeat(32) })}`);
  assert.ok(projectFromRoute(route.parts));
  const page = render(ctx, createElement(ProjectPage, { route }), { snapshot: s, okrTexts: texts, deviceProfile: "d", permission });
  assert.match(page.all(), /Private goal/);
  page.update({ permission: { ...permission, read: false } });
  assert.doesNotMatch(page.all(), /Private goal|待决定/);
  page.update({ permission: null });
  assert.doesNotMatch(page.all(), /Private goal/);
  // The same host and workspace under another organization is not this project.
  const other = two([on(A, agentA, { org_id: hex("f") })], {
    organization: { objectId: hex("f"), name: "Other", isActive: true },
    agents: { value: [agent({ org_id: hex("f") })] },
  });
  page.update({ snapshot: other });
  assert.match(page.all(), /该项目不在当前组织/);
  const section = render(ctx, createElement(ProjectsSection), { snapshot: s, okrTexts: texts, deviceProfile: "d", permission: null });
  assert.equal(section.view.toJSON(), null);
});
