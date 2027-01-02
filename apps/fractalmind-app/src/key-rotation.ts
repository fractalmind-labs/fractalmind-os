// Replaces organization keys, optionally revoking devices in the same
// transaction (#63). Every device that stays, and the recovery backup, get the
// new key in that transaction; if any part fails, nothing changes.
import { Transaction } from "@mysten/sui/transactions";
import { fromBase64, toBase64 } from "@mysten/sui/utils";
import {
  IndexedDbTransactionJournal,
  SelfPayTransactionManager,
  type SelfPayFeeQuote,
  type SelfPayTransactionOutcome,
  type TransactionJournal,
} from "@fractalmind-labs/fractalmind-sdk";
import type { ChainReadSession } from "./chain";
import { DeviceIdentityVerifier } from "./device-identity";
import type { Grant } from "./domain";
import { call, type NativeDeviceSigner, type NativeInvoke } from "./native-device";
import { wrappedEnvelope } from "./native-onboarding";
import { organizationKeyVersion } from "./pairing";

const GAS_BUDGET = 200_000_000n;
export class KeyRotationError extends Error {
  constructor(
    readonly code:
      | "invalid_input"
      | "not_root_device"
      | "not_organization_owner"
      | "state_changed"
      | "invalid_response"
      | "invalid_quote",
  ) {
    super(code);
  }
}
function fail(code: KeyRotationError["code"]): never {
  throw new KeyRotationError(code);
}

/** What to do, chosen by the person. Revoking a device replaces the keys of
 * every organization it could read, whatever `organizationIds` says. */
export type RotationRequest = Readonly<{
  organizationIds: readonly string[];
  revokeGrantIds: readonly string[];
}>;
export type RotationPlan = Readonly<{
  /** Organizations that get a new key. Empty when a revoked device could read
   * none that this person administers; then the plan only revokes. */
  organizationIds: string[];
  revoked: Grant[];
  /** Devices that stay and receive the new keys. */
  recipients: Grant[];
}>;
type Organization = { objectId: string; admin: string; isActive: boolean };

/** Pure selection rules, shared by the confirmation dialog and the
 * transaction so that what the person sees is what gets signed. */
export function planRotation(
  input: {
    humanId: string;
    generation: string;
    clockMs: bigint;
    ownGrantId: string;
    grants: readonly Grant[];
    organizations: readonly Organization[];
  },
  request: RotationRequest,
): RotationPlan {
  const usable = (g: Grant) =>
    !g.revoked &&
    g.generation === input.generation &&
    BigInt(g.expires_at_ms) > input.clockMs;
  const own = input.grants.find((g) => g.id === input.ownGrantId);
  // Only a root device may publish root keyrings and the recovery backup.
  if (!own || !usable(own) || own.org_scope !== null) fail("not_root_device");
  const revoked = request.revokeGrantIds.map((id) => {
    const grant = input.grants.find((g) => g.id === id);
    // An expired grant can be extended later, so it can still be revoked.
    if (
      !grant ||
      grant.id === own.id ||
      grant.revoked ||
      grant.generation !== input.generation
    )
      fail("invalid_input");
    return grant;
  });
  if (new Set(request.revokeGrantIds).size !== revoked.length)
    fail("invalid_input");
  const owned = (o: Organization) => o.admin === input.humanId && o.isActive;
  const wanted = new Set(request.organizationIds);
  for (const grant of revoked)
    for (const o of input.organizations)
      if (owned(o) && (grant.org_scope === null || grant.org_scope === o.objectId))
        wanted.add(o.objectId);
  const organizationIds = input.organizations
    .filter((o) => wanted.has(o.objectId))
    .map((o) => {
      if (!owned(o)) fail("not_organization_owner");
      return o.objectId;
    });
  if (organizationIds.length !== wanted.size) fail("invalid_input");
  if (!organizationIds.length && !revoked.length) fail("invalid_input");
  const gone = new Set(revoked.map((g) => g.id));
  const recipients = input.grants.filter(
    (g) =>
      organizationIds.length > 0 &&
      g.id !== own.id &&
      !gone.has(g.id) &&
      usable(g) &&
      // A device that never received keys gets none now either.
      g.encrypted_keys.length > 0 &&
      (g.org_scope === null || organizationIds.includes(g.org_scope)),
  );
  return { organizationIds, revoked, recipients };
}

