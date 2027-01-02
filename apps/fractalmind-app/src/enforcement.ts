/** Who holds an Agent to each limit of its agreement (#152). "host": envd
 * refuses the action itself. "tool": it depends on how the Agent's own tool was
 * launched, which FractalMind neither controls nor can prove. "unknown":
 * nothing is known to hold it. */
export type EnforcedBy = "host" | "tool" | "unknown";
export type Limit = "stop" | "tool_calls" | "paths" | "read_only" | "model_cost";
export const LIMITS: Limit[] = ["stop", "tool_calls", "paths", "read_only", "model_cost"];
/** What the launch flags ask the tool to limit, from its own preflight. */
export type ToolLimits = "read_only" | "workspace_write" | "bypassed" | "unknown";

/** In a goal's prohibited actions: writing must be impossible, not just
 * discouraged. The bounded runtime refuses any plan that includes it. */
export const ENFORCED_READ_ONLY = "file.write";

export function enforcement(runtime: string, toolLimits: ToolLimits = "unknown"): Record<Limit, EnforcedBy> {
  if (runtime === "bounded-process-v1")
    return { stop: "host", tool_calls: "host", paths: "host", read_only: "host", model_cost: "unknown" };
  if (runtime === "agent-manager-v1") {
    const tool = (on: ToolLimits[]) => (on.includes(toolLimits) ? "tool" : "unknown");
    return {
      // Delivered as an instruction; the Agent's process is not killed.
      stop: "tool",
      tool_calls: "unknown",
      paths: tool(["read_only", "workspace_write"]),
      read_only: tool(["read_only"]),
      model_cost: "unknown",
    };
  }
  return { stop: "unknown", tool_calls: "unknown", paths: "unknown", read_only: "unknown", model_cost: "unknown" };
}
export const canEnforceReadOnly = (runtime: string) => enforcement(runtime).read_only === "host";
