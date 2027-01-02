import { bcs, TypeTagSerializer } from '@mysten/sui/bcs';
import type { Transaction, TransactionArgument } from '@mysten/sui/transactions';
import { deriveDynamicFieldID, normalizeStructTag, normalizeSuiAddress } from '@mysten/sui/utils';
import { sha256 } from '@noble/hashes/sha2.js';
import { FractalMindClient, toBigInt } from './client.js';

const ID = bcs.Address;
const Bytes = bcs.vector(bcs.u8());
const Table = bcs.struct('Table', { id: ID, size: bcs.u64() });
type U64 = bigint | string | number;

export const DELEGATION_STATES = ['offered', 'accepted', 'submitted', 'verified', 'rejected', 'revoked', 'expired', 'declined', 'abandoned'] as const;
export type DelegationState = (typeof DELEGATION_STATES)[number];
export const DELEGATION_OUTCOMES = ['none', 'complete', 'incomplete'] as const;
export type DelegationOutcome = (typeof DELEGATION_OUTCOMES)[number];

const ActorBcs = bcs.struct('Actor', { human_id: ID, device: ID, grant_id: ID });
export const DelegationBcs = bcs.struct('Delegation', {
  id: ID, from_org: ID, to_org: ID, parent: bcs.option(ID), path: bcs.vector(ID), terms_hash: Bytes,
  budget_asset: bcs.string(), budget_limit: bcs.u64(), expires_at_ms: bcs.u64(), state: bcs.u8(), version: bcs.u64(), round: bcs.u64(),
  outcome: bcs.u8(), result_hash: Bytes, spent: bcs.u64(), reason_hash: Bytes,
  offered_by: ActorBcs, accepted_by: bcs.option(ActorBcs), submitted_by: bcs.option(ActorBcs), decided_by: bcs.option(ActorBcs),
  created_at_ms: bcs.u64(), updated_at_ms: bcs.u64(), parts: Table, allocated: bcs.u64(), open_parts: bcs.u64(), unresolved_parts: bcs.u64(),
});
export const DelegationChangedBcs = bcs.struct('DelegationChanged', {
  delegation_id: ID, from_org: ID, to_org: ID, parent: bcs.option(ID), state: bcs.u8(), version: bcs.u64(), round: bcs.u64(), outcome: bcs.u8(),
  terms_hash: Bytes, result_hash: Bytes, reason_hash: Bytes, budget_limit: bcs.u64(), spent: bcs.u64(), expires_at_ms: bcs.u64(),
  open_parts: bcs.u64(), unresolved_parts: bcs.u64(), by_human: bcs.option(ID), at_ms: bcs.u64(),
});
export const PartSettledBcs = bcs.struct('PartSettled', { delegation_id: ID, part_id: ID, replaces: bcs.option(ID), succeeded: bcs.bool(), part_state: bcs.u8() });
const DirectoryBcs = bcs.struct('Directory', { id: ID, sent: Table, received: Table });

// ===== What the hashes stand for. These documents never go on the chain. =====

/** Something the offering side lets the receiver see, named before it is sent.
 * Anything that is not in this list was not agreed to be shared. */
export interface SharedItem { name: string; sha256: string; bytes: number }
export interface DelegationTerms {
  schema: 'fractalmind.delegation-terms.v1';
  goal: string;
  acceptance: string[];
  shared: SharedItem[];
  /** 16 random bytes as hex. The hash is public, so without it anyone could
   * test guesses at a short text. */
  salt: string;
}
export interface DelegationResult {
  schema: 'fractalmind.delegation-result.v1';
  /** The terms this answers, so that a result cannot be used for others. */
  terms_sha256: string;
  round: number;
  summary: string;
  /** One for each acceptance item, in order. */
  items: { result: 'met' | 'not_met' | 'not_checked'; detail: string }[];
  evidence: SharedItem[];
  /** Outcomes of parts that were handed on, failed ones included. */
  parts: { delegation: string; state: DelegationState; outcome: DelegationOutcome; replaces: string | null }[];
  salt: string;
}
export interface DelegationReason { schema: 'fractalmind.delegation-reason.v1'; text: string; salt: string }
export type DelegationDocument = DelegationTerms | DelegationResult | DelegationReason;