type Prepared = { request: RotationRequest; requestId: string; pin: string };
export class KeyRotation {
  readonly manager: SelfPayTransactionManager;
  private plans = new WeakMap<SelfPayFeeQuote, Prepared>();
  constructor(
    readonly chain: ChainReadSession,
    readonly signer: NativeDeviceSigner,
    readonly grantId: string,
    readonly invoke: NativeInvoke,
    journal: TransactionJournal = new IndexedDbTransactionJournal(),
  ) {
    this.manager = new SelfPayTransactionManager({
      client: chain.sdk.client.client,
      network: chain.profile.network,
      signer,
      journal,
    });
  }
  /** A fresh possession proof and role check for one organization. */
  async authority(organizationId: string) {
    return new DeviceIdentityVerifier(
      this.chain,
      this.signer,
      this.grantId,
    ).verifyOrganization(organizationId, "approve");
  }
  async source(request: RotationRequest) {
    const identity = await this.chain.human(),
      { human, organizations } = identity,
      grants = identity.grants.value;
    if (!grants) fail("state_changed");
    const plan = planRotation(
      {
        humanId: human.id,
        generation: human.generation,
        clockMs: identity.clockMs,
        ownGrantId: this.grantId,
        grants,
        organizations,
      },
      request,
    );
    const own = grants.find((g) => g.id === this.grantId)!;
    if (own.device !== this.signer.device.address) fail("not_root_device");
    const record = await this.chain.sdk.identity.getRecoveryRecord(
      human.recovery_record,
    );
    if (
      !record.active ||
      record.human_id !== human.id ||
      record.network !== this.chain.profile.network ||
      record.version !== human.recovery_version ||
      record.recovery_address !== human.recovery_address
    )
      fail("state_changed");
    const versions = new Map<string, string>();
    for (const o of organizations)
      versions.set(
        o.objectId,
        await organizationKeyVersion(this.chain, o.objectId),
      );
    const authority: unknown[] = [];
    for (const id of plan.organizationIds)
      authority.push((await this.authority(id)).authorityPin);
    return {
      human,
      own,
      record,
      versions,
      plan,
      pin: JSON.stringify([
        identity.chainIdentifier,
        human.generation,
        human.organizations,
        grants.map((g) => [g.id, g.version, g.revoked]),
        record.id,
        record.backup_version,
        [...versions],
        plan.organizationIds,
        plan.recipients.map((g) => g.id),
        authority,
      ]),
    };
  }
  /** One request per key version, so a repeated click finds the original
   * transaction. Only a confirmed failure opens a new attempt. */
  private async attempt(request: RotationRequest, versions: Map<string, string>) {
    let requestId = `rotate-keys:${[...request.organizationIds].sort().join(",")}:${[...request.revokeGrantIds].sort().join(",")}:${[...versions.values()].join(",")}`;
    for (let i = 0; i < 64; i++) {
      const prior = await this.manager.query(requestId);
      if (prior?.status !== "failed") return { requestId, prior };
      requestId = `rotate-keys-retry:${prior.digest}`;
    }
    return fail("state_changed");
  }
  async prepare(
    request: RotationRequest,
  ): Promise<SelfPayFeeQuote | SelfPayTransactionOutcome> {
    const before = await this.source(request);
    const { requestId, prior } = await this.attempt(request, before.versions);
    if (prior) return prior;
    const tx = await this.transaction(before);
    if ((await this.source(request)).pin !== before.pin) fail("state_changed");
    const quote = await this.manager.prepare({
      requestId,
      transaction: tx,
      gasBudget: GAS_BUDGET,
    });
    this.plans.set(quote, {
      request: structuredClone(request),
      requestId,
      pin: before.pin,
    });
    return quote;
  }
  async submit(quote: SelfPayFeeQuote) {
    const prepared = this.plans.get(quote);
    if (!prepared || prepared.requestId !== quote.requestId)
      fail("invalid_quote");
    const prior = await this.manager.query(prepared.requestId);
    if (prior) return prior;
    if ((await this.source(prepared.request)).pin !== prepared.pin)
      fail("state_changed");
    return this.manager.submit(quote);
  }
  /** Revocations first, then each new key version, then every envelope. All
   * versions read above are asserted on chain again. */
  async transaction(source: Awaited<ReturnType<KeyRotation["source"]>>) {
    const { human, own, record, versions, plan } = source;
    if (!plan.organizationIds.length) {
      // Someone else's organization: its owner replaces that key, but losing
      // this device must not have to wait for them.
      const tx = new Transaction();
      for (const grant of plan.revoked)
        this.chain.sdk.identity.revokeDevice({
          tx,
          humanId: human.id,
          grantId: own.id,
          targetGrantId: grant.id,
        });
      return tx;
    }
    const base64 = (bytes: Iterable<number>) => toBase64(Uint8Array.from(bytes));
    const result = (await call(
      this.invoke,
      "fm_device_rotate_organization_keys",
      {
        profile: this.signer.device.profile,
        request: JSON.stringify({
          network: this.chain.profile.network,
          encryptedKeys: base64(own.encrypted_keys),
          organizations: [...versions].map(([organizationId, keyVersion]) => ({
            organizationId,
            keyVersion,
            rotate: plan.organizationIds.includes(organizationId),
          })),
          recovery: {
            address: record.recovery_address,
            signingPublicKey: base64(record.signing_public_key),
            encryptionPublicKey: base64(record.encryption_public_key),
          },
          devices: plan.recipients.map((g) => ({
            address: g.device,
            encryptionPublicKey: base64(g.encryption_public_key),
            organizationId: g.org_scope,
          })),
        }),
      },
    )) as {
      rotations?: { organizationId: string; oldVersion: string; newVersion: string }[];
      encryptedDeviceKeys?: unknown;
      encryptedBackup?: unknown;
      devices?: { address: string; encryptedKeys: unknown }[];
    } | null;
    if (
      !Array.isArray(result?.rotations) ||
      !Array.isArray(result.devices) ||
      JSON.stringify(
        result.rotations.map((r) => [r.organizationId, r.oldVersion, r.newVersion]).sort(),
      ) !==
        JSON.stringify(
          plan.organizationIds
            .map((id) => [
              id,
              versions.get(id)!,
              (BigInt(versions.get(id)!) + 1n).toString(),
            ])
            .sort(),
        ) ||
      JSON.stringify(result.devices.map((d) => d.address)) !==
        JSON.stringify(plan.recipients.map((g) => g.device))
    )
      fail("invalid_response");
    const envelope = (value: unknown) => fromBase64(wrappedEnvelope(value));
    const { identity, productRecord } = this.chain.sdk;
    const tx = new Transaction();
    const authorized = { tx, humanId: human.id, grantId: own.id };
    for (const grant of plan.revoked)
      identity.revokeDevice({ ...authorized, targetGrantId: grant.id });
    for (const organizationId of plan.organizationIds)
      productRecord.rotateKey({
        ...authorized,
        organizationId,
        expectedKeyVersion: versions.get(organizationId)!,
      });
    plan.recipients.forEach((grant, i) =>
      identity.updateDeviceKeys({
        ...authorized,
        targetGrantId: grant.id,
        // For a root device any organization this device may approve will do.
        organizationId: grant.org_scope ?? plan.organizationIds[0],
        expectedVersion: grant.version,
        encryptedKeys: envelope(result.devices![i].encryptedKeys),
      }),
    );
    identity.updateRecoveryBackup({
      ...authorized,
      recordId: record.id,
      expectedBackupVersion: record.backup_version,
      encryptedBackup: envelope(result.encryptedBackup),
    });
    identity.updateDeviceKeys({
      ...authorized,
      targetGrantId: own.id,
      organizationId: plan.organizationIds[0],
      expectedVersion: own.version,
      encryptedKeys: envelope(result.encryptedDeviceKeys),
    });
    return tx;
  }
}

