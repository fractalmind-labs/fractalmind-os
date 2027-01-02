// Replace organization keys and revoke devices (#63), in one signed transaction.
import { useEffect, useMemo, useRef, useState } from "react";
import { invoke, isTauri } from "@tauri-apps/api/core";
import type { SelfPayFeeQuote } from "@fractalmind-labs/fractalmind-sdk";
import { ChainReadSession } from "../chain";
import type { Grant } from "../domain";
import {
  KeyRotation,
  KeyRotationError,
  organizationsWithoutKeys,
  planRotation,
  type RotationPlan,
  type RotationRequest,
} from "../key-rotation";
import { NativeDeviceSigner, type NativeInvoke } from "../native-device";
import type { AppState } from "./store";
import { useApp } from "./store";
import { Btn, Dialog, Icon, shortId, sui, useT, type Translate } from "./ui";

const transport: NativeInvoke = (command, args) => invoke(command, args);

/** This device's root grant. Only a root device may publish keys. */
export function rootGrant(app: AppState): Grant | null {
  if (!isTauri() || app.device.session.state !== "unlocked") return null;
  const address = app.device.session.device.address;
  return (
    app.identity?.grants.value?.find(
      (g) =>
        g.device === address &&
        !g.revoked &&
        g.org_scope === null &&
        g.generation === app.identity!.human.generation &&
        BigInt(g.expires_at_ms) > app.now,
    ) ?? null
  );
}
/** Owned organizations this device has no key for. */
export async function missingKeys(app: AppState): Promise<string[]> {
  const own = rootGrant(app);
  if (!own || !app.deviceProfile || !app.profile || !app.identity) return [];
  return organizationsWithoutKeys(transport, {
    profile: app.deviceProfile,
    network: app.profile.network,
    encryptedKeys: own.encrypted_keys,
    organizationIds: app.identity.organizations
      .filter((o) => o.isActive && o.admin === app.identity!.human.id)
      .map((o) => o.objectId),
  });
}
function failureText(error: unknown, t: Translate) {
  const code = error instanceof KeyRotationError ? error.code : "";
  return code === "state_changed"
    ? t("设备、组织或密钥刚刚有变化，请刷新后重试。什么都没有提交。", "Devices, organizations or keys just changed. Refresh and try again. Nothing was submitted.")
    : t("这次没有完成，原来的密钥仍然有效。请检查网络和余额后重试。", "Not completed; the current keys remain valid. Check the network and balance, then try again.");
}

