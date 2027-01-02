import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { directRequestHash, executionBoundaryHash } from "@fractalmind-labs/fractalmind-sdk";
import { parseCiReport, reportHash } from "../src/ci-report";
import { standingInput } from "../src/direct-agent";
import { accept, assigned, checkRequest, deliveryLogicalId, deliveryState, DELIVERY_SCHEMA, handOver, makeRequest, parseCheck, parseDelivery, patchOf, replay, rework, standardItems, stepToken, suggestedRework, unfit, validPlan, type Decision, type Entry, type Event, type Plan, type State, type Step } from "../src/team-delivery";
import { leastPermission, NativeSending, permitted, readSteps, requestFor, stageOf, type DeliveryApi, type Loaded, type Stage } from "../src/team-delivery-source";
import { LangProvider } from "../src/v2/ui";
import { TeamDeliveryCard } from "../src/v2/team-delivery";

// Made by scripts/team-delivery-demo.ts: real patches and reviews of files of
// this repository, by envd on two clones. The IDs and times stand in.
const evidence = JSON.parse(readFileSync(new URL("../../../docs/product/evidence/v030-team-delivery.json", import.meta.url), "utf8"));
const story = (name: string) => evidence.stories.find((s: any) => s.name === name) as { plan: Plan; events: Event[]; states: any[]; cost: any };
const first = story("rework");
const plan = first.plan;
const steps = first.events.flatMap((e) => ("step" in e ? [e.step] : []));
const entries = first.events.flatMap((e) => ("entry" in e ? [e.entry] : []));
const start = entries.slice(0, 1);
const returned = entries.slice(0, 2);
const made1 = steps.find((s) => s.role === "make" && s.version === 1 && s.body)!;
const check1 = steps.find((s) => s.role === "check" && s.version === 1 && s.body)!;
const made2 = steps.find((s) => s.role === "make" && s.version === 2 && s.body)!;
const check2 = steps.find((s) => s.role === "check" && s.version === 2 && s.body)!;
const NOW = plan.limits.deadlineMs - 1000;
const facts = { unfit: () => null, nowMs: NOW };
const at = (e: Entry[], s: Step[], over: object = {}) => deliveryState(plan, e, s, { ...facts, ...over });
const edit = (s: Step, change: (r: any) => void, over: Partial<Step> = {}): Step => {
  const r = JSON.parse(s.body!);
  change(r);
  return { ...s, ...over, body: JSON.stringify(r) };
};
const id = (n: number) => `0x${n.toString(16).padStart(64, "0")}`;
const code = (c: string) => (e: unknown) => (e as { code?: string }).code === c;

test("the recorded stories replay to the same states, in any reading", async () => {
  for (const s of evidence.stories) {
    const states = replay(s.plan, s.events);
    assert.deepEqual(states.map((x) => ({ phase: x.phase, need: x.need, version: x.versions.length, calls: x.calls })), s.states, s.name);
    const patches = s.events.flatMap((e: any) => (e.step?.role === "make" && e.step.body ? [JSON.parse(e.step.body).patch] : [])).filter(Boolean);
    for (const p of patches) assert.equal(await reportHash(p.text), p.sha256);
    // A restart reads everything again, and may read something twice.
    const twice = replay(s.plan, s.events.flatMap((e: Event) => [e, e]));
    assert.deepEqual(twice.at(-1), states.at(-1));
    // Runs may come back in another order than they happened.
    const latest = [...new Map(s.events.flatMap((e: any) => (e.step ? [[e.step.run, e]] : []))).values()] as Event[];
    const mixed = replay(s.plan, [...s.events.filter((e: Event) => "entry" in e), ...latest.reverse()].map((e: Event) => ({ ...e, atMs: s.events.at(-1).atMs })));
    assert.deepEqual(mixed.at(-1), states.at(-1));
  }
  const phases = (n: string) => story(n).states.map((x) => x.need ?? x.phase);
  // Fails, comes back, passes as another version, and a person accepts it.
  const seen = phases("rework").filter((p, i, a) => p !== a[i - 1]);
  assert.deepEqual(seen, ["make", "making", "check", "checking", "rework", "make", "making", "check", "checking", "check", "checking", "accept", "accepted"]);
  const end = replay(plan, first.events).at(-1)!;
  assert.equal(end.versions.length, 2);
  assert.notEqual(end.versions[0].patch!.hash, end.versions[1].patch!.hash);
  assert.equal(end.versions[0].checks[0].result!.status, "failed");
  // One reviewer request expired unread; the next one passed.
  assert.deepEqual(end.versions[1].checks.map((c) => c.result?.status ?? null), [null, "passed"]);
  assert.equal(phases("failed-part").at(-1), "make_failed");
  assert.ok(phases("handover").includes("reviewer_lost"));
  assert.equal(phases("handover").at(-1), "rework");
});

