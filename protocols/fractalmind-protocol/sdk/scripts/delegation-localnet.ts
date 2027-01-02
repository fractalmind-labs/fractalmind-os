/** One organization hands work to another, on a real local chain (#127).
 *
 * Publishes the core and the collaboration package from an isolated copy, then
 * plays the same rounds twice with the same function: between two strangers
 * and between a parent and its child. Keys are generated here and never saved.
 *
 *   sui start --force-regenesis --with-faucet=127.0.0.1:29123 --fullnode-rpc-port 29000
 *   node --import tsx scripts/delegation-localnet.ts \
 *     "$(python3 scripts/prepare-localnet-package.py --product-packages)" report.json
 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { readFile, realpath, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { requestSuiFromFaucetV2 } from '@mysten/sui/faucet';
import { SuiGrpcClient } from '@mysten/sui/grpc';
import { Ed25519Keypair } from '@mysten/sui/keypairs/ed25519';
import { Transaction } from '@mysten/sui/transactions';
import { DelegationApi, FractalMindSDK, bytesToHex, createDeviceEncryptionKeys, createRecoveryCode, delegationChains, delegationFailures, delegationHash, delegationOkrDraft, recoveryKeys } from '../src/index.js';
import type { DelegationEvent, DelegationNode, DelegationReason, DelegationResult, DelegationTerms } from '../src/index.js';

const baseUrl = process.env.FM_LOCALNET_RPC ?? 'http://127.0.0.1:29000', faucet = process.env.FM_LOCALNET_FAUCET ?? 'http://127.0.0.1:29123';
for (const url of [baseUrl, faucet]) assert.ok(['localhost', '127.0.0.1', '[::1]'].includes(new URL(url).hostname), 'This script only spends localnet SUI.');
assert.ok(process.argv[2] && process.argv[3], 'Pass the isolated core package and a report path.');
const corePath = await realpath(process.argv[2]), graph = dirname(corePath), output = resolve(process.argv[3]);
assert.notEqual(graph, resolve('../contracts'), 'Never rewrite the repository\'s own package addresses.');

const client = new SuiGrpcClient({ baseUrl, network: 'localnet' });
const core = client.core;
const rows: Record<string, unknown>[] = [], checks: string[] = [], events: DelegationEvent[] = [];
const BUDGET = 1_000_000_000n;
const wait = (ms: number) => new Promise(done => setTimeout(done, ms));
let delegations: DelegationApi | undefined;

/** Sends one transaction. `abort` names the error the contract must give; the
 * validators refuse it, not this script. */
