// Chat channels of an organization (#42): which Host runs a bot, and which chat
// account speaks for which person. The chain holds both. What it must not show,
// the names and the key behind the account tags, is one encrypted record of the
// organization. Bot tokens are sealed to the Host and forgotten here.
import {
  CHANNEL_ACTIONS,
  CHANNEL_KINDS,
  ChannelApi,
  channelCodeHash,
  channelHash,
  channelId,
  checkChannelCredentials,
  createChannelCode,
  sealChannelCredentials,
  verifyChannelLinkProof,
  type ChannelAction,
  type ChannelBinding,
  type ChannelCredentials,
  type ChannelGrant,
  type ChannelKind,
  type ChannelLinkProof,
  type SelfPayFeeQuote,
  type SelfPayTransactionOutcome,
} from "@fractalmind-labs/fractalmind-sdk";
import type { Transaction } from "@mysten/sui/transactions";
import { toBase64 } from "@mysten/sui/utils";

export { CHANNEL_ACTIONS, CHANNEL_KINDS };
export type { ChannelAction, ChannelKind, ChannelLinkProof };

export class ChannelSettingsError extends Error {
  constructor(
    readonly code:
      | "invalid_credentials"
      | "invalid_input"
      | "invalid_note"
      | "invalid_answer"
      | "host_unavailable"
      | "already_bound"
      | "other_channel"
      | "channel_missing"
      | "state_changed"
      | "invalid_quote",
  ) {
    super(code);
  }
}
const fail = (code: ChannelSettingsError["code"]): never => {
  throw new ChannelSettingsError(code);
};
const hex = (bytes: ArrayLike<number>) => Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
const unhex = (text: string) => Uint8Array.from(text.match(/../g) ?? [], (pair) => parseInt(pair, 16));
const HASH = /^[0-9a-f]{64}$/;
const ID = /^0x[0-9a-f]{64}$/;

// ===== The private part =====

/** One record per organization. Channels are named by the hash that the chain
 * shows, accounts by their tag, so a reader of the chain learns neither. */
export const CHANNEL_NOTE_ID = "chat-channels";
export type ChannelNote = {
  version: 1;
  accountKey: string;
  channels: Record<string, string>;
  accounts: Record<string, string>;
};
export const newChannelNote = (random = crypto.getRandomValues(new Uint8Array(32))): ChannelNote => ({
  version: 1,
  accountKey: hex(random),
  channels: {},
  accounts: {},
});
export function channelLabel(value: string): string {
  const text = value.trim();
  if (!text || text.length > 60 || /[\u0000-\u001f\u007f]/.test(text)) return fail("invalid_input");
  return text;
}
export function parseChannelNote(plaintext: Uint8Array): ChannelNote {
  let note: ChannelNote;
  try {
    note = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(plaintext));
  } catch {
    return fail("invalid_note");
  }
  const names = (value: unknown) =>
    !!value &&
    typeof value === "object" &&
    !Array.isArray(value) &&
    Object.entries(value).every(([key, label]) => HASH.test(key) && typeof label === "string" && label.length <= 60);
  if (!note || typeof note !== "object" || note.version !== 1 || !HASH.test(note.accountKey) || !names(note.channels) || !names(note.accounts))
    return fail("invalid_note");
  return { version: 1, accountKey: note.accountKey, channels: { ...note.channels }, accounts: { ...note.accounts } };
}

// ===== What a Host answers =====

export type ChannelState =
  | "off"
  | "waiting_for_credentials"
  | "credentials_rejected"
  | "credentials_unreadable"
  | "ready"
  | "running"
  | "not_running"
  | "one_per_kind"
  | "unknown";
