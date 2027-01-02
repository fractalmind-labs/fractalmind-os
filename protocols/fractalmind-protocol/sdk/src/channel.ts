import { bcs, TypeTagSerializer } from '@mysten/sui/bcs';
import type { Transaction, TransactionArgument } from '@mysten/sui/transactions';
import { deriveDynamicFieldID, normalizeStructTag, normalizeSuiAddress } from '@mysten/sui/utils';
import { ed25519 } from '@noble/curves/ed25519.js';
import { hmac } from '@noble/hashes/hmac.js';
import { sha256 } from '@noble/hashes/sha2.js';
import { FractalMindClient, toBigInt } from './client.js';
import { wrapKeys } from './identity-crypto.js';

const ID = bcs.Address;
const Bytes = bcs.vector(bcs.u8());
const Table = bcs.struct('Table', { id: ID, size: bcs.u64() });
type U64 = bigint | string | number;
const utf8 = new TextEncoder();

export const CHANNEL_KINDS = ['telegram', 'feishu', 'slack', 'discord', 'imessage'] as const;
export type ChannelKind = (typeof CHANNEL_KINDS)[number];
/** Everything a chat account may do. Approving, accepting results, running
 * privileged work and managing devices are not in the list and never come from
 * a chat. */
export const CHANNEL_ACTIONS = ['read', 'ask', 'supplement', 'pause', 'converse'] as const;
export type ChannelAction = (typeof CHANNEL_ACTIONS)[number];
export const CHANNEL_CODE_TTL_MS = 600_000;

export const ChannelBindingBcs = bcs.struct('ChannelBinding', {
  id: ID, org_id: ID, kind: bcs.string(), channel_hash: Bytes, membership_id: ID, membership_version: bcs.u64(), host_address: ID,
  enabled: bcs.bool(), version: bcs.u64(), credential_hash: Bytes, approved_human: ID, approved_device: ID, approved_grant: ID, updated_at_ms: bcs.u64(),
  accounts: Table, links: bcs.vector(ID), used_codes: Table,
});
export const ChannelGrantBcs = bcs.struct('ChannelGrant', {
  id: ID, org_id: ID, binding_id: ID, account_tag: Bytes, human_id: ID, human_generation: bcs.u64(), actions: bcs.vector(bcs.string()),
  version: bcs.u64(), revoked: bcs.bool(), approved_device: ID, approved_grant: ID, created_at_ms: bcs.u64(),
});
const DirectoryBcs = bcs.struct('Directory', { id: ID, organizations: Table });
const ChannelsBcs = bcs.struct('Channels', { all: bcs.vector(ID), accounts: Table });
const LinkCodeBcs = bcs.struct('LinkCode', { domain: Bytes, binding_id: ID, human_id: ID, code: Bytes });
const LinkProofBcs = bcs.struct('LinkProof', {
  domain: Bytes, org_id: ID, binding_id: ID, binding_version: bcs.u64(), membership_id: ID, membership_version: bcs.u64(), code_hash: Bytes, account_tag: Bytes, expires_at_ms: bcs.u64(),
});
export type ChannelBinding = ReturnType<typeof ChannelBindingBcs.parse>;
export type ChannelGrant = ReturnType<typeof ChannelGrantBcs.parse>;

const toHex = (v: Uint8Array) => Array.from(v, b => b.toString(16).padStart(2, '0')).join('');
function fromHex(value: string, length: number) {
  if (value.length !== length * 2 || !/^[0-9a-f]+$/.test(value)) throw new Error('Invalid channel bytes.');
  return Uint8Array.from(value.match(/../g)!, pair => parseInt(pair, 16));
}
export function channelKind(value: string): ChannelKind {
  if (!CHANNEL_KINDS.includes(value as ChannelKind)) throw new Error('This kind of chat is not supported.');
  return value as ChannelKind;
}

// ===== Credentials =====

