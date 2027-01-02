import { fromBase64, toBase64 } from "@mysten/sui/utils";
import {
  PRODUCT_RECORD_KINDS,
  SelfPayTransactionManager,
  type ProductRecordKind,
  type SelfPayFeeQuote,
  type SelfPayTransactionOutcome,
  type TransactionJournal,
} from "@fractalmind-labs/fractalmind-sdk";
import type { ChainReadSession } from "./chain";
import { DeviceIdentityVerifier } from "./device-identity";
import { call, scopedNativeInvoke, type NativeDeviceSigner, type NativeInvoke } from "./native-device";
import { PrivateRecords } from "./private-records";
import { readRecordPointer } from "./record-pointer";

/** One encrypted product record whose revisions are a person's decisions, in
 * order (#156, #172). The chain keeps every revision and accepts a new one
 * only on top of the revision it was based on, so an older card or a second
 * device cannot overwrite a newer decision. Saving a body grants nothing. */
export type LedgerEntry = {
  recordId: string;
  revision: string;
  writerHuman: string;
  writerDevice: string;
  createdAtMs: number;
  value: unknown;
};
export type LedgerHistory = { revision: string; entries: LedgerEntry[]; truncated: boolean };
export class RecordLedgerError extends Error {
  constructor(readonly code: "invalid_input" | "invalid_quote" | "invalid_ciphertext" | "no_key" | "state_changed" | "too_large") {
    super(code);
  }
}
const MAX_PLAINTEXT = 48 * 1024;

export class RecordLedger {
  private readonly verifier: DeviceIdentityVerifier;
  private readonly records: PrivateRecords;
  private readonly manager: SelfPayTransactionManager;
  private readonly invoke: NativeInvoke;
  private readonly guards = new WeakMap<SelfPayFeeQuote, () => Promise<void>>();
  private signingGuard?: () => Promise<void>;
  private flight?: { quote: SelfPayFeeQuote; result: Promise<SelfPayTransactionOutcome> };
  constructor(
    readonly chain: ChainReadSession,
    readonly signer: NativeDeviceSigner,
    readonly grantId: string,
    readonly organizationId: string,
    invoke: NativeInvoke,
    journal: TransactionJournal,
    private readonly assertActive: () => void = () => {},
  ) {
    this.invoke = scopedNativeInvoke(invoke, assertActive);
    this.verifier = new DeviceIdentityVerifier(chain, signer, grantId);
    this.records = new PrivateRecords(chain, signer, grantId, organizationId, this.invoke);
    this.manager = new SelfPayTransactionManager({
      client: chain.sdk.client.client,
      network: chain.profile.network,
      journal,
      assertBeforeBroadcast: assertActive,
      signer: {
        getPublicKey: () => signer.getPublicKey(),
        signTransaction: async (bytes) => {
          const guard = this.signingGuard;
          if (!guard) throw new RecordLedgerError("invalid_quote");
          await guard();
          const signed = await signer.signTransaction(bytes);
          await guard();
          return signed;
        },
      },
    });
  }

