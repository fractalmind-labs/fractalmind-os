import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { addDays, dailyBrief, dayOf, loadPrefs, savePrefs, type BriefInput } from "../src/v2/daily-brief";
import { inbox } from "../src/v2/inbox";
import type { Review } from "../src/diagnosis-review";
import type { Memory } from "../src/memory";
import { AppContext } from "../src/v2/store";
import { LangProvider } from "../src/v2/ui";
import { ProjectBriefCard } from "../src/v2/pages/Brief";
import { agent, goal, hex, member, ORG, run, snapshot, verified } from "./helpers/org-fixture";

// 2027-01-02 23:30 in Shanghai is 15:30 UTC.
const SH = "Asia/Shanghai";
const sh = (day: string, time: string) => Date.parse(`${day}T${time}:00+08:00`);
const D1 = "2027-01-01",
  D2 = "2027-01-02",
  D3 = "2027-01-03";
const ME = hex("7");
const WS = [1, 2].map((n) => Array(32).fill(n));
const mine = (ws: number, over: Record<string, unknown> = {}, runs: any = []) => goal({ owner_human: ME, workspace_hash: WS[ws], deadline_ms: "9000000000000", expires_at_ms: "9000000000000", activated_at_ms: String(sh(D1, "09:00")), ...over }, runs);
const keyOf = (ws: number, org = ORG) => `${org}/${hex("b")}/${String(ws + 1).padStart(2, "0").repeat(32)}`;
const review = (okrId: string, n: number, decision: "accepted" | "returned", atMs: number, experience?: any[]): Review =>
  ({ recordId: hex(String(n)), revision: String(n), atMs, device: "", decision: { decision, experience }, report: {} }) as unknown as Review;
const method = (n: number, atMs: number, kind: any, over: Record<string, unknown> = {}): Memory =>
  ({ revision: String(n), recordId: hex(`${n}a`), atMs, writerHuman: ME, body: { id: "m1", title: "先排除汇总作业", state: "active", projects: [keyOf(0)], change: { kind, reason: "", fromRevision: null }, ...over } }) as unknown as Memory;
const settled = (id: string, atMs: number, spent: string, state = 2, done = true) => {
  const r = run(state, done) as any;
  return { ...r, run: { ...r.run, id, updated_at_ms: String(atMs), expires_at_ms: "9000000000000" }, claim: { ...r.claim, spent } };
};
function input(rows: any[], over: Partial<BriefInput> = {}): BriefInput {
  const s = snapshot(rows, { agents: { value: [agent({ runtime: "bounded-process-v1" }), agent({ id: hex("1e"), workspace_hash: WS[1] })] }, memberships: { value: [member({ expires_at_ms: "9000000000000" })] } });
  const nowMs = over.nowMs ?? sh(D2, "20:00");
  const now = BigInt(nowMs);
  return { snapshot: s, now, nowMs, reachable: true, inbox: inbox({ snapshot: s, now, reachable: true, profile: { humanId: ME } }), day: D2, zone: SH, chosen: null, reviews: new Map(), memories: [], ...over };
}

test("a day is the chosen zone's calendar day, also across midnight and a change of zone", () => {
  assert.equal(dayOf(sh(D2, "23:59"), SH), D2);
  assert.equal(dayOf(sh(D2, "23:59") + 60_000, SH), D3);
  assert.equal(dayOf(sh(D2, "07:59"), "UTC"), D1);
  assert.equal(addDays("2027-03-01", -1), "2027-02-28");
  const g = mine(0, { state: 3, metrics: [verified()], next_kr: "1", acceptance_record: hex("4"), accepted_by_human: ME, accepted_at_ms: String(sh(D2, "07:30")) });
  const count = (day: string, zone: string) => dailyBrief(input([g], { day, zone })).totals.delivered;
  assert.deepEqual([count(D2, SH), count(D1, SH), count(D1, "UTC"), count(D2, "UTC")], [1, 0, 1, 0]);
  // Over two days in a row it is one result in every zone.
  for (const zone of [SH, "UTC", "America/Los_Angeles"]) assert.equal(count(D1, zone) + count(D2, zone) + count("2026-12-31", zone), 1);
});

