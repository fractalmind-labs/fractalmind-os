#!/usr/bin/env node
// Checks a FractalMind work export without the App, the network or any
// package: node check-work-export.mjs <file.zip|file.fmx|folder>
// It says whether the files are the ones that were exported and what is not
// in them. It does not judge the work, and it restores and authorizes nothing.
import { createDecipheriv, createHash, pbkdf2Sync } from "node:crypto";
import { lstatSync, mkdirSync, readdirSync, readFileSync, writeFileSync, existsSync } from "node:fs";
import { dirname, join, relative, sep } from "node:path";
import { createInterface } from "node:readline";

const SCHEMA = "fractalmind.work-export.v1";
const USAGE = `Usage: node check-work-export.mjs <file.zip | file.fmx | folder> [options]

  --expect <fingerprint>   the fingerprint the App showed when exporting
  --extract <folder>       write the files there after a clean check (new folder)
  --json                   print the result as JSON

A protected file (.fmx) asks for its passphrase, or reads it from the
FM_EXPORT_PASSPHRASE environment variable.
Exit code: 0 unchanged, 1 something is wrong, 2 it could not be checked.`;

class Stop extends Error {}
const sha = (b) => createHash("sha256").update(b).digest("hex");
const safe = (p) => typeof p === "string" && p.length <= 200 && /^[\w.-]+(?:\/[\w.-]+)*$/.test(p) && !p.split("/").some((s) => s === "." || s === "..");
const show = (s) => String(s).replace(/[\u0000-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/g, " ").slice(0, 300);

function readZip(b) {
  const end = b.length - 22;
  if (end < 0 || b.readUInt32LE(end) !== 0x06054b50) throw new Stop("The file is cut short or is not a work export. Copy or download it again.");
  const files = new Map();
  try {
    let at = b.readUInt32LE(end + 16);
    for (let n = b.readUInt16LE(end + 10); n > 0; n--) {
      if (b.readUInt32LE(at) !== 0x02014b50) throw new Error();
      if (b.readUInt16LE(at + 10) !== 0) throw new Stop("This ZIP was packed again by another program. Unpack it and check the folder instead.");
      const size = b.readUInt32LE(at + 24), nameLength = b.readUInt16LE(at + 28), local = b.readUInt32LE(at + 42);
      const path = b.toString("utf8", at + 46, at + 46 + nameLength);
      if (!safe(path) || files.has(path)) throw new Stop(`The file holds an unsafe path (${show(path)}). Do not unpack it.`);
      const start = local + 30 + b.readUInt16LE(local + 26) + b.readUInt16LE(local + 28);
      if (b.readUInt32LE(local) !== 0x04034b50 || start + size > b.length) throw new Error();
      files.set(path, b.subarray(start, start + size));
      at += 46 + nameLength + b.readUInt16LE(at + 30) + b.readUInt16LE(at + 32);
    }
  } catch (e) {
    throw e instanceof Stop ? e : new Stop("The file is damaged. Copy or download it again.");
  }
  return files;
}
function readFolder(root) {
  const files = new Map();
  const walk = (dir) => {
    for (const name of readdirSync(dir)) {
      const full = join(dir, name), info = lstatSync(full);
      if (name === ".DS_Store") continue;
      if (info.isSymbolicLink()) throw new Stop(`${show(relative(root, full))} is a link. Check the folder as it was unpacked.`);
      if (info.isDirectory()) walk(full);
      else files.set(relative(root, full).split(sep).join("/"), readFileSync(full));
    }
  };
  walk(root);
  return files;
}
async function passphrase() {
  if (process.env.FM_EXPORT_PASSPHRASE !== undefined) return process.env.FM_EXPORT_PASSPHRASE;
  if (!process.stdin.isTTY) throw new Stop("This file is protected. Set FM_EXPORT_PASSPHRASE or run this in a terminal.");
  const rl = createInterface({ input: process.stdin, output: process.stderr, terminal: true });
  const answer = new Promise((done) => rl.question("Passphrase: ", done));
  rl._writeToOutput = () => {};
  const value = await answer;
  rl.close();
  process.stderr.write("\n");
  return value;
}
async function open(path) {
  let info;
  try {
    info = lstatSync(path);
  } catch {
    throw new Stop(`${show(path)} was not found.`);
  }
  if (info.isDirectory()) return readFolder(path);
  let data = readFileSync(path);
  if (data.subarray(0, 4).toString() === "FMX1") {
    const key = pbkdf2Sync((await passphrase()).normalize("NFKC"), data.subarray(4, 20), 600_000, 32, "sha256");
    try {
      const d = createDecipheriv("aes-256-gcm", key, data.subarray(20, 32));
      d.setAAD(Buffer.from("FMX1"));
      d.setAuthTag(data.subarray(data.length - 16));
      data = Buffer.concat([d.update(data.subarray(32, data.length - 16)), d.final()]);
    } catch {
      throw new Stop("The passphrase is wrong, or the file was changed or cut short.");
    }
  }
  return readZip(data);
}

function check(files, expect) {
  const raw = files.get("manifest.json");
  if (!raw) throw new Stop("There is no manifest.json. This is not a work export, or the file was lost: export again.");
  let m;
  try {
    m = JSON.parse(raw.toString("utf8"));
  } catch {
    throw new Stop("manifest.json cannot be read. Get the original file again.");
  }
  if (typeof m?.schema !== "string" || !m.schema.startsWith("fractalmind.work-export.")) throw new Stop("This is not a FractalMind work export.");
  if (m.schema !== SCHEMA) throw new Stop(`This export has format ${show(m.schema)}; this checker knows ${SCHEMA}. Use the checker of the App version that made it. The Markdown files can still be read.`);
  if (![m.files, m.items, m.missing].every(Array.isArray) || !m.organization?.id) throw new Stop("manifest.json is incomplete. Get the original file again.");
  const fingerprint = sha(raw);
  const problems = [];
  if (expect && expect.toLowerCase() !== fingerprint) problems.push({ code: "other_fingerprint", help: "The manifest is not the one the App showed. Get the original file again." });
  const listed = new Set(["manifest.json"]);
  for (const f of m.files) {
    listed.add(f.path);
    const d = files.get(f.path);
    if (!d) problems.push({ code: "missing_file", path: f.path, help: "Copy it from the original file." });
    else if (d.length !== f.bytes || sha(d) !== f.sha256) problems.push({ code: "changed_file", path: f.path, help: "It is not what was exported. Do not rely on it." });
    else if (f.path.endsWith(".json")) {
      let org = null;
      try {
        org = JSON.parse(d.toString("utf8")).organization;
      } catch {}
      if (org !== m.organization.id) problems.push({ code: "other_organization", path: f.path, help: "It belongs to another organization." });
    }
  }
  for (const i of m.items) for (const p of i.files ?? []) if (!listed.has(p)) problems.push({ code: "unlisted_file", path: p, help: "The manifest names it without a hash." });
  for (const p of files.keys()) if (!listed.has(p)) problems.push({ code: "extra_file", path: p, help: "It was not exported. Do not rely on it." });
  return { ok: !problems.length, fingerprint, compared: !!expect, manifest: m, problems };
}

async function main(args) {
  const value = (name) => (args.includes(name) ? args[args.indexOf(name) + 1] : undefined);
  const expect = value("--expect"), out = value("--extract");
  const path = args.find((a, n) => !a.startsWith("--") && !["--expect", "--extract"].includes(args[n - 1]));
  if (!path || (args.includes("--expect") && !/^[0-9a-f]{64}$/i.test(expect ?? ""))) throw new Stop(USAGE);
  const files = await open(path);
  const r = check(files, expect);
  const m = r.manifest;
  if (args.includes("--json")) console.log(JSON.stringify({ ok: r.ok, fingerprint: r.fingerprint, compared: r.compared, completeness: m.completeness, items: m.items.length, missing: m.missing, problems: r.problems }, null, 2));
  else {
    const LABEL = { index_only: "an index without contents", selection_with_gaps: "the selected work, with gaps", selection_complete: "the selected work, no gaps" };
    console.log(`${show(m.organization.name)} · exported ${show(m.createdAt)} · ${m.items.length} item(s), ${m.files.length} file(s)`);
    console.log(`Contents: ${LABEL[m.completeness] ?? show(m.completeness)}. Not a full backup.`);
    console.log(`Fingerprint: ${r.fingerprint}${r.compared ? "" : "\n  Compare it with the one the App showed (--expect). Without that, a rewritten manifest is not noticed."}`);
    if (m.missing.length) {
      console.log("\nNot in this package:");
      for (const x of m.missing) console.log(`  - ${show(x.item)}: ${show(x.what)}${x.count ? ` x${show(x.count)}` : ""} (${show(x.why)})`);
    }
    if (m.redacted?.length) console.log(`\nRemoved before export: ${m.redacted.map((x) => `${show(x.count)} ${show(x.kind)} in ${show(x.path)}`).join("; ")}`);
    if (m.boundaries) {
      console.log(`\nReadable offline: ${m.boundaries.offline.map(show).join(", ")}`);
      console.log(`Needs the network and your recovered identity: ${m.boundaries.network.map(show).join(", ")}`);
      console.log(`Needs the original host: ${m.boundaries.originalHost.map(show).join(", ")}`);
    }
    if (r.problems.length) {
      console.log("\nProblems:");
      for (const p of r.problems) console.log(`  - ${p.code}${p.path ? ` ${show(p.path)}` : ""}: ${p.help}`);
    }
    console.log(`\n${r.ok ? "The files are unchanged. This says nothing about whether the work is right." : "Do not rely on this package as it is."}`);
  }
  if (out !== undefined) {
    if (!r.ok) throw new Stop("Nothing was written: the package has problems.");
    if (!out || existsSync(out)) throw new Stop("--extract needs a folder that does not exist yet.");
    for (const [p, d] of files) {
      const to = join(out, ...p.split("/"));
      mkdirSync(dirname(to), { recursive: true });
      writeFileSync(to, d, { mode: 0o600, flag: "wx" });
    }
    if (!args.includes("--json")) console.log(`Written to ${out}`);
  }
  return r.ok ? 0 : 1;
}
main(process.argv.slice(2)).then(
  (code) => (process.exitCode = code),
  (e) => {
    console.error(e instanceof Stop ? e.message : "The package could not be checked.");
    process.exitCode = 2;
  },
);
