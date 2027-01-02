import test from "node:test";
import assert from "node:assert/strict";
import { createElement } from "react";
import { act, create, type ReactTestInstance } from "react-test-renderer";
import {
  failedChecks,
  mergePreflight,
  parsePreflight,
  PREFLIGHT_VALID_MS,
  PreflightError,
  preflightGate,
  preflightScope,
  runPreflight,
  type Preflight,
} from "../src/agent-preflight";
import { canEnforceReadOnly, enforcement, ENFORCED_READ_ONLY } from "../src/enforcement";
import { parseOkrSpec } from "../src/okr-text";
import { draftInput } from "../src/v2/pages/OkrNew";
import { normalizeDraft } from "../src/okr-draft";
import { EnforcementList, mayStart, PreflightCard, type PreflightState } from "../src/v2/preflight";
import { agent, hex, member } from "./helpers/org-fixture";
import type { Membership } from "../src/domain";

const AT = Date.UTC(2027, 0, 2, 4, 0, 0);
const raw = (codes: Record<string, string>, over: Record<string, unknown> = {}) =>
  JSON.stringify({
    schema: "agent-manager.preflight.v1",
    agent: "main",
    checked_at: new Date(AT).toISOString(),
    fingerprint: "a".repeat(64),
    account: "1".repeat(16),
    tool: "codex",
    version: "0.98.0",
    tool_limits: "bypassed",
    checks: Object.entries(codes).map(([id, code]) => ({ id, code, status: code === "ok" || code === "unknown" ? code : "failed" })),
    ...over,
  });
const OK = { runtime: "ok", workspace: "ok", tool: "ok", login: "ok" };
const M = member() as unknown as Membership;
const SCOPE = preflightScope(agent(), M);
const result = (codes: Record<string, string>, over = {}, scope = SCOPE): Preflight => ({ ...parsePreflight(raw(codes, over), AT), scope });
const gate = (r: Preflight | null, now = AT + 1000, scope = SCOPE) => preflightGate(r, scope, now);

test("only a complete, current result lets a goal start", () => {
  assert.equal(gate(result(OK)), "ready");
  assert.equal(gate(null), "needs_check");
  assert.equal(gate(result({ tool: "ok", login: "ok" })), "needs_check");
  assert.equal(gate(result(OK), AT + PREFLIGHT_VALID_MS), "needs_check");
  assert.equal(gate(result({ ...OK, login: "unknown" })), "ready_with_unknowns");
  for (const [check, code] of [["tool", "not_installed"], ["tool", "timeout"], ["login", "signed_out"], ["model", "unavailable"]]) {
    const r = result({ ...OK, [check]: code });
    assert.equal(gate(r), "failed", code);
    assert.deepEqual(failedChecks(r), [check]);
  }
  assert.equal(gate(result({ config: "disabled" }, { fingerprint: null })), "failed");
  assert.deepEqual(["ready", "ready_with_unknowns", "elsewhere", "unsupported"].map((g) => mayStart(g as never)), [true, true, true, true]);
  assert.deepEqual(["failed", "needs_check", "scanning"].map((g) => mayStart(g as never)), [false, false, false]);
});

test("a result is not reused after the host, authority or workspace changes", () => {
  const changes = [
    preflightScope(agent({ version: "2" }), M),
    preflightScope(agent({ instance_id: "tmux-2" }), M),
    preflightScope(agent({ workspace_hash: Array(32).fill(2) }), M),
    preflightScope(agent({ host_address: hex("9") }), M),
    preflightScope(agent(), { ...M, version: "2" }),
    preflightScope(agent(), { ...M, revoked: true }),
    preflightScope(agent(), null),
  ];
  assert.equal(new Set([SCOPE, ...changes]).size, 8);
  for (const scope of changes) assert.equal(gate(result(OK), AT, scope), "needs_check");
});

test("a repeated check replaces only itself, unless what would run changed", () => {
  const before = result({ ...OK, login: "signed_out" });
  const login = result({ login: "ok" });
  const merged = mergePreflight(before, login);
  assert.deepEqual(merged.checks.map((c) => c.id), ["runtime", "workspace", "tool", "login"]);
  assert.equal(gate(merged), "ready");
  // Another configuration, such as a different model: nothing is carried over.
  const other = mergePreflight(before, result({ login: "ok" }, { fingerprint: "b".repeat(64) }));
  assert.deepEqual(other.checks.map((c) => c.id), ["login"]);
  // Another account: its model result is not this account's.
  const tried = result({ ...OK, model: "ok" });
  const switched = mergePreflight(tried, result({ login: "ok" }, { account: "2".repeat(16) }));
  assert.equal(switched.checks.some((c) => c.id === "model"), false);
  assert.equal(mergePreflight(tried, login).checks.some((c) => c.id === "model"), true);
});