/** What a Host needs to run one channel. */
export interface ChannelCredentials {
  telegram: { bot_token: string };
  feishu: { app_id: string; app_secret: string; domain: 'feishu' | 'lark' };
  slack: { bot_token: string; app_token: string };
  discord: { bot_token: string };
  /** Messages on a Mac has no token: the account signed in there is used, and
   * only messages from this phone number or address are read. */
  imessage: { recipient: string };
}
const FIELDS: Record<ChannelKind, Record<string, RegExp>> = {
  telegram: { bot_token: /^[0-9]{5,20}:[A-Za-z0-9_-]{30,64}$/ },
  feishu: { app_id: /^cli_[A-Za-z0-9]{8,64}$/, app_secret: /^[A-Za-z0-9]{16,128}$/, domain: /^(feishu|lark)$/ },
  slack: { bot_token: /^xoxb-[A-Za-z0-9-]{10,256}$/, app_token: /^xapp-[0-9]+-A[A-Z0-9]{6,20}-[0-9]+-[a-f0-9]{16,128}$/ },
  discord: { bot_token: /^[A-Za-z0-9_-]{18,40}\.[A-Za-z0-9_-]{4,16}\.[A-Za-z0-9_-]{20,80}$/ },
  imessage: { recipient: /^(\+[0-9]{6,20}|[^\s@:]{1,64}@[^\s@:]{1,190})$/ },
};
export function checkChannelCredentials<K extends ChannelKind>(kind: K, value: unknown): ChannelCredentials[K] {
  const fields = FIELDS[channelKind(kind)];
  const given = value as Record<string, unknown>;
  if (!given || typeof given !== 'object' || Object.keys(given).sort().join() !== Object.keys(fields).sort().join()
    || Object.entries(fields).some(([name, pattern]) => typeof given[name] !== 'string' || !pattern.test(given[name] as string)))
    throw new Error('These credentials do not have the form this chat uses.');
  return Object.fromEntries(Object.keys(fields).map(name => [name, given[name]])) as unknown as ChannelCredentials[K];
}
/** The public id of the bot or app, read out of its own credentials, so nobody
 * can name a channel other than the one the token opens. */
export function channelId<K extends ChannelKind>(kind: K, credentials: ChannelCredentials[K], hostAddress: string): string {
  const c = checkChannelCredentials(kind, credentials) as unknown as Record<string, string>;
  switch (channelKind(kind)) {
    case 'telegram': return c.bot_token.split(':')[0];
    case 'feishu': return `${c.domain}:${c.app_id}`;
    case 'slack': return c.app_token.split('-')[2];
    case 'discord': {
      const id = atob(c.bot_token.split('.')[0].replace(/-/g, '+').replace(/_/g, '/'));
      if (!/^[0-9]{15,22}$/.test(id)) throw new Error('These credentials do not have the form this chat uses.');
      return id;
    }
    // One signed-in Messages account per Mac.
    case 'imessage': return normalizeSuiAddress(hostAddress);
  }
}
export function channelHash(organizationId: string, kind: ChannelKind, id: string): Uint8Array {
  return sha256(utf8.encode(`fractalmind.channel.v1:${normalizeSuiAddress(organizationId)}:${channelKind(kind)}:${id}`));
}

/** Names an account without telling the chain which one it is. The key never
 * leaves the organization's devices and the Host that runs the channel. */
export function channelAccountTag(accountKey: Uint8Array, kind: ChannelKind, account: string): Uint8Array {
  if (accountKey.length !== 32 || !account || account.length > 256 || /[\u0000-\u001f]/.test(account)) throw new Error('Invalid chat account.');
  return hmac(sha256, accountKey, utf8.encode(`fractalmind.channel-account.v1:${channelKind(kind)}:${account}`));
}

interface SealTarget { organizationId: string; membershipId: string; kind: ChannelKind; channelHash: Uint8Array }
/** envd rebuilds this text from the chain, so an envelope opens only for the
 * channel and the Host membership it was made for. */
export const channelCredentialContext = (t: SealTarget) =>
  `fractalmind.channel-credentials.v1:${normalizeSuiAddress(t.organizationId)}:${normalizeSuiAddress(t.membershipId)}:${channelKind(t.kind)}:${toHex(t.channelHash)}`;
/** Seals the credentials to one Host. Only the hash goes on the chain; the
 * envelope itself goes to the Host. */
