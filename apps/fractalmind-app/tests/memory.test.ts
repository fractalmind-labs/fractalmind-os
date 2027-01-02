import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { decide, reviewItems, submission, type Review } from "../src/diagnosis-review";
import {
  candidates,
  changeMemory,
  experience,
  leaks,
  matchMemory,
  memoryLogicalId,
  MEMORY_PREFIX,
  newMemory,
  parseMemory,
  parseMemoryHistory,
  shareMemory,
  TEXT_FIELDS,
  usage,
  type Match,
  type Memory,
  type MemoryBody,
  type MemoryText,
} from "../src/memory";
import { parseReport } from "../src/run-receipts";
import { deliveryTask } from "../src/okr-delivery";
import { Btn, LangProvider } from "../src/v2/ui";
import { ExperiencePick, MemoryEditor, UsageList } from "../src/v2/memory";
import { device, fakeChain, HUMAN, ORG } from "./helpers/ledger-fixture";
import { goal, hex } from "./helpers/org-fixture";

const zh = (a: string) => a;
const DAY = 24 * 3600_000;
const T = 1_800_000_000_000;
const A = `${ORG}/${hex("b")}/${"1".repeat(64)}`,
  B = `${ORG}/${hex("b")}/${"2".repeat(64)}`;
const REPO = "fractalmind-labs/fractalmind-os";
const uuid = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const PR = (n: number, repo = REPO) => `诊断 https://github.com/${repo}/pull/${n}：为什么失败`;

/** A real accepted report: attempt 2 of run 45916792939, PR #133. */
async function reviewed(decision: "accepted" | "returned", n: 1 | 2 = 2): Promise<Review> {
  const s = (await submission({ source: "agent", ref: "a".repeat(32), atMs: T, body: readFileSync(new URL(`./fixtures/ci-report-207-attempt-${n}.json`, import.meta.url), "utf8") }))!;
  const id = s.report.identity;
  const reading = { state: "ok" as const, readAtMs: T, prHead: id.runHead, runHead: id.runHead, runInPr: true, latestAttempt: 2, failed: [{ id: id.jobId, name: s.report.failure!.job, steps: [{ number: 5, name: "Build, vet and test" }] }] };
  const okr = goal({ owner_human: HUMAN, spec_record: hex("6"), spec_revision: "1" }).okr;
  const d = decide({ okr, owner: true, s, items: reviewItems(s, reading, PR(133), true), reading, latestHash: s.hash, reviews: [], nowMs: T, decision, returned: [{ item: "failure", reason: "x" }], note: "", humanId: HUMAN });
  return { recordId: hex("7"), revision: "2", atMs: T, device: "", decision: d, report: s.report };
}
/** One device's library, with the chain behind it. */
async function library(c = fakeChain()) {
  const d = await device(c);
  const save = async (body: MemoryBody, base: string) => {
    const q = (await d.ledger.prepare({ requestId: `${body.id}:${base}:${JSON.stringify(body)}`, kind: "evidence", logicalId: memoryLogicalId(body.id), expectedRevision: base, value: body, guard: async () => {} })) as any;
    assert.equal((await d.ledger.submit(q)).status, "confirmed");
  };
  const heads = async () => (await d.ledger.heads("evidence", MEMORY_PREFIX)).rows.map((r) => parseMemory(r.entry, ORG, r.logicalId)!);
  const versions = async (id: string) => parseMemoryHistory(await d.ledger.history("evidence", memoryLogicalId(id)), ORG, memoryLogicalId(id));
  return { c, save, heads, versions };
}
const reasons = (ms: Match[]) => ms.map((m) => m.why);

