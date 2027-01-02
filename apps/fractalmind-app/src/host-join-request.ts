/**
 * Joining without an invitation code (#51): a Host shows a signed request
 * (`fractalmind-envd join --request`), a person compares its fingerprint and
 * approves it here. The approval is an ordinary one-use invitation whose proof
 * key is the Host's own, so membership, observation and revocation are the
 * ones of the invitation path, only that Host can redeem it, and nothing in it
 * is secret. The Go side is internal/nodecommand/host_request.go.
 */
import { Ed25519PublicKey } from "@mysten/sui/keypairs/ed25519";
import type { NetworkName } from "@fractalmind-labs/fractalmind-sdk";

export type HostJoinRequest = {
  /** Typed by the Host's operator and not proven by anything. */
  name: string;
  /** 64 lowercase hex digits. The request is signed with it. */
  publicKey: string;
  address: string;
  /** What to compare with the Host's own screen. */
  fingerprint: string;
  requestedAtMs: number;
};
const DOMAIN = "fractalmind.host-join-request.v1\n";
const CROCKFORD = "0123456789ABCDEFGHJKMNPQRSTVWXYZ";
const utf8 = new TextEncoder();

function base64url(value: string): Uint8Array<ArrayBuffer> {
  if (!/^[A-Za-z0-9_-]+$/.test(value) || value.length % 4 === 1) throw new Error();
  return Uint8Array.from(atob(value.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
}
const sha256 = async (bytes: Uint8Array<ArrayBuffer>) => new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
export const hexBytes = (value: string) => Uint8Array.from(value.match(/../g)!, (x) => parseInt(x, 16));

export async function hostKeyFingerprint(publicKey: string): Promise<string> {
  const digest = await sha256(new Uint8Array([...utf8.encode("fractalmind.host-key-fingerprint.v1\n"), ...hexBytes(publicKey)]));
  let bits = 0n;
  for (const b of digest.slice(0, 10)) bits = (bits << 8n) | BigInt(b);
  const out = Array.from({ length: 16 }, (_, i) => CROCKFORD[Number((bits >> BigInt(75 - 5 * i)) & 31n)]).join("");
  return out.match(/.{4}/g)!.join("-");
}

/** null: not a request, or not signed by the key it names. */
export async function parseHostJoinRequest(text: string): Promise<HostJoinRequest | null> {
  try {
    const found = /^FHQ1:([^.]{1,2048})\.([^.]{1,100})$/.exec(text.trim());
    if (!found) return null;
    const body = base64url(found[1]),
      signature = base64url(found[2]);
    const r = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(body)) as Record<string, unknown>;
    if (
      !r ||
      Object.keys(r).sort().join() !== "name,requested_at_ms,signing_public_key,v" ||
      r.v !== 1 ||
      typeof r.name !== "string" ||
      !r.name ||
      utf8.encode(r.name).length > 128 ||
      /[\x00-\x1f\x7f]/.test(r.name) ||
      typeof r.signing_public_key !== "string" ||
      !/^[0-9a-f]{64}$/.test(r.signing_public_key) ||
      !Number.isSafeInteger(r.requested_at_ms) ||
      (r.requested_at_ms as number) <= 0
    )
      return null;
    const key = new Ed25519PublicKey(hexBytes(r.signing_public_key));
    if (!(await key.verify(new Uint8Array([...utf8.encode(DOMAIN), ...body]), signature))) return null;
    return { name: r.name, publicKey: r.signing_public_key, address: key.toSuiAddress(), fingerprint: await hostKeyFingerprint(r.signing_public_key), requestedAtMs: r.requested_at_ms as number };
  } catch {
    return null;
  }
}

/** Names the approved invitation. Useless to anyone but that Host. */
export async function encodeHostApproval(network: NetworkName, inviteId: string): Promise<string> {
  const prefix = `FHR1:${network}:${inviteId}`;
  const sum = await sha256(utf8.encode(prefix));
  return `${prefix}:${Array.from(sum.slice(0, 4), (b) => b.toString(16).padStart(2, "0")).join("")}`;
}
