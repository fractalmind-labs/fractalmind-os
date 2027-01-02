import test from "node:test";
import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Ed25519Keypair } from "@mysten/sui/keypairs/ed25519";
import { Transaction } from "@mysten/sui/transactions";
import { fromBase64, normalizeSuiAddress as id } from "@mysten/sui/utils";
import {
  ChannelApi,
  channelAccountTag,
  channelCredentialContext,
  channelHash,
  channelLinkProofBytes,
  createDeviceEncryptionKeys,
  unwrapKeys,
  type FractalMindClient,
  type SelfPayFeeQuote,
  type SelfPayTransactionOutcome,
} from "@fractalmind-labs/fractalmind-sdk";
import {
  ChannelSettings,
  ChannelSettingsError,
  newChannelNote,
  parseChannelNote,
  parseHostAnswer,
  type ChannelNote,
  type ChannelPorts,
  type ChannelRow,
} from "../src/channel-settings";
import { channelsConfigured } from "../src/channel-settings-native";
import { ChannelCard, CHANNEL_FORMS, channelErrorText, channelStateText } from "../src/v2/pages/Channels";
import { LangProvider } from "../src/v2/ui";

const org = id("0x1"), human = id("0x2"), grant = id("0x3"), member = id("0x4"), coordinator = id("0x5"), bindingId = id("0x6"), pkg = id("0x7"), directory = id("0x8"), member2 = id("0x9");
const token = "123456789:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA";
const hex = (b: ArrayLike<number>) => Buffer.from(Array.from(b)).toString("hex");
const failure = (code: string) => (e: unknown) => e instanceof ChannelSettingsError && e.code === code;
const quoteOf = (value: unknown) => {
  assert.ok(!("status" in (value as object)));
  return value as SelfPayFeeQuote;
};

