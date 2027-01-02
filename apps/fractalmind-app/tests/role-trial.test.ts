import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import type { Rom } from "../src/agents";
import { RoleCard } from "../src/RoleCard";
import type { Memory } from "../src/memory";
import { changedSince, checksFile, checksVersion, generalLeaks, loadChecks, loadTrials, passed, roleCheck, saveChecks, saveTrial, standing, trialInstructions, trialOf, type Conditions, type Trial } from "../src/role-trial";
import { LangProvider } from "../src/v2/ui";
import { RoleCheckDraft } from "../src/v2/role-check-draft";
// @ts-expect-error a build script without types
import { parseManifest, readRole } from "../scripts/build-agent-assets.mjs";

const ROOT = new URL("../../../roms/agent-os-roms/roms/ci-diagnostician/", import.meta.url);
const file = (p: string) => readFileSync(new URL(p, ROOT), "utf8");
const role = readRole("ci-diagnostician");
const manifest = parseManifest(file("manifest.yaml"));
const sample = (id: string) => role.samples.find((s: any) => s.id === id);
const recording = (id: string) => file(`templates/samples/${id}.json`);
// What envd printed for each sample.
const report = (id: string) => readFileSync(new URL(`./fixtures/role-trial-${id}.json`, import.meta.url), "utf8");
const here: Conditions = { romId: "ci-diagnostician", romVersion: "0.1.0", checks: "none", tool: "fractalmind-envd 1", computer: "macos/aarch64", model: null };
const run = (id: string, over: Partial<Parameters<typeof trialOf>[0]> = {}) => trialOf({ id: `t-${id}`, body: report(id), recording: recording(id), sample: sample(id), by: "tool", conditions: here, nowMs: 1, ...over });
const edit = (id: string, change: (r: any) => void) => {
  const r = JSON.parse(report(id));
  change(r);
  return JSON.stringify(r);
};
const memoryStore = () => {
  const m = new Map<string, string>();
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v) };
};

test("the role installs only its files, without the answers, a schedule or a bypass", () => {
  assert.deepEqual([manifest.id, manifest.version], ["ci-diagnostician", "0.1.0"]);
  for (const f of manifest.files) assert.ok(existsSync(new URL(`templates/${f}`, ROOT)), f);
  assert.ok(!manifest.files.includes("role.json"));
  const agents = file("templates/AGENTS.md");
  assert.ok(!/heartbeat:|bypass|dangerously/.test(agents));
  const installed = manifest.files.map((f: string) => file(`templates/${f}`)).join("\n");
  assert.ok(!installed.includes('"expect"'));
  assert.match(file("templates/SYSTEM.md"), /Never[\s\S]*comment, approve or merge[\s\S]*insufficient/);
});

test("both samples score fully with the real tool, and a wrong or invented answer does not", async () => {
  for (const id of ["located", "insufficient"]) {
    const t = await run(id);
    assert.ok(passed(t), `${id}: ${JSON.stringify(t.scores)}`);
    assert.equal(t.decision, "open");
    assert.ok(t.reads! > 0);
  }
  const failed = async (id: string, change: (r: any) => void) => (await run(id, { body: edit(id, change) })).scores.filter((s) => !s.ok).map((s) => s.id);
  assert.deepEqual(await failed("located", (r) => (r.failure.job = "CI result")), ["job"]);
  assert.deepEqual(await failed("located", (r) => (r.evidence[0].lines[1] = "made up")), ["evidence"]);
  assert.deepEqual(await failed("located", (r) => (r.evidence[0].from_line++, r.evidence[0].to_line++)), ["evidence"]);
  assert.deepEqual(await failed("located", (r) => (r.possible_causes[0].proven = true)), ["causes"]);
  // The tool writes the log's tabs as spaces, which is the same line.
  const tabbed = JSON.parse(recording("located"));
  const first = JSON.parse(report("located")).evidence[0];
  tabbed.log = tabbed.log.split("\n").map((l: string, i: number) => (i === first.from_line - 1 ? l.replace(/ (?=\S+$)/, "\t") : l)).join("\n");
  assert.ok(tabbed.log.includes("\t"));
  assert.ok(passed(await run("located", { recording: JSON.stringify(tabbed) })));
  // Without a log, a cause is a guess whatever it says.
  assert.deepEqual(await failed("insufficient", (r) => ((r.status = "located"), (r.possible_causes = [{ statement: "the network", proven: false, evidence: [] }]))), ["status", "causes"]);
  await assert.rejects(run("located", { body: report("insufficient") }), /other_sample/);
  await assert.rejects(run("located", { body: "{}" }), /not_a_report/);
  await assert.rejects(run("located", { body: edit("located", (r) => (r.identity.repository = "acme/app")) }), /other_sample/);
});

