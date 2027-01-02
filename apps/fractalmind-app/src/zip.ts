// A plain ZIP, stored without compression (#175). Every system opens it, and
// the offline checker needs no library for it.
export type ZipFile = { path: string; data: Uint8Array };
export class ZipError extends Error {
  constructor(readonly code: "cut_short" | "unsupported" | "bad_path" | "damaged") {
    super(code);
  }
}
const TABLE = Uint32Array.from({ length: 256 }, (_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});
export const crc32 = (data: Uint8Array) => {
  let c = 0xffffffff;
  for (const b of data) c = TABLE[(c ^ b) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
};
/** A path that stays inside the folder it is unpacked to. */
export const safePath = (p: string) => p.length > 0 && p.length <= 200 && /^[\w.-]+(?:\/[\w.-]+)*$/.test(p) && !p.split("/").some((s) => s === "." || s === "..");

export function zip(files: ZipFile[]): Uint8Array {
  const parts: Uint8Array[] = [],
    index: Uint8Array[] = [];
  let at = 0;
  for (const f of files) {
    if (!safePath(f.path)) throw new ZipError("bad_path");
    const name = new TextEncoder().encode(f.path);
    const entry = (central: boolean) => {
      const b = new Uint8Array((central ? 46 : 30) + name.length);
      const v = new DataView(b.buffer);
      v.setUint32(0, central ? 0x02014b50 : 0x04034b50, true);
      let o = 4;
      if (central) v.setUint16((o += 2) - 2, 20, true);
      v.setUint16(o, 20, true);
      v.setUint16(o + 2, 0x0800, true);
      // 1980-01-01: the time of an export is in its manifest.
      v.setUint16(o + 8, 0x21, true);
      v.setUint32(o + 10, crc32(f.data), true);
      v.setUint32(o + 14, f.data.length, true);
      v.setUint32(o + 18, f.data.length, true);
      v.setUint16(o + 22, name.length, true);
      if (central) v.setUint32(42, at, true);
      b.set(name, central ? 46 : 30);
      return b;
    };
    index.push(entry(true));
    const head = entry(false);
    parts.push(head, f.data);
    at += head.length + f.data.length;
  }
  const size = index.reduce((n, b) => n + b.length, 0);
  const end = new Uint8Array(22);
  const v = new DataView(end.buffer);
  v.setUint32(0, 0x06054b50, true);
  v.setUint16(8, files.length, true);
  v.setUint16(10, files.length, true);
  v.setUint32(12, size, true);
  v.setUint32(16, at, true);
  const out = new Uint8Array(at + size + 22);
  let o = 0;
  for (const p of [...parts, ...index, end]) {
    out.set(p, o);
    o += p.length;
  }
  return out;
}

/** Reads only what `zip` writes. Anything else is refused, not guessed at. */
export function unzip(b: Uint8Array): ZipFile[] {
  const v = new DataView(b.buffer, b.byteOffset, b.byteLength);
  const end = b.length - 22;
  if (end < 0 || v.getUint32(end, true) !== 0x06054b50) throw new ZipError("cut_short");
  const count = v.getUint16(end + 10, true);
  let at = v.getUint32(end + 16, true);
  const out: ZipFile[] = [];
  const seen = new Set<string>();
  try {
    for (let i = 0; i < count; i++) {
      if (v.getUint32(at, true) !== 0x02014b50) throw new ZipError("damaged");
      if (v.getUint16(at + 10, true) !== 0 || v.getUint16(at + 8, true) & 1) throw new ZipError("unsupported");
      // A changed file is reported by name later, with its hash.
      const size = v.getUint32(at + 24, true),
        nameLength = v.getUint16(at + 28, true),
        local = v.getUint32(at + 42, true);
      const path = new TextDecoder("utf-8", { fatal: true }).decode(b.subarray(at + 46, at + 46 + nameLength));
      if (!safePath(path) || seen.has(path)) throw new ZipError("bad_path");
      seen.add(path);
      if (v.getUint32(local, true) !== 0x04034b50) throw new ZipError("damaged");
      const start = local + 30 + v.getUint16(local + 26, true) + v.getUint16(local + 28, true);
      if (start + size > b.length) throw new ZipError("cut_short");
      const data = b.slice(start, start + size);
      out.push({ path, data });
      at += 46 + nameLength + v.getUint16(at + 30, true) + v.getUint16(at + 32, true);
    }
  } catch (e) {
    throw e instanceof ZipError ? e : new ZipError("damaged");
  }
  return out;
}
