/** A Host joins without an invitation code, on a real local chain (#51).
 *
 * The real envd binary shows its request and joins; the App's own controller
 * reads, approves and revokes. The same settings are also run through an
 * ordinary access string, and the two results are compared. Keys are made here
 * or by envd in a temporary folder, and are never printed.
 *
 *   sui start --force-regenesis --with-faucet=127.0.0.1:29123 --fullnode-rpc-port 29000
 *   FM_ENVD_BIN=/path/to/envd node --import tsx scripts/host-review-localnet.ts \
 *     "$(python3 ../../protocols/fractalmind-protocol/sdk/scripts/prepare-localnet-package.py)" report.json
 */
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { existsSync } from "node:fs";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { requestSuiFromFaucetV2 } from "@mysten/sui/faucet";
import { SuiGrpcClient } from "@mysten/sui/grpc";
import { Ed25519Keypair, Ed25519PublicKey } from "@mysten/sui/keypairs/ed25519";
import { Transaction } from "@mysten/sui/transactions";
import { fromBase64, toBase64 } from "@mysten/sui/utils";
import {
  FractalMindSDK,
  MemoryTransactionJournal,
  SelfPayTransactionManager,
  bytesToHex,
  createDeviceEncryptionKeys,
  createRecoveryCode,
  randomContentKey,
  recoveryKeys,
  wrapKeys,
  type SelfPayTransactionOutcome,
} from "@fractalmind-labs/fractalmind-sdk";
import { ChainReadSession } from "../src/chain";
import { HostAdmission, type HostOperation } from "../src/host-admission";
import { encodeHostJoinAccess, hostJoinFingerprint } from "../src/host-join-access";
import { parseHostJoinRequest } from "../src/host-join-request";
import { NativeDeviceSigner, type NativeInvoke } from "../src/native-device";

const [, , packagePath, output] = process.argv,
  envd = process.env.FM_ENVD_BIN;
assert.ok(packagePath && output && envd, "Pass the isolated core package, a report path and FM_ENVD_BIN.");
assert.ok(packagePath.startsWith(tmpdir()), "Publish only the isolated copy.");
const baseUrl = "http://127.0.0.1:29000",
  faucet = "http://127.0.0.1:29123";
const client = new SuiGrpcClient({ network: "localnet", baseUrl });
const checks: string[] = [],
  transactions: { label: string; digest: string; status: string }[] = [];
const journal = new MemoryTransactionJournal();
const fund = (recipient: string) => requestSuiFromFaucetV2({ host: faucet, recipient });
async function seen(outcome: SelfPayTransactionOutcome) {
  for (const write of outcome.transaction!.effects.changedObjects.filter((o) => o.outputState === "ObjectWrite" || o.outputState === "PackageWrite"))
    for (const until = Date.now() + 20_000; ; ) {
      if (await client.core.getObject({ objectId: write.objectId }).then(({ object }) => BigInt(object.version) >= BigInt(write.outputVersion!), () => false)) break;
      assert.ok(Date.now() < until, `not visible: ${outcome.digest}`);
      await new Promise((r) => setTimeout(r, 100));
    }
}
async function execute(label: string, transaction: Transaction, signer: Ed25519Keypair, gasBudget = 500_000_000n) {
  const manager = new SelfPayTransactionManager({ client, network: "localnet", signer, journal });
  const quote = await manager.prepare({ requestId: `fixture:${randomUUID()}`, transaction, gasBudget });
  const outcome = await manager.submit(quote);
  transactions.push({ label, digest: outcome.digest, status: outcome.status });
  assert.equal(outcome.status, "confirmed", label);
  await seen(outcome);
  return outcome;
}
function created(outcome: SelfPayTransactionOutcome, suffix: string) {
  const ids = outcome.transaction!.effects.changedObjects.filter((o) => o.idOperation === "Created" && outcome.transaction!.objectTypes?.[o.objectId]?.endsWith(suffix)).map((o) => o.objectId);
  assert.equal(ids.length, 1, suffix);
  return ids[0];
}

// The chain: one package, one person, one organization, one entry.
const publisher = Ed25519Keypair.generate(),
  deviceKey = Ed25519Keypair.generate(),
  recovery = recoveryKeys(createRecoveryCode("localnet"), "localnet"),
  encryption = createDeviceEncryptionKeys();
await Promise.all([publisher.toSuiAddress(), deviceKey.toSuiAddress(), recovery.address].map(fund));
const printed = execFileSync("sui", ["move", "build", "--path", packagePath, "--silence-warnings", "--dump-bytecode-as-base64"], { encoding: "utf8", maxBuffer: 8_000_000, input: "y\n" });
const publish = new Transaction();
const [cap] = publish.publish(JSON.parse(printed.slice(printed.indexOf('{"modules"'))));
publish.transferObjects([cap], publisher.toSuiAddress());
const published = await execute("publish the protocol", publish, publisher, 2_000_000_000n);
const packageId = published.transaction!.effects.changedObjects.find((o) => o.outputState === "PackageWrite")!.objectId,
  registryId = created(published, "::organization::ProtocolRegistry");
