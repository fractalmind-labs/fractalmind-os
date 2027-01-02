import assert from "node:assert/strict";
import test from "node:test";
import { bcs, TypeTagSerializer } from "@mysten/sui/bcs";
import type { ClientWithCoreApi } from "@mysten/sui/client";
import { deriveDynamicFieldID } from "@mysten/sui/utils";
import { dailyQuotaAt, FractalMindSDK } from "../src/index.js";
import { StandingPermissionBcs } from "../src/direct-agent.js";

const id = (n: number) => `0x${n.toString(16).padStart(64, "0")}`;
const HOUR = 3600_000n;
const noon = BigInt(Date.parse("2027-01-02T12:00:00Z"));
const Raw = bcs.struct("DailyQuota", { limit: bcs.u64(), zone_minutes: bcs.u16(), day: bcs.u64(), spent: bcs.u64() });
/** The day number the contract would store. */
const dayOf = (at: bigint, offset: number) => String((at + BigInt(offset + 720) * 60000n + 86400000n - 43200000n) / 86400000n);

function fixture(options: { upgraded?: boolean; types?: [string, string][]; quota?: Uint8Array | null | "offline"; reserved?: string } = {}) {
  const first = id(50), latest = options.upgraded ? id(51) : first;
  const table = (n: number) => ({ id: id(n), size: "0" });
  const permission = StandingPermissionBcs.serialize({
    id: id(4), org_id: id(2), owner_human: id(3), human_generation: "1", managed_agent: id(5), managed_version: "1", membership_id: id(6), membership_version: "1",
    host_address: id(11), workspace_hash: new Array(32).fill(7), version: "2", revoked: false, allowed_actions: ["ask"], boundary_hash: new Array(32).fill(8), max_calls: "3", budget_limit: "20",
    spent: "5", reserved: options.reserved ?? "2", approved_spent: "0", approved_reserved: "0", expires_at_ms: "9", approved_device: id(1), approved_grant: id(7), permission_record: id(8), record_revision: "1",
    messages: table(21), approvals: table(22), message_runs: table(23), claims: table(24),
  }).toBytes();
  const seen: string[] = [];
  const core = {
    getObject: async ({ objectId }: { objectId: string }) => {
      if (objectId === latest && options.upgraded)
        return { object: { objectId, type: "package", version: "2", owner: { $kind: "Immutable" }, objectBcs: bcs.Object.serialize({
          data: { Package: { id: latest, version: "2", moduleMap: new Map(), typeOriginTable: (options.types ?? [["StandingPermission", first], ["DailyQuotaKey", latest], ["DailyQuota", latest]]).map(([datatypeName, pkg]) => ({ moduleName: "direct_agent", datatypeName, package: pkg })), linkageTable: new Map() } },
          owner: { Immutable: true }, previousTransaction: "1".repeat(32), storageRebate: "0",
        }).toBytes() } };
      return { object: { objectId, type: `${first}::direct_agent::StandingPermission`, owner: { $kind: "Shared" }, content: permission } };
    },
    getDynamicField: async ({ parentId, name }: { parentId: string; name: { type: string; bcs: Uint8Array } }) => {
      seen.push(name.type);
      if (options.quota === "offline") throw new Error("offline");
      if (!options.quota) throw { reason: "notFound", objectId: deriveDynamicFieldID(parentId, TypeTagSerializer.parseFromStr(name.type), name.bcs) };
      return { dynamicField: { value: { type: name.type.replace("DailyQuotaKey", "DailyQuota"), bcs: options.quota } } };
    },
  };
  const sdk = new FractalMindSDK({ packageId: id(1), directPackageId: latest, originalDirectPackageId: first, client: { network: "localnet", core } as unknown as ClientWithCoreApi, network: "localnet" });
  return { sdk, core: core as any, seen, first, latest };
}

test("a day is counted in the quota's own zone, and work in flight counts today", () => {
  const raw = { limit: "10", zone_minutes: 720 + 480, day: dayOf(noon, 480), spent: "6" };
  const now = dailyQuotaAt(raw, "3", noon);
  assert.deepEqual(now, { limit: 10n, utcOffsetMinutes: 480, spent: 6n, reserved: 3n, left: 1n, resetsAtMs: BigInt(Date.parse("2027-01-02T16:00:00Z")) });
  // Midnight in Shanghai is 16:00 UTC.
  assert.equal(dailyQuotaAt(raw, "3", now.resetsAtMs - 1n).left, 1n);
  const next = dailyQuotaAt(raw, "3", now.resetsAtMs);
  assert.deepEqual([next.spent, next.left, next.resetsAtMs - now.resetsAtMs], [0n, 7n, 24n * HOUR]);
  assert.equal(dailyQuotaAt({ ...raw, limit: "1" }, "3", noon).left, 0n);
  // West of UTC as well.
  const west = { ...raw, zone_minutes: 720 - 300, day: dayOf(noon, -300) };
  assert.equal(dailyQuotaAt(west, "0", noon).resetsAtMs, BigInt(Date.parse("2027-01-03T05:00:00Z")));
});

