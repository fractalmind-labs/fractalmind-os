import test from "node:test";
import assert from "node:assert/strict";
import { checkDependencies, dependencyOrder, inDependencyOrder, judge, KrPlanError, krStatuses, normalizeKrPlan, sampleWindow, withoutKr, withWindow, type KrPlan } from "../src/kr-plan";
import { normalizeDraft, OkrDraftError, type DraftInput, type DraftKr } from "../src/okr-draft";
import { HandoverPlanError, parseOkrSpecification } from "../src/handover-plan";
import { specificationDraft } from "../src/okr-intervention";
import { parseOkrSpec } from "../src/okr-text";
import { parseOkrProposal, OkrProposalError } from "../src/okr-proposal";
import { navigation, type Execution, type Observation, type Okr, type OkrSnapshot, type OrganizationSnapshot } from "../src/domain";
import { draftInput, formFromProposal, blank, problems } from "../src/v2/pages/OkrNew";

const kr = (patch: Partial<DraftKr> = {}): DraftKr => ({ title: "Result", unit: "%", precision: 0, baseline: "0", target: "100", weight: "1", maxAgeMinutes: "60", verificationRule: "Check the source", ...patch });
const input = (krs: DraftKr[]): DraftInput => ({ objective: "Ship it", successCriteria: "3 results", priority: 1, deadlineMs: "9000000", krs, allowedPaths: ["src"], prohibitedActions: ["network.*"], maxCalls: "20" });
const code = (expected: string) => (e: unknown) => (e instanceof OkrDraftError || e instanceof KrPlanError) && e.code === expected;

test("a goal keeps its dependencies, window and rule exactly, and a goal without them is unchanged", () => {
  const plain = normalizeDraft(input([kr()]));
  assert.deepEqual(Object.keys(plain.krs[0]), ["title", "unit", "precision", "scale", "baseline", "target", "weight", "maxAgeMs", "verificationRule"]);
  const spec = normalizeDraft(input([kr(), kr({ dependsOn: [] }), kr({ dependsOn: [1, 0], window: { samples: 3, spanMinutes: "1440" }, rule: { name: "crash-rate", version: 2 } })]));
  assert.deepEqual(spec.krs[1].dependsOn, []);
  assert.deepEqual(spec.krs[2].dependsOn, [0, 1]);
  assert.deepEqual(spec.krs[2].window, { samples: 3, spanMs: "86400000" });
  const stored = JSON.parse(JSON.stringify(spec));
  assert.deepEqual(parseOkrSpecification(stored), spec);
  assert.deepEqual(normalizeDraft(specificationDraft(spec)), spec);
  assert.deepEqual(parseOkrSpec(new TextEncoder().encode(JSON.stringify(spec))).plans, [{}, { dependsOn: [] }, { dependsOn: [0, 1], window: { samples: 3, spanMs: "86400000" }, rule: { name: "crash-rate", version: 2 } }]);
});

test("cycles, a wrong order and invalid settings cannot be signed or read back", () => {
  assert.throws(() => normalizeDraft(input([kr({ dependsOn: [1] }), kr({ dependsOn: [0] })])), code("dependency_cycle"));
  assert.throws(() => normalizeDraft(input([kr({ dependsOn: [0] })])), code("dependency_cycle"));
  assert.throws(() => normalizeDraft(input([kr({ dependsOn: [1] }), kr()])), code("dependency_order"));
  assert.throws(() => normalizeDraft(input([kr(), kr({ dependsOn: [2] })])), code("invalid_input"));
  for (const patch of [
    { dependsOn: [0, 0] },
    { dependsOn: ["0"] },
    { dependsOn: null },
    { window: { samples: 1, spanMinutes: "60" } },
    { window: { samples: 21, spanMinutes: "60" } },
    { window: { samples: 2, spanMinutes: "59" } },
    { window: { samples: 2, spanMinutes: "129601" } },
    { window: null },
    { rule: { name: "Crash rate", version: 1 } },
    { rule: { name: "crash-rate", version: 0 } },
  ] as never[])
    assert.throws(() => normalizeDraft(input([kr(), kr(patch)])), OkrDraftError, JSON.stringify(patch));
  const spec = JSON.parse(JSON.stringify(normalizeDraft(input([kr(), kr({ dependsOn: [0] })]))));
  for (const change of [(s: any) => (s.krs[0].dependsOn = [1]), (s: any) => (s.krs[1].dependsOn = [0, 0]), (s: any) => (s.krs[1].window = { samples: 2, spanMs: "90000000", extra: 1 }), (s: any) => (s.krs[1].approvedBy = "agent")]) {
    const bad = structuredClone(spec);
    change(bad);
    assert.throws(() => parseOkrSpecification(bad), HandoverPlanError);
  }
});