const STATES: readonly ChannelState[] = ["off", "waiting_for_credentials", "credentials_rejected", "credentials_unreadable", "ready", "running", "not_running", "one_per_kind"];
export type HostAnswer = { code: string; states: Map<string, ChannelState>; proof?: ChannelLinkProof };
export function parseHostAnswer(value: unknown): HostAnswer {
  const answer = value as { code?: unknown; channels?: unknown; proof?: unknown };
  if (!answer || typeof answer !== "object" || typeof answer.code !== "string" || !/^[a-z_]{1,40}$/.test(answer.code)) return fail("invalid_answer");
  const states = new Map<string, ChannelState>();
  const channels = answer.channels ?? [];
  if (!Array.isArray(channels) || channels.length > 1000) return fail("invalid_answer");
  for (const row of channels as { binding_id?: unknown; state?: unknown }[]) {
    if (!row || typeof row.binding_id !== "string" || !ID.test(row.binding_id) || states.has(row.binding_id)) return fail("invalid_answer");
    // A newer Host may know a state that this App does not.
    states.set(row.binding_id, STATES.includes(row.state as ChannelState) ? (row.state as ChannelState) : "unknown");
  }
  let proof: ChannelLinkProof | undefined;
  if (answer.proof !== undefined) {
    const p = answer.proof as ChannelLinkProof;
    if (!p || !HASH.test(p.code_hash) || !HASH.test(p.account_tag) || !/^[0-9]{1,16}$/.test(p.expires_at_ms) || !/^[0-9a-f]{128}$/.test(p.signature)) return fail("invalid_answer");
    proof = { code_hash: p.code_hash, account_tag: p.account_tag, expires_at_ms: p.expires_at_ms, signature: p.signature };
  }
  return { code: answer.code, states, ...(proof ? { proof } : {}) };
}

// ===== The flow =====

export type ChannelHost = {
  membershipId: string;
  coordinatorBindingId: string;
  address: string;
  name: string;
  signingKey: Uint8Array;
  encryptionKey: Uint8Array;
};
export type ChannelRow = {
  binding: ChannelBinding;
  kind: ChannelKind;
  /** Empty where the private record does not name it. */
  label: string;
  host: ChannelHost | null;
  accounts: { link: ChannelGrant; label: string; mine: boolean }[];
};
export type ChannelView = { rows: ChannelRow[]; hosts: ChannelHost[] };
export type SavedNote = { note: ChannelNote | null; revision: string; keyVersion: string };
type Quoted = SelfPayFeeQuote | SelfPayTransactionOutcome;

/** Everything the flow needs from outside. channel-settings-native.ts has the
 * real one. */
export interface ChannelPorts {
  readonly organizationId: string;
  readonly humanId: string;
  readonly grantId: string;
  readonly api: ChannelApi;
  channels(): Promise<{ binding: ChannelBinding; links: ChannelGrant[] }[]>;
  /** Hosts that are members now, with a Coordinator that is not revoked. */
  hosts(): Promise<ChannelHost[]>;
  /** Proves this device again and names its authority; throws without it. */
  authority(): Promise<string>;
  readNote(): Promise<SavedNote>;
  /** Encrypts and adds the save to a transaction. */
  saveNote(tx: Transaction | undefined, note: ChannelNote, saved: SavedNote): Promise<Transaction>;
  query(requestId: string): Promise<SelfPayTransactionOutcome | undefined>;
  prepare(requestId: string, tx: Transaction): Promise<SelfPayFeeQuote>;
  submit(quote: SelfPayFeeQuote): Promise<SelfPayTransactionOutcome>;
  ask(host: ChannelHost, request: object): Promise<unknown>;
  /** Keeps a sealed envelope until its Host has it. It opens on that Host only. */
  readonly pending: Pick<Storage, "getItem" | "setItem" | "removeItem">;
  now(): number;
}

/** A link code that was given to a Host. */
export type LinkAttempt = { row: ChannelRow; code: string; codeHash: string; expiresAtMs: number };
/** Leaves the contract's ten minutes some room for clocks that differ. */
const LINK_CODE_MS = 9 * 60_000;

export class ChannelSettings {
  private plans = new WeakMap<SelfPayFeeQuote, string>();
  constructor(private readonly ports: ChannelPorts) {}

  async view(): Promise<ChannelView> {
    const [list, hosts, saved] = await Promise.all([this.ports.channels(), this.ports.hosts(), this.ports.readNote()]);
    return {
      hosts,
      rows: list.map(({ binding, links }) => ({
        binding,
        kind: binding.kind as ChannelKind,
        label: saved.note?.channels[hex(binding.channel_hash)] ?? "",
        host: hosts.find((h) => h.membershipId === binding.membership_id) ?? null,
        accounts: links.map((link) => ({ link, label: saved.note?.accounts[hex(link.account_tag)] ?? "", mine: link.human_id === this.ports.humanId })),
      })),
    };
  }