test("a trial holds only where it ran, and only after a person confirmed it", async () => {
  const store = memoryStore();
  const both = [await run("located", { nowMs: 1 }), await run("insufficient", { nowMs: 2 })];
  assert.equal(standing(role, [], here), "untested");
  assert.equal(standing(role, [both[0]], here), "untested");
  assert.equal(standing(role, both, here), "unconfirmed");
  const confirmed = both.map((t): Trial => ({ ...t, decision: "confirmed" }));
  assert.equal(standing(role, confirmed, here), "ready");
  for (const [over, why] of [
    [{ romVersion: "0.2.0" }, "template"],
    [{ tool: "fractalmind-envd 2" }, "tool"],
    [{ computer: "linux/x86_64" }, "computer"],
    [{ checks: "abc" }, "checks"],
  ] as const) {
    assert.deepEqual(changedSince(confirmed[0], { ...here, ...over }), [why]);
    assert.equal(standing(role, confirmed, { ...here, ...over }), "retest", why);
  }
  // The built-in tool uses no model; an Agent's trial depends on it.
  assert.deepEqual(changedSince(confirmed[0], { ...here, model: "b" }), []);
  const byAgent = { ...confirmed[0], by: "agent" as const, conditions: { ...here, model: "a" } };
  assert.deepEqual(changedSince(byAgent, { ...here, model: "b" }), ["model"]);
  const bad = await run("located", { id: "t-bad", nowMs: 9, body: edit("located", (r) => (r.failure.step = "Build")) });
  assert.equal(standing(role, [...confirmed, bad], here), "not_passed");
  // Discarded, it no longer counts; the earlier result stays readable.
  for (const t of [...confirmed, { ...bad, decision: "dropped" as const }]) saveTrial(t, store);
  assert.equal(loadTrials(store).length, 3);
  assert.equal(standing(role, loadTrials(store), here), "ready");
});

const memory = (over: Record<string, unknown> = {}): Memory =>
  ({
    revision: "3",
    recordId: "0xrec",
    atMs: 1,
    writerHuman: "0xhuman",
    body: {
      id: "m1",
      type: "method",
      state: "active",
      title: "Rule out summary jobs first",
      when: "Several jobs failed together",
      action: "Order the failed jobs by when they ended and start with the earliest.",
      except: "",
      recheck: "The chosen job has a failing step of its own.",
      projects: ["0xorg/0xhost/workspacehash"],
      fit: { kind: "github-ci-diagnosis", repository: "acme/rocket-shop" },
      sources: [{ kind: "diagnosis", okrId: "0xgoal", agreementVersion: "1", recordId: "0xrec", revision: "1", reportHash: "h" }],
      change: { kind: "revised", reason: "private reason", fromRevision: "2" },
      reviewByMs: 5,
      ...over,
    },
  }) as unknown as Memory;

