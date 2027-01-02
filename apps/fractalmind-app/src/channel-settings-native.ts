// The real ports of channel-settings.ts: the chain, this device's keys and the
// Coordinator of each Host.
import { ChannelApi, IndexedDbTransactionJournal, PRODUCT_RECORD_KINDS, SelfPayTransactionManager, type TransactionJournal } from "@fractalmind-labs/fractalmind-sdk";
import { fromBase64, toBase64 } from "@mysten/sui/utils";
import { ChainReadSession, missingIndex } from "./chain";
import { CHANNEL_NOTE_ID, ChannelSettingsError, parseChannelNote, type ChannelHost, type ChannelPorts } from "./channel-settings";
import { CoordinatorReadClient } from "./coordinator-read";
import { deviceGrant } from "./device-grant";
import { DeviceIdentityVerifier } from "./device-identity";
import { hostDirectory } from "./host-admission";
import { call, NativeDeviceSigner, type NativeInvoke } from "./native-device";
import { PrivateRecords } from "./private-records";
import { readRecordPointer } from "./record-pointer";

// Settings of the App, not business content: kept under the kind that no OKR,
// message or approval view reads.
const KIND = "backup";

/** Channels need the package that has them. */
export const channelsConfigured = (profile: { collaborationPackageId?: string; channelDirectoryId?: string } | null | undefined) =>
  Boolean(profile?.collaborationPackageId && profile.channelDirectoryId);

export async function channelPorts(
  chain: ChainReadSession,
  signer: NativeDeviceSigner,
  organizationId: string,
  invoke: NativeInvoke,
  journal: TransactionJournal = new IndexedDbTransactionJournal(),
): Promise<ChannelPorts> {
  const { collaborationPackageId, originalCollaborationPackageId, channelDirectoryId } = chain.profile;
  if (!collaborationPackageId || !channelDirectoryId) throw new ChannelSettingsError("channel_missing");
  // Managing Hosts binds and links; approving writes the encrypted record.
  const grantId = await deviceGrant(chain, signer.device.address, organizationId, [1, 3, 4]);
  const api = new ChannelApi(chain.sdk.client, { packageId: collaborationPackageId, originalPackageId: originalCollaborationPackageId, directoryId: channelDirectoryId });
  const verifier = new DeviceIdentityVerifier(chain, signer, grantId);
  const records = new PrivateRecords(chain, signer, grantId, organizationId, invoke);
  const coordinator = new CoordinatorReadClient(chain, signer, grantId, organizationId);
  const manager = new SelfPayTransactionManager({ client: chain.sdk.client.client, network: chain.profile.network, signer, journal });
  return {
    organizationId,
    humanId: chain.profile.humanId,
    grantId,
    api,
    channels: async () => {
      await chain.checkNetwork();
      return api.list(organizationId);
    },
    hosts: async () => {
      const directory = await hostDirectory(chain, organizationId);
      return directory.memberships
        .filter((m) => !m.revoked && BigInt(m.expires_at_ms) > directory.clockMs)
        .flatMap((m): ChannelHost[] => {
          const binding = directory.bindings.find((b) => b.id === m.coordinator_binding && !b.revoked);
          return binding
            ? [{ membershipId: m.id, coordinatorBindingId: binding.id, address: m.host_address, name: m.name, signingKey: Uint8Array.from(m.host_public_key), encryptionKey: Uint8Array.from(m.encryption_public_key) }]
            : [];
        });
    },
    // Writing a record changes the organization object, not who may do it.
    authority: async () => {
      await verifier.verifyOrganization(organizationId, "approve");
      const { authorityContextPin } = await verifier.verifyOrganization(organizationId, "manage_hosts");
      if (!authorityContextPin) throw new ChannelSettingsError("state_changed");
      return authorityContextPin;
    },
    readNote: async () => {
      let found;
      try {
        found = await readRecordPointer(chain, organizationId, KIND, CHANNEL_NOTE_ID);
      } catch (error) {
        if (missingIndex(error, organizationId, await chain.sdk.client.coreType("product_record", "IndexBinding"))) return { note: null, revision: "0", keyVersion: "1" };
        throw error;
      }
      if (!found.pointer) return { note: null, revision: "0", keyVersion: found.keyVersion };
      const plaintext = await records.read(found.pointer);
      try {
        return { note: parseChannelNote(plaintext), revision: found.pointer.revision, keyVersion: found.keyVersion };
      } finally {
        plaintext.fill(0);
      }
    },
    saveNote: async (tx, note, saved) => {
      const authority = await verifier.verifyOrganization(organizationId, "approve");
      const plaintext = new TextEncoder().encode(JSON.stringify(note));
      if (plaintext.length > 60_000) throw new ChannelSettingsError("invalid_input");
      let result: unknown;
      try {
        result = await call(invoke, "fm_device_encrypt_record", {
          profile: signer.device.profile,
          record: JSON.stringify({
            network: chain.profile.network, encryptedKeys: authority.encryptedKeys, organizationId, kind: PRODUCT_RECORD_KINDS[KIND], logicalId: CHANNEL_NOTE_ID,
            revision: (BigInt(saved.revision) + 1n).toString(), keyVersion: saved.keyVersion, plaintext: toBase64(plaintext),
          }),
        });
      } finally {
        plaintext.fill(0);
      }
      if (typeof result !== "string") throw new ChannelSettingsError("invalid_note");
      const encryptedBody = fromBase64(result);
      if (encryptedBody.length < 32 || encryptedBody.length > 65_536 || new TextDecoder().decode(encryptedBody.slice(0, 4)) !== "FME1") throw new ChannelSettingsError("invalid_note");
      return chain.sdk.productRecord.save({ organizationId, humanId: chain.profile.humanId, grantId, kind: KIND, logicalId: CHANNEL_NOTE_ID, expectedRevision: saved.revision, keyVersion: saved.keyVersion, encryptedBody, tx });
    },
    query: async (requestId) => (await manager.query(requestId)) ?? undefined,
    prepare: (requestId, transaction) => manager.prepare({ requestId, transaction, gasBudget: 200_000_000n }),
    submit: (quote) => manager.submit(quote),
    ask: (host, request) => coordinator.askChannel(host.coordinatorBindingId, host.address, request),
    pending: localStorage,
    now: () => Date.now(),
  };
}