/** A chain that applies what was signed, and a Host that keeps envd's rules. */
function world() {
  const hostKey = Ed25519Keypair.generate(), encryption = createDeviceEncryptionKeys(), otherEncryption = createDeviceEncryptionKeys();
  const w = {
    time: 1_700_000_000_000, authority: "pin", online: true,
    bindings: [] as any[], links: new Map<string, any[]>(), saved: null as ChannelNote | null, revision: 0,
    opened: undefined as any, codes: new Map<string, any>(), calls: [] as string[], asked: [] as any[], quotes: new Map<object, () => void>(), outcomes: new Map<string, SelfPayTransactionOutcome>(),
  };
  const pending = new Map<string, string>();
  const hosts = [
    { membershipId: member, coordinatorBindingId: coordinator, address: hostKey.toSuiAddress(), name: "Studio", signingKey: hostKey.getPublicKey().toRawBytes(), encryptionKey: encryption.publicKey },
    { membershipId: member2, coordinatorBindingId: coordinator, address: id("0xa"), name: "Backup", signingKey: new Uint8Array(32).fill(1), encryptionKey: otherEncryption.publicKey },
  ];
  const fm = { packageId: id("0x70"), typesPackageId: id("0x70"), useTransaction: (tx?: Transaction) => tx ?? new Transaction() } as unknown as FractalMindClient;
  const commands = (tx: Transaction) => tx.getData().commands.map((c) => c.MoveCall!);
  const input = (tx: Transaction, arg: any): any => {
    const value = tx.getData().inputs[arg.Input];
    return value.Pure ? fromBase64(value.Pure.bytes) : (value.UnresolvedObject?.objectId ?? value.Object);
  };
  const ports: ChannelPorts = {
    organizationId: org, humanId: human, grantId: grant,
    api: new ChannelApi(fm, { packageId: pkg, directoryId: directory }),
    channels: async () => w.bindings.map((binding) => ({ binding: structuredClone(binding), links: structuredClone(w.links.get(binding.id) ?? []) })),
    hosts: async () => hosts,
    authority: async () => w.authority,
    readNote: async () => ({ note: structuredClone(w.saved), revision: String(w.revision), keyVersion: "1" }),
    saveNote: async (tx = new Transaction(), note, saved) => {
      assert.equal(saved.revision, String(w.revision));
      (tx as any).note = note;
      tx.moveCall({ target: `${id("0x70")}::product_record::save`, arguments: [] });
      return tx;
    },
    query: async (request) => w.outcomes.get(request),
    prepare: async (requestId, tx) => {
      const quote = { requestId, estimatedGas: 1_000_000n } as unknown as SelfPayFeeQuote;
      const calls = commands(tx);
      w.calls.push(calls.map((c) => c.function).join("+"));
      w.quotes.set(quote, () => {
        const call = calls[0], args = call.arguments.map((a) => input(tx, a));
        const bytes = (raw: Uint8Array) => Array.from(raw.slice(1)); // vector<u8> with a one-byte length
        if (call.function === "bind") w.bindings.push({
          id: bindingId, org_id: org, kind: new TextDecoder().decode(args[6].slice(1)), channel_hash: bytes(args[7]), membership_id: args[4], membership_version: "1",
          host_address: hosts.find((h) => h.membershipId === args[4])!.address, enabled: true, version: "1", credential_hash: bytes(args[8]), links: [],
        });
        if (call.function === "rebind") Object.assign(w.bindings[0], { membership_id: args[4], credential_hash: bytes(args[7]), version: "2" });
        if (call.function === "set_enabled") Object.assign(w.bindings[0], { enabled: args[5][0] === 1, version: "3" });
        if (call.function === "link") {
          const link = { id: id("0xb"), org_id: org, binding_id: bindingId, human_id: human, account_tag: bytes(args[7]), actions: ["read", "ask"], version: "1", revoked: false };
          w.links.set(bindingId, [link]);
          w.bindings[0].links = [link.id];
        }
        if (call.function === "unlink") w.links.set(bindingId, []);
        if ((tx as any).note) { w.saved = (tx as any).note; w.revision++; }
      });
      return quote;
    },
    submit: async (quote) => {
      w.quotes.get(quote)!();
      const outcome = { requestId: quote.requestId, digest: "d", status: "confirmed" } as unknown as SelfPayTransactionOutcome;
      w.outcomes.set(quote.requestId, outcome);
      return outcome;
    },
    ask: async (host, raw) => {
      const request = raw as any;
      w.asked.push(request);
      if (!w.online) throw new Error("offline");
      const binding = w.bindings.find((b) => b.membership_id === host.membershipId);
      const states = () => (binding ? [{ binding_id: binding.id, state: !binding.enabled ? "off" : w.opened ? "running" : "waiting_for_credentials" }] : []);
      if (request.op === "credentials") {
        const envelope = fromBase64(request.envelope);
        if (hex(new Uint8Array(await crypto.subtle.digest("SHA-256", envelope))) !== hex(binding.credential_hash)) return { code: "not_approved" };
        w.opened = JSON.parse(new TextDecoder().decode(await unwrapKeys(envelope, encryption.secret, channelCredentialContext({ organizationId: org, membershipId: member, kind: "telegram", channelHash: Uint8Array.from(binding.channel_hash) }))));
      }
      if (request.op === "link") {
        const known = w.codes.get(request.code_hash);
        if (!known) { w.codes.set(request.code_hash, { request }); return { code: "waiting" }; }
        return known.proof ? { code: "arrived", proof: known.proof } : { code: "waiting" };
      }
      return { code: "ok", channels: states() };
    },
    pending: { getItem: (k) => pending.get(k) ?? null, setItem: (k, v) => void pending.set(k, v), removeItem: (k) => void pending.delete(k) },
    now: () => w.time,
  };
  /** Someone writes the code to the bot. */
  const write = async (code: string, account: string) => {
    for (const entry of w.codes.values()) {
      const proof = { code_hash: entry.request.code_hash, account_tag: hex(channelAccountTag(Uint8Array.from(Buffer.from(w.opened.account_key, "hex")), "telegram", account)), expires_at_ms: entry.request.expires_at_ms };
      entry.proof = { ...proof, signature: hex(await hostKey.sign(channelLinkProofBytes(w.bindings[0], proof))) };
    }
    return code;
  };
  return { w, ports, pending, write, s: new ChannelSettings(ports) };
}
const bind = async (x: ReturnType<typeof world>, over: object = {}) => {
  const quote = quoteOf(await x.s.prepareCredentials("channel:1", { kind: "telegram", credentials: { bot_token: token }, membershipId: member, label: " Team bot ", ...over }));
  return x.s.submit(quote);
};

test("a token goes sealed to one Host, and only its hash to the chain", async () => {
  const x = world();
  assert.equal((await bind(x)).status, "confirmed");
  assert.deepEqual(x.w.calls, ["bind+save"]);
  const row = (await x.s.bound("telegram", "Team bot"))!;
  assert.equal(row.label, "Team bot");
  assert.equal(row.host?.name, "Studio");
  // Until the Host has them this device keeps the envelope, and not the token.
  assert.equal(x.pending.size, 1);
  assert.ok(![...x.pending.values()].some((v) => Buffer.from(v, "base64").includes(token)));
  assert.equal(x.w.opened, undefined);
  assert.equal(await x.s.deliver(bindingId), "running");
  assert.deepEqual((x.w.opened as any).credentials, { bot_token: token });
  assert.equal((x.w.opened as any).account_key, x.w.saved!.accountKey);
  assert.equal(x.pending.size, 0);
  assert.ok(!JSON.stringify(x.w.asked).includes(token) && !JSON.stringify(x.w.saved).includes(token));
  assert.equal((await x.s.states(await x.s.view())).get(bindingId), "running");
});

