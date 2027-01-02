// App v2 (#175): take the work of chosen projects away, and see elsewhere
// what of it can go on. The package is checked as data; it authorizes nothing.
import { useEffect, useMemo, useState } from "react";
import { invoke, isTauri } from "@tauri-apps/api/core";
import { useApp } from "./store";
import { Btn, Icon, useT } from "./ui";
import { projectOverview } from "./projects";
import { projectName } from "./pages/Projects";
import { usePrivate } from "./pages/Brief";
import { useAgentLabel } from "./okr-flow";
import { knownHome } from "./receipts";
import { nav } from "./model";
import { parseHandoffs, type Handoff } from "../handoff";
import { parseReport, type AgentReport } from "../run-receipts";
import { buildExport, isProtected, openPackage, packageFile, PARTS, PASSPHRASE_MIN, resume, selectGoals, UNASSIGNED, type ExportInput, type MissingWhy, type NextStep, type Opened, type Package, type Part, type Problem, type Scope } from "../export-package";

type T = (zh: string, en: string) => string;
const PART: Record<Part, [string, string, string, string]> = {
  text: ["目标与关键结果的文字", "Goal and key result text", "不选时只列编号", "Without it only IDs are listed"],
  results: ["诊断报告与验收决定", "Reports and decisions", "含退回原因和全部修订", "With reasons and every revision"],
  notes: ["Agent 回执与交接记录", "Agent receipts and handoffs", "只有在本机工作的 Agent 可读到", "Only of Agents on this computer"],
  experience: ["这些项目的经验", "Methods of these projects", "含历史和来源", "With history and source"],
  memory: ["组织记忆", "Organization memory", "来自所选目标的；没有来源的随“未分配”一起", "From the chosen goals; those without one go with goals without a project"],
};
const WHY: Record<MissingWhy, [string, string]> = {
  not_selected: ["没有选择", "not selected"],
  unreadable: ["读不到", "could not be read"],
  original_host: ["仍在原主机", "still on the original host"],
  no_date: ["没有日期", "undated"],
  not_here: ["不在本机", "not on this computer"],
};
const WHAT: Record<string, [string, string]> = {
  goals: ["目标", "goals"],
  text: ["目标文字", "goal text"],
  runs: ["执行记录", "runs"],
  measurements: ["测量记录", "measurements"],
  results: ["报告与决定", "reports and decisions"],
  notes: ["回执与交接", "receipts and handoffs"],
  artifacts: ["Agent 写出的文件", "files the Agent wrote"],
  experience: ["经验", "methods"],
  memory: ["组织记忆", "organization memory"],
};

