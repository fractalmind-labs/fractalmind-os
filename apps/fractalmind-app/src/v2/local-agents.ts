// App v2 (#75): Agents running on this computer, read directly (envd
// --discover: no keychain, no chain). Used to name chain Agents and to know
// which ones can receive a goal here.
import { useEffect, useState } from "react";
import { isTauri } from "@tauri-apps/api/core";
import { LocalHostNative } from "../local-host";
import { agentDiscovery, type DiscoveredInstance } from "../agent-discovery";
import { bytesToHex } from "@fractalmind-labs/fractalmind-sdk";
import type { Agent } from "../domain";

const native = new LocalHostNative();
/** A session on this computer, with this computer's own Host address (null
 * when it is not set up as a host by this App). */
export type LocalSession = DiscoveredInstance & { hostAddress: string | null };

/** What useLocalSessions returns until the first scan answers: “not looked
 * yet”, which is not “not here”. */
export const NOT_SCANNED: LocalSession[] = [];

export function useLocalSessions(deviceProfile: string | null) {
  const [sessions, setSessions] = useState<LocalSession[]>(NOT_SCANNED);
  useEffect(() => {
    if (!isTauri() || !deviceProfile) return;
    let live = true;
    void (async () => {
      const raw = await native.discover(deviceProfile);
      const d = await agentDiscovery(raw.discovery, raw.observedAtMs, raw.observedAtMs + 60_000);
      if (live) setSessions(d.instances.filter((i) => i.state !== "dead").map((i) => ({ ...i, hostAddress: raw.hostAddress })));
    })().catch(() => {
      if (live) setSessions([]);
    });
    return () => {
      live = false;
    };
  }, [deviceProfile]);
  return sessions;
}

/** The local session of a chain Agent. agent-manager restarts sessions (a new
 * tmux process means a new instance ID), so for an agent-manager Agent the
 * stable identity is its Home, whose hash the chain record pins. That hash is
 * of the path only, and two computers often use the same path, so the Home
 * counts only when the chain places the Agent on this computer's Host (#170).
 * Without that check another host's goal could be delivered here. */
export function matchLocal(
  sessions: LocalSession[],
  agent: Pick<Agent, "instance_id" | "runtime" | "workspace_hash" | "host_address">,
) {
  const exact = sessions.find((s) => s.instanceId === agent.instance_id);
  if (exact) return exact;
  if (agent.runtime !== "agent-manager-v1") return null;
  const home = bytesToHex(Uint8Array.from(agent.workspace_hash as ArrayLike<number>));
  // Two Agents of one Home hash the same; which one it was is then unknown.
  const here = sessions.filter((s) => s.agent && s.hostAddress === agent.host_address && s.workspaceHash === home && s.state !== "dead");
  return new Set(here.map((s) => s.agent!.name)).size === 1 ? here[0] : null;
}