test("several rounds are one result, and late or repeated records change no earlier day", () => {
  const g = mine(0);
  const id = g.okr.id;
  const rounds = [review(id, 1, "returned", sh(D1, "22:00")), review(id, 2, "returned", sh(D2, "09:00")), review(id, 3, "accepted", sh(D2, "10:00")), review(id, 4, "accepted", sh(D3, "09:00"))];
  const on = (day: string, reviews: Review[] = rounds) => dailyBrief(input([g], { day, nowMs: sh(D3, "20:00"), reviews: new Map([[id, reviews]]) })).projects[0];
  assert.deepEqual([on(D1).delivered.length, on(D1).returned.length], [0, 1]);
  const second = on(D2);
  assert.deepEqual(second.delivered.map((d) => [d.kind, d.returns, d.rounds]), [["diagnosis", 2, 3]]);
  assert.equal(second.returned.length, 1);
  assert.deepEqual([on(D3).delivered.length, on(D3).updated.length], [0, 1]);
  // Delivered twice, out of order, or read by two devices at once.
  assert.deepEqual(on(D2, [...rounds].reverse().concat(rounds)), second);
  // Yesterday's record that arrives today belongs to yesterday.
  const late = [...rounds, review(id, 5, "returned", sh(D1, "23:00"))];
  assert.equal(on(D1, late).returned.length, 2);
  assert.equal(on(D3, late).returned.length, 0);
  // Later acceptance of the whole goal is not a second result.
  const whole = mine(0, { id, state: 3, metrics: [verified()], next_kr: "1", acceptance_record: hex("4"), accepted_by_human: ME, accepted_at_ms: String(sh(D3, "11:00")) });
  const last = dailyBrief(input([whole], { day: D3, nowMs: sh(D3, "20:00"), reviews: new Map([[id, rounds]]) })).projects[0];
  assert.deepEqual([last.delivered.length, last.updated.length], [0, 2]);
});

test("two projects: delivered, active, waiting, problem and quiet, each leading to its task", () => {
  const active = mine(0, { managed_agent: hex("e") }, [settled(hex("2"), sh(D2, "08:00"), "3"), settled(hex("2"), sh(D2, "08:00"), "3"), settled(hex("3"), sh(D1, "08:00"), "9")]);
  const still = mine(1, { managed_agent: hex("1e") });
  const broken = mine(1, { managed_agent: hex("1e") }, [settled(hex("4"), sh(D1, "18:00"), "0", 4, false)]);
  const b = dailyBrief(input([active, still, broken], { memories: [method(1, sh(D2, "11:00"), "created"), method(2, sh(D2, "12:00"), "revised")] }));
  const [p1, p2] = [keyOf(0), keyOf(1)].map((k) => b.projects.find((p) => p.project.key === k)!);
  assert.equal(p1.progress[0].state, "moved");
  // The same Run read twice is spent once; yesterday's is not today's.
  assert.deepEqual(p1.toolCalls, { known: 3n, unknownGoals: 0, runs: 1 });
  // agent-manager reports no count: unknown, not zero.
  assert.deepEqual(p2.toolCalls, { known: 0n, unknownGoals: 2, runs: 0 });
  assert.equal(p2.progress.find((p) => p.okrId === still.okr.id)!.state, "still");
  // Open since yesterday: shown, but not as new.
  assert.deepEqual(p2.waiting.map((w) => [w.item.kind, w.isNew, w.sinceDay]), [["recover", false, D1]]);
  assert.equal(p2.waiting[0].item.to, `okrs/${broken.okr.id}/actions`);
  assert.deepEqual([b.totals.waiting, b.totals.newWaiting, b.totals.blocked], [1, 0, 1]);
  // One method, confirmed and then edited, is one new method.
  assert.deepEqual([b.totals.lessons, p1.lessons.length, p2.lessons.length], [1, 2, 0]);
  const chosen = dailyBrief(input([active, still, broken], { chosen: [keyOf(0)] }));
  assert.deepEqual(chosen.projects.map((p) => p.project.key), [keyOf(0)]);
  assert.equal(chosen.totals.waiting, 0);
});

