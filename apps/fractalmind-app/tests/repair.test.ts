import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { parseCiReport } from "../src/ci-report";
import type { Review } from "../src/diagnosis-review";
import { checkPatch, loadRepairs, parseRepair, repairKind, repairObstacles, repairRequest, saveRepairs, suggestedPaths, unproven, validRepairPath } from "../src/repair";
import { LangProvider } from "../src/v2/ui";
import { RepairCard } from "../src/v2/repair-card";

// A real failed check of PR #115 of this repository, and the patch envd made
// from its commit.
const fixture = (n: string) => readFileSync(new URL(`./fixtures/${n}.json`, import.meta.url), "utf8");
const report = parseCiReport(JSON.parse(fixture("ci-report-173")));
const made = fixture("repair-173");
const BASE = "19b23a51db4e1d1058e9a134d4665935c9a7394f";
const FILE = "runtime/fractalbot/internal/configv2/types.go";
const review = (decision = "accepted", r = report) => ({ recordId: "0xrev", revision: "1", atMs: 1, device: "0xd", report: r, decision: { decision, binding: { runHead: BASE, runId: 1, attempt: 1 } } }) as unknown as Review;
const okr = { state: 1, expires_at_ms: "2000", deadline_ms: "3000" } as any;
const asked = { repository: "fractalmind-labs/fractalmind-os", base: BASE, paths: [FILE], kind: "go-format" as const };
const edit = (change: (r: any) => void) => {
  const r = JSON.parse(made);
  change(r);
  return JSON.stringify(r);
};

test("a repair needs its own permission, a current source and something enforceable", () => {
  const ask = (over: object) => repairObstacles({ review: review(), okr, owner: true, outdated: [], nowMs: 1000, ...over });
  assert.deepEqual(ask({}), []);
  assert.deepEqual(ask({ review: review("returned") }), ["not_accepted"]);
  assert.deepEqual(ask({ owner: false }), ["not_owner"]);
  assert.deepEqual(ask({ okr: { ...okr, state: 2 } }), ["not_active"]);
  assert.deepEqual(ask({ nowMs: 2000 }), ["expired"]);
  for (const why of ["new_commit", "rerun", "agreement_changed", "unreadable"]) assert.deepEqual(ask({ outdated: [why] }), ["outdated"]);
  const other = parseCiReport(JSON.parse(fixture("ci-report-207-attempt-2")));
  assert.equal(repairKind(other), null);
  assert.deepEqual(ask({ review: review("accepted", other) }), ["unsupported"]);
});

test("the request names one commit and clean paths", () => {
  assert.deepEqual(suggestedPaths(report), [FILE]);
  assert.deepEqual(repairRequest(review(), " ~/code/x ", [`./${FILE}`, "", "docs/"]), { ...asked, clone: "~/code/x", paths: [FILE, "docs"] });
  for (const p of ["", ".", "..", "../x", "/etc", "a/../b", ".git/config", "-x", "a,b", "a\\b", "a\u202eb", "a."]) assert.ok(!validRepairPath(p), p);
  for (const [clone, paths] of [["relative", [FILE]], ["/x", []], ["/x", ["../y"]], ["", [FILE]]] as const) assert.throws(() => repairRequest(review(), clone, [...paths]), /invalid_request/);
  assert.throws(() => repairRequest(review("returned"), "/x", [FILE]), /invalid_request/);
});

