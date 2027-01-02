// App v2 (#152): is this Agent ready, and who holds it to which limit — shown
// where an Agent is chosen, confirmed and its result reviewed.
import { useEffect, useState, useSyncExternalStore } from "react";
import { invoke } from "@tauri-apps/api/core";
import { useApp } from "./store";
import { ago, Btn, Icon, useLang, useT } from "./ui";
import { useAgentLabel } from "./okr-flow";
import { NOT_SCANNED } from "./local-agents";
import {
  failedChecks,
  mergePreflight,
  PreflightError,
  preflightGate,
  preflightScope,
  runPreflight,
  type CheckId,
  type Gate,
  type Preflight,
} from "../agent-preflight";
import { enforcement, LIMITS, type EnforcedBy, type Limit, type ToolLimits } from "../enforcement";
import type { Agent } from "../domain";

// Results live in memory for this App run only.
const results = new Map<string, Preflight>();
const listeners = new Set<() => void>();
let revision = 0;
function keep(agentId: string, next: Preflight) {
  results.set(agentId, mergePreflight(results.get(agentId) ?? null, next));
  revision += 1;
  listeners.forEach((f) => f());
}
const subscribe = (f: () => void) => {
  listeners.add(f);
  return () => void listeners.delete(f);
};

export type PreflightState = {
  /** "elsewhere": the Agent is on another computer, so it cannot be checked
   * here. "unsupported": its agent-manager is too old to check. */
  gate: Gate | "scanning" | "elsewhere" | "unsupported";
  result: Preflight | null;
  running: boolean;
  error: string | null;
  run: (only?: CheckId[], modelTrial?: boolean) => Promise<void>;
  /** The gate at this moment, for right before a signature. */
  now: () => PreflightState["gate"];
};
/** Whether the gate lets a goal start. What could not be checked is a visible
 * warning; a failed, missing or outdated check is not passed over. */
export const mayStart = (gate: PreflightState["gate"]) =>
  gate === "ready" || gate === "ready_with_unknowns" || gate === "elsewhere" || gate === "unsupported";

export function usePreflight(agent: Agent): PreflightState {
  const app = useApp();
  const { local, sessions } = useAgentLabel();
  useSyncExternalStore(subscribe, () => revision, () => revision);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // The current chain record, not the one the card opened with.
  const current = app.snapshot?.agents.value?.find((a) => a.id === agent.id) ?? agent;
  const member = app.snapshot?.memberships.value?.find((m) => m.id === current.membership_id);
  const scope = preflightScope(current, member);
  const here = local(current);
  const result = results.get(agent.id) ?? null;
  const shown = result?.scope === scope ? result : null;
  const gate = (): PreflightState["gate"] =>
    sessions === NOT_SCANNED ? "scanning" : !here?.agent ? "elsewhere" : error === "unsupported" ? "unsupported" : preflightGate(results.get(agent.id), scope, Date.now());
  const run = async (only?: CheckId[], modelTrial?: boolean) => {
    if (!here?.agent || running) return;
    setRunning(true);
    setError(null);
    try {
      keep(
        agent.id,
        await runPreflight((c, a) => invoke(c, a), { home: here.agent.home, agent: here.agent.name || "main", scope, only, modelTrial }),
      );
    } catch (e) {
      setError(e instanceof PreflightError ? e.code : "not_run");
    }
    setRunning(false);
  };
  return { gate: gate(), result: shown, running, error, run, now: gate };
}

const CHECK: Record<CheckId, [string, string]> = {
  config: ["Agent 配置", "Agent configuration"],
  runtime: ["终端（tmux）", "Terminal (tmux)"],
  workspace: ["工作区", "Workspace"],
  tool: ["执行工具", "Agent tool"],
  login: ["模型登录", "Model sign-in"],
  model: ["模型试跑", "Model trial"],
};
/** What happened, and what to do about it. */
const CODE: Record<string, [string, string]> = {
  ok: ["正常", "OK"],
  unknown: ["未能检查，状态未知", "Could not be checked; unknown"],
  agent_not_found: ["Home 里没有这个 Agent 的配置。检查 AGENTS.md。", "This Home has no such Agent. Check AGENTS.md."],
  disabled: ["Agent 已停用。在 AGENTS.md 里改为 enabled: true。", "The Agent is disabled. Set enabled: true in AGENTS.md."],
  invalid: ["AGENTS.md 配置不正确。", "The AGENTS.md configuration is not valid."],
  tmux_missing: ["没有安装 tmux。安装后重查。", "tmux is not installed. Install it, then check again."],
  missing: ["工作目录不存在。", "The working directory does not exist."],
  not_writable: ["当前账户不能写入工作目录。", "This account cannot write to the working directory."],
  not_configured: ["AGENTS.md 没有写启动工具（launcher）。", "AGENTS.md names no launcher."],
  not_installed: ["没有安装，或执行环境的 PATH 找不到它。", "Not installed, or not on the PATH Agents run with."],
  timeout: ["启动超时。工具可能已安装但没有响应，稍后重查。", "Timed out. It may be installed but not responding; check again later."],
  failed: ["运行出错。在这台主机的终端里运行它查看原因。", "It failed to run. Run it in a terminal on this host to see why."],
  signed_out: ["没有登录，或登录已失效。在这台主机上重新登录。", "Signed out, or the sign-in expired. Sign in again on this host."],
  unavailable: ["这个账户用不了配置的模型。换一个模型或账户。", "This account cannot use the configured model. Choose another model or account."],
  quota: ["额度或速率已用完。等它恢复或换账户。", "Out of quota or rate limited. Wait, or use another account."],
};