  private async quote(requestId: string, build: () => Promise<Transaction>): Promise<Quoted> {
    // An attempt that was already signed is looked up, never signed again.
    const original = await this.ports.query(requestId);
    if (original) return original;
    const pin = await this.ports.authority();
    const quote = await this.ports.prepare(requestId, await build());
    if ((await this.ports.authority()) !== pin) fail("state_changed");
    this.plans.set(quote, pin);
    return quote;
  }
  async submit(quote: SelfPayFeeQuote): Promise<SelfPayTransactionOutcome> {
    const pin = this.plans.get(quote);
    if (!pin) return fail("invalid_quote");
    if ((await this.ports.authority()) !== pin) fail("state_changed");
    return this.ports.submit(quote);
  }
  private get who() {
    const { organizationId, humanId, grantId } = this.ports;
    return { organizationId, humanId, grantId };
  }
  private async row(bindingId: string, version: string) {
    const found = (await this.ports.channels()).find(({ binding }) => binding.id === bindingId)?.binding;
    if (!found) return fail("channel_missing");
    if (found.version !== version) fail("state_changed");
    return found;
  }
  private async host(membershipId: string) {
    return (await this.ports.hosts()).find((h) => h.membershipId === membershipId) ?? fail("host_unavailable");
  }

  /** Binds a new bot to a Host, or gives an existing channel another Host or
   * new credentials. The credentials leave this function sealed. */
  async prepareCredentials<K extends ChannelKind>(
    requestId: string,
    input: { kind: K; credentials: ChannelCredentials[K]; membershipId: string; label: string; existing?: { bindingId: string; version: string } },
  ): Promise<Quoted> {
    const label = channelLabel(input.label);
    let credentials: ChannelCredentials[K];
    try {
      credentials = checkChannelCredentials(input.kind, input.credentials);
    } catch {
      return fail("invalid_credentials");
    }
    return this.quote(requestId, async () => {
      const host = await this.host(input.membershipId);
      const saved = await this.ports.readNote();
      const note = saved.note ?? newChannelNote();
      const accountKey = unhex(note.accountKey);
      const hash = hex(channelHash(this.ports.organizationId, input.kind, channelId(input.kind, credentials, host.address)));
      const current = (await this.ports.channels()).map((c) => c.binding);
      const existing = input.existing ? await this.row(input.existing.bindingId, input.existing.version) : undefined;
      // The linked accounts belong to this bot; another bot is another channel.
      if (existing && (existing.kind !== input.kind || hex(existing.channel_hash) !== hash)) fail("other_channel");
      if (!existing && current.some((b) => hex(b.channel_hash) === hash)) fail("already_bound");
      // With accounts but no key, every one of them would silently stop matching.
      if (!saved.note && current.some((b) => b.links.length)) fail("invalid_note");
      const sealed = await sealChannelCredentials({
        organizationId: this.ports.organizationId, membershipId: host.membershipId, hostAddress: host.address,
        hostEncryptionPublicKey: host.encryptionKey, kind: input.kind, credentials, accountKey,
      });
      accountKey.fill(0);
      const on = { membershipId: host.membershipId, coordinatorBindingId: host.coordinatorBindingId };
      let tx = existing
        ? this.ports.api.rebind({ ...this.who, ...on, channelId: existing.id, expectedVersion: existing.version, credentialHash: sealed.credentialHash })
        : this.ports.api.bind({ ...this.who, ...on, kind: input.kind, channelHash: sealed.channelHash, credentialHash: sealed.credentialHash });
      if (!saved.note || note.channels[hash] !== label)
        tx = await this.ports.saveNote(tx, { ...note, channels: { ...note.channels, [hash]: label } }, saved);
      // Kept before anything is signed: once the chain has the hash, only this
      // envelope fits it.
      this.ports.pending.setItem(pendingKey(hex(sealed.credentialHash)), toBase64(sealed.envelope));
      return tx;
    });
  }

  async prepareEnabled(requestId: string, row: ChannelRow, enabled: boolean): Promise<Quoted> {
    return this.quote(requestId, async () => {
      const binding = await this.row(row.binding.id, row.binding.version);
      return this.ports.api.setEnabled({ ...this.who, channelId: binding.id, expectedVersion: binding.version, enabled });
    });
  }
  async prepareUnlink(requestId: string, row: ChannelRow, link: ChannelGrant): Promise<Quoted> {
    return this.quote(requestId, async () =>
      this.ports.api.unlink({ ...this.who, channelId: row.binding.id, linkId: link.id, expectedVersion: link.version }));
  }

