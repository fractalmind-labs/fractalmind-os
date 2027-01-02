import type { TransactionJournal } from "@fractalmind-labs/fractalmind-sdk";
import type { ChainReadSession } from "./chain";
import { invoke as tauriInvoke } from "@tauri-apps/api/core";
import type { NativeDeviceSigner, NativeInvoke } from "./native-device";
import { OkrIntervention } from "./okr-intervention";
import { OkrProjection } from "./okr-projection";
import { goalRequestId, instructionRequestId, receiptInstructions, stopRequestId, type RequestInfo } from "./run-receipts";
import { handoffInstructions, type Handoff } from "./handoff";
import { experienceInstructions, type Experience } from "./memory";
import { goalPullRequest, reportInstructions } from "./ci-report";

/** Delivering an assigned OKR to an agent-manager Agent on this computer
 * (#75): the projection is read fresh from chain, written into the Agent's
 * Home and handed to it through agent-manager. No chain write. */
export type Delivered = { path: string; notified: boolean; notifyError: string | null; alreadySent: boolean };
export class OkrDeliveryError extends Error {
  constructor(readonly code: "not_active" | "home_unavailable" | "delivery_failed") {
    super(code);
  }
}

/** The agent-facing task. `{OKR_PATH}` is replaced by the file actually written. */
export function deliveryTask(input: { objective: string; deadlineMs: string; okrId: string; requestId: string; remind?: boolean; handoff?: boolean; experience?: boolean }) {
  const due = new Date(Number(input.deadlineMs)).toISOString().slice(0, 10);
  const pr = goalPullRequest(input.objective);
  return [
    input.remind ? "Reminder from FractalMind: this goal was sent to you before. Report where it stands." : "FractalMind assigned you a goal.",
    "",
    ...(input.handoff ? [handoffInstructions()] : []),
    ...(input.experience ? [experienceInstructions()] : []),
    `Objective: ${input.objective}`,
    `Deadline: ${due} (FractalMind stops this goal at the deadline or when the owner stops it).`,
    "",
    "Read {OKR_PATH}: it is the OKR projection from the Sui chain. Its chain facts are read-only;",
    "work toward the key results in order, inside the allowed paths it lists.",
    "Report progress, evidence, blockers and next steps in HEARTBEAT.md as the projection describes.",
    "Your reports are recorded as Agent-claimed until the owner verifies and accepts them.",
    "",
    `OKR ID: ${input.okrId}`,
    receiptInstructions(input.requestId),
    ...(pr ? [reportInstructions(input.requestId, pr)] : []),
  ].join("\n");
}

/** Tells the Agent its goal was paused or archived, so it stops working on it. */
export function stopTask(input: { objective: string; okrId: string; state: string; requestId: string }) {
  return [
    `FractalMind ${input.state === "ARCHIVED" ? "archived" : "paused"} this goal: stop working on it now.`,
    "",
    `Objective: ${input.objective}`,
    "",
    "Do not start new actions for it. Leave results and evidence as they are, and note in HEARTBEAT.md",
    "where you stopped. {OKR_PATH} shows the current chain state; the owner resumes or reassigns it in FractalMind.",
    "",
    `OKR ID: ${input.okrId}`,
    receiptInstructions(input.requestId),
    "Report stopped only once your running commands for this goal have ended.",
  ].join("\n");
}

