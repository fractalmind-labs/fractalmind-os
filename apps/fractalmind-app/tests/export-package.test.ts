import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, unlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { createElement as h } from "react";
import { act, create } from "react-test-renderer";
import { buildExport, openPackage, packageFile, PARTS, resume, UNASSIGNED, type ExportInput, type Scope } from "../src/export-package";
import { crc32, unzip, zip } from "../src/zip";
import { LangProvider } from "../src/v2/ui";
import { PackagePreview, ResumeView } from "../src/v2/export";
import { accepted, goal, hex, member, ORG, run, snapshot } from "./helpers/org-fixture";

const CHECKER = fileURLToPath(new URL("../../../scripts/check-work-export.mjs", import.meta.url));
const NOW = Date.parse("2027-01-02T00:00:00Z"),
  DAY = 86400_000;
const WS = [1, 2].map((n) => Array(32).fill(n));
const key = (n: number, org = ORG) => `${org}/${hex("b")}/${String(n + 1).padStart(2, "0").repeat(32)}`;
const TOKEN = `ghp_${"a".repeat(36)}`;
const OTHER = "OTHER-PROJECT-SECRET-PLAN";

function world() {
  const unknownRun = run(4, false) as any;
  const a = goal({ workspace_hash: WS[0], activated_at_ms: String(NOW - 5 * DAY) }, [{ ...unknownRun, run: { ...unknownRun.run, id: hex("d1"), updated_at_ms: String(NOW - DAY) } }]);
  const done = accepted({ workspace_hash: WS[0], activated_at_ms: String(NOW - 40 * DAY), accepted_at_ms: String(NOW - 30 * DAY) });
  const b = goal({ workspace_hash: WS[1], activated_at_ms: String(NOW - 2 * DAY) });
  const draft = goal({ state: 0, activated_at_ms: "0", workspace_hash: [], membership_id: null });
  const alien = goal({ org_id: hex("9"), workspace_hash: WS[0], activated_at_ms: String(NOW - DAY) });
  const s = snapshot([a, done, b, draft, alien], { memberships: { value: [member()] }, loadedAtMs: NOW });
  const words = (objective: string) => ({ objective, krTitles: ["KR"], readOnly: false });
  const reportRow = { at: NOW - 3 * DAY };
  const method = (id: string, projects: string[], title: string, revision = "1") =>
    ({ revision, recordId: hex("c1"), atMs: NOW - DAY, writerHuman: hex("7"), body: { id, title, when: "w", action: "do", except: "", recheck: "r", state: "active", projects, fit: { kind: "github-ci-diagnosis", repository: null }, sources: [{ kind: "diagnosis", okrId: b.okr.id, agreementVersion: "1", recordId: hex("c2"), revision: "1", reportHash: "0".repeat(64) }], change: { kind: "created", reason: "", fromRevision: null }, reviewByMs: NOW } }) as any;
  const note = (n: number, title: string, sources: object[], revision = "1") =>
    ({ revision, recordId: hex("c4"), atMs: NOW - DAY + Number(revision), writerHuman: hex("7"), writerDevice: hex("8"), body: { schema: "fractalmind.note.v1", id: `00000000-0000-4000-8000-0000000000c${n}`, type: "fact", state: "active", title, text: `text of ${title} ${TOKEN}`, sources, change: { kind: "created", reason: "", fromRevision: null } } }) as any;
  const from = (r: { okr: { id: string } }) => ({ kind: "goal", okrId: r.okr.id, version: "1", state: 3 });
  const input: ExportInput = {
    snapshot: s,
    network: "localnet",
    chainId: "abc",
    nowMs: NOW,
    projectNames: new Map([[key(0), "alpha"], [key(1), OTHER]]),
    texts: new Map([
      [a.okr.id, words(`Find the failure. token ${TOKEN}, ask ann@example.com, see /Users/ann/work/log.txt FM1:testnet:${"ab".repeat(16)}:cdef`)],
      [done.okr.id, words("Old goal")],
      [b.okr.id, words(OTHER)],
      [draft.okr.id, words("Idea")],
      [alien.okr.id, words("ALIEN-ORG")],
    ]),
    reviews: new Map([[a.okr.id, [{ recordId: hex("c3"), revision: "1", atMs: reportRow.at, device: "", report: {}, decision: { decision: "returned", returned: [{ item: "failure", reason: "wrong job" }], note: "again", items: [], report: { summary: "x" } } } as any]], [done.okr.id, null]]),
    memories: [method("00000000-0000-4000-8000-0000000000a1", [key(0), key(1)], "Summary jobs first"), method("00000000-0000-4000-8000-0000000000b1", [key(1)], OTHER)],
    organizationNotes: [note(1, "first wording", [from(a), from(b)]), note(1, "kept lesson", [from(a), from(b)], "2"), note(2, OTHER, [from(b)]), note(3, "house rule", [{ kind: "person" }])],
    reports: new Map([[a.okr.id, { checkedAtMs: NOW, sessionRunning: true, requests: [{ id: "r1", kind: "goal", okrId: a.okr.id, agreementVersion: "1", summary: "", sentAtMs: 1, notified: true }, { id: "r2", kind: "goal", okrId: b.okr.id, agreementVersion: "1", summary: "", sentAtMs: 1, notified: true }], receipts: [{ line: 1, request: "r1", state: "progress", atMs: NOW - DAY, note: "found the job", files: [{ path: "report.md", present: true }] }, { line: 2, request: "r2", state: "progress", atMs: NOW, note: OTHER, files: null }] } as any]]),
    handoffs: new Map(),
  };
  return { input, a, done, b, draft };
}
const scope = (over: Partial<Scope> = {}): Scope => ({ projects: [key(0)], fromMs: null, toMs: null, parts: [...PARTS], keepPrivate: false, ...over });
const all = (p: { files: { data: Uint8Array }[] }) => p.files.map((f) => new TextDecoder().decode(f.data)).join("\n");

