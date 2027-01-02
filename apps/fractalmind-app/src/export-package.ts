// Work a person takes away (#175): what was asked, done, checked and learned in
// the projects they chose, readable without this App. It carries no key,
// sign-in, approval or permission, and restores nothing by itself. What is not
// in it is listed in it; an index is never called a backup.
import type { OkrSnapshot, OrganizationSnapshot } from "./domain";
import { withoutSecrets, type Handoff } from "./handoff";
import { TEXT_FIELDS, type Memory } from "./memory";
import type { Note } from "./notes";
import type { Review } from "./diagnosis-review";
import type { OkrText } from "./okr-text";
import type { AgentReport } from "./run-receipts";
import { goalProject, projectKey } from "./v2/projects";
import { unzip, zip, ZipError, type ZipFile } from "./zip";

export const EXPORT_SCHEMA = "fractalmind.work-export.v1";
export const GOAL_SCHEMA = "fractalmind.work-export.goal.v1";
export const UNASSIGNED = "unassigned";
export const PARTS = ["text", "results", "notes", "experience", "memory"] as const;
export type Part = (typeof PARTS)[number];
export type Scope = {
  /** Project keys, and UNASSIGNED for goals without one. */
  projects: string[];
  /** Goals active at some time in this range. */
  fromMs: number | null;
  toMs: number | null;
  parts: Part[];
  /** Keep addresses, folders and mail addresses found in the text. */
  keepPrivate: boolean;
};
export type ExportInput = {
  snapshot: OrganizationSnapshot;
  network: string;
  chainId: string | null;
  nowMs: number;
  projectNames: ReadonlyMap<string, string>;
  texts: ReadonlyMap<string, OkrText>;
  /** null: could not be read. */
  reviews: ReadonlyMap<string, Review[] | null>;
  memories: Memory[] | null;
  /** Organization memory, every revision. null: could not be read. */
  organizationNotes: Note[] | null;
  reports: ReadonlyMap<string, AgentReport | null>;
  handoffs: ReadonlyMap<string, Handoff[]>;
};
export type MissingWhy = "not_selected" | "unreadable" | "original_host" | "no_date" | "not_here";
export type Missing = { item: string; what: string; why: MissingWhy; count?: number };
export type Manifest = {
  schema: typeof EXPORT_SCHEMA;
  createdAt: string;
  organization: { id: string; name: string; network: string; chainId: string | null; syncedAt: string };
  scope: { projects: { key: string; name: string }[]; from: string | null; to: string | null; parts: Part[] };
  /** What a reader may call this package. Never a backup. */
  completeness: "index_only" | "selection_with_gaps" | "selection_complete";
  isBackup: false;
  items: { type: "goal" | "method" | "memory"; id: string; title: string; state: string; files: string[] }[];
  missing: Missing[];
  redacted: { path: string; kind: Redaction; count: number }[];
  containsPrivateText: boolean;
  boundaries: { offline: string[]; network: string[]; originalHost: string[] };
  neverIncluded: string[];
  files: { path: string; bytes: number; sha256: string }[];
};
export type Redaction = "credential" | "mail" | "folder";
export type Package = { manifest: Manifest; files: ZipFile[]; /** Hash of manifest.json, to compare later. */ fingerprint: string };

