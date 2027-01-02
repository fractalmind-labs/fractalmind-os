import assert from 'node:assert/strict';
import test from 'node:test';
import { bcs, TypeTagSerializer } from '@mysten/sui/bcs';
import type { ClientWithCoreApi } from '@mysten/sui/client';
import { deriveDynamicFieldID } from '@mysten/sui/utils';
import { FractalMindClient } from '../src/client.js';
import { DelegationApi, DelegationBcs, DelegationChangedBcs, DELEGATION_STATES, PartSettledBcs, checkDelegationDocument, delegationChains, delegationFailures, delegationHash, delegationOkrDraft, delegationOutcome, type DelegationEvent, type DelegationReason, type DelegationResult, type DelegationTerms } from '../src/delegation.js';

const id = (n: number) => `0x${n.toString(16).padStart(64, '0')}`;
const pkg = id(77), directory = id(78), A = id(1), B = id(2), C = id(3);
const salt = '000102030405060708090a0b0c0d0e0f';
const terms: DelegationTerms = { schema: 'fractalmind.delegation-terms.v1', goal: '第二意見：PR 檢查為什麼失敗', acceptance: ['指出失敗的步驟', '附上日誌行'], shared: [{ name: 'job.log', sha256: 'a'.repeat(64), bytes: 10 }], salt };
const hex = (v: Uint8Array) => Buffer.from(v).toString('hex');
const result = (over: Partial<DelegationResult> = {}): DelegationResult => ({ schema: 'fractalmind.delegation-result.v1', terms_sha256: hex(delegationHash(terms)), round: 1, summary: '格式檢查失敗', items: [{ result: 'met', detail: 'gofmt' }, { result: 'met', detail: '3 行' }], evidence: [], parts: [], salt, ...over });
const reason: DelegationReason = { schema: 'fractalmind.delegation-reason.v1', text: '缺少日誌', salt };

test('both sides get the same hash, and only for the agreed fields', () => {
  const other = { salt, shared: [{ bytes: 10, sha256: 'a'.repeat(64), name: 'job.log' }], acceptance: terms.acceptance, goal: terms.goal, schema: terms.schema } as DelegationTerms;
  assert.deepEqual(delegationHash(other), delegationHash(terms));
  assert.notDeepEqual(delegationHash({ ...terms, acceptance: [...terms.acceptance].reverse() }), delegationHash(terms));
  assert.notDeepEqual(delegationHash({ ...terms, salt: 'f'.repeat(32) }), delegationHash(terms));
  // Something nobody named is refused instead of being sent along.
  for (const bad of [
    { ...terms, conversation: 'all of it' }, { ...terms, shared: [{ ...terms.shared[0], path: '/home/me' }] }, { ...terms, shared: [terms.shared[0], terms.shared[0]] },
    { ...terms, acceptance: [] }, { ...terms, goal: ' ' }, { ...terms, salt: '' }, { ...terms, schema: 'x' }, { ...reason, text: '' }, result({ items: [{ result: 'fine' as never, detail: 'x' }] }), result({ round: 0 }), null,
  ]) assert.throws(() => checkDelegationDocument(bad as never), /Invalid delegation document/);
});

test('complete means every item met and every failed part made good', () => {
  const part = (n: number, state: 'verified' | 'abandoned', replaces: number | null = null, outcome: 'complete' | 'incomplete' | 'none' = state === 'verified' ? 'complete' : 'none') => ({ delegation: id(n), state, outcome, replaces: replaces === null ? null : id(replaces) });
  assert.equal(delegationOutcome(terms, result()), 'complete');
  assert.equal(delegationOutcome(terms, result({ items: [{ result: 'met', detail: 'x' }, { result: 'not_checked', detail: 'no log' }] })), 'incomplete');
  assert.equal(delegationOutcome(terms, result({ parts: [part(5, 'abandoned')] })), 'incomplete');
  assert.equal(delegationOutcome(terms, result({ parts: [part(5, 'verified', null, 'incomplete')] })), 'incomplete');
  assert.equal(delegationOutcome(terms, result({ parts: [part(5, 'abandoned'), part(6, 'verified')] })), 'incomplete');
  assert.equal(delegationOutcome(terms, result({ parts: [part(5, 'abandoned'), part(6, 'abandoned', 5), part(7, 'verified', 6)] })), 'complete');
  assert.equal(delegationOutcome(terms, result({ parts: [part(5, 'abandoned', 6), part(6, 'abandoned', 5)] })), 'incomplete');
  assert.throws(() => delegationOutcome({ ...terms, goal: 'other' }, result()), /other terms/);
  assert.throws(() => delegationOutcome(terms, result({ items: [{ result: 'met', detail: 'x' }] })), /other terms/);
});

