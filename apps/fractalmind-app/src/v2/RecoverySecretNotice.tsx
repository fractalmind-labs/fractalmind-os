// Startup check (#59): recovery entropy that outlived setup or recovery.
import { useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { RecoveryCodeCheck } from "../RecoveryCodeCheck";
import type { NativeInvoke } from "../native-device";
import {
  confirmRecoveryCode,
  recoverySecretAction,
  recoverySecretStatus,
  removeRecoverySecret,
  revealRecoveryCode,
} from "../recovery-secret";
import { useApp } from "./store";
import { Icon, useT } from "./ui";

const transport: NativeInvoke = (command, args) => invoke(command, args);

/** Removes a confirmed leftover without asking. An unconfirmed one may be the
 * person's only copy, so they are asked to save and check it first. Uses only
 * live chain reads, never the cached snapshot. */
export function RecoverySecretNotice() {
  const app = useApp();
  const t = useT();
  const session = app.device.session;
  const identity = app.chain.identity;
  const grants = identity?.grants.value;
  const network = app.profile?.network;
  const profile = session.state === "unlocked" ? session.profile : null;
  const device = session.state === "unlocked" ? session.device.address : null;
  const [state, setState] = useState<"none" | "confirm" | "failed">("none"),
    [attempt, setAttempt] = useState(0),
    [open, setOpen] = useState(false),
    [busy, setBusy] = useState(false),
    [code, setCode] = useState("");
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const recoveryAddress = identity?.human.recovery_address;
  useEffect(() => {
    setState("none");
    setOpen(false);
    setCode("");
    if (!profile || !device || !network || !identity || !grants) return;
    let current = true;
    void (async () => {
      const status = await recoverySecretStatus(transport, profile, network);
      const action = recoverySecretAction(status, device, {
        human: identity.human,
        grants,
      });
      if (action === "remove")
        await removeRecoverySecret(transport, profile, network, identity.human.recovery_address);
      else if (current) setState(action);
    })().catch(() => current && setState("failed"));
    return () => {
      current = false;
    };
  }, [profile, device, network, recoveryAddress, identity?.human.generation, !!grants, attempt]);

  if (state === "none" || !profile || !network) return null;
  const run = async <T,>(work: () => Promise<T>) => {
    setBusy(true);
    try {
      return await work();
    } catch {
      if (live.current) setState("failed");
      return undefined;
    } finally {
      if (live.current) setBusy(false);
    }
  };
  return (
    <div className="note warn" role="status" style={{ marginBottom: 16 }}>
      <Icon name="shield" />
      <div>
        {state === "failed" ? (
          <>
            <div className="strong">{t("没能从这台设备删除恢复码", "The recovery code could not be removed from this device")}</div>
            <div className="small">{t("你的身份不受影响。系统凭据库这次没有响应，可以重试；下次启动也会再检查。", "Your identity is not affected. The OS credential store did not respond; you can retry now, and the next start checks again.")}</div>
            <button type="button" className="btn sm" style={{ marginTop: 10 }} onClick={() => setAttempt((n) => n + 1)}>
              {t("重试", "Retry")}
            </button>
          </>
        ) : (
          <>
            <div className="strong">{t("恢复码还留在这台设备上", "The recovery code is still on this device")}</div>
            <div className="small">{t("请确认你手上有一份，App 再把这里的删除。设备授权到期后，只有恢复码能续期，所以没核对过之前不会删除。", "Check that you have your own copy, then the App deletes this one. Once this device's authorization expires only the code can renew it, so nothing is deleted before the check.")}</div>
            {open ? (
              <div className="create-identity" style={{ marginTop: 10 }}>
                <RecoveryCodeCheck
                  t={t}
                  busy={busy}
                  code={code}
                  onShow={() =>
                    void run(async () => {
                      const shown = await revealRecoveryCode(transport, profile, network);
                      if (live.current) setCode(shown);
                    })
                  }
                  onHide={() => setCode("")}
                  onCheck={(entered) =>
                    run(async () => {
                      const ok = await confirmRecoveryCode(transport, profile, network, entered);
                      if (ok && live.current) setAttempt((n) => n + 1);
                      return ok;
                    })
                  }
                />
              </div>
            ) : (
              <button type="button" className="btn primary sm" style={{ marginTop: 10 }} onClick={() => setOpen(true)}>
                {t("核对并删除", "Check and delete")}
              </button>
            )}
          </>
        )}
      </div>
    </div>
  );
}
