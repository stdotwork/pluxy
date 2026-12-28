import { expect, test } from "bun:test";
import type { ActiveRequest } from "../kit/api";
import { coreFilters, filtersOf, NO_FILTERS, queryOf, SLOW_MS } from "../kit/pages/activity";
import { runningState } from "../kit/pages/requestLines";
import { chartView, firstShown } from "../kit/pages/requestsChart";
import { columnWindow, spanOf } from "../kit/pages/usageView";

const NOW = new Date(2026, 11, 26, 15, 30);
const at = (seconds: number) => new Date(NOW.getTime() - seconds * 1_000).toISOString();
const running = (more: Partial<ActiveRequest>): ActiveRequest => ({
  id: "r",
  started_at: at(5),
  provider: "pluxy/claude",
  account: "a",
  ...more,
});
const say = (more: Partial<ActiveRequest>) => runningState(running(more), () => "Work", NOW.getTime());

test("a running request says who it waits on, and shows as slow once it waits long or falls silent", () => {
  expect(say({ provider: undefined })).toEqual({ words: "Choosing an account", slow: false, time: "5 s" });
  expect(say({ progress_at: at(2) })).toEqual({ words: "Waiting on Claude", slow: false, time: "5 s" });
  expect(say({ started_at: at(25), progress_at: at(2) }).slow).toBe(true);
  expect(say({ started_at: at(50), progress_at: at(40) })).toMatchObject({
    words: "Nothing from Claude for 40 s",
    slow: true,
  });
  expect(say({ started_at: at(50), progress_at: at(2), replying: true })).toMatchObject({
    words: "Work is replying",
    slow: false,
  });
  expect(say({ started_at: at(50), progress_at: at(35), replying: true }).slow).toBe(true);
});

test("slow and the days shown live in the address and reach core as filters", () => {
  const f = filtersOf(new URLSearchParams("slow=1&when=today"));
  expect(queryOf(f)).toBe("slow=1&when=today");
  const asked = coreFilters(f);
  expect(asked.min_wait_ms).toBe(String(SLOW_MS));
  expect(new Date(asked.since ?? "").getHours()).toBe(0);
  expect(filtersOf(new URLSearchParams("when=forever")).within).toBeUndefined();
});

test("the chart opens a picked day into its hours and stays there for a picked hour", () => {
  const month = chartView(NO_FILTERS, "", NOW);
  expect(month.range).toBe("30d");
  const day = columnWindow(spanOf(month, NOW), 27, "local");
  const hours = chartView({ ...NO_FILTERS, ...day }, "", NOW);
  expect([hours.range, hours.day]).toEqual(["day", "2026-12-24"]);
  const span = spanOf(hours, NOW);
  const nine = span.starts.findIndex((at) => at.getHours() === 9);
  const hour = columnWindow(span, nine);
  expect(chartView({ ...NO_FILTERS, ...hour }, "", NOW).day).toBe("2026-12-24");
  expect(new Date(hour.since ?? "").getHours()).toBe(9);
  expect(chartView({ ...NO_FILTERS, since: day.since }, "", NOW).range).toBe("7d");
});

test("with no time picked, the chart starts at the first request and shows a week at least", () => {
  const days = (first: number) => Array.from({ length: 30 }, (_, i) => (i >= first ? 2 : 0));
  expect(firstShown(days(20), {})).toBe(20);
  expect(firstShown(days(28), {})).toBe(23);
  expect(firstShown(days(0), {})).toBe(0);
  expect(firstShown(days(20), { within: "30d" })).toBe(0);
  expect(firstShown(days(20), { since: "2026-12-01T00:00:00Z" })).toBe(0);
});