test("an order the chain can run is found, and removing a result renumbers the rest", () => {
  assert.deepEqual(dependencyOrder([{ dependsOn: [2] }, {}, { dependsOn: [1] }]), [1, 2, 0]);
  assert.equal(dependencyOrder([{ dependsOn: [1] }, { dependsOn: [2] }, { dependsOn: [0] }]), null);
  const sorted = inDependencyOrder([{ n: "a", dependsOn: [1] }, { n: "b" }] as { n: string; dependsOn?: number[] }[]);
  assert.deepEqual(sorted, [{ n: "b" }, { n: "a", dependsOn: [0] }]);
  assert.doesNotThrow(() => checkDependencies(sorted));
  assert.deepEqual(withoutKr([{ n: 0 }, { n: 1, dependsOn: [0] }, { n: 2, dependsOn: [0, 1] }] as { n: number; dependsOn?: number[] }[], 0), [{ n: 1, dependsOn: [] }, { n: 2, dependsOn: [0] }]);
});

test("an Agent's proposal may state dependencies in any order; a cycle is refused", () => {
  const proposal = (krs: unknown[]) => JSON.stringify({ schema: "fractalmind.okr-proposal.v1", objective: "Ship", successCriteria: ["3 results"], priority: 1, deadlineMs: "9000000", krs });
  const k = (title: string, patch = {}) => ({ title, unit: "%", baseline: "0", target: "1", ...patch });
  const p = parseOkrProposal(proposal([k("last", { dependsOn: [1], rule: { name: "crash-rate", version: 2 } }), k("first")]), 1);
  assert.deepEqual(p.krs.map((x) => x.title), ["first", "last"]);
  assert.deepEqual(p.krs[1].dependsOn, [0]);
  const form = { ...formFromProposal(p, blank(), "Agent", 1), agentId: "x" };
  const draft = draftInput(form, (zh) => zh);
  assert.deepEqual(draft.krs[1].dependsOn, [0]);
  assert.deepEqual(draft.krs[1].rule, { name: "crash-rate", version: 2 });
  assert.ok(!("dependsOn" in draft.krs[0]) && !("rule" in draft.krs[0]));
  assert.throws(() => parseOkrProposal(proposal([k("a", { dependsOn: [1] }), k("b", { dependsOn: [0] })]), 1), OkrProposalError);
  assert.throws(() => parseOkrProposal(proposal([k("a", { dependsOn: [5] })]), 1), OkrProposalError);
  const wrong = problems({ ...form, krs: [{ ...form.krs[0], rule: "crash rate" }, form.krs[1]] }, 1);
  assert.ok(wrong["kr0.rule"]);
});