test("only an accepted result suggests anything, and the suggestion is a method, not the old answer", async () => {
  const accepted = await reviewed("accepted");
  assert.deepEqual(candidates(await reviewed("returned", 1), zh), []);
  const list = candidates(accepted, zh);
  assert.deepEqual(list.map((c) => c.title), ["先排除只做汇总的作业", "以日志里的受检提交为准", "从第一个失败的测试读起"]);
  const text = JSON.stringify(list);
  for (const old of ["6f31a54c", "45916792939", "TestTmux", "fractalmind-envd", "CI result", "discovery_test", "133"]) assert.ok(!text.includes(old), old);
  for (const c of list) assert.deepEqual(leaks(c), []);
  // English reads the same rules.
  assert.equal(candidates(accepted, (_z, e) => e).length, 3);
  const plain = structuredClone(accepted);
  plain.decision.report = {};
  assert.equal(candidates(plain, zh).length, 1);
});

test("what would tie a method to the old case or leak it must go before it can be saved", async () => {
  const review = await reviewed("accepted");
  const good = candidates(review, zh)[0];
  const found = (action: string) => leaks({ ...good, action }).map((l) => l.leak);
  assert.deepEqual(found("先看 6f31a54c3b85"), ["commit"]);
  assert.deepEqual(found("见 https://example.com/x"), ["link"]);
  assert.deepEqual(found("和 #133 一样"), ["number"]);
  assert.deepEqual(found("运行 45916792939"), ["number"]);
  assert.deepEqual(found("问 a.b@example.com"), ["person"]);
  assert.deepEqual(found("看 /Users/li/app"), ["path"]);
  assert.ok(found("token ghp_abcdefghijklmnopqrstuvwxyz0123456789").includes("secret"));
  assert.deepEqual(found("第 2 次重跑后只看最新一次，超过 20 分钟算超时"), []);
  const make = (text: MemoryText) => newMemory({ id: uuid(1), text, review, project: A, nowMs: T });
  assert.throws(() => make({ ...good, action: "见 #133" }), /has_leaks/);
  assert.throws(() => make({ ...good, recheck: " " }), /invalid_memory/);
  const body = make(good);
  assert.deepEqual(body.projects, [A]);
  assert.deepEqual(Object.keys(body).sort(), ["action", "change", "except", "fit", "id", "projects", "recheck", "reviewByMs", "schema", "sources", "state", "title", "type", "when"]);
  await assert.rejects(async () => newMemory({ id: uuid(1), text: good, review: await reviewed("returned", 1), project: A, nowMs: T }), /not_accepted/);
});

