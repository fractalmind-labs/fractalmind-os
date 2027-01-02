/** What the local-chain scripts share: an isolated chain, both packages
 * published from a copy, and people with an organization each. Keys are made
 * here and never saved. Only loopback addresses are accepted. */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { readFile, realpath, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { requestSuiFromFaucetV2 } from '@mysten/sui/faucet';
import { SuiGrpcClient } from '@mysten/sui/grpc';
import { Ed25519Keypair } from '@mysten/sui/keypairs/ed25519';
import { Transaction } from '@mysten/sui/transactions';
import { DelegationApi, FractalMindSDK, bytesToHex, createDeviceEncryptionKeys, createRecoveryCode, recoveryKeys } from '../src/index.js';
import type { DelegationEvent, DelegationReason } from '../src/index.js';

const baseUrl = process.env.FM_LOCALNET_RPC ?? 'http://127.0.0.1:29000', faucet = process.env.FM_LOCALNET_FAUCET ?? 'http://127.0.0.1:29123';
for (const url of [baseUrl, faucet]) assert.ok(['localhost', '127.0.0.1', '[::1]'].includes(new URL(url).hostname), 'This script only spends localnet SUI.');
assert.ok(process.argv[2] && process.argv[3], 'Pass the isolated core package and a report path.');
export const output = resolve(process.argv[3]);
const graph = dirname(await realpath(process.argv[2]));
assert.notEqual(graph, resolve('../contracts'), 'Never rewrite the repository\'s own package addresses.');

const client = new SuiGrpcClient({ baseUrl, network: 'localnet' });
export const core = client.core;
export const rows: Record<string, unknown>[] = [], checks: string[] = [], events: DelegationEvent[] = [];
const BUDGET = 1_000_000_000n;
export const wait = (ms: number) => new Promise(done => setTimeout(done, ms));
let delegations: DelegationApi | undefined;

/** Sends one transaction. `abort` names the error the contract must give; the
 * validators refuse it, not this script. */
export async function execute(label: string, tx: Transaction, signer: Ed25519Keypair, abort?: number) {
  const sender = signer.getPublicKey().toSuiAddress();
  tx.setSender(sender);
  tx.setGasBudget(BUDGET);
  await tx.build({ client, onlyTransactionKind: true });
  const coin = (await core.listCoins({ owner: sender })).objects.find(c => BigInt(c.balance) >= BUDGET);
  assert.ok(coin, 'Expected a funded localnet gas coin.');
  const { object: gas } = await core.getObject({ objectId: coin.objectId });
  tx.setGasPayment([{ objectId: gas.objectId, version: gas.version, digest: gas.digest }]);
  tx.setGasPrice((await core.getReferenceGasPrice()).referenceGasPrice);
  const bytes = abort === undefined ? await tx.build({ client }) : await tx.build();
  const result = await core.executeTransaction({ transaction: bytes, signatures: [(await signer.signTransaction(bytes)).signature], include: { effects: true, objectTypes: true, events: true } });
  const data = result.$kind === 'Transaction' ? result.Transaction : result.FailedTransaction;
  const gasUsed = data.effects.gasUsed;
  const cost = BigInt(gasUsed.computationCost) + BigInt(gasUsed.storageCost) - BigInt(gasUsed.storageRebate);
  rows.push({ label, digest: data.digest, success: data.status.success, ...(abort === undefined ? {} : { expectedAbort: abort }), gasMist: String(cost) });
  for (const change of data.effects.changedObjects.filter(o => o.outputState === 'ObjectWrite' || o.outputState === 'PackageWrite')) {
    const until = Date.now() + 20_000;
    while (!(await core.getObject({ objectId: change.objectId }).then(({ object }) => BigInt(object.version) >= BigInt(change.outputVersion!), () => false))) {
      assert.ok(Date.now() < until, `Cannot confirm ${data.digest}.`);
      await wait(100);
    }
  }
  if (abort === undefined) assert.ok(data.status.success, `${label}: ${JSON.stringify(data.status)}`);
  else {
    assert.ok(!data.status.success, `${label} should have been refused`);
    assert.ok(JSON.stringify(data.status).includes(String(abort)), `${label}: expected ${abort}, got ${JSON.stringify(data.status)}`);
    checks.push(`${label}: refused with ${abort}`);
  }
  for (const raw of data.events ?? []) {
    const event = delegations?.event(raw);
    if (event) events.push(event);
  }
  return data;
}
export type Data = Awaited<ReturnType<typeof execute>>;
export function created(data: Data, suffix: string) {
  const ids = data.effects.changedObjects.filter(o => o.idOperation === 'Created' && data.objectTypes?.[o.objectId]?.endsWith(suffix)).map(o => o.objectId);
  assert.equal(ids.length, 1, `Expected one ${suffix}, got ${ids.length}`);
  return ids[0];
}

const publisher = Ed25519Keypair.generate();
await requestSuiFromFaucetV2({ host: faucet, recipient: publisher.toSuiAddress() });
async function publish(folder: string, alias: string) {
  const path = join(graph, folder);
  // A first run of the CLI also prints a question about its own settings.
  const printed = execFileSync('sui', ['move', 'build', '--path', path, '--no-tree-shaking', '--silence-warnings', '--dump-bytecode-as-base64'], { encoding: 'utf8', maxBuffer: 8_000_000, input: 'y\n' });
  const built = JSON.parse(printed.slice(printed.indexOf('{"modules"')));
  const tx = new Transaction();
  const [cap] = tx.publish(built);
  tx.transferObjects([cap], publisher.toSuiAddress());
  const data = await execute(`publish ${folder}`, tx, publisher);
  const packageId = data.effects.changedObjects.find(o => o.outputState === 'PackageWrite')!.objectId;
  const manifest = join(path, 'Move.toml');
  await writeFile(manifest, (await readFile(manifest, 'utf8')).replace(`${alias} = "0x0"`, `${alias} = "${packageId}"`).replace('[package]\n', `[package]\npublished-at = "${packageId}"\n`));
  return { data, packageId };
}
export const protocol = await publish('protocol', 'fractalmind_protocol');
const registryId = created(protocol.data, '::organization::ProtocolRegistry');
export const collaboration = await publish('collaboration', 'fractalmind_collab');
export const sdk = new FractalMindSDK({ packageId: protocol.packageId, registryId, client, network: 'localnet' });
export const api = (delegations = new DelegationApi(sdk.client, { packageId: collaboration.packageId, directoryId: created(collaboration.data, '::delegation::Directory') }));
export const identityRegistryId = await sdk.identity.resolveRegistry();

export interface Person { device: Ed25519Keypair; humanId: string; grantId: string }
export interface Side extends Person { name: string; organizationId: string }
export async function person(name: string): Promise<Person> {
  const device = Ed25519Keypair.generate(), recovery = recoveryKeys(createRecoveryCode('localnet'), 'localnet');
  for (const recipient of [device.toSuiAddress(), recovery.address]) await requestSuiFromFaucetV2({ host: faucet, recipient });
  const made = await execute(`${name}: identity`, sdk.identity.createIdentity({
    identityRegistryId, network: 'localnet', recoverySigningKey: recovery.signingPublicKey, recoveryEncryptionKey: recovery.encryptionPublicKey, encryptedBackup: randomBytes(64),
    device: device.toSuiAddress(), deviceEncryptionKey: createDeviceEncryptionKeys().publicKey, encryptedDeviceKeys: randomBytes(64),
  }), recovery.signer);
  return { device, humanId: created(made, '::identity::HumanIdentity'), grantId: created(made, '::identity::DeviceGrant') };
}
export async function stranger(name: string): Promise<Side> {
  const who = await person(name);
  const org = await execute(`${name}: organization`, sdk.identity.createOrganization({ ...who, name: `${name}-${Date.now()}`, description: '' }), who.device);
  return { ...who, name, organizationId: created(org, '::organization::Organization') };
}

export const salt = () => bytesToHex(randomBytes(16));
export const reason = (text: string): DelegationReason => ({ schema: 'fractalmind.delegation-reason.v1', text, salt: salt() });
export const by = (side: Side, delegationId: string, expectedVersion: number) => ({ organizationId: side.organizationId, humanId: side.humanId, grantId: side.grantId, delegationId, expectedVersion });
export const version = () => execFileSync('sui', ['--version'], { encoding: 'utf8' }).trim();
