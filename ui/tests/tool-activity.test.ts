import { expect, test } from "bun:test";
import type { UsageEvent, UsageSummary } from "../kit/api";
import { activityOf, answeringAccounts } from "../kit/pages/toolActivity";

const NOW = Date.parse("2026-12-25T10:20:00Z");

test("a tool's activity is its own key's requests in the last 24 hours, by hour", () => {
  const usage = {
    split: [
      {
        name: "k1",
        series: [
          { start: "2026-12-25T10:00:00Z", requests: 2 },
          { start: "2026-12-25T08:00:00Z", requests: 3 },
          { start: "2026-12-24T11:00:00Z", requests: 1 },
          { start: "2026-12-24T10:00:00Z", requests: 50 },
        ],
      },
      { name: "k2", series: [{ start: "2026-12-25T10:00:00Z", requests: 9 }] },
    ],
  } as unknown as UsageSummary;
  const got = activityOf(usage, "k1", NOW);
  expect(got?.day).toBe(6);
  expect(got?.hours).toHaveLength(24);
  expect([got?.hours[0], got?.hours[21], got?.hours[23]]).toEqual([1, 3, 2]);
  expect(activityOf(usage, "k3", NOW)?.day).toBe(0);
});

test("activity is unknown, not zero, until usage is read or when the tool has no key", () => {
  expect(activityOf(undefined, "k1", NOW)).toBeUndefined();
  expect(activityOf({} as UsageSummary, "k1", NOW)).toBeUndefined();
  expect(activityOf({ split: [] } as unknown as UsageSummary, undefined, NOW)).toBeUndefined();
});

test("each account that answered is named once, newest first, and failures name none", () => {
  const events = [
    { id: "4", account: "a", failed: true },
    { id: "3", account: "b" },
    { id: "2", account: "a" },
    { id: "1", account: "b" },
    { id: "0" },
  ] as UsageEvent[];
  expect(answeringAccounts(events).map((e) => e.id)).toEqual(["3", "2"]);
});