test("credentials that did not arrive can be sent again", async () => {
  const x = world();
  await bind(x);
  x.w.online = false;
  await assert.rejects(x.s.deliver(bindingId));
  assert.equal(x.s.canDeliver((await x.s.view()).rows[0]), true);
  assert.equal((await x.s.states(await x.s.view())).has(bindingId), false);
  x.w.online = true;
  assert.equal(await x.s.deliver(bindingId), "running");
  await assert.rejects(x.s.deliver(bindingId), failure("channel_missing"));
});

test("wrong credentials, names and repeated bots stop before anything is signed", async () => {
  const x = world();
  await assert.rejects(bind(x, { credentials: { bot_token: "hello" } }), failure("invalid_credentials"));
  await assert.rejects(bind(x, { label: "  " }), failure("invalid_input"));
  await assert.rejects(bind(x, { membershipId: id("0xff") }), failure("host_unavailable"));
  assert.equal(x.w.calls.length, 0);
  await bind(x);
  await assert.rejects(x.s.prepareCredentials("channel:2", { kind: "telegram", credentials: { bot_token: token }, membershipId: member, label: "Again" }), failure("already_bound"));
  // A finished attempt is looked up, not signed again.
  const same = await x.s.prepareCredentials("channel:1", { kind: "telegram", credentials: { bot_token: token }, membershipId: member, label: "Team bot" });
  assert.equal((same as SelfPayTransactionOutcome).status, "confirmed");
  assert.equal(x.w.calls.length, 1);
});

test("another Host keeps the account key, another bot is another channel", async () => {
  const x = world();
  await bind(x);
  const key = x.w.saved!.accountKey;
  const existing = { bindingId, version: "1" };
  await assert.rejects(x.s.prepareCredentials("channel:2", { kind: "telegram", credentials: { bot_token: token.replace("123", "999") }, membershipId: member2, label: "Team bot", existing }), failure("other_channel"));
  await assert.rejects(x.s.prepareCredentials("channel:2", { kind: "telegram", credentials: { bot_token: token }, membershipId: member2, label: "Team bot", existing: { bindingId, version: "7" } }), failure("state_changed"));
  await x.s.submit(quoteOf(await x.s.prepareCredentials("channel:2", { kind: "telegram", credentials: { bot_token: token }, membershipId: member2, label: "Team bot", existing })));
  // The name did not change, so there is no second record to write.
  assert.equal(x.w.calls.at(-1), "rebind");
  assert.equal(x.w.saved!.accountKey, key);
  assert.equal((await x.s.view()).rows[0].host?.name, "Backup");
});

test("accounts without their key are not overwritten with a new one", async () => {
  const x = world();
  await bind(x);
  x.w.bindings[0].links = [id("0xb")];
  x.w.saved = null;
  await assert.rejects(x.s.prepareCredentials("channel:2", { kind: "telegram", credentials: { bot_token: token.replace("123", "999") }, membershipId: member, label: "Second" }), failure("invalid_note"));
});

test("an account is linked by the code it sent, with the Host's signature", async () => {
  const x = world();
  await bind(x);
  await x.s.deliver(bindingId);
  const row = (await x.s.view()).rows[0];
  const attempt = await x.s.startLink(row);
  assert.match(attempt.code, /^FML1-[0-9a-f]{32}$/);
  // The Host learns the code's hash, never the code.
  assert.ok(!JSON.stringify(x.w.asked).includes(attempt.code.slice(5)));
  assert.equal(await x.s.arrived(attempt), null);
  await x.write(attempt.code, "42");
  const proof = (await x.s.arrived(attempt))!;
  const expected = hex(channelAccountTag(Uint8Array.from(Buffer.from(x.w.saved!.accountKey, "hex")), "telegram", "42"));
  assert.equal(proof.account_tag, expected);
  await assert.rejects(x.s.prepareLink("channel:3", attempt, proof, { label: "", actions: ["ask"] }), failure("invalid_input"));
  await assert.rejects(x.s.prepareLink("channel:3", attempt, proof, { label: "Mine", actions: ["approve" as never] }));
  await x.s.submit(quoteOf(await x.s.prepareLink("channel:3", attempt, proof, { label: "My Telegram", actions: ["read", "ask"] })));
  assert.equal(x.w.calls.at(-1), "link+save");
  const [account] = (await x.s.view()).rows[0].accounts;
  assert.equal(account.label, "My Telegram");
  assert.equal(account.mine, true);
  await x.s.submit(quoteOf(await x.s.prepareUnlink("channel:4", row, account.link)));
  assert.equal((await x.s.view()).rows[0].accounts.length, 0);
});

