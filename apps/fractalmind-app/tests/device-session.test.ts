import assert from "node:assert/strict";
import test from "node:test";
import {
  BACKGROUND_LOCK_MS,
  lockAfterHidden,
  lockedEventReason,
  sessionStatusResult,
} from "../src/device-session";
import {
  call,
  DEVICE_LOCKED_EVENT,
  NativeDeviceError,
  type NativeInvoke,
} from "../src/native-device";
import { backgroundTitles } from "../src/use-okr-texts";

test("session status is validated and carries no key material", () => {
  const status = sessionStatusResult(
    { profile: "primary", unlocked: true, idleTimeoutMs: 900000, remainingMs: 899000 },
    "primary",
  );
  assert.deepEqual({ ...status }, {
    profile: "primary",
    unlocked: true,
    idleTimeoutMs: 900000,
    remainingMs: 899000,
  });
  for (const value of [
    null,
    { profile: "other", unlocked: true, idleTimeoutMs: 1, remainingMs: 1 },
    { profile: "primary", unlocked: "yes", idleTimeoutMs: 1, remainingMs: 1 },
    { profile: "primary", unlocked: true, idleTimeoutMs: -1, remainingMs: 1 },
    { profile: "primary", unlocked: true, idleTimeoutMs: 1, remainingMs: 1.5 },
  ])
    assert.throws(
      () => sessionStatusResult(value, "primary"),
      (e) => e instanceof NativeDeviceError && e.code === "invalid_response",
    );
});

test("phones lock after a minute in the background; desktops use the idle timeout", () => {
  assert.equal(lockAfterHidden(BACKGROUND_LOCK_MS - 1, true), false);
  assert.equal(lockAfterHidden(BACKGROUND_LOCK_MS, true), true);
  assert.equal(lockAfterHidden(10 * BACKGROUND_LOCK_MS, false), false);
});

test("the lock screen can say that the screen locked or that requests were excessive", async () => {
  const seen: string[] = [];
  const target = new EventTarget();
  target.addEventListener(DEVICE_LOCKED_EVENT, (e) => seen.push(lockedEventReason(e)));
  (globalThis as { window?: unknown }).window = target;
  try {
    for (const code of ["Locked", "TooManyOperations"])
      await assert.rejects(
        call(async () => Promise.reject(code), "fm_device_sign_transaction", {}),
        (e) => e instanceof NativeDeviceError && e.code === "locked",
      );
    // As the native shell dispatches it.
    target.dispatchEvent(new CustomEvent(DEVICE_LOCKED_EVENT, { detail: "screen" }));
    target.dispatchEvent(new CustomEvent(DEVICE_LOCKED_EVENT, { detail: "anything" }));
  } finally {
    delete (globalThis as { window?: unknown }).window;
  }
  assert.deepEqual(seen, ["idle", "limit", "screen", "idle"]);
});

test("background titles wait when told to slow down and use the goal-only operation", async () => {
  const calls: string[] = [];
  let busy = 2,
    waits = 0,
    cancelled = false;
  const invoke: NativeInvoke = async (command, args) => {
    calls.push(command);
    if (command !== "fm_device_decrypt_titles") return "other";
    assert.deepEqual(JSON.parse(args.records), [{ kind: 1 }]);
    if (busy-- > 0) throw "SlowDown";
    return ["Ym9keQ=="];
  };
  const titles = backgroundTitles(invoke, () => cancelled, async () => void waits++);
  const args = { profile: "primary", record: JSON.stringify({ kind: 1 }) };
  assert.equal(await titles("fm_device_decrypt_record", args), "Ym9keQ==");
  assert.equal(waits, 2);
  assert.equal(await titles("fm_device_prove", args), "other");
  assert.ok(!calls.includes("fm_device_decrypt_record"));
  // An unreadable record or a closed list ends the wait.
  await assert.rejects(
    backgroundTitles(async () => [null], () => false)("fm_device_decrypt_record", args),
    (e) => e === "InvalidEnvelope",
  );
  cancelled = true;
  await assert.rejects(titles("fm_device_decrypt_record", args), /locked/);
});