export async function sealChannelCredentials<K extends ChannelKind>(input: {
  organizationId: string; membershipId: string; hostAddress: string; hostEncryptionPublicKey: Uint8Array; kind: K; credentials: ChannelCredentials[K]; accountKey: Uint8Array;
}): Promise<{ envelope: Uint8Array; credentialHash: Uint8Array; channelHash: Uint8Array }> {
  if (input.accountKey.length !== 32) throw new Error('Invalid account key.');
  const credentials = checkChannelCredentials(input.kind, input.credentials);
  const hash = channelHash(input.organizationId, input.kind, channelId(input.kind, credentials, input.hostAddress));
  const plain = utf8.encode(JSON.stringify({ version: 1, kind: input.kind, credentials, account_key: toHex(input.accountKey) }));
  try {
    const envelope = await wrapKeys(plain, input.hostEncryptionPublicKey, channelCredentialContext({ ...input, channelHash: hash }));
    return { envelope, credentialHash: sha256(envelope), channelHash: hash };
  } finally { plain.fill(0); }
}

// ===== Linking a chat account =====

/** The words a person sends in the chat: 128 random bits, once, for ten minutes. */
export function createChannelCode(random: Uint8Array = globalThis.crypto.getRandomValues(new Uint8Array(16))) {
  if (random.length !== 16) throw new Error('Invalid link code.');
  return `FML1-${toHex(random)}`;
}
export function parseChannelCode(text: string): Uint8Array {
  const found = /^FML1-([0-9a-f]{32})$/.exec(text.trim());
  if (!found) throw new Error('Invalid link code.');
  return fromHex(found[1], 16);
}
export function channelCodeHash(bindingId: string, humanId: string, code: string): Uint8Array {
  return sha256(LinkCodeBcs.serialize({ domain: utf8.encode('fractalmind.channel-code.v1'), binding_id: bindingId, human_id: humanId, code: parseChannelCode(code) }).toBytes());
}
/** What the Host answers once the code arrived. */
export interface ChannelLinkProof { code_hash: string; account_tag: string; expires_at_ms: string; signature: string }
export function channelLinkProofBytes(binding: Pick<ChannelBinding, 'id' | 'org_id' | 'version' | 'membership_id' | 'membership_version'>, proof: Pick<ChannelLinkProof, 'code_hash' | 'account_tag' | 'expires_at_ms'>): Uint8Array {
  return LinkProofBcs.serialize({
    domain: utf8.encode('fractalmind.channel-link.v1'), org_id: binding.org_id, binding_id: binding.id, binding_version: binding.version,
    membership_id: binding.membership_id, membership_version: binding.membership_version,
    code_hash: fromHex(proof.code_hash, 32), account_tag: fromHex(proof.account_tag, 32), expires_at_ms: proof.expires_at_ms,
  }).toBytes();
}
/** The chain checks the same. Checking first shows a wrong answer before
 * anyone is asked to sign. */
export function verifyChannelLinkProof(binding: ChannelBinding, humanId: string, code: string, proof: ChannelLinkProof, hostPublicKey: Uint8Array, nowMs: number): void {
  const expires = Number(proof.expires_at_ms);
  if (!/^[0-9]{1,16}$/.test(proof.expires_at_ms) || expires <= nowMs || expires - nowMs > CHANNEL_CODE_TTL_MS) throw new Error('The link code has expired.');
  if (proof.code_hash !== toHex(channelCodeHash(binding.id, humanId, code))
    || !ed25519.verify(fromHex(proof.signature, 64), channelLinkProofBytes(binding, proof), hostPublicKey)) throw new Error('The Host answered for another code or channel.');
}

interface Authorized { organizationId: string; humanId: string; grantId: string; tx?: Transaction }
interface OnHost { membershipId: string; coordinatorBindingId: string }

