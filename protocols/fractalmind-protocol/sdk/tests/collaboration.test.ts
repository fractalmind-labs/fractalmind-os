import assert from 'node:assert/strict';
import test from 'node:test';
import { bcs, TypeTagSerializer } from '@mysten/sui/bcs';
import type { ClientWithCoreApi } from '@mysten/sui/client';
import { deriveDynamicFieldID } from '@mysten/sui/utils';
import { FractalMindClient } from '../src/client.js';
import { AgentLinkBcs, AgentRequestBcs, CollaborationApi, agentRequestHash, agentResultHash, type AgentLinkTerms } from '../src/collaboration.js';

const id = (n: number) => `0x${n.toString(16).padStart(64, '0')}`;
const pkg = id(77), registry = id(78), org = id(2);
const authorized = { organizationId: org, humanId: id(3), grantId: id(4) };
const side = (n: number) => ({ membershipId: id(n), bindingId: id(n + 1), managedAgentId: id(n + 2) });
const terms: AgentLinkTerms = { from: side(10), to: side(20), role: '審查', actions: ['ask', 'file.read'], paths: { 'file.read': ['docs'] }, maxCalls: 2, budgetLimit: 5, expiresAtMs: 1700000000000 };
const api = (client?: unknown) => new CollaborationApi(new FractalMindClient({ packageId: id(1), network: 'localnet', client: client as ClientWithCoreApi }), { packageId: pkg, registryId: registry });

test('a request commits to its text, limits and salt the way envd does', () => {
  const body = { message: '請讀 notes.md', task: '{"kind":"inspect_text_files","paths":["notes.md"]}', paths: { 'file.read': ['docs', '.'] }, max_calls: '2', salt: '000102030405060708090a0b0c0d0e0f' };
  // The same vector is in envd's agent_links_test.go.
  assert.equal(Buffer.from(agentRequestHash(body, 'file.read')).toString('hex'), '7df85c380ae7aa08680cb2418dc5dbb8fef8453a3f943b275ed6d7d8feadc07e');
  assert.notDeepEqual(agentRequestHash({ ...body, salt: '0'.repeat(32) }, 'file.read'), agentRequestHash(body, 'file.read'));
  assert.throws(() => agentRequestHash(body, 'file.write'));
  assert.throws(() => agentRequestHash({ ...body, max_calls: '0' }, 'file.read'));
  assert.throws(() => agentRequestHash({ ...body, max_calls: '0' }, 'ask'));
  assert.throws(() => agentRequestHash({ ...body, salt: '' }, 'file.read'));
  assert.equal(agentResultHash(body.salt, '{"ok":true}'), 'ecbbbe4e90bd7ddb3594bc3c597cc4070adbb16738fc5188ec7add8557d7bb6e');
});

test('a person signs who may ask whom, for what and how much', () => {
  const call = (tx: ReturnType<CollaborationApi['createLink']>) => tx.getData().commands[0].MoveCall!;
  const created = call(api().createLink({ ...authorized, ...terms }));
  assert.equal(`${created.package}::${created.module}::${created.function}`, `${pkg}::collaboration::create_link`);
  assert.equal(created.arguments.length, 17);
  assert.equal(call(api().updateLink({ ...authorized, ...terms, linkId: id(30), expectedVersion: 1 })).arguments.length, 19);
  assert.equal(call(api().revokeLink({ ...authorized, linkId: id(30), expectedVersion: 1 })).arguments.length, 7);
  assert.equal(call(api().stopRequest({ ...authorized, linkId: id(30), requestId: id(31) })).arguments.length, 6);
  for (const bad of [{ to: terms.from }, { role: '' }, { actions: [] }, { actions: ['ask', 'ask'] }, { actions: ['file.write'] }, { maxCalls: 6 }, { maxCalls: 1001, budgetLimit: 2000 }] as Partial<AgentLinkTerms>[])
    assert.throws(() => api().createLink({ ...authorized, ...terms, ...bad }), JSON.stringify(bad));
  assert.throws(() => new CollaborationApi(new FractalMindClient({ packageId: id(1), network: 'localnet' }), { packageId: id(1), registryId: registry }));
});