const sdk = new FractalMindSDK({ packageId, registryId, client, network: "localnet" });
const keyring = new TextEncoder().encode(JSON.stringify({ format: 1, contentKey: bytesToHex(randomContentKey()), historicalKeys: {} }));
const made = await execute(
  "create a person",
  sdk.identity.createIdentity({
    identityRegistryId: await sdk.identity.resolveRegistry(),
    network: "localnet",
    recoverySigningKey: recovery.signingPublicKey,
    recoveryEncryptionKey: recovery.encryptionPublicKey,
    encryptedBackup: await wrapKeys(keyring, recovery.encryptionPublicKey, `fractalmind.recovery-backup.v1:localnet:${recovery.address}`),
    device: deviceKey.toSuiAddress(),
    deviceEncryptionKey: encryption.publicKey,
    encryptedDeviceKeys: await wrapKeys(keyring, encryption.publicKey, `fractalmind.device-keys.v1:localnet:${deviceKey.toSuiAddress()}`),
  }),
  recovery.signer,
);
const humanId = created(made, "::identity::HumanIdentity"),
  grantId = created(made, "::identity::DeviceGrant");
const organizationId = created(await execute("create an organization", sdk.identity.createOrganization({ humanId, grantId, name: `Review-${Date.now()}`, description: "" }), deviceKey), "::organization::Organization");
const { chainIdentifier } = await client.core.getChainIdentifier();
const profile = { network: "localnet" as const, rpcUrl: baseUrl, packageId, registryId, humanId, chainIdentifier };
const invoke: NativeInvoke = async (command, args) => {
  if (command === "fm_device_public")
    return { format: 1, profile: args.profile, address: deviceKey.toSuiAddress(), signingPublicKey: deviceKey.getPublicKey().toBase64(), encryptionPublicKey: toBase64(encryption.publicKey) };
  if (command === "fm_device_prove") return deviceKey.signPersonalMessage(new TextEncoder().encode(args.challenge));
  if (command === "fm_device_sign_transaction") return deviceKey.signTransaction(fromBase64(args.bytes));
  throw new Error(`not used here: ${command}`);
};
const app = new HostAdmission(new ChainReadSession(profile), await NativeDeviceSigner.load(invoke, "review-fixture"), grantId, organizationId, journal);
async function operate(label: string, operation: HostOperation) {
  const id = randomUUID(),
    quote = await app.prepare(operation, id, true);
  assert.ok(!("status" in quote));
  const outcome = await app.submit(quote);
  transactions.push({ label, digest: outcome.digest, status: outcome.status });
  assert.equal(outcome.status, "confirmed", label);
  assert.ok(await app.awaitVisible(outcome));
  return outcome;
}
await operate("register the entry", { kind: "binding", endpoint: "http://127.0.0.1:19090", publicKey: bytesToHex(Ed25519Keypair.generate().getPublicKey().toRawBytes()) });
const bindingId = (await app.directory()).bindings[0].id;
const settings = { kind: "invite" as const, bindingId, membershipDays: 90, observationHours: 2160, fundInvite: true };

// The Hosts: the real program, each with its own folder and keys.
const root = await mkdtemp(join(tmpdir(), "fm-host-review-"));
class Host {
  readonly config: string;
  constructor(readonly name: string) {
    this.config = join(root, name, "sentinel.yaml");
  }
  async run(args: string[], input = "") {
    const child = spawn(envd!, ["join", "--config", this.config, "--key-store", "file", "--name", this.name, ...args], { stdio: ["pipe", "pipe", "pipe"], env: { ...process.env, HOME: join(root, this.name), XDG_CACHE_HOME: join(root, this.name, "cache"), XDG_STATE_HOME: join(root, this.name, "state") } });
    let out = "",
      note = "";
    child.stdout.on("data", (part) => (out += part));
    child.stderr.on("data", (part) => (note += part));
    child.stdin.end(input);
    const code = await new Promise<number | null>((done) => child.on("close", done));
    return { code, out, note };
  }
  async ask() {
    const { code, out, note } = await this.run(["--request"]);
    assert.equal(code, 0, note);
    const request = await parseHostJoinRequest(out);
    assert.ok(request, "the App reads the request");
    assert.ok(note.includes(request.fingerprint), "both sides show the same fingerprint");
    assert.equal(request.name, this.name);
    return request;
  }
  join(access: string) {
    return this.run([], `${access}\ny\n`);
  }
}
async function invitation(label: string, approvedHost?: string) {
  const { invite, code } = await app.createdInvite(await operate(label, { ...settings, ttlMinutes: approvedHost ? 1440 : 60, ...(approvedHost ? { approvedHost } : {}) }));
  assert.ok(code);
  // A person pastes the access string a while later. This script does not, and
  // the node lists a new coin a moment after the object itself is readable.
  const payer = new Ed25519PublicKey(Uint8Array.from(invite.proof_public_key)).toSuiAddress();
  for (const until = Date.now() + 20_000; !(await client.core.listCoins({ owner: payer })).objects.length; ) {
    assert.ok(Date.now() < until, "the Gas for the Host is not listed");
    await new Promise((r) => setTimeout(r, 100));
  }
  return { inviteId: invite.id, code, access: encodeHostJoinAccess(profile, organizationId, chainIdentifier, code) };
}
const memberOf = async (inviteId: string) => (await app.directory()).memberships.find((m) => m.source_invite === inviteId);