/** Organizations this device holds no key for, out of `organizationIds`.
 * Organizations created after a recovery or a rotation start that way; their
 * goals and messages cannot be encrypted until a first key exists. */
export async function organizationsWithoutKeys(
  invoke: NativeInvoke,
  input: {
    profile: string;
    network: string;
    encryptedKeys: readonly number[] | Uint8Array;
    organizationIds: readonly string[];
  },
): Promise<string[]> {
  const held = await call(invoke, "fm_device_organizations_with_keys", {
    profile: input.profile,
    request: JSON.stringify({
      network: input.network,
      encryptedKeys: toBase64(Uint8Array.from(input.encryptedKeys)),
    }),
  });
  if (held === null) return [];
  if (!Array.isArray(held) || held.some((id) => typeof id !== "string"))
    fail("invalid_response");
  return input.organizationIds.filter((id) => !held.includes(id));
}

const REVIEWED = "fractalmind.app.device-review.v1";
const REVIEW_MS = 30 * 86_400_000;
/** Ask again when a device appears that was not reviewed, or after 30 days. */
export function deviceReviewDue(
  deviceGrantIds: readonly string[],
  now = Date.now(),
): boolean {
  if (!deviceGrantIds.length) return false;
  try {
    const saved = JSON.parse(localStorage.getItem(REVIEWED) ?? "null");
    return !(
      saved &&
      typeof saved.at === "number" &&
      Array.isArray(saved.grants) &&
      now - saved.at < REVIEW_MS &&
      now >= saved.at &&
      deviceGrantIds.every((id) => saved.grants.includes(id))
    );
  } catch {
    return true;
  }
}
export function saveDeviceReview(
  deviceGrantIds: readonly string[],
  now = Date.now(),
) {
  try {
    localStorage.setItem(
      REVIEWED,
      JSON.stringify({ at: now, grants: deviceGrantIds }),
    );
  } catch {
    /* A reminder only. */
  }
}
