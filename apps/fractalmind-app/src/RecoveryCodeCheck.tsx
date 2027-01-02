import { useState } from "react";

/** Shows a recovery code and has the person enter it back. A tick box cannot
 * tell a saved code from a skipped one, and after setup the App deletes its
 * own copy, so this is the last chance to notice a missing or mistyped one. */
export function RecoveryCodeCheck({
  t,
  busy,
  code,
  note,
  onShow,
  onHide,
  onCheck,
}: {
  t: (zh: string, en: string) => string;
  busy: boolean;
  /** The code while it is on screen, otherwise empty. */
  code: string;
  note?: string;
  onShow: () => void;
  onHide: () => void;
  /** Resolves to false when the entered code is not the stored one. */
  onCheck: (entered: string) => Promise<boolean | undefined>;
}) {
  const [entered, setEntered] = useState(""),
    [mismatch, setMismatch] = useState(false);
  if (code)
    return (
      <div className="recovery-display">
        <strong>{t("保存这一份恢复码", "Save this recovery code")}</strong>
        <code className="long-id">{code}</code>
        <p>
          {t(
            "只要这一份恢复码就能在所有设备丢失后找回身份；任何持有它的人都能恢复你的身份。设置完成后，App 会从这台设备上删除它，之后无法再显示。",
            "This one code recovers your identity if every device is lost; anyone holding it can do the same. After setup the App deletes it from this device and cannot show it again.",
          )}
        </p>
        {note && <p>{note}</p>}
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={onHide}
        >
          {t("我已保存，输入核对", "I saved it, check my copy")}
        </button>
      </div>
    );
  return (
    <form
      className="recovery-display"
      onSubmit={(e) => {
        e.preventDefault();
        void onCheck(entered).then((ok) => {
          setMismatch(ok === false);
          if (ok) setEntered("");
        });
      }}
    >
      <label>
        {t(
          "从你保存的地方输入或粘贴恢复码",
          "Enter or paste the code from where you saved it",
        )}
        <input
          value={entered}
          disabled={busy}
          autoComplete="off"
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          maxLength={200}
          aria-invalid={mismatch}
          onChange={(e) => {
            setEntered(e.target.value);
            setMismatch(false);
          }}
        />
      </label>
      {mismatch && (
        <p role="alert">
          {t(
            "和这台设备上的恢复码不一致。请重新显示并检查你保存的那一份。",
            "This is not the code on this device. Show it again and check your copy.",
          )}
        </p>
      )}
      <div className="actions">
        <button
          type="submit"
          className="primary"
          disabled={busy || !entered.trim()}
        >
          {t("核对恢复码", "Check the code")}
        </button>
        <button type="button" disabled={busy} onClick={onShow}>
          {t("显示恢复码", "Show recovery code")}
        </button>
      </div>
    </form>
  );
}