try {
  const reviewed = new Host("reviewed"),
    other = new Host("other"),
    invited = new Host("invited");
  const request = await reviewed.ask();
  assert.equal(existsSync(reviewed.config), false);
  checks.push("a request reads no chain state, writes no configuration and shows the fingerprint the App computes");

  const approval = await invitation("approve the request", request.publicKey);
  assert.match(approval.code, /^FHR1:localnet:0x/);
  const before = transactions.length;
  const stolen = await other.join(approval.access);
  assert.notEqual(stolen.code, 0, "another Host joined with the approval");
  assert.match(stolen.note, /invitation proof or template mismatch/);
  assert.equal(await memberOf(approval.inviteId), undefined);
  checks.push("another Host that gets hold of the approval cannot join");

  const joined = await reviewed.join(approval.access);
  assert.equal(joined.code, 0, joined.note);
  assert.ok(joined.note.includes(await hostJoinFingerprint(organizationId, bindingId)));
  const a = await memberOf(approval.inviteId);
  assert.ok(a && a.host_address === request.address && a.name === "reviewed");
  checks.push("the approved Host joins with its own key and the Gas the approval brought");

  const secret = await invitation("create an ordinary invitation");
  const plain = await invited.join(secret.access);
  assert.equal(plain.code, 0, plain.note);
  const b = await memberOf(secret.inviteId);
  assert.ok(b);
  const facts = async (m: NonNullable<typeof a>) => {
    const c = await sdk.remoteAuthority.getCapability(m.observation_capability);
    return {
      binding: m.coordinator_binding, version: m.version, revoked: m.revoked, lasts: BigInt(m.expires_at_ms) - BigInt(m.joined_at_ms),
      actions: c.actions, scope: c.scope, uses: c.maxUses, budget: c.maxBudget, own: c.delegate === m.host_address && c.nodeId === m.host_address, observes: BigInt(c.expiresAtMs) - BigInt(m.joined_at_ms),
    };
  };
  assert.deepEqual(await facts(a), await facts(b));
  checks.push("membership and granted observation are equal on both paths");

  await assert.rejects(app.prepare({ ...settings, ttlMinutes: 1440, approvedHost: request.publicKey }, randomUUID(), true), /already_member/);
  for (const [label, member] of [["revoke the reviewed Host", a], ["revoke the invited Host", b]] as const) await operate(label, { kind: "revoke-member", targetId: member.id });
  assert.deepEqual([(await memberOf(approval.inviteId))!.revoked, (await memberOf(secret.inviteId))!.revoked], [true, true]);
  checks.push("one revocation ends either membership, and a member is not approved twice");

  const again = await invitation("approve the Host again", (await reviewed.ask()).publicKey);
  const back = await reviewed.join(again.access);
  assert.equal(back.code, 0, back.note);
  const c = await memberOf(again.inviteId);
  assert.ok(c && !c.revoked && c.id !== a.id && c.host_address === a.host_address);
  checks.push("after a revocation the same Host can be reviewed and join again");

  const taken = await invitation("approve, then change one's mind", (await other.ask()).publicKey);
  await operate("revoke the unused approval", { kind: "revoke-invite", targetId: taken.inviteId });
  const late = await other.join(taken.access);
  assert.notEqual(late.code, 0);
  assert.match(late.note, /revoked or consumed/);
  checks.push("a revoked approval is refused");
  assert.ok(transactions.length > before);

  const report = { issue: 51, generatedAt: new Date().toISOString(), chain: { network: "localnet", chainIdentifier }, packageId, checks, transactions, limits: { keys: "generated for this run and discarded", hosts: "the envd program on one computer, with file keys", coordinator: "registered, not running", app: "its controller, not its window" } };
  await writeFile(output, `${JSON.stringify(report, null, 2)}\n`);
  console.log(JSON.stringify({ checks }, null, 2));
} finally {
  app.dispose();
  await rm(root, { recursive: true, force: true });
}
process.exit(0);
