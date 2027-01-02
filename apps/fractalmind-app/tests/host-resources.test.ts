import assert from "node:assert/strict";
import test from "node:test";
import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { ResourceCell, ResourceDetail } from "../src/HostResourcesView";
import { hostResources, isCurrent, KEEP, ResourceLog, trend, type HostResources } from "../src/host-resources";
import type { VerifiedHostObservation } from "../src/host-signatures";

const zh = (a: string) => a;
const GB = 1024 ** 3;
const at = Date.parse("2027-01-02T12:00:00Z");
const raw = (over: object = {}) => ({ sampled_at_ms: at - 20_000, cpu_permille: 423, cpu_window_ms: 30_000, memory_total_bytes: 16 * GB, memory_available_bytes: 4 * GB, ...over });
const A = `0x${"a".repeat(64)}`,
  B = `0x${"b".repeat(64)}`;
const sample = (ms: number, cpu: number | null = 50): HostResources => ({ sampledAtMs: ms, cpuPercent: cpu, cpuWindowMs: cpu === null ? null : 30_000, memoryTotal: 16 * GB, memoryUsed: 12 * GB });
const seen = (address: string, resources: HostResources | null, state: VerifiedHostObservation["state"] = "verified") => ({ address, state, resources }) as VerifiedHostObservation;
const memory = () => {
  const m = new Map<string, string>();
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), m };
};
const scope = { network: "testnet", organizationId: B };

test("a sample keeps its own time, and anything that is not one is no sample", () => {
  const r = hostResources(raw(), at)!;
  assert.deepEqual([r.sampledAtMs, r.cpuPercent, r.cpuWindowMs, r.memoryUsed / GB], [at - 20_000, 42.3, 30_000, 12]);
  // Memory alone is enough; the processor is then unknown, not idle.
  assert.equal(hostResources(raw({ cpu_permille: undefined, cpu_window_ms: undefined }), at)!.cpuPercent, null);
  for (const bad of [undefined, null, 3, raw({ sampled_at_ms: at + 1 }), raw({ sampled_at_ms: at - 60_001 }), raw({ cpu_permille: 1001 }), raw({ cpu_permille: 4.5 }), raw({ cpu_window_ms: 0 }), raw({ memory_total_bytes: 0 }), raw({ memory_available_bytes: 17 * GB }), raw({ memory_available_bytes: "1" })])
    assert.equal(hostResources(bad, at), null, JSON.stringify(bad));
});

test("only an online Host with a recent sample is described as it is now", () => {
  const r = sample(at);
  assert.equal(isCurrent(r, true, at + 89_000), true);
  assert.equal(isCurrent(r, true, at + 90_000), false);
  assert.equal(isCurrent(r, false, at + 1_000), false);
});

test("after a disconnect, and after the App restarts, the last sample and its time remain", () => {
  const store = memory();
  const log = new ResourceLog(scope, store);
  assert.equal(log.add([seen(A, sample(at))]), true);
  // The Host is gone: an expired or unknown row adds and removes nothing.
  assert.equal(log.add([seen(A, null, "expired"), seen(A, sample(at + 1), "unknown")]), false);
  // A slower read of an older sample does not go backwards.
  assert.equal(log.add([seen(A, sample(at - 5))]), false);
  assert.equal(log.series(A).at(-1)!.sampledAtMs, at);
  assert.equal(new ResourceLog(scope, store).series(A).at(-1)!.sampledAtMs, at);
  // Another organization or network sees none of it.
  assert.equal(new ResourceLog({ ...scope, organizationId: A }, store).series(A).length, 0);
  assert.equal(new ResourceLog({ ...scope, network: "mainnet" }, store).series(A).length, 0);
  for (const broken of ["{", '{"x":[1]}', `{"${A}":[{"sampledAtMs":1}]}`]) {
    store.m.set([...store.m.keys()][0], broken);
    assert.equal(new ResourceLog(scope, store).series(A).length, 0);
  }
  for (let n = 1; n <= KEEP + 5; n++) log.add([seen(A, sample(at + n * 30_000))]);
  assert.equal(log.series(A).length, KEEP);
  const full = { getItem: () => null, setItem: () => { throw new Error("quota"); } };
  const unsaved = new ResourceLog(scope, full);
  assert.equal(unsaved.add([seen(A, sample(at))]), true);
  assert.equal(unsaved.series(A).length, 1);
});

test("the trend leaves time without samples open", () => {
  const size = { width: 100, height: 10 };
  const v = (r: HostResources) => r.cpuPercent;
  assert.deepEqual(trend([sample(0, 0), sample(30_000, 100)], v, size), ["0.0,10.0 100.0,0.0"]);
  assert.equal(trend([0, 30_000, 600_000, 630_000].map((ms) => sample(ms)), v, size).length, 2);
  assert.equal(trend([sample(0), sample(30_000), sample(60_000, null), sample(90_000), sample(120_000)], v, size).length, 2);
  assert.deepEqual(trend([sample(0)], v, size), []);
  assert.deepEqual(trend([], v, size), []);
});

test("the page says when a figure is old, and when there is none", () => {
  const cell = (online: boolean, now: number) => renderToStaticMarkup(h(ResourceCell, { last: sample(at), online, now, t: zh }));
  assert.ok(cell(true, at + 10_000).includes("CPU 50% · 内存 75%") && !cell(true, at + 10_000).includes("最后样本"));
  assert.ok(cell(false, at + 300_000).includes("最后样本 5 分钟前"));
  const detail = (samples: HostResources[], online = false) => renderToStaticMarkup(h(ResourceDetail, { samples, online, now: at + 300_000, t: zh }));
  assert.ok(detail([sample(at - 30_000), sample(at)]).includes("不是现在的情况") && detail([sample(at - 30_000), sample(at)]).includes("<polyline"));
  assert.ok(detail([]).includes("还没有读到使用率"));
  assert.ok(detail([sample(at, null)]).includes("<dt>CPU</dt><dd>—"));
});