test("a method becomes a role step as five plain texts that name no project", async () => {
  const from = { repository: "acme/rocket-shop", projectNames: ["shop-backend"] };
  const m = memory();
  const c = roleCheck(m, m.body, from, "c1", 7);
  const out = checksFile([c]);
  for (const no of ["acme", "rocket", "shop-backend", "0x", "private reason", "workspacehash", "m1"]) assert.ok(!out.includes(no), no);
  assert.ok(out.includes("give no permission") && out.includes("start with the earliest"));
  for (const action of ["Open acme/rocket-shop first", "Look in the Shop-Backend folder", "See https://github.com/x/y", "Use commit 1a2b3c4d5e", "token=abcdef123456"]) {
    assert.ok(generalLeaks({ ...m.body, action }, from).length, action);
    assert.throws(() => roleCheck(m, { ...m.body, action }, from, "c2", 7), /not_general/);
  }
  assert.throws(() => roleCheck(memory({ state: "disabled" }), m.body, from, "c3", 7), /not_general/);
  const store = memoryStore();
  saveChecks("ci-diagnostician", [c], store);
  assert.deepEqual(loadChecks("ci-diagnostician", store), [c]);
  assert.notEqual(await checksVersion([c]), await checksVersion([]));
  assert.ok(!trialInstructions("located").includes("goal you were given") && trialInstructions("located").includes("not a goal"));
});

test("the card shows the limits, runs both samples and asks for a word", async () => {
  const kept = memoryStore();
  (globalThis as any).localStorage = kept;
  const rom = { ...manifest, role } as unknown as Rom;
  const asked: string[] = [];
  const native = {
    sample: async (_r: string, id: string) => recording(id),
    trial: async (_r: string, id: string) => (asked.push(id), report(id)),
    trialTool: async () => ({ tool: here.tool, os: "macos", arch: "aarch64" }),
  };
  const t = (zh: string) => zh;
  let r: any;
  await act(async () => {
    r = create(h(RoleCard, { rom, native, model: "gpt-x", t }));
  });
  await act(async () => void (await new Promise((done) => setTimeout(done, 20))));
  const text = () => JSON.stringify(r.toJSON());
  const press = async (label: string, n = 0) => {
    await act(async () => {
      r.root.findAll((x: any) => x.type === "button" && x.children.join("") === label)[n].props.onClick();
      await new Promise((done) => setTimeout(done, 20));
    });
  };
  for (const w of ["还没试跑", "重跑检查、评论、审批或合并", "不能强制", "也不算验收"]) assert.ok(text().includes(w), w);
  await press("试跑");
  await press("试跑");
  assert.deepEqual(asked, ["located", "insufficient"]);
  for (const w of ["5 / 5 项对上", "证据不足", "未使用", "没有模型费用和链上费用", "试跑完成，等你确认"]) assert.ok(text().includes(w), w);
  await press("确认这次结果");
  await press("确认这次结果");
  assert.ok(text().includes("在这台电脑上试跑通过"));

  // Another project's method goes in only after it was read.
  const m = memory();
  let d: any;
  await act(async () => {
    d = create(h(LangProvider, { value: "zh" }, h(RoleCheckDraft, { memory: m, projectNames: ["shop-backend"], onClose: () => {}, roms: [rom] })));
  });
  const add = () => d.root.findAll((x: any) => x.type === "button").find((b: any) => b.findAll(() => true).some((n: any) => n.children?.includes?.("放进岗位模板")));
  assert.equal(add().props.disabled, true);
  await act(async () => d.root.findAll((x: any) => x.type === "input" && x.props.type === "checkbox")[0].props.onChange({ target: { checked: true } }));
  await act(async () => add().props.onClick());
  assert.equal(loadChecks("ci-diagnostician", kept).length, 1);
  // The role changed, so the earlier trials no longer hold.
  await act(async () => {
    r = create(h(RoleCard, { rom, native, model: "gpt-x", t }));
    await new Promise((done) => setTimeout(done, 20));
  });
  assert.ok(text().includes("待复测") && text().includes("你加入的步骤"));
  delete (globalThis as any).localStorage;
});