test("only the fixed report shape is accepted", () => {
  for (const bad of [
    "no json",
    raw(OK, { schema: "other" }),
    raw(OK, { checks: [] }),
    raw(OK, { tool_limits: "safe" }),
    raw(OK, { checks: [{ id: "tool", status: "ok", code: "timeout" }] }),
    raw(OK, { checks: [{ id: "tool", status: "failed", code: "token sk-1" }] }),
    raw(OK, { account: "person@example.com" }),
    raw(OK, { checked_at: new Date(AT + 3_600_000).toISOString() }),
  ])
    assert.throws(() => parsePreflight(bad, AT), PreflightError);
});

test("an old agent-manager is unsupported, and a failure keeps no output", async () => {
  const input = { home: "/h", agent: "main", scope: SCOPE };
  const fails = (message: string) => runPreflight(async () => Promise.reject(message), input);
  await assert.rejects(fails("PreflightUnsupported"), (e) => e instanceof PreflightError && e.code === "unsupported");
  await assert.rejects(fails("CommandTimeout: secret"), (e) => e instanceof PreflightError && e.message === "not_run");
  const calls: unknown[] = [];
  await runPreflight(async (c, a) => (calls.push([c, a]), raw(OK)), { ...input, only: ["login"] });
  assert.deepEqual(calls, [["fm_agent_preflight", { home: "/h", agent: "main", only: ["login"], modelTrial: false }]]);
});

test("limits say who holds them, and agent-manager never claims enforcement", () => {
  for (const limits of ["read_only", "workspace_write", "bypassed", "unknown"] as const)
    assert.ok(!Object.values(enforcement("agent-manager-v1", limits)).includes("host"));
  assert.equal(enforcement("agent-manager-v1", "read_only").read_only, "tool");
  assert.equal(enforcement("agent-manager-v1", "bypassed").paths, "unknown");
  assert.equal(enforcement("bounded-process-v1").paths, "host");
  assert.equal(enforcement("bounded-process-v1").model_cost, "unknown");
  assert.deepEqual(new Set(Object.values(enforcement("tmux-observe"))), new Set(["unknown"]));
  assert.deepEqual(["agent-manager-v1", "tmux-observe", "bounded-process-v1"].map(canEnforceReadOnly), [false, false, true]);
});

test("the read-only requirement is part of the signed specification", () => {
  const form = {
    logicalId: "00000000-0000-4000-8000-000000000000", step: 5, objective: "Diagnose", priority: 1 as const, days: "1", agentId: "",
    criteria: ["1 cause"], krs: [{ title: "k", baseline: "0", target: "1", unit: "", weight: "1", verify: "user" as const }],
    maxCalls: "10", paths: ".", escalate: [false, false, false, false],
  };
  const spec = (readOnly: boolean) =>
    parseOkrSpec(new TextEncoder().encode(JSON.stringify(normalizeDraft(draftInput({ ...form, escalate: [true, false, false, false], readOnly }, (zh) => zh)))));
  assert.equal(spec(true).readOnly, true);
  assert.equal(spec(false).readOnly, false);
  assert.ok(draftInput({ ...form, readOnly: true }, (zh) => zh).prohibitedActions.includes(ENFORCED_READ_ONLY));
});

const text = (node: ReactTestInstance | string): string => (typeof node === "string" ? node : node.children.map(text).join(""));
function card(state: Partial<PreflightState>) {
  const calls: unknown[][] = [];
  const full = {
    gate: "ready", result: null, running: false, error: null, now: () => "ready",
    run: async (...a: unknown[]) => void calls.push(a),
    ...state,
  } as PreflightState;
  let view!: ReturnType<typeof create>;
  act(() => {
    view = create(createElement(PreflightCard, { agent: agent(), state: full }));
  });
  const click = (label: string) =>
    act(() => view.root.findAllByType("button").find((b) => text(b) === label)!.props.onClick());
  return { calls, click, all: () => view.root.findAll(() => true).length && text(view.root) };
}

test("the card names each failure, repeats only failures, and warns before a trial", () => {
  const failed = card({ gate: "failed", result: result({ ...OK, tool: "timeout", login: "signed_out" }) });
  assert.match(failed.all() as string, /启动超时/);
  assert.match(failed.all() as string, /重新登录/);
  assert.doesNotMatch(failed.all() as string, /没有安装/);
  failed.click("重查失败项");
  assert.deepEqual(failed.calls, [[["tool", "login"], false]]);

  const ready = card({ result: result(OK) });
  assert.deepEqual(ready.calls, []);
  ready.click("试跑模型…");
  assert.deepEqual(ready.calls, []);
  assert.match(ready.all() as string, /可能产生少量费用/);
  ready.click("发送试跑请求");
  assert.deepEqual(ready.calls, [[["model"], true]]);

  // An unchecked Agent is checked at once, free of charge.
  assert.deepEqual(card({ gate: "needs_check" }).calls, [[]]);
  assert.match(card({ gate: "elsewhere" }).all() as string, /不在这台电脑上/);
  let view!: ReturnType<typeof create>;
  act(() => {
    view = create(createElement(EnforcementList, { runtime: "agent-manager-v1", toolLimits: "bypassed" }));
  });
  assert.doesNotMatch(text(view.root), /执行端强制/);
});