test("only a current pass for this exact patch lets a person accept", () => {
  const both = [made1, check1, made2];
  assert.equal(at(returned, [...both, check2]).phase, "accept");
  assert.equal(at(returned, both).phase, "check");
  // Version 1's verdict, sent again under version 2, is about another patch.
  assert.equal(at(returned, [...both, { ...check1, version: 2 }]).phase, "check");
  const about = (change: (r: any) => void) => at(returned, [...both, edit(check2, change)]);
  for (const [what, change] of [
    ["patch", (r: any) => (r.task.patch_sha256 = "0".repeat(64))],
    ["base", (r: any) => (r.task.base_sha = "1".repeat(40))],
    ["version", (r: any) => (r.task.version = 1)],
    ["rule version", (r: any) => (r.task.rule.version = 2)],
    ["fewer items", (r: any) => (r.task.items.pop(), r.items.pop())],
    ["narrower item", (r: any) => (r.task.items[2].paths = [plan.allowed[0]])],
  ] as const) {
    const s = about(change);
    // Another request is due while tries are left; this one has none left.
    assert.equal(s.phase, "person", what);
    assert.equal(s.versions[1].checks[0].refused, "other_version", what);
  }
  // A pass that its own items do not support is not a pass.
  for (const change of [
    (r: any) => (r.items[2].result = "failed"),
    (r: any) => (r.items[2].result = "not_run"),
    (r: any) => r.items.pop(),
    (r: any) => (r.items[0].id = "other"),
    (r: any) => (r.tree = ""),
    (r: any) => (r.environment = null),
    (r: any) => (r.schema = "x"),
  ])
    assert.equal(about(change).need, "report_refused");
  const incomplete = about((r) => ((r.items[2].result = "not_run"), (r.status = "incomplete")));
  assert.equal(incomplete.need, "check_not_possible");
  assert.throws(() => accept(incomplete, ""), code("not_allowed"));
  // Two verdicts about one patch that differ are no pass, whichever came last.
  const no = edit(check2, (r) => ((r.items[2].result = "failed"), (r.status = "failed")), { attempt: 1 });
  assert.equal(at(returned, [...both, no, check2]).need, "checks_disagree");
  // Running, unknown and unread are not passes either.
  assert.equal(at(returned, [...both, { ...check2, state: 1, body: null }]).phase, "checking");
  assert.equal(at(returned, [...both, { ...check2, state: 4, body: null }]).need, "outcome_unknown");
  assert.equal(at(returned, [...both, { ...check2, state: 0, body: null }]).need, "reviewer_lost");
  // An Agent without this part has no say. Neither has the maker.
  assert.equal(at(returned, [...both, { ...check2, agent: id(77) }]).phase, "check");
  assert.equal(at(returned, [...both, { ...check2, agent: plan.executor }]).phase, "check");
});