/** Chat channels of an organization. These builders never sign. */
export class ChannelApi {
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
    tx.moveCall({ target: `${this.packageId}::channel::${name}`, arguments: args });
    return tx;
  }
  private who(tx: Transaction, input: Authorized) { return [tx.object(input.organizationId), tx.object(input.humanId), tx.object(input.grantId)]; }
  private on(tx: Transaction, input: OnHost) { return [tx.object(input.membershipId), tx.object(input.coordinatorBindingId)]; }
  private hash(tx: Transaction, value: Uint8Array) {
    if (value.length !== 32) throw new Error('Invalid channel hash.');
    return tx.pure.vector('u8', value);
  }
  bind(input: Authorized & OnHost & { kind: ChannelKind; channelHash: Uint8Array; credentialHash: Uint8Array }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'bind', [tx.object(this.directoryId), ...this.who(tx, input), ...this.on(tx, input), tx.pure.string(channelKind(input.kind)), this.hash(tx, input.channelHash), this.hash(tx, input.credentialHash), tx.object('0x6')]);
  }
  /** Moves the channel to another Host, or gives the same Host new credentials.
   * The Host named before stops being named at once. */
  rebind(input: Authorized & OnHost & { channelId: string; expectedVersion: U64; credentialHash: Uint8Array }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'rebind', [tx.object(input.channelId), ...this.who(tx, input), ...this.on(tx, input), tx.pure.u64(toBigInt(input.expectedVersion)), this.hash(tx, input.credentialHash), tx.object('0x6')]);
  }
  setEnabled(input: Authorized & { channelId: string; expectedVersion: U64; enabled: boolean }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'set_enabled', [tx.object(input.channelId), ...this.who(tx, input), tx.pure.u64(toBigInt(input.expectedVersion)), tx.pure.bool(input.enabled), tx.object('0x6')]);
  }
  link(input: Authorized & OnHost & { channelId: string; code: string; proof: ChannelLinkProof; actions: readonly ChannelAction[] }) {
    const tx = this.fm.useTransaction(input.tx);
    if (!input.actions.length || new Set(input.actions).size !== input.actions.length || input.actions.some(a => !CHANNEL_ACTIONS.includes(a))) throw new Error('A chat account cannot be given this action.');
    return this.call(tx, 'link', [tx.object(input.channelId), ...this.who(tx, input), ...this.on(tx, input),
      tx.pure.vector('u8', parseChannelCode(input.code)), this.hash(tx, fromHex(input.proof.account_tag, 32)), tx.pure.u64(toBigInt(input.proof.expires_at_ms)), tx.pure.vector('u8', fromHex(input.proof.signature, 64)),
      tx.pure.vector('string', [...input.actions]), tx.object('0x6')]);
  }
  unlink(input: Authorized & { channelId: string; linkId: string; expectedVersion: U64 }) {
    const tx = this.fm.useTransaction(input.tx);
    return this.call(tx, 'unlink', [tx.object(input.linkId), tx.object(input.channelId), ...this.who(tx, input), tx.pure.u64(toBigInt(input.expectedVersion)), tx.object('0x6')]);
  }

  private async content(id: string, name: string) {
    const objectId = normalizeSuiAddress(id);
    const { object } = await this.fm.client.core.getObject({ objectId, include: { content: true } });
    if (object.objectId !== objectId || object.type !== `${this.typesPackageId}::channel::${name}` || object.owner.$kind !== 'Shared' || !object.content) throw new Error(`Unexpected ${name} source.`);
    return object.content;
  }
  async getBinding(id: string): Promise<ChannelBinding> { return ChannelBindingBcs.parse(await this.content(id, 'ChannelBinding')); }
  async getGrant(id: string): Promise<ChannelGrant> { return ChannelGrantBcs.parse(await this.content(id, 'ChannelGrant')); }
  /** Every channel of one organization with its linked accounts. */
  async list(organizationId: string): Promise<{ binding: ChannelBinding; links: ChannelGrant[] }[]> {
    const org = normalizeSuiAddress(organizationId);
    const directory = DirectoryBcs.parse(await this.content(this.directoryId, 'Directory'));
    const parentId = directory.organizations.id, name = { type: '0x2::object::ID', bcs: ID.serialize(org).toBytes() };
    let field;
    try {
      ({ dynamicField: field } = await this.fm.client.core.getDynamicField({ parentId, name }));
    } catch (error) {
      // Only the chain saying this exact entry does not exist means "none".
      const missing = deriveDynamicFieldID(parentId, TypeTagSerializer.parseFromStr(name.type), name.bcs);
      const { reason, objectId } = (error ?? {}) as { reason?: unknown; objectId?: unknown };
      if (reason === 'notFound' && objectId === missing) return [];
      throw error;
    }
    if (normalizeStructTag(field.value.type) !== `${this.typesPackageId}::channel::Channels`) throw new Error('Unexpected channel directory entry.');
    return Promise.all(ChannelsBcs.parse(field.value.bcs).all.map(async id => {
      const binding = await this.getBinding(id);
      const links = await Promise.all(binding.links.map(link => this.getGrant(link)));
      if (binding.org_id !== org || links.some(link => link.org_id !== org || link.binding_id !== binding.id || link.revoked)) throw new Error('The channel directory names another organization.');
      return { binding, links };
    }));
  }
}
