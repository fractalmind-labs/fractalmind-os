// Where a delivery's facts come from and how its requests are sent (#165).
// Every request is an ordinary direct message to one Agent. The person sees
// and signs each step; nothing here signs or sends by itself.
import type { SelfPayFeeQuote, SelfPayTransactionOutcome, TransactionJournal } from "@fractalmind-labs/fractalmind-sdk";
import type { ChainReadSession } from "./chain";
import { reportHash } from "./ci-report";
import type { Review } from "./diagnosis-review";
import { DirectAgentError, NativeDirectAgent, type DirectMessageView, type DirectOperation } from "./direct-agent";
import type { Okr } from "./domain";
import { NativeExecutionResults } from "./execution-results";
import type { NativeDeviceSigner, NativeInvoke } from "./native-device";
import { RecordLedger } from "./record-ledger";
import { checkPatch } from "./repair";
import { assigned, checkRequest, DELIVERY_SCHEMA, deliveryLogicalId, makeRequest, parseDelivery, patchOf, stepToken, TeamDeliveryError, type Decision, type Entry, type Plan, type Role, type State, type Step } from "./team-delivery";
import { awaitTransactionVisible } from "./transaction-visibility";

export type Session = { chain: ChainReadSession; signer: NativeDeviceSigner; grantId: string; organizationId: string };
export type Loaded = { revision: string; saved: { plan: Plan; entries: Entry[] } | null; steps: Step[] };
/** One signature to confirm, with its fee. */
export type Pending = { fee: bigint; submit: () => Promise<SelfPayTransactionOutcome["status"]> };
export type Prepared = Pending | SelfPayTransactionOutcome["status"];
export type Stage = "permission" | "message" | "approval" | "decision" | "capability" | "run" | "send" | "wait" | "over";
export interface Sending {
  stage(): Promise<Stage>;
  prepare(): Promise<Prepared>;
  send(): Promise<void>;
}
export interface DeliveryApi {
  load(): Promise<Loaded>;
  decide(plan: Plan, revision: string, decision: Decision, guard: () => Promise<void>): Promise<Prepared>;
  open(plan: Plan, entries: Entry[], state: State): Promise<Sending>;
}

/** A report whose patch is not the one its hash names is not read. */
export async function reportBody(role: Role, result: unknown): Promise<string | null> {
  if (!result || typeof result !== "object") return null;
  const patch = role === "make" ? (result as { patch?: { text?: unknown; sha256?: unknown } }).patch : null;
  if (patch && typeof patch.text === "string" && !(await checkPatch(patch.text, String(patch.sha256)).catch(() => null))) return null;
  return JSON.stringify(result);
}
type Sdk = Pick<ChainReadSession["sdk"], "directAgent">;
type Reader = Pick<NativeExecutionResults, "read">;
/** Every request of this delivery and what became of it. The names of the
 * requests follow from the plan, so no list of them has to be kept. */
export async function readSteps(sdk: Sdk, reader: Reader, organizationId: string, plan: Plan, entries: readonly Entry[]): Promise<Step[]> {
  const out: Step[] = [];
  const last = Math.min(plan.limits.versions, 1 + Math.max(0, ...entries.flatMap((e) => (e.decision.kind === "rework" ? [e.decision.version] : []))));
  for (const role of ["make", "check"] as const)
    for (const agent of assigned(plan, entries, role)) {
      const permission = await sdk.directAgent.findPermissionForAgent(organizationId, agent);
      if (!permission) continue;
      for (let version = 1; version <= last; version++)
        for (let attempt = 1; attempt <= plan.limits.tries; attempt++) {
          const message = await sdk.directAgent.findMessage(permission.id, await stepToken(plan, { role, agent, version, attempt }));
          if (!message) break;
          const step: Step = { role, agent, version, attempt, run: null, state: null, sentAtMs: Number(message.created_at_ms), endedAtMs: null, deadlineMs: Number(message.expires_at_ms), calls: 0, body: null };
          const { executionId, approval } = await sdk.directAgent.getMessageLinks(message.id);
          if (executionId) {
            const { run, response } = await reader.read(executionId, agent);
            const claim = await sdk.directAgent.getClaim(permission.id, executionId);
            const ended = [2, 3, 5].includes(run.state);
            Object.assign(step, {
              run: run.id,
              state: run.state,
              endedAtMs: ended ? Number(run.updated_at_ms) : null,
              calls: Number(claim.settled ? claim.spent : claim.reserved),
              body: ended ? await reportBody(role, response?.result) : null,
            });
          } else if (approval && approval.state === 2) step.deadlineMs = Math.min(step.deadlineMs, step.sentAtMs); // Refused: it can never start.
          out.push(step);
        }
    }
  return out;
}