const side = (org: string) => ({ organizationId: org, humanId: id(20), grantId: id(21) });
const api = (client?: unknown) => new DelegationApi(new FractalMindClient({ packageId: id(70), network: 'localnet', client: client as ClientWithCoreApi }), { packageId: pkg, directoryId: directory });
test('every step is one call, the same for any two organizations', () => {
  const call = (tx: ReturnType<DelegationApi['accept']>) => tx.getData().commands[0].MoveCall!;
  const change = { ...side(B), delegationId: id(30), expectedVersion: 1 };
  const offer = { toOrganizationId: B, terms, budgetLimit: 100, expiresAtMs: 1700000000000 };
  const calls = [
    call(api().offer({ ...side(A), ...offer, budgetAsset: 'TOOL_CALLS' })), call(api().offerPart({ ...change, ...offer, toOrganizationId: C, replaces: id(31) })),
    call(api().accept({ ...change, terms })), call(api().decline({ ...change, reason })), call(api().submit({ ...change, terms, result: result(), spent: 3 })), call(api().abandon({ ...change, reason })),
    call(api().verify({ ...change, result: result() })), call(api().sendBack({ ...change, reason })), call(api().reject({ ...change, reason })), call(api().revoke({ ...change, reason })),
    call(api().expire({ delegationId: id(30) })), call(api().settlePart({ delegationId: id(30), partId: id(31) })),
  ];
  assert.deepEqual(calls.map(c => [c.function, c.arguments.length]), [['offer', 10], ['offer_part', 12], ['accept', 7], ['decline', 7], ['submit', 9], ['abandon', 7], ['verify', 7], ['send_back', 7], ['reject', 7], ['revoke', 7], ['expire', 2], ['settle_part', 3]]);
  assert.ok(calls.every(c => c.package === pkg && c.module === 'delegation'));
  // A result with an open item cannot be sent as complete: nobody says so separately.
  const inputs = api().submit({ ...change, terms, result: result({ items: [{ result: 'met', detail: 'x' }, { result: 'not_met', detail: 'y' }] }), spent: 3 }).getData().inputs;
  assert.ok(inputs.some(i => i.Pure?.bytes === Buffer.from([2]).toString('base64')));
  assert.throws(() => api().offer({ ...side(A), ...offer, budgetAsset: '' }));
});

type Row = ReturnType<typeof DelegationChangedBcs.parse>;
const changed = (n: number, from: string, to: string, version: number, state: (typeof DELEGATION_STATES)[number], over: Partial<Row> = {}): DelegationEvent => ({ type: 'changed', event: { delegation_id: id(n), from_org: from, to_org: to, parent: null, state: DELEGATION_STATES.indexOf(state), version: String(version), round: '1', outcome: 0, terms_hash: [], result_hash: [], reason_hash: [], budget_limit: '1', spent: '0', expires_at_ms: '9', open_parts: '0', unresolved_parts: '0', by_human: id(9), at_ms: String(n * 100 + version), ...over } });
test('events alone give back A to B to C, with C\'s failure in view', () => {
  const part = { parent: id(40) };
  const events: DelegationEvent[] = [
    changed(40, A, B, 1, 'offered'), changed(40, A, B, 2, 'accepted'), changed(40, A, B, 3, 'accepted', { open_parts: '1' }), changed(40, A, B, 4, 'accepted', { unresolved_parts: '1' }), changed(40, A, B, 5, 'submitted', { outcome: 2 }), changed(40, A, B, 6, 'verified', { outcome: 2 }),
    changed(41, B, C, 1, 'offered', part), changed(41, B, C, 2, 'accepted', part), changed(41, B, C, 3, 'abandoned', part),
    { type: 'settled', event: { delegation_id: id(40), part_id: id(41), replaces: null, succeeded: false, part_state: 8 } },
  ];
  const [root, ...rest] = delegationChains([...events].reverse().flatMap(e => [e, e]));
  assert.equal(rest.length, 0);
  assert.deepEqual([root.fromOrg, root.toOrg, root.state, root.outcome, root.history.map(h => h.state)], [A, B, 'verified', 'incomplete', ['offered', 'accepted', 'submitted', 'verified']]);
  assert.deepEqual(root.parts.map(p => [p.fromOrg, p.toOrg, p.state]), [[B, C, 'abandoned']]);
  assert.deepEqual(delegationFailures(root).map(n => n.id), [id(40), id(41)]);
  // A gap could hide a failure, so it is an error and not a shorter story.
  assert.throws(() => delegationChains(events.filter(e => !(e.type === 'changed' && e.event.version === '2'))), /missing/);
  assert.throws(() => delegationChains(events.filter(e => e.type !== 'changed' || e.event.delegation_id !== id(40))), /missing/);
  assert.throws(() => delegationChains([...events, changed(41, B, C, 3, 'verified', part)]), /disagree/);
  assert.throws(() => delegationChains([...events.slice(0, 6), changed(41, A, C, 1, 'offered', part)]), /took the whole/);
});