const hex = (value: Uint8Array | number[]) => Array.from(value, byte => byte.toString(16).padStart(2, '0')).join('');
const line = (value: unknown, max: number) => typeof value === 'string' && value.trim().length > 0 && new TextEncoder().encode(value).length <= max;
const exactly = (value: object, keys: string[]) => Object.keys(value).sort().join() === [...keys].sort().join();
const items = (value: unknown): value is SharedItem[] => Array.isArray(value) && value.length <= 32 && new Set(value.map(row => row?.name)).size === value.length
  && value.every(row => row && exactly(row, ['name', 'sha256', 'bytes']) && line(row.name, 200) && /^[0-9a-f]{64}$/.test(row.sha256) && Number.isSafeInteger(row.bytes) && row.bytes >= 0);

/** Refuses anything that is not in the agreed format, unknown fields included:
 * an extra field would be shared without anyone having named it. */
export function checkDelegationDocument<T extends DelegationDocument>(document: T): T {
  const d = document as DelegationDocument;
  let ok = !!d && typeof d === 'object' && /^[0-9a-f]{32}$/.test(d.salt);
  if (ok && d.schema === 'fractalmind.delegation-terms.v1')
    ok = exactly(d, ['schema', 'goal', 'acceptance', 'shared', 'salt']) && line(d.goal, 2000) && Array.isArray(d.acceptance) && d.acceptance.length > 0 && d.acceptance.length <= 16 && d.acceptance.every(row => line(row, 500)) && items(d.shared);
  else if (ok && d.schema === 'fractalmind.delegation-result.v1')
    ok = exactly(d, ['schema', 'terms_sha256', 'round', 'summary', 'items', 'evidence', 'parts', 'salt']) && /^[0-9a-f]{64}$/.test(d.terms_sha256) && Number.isSafeInteger(d.round) && d.round > 0 && line(d.summary, 4000)
      && Array.isArray(d.items) && d.items.length <= 16 && d.items.every(row => row && exactly(row, ['result', 'detail']) && ['met', 'not_met', 'not_checked'].includes(row.result) && line(row.detail, 1000)) && items(d.evidence)
      && Array.isArray(d.parts) && d.parts.length <= 64 && d.parts.every(row => row && exactly(row, ['delegation', 'state', 'outcome', 'replaces']) && /^0x[0-9a-f]{64}$/.test(row.delegation) && (row.replaces === null || /^0x[0-9a-f]{64}$/.test(row.replaces)) && DELEGATION_STATES.includes(row.state) && DELEGATION_OUTCOMES.includes(row.outcome));
  else if (ok && d.schema === 'fractalmind.delegation-reason.v1') ok = exactly(d, ['schema', 'text', 'salt']) && line(d.text, 2000);
  else ok = false;
  if (!ok) throw new Error('Invalid delegation document.');
  return document;
}
const sorted = (value: unknown): unknown => Array.isArray(value) ? value.map(sorted)
  : value && typeof value === 'object' ? Object.fromEntries(Object.keys(value).sort().map(key => [key, sorted((value as Record<string, unknown>)[key])])) : value;
/** The commitment on the chain: the same for both sides however the JSON was
 * written down. */
export function delegationHash(document: DelegationDocument): Uint8Array {
  return sha256(new TextEncoder().encode(`fractalmind.delegation.v1:${JSON.stringify(sorted(checkDelegationDocument(document)))}`));
}
/** Whether a result may be submitted as complete: it answers these terms, and
 * every acceptance item is met. The contract checks the parts again. */
export function delegationOutcome(terms: DelegationTerms, result: DelegationResult): Exclude<DelegationOutcome, 'none'> {
  checkDelegationDocument(result);
  if (result.terms_sha256 !== hex(delegationHash(terms)) || result.items.length !== terms.acceptance.length) throw new Error('This result is about other terms.');
  // A failed part is made good only by a replacement that succeeded.
  const good = (id: string, seen: string[] = []): boolean => !seen.includes(id) && result.parts.some(part => part.delegation === id ? part.state === 'verified' && part.outcome === 'complete' : part.replaces === id && good(part.delegation, [...seen, id]));
  return result.items.every(item => item.result === 'met') && result.parts.every(part => good(part.delegation)) ? 'complete' : 'incomplete';
}

