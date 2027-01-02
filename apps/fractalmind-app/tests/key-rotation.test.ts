import assert from "node:assert/strict";
import test from "node:test";
import { Ed25519Keypair } from "@mysten/sui/keypairs/ed25519";
import { normalizeSuiAddress, toBase64 } from "@mysten/sui/utils";
import {
  createRecoveryCode,
  FractalMindSDK,
  MemoryTransactionJournal,
  recoveryKeys,
  wrapKeys,
  type SelfPayFeeQuote,
} from "@fractalmind-labs/fractalmind-sdk";
import {
  deviceReviewDue,
  KeyRotation,
  KeyRotationError,
  organizationsWithoutKeys,
  planRotation,
  saveDeviceReview,
} from "../src/key-rotation";
import type { Grant } from "../src/domain";
import type { NativeDeviceSigner, NativeInvoke } from "../src/native-device";

const id = (n: number) => normalizeSuiAddress(`0x${n.toString(16)}`);
const human = id(1),
  orgA = id(11),
  orgB = id(12),
  foreign = id(13);
const device = Ed25519Keypair.generate();
function grant(n: number, over: Partial<Grant> = {}): Grant {
  return {
    id: id(100 + n),
    human_id: human,
    device: id(200 + n),
    org_scope: null,
    actions: [1, 2, 3, 4],
    expires_at_ms: "1000000",
    revoked: false,
    version: String(n),
    generation: "2",
    encryption_public_key: [...new Uint8Array(32).fill(n)],
    encrypted_keys: [1],
    ...over,
  } as Grant;
}
const own = grant(1, { device: device.toSuiAddress() });
const organizations = [orgA, orgB, foreign].map((objectId) => ({
  objectId,
  admin: objectId === foreign ? id(99) : human,
  isActive: true,
}));
const input = (grants: Grant[]) => ({
  humanId: human,
  generation: "2",
  clockMs: 1000n,
  ownGrantId: own.id,
  grants,
  organizations,
});
const code = (expected: KeyRotationError["code"]) => (e: unknown) =>
  e instanceof KeyRotationError && e.code === expected;

test("new keys go to every usable device that had keys, and to nobody else", () => {
  const root = grant(2),
    scoped = grant(3, { org_scope: orgA }),
    other = grant(4, { org_scope: orgB });
  const left = [
    grant(5, { revoked: true }),
    grant(6, { generation: "1" }),
    grant(7, { expires_at_ms: "1000" }),
    grant(8, { encrypted_keys: [] }),
  ];
  const plan = planRotation(input([own, root, scoped, other, ...left]), {
    organizationIds: [orgA],
    revokeGrantIds: [],
  });
  assert.deepEqual(plan.organizationIds, [orgA]);
  assert.deepEqual(plan.recipients, [root, scoped]);
});

test("revoking a device replaces every key that device could read", () => {
  const root = grant(2),
    scoped = grant(3, { org_scope: orgB });
  const grants = [own, root, scoped];
  const both = planRotation(input(grants), {
    organizationIds: [],
    revokeGrantIds: [root.id],
  });
  assert.deepEqual(both.organizationIds, [orgA, orgB]);
  assert.deepEqual(both.recipients, [scoped]);
  const one = planRotation(input(grants), {
    organizationIds: [],
    revokeGrantIds: [scoped.id],
  });
  assert.deepEqual(one.organizationIds, [orgB]);
  assert.deepEqual(one.recipients, [root]);
});

test("a device that only read someone else's organization can still be revoked", () => {
  const scoped = grant(3, { org_scope: foreign });
  const plan = planRotation(input([own, grant(2), scoped]), {
    organizationIds: [],
    revokeGrantIds: [scoped.id],
  });
  assert.deepEqual(plan.organizationIds, []);
  assert.deepEqual(plan.revoked, [scoped]);
  assert.deepEqual(plan.recipients, []);
});

test("unsafe or meaningless rotations are refused before anything is signed", () => {
  const scoped = grant(3, { org_scope: orgA });
  const plan = (
    request: Parameters<typeof planRotation>[1],
    grants = [own, scoped],
  ) => () => planRotation(input(grants), request);
  const all = { organizationIds: [orgA], revokeGrantIds: [] as string[] };
  // Only a current root device holds everything that must be published.
  for (const over of [
    { org_scope: orgA },
    { revoked: true },
    { generation: "1" },
    { expires_at_ms: "1000" },
  ])
    assert.throws(plan(all, [{ ...own, ...over }]), code("not_root_device"));
  // This device cannot revoke itself and lock the person out.
  for (const revoke of [own.id, id(999)])
    assert.throws(
      plan({ organizationIds: [], revokeGrantIds: [revoke] }),
      code("invalid_input"),
    );
  assert.throws(
    plan({ organizationIds: [foreign], revokeGrantIds: [] }),
    code("not_organization_owner"),
  );
  assert.throws(
    plan({ organizationIds: [], revokeGrantIds: [] }),
    code("invalid_input"),
  );
  assert.throws(
    plan({ organizationIds: [id(77)], revokeGrantIds: [] }),
    code("invalid_input"),
  );
});

