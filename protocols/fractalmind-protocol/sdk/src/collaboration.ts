import { bcs, TypeTagSerializer } from '@mysten/sui/bcs';
import type { Transaction, TransactionArgument } from '@mysten/sui/transactions';
import { deriveDynamicFieldID, normalizeStructTag, normalizeSuiAddress } from '@mysten/sui/utils';
import { sha256 } from '@noble/hashes/sha2.js';
import { FractalMindClient, toBigInt } from './client.js';
import { executionBoundaryHash } from './execution-boundary.js';

const ID = bcs.Address;
const Bytes = bcs.vector(bcs.u8());
const Table = bcs.struct('Table', { id: ID, size: bcs.u64() });
type U64 = bigint | string | number;

/** What one Agent may ask of another. Writing is not in the list: it still takes
 * a command signed on a person's device. */
export const AGENT_LINK_ACTIONS = ['ask', 'status', 'file.read'] as const;
export type AgentLinkAction = (typeof AGENT_LINK_ACTIONS)[number];
export const AGENT_REQUEST_STATES = Object.freeze({ queued: 0, running: 1, succeeded: 2, failed: 3, needsConfirmation: 4, cancelled: 5 });

const PartyBcs = bcs.struct('Party', {
  managed_agent: ID, managed_version: bcs.u64(), membership_id: ID, membership_version: bcs.u64(), host_address: ID,
});
export const AgentLinkBcs = bcs.struct('AgentLink', {
  id: ID, org_id: ID, human_id: ID, human_generation: bcs.u64(), from: PartyBcs, to: PartyBcs, to_workspace: Bytes,
  role: bcs.string(), version: bcs.u64(), revoked: bcs.bool(), actions: bcs.vector(bcs.string()), boundary_hash: Bytes,
  max_calls: bcs.u64(), budget_limit: bcs.u64(), spent: bcs.u64(), reserved: bcs.u64(), expires_at_ms: bcs.u64(),
  approved_device: ID, approved_grant: ID, requests: Table,
});
export const AgentRequestBcs = bcs.struct('AgentRequest', {
  id: ID, org_id: ID, link_id: ID, link_version: bcs.u64(), from: PartyBcs, to: PartyBcs, token: bcs.string(), action: bcs.string(),
  selected_by: bcs.u8(), role: bcs.string(), boundary_hash: Bytes, request_hash: Bytes, reserved: bcs.u64(), spent: bcs.u64(), settled: bcs.bool(),
  state: bcs.u8(), cursor: bcs.u64(), stop_requested: bcs.bool(), created_at_ms: bcs.u64(), started_at_ms: bcs.u64(), updated_at_ms: bcs.u64(), expires_at_ms: bcs.u64(),
  attempt_id: Bytes, result_hash: Bytes,
});
const RegistryBcs = bcs.struct('Registry', { id: ID, organizations: Table });
const LinksBcs = bcs.struct('Links', { live: bcs.vector(ID), pairs: Table });

export interface AgentRequestBody {
  message: string;
  task?: string;
  paths: Record<string, string[]>;
  max_calls: string;
  /** 16 random bytes as hex. The hash is public, so without a salt anyone could
   * test guesses at a short question. */
  salt: string;
}

const utf8 = (value: unknown, max: number, empty = false): value is string => {
  if (typeof value !== 'string') return false;
  const bytes = new TextEncoder().encode(value);
  return (empty || bytes.length > 0) && bytes.length <= max && new TextDecoder('utf-8', { fatal: true }).decode(bytes) === value;
};
const hex = (value: Uint8Array) => Array.from(value, byte => byte.toString(16).padStart(2, '0')).join('');
function action(value: string): AgentLinkAction {
  if (!AGENT_LINK_ACTIONS.includes(value as AgentLinkAction)) throw new Error('One Agent cannot ask another for this action.');
  return value as AgentLinkAction;
}

/** The commitment a request puts on the chain. envd computes the same bytes. */
export function agentRequestHash(body: AgentRequestBody, requested: string): Uint8Array {
  const kind = action(requested);
  const calls = toBigInt(body.max_calls);
  const tools = kind === 'file.read';
  if (!/^[0-9a-f]{32}$/.test(body.salt)) throw new Error('A 16-byte salt is required.');
  if (!utf8(body.message, 4096) || !utf8(body.task ?? '', 16384, true) || calls < 0n || calls > 1000n || tools !== calls > 0n || tools !== Boolean(body.task)) throw new Error('Invalid Agent request text, task or budget.');
  const encoded = bcs.struct('AgentRequestBody', {
    version: bcs.u8(), salt: Bytes, action: bcs.string(), message: bcs.string(), task: bcs.string(), boundary: Bytes, max_calls: bcs.u64(),
  }).serialize({
    version: 1, salt: Uint8Array.from(body.salt.match(/../g)!, pair => parseInt(pair, 16)), action: kind, message: body.message, task: body.task ?? '',
    boundary: executionBoundaryHash(body.paths), max_calls: calls,
  }).toBytes();
  const prefix = new TextEncoder().encode('fractalmind.agent-request.v1');
  const input = new Uint8Array(prefix.length + encoded.length);
  input.set(prefix); input.set(encoded, prefix.length);
  return sha256(input);
}

/** The commitment to an answer, over the exact text the Host sent. */
export const agentResultHash = (salt: string, outcome: string) => hex(sha256(new TextEncoder().encode(`fractalmind.agent-result.v1:${salt}:${outcome}`)));