/** An accepted delegation as a goal of the receiving organization, in the form
 * `fractalmind okr draft create --file` takes. It starts nothing: a person of
 * that organization still decides who works on it and within which limits. */
export function delegationOkrDraft(delegation: Pick<ReturnType<typeof DelegationBcs.parse>, 'id' | 'state' | 'terms_hash' | 'expires_at_ms'>, terms: DelegationTerms) {
  if (DELEGATION_STATES[delegation.state] !== 'accepted') throw new Error('Only an accepted delegation becomes a goal.');
  if (hex(delegation.terms_hash) !== hex(delegationHash(terms))) throw new Error('These are not the accepted terms.');
  return {
    logicalId: `delegation-${delegation.id.slice(2, 34)}`,
    priority: 1,
    deadlineMs: delegation.expires_at_ms,
    krs: [{ baseline: '0', target: String(terms.acceptance.length), weight: '1', maxAgeMs: '604800000' }],
    objective: terms.goal,
    acceptance: terms.acceptance,
    delegation: delegation.id,
  };
}

// ===== The chain of delegations, from events alone =====

export type DelegationEvent = { type: 'changed'; event: ReturnType<typeof DelegationChangedBcs.parse> } | { type: 'settled'; event: ReturnType<typeof PartSettledBcs.parse> };
export interface DelegationNode {
  id: string; fromOrg: string; toOrg: string; parent: string | null;
  state: DelegationState; outcome: DelegationOutcome; round: number;
  /** Every state it went through, oldest first. */
  history: { state: DelegationState; version: string; atMs: number; byHuman: string | null }[];
  replaces: string | null;
  parts: DelegationNode[];
}
const succeeded = (node: DelegationNode) => node.state === 'verified' && node.outcome === 'complete';
/** Rebuilds every chain. Events may arrive in any order or twice. A missing
 * one is an error, because a gap could be where a failure was. */
export function delegationChains(events: readonly DelegationEvent[]): DelegationNode[] {
  const rows = new Map<string, Map<string, Extract<DelegationEvent, { type: 'changed' }>['event']>>();
  const replaces = new Map<string, string | null>();
  for (const { type, event } of events) {
    if (type === 'settled') { replaces.set(event.part_id, event.replaces); continue; }
    const versions = rows.get(event.delegation_id) ?? new Map();
    const same = versions.get(event.version);
    if (same && JSON.stringify(same) !== JSON.stringify(event)) throw new Error('Two events disagree about one version.');
    versions.set(event.version, event);
    rows.set(event.delegation_id, versions);
  }
  const nodes = new Map<string, DelegationNode>();
  for (const [id, versions] of rows) {
    const list = [...versions.values()].sort((a, b) => Number(BigInt(a.version) - BigInt(b.version)));
    if (list.some((event, index) => event.version !== String(index + 1))) throw new Error(`Events of ${id} are missing.`);
    const last = list.at(-1)!;
    const history: DelegationNode['history'] = [];
    for (const event of list) {
      const state = DELEGATION_STATES[event.state];
      if (!state) throw new Error('Unknown delegation state.');
      if (history.at(-1)?.state !== state) history.push({ state, version: event.version, atMs: Number(event.at_ms), byHuman: event.by_human });
    }
    nodes.set(id, { id, fromOrg: last.from_org, toOrg: last.to_org, parent: last.parent, state: history.at(-1)!.state, outcome: DELEGATION_OUTCOMES[last.outcome] ?? 'none', round: Number(last.round), history, replaces: replaces.get(id) ?? null, parts: [] });
  }
  const roots: DelegationNode[] = [];
  for (const node of nodes.values()) {
    if (node.parent === null) { roots.push(node); continue; }
    const whole = nodes.get(node.parent);
    if (!whole) throw new Error(`Events of ${node.parent} are missing.`);
    if (whole.toOrg !== node.fromOrg) throw new Error('A part must come from the organization that took the whole.');
    whole.parts.push(node);
  }
  const order = (list: DelegationNode[]) => { list.sort((a, b) => a.history[0].atMs - b.history[0].atMs || (a.id < b.id ? -1 : 1)); for (const node of list) order(node.parts); return list; };
  return order(roots);
}
/** Every delegation in a chain that ended without a verified complete result,
 * whether or not something replaced it. */
