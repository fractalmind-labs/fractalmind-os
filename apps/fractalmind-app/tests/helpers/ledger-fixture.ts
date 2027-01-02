// The record table as the contract keeps it, and devices that write to it.
import { bcs } from "@mysten/sui/bcs";
import { Ed25519Keypair } from "@mysten/sui/keypairs/ed25519";
import { Transaction } from "@mysten/sui/transactions";
import { deriveDynamicFieldID, fromBase64, normalizeSuiAddress as id, toBase64 } from "@mysten/sui/utils";
import { TypeTagSerializer } from "@mysten/sui/bcs";
import { MemoryTransactionJournal, type TransactionJournal } from "@fractalmind-labs/fractalmind-sdk";
import { fixtureCoreTypes } from "./type-origins";
import { NativeDeviceSigner, scopedNativeInvoke } from "../../src/native-device";
import { RecordLedger } from "../../src/record-ledger";
import type { ChainReadSession } from "../../src/chain";

export const ORG = id("1"),
  HUMAN = id("7");
const TABLE = id("3"),
  PKG = id("2"),
  GRANT = id("8");
const Index = bcs.struct("RecordIndex", { key_version: bcs.u64(), records: bcs.struct("Table", { id: bcs.Address, size: bcs.u64() }) });
const Key = bcs.struct("RecordKey", { kind: bcs.u8(), logical_id: bcs.string() });
const Pointer = bcs.struct("RecordPointer", { record_id: bcs.Address, revision: bcs.u64(), key_version: bcs.u64() });

/** The record table as the contract keeps it: a revision only on its head. */
export function fakeChain() {
  const rows: any[] = [];
  const state = { keyVersion: "1", fail: false };
  const of = (logicalId: string) => rows.filter((r) => r.logical_id === logicalId);
  const head = (logicalId: string) => of(logicalId).at(-1);
  const save = (input: any) => {
    const last = head(input.logicalId);
    if (String(input.expectedRevision) !== (last?.revision ?? "0") || String(input.keyVersion) !== state.keyVersion) throw new Error("E_VERSION");
    rows.push({
      id: id((1000 + rows.length).toString(16)),
      organization_id: ORG,
      kind: 4,
      logical_id: input.logicalId,
      revision: String(BigInt(last?.revision ?? "0") + 1n),
      key_version: String(input.keyVersion),
      previous: last?.id ?? null,
      writer_human: HUMAN,
      writer_device: id("9"),
      created_at_ms: String(1_000 * (rows.length + 1)),
      encrypted_body: [...input.encryptedBody],
    });
  };
  const types = fixtureCoreTypes(PKG);
  const chain = {
    profile: { network: "localnet", humanId: HUMAN },
    sdk: {
      client: {
        ...types,
        client: {
          core: {
            getDynamicField: async ({ parentId, name }: any) => {
              if (state.fail) throw new Error("offline");
              if (parentId === ORG)
                return { dynamicField: { value: { type: await types.coreType("product_record", "RecordIndex"), bcs: Index.serialize({ key_version: state.keyVersion, records: { id: TABLE, size: rows.length } }).toBytes() } } };
              const last = head(Key.parse(name.bcs).logical_id);
              if (!last) throw { reason: "notFound", objectId: deriveDynamicFieldID(parentId, TypeTagSerializer.parseFromStr(name.type), name.bcs) };
              return { dynamicField: { value: { type: await types.coreType("product_record", "RecordPointer"), bcs: Pointer.serialize({ record_id: last.id, revision: last.revision, key_version: last.key_version }).toBytes() } } };
            },
          },
        },
      },
      productRecord: {
        listCurrent: async () => ({
          records: [...new Set(rows.map((r) => r.logical_id))].map((l) => ({ kind: 4, logicalId: l, record_id: head(l).id, revision: head(l).revision, key_version: head(l).key_version })),
          cursor: null,
          hasNextPage: false,
        }),
        getCurrent: async (_o: string, _k: string, l: string) => ({ record_id: head(l).id, revision: head(l).revision, key_version: head(l).key_version }),
        getRecord: async (r: string) => rows.find((x) => x.id === r),
        listHistory: async (_o: string, _k: string, l: string, _c: null, limit: number) => ({ records: of(l).reverse().slice(0, limit), cursor: null, hasNextPage: of(l).length > limit }),
        save: (input: any) => Object.assign(new Transaction(), { input }),
      },
    },
  } as unknown as ChainReadSession;
  return { chain, rows, save, state };
}
/** One device. Its journal is its own cache. */
export async function device(c: ReturnType<typeof fakeChain>, journal: TransactionJournal = new MemoryTransactionJournal()) {
  const key = Ed25519Keypair.generate();
  const seen = { signatures: 0, pin: "a" };
  const native = scopedNativeInvoke(async (command, input: any) => {
    if (command === "fm_device_public")
      return { format: 1, profile: input.profile, address: key.toSuiAddress(), signingPublicKey: key.getPublicKey().toBase64(), encryptionPublicKey: toBase64(new Uint8Array(32)) };
    const r = input.record && JSON.parse(input.record);
    if (command === "fm_device_encrypt_record") return toBase64(new Uint8Array([...new TextEncoder().encode("FME1"), ...new Uint8Array(28), ...fromBase64(r.plaintext)]));
    if (command === "fm_device_decrypt_record") return toBase64(fromBase64(r.encryptedBody).slice(32));
    seen.signatures++;
    return key.signTransaction(fromBase64(input.bytes));
  }, () => {});
  const signer = await NativeDeviceSigner.load(native, "test-ledger");
  const ledger = new RecordLedger(c.chain, signer, GRANT, ORG, native, journal);
  const authority = async () => ({ humanId: HUMAN, actions: ["read", "approve"], encryptedKeys: "k", authorityPin: seen.pin });
  (ledger as any).verifier.verifyOrganization = authority;
  (ledger as any).records.verifier.verifyOrganization = authority;
  const settled = new Map<string, any>();
  const manager = (ledger as any).manager;
  manager.query = async (r: string) => settled.get(r) ?? null;
  manager.prepare = async ({ requestId, transaction }: any) => Object.freeze({ requestId, transaction, estimatedGas: 1n });
  manager.submit = async (q: any) => {
    await manager.options.signer.signTransaction(new Uint8Array([1, 2]));
    let out;
    try {
      c.save(q.transaction.input);
      out = { status: "confirmed", requestId: q.requestId, digest: "d" };
    } catch {
      out = { status: "failed", requestId: q.requestId, digest: "d" };
    }
    settled.set(q.requestId, out);
    return out;
  };
  return { ledger, seen };
}
