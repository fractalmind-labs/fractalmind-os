// Makes docs/product/evidence/v030-team-delivery.json (#165). The patches and
// checks are real: envd makes and reviews them on two clones of this
// repository. Who ran a step, its Run and its times stand in for the chain.
//
//   npx tsx scripts/team-delivery-demo.ts ENVD EXECUTOR_CLONE REVIEWER_CLONE BASE OUT
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { accept, checkCalls, checkRequest, handOver, makeRequest, MAKE_CALLS, patchOf, replay, rework, standardItems, validPlan, type Decision, type Entry, type Event, type Plan, type State, type Step } from "../src/team-delivery";

const [envd, execClone, qaClone, base, out] = process.argv.slice(2);
if (!out) throw new Error("ENVD EXECUTOR_CLONE REVIEWER_CLONE BASE OUT");
const id = (n: number) => `0x${n.toString(16).padStart(64, "0")}`;
const LEAD = id(1), MAKER = id(10), QA = id(11), QA2 = id(12);
const AT = Date.UTC(2027, 0, 2, 9, 0, 0);
const MINUTE = 60_000;
const scratch = mkdtempSync(join(tmpdir(), "team-delivery-"));
const dir = (name: string) => {
  const d = join(scratch, name);
  mkdirSync(d, { recursive: true });
  return d;
};
const run = (args: string[]) => JSON.parse(execFileSync(envd, ["repair", ...args], { encoding: "utf8" }));
const relay = "runtime/fractalmind-envd/internal/relay";
const picker = "runtime/fractalmind-envd/internal/relaypicker";
const plan = (n: number, sha = base): Plan =>
  validPlan({
    id: `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`,
    okrId: id(2),
    agreementVersion: "1",
    lead: LEAD,
    executor: MAKER,
    reviewer: QA,
    repository: "fractalmind-labs/fractalmind-os",
    base: sha,
    diagnosis: id(3),
    paths: [relay],
    allowed: [relay, picker],
    items: standardItems([relay, picker], [relay, picker]),
    rule: { name: "go-format", version: 1 },
    limits: { versions: 3, tries: 2, calls: 200, deadlineMs: AT + 24 * 60 * MINUTE },
  });

/** One story: what is sent, what comes back and what the person decides. */
class Story {
  events: Event[] = [];
  at = AT;
  runs = 100;
  entries = 0;
  constructor(readonly name: string, readonly plan: Plan) {
    this.decide({ kind: "start" });
  }
  get state(): State {
    return replay(this.plan, this.events).at(-1)!;
  }
  decide(decision: Decision) {
    this.at += MINUTE;
    this.entries++;
    const entry: Entry = { decision, atMs: this.at, recordId: id(1000 + this.entries), revision: String(this.entries) };
    this.events.push({ atMs: this.at, entry });
  }
  push(step: Step) {
    this.events.push({ atMs: this.at, step });
    return step;
  }
  /** Sends what is due. Nothing else can be sent. */
  send(): Step {
    const next = this.state.next!;
    this.at += MINUTE;
    return this.push({ role: next.role, version: next.version, attempt: next.attempt, agent: next.agent, run: id(this.runs++), state: 0, sentAtMs: this.at, endedAtMs: null, deadlineMs: this.at + 5 * MINUTE, calls: next.role === "make" ? MAKE_CALLS : checkCalls(this.plan), body: null });
  }
  finish(step: Step, report: { status: string; tool_calls_used: number }) {
    this.at += MINUTE;
    return this.push({ ...step, state: report.status === "blocked" ? 3 : 2, endedAtMs: this.at, calls: report.tool_calls_used, body: JSON.stringify(report) });
  }
  make(step: Step) {
    const v = this.state.versions.at(-1)!;
    const returned = this.events.flatMap((e) => ("entry" in e && e.entry.decision.kind === "rework" ? [e.entry.decision] : [])).at(-1);
    const task = JSON.parse(makeRequest(this.plan, step.version, v.paths, returned).task!);
    const copies = dir(`${this.name}-make`);
    const report = run(["make", "-repo", task.repository, "-clone", execClone, "-copies", copies, "-base", task.base_sha, "-paths", task.paths.join(",")]);
    return this.finish(step, report);
  }
  check(step: Step) {
    const patch = patchOf(this.state)!;
    const { patch: text, ...task } = JSON.parse(checkRequest(this.plan, step.version, { hash: patch.hash, text: patch.text! }).task!);
    const at = dir(`${this.name}-task`);
    writeFileSync(join(at, "task.json"), JSON.stringify(task));
    writeFileSync(join(at, "fix.patch"), text);
    return this.finish(step, run(["review", "-task", join(at, "task.json"), "-patch", join(at, "fix.patch"), "-clone", qaClone, "-copies", dir(`${this.name}-check`)]));
  }
}

// 1. Fails, is returned, passes as a new version, and a person accepts it.
const first = new Story("rework", plan(1));
first.make(first.send());
const old = first.check(first.send());
first.decide(rework(first.plan, first.state, "The other package named in the goal is not formatted either."));
// The old verdict arrives again after the rework. It changes nothing.
first.push(old);
const second = first.send();
// The App and the Host restart while this runs; the Run is read again.
first.push({ ...second, state: 1 });
first.push({ ...second, state: 1 });
first.make(second);
// The reviewer's computer is off: the request expires unread.
const unread = first.send();
first.at = unread.deadlineMs;
first.push({ ...unread, calls: 0 });
first.check(first.send());
first.decide(accept(first.state, "Read the patch and both checks."));

// 2. The base commit is not in the executor's clone. Nothing is delivered.
const failed = new Story("failed-part", plan(2, "1".repeat(40)));
failed.make(failed.send());
failed.make(failed.send());

// 3. The reviewer never answers, and the person gives the check to another.
const given = new Story("handover", plan(3));
given.make(given.send());
for (let i = 0; i < 2; i++) {
  const s = given.send();
  given.at = s.deadlineMs;
  given.push({ ...s, calls: 0 });
}
given.decide(handOver(given.plan, given.state, "check", QA2, "Its computer is away this week.", null));
given.check(given.send());

const stories = [first, failed, given].map((s) => {
  const states = replay(s.plan, s.events);
  return {
    name: s.name,
    plan: s.plan,
    events: s.events,
    states: states.map((x) => ({ phase: x.phase, need: x.need, version: x.versions.length, calls: x.calls })),
    cost: { toolCalls: states.at(-1)!.calls, modelTokens: 0, requests: new Set(s.events.flatMap((e) => ("step" in e ? [e.step.run] : []))).size, decisions: s.entries },
  };
});
writeFileSync(
  out,
  `${JSON.stringify(
    {
      schema: "fractalmind.team-delivery-evidence.v1",
      real: "Every report body, its patch, hashes, Git trees and tool calls: made by envd on two clones of this repository.",
      standIn: "Agent, Run and record IDs, and the times. No chain was used and no fee was paid.",
      source: base,
      stories,
    },
    null,
    1,
  )}\n`,
);
for (const s of stories) console.log(s.name, s.cost, s.states.map((x) => x.need ?? x.phase).join(" > "));
