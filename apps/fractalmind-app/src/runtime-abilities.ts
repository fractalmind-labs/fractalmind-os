// What each kind of Agent really can do here (#51), from the declaration that
// envd keeps. It explains; it authorizes nothing. A kind this App does not know
// is described as one that can do nothing, never as one like the others.
import declared from "./runtimes.json";

export type RuntimeAbility = {
  observe: ("running" | "output" | "receipts")[];
  converse: "none" | "session" | "signed";
  control: "none" | "deliver_and_stop" | "each_run";
  checkpoint: "none" | "each_tool";
  budget: "none" | "tool_calls";
};
const TABLE = declared as Record<string, RuntimeAbility>;
export const RUNTIMES = Object.keys(TABLE);
export const runtimeAbility = (runtime: string): RuntimeAbility | null => (Object.hasOwn(TABLE, runtime) ? TABLE[runtime] : null);

type Translate = (zh: string, en: string) => string;
type Line = [what: "observe" | "converse" | "control" | "checkpoint", zh: string, en: string];
const OBSERVE: Record<RuntimeAbility["observe"][number], [string, string]> = {
  running: ["看到它是否在运行", "whether it is running"],
  output: ["在同一台电脑上看到它的终端输出", "its terminal output, on the same computer"],
  receipts: ["读到主机签名的执行回执", "receipts signed by its Host"],
};
const CONVERSE: Record<RuntimeAbility["converse"], [string, string]> = {
  none: ["不能从这里对话", "No conversation from here"],
  session: ["可以在同一台电脑上向它的会话输入文字。它怎么做不受 FractalMind 约束", "Text can be typed into its session on the same computer. FractalMind does not limit what it does with it"],
  signed: ["发送签名消息，在常驻权限内执行，超出时逐次审批", "Signed messages, carried out within a standing permission and approved one by one beyond it"],
};
const CONTROL: Record<RuntimeAbility["control"], [string, string]> = {
  none: ["不能承接目标，也不能从这里停止", "It takes no goals and cannot be stopped from here"],
  deliver_and_stop: ["可以交给它目标，也可以结束它的会话", "It can be handed a goal, and its session can be ended"],
  each_run: ["每次执行都要单独授权，可以停止", "Each Run needs its own authority and can be stopped"],
};
const CHECKPOINT: Record<RuntimeAbility["checkpoint"], [string, string]> = {
  none: ["没有安全检查点：拦不住它的单次工具调用，费用由它自己的配置决定", "No safety checkpoint: single tool calls cannot be held back, and its own configuration decides what it spends"],
  each_tool: ["每次调用工具前重新核对授权、路径和剩余次数", "Authority, paths and the calls left are checked again before every tool call"],
};
const LABEL: Record<Line[0], [string, string]> = { observe: ["观察", "Observe"], converse: ["对话", "Converse"], control: ["控制", "Control"], checkpoint: ["安全检查点", "Checkpoint"] };

/** What to tell a person, in the order they ask it. Confirmed: the person has
 * taken control of this instance; until then it can only be watched. */
export function abilityLines(runtime: string, confirmed: boolean, t: Translate): { label: string; text: string }[] {
  const a = runtimeAbility(runtime);
  const line = (what: Line[0], zh: string, en: string) => ({ label: t(...LABEL[what]), text: t(zh, en) });
  if (!a) return [line("observe", "这个版本的 App 不认识这类 Agent，按什么都不能做处理。", "This version of the App does not know this kind of Agent and treats it as able to do nothing.")];
  const out = [line("observe", `可以${a.observe.map((o) => OBSERVE[o][0]).join("，")}`, `You can see ${a.observe.map((o) => OBSERVE[o][1]).join(" and ")}`)];
  if (!confirmed && a.control !== "none") return [...out, line("control", "还没有接管，目前只能观察。", "It has not been taken over, so it can only be watched.")];
  out.push(line("converse", ...CONVERSE[a.converse]), line("control", ...CONTROL[a.control]), line("checkpoint", ...CHECKPOINT[a.checkpoint]));
  return out;
}