test("a return names the version and its failures, goes to the same Agent once, and keeps limits", () => {
  const failed = at(start, [made1, check1]);
  assert.equal(failed.phase, "rework");
  assert.deepEqual(failed.failures.map((f) => [f.id, f.files]), [["format", ["runtime/fractalmind-envd/internal/relaypicker/picker.go"]]]);
  const d = rework(plan, failed, " Also the picker. ");
  assert.deepEqual([d.version, d.patchHash, d.reviewRun, d.reason], [1, failed.versions[0].patch!.hash, check1.run, "Also the picker."]);
  assert.deepEqual(d.paths, suggestedRework(plan, failed));
  assert.ok(d.paths.every((p) => plan.allowed.some((a) => p.startsWith(a))));
  for (const bad of [["README.md"], ["runtime/fractalmind-envd/internal/relay/../x"], []]) assert.throws(() => rework(plan, failed, "x", bad), code("not_allowed"));
  assert.throws(() => rework(plan, failed, " "), code("not_allowed"));
  const next = at(returned, [made1, check1]);
  assert.deepEqual([next.phase, next.next!.agent, next.next!.version, next.next!.attempt], ["make", plan.executor, 2, 1]);
  const asked = requestFor(plan, returned, next);
  assert.equal(asked.action, "file.write");
  for (const w of ["Version 2", failed.versions[0].patch!.hash, "The other package", "format:", check1.run!]) assert.ok(asked.request.message.includes(w), w);
  // The old verdict, late or repeated, neither undoes the return nor adds one.
  assert.deepEqual(at(returned, [made1, check1, { ...check1, attempt: 2 }]).next, next.next);

  const tight = (limits: Partial<Plan["limits"]>, over: object = {}) => deliveryState({ ...plan, limits: { ...plan.limits, ...limits } }, start, [made1, check1], { ...facts, ...over });
  assert.equal(tight({ versions: 1 }).need, "versions_used");
  assert.equal(tight({ calls: 40 }).need, "calls_used");
  assert.equal(tight({}, { nowMs: plan.limits.deadlineMs }).need, "deadline");
  assert.throws(() => rework(plan, tight({ versions: 1 }), "x"), code("not_allowed"));
});

test("an absent, unfit or silent Agent stops the work instead of passing it", () => {
  assert.equal(at(start, []).phase, "make");
  assert.equal(at(start, [], { unfit: () => "revoked" }).need, "executor_unfit");
  assert.equal(at(start, [made1], { unfit: (_: string, r: string) => (r === "check" ? "missing" : null) }).need, "reviewer_unfit");
  assert.equal(at(start, [made1], { okr: { state: 2, agreement_version: "1" } }).need, "not_active");
  assert.equal(at(start, [made1], { okr: { state: 1, agreement_version: "2" } }).need, "not_active");

  const sent = { ...check1, state: null, run: null, body: null, endedAtMs: null };
  // Saved but not sent: the same request goes on. Expired: another one is due.
  assert.equal(at(start, [made1, sent], { nowMs: sent.deadlineMs - 1 }).next!.attempt, 1);
  assert.equal(at(start, [made1, sent], { nowMs: sent.deadlineMs }).next!.attempt, 2);
  const silent = at(start, [made1, sent, { ...sent, attempt: 2 }]);
  assert.equal(silent.need, "reviewer_lost");
  const change = handOver(plan, silent, "check", id(12), "Away", null);
  for (const [to, bad] of [[plan.executor, null], [plan.reviewer, null], [id(12), "not_enforced"]] as const) assert.throws(() => handOver(plan, silent, "check", to, "x", bad), code("not_allowed"));
  // The maker's patch is in, so that part is not open any more.
  assert.throws(() => handOver(plan, silent, "make", id(12), "x", null), code("not_allowed"));
  const given: Entry[] = [...start, { decision: change, atMs: NOW, recordId: id(5), revision: "2" }];
  assert.deepEqual(assigned(plan, given, "check"), [plan.reviewer, id(12)]);
  const after = at(given, [made1, sent, { ...sent, attempt: 2 }]);
  assert.deepEqual([after.phase, after.next!.agent, after.next!.attempt, after.reviewer], ["check", id(12), 1, id(12)]);
  // If the first reviewer answers after all, its verdict counts as well.
  const late = at(given, [made1, check1, { ...check1, agent: id(12) }]);
  assert.equal(late.phase, "rework");

  const no = { ...made1, state: 3, body: null };
  assert.equal(at(start, [no]).next!.attempt, 2);
  assert.equal(at(start, [no, { ...no, attempt: 2 }]).need, "make_failed");
  assert.equal(at(start, [edit(made1, (r) => (r.task.base_sha = "1".repeat(40)))]).need, "report_refused");
  assert.equal(at(start, [{ ...made1, state: 4, body: null }]).need, "outcome_unknown");
  const stop: Entry = { decision: { kind: "stop", reason: "x" }, atMs: NOW, recordId: id(6), revision: "2" };
  assert.equal(at([...start, stop], [made1, check1]).phase, "stopped");
});

