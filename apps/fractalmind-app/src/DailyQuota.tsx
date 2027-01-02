// A limit per day on a standing permission (#52). It counts tool calls in one
// fixed zone, set by a person; the device's own zone is only the suggestion.
import { useState } from "react";
import type { DailyQuota } from "@fractalmind-labs/fractalmind-sdk";

type T = (zh: string, en: string) => string;

export function offsetText(minutes: number) {
  const m = Math.abs(minutes);
  return `UTC${minutes < 0 ? "-" : "+"}${Math.floor(m / 60)}${m % 60 ? `:${String(m % 60).padStart(2, "0")}` : ""}`;
}
/** The reset as a clock in the quota's zone shows it. */
export function resetText(daily: Pick<DailyQuota, "resetsAtMs" | "utcOffsetMinutes">) {
  const at = new Date(Number(daily.resetsAtMs) + daily.utcOffsetMinutes * 60000).toISOString();
  return `${at.slice(0, 10)} ${at.slice(11, 16)} ${offsetText(daily.utcOffsetMinutes)}`;
}
/** Every whole hour, and the offsets in use that are not. */
export const OFFSETS = [...Array.from({ length: 27 }, (_, i) => (i - 12) * 60), -570, -210, 210, 270, 330, 345, 390, 525, 570, 630, 765].sort((a, b) => a - b);

export function DailyQuotaView({ daily, t }: { daily: DailyQuota; t: T }) {
  return (
    <p>
      {t("今日工具额度", "Tools today")}: {String(daily.spent)} + {String(daily.reserved)} / {String(daily.limit)}
      <br />
      <small>
        {t(`已用 + 执行中 / 每日上限。${resetText(daily)} 重新开始；跨日仍在执行的会计入新的一天。`, `Spent + in flight / limit per day. It starts again at ${resetText(daily)}. Work still running then counts on the new day.`)}
      </small>
    </p>
  );
}

/** Whether saving would change something, and something the contract takes. */
export function quotaChange(daily: Pick<DailyQuota, "limit" | "utcOffsetMinutes"> | null, limit: string, utcOffsetMinutes: number, budgetLimit: string): "invalid" | "same" | "change" {
  if (!/^(0|[1-9][0-9]{0,19})$/.test(limit) || BigInt(limit) > BigInt(budgetLimit)) return "invalid";
  return daily && BigInt(limit) === daily.limit && utcOffsetMinutes === daily.utcOffsetMinutes ? "same" : "change";
}
export function DailyQuotaForm({
  daily,
  supported,
  budgetLimit,
  disabled,
  t,
  onSubmit,
}: {
  daily: DailyQuota | null;
  /** null: could not be checked. */
  supported: boolean | null;
  budgetLimit: string;
  disabled: boolean;
  t: T;
  onSubmit: (limit: string | null, utcOffsetMinutes: number) => void;
}) {
  const here = -new Date().getTimezoneOffset();
  const [limit, setLimit] = useState(daily ? String(daily.limit) : "");
  const [offset, setOffset] = useState(daily?.utcOffsetMinutes ?? (OFFSETS.includes(here) ? here : 0));
  const change = quotaChange(daily, limit, offset, budgetLimit);
  if (supported === false)
    return <p className="muted">{t("当前连接的合约版本还没有每日额度。", "The connected contract version has no daily limit yet.")}</p>;
  const choices = OFFSETS.includes(offset) ? OFFSETS : [...OFFSETS, offset].sort((a, b) => a - b);
  return (
    <details>
      <summary>{daily ? t("更改每日额度", "Change the daily limit") : t("设置每日额度", "Set a daily limit")}</summary>
      <fieldset disabled={disabled}>
        <p>
          {t(
            "只限制会调用工具的消息，提问和查询状态不受影响。今天的额度用完后，仍可以单独审批一条消息。",
            "Only messages that use tools are limited; questions and status are not. When today's allowance is used up, a single message can still be approved.",
          )}
        </p>
        <label>
          {t("每天最多调用工具", "Maximum tools per day")}
          <input type="number" min="0" max={budgetLimit} value={limit} onChange={(e) => setLimit(e.target.value)} />
        </label>
        <label>
          {t("按哪个时区计算一天", "Zone that decides when a day starts")}
          <select value={offset} onChange={(e) => setOffset(Number(e.target.value))}>
            {choices.map((m) => (
              <option key={m} value={m}>
                {offsetText(m)}
                {m === here ? t("（本机）", " (this device)") : ""}
              </option>
            ))}
          </select>
        </label>
        <p>
          {t(
            "时区固定，不随夏令时变化。保存后权限升为新版本，之前没有用掉的消息、审批和执行权限都会失效。今天已用的不会清零。",
            "The offset is fixed and does not follow daylight saving. Saving makes a new version of the permission: earlier unused messages, approvals and capabilities stop working. What was used today is kept.",
          )}
        </p>
        {limit && change === "invalid" && <p role="alert">{t(`需要 0 到总额度 ${budgetLimit} 之间的整数。`, `Use a whole number from 0 to the total of ${budgetLimit}.`)}</p>}
        <div className="button-row">
          <button disabled={change !== "change"} onClick={() => onSubmit(limit, offset)}>
            {t("预览费用", "Review fee")}
          </button>
          {daily && (
            <button className="secondary" onClick={() => onSubmit(null, daily.utcOffsetMinutes)}>
              {t("取消每日上限，预览费用", "Remove the daily limit · review fee")}
            </button>
          )}
        </div>
      </fieldset>
    </details>
  );
}
