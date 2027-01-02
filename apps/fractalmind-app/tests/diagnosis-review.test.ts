import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { goalPullRequest, parseCiReport, reportHash } from "../src/ci-report";
import { readCi, type CiObservation, type CiReading } from "../src/ci-source";
import {
  bindingOf,
  decide,
  decisionRequestId,
  obstacles,
  outdated,
  parseHistory,
  returnMessage,
  returnRequestId,
  reviewItems,
  reviewLogicalId,
  submission,
  type Decision,
  type Submission,
} from "../src/diagnosis-review";
import { deliveryTask, instructAgent } from "../src/okr-delivery";
import { Btn, LangProvider } from "../src/v2/ui";
import { Decide, ReportFacts, ReviewHistory } from "../src/v2/diagnosis-review";
import { device, fakeChain, HUMAN } from "./helpers/ledger-fixture";
import { goal, hex } from "./helpers/org-fixture";

// Two attempts of one real run of PR #133 of this repository, and what GitHub's
// public API says about each (read 2027-01-02).
const body = (n: 1 | 2) => readFileSync(new URL(`./fixtures/ci-report-207-attempt-${n}.json`, import.meta.url), "utf8");
const RUN_HEAD = "6f31a54c3b8540c4a8297b32afb8880f5fb72aee";
const GO = "Go (runtime/fractalmind-envd)";
const JOB = { 1: 140237896469, 2: 140243555194 };
const failedJobs = (n: 1 | 2) => [
  { id: JOB[n], name: GO, steps: [{ number: 5, name: "Build, vet and test" }] },
  { id: 1, name: "CI result", steps: [{ number: 2, name: "Fail if any job failed or was cancelled" }] },
];
const T = 1_800_000_000_000;
// The PR as it was while that run was its newest commit.
const github = (n: 1 | 2, over: Partial<CiObservation> = {}): CiObservation => ({ state: "ok", readAtMs: T, prHead: RUN_HEAD, runHead: RUN_HEAD, runInPr: true, latestAttempt: 2, failed: failedJobs(n), ...over });
const OBJECTIVE = "诊断 https://github.com/fractalmind-labs/fractalmind-os/pull/133：为什么失败";
const take = async (n: 1 | 2, source: Submission["source"] = "agent", change?: (r: any) => void) => {
  const raw = JSON.parse(body(n));
  change?.(raw);
  return (await submission({ source, ref: String(n).repeat(32), atMs: T + n, body: JSON.stringify(raw) }))!;
};
const row = goal({ owner_human: HUMAN, agreement_version: "2", spec_record: hex("6"), spec_revision: "1" });
const okr = row.okr;
const facts = (items: ReturnType<typeof reviewItems>) => Object.fromEntries(items.map((i) => [i.id, `${i.level}:${i.finding}`]));
const ask = (s: Submission, reading: CiReading | null, over: Record<string, unknown> = {}) => ({
  okr,
  owner: true,
  s,
  items: reviewItems(s, reading, OBJECTIVE, true),
  reading,
  latestHash: s.hash,
  reviews: [],
  nowMs: T + 1000,
  ...over,
});
const verdict = (s: Submission, reading: CiReading | null, decision: Decision["decision"], over: Record<string, unknown> = {}) =>
  decide({ ...ask(s, reading, over), decision, returned: [{ item: "failure", reason: "  步骤不对，请重看  " }], note: "ok", humanId: HUMAN });

test("only what the App itself read on GitHub counts as checked", async () => {
  const s = await take(2);
  assert.deepEqual(facts(reviewItems(s, null, OBJECTIVE)), { goal: "verified:match", identity: "claimed:unchecked", failure: "claimed:unchecked", evidence: "claimed:unchecked", causes: "claimed:unchecked" });
  // The Host's own reading ranks above a claim and below a check.
  assert.equal(facts(reviewItems(await take(2, "host"), null, OBJECTIVE)).failure, "observed:unchecked");
  assert.deepEqual(facts(reviewItems(s, github(2), OBJECTIVE)), { goal: "verified:match", identity: "verified:match", failure: "verified:match", evidence: "claimed:unchecked", causes: "claimed:unchecked" });
  // A wrong step, another PR, a cause called proven, and no log at all.
  const wrong = await take(2, "agent", (r) => {
    r.failure.step = "Lint";
    r.possible_causes[0].proven = true;
    r.evidence = [];
  });
  const f = facts(reviewItems(wrong, github(2), "诊断 https://github.com/a/b/pull/133：x"));
  assert.deepEqual(f, { goal: "claimed:mismatch", identity: "verified:match", failure: "claimed:mismatch", evidence: "claimed:missing", causes: "claimed:mismatch" });
  // The summary job failed too, but it is not where the failure is.
  const summary = await take(2, "agent", (r) => (r.identity.job_id = 999));
  assert.equal(facts(reviewItems(summary, github(2), OBJECTIVE)).failure, "claimed:mismatch");
});