export function KeyRotationDialog({ request, onClose }: { request: RotationRequest; onClose: () => void }) {
  const app = useApp();
  const t = useT();
  const own = rootGrant(app);
  const identity = app.identity;
  const [quote, setQuote] = useState<SelfPayFeeQuote | null>(null);
  const [busy, setBusy] = useState(false),
    [error, setError] = useState<string | null>(null),
    [status, setStatus] = useState<"confirmed" | "unknown" | null>(null);
  const flow = useRef<KeyRotation | null>(null);
  /** What was submitted. Once confirmed the devices change, so the request no
   * longer plans, but the result still has to be shown. */
  const [done, setDone] = useState<RotationPlan | null>(null);
  const next = useMemo<RotationPlan | null>(() => {
    if (!own || !identity?.grants.value) return null;
    try {
      return planRotation(
        {
          humanId: identity.human.id,
          generation: identity.human.generation,
          clockMs: app.now,
          ownGrantId: own.id,
          grants: identity.grants.value,
          organizations: identity.organizations,
        },
        request,
      );
    } catch {
      return null;
    }
  }, [own?.id, identity, request]);
  const plan = done ?? next;
  const running = (app.snapshot?.okrs.value ?? []).some((row) => row.executions.value?.some((e) => !e.claim.settled));
  async function open() {
    if (!app.profile || !app.deviceProfile || !own) throw new KeyRotationError("not_root_device");
    return (flow.current ??= new KeyRotation(
      new ChainReadSession(app.profile),
      await NativeDeviceSigner.load(transport, app.deviceProfile),
      own.id,
      transport,
    ));
  }
  async function run(step: (rotation: KeyRotation) => ReturnType<KeyRotation["prepare"]>) {
    setBusy(true);
    setError(null);
    try {
      const result = await step(await open());
      if (!("status" in result)) return setQuote(result);
      setQuote(null);
      if (result.status === "failed") return setError(failureText(null, t));
      setDone(plan);
      setStatus(result.status === "confirmed" ? "confirmed" : "unknown");
      app.refresh();
    } catch (e) {
      setQuote(null);
      setError(failureText(e, t));
    } finally {
      setBusy(false);
    }
  }
  const name = (id: string) => identity?.organizations.find((o) => o.objectId === id)?.name || shortId(id);
  const revoking = request.revokeGrantIds.length > 0;
  /** Other people's organizations that a revoked device could read. */
  const foreign = (identity?.organizations ?? [])
    .filter((o) => o.isActive && o.admin !== identity!.human.id && plan?.revoked.some((g) => g.org_scope === null || g.org_scope === o.objectId))
    .map((o) => o.objectId);
  return (
    <Dialog
      title={revoking ? t("撤销设备并更换密钥", "Revoke device and replace keys") : t("更换组织密钥", "Replace organization keys")}
      onClose={busy ? () => {} : onClose}
      footer={
        status === "confirmed" ? (
          <Btn kind="primary" label={t("完成", "Done")} icon="check" onClick={onClose} />
        ) : (
          <div className="row wrap">
            {quote ? (
              <>
                <span className="small muted">{t(`预计手续费：${sui(quote.estimatedGas)}`, `Estimated fee: ${sui(quote.estimatedGas)}`)}</span>
                <Btn kind={revoking ? "danger" : "primary"} label={t("签名并提交", "Sign and submit")} icon="check" disabled={busy} onClick={() => void run((r) => r.submit(quote))} />
              </>
            ) : (
              <Btn kind="primary" label={t("获取费用报价", "Get fee quote")} icon="shield" disabled={busy || !plan} onClick={() => void run((r) => r.prepare(request))} />
            )}
            <Btn kind="ghost" label={t("取消", "Cancel")} disabled={busy} onClick={onClose} />
          </div>
        )
      }
    >
      {!plan ? (
        <div className="note warn">
          <Icon name="lock" />
          <div>{t("需要在已解锁、且有完整管理授权的设备上操作。", "This needs an unlocked device with full management authority.")}</div>
        </div>
      ) : (
        <>
          <dl className="kv">
            {plan.revoked.length > 0 && (
              <>
                <dt>{t("撤销", "Revoke")}</dt>
                <dd>{plan.revoked.map((g) => shortId(g.device, 8)).join(" · ")}</dd>
              </>
            )}
            {plan.organizationIds.length > 0 && (
              <>
                <dt>{t("更换密钥的组织", "New keys for")}</dt>
                <dd>{plan.organizationIds.map(name).join(" · ")}</dd>
                <dt>{t("会收到新密钥", "Who gets them")}</dt>
                <dd>{[t("本设备", "This device"), ...plan.recipients.map((g) => shortId(g.device, 8)), t("恢复备份", "Recovery backup")].join(" · ")}</dd>
              </>
            )}
          </dl>
          <p className="small muted">
            {plan.organizationIds.length > 0 &&
              t("以后写入的内容只有新密钥能读，旧内容仍可读。", "Only the new keys can read what is written from now on. Earlier content stays readable. ")}
            {revoking && t("被撤销的设备已经拿到的密钥和下载过的内容收不回来。", "A revoked device keeps the keys and content it already has.")}
          </p>
          {foreign.length > 0 && (
            <div className="note warn">
              <Icon name="alert" />
              <div>
                {t(
                  `${foreign.map(name).join(" · ")} 不由你管理，这里不会更换它的密钥。请告诉它的管理员。`,
                  `You do not administer ${foreign.map(name).join(" · ")}, so its key is not replaced here. Tell its administrator.`,
                )}
              </div>
            </div>
          )}
          {running && plan.organizationIds.length > 0 && (
            <div className="note warn">
              <Icon name="alert" />
              <div>{t("还有任务在执行。更换后，它们按旧密钥写回的结果会被拒绝。不急的话，建议等任务结束再换。", "Work is still running. After the change, results it writes with the old key are refused. Unless this is urgent, wait until it finishes.")}</div>
            </div>
          )}
        </>
      )}
      {status && (
        <div className={`note ${status === "confirmed" ? "ok" : "warn"}`} role="status">
          <Icon name={status === "confirmed" ? "check" : "help"} />
          <div>
            {status === "confirmed"
              ? plan && !plan.organizationIds.length
                ? t("链上已确认。这台设备已撤销。", "Confirmed on chain. The device is revoked.")
                : t("链上已确认。新密钥已经生效。", "Confirmed on chain. The new keys are in use.")
              : t("结果还没确认。请稍后再打开查询，不会重复提交。", "The result is not confirmed yet. Open this again later to check; nothing is submitted twice.")}
          </div>
        </div>
      )}
      {error && (
        <div className="note warn" role="alert">
          <Icon name="help" />
          <div>{error}</div>
        </div>
      )}
    </Dialog>
  );
}

/** An owned organization without a key cannot store goals or messages. Offer
 * to create its first key, instead of failing later in some other flow. */
export function MissingKeysNotice() {
  const app = useApp();
  const t = useT();
  const [missing, setMissing] = useState<string[]>([]);
  const [request, setRequest] = useState<RotationRequest | null>(null);
  const own = app.chain.identity ? rootGrant(app) : null;
  const organizations = app.chain.identity?.organizations.map((o) => o.objectId).join(",");
  useEffect(() => {
    let live = true;
    setMissing([]);
    if (own)
      missingKeys(app).then(
        (ids) => live && setMissing(ids),
        () => undefined,
      );
    return () => {
      live = false;
    };
  }, [own?.id, own?.version, organizations]);
  const names = missing.map((id) => app.identity?.organizations.find((o) => o.objectId === id)?.name || shortId(id)).join(" · ");
  return (
    <>
      {missing.length > 0 && (
        <div className="note warn" role="status" style={{ marginBottom: 16 }}>
          <Icon name="lock" />
          <div>
            <div className="strong">{t(`这些组织还没有密钥：${names}`, `No key yet for: ${names}`)}</div>
            <div className="small">{t("在恢复身份或更换密钥之后新建的组织，要先创建密钥，才能保存目标和消息。", "Organizations created after a recovery or a key change need their first key before goals and messages can be saved.")}</div>
            <Btn size="sm" kind="primary" className="mt-8" label={t("创建密钥", "Create keys")} icon="lock" onClick={() => setRequest({ organizationIds: missing, revokeGrantIds: [] })} />
          </div>
        </div>
      )}
      {request && <KeyRotationDialog request={request} onClose={() => setRequest(null)} />}
    </>
  );
}