async function execute(label: string, tx: Transaction, signer: Ed25519Keypair, abort?: number) {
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
type Data = Awaited<ReturnType<typeof execute>>;
function created(data: Data, suffix: string) {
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
const protocol = await publish('protocol', 'fractalmind_protocol');
const registryId = created(protocol.data, '::organization::ProtocolRegistry');
const collaboration = await publish('collaboration', 'fractalmind_collab');
const sdk = new FractalMindSDK({ packageId: protocol.packageId, registryId, client, network: 'localnet' });
const api = (delegations = new DelegationApi(sdk.client, { packageId: collaboration.packageId, directoryId: created(collaboration.data, '::delegation::Directory') }));
const identityRegistryId = await sdk.identity.resolveRegistry();

interface Person { device: Ed25519Keypair; humanId: string; grantId: string }
interface Side extends Person { name: string; organizationId: string }
async function person(name: string): Promise<Person> {
  const device = Ed25519Keypair.generate(), recovery = recoveryKeys(createRecoveryCode('localnet'), 'localnet');
  for (const recipient of [device.toSuiAddress(), recovery.address]) await requestSuiFromFaucetV2({ host: faucet, recipient });
  const made = await execute(`${name}: identity`, sdk.identity.createIdentity({
    identityRegistryId, network: 'localnet', recoverySigningKey: recovery.signingPublicKey, recoveryEncryptionKey: recovery.encryptionPublicKey, encryptedBackup: randomBytes(64),
    device: device.toSuiAddress(), deviceEncryptionKey: createDeviceEncryptionKeys().publicKey, encryptedDeviceKeys: randomBytes(64),
  }), recovery.signer);
  return { device, humanId: created(made, '::identity::HumanIdentity'), grantId: created(made, '::identity::DeviceGrant') };
}
async function stranger(name: string): Promise<Side> {
  const who = await person(name);
  const org = await execute(`${name}: organization`, sdk.identity.createOrganization({ ...who, name: `${name}-${Date.now()}`, description: '' }), who.device);
  return { ...who, name, organizationId: created(org, '::organization::Organization') };
}
/** A parent led by one person, and its child led by another. */
async function family(): Promise<[Side, Side]> {
  const [a, b] = [await person('parent'), await person('child')];
  const made = await execute('parent: organization', sdk.organization.createOrganization({ name: `Parent-${Date.now()}`, description: '' }), a.device);
  const parent = created(made, '::organization::Organization'), parentCap = created(made, '::organization::OrgAdminCap');
  const sub = await execute('parent: child organization', sdk.fractal.createSubOrganization({ adminCapId: parentCap, parentOrganizationId: parent, name: `Child-${Date.now()}`, description: '' }), a.device);
  const child = created(sub, '::organization::Organization');
  await execute('parent: bind to its person', sdk.identity.migrateOrganization({ ...a, organizationId: parent, adminCapId: parentCap }), a.device);
  const move = new Transaction();
  move.moveCall({ target: `${protocol.packageId}::organization::transfer_admin`, arguments: [move.object(created(sub, '::organization::OrgAdminCap')), move.object(child), move.pure.address(b.device.toSuiAddress())] });
  const handed = await execute('child: another person leads it', move, a.device);
  await execute('child: bind to its person', sdk.identity.migrateOrganization({ ...b, organizationId: child, adminCapId: created(handed, '::organization::OrgAdminCap') }), b.device);
  return [{ ...a, name: 'parent', organizationId: parent }, { ...b, name: 'child', organizationId: child }];
}

const salt = () => bytesToHex(randomBytes(16));
const terms = (goal: string): DelegationTerms => ({ schema: 'fractalmind.delegation-terms.v1', goal, acceptance: ['Name the failing step', 'Quote the log lines'], shared: [{ name: 'job.log', sha256: bytesToHex(randomBytes(32)), bytes: 2048 }], salt: salt() });
const reason = (text: string): DelegationReason => ({ schema: 'fractalmind.delegation-reason.v1', text, salt: salt() });
const answer = (t: DelegationTerms, round: number, met = true, parts: DelegationResult['parts'] = []): DelegationResult => ({
  schema: 'fractalmind.delegation-result.v1', terms_sha256: bytesToHex(delegationHash(t)), round, summary: met ? 'The format check failed.' : 'The log is not enough to tell.',
  items: t.acceptance.map(() => ({ result: met ? 'met' as const : 'not_checked' as const, detail: met ? 'Seen in the shared log.' : 'Not in what was shared.' })), evidence: [], parts, salt: salt(),
});
const by = (side: Side, delegationId: string, expectedVersion: number) => ({ organizationId: side.organizationId, humanId: side.humanId, grantId: side.grantId, delegationId, expectedVersion });
const HOUR = 3_600_000;
async function offer(a: Side, b: Side, t: DelegationTerms, ttl = HOUR) {
  const data = await execute(`${a.name} offers to ${b.name}`, api.offer({ ...a, toOrganizationId: b.organizationId, terms: t, budgetAsset: 'TOOL_CALLS', budgetLimit: 100, expiresAtMs: Date.now() + ttl }), a.device);
  return created(data, '::delegation::Delegation');
}
const called: string[][] = [];
/** One verified after a return, one revoked, one rejected, one declined. It
 * does not know whether the two are related. */
async function rounds(a: Side, b: Side) {
  const from = rows.length;
  const t = terms('Second opinion on a failed check');
  let d = await offer(a, b, t);
  await execute(`${b.name} accepts`, api.accept({ ...by(b, d, 1), terms: t }), b.device);
  await execute(`${b.name} submits`, api.submit({ ...by(b, d, 2), terms: t, result: answer(t, 1), spent: 7 }), b.device);
  await execute(`${a.name} sends it back`, api.sendBack({ ...by(a, d, 3), reason: reason('Quote the lines themselves.') }), a.device);
  const final = answer(t, 2);
  await execute(`${b.name} submits again`, api.submit({ ...by(b, d, 4), terms: t, result: final, spent: 9 }), b.device);
  await execute(`${a.name} verifies`, api.verify({ ...by(a, d, 5), result: final }), a.device);
  assert.equal((await api.get(d)).state, 3);
  d = await offer(a, b, t);
  await execute(`${b.name} accepts`, api.accept({ ...by(b, d, 1), terms: t }), b.device);
  await execute(`${a.name} revokes`, api.revoke({ ...by(a, d, 2), reason: reason('No longer needed.') }), a.device);
  await execute(`${b.name} submits after the revocation`, api.submit({ ...by(b, d, 3), terms: t, result: final, spent: 1 }), b.device, 9825);
  d = await offer(a, b, t);
  await execute(`${b.name} accepts`, api.accept({ ...by(b, d, 1), terms: t }), b.device);
  await execute(`${b.name} submits`, api.submit({ ...by(b, d, 2), terms: t, result: answer(t, 1, false), spent: 7 }), b.device);
  await execute(`${a.name} rejects`, api.reject({ ...by(a, d, 3), reason: reason('The step is not named.') }), a.device);
  d = await offer(a, b, t);
  await execute(`${b.name} declines`, api.decline({ ...by(b, d, 1), reason: reason('No log was shared.') }), b.device);
  assert.ok((await api.list(a.organizationId, 'sent')).total >= 4 && (await api.list(b.organizationId, 'received')).total >= 4);
  called.push(rows.slice(from).map(row => String(row.label).replace(a.name, 'A').replace(b.name, 'B')));
}

const [a, b, c] = [await stranger('A'), await stranger('B'), await stranger('C')];
assert.equal((await sdk.organization.getOrganization(b.organizationId)).parentOrgId ?? null, null);
await rounds(a, b);
const [parent, child] = await family();
await rounds(parent, child);
assert.deepEqual(called[0], called[1]);
checks.push('Strangers and a parent with its child went through the same calls in the same order');

// A third organization, an old result and an ended one.
const t = terms('Only for B');
let d = await offer(a, b, t);
await execute('C accepts what was offered to B', api.accept({ ...by(c, d, 1), terms: t }), c.device, 9822);
await execute('B accepts other terms', api.accept({ ...by(b, d, 1), terms: terms('Something else') }), b.device, 9829);
await execute('B accepts', api.accept({ ...by(b, d, 1), terms: t }), b.device);
const draft = delegationOkrDraft(await api.get(d), t);
assert.equal(draft.krs[0].target, '2');
checks.push('The accepted delegation became a draft goal for B');
await execute('C submits for B', api.submit({ ...by(c, d, 2), terms: t, result: answer(t, 1), spent: 1 }), c.device, 9822);
await execute('B submits', api.submit({ ...by(b, d, 2), terms: t, result: answer(t, 1), spent: 1 }), b.device);
await execute('B verifies its own result', api.verify({ ...by(b, d, 3), result: answer(t, 1) }), b.device, 9822);
await execute('A verifies another result', api.verify({ ...by(a, d, 3), result: answer(t, 1) }), a.device, 9829);
d = await offer(a, b, t, 15_000);
const late = answer(t, 1);
await execute('B accepts', api.accept({ ...by(b, d, 1), terms: t }), b.device);
await execute('B submits in time', api.submit({ ...by(b, d, 2), terms: t, result: late, spent: 1 }), b.device);
while (Date.now() < Number((await api.get(d)).expires_at_ms) + 2_000) await wait(500);
await execute('A verifies after the end', api.verify({ ...by(a, d, 3), result: late }), a.device, 9824);
await execute('C records the expiry', api.expire({ delegationId: d }), c.device);
assert.equal((await api.get(d)).state, 6);

// A asks B, B asks C, and C gives up.
const whole = await offer(a, b, t), piece = terms('One part of it');
await execute('B accepts the whole', api.accept({ ...by(b, whole, 1), terms: t }), b.device);
const handOn = await execute('B hands a part to C', api.offerPart({ ...by(b, whole, 2), toOrganizationId: c.organizationId, terms: piece, budgetLimit: 40, expiresAtMs: Date.now() + HOUR / 2 }), b.device);
const part = created(handOn, '::delegation::Delegation');
await execute('C accepts the part', api.accept({ ...by(c, part, 1), terms: piece }), c.device);
await execute('C gives the part up', api.abandon({ ...by(c, part, 2), reason: reason('Cannot reproduce it.') }), c.device);
const claim = answer(t, 1);
await execute('B calls the whole complete before settling', api.submit({ ...by(b, whole, 3), terms: t, result: claim, spent: 5 }), b.device, 9828);
await execute('The part is settled', api.settlePart({ delegationId: whole, partId: part }), c.device);
await execute('B calls the whole complete after settling', api.submit({ ...by(b, whole, 4), terms: t, result: claim, spent: 5 }), b.device, 9828);
const honest = answer(t, 1, false, [{ delegation: part, state: 'abandoned', outcome: 'none', replaces: null }]);
await execute('B submits it as incomplete', api.submit({ ...by(b, whole, 4), terms: t, result: honest, spent: 5 }), b.device);
await execute('A takes the incomplete result', api.verify({ ...by(a, whole, 5), result: honest }), a.device);

// Nothing but the events of the transactions above.
const chains = delegationChains(events);
const root = chains.find(node => node.id === whole)!;
assert.deepEqual([root.fromOrg, root.toOrg, root.parts.map(p => [p.fromOrg, p.toOrg, p.state])], [a.organizationId, b.organizationId, [[b.organizationId, c.organizationId, 'abandoned']]]);
assert.deepEqual([root.state, root.outcome], ['verified', 'incomplete']);
assert.deepEqual(delegationFailures(root).map(node => node.id), [whole, part]);
checks.push('Events alone gave back A to B to C and C\'s failure');
// The events and the objects tell the same story.
for (const node of chains.flatMap(function all(n: DelegationNode): DelegationNode[] { return [n, ...n.parts.flatMap(all)]; })) {
  const object = await api.get(node.id);
  assert.equal(object.version, node.history.length ? String(events.filter(e => e.type === 'changed' && e.event.delegation_id === node.id).length) : '');
}
checks.push('Every event matches its object');
// No document, name or log text is on the chain.
const raw = Buffer.from((await core.getObject({ objectId: whole, include: { content: true } })).object.content!).toString('latin1');
assert.ok(!raw.includes('Only for B') && !raw.includes('job.log'));
checks.push('The object holds hashes, not the shared text');

const report = {
  schema: 'fractalmind.delegation-localnet.v1', network: 'localnet', chain: await core.getChainIdentifier(), sui: execFileSync('sui', ['--version'], { encoding: 'utf8' }).trim(),
  packageId: protocol.packageId, collaborationPackageId: collaboration.packageId, checks, transactions: rows,
  rounds: called[0], chains: chains.map(function show(n: DelegationNode): object { return { id: n.id, from: n.fromOrg, to: n.toOrg, state: n.state, outcome: n.outcome, round: n.round, history: n.history.map(h => h.state), parts: n.parts.map(show) }; }),
  privateKeysInReport: false,
};
await writeFile(output, JSON.stringify(report, null, 2) + '\n');
console.log(JSON.stringify({ complete: true, transactions: rows.length, checks }, null, 2));
process.exit(0);
