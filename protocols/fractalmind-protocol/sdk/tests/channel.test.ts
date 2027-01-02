import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { bcs, TypeTagSerializer } from '@mysten/sui/bcs';
import type { ClientWithCoreApi } from '@mysten/sui/client';
import { deriveDynamicFieldID } from '@mysten/sui/utils';
import { ed25519, x25519 } from '@noble/curves/ed25519.js';
import { FractalMindClient } from '../src/client.js';
import { unwrapKeys } from '../src/identity-crypto.js';
import { CHANNEL_ACTIONS, ChannelApi, ChannelBindingBcs, ChannelGrantBcs, channelAccountTag, channelCodeHash, channelCredentialContext, channelHash, channelId, channelLinkProofBytes, checkChannelCredentials, createChannelCode, parseChannelCode, sealChannelCredentials, verifyChannelLinkProof, type ChannelBinding } from '../src/channel.js';

const id = (n: number) => `0x${n.toString(16).padStart(64, '0')}`;
const hex = (v: Uint8Array) => Buffer.from(v).toString('hex');
const fill = (n: number) => new Uint8Array(32).fill(n);
// Shared with envd, and its signature with the contract's tests.
const v = JSON.parse(readFileSync(new URL('./testdata/channel.json', import.meta.url), 'utf8'));
const org = id(2), human = id(3), host = id(6), pkg = id(77), directory = id(78);
const token = `123456789:${'A'.repeat(35)}`;
const binding: ChannelBinding = {
  id: id(40), org_id: org, kind: 'telegram', channel_hash: [...channelHash(org, 'telegram', '123456789')], membership_id: id(5), membership_version: '1', host_address: host,
  enabled: true, version: '2', credential_hash: [...fill(9)], approved_human: human, approved_device: id(7), approved_grant: id(4), updated_at_ms: '1',
  accounts: { id: id(41), size: '1' }, links: [id(50)], used_codes: { id: id(42), size: '1' },
};

test('the channel comes out of its own credentials', () => {
  assert.equal(channelId('telegram', { bot_token: token }, host), '123456789');
  assert.equal(channelId('feishu', { app_id: 'cli_a1b2c3d4e5', app_secret: 's'.repeat(32), domain: 'feishu' }, host), 'feishu:cli_a1b2c3d4e5');
  assert.equal(channelId('slack', { bot_token: `xoxb-1-2-${'a'.repeat(12)}`, app_token: `xapp-1-A0123456789-12345-${'a'.repeat(32)}` }, host), 'A0123456789');
  assert.equal(channelId('discord', { bot_token: `${Buffer.from('123456789012345678').toString('base64url')}.abcdef.${'x'.repeat(27)}` }, host), '123456789012345678');
  assert.equal(channelId('imessage', { recipient: '+8600000000000' }, host), host);
  for (const [kind, bad] of [['telegram', {}], ['telegram', { bot_token: 'x' }], ['telegram', { bot_token: token, note: 'y' }], ['feishu', { app_id: 'cli_a1b2c3d4e5', app_secret: 's'.repeat(32), domain: 'evil' }], ['imessage', { recipient: 'me' }], ['telegram', null]] as const)
    assert.throws(() => checkChannelCredentials(kind, bad), /form this chat uses/);
  assert.throws(() => checkChannelCredentials('fax' as never, {}), /not supported/);
  assert.equal(hex(channelHash(org, 'telegram', '123456789')), v.channel_hash);
});