export interface AgentSide { membershipId: string; bindingId: string; managedAgentId: string }
interface Authorized { organizationId: string; humanId: string; grantId: string; tx?: Transaction }
export interface AgentLinkTerms {
  from: AgentSide; to: AgentSide;
  /** What the asked Agent is to the asking one, in the person's words. */
  role: string;
  actions: AgentLinkAction[];
  paths: Record<string, string[]>;
  maxCalls: U64; budgetLimit: U64; expiresAtMs: U64;
}

/** A person's permissions for Agents to ask each other. These builders never
 * sign. Making and answering requests belongs to the two Hosts. */
export class CollaborationApi {
  private readonly packageId: string;
  private readonly typesPackageId: string;
  private readonly registryId: string;
  constructor(private readonly fm: FractalMindClient, options: { packageId: string; originalPackageId?: string; registryId: string }) {
    this.packageId = normalizeSuiAddress(options.packageId);
    this.typesPackageId = normalizeSuiAddress(options.originalPackageId ?? options.packageId);
    this.registryId = normalizeSuiAddress(options.registryId);
    if (this.typesPackageId === fm.typesPackageId) throw new Error('The collaboration package is separate from the core protocol.');
  }
  private call(tx: Transaction, name: string, args: TransactionArgument[]) {
    tx.moveCall({ target: `${this.packageId}::collaboration::${name}`, arguments: args });
    return tx;
  }
  private authorized(tx: Transaction, input: Authorized) { return [tx.object(input.organizationId), tx.object(input.humanId), tx.object(input.grantId)]; }
  private sides(tx: Transaction, input: AgentLinkTerms) {
    if (input.from.managedAgentId === input.to.managedAgentId) throw new Error('An Agent does not need a link to itself.');
    return [input.from, input.to].flatMap(side => [tx.object(side.membershipId), tx.object(side.bindingId), tx.object(side.managedAgentId)]);
  }
  private terms(tx: Transaction, input: AgentLinkTerms) {
    const actions = input.actions.map(action);
    const calls = toBigInt(input.maxCalls), limit = toBigInt(input.budgetLimit);
    if (!utf8(input.role, 64) || !actions.length || new Set(actions).size !== actions.length || calls < 0n || calls > 1000n || calls > limit || toBigInt(input.expiresAtMs) < 1n) throw new Error('Invalid Agent link terms.');
    return [tx.pure.string(input.role), tx.pure.vector('string', actions), tx.pure.vector('u8', executionBoundaryHash(input.paths)), tx.pure.u64(calls), tx.pure.u64(limit), tx.pure.u64(toBigInt(input.expiresAtMs))];
  }
  createLink(input: Authorized & AgentLinkTerms) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'create_link', [tx.object(this.registryId), ...this.authorized(tx, input), ...this.sides(tx, input), ...this.terms(tx, input), tx.object('0x6')]);
  }
  /** New terms for the same two Agents. What was spent still counts, and every
   * request made under the old terms stops being valid. */
  updateLink(input: Authorized & AgentLinkTerms & { linkId: string; expectedVersion: U64 }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'update_link', [tx.object(this.registryId), tx.object(input.linkId), ...this.authorized(tx, input), ...this.sides(tx, input), tx.pure.u64(toBigInt(input.expectedVersion)), ...this.terms(tx, input), tx.object('0x6')]);
  }
  revokeLink(input: Authorized & { linkId: string; expectedVersion: U64 }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'revoke_link', [tx.object(this.registryId), tx.object(input.linkId), ...this.authorized(tx, input), tx.pure.u64(toBigInt(input.expectedVersion)), tx.object('0x6')]);
  }
  stopRequest(input: Authorized & { linkId: string; requestId: string }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'stop_request', [tx.object(input.requestId), tx.object(input.linkId), ...this.authorized(tx, input), tx.object('0x6')]);
  }

  private async content(id: string, name: string) {
    const objectId = normalizeSuiAddress(id);
    const { object } = await this.fm.client.core.getObject({ objectId, include: { content: true } });
    if (object.objectId !== objectId || object.type !== `${this.typesPackageId}::collaboration::${name}` || object.owner.$kind !== 'Shared' || !object.content) throw new Error(`Unexpected ${name} source.`);
    return object.content;
  }
  async getLink(id: string) { return AgentLinkBcs.parse(await this.content(id, 'AgentLink')); }
  async getRequest(id: string) { return AgentRequestBcs.parse(await this.content(id, 'AgentRequest')); }
  /** Every live link of one organization, read from the chain alone. A link here
   * can still be unusable, for example after a Host left; the contract and both
   * Hosts check that again for each request. */
  async listLinks(organizationId: string) {
    const org = normalizeSuiAddress(organizationId);
    const registry = RegistryBcs.parse(await this.content(this.registryId, 'Registry'));
    const parentId = registry.organizations.id;
    const name = { type: '0x2::object::ID', bcs: bcs.Address.serialize(org).toBytes() };
    let field;
    try {
      ({ dynamicField: field } = await this.fm.client.core.getDynamicField({ parentId, name }));
    } catch (error) {
      // Only the chain saying this exact entry does not exist means "no links".
      // A failed read stays an error.
      const missing = deriveDynamicFieldID(parentId, TypeTagSerializer.parseFromStr(name.type), name.bcs);
      const { reason, objectId } = (error ?? {}) as { reason?: unknown; objectId?: unknown };
      if (reason === 'notFound' && objectId === missing) return [];
      throw error;
    }
    if (normalizeStructTag(field.value.type) !== `${this.typesPackageId}::collaboration::Links`) throw new Error('Unexpected link registry entry.');
    const links = await Promise.all(LinksBcs.parse(field.value.bcs).live.map(id => this.getLink(id)));
    if (links.some(link => link.org_id !== org)) throw new Error('The link registry names another organization.');
    return links;
  }
}