test("only the chosen projects of this organization leave, and no credential does", async () => {
  const { input, a, done } = world();
  const p = await buildExport(input, scope());
  const text = all(p);
  for (const no of [OTHER, "ALIEN-ORG", TOKEN, "ann@example.com", "/Users/ann", "FM1:", key(1), hex("9")]) assert.ok(!text.includes(no), no);
  assert.deepEqual(p.manifest.items.map((i) => [i.type, i.id]), [["goal", a.okr.logical_id], ["goal", done.okr.logical_id], ["method", "00000000-0000-4000-8000-0000000000a1"], ["memory", "00000000-0000-4000-8000-0000000000c1"]]);
  // Every version leaves, and the other project's goal behind it is not named.
  for (const word of ["first wording", "kept lesson"]) assert.ok(text.includes(word), word);
  assert.ok(!text.includes("house rule"));
  assert.ok(p.manifest.redacted.some((r) => r.kind === "credential" && r.count >= 2));
  assert.deepEqual([...new Set(p.manifest.redacted.map((r) => r.kind))].sort(), ["credential", "folder", "mail"]);
  // The method came from a goal of the other project; that is not named.
  assert.ok(!text.includes(input.memories![0].body.sources[0].kind === "diagnosis" ? (input.memories![0].body.sources[0] as any).okrId : ""));
  assert.equal(p.manifest.isBackup, false);
  for (const word of ["wrong job", "found the job", "Summary jobs first", "不要重复启动"]) assert.ok(text.includes(word), word);
  const mixed = await buildExport(input, scope({ projects: [key(0), key(1), UNASSIGNED] }));
  assert.equal(mixed.manifest.items.filter((i) => i.type === "goal").length, 4);
  assert.deepEqual(mixed.manifest.items.filter((i) => i.type === "memory").map((i) => i.title), ["kept lesson", OTHER, "house rule"]);
  const without = await buildExport(input, scope({ parts: ["text"] }));
  assert.deepEqual(without.manifest.missing.filter((m) => m.what === "memory"), [{ item: "organization", what: "memory", why: "not_selected", count: 1 }]);
  const unread = await buildExport({ ...input, organizationNotes: null }, scope());
  assert.ok(unread.manifest.missing.some((m) => m.what === "memory" && m.why === "unreadable"));
});