test("two works in a row: used in the second, blocked where it does not fit, then rolled back", async () => {
  const lib = await library();
  const review = await reviewed("accepted");
  const [first, second] = candidates(review, zh);
  await lib.save(newMemory({ id: uuid(1), text: first, review, project: A, nowMs: T }), "0");
  await lib.save(newMemory({ id: uuid(2), text: second, review, project: A, nowMs: T }), "0");

  // The next task of the same kind, for another Agent, on a cleared device.
  const fresh = await library(lib.c);
  const task = { project: A, objective: PR(201), nowMs: T + DAY };
  let match = (await fresh.heads()).map((m) => matchMemory(m, task));
  assert.deepEqual(reasons(match), ["same_repository", "same_repository"]);
  const sent = experience(hex("9"), match, task)!;
  assert.deepEqual(sent.items.map((i) => [i.id, i.revision]), [[uuid(1), "1"], [uuid(2), "1"]]);
  // What the Agent gets names neither the earlier goal nor who wrote it.
  for (const old of [review.decision.binding.okrId, HUMAN, review.decision.binding.reportHash, A]) assert.ok(!JSON.stringify(sent).includes(old));
  const request = "b".repeat(32);
  const receipt = (used: object[]) =>
    parseReport({ checkedAtMs: T + DAY, sessionRunning: true, requests: [], receipts: [{ line: 1, present: [], value: { request, state: "done", at: new Date(T + DAY).toISOString(), note: "done", files: [], experience: used } }] }).receipts;
  const rows = usage(
    sent,
    receipt([
      { id: uuid(1), revision: "1", used: "applied", note: "先看了编译作业" },
      { id: uuid(2), revision: "7", used: "applied", note: "另一个版本" },
      { id: uuid(3), revision: "1", used: "applied" },
      { id: uuid(2), revision: "1", used: "great" },
    ]),
  );
  // Only an answer about the version that was sent counts.
  assert.deepEqual(rows.map((u) => [u.id, u.agent, u.note]), [[uuid(1), "applied", "先看了编译作业"], [uuid(2), null, ""]]);

  // Misuse: other project, kind, repository, organization, and an old one.
  const [m] = await fresh.heads();
  const why = (over: object) => matchMemory(m, { ...task, ...over });
  assert.deepEqual([why({ project: B }), why({ objective: "写一篇文章" }), why({ objective: PR(5, "a/b") }), why({ nowMs: T + 91 * DAY })].map((x) => [x.fits, x.why]), [
    [false, "other_project"],
    [false, "other_kind"],
    [false, "other_repository"],
    [false, "review_due"],
  ]);
  assert.equal(experience(hex("9"), [why({ project: B })], { ...task, project: B }), null);
  // A person may still send one from another repository, and it says so.
  assert.equal(experience(hex("9"), [why({ objective: PR(5, "a/b") })], { ...task, objective: PR(5, "a/b") })!.items[0].why, "person_chose:other_repository");
  assert.equal(parseMemory({ recordId: "", revision: "1", writerHuman: HUMAN, writerDevice: "", createdAtMs: 1, value: m.body }, hex("f"), memoryLogicalId(m.body.id)), null);

  // A bad edit, switched off, then the checked version restored.
  await fresh.save(changeMemory({ now: m, kind: "revised", reason: "更短", text: { ...m.body, action: "只看最后一个作业。" }, nowMs: T + 2 * DAY }), "1");
  let now = (await fresh.versions(uuid(1)))[0];
  await fresh.save(changeMemory({ now, kind: "disabled", reason: "把人带偏了", nowMs: T + 3 * DAY }), "2");
  now = (await fresh.versions(uuid(1)))[0];
  match = (await fresh.heads()).map((x) => matchMemory(x, { ...task, nowMs: T + 3 * DAY }));
  assert.deepEqual(reasons(match), ["disabled", "same_repository"]);
  // Even one chosen on an old screen is not sent once it is off.
  assert.deepEqual(experience(hex("9"), [{ memory: now, fits: true, why: "same_kind" }], task), null);
  const versions = await fresh.versions(uuid(1));
  assert.throws(() => changeMemory({ now, kind: "restored", reason: "r", to: versions[0], nowMs: T }), /invalid_memory/);
  await fresh.save(changeMemory({ now, kind: "restored", reason: "回到核对过的版本", to: versions[2], nowMs: T + 4 * DAY }), "3");
  const [back] = await fresh.versions(uuid(1));
  assert.equal(back.revision, "4");
  assert.equal(back.body.action, first.action);
  assert.deepEqual(back.body.change, { kind: "restored", reason: "回到核对过的版本", fromRevision: "1" });
  // The earlier work still finds exactly the version that went with it.
  const used = sent.items[0];
  const original = (await fresh.versions(uuid(1))).find((v) => v.recordId === used.recordId)!;
  assert.equal(original.revision, "1");
  assert.equal(original.body.action, used.action);
  // An edit made from an old version does not replace the newest.
  await assert.rejects(lib.save(changeMemory({ now: m, kind: "disabled", reason: "x", nowMs: T }), "1"), { code: "state_changed" });
});