test("only the answer to this request is taken, with what was not run", async () => {
  const r = parseRepair(made, asked);
  assert.equal(r.status, "patched");
  assert.deepEqual(r.files.map((f) => f.path), [FILE]);
  assert.deepEqual(unproven(r).map((c) => c.name), ["tests"]);
  assert.equal(await checkPatch(r.patch!.text!, r.patch!.hash), r.patch!.text);
  await assert.rejects(checkPatch(`${r.patch!.text} `, r.patch!.hash), /patch_changed/);
  for (const change of [(x: any) => (x.task.base_sha = "b".repeat(40)), (x: any) => (x.task.repository = "acme/web"), (x: any) => x.task.paths.push("docs"), (x: any) => (x.task.type = "rewrite")]) assert.throws(() => parseRepair(edit(change), asked), /other_repair/);
  for (const change of [(x: any) => (x.pushed = true), (x: any) => (x.files[0].path = "secret/x.go"), (x: any) => (x.patch = undefined), (x: any) => (x.copy = "../x"), (x: any) => (x.checks[0].result = "fine"), (x: any) => (x.status = "done")]) assert.throws(() => parseRepair(edit(change), asked), /invalid_report/);
});

test("the card asks again, rechecks the source, shows gaps and cleans up", async () => {
  const m = new Map<string, string>();
  (globalThis as any).localStorage = { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v) };
  const calls: any[] = [];
  let stale = true;
  const api = {
    make: async (r: object) => (calls.push(["make", r]), made),
    show: async (c: string) => (calls.push(["show", c]), made),
    clean: async (c: string, x: string) => void calls.push(["clean", c, x]),
  };
  const recheck = async () => ({ okr, owner: true, outdated: stale ? ["new_commit" as const] : [] });
  const mount = async () => {
    let r: any;
    await act(async () => {
      r = create(h(LangProvider, { value: "zh" }, h(RepairCard, { review: review(), okr, owner: true, outdated: [], recheck, api, nowMs: () => 1000 })));
      await new Promise((d) => setTimeout(d, 5));
    });
    return r;
  };
  let r = await mount();
  const text = () => JSON.stringify(r.toJSON());
  const button = (label: string) => r.root.findAll((x: any) => x.type === "button").find((b: any) => b.findAll(() => true).some((n: any) => n.children?.includes?.(label)));
  const press = (label: string) =>
    act(async () => {
      button(label).props.onClick();
      await new Promise((d) => setTimeout(d, 5));
    });
  await press("请求一次修复…");
  for (const w of ["接受诊断不包含修复", BASE, FILE, "不运行测试", "没有模型费用和链上费用", "不会推送"]) assert.ok(text().includes(w), w);
  assert.equal(button("生成补丁").props.disabled, true);
  const type = (id: string, value: string) => act(async () => r.root.findAll((x: any) => x.props.id === id && typeof x.type === "string")[0].props.onChange({ target: { value } }));
  const agree = () => act(async () => r.root.findAll((x: any) => x.type === "input" && x.props.type === "checkbox")[0].props.onChange({ target: { checked: true } }));
  await type("repair-clone", "~/code/x");
  await agree();
  // Changing the scope takes the agreement back.
  await type("repair-paths", FILE);
  assert.equal(button("生成补丁").props.disabled, true);
  await agree();
  await press("生成补丁");
  assert.deepEqual(calls, []);
  assert.ok(text().includes("请先重新诊断"));
  stale = false;
  await agree();
  await press("生成补丁");
  assert.deepEqual(calls, [["make", { ...asked, clone: "~/code/x" }]]);
  for (const w of ["补丁已生成，改了 1 个文件", "未运行", "没有推送、发布或合并", "RuntimeDeepSeekHarness"]) assert.ok(text().includes(w), w);
  assert.equal(loadRepairs().length, 1);
  assert.ok(!JSON.stringify(loadRepairs()).includes("code/x"));

  // Opened again, it reads the copy and repeats nothing.
  r = await mount();
  assert.equal(calls.at(-1)![0], "show");
  assert.ok(text().includes("补丁已生成"));
  await press("清理副本…");
  await press("确认删除副本");
  const copy = JSON.parse(made);
  assert.deepEqual(calls.at(-1), ["clean", copy.copy, copy.patch.sha256]);
  assert.equal(loadRepairs().length, 0);
  saveRepairs([]);
  delete (globalThis as any).localStorage;
});