/** What will be in the file and what will not, before it is saved. */
export function PackagePreview({ p, t }: { p: Package; t: T }) {
  const m = p.manifest;
  const removed = m.redacted.reduce((n, r) => n + r.count, 0);
  const gaps = new Map<string, number>();
  for (const x of m.missing) gaps.set(`${x.what}\n${x.why}`, (gaps.get(`${x.what}\n${x.why}`) ?? 0) + (x.count ?? 1));
  return (
    <div className="col">
      <div className="strong">
        {m.completeness === "index_only" ? t("这是索引，没有正文。", "This is an index without contents.") : m.completeness === "selection_complete" ? t("所选内容齐全。", "Everything you selected is included.") : t("所选内容有缺失，缺失写在包内。", "Your selection has gaps; the package lists them.")}{" "}
        {t("它不是完整备份。", "It is not a full backup.")}
      </div>
      <div className="small">{t(`${m.items.filter((x) => x.type === "goal").length} 个目标，${m.items.filter((x) => x.type === "method").length} 条经验，${m.items.filter((x) => x.type === "memory").length} 条记忆，${m.files.length} 个文件。`, `${m.items.filter((x) => x.type === "goal").length} goal(s), ${m.items.filter((x) => x.type === "method").length} method(s), ${m.items.filter((x) => x.type === "memory").length} memory note(s), ${m.files.length} files.`)}</div>
      {gaps.size > 0 && (
        <ul className="small">
          {[...gaps].map(([k, n]) => {
            const [what, why] = k.split("\n");
            return (
              <li key={k}>
                {t(...(WHAT[what] ?? [what, what]))} × {n}: {t(...WHY[why as MissingWhy])}
              </li>
            );
          })}
        </ul>
      )}
      <div className="small">{removed ? t(`已去掉 ${removed} 处凭据、邮箱或个人目录。`, `${removed} credential(s), mail address(es) or home folder(s) removed.`) : t("没有发现凭据、邮箱或个人目录。自动检查不能保证没有遗漏，请看一遍正文。", "No credential, mail address or home folder found. This check can miss some; look through the text.")}</div>
      <details>
        <summary className="small">{t("查看正文", "Look through the text")}</summary>
        {p.files
          .filter((f) => f.path.endsWith(".md"))
          .map((f) => (
            <details key={f.path}>
              <summary className="small mono">{f.path}</summary>
              <pre className="small todo-text">{new TextDecoder().decode(f.data)}</pre>
            </details>
          ))}
      </details>
      <div className="small muted">
        {t("清单指纹", "Fingerprint")} <span className="mono todo-text">{p.fingerprint}</span>
        <br />
        {t("请另外记下。用检查工具核对时，它能发现清单是否被改过。", "Keep it elsewhere. The checker uses it to notice a changed manifest.")}
      </div>
    </div>
  );
}

