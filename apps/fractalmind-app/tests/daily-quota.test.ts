import assert from "node:assert/strict";
import test from "node:test";
import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { DailyQuotaForm, DailyQuotaView, OFFSETS, offsetText, quotaChange, resetText } from "../src/DailyQuota";

const zh = (a: string) => a;
const daily = { limit: 10n, utcOffsetMinutes: 480, spent: 6n, reserved: 3n, left: 1n, resetsAtMs: BigInt(Date.parse("2027-01-02T16:00:00Z")) };

test("the reset is shown in the quota's zone, not the device's", () => {
  assert.equal(resetText(daily), "2027-01-03 00:00 UTC+8");
  assert.equal(offsetText(-570), "UTC-9:30");
  const html = renderToStaticMarkup(h(DailyQuotaView, { daily, t: zh }));
  assert.ok(html.includes("6 + 3 / 10") && html.includes("2027-01-03 00:00 UTC+8"));
  for (const m of OFFSETS) assert.ok(m >= -720 && m <= 840 && m % 15 === 0, String(m));
});

test("nothing can be saved that changes nothing or that the contract refuses", () => {
  const change = (limit: string, offset = 480) => quotaChange(daily, limit, offset, "20");
  assert.deepEqual([change("10"), change("21"), change(""), change("-1"), change("1e2"), change("12"), change("10", 0), change("0")], ["same", "invalid", "invalid", "invalid", "invalid", "change", "change", "change"]);
  assert.equal(quotaChange(null, "10", 0, "20"), "change");
  const html = renderToStaticMarkup(h(DailyQuotaForm, { daily, supported: true, budgetLimit: "20", disabled: false, t: zh, onSubmit: () => {} }));
  // Opened on the current value, there is nothing to save, and it can be removed.
  assert.match(html, /<button disabled="">预览费用/);
  assert.match(html, /<button class="secondary">取消每日上限/);
  assert.ok(html.includes("之前没有用掉的消息、审批和执行权限都会失效"));
});

test("a contract without the limit offers none, and an unchecked one does not claim so", () => {
  const html = (supported: boolean | null) => renderToStaticMarkup(h(DailyQuotaForm, { daily: null, supported, budgetLimit: "20", disabled: false, t: zh, onSubmit: () => {} }));
  assert.ok(html(false).includes("还没有每日额度") && !html(false).includes("<input"));
  assert.ok(html(null).includes("<input") && !html(null).includes("还没有每日额度"));
});