const STATE = ["draft", "active", "paused", "achieved", "archived"];
const RUN = ["queued", "running", "succeeded", "failed", "unknown", "cancelled"];
const MAIL = /[\w.+-]+@[\w-]+(?:\.[\w-]+)*\.[a-z]{2,}/gi;
const FOLDER = /(?:\/(?:Users|home)\/[^\s"'`)\]/]+|\/root(?=[/\s]|$)|[A-Z]:\\Users\\[^\s"'`)\]\\]+)/g;
/** Recovery codes of this App, which the general patterns do not know. */
const RECOVERY = /\bFM1:[\w:-]{16,}/g;

const iso = (ms: number | bigint | string | null) => {
  const n = Number(ms);
  return Number.isFinite(n) && n > 0 ? new Date(n).toISOString() : null;
};
export async function sha256(data: Uint8Array) {
  return [...new Uint8Array(await crypto.subtle.digest("SHA-256", data as BufferSource))].map((b) => b.toString(16).padStart(2, "0")).join("");
}

/** When a goal was worked on. null: a draft carries no date. */
function period(row: OkrSnapshot, nowMs: number): [number, number] | null {
  const from = Number(row.okr.activated_at_ms);
  if (!from) return null;
  if (row.okr.state === 1 || row.okr.state === 2) return [from, nowMs];
  const ends = [Number(row.okr.accepted_at_ms), ...(row.executions.value ?? []).map((e) => Number(e.run.updated_at_ms)), ...(row.observations.value ?? []).map((o) => Number(o.recorded_at_ms))].filter((n) => n > 0);
  return [from, Math.max(from, ...ends)];
}
const keyFor = (row: OkrSnapshot, s: OrganizationSnapshot) => {
  const p = goalProject(row, s);
  return p ? projectKey(p) : UNASSIGNED;
};
export function selectGoals(i: Pick<ExportInput, "snapshot" | "nowMs">, scope: Scope) {
  const ranged = scope.fromMs !== null || scope.toMs !== null;
  const rows = (i.snapshot.okrs.value ?? []).filter((r) => r.okr.org_id === i.snapshot.organization.objectId && scope.projects.includes(keyFor(r, i.snapshot)));
  const undated = ranged ? rows.filter((r) => !period(r, i.nowMs)) : [];
  const goals = rows.filter((r) => {
    const p = period(r, i.nowMs);
    return !ranged || (!!p && p[0] <= (scope.toMs ?? Infinity) && p[1] >= (scope.fromMs ?? 0));
  });
  return { goals, undated: undated.length };
}

/** Removes what must not leave, everywhere in a value, and counts it. */
function cleaner(keepPrivate: boolean) {
  const found = new Map<string, number>();
  let path = "";
  let privateKept = false;
  const note = (kind: Redaction, n: number) => n && found.set(`${path}\n${kind}`, (found.get(`${path}\n${kind}`) ?? 0) + n);
  const text = (s: string) => {
    let out = withoutSecrets(s).replace(RECOVERY, "[removed]");
    note("credential", out.split("[removed]").length - s.split("[removed]").length);
    for (const [kind, pattern, mark] of [["mail", MAIL, "[mail]"], ["folder", FOLDER, "[folder]"]] as const) {
      const n = out.match(pattern)?.length ?? 0;
      if (!n) continue;
      if (keepPrivate) privateKept = true;
      else {
        out = out.replace(pattern, mark);
        note(kind, n);
      }
    }
    return out;
  };
  const value = (v: unknown): unknown =>
    typeof v === "string" ? text(v) : Array.isArray(v) ? v.map(value) : v && typeof v === "object" ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, value(x)])) : typeof v === "bigint" ? String(v) : v;
  return {
    at: (p: string) => void (path = p),
    text,
    value,
    rows: () => [...found].map(([k, count]) => ({ path: k.split("\n")[0], kind: k.split("\n")[1] as Redaction, count })),
    keptPrivate: () => privateKept,
  };
}

const one = (s: string) => s.replace(/\s+/g, " ").trim();
const list = (rows: string[]) => (rows.length ? rows.map((r) => `- ${one(r)}`).join("\n") : "- （无 / none）");

