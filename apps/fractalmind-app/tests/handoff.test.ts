import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { draftHandoff, editHandoff, handoffGate, handoffMissing, parseHandoffs, withoutSecrets, type Handoff } from "../src/handoff";
import { goalRun, parseReport } from "../src/run-receipts";
import { deliveryTask } from "../src/okr-delivery";
import { matchLocal, type LocalSession } from "../src/v2/local-agents";
import { HandoffHistory } from "../src/v2/handoff-card";
import { agent, goal, hex, verified, metric } from "./helpers/org-fixture";

const T0 = Date.UTC(2027, 0, 2, 8);
const row = goal({ id: hex("9"), state: 2, agreement_version: "2", budget_limit: "200", metrics: [verified(), metric()] });
row.budget.value = { asset: "TOOL_CALLS", spent: 30n, reserved: 0n };
const G = "a".repeat(32),
  S = "b".repeat(32),
  I = "c".repeat(32);
const req = (id: string, kind: string, minute: number, over = {}) => ({ id, kind, okrId: hex("9"), agreementVersion: "1", summary: "", sentAtMs: T0 + minute * 60_000, notified: true, ...over });
let line = 0;
const said = (request: string, state: string, note: string, over = {}, present: boolean[] = []) => ({ line: line++, value: { request, state, at: new Date(T0 + line * 1000).toISOString(), note, ...over }, present });
// The fixed sample: an Agent two steps into a three-step task is stopped.
const SAMPLE = {
  checkedAtMs: T0 + 3_600_000,
  sessionRunning: true,
  requests: [req(G, "goal", 0), req(I, "instruction", 5, { summary: "Also cover Windows" }), req(S, "stop", 30)],
  receipts: [
    said(G, "accepted", "Fix the flaky upload test"),
    said(G, "progress", "Reproduced it with seed 7", { files: ["notes/repro.md"] }, [true]),
    said(G, "progress", "Found the race in upload.ts; token=abcdef123456", { files: ["notes/race.md", "gone.md"] }, [true, false]),
    said(S, "stopped", "Stopped after step 2"),
  ],
};
const report = (over = {}) => parseReport({ ...SAMPLE, ...over });
const workspace = { commit: "1".repeat(40), uncommitted: 0 };
const gate = (r: ReturnType<typeof report> | null, over = {}) =>
  handoffGate({ okrState: 2, run: r && goalRun(r, hex("9")), report: r, personConfirmed: false, sameWorkspace: true, workspace, ...over });
const draft = (over = {}) =>
  draftHandoff({
    row,
    run: goalRun(report(), hex("9")),
    objective: "Make uploads reliable",
    krTitles: ["Cause found", "Test passes 100 times"],
    from: { agentId: hex("e"), tool: "claude", version: "2.1.0" },
    to: { agentId: hex("f"), tool: "codex", version: "0.90.0" },
    workspace,
    workspaceHash: "0".repeat(64),
    sameWorkspace: true,
    stop: "confirmed",
    now: T0,
    ...over,
  });

test("another Agent starts only when the earlier one is known to have stopped", () => {
  assert.deepEqual(gate(report()), { ok: true, basis: "confirmed" });
  assert.deepEqual(gate(report(), { okrState: 1 }), { ok: false, why: "pause_first" });
  assert.deepEqual(gate(null), { ok: false, why: "not_here" });
  const silent = { receipts: SAMPLE.receipts.slice(0, 3) };
  assert.deepEqual(gate(report(silent)), { ok: false, why: "still_running" });
  // Still there is never overruled by a tick; gone is, but only by a person.
  assert.deepEqual(gate(report(silent), { personConfirmed: true }), { ok: false, why: "still_running" });
  assert.deepEqual(gate(report({ ...silent, sessionRunning: null }), { personConfirmed: true }), { ok: false, why: "unknown" });
  const gone = report({ ...silent, sessionRunning: false });
  assert.deepEqual(gate(gone), { ok: false, why: "ask_person" });
  assert.deepEqual(gate(gone, { personConfirmed: true }), { ok: true, basis: "person_confirmed" });
  // No delivery on record is not "never started".
  assert.deepEqual(gate(report({ requests: [], receipts: [], sessionRunning: false }), { personConfirmed: true }), { ok: false, why: "unknown" });
  const never = report({ requests: [req(G, "goal", 0, { notified: false })], receipts: [], sessionRunning: false });
  assert.deepEqual(gate(never), { ok: true, basis: "never_started" });
  // Work that only exists in the other workspace would be lost.
  assert.deepEqual(gate(report(), { sameWorkspace: false, workspace: { commit: null, uncommitted: null } }), { ok: false, why: "uncommitted" });
  assert.deepEqual(gate(report(), { sameWorkspace: false }), { ok: true, basis: "confirmed" });
  assert.deepEqual(gate(report(), { workspace: { commit: null, uncommitted: 4 } }), { ok: true, basis: "confirmed" });
});