test("a plan keeps the maker and the reviewer apart and stays inside its scope", () => {
  assert.equal(validPlan(plan), plan);
  const bad: [string, (p: any) => void][] = [
    ["same Agent", (p) => (p.reviewer = p.executor)],
    ["outside", (p) => (p.paths = ["docs"])],
    ["no items", (p) => (p.items = [])],
    ["repeated item", (p) => p.items.push(p.items[0])],
    ["format without paths", (p) => delete p.items[2].paths],
    ["commit", (p) => (p.base = "main")],
    ["versions", (p) => (p.limits.versions = 6)],
    ["calls", (p) => (p.limits.calls = 10)],
    ["rule", (p) => (p.rule.version = 0)],
    ["path", (p) => (p.allowed = ["../x"])],
  ];
  for (const [what, change] of bad) {
    const p = structuredClone(plan);
    change(p);
    assert.throws(() => validPlan(p), code("invalid_plan"), what);
  }
  const agent = (over: object = {}) => ({ id: id(10), revoked: false, control_confirmed: true, runtime: "bounded-process-v1", ...over }) as any;
  assert.equal(unfit([agent()], id(10)), null);
  assert.equal(unfit([agent()], id(10), id(10)), "same_agent");
  assert.equal(unfit([agent({ revoked: true })], id(10)), "revoked");
  assert.equal(unfit([agent({ control_confirmed: false })], id(10)), "not_confirmed");
  assert.equal(unfit([agent({ runtime: "agent-manager-v1" })], id(10)), "not_enforced");
  assert.equal(unfit(null, id(10)), "missing");
});

test("requests are valid direct messages whose names follow from the plan", async () => {
  const one = makeRequest(plan, 1, plan.paths);
  assert.equal(directRequestHash(one, "file.write").length, 32);
  assert.deepEqual(one.bounds.paths, { "repair.patch": [`github.com/${plan.repository}@${plan.base}/${plan.paths[0]}`] });
  const patch = patchOf(at(start, [made1]))!;
  const two = checkRequest(plan, 1, patch as { hash: string; text: string });
  assert.equal(directRequestHash(two, "file.read").length, 32);
  assert.deepEqual(Object.keys(two.bounds.paths), ["repair.review"]);
  assert.ok(!two.task!.includes("status"));
  const long = edit(made1, (r) => (r.patch.text = "x".repeat(12 * 1024 + 1)));
  assert.equal(at(start, [long]).need, "patch_too_long");
  assert.equal(at(start, [edit(made1, (r) => (r.patch.text = ""))]).need, "patch_too_long");

  const step = { role: "make" as const, agent: plan.executor, version: 1, attempt: 1 };
  const names = await Promise.all([step, step, { ...step, role: "check" as const }, { ...step, version: 2 }, { ...step, attempt: 2 }, { ...step, agent: id(12) }].map((s) => stepToken(plan, s)));
  assert.equal(names[0], names[1]);
  assert.equal(new Set(names).size, 5);
  assert.match(names[0], /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/);
  assert.notEqual(names[0], await stepToken({ ...plan, id: "00000000-0000-4000-8000-000000000009" }, step));
});