export async function buildExport(i: ExportInput, scope: Scope): Promise<Package> {
  const org = i.snapshot.organization;
  const has = (p: Part) => scope.parts.includes(p);
  const { goals, undated } = selectGoals(i, scope);
  const chosen = new Set(goals.map((g) => g.okr.id));
  const clean = cleaner(scope.keepPrivate);
  const text = new Map<string, string>();
  const missing: Missing[] = [];
  const items: Manifest["items"] = [];
  if (!i.snapshot.okrs.value) missing.push({ item: "organization", what: "goals", why: "unreadable" });
  if (undated) missing.push({ item: "drafts", what: "goals", why: "no_date", count: undated });

  for (const [n, row] of goals.entries()) {
    const { okr } = row;
    const base = `goals/${String(n + 1).padStart(3, "0")}-${okr.logical_id.slice(0, 8)}`;
    clean.at(`${base}.json`);
    const lose = (what: string, why: MissingWhy, count?: number) => missing.push({ item: okr.logical_id, what, why, ...(count ? { count } : {}) });
    const words = has("text") ? i.texts.get(okr.id) : undefined;
    if (!words) lose("text", has("text") ? "unreadable" : "not_selected");
    const title = words ? clean.text(words.objective) : `Goal ${okr.logical_id.slice(0, 8)}`;
    if (!row.executions.value) lose("runs", "unreadable");
    if (!row.observations.value) lose("measurements", "unreadable");
    const reviews = i.reviews.get(okr.id);
    if (!has("results")) {
      if (reviews?.length || reviews === null) lose("results", "not_selected", reviews?.length);
    } else if (reviews === null) lose("results", "unreadable");
    const report = i.reports.get(okr.id);
    const mine = (report?.requests ?? []).filter((r) => r.okrId === okr.id);
    const ids = new Set(mine.map((r) => r.id));
    const receipts = (report?.receipts ?? []).filter((r) => ids.has(r.request));
    const artifacts = [...new Map(receipts.flatMap((r) => r.files ?? []).map((f) => [f.path, f])).values()];
    const handoffs = i.handoffs.get(okr.id) ?? [];
    if (!has("notes")) {
      if (receipts.length || handoffs.length) lose("notes", "not_selected");
    } else {
      if (okr.state !== 0 && !report) lose("notes", "not_here");
      // Files the Agent names stay where it worked; here is only their list.
      if (artifacts.length) lose("artifacts", "original_host", artifacts.length);
    }
    const runs = [...new Map((row.executions.value ?? []).map((e) => [e.run.id, e])).values()];
    const unfinished = okr.state < 3;
    const unknown = runs.filter((e) => e.run.state === 4).map((e) => e.run.id);
    const data = clean.value({
      schema: GOAL_SCHEMA,
      organization: org.objectId,
      id: okr.id,
      logicalId: okr.logical_id,
      project: keyFor(row, i.snapshot),
      state: STATE[okr.state] ?? "unknown",
      version: String(okr.version),
      agreementVersion: String(okr.agreement_version),
      objective: words?.objective ?? null,
      keyResults: okr.metrics.map((m, k) => ({ title: words?.krTitles[k] ?? null, baseline: String(m.baseline), target: String(m.target), current: m.current === null ? null : String(m.current), verifiedByPerson: m.verified })),
      activatedAt: iso(okr.activated_at_ms),
      acceptedAt: iso(okr.accepted_at_ms),
      runs: runs.map((e) => ({ id: e.run.id, state: RUN[e.run.state] ?? "unknown", updatedAt: iso(e.run.updated_at_ms), settled: e.claim.settled })),
      decisions: has("results") ? (reviews ?? []).map((r) => ({ at: iso(r.atMs), decision: r.decision.decision, recordId: r.recordId, revision: r.revision, returned: r.decision.returned, note: r.decision.note, items: r.decision.items, report: r.decision.report })) : null,
      receipts: has("notes") ? receipts.map((r) => ({ at: iso(r.atMs), claimedByAgent: true, state: r.state, note: r.note, files: r.files })) : null,
      handoffs: has("notes") ? handoffs : null,
      continue: unfinished ? { needs: ["identity_recovery", "current_chain_state", "new_assignment_and_signature"], checkFirst: unknown, doNotRepeat: unknown.length > 0 } : null,
    }) as Record<string, any>;
    text.set(`${base}.json`, `${JSON.stringify(data, null, 2)}\n`);
    clean.at(`${base}.md`);
    text.set(
      `${base}.md`,
      [
        `# ${one(title)}`,
        "",
        `状态 / State: ${data.state} · 约定 / Agreement v${data.agreementVersion} · ${data.activatedAt ?? "—"} → ${data.acceptedAt ?? "—"}`,
        "",
        "## 关键结果 / Key results",
        list(data.keyResults.map((k: any, x: number) => `${k.title ?? `KR${x + 1}`}: ${k.baseline} → ${k.target}, ${k.current ?? "未测量 / not measured"}${k.verifiedByPerson ? " · 人工已验 / verified by a person" : ""}`)),
        "",
        "## 执行 / Runs",
        row.executions.value ? list(data.runs.map((r: any) => `${r.updatedAt ?? "—"} · ${r.state} · ${r.id}`)) : "- 没有读到 / not read",
        "",
        "## 验收决定 / Decisions",
        data.decisions ? list(data.decisions.map((d: any) => `${d.at} · ${d.decision}${d.note ? ` · ${d.note}` : ""}${d.returned.length ? ` · ${d.returned.map((r: any) => `${r.item}: ${r.reason}`).join("; ")}` : ""}`)) : "- 未选择或没有读到 / not selected or not read",
        "",
        "## Agent 回执（自称）/ Receipts (claimed by the Agent)",
        data.receipts ? list(data.receipts.map((r: any) => `${r.at ?? "—"} · ${r.state} · ${r.note}${r.files?.length ? ` · ${r.files.map((f: any) => f.path).join(", ")}` : ""}`)) : "- 未选择 / not selected",
        "",
        ...(data.handoffs?.length ? ["## 交接 / Handoffs", ...data.handoffs.flatMap((h: any) => [`### ${h.createdAt}`, "已完成 / done:", list(h.checkpoints), "未完成 / open:", list(h.open), "下一步 / next:", list(h.next)]), ""] : []),
        ...(unfinished
          ? ["## 要继续 / To continue", "1. 恢复身份 / recover the identity", "2. 读取链上现状 / read the current state", ...(unknown.length ? [`3. 先核对结果未知的执行，不要重复启动 / first check the runs with an unknown outcome, do not start them again: ${unknown.join(", ")}`] : []), `${unknown.length ? 4 : 3}. 重新分配并签名，旧授权不随包迁移 / assign again and sign; no earlier permission comes with this package`, ""]
          : []),
      ].join("\n"),
    );
    items.push({ type: "goal", id: okr.logical_id, title: one(title).slice(0, 200), state: data.state, files: [`${base}.md`, `${base}.json`] });
  }

  // Methods of the chosen projects, each with its history.
  const fits = (m: Memory) => m.body.projects.some((p) => scope.projects.includes(p));
  if (i.memories === null) missing.push({ item: "methods", what: "experience", why: "unreadable" });
  const byId = new Map<string, Memory[]>();
  for (const m of i.memories ?? []) byId.set(m.body.id, [...(byId.get(m.body.id) ?? []), m]);
  const methods = [...byId.values()].map((v) => [...v].sort((a, b) => Number(BigInt(b.revision) - BigInt(a.revision)))).filter((v) => fits(v[0]));
  if (!has("experience")) {
    if (methods.length) missing.push({ item: "methods", what: "experience", why: "not_selected", count: methods.length });
  } else
    for (const versions of methods) {
      const path = `experience/${versions[0].body.id}`;
      clean.at(`${path}.json`);
      // Another project's name or goal does not leave with a shared method.
      const body = clean.value({
        organization: org.objectId,
        id: versions[0].body.id,
        versions: versions.filter(fits).map((m) => ({
          revision: m.revision,
          recordId: m.recordId,
          at: iso(m.atMs),
          state: m.body.state,
          ...Object.fromEntries(TEXT_FIELDS.map((k) => [k, m.body[k]])),
          projects: m.body.projects.filter((p) => scope.projects.includes(p)),
          fit: m.body.fit,
          change: m.body.change,
          source: m.body.sources.map((s) => (s.kind === "shared" ? { kind: "shared" } : chosen.has(s.okrId) ? { kind: s.kind, goal: s.okrId, recordId: s.recordId, revision: s.revision, reportHash: s.reportHash } : { kind: s.kind, goal: null })),
        })),
      }) as any;
      const now = body.versions[0];
      text.set(`${path}.json`, `${JSON.stringify(body, null, 2)}\n`);
      text.set(
        `${path}.md`,
        [`# ${one(now.title)}`, "", `状态 / State: ${now.state} · v${now.revision} · ${now.at}`, "", "这是建议，不是证据或许可。/ Advice, not evidence or a permission.", "", `- 适用 / When: ${one(now.when)}`, `- 做法 / Do: ${one(now.action)}`, `- 不适用 / Except: ${one(now.except) || "—"}`, `- 复核 / Recheck: ${one(now.recheck)}`, `- 来源 / Source: ${now.source.map((s: any) => (s.kind === "shared" ? "另一个项目 / another project" : s.goal ?? "不在本包 / not in this package")).join(", ")}`, "", "## 历史 / History", list(body.versions.map((v: any) => `v${v.revision} · ${v.at} · ${v.change.kind}${v.change.reason ? ` · ${v.change.reason}` : ""}`)), ""].join("\n"),
      );
      items.push({ type: "method", id: body.id, title: one(now.title).slice(0, 200), state: now.state, files: [`${path}.md`, `${path}.json`] });
    }

  // Organization memory: what came from a chosen goal, and what came from no
  // goal when goals without a project are chosen.
  if (i.organizationNotes === null) missing.push({ item: "organization", what: "memory", why: "unreadable" });
  const noteVersions = new Map<string, Note[]>();
  for (const n of i.organizationNotes ?? []) noteVersions.set(n.body.id, [...(noteVersions.get(n.body.id) ?? []), n]);
  const kept = [...noteVersions.values()]
    .map((v) => [...v].sort((a, b) => Number(BigInt(b.revision) - BigInt(a.revision))))
    .filter(([now]) => now.body.sources.some((s) => ("okrId" in s ? chosen.has(s.okrId) : scope.projects.includes(UNASSIGNED))));
  if (!has("memory")) {
    if (kept.length) missing.push({ item: "organization", what: "memory", why: "not_selected", count: kept.length });
  } else
    for (const versions of kept) {
      const path = `memory/${versions[0].body.id}`;
      clean.at(`${path}.json`);
      const body = clean.value({
        organization: org.objectId,
        id: versions[0].body.id,
        type: versions[0].body.type,
        versions: versions.map((n) => ({
          revision: n.revision,
          recordId: n.recordId,
          at: iso(n.atMs),
          writer: n.writerHuman,
          state: n.body.state,
          title: n.body.title,
          text: n.body.text,
          change: n.body.change,
          // A goal outside this package is not named in it.
          sources: n.body.sources.map((s) => ("okrId" in s && !chosen.has(s.okrId) ? { kind: s.kind, okrId: null } : s)),
        })),
      }) as any;
      const now = body.versions[0];
      text.set(`${path}.json`, `${JSON.stringify(body, null, 2)}\n`);
      clean.at(`${path}.md`);
      text.set(
        `${path}.md`,
        [`# ${one(now.title)}`, "", `类型 / Kind: ${body.type} · 状态 / State: ${now.state} · v${now.revision} · ${now.at}`, "", now.text, "", `来源 / Source: ${now.sources.map((s: any) => (s.kind === "person" ? "由人写下 / written by a person" : s.okrId ?? "不在本包 / not in this package")).join(", ")}`, "", "## 历史 / History", list(body.versions.map((v: any) => `v${v.revision} · ${v.at} · ${v.change.kind}${v.change.reason ? ` · ${v.change.reason}` : ""}`)), ""].join("\n"),
      );
      items.push({ type: "memory", id: body.id, title: one(now.title).slice(0, 200), state: now.state, files: [`${path}.md`, `${path}.json`] });
    }

  const bodies = goals.some((g) => has("text") && i.texts.has(g.okr.id)) || items.some((x) => x.type !== "goal") || (has("results") && goals.some((g) => i.reviews.get(g.okr.id)?.length)) || (has("notes") && goals.some((g) => i.reports.get(g.okr.id)?.receipts.length));
  const completeness: Manifest["completeness"] = !bodies ? "index_only" : missing.length ? "selection_with_gaps" : "selection_complete";
  const LABEL = { index_only: "只有索引，没有正文 / an index without contents", selection_with_gaps: "所选内容，有缺失，见下 / your selection, with the gaps listed below", selection_complete: "所选内容齐全 / everything you selected" };
  const WHY: Record<MissingWhy, string> = { not_selected: "导出时未选择 / not selected", unreadable: "导出时读不到 / could not be read", original_host: "仍在原主机 / still on the original host", no_date: "没有日期，不在所选时间内 / undated, outside the chosen time", not_here: "不在导出的这台设备上 / not on the exporting device" };
  clean.at("README.md");
  const orgName = clean.text(org.name);
  text.set(
    "README.md",
    [
      `# ${one(orgName)}`,
      "",
      `导出时间 / Exported: ${new Date(i.nowMs).toISOString()}`,
      `内容 / Contents: ${LABEL[completeness]}`,
      "这不是完整备份，也不含密钥、恢复码或授权。/ This is not a full backup. It holds no key, recovery code or permission.",
      "",
      "## 目录 / Contents",
      list(items.map((x) => `[${x.title.replace(/[[\]]/g, "")}](${x.files[0]}) · ${x.state}`)),
      "",
      "## 缺少 / Missing",
      list(missing.map((m) => `${m.item} · ${m.what}${m.count ? ` × ${m.count}` : ""} · ${WHY[m.why]}`)),
      "",
      "## 能做什么 / What works where",
      "- 离线 / Offline: 阅读本包全部文件，用检查工具核对完整性 / read every file here and check its integrity",
      "- 联网并恢复身份后 / Online, with your identity recovered: 重建组织、目标与验收记录，重新授权后继续 / rebuild the organization, goals and decisions, then assign again to continue",
      "- 需要原主机 / Needs the original host: Agent 写出的文件、完整日志与会话 / files the Agent wrote, full logs and sessions",
      "",
      "完整性通过只说明文件未变，不说明成果正确。/ A passed integrity check says that files are unchanged, not that the work is right.",
      "",
    ].join("\n"),
  );
  const files = [...text].map(([path, s]) => ({ path, data: new TextEncoder().encode(s) }));
  const manifest: Manifest = {
    schema: EXPORT_SCHEMA,
    createdAt: new Date(i.nowMs).toISOString(),
    organization: { id: org.objectId, name: orgName, network: i.network, chainId: i.chainId, syncedAt: new Date(i.snapshot.loadedAtMs).toISOString() },
    scope: { projects: scope.projects.map((key) => ({ key, name: clean.text(i.projectNames.get(key) ?? key) })), from: iso(scope.fromMs ?? 0), to: iso(scope.toMs ?? 0), parts: PARTS.filter(has) },
    completeness,
    isBackup: false,
    items,
    missing,
    redacted: clean.rows(),
    containsPrivateText: clean.keptPrivate(),
    boundaries: { offline: ["files_in_this_package"], network: ["organization_records", "goal_state", "decisions", "methods", "memory"], originalHost: ["agent_files", "full_logs", "agent_sessions"] },
    neverIncluded: ["private_keys", "recovery_codes", "model_keys", "sessions", "grants_and_approvals"],
    files: await Promise.all(files.map(async (f) => ({ path: f.path, bytes: f.data.length, sha256: await sha256(f.data) }))),
  };
  const data = new TextEncoder().encode(`${JSON.stringify(manifest, null, 2)}\n`);
  return { manifest, files: [{ path: "manifest.json", data }, ...files], fingerprint: await sha256(data) };
}

