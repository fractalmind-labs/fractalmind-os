import {
  call,
  NativeDeviceError,
  profileCheck,
  publicResult,
  type DevicePublic,
  type NativeInvoke,
} from "./native-device";

/** What the OS store still holds of a recovery code. Public material only. */
export type RecoverySecretStatus = Readonly<{
  kind: "none" | "onboarding" | "recovery" | "imported";
  /** The person entered this code back, so the stored copy may go once the
   * chain names its key. */
  confirmed: boolean;
  recovery: DevicePublic | null;
}>;
const KINDS = ["none", "onboarding", "recovery", "imported"] as const;
const CODE = /^FM1:([a-z]+):[0-9a-f]{64}:[0-9a-f]{8}$/;

export async function recoverySecretStatus(
  invoke: NativeInvoke,
  profile: string,
  network: string,
): Promise<RecoverySecretStatus> {
  profileCheck(profile);
  const value = (await call(invoke, "fm_recovery_secret_status", {
    profile,
    network,
  })) as Record<string, unknown> | null;
  const kind = KINDS.find((k) => k === value?.kind);
  if (!value || !kind || typeof value.confirmed !== "boolean")
    throw new NativeDeviceError("invalid_response");
  if (kind === "none") {
    if (value.confirmed || value.recovery !== null)
      throw new NativeDeviceError("invalid_response");
    return Object.freeze({ kind, confirmed: false, recovery: null });
  }
  return Object.freeze({
    kind,
    confirmed: value.confirmed,
    recovery: publicResult(value.recovery, profile),
  });
}

/** Shows a stored code again. Impossible once the secret has been removed. */
export async function revealRecoveryCode(
  invoke: NativeInvoke,
  profile: string,
  network: string,
): Promise<string> {
  profileCheck(profile);
  const code = await call(invoke, "fm_onboarding_reveal", { profile, network });
  if (typeof code !== "string" || CODE.exec(code)?.[1] !== network)
    throw new NativeDeviceError("invalid_response");
  return code;
}

/** Whether the entered code is the stored one. The native vault compares them
 * and remembers a match; nothing is deleted here. */
export async function confirmRecoveryCode(
  invoke: NativeInvoke,
  profile: string,
  network: string,
  entered: string,
): Promise<boolean> {
  profileCheck(profile);
  // A code copied from a note may carry spaces or line breaks.
  const code = entered.replace(/\s+/g, "");
  if (CODE.exec(code)?.[1] !== network) return false;
  try {
    await call(invoke, "fm_recovery_confirm_code", { profile, network, code });
    return true;
  } catch (error) {
    if (
      error instanceof NativeDeviceError &&
      error.code === "invalid_recovery"
    )
      return false;
    throw error;
  }
}

/** Deletes the stored secret. `recoveryAddress` must be what the chain names
 * for this Human now; the vault refuses an unconfirmed or different code. */
export async function removeRecoverySecret(
  invoke: NativeInvoke,
  profile: string,
  network: string,
  recoveryAddress: string,
): Promise<void> {
  profileCheck(profile);
  await call(invoke, "fm_recovery_complete", {
    profile,
    network,
    recoveryAddress,
  });
  if ((await recoverySecretStatus(invoke, profile, network)).kind !== "none")
    throw new NativeDeviceError("native_unavailable");
}

type ChainIdentity = {
  human: { recovery_address: string; generation: string };
  grants: readonly {
    device: string;
    generation: string;
    revoked: boolean;
    org_scope: string | null;
  }[];
};
/** What to do about a secret left behind after setup or recovery:
 * - "remove": it is on chain and the person confirmed the code;
 * - "confirm": it is on chain, but this may be the only copy of the code, so
 *   the person has to save and confirm it first;
 * - "none": nothing is stored, or setup or recovery has not finished. */
export function recoverySecretAction(
  status: RecoverySecretStatus,
  device: string,
  chain: ChainIdentity,
): "none" | "remove" | "confirm" {
  if (
    !status.recovery ||
    status.kind === "imported" ||
    status.recovery.address !== chain.human.recovery_address ||
    !chain.grants.some(
      (g) =>
        g.device === device &&
        !g.revoked &&
        !g.org_scope &&
        g.generation === chain.human.generation,
    )
  )
    return "none";
  return status.confirmed ? "remove" : "confirm";
}