async function fixture() {
  const recovery = recoveryKeys(createRecoveryCode("localnet"));
  const envelope = toBase64(
    await wrapKeys(new Uint8Array([1]), recovery.encryptionPublicKey, "fixture"),
  );
  const root = grant(2),
    scoped = grant(3, { org_scope: orgA }),
    lost = grant(4, { org_scope: orgA });
  const state = {
    grants: [own, root, scoped, lost],
    backupVersion: "5",
    tamper: (value: any) => value,
  };
  const requests: any[] = [];
  const invoke: NativeInvoke = async (command, args) => {
    assert.equal(command, "fm_device_rotate_organization_keys");
    const request = JSON.parse(args.request);
    requests.push(request);
    return state.tamper({
      rotations: request.organizations
        .filter((o: any) => o.rotate)
        .map((o: any) => ({
          organizationId: o.organizationId,
          oldVersion: o.keyVersion,
          newVersion: (BigInt(o.keyVersion) + 1n).toString(),
        })),
      encryptedDeviceKeys: envelope,
      encryptedBackup: envelope,
      devices: request.devices.map((d: any) => ({
        address: d.address,
        encryptedKeys: envelope,
      })),
    });
  };
  const sdk = new FractalMindSDK({
    network: "localnet",
    rpcUrl: "http://127.0.0.1:29000",
    packageId: id(10),
    registryId: id(20),
  } as any);
  sdk.identity.getRecoveryRecord = async () =>
    ({
      id: id(30),
      human_id: human,
      network: "localnet",
      version: "3",
      active: true,
      recovery_address: recovery.address,
      signing_public_key: [...recovery.signer.getPublicKey().toRawBytes()],
      encryption_public_key: [...recovery.encryptionPublicKey],
      backup_version: state.backupVersion,
    }) as any;
  sdk.productRecord.listCurrent = async (organizationId: string) =>
    ({ keyVersion: organizationId === orgA ? "7" : "1" }) as any;
  const chain = {
    profile: { network: "localnet" },
    sdk,
    human: async () => ({
      human: {
        id: human,
        generation: "2",
        organizations: organizations.map((o) => o.objectId),
        recovery_record: id(30),
        recovery_version: "3",
        recovery_address: recovery.address,
      },
      organizations,
      grants: { value: state.grants },
      chainIdentifier: "test",
      clockMs: 1000n,
      loadedAtMs: 0,
    }),
  } as any;
  const signer = {
    device: { profile: "test-rotate", address: device.toSuiAddress() },
  } as NativeDeviceSigner;
  const journal = new MemoryTransactionJournal();
  const rotation = new KeyRotation(chain, signer, own.id, invoke, journal);
  rotation.authority = async (organizationId) =>
    ({ authorityPin: organizationId }) as any;
  return { rotation, state, requests, lost, root, scoped };
}

test("one transaction revokes, raises the version and republishes every envelope", async () => {
  const f = await fixture();
  const source = await f.rotation.source({
    organizationIds: [],
    revokeGrantIds: [f.lost.id],
  });
  const data = (await f.rotation.transaction(source)).getData();
  const calls = data.commands.flatMap((c) =>
    c.$kind === "MoveCall" ? [`${c.MoveCall.module}::${c.MoveCall.function}`] : [],
  ).filter((name) => /^(identity|product_record)::/.test(name));
  assert.deepEqual(calls, [
    "identity::revoke_device",
    "product_record::rotate_key",
    "identity::update_device_keys",
    "identity::update_device_keys",
    "identity::update_recovery_backup",
    "identity::update_root_device_keys",
  ]);
  const [request] = f.requests;
  // The revoked device is not among those the new key is sealed for.
  assert.deepEqual(
    request.devices.map((d: any) => [d.address, d.organizationId]),
    [
      [f.root.device, null],
      [f.scoped.device, orgA],
    ],
  );
  assert.deepEqual(request.organizations, [
    { organizationId: orgA, keyVersion: "7", rotate: true },
    { organizationId: orgB, keyVersion: "1", rotate: false },
    { organizationId: foreign, keyVersion: "1", rotate: false },
  ]);
});