export function PreflightCard({ agent, state }: { agent: Agent; state: PreflightState }) {
  const t = useT();
  const lang = useLang();
  const [trial, setTrial] = useState(false);
  const { gate, result, running, error, run } = state;
  // Nothing in this check costs money, so it starts on its own.
  useEffect(() => {
    if (gate === "needs_check" && !error) void run();
  }, [agent.id, gate === "needs_check" && !error]);
  if (gate === "elsewhere")
    return (
      <div className="note warn">
        <Icon name="help" />
        <div>{t("未自检：这个 Agent 不在这台电脑上，不知道它能否执行。", "Not checked: this Agent is not on this computer, so whether it can run is unknown.")}</div>
      </div>
    );
  if (gate === "scanning") return <p className="small muted">{t("正在查找这台电脑上的 Agent…", "Looking for Agents on this computer…")}</p>;
  const failed = result ? failedChecks(result) : [];
  return (
    <section className="card soft tight" aria-label={t("执行前自检", "Readiness check")}>
      <div className="row between">
        <strong>{t("执行前自检", "Readiness check")}</strong>
        <span className="tiny muted">
          {running
            ? t("正在它的执行环境里检查…", "Checking in its own environment…")
            : result && `${result.tool ?? ""} ${result.version ?? ""} · ${ago(result.checkedAtMs, t, lang)}`}
        </span>
      </div>
      {error && (
        <div className="small mt-4" role="alert">
          {error === "unsupported"
            ? t("这个 Home 里的 agent-manager 版本太旧，不能自检。更新后再查；现在是否能执行未知。", "This Home's agent-manager is too old to check. Update it to check; whether the Agent can run is unknown.")
            : t("自检没有完成，结果未知。", "The check did not finish; the result is unknown.")}
        </div>
      )}
      {result?.checks.map((c) => (
        <div key={c.id} className="row small mt-4">
          <Icon name={c.status === "ok" ? "check" : c.status === "failed" ? "x" : "help"} size="sm" />
          <span>
            {t(...CHECK[c.id])}：{t(...(CODE[c.code] ?? CODE.failed))}
          </span>
        </div>
      ))}
      <div className="row wrap gap-sm mt-8">
        {failed.length > 0 && <Btn size="sm" kind="primary" disabled={running} label={t("重查失败项", "Recheck failures")} onClick={() => void run(failed, failed.includes("model"))} />}
        <Btn size="sm" disabled={running} label={t("全部重查", "Check all again")} onClick={() => void run()} />
        {result && !failed.length && !trial && <Btn size="sm" kind="ghost" disabled={running} label={t("试跑模型…", "Try the model…")} onClick={() => setTrial(true)} />}
      </div>
      {trial && (
        <div className="note mt-8">
          <Icon name="info" />
          <div>
            <div className="small">
              {t(
                "会用它配置的模型发一条很短的请求，可能产生少量费用。工具可能附带 Home 里的说明文件（如 AGENTS.md），不会发送其他文件，也不能使用工具。",
                "Sends one very short request to its configured model, which may cost a little. The tool may include instruction files from the Home (such as AGENTS.md). No other files are sent and no tools can be used.",
              )}
            </div>
            <div className="row gap-sm mt-4">
              <Btn
                size="sm"
                kind="primary"
                label={t("发送试跑请求", "Send the trial")}
                onClick={() => {
                  setTrial(false);
                  void run(["model"], true);
                }}
              />
              <Btn size="sm" kind="ghost" label={t("取消", "Cancel")} onClick={() => setTrial(false)} />
            </div>
          </div>
        </div>
      )}
    </section>
  );
}

const LIMIT: Record<Limit, [string, string]> = {
  stop: ["停止", "Stop"],
  tool_calls: ["工具调用上限", "Tool-call limit"],
  paths: ["允许的路径", "Allowed paths"],
  read_only: ["只读", "Read-only"],
  model_cost: ["模型费用上限", "Model cost limit"],
};
const BY: Record<EnforcedBy, [tone: string, zh: string, en: string]> = {
  host: ["ok", "执行端强制", "Enforced by the host"],
  tool: ["warn", "依赖工具配置", "Depends on the tool"],
  unknown: ["outline", "未知，不能保证", "Unknown, not guaranteed"],
};
/** Each limit with who holds it; never a promise the runtime cannot keep. */
export function EnforcementList({ runtime, toolLimits }: { runtime: string; toolLimits?: ToolLimits }) {
  const t = useT();
  const by = enforcement(runtime, toolLimits);
  return (
    <div>
      <div className="label">{t("哪些约束真的有效", "Which limits really hold")}</div>
      {LIMITS.map((k) => (
        <div className="row between small mt-4" key={k}>
          <span>{t(...LIMIT[k])}</span>
          <span className={`chip ${BY[by[k]][0]}`}>{t(BY[by[k]][1], BY[by[k]][2])}</span>
        </div>
      ))}
      {toolLimits === "bypassed" && (
        <div className="tiny muted mt-4">{t("启动参数关闭了工具自己的权限确认。", "Its launch flags turn off the tool's own permission checks.")}</div>
      )}
    </div>
  );
}