const party = (n: number) => ({ managed_agent: id(n), managed_version: '1', membership_id: id(n + 1), membership_version: '1', host_address: id(n + 2) });
const link = { id: id(40), org_id: org, human_id: id(3), human_generation: '1', from: party(10), to: party(20), to_workspace: new Array(32).fill(7), role: '審查', version: '1', revoked: false, actions: ['ask'], boundary_hash: new Array(32).fill(8), max_calls: '0', budget_limit: '0', spent: '0', reserved: '0', expires_at_ms: '9', approved_device: id(5), approved_grant: id(4), requests: { id: id(41), size: '0' } };
function chain(options: { missing?: boolean; fail?: boolean; type?: string; foreign?: boolean } = {}) {
  const table = id(79);
  const Table = bcs.struct('Table', { id: bcs.Address, size: bcs.u64() });
  const objects: Record<string, [string, Uint8Array]> = {
    [registry]: ['Registry', bcs.struct('Registry', { id: bcs.Address, organizations: Table }).serialize({ id: registry, organizations: { id: table, size: 1 } }).toBytes()],
    [id(40)]: ['AgentLink', AgentLinkBcs.serialize({ ...link, org_id: options.foreign ? id(9) : org }).toBytes()],
  };
  return { network: 'localnet', core: {
    getObject: async ({ objectId }: { objectId: string }) => ({ object: { objectId, type: `${options.type ?? pkg}::collaboration::${objects[objectId][0]}`, owner: { $kind: 'Shared' }, content: objects[objectId][1] } }),
    getDynamicField: async ({ parentId, name }: { parentId: string; name: { type: string; bcs: Uint8Array } }) => {
      assert.equal(parentId, table);
      assert.equal(bcs.Address.parse(name.bcs), org);
      if (options.fail) throw new Error('RPC unavailable');
      if (options.missing) throw Object.assign(new Error('missing'), { reason: 'notFound', objectId: deriveDynamicFieldID(parentId, TypeTagSerializer.parseFromStr(name.type), name.bcs) });
      return { dynamicField: { value: { type: `${pkg}::collaboration::Links`, bcs: bcs.struct('Links', { live: bcs.vector(bcs.Address), pairs: Table }).serialize({ live: [id(40)], pairs: { id: id(80), size: 1 } }).toBytes() } } };
    },
  } };
}

test('the directory comes from the chain, and a failed read is not an empty one', async () => {
  const links = await api(chain()).listLinks(org);
  assert.equal(links.length, 1);
  assert.equal(links[0].role, '審查');
  assert.equal(links[0].to.host_address, id(22));
  assert.deepEqual(await api(chain({ missing: true })).listLinks(org), []);
  await assert.rejects(api(chain({ fail: true })).listLinks(org), /RPC unavailable/);
  await assert.rejects(api(chain({ type: id(1) })).listLinks(org), /Unexpected Registry source/);
  await assert.rejects(api(chain({ foreign: true })).listLinks(org), /another organization/);
});

test('a request keeps who chose the Agent and how', () => {
  const request = { id: id(50), org_id: org, link_id: id(40), link_version: '1', from: party(10), to: party(20), token: 't', action: 'ask', selected_by: 1, role: '審查', boundary_hash: [], request_hash: [], reserved: '0', spent: '0', settled: true, state: 2, cursor: '3', stop_requested: false, created_at_ms: '1', started_at_ms: '2', updated_at_ms: '3', expires_at_ms: '4', attempt_id: [], result_hash: [] };
  assert.deepEqual(AgentRequestBcs.parse(AgentRequestBcs.serialize(request).toBytes()), request);
});
