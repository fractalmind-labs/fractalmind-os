import assert from "node:assert/strict";
import test from "node:test";
import { Ed25519Keypair } from "@mysten/sui/keypairs/ed25519";
import { toBase64 } from "@mysten/sui/utils";
import {
  confirmRecoveryCode,
  recoverySecretAction,
  recoverySecretStatus,
  removeRecoverySecret,
  type RecoverySecretStatus,
} from "../src/recovery-secret";
import { NativeRecoverySigner } from "../src/native-onboarding";
import type { NativeInvoke } from "../src/native-device";

const profile = "test-secret";
const code = `FM1:localnet:${"ab".repeat(32)}:0123abcd`;
function describe(fill: number) {
  const key = Ed25519Keypair.generate();
  return {
    format: 1 as const,
    profile,
    address: key.toSuiAddress(),
    signingPublicKey: key.getPublicKey().toBase64(),
    encryptionPublicKey: toBase64(new Uint8Array(32).fill(fill)),
  };
}
const device = describe(1),
  recovery = describe(2);

/** The vault's contract: confirm compares, complete deletes only a confirmed
 * code whose key is the one the chain names. */
function vault() {
  const state = { kind: "onboarding", confirmed: false, denyDelete: false };
  const calls: string[] = [];
  const invoke: NativeInvoke = async (command, args) => {
    calls.push(command);
    if (command === "fm_recovery_secret_status")
      return state.kind === "none"
        ? { kind: "none", confirmed: false, recovery: null }
        : { kind: state.kind, confirmed: state.confirmed, recovery };
    if (command === "fm_recovery_confirm_code") {
      if (args.code !== code) throw "InvalidRecovery";
      state.confirmed = true;
      return null;
    }
    if (command === "fm_recovery_complete") {
      if (args.recoveryAddress !== recovery.address) throw "InvalidRecovery";
      if (!state.confirmed) throw "RecoveryNotConfirmed";
      if (state.denyDelete) throw "StorageUnavailable";
      state.kind = "none";
      return null;
    }
    if (command === "fm_onboarding_public") throw "NotInitialized";
    if (command === "fm_recovery_confirmed_public") {
      if (!state.confirmed) throw "NotInitialized";
      return { format: 1, network: "localnet", device, recovery };
    }
    throw new Error("unexpected command");
  };
  return { invoke, state, calls };
}
const chain = (over: Record<string, unknown> = {}, human = {}) => ({
  human: { recovery_address: recovery.address, generation: "1", ...human },
  grants: [
    {
      device: device.address,
      generation: "1",
      revoked: false,
      org_scope: null,
      ...over,
    },
  ],
});

test("the secret goes only after the person entered their code back", async () => {
  const v = vault();
  const before = await recoverySecretStatus(v.invoke, profile, "localnet");
  assert.equal(recoverySecretAction(before, device.address, chain()), "confirm");
  await assert.rejects(
    removeRecoverySecret(v.invoke, profile, "localnet", recovery.address),
    /recovery_not_confirmed/,
  );
  assert.equal(
    await confirmRecoveryCode(
      v.invoke,
      profile,
      "localnet",
      code.replace("ab", "cd"),
    ),
    false,
  );
  assert.equal(v.state.confirmed, false);
  // Copied from a note: line breaks and spaces do not matter.
  assert.equal(
    await confirmRecoveryCode(
      v.invoke,
      profile,
      "localnet",
      ` ${code.slice(0, 40)}\n${code.slice(40)} `,
    ),
    true,
  );
  const after = await recoverySecretStatus(v.invoke, profile, "localnet");
  assert.equal(recoverySecretAction(after, device.address, chain()), "remove");
  await removeRecoverySecret(v.invoke, profile, "localnet", recovery.address);
  assert.equal(v.state.kind, "none");
});

test("malformed or cross-network input never reaches the vault", async () => {
  const v = vault();
  for (const entered of ["", "my code", code.replace("localnet", "mainnet")])
    assert.equal(
      await confirmRecoveryCode(v.invoke, profile, "localnet", entered),
      false,
    );
  assert.deepEqual(v.calls, []);
});

test("nothing is touched until the chain names this key and authorizes this device", () => {
  const status: RecoverySecretStatus = {
    kind: "onboarding",
    confirmed: true,
    recovery,
  };
  const other = describe(3).address;
  for (const value of [
    // The chain names another recovery key: recovered elsewhere, or not done.
    chain({}, { recovery_address: other }),
    chain({ revoked: true }),
    chain({ device: other }),
    chain({ org_scope: other }),
    // An earlier generation: a recovery has replaced this device.
    chain({}, { generation: "2" }),
  ])
    assert.equal(recoverySecretAction(status, device.address, value), "none");
  assert.equal(
    recoverySecretAction(
      { ...status, kind: "imported", confirmed: false },
      device.address,
      chain(),
    ),
    "none",
  );
  assert.equal(
    recoverySecretAction(
      { kind: "none", confirmed: false, recovery: null },
      device.address,
      chain(),
    ),
    "none",
  );
});

test("a failed deletion is reported, keeps the secret, and can be repeated", async () => {
  const v = vault();
  v.state.confirmed = true;
  v.state.denyDelete = true;
  await assert.rejects(
    removeRecoverySecret(v.invoke, profile, "localnet", recovery.address),
    /native_unavailable/,
  );
  assert.equal(v.state.kind, "onboarding");
  v.state.denyDelete = false;
  await removeRecoverySecret(v.invoke, profile, "localnet", recovery.address);
  const status = await recoverySecretStatus(v.invoke, profile, "localnet");
  assert.equal(recoverySecretAction(status, device.address, chain()), "none");
});

test("setup resumes from the public record once the secret is gone", async () => {
  const v = vault();
  await assert.rejects(
    NativeRecoverySigner.load(v.invoke, profile, "localnet"),
    /not_initialized/,
  );
  v.state.confirmed = true;
  const signer = await NativeRecoverySigner.load(v.invoke, profile, "localnet");
  assert.equal(signer.removed, true);
  assert.deepEqual(signer.material.recovery, recovery);
  assert.equal(signer.material.encryptedBackup, "");
});

test("status answers are checked before they are trusted", async () => {
  for (const value of [
    null,
    { kind: "other", confirmed: true, recovery },
    { kind: "none", confirmed: true, recovery: null },
    { kind: "onboarding", confirmed: "yes", recovery },
    { kind: "onboarding", confirmed: true, recovery: null },
  ])
    await assert.rejects(
      recoverySecretStatus(async () => value, profile, "localnet"),
      /invalid_response/,
    );
});
