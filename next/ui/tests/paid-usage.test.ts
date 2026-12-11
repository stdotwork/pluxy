import { expect, test } from "bun:test";
import type { QuotaLimit } from "../kit/api/quota";
import { paidUsageReason } from "../kit/pages/account.helpers";
import { leftOutText } from "../kit/pages/activity";
import { isOutReason } from "../kit/pages/routingPreview.helpers";

const now = Date.UTC(2026, 11, 11, 8, 0, 0);
const soon = (now + 3 * 3600_000) / 1000;
const window = (used: number, more: Partial<QuotaLimit> = {}): QuotaLimit => ({
  id: "five_hour",
  used_percent: used,
  resets_at: soon,
  ...more,
});
const extra = (more: Partial<QuotaLimit> = {}): QuotaLimit => ({
  id: "extra_usage",
  paid: true,
  used_percent: 2.4,
  ...more,
});

test("the extra-usage row says it is not spent while the plan is used up", () => {
  expect(paidUsageReason([window(100), extra()], false, now)).toContain("Not spent");
  expect(paidUsageReason([window(100), extra()], true, now)).toContain("Being spent");
});

test("the extra-usage row has no reason unless the plan is used up and paid extra usage has room", () => {
  expect(paidUsageReason([window(60), extra()], false, now)).toBeUndefined();
  expect(paidUsageReason([window(100)], false, now)).toBeUndefined();
  expect(paidUsageReason([window(100), extra({ used_percent: 100 })], false, now)).toBeUndefined();
  expect(
    paidUsageReason([window(100), extra({ used_percent: undefined, note: "Off." })], false, now),
  ).toBeUndefined();
  expect(paidUsageReason([window(100, { feature: true }), extra()], false, now)).toBeUndefined();
  expect(
    paidUsageReason([window(100, { resets_at: (now - 60_000) / 1000 }), extra()], false, now),
  ).toBeUndefined();
  expect(
    paidUsageReason([window(100), extra({ used_percent: undefined, unlimited: true })], false, now),
  ).toContain("Not spent");
});

test("a used-up window that covers only some models gives no reason: other models still run", () => {
  expect(
    paidUsageReason([window(100, { models: ["opus"] }), window(40), extra()], false, now),
  ).toBeUndefined();
});

test("a left-out account held for paid usage is an out reason with a back time", () => {
  expect(isOutReason("paid_usage")).toBe(true);
  const until = new Date(now + 3 * 3600_000).toISOString();
  expect(leftOutText({ account: "a", state: "paid_usage", until } as never, now)).toContain(
    "paid extra usage not enabled, back",
  );
});