test("sent along, used and helpful are three different counts", () => {
  const g = mine(0);
  const u = (id: string, agentSaid: string | null, effect: string | null) => ({ id, title: id, revision: "1", recordId: hex("1"), agent: agentSaid, note: "", effect });
  const b = dailyBrief(input([g], { reviews: new Map([[g.okr.id, [review(g.okr.id, 1, "accepted", sh(D2, "10:00"), [u("a", "applied", "helped"), u("b", "applied", null), u("c", "skipped", null), u("d", null, "misled")])]]]) }));
  assert.equal(b.projects[0].uses.length, 4);
  assert.deepEqual([b.totals.applied, b.totals.helped], [2, 1]);
});

test("what was not read is said, and an old brief opens nothing that is closed now", () => {
  const g = mine(0, {}, null as any);
  const b = dailyBrief(input([g], { reviews: new Map([[g.okr.id, null]]), memories: null }));
  assert.equal(b.partial, true);
  assert.equal(b.projects[0].missing, 2);
  assert.equal(b.projects[0].toolCalls.unknownGoals, 1);
  assert.equal(b.projects[0].progress[0].state, "unknown");
  const off = input([g]);
  assert.equal(dailyBrief({ ...off, reachable: false, inbox: inbox({ snapshot: off.snapshot, now: off.now, reachable: false }) }).waitingKnown, false);
  // Another organization's goals are not in this one's brief.
  const other = mine(0, { org_id: hex("f") });
  assert.deepEqual(dailyBrief(input([other])).projects.flatMap((p) => p.project.goals), []);
  // Only the choice of projects and the zone is kept on the device.
  const kept = new Map<string, string>();
  const store = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) };
  savePrefs(ORG, { zone: "UTC", chosen: [keyOf(0), keyOf(0, hex("f"))] }, store);
  assert.deepEqual(loadPrefs(ORG, store, SH), { zone: "UTC", chosen: [keyOf(0)] });
  assert.deepEqual(loadPrefs(hex("f"), store, SH), { zone: SH, chosen: null });
  kept.set([...kept.keys()][0], JSON.stringify({ zone: "Mars/Base" }));
  assert.equal(loadPrefs(ORG, store, SH).zone, SH);
});

test("the card links every line and never shows a missing amount as zero", async () => {
  const g = mine(1, { managed_agent: hex("1e") });
  const i = input([g], { reviews: new Map([[g.okr.id, [review(g.okr.id, 1, "returned", sh(D2, "09:00")), review(g.okr.id, 2, "accepted", sh(D2, "10:05"))]]]) });
  const b = dailyBrief(i).projects.find((p) => p.project.key === keyOf(1))!;
  let r: any;
  await act(async () => {
    r = create(h(AppContext.Provider, { value: { snapshot: i.snapshot, okrTexts: new Map([[g.okr.id, { objective: "看 PR" }]]) } as any }, h(LangProvider, { value: "zh" }, h(ProjectBriefCard, { b, zone: SH, name: "web" }))));
  });
  const text = JSON.stringify(r.toJSON());
  for (const w of ["看 PR", "10:05", "诊断已接受，目标还没有完成", "退回 1 次后通过", "工具次数", "未知", "模型用量和费用未知"]) assert.ok(text.includes(w), w);
  const links = r.root.findAllByType("a").map((a: any) => a.props.href);
  assert.ok(links.length >= 3 && links.every((x: string) => x.startsWith("#/")));
  assert.ok(links.includes(`#/okrs/${g.okr.id}/diagnosis`));
});
