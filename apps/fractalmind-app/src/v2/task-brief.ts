// App v2 (#154): a task written as a link and a sentence. It becomes an
// editable candidate in the New OKR form, kept on this device until a person
// confirms it. Diagnosing a GitHub PR is the first template: goal, criteria,
// scope, project and source are the form's own fields, and the PR, commit and
// checks are only this template's inputs. Nothing here signs, reads a
// repository or grants anything.
import type { OkrSnapshot } from "../domain";
import type { Form } from "./pages/OkrNew";

export type PullRequest = { owner: string; repo: string; number: number };
export type Check = { name: string; failed: boolean };
/** What was read from GitHub. null on a brief: nothing was read. */
export type PrReading = { state: "no_access" } | { state: "ok"; headSha: string; checks: Check[] };
export type Brief = {
  template: "github-pr-diagnosis";
  organizationId: string;
  /** A project key, null for deliberately unassigned, undefined: not chosen. */
  project?: string | null;
  request: string;
  pr: PullRequest;
  /** A second goal for the same PR is always a person's choice. */
  attempt: number;
  reading: PrReading | null;
  /** The checks to look into, by name. */
  checks: string[];
};
export type BriefForm = Form & { brief: Brief };
export const isBrief = (f: Form): f is BriefForm => !!f.brief;

export const MAX_REQUEST_BYTES = 240;
const bytes = (s: string) => new TextEncoder().encode(s).length;
export const prName = (p: PullRequest) => `${p.owner}/${p.repo}#${p.number}`;
export const prUrl = (p: PullRequest) => `https://github.com/${p.owner}/${p.repo}/pull/${p.number}`;