/** What to do next to get one request to its Agent. */
export function stageOf(input: { permitted: boolean; view: Pick<DirectMessageView, "message" | "approval" | "result" | "reasons"> | null; capability: boolean; canSend: boolean; nowMs: number }): Stage {
  const { view } = input;
  if (view?.result) return view.result.run.state === 0 && input.canSend ? "send" : "wait";
  if (view && input.nowMs >= Number(view.message.expires_at_ms)) return "over";
  if (!input.permitted) return view ? "over" : "permission";
  if (!view) return "message";
  if (view.approval) {
    if (view.approval.state === 0) return "decision";
    if (view.approval.state !== 1) return "over";
  } else if (view.reasons.length) return "approval";
  return input.capability ? "run" : "capability";
}

type Description = Awaited<ReturnType<NativeDirectAgent["describe"]>>;
export function permitted(d: Pick<Description, "permission" | "managed" | "member" | "humanGeneration">, nowMs: number) {
  const p = d.permission;
  return !!p && !p.revoked && p.human_generation === d.humanGeneration && p.managed_version === d.managed.version && p.membership_id === d.member.id && p.membership_version === d.member.version && Number(p.expires_at_ms) > nowMs;
}
/** The least a standing permission can hold: reading the Agent's status. A
 * patch or a check then always needs approval of its own exact paths. An
 * existing permission is renewed as it is. */
export function leastPermission(d: Pick<Description, "permission" | "policy" | "member">, nowMs: number): Extract<DirectOperation, { kind: "permission" }> {
  const policy = d.policy ?? { actions: ["status" as const], paths: { "file.read": ["docs"] }, maxCalls: "0", budgetLimit: "0", expiresAtMs: "0" };
  return { kind: "permission", expectedVersion: d.permission?.version ?? null, policy: { ...policy, expiresAtMs: String(Math.min(nowMs + 7 * 24 * 3_600_000, Number(d.member.expires_at_ms))) } };
}

type Controller = Pick<NativeDirectAgent, "describe" | "message" | "query" | "prepare" | "submit" | "canSend" | "send">;
export class NativeSending implements Sending {
  private view: DirectMessageView | null = null;
  private description: Description | null = null;
  private capability: string | null = null;
  constructor(
    private readonly chain: ChainReadSession,
    private readonly agent: Controller,
    private readonly operation: Extract<DirectOperation, { kind: "message" }>,
  ) {}
  async stage(): Promise<Stage> {
    const d = (this.description = await this.agent.describe());
    const found = d.permission ? await this.chain.sdk.directAgent.findMessage(d.permission.id, this.operation.messageToken) : null;
    this.view = found ? await this.agent.message(found.id) : null;
    // The same name must carry the same request.
    if (this.view && JSON.stringify([this.view.message.action, this.view.request.task, this.view.request.bounds]) !== JSON.stringify([this.operation.action, this.operation.request.task, this.operation.request.bounds])) throw new DirectAgentError("state_changed");
    this.capability = null;
    if (this.view && !this.view.result) {
      const prior = await this.agent.query(`direct-capability:${this.view.message.id}`);
      if (prior?.status === "confirmed") this.capability = await this.issued(prior);
    }
    return stageOf({ permitted: permitted(d, Date.now()), view: this.view, capability: !!this.capability, canSend: !!this.view && this.agent.canSend(this.view.message.id), nowMs: Date.now() });
  }
  private async issued(value: SelfPayTransactionOutcome): Promise<string> {
    const type = await this.chain.sdk.client.coreType("remote_authority", "RemoteCapability");
    const made = value.transaction?.effects.changedObjects.filter((o) => o.idOperation === "Created" && value.transaction!.objectTypes?.[o.objectId] === type) ?? [];
    if (made.length !== 1) throw new DirectAgentError("invalid_source");
    return made[0].objectId;
  }
  async prepare(): Promise<Prepared> {
    const stage = await this.stage();
    const messageId = this.view?.message.id ?? "";
    const op: DirectOperation | null =
      stage === "permission"
        ? leastPermission(this.description!, Date.now())
        : stage === "message"
          ? this.operation
          : stage === "decision"
            ? { kind: "decision", messageId, approve: true }
            : stage === "approval" || stage === "capability"
              ? { kind: stage, messageId }
              : stage === "run"
                ? { kind: "run", messageId, capabilityId: this.capability! }
                : null;
    if (!op) throw new DirectAgentError("state_changed");
    const quote = await this.agent.prepare(op);
    if ("status" in quote) return quote.status;
    return { fee: BigInt(quote.estimatedGas), submit: async () => (await this.agent.submit(quote)).status };
  }
  /** Once. Only the session that signed the Run still holds the command, so a
   * restart cannot deliver it a second time. */
  async send() {
    await this.agent.send(this.view!.message.id, async () => {});
  }
}

