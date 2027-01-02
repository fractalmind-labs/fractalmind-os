// Methods a person confirmed after accepting work (#172), and the record they
// are kept in (#50). One memory is one encrypted record whose revisions are
// edits. It is advice for later work in the projects it names: never
// evidence, an approval or a permission. Nothing here authorizes an action.
import type { Review } from "./diagnosis-review";
import { goalPullRequest } from "./ci-report";
import { withoutSecrets } from "./handoff";
import type { LedgerEntry, LedgerHistory } from "./record-ledger";

export const MEMORY_SCHEMA = "fractalmind.memory.v1";
export const MEMORY_PREFIX = "memory-";
export const memoryLogicalId = (id: string) => `${MEMORY_PREFIX}${id}`;
/** After this, a method is offered only when a person looks at it again. */
export const REVIEW_AFTER_MS = 90 * 24 * 3600_000;
const ID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

export type MemoryText = {
  title: string;
  /** When it applies. */
  when: string;
  action: string;
  /** When it does not. */
  except: string;
  /** How to tell that it worked. */
  recheck: string;
};
export const TEXT_FIELDS = ["title", "when", "action", "except", "recheck"] as const;
export type MemorySource =
  | { kind: "diagnosis"; okrId: string; agreementVersion: string; recordId: string; revision: string; reportHash: string }
  /** Copied from another project by a person. Its source work is not named. */
  | { kind: "shared"; memoryId: string; revision: string };
export type MemoryState = "active" | "disabled" | "archived";
export type MemoryChange = { kind: "created" | "revised" | "disabled" | "enabled" | "archived" | "restored"; reason: string; fromRevision: string | null };
export type MemoryBody = MemoryText & {
  schema: typeof MEMORY_SCHEMA;
  id: string;
  type: "method";
  state: MemoryState;
  /** Project keys. Empty would be everywhere, which is refused. */
  projects: string[];
  /** What the next task must be for this to fit. */
  fit: { kind: "github-ci-diagnosis"; repository: string | null };
  sources: MemorySource[];
  change: MemoryChange;
  reviewByMs: number;
};
export type Memory = { revision: string; recordId: string; atMs: number; writerHuman: string; body: MemoryBody };

// ---- Before saving ----

