/** A chat channel from the App to a Host, on a real local chain (#42, #44).
 *
 * The App's own controller binds, links, moves and turns off; envd's channel
 * service reads the same chain on two Hosts and answers for each message. Keys
 * are made here and never printed. No chat platform is reached.
 *
 *   sui start --force-regenesis --with-faucet=127.0.0.1:29123 --fullnode-rpc-port 29000
 *   (cd ../../runtime/fractalmind-envd && go test -c -o /tmp/channelhost.test ./internal/channelhost)
 *   FM_CHANNEL_HOST_BIN=/tmp/channelhost.test node --import tsx scripts/channels-localnet.ts \
 *     "$(python3 ../../protocols/fractalmind-protocol/sdk/scripts/prepare-localnet-package.py --product-packages)" report.json
 */
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdtemp, readdir, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { createInterface } from "node:readline";
import { requestSuiFromFaucetV2 } from "@mysten/sui/faucet";
import { SuiGrpcClient } from "@mysten/sui/grpc";
import { decodeSuiPrivateKey } from "@mysten/sui/cryptography";
import { Ed25519Keypair } from "@mysten/sui/keypairs/ed25519";
import { Transaction } from "@mysten/sui/transactions";
import { fromBase64, toBase64 } from "@mysten/sui/utils";
import {
  FractalMindSDK,
  MemoryTransactionJournal,
  PRODUCT_RECORD_KINDS,
  SelfPayTransactionManager,
  bytesToHex,
  createDeviceEncryptionKeys,
  createHostInviteMaterial,
  createRecoveryCode,
  decryptContent,
  encodeHostInviteCode,
  encryptContent,
  randomContentKey,
  recordContext,
  recoveryKeys,
  wrapKeys,
  type ProductRecordKind,
  type SelfPayFeeQuote,
  type SelfPayTransactionOutcome,
} from "@fractalmind-labs/fractalmind-sdk";
import { ChainReadSession } from "../src/chain";
import { ChannelSettings, type ChannelRow } from "../src/channel-settings";
import { channelPorts } from "../src/channel-settings-native";
import { NativeDeviceSigner, type NativeInvoke } from "../src/native-device";

const [, , corePath, output] = process.argv,
  hostBinary = process.env.FM_CHANNEL_HOST_BIN;
assert.ok(corePath && output && hostBinary, "Pass the isolated core package, a report path and FM_CHANNEL_HOST_BIN.");
assert.ok(corePath.startsWith(tmpdir()), "Publish only the isolated copy.");
const graph = dirname(corePath);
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
async function confirmed(label: string, outcome: SelfPayTransactionOutcome) {
  transactions.push({ label, digest: outcome.digest, status: outcome.status });
  assert.equal(outcome.status, "confirmed", label);
  await seen(outcome);
  return outcome;
}
async function execute(label: string, transaction: Transaction, signer: Ed25519Keypair, gasBudget = 500_000_000n) {
  const manager = new SelfPayTransactionManager({ client, network: "localnet", signer, journal });
  return confirmed(label, await manager.submit(await manager.prepare({ requestId: `fixture:${randomUUID()}`, transaction, gasBudget })));
}
function created(outcome: SelfPayTransactionOutcome, suffix: string) {
  const ids = outcome.transaction!.effects.changedObjects.filter((o) => o.idOperation === "Created" && outcome.transaction!.objectTypes?.[o.objectId]?.endsWith(suffix)).map((o) => o.objectId);
  assert.equal(ids.length, 1, suffix);
  return ids[0];
}

// Two packages, one person, one organization, one entry, two Hosts.
const publisher = Ed25519Keypair.generate(),
  deviceKey = Ed25519Keypair.generate(),
  recovery = recoveryKeys(createRecoveryCode("localnet"), "localnet"),
  encryption = createDeviceEncryptionKeys(),
  contentKey = randomContentKey();
