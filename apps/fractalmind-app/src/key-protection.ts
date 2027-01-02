import { call, NativeDeviceError, type NativeInvoke } from "./native-device";

/** How this platform protects the stored device keys, as the native side
 * reports it. The App shows this as is and never infers a higher level. */
export type KeyProtection = Readonly<{
  store:
    | "appleKeychain"
    | "androidKeystore"
    | "windowsCredentialManager"
    | "secretService";
  hardware: boolean | null;
  userPresence: boolean;
}>;
export const STORE_NAMES: Record<KeyProtection["store"], [string, string]> = {
  appleKeychain: ["系统钥匙串", "System Keychain"],
  androidKeystore: ["Android Keystore", "Android Keystore"],
  windowsCredentialManager: ["Windows 凭据管理器", "Windows Credential Manager"],
  secretService: ["系统密钥环", "System keyring"],
};

export async function keyProtection(
  invoke: NativeInvoke,
): Promise<KeyProtection> {
  const value = (await call(invoke, "fm_device_key_protection", {})) as Record<
    string,
    unknown
  > | null;
  if (
    !value ||
    typeof value.store !== "string" ||
    !Object.hasOwn(STORE_NAMES, value.store) ||
    !(value.hardware === null || typeof value.hardware === "boolean") ||
    typeof value.userPresence !== "boolean"
  )
    throw new NativeDeviceError("invalid_response");
  return Object.freeze({
    store: value.store as KeyProtection["store"],
    hardware: value.hardware,
    userPresence: value.userPresence,
  });
}

/** One sentence on what the level means for the person. */
export function protectionSummary(p: KeyProtection): [string, string] {
  if (p.hardware && p.userPresence)
    return [
      "密钥由安全芯片保护，解锁时需要验证是你本人。",
      "A security chip protects the keys, and unlocking checks that it is you.",
    ];
  if (p.userPresence)
    return [
      "解锁时需要验证是你本人，但没有确认由安全芯片保护。",
      "Unlocking checks that it is you, but protection by a security chip is not confirmed.",
    ];
  return [
    "解锁时不需要指纹或密码。能以你的身份在这台设备上运行的程序，可能读到这些密钥。",
    "Unlocking needs no fingerprint or password. Software that runs as you on this device may be able to read these keys.",
  ];
}