test("a copy for another project carries only what a person picked, inside one organization", async () => {
  const review = await reviewed("accepted");
  const body = newMemory({ id: uuid(1), text: candidates(review, zh)[0], review, project: A, nowMs: T });
  const from: Memory = { revision: "3", recordId: hex("1"), atMs: T, writerHuman: HUMAN, body };
  const copy = shareMemory({ id: uuid(5), from, fields: ["title", "when", "action", "recheck"], projects: [B], nowMs: T });
  assert.equal(copy.except, "");
  assert.deepEqual(copy.sources, [{ kind: "shared", memoryId: uuid(1), revision: "3" }]);
  assert.equal(copy.fit.repository, null);
  for (const old of [review.decision.binding.okrId, REPO, A]) assert.ok(!JSON.stringify(copy).includes(old));
  const share = (projects: string[], state = body.state) => () => shareMemory({ id: uuid(5), from: { ...from, body: { ...body, state } }, fields: [...TEXT_FIELDS], projects, nowMs: T });
  assert.throws(share([]), /invalid_memory/);
  assert.throws(share([A]), /invalid_memory/);
  assert.throws(share([`${hex("f")}/${hex("b")}/${"2".repeat(64)}`]), /invalid_memory/);
  assert.throws(share([B], "disabled"), /invalid_memory/);
  const archived = changeMemory({ now: from, kind: "archived", reason: "不用了", nowMs: T });
  assert.equal(matchMemory({ ...from, body: archived }, { project: A, objective: PR(1), nowMs: T }).why, "archived");
  assert.throws(() => changeMemory({ now: { ...from, body: archived }, kind: "enabled", reason: "x", nowMs: T }), /archived/);
  assert.throws(() => changeMemory({ now: from, kind: "disabled", reason: " ", nowMs: T }), /reason_needed/);
});

test("the Agent is told these are suggestions, and the screens say where each stands", async () => {
  const input = { objective: PR(1), deadlineMs: String(T), okrId: hex("9"), requestId: "a".repeat(32) };
  assert.match(deliveryTask({ ...input, experience: true }), /\{EXPERIENCE_PATH\}[\s\S]*Collect new evidence[\s\S]*no result, approval or permission/);
  assert.ok(!deliveryTask(input).includes("EXPERIENCE"));
  const draw = async (node: React.ReactNode) => {
    let view: any;
    await act(async () => {
      view = create(h(LangProvider, { value: "zh" }, node));
    });
    return view;
  };
  const review = await reviewed("accepted");
  const body = newMemory({ id: uuid(1), text: candidates(review, zh)[0], review, project: A, nowMs: T });
  const memory: Memory = { revision: "3", recordId: hex("1"), atMs: T, writerHuman: HUMAN, body };
  const off: Memory = { ...memory, body: { ...body, id: uuid(2), title: "旧做法", state: "disabled" } };
  const task = { project: A, objective: PR(1), nowMs: T };
  const use = { wanted: true, state: { rows: [], unreadable: 0 }, matches: [matchMemory(memory, task), matchMemory(off, task)], on: (m: Match) => m.fits, toggle: () => {}, take: async () => null };
  const view = await draw(h(ExperiencePick, { use }));
  const text = JSON.stringify(view.toJSON());
  for (const w of ["先排除只做汇总的作业", "v", "同一项目、同一仓库的失败检查", "旧做法", "已停用", "权限都不会带过去"]) assert.ok(text.includes(w), w);
  const boxes = view.root.findAllByType("input");
  assert.deepEqual(boxes.map((b: any) => [b.props.checked, b.props.disabled]), [[true, false], [false, true]]);
  const edit = JSON.stringify((await draw(h(MemoryEditor, { value: { ...body, action: "见 #133" }, onChange: () => {} }))).toJSON());
  assert.ok(edit.includes("请先去掉："));
  const list = await draw(h(UsageList, { rows: [{ id: uuid(1), revision: "3", recordId: hex("1"), title: "x", agent: "misfit", note: "没有汇总作业", effect: "misled" }] }));
  const shown = JSON.stringify(list.toJSON());
  for (const w of ["Agent 说不适用", "没有汇总作业", "带偏了"]) assert.ok(shown.includes(w), w);
  assert.equal(list.root.findAllByType(Btn).length, 0);
});
