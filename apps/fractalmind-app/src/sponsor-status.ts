// What a sponsor service says about itself (#36): whether it can pay for one
// more transaction now, and why not. Reading it gives no authority and sends
// nothing about this device.

export type SponsorState = "ready" | "quota_exhausted" | "no_funds" | "chain_unavailable";
export type SponsorStatus = {
  state: SponsorState;
  address: string;
  dailyLimit: bigint;
  dailyUsed: bigint;
  dailyLeft: bigint;
  maxGasPerTx: bigint;
  balance: bigint | null;
  resetsAtMs: number;
  observedAtMs: number;
};
/** offline: no answer. invalid: something answers and it is not a sponsor
 * service that this App understands. */
export type SponsorReading = { state: SponsorState; status: SponsorStatus } | { state: "offline" | "invalid"; status: null };

const SCHEMA = "fractalmind.sponsor-status.v1";
const STATES = ["ready", "quota_exhausted", "no_funds", "chain_unavailable"];
const KEY = "fractalmind.app.sponsor.v1";
const U64 = (1n << 64n) - 1n;

/** The service's base address: https, or http on this computer. */
export function sponsorUrl(text: string): string | null {
  let url: URL;
  try {
    url = new URL(text.trim());
  } catch {
    return null;
  }
  const local = url.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
  if ((url.protocol !== "https:" && !local) || url.username || url.password || url.search || url.hash) return null;
  return `${url.origin}${url.pathname.replace(/\/+$/, "")}`;
}

function amount(value: unknown): bigint {
  if (typeof value !== "string" || !/^(0|[1-9][0-9]{0,19})$/.test(value) || BigInt(value) > U64) throw new Error("amount");
  return BigInt(value);
}
function time(value: unknown): number {
  if (!Number.isSafeInteger(value) || (value as number) <= 0) throw new Error("time");
  return value as number;
}

export function parseSponsorStatus(body: unknown): SponsorStatus {
  const b = body as Record<string, unknown>;
  if (!b || typeof b !== "object" || b.schema !== SCHEMA || !STATES.includes(b.state as string)) throw new Error("schema");
  if (typeof b.address !== "string" || !/^0x[0-9a-f]{64}$/.test(b.address)) throw new Error("address");
  const status: SponsorStatus = {
    state: b.state as SponsorState,
    address: b.address,
    dailyLimit: amount(b.daily_limit),
    dailyUsed: amount(b.daily_used),
    dailyLeft: amount(b.daily_left),
    maxGasPerTx: amount(b.max_gas_per_tx),
    balance: b.balance === undefined ? null : amount(b.balance),
    resetsAtMs: time(b.resets_at_ms),
    observedAtMs: time(b.observed_at_ms),
  };
  // A service that contradicts itself is not shown as able to pay.
  if (status.state === "ready" && (status.dailyLeft < status.maxGasPerTx || status.balance === null || status.balance < status.maxGasPerTx)) throw new Error("state");
  return status;
}

export async function readSponsor(base: string, options: { fetch?: typeof fetch; timeoutMs?: number } = {}): Promise<SponsorReading> {
  const url = sponsorUrl(base);
  if (!url) return { state: "invalid", status: null };
  let text: string;
  try {
    const response = await (options.fetch ?? fetch)(`${url}/status`, {
      signal: AbortSignal.timeout(options.timeoutMs ?? 12_000),
      credentials: "omit",
      referrerPolicy: "no-referrer",
      redirect: "error",
      cache: "no-store",
    });
    // A proxy in front of a stopped service answers for it.
    if ([502, 503, 504].includes(response.status)) return { state: "offline", status: null };
    if (!response.ok) return { state: "invalid", status: null };
    text = await response.text();
  } catch {
    return { state: "offline", status: null };
  }
  try {
    if (text.length > 16_384) throw new Error("size");
    const status = parseSponsorStatus(JSON.parse(text));
    return { state: status.state, status };
  } catch {
    return { state: "invalid", status: null };
  }
}

export type SponsorAdvice = { tone: "ok" | "warn" | "danger"; title: [string, string]; next: [string, string] };
/** What the person reads, and what to do next. Every state except ready ends
 * in the same way out: this device pays for itself. */
export function sponsorAdvice(state: SponsorReading["state"]): SponsorAdvice {
  const self: [string, string] = ["请改用本设备的运行费支付。", "Pay from this device instead."];
  const more = (zh: string, en: string): [string, string] => [`${zh}${self[0]}`, `${en} ${self[1]}`];
  switch (state) {
    case "ready":
      return { tone: "ok", title: ["赞助方在线，今天还有额度", "The sponsor is online and has quota left today"], next: ["", ""] };
    case "quota_exhausted":
      return { tone: "warn", title: ["赞助方今天的额度不够再付一笔", "The sponsor's quota for today cannot cover another transaction"], next: more("额度会在下面的时间重置。", "It resets at the time below.") };
    case "no_funds":
      return { tone: "warn", title: ["赞助方的余额不足", "The sponsor is out of funds"], next: more("需要赞助方自己充值。", "The sponsor has to add funds.") };
    case "chain_unavailable":
      return { tone: "warn", title: ["赞助方在线，但暂时连不上网络", "The sponsor is online and cannot reach the network"], next: more("稍后可以再试。", "You can try again later.") };
    case "offline":
      return { tone: "danger", title: ["赞助方离线", "The sponsor is offline"], next: more("没有收到任何回应。", "Nothing answered.") };
    case "invalid":
      return { tone: "danger", title: ["这个地址不是可用的赞助服务", "This address is not a sponsor service"], next: more("请核对地址，或请赞助方升级服务。", "Check the address, or ask the sponsor to update the service.") };
  }
}

type Store = Pick<Storage, "getItem" | "setItem" | "removeItem">;
/** One address for each network, on this device only. */
export function savedSponsor(network: string, store: Store = localStorage): string {
  try {
    return sponsorUrl(JSON.parse(store.getItem(KEY) ?? "{}")[network] ?? "") ?? "";
  } catch {
    return "";
  }
}
export function saveSponsor(network: string, url: string, store: Store = localStorage) {
  let all: Record<string, string> = {};
  try {
    const old = JSON.parse(store.getItem(KEY) ?? "{}");
    if (old && typeof old === "object" && !Array.isArray(old)) all = old;
  } catch {
    // A damaged value is replaced.
  }
  const { [network]: _, ...rest } = all;
  const next = url ? { ...rest, [network]: url } : rest;
  if (Object.keys(next).length) store.setItem(KEY, JSON.stringify(next));
  else store.removeItem(KEY);
}
