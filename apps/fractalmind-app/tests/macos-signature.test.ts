import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
// @ts-expect-error The release script is plain JavaScript.
import * as check from "../scripts/verify-macos-signature.mjs";

const release = `Executable=/tmp/FractalMind.app/Contents/MacOS/fractalmind-app
Identifier=org.fractalmind.desktop
Format=app bundle with Mach-O thin (arm64)
CodeDirectory v=20500 size=1234 flags=0x10000(runtime) hashes=30+7 location=embedded
Signature size=9000
Authority=Developer ID Application: Example (AB12CD34EF)
Authority=Developer ID Certification Authority
Authority=Apple Root CA
Timestamp=2 Jan 2027 at 04:00:00
TeamIdentifier=AB12CD34EF
`;
const adHoc = `Identifier=fractalmind_app-0123456789abcdef
CodeDirectory v=20400 size=1234 flags=0x20002(adhoc,linker-signed) hashes=30+0 location=embedded
Signature=adhoc
TeamIdentifier=not set
`;
const problems = (text: string, entitlements: string[] = [], isRelease = true) =>
  check.signatureProblems(check.parseSignature(text), entitlements, isRelease);

test("a Developer ID signature with the hardened runtime is accepted", () => {
  assert.deepEqual(check.parseSignature(release), {
    identifier: "org.fractalmind.desktop",
    runtime: true,
    team: "AB12CD34EF",
    authority: "Developer ID Application: Example (AB12CD34EF)",
    timestamped: true,
  });
  assert.deepEqual(problems(release), []);
});

test("linker-signed and ad hoc programs are refused as a release", () => {
  assert.equal(problems(adHoc).length, 4);
  // A development build needs the runtime, but no certificate.
  assert.deepEqual(problems(adHoc, [], false), ["hardened runtime is off"]);
  const hardened = adHoc.replace("0x20002(adhoc,linker-signed)", "0x10002(adhoc,runtime)");
  assert.deepEqual(problems(hardened, [], false), []);
  assert.equal(problems(hardened).length, 3);
});

test("any entitlement is reported, get-task-allow above all", () => {
  const xml = `<plist version="1.0"><dict><key>com.apple.security.get-task-allow</key><true/></dict></plist>`;
  assert.deepEqual(problems(release, check.parseEntitlements(xml)), [
    "unexpected entitlement com.apple.security.get-task-allow",
  ]);
});

test("the App's own entitlements file grants nothing", async () => {
  const root = new URL("../src-tauri/", import.meta.url);
  const config = JSON.parse(await readFile(new URL("tauri.macos.conf.json", root), "utf8"));
  assert.equal(config.bundle.macOS.hardenedRuntime, true);
  const plist = await readFile(new URL(config.bundle.macOS.entitlements, root), "utf8");
  assert.deepEqual(check.parseEntitlements(plist), []);
});