function save(name: string, data: Uint8Array) {
  const url = URL.createObjectURL(new Blob([data as BlobPart], { type: "application/octet-stream" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function ExportCard() {
  const app = useApp();
  const t = useT();
  const { local, sessions } = useAgentLabel();
  const priv = usePrivate(true);
  const [projects, setProjects] = useState<string[]>([]);
  const [range, setRange] = useState<[string, string]>(["", ""]);
  const [parts, setParts] = useState<Part[]>([...PARTS]);
  const [keepPrivate, setKeep] = useState(false);
  const [pack, setPack] = useState<Package | null>(null);
  const [secret, setSecret] = useState("");
  const [lock, setLock] = useState(false);
  const [state, setState] = useState<"idle" | "busy" | "failed" | "saved">("idle");
  const s = app.snapshot;
  const overview = useMemo(() => (s ? projectOverview(s, app.now, app.reachable) : null), [s, app.now, app.reachable]);
  const org = s?.organization.objectId;
  // A choice or a package of another organization does not carry over.
  useEffect(() => {
    setProjects([]);
    setPack(null);
    setSecret("");
  }, [org, app.deviceProfile]);
  const choice = JSON.stringify([projects, range, parts, keepPrivate]);
  useEffect(() => {
    setPack(null);
    setState("idle");
  }, [choice]);
  if (!s || !overview) return null;
  const locked = !app.deviceProfile || !app.permission?.read;
  const day = (v: string, end: boolean) => (v ? new Date(`${v}T${end ? "23:59:59.999" : "00:00:00"}`).getTime() : null);
  const scope: Scope = { projects, fromMs: day(range[0], false), toMs: day(range[1], true), parts, keepPrivate };
  const count = selectGoals({ snapshot: s, nowMs: Date.now() }, scope).goals.length;
  const names = new Map(overview.projects.map((p) => [p.key, projectName(p, sessions, t)]));
  names.set(UNASSIGNED, t("未分配的目标", "Goals without a project"));
  async function prepare() {
    setState("busy");
    try {
      const reports = new Map<string, AgentReport | null>(),
        handoffs = new Map<string, Handoff[]>();
      if (isTauri())
        for (const r of selectGoals({ snapshot: s!, nowMs: Date.now() }, scope).goals) {
          const owner = s!.agents.value?.find((a) => a.id === r.okr.managed_agent);
          const here = owner?.runtime === "agent-manager-v1" ? knownHome(owner, local(owner)?.agent, localStorage) : null;
          if (!here) continue;
          const raw = (await invoke("fm_agent_receipts", { home: here.home, agent: here.name }).catch(() => null)) as { handoffs?: unknown } | null;
          reports.set(r.okr.id, raw ? parseReport(raw) : null);
          handoffs.set(r.okr.id, parseHandoffs(raw?.handoffs, r.okr.id));
        }
      const input: ExportInput = {
        snapshot: s!,
        network: app.profile?.network ?? "",
        chainId: app.profile?.chainIdentifier ?? null,
        nowMs: Date.now(),
        projectNames: names,
        texts: app.okrTexts,
        reviews: priv?.reviews ?? new Map(s!.okrs.value?.filter((r) => r.okr.state !== 0).map((r) => [r.okr.id, null])),
        memories: priv?.memories ?? null,
        organizationNotes: priv?.notes ?? null,
        reports,
        handoffs,
      };
      setPack(await buildExport(input, scope));
      setState("idle");
    } catch {
      setState("failed");
    }
  }
  const mustLock = !!pack?.manifest.containsPrivateText;
  const protect = lock || mustLock;
  return (
    <section className="card" aria-label={t("带走工作资料", "Take your work away")}>
      <div className="card-h">
        <h2>{t("带走工作资料", "Take your work away")}</h2>
      </div>
      <p className="small muted">{t("选出的任务、验收和经验会成为一个离线可读的文件。不含密钥、恢复码、登录或授权。", "The chosen tasks, decisions and methods become one file you can read offline. It holds no key, recovery code, sign-in or permission.")}</p>
      {locked ? (
        <div className="small">{t("解锁有读取权限的设备后才能导出。", "Unlock a device that may read to export.")}</div>
      ) : (
        <div className="col">
          <fieldset className="col">
            <legend className="label">{t("项目", "Projects")}</legend>
            {[...overview.projects.map((p) => p.key), ...(overview.unassigned.length ? [UNASSIGNED] : [])].map((key) => (
              <label className="row small" key={key}>
                <input type="checkbox" checked={projects.includes(key)} onChange={(e) => setProjects(e.target.checked ? [...projects, key] : projects.filter((k) => k !== key))} />
                <span className="todo-text">{names.get(key)}</span>
              </label>
            ))}
          </fieldset>
          <div className="row wrap small">
            <span className="label">{t("在这段时间内做过的目标（可留空）", "Goals worked on between (optional)")}</span>
            {([0, 1] as const).map((n) => (
              <input key={n} type="date" className="input" style={{ width: "auto" }} aria-label={n ? t("结束日期", "To") : t("开始日期", "From")} value={range[n]} onChange={(e) => setRange(n ? [range[0], e.target.value] : [e.target.value, range[1]])} />
            ))}
          </div>
          <fieldset className="col">
            <legend className="label">{t("内容", "Contents")}</legend>
            {PARTS.map((p) => (
              <label className="row small" key={p}>
                <input type="checkbox" checked={parts.includes(p)} onChange={(e) => setParts(e.target.checked ? [...parts, p] : parts.filter((x) => x !== p))} />
                <span>
                  {t(PART[p][0], PART[p][1])} <span className="muted">{t(PART[p][2], PART[p][3])}</span>
                </span>
              </label>
            ))}
            <label className="row small">
              <input type="checkbox" checked={keepPrivate} onChange={(e) => setKeep(e.target.checked)} />
              <span>
                {t("保留邮箱和个人目录", "Keep mail addresses and home folders")} <span className="muted">{t("必须用口令保护；凭据始终去掉", "Needs a passphrase; credentials are always removed")}</span>
              </span>
            </label>
          </fieldset>
          {!pack && <Btn kind="primary" disabled={!projects.length || state === "busy" || priv === undefined} label={state === "busy" || priv === undefined ? t("正在读取…", "Reading…") : t(`预览 ${count} 个目标`, `Preview ${count} goal(s)`)} onClick={() => void prepare()} />}
          {state === "failed" && <div className="small">{t("没有生成，请再试一次。", "It was not made; try again.")}</div>}
          {pack && (
            <>
              <PackagePreview p={pack} t={t} />
              <label className="row small">
                <input type="checkbox" checked={protect} disabled={mustLock} onChange={(e) => setLock(e.target.checked)} />
                {t("用口令保护文件", "Protect the file with a passphrase")}
              </label>
              {protect && (
                <div>
                  <input className="input" type="password" autoComplete="new-password" aria-label={t("口令", "Passphrase")} value={secret} onChange={(e) => setSecret(e.target.value)} />
                  <div className="tiny muted">{t(`至少 ${PASSPHRASE_MIN} 个字符。本 App 不保存，忘记后无法打开。请和文件分开交给别人。`, `At least ${PASSPHRASE_MIN} characters. It is not kept and cannot be recovered. Hand it over apart from the file.`)}</div>
                </div>
              )}
              <div className="row wrap">
                <Btn
                  kind="primary"
                  icon="download"
                  disabled={state === "busy" || (protect && secret.length < PASSPHRASE_MIN)}
                  label={t("保存文件", "Save the file")}
                  onClick={() => {
                    setState("busy");
                    void packageFile(pack, protect ? secret : null)
                      .then((f) => (save(f.name, f.data), setSecret(""), setState("saved")))
                      .catch(() => setState("failed"));
                  }}
                />
                <Btn kind="ghost" label={t("重新选择", "Change the selection")} onClick={() => setPack(null)} />
              </div>
              {state === "saved" && <div className="small">{t("已交给系统保存。请打开文件确认后再删除原资料。", "Handed to the system to save. Open the file before you delete anything.")}</div>}
            </>
          )}
        </div>
      )}
    </section>
  );
}

const PROBLEM: Record<Problem["code"], [string, string]> = {
  cut_short: ["文件不完整，请重新复制。", "The file is cut short; copy it again."],
  not_a_package: ["这不是工作资料包，或已损坏。", "This is not a work package, or it is damaged."],
  wrong_passphrase: ["口令不对，或文件被改过。", "The passphrase is wrong, or the file was changed."],
  newer_version: ["这个包来自另一版 App，请用那一版打开。Markdown 仍可直接阅读。", "This package is from another App version; open it there. Its Markdown files can still be read."],
  missing_file: ["缺少文件", "missing file"],
  changed_file: ["文件被改过", "changed file"],
  extra_file: ["多出的文件", "file that was not exported"],
  other_organization: ["属于另一个组织", "belongs to another organization"],
};
const NEXT: Record<NextStep, [string, string, string]> = {
  check_run: ["warn", "先核对结果未知的执行，不重复启动", "Check the run with an unknown outcome first; nothing is started again"],
  wait_for_run: ["info", "原执行还没结束，先看它", "The earlier run has not ended; look at it first"],
  assign_again: ["warn", "需要重新分配并签名", "Assign it again and sign"],
  signature: ["info", "已暂停，恢复或改派都要签名", "Paused; resuming or assigning it elsewhere needs a signature"],
  continue: ["ok", "约定仍有效；原主机不可用时先暂停，再改派", "The agreement holds; if its host is gone, pause it and assign it elsewhere"],
  finished: ["ok", "链上已经完成或归档", "Already finished or archived on the chain"],
  not_found: ["danger", "链上没有找到", "Not found on the chain"],
  unknown: ["muted", "现状未知，联网后再看", "Current state unknown; look again online"],
};
/** Opened from a file on a device that may be new. Reads, and links to goals. */
export function ResumeView({ opened, rows }: { opened: Opened; rows: ReturnType<typeof resume> | null }) {
  const t = useT();
  return (
    <div className="col">
      {opened.problems.length > 0 && (
        <div className="note warn" role="alert">
          <Icon name="alert" />
          <div>
            {opened.problems.slice(0, 10).map((p, n) => (
              <div key={n}>
                {t(...PROBLEM[p.code])}
                {p.path ? `: ${p.path}` : ""}
              </div>
            ))}
          </div>
        </div>
      )}
      {opened.manifest && !opened.problems.length && <div className="small">{t("文件与清单一致。这不说明成果正确。", "The files match the manifest. This does not say that the work is right.")}</div>}
      {opened.fingerprint && (
        <div className="tiny muted">
          {t("清单指纹", "Fingerprint")} <span className="mono todo-text">{opened.fingerprint}</span>
        </div>
      )}
      {rows && !rows.ok && <div className="small">{rows.why === "other_network" ? t("这个包来自另一个网络。", "This package is from another network.") : t("这个包属于另一个组织，请先切换到它。", "This package belongs to another organization; switch to it first.")}</div>}
      {rows?.ok && (
        <div className="list">
          {rows.rows.map((r) => (
            <a className="item top" key={r.id} href={r.next === "not_found" ? undefined : `#/okrs/${r.id}`}>
              <span className="grow" style={{ minWidth: 0 }}>
                <span className="todo-text">{r.title}</span>
                <span className="small muted" style={{ display: "block" }}>
                  {r.moved ? t("导出后链上有变化，以链上为准。", "It changed after the export; the chain is current.") : t("导出后没有变化。", "Unchanged since the export.")}
                </span>
                <span className={`chip ${NEXT[r.next][0]}`}>{t(NEXT[r.next][1], NEXT[r.next][2])}</span>
              </span>
            </a>
          ))}
          {!rows.rows.length && <div className="small muted">{t("包里没有未完成的目标。", "The package has no unfinished goal.")}</div>}
        </div>
      )}
    </div>
  );
}
export function ResumeCard() {
  const app = useApp();
  const t = useT();
  const [file, setFile] = useState<Uint8Array | null>(null);
  const [secret, setSecret] = useState("");
  const [opened, setOpened] = useState<Opened | null>(null);
  const [busy, setBusy] = useState(false);
  const open = async (data: Uint8Array, passphrase: string | null) => {
    setBusy(true);
    setOpened(await openPackage(data, passphrase).catch((): Opened => ({ manifest: null, fingerprint: null, goals: [], problems: [{ code: "not_a_package" }] })));
    setSecret("");
    setBusy(false);
  };
  const clean = opened?.manifest && !opened.problems.length;
  const rows = clean && app.snapshot && app.profile ? resume(opened, app.snapshot, app.profile.network, (row) => { const n = nav(app, row); return !n || n.boundary === "unknown" ? null : n.boundary === "valid" && row.okr.state === 1; }) : null;
  return (
    <section className="card" aria-label={t("接着做带走的工作", "Go on with exported work")}>
      <div className="card-h">
        <h2>{t("接着做带走的工作", "Go on with exported work")}</h2>
      </div>
      <p className="small muted">{t("打开一个工作资料包，核对它，再对照链上现状。包里的内容不会导入，也不带来任何授权。", "Open a work package, check it and compare it with the chain. Nothing in it is imported and it brings no permission.")}</p>
      <input
        type="file"
        accept=".zip,.fmx"
        aria-label={t("选择工作资料包", "Choose a work package")}
        onChange={(e) => {
          const f = e.target.files?.[0];
          setOpened(null);
          setFile(null);
          if (!f) return;
          void f.arrayBuffer().then((b) => {
            const data = new Uint8Array(b);
            setFile(data);
            if (!isProtected(data)) void open(data, null);
          });
        }}
      />
      {file && isProtected(file) && !opened?.manifest && (
        <div className="row wrap mt-8">
          <input className="input" style={{ width: "auto" }} type="password" autoComplete="off" aria-label={t("口令", "Passphrase")} value={secret} onChange={(e) => setSecret(e.target.value)} />
          <Btn disabled={busy || !secret} label={busy ? t("正在打开…", "Opening…") : t("打开", "Open")} onClick={() => void open(file, secret)} />
        </div>
      )}
      {opened && <ResumeView opened={opened} rows={rows} />}
    </section>
  );
}
