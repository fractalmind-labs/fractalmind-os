import assert from "node:assert/strict";
import { createServer, type Server } from "node:http";
import { after, test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { parseSponsorStatus, readSponsor, savedSponsor, saveSponsor, sponsorAdvice, sponsorUrl, type SponsorReading } from "../src/sponsor-status";
import { SponsorReadingView } from "../src/v2/fees";

const good = {
  schema: "fractalmind.sponsor-status.v1",
  state: "ready",
  address: `0x${"a".repeat(64)}`,
  daily_limit: "100000000",
  daily_used: "20000000",
  daily_left: "80000000",
  max_gas_per_tx: "10000000",
  balance: "500000000",
  resets_at_ms: 1798934400000,
  observed_at_ms: 1798884000000,
};
const servers: Server[] = [];
after(() => servers.forEach((s) => s.close()));
async function serve(status: number, body: string, headers: Record<string, string> = {}) {
  const seen: { url?: string; headers?: Record<string, unknown> } = {};
  const server = createServer((req, res) => {
    Object.assign(seen, { url: req.url, headers: req.headers });
    res.writeHead(status, headers).end(body);
  });
  servers.push(server);
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
  return { url: `http://127.0.0.1:${(server.address() as { port: number }).port}`, seen };
}
const html = (reading: SponsorReading) => renderToStaticMarkup(createElement(SponsorReadingView, { reading }));

test("only https, or http on this computer", () => {
  assert.equal(sponsorUrl(" https://gas.example/base/ "), "https://gas.example/base");
  assert.equal(sponsorUrl("http://127.0.0.1:8081"), "http://127.0.0.1:8081");
  for (const bad of ["", "gas.example", "http://gas.example", "https://u:p@gas.example", "https://gas.example/?k=1", "https://gas.example/#a", "javascript:alert(1)", "file:///etc/passwd"]) assert.equal(sponsorUrl(bad), null, bad);
});

test("each reason has its own words, and all but ready lead to paying from this device", async () => {
  const states = {
    ready: {},
    quota_exhausted: { state: "quota_exhausted", daily_left: "5000000" },
    no_funds: { state: "no_funds", balance: "0" },
    chain_unavailable: { state: "chain_unavailable", balance: undefined },
  };
  const titles = new Set<string>();
  for (const [state, change] of Object.entries(states)) {
    const { url, seen } = await serve(200, JSON.stringify({ ...good, ...change }));
    const reading = await readSponsor(url);
    assert.equal(reading.state, state);
    assert.equal(seen.url, "/status");
    assert.equal(seen.headers?.cookie, undefined);
    const text = html(reading);
    titles.add(sponsorAdvice(reading.state).title[0]);
    assert.ok(text.includes(sponsorAdvice(reading.state).title[0]));
    assert.equal(text.includes("请改用本设备的运行费支付"), state !== "ready");
  }
  for (const state of ["offline", "invalid"] as const) {
    titles.add(sponsorAdvice(state).title[0]);
    assert.ok(html({ state, status: null }).includes("请改用本设备的运行费支付"));
  }
  assert.equal(titles.size, 6);
});

test("no answer is offline, a wrong answer is not", async () => {
  const gone = await serve(200, "");
  const port = gone.url;
  await new Promise((done) => servers.pop()!.close(done));
  assert.equal((await readSponsor(port)).state, "offline");
  assert.equal((await readSponsor((await serve(502, "bad gateway")).url)).state, "offline");
  const never: typeof fetch = (_, init) => new Promise((_, reject) => init!.signal!.addEventListener("abort", () => reject(init!.signal!.reason)));
  assert.equal((await readSponsor("https://gas.example", { fetch: never, timeoutMs: 20 })).state, "offline");
  // The old service has no /status.
  assert.equal((await readSponsor((await serve(404, "404 page not found")).url)).state, "invalid");
  assert.equal((await readSponsor((await serve(200, "<html>")).url)).state, "invalid");
  // A redirect could send the request to an address the person did not enter.
  const other = await serve(200, JSON.stringify(good));
  assert.notEqual((await readSponsor((await serve(302, "", { location: `${other.url}/status` })).url)).state, "ready");
  assert.equal(other.seen.url, undefined);
});

test("a contradictory or malformed status is refused", () => {
  assert.equal(parseSponsorStatus(good).dailyLeft, 80000000n);
  for (const change of [{ schema: "v0" }, { state: "fine" }, { address: "0x1" }, { daily_limit: 5 }, { daily_used: "-1" }, { daily_left: "99999999999999999999" }, { resets_at_ms: "soon" }, { daily_left: "1" }, { balance: "1" }, { balance: undefined }])
    assert.throws(() => parseSponsorStatus({ ...good, ...change }), JSON.stringify(change));
});

test("one address per network, and damaged storage is no address", () => {
  const map = new Map<string, string>();
  const store = { getItem: (k: string) => map.get(k) ?? null, setItem: (k: string, v: string) => void map.set(k, v), removeItem: (k: string) => void map.delete(k) };
  saveSponsor("testnet", "https://a.example", store);
  saveSponsor("devnet", "https://b.example", store);
  assert.equal(savedSponsor("testnet", store), "https://a.example");
  saveSponsor("testnet", "", store);
  assert.deepEqual([savedSponsor("testnet", store), savedSponsor("devnet", store)], ["", "https://b.example"]);
  saveSponsor("devnet", "", store);
  assert.equal(map.size, 0);
  map.set("fractalmind.app.sponsor.v1", "{oops");
  assert.equal(savedSponsor("testnet", store), "");
  saveSponsor("testnet", "https://a.example", store);
  assert.equal(savedSponsor("testnet", store), "https://a.example");
});