const LINK = /https:\/\/github\.com\/([A-Za-z0-9](?:[A-Za-z0-9-]{0,38}))\/([A-Za-z0-9._-]{1,100})\/pull\/([1-9][0-9]{0,8})(?![0-9])(?:[/?#][^\s，。；、]*)?/g;
/** One PR link and a sentence, in either order. */
export function parseQuickTask(text: string): { pr: PullRequest; request: string } | { error: "no_link" | "several_links" | "no_request" | "too_long" } {
  const links = [...text.matchAll(LINK)].filter((m) => m[2] !== "." && m[2] !== "..");
  if (!links.length) return { error: "no_link" };
  const prs = links.map((m) => ({ owner: m[1], repo: m[2], number: Number(m[3]) }));
  if (new Set(prs.map((p) => prName(p).toLowerCase())).size > 1) return { error: "several_links" };
  const request = text
    .replace(LINK, " ")
    .replace(/\s+/g, " ")
    .replace(/^[\s，。；、,.;:：]+|[\s，。；、,;:：]+$/g, "")
    .trim();
  if (!request) return { error: "no_request" };
  return bytes(request) > MAX_REQUEST_BYTES ? { error: "too_long" } : { pr: prs[0], request };
}

/** The goal ID follows from the source, so the same PR opened twice is the
 * same candidate and, once signed, the same goal. */
export async function briefId(organizationId: string, pr: PullRequest, attempt = 1) {
  const input = JSON.stringify(["fractalmind.brief.v1", organizationId, "github-pr-diagnosis", prName(pr).toLowerCase(), attempt]);
  const d = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(input))).slice(0, 16);
  d[6] = (d[6] & 0x0f) | 0x80;
  d[8] = (d[8] & 0x3f) | 0x80;
  const h = [...d].map((b) => b.toString(16).padStart(2, "0")).join("");
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

type Translate = (zh: string, en: string) => string;
/** The fields the template writes. A diagnosis never asks for more than
 * reading, whatever the sentence says. */
function template(b: Brief, t: Translate) {
  const sha = b.reading?.state === "ok" ? b.reading.headSha.slice(0, 12) : null;
  const names = b.checks.join(t("、", ", "));
  return {
    objective: t(`诊断 ${prUrl(b.pr)}：${b.request}`, `Diagnose ${prUrl(b.pr)}: ${b.request}`),
    criteria: [
      t(
        `定位至少 1 个失败点，写明提交${sha ? ` ${sha}` : ""}、检查${names ? `（${names}）` : ""}和失败的步骤、文件或测试`,
        `Locate at least 1 failure point, naming the commit${sha ? ` ${sha}` : ""}, the check${names ? ` (${names})` : ""} and the failing step, file or test`,
      ),
      t("每条结论附原始依据（检查运行、日志行或文件位置），可以回到原处核对", "Every conclusion cites its original evidence (check run, log line or file location) so it can be re-checked"),
      t("没有证实的原因单独列出，并标明“未证实”", "Unproven causes are listed separately and marked “unproven”"),
    ],
    extraProhibited: [
      t("修改、提交或推送代码", "Changing, committing or pushing code"),
      t("合并、关闭或评论 PR，重跑检查", "Merging, closing or commenting on the PR, or re-running checks"),
    ],
  };
}
export function newBrief(base: Form, id: string, brief: Brief, t: Translate): BriefForm {
  const w = template(brief, t);
  return {
    ...base,
    ...w,
    logicalId: id,
    brief,
    step: 0,
    days: "1",
    deadlineMs: undefined,
    agentId: "",
    krs: [{ title: t("有原始依据的失败点", "Failure points with original evidence"), baseline: "0", target: "1", unit: t("个", "points"), weight: "1", verify: "user" }],
    maxCalls: "100",
    paths: ".",
    escalate: base.escalate.map(() => true),
    readOnly: true,
    importedFrom: undefined,
  };
}
/** Changes the template's inputs. Text a person edited stays as they left it;
 * text still as the template wrote it follows. */
export function updateBrief(f: BriefForm, patch: Partial<Brief>, t: Translate): BriefForm {
  const brief = { ...f.brief, ...patch };
  const before = template(f.brief, t),
    after = template(brief, t);
  return {
    ...f,
    brief,
    objective: f.objective === before.objective ? after.objective : f.objective,
    criteria: f.criteria.map((c, i) => (c === before.criteria[i] ? after.criteria[i] : c)),
  };
}
/** Moving to another project keeps the link and the sentence only. What was
 * read, chosen or allowed for the old project does not come along. */
export function moveBrief(f: BriefForm, project: string | null, base: Form, t: Translate): BriefForm {
  if (f.brief.project === project) return f;
  const brief: Brief = { ...f.brief, project, reading: null, checks: [] };
  // The first choice is not a move: nothing belonged to a project yet.
  return f.brief.project === undefined ? { ...f, brief: { ...f.brief, project } } : newBrief(base, f.logicalId, brief, t);
}
/** Takes in what was read. A new commit makes earlier choices out of date. */
export function applyReading(f: BriefForm, reading: PrReading, t: Translate): { form: BriefForm; newCommit: boolean } {
  const old = f.brief.reading;
  const newCommit = old?.state === "ok" && reading.state === "ok" && old.headSha !== reading.headSha;
  const failing = reading.state === "ok" ? reading.checks.filter((c) => c.failed).map((c) => c.name) : [];
  const kept = newCommit ? [] : f.brief.checks.filter((c) => reading.state !== "ok" || failing.includes(c));
  return { form: updateBrief(f, { reading, checks: failing.length === 1 ? failing : kept }, t), newCommit };
}

export type Gap = "project" | "no_access" | "no_failures" | "choose_check" | "name_check";
/** What keeps this a candidate. Each has a next step on the card. */
export function briefGaps(b: Brief): Gap[] {
  const gaps: Gap[] = [];
  if (b.project === undefined) gaps.push("project");
  if (b.reading?.state === "no_access") gaps.push("no_access");
  else if (b.reading?.state === "ok" && !b.reading.checks.some((c) => c.failed)) gaps.push("no_failures");
  else if (!b.checks.some((c) => c.trim())) gaps.push(b.reading ? "choose_check" : "name_check");
  return gaps;
}
/** The goal this candidate became, if it was already signed. */
export const signedGoal = (okrs: OkrSnapshot[] | null | undefined, logicalId: string) =>
  okrs?.find((r) => r.okr.logical_id === logicalId || r.okr.logical_id === `sample-${logicalId}`) ?? null;

/** The next number for a second goal from the same PR. */
export async function nextAttempt(okrs: OkrSnapshot[] | null | undefined, organizationId: string, pr: PullRequest) {
  let n = 1;
  while (signedGoal(okrs, await briefId(organizationId, pr, n))) n += 1;
  return n;
}

// Candidates live on this device, apart by organization.
type Store = Pick<Storage, "getItem" | "setItem" | "removeItem"> & { readonly length: number; key(i: number): string | null };
const PREFIX = "fractalmind.v2.brief.v1.";
const keyOf = (organizationId: string, id: string) => `${PREFIX}${organizationId}.${id}`;
function read(store: Store, key: string): BriefForm | null {
  try {
    const f = JSON.parse(store.getItem(key) ?? "null") as BriefForm | null;
    return f && f.brief?.template === "github-pr-diagnosis" && key === keyOf(f.brief.organizationId, f.logicalId) && Array.isArray(f.krs) && Array.isArray(f.criteria) ? f : null;
  } catch {
    return null;
  }
}
/** null where the browser keeps nothing: then there are no candidates. */
const device = (): Store | null => {
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
};
export function loadBrief(organizationId: string, id: string, store = device()) {
  return store && read(store, keyOf(organizationId, id));
}
export function saveBrief(f: BriefForm, store: Store = localStorage) {
  store.setItem(keyOf(f.brief.organizationId, f.logicalId), JSON.stringify(f));
}
export const dropBrief = (f: BriefForm, store: Store = localStorage) => store.removeItem(keyOf(f.brief.organizationId, f.logicalId));
export function listBriefs(organizationId: string, store = device()): BriefForm[] {
  const out: BriefForm[] = [];
  for (let i = 0; store && i < store.length; i++) {
    const key = store.key(i);
    const f = key?.startsWith(`${PREFIX}${organizationId}.`) ? read(store, key) : null;
    if (f) out.push(f);
  }
  return out.sort((a, b) => prName(a.brief.pr).localeCompare(prName(b.brief.pr)) || a.brief.attempt - b.brief.attempt);
}
/** Opens the candidate of this PR, or starts it. An existing one is left as
 * it is, including the project it was given. */
export async function openBrief(
  input: { organizationId: string; project?: string | null; pr: PullRequest; request: string; attempt?: number },
  base: Form,
  t: Translate,
  store: Store = localStorage,
): Promise<{ id: string; existed: boolean }> {
  const attempt = input.attempt ?? 1;
  const id = await briefId(input.organizationId, input.pr, attempt);
  if (loadBrief(input.organizationId, id, store)) return { id, existed: true };
  const brief: Brief = { template: "github-pr-diagnosis", organizationId: input.organizationId, project: input.project, request: input.request, pr: input.pr, attempt, reading: null, checks: [] };
  saveBrief(newBrief(base, id, brief, t), store);
  return { id, existed: false };
}
