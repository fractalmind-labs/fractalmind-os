import test from "node:test";
import assert from "node:assert/strict";
import { device, fakeChain, HUMAN } from "./helpers/ledger-fixture";

const ok = async () => {};
const input = (requestId: string, expectedRevision: string, value: unknown, guard = ok) => ({ requestId, kind: "evidence" as const, logicalId: "okr-x-diagnosis", expectedRevision, value, guard });

test("every decision is a new revision, readable from the chain by a device without a cache", async () => {
  const c = fakeChain();
  const a = await device(c);
  assert.deepEqual(await a.ledger.history("evidence", "okr-x-diagnosis"), { revision: "0", entries: [], truncated: false });
  for (const [n, v] of [["0", "first"], ["1", "second"]]) {
    const q = await a.ledger.prepare(input(`r${n}`, n, { v }));
    assert.ok(!("status" in q));
    assert.equal((await a.ledger.submit(q as any)).status, "confirmed");
  }
  const b = await device(c);
  const h = await b.ledger.history("evidence", "okr-x-diagnosis");
  assert.equal(h.revision, "2");
  assert.deepEqual(h.entries.map((e) => [e.revision, (e.value as any).v, e.writerHuman]), [["2", "second", HUMAN], ["1", "first", HUMAN]]);
  // A failed read is not an empty history.
  c.state.fail = true;
  await assert.rejects(b.ledger.history("evidence", "okr-x-diagnosis"));
});

test("an older request cannot overwrite a newer decision, before or after it was quoted", async () => {
  const c = fakeChain();
  const a = await device(c),
    b = await device(c);
  const mine = (await a.ledger.prepare(input("mine", "0", { v: "a" }))) as any;
  const theirs = (await b.ledger.prepare(input("theirs", "0", { v: "b" }))) as any;
  assert.equal((await b.ledger.submit(theirs)).status, "confirmed");
  await assert.rejects(a.ledger.submit(mine), { code: "state_changed" });
  assert.equal(a.seen.signatures, 0);
  await assert.rejects(a.ledger.prepare(input("again", "0", { v: "a" })), { code: "state_changed" });
  assert.equal(c.rows.length, 1);
});

test("one decision is signed once, and the original outcome answers a repeat", async () => {
  const c = fakeChain();
  const a = await device(c);
  const q = (await a.ledger.prepare(input("one", "0", { v: 1 }))) as any;
  const both = await Promise.all([a.ledger.submit(q), a.ledger.submit(q)]);
  assert.equal(both[0], both[1]);
  assert.equal(a.seen.signatures, 1);
  assert.equal(c.rows.length, 1);
  assert.equal(((await a.ledger.prepare(input("one", "0", { v: 1 }))) as any).status, "confirmed");
  await assert.rejects(a.ledger.submit({} as any), { code: "invalid_quote" });
});

test("what the decision rested on and the device's authority are checked again at the signature", async () => {
  const c = fakeChain();
  const a = await device(c);
  let changed = false;
  const q = (await a.ledger.prepare(
    input("g", "0", {}, async () => {
      if (changed) throw new Error("moved");
    }),
  )) as any;
  changed = true;
  await assert.rejects(a.ledger.submit(q), /moved/);
  const q2 = (await a.ledger.prepare(input("h", "0", {}))) as any;
  a.seen.pin = "revoked";
  await assert.rejects(a.ledger.submit(q2), { code: "state_changed" });
  assert.equal(a.seen.signatures, 0);
  await assert.rejects(a.ledger.prepare(input("big", "0", "x".repeat(60_000))), { code: "too_large" });
});
