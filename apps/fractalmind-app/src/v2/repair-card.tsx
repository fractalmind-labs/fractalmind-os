// App v2 (#164): one patch from an accepted diagnosis, after a separate
// confirmation of its place, scope and limits. It never touches the clone.
import { useEffect, useState } from "react";
import { invoke as tauri } from "@tauri-apps/api/core";
import type { Okr } from "../domain";
import { Btn, Icon, useT, type Translate } from "./ui";
import type { Outdated, Review } from "../diagnosis-review";
import { checkPatch, loadRepairs, parseRepair, repairKind, RepairError, repairObstacles, repairRequest, saveRepairs, suggestedPaths, type KeptRepair, type Obstacle, type RepairReport } from "../repair";

const WHY: Record<Obstacle, [string, string]> = {
  not_accepted: ["这份诊断没有被接受。", "This diagnosis was not accepted."],
  not_owner: ["只有目标负责人能请求修复。", "Only the goal's owner can ask for a repair."],
  not_active: ["目标不在进行中。", "The goal is not active."],
  expired: ["约定已过期。", "The agreement has expired."],
  outdated: ["诊断已不是当前版本，或现在无法核对。请先重新诊断。", "The diagnosis is out of date or cannot be checked now. Diagnose again first."],
  unsupported: ["这类问题，这台电脑不能强制约束修复，所以不会改代码。可以新建目标，让 Agent 只提建议。", "This computer cannot enforce a repair of this kind, so it changes no code. Make a new goal and have an Agent advise."],
};
const REASON: Record<string, [string, string]> = {
  budget_exhausted: ["用完了允许的步数", "It used up the allowed steps"],
  stopped: ["已停止", "It was stopped"],
  base_commit_missing: ["本地仓库里没有这个提交，请先自己 fetch", "The local clone does not have this commit; fetch it yourself first"],
  no_supported_files: ["这些路径下没有 Go 文件，请检查路径", "There are no Go files at these paths; check them"],
  scope_too_large: ["范围太大，请缩小路径", "The scope is too large; narrow the paths"],
  unfinished_copy: ["以前的一次没有做完，没有重做", "An earlier attempt did not finish and was not repeated"],
};
const CHECK: Record<string, [string, string]> = {
  "go-format": ["Go 格式", "Go format"],
  "applies-to-base": ["能套用到基准提交", "Applies to the base commit"],
  tests: ["测试", "Tests"],
};
const RESULT: Record<string, [string, string, string]> = {
  passed: ["ok", "通过", "Passed"],
  failed: ["danger", "失败", "Failed"],
  not_run: ["muted", "未运行", "Not run"],
};
const ERRORS: Record<string, [string, string]> = {
  invalid_request: ["请填写本地仓库的完整路径和 1 到 16 个仓库内的路径。", "Give the clone's full path and 1 to 16 paths inside the repository."],
  invalid_report: ["工具的回答不完整，没有采用。", "The tool's answer was incomplete and was not used."],
  other_repair: ["工具回答的是另一个范围，没有采用。", "The tool answered for another scope; it was not used."],
  patch_changed: ["补丁在生成后被改过，没有读取。", "The patch changed after it was made and was not read."],
  EnvdUnavailable: ["这里没有随 App 附带的工具。请在桌面 App 中操作。", "The bundled tool is not here. Use the desktop App."],
};