test("revoking without a key to replace asks for no keys and only revokes", async () => {
  const f = await fixture();
  const scoped = grant(8, { org_scope: foreign });
  f.state.grants.push(scoped);
  const source = await f.rotation.source({
    organizationIds: [],
    revokeGrantIds: [scoped.id],
  });
  const { commands } = (await f.rotation.transaction(source)).getData();
  assert.equal(commands.length, 1);
  assert.equal(commands[0].MoveCall?.function, "revoke_device");
  assert.equal(f.requests.length, 0);
});

test("a native answer that misses a device or an organization is not published", async () => {
  const f = await fixture();
  const source = await f.rotation.source({
    organizationIds: [orgA],
    revokeGrantIds: [],
  });
  for (const tamper of [
    (v: any) => ({ ...v, devices: v.devices.slice(1) }),
    (v: any) => ({ ...v, devices: [...v.devices].reverse() }),
    (v: any) => ({ ...v, rotations: [] }),
    (v: any) => ({
      ...v,
      rotations: [{ ...v.rotations[0], newVersion: "9" }],
    }),
    (v: any) => ({ ...v, encryptedBackup: "AAAA" }),
    () => null,
  ]) {
    f.state.tamper = tamper;
    await assert.rejects(f.rotation.transaction(source), /invalid_response/);
  }
});

test("a change after the quote stops the submission", async () => {
  const f = await fixture();
  const submitted: string[] = [];
  f.rotation.manager.query = async () => undefined;
  f.rotation.manager.prepare = async ({ requestId }) =>
    ({ requestId }) as SelfPayFeeQuote;
  f.rotation.manager.submit = async (quote) => {
    submitted.push(quote.requestId);
    return { status: "confirmed" } as any;
  };
  const request = { organizationIds: [orgA], revokeGrantIds: [] };
  const quote = (await f.rotation.prepare(request)) as SelfPayFeeQuote;
  // Another device was paired meanwhile; it would miss the new key.
  f.state.grants = [...f.state.grants, grant(9)];
  await assert.rejects(f.rotation.submit(quote), code("state_changed"));
  f.state.backupVersion = "6";
  const fresh = (await f.rotation.prepare(request)) as SelfPayFeeQuote;
  await f.rotation.submit(fresh);
  assert.equal(submitted.length, 1);
  await assert.rejects(
    f.rotation.submit({ requestId: "x" } as SelfPayFeeQuote),
    code("invalid_quote"),
  );
});

test("only a confirmed failure allows another attempt", async () => {
  const f = await fixture();
  const request = { organizationIds: [orgA], revokeGrantIds: [] };
  const outcomes = new Map<string, any>();
  f.rotation.manager.query = async (requestId) => outcomes.get(requestId);
  f.rotation.manager.prepare = async ({ requestId }) =>
    ({ requestId }) as SelfPayFeeQuote;
  const first = (await f.rotation.prepare(request)) as SelfPayFeeQuote;
  outcomes.set(first.requestId, { status: "unknown", digest: "d1" });
  assert.equal(((await f.rotation.prepare(request)) as any).digest, "d1");
  outcomes.set(first.requestId, { status: "failed", digest: "d1" });
  const second = (await f.rotation.prepare(request)) as SelfPayFeeQuote;
  assert.equal(second.requestId, "rotate-keys-retry:d1");
});

test("organizations without a key are found; a shared first key covers all", async () => {
  const ask = (held: unknown) =>
    organizationsWithoutKeys(async () => held, {
      profile: "primary",
      network: "localnet",
      encryptedKeys: [1, 2],
      organizationIds: [orgA, orgB],
    });
  assert.deepEqual(await ask(null), []);
  assert.deepEqual(await ask([orgA]), [orgB]);
  await assert.rejects(ask("all"), code("invalid_response"));
});

test("devices are reviewed every 30 days and whenever one is added", () => {
  const store = new Map<string, string>();
  (globalThis as any).localStorage = {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => store.set(k, v),
  };
  try {
    const day = 86_400_000;
    assert.equal(deviceReviewDue([], 0), false);
    assert.equal(deviceReviewDue(["a"], day), true);
    saveDeviceReview(["a", "b"], day);
    assert.equal(deviceReviewDue(["a"], 2 * day), false);
    assert.equal(deviceReviewDue(["a", "c"], 2 * day), true);
    assert.equal(deviceReviewDue(["a"], 32 * day), true);
  } finally {
    delete (globalThis as any).localStorage;
  }
});