const okr = { id: plan.okrId, owner_human: plan.lead, logical_id: "goal-1", state: 1, agreement_version: "1", expires_at_ms: String(plan.limits.deadlineMs), deadline_ms: "0" } as any;
const history = (list: Entry[], over: object = {}) => ({ revision: String(list.length), truncated: false, entries: [...list].reverse().map((e) => ({ recordId: e.recordId, revision: e.revision, writerHuman: plan.lead, writerDevice: id(9), createdAtMs: e.atMs, value: { schema: DELIVERY_SCHEMA, plan, decision: e.decision } as any, ...over })) });
test("the record is one person's decisions about one fixed plan", () => {
  assert.equal(parseDelivery(history([]), okr), null);
  assert.deepEqual(parseDelivery(history(entries), okr), { plan, entries });
  const wrong = (list: Entry[], change: (h: any) => void = () => {}) => {
    const h: any = JSON.parse(JSON.stringify(history(list)));
    change(h);
    assert.throws(() => parseDelivery(h, okr), code("invalid_history"));
  };
  const more = (d: Decision, n: number): Entry => ({ decision: d, atMs: 1, recordId: id(50 + n), revision: String(n) });
  wrong(entries, (h) => (h.entries[0].writerHuman = id(8)));
  wrong(entries, (h) => (h.entries[0].value.plan.limits.versions = 5));
  wrong(entries, (h) => (h.entries[0].value.plan.lead = id(8)));
  wrong(entries, (h) => (h.entries[1].value.decision.paths = ["docs"]));
  wrong(entries, (h) => (h.truncated = true));
  wrong(entries.slice(1));
  // A second return of the same version, or anything after the end.
  wrong([...returned, more(returned[1].decision, 3)]);
  wrong([...entries, more({ kind: "stop", reason: "x" }, 4)]);
  wrong([...start, more({ kind: "handover", role: "check", to: plan.executor, reason: "x" }, 2)]);
  assert.notEqual(deliveryLogicalId(okr, { recordId: id(1) }), deliveryLogicalId(okr, { recordId: `0x${"ab".repeat(32)}` }));
});

test("facts come from the Runs of the Agents that were given a part", async () => {
  const names = new Map<string, Step>();
  for (const s of [made1, { ...check1, run: null, state: null, body: null }]) names.set(await stepToken(plan, s), s);
  const sdk = {
    directAgent: {
      findPermissionForAgent: async (_: string, a: string) => ({ id: a }),
      findMessage: async (p: string, token: string) => {
        const s = names.get(token);
        return s && s.agent === p ? { id: token, created_at_ms: String(s.sentAtMs), expires_at_ms: String(s.deadlineMs) } : null;
      },
      getMessageLinks: async (m: string) => ({ executionId: names.get(m)!.run, approval: { state: 2 } }),
      getClaim: async () => ({ settled: true, spent: "4", reserved: "30" }),
    },
  } as any;
  let body = JSON.parse(made1.body!);
  const reader = { read: async () => ({ run: { id: made1.run, state: 2, updated_at_ms: "9" }, response: { result: body } }) } as any;
  const read = await readSteps(sdk, reader, id(4), plan, start);
  assert.deepEqual(read.map((s) => [s.role, s.agent, s.run, s.state, s.calls, s.endedAtMs]), [["make", plan.executor, made1.run, 2, 4, 9], ["check", plan.reviewer, null, null, 0, null]]);
  // A refused approval means this request can never start.
  assert.equal(read[1].deadlineMs, read[1].sentAtMs);
  body = { ...body, patch: { ...body.patch, text: `${body.patch.text} ` } };
  assert.equal((await readSteps(sdk, reader, id(4), plan, start))[0].body, null);
});