test("gaps are listed, and an index is called an index", async () => {
  const { input, a } = world();
  const p = await buildExport(input, scope());
  const why = (what: string) => p.manifest.missing.filter((m) => m.what === what).map((m) => m.why);
  assert.deepEqual([why("results"), why("artifacts"), why("notes")], [["unreadable"], ["original_host"], ["not_here"]]);
  assert.equal(p.manifest.completeness, "selection_with_gaps");
  const index = await buildExport(input, scope({ parts: [] }));
  assert.equal(index.manifest.completeness, "index_only");
  assert.ok(!all(index).includes("Find the failure") && !all(index).includes("wrong job") && !all(index).includes("Summary jobs"));
  assert.ok(index.manifest.missing.some((m) => m.item === a.okr.logical_id && m.what === "text" && m.why === "not_selected"));
  // Permission taken away: nothing could be decrypted.
  const revoked = await buildExport({ ...input, texts: new Map(), reviews: new Map([[a.okr.id, null]]), memories: null, organizationNotes: null, reports: new Map() }, scope());
  assert.equal(revoked.manifest.completeness, "index_only");
  assert.ok(revoked.manifest.missing.some((m) => m.what === "experience" && m.why === "unreadable"));
  const recent = await buildExport(input, scope({ projects: [key(0), UNASSIGNED], fromMs: NOW - 7 * DAY }));
  assert.deepEqual(recent.manifest.items.filter((i) => i.type === "goal").map((i) => i.id), [a.okr.logical_id]);
  assert.ok(recent.manifest.missing.some((m) => m.why === "no_date" && m.count === 1));
});

test("private text leaves only behind a passphrase", async () => {
  const { input } = world();
  const p = await buildExport(input, scope({ keepPrivate: true }));
  assert.ok(all(p).includes("ann@example.com") && !all(p).includes(TOKEN));
  await assert.rejects(packageFile(p, null), /passphrase_needed/);
  await assert.rejects(packageFile(p, "short"), /passphrase_short/);
  const f = await packageFile(p, "correct horse battery");
  assert.ok(!new TextDecoder("latin1").decode(f.data).includes("ann@example.com"));
  assert.deepEqual((await openPackage(f.data, "wrong horse battery")).problems, [{ code: "wrong_passphrase" }]);
  assert.deepEqual((await openPackage(f.data, "correct horse battery")).problems, []);
});

test("the separate checker agrees with the App, offline, on good and broken packages", async () => {
  const dir = mkdtempSync(join(tmpdir(), "fm-export-"));
  const check = (args: string[], env: Record<string, string> = {}) => {
    const r = spawnSync(process.execPath, [CHECKER, ...args], { encoding: "utf8", env: { PATH: process.env.PATH!, ...env } });
    return { code: r.status, out: r.stdout + r.stderr };
  };
  try {
    const { input } = world();
    const p = await buildExport(input, scope());
    const file = join(dir, "a.zip");
    writeFileSync(file, (await packageFile(p, null)).data);
    const good = check([file, "--expect", p.fingerprint, "--json"]);
    assert.equal(good.code, 0, good.out);
    const said = JSON.parse(good.out);
    assert.deepEqual([said.ok, said.fingerprint, said.completeness, said.missing], [true, p.fingerprint, "selection_with_gaps", p.manifest.missing]);
    assert.match(check([file]).out, /Not a full backup[\s\S]*Needs the original host[\s\S]*nothing about whether the work is right/);
    // Any other unpacker reads it too.
    execFileSync("python3", ["-I", "-c", "import zipfile,sys; z=zipfile.ZipFile(sys.argv[1]); assert z.testzip() is None; assert 'README.md' in z.namelist()", file]);

    const folder = join(dir, "out");
    assert.equal(check([file, "--extract", folder]).code, 0);
    assert.equal(check([folder]).code, 0);
    const first = p.manifest.files[0].path;
    writeFileSync(join(folder, first), readFileSync(join(folder, first), "utf8").replace("found", "faked") + " ");
    unlinkSync(join(folder, p.manifest.files[1].path));
    writeFileSync(join(folder, "extra.md"), "x");
    const broken = check([folder]);
    assert.equal(broken.code, 1);
    for (const code of ["changed_file", "missing_file", "extra_file"]) assert.ok(broken.out.includes(code), code);

    // The App says the same of the same damage.
    const files = unzip((await packageFile(p, null)).data);
    const damage = async (change: (f: typeof files) => typeof files) => (await openPackage(zip(change(structuredClone(files))), null)).problems.map((x) => x.code);
    assert.deepEqual(await damage((f) => f), []);
    assert.deepEqual(await damage((f) => (f.at(-1)!.data.fill(65), f)), ["changed_file"]);
    assert.deepEqual(await damage((f) => f.slice(0, -1)), ["missing_file"]);
    assert.deepEqual(await damage((f) => [...f, { path: "x.md", data: new Uint8Array() }]), ["extra_file"]);
    const whole = (await packageFile(p, null)).data;
    assert.deepEqual((await openPackage(whole.slice(0, whole.length - 50), null)).problems, [{ code: "cut_short" }]);

    // A rewritten manifest hides a change only from someone without the fingerprint.
    const rewrite = async (edit: (m: any) => void) => {
      const out = join(dir, "r.zip");
      const m = JSON.parse(new TextDecoder().decode(files[0].data));
      edit(m);
      writeFileSync(out, zip([{ path: "manifest.json", data: new TextEncoder().encode(JSON.stringify(m)) }, ...files.slice(1)]));
      return out;
    };
    const forged = await rewrite((m) => (m.missing = []));
    assert.equal(check([forged]).code, 0);
    assert.match(check([forged, "--expect", p.fingerprint]).out, /other_fingerprint/);
    const newer = check([await rewrite((m) => (m.schema = "fractalmind.work-export.v2"))]);
    assert.equal(newer.code, 2);
    assert.match(newer.out, /checker of the App version that made it/);
    assert.match(check([await rewrite((m) => (m.organization.id = hex("9")))]).out, /other_organization/);
    assert.equal(check([join(dir, "none.zip")]).code, 2);

    const locked = join(dir, "a.fmx");
    writeFileSync(locked, (await packageFile(p, "correct horse battery")).data);
    assert.equal(check([locked], { FM_EXPORT_PASSPHRASE: "correct horse battery" }).code, 0);
    assert.equal(check([locked], { FM_EXPORT_PASSPHRASE: "no" }).code, 2);
    assert.equal(check([locked]).code, 2);
  } finally {
    rmSync(dir, { recursive: true });
  }
  assert.equal(crc32(new TextEncoder().encode("123456789")), 0xcbf43926);
  assert.throws(() => zip([{ path: "../x", data: new Uint8Array() }]), /bad_path/);
});