await Promise.all([publisher.toSuiAddress(), deviceKey.toSuiAddress(), recovery.address].map(fund));
async function publish(folder: string, alias: string) {
  const path = join(graph, folder);
  const printed = execFileSync("sui", ["move", "build", "--path", path, "--no-tree-shaking", "--silence-warnings", "--dump-bytecode-as-base64"], { encoding: "utf8", maxBuffer: 8_000_000, input: "y\n" });
  const tx = new Transaction();
  const [cap] = tx.publish(JSON.parse(printed.slice(printed.indexOf('{"modules"'))));
  tx.transferObjects([cap], publisher.toSuiAddress());
  const outcome = await execute(`publish ${folder}`, tx, publisher, 2_000_000_000n);
  const packageId = outcome.transaction!.effects.changedObjects.find((o) => o.outputState === "PackageWrite")!.objectId;
  const manifest = join(path, "Move.toml");
  await writeFile(manifest, (await readFile(manifest, "utf8")).replace(`${alias} = "0x0"`, `${alias} = "${packageId}"`).replace("[package]\n", `[package]\npublished-at = "${packageId}"\n`));
  return { outcome, packageId };
}
const protocol = await publish("protocol", "fractalmind_protocol"),
  collaboration = await publish("collaboration", "fractalmind_collab");
const packageId = protocol.packageId,
  registryId = created(protocol.outcome, "::organization::ProtocolRegistry"),
  channelDirectoryId = created(collaboration.outcome, "::channel::Directory");
const sdk = new FractalMindSDK({ packageId, registryId, client, network: "localnet" });
const keyring = new TextEncoder().encode(JSON.stringify({ format: 1, contentKey: bytesToHex(contentKey), historicalKeys: {} }));
const made = await execute(
  "create a person",
  sdk.identity.createIdentity({
    identityRegistryId: await sdk.identity.resolveRegistry(), network: "localnet",
    recoverySigningKey: recovery.signingPublicKey, recoveryEncryptionKey: recovery.encryptionPublicKey,
    encryptedBackup: await wrapKeys(keyring, recovery.encryptionPublicKey, `fractalmind.recovery-backup.v1:localnet:${recovery.address}`),
    device: deviceKey.toSuiAddress(), deviceEncryptionKey: encryption.publicKey,
    encryptedDeviceKeys: await wrapKeys(keyring, encryption.publicKey, `fractalmind.device-keys.v1:localnet:${deviceKey.toSuiAddress()}`),
  }),
  recovery.signer,
);
const humanId = created(made, "::identity::HumanIdentity"),
  grantId = created(made, "::identity::DeviceGrant");
const organizationId = created(await execute("create an organization", sdk.identity.createOrganization({ humanId, grantId, name: `Channels-${Date.now()}`, description: "" }), deviceKey), "::organization::Organization");
const auth = { humanId, grantId, organizationId };
const bindingId = created(await execute("register the entry", sdk.host.createCoordinatorBinding({ ...auth, publicKey: Ed25519Keypair.generate().getPublicKey().toRawBytes(), endpoint: "http://127.0.0.1:19090" }), deviceKey), "::host::CoordinatorBinding");

const root = await mkdtemp(join(tmpdir(), "fm-channels-"));
const children: ReturnType<typeof spawn>[] = [];
/** One Host: envd's channel service in its own process, with its own keys. */
async function host(name: string) {
  const key = Ed25519Keypair.generate(),
    box = createDeviceEncryptionKeys(),
    address = key.toSuiAddress(),
    dir = join(root, name);
  await fund(address);
  const material = createHostInviteMaterial("localnet");
  const inviteId = created(await execute(`invite ${name}`, sdk.host.createInvite({ ...auth, bindingId, proofPublicKey: material.publicKey, expiresAtMs: Date.now() + 600_000 }), deviceKey), "::host::HostInvite");
  const join_ = await sdk.host.prepareJoin({ code: encodeHostInviteCode("localnet", inviteId, material.entropy), network: "localnet", hostPublicKey: key.getPublicKey().toRawBytes(), encryptionPublicKey: box.publicKey, name });
  const membershipId = created(await execute(`${name} joins`, join_.transaction, key), "::host::HostMembership");
  const child = spawn(hostBinary!, ["-test.run=^TestChannelHostLive$"], {
    stdio: ["pipe", "pipe", "inherit"],
    env: { ...process.env, FM_CHANNEL_HOST_LIVE: JSON.stringify({ RPC: baseUrl, PackageID: packageId, CollaborationID: collaboration.packageId, DirectoryID: channelDirectoryId, OrganizationID: organizationId, Address: address, Seed: bytesToHex(decodeSuiPrivateKey(key.getSecretKey()).secretKey), Secret: bytesToHex(box.secret), Dir: dir }) },
  });
  children.push(child);
  const waiting: ((line: string) => void)[] = [];
  let ended = false;
  const rest: string[] = [];
  createInterface({ input: child.stdout! }).on("line", (line) => (line.startsWith("@@") ? waiting.shift()!(line.slice(2)) : rest.push(line)));
  child.on("close", () => { ended = true; waiting.splice(0).forEach((done) => done("")); });
  const call = async (body: object): Promise<any> => {
    assert.ok(!ended, `${name} stopped: ${rest.join("\n")}`);
    const line = await new Promise<string>((done) => { waiting.push(done); child.stdin!.write(JSON.stringify(body) + "\n"); });
    assert.ok(line, `${name} stopped: ${rest.join("\n")}`);
    return JSON.parse(line);
  };
  return {
    name, membershipId, dir,
    handle: (request: object) => call({ handle: request }),
    active: async () => (await call({})).active as number,
    say: (binding: string, account: string, text: string, action = "converse") => call({ decide: { binding_id: binding, account, private: true, action, text } }),
  };
}
const studio = await host("studio"),
  backup = await host("backup");