// ---- The file itself ----

const MAGIC = new TextEncoder().encode("FMX1");
const ROUNDS = 600_000;
export const PASSPHRASE_MIN = 12;
async function keyOf(passphrase: string, salt: Uint8Array) {
  const raw = await crypto.subtle.importKey("raw", new TextEncoder().encode(passphrase.normalize("NFKC")), "PBKDF2", false, ["deriveKey"]);
  return crypto.subtle.deriveKey({ name: "PBKDF2", hash: "SHA-256", salt: salt as BufferSource, iterations: ROUNDS }, raw, { name: "AES-GCM", length: 256 }, false, ["encrypt", "decrypt"]);
}
/** Text kept as it is leaves only behind a passphrase. */
export async function packageFile(p: Package, passphrase: string | null): Promise<{ name: string; data: Uint8Array }> {
  const name = `fractalmind-work-${p.manifest.createdAt.slice(0, 10)}-${p.fingerprint.slice(0, 8)}`;
  const plain = zip(p.files);
  if (passphrase === null) {
    if (p.manifest.containsPrivateText) throw new Error("passphrase_needed");
    return { name: `${name}.zip`, data: plain };
  }
  if (passphrase.length < PASSPHRASE_MIN) throw new Error("passphrase_short");
  const salt = crypto.getRandomValues(new Uint8Array(16)),
    iv = crypto.getRandomValues(new Uint8Array(12));
  const body = new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv, additionalData: MAGIC }, await keyOf(passphrase, salt), plain as BufferSource));
  const data = new Uint8Array(32 + body.length);
  data.set(MAGIC);
  data.set(salt, 4);
  data.set(iv, 20);
  data.set(body, 32);
  return { name: `${name}.fmx`, data };
}
export const isProtected = (data: Uint8Array) => MAGIC.every((b, n) => data[n] === b);

