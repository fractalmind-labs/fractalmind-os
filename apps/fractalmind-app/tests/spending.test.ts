import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import type { TransactionJournalEntry } from "@fractalmind-labs/fractalmind-sdk";
import { budgetChange, feeSpending, loadWarn, modelSpending, saveWarn, toolSpending } from "../src/spending";
import { parseReport, receiptInstructions } from "../src/run-receipts";
import { LangProvider, sui } from "../src/v2/ui";
import { SpendingView } from "../src/v2/spending";
import { goal, hex, run } from "./helpers/org-fixture";

const HOST = "bounded-process-v1",
  TOOL = "agent-manager-v1";
const exec = (n: number, state: number, reserved: string, spent: string, settled: boolean) => {
  const r = run(state, settled) as any;
  return { ...r, run: { ...r.run, id: hex(String(n)) }, claim: { ...r.claim, reserved, spent, settled } };
};
/** The ledger as the contract keeps it. */
function ledger(limit: number, rows: any[]) {
  const g = goal({ budget_limit: String(limit) }, rows) as any;
  const sum = (f: (e: any) => string) => rows.reduce((n, e) => n + BigInt(f(e)), 0n);
  g.budget = { value: { asset: "TOOL_CALLS", spent: sum((e) => (e.claim.settled ? e.claim.spent : "0")), reserved: sum((e) => (e.claim.settled ? "0" : e.claim.reserved)) } };
  return g;
}
const brief = (s: ReturnType<typeof toolSpending>) => [s.spent, s.reserved, s.available, s.state];

test("what is set aside is neither used nor available", () => {
  const g = ledger(20, [exec(1, 2, "6", "4", true), exec(2, 1, "6", "0", false)]);
  assert.deepEqual(brief(toolSpending(g, HOST)), [4n, 6n, 10n, "ok"]);
  // Cancelled before it began: everything returns.
  assert.deepEqual(brief(toolSpending(ledger(20, [exec(1, 5, "6", "0", true)]), HOST)), [0n, 0n, 20n, "ok"]);
  // A failed run used what it used; trying again sets aside anew.
  assert.deepEqual(brief(toolSpending(ledger(20, [exec(1, 3, "6", "5", true), exec(2, 0, "6", "0", false)]), HOST)), [5n, 6n, 9n, "ok"]);
  // The same Run read twice, as after a restart, counts once.
  const twice = ledger(20, [exec(1, 2, "6", "4", true), exec(2, 1, "6", "0", false)]);
  twice.executions.value = [...twice.executions.value, ...structuredClone(twice.executions.value)];
  assert.deepEqual(brief(toolSpending(twice, HOST)), [4n, 6n, 10n, "ok"]);
});

test("of two runs after the last calls only one can hold them, and the limit then stops the next", () => {
  const first = ledger(10, [exec(1, 2, "7", "7", true), exec(2, 0, "3", "0", false)]);
  assert.deepEqual(brief(toolSpending(first, HOST)), [7n, 3n, 0n, "reached"]);
  // Settled below what was set aside: the rest is free again.
  assert.deepEqual(brief(toolSpending(ledger(10, [exec(1, 2, "7", "7", true), exec(2, 2, "3", "1", true)]), HOST)), [8n, 0n, 2n, "near"]);
  // An unknown outcome keeps its calls until it is checked.
  const lost = toolSpending(ledger(10, [exec(1, 4, "3", "0", false)]), HOST);
  assert.deepEqual([lost.spent, lost.reserved, lost.inFlight[0].reconcile], [0n, 3n, true]);
  // Ledger and Runs read at different moments: no number to plan on.
  const torn = ledger(10, [exec(1, 1, "3", "0", false)]);
  torn.budget.value.reserved = 5n;
  assert.equal(toolSpending(torn, HOST).available, null);
});

test("nobody counting is unknown, not zero, whoever runs it", () => {
  const g = ledger(200, []);
  const s = toolSpending(g, TOOL);
  assert.deepEqual([s.control, s.spent, s.available, s.why], ["unknown", null, null, "not_metered"]);
  assert.equal(toolSpending(g, undefined).why, "not_metered");
  assert.equal(toolSpending({ ...g, budget: { value: null } } as any, HOST).why, "not_read");
  assert.deepEqual([toolSpending(g, HOST).control, toolSpending(g, HOST).spent], ["before", 0n]);
  const m = modelSpending(g, null);
  assert.deepEqual([m.reported, m.control, m.missing], [null, "unknown", 0]);
});

