import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import {
  goalRequestId,
  goalRun,
  newWorkForbidden,
  parseReport,
  runHold,
  stopRequestId,
  type RequestKind,
} from "../src/run-receipts";
import { AppContext } from "../src/v2/store";
import { LangProvider } from "../src/v2/ui";
import { knownHome, ReceiptsView } from "../src/v2/receipts";
import { instructAgent } from "../src/okr-delivery";
import { agent, goal, hex, member, NOW, run, snapshot } from "./helpers/org-fixture";

const T0 = Date.UTC(2027, 0, 2, 8);
const OKR = hex("9");
const GOAL = "a".repeat(32);
const STOP = "b".repeat(32);
const MORE = "c".repeat(32);
const sent = (id: string, kind: RequestKind, minute: number, notified: boolean | null = true) => ({
  id,
  kind,
  okrId: OKR,
  agreementVersion: "1",
  summary: kind === "instruction" ? "Also check the logs" : "",
  sentAtMs: T0 + minute * 60_000,
  notified,
});
const at = (minute: number) => new Date(T0 + minute * 60_000).toISOString();
let line = 0;
const said = (request: string, state: string, minute: number | string, over: Record<string, unknown> = {}, present: boolean[] = []) => ({
  line: line++,
  value: { request, state, at: typeof minute === "string" ? minute : at(minute), note: "did it", ...(state === "done" ? { files: [] } : {}), ...over },
  present,
});
const read = (requests: unknown[], receipts: unknown[] = [], sessionRunning: boolean | null = true) =>
  goalRun(parseReport({ checkedAtMs: T0 + 60 * 60_000, sessionRunning, requests, receipts }), OKR);

test("written, sent, or merely online is never reported as working", () => {
  // Only the file in the Home.
  assert.equal(read([sent(GOAL, "goal", 0, false)]).goal!.stage, "written_only");
  // Interrupted while sending.
  assert.equal(read([sent(GOAL, "goal", 0, null)]).goal!.stage, "send_unknown");
  // Session answers, but no receipt: contact, no progress.
  const heartbeat = read([sent(GOAL, "goal", 0)]);
  assert.equal(heartbeat.goal!.stage, "sent_unconfirmed");
  assert.equal(heartbeat.lastContact!.source, "session");
  assert.equal(heartbeat.lastProgress, null);
  // The start failed: nobody was told and no session is there.
  const failedStart = read([sent(GOAL, "goal", 0, false)], [], false);
  assert.equal(failedStart.goal!.stage, "written_only");
  assert.equal(failedStart.lastContact, null);
  // A receipt for another request says nothing about this one.
  assert.equal(read([sent(GOAL, "goal", 0)], [said(MORE, "progress", 1)]).goal!.stage, "sent_unconfirmed");
  assert.equal(read([]).goal, null);
});

test("stages follow the Agent's receipts, and the three kinds of waiting differ", () => {
  const req = [sent(GOAL, "goal", 0)];
  assert.equal(read(req, [said(GOAL, "accepted", 1)]).goal!.stage, "accepted");
  const working = read(req, [said(GOAL, "accepted", 1), said(GOAL, "progress", 20)]);
  assert.equal(working.goal!.stage, "working");
  assert.deepEqual(working.lastProgress, { atMs: T0 + 20 * 60_000, source: "receipt" });
  for (const s of ["waiting_input", "waiting_approval", "waiting_dependency"])
    assert.equal(read(req, [said(GOAL, "accepted", 1), said(GOAL, s, 2)]).goal!.stage, s);
  assert.equal(read(req, [said(GOAL, "failed", 2)]).goal!.stage, "failed");
  // The session went away while working: neither working nor failed.
  assert.equal(read(req, [said(GOAL, "progress", 2)], false).goal!.stage, "lost");
  // Unknown session state does not invent a loss.
  assert.equal(read(req, [said(GOAL, "progress", 2)], null).goal!.stage, "working");
});

test("repeated, late and badly timed receipts change nothing already known", () => {
  const req = [sent(GOAL, "goal", 0)];
  const dup = said(GOAL, "accepted", 1);
  assert.equal(read(req, [dup, said(GOAL, "progress", 5), { ...dup, line: 900 }]).goal!.stage, "working");
  const late = said(GOAL, "accepted", 2);
  assert.equal(read(req, [said(GOAL, "progress", 5), late]).goal!.stage, "working");
  assert.equal(read(req, [said(GOAL, "done", 9), said(GOAL, "progress", 5)]).goal!.stage, "claimed_done");
  const odd = read(req, [said(GOAL, "progress", "2099-01-01T00:00:00Z"), said(GOAL, "progress", "soon", { note: "x" })]);
  assert.equal(odd.goal!.stage, "working");
  assert.equal(odd.lastProgress, null);
  // Rows of the wrong shape are dropped.
  assert.equal(read(req, [{ line: 1, value: { request: GOAL, state: "running" } }, { value: null }, { line: 2, value: { state: "done" } }]).goal!.stage, "sent_unconfirmed");
  assert.throws(() => parseReport({ requests: [] }));
});