test("nothing passes on a claim, missing evidence or an unreadable check", async () => {
  const s = await take(2);
  assert.deepEqual(obstacles(ask(s, github(2))), []);
  assert.deepEqual(obstacles(ask(s, github(2), { items: reviewItems(s, github(2), OBJECTIVE) })), ["log_not_seen"]);
  assert.ok(obstacles(ask(s, { state: "unreadable", why: "no_access", readAtMs: T })).includes("unchecked"));
  assert.ok(obstacles(ask(s, null)).includes("unchecked"));
  assert.ok(obstacles(ask(s, github(2), { nowMs: T + 6 * 60_000 })).includes("old_reading"));
  assert.ok(obstacles(ask(s, github(2), { owner: false })).includes("not_owner"));
  assert.ok(obstacles(ask(s, github(2), { okr: { ...okr, state: 2 } })).includes("not_active"));
  const vague = await take(2, "agent", (r) => {
    r.status = "insufficient";
    delete r.failure;
    r.evidence = [];
  });
  assert.deepEqual(obstacles(ask(vague, github(2))).sort(), ["missing", "not_located"]);
  assert.throws(() => verdict(vague, github(2), "accepted"), { code: "not_acceptable" });
  // It can still be sent back.
  assert.equal(verdict(vague, github(2), "returned").returned[0].reason, "步骤不对，请重看");
});

test("two attempts of one run: the first cannot stand for the second", async () => {
  const first = await take(1),
    second = await take(2);
  assert.equal(first.report.identity.runId, second.report.identity.runId);
  assert.equal(first.report.identity.runHead, second.report.identity.runHead);
  assert.notEqual(first.hash, second.hash);
  assert.deepEqual(outdated(bindingOf(first, okr, null), { okr, reading: github(1), latestHash: first.hash }), ["rerun"]);
  assert.ok(obstacles(ask(first, github(1))).includes("stale"));
  // Attempt 1's job is not in attempt 2.
  assert.equal(facts(reviewItems(first, github(2), OBJECTIVE)).failure, "claimed:mismatch");
  const accepted = bindingOf(second, okr, github(2));
  const now = (reading: CiReading, over: Record<string, unknown> = {}, latestHash = second.hash) => outdated(accepted, { okr: { ...okr, ...over }, reading, latestHash });
  assert.deepEqual(now(github(2)), []);
  assert.deepEqual(now(github(2, { latestAttempt: 3 })), ["rerun"]);
  // Today the PR has a later commit: the same report is history.
  assert.deepEqual(now(github(2, { prHead: "6dacce98219da8259eda5374e307ffbda90a6de1" })), ["new_commit"]);
  assert.deepEqual(now(github(2), { agreement_version: "3" }), ["agreement_changed"]);
  assert.deepEqual(now(github(2), {}, first.hash), ["new_report"]);
  assert.deepEqual(now({ state: "unreadable", why: "unavailable", readAtMs: T }), ["unreadable"]);
});