  /** Asks each Host that runs a channel. A Host that cannot be reached leaves
   * its channels out; it never makes one look ready. */
  async states(view: ChannelView): Promise<Map<string, ChannelState>> {
    const out = new Map<string, ChannelState>();
    const hosts = new Map(view.rows.flatMap((r) => (r.host ? [[r.host.membershipId, r.host] as const] : [])));
    await Promise.all([...hosts.values()].map(async (host) => {
      try {
        const answer = parseHostAnswer(await this.ports.ask(host, { op: "status" }));
        if (answer.code !== "ok") return;
        for (const row of view.rows) if (row.host === host) out.set(row.binding.id, answer.states.get(row.binding.id) ?? "unknown");
      } catch {
        /* shown as unknown */
      }
    }));
    return out;
  }

  /** True while this device still holds the envelope that the chain names. */
  canDeliver(row: ChannelRow) {
    return this.ports.pending.getItem(pendingKey(hex(row.binding.credential_hash))) !== null;
  }
  /** Hands the sealed credentials over. Repeating is harmless. */
  async deliver(bindingId: string): Promise<ChannelState> {
    const binding = (await this.ports.channels()).find((c) => c.binding.id === bindingId)?.binding;
    if (!binding) return fail("channel_missing");
    const key = pendingKey(hex(binding.credential_hash));
    const envelope = this.ports.pending.getItem(key);
    if (!envelope) return fail("channel_missing");
    const host = await this.host(binding.membership_id);
    const answer = parseHostAnswer(await this.ports.ask(host, { op: "credentials", binding_id: binding.id, envelope }));
    const state = answer.states.get(binding.id) ?? "unknown";
    if (answer.code !== "ok" || state === "waiting_for_credentials") return fail("host_unavailable");
    this.ports.pending.removeItem(key);
    return state;
  }
  /** The channel that a confirmed bind made. */
  async bound(kind: ChannelKind, label: string) {
    const view = await this.view();
    return view.rows.find((r) => r.kind === kind && r.label === label.trim() && this.canDeliver(r));
  }

  // ===== Linking an account =====

  async startLink(row: ChannelRow): Promise<LinkAttempt> {
    if (!row.host) return fail("host_unavailable");
    const code = createChannelCode();
    const attempt = { row, code, codeHash: hex(channelCodeHash(row.binding.id, this.ports.humanId, code)), expiresAtMs: this.ports.now() + LINK_CODE_MS };
    const answer = await this.askLink(attempt);
    if (answer.code !== "waiting") return fail("host_unavailable");
    return attempt;
  }
  private async askLink(a: LinkAttempt) {
    return parseHostAnswer(await this.ports.ask(a.row.host!, {
      op: "link", binding_id: a.row.binding.id, human_id: this.ports.humanId, code_hash: a.codeHash, expires_at_ms: String(a.expiresAtMs),
    }));
  }
  /** The Host's word on which account sent the code, or null while none has. */
  async arrived(a: LinkAttempt): Promise<ChannelLinkProof | null> {
    const answer = await this.askLink(a);
    if (answer.code === "waiting") return null;
    if (answer.code !== "arrived" || !answer.proof) return fail(answer.code === "expired" ? "state_changed" : "host_unavailable");
    try {
      verifyChannelLinkProof(a.row.binding, this.ports.humanId, a.code, answer.proof, a.row.host!.signingKey, this.ports.now());
    } catch {
      return fail("invalid_answer");
    }
    return answer.proof;
  }
  async prepareLink(requestId: string, a: LinkAttempt, proof: ChannelLinkProof, input: { label: string; actions: readonly ChannelAction[] }): Promise<Quoted> {
    const label = channelLabel(input.label);
    return this.quote(requestId, async () => {
      const binding = await this.row(a.row.binding.id, a.row.binding.version);
      const host = await this.host(binding.membership_id);
      const saved = await this.ports.readNote();
      if (!saved.note) return fail("invalid_note");
      const tx = this.ports.api.link({
        ...this.who, membershipId: host.membershipId, coordinatorBindingId: host.coordinatorBindingId, channelId: binding.id, code: a.code, proof, actions: input.actions,
      });
      return this.ports.saveNote(tx, { ...saved.note, accounts: { ...saved.note.accounts, [proof.account_tag]: label } }, saved);
    });
  }
}
const pendingKey = (credentialHash: string) => `fractalmind.channel-envelope.v1:${credentialHash}`;