test("sending goes one confirmed step at a time and never twice", async () => {
  const view = (over: object = {}) => ({ message: { id: id(7), action: "file.write", expires_at_ms: "100" }, approval: null, result: null, reasons: ["boundary"], ...over }) as any;
  const stage = (v: any, over: object = {}) => stageOf({ permitted: true, view: v, capability: false, canSend: false, nowMs: 50, ...over });
  assert.equal(stage(null, { permitted: false }), "permission");
  assert.equal(stage(null), "message");
  assert.equal(stage(view()), "approval");
  assert.equal(stage(view({ approval: { state: 0 } })), "decision");
  assert.equal(stage(view({ approval: { state: 1 } })), "capability");
  assert.equal(stage(view({ approval: { state: 1 } }), { capability: true }), "run");
  assert.equal(stage(view({ approval: { state: 2 } })), "over");
  assert.equal(stage(view(), { nowMs: 100 }), "over");
  assert.equal(stage(view({ result: { run: { state: 0 } } }), { canSend: true }), "send");
  // After a restart nobody holds the command, so it can only be waited for.
  assert.equal(stage(view({ result: { run: { state: 0 } } })), "wait");

  const d = { permission: null, policy: null, managed: { version: "1" }, member: { id: id(3), version: "1", expires_at_ms: "500" }, humanGeneration: "1" } as any;
  assert.equal(permitted(d, 1), false);
  const least = leastPermission(d, 1);
  assert.deepEqual(standingInput(least.policy), least.policy);
  assert.deepEqual([least.policy.actions, least.policy.maxCalls, least.policy.expiresAtMs, least.expectedVersion], [["status"], "0", "500", null]);
  // Nothing that is sent here fits it, so each request needs its own approval.
  assert.notDeepEqual(executionBoundaryHash(least.policy.paths), executionBoundaryHash(makeRequest(plan, 1, plan.paths).bounds.paths));

  const request = makeRequest(plan, 1, plan.paths);
  let saved: any = { ...view(), request };
  const asked: any[] = [];
  const p = { version: "1", human_generation: "1", managed_version: "1", membership_id: id(3), membership_version: "1", expires_at_ms: String(Date.now() + 1e6), revoked: false, id: id(20) };
  const agent = { describe: async () => ({ ...d, permission: p }), message: async () => saved, query: async () => undefined, canSend: () => false, prepare: async (op: any) => (asked.push(op), { estimatedGas: "5" }), submit: async () => ({ status: "confirmed" }), send: async () => {} } as any;
  const chain = { sdk: { directAgent: { findMessage: async () => saved && { id: id(7) } } } } as any;
  const sending = new NativeSending(chain, agent, { kind: "message", messageToken: await stepToken(plan, { role: "make", agent: plan.executor, version: 1, attempt: 1 }), action: "file.write", request });
  saved.message.expires_at_ms = String(Date.now() + 1e6);
  const one = (await sending.prepare()) as any;
  assert.deepEqual([asked, one.fee, await one.submit()], [[{ kind: "approval", messageId: id(7) }], 5n, "confirmed"]);
  saved = { ...saved, request: makeRequest(plan, 1, plan.allowed) };
  await assert.rejects(sending.stage(), code("state_changed"));
});

