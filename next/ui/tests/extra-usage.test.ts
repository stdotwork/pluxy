import { expect, test } from "bun:test";
import type { QuotaLimit } from "../kit/api/quota";
import { extraUsageReason } from "../kit/pages/account.helpers";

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
  extra_usage: true,
  used_percent: 2.4,
  ...more,
});

test("the extra-usage row says it is not spent while the plan is used up", () => {
  expect(extraUsageReason([window(100), extra()], false, now)).toContain("Not spent");
  expect(extraUsageReason([window(100), extra()], true, now)).toContain("Being spent");
});

test("the extra-usage row has no reason unless the plan is used up and extra usage has room", () => {
  expect(extraUsageReason([window(60), extra()], false, now)).toBeUndefined();
  expect(extraUsageReason([window(100)], false, now)).toBeUndefined();
  expect(extraUsageReason([window(100), extra({ used_percent: 100 })], false, now)).toBeUndefined();
  expect(
    extraUsageReason([window(100), extra({ used_percent: undefined, note: "Off." })], false, now),
  ).toBeUndefined();
  expect(extraUsageReason([window(100, { feature: true }), extra()], false, now)).toBeUndefined();
  expect(
    extraUsageReason([window(100, { resets_at: (now - 60_000) / 1000 }), extra()], false, now),
  ).toBeUndefined();
  expect(
    extraUsageReason([window(100), extra({ used_percent: undefined, unlimited: true })], false, now),
  ).toContain("Not spent");
});