test("a diagnosis is returned, done again and accepted, and every step stays in the record", async () => {
  const c = fakeChain();
  const a = await device(c);
  const kind = "evidence" as const,
    logicalId = reviewLogicalId(okr);
  const save = async (d: Decision, base: string, who = a) => {
    const q = (await who.ledger.prepare({ requestId: await decisionRequestId(d, base), kind, logicalId, expectedRevision: base, value: d, guard: async () => {} })) as any;
    return q.status ? q : who.ledger.submit(q);
  };
  const first = await take(1);
  const returned = verdict(first, github(1), "returned");
  await save(returned, "0");
  let past = parseHistory(await a.ledger.history(kind, logicalId), okr.id);
  assert.equal(past.reviews.length, 1);
  // The same report cannot be decided twice; a second press finds the first.
  assert.throws(() => verdict(first, github(1), "returned", { reviews: past.reviews }), { code: "already_decided" });
  assert.equal((await save({ ...returned, binding: { ...returned.binding, readAtMs: 1 } }, "0")).status, "confirmed");
  assert.equal(c.rows.length, 1);

  const message = returnMessage(past.reviews[0]);
  for (const part of ["Diagnosis returned: failing job and step: 步骤不对，请重看", "run 45916792939 attempt 1", "agreement v2", first.hash.slice(0, 16), "Do not repair"]) assert.ok(message.includes(part), part);
  const calls: any[] = [];
  const tell = async () =>
    instructAgent({ okrId: okr.id, agreementVersion: "2", home: "/h", agent: "main", text: message, requestId: await returnRequestId(past.reviews[0].recordId), reportOn: goalPullRequest(OBJECTIVE)!, native: async (_c, args) => (calls.push(args), true) });
  await tell();
  await tell();
  // The Home keeps one request per ID, so telling twice is one instruction.
  assert.equal(calls[0].request.id, calls[1].request.id);
  assert.match(calls[0].request.summary, /^Diagnosis returned: failing job and step/);
  assert.ok(calls[0].message.includes(`.fractalmind/reports/${calls[0].request.id}.json`));

  const second = await take(2);
  const accepted = verdict(second, github(2), "accepted", { reviews: past.reviews });
  await save(accepted, "1");
  // Another device, with nothing cached, rebuilds both decisions.
  const b = await device(c);
  past = parseHistory(await b.ledger.history(kind, logicalId), okr.id);
  assert.deepEqual(past.reviews.map((r) => [r.decision.decision, r.decision.binding.attempt, r.report.identity.jobId]), [["accepted", 2, JOB[2]], ["returned", 1, JOB[1]]]);
  assert.deepEqual(past.reviews[0].decision.effects, { startsRepair: false, authorizesMerge: false, completesKr: false });
  // A card opened before the acceptance cannot decide any more.
  await assert.rejects(save(verdict(second, github(2), "returned"), "1", b), { code: "state_changed" });
  // Bodies that are not this goal's, or name another person, are not decisions.
  const forged = { revision: "1", truncated: false, entries: [{ recordId: hex("1"), revision: "1", writerHuman: hex("2"), writerDevice: "", createdAtMs: 1, value: accepted }] };
  assert.deepEqual(parseHistory(forged, okr.id), { reviews: [], unreadable: 1 });
  assert.equal(parseHistory(await b.ledger.history(kind, logicalId), hex("3")).unreadable, 2);
});

test("GitHub is read without a credential, and only the named attempt answers", async () => {
  const s = await take(2);
  const { identity } = s.report;
  const asked: string[] = [];
  const base = "https://api.github.com/repos/fractalmind-labs/fractalmind-os/";
  const repo = { full_name: "fractalmind-labs/fractalmind-os" };
  const job = (id: number, name: string, step: string, over = {}) => ({ id, run_id: identity.runId, run_attempt: 2, name, conclusion: "failure", steps: [{ number: 1, name: "ok", conclusion: "success" }, { number: 5, name: step, conclusion: "failure" }], ...over });
  const answers: Record<string, unknown> = {
    "pulls/133": { number: 133, head: { sha: "6dacce98219da8259eda5374e307ffbda90a6de1" }, base: { repo } },
    "actions/runs/45916792939": { id: identity.runId, run_attempt: 2 },
    "actions/runs/45916792939/attempts/2": { id: identity.runId, run_attempt: 2, head_sha: RUN_HEAD, repository: repo },
    "actions/runs/45916792939/attempts/2/jobs?per_page=100&page=1": { total_count: 1, jobs: [job(JOB[2], GO, "Build, vet and test")] },
    "pulls/133/commits?per_page=100&page=1": [{ sha: RUN_HEAD }],
  };
  const fetcher = (over: Record<string, unknown> = {}, status = 200, headers = {}) => async (url: string, init: RequestInit) => {
    asked.push(url);
    assert.equal(init.method, "GET");
    assert.equal(init.credentials, "omit");
    assert.ok(!JSON.stringify(init.headers).toLowerCase().includes("authorization"));
    return new Response(JSON.stringify({ ...answers, ...over }[url.slice(base.length)]), { status, headers });
  };
  const ok = (await readCi(identity, fetcher(), () => T)) as CiObservation;
  assert.equal(ok.state, "ok");
  assert.deepEqual(ok.failed, [{ id: JOB[2], name: GO, steps: [{ number: 5, name: "Build, vet and test" }] }]);
  assert.equal(ok.runInPr, true);
  assert.ok(asked.every((u) => u.startsWith(base)) && !asked.some((u) => u.includes("logs")));
  const why = async (f: ReturnType<typeof fetcher>) => ((await readCi(identity, f, () => T)) as any).why;
  assert.equal(await why(fetcher({ "actions/runs/45916792939/attempts/2/jobs?per_page=100&page=1": { total_count: 1, jobs: [job(JOB[1], GO, "x", { run_attempt: 1 })] } })), "wrong_record");
  assert.equal(await why(fetcher({ "pulls/133": { number: 133, head: { sha: RUN_HEAD }, base: { repo: { full_name: "a/b" } } } })), "wrong_record");
  assert.equal(await why(fetcher({}, 404)), "no_access");
  assert.equal(await why(fetcher({}, 403, { "x-ratelimit-remaining": "0" })), "rate_limited");
  assert.equal(await why((async () => Promise.reject(new Error("offline"))) as any), "unavailable");
});