test("model use is the last total per request, said to be a claim, and gaps are counted", () => {
  const g = goal({}, [exec(1, 2, "1", "1", true), exec(2, 2, "1", "1", true)]);
  const id = (c: string) => c.repeat(32);
  const line = (n: number, request: string, usage?: unknown) => ({ line: n, present: [], value: { request, state: "progress", at: new Date(1000).toISOString(), note: "x", usage } });
  const report = parseReport({
    checkedAtMs: 5000,
    sessionRunning: true,
    requests: ["a", "b", "c"].map((c) => ({ id: id(c), kind: c === "a" ? "goal" : "instruction", okrId: g.okr.id, agreementVersion: "1", summary: "", sentAtMs: 1, notified: true })),
    receipts: [
      line(1, id("a"), { model: "m1", input_tokens: 100, output_tokens: 10 }),
      line(2, id("a"), { model: "m1", input_tokens: 300, output_tokens: 30 }),
      line(3, id("b"), { model: "m2", input_tokens: 50, output_tokens: 5 }),
      line(4, id("c"), { model: "m2", input_tokens: -1, output_tokens: 5 }),
    ],
  });
  const m = modelSpending(g, report);
  assert.deepEqual(m.reported, { input: 350, output: 35, models: ["m1", "m2"], source: "agent" });
  assert.deepEqual([m.control, m.missing], ["after", 3]);
  const both = modelSpending(g, report, [{ runId: hex("1"), input: 7, output: 1, model: "h" }, { runId: hex("1"), input: 7, output: 1, model: "h" }]);
  assert.deepEqual([both.reported!.input, both.reported!.source, both.missing], [357, "both", 2]);
  assert.match(receiptInstructions(id("a")), /never estimate/);
});

test("actual fees and estimates stay apart, and only this goal's count", () => {
  const g = goal({}, [exec(1, 2, "1", "1", true)]);
  const fee = (digest: string, requestId: string, status: any, actualGas?: string): TransactionJournalEntry => ({ digest, requestId, status, actualGas, estimatedGas: "1000" }) as any;
  const entries = [
    fee("a", `okr-assign:${g.okr.id}:1`, "confirmed", "700"),
    fee("a", `okr-assign:${g.okr.id}:1`, "confirmed", "700"),
    fee("b", `chain-delivery:${hex("1")}`, "confirmed", "-200"),
    fee("c", `diagnosis:${g.okr.id}:0:x`, "failed", "300"),
    fee("d", `okr-control:${g.okr.id}:1:0`, "pending"),
    fee("e", `okr-assign:${hex("f")}:1`, "confirmed", "9999"),
  ];
  assert.deepEqual(feeSpending(g, entries), { actual: 800n, transactions: 3, pending: { count: 1, estimated: 1000n }, failed: 1 });
  assert.equal(feeSpending(g, null), null);
  assert.equal(sui(-1_500_000_000n), "-1.5000 SUI");
});

test("more budget is a new agreement over what is used, and a reminder changes nothing", () => {
  const paused = ledger(10, [exec(1, 2, "7", "7", true)]);
  paused.okr.state = 2;
  assert.deepEqual(budgetChange(paused, HOST, "30"), { from: 10n, to: 30n, spent: 7n, blocked: null });
  assert.equal(budgetChange(paused, TOOL, "30")!.spent, 7n);
  assert.equal(budgetChange(paused, HOST, "6")!.blocked, "below_used");
  for (const bad of ["", "0", "-1", "1e3", "1.5"]) assert.equal(budgetChange(paused, HOST, bad)!.blocked, "invalid");
  const open = ledger(10, [exec(1, 4, "3", "0", false)]);
  open.okr.state = 2;
  assert.equal(budgetChange(open, HOST, "30")!.blocked, "unsettled");
  assert.equal(budgetChange(goal({ state: 0 }), HOST, "30"), null);
  const kept = new Map<string, string>();
  const store = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) };
  assert.equal(loadWarn("x", store), 80);
  saveWarn("x", 50, store);
  const half = ledger(10, [exec(1, 2, "5", "5", true)]);
  assert.deepEqual([toolSpending(half, HOST, loadWarn("x", store)).state, toolSpending(half, HOST).state, toolSpending(half, HOST, 50).limit], ["near", "ok", 10n]);
  saveWarn("x", 500, store);
  assert.equal(loadWarn("x", store), 80);
});

test("both kinds of Agent read right on the card", async () => {
  const draw = async (runtime: string, g: any, stop: string | null = null) => {
    let r: any;
    await act(async () => {
      r = create(h(LangProvider, { value: "zh" }, h(SpendingView, { s: { tools: toolSpending(g, runtime), model: modelSpending(g, null), fees: feeSpending(g, []) }, stop })));
    });
    return JSON.stringify(r.toJSON());
  };
  const counted = await draw(HOST, ledger(10, [exec(1, 2, "7", "7", true), exec(2, 4, "3", "0", false)]), "unknown");
  for (const w of ["执行前可拦截", "在途预留", "已到上限，不再开始新动作", "结果未知，先核对", "现在停着", "没有回传，用量未知", "正在进行的部分可能超出"]) assert.ok(counted.includes(w), w);
  const uncounted = await draw(TOOL, ledger(200, []));
  for (const w of ["无法限制，用量未知", "上限 200", "已用未知", "只含本设备签的交易"]) assert.ok(uncounted.includes(w), w);
  assert.ok(!uncounted.includes("还能用"));
});