test("a proof that the Host did not sign for this code links nobody", async () => {
  const x = world();
  await bind(x);
  await x.s.deliver(bindingId);
  const attempt = await x.s.startLink((await x.s.view()).rows[0]);
  await x.write(attempt.code, "42");
  const entry = [...x.w.codes.values()][0];
  const good = { ...entry.proof };
  for (const bad of [{ account_tag: "0".repeat(64) }, { signature: "0".repeat(128) }, { code_hash: "0".repeat(64) }]) {
    entry.proof = { ...good, ...bad };
    await assert.rejects(x.s.arrived(attempt), failure("invalid_answer"));
  }
  entry.proof = good;
  x.w.time = attempt.expiresAtMs;
  await assert.rejects(x.s.arrived(attempt), failure("invalid_answer"));
});

test("a change of authority between quote and signature stops it", async () => {
  const x = world();
  const quote = quoteOf(await x.s.prepareCredentials("channel:1", { kind: "telegram", credentials: { bot_token: token }, membershipId: member, label: "Bot" }));
  x.w.authority = "another";
  await assert.rejects(x.s.submit(quote), failure("state_changed"));
  await assert.rejects(x.s.submit({} as SelfPayFeeQuote), failure("invalid_quote"));
  assert.equal(x.w.bindings.length, 0);
});

test("turning a channel off keeps its accounts", async () => {
  const x = world();
  await bind(x);
  const row = (await x.s.view()).rows[0];
  await x.s.submit(quoteOf(await x.s.prepareEnabled("channel:5", row, false)));
  assert.equal((await x.s.view()).rows[0].binding.enabled, false);
  await assert.rejects(x.s.prepareEnabled("channel:6", row, true), failure("state_changed"));
});

test("answers and the private record are checked", () => {
  for (const bad of [null, {}, { code: 1 }, { code: "ok", channels: {} }, { code: "ok", channels: [{ binding_id: "x", state: "running" }] }, { code: "arrived", proof: {} }, { code: "<b>" }])
    assert.throws(() => parseHostAnswer(bad), failure("invalid_answer"));
  assert.equal(parseHostAnswer({ code: "ok", channels: [{ binding_id: bindingId, state: "later" }] }).states.get(bindingId), "unknown");
  const bytes = (value: unknown) => new TextEncoder().encode(JSON.stringify(value));
  const note = newChannelNote(new Uint8Array(32).fill(9));
  assert.deepEqual(parseChannelNote(bytes(note)), note);
  for (const bad of [{}, { ...note, version: 2 }, { ...note, accountKey: "x" }, { ...note, channels: { x: "a" } }, { ...note, accounts: [] }])
    assert.throws(() => parseChannelNote(bytes(bad)), failure("invalid_note"));
  assert.equal(channelsConfigured({ collaborationPackageId: pkg }), false);
  assert.equal(channelsConfigured({ collaborationPackageId: pkg, channelDirectoryId: directory }), true);
  assert.equal(hex(channelHash(org, "telegram", "123456789")).length, 64);
});

test("the card says what runs, who is linked and what a chat cannot do", () => {
  const render = (row: Partial<ChannelRow>, state: Parameters<typeof ChannelCard>[0]["state"], lang: "zh" | "en" = "en", canDeliver = false) =>
    renderToStaticMarkup(createElement(LangProvider, { value: lang, children: createElement(ChannelCard, {
      row: { kind: "telegram", label: "Team bot", host: { name: "Studio" } as never, binding: { id: bindingId, enabled: true } as never, accounts: [], ...row }, state, canDeliver, allowed: true, act: () => {},
    }) }));
  assert.match(render({}, "running"), /Team bot.*Studio.*Running.*every message is refused/s);
  assert.match(render({}, "waiting_for_credentials", "en", true), /no credentials yet.*Send credentials/s);
  assert.match(render({ host: null }, "running"), /does not answer.*left the organization/s);
  assert.match(render({ binding: { enabled: false } as never }, "running"), /Off.*Turn on/s);
  assert.match(render({ accounts: [{ link: { id: "1", actions: ["ask", "converse"] } as never, label: "My Telegram", mine: true }] }, "running", "zh"), /My Telegram.*我.*提问 · 对话/s);
  const t = (_: string, en: string) => en;
  for (const state of ["ready", "credentials_rejected", "not_running", "one_per_kind"] as const) assert.ok(channelStateText(state, t).next);
  assert.match(channelErrorText(new Error("secret detail"), t), /^Reading or signing/);
  assert.ok(Object.values(CHANNEL_FORMS).flat().filter((f) => /token|secret/.test(f.name)).every((f) => f.secret));
});
