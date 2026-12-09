import { expect, test } from "bun:test";
import { backText, resetText } from "../kit/base/when";
import { clockText } from "../kit/time";

const at = (day: number, hour: number, minute: number) => new Date(2026, 10, day, hour, minute).getTime();

test("a reset says how long and when, in one quota language", () => {
  const now = at(30, 12, 6);
  expect(resetText(at(30, 14, 20), now, "en-GB")).toBe("resets in 2h 14m · 14:20");
  expect(resetText(now - 1, now, "en-GB")).toBe("Reset available");
});

test("the clock shows the time today, the weekday this week, and the date after", () => {
  const now = at(30, 12, 0);
  expect(clockText(at(30, 18, 5), now, "en-GB")).toBe("18:05");
  expect(clockText(at(32, 9, 30), now, "en-GB")).toMatch(/^\p{L}+ 09:30$/u);
  expect(clockText(at(40, 9, 30), now, "en-GB")).toBe("10 Dec");
});

test("a pooled refill says what comes back and when", () => {
  const now = at(30, 12, 0);
  expect(backText(18, at(30, 14, 0), now, "en-GB")).toBe("18% more comes back in 2h · 14:00");
});