const metric = (patch = {}) => ({ baseline: "0", target: "100", weight: "1", max_age_ms: "1000", current: null as string | null, sampled_at_ms: "0", run_id: null as string | null, evidence_id: null as string | null, verified: false, verification_id: null, ...patch });
const sample = (n: number, current: string, at: number, patch = {}): Observation => ({ id: `o${n}`, org_id: "org", okr_id: "okr", kr_index: "0", agreement_version: "2", current, sampled_at_ms: String(at), recorded_at_ms: String(at), run_id: `r${n}`, evidence_id: `e${n}`, host_address: "h", ...patch }) as Observation;
const run = (n: number, state = 2, patch = {}): Execution => ({ run: { id: `r${n}`, state, updated_at_ms: String(n * 100), created_at_ms: String(n * 100 - 50), expires_at_ms: "99999", stop_requested: false }, claim: { settled: true }, contract: { agreement_version: "2", kr_index: "0" }, ...patch }) as unknown as Execution;
function goal(observations: Observation[] | null, executions: Execution[] | null = [], next = 0, metrics = 1) {
  const last = observations?.at(-1);
  const first = last ? metric({ current: last.current, sampled_at_ms: last.sampled_at_ms, run_id: last.run_id, evidence_id: last.evidence_id }) : metric();
  const okr = { id: "okr", org_id: "org", state: 1, agreement_version: "2", next_kr: String(next), metrics: [first, metric(), metric()].slice(0, metrics).map((m, i) => (i < next ? { ...m, verified: true } : m)), budget_limit: "20", expires_at_ms: "99999", membership_id: "m", membership_version: "1", managed_agent: "a", managed_version: "1" } as unknown as Okr;
  return { okr, budget: { value: { asset: "TOOL_CALLS", spent: 1n, reserved: 0n } }, executions: { value: executions }, observations: { value: observations } } as OkrSnapshot;
}
const three = { samples: 3, spanMs: "1000" };

test("a window needs separate Runs inside the span, all at the target, under one agreement", () => {
  const good = [sample(1, "100", 100), sample(2, "120", 200), sample(3, "100", 300)];
  const w = sampleWindow(goal(good).okr, 0, three, good, 400n);
  assert.ok(w.met);
  assert.equal(w.validUntilMs, 1100n);
  assert.deepEqual(w.samples.map((s) => s.id), ["o3", "o2", "o1"]);
  const check = (rows: Observation[], now = 400n) => sampleWindow(goal(rows).okr, 0, three, rows, now);
  assert.equal(check(good, 1101n).met, false, "the oldest left the span");
  assert.equal(check(good.slice(1)).progress, null, "too few stays unknown");
  assert.equal(check([good[0], sample(2, "40", 200), good[2]]).progress, 0.4, "one miss is not averaged away");
  assert.equal(check([good[0], sample(2, "100", 200, { run_id: "r1" }), good[2]]).met, false, "one Run counts once");
  assert.equal(check([sample(1, "100", 100, { agreement_version: "1" }), good[1], good[2]]).met, false, "an earlier agreement does not count");
  assert.equal(check([good[0], good[1], sample(3, "100", 300, { okr_id: "other" })]).met, false);
  assert.equal(check([good[0], good[1], sample(3, "100", 500)]).met, false, "a future sample does not count");
  // Order of reading does not matter.
  assert.deepEqual(sampleWindow(goal(good).okr, 0, three, [...good].reverse(), 400n), w);
});

test("a later result waits, is unlocked, or only follows; verified is never accepted", () => {
  const plans: KrPlan[] = [{}, { dependsOn: [0] }, { dependsOn: [] }];
  assert.deepEqual(krStatuses(goal([], [], 0, 3), plans, 1n).map((s) => s.state), ["current", "waiting", "unlocked"]);
  assert.deepEqual(krStatuses(goal([], [], 0, 3), undefined, 1n).map((s) => s.state), ["current", "later", "later"]);
  assert.deepEqual(krStatuses(goal([], [], 1, 3), [{}, { dependsOn: [0] }, { dependsOn: [0] }], 1n).map((s) => s.state), ["verified", "current", "unlocked"]);
  const one = goal([sample(1, "100", 100)]);
  assert.equal(krStatuses(one, [{}], 200n)[0].state, "awaiting_verification");
  assert.equal(krStatuses(one, [{ window: three }], 200n)[0].state, "current");
  assert.equal(krStatuses({ ...one, observations: { value: null } }, [{ window: three }], 200n)[0].windowUnknown, true);
});