// The App, with this script in place of the device vault.
const context = (r: { organizationId: string; kind: number; logicalId: string; revision: string; keyVersion: string }) =>
  recordContext(r.organizationId, Object.entries(PRODUCT_RECORD_KINDS).find(([, n]) => n === r.kind)![0] as ProductRecordKind, r.logicalId, r.revision, r.keyVersion);
const invoke: NativeInvoke = async (command, args) => {
  if (command === "fm_device_public") return { format: 1, profile: args.profile, address: deviceKey.toSuiAddress(), signingPublicKey: deviceKey.getPublicKey().toBase64(), encryptionPublicKey: toBase64(encryption.publicKey) };
  if (command === "fm_device_prove") return deviceKey.signPersonalMessage(new TextEncoder().encode(args.challenge));
  if (command === "fm_device_sign_transaction") return deviceKey.signTransaction(fromBase64(args.bytes));
  if (command === "fm_device_encrypt_record" || command === "fm_device_decrypt_record") {
    const record = JSON.parse(args.record);
    return toBase64(command === "fm_device_encrypt_record" ? await encryptContent(fromBase64(record.plaintext), contentKey, context(record)) : await decryptContent(fromBase64(record.encryptedBody), contentKey, context(record)));
  }
  throw new Error(`not used here: ${command}`);
};
const stored = new Map<string, string>();
(globalThis as any).localStorage = { getItem: (k: string) => stored.get(k) ?? null, setItem: (k: string, v: string) => void stored.set(k, v), removeItem: (k: string) => void stored.delete(k) };
const { chainIdentifier } = await client.core.getChainIdentifier();
const profile = { network: "localnet" as const, rpcUrl: baseUrl, packageId, registryId, humanId, chainIdentifier, collaborationPackageId: collaboration.packageId, channelDirectoryId };
const real = await channelPorts(new ChainReadSession(profile), await NativeDeviceSigner.load(invoke, "channel-fixture"), organizationId, invoke, journal);
// The Coordinator between them has tests of its own.
const app = new ChannelSettings({ ...real, ask: (to, request) => (to.membershipId === studio.membershipId ? studio : backup).handle(request) });
async function sign(label: string, quote: Promise<SelfPayFeeQuote | SelfPayTransactionOutcome>) {
  const ready = await quote;
  assert.ok(!("status" in ready), label);
  return confirmed(label, await app.submit(ready));
}
const only = async (): Promise<ChannelRow> => {
  const { rows } = await app.view();
  assert.equal(rows.length, 1);
  return rows[0];
};