test('credentials are sealed to one Host and one channel', async () => {
  const secret = fill(8), accountKey = fill(1);
  const input = { organizationId: org, membershipId: id(5), hostAddress: host, hostEncryptionPublicKey: x25519.getPublicKey(secret), kind: 'telegram' as const, credentials: { bot_token: token }, accountKey };
  const sealed = await sealChannelCredentials(input);
  assert.deepEqual([...sealed.channelHash], binding.channel_hash);
  assert.ok(!Buffer.from(sealed.envelope).includes('AAAAAAAA'));
  const context = channelCredentialContext({ ...input, channelHash: sealed.channelHash });
  assert.equal(context, v.context);
  assert.deepEqual(JSON.parse(new TextDecoder().decode(await unwrapKeys(sealed.envelope, secret, context))), { version: 1, kind: 'telegram', credentials: { bot_token: token }, account_key: '01'.repeat(32) });
  await assert.rejects(unwrapKeys(sealed.envelope, secret, channelCredentialContext({ ...input, membershipId: id(99), channelHash: sealed.channelHash })));
  // The committed envelope is what envd opens in its own test.
  assert.equal(JSON.parse(new TextDecoder().decode(await unwrapKeys(Buffer.from(v.envelope, 'base64'), secret, v.context))).credentials.bot_token, token);
});

test('an account is named by a keyed hash', () => {
  assert.equal(hex(channelAccountTag(fill(1), 'telegram', '42')), v.account_tag);
  assert.notDeepEqual(channelAccountTag(fill(2), 'telegram', '42'), channelAccountTag(fill(1), 'telegram', '42'));
  assert.notDeepEqual(channelAccountTag(fill(1), 'slack', '42'), channelAccountTag(fill(1), 'telegram', '42'));
  for (const bad of ['', 'a\nb', 'x'.repeat(257)]) assert.throws(() => channelAccountTag(fill(1), 'telegram', bad));
});

test('a link needs the code, its person, this channel and the Host key', () => {
  const key = fill(5), now = 1_700_000_000_000;
  const proof = { code_hash: v.code_hash, account_tag: v.account_tag, expires_at_ms: v.expires_at_ms, signature: v.signature };
  const check = (over: Partial<typeof proof> = {}, b = binding, who = human, code = v.code, at = now, pub = ed25519.getPublicKey(key)) => verifyChannelLinkProof(b, who, code, { ...proof, ...over }, pub, at);
  assert.equal(hex(channelCodeHash(binding.id, human, v.code)), v.code_hash);
  assert.equal(hex(channelLinkProofBytes(binding, proof)), v.proof_bytes);
  assert.equal(hex(ed25519.sign(channelLinkProofBytes(binding, proof), key)), v.signature);
  check();
  for (const wrong of [
    () => check({ account_tag: hex(fill(3)) }), () => check({}, { ...binding, version: '3' }), () => check({}, { ...binding, membership_id: id(9) }), () => check({}, binding, id(33)),
    () => check({}, binding, human, createChannelCode()), () => check({}, binding, human, v.code, now + 700_000), () => check({}, binding, human, v.code, now - 400_000), () => check({}, binding, human, v.code, now, ed25519.getPublicKey(fill(6))), () => check({ signature: '00' }),
  ]) assert.throws(wrong);
  assert.match(createChannelCode(), /^FML1-[0-9a-f]{32}$/);
  for (const bad of ['', 'FML1-', v.code.toUpperCase(), `${v.code}0`]) assert.throws(() => parseChannelCode(bad));
});