export type Leak = "secret" | "commit" | "link" | "number" | "person" | "path";
const LEAKS: [Leak, RegExp][] = [
  ["commit", /\b(?=[0-9a-f]*[0-9])(?=[0-9a-f]*[a-f])[0-9a-f]{7,64}\b/i],
  ["link", /\bhttps?:\/\/|\bgithub\.com\//i],
  // Run, job and pull request numbers are the old case, not the method.
  ["number", /#\d+|\b\d{6,}\b/],
  ["person", /[\w.+-]+@[\w-]+\.[a-z]{2,}/i],
  ["path", /(?:^|[\s"'(])(?:\/(?:Users|home|root|private)\/|[A-Z]:\\)/],
];
/** What must go before a method can be kept: it would tie the method to the
 * old case, or carry something private into later work. */
export function leaks(text: MemoryText): { field: keyof MemoryText; leak: Leak }[] {
  const out: { field: keyof MemoryText; leak: Leak }[] = [];
  for (const field of TEXT_FIELDS) {
    if (withoutSecrets(text[field]) !== text[field]) out.push({ field, leak: "secret" });
    for (const [leak, pattern] of LEAKS) if (pattern.test(text[field])) out.push({ field, leak });
  }
  return out;
}
export const TEXT_LIMIT = 1000;
export const complete = (t: MemoryText) => (["title", "when", "action", "recheck"] as const).every((k) => t[k].trim()) && TEXT_FIELDS.every((k) => t[k].length <= TEXT_LIMIT);
const trimmed = (t: MemoryText): MemoryText => Object.fromEntries(TEXT_FIELDS.map((k) => [k, t[k].trim()])) as MemoryText;

type T = (zh: string, en: string) => string;
/** Suggestions from one decision. Only an accepted report gives any, and
 * only from what its records show. Never the answer itself: no job, commit,
 * file or log line of the old case. A suggestion is nothing until saved. */
export function candidates(review: Review, t: T): MemoryText[] {
  if (review.decision.decision !== "accepted") return [];
  const raw = review.decision.report as { summary_jobs?: unknown; identity?: { checked_relation?: unknown; latest_attempt?: unknown }; possible_causes?: { kind?: unknown }[] };
  const out: MemoryText[] = [];
  const failing = t("一次 GitHub Actions 检查失败，需要找出失败点", "A GitHub Actions check failed and its failure point is needed");
  if (Array.isArray(raw.summary_jobs) && raw.summary_jobs.length)
    out.push({
      title: t("先排除只做汇总的作业", "Rule out summary jobs first"),
      when: t(`${failing}，且同时有几个作业失败`, `${failing}, and several jobs failed together`),
      action: t(
        "按结束时间排列失败的作业，跳过最后那个只检查别人结果的作业，从最早结束的开始看。",
        "Order the failed jobs by when they ended, skip a last one that only checks the others' results, and start with the earliest.",
      ),
      except: t("只有一个作业失败时不适用。", "Not when a single job failed."),
      recheck: t("选中的作业自己有失败的步骤，且该步骤的日志说明了什么失败。", "The chosen job has a failing step of its own whose log says what failed."),
    });
  if (raw.identity?.checked_relation === "merge_of_run_head")
    out.push({
      title: t("以日志里的受检提交为准", "Go by the commit named in the log"),
      when: t("检查由 PR 触发", "The check was triggered by a pull request"),
      action: t(
        "从检出步骤的日志读出实际受检的提交。它常是分支与基线的临时合并，复现时用它，不用分支提交。",
        "Read the checked-out commit from the checkout step's log. It is often a temporary merge of the branch and its base; reproduce on that one, not on the branch commit.",
      ),
      except: t("由推送触发的检查直接检查该提交。", "A check triggered by a push tests that commit itself."),
      recheck: t("报告同时写明分支提交与受检提交，以及两者的关系。", "The report names both commits and how they relate."),
    });
  if (raw.possible_causes?.some((c) => c?.kind === "test_failure"))
    out.push({
      title: t("从第一个失败的测试读起", "Read from the first failing test"),
      when: t(`${failing}，且失败的步骤运行测试`, `${failing}, and the failing step runs tests`),
      action: t(
        "在日志中找到第一个失败标记，记下测试名和它旁边的断言行。末尾的退出码只说明失败，不说明原因。",
        "Find the first failure mark in the log and note the test name and the assertion next to it. The exit code at the end only says that it failed.",
      ),
      except: t("编译、依赖安装或超时导致的失败没有断言行。", "Failures of compiling, installing or a time limit have no assertion."),
      recheck: t("测试名和断言行都有日志行号，原因仍标为未证实。", "Test name and assertion carry log line numbers; the cause is still marked unproven."),
    });
  if (!out.length)
    out.push({
      title: t("每条结论都带日志行号", "Give every conclusion its log line"),
      when: failing,
      action: t("写明作业、步骤和日志行号，再写可能原因；没有日志行支持的说法列为待核验。", "Name the job, step and log lines first, then possible causes; list anything without a log line as still to verify."),
      except: "",
      recheck: t("别人能按行号在原日志里找到同样的内容。", "Someone else finds the same text at those lines."),
    });
  return out;
}

export function newMemory(input: { id: string; text: MemoryText; review: Review; project: string; nowMs: number }): MemoryBody {
  const b = input.review.decision.binding;
  if (input.review.decision.decision !== "accepted") throw new Error("not_accepted");
  return check({
    schema: MEMORY_SCHEMA,
    id: input.id,
    type: "method",
    state: "active",
    ...trimmed(input.text),
    projects: [input.project],
    fit: { kind: "github-ci-diagnosis", repository: b.repository },
    sources: [{ kind: "diagnosis", okrId: b.okrId, agreementVersion: b.agreementVersion, recordId: input.review.recordId, revision: input.review.revision, reportHash: b.reportHash }],
    change: { kind: "created", reason: "", fromRevision: null },
    reviewByMs: input.nowMs + REVIEW_AFTER_MS,
  });
}
/** A copy for other projects of the same organization, made field by field by
 * a person. The copy does not say which goal or repository it came from. */
export function shareMemory(input: { id: string; from: Memory; fields: (keyof MemoryText)[]; projects: string[]; nowMs: number }): MemoryBody {
  const m = input.from.body;
  const org = m.projects[0].split("/")[0];
  if (m.state !== "active" || input.projects.some((p) => m.projects.includes(p) || p.split("/")[0] !== org)) throw new Error("invalid_memory");
  const text = Object.fromEntries(TEXT_FIELDS.map((k) => [k, input.fields.includes(k) ? m[k] : ""])) as MemoryText;
  return check({
    ...m,
    ...text,
    id: input.id,
    projects: [...input.projects],
    fit: { ...m.fit, repository: null },
    sources: [{ kind: "shared", memoryId: m.id, revision: input.from.revision }],
    change: { kind: "created", reason: "", fromRevision: null },
    reviewByMs: input.nowMs + REVIEW_AFTER_MS,
  });
}
const NEXT: Partial<Record<MemoryChange["kind"], MemoryState>> = { disabled: "disabled", enabled: "active", archived: "archived" };
/** The next revision. Text changes only through "revised" and "restored". */
export function changeMemory(input: { now: Memory; kind: Exclude<MemoryChange["kind"], "created">; reason: string; text?: MemoryText; to?: Memory; nowMs: number }): MemoryBody {
  const { now, kind } = input;
  const reason = input.reason.trim();
  if (now.body.state === "archived" && kind !== "restored") throw new Error("archived");
  if (!reason || reason.length > 500) throw new Error("reason_needed");
  const renewed = { reviewByMs: input.nowMs + REVIEW_AFTER_MS };
  if (kind === "restored") {
    // Back to a version that was in use, not to one that was switched off.
    if (!input.to || input.to.body.id !== now.body.id || input.to.body.state !== "active" || BigInt(input.to.revision) >= BigInt(now.revision)) throw new Error("invalid_memory");
    return check({ ...input.to.body, ...renewed, projects: now.body.projects, change: { kind, reason, fromRevision: input.to.revision } });
  }
  if (kind === "revised") {
    if (!input.text) throw new Error("invalid_memory");
    return check({ ...now.body, ...trimmed(input.text), ...renewed, state: "active", change: { kind, reason, fromRevision: now.revision } });
  }
  return check({ ...now.body, ...(kind === "enabled" ? renewed : {}), state: NEXT[kind]!, change: { kind, reason, fromRevision: now.revision } });
}
const PROJECT = /^0x[0-9a-f]{64}\/0x[0-9a-f]{64}\/[0-9a-f]{64}$/;
function check(m: MemoryBody): MemoryBody {
  const orgs = new Set(m.projects.map((p) => p.split("/")[0]));
  if (
    m.schema !== MEMORY_SCHEMA ||
    !ID.test(m.id) ||
    m.type !== "method" ||
    !["active", "disabled", "archived"].includes(m.state) ||
    !Array.isArray(m.projects) ||
    !m.projects.length ||
    m.projects.length > 20 ||
    !m.projects.every((p) => PROJECT.test(p)) ||
    orgs.size !== 1 ||
    !TEXT_FIELDS.every((k) => typeof m[k] === "string") ||
    !complete(m) ||
    m.fit?.kind !== "github-ci-diagnosis" ||
    !(m.fit.repository === null || typeof m.fit.repository === "string") ||
    !Array.isArray(m.sources) ||
    !m.sources.length ||
    typeof m.change?.reason !== "string" ||
    !Number.isFinite(m.reviewByMs)
  )
    throw new Error("invalid_memory");
  // Switching one off must stay possible whatever it says.
  if (m.state === "active" && leaks(m).length) throw new Error("has_leaks");
  return m;
}
/** One stored revision, or null when it is not a memory of this organization. */
export function parseMemory(e: LedgerEntry, organizationId: string, logicalId: string): Memory | null {
  try {
    const body = check(e.value as MemoryBody);
    if (memoryLogicalId(body.id) !== logicalId || !body.projects.every((p) => p.startsWith(`${organizationId}/`))) return null;
    return { revision: e.revision, recordId: e.recordId, atMs: e.createdAtMs, writerHuman: e.writerHuman, body };
  } catch {
    return null;
  }
}
export const parseMemoryHistory = (h: LedgerHistory, organizationId: string, logicalId: string) =>
  h.entries.map((e) => parseMemory(e, organizationId, logicalId)).filter((m): m is Memory => !!m);

// ---- Using it ----

export type Task = { project: string; objective: string; nowMs: number };
export type Skip = "disabled" | "archived" | "other_project" | "other_kind" | "other_repository" | "review_due";
export type Match = { memory: Memory; fits: true; why: "same_repository" | "same_kind" } | { memory: Memory; fits: false; why: Skip };
/** Whether a method may go with a task. "other_repository" and "review_due"
 * can still be sent when a person says so; the others cannot. */
export function matchMemory(memory: Memory, task: Task): Match {
  const m = memory.body;
  const no = (why: Skip): Match => ({ memory, fits: false, why });
  if (m.state !== "active") return no(m.state);
  if (!m.projects.includes(task.project)) return no("other_project");
  const pr = goalPullRequest(task.objective);
  if (!pr) return no("other_kind");
  if (m.fit.repository && m.fit.repository.toLowerCase() !== pr.repository.toLowerCase()) return no("other_repository");
  if (task.nowMs > m.reviewByMs) return no("review_due");
  return { memory, fits: true, why: m.fit.repository ? "same_repository" : "same_kind" };
}
export const overridable = (why: Skip) => why === "other_repository" || why === "review_due";

export const EXPERIENCE_SCHEMA = "fractalmind.experience.v1";
export type SentMemory = MemoryText & { id: string; revision: string; recordId: string; why: string };
export type Experience = { schema: typeof EXPERIENCE_SCHEMA; okrId: string; items: SentMemory[] };
/** What the Agent is given. No source goal, project or person goes with it. */
export function experience(okrId: string, chosen: Match[], task: Task): Experience | null {
  // Looked at again here: a method switched off meanwhile is not sent.
  const items = chosen
    .map((c) => matchMemory(c.memory, task))
    .filter((m) => m.fits || overridable(m.why as Skip))
    .slice(0, 10)
    .map(({ memory: { body, revision, recordId }, fits, why }) => ({
      ...(Object.fromEntries(TEXT_FIELDS.map((k) => [k, body[k]])) as MemoryText),
      id: body.id,
      revision,
      recordId,
      why: fits ? why : `person_chose:${why}`,
    }));
  return items.length ? { schema: EXPERIENCE_SCHEMA, okrId, items } : null;
}
export function experienceInstructions() {
  return [
    "{EXPERIENCE_PATH} lists methods the owner confirmed after earlier work in this project.",
    "They are suggestions for how to look, not facts about this task. Check \"when\" and \"except\" first and skip what does not fit.",
    "Collect new evidence for everything you conclude. They carry over no result, approval or permission.",
    "In your done receipt add \"experience\":[{\"id\":\"<id>\",\"revision\":\"<revision>\",\"used\":\"applied|skipped|misfit\",\"note\":\"<what you did with it>\"}] for each one.",
    "",
  ].join("\n");
}
export type Used = "applied" | "skipped" | "misfit";
export type Usage = { id: string; revision: string; recordId: string; title: string; agent: Used | null; note: string; /** The person's judgement. */ effect: Effect | null };
export type Effect = "helped" | "no_effect" | "misled";
/** The methods sent with one request and what the Agent says it did. An
 * answer about a version that was not sent is not an answer. */
export function usage(sent: unknown, receipts: { experience?: { id: string; revision: string; used: Used; note: string }[] }[]): Usage[] {
  const e = sent as Experience | null;
  if (e?.schema !== EXPERIENCE_SCHEMA || !Array.isArray(e.items)) return [];
  return e.items
    .filter((i) => i && ID.test(String(i.id)) && typeof i.revision === "string" && typeof i.recordId === "string")
    .map((i) => {
      const said = receipts.flatMap((r) => r.experience ?? []).filter((x) => x.id === i.id && x.revision === i.revision).at(-1);
      return { id: i.id, revision: i.revision, recordId: i.recordId, title: String(i.title ?? "").slice(0, TEXT_LIMIT), agent: said?.used ?? null, note: said?.note ?? "", effect: null };
    });
}