try {
  const token = "123456789:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
    credentials = { bot_token: token };
  const wrong = () => app.view().then((v) => v.rows);
  assert.deepEqual(await wrong(), []);
  const bound = await sign("bind the bot to studio", app.prepareCredentials("channel:bind", { kind: "telegram", credentials, membershipId: studio.membershipId, label: "Team bot" }));
  let row = await only();
  assert.deepEqual([row.label, row.host?.name, row.binding.enabled], ["Team bot", "studio", true]);
  const channel = row.binding.id;
  assert.equal((await app.states(await app.view())).get(channel), "waiting_for_credentials");
  assert.equal(await app.deliver(channel), "ready");
  assert.deepEqual([await studio.active(), await backup.active()], [1, 0]);
  checks.push("the App binds a bot, and only the Host it chose opens the token");
  const published = JSON.stringify(bound.transaction, (_, v) => (v instanceof Uint8Array ? Buffer.from(v).toString("latin1") : v)) + Buffer.from((await client.core.getObject({ objectId: channel, include: { content: true } })).object.content!).toString("latin1");
  assert.ok(!published.includes(token.slice(10)) && !published.includes("Team bot"));
  for (const file of await readdir(studio.dir)) assert.ok(!(await readFile(join(studio.dir, file), "latin1")).includes(token.slice(10)));
  checks.push("neither the chain nor the Host's disk shows the token, and the chain does not show the name");

  assert.deepEqual([(await studio.say(channel, "42", "hello")).code, (await backup.say(channel, "42", "hello")).code], ["not_linked", "channel_off"]);
  const attempt = await app.startLink(row);
  assert.equal(await app.arrived(attempt), null);
  assert.equal((await studio.say(channel, "42", attempt.code)).code, "code_taken");
  const proof = await app.arrived(attempt);
  assert.ok(proof);
  assert.equal((await studio.say(channel, "42", "hello")).allowed, false);
  await sign("link the account that sent the code", app.prepareLink("channel:link", attempt, proof, { label: "My Telegram", actions: ["read", "ask", "converse"] }));
  row = await only();
  assert.deepEqual(row.accounts.map((a) => [a.label, a.mine, a.link.actions]), [["My Telegram", true, ["read", "ask", "converse"]]]);
  await studio.active();
  const hello = await studio.say(channel, "42", "OK");
  assert.deepEqual([hello.allowed, hello.human_id], [true, humanId]);
  for (const [account, action] of [["43", "converse"], ["42", "pause"], ["42", "approve"], ["42", "execute"]]) assert.equal((await studio.say(channel, account, "同意", action)).allowed, false, `${account} ${action}`);
  checks.push("the contract accepts the Host's proof, and the Host then takes that account for that person and nothing beyond the allowed actions");

  await sign("move the bot to backup", app.prepareCredentials("channel:move", { kind: "telegram", credentials, membershipId: backup.membershipId, label: "Team bot", existing: { bindingId: channel, version: row.binding.version } }));
  assert.deepEqual([await studio.active(), (await studio.say(channel, "42", "hello")).code, (await readdir(studio.dir)).length], [0, "channel_off", 0]);
  assert.equal(await app.deliver(channel), "ready");
  assert.equal((await backup.say(channel, "42", "hello")).allowed, true);
  checks.push("after a move the old Host stops and forgets, and the account works on the new one without linking again");

  await sign("turn it off", app.prepareEnabled("channel:off", await only(), false));
  assert.deepEqual([await backup.active(), (await backup.say(channel, "42", "hello")).code], [0, "channel_off"]);
  await sign("turn it on", app.prepareEnabled("channel:on", await only(), true));
  assert.equal(await backup.active(), 1);
  row = await only();
  await sign("unlink the account", app.prepareUnlink("channel:unlink", row, row.accounts[0].link));
  await backup.active();
  assert.equal((await backup.say(channel, "42", "hello")).code, "not_linked");
  checks.push("turning off and unlinking take effect on the Host");

  await execute("revoke backup", sdk.host.revokeMembership({ ...auth, membershipId: backup.membershipId }), deviceKey);
  assert.equal(await backup.active(), 0);
  assert.equal((await only()).host, null);
  checks.push("a revoked Host stops, and the App says that the channel needs another");

  const report = {
    issues: [42, 44], generatedAt: new Date().toISOString(), chain: { network: "localnet", chainIdentifier }, packageId, collaborationPackageId: collaboration.packageId, checks, transactions,
    limits: { keys: "generated for this run and discarded", hosts: "envd's channel service in two processes on one computer", coordinator: "left out", chat: "no platform was reached", app: "its controller, not its window or vault" },
  };
  await writeFile(output, `${JSON.stringify(report, null, 2)}\n`);
  console.log(JSON.stringify({ checks }, null, 2));
} finally {
  children.forEach((child) => child.stdin!.end());
  await rm(root, { recursive: true, force: true });
}
process.exit(0);