export type Problem = { code: "cut_short" | "not_a_package" | "wrong_passphrase" | "newer_version" | "missing_file" | "changed_file" | "extra_file" | "other_organization"; path?: string };
export type Opened = { manifest: Manifest | null; fingerprint: string | null; goals: Record<string, any>[]; problems: Problem[] };
/** Checks a package file. The contents are data: nothing in it is followed. */
export async function openPackage(data: Uint8Array, passphrase: string | null): Promise<Opened> {
  const fail = (code: Problem["code"]): Opened => ({ manifest: null, fingerprint: null, goals: [], problems: [{ code }] });
  let plain = data;
  if (isProtected(data)) {
    try {
      plain = new Uint8Array(await crypto.subtle.decrypt({ name: "AES-GCM", iv: data.slice(20, 32) as BufferSource, additionalData: MAGIC }, await keyOf(passphrase ?? "", data.slice(4, 20)), data.slice(32) as BufferSource));
    } catch {
      return fail("wrong_passphrase");
    }
  }
  let files: ZipFile[];
  try {
    files = unzip(plain);
  } catch (e) {
    return fail((e as ZipError).code === "cut_short" ? "cut_short" : "not_a_package");
  }
  const held = new Map(files.map((f) => [f.path, f.data]));
  const raw = held.get("manifest.json");
  let manifest: Manifest;
  try {
    manifest = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(raw));
    if (typeof manifest.schema !== "string" || !manifest.schema.startsWith("fractalmind.work-export.")) throw new Error();
    if (manifest.schema !== EXPORT_SCHEMA) return fail("newer_version");
    if (!Array.isArray(manifest.files) || !Array.isArray(manifest.items) || !Array.isArray(manifest.missing) || typeof manifest.organization?.id !== "string") throw new Error();
  } catch {
    return fail("not_a_package");
  }
  const problems: Problem[] = [],
    goals: Record<string, any>[] = [];
  const listed = new Set(["manifest.json", ...manifest.files.map((f) => f.path)]);
  for (const f of manifest.files) {
    const d = held.get(f.path);
    if (!d) problems.push({ code: "missing_file", path: String(f.path) });
    else if (d.length !== f.bytes || (await sha256(d)) !== f.sha256) problems.push({ code: "changed_file", path: f.path });
    else if (f.path.endsWith(".json")) {
      let v: any = null;
      try {
        v = JSON.parse(new TextDecoder().decode(d));
      } catch {
        // Said below to be of no organization.
      }
      if (v?.organization !== manifest.organization.id) problems.push({ code: "other_organization", path: f.path });
      else if (v.schema === GOAL_SCHEMA) goals.push(v);
    }
  }
  for (const path of held.keys()) if (!listed.has(path)) problems.push({ code: "extra_file", path });
  return { manifest, fingerprint: await sha256(raw!), goals, problems };
}

