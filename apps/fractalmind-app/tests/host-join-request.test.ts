import assert from "node:assert/strict";
import test from "node:test";
import { Ed25519Keypair } from "@mysten/sui/keypairs/ed25519";
import { encodeHostApproval, hostKeyFingerprint, parseHostJoinRequest } from "../src/host-join-request";
import { encodeHostJoinAccess } from "../src/host-join-access";

// The same text, fingerprint and approval as in envd's host_request_test.go.
const REQUEST =
  "FHQ1:eyJ2IjoxLCJuYW1lIjoib2ZmaWNlLW1hYyIsInNpZ25pbmdfcHVibGljX2tleSI6IjE5N2Y2YjIzZTE2Yzg1MzJjNmFiYzgzOGZhY2Q1ZWE3ODliZTBjNzZiMjkyMDMzNDAzOWJmYThiM2QzNjhkNjEiLCJyZXF1ZXN0ZWRfYXRfbXMiOjE3OTg4OTEyMDAwMDB9.jfvKARqoU9BQK-7odjx5s7z2C6ryN2tOH4-nNiEaDRMEuZtnBN6tH78VYIvo7tLfkaeS7CQ5iL_-VvdTcUAMCw";
const KEY = "197f6b23e16c8532c6abc838facd5ea789be0c76b2920334039bfa8b3d368d61";

test("a request made by envd is read here with the fingerprint envd shows", async () => {
  const r = (await parseHostJoinRequest(`  ${REQUEST}\n`))!;
  assert.deepEqual([r.name, r.publicKey, r.fingerprint, r.requestedAtMs], ["office-mac", KEY, "15B1-5EAE-K50N-SGY8", 1798891200000]);
  assert.equal(r.address, Ed25519Keypair.fromSecretKey(new Uint8Array(32).fill(42)).toSuiAddress());
  assert.notEqual(await hostKeyFingerprint("00".repeat(32)), r.fingerprint);
  assert.equal(await encodeHostApproval("testnet", `0x${"cd".repeat(32)}`), `FHR1:testnet:0x${"cd".repeat(32)}:1035d899`);
});

test("anything the named key did not sign is refused", async () => {
  const [body, proof] = REQUEST.slice(5).split(".");
  const fields = JSON.parse(Buffer.from(body, "base64url").toString());
  const edit = (over: object) => `FHQ1:${Buffer.from(JSON.stringify({ ...fields, ...over })).toString("base64url")}.${proof}`;
  for (const bad of ["", "hello", REQUEST.replace("FHQ1", "FHI1"), `FHQ1:${body}`, `${REQUEST}x`, REQUEST.slice(0, -4), edit({ name: "finance-server" }), edit({ signing_public_key: "ab".repeat(32) }), edit({ approve: true }), edit({ v: 2 }), `FHQ1:${"A".repeat(5000)}.${proof}`])
    assert.equal(await parseHostJoinRequest(bad), null, bad.slice(0, 40));
  // A signed name that would break the page or the contract is refused too.
  const key = Ed25519Keypair.generate();
  const signed = async (over: object) => {
    const raw = new TextEncoder().encode(JSON.stringify({ v: 1, name: "ok", signing_public_key: Buffer.from(key.getPublicKey().toRawBytes()).toString("hex"), requested_at_ms: 1, ...over }));
    const sig = await key.sign(new Uint8Array([...new TextEncoder().encode("fractalmind.host-join-request.v1\n"), ...raw]));
    return parseHostJoinRequest(`FHQ1:${Buffer.from(raw).toString("base64url")}.${Buffer.from(sig).toString("base64url")}`);
  };
  assert.equal((await signed({}))?.name, "ok");
  for (const over of [{ name: "" }, { name: "a\nb" }, { name: "主".repeat(43) }, { requested_at_ms: 0 }, { requested_at_ms: "1" }]) assert.equal(await signed(over), null, JSON.stringify(over));
});

test("an approval travels in the ordinary connection string and holds no secret", async () => {
  const id = (b: string) => `0x${b.repeat(32)}`;
  const text = encodeHostJoinAccess({ network: "testnet", rpcUrl: "https://fullnode.testnet.sui.io", packageId: id("01"), registryId: id("04") }, id("05"), "69WiPg3DAQiwdxfncX6wYQ2siKwAe6L9BZthQea3JNMD", await encodeHostApproval("testnet", id("cd")));
  const payload = JSON.parse(Buffer.from(text.slice(5), "base64url").toString());
  assert.equal(payload.invite, `FHR1:testnet:${id("cd")}:1035d899`);
});
