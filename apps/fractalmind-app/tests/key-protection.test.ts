import assert from "node:assert/strict";
import test from "node:test";
import { keyProtection, protectionSummary } from "../src/key-protection";

test("the protection level is shown as the native side reports it", async () => {
  const value = { store: "androidKeystore", hardware: null, userPresence: false };
  assert.deepEqual({ ...(await keyProtection(async () => value)) }, value);
  for (const bad of [
    null,
    { ...value, store: "toString" },
    { ...value, hardware: "yes" },
    { store: "appleKeychain", hardware: false },
  ])
    await assert.rejects(keyProtection(async () => bad), /invalid_response/);
});

test("only a chip together with a user check is described as such", () => {
  const level = (hardware: boolean | null, userPresence: boolean) =>
    protectionSummary({ store: "appleKeychain", hardware, userPresence })[1];
  assert.match(level(true, true), /security chip protects/);
  assert.match(level(null, true), /not confirmed/);
  for (const hardware of [true, false, null])
    assert.match(level(hardware, false), /may be able to read/);
});