export async function deliverOkr(input: {
  chain: ChainReadSession;
  signer: NativeDeviceSigner;
  grantId: string;
  organizationId: string;
  okrId: string;
  invoke: NativeInvoke;
  journal: TransactionJournal;
  home: string;
  agent: string;
  /** "stop" tells the Agent a paused or archived goal is over. */
  mode?: "deliver" | "stop";
  /** Send a request the Agent already got once more, asking for its state. */
  remind?: boolean;
  /** The record of the Agent this goal is taken over from (#171). */
  handoff?: Handoff;
  /** Confirmed methods the person sends along (#172). */
  experience?: Experience | null;
  /** Tests replace the native call. */
  native?: (command: string, args: Record<string, unknown>) => Promise<unknown>;
}): Promise<Delivered> {
  const projection = new OkrProjection(
    new OkrIntervention(input.chain, input.signer, input.grantId, input.organizationId, input.okrId, input.invoke, input.journal),
  );
  const view = await projection.read();
  const stopping = input.mode === "stop";
  if (stopping ? !["PAUSED", "ARCHIVED"].includes(view.snapshot.state) : view.snapshot.state !== "ACTIVE")
    throw new OkrDeliveryError("not_active");
  const file = await projection.export(view, { reviewed: true });
  const { agreementVersion, sourceVersion } = view.snapshot.provenance;
  const agentId = view.snapshot.agreement.managedAgentId ?? "";
  const request: RequestInfo = {
    id: stopping
      ? await stopRequestId(input.okrId, sourceVersion, agentId)
      : await goalRequestId(input.okrId, agreementVersion, agentId),
    kind: stopping ? "stop" : "goal",
    okrId: input.okrId,
    agreementVersion,
    summary: "",
  };
  const task = stopping
    ? stopTask({ objective: view.snapshot.specification.objective, okrId: input.okrId, state: view.snapshot.state, requestId: request.id })
    : deliveryTask({
        objective: view.snapshot.specification.objective,
        deadlineMs: view.snapshot.specification.deadlineMs,
        okrId: input.okrId,
        requestId: request.id,
        remind: input.remind,
        handoff: !!input.handoff,
        experience: !!input.experience,
      });
  const native = input.native ?? ((c: string, a: Record<string, unknown>) => tauriInvoke(c, a));
  let out: unknown;
  try {
    out = await native("fm_agent_deliver_okr", {
      delivery: {
        home: input.home,
        agent: input.agent,
        content: file.content,
        task,
        request,
        remind: input.remind === true,
        handoff: !stopping && input.handoff ? JSON.stringify(input.handoff) : null,
        experience: !stopping && input.experience ? JSON.stringify(input.experience) : null,
      },
    });
  } catch (e) {
    const text = e instanceof Error ? e.message : String(e);
    throw new OkrDeliveryError(/Home|InvalidHome/.test(text) ? "home_unavailable" : "delivery_failed");
  }
  const d = out as Delivered;
  if (!d || typeof d.path !== "string" || typeof d.notified !== "boolean") throw new OkrDeliveryError("delivery_failed");
  return { path: d.path, notified: d.notified, notifyError: d.notifyError ?? null, alreadySent: d.alreadySent === true };
}

/** An instruction added to a goal the Agent has. Each one is a request of its
 * own, so an unanswered one can be seen. Returns whether the session got it. */
export async function instructAgent(input: {
  okrId: string;
  agreementVersion: string;
  home: string;
  agent: string;
  text: string;
  /** Fixed for an instruction that must reach the Agent at most once. */
  requestId?: string;
  /** Asks for a new diagnosis report of this pull request. */
  reportOn?: { repository: string; number: number };
  native?: (command: string, args: Record<string, unknown>) => Promise<unknown>;
}): Promise<boolean> {
  const body = input.text.trim();
  const id = input.requestId ?? instructionRequestId();
  const request: RequestInfo = {
    id,
    kind: "instruction",
    okrId: input.okrId,
    agreementVersion: input.agreementVersion,
    summary: [...body].slice(0, 120).join(""),
  };
  const message = [`The owner added an instruction to your goal ${input.okrId}:`, "", body, "", receiptInstructions(id), ...(input.reportOn ? [reportInstructions(id, input.reportOn)] : [])].join("\n");
  const native = input.native ?? ((c: string, a: Record<string, unknown>) => tauriInvoke(c, a));
  return (await native("fm_agent_instruct", { home: input.home, agent: input.agent, request, message })) === true;
}