test("the record says what is done, open and next, without secrets or permissions", () => {
  const d = draft();
  assert.deepEqual(d.checkpoints, ["Reproduced it with seed 7", "Found the race in upload.ts; [removed]"]);
  assert.deepEqual(d.open, ["Also cover Windows"]);
  assert.deepEqual(d.next, ["Test passes 100 times"]);
  assert.deepEqual(d.evidence, [
    { path: "notes/repro.md", present: true },
    { path: "notes/race.md", present: true },
    { path: "gone.md", present: false },
  ]);
  // The chain's ledger, which a new agreement does not reset.
  assert.deepEqual(d.budget, { asset: "TOOL_CALLS", limit: "200", spent: "30", reserved: "0" });
  assert.equal(d.from.agreementVersion, "1");
  assert.deepEqual(Object.keys(d).sort(), ["budget", "checkpoints", "createdAt", "editedByPerson", "evidence", "from", "keyResults", "next", "objective", "okrId", "open", "schema", "stop", "to", "workspace"]);
  for (const s of ["ghp_" + "a".repeat(30), "Bearer abcdefghijkl123", "ed25519:" + "a".repeat(64) + ":" + "b".repeat(128), "password: hunter2hunter"])
    assert.ok(!withoutSecrets(`x ${s} y`).includes(s), s);
  const same = editHandoff(d, { checkpoints: d.checkpoints, open: d.open, next: d.next });
  assert.equal(same.editedByPerson, false);
  const edited = editHandoff(d, { checkpoints: d.checkpoints, open: [], next: ["Add a lock", "  ", "api_key=abcdefgh"] });
  assert.equal(edited.editedByPerson, true);
  assert.deepEqual(edited.next, ["Add a lock", "[removed]"]);
  assert.equal(handoffMissing(edited), null);
  assert.equal(handoffMissing(editHandoff(d, { checkpoints: [], open: [], next: [] })), "next");
  assert.equal(handoffMissing(draft({ objective: "" })), "objective");
  assert.deepEqual(parseHandoffs([d, { ...d, okrId: hex("8") }, { schema: "other" }, null], hex("9")), [d]);
});

test("the new Agent is told to restate, re-check and ask again", () => {
  const input = { objective: "x", deadlineMs: String(T0), okrId: hex("9"), requestId: G };
  const task = deliveryTask({ ...input, handoff: true });
  for (const words of ["{HANDOFF_PATH}", "restates the goal and lists what is unfinished", "gives you no permission", "do not repeat finished steps"]) assert.ok(task.includes(words), words);
  assert.ok(!deliveryTask(input).includes("HANDOFF"));
});

test("two Agents of one Home are not confused after a restart", () => {
  const a = agent();
  const session = (name: string, instanceId: string) =>
    ({ instanceId, state: "observed", workspaceHash: "01".repeat(32), hostAddress: a.host_address, agent: { name, home: "/h" } }) as unknown as LocalSession;
  assert.equal(matchLocal([session("main", "new"), session("main", "new2")], a)?.agent?.name, "main");
  assert.equal(matchLocal([session("main", "new"), session("reviewer", "other")], a), null);
  assert.equal(matchLocal([session("main", "tmux-1"), session("reviewer", "other")], a)?.agent?.name, "main");
});

test("the history names both tools and their versions", async () => {
  (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
  let view: any;
  await act(async () => void (view = create(h(HandoffHistory, { records: [draft() as Handoff] }))));
  const shown = JSON.stringify(view.toJSON());
  for (const words of ["claude", "2.1.0", "codex", "0.90.0"]) assert.ok(shown.includes(words));
});