test("no quota, a quota and a failed read are three different answers", async () => {
  const quota = Raw.serialize({ limit: "10", zone_minutes: 720, day: dayOf(noon, 0), spent: "4" }).toBytes();
  const q = await fixture({ quota }).sdk.directAgent.getDailyQuota(id(4), noon);
  assert.deepEqual([q?.limit, q?.spent, q?.reserved, q?.left], [10n, 4n, 2n, 4n]);
  assert.equal(await fixture({ quota: null }).sdk.directAgent.getDailyQuota(id(4), noon), null);
  await assert.rejects(fixture({ quota: "offline" }).sdk.directAgent.getDailyQuota(id(4), noon), /offline/);
  const bad = Raw.serialize({ limit: "10", zone_minutes: 7, day: "1", spent: "0" }).toBytes();
  await assert.rejects(fixture({ quota: bad }).sdk.directAgent.getDailyQuota(id(4), noon), /Invalid daily quota/);
});

test("after an upgrade the new types are read under the version that brought them", async () => {
  const quota = Raw.serialize({ limit: "10", zone_minutes: 720, day: dayOf(noon, 0), spent: "4" }).toBytes();
  const f = fixture({ upgraded: true, quota });
  assert.equal((await f.sdk.directAgent.getDailyQuota(id(4), noon))?.left, 4n);
  assert.deepEqual(f.seen, [`${f.latest}::direct_agent::DailyQuotaKey`]);
  // An upgrade without the feature has no quota to read.
  const older = fixture({ upgraded: true, types: [["StandingPermission", id(50)]], quota });
  assert.equal(await older.sdk.directAgent.getDailyQuota(id(4), noon), null);
  assert.deepEqual(older.seen, []);
  const wrong = fixture({ upgraded: true, types: [["StandingPermission", id(99)]], quota });
  await assert.rejects(wrong.sdk.directAgent.getDailyQuota(id(4), noon), /original direct package/);
});

test("support is asked of the configured package, and not guessed when it cannot be read", async () => {
  const f = fixture();
  f.core.getMoveFunction = async (input: any) => (assert.deepEqual(input, { packageId: f.latest, moduleName: "direct_agent", name: "set_daily_quota" }), { function: { name: "set_daily_quota" } });
  assert.equal(await f.sdk.directAgent.supportsDailyQuota(), true);
  f.core.getMoveFunction = async () => { throw Object.assign(new Error("no"), { code: "NOT_FOUND" }); };
  assert.equal(await f.sdk.directAgent.supportsDailyQuota(), false);
  f.core.getMoveFunction = async () => { throw new Error("offline"); };
  await assert.rejects(f.sdk.directAgent.supportsDailyQuota(), /offline/);
});

test("the builder takes a fixed offset only, and can remove the limit", () => {
  const { sdk, latest } = fixture();
  const build = (limit: bigint | null, utcOffsetMinutes: number) => sdk.directAgent.setDailyQuota({ organizationId: id(2), humanId: id(3), grantId: id(7), permissionId: id(4), expectedVersion: 2n, limit, utcOffsetMinutes }).getData();
  const pure = (data: ReturnType<typeof build>) => data.inputs.filter((i) => i.$kind === "Pure").map((i) => i.Pure!.bytes);
  const b64 = (bytes: Uint8Array) => Buffer.from(bytes).toString("base64");
  const data = build(10n, 330);
  const call = data.commands[0].MoveCall!;
  assert.deepEqual([call.package, call.module, call.function, call.arguments.length], [latest, "direct_agent", "set_daily_quota", 8]);
  assert.deepEqual(pure(data), [b64(bcs.u64().serialize(2).toBytes()), b64(bcs.option(bcs.u64()).serialize(10n).toBytes()), b64(bcs.u16().serialize(1050).toBytes())]);
  assert.equal(pure(build(null, 0))[1], b64(bcs.option(bcs.u64()).serialize(null).toBytes()));
  for (const bad of [-721, 841, 7, 1.5, NaN]) assert.throws(() => build(1n, bad), /UTC offset/);
});