test("the goal asks for another measurement instead of a verification while the window is open", () => {
  const snapshot = { organization: { isActive: true }, memberships: { value: [{ id: "m", version: "1", host_address: "h", coordinator_binding: "b", revoked: false, expires_at_ms: "99999" }] }, agents: { value: [{ id: "a", version: "1", membership_id: "m", host_address: "h", revoked: false }] }, bindings: { value: [{ id: "b", revoked: false }] } } as unknown as OrganizationSnapshot;
  const rows = [sample(1, "100", 100)];
  const row = goal(rows, [run(1)]);
  assert.equal(navigation(row, snapshot, 200n, true).condition, "verification");
  const open = navigation(row, snapshot, 200n, true, [{ window: three }]);
  assert.deepEqual([open.condition, open.reason, open.progress], ["measurement", "sample_window_incomplete", null]);
  const full = [sample(1, "100", 100), sample(2, "100", 200), sample(3, "100", 300)];
  const met = navigation(goal(full, [run(1), run(2), run(3)]), snapshot, 400n, true, [{ window: three }]);
  assert.deepEqual([met.condition, met.progress], ["verification", 1]);
  const unread = navigation({ ...row, observations: { value: null } }, snapshot, 200n, true, [{ window: three }]);
  assert.deepEqual([unread.condition, unread.reason], ["unknown", "sample_window_not_readable"]);
});

const verdict = (row: OkrSnapshot, kind: string, now = 400n, plans?: KrPlan[]) => {
  const j = judge(row, plans, now).find((x) => x.kind === kind)!;
  return [j.verdict, j.reason];
};
test("waiting, drift and stall say what they rest on, and stay unknown without records", () => {
  assert.deepEqual(verdict(goal([], [], 0, 2), "dependency", 1n, [{}, { dependsOn: [0] }]), ["yes", "dependency_unverified"]);
  assert.deepEqual(verdict(goal([], [], 0, 2), "dependency", 1n, [{}, {}]), ["unknown", "dependency_not_stated"]);
  assert.deepEqual(verdict(goal([], [], 0, 2), "dependency", 1n, [{}, { dependsOn: [] }]), ["no", "dependency_met"]);

  assert.deepEqual(verdict(goal(null), "drift"), ["unknown", "records_unreadable"]);
  assert.deepEqual(verdict(goal([]), "drift"), ["unknown", "not_started"]);
  assert.deepEqual(verdict(goal([sample(1, "50", 100)]), "drift"), ["unknown", "too_few_samples"]);
  assert.deepEqual(verdict(goal([sample(1, "50", 100), sample(2, "40", 200)]), "drift", 5000n), ["unknown", "latest_sample_expired"]);
  const away = judge(goal([sample(1, "50", 100), sample(2, "40", 200)]), undefined, 400n).find((j) => j.kind === "drift")!;
  assert.deepEqual([away.verdict, away.basis.best, away.basis.latest, away.sinceMs], ["yes", "50", "40", "100"]);
  assert.deepEqual(verdict(goal([sample(1, "50", 100), sample(2, "60", 200)]), "drift"), ["no", "not_moving_away"]);

  const first = [sample(1, "50", 100)];
  assert.deepEqual(verdict(goal(first, null), "stall"), ["unknown", "records_unreadable"]);
  assert.deepEqual(verdict(goal(first, []), "stall"), ["unknown", "not_started"]);
  assert.deepEqual(verdict(goal(first, [run(1)]), "stall"), ["no", "gained"]);
  assert.deepEqual(verdict(goal(first, [run(1), run(2, 3), run(3, 3)]), "stall"), ["unknown", "too_few_runs"]);
  // Stopped and unconfirmed Runs do not count towards a stall.
  assert.deepEqual(verdict(goal(first, [run(1), run(2, 3), run(3, 3), run(4, 5), run(5, 4)]), "stall"), ["unknown", "too_few_runs"]);
  const stuck = judge(goal(first, [run(4, 3), run(1), run(3, 3), run(2, 3)]), undefined, 500n).find((j) => j.kind === "stall")!;
  assert.deepEqual([stuck.verdict, stuck.basis.runs, stuck.sinceMs, stuck.asOfMs], ["yes", 3, "100", "500"]);
  assert.deepEqual(judge({ ...goal(first), okr: { ...goal(first).okr, state: 2 } as Okr }, undefined, 1n), [], "a paused goal is not judged");
});

test("normalizing keeps unstated apart from independent", () => {
  assert.deepEqual(normalizeKrPlan({}, "60000"), {});
  assert.deepEqual(withWindow({ window: { samples: 2, spanMinutes: "60" } }, undefined), {});
  assert.deepEqual(normalizeKrPlan({ dependsOn: [] }, "60000"), { dependsOn: [] });
});
