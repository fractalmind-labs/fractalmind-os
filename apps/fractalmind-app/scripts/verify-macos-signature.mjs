// Checks how a macOS App bundle is signed (#60). Every build must run under
// the hardened runtime without exceptions. A release must also carry a
// Developer ID with a Team ID and a stapled notarization ticket.
//
//   node scripts/verify-macos-signature.mjs <App.app> [--release]
import { spawnSync } from "node:child_process";
import { readdirSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

/** The parts of `codesign -dvvv` this check relies on. */
export function parseSignature(text) {
  const value = (key) => new RegExp(`^${key}=(.*)$`, "m").exec(text)?.[1] ?? null;
  const flags = /\bflags=0x[0-9a-f]+\(([^)]*)\)/.exec(text)?.[1].split(",") ?? [];
  const team = value("TeamIdentifier");
  return {
    identifier: value("Identifier"),
    runtime: flags.includes("runtime"),
    team: team && team !== "not set" ? team : null,
    authority: value("Authority"),
    timestamped: value("Timestamp") !== null,
  };
}
/** Entitlement keys in the XML that `codesign -d --entitlements` prints. */
export function parseEntitlements(xml) {
  return [...xml.matchAll(/<key>([^<]+)<\/key>/g)].map((match) => match[1]);
}
/** What is wrong with one signed program; empty when it is acceptable. */
export function signatureProblems(signature, entitlements, release) {
  const problems = [];
  if (!signature.runtime) problems.push("hardened runtime is off");
  for (const key of entitlements) problems.push(`unexpected entitlement ${key}`);
  if (release) {
    if (!signature.team) problems.push("no Team ID: Keychain access would change with every build");
    if (!signature.authority?.startsWith("Developer ID Application:"))
      problems.push("not signed with a Developer ID Application certificate");
    if (!signature.timestamped) problems.push("no secure timestamp");
  }
  return problems;
}

function run(command, args) {
  const result = spawnSync(command, args, { encoding: "utf8" });
  if (result.error) throw result.error;
  return { ok: result.status === 0, out: result.stdout, err: result.stderr };
}
function main([bundle, mode]) {
  if (!bundle || (mode && mode !== "--release"))
    throw new Error("Usage: verify-macos-signature.mjs <App.app> [--release]");
  const release = mode === "--release";
  const failures = [];
  const seal = run("codesign", ["--verify", "--deep", "--strict", bundle]);
  if (!seal.ok) failures.push(`seal: ${seal.err.trim()}`);
  // The App and the bundled envd both hold keys.
  const programs = join(bundle, "Contents/MacOS");
  const teams = new Set();
  for (const name of readdirSync(programs)) {
    const path = join(programs, name);
    const shown = run("codesign", ["-dvvv", path]);
    if (!shown.ok) {
      failures.push(`${name}: not signed`);
      continue;
    }
    const signature = parseSignature(shown.err);
    const rights = run("codesign", ["-d", "--entitlements", "-", "--xml", path]);
    teams.add(signature.team);
    console.log(`${name}: runtime=${signature.runtime} team=${signature.team ?? "none"}`);
    for (const problem of signatureProblems(signature, parseEntitlements(rights.out), release))
      failures.push(`${name}: ${problem}`);
  }
  if (teams.size > 1) failures.push("the App and its programs have different Team IDs");
  if (release) {
    const ticket = run("xcrun", ["stapler", "validate", bundle]);
    if (!ticket.ok) failures.push("no stapled notarization ticket");
    const gatekeeper = run("spctl", ["--assess", "--type", "execute", bundle]);
    if (!gatekeeper.ok) failures.push(`Gatekeeper: ${gatekeeper.err.trim()}`);
  }
  for (const failure of failures) console.error(`FAIL ${failure}`);
  if (failures.length) process.exit(1);
  console.log(release ? "Release signature accepted" : "Hardened runtime is on, without exceptions");
}
if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) main(process.argv.slice(2));