test("a report is refused unless it is whole, and its text stays text", async () => {
  const raw = JSON.parse(body(2));
  assert.equal(parseCiReport(raw).status, "located");
  for (const change of [
    (r: any) => (r.schema = "x"),
    (r: any) => (r.identity.run_head_sha = "HEAD"),
    (r: any) => (r.identity.repository = "a/../b"),
    (r: any) => (r.identity.attempt = 0),
    (r: any) => (r.evidence[0].lines = []),
    (r: any) => delete r.identity,
  ]) {
    const bad = structuredClone(raw);
    change(bad);
    assert.throws(() => parseCiReport(bad));
  }
  const marked = structuredClone(raw);
  marked.failure.job = "a\u202eb\u0007";
  assert.equal(parseCiReport(marked).failure!.job, "ab");
  // A missing "proven" is not a modest one.
  delete marked.possible_causes[0].proven;
  assert.equal(parseCiReport(marked).causes[0].proven, true);
  assert.equal(await submission({ source: "agent", ref: "r", atMs: 1, body: "not json" }), null);
  assert.equal(await reportHash("a"), "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb");
  assert.equal(goalPullRequest("https://github.com/a/b/pull/1 https://github.com/a/b/pull/2"), null);
  const task = (objective: string) => deliveryTask({ objective, deadlineMs: "1800000000000", okrId: okr.id, requestId: "a".repeat(32) });
  assert.ok(task(OBJECTIVE).includes(`.fractalmind/reports/${"a".repeat(32)}.json`));
  assert.ok(!task("写一篇文章").includes(".fractalmind/reports"));
});

test("the card names the check, who confirmed what, and what accepting leaves undone", async () => {
  const s = await take(2);
  const items = reviewItems(s, github(2), OBJECTIVE);
  const t = (zh: string) => zh;
  const draw = async (node: React.ReactNode) => {
    let view: any;
    await act(async () => {
      view = create(h(LangProvider, { value: "zh" }, node));
    });
    return view;
  };
  const shown = JSON.stringify((await draw(h(ReportFacts, { report: s.report, items }))).toJSON());
  for (const w of ["6f31a54c3b85", "45916792939", "第 2 次", GO, "已独立核对", "只是 Agent 声明", "推断，未证实"]) assert.ok(shown.includes(w), w);

  const pressed: string[] = [];
  const props = { t, items, busy: false, mode: "view" as const, setMode: () => {}, reasons: {}, setReasons: () => {}, note: "", setNote: () => {}, sawLog: false, setSawLog: () => {}, hasLog: true, quote: null, kind: null, onPrepare: (k: string) => pressed.push(k), onSign: () => {}, onCancel: () => {} };
  const view = await draw(h(Decide, { ...props, blocked: ["log_not_seen"] as any }));
  const text = JSON.stringify(view.toJSON());
  for (const w of ["不会开始修复，不授权合并", "先在 GitHub 上看过日志行"]) assert.ok(text.includes(w), w);
  const button = (v: any, label: string) => v.root.findAllByType(Btn).find((b: any) => b.props.label === label)!.props;
  assert.equal(button(view, "接受这份诊断").disabled, true);
  assert.equal(button(view, "退回补交").disabled, false);
  const empty = await draw(h(Decide, { ...props, blocked: [], mode: "return", reasons: { failure: " " } }));
  assert.equal(button(empty, "下一步：查看费用").disabled, true);
  const written = await draw(h(Decide, { ...props, blocked: [], mode: "return", reasons: { failure: "x" } }));
  button(written, "下一步：查看费用").onClick();
  assert.deepEqual(pressed, ["returned"]);

  const review = { recordId: hex("1"), revision: "1", atMs: T, device: "", decision: verdict(s, github(2), "accepted"), report: s.report };
  const old = JSON.stringify((await draw(h(ReviewHistory, { reviews: [review], unreadable: 1, current: () => ["new_commit" as const], delivery: () => null }))).toJSON());
  for (const w of ["已接受诊断", "仅历史", "另有 1 条记录读不出来"]) assert.ok(old.includes(w), w);
});