  /** Newest first. An absent record is an empty history, never an error; a
   * failed read is an error, never an empty history. */
  async history(kind: ProductRecordKind, logicalId: string, limit = 50): Promise<LedgerHistory> {
    const head = (await readRecordPointer(this.chain, this.organizationId, kind, logicalId)).pointer;
    if (!head) return { revision: "0", entries: [], truncated: false };
    const page = await this.chain.sdk.productRecord.listHistory(this.organizationId, kind, logicalId, null, limit);
    const entries: LedgerEntry[] = [];
    for (const record of page.records) {
      const plaintext = await this.records.read(
        { kind: record.kind, logicalId, record_id: record.id, revision: record.revision, key_version: record.key_version },
        true,
      );
      let value: unknown;
      try {
        value = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(plaintext));
      } catch {
        value = null;
      } finally {
        plaintext.fill(0);
      }
      entries.push({
        recordId: record.id,
        revision: record.revision,
        writerHuman: record.writer_human,
        writerDevice: record.writer_device,
        createdAtMs: Number(record.created_at_ms),
        value,
      });
    }
    this.assertActive();
    return { revision: entries[0]?.revision ?? head.revision, entries, truncated: page.hasNextPage };
  }

  /** The current revision of every record of this kind whose ID starts with
   * the prefix. One unreadable record does not hide the others. */
  async heads(kind: ProductRecordKind, prefix: string): Promise<{ rows: { logicalId: string; entry: LedgerEntry }[]; unreadable: number }> {
    const mine = (await this.records.list()).filter((r) => r.kind === PRODUCT_RECORD_KINDS[kind] && r.logicalId.startsWith(prefix));
    const rows: { logicalId: string; entry: LedgerEntry }[] = [];
    let unreadable = 0;
    for (const r of mine) {
      const entry = (await this.history(kind, r.logicalId, 1).catch(() => null))?.entries[0];
      if (entry) rows.push({ logicalId: r.logicalId, entry });
      else unreadable += 1;
    }
    return { rows, unreadable };
  }

  /** `guard` re-checks whatever the decision was based on. It runs before the
   * quote and on both sides of the signature, together with the head check. */
  async prepare(input: {
    requestId: string;
    kind: ProductRecordKind;
    logicalId: string;
    expectedRevision: string;
    value: unknown;
    guard: () => Promise<void>;
  }): Promise<SelfPayFeeQuote | SelfPayTransactionOutcome> {
    if (!input.requestId || !/^(0|[1-9][0-9]{0,19})$/.test(input.expectedRevision)) throw new RecordLedgerError("invalid_input");
    const prior = await this.manager.query(input.requestId);
    if (prior) return prior;
    const plaintext = new TextEncoder().encode(JSON.stringify(input.value));
    if (plaintext.length > MAX_PLAINTEXT) throw new RecordLedgerError("too_large");
    const authority = await this.verifier.verifyOrganization(this.organizationId, "approve");
    if (!authority.encryptedKeys || !authority.actions.includes("read")) throw new RecordLedgerError("no_key");
    const head = await readRecordPointer(this.chain, this.organizationId, input.kind, input.logicalId);
    if ((head.pointer?.revision ?? "0") !== input.expectedRevision) throw new RecordLedgerError("state_changed");
    const guard = async () => {
      this.assertActive();
      const [now, held] = await Promise.all([
        readRecordPointer(this.chain, this.organizationId, input.kind, input.logicalId),
        this.verifier.verifyOrganization(this.organizationId, "approve"),
      ]);
      if (
        (now.pointer?.revision ?? "0") !== input.expectedRevision ||
        now.keyVersion !== head.keyVersion ||
        held.authorityPin !== authority.authorityPin
      )
        throw new RecordLedgerError("state_changed");
      await input.guard();
      this.assertActive();
    };
    let encrypted: unknown;
    try {
      encrypted = await call(this.invoke, "fm_device_encrypt_record", {
        profile: this.signer.device.profile,
        record: JSON.stringify({
          network: this.chain.profile.network,
          encryptedKeys: authority.encryptedKeys,
          organizationId: this.organizationId,
          kind: PRODUCT_RECORD_KINDS[input.kind],
          logicalId: input.logicalId,
          revision: String(BigInt(input.expectedRevision) + 1n),
          keyVersion: head.keyVersion,
          plaintext: toBase64(plaintext),
        }),
      });
    } finally {
      plaintext.fill(0);
    }
    let body: Uint8Array;
    try {
      if (typeof encrypted !== "string" || encrypted.length > 87384) throw new Error();
      body = fromBase64(encrypted);
      if (toBase64(body) !== encrypted || body.length < 32 || body.length > 65536 || new TextDecoder().decode(body.slice(0, 4)) !== "FME1") throw new Error();
    } catch {
      throw new RecordLedgerError("invalid_ciphertext");
    }
    await guard();
    const quote = await this.manager.prepare({
      requestId: input.requestId,
      transaction: this.chain.sdk.productRecord.save({
        organizationId: this.organizationId,
        humanId: authority.humanId,
        grantId: this.grantId,
        kind: input.kind,
        logicalId: input.logicalId,
        expectedRevision: input.expectedRevision,
        keyVersion: head.keyVersion,
        encryptedBody: body,
      }),
      gasBudget: 200_000_000n,
    });
    this.guards.set(quote, guard);
    return quote;
  }

  /** Signs once. A second call for the same quote joins the first. */
  submit(quote: SelfPayFeeQuote): Promise<SelfPayTransactionOutcome> {
    const guard = this.guards.get(quote);
    if (!guard) return Promise.reject(new RecordLedgerError("invalid_quote"));
    if (this.flight) return this.flight.quote === quote ? this.flight.result : Promise.reject(new RecordLedgerError("invalid_quote"));
    const result = (async () => {
      await guard();
      this.signingGuard = guard;
      try {
        return await this.manager.submit(quote);
      } finally {
        this.signingGuard = undefined;
      }
    })().finally(() => {
      this.flight = undefined;
    });
    this.flight = { quote, result };
    return result;
  }
}