type Native = { make: (request: object) => Promise<string>; show: (copy: string, patch: boolean) => Promise<string>; clean: (copy: string, patchHash: string) => Promise<void> };
const native: Native = {
  make: (request) => tauri("fm_repair_make", { request }),
  show: (copy, patch) => tauri("fm_repair_show", { copy, patch }),
  clean: (copy, patchHash) => tauri("fm_repair_clean", { copy, patchHash }),
};
const words = (e: unknown, t: Translate) => {
  const text = e instanceof RepairError ? e.code : typeof e === "string" ? e : e instanceof Error ? e.message : "";
  const [code, ...rest] = text.split(": ");
  return ERRORS[code] ? t(...ERRORS[code]) : t(`没有完成。${rest.join(": ")}`, `It did not finish. ${rest.join(": ")}`);
};
function save(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/x-patch" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** What came out, with everything that was not checked next to what was. */
export function RepairResult({ r, t, busy, onSave, onClean }: { r: RepairReport; t: Translate; busy: boolean; onSave: () => void; onClean: () => void }) {
  const [sure, setSure] = useState(false);
  return (
    <div className="col">
      <div className="strong">
        {r.status === "patched"
          ? t(`补丁已生成，改了 ${r.files.length} 个文件`, `Patch made; ${r.files.length} files changed`)
          : r.status === "no_change"
            ? t("没有需要改的地方", "Nothing needed changing")
            : r.status === "advice_only"
              ? t("只能提建议，没有改动", "Advice only; nothing was changed")
              : t("没有生成补丁", "No patch was made")}
      </div>
      {r.reason && <div className="small">{REASON[r.reason] ? t(...REASON[r.reason]) : r.reason}</div>}
      <div className="small muted">
        {r.repository} · {t("基准", "base")} <span className="mono">{r.base.slice(0, 12)}</span> · {t("没有推送、发布或合并", "not pushed, published or merged")}
      </div>
      {r.checks.length > 0 && (
        <div className="list">
          {r.checks.map((c) => (
            <div className="item" key={c.name}>
              <span className="grow">{CHECK[c.name] ? t(...CHECK[c.name]) : c.name}</span>
              <span className={`st ${RESULT[c.result][0]}`}>{t(RESULT[c.result][1], RESULT[c.result][2])}</span>
            </div>
          ))}
        </div>
      )}
      {r.patch && (
        <details>
          <summary>{t("查看差异", "See the difference")}</summary>
          <ul className="small mono">
            {r.files.map((f) => (
              <li key={f.path} style={{ overflowWrap: "anywhere" }}>
                {f.path}
              </li>
            ))}
          </ul>
          {r.patch.text ? (
            <pre className="mono small" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
              {r.patch.text}
            </pre>
          ) : (
            <p className="small muted">{t("补丁太长，请保存后查看。", "The patch is too long to show; save it to read it.")}</p>
          )}
          <p className="tiny muted mono" style={{ overflowWrap: "anywhere" }}>
            SHA-256 {r.patch.hash}
          </p>
        </details>
      )}
      <p className="small muted">{t("测试、构建和仓库自己的检查都没有跑过这个补丁。是否使用由你决定。", "No tests, build or checks of the repository have run on this patch. Whether to use it is up to you.")}</p>
      {r.copy && (
        <div className="row wrap">
          {r.patch && <Btn size="sm" icon="download" disabled={busy} label={t("保存补丁", "Save the patch")} onClick={onSave} />}
          {sure ? (
            <>
              <Btn size="sm" kind="danger" disabled={busy} label={t("确认删除副本", "Delete the copy")} onClick={onClean} />
              <Btn size="sm" kind="ghost" disabled={busy} label={t("保留", "Keep it")} onClick={() => setSure(false)} />
            </>
          ) : (
            <Btn size="sm" kind="ghost" disabled={busy} label={t("清理副本…", "Clean up the copy…")} onClick={() => setSure(true)} />
          )}
        </div>
      )}
      {sure && <p className="small muted">{t("只删除这次生成的文件。里面如果有别的文件或改动，就不会删。", "Only files this repair made are deleted. If anything else is in there, or was edited, nothing is.")}</p>}
    </div>
  );
}

type Now = { okr: Pick<Okr, "state" | "expires_at_ms" | "deadline_ms">; owner: boolean; outdated: Outdated[] };
export function RepairCard({ review, okr, owner, outdated, recheck, api = native, nowMs = Date.now }: { review: Review; okr: Now["okr"]; owner: boolean; outdated: Outdated[]; recheck: () => Promise<Now>; api?: Native; nowMs?: () => number }) {
  const t = useT();
  const [kept, setKept] = useState<KeptRepair | null>(() => loadRepairs().find((k) => k.reviewRecord === review.recordId) ?? null);
  const [report, setReport] = useState<RepairReport | null>(null);
  const [open, setOpen] = useState(false);
  const [clone, setClone] = useState("");
  const [paths, setPaths] = useState(() => suggestedPaths(review.report).join("\n"));
  const [agreed, setAgreed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const wrap = async (work: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    await work().catch((e) => setError(words(e, t)));
    setBusy(false);
  };
  useEffect(() => {
    if (kept && !report) void wrap(async () => setReport(parseRepair(await api.show(kept.copy, false), kept.request)));
  }, [kept?.copy]);

  const blocked = repairObstacles({ review, okr, owner, outdated, nowMs: nowMs() });
  const start = () =>
    wrap(async () => {
      const request = repairRequest(review, clone, paths.split("\n"));
      // What was on the screen may be old; the source decides.
      const now = await recheck();
      const why = repairObstacles({ review, okr: now.okr, owner: now.owner, outdated: now.outdated, nowMs: nowMs() });
      setAgreed(false);
      if (why.length) return setError(t(...WHY[why[0]]));
      const { clone: _, ...asked } = request;
      const r = parseRepair(await api.make(request), asked);
      setReport(r);
      setOpen(false);
      if (!r.copy) return;
      const mine: KeptRepair = { reviewRecord: review.recordId, copy: r.copy, request: asked, atMs: nowMs() };
      saveRepairs([mine, ...loadRepairs()]);
      setKept(mine);
    });
  const forget = () => {
    saveRepairs(loadRepairs().filter((k) => k.copy !== kept?.copy));
    setKept(null);
    setReport(null);
  };
  return (
    <div className="mt-8">
      {report && (
        <RepairResult
          r={report}
          t={t}
          busy={busy}
          onSave={() => void wrap(async () => save(`repair-${report.base.slice(0, 12)}.patch`, await checkPatch(report.patch!.text ?? (await api.show(report.copy!, true)), report.patch!.hash)))}
          onClean={() =>
            void wrap(async () => {
              await api.clean(report.copy!, report.patch?.hash ?? "");
              forget();
            })
          }
        />
      )}
      {kept && !report && !busy && error && <Btn size="sm" kind="ghost" label={t("不再显示这次修复", "Stop showing this repair")} onClick={forget} />}
      {!kept && !open && (blocked.length ? blocked[0] !== "not_accepted" && <span className="small muted">{t(...WHY[blocked[0]])}</span> : <Btn size="sm" label={t("请求一次修复…", "Ask for a repair…")} onClick={() => setOpen(true)} />)}
      {open && (
        <div className="col">
          <p className="small">{t("接受诊断不包含修复。请另外确认这一次修复的范围。", "Accepting the diagnosis did not include a repair. Confirm this one separately.")}</p>
          <dl className="small">
            <dt className="strong">{t("做什么", "What it does")}</dt>
            <dd>{repairKind(review.report) && t("把 Go 文件改成 gofmt 的格式，不改别的", "Puts Go files in gofmt's format and changes nothing else")}</dd>
            <dt className="strong">{t("从哪里开始", "Starts from")}</dt>
            <dd style={{ overflowWrap: "anywhere" }}>
              {review.report.identity.repository} @ <span className="mono">{review.decision.binding.runHead}</span>
            </dd>
            <dt className="strong">{t("写在哪里", "Writes to")}</dt>
            <dd>{t("一个新的副本。你的仓库、分支和未提交的改动都不动，也不会推送", "A new copy. Your clone, branches and uncommitted work stay as they are, and nothing is pushed")}</dd>
            <dt className="strong">{t("核对什么", "Checks")}</dt>
            <dd>{t("格式，以及能否套用到这个提交。不运行测试、构建或任何命令", "Format, and whether it applies to that commit. It runs no tests, build or other command")}</dd>
            <dt className="strong">{t("费用和时限", "Cost and time limit")}</dt>
            <dd>{t("没有模型费用和链上费用。最多 2 分钟、100 步，只用这一次", "No model or network fee. At most 2 minutes and 100 steps, this once")}</dd>
          </dl>
          <label className="label" htmlFor="repair-clone">
            {t("这台电脑上的仓库路径", "Path of the clone on this computer")}
          </label>
          <input id="repair-clone" className="input" value={clone} placeholder="~/code/project" disabled={busy} onChange={(e) => (setClone(e.target.value), setAgreed(false))} />
          <label className="label" htmlFor="repair-paths">
            {t("允许改动的文件或目录，每行一个", "Files or folders it may change, one per line")}
          </label>
          <textarea id="repair-paths" className="input" rows={3} value={paths} disabled={busy} onChange={(e) => (setPaths(e.target.value), setAgreed(false))} />
          <label className="check">
            <input type="checkbox" checked={agreed} disabled={busy || !clone.trim() || !paths.trim()} onChange={(e) => setAgreed(e.target.checked)} />
            {t("我同意按以上范围生成一次补丁", "I agree to one patch within this scope")}
          </label>
          <div className="row wrap">
            <Btn kind="primary" size="sm" disabled={busy || !agreed} label={busy ? t("正在处理…", "Working…") : t("生成补丁", "Make the patch")} onClick={() => void start()} />
            <Btn kind="ghost" size="sm" disabled={busy} label={t("取消", "Cancel")} onClick={() => setOpen(false)} />
          </div>
        </div>
      )}
      {error && (
        <div className="note warn" role="alert">
          <Icon name="alert" />
          <div>{error}</div>
        </div>
      )}
    </div>
  );
}