export function delegationFailures(node: DelegationNode): DelegationNode[] {
  const ended = !['offered', 'accepted', 'submitted'].includes(node.state);
  return [...(ended && !succeeded(node) ? [node] : []), ...node.parts.flatMap(delegationFailures)];
}

// ===== Transactions and reads =====

/** The side that acts, with its own organization, person and device. */
interface Authorized { organizationId: string; humanId: string; grantId: string; tx?: Transaction }
interface Change extends Authorized { delegationId: string; expectedVersion: U64 }
interface Offer { toOrganizationId: string; terms: DelegationTerms; budgetLimit: U64; expiresAtMs: U64 }

/** One organization handing work to another. Every builder is the same for
 * strangers and for a parent and its child. They never sign. */
export class DelegationApi {
  private readonly packageId: string;
  private readonly typesPackageId: string;
  private readonly directoryId: string;
  constructor(private readonly fm: FractalMindClient, options: { packageId: string; originalPackageId?: string; directoryId: string }) {
    this.packageId = normalizeSuiAddress(options.packageId);
    this.typesPackageId = normalizeSuiAddress(options.originalPackageId ?? options.packageId);
    this.directoryId = normalizeSuiAddress(options.directoryId);
    if (this.typesPackageId === fm.typesPackageId) throw new Error('The collaboration package is separate from the core protocol.');
  }
  private call(tx: Transaction, name: string, args: TransactionArgument[]) {
    tx.moveCall({ target: `${this.packageId}::delegation::${name}`, arguments: args });
    return tx;
  }
  private authorized(tx: Transaction, input: Authorized) { return [tx.object(input.organizationId), tx.object(input.humanId), tx.object(input.grantId)]; }
  private hash(tx: Transaction, document: DelegationDocument) { return tx.pure.vector('u8', delegationHash(document)); }
  private change(name: string, input: Change, rest: (tx: Transaction) => TransactionArgument[]) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, name, [tx.object(input.delegationId), ...this.authorized(tx, input), tx.pure.u64(toBigInt(input.expectedVersion)), ...rest(tx), tx.object('0x6')]);
  }
  offer(input: Authorized & Offer & { budgetAsset: string }) {
    const tx = this.fm.useTransaction(input.tx);
    if (!line(input.budgetAsset, 32)) throw new Error('Name what the limit counts.');
    return this.call(tx, 'offer', [tx.object(this.directoryId), ...this.authorized(tx, input), tx.object(input.toOrganizationId), this.hash(tx, input.terms), tx.pure.string(input.budgetAsset), tx.pure.u64(toBigInt(input.budgetLimit)), tx.pure.u64(toBigInt(input.expiresAtMs)), tx.object('0x6')]);
  }
  /** `replaces` names a part that failed and that this one stands in for. */
  offerPart(input: Change & Offer & { replaces?: string }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'offer_part', [tx.object(input.delegationId), tx.object(this.directoryId), ...this.authorized(tx, input), tx.object(input.toOrganizationId), tx.pure.u64(toBigInt(input.expectedVersion)), tx.pure.option('id', input.replaces ?? null), this.hash(tx, input.terms), tx.pure.u64(toBigInt(input.budgetLimit)), tx.pure.u64(toBigInt(input.expiresAtMs)), tx.object('0x6')]);
  }
  accept(input: Change & { terms: DelegationTerms }) { return this.change('accept', input, tx => [this.hash(tx, input.terms)]); }
  decline(input: Change & { reason: DelegationReason }) { return this.change('decline', input, tx => [this.hash(tx, input.reason)]); }
  /** The outcome follows from the result; nobody states it separately. */
  submit(input: Change & { terms: DelegationTerms; result: DelegationResult; spent: U64 }) {
    const outcome = DELEGATION_OUTCOMES.indexOf(delegationOutcome(input.terms, input.result));
    return this.change('submit', input, tx => [tx.pure.u8(outcome), this.hash(tx, input.result), tx.pure.u64(toBigInt(input.spent))]);
  }
  abandon(input: Change & { reason: DelegationReason }) { return this.change('abandon', input, tx => [this.hash(tx, input.reason)]); }
  verify(input: Change & { result: DelegationResult }) { return this.change('verify', input, tx => [this.hash(tx, input.result)]); }
  sendBack(input: Change & { reason: DelegationReason }) { return this.change('send_back', input, tx => [this.hash(tx, input.reason)]); }
  reject(input: Change & { reason: DelegationReason }) { return this.change('reject', input, tx => [this.hash(tx, input.reason)]); }
  revoke(input: Change & { reason: DelegationReason }) { return this.change('revoke', input, tx => [this.hash(tx, input.reason)]); }
  expire(input: { delegationId: string; tx?: Transaction }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'expire', [tx.object(input.delegationId), tx.object('0x6')]);
  }
  settlePart(input: { delegationId: string; partId: string; tx?: Transaction }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'settle_part', [tx.object(input.delegationId), tx.object(input.partId), tx.object('0x6')]);
  }

  /** Reads one event of this package. Any other event is null. */
  event(raw: { eventType: string; bcs: Uint8Array }): DelegationEvent | null {
    const type = normalizeStructTag(raw.eventType);
    if (type === `${this.typesPackageId}::delegation::DelegationChanged`) return { type: 'changed', event: DelegationChangedBcs.parse(raw.bcs) };
    if (type === `${this.typesPackageId}::delegation::PartSettled`) return { type: 'settled', event: PartSettledBcs.parse(raw.bcs) };
    return null;
  }
  private async content(id: string, name: string) {
    const objectId = normalizeSuiAddress(id);
    const { object } = await this.fm.client.core.getObject({ objectId, include: { content: true } });
    if (object.objectId !== objectId || object.type !== `${this.typesPackageId}::delegation::${name}` || object.owner.$kind !== 'Shared' || !object.content) throw new Error(`Unexpected ${name} source.`);
    return object.content;
  }
  async get(id: string) { return DelegationBcs.parse(await this.content(id, 'Delegation')); }
  private async entry(parentId: string, name: { type: string; bcs: Uint8Array }) {
    try {
      return (await this.fm.client.core.getDynamicField({ parentId, name })).dynamicField.value;
    } catch (error) {
      // Only the chain saying this exact entry does not exist means "none".
      const missing = deriveDynamicFieldID(parentId, TypeTagSerializer.parseFromStr(name.type), name.bcs);
      const { reason, objectId } = (error ?? {}) as { reason?: unknown; objectId?: unknown };
      if (reason === 'notFound' && objectId === missing) return null;
      throw error;
    }
  }
  /** What an organization sent or received, newest first. Anyone can send an
   * offer, so a received one is only a request until it is accepted. */
  async list(organizationId: string, side: 'sent' | 'received', limit = 50) {
    const org = normalizeSuiAddress(organizationId);
    const directory = DirectoryBcs.parse(await this.content(this.directoryId, 'Directory'));
    const row = await this.entry(directory[side].id, { type: '0x2::object::ID', bcs: ID.serialize(org).toBytes() });
    if (!row) return { total: 0, delegations: [] };
    const rows = Table.parse(row.bcs), total = Number(rows.size), ids: string[] = [];
    for (let at = total - 1; at >= Math.max(0, total - limit); at--) {
      const value = await this.entry(rows.id, { type: 'u64', bcs: bcs.u64().serialize(at).toBytes() });
      if (!value) throw new Error('The directory has a gap.');
      ids.push(ID.parse(value.bcs));
    }
    const delegations = await Promise.all(ids.map(id => this.get(id)));
    if (delegations.some(d => (side === 'sent' ? d.from_org : d.to_org) !== org)) throw new Error('The directory names another organization.');
    return { total, delegations };
  }
}