test("an empty, incomplete or contradictory ending needs checking", () => {
  const req = [sent(GOAL, "goal", 0)];
  const checks = (rows: unknown[], requests: unknown[] = req) => {
    const g = read(requests, rows).goal!;
    assert.equal(g.stage, "check");
    return g.checks;
  };
  assert.deepEqual(checks([said(GOAL, "done", 9, { note: "  " })]), ["empty_note"]);
  assert.deepEqual(checks([said(GOAL, "done", 9, { files: undefined })]), ["no_files"]);
  assert.deepEqual(checks([said(GOAL, "done", 9, { files: ["a.md", "b.md"] }, [true, false])]), ["missing_files"]);
  assert.deepEqual(checks([said(GOAL, "done", 9), said(GOAL, "failed", 10)]), ["conflicting_end"]);
  // Two instructions, one answered: the other is named, each has its own stage.
  const other = "d".repeat(32);
  const requests = [...req, sent(MORE, "instruction", 3), sent(other, "instruction", 4)];
  const rows = [said(GOAL, "accepted", 1), said(MORE, "done", 5), said(GOAL, "done", 9)];
  assert.deepEqual(checks(rows, requests), ["missed_instruction"]);
  assert.deepEqual(
    read(requests, rows).instructions.map((v) => v.stage),
    ["sent_unconfirmed", "claimed_done"],
  );
  assert.equal(read(requests, [...rows, said(other, "done", 9)]).goal!.stage, "claimed_done");
});

test("cancel and done arriving together stays open until someone looks", () => {
  const requests = [sent(GOAL, "goal", 0), sent(STOP, "stop", 10)];
  const both = read(requests, [said(GOAL, "progress", 5), said(GOAL, "done", 10)]);
  assert.equal(both.goal!.stage, "check");
  assert.deepEqual(both.goal!.checks, ["done_while_stopping"]);
  assert.equal(both.process, "waiting");
  // A receipt timed to the second can look a moment earlier than the stop.
  assert.deepEqual(read(requests, [said(GOAL, "done", 9.99)]).goal!.checks, ["done_while_stopping"]);
  // Finished well before the stop: an ordinary result.
  assert.equal(read(requests, [said(GOAL, "done", 6)]).goal!.stage, "claimed_done");
  assert.equal(read(requests, [said(GOAL, "progress", 5)], false).process, "session_ended");
  assert.equal(read(requests, [said(GOAL, "progress", 5), said(STOP, "stopped", 11)]).process, "confirmed");
  // A new agreement starts a new round; the old stop does not count for it.
  const next = read([...requests, sent(MORE, "goal", 20)], [said(GOAL, "done", 10)]);
  assert.equal(next.goal!.stage, "sent_unconfirmed");
  assert.equal(next.process, "none");
});

test("one agreement is one request, whoever asks and whenever", async () => {
  const id = await goalRequestId(OKR, "3", hex("e"));
  assert.match(id, /^[0-9a-f]{32}$/);
  assert.equal(id, await goalRequestId(OKR, "3", hex("e")));
  assert.notEqual(id, await goalRequestId(OKR, "4", hex("e")));
  assert.notEqual(id, await goalRequestId(OKR, "3", hex("f")));
  assert.notEqual(id, await stopRequestId(OKR, "3", hex("e")));
  // Each added instruction is a request of its own, named in its message.
  const calls: any[] = [];
  const native = async (command: string, args: Record<string, unknown>) => (calls.push([command, args]), true);
  const input = { okrId: OKR, agreementVersion: "3", home: "/h", agent: "main", text: " Also check the logs ", native };
  assert.equal(await instructAgent(input), true);
  await instructAgent(input);
  assert.equal(calls[0][0], "fm_agent_instruct");
  assert.notEqual(calls[0][1].request.id, calls[1][1].request.id);
  assert.ok(calls[0][1].message.includes(`Request ID: ${calls[0][1].request.id}`));
  assert.equal(calls[0][1].request.summary, "Also check the logs");
});

test("the chain forbidding new work is separate from the old process stopping", () => {
  const row = goal();
  const at = (over: Record<string, unknown>) => newWorkForbidden(row, snapshot([row], over), NOW);
  assert.equal(at({}), null);
  assert.equal(at({ agents: { value: [agent({ revoked: true })] } }), "agent_revoked");
  assert.equal(at({ memberships: { value: [member({ revoked: true })] } }), "host_revoked");
  assert.equal(newWorkForbidden(goal({ state: 2 }), snapshot([]), NOW), "goal_stopped");
  // A settled Run holds nothing; an unknown one keeps its way back.
  assert.deepEqual(runHold(run(2, true)), { held: false, stopping: false, recover: false });
  assert.deepEqual(runHold(run(4, false)), { held: true, stopping: false, recover: true });
});

test("the card shows both facts, and a dead session's Home is still found", async () => {
  (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
  const row = goal({ id: OKR });
  const report = parseReport({
    checkedAtMs: T0 + 3_600_000,
    sessionRunning: null,
    requests: [sent(GOAL, "goal", 0), sent(STOP, "stop", 10)],
    receipts: [said(GOAL, "progress", 5)],
  });
  const app = { snapshot: snapshot([row], { agents: { value: [agent({ revoked: true })] } }), now: NOW } as any;
  let view: any;
  await act(async () => {
    view = create(h(AppContext.Provider, { value: app }, h(LangProvider, { value: "zh" }, h(ReceiptsView, { row, report }))));
  });
  const shown = JSON.stringify(view.toJSON());
  for (const words of ["执行中（Agent 声明）", "Agent 授权已撤销", "还没有确认停下", "最后连接", "最后有效进展", "来源：Agent 回执"]) assert.ok(shown.includes(words), words);

  const store = new Map<string, string>();
  const storage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v) };
  const a = agent();
  assert.equal(knownHome(a, null, storage), null);
  knownHome(a, { home: "/h", name: "" }, storage);
  assert.deepEqual(knownHome(a, null, storage), { home: "/h", name: "main" });
  // Another workspace is another Agent's place.
  assert.equal(knownHome(agent({ workspace_hash: Array(32).fill(2) }), null, storage), null);
});