// ---- Going on elsewhere ----

export type NextStep = "check_run" | "wait_for_run" | "assign_again" | "signature" | "continue" | "finished" | "not_found" | "unknown";
export type Resumed = { id: string; title: string; then: string; now: string | null; moved: boolean; next: NextStep };
/** What the chain says today about the unfinished goals of a package. The
 * package decides nothing: it only says which goals to look for. */
export function resume(opened: Pick<Opened, "manifest" | "goals">, snapshot: OrganizationSnapshot, network: string, canRun: (row: OkrSnapshot) => boolean | null): { ok: false; why: "other_organization" | "other_network" } | { ok: true; rows: Resumed[] } {
  const m = opened.manifest!;
  if (m.organization.network !== network) return { ok: false, why: "other_network" };
  if (m.organization.id !== snapshot.organization.objectId) return { ok: false, why: "other_organization" };
  return {
    ok: true,
    rows: opened.goals
      .filter((g) => g.continue)
      .map((g): Resumed => {
        const title = typeof g.objective === "string" ? g.objective.slice(0, 200) : `${g.logicalId}`;
        const row = snapshot.okrs.value?.find((r) => r.okr.id === g.id);
        const base = { id: String(g.id), title, then: String(g.state) };
        if (!row) return { ...base, now: null, moved: false, next: snapshot.okrs.value ? "not_found" : "unknown" };
        const moved = String(row.okr.version) !== g.version;
        const now = STATE[row.okr.state] ?? "unknown";
        const open = row.executions.value?.filter((e) => !e.claim.settled || e.run.state === 4);
        const able = canRun(row);
        const next: NextStep =
          row.okr.state >= 3 ? "finished" : !open ? "unknown" : open.some((e) => e.run.state === 4) ? "check_run" : open.length ? "wait_for_run" : row.okr.state === 0 ? "assign_again" : row.okr.state === 2 ? "signature" : able === null ? "unknown" : able ? "continue" : "assign_again";
        return { ...base, now, moved, next };
      }),
  };
}