test("elsewhere the chain decides what can go on, and an unknown run is never started again", async () => {
  const { input, a } = world();
  const p = await buildExport(input, scope({ projects: [key(0), key(1), UNASSIGNED] }));
  const opened = await openPackage((await packageFile(p, null)).data, null);
  const at = (s = input.snapshot, able: boolean | null = true) => resume(opened, s, "localnet", () => able) as any;
  const first = at();
  assert.deepEqual(first.rows.map((r: any) => r.next), ["check_run", "continue", "assign_again"]);
  // Reading again after an interruption gives the same and changes nothing.
  assert.deepEqual(at(), first);
  assert.deepEqual(at(input.snapshot, false).rows.map((r: any) => r.next), ["check_run", "assign_again", "assign_again"]);
  // The chain moved on since: a finished goal is not reopened.
  const later = structuredClone(input.snapshot);
  Object.assign(later.okrs.value!.find((r) => r.okr.id === a.okr.id)!.okr, { state: 3, version: "9" });
  assert.deepEqual([at(later).rows[0].next, at(later).rows[0].moved], ["finished", true]);
  later.okrs.value = later.okrs.value!.filter((r) => r.okr.id !== a.okr.id);
  assert.equal(at(later).rows[0].next, "not_found");
  later.okrs = { value: null };
  assert.equal(at(later).rows[0].next, "unknown");
  assert.deepEqual(resume(opened, input.snapshot, "testnet", () => true), { ok: false, why: "other_network" });
  assert.deepEqual(resume(opened, { ...input.snapshot, organization: { ...input.snapshot.organization, objectId: hex("9") } }, "localnet", () => true), { ok: false, why: "other_organization" });

  const draw = async (node: any) => {
    let r: any;
    await act(async () => {
      r = create(h(LangProvider, { value: "zh" }, node));
    });
    return JSON.stringify(r.toJSON());
  };
  const shown = await draw(h(ResumeView, { opened, rows: first }));
  for (const w of ["不重复启动", "需要重新分配并签名", "不说明成果正确"]) assert.ok(shown.includes(w), w);
  const preview = await draw(h(PackagePreview, { p, t: (zh: string) => zh }));
  for (const w of ["它不是完整备份", "仍在原主机", "处凭据、邮箱或个人目录", p.fingerprint]) assert.ok(preview.includes(w), w);
});