test("the card walks a person through failure, return, review and acceptance", async () => {
  const report = parseCiReport(JSON.parse(readFileSync(new URL("./fixtures/ci-report-173.json", import.meta.url), "utf8")));
  const review = { recordId: id(3), revision: "1", atMs: 1, device: "0xd", report, decision: { decision: "accepted", binding: { runHead: plan.base, runId: 1, attempt: 1 } } } as any;
  const agent = (n: number) => ({ id: id(n), revoked: false, control_confirmed: true, runtime: "bounded-process-v1" }) as any;
  const now = first.events[0].atMs;
  let data: Loaded = { revision: "0", saved: null, steps: [] };
  const signed: string[] = [];
  const opened: string[] = [];
  const api: DeliveryApi = {
    load: async () => data,
    decide: async (p, revision, decision, guard) => {
      await guard();
      return {
        fee: 1_000_000n,
        submit: async () => {
          signed.push(decision.kind);
          const n = Number(revision) + 1;
          data = { ...data, revision: String(n), saved: { plan: p, entries: [...(data.saved?.entries ?? []), { decision, atMs: now, recordId: id(60 + n), revision: String(n) }] } };
          return "confirmed";
        },
      };
    },
    open: async (_, __, s) => {
      opened.push(`${s.next!.role}${s.next!.version}`);
      const order: Stage[] = ["message", "approval", "decision", "capability", "run", "send"];
      let i = 0;
      return {
        stage: async () => order[i],
        prepare: async () => ({ fee: 1n, submit: async () => (i++, "confirmed") }),
        send: async () => {
          const by = ({ make1: made1, check1, make2: made2, check2: { ...check2, attempt: 1 } } as Record<string, Step>)[`${s.next!.role}${s.next!.version}`]!;
          data = { ...data, steps: [...data.steps, { ...by, agent: s.next!.agent }] };
        },
      };
    },
  };
  const mount = async (agents: any[]) => {
    let r: any;
    await act(async () => {
      r = create(h(LangProvider, { value: "zh" }, h(TeamDeliveryCard, { review, okr, agents, label: (a: any) => `A${parseInt(a.id.slice(-2), 16)}`, outdated: [], recheck: async () => ({ okr, outdated: [], owner: true }), api: async () => api, nowMs: () => now, newId: () => plan.id })));
      await new Promise((d) => setTimeout(d, 5));
    });
    return r;
  };
  let r = await mount([agent(10)]);
  const text = () => JSON.stringify(r.toJSON());
  const button = (label: string) => r.root.findAll((x: any) => x.type === "button").find((b: any) => b.findAll(() => true).some((n: any) => n.children?.some?.((c: any) => typeof c === "string" && c.startsWith(label))));
  const press = (label: string) =>
    act(async () => {
      const b = button(label);
      assert.ok(b && !b.props.disabled, label);
      b.props.onClick();
      await new Promise((d) => setTimeout(d, 5));
    });
  const type = (at: string, value: string) => act(async () => r.root.findAll((x: any) => x.props.id === at && typeof x.type === "string")[0].props.onChange({ target: { value } }));
  await press("让一个 Agent 修");
  assert.ok(text().includes("缺少独立复核者，不能开始"));

  r = await mount([agent(10), agent(11), agent(12)]);
  await press("让一个 Agent 修");
  assert.equal(button("下一步：查看费用").props.disabled, true);
  await type("team-executor", id(10));
  await type("team-reviewer", id(11));
  await type("team-paths", plan.paths.join("\n"));
  await type("team-allowed", plan.allowed.join("\n"));
  await act(async () => r.root.findAll((x: any) => x.type === "input" && x.props.type === "checkbox")[0].props.onChange({ target: { checked: true } }));
  await press("下一步：查看费用");
  assert.deepEqual(signed, []);
  await press("签名开始");
  assert.deepEqual(data.saved!.plan.items, standardItems(plan.allowed, plan.allowed));
  const send = async () => {
    await press("准备发送");
    for (const s of ["保存任务", "申请这一次的准确范围", "只批准这一次", "给出这一次的执行权限", "签名这次执行"]) {
      await press(s); // Shows the fee; signing is a second press.
      await press(s);
    }
    await press("交给 Agent");
  };
  await send();
  await send();
  for (const w of ["复核没有通过，等你退回", "picker.go", "负责人是你，不会改变"]) assert.ok(text().includes(w), w);
  assert.equal(button("退回返工").props.disabled, true);
  await type("team-reason", "另一个包也要改");
  await type("team-rework", "README.md");
  assert.equal(button("退回返工").props.disabled, true);
  await type("team-rework", (returned[1].decision as any).paths.join("\n"));
  await press("退回返工");
  await press("签名退回");
  assert.ok(text().includes("等你把任务发给执行者"));
  await send();
  await send();
  assert.ok(text().includes("复核通过，等你验收"));
  assert.ok(text().includes("不会推送、合并"));
  await press("验收第");
  // Opened elsewhere in between: the signature still waits for this person.
  await press("签名验收");
  assert.deepEqual(signed, ["start", "rework", "accept"]);
  assert.deepEqual(opened, ["make1", "check1", "make2", "check2"]);
  for (const w of ["你已验收", "保存补丁", "另一个包也要改"]) assert.ok(text().includes(w), w);
  assert.equal(button("停止协作"), undefined);

  // Another device opens the same record and sees the same end.
  r = await mount([agent(10), agent(11), agent(12)]);
  assert.ok(text().includes("你已验收"));
});
