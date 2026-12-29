import { expect, test } from "bun:test";
import type { QuotaLimit, QuotaReply } from "../kit/api";
import { heldAt, historyPath } from "../kit/charts";
import { limitHistory, weekBars } from "../kit/pages/accountPanel.helpers";

const HOUR = 3_600_000;
const now = new Date(2026, 4, 8, 11, 0).getTime();
const ago = (hours: number) => new Date(now - hours * HOUR).toISOString();
const reading = (hours: number, used: number, id = "five"): QuotaReply => ({
  fetched_at: ago(hours),
  quota: { limits: [{ id, used_percent: used, window_seconds: 18_000 }] },
});
const five: QuotaLimit = { id: "five", used_percent: 20, window_seconds: 18_000 };

test("a 5-hour limit's history is its last day, starting from what was known when the day began", () => {
  const points = limitHistory(
    [reading(40, 90), reading(30, 70), reading(20, 40), reading(1, 20), reading(1, 5, "other")],
    five,
    now,
  );
  expect(points.map((p) => [(now - p.at) / HOUR, p.value])).toEqual([
    [24, 30],
    [20, 60],
    [1, 80],
  ]);
});

test("a weekly limit keeps seven days, and one reading alone draws nothing", () => {
  const weekly = { ...five, window_seconds: 7 * 86_400 };
  expect(limitHistory([reading(40, 90), reading(30, 70)], weekly, now)).toHaveLength(2);
  expect(limitHistory([reading(3, 70)], weekly, now)).toEqual([]);
  expect(limitHistory(undefined, weekly, now)).toEqual([]);
  expect(
    limitHistory([reading(3, 7), reading(2, 8)], { id: "five", remaining: 4, unit: "usd" }, now),
  ).toEqual([]);
});

test("a reset is drawn as a jump when it was read, not as a slow climb", () => {
  const points = [
    { at: 0, value: 50 },
    { at: 10, value: 20 },
    { at: 20, value: 100 },
  ];
  const same = (v: number) => v;
  expect(historyPath(points, same, same, 30)).toBe("M0.0,50.0L10.0,20.0H20.0V100.0H30.0");
  expect(heldAt(points, 15)?.value).toBe(20);
  expect(heldAt(points, -5)?.value).toBe(50);
});

test("the week's requests fall into even bars, the newest last", () => {
  const bars = weekBars(
    [
      { start: ago(155), requests: 2, failure_count: 0, total_tokens: 0 },
      { start: ago(1), requests: 3, failure_count: 0, total_tokens: 0 },
      { start: ago(0), requests: 1, failure_count: 0, total_tokens: 0 },
    ],
    now,
  );
  expect(bars).toHaveLength(26);
  expect(bars[0]).toBe(2);
  expect(bars[25]).toBe(4);
  expect(bars.reduce((a, b) => a + b, 0)).toBe(6);
});

for (const [zone, start] of [
  ["Asia/Kolkata", "2026-05-01T18:00:00Z"],
  ["Asia/Kathmandu", "2026-05-01T18:00:00Z"],
  ["Australia/Sydney", "2026-04-01T13:00:00Z"],
  ["Australia/Sydney", "2026-09-30T14:00:00Z"],
] as const) {
  test(`six-hour bars start a new block at hour seven in ${zone} from ${start}`, () => {
    const previous = process.env.TZ;
    try {
      process.env.TZ = zone;
      const first = Date.parse(start);
      const series = [0, 6, 24, 156].map((hour) => ({
        start: new Date(first + hour * HOUR).toISOString(),
        requests: 1,
        failure_count: 0,
        total_tokens: 0,
      }));
      const bars = weekBars(series, first + 156 * HOUR);
      expect(bars.slice(0, 5)).toEqual([1, 1, 0, 0, 1]);
      expect(bars).toHaveLength(27);
      expect(bars.at(-1)).toBe(1);
      expect(bars.reduce((a, b) => a + b, 0)).toBe(4);
    } finally {
      if (previous === undefined) delete process.env.TZ;
      else process.env.TZ = previous;
    }
  });
}