const actor = { human_id: id(20), device: id(22), grant_id: id(21) };
const object = (over: object = {}) => ({ id: id(40), from_org: A, to_org: B, parent: null, path: [A, B], terms_hash: [...delegationHash(terms)], budget_asset: 'TOOL_CALLS', budget_limit: '100', expires_at_ms: '1700000000000', state: 1, version: '2', round: '1', outcome: 0, result_hash: [], spent: '0', reason_hash: [], offered_by: actor, accepted_by: actor, submitted_by: null, decided_by: null, created_at_ms: '1', updated_at_ms: '2', parts: { id: id(50), size: '0' }, allocated: '0', open_parts: '0', unresolved_parts: '0', ...over });
test('an accepted delegation becomes a draft goal and nothing more', () => {
  const draft = delegationOkrDraft(object(), terms);
  assert.deepEqual([draft.logicalId, draft.deadlineMs, draft.krs, draft.delegation], [`delegation-${id(40).slice(2, 34)}`, '1700000000000', [{ baseline: '0', target: '2', weight: '1', maxAgeMs: '604800000' }], id(40)]);
  assert.ok(new TextEncoder().encode(draft.logicalId).length <= 64);
  assert.throws(() => delegationOkrDraft(object({ state: 0 }), terms), /accepted/);
  assert.throws(() => delegationOkrDraft(object(), { ...terms, goal: 'other' }), /accepted terms/);
});

test('each side finds its delegations from the chain, and a failed read is not an empty list', async () => {
  const Table = bcs.struct('Table', { id: bcs.Address, size: bcs.u64() });
  const rows = id(80);
  let broken = false, org = B;
  const notFound = (objectId: string) => Object.assign(new Error('nf'), { reason: 'notFound', objectId });
  const client = { network: 'localnet', core: {
    getObject: async ({ objectId }: { objectId: string }) => {
      const [name, content] = objectId === directory ? ['Directory', bcs.struct('D', { id: bcs.Address, sent: Table, received: Table }).serialize({ id: directory, sent: { id: id(81), size: 0 }, received: { id: id(82), size: 1 } }).toBytes()] : ['Delegation', DelegationBcs.serialize(object({ to_org: org })).toBytes()];
      return { object: { objectId, type: `${pkg}::delegation::${name}`, owner: { $kind: 'Shared' }, content } };
    },
    getDynamicField: async ({ parentId, name }: { parentId: string; name: { type: string; bcs: Uint8Array } }) => {
      if (broken) throw new Error('unavailable');
      if (parentId === id(82)) return { dynamicField: { value: { type: '', bcs: Table.serialize({ id: rows, size: 1 }).toBytes() } } };
      if (parentId === rows) return { dynamicField: { value: { type: '', bcs: bcs.Address.serialize(id(40)).toBytes() } } };
      throw notFound(deriveDynamicFieldID(parentId, TypeTagSerializer.parseFromStr(name.type), name.bcs));
    },
  } };
  const found = await api(client).list(B, 'received');
  assert.deepEqual([found.total, found.delegations.map(d => d.id)], [1, [id(40)]]);
  assert.deepEqual(await api(client).list(B, 'sent'), { total: 0, delegations: [] });
  org = C;
  await assert.rejects(api(client).list(B, 'received'), /another organization/);
  broken = true;
  await assert.rejects(api(client).list(B, 'sent'), /unavailable/);
  const event = changed(40, A, B, 1, 'offered').event as Row;
  assert.deepEqual(api().event({ eventType: `${pkg}::delegation::DelegationChanged`, bcs: DelegationChangedBcs.serialize(event).toBytes() }), { type: 'changed', event });
  const settled = { delegation_id: id(40), part_id: id(41), replaces: id(42), succeeded: true, part_state: 3 };
  assert.deepEqual(api().event({ eventType: `${pkg}::delegation::PartSettled`, bcs: PartSettledBcs.serialize(settled).toBytes() }), { type: 'settled', event: settled });
  assert.equal(api().event({ eventType: `${id(5)}::delegation::PartSettled`, bcs: new Uint8Array() }), null);
});