const who = { organizationId: org, humanId: human, grantId: id(4) }, on = { membershipId: id(5), coordinatorBindingId: id(8) };
const api = (client?: unknown) => new ChannelApi(new FractalMindClient({ packageId: id(70), network: 'localnet', client: client as ClientWithCoreApi }), { packageId: pkg, directoryId: directory });
test('a chat account cannot be given more than the five chat actions', () => {
  const call = (tx: ReturnType<ChannelApi['setEnabled']>) => tx.getData().commands[0].MoveCall!;
  const proof = { code_hash: v.code_hash, account_tag: v.account_tag, expires_at_ms: v.expires_at_ms, signature: v.signature };
  const link = { ...who, ...on, channelId: id(40), code: v.code, proof };
  const calls = [
    call(api().bind({ ...who, ...on, kind: 'telegram', channelHash: fill(1), credentialHash: fill(2) })), call(api().rebind({ ...who, ...on, channelId: id(40), expectedVersion: 1, credentialHash: fill(3) })),
    call(api().setEnabled({ ...who, channelId: id(40), expectedVersion: 1, enabled: false })), call(api().link({ ...link, actions: CHANNEL_ACTIONS })), call(api().unlink({ ...who, channelId: id(40), linkId: id(50), expectedVersion: 1 })),
  ];
  assert.deepEqual(calls.map(c => [c.function, c.arguments.length]), [['bind', 10], ['rebind', 9], ['set_enabled', 7], ['link', 12], ['unlink', 7]]);
  assert.ok(calls.every(c => c.package === pkg && c.module === 'channel'));
  for (const actions of [[], ['approve'], ['execute'], ['manage'], ['ask', 'ask']]) assert.throws(() => api().link({ ...link, actions: actions as never }), /cannot be given/);
  assert.throws(() => new ChannelApi(new FractalMindClient({ packageId: pkg, network: 'localnet' }), { packageId: pkg, directoryId: directory }));
});

const grant = { id: id(50), org_id: org, binding_id: id(40), account_tag: [...channelAccountTag(fill(1), 'telegram', '42')], human_id: human, human_generation: '1', actions: ['ask'], version: '1', revoked: false, approved_device: id(7), approved_grant: id(4), created_at_ms: '1' };
function chain(options: { missing?: boolean; fail?: boolean; type?: string; revoked?: boolean; foreign?: boolean } = {}) {
  const Table = bcs.struct('Table', { id: bcs.Address, size: bcs.u64() }), table = id(79);
  const objects: Record<string, [string, Uint8Array]> = {
    [directory]: ['Directory', bcs.struct('Directory', { id: bcs.Address, organizations: Table }).serialize({ id: directory, organizations: { id: table, size: 1 } }).toBytes()],
    [id(40)]: ['ChannelBinding', ChannelBindingBcs.serialize({ ...binding, org_id: options.foreign ? id(9) : org }).toBytes()],
    [id(50)]: ['ChannelGrant', ChannelGrantBcs.serialize({ ...grant, revoked: Boolean(options.revoked) }).toBytes()],
  };
  return { network: 'localnet', core: {
    getObject: async ({ objectId }: { objectId: string }) => ({ object: { objectId, type: `${options.type ?? pkg}::channel::${objects[objectId][0]}`, owner: { $kind: 'Shared' }, content: objects[objectId][1] } }),
    getDynamicField: async ({ parentId, name }: { parentId: string; name: { type: string; bcs: Uint8Array } }) => {
      assert.equal(parentId, table);
      if (options.fail) throw new Error('RPC unavailable');
      if (options.missing) throw Object.assign(new Error('missing'), { reason: 'notFound', objectId: deriveDynamicFieldID(parentId, TypeTagSerializer.parseFromStr(name.type), name.bcs) });
      return { dynamicField: { value: { type: `${pkg}::channel::Channels`, bcs: bcs.struct('Channels', { all: bcs.vector(bcs.Address), accounts: Table }).serialize({ all: [id(40)], accounts: { id: id(80), size: 1 } }).toBytes() } } };
    },
  } };
}
test('channels and their accounts are read from the chain alone', async () => {
  const [row] = await api(chain()).list(org);
  assert.deepEqual([row.binding, row.links], [binding, [grant]]);
  assert.deepEqual(await api(chain({ missing: true })).list(org), []);
  await assert.rejects(api(chain({ fail: true })).list(org), /RPC unavailable/);
  await assert.rejects(api(chain({ type: id(1) })).list(org), /Unexpected Directory source/);
  for (const wrong of [{ foreign: true }, { revoked: true }]) await assert.rejects(api(chain(wrong)).list(org), /another organization/);
});