export class NativeDelivery implements DeliveryApi {
  private readonly ledger: RecordLedger;
  private readonly logicalId: string;
  constructor(
    private readonly s: Session,
    private readonly okr: Okr,
    review: Pick<Review, "recordId">,
    private readonly invoke: NativeInvoke,
    private readonly journal: TransactionJournal,
  ) {
    this.ledger = new RecordLedger(s.chain, s.signer, s.grantId, s.organizationId, invoke, journal);
    this.logicalId = deliveryLogicalId(okr, review);
  }
  async load(): Promise<Loaded> {
    const history = await this.ledger.history("evidence", this.logicalId);
    const saved = parseDelivery(history, this.okr);
    const reader = new NativeExecutionResults(this.s.chain, this.s.signer, this.s.grantId, this.s.organizationId, this.invoke);
    return { revision: history.revision, saved, steps: saved ? await readSteps(this.s.chain.sdk, reader, this.s.organizationId, saved.plan, saved.entries) : [] };
  }
  async decide(plan: Plan, revision: string, decision: Decision, guard: () => Promise<void>): Promise<Prepared> {
    const q: SelfPayFeeQuote | SelfPayTransactionOutcome = await this.ledger.prepare({
      // The same decision at the same place has one name: a second press finds the first.
      requestId: `team-delivery:${revision}:${await reportHash(JSON.stringify([plan, decision]))}`,
      kind: "evidence",
      logicalId: this.logicalId,
      expectedRevision: revision,
      value: { schema: DELIVERY_SCHEMA, plan, decision },
      guard,
    });
    if ("status" in q) return q.status;
    return {
      fee: BigInt(q.estimatedGas),
      submit: async () => {
        const outcome = await this.ledger.submit(q);
        if (outcome.status === "confirmed") await awaitTransactionVisible(this.s.chain, outcome).catch(() => false);
        return outcome.status;
      },
    };
  }
  async open(plan: Plan, entries: Entry[], state: State): Promise<Sending> {
    const next = state.next;
    if (!next) throw new TeamDeliveryError("not_allowed");
    const agent = new NativeDirectAgent(this.s.chain, this.s.signer, this.s.grantId, this.s.organizationId, next.agent, this.invoke, this.journal);
    return new NativeSending(this.s.chain, agent, { kind: "message", messageToken: await stepToken(plan, next), ...requestFor(plan, entries, state) });
  }
}
/** The exact request that is due, and the permission it is sent under. */
export function requestFor(plan: Plan, entries: readonly Entry[], state: State) {
  const next = state.next!;
  if (next.role === "check") return { action: "file.read" as const, request: checkRequest(plan, next.version, patchOf(state) as { hash: string; text: string }) };
  const back = entries.flatMap((e) => (e.decision.kind === "rework" && e.decision.version === next.version - 1 ? [e.decision] : [])).at(-1);
  return { action: "file.write" as const, request: makeRequest(plan, next.version, next.paths, back) };
}
