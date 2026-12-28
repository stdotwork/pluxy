import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import type { Account } from "../kit/api/accounts";
import type { UsageBucket } from "../kit/api/usage";
import type { UsageEvent } from "../kit/api/usageEvents";
import { providersOf } from "../kit/pages/home.helpers";
import { accountTiles, shownOf, unusedSoon } from "../kit/pages/homeAccounts";
import { outProblems, toolProblems } from "../kit/pages/homeProblems";
import { daysAt, homeQueries, surgeOf, trendOf } from "../kit/pages/homeToday";
import type { Windows } from "../kit/parts/hooks";

const HOUR = 3_600_000;
const NOW = Date.parse("2026-12-10T03:30:00Z");
const claude = "pluxy/claude";
const codex = "pluxy/codex";

const account = (id: string, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension: claude,
  kind: "oauth",
  ...more,
});
const until = (hours: number) => new Date(NOW + hours * HOUR).toISOString();
const windows = (fiveHourUsed: number, weeklyUsed: number, weeklyIn = 72): Windows => ({
  state: "read",
  limits: [
    { id: "5h", window_seconds: 18_000, used_percent: fiveHourUsed, resets_at: (NOW + HOUR) / 1000 },
    {
      id: "week",
      window_seconds: 604_800,
      used_percent: weeklyUsed,
      resets_at: (NOW + weeklyIn * HOUR) / 1000,
    },
  ],
});

test("a service with many accounts shows four, the ones in use among them, and counts the rest", () => {
  const accounts = Array.from({ length: 9 }, (_, i) => account(`a${i}`));
  const tiles = accountTiles({
    accounts,
    windows: new Map(accounts.map((a, i) => [a.id, windows(90 - i * 10, 0)])),
    context: { now: NOW, running: new Set([claude]), unchecked: false, packages: [] },
    name: (a) => a.id,
  });
  const { shown, more } = shownOf(tiles, (a) => a.id === "a8");
  expect(shown.map((x) => x.account.id)).toEqual(["a0", "a1", "a2", "a8"]);
  expect(more).toBe(5);
  const [first, ...others] = tiles;
  if (!first) throw new Error("no accounts");
  const lapsed = { ...first, status: { ...first.status, group: "needs" as const } };
  expect(shownOf([lapsed, ...others], () => false).shown).toEqual(others.slice(0, 4));
  expect(shownOf(tiles.slice(0, 5), () => false)).toEqual({ shown: tiles.slice(0, 5), more: 0 });
});

describe("today against yesterday", () => {
  const zone = process.env.TZ;
  beforeAll(() => {
    process.env.TZ = "Australia/Sydney";
  });
  afterAll(() => {
    if (zone === undefined) Reflect.deleteProperty(process.env, "TZ");
    else process.env.TZ = zone;
  });
  const bucket = (at: number, requests: number): UsageBucket => ({
    start: new Date(at).toISOString(),
    requests,
    failure_count: 0,
    total_tokens: 0,
  });

  test("the two reads meet at midnight even when it falls inside a UTC hour", () => {
    const now = new Date(NOW);
    expect(new URLSearchParams(homeQueries(now).today).get("since")).toBe("2026-12-09T13:00:00Z");
    expect(new URLSearchParams(homeQueries(now).yesterday).get("since")).toBe("2026-12-08T13:00:00Z");
    process.env.TZ = "Asia/Kolkata";
    try {
      const at = new Date(2026, 11, 10, 0, 15);
      const q = homeQueries(at);
      const before = new URLSearchParams(q.yesterday);
      expect(new URLSearchParams(q.today).get("since")).toBe("2026-12-09T18:30:00Z");
      expect(before.get("since")).toBe("2026-12-08T18:30:00Z");
      expect(before.get("until")).toBe("2026-12-09T18:30:00Z");
      const first = Date.parse("2026-12-09T18:00:00Z");
      const trend = trendOf(
        [bucket(first, 1)],
        [bucket(first - 24 * HOUR, 4), bucket(first, 2)],
        "requests",
        daysAt(at),
      );
      expect(trend.today).toEqual([1]);
      expect(trend.before.at(-1)).toBe(2);
      expect(trend.byNow).toBe(2);
      expect(trend.beforeSum).toBe(6);
    } finally {
      process.env.TZ = "Australia/Sydney";
    }
  });

  test("yesterday counts up to the same time of day, its last hour in part", () => {
    const days = daysAt(new Date(NOW));
    const today = new Date(2026, 11, 10).getTime();
    const before = new Date(2026, 11, 9).getTime();
    const trend = trendOf(
      [bucket(today + 2 * HOUR, 7)],
      [bucket(before, 4), bucket(before + 14 * HOUR, 10), bucket(before + 20 * HOUR, 100)],
      "requests",
      days,
    );
    expect([trend.sum, trend.byNow, trend.beforeSum]).toEqual([7, 9, 114]);
    expect([trend.today.length, trend.before.length]).toEqual([15, 24]);
  });

  test("a tool that sends far more than by now yesterday is named, a small or steady one is not", () => {
    const days = daysAt(new Date(NOW));
    const split = (name: string, day: number, count: number) => ({
      name,
      series: [bucket(new Date(2026, 11, day).getTime(), count)],
    });
    expect(
      surgeOf(
        [split("steady", 10, 120), split("small", 10, 9), split("new", 10, 400)],
        [split("small", 9, 1), split("steady", 9, 100)],
        days,
      ),
    ).toBe(undefined);
    expect(
      surgeOf(
        [split("steady", 10, 520), split("runaway", 10, 250)],
        [split("runaway", 9, 40), split("steady", 9, 500)],
        days,
      ),
    ).toMatchObject({
      key: "runaway",
      requests: 250,
      times: 6,
    });
  });
});

describe("every account at a glance", () => {
  const tiles = (accounts: Account[], read: Record<string, Windows> = {}) =>
    accountTiles({
      accounts,
      windows: new Map(Object.entries(read)),
      context: { now: NOW, running: new Set([claude, codex]) },
      name: (a) => a.id,
    });

  test("the ones to act on come first, then the first back, then the least left", () => {
    const out = (id: string, hours: number) =>
      account(id, { health: { state: "exhausted", until: until(hours) } });
    const sorted = tiles(
      [
        account("off", { disabled: true }),
        account("full"),
        account("unknown"),
        account("low"),
        out("later", 5),
        out("soon", 1),
        account("gone", { state: "reauth_required" }),
      ],
      { full: windows(10, 5), low: windows(20, 91) },
    );
    expect(sorted.map((x) => x.account.id)).toEqual([
      "gone",
      "soon",
      "later",
      "low",
      "full",
      "unknown",
      "off",
    ]);
    expect(sorted[3]?.tightest).toMatchObject({ label: "Weekly", left: 9 });
    expect(sorted[1]?.back).toBe(NOW + HOUR);
  });

  test("a weekly limit about to start over with much of it left is worth saying, a five-hour one is not", () => {
    const list = [account("a"), account("b"), account("c")];
    expect(unusedSoon(tiles(list, { a: windows(0, 10, 72), b: windows(0, 80, 5) }), NOW)).toBeUndefined();
    const found = unusedSoon(tiles(list, { a: windows(0, 10, 20), b: windows(0, 30, 6) }), NOW);
    expect([found?.tile.account.id, found?.window.left]).toEqual(["b", 70]);
  });
});

describe("one cause, one line", () => {
  const failed = (seq: number, key: string, more: Partial<UsageEvent> = {}): UsageEvent => ({
    seq,
    id: `r${seq}`,
    timestamp: new Date(NOW - 60_000).toISOString(),
    model: "opus",
    key_id: key,
    failed: true,
    error_code: "unavailable",
    latency_ms: 1,
    tokens: {},
    ...more,
  });

  test("tools that fail for one reason share a line, and a stopped AI service already explains its own", () => {
    const events = [failed(6, "cc"), failed(5, "cx"), failed(4, "cc"), failed(3, "cx")];
    const found = toolProblems(events, new Set(), NOW);
    expect(found.map((x) => x.tools.map((tool) => tool.newest.key_id))).toEqual([["cc", "cx"]]);
    const stopped = events.map((e) => ({ ...e, provider: claude }));
    expect(toolProblems(stopped, new Set([claude]), NOW)).toEqual([]);
  });

  test("one tool failing for one reason on many models is one line that counts them", () => {
    const events = [9, 8, 7, 6].map((seq) => ({ ...failed(seq, "cc"), model: seq > 7 ? "opus" : "haiku" }));
    const [line, ...others] = toolProblems(events, new Set(), NOW);
    expect(others).toEqual([]);
    expect(line?.models).toEqual(["opus", "haiku"]);
  });

  test("an AI service whose accounts are all used up is out; one signed out is said by its accounts", () => {
    const of = (accounts: Account[]) =>
      outProblems(
        providersOf({ accounts, windows: new Map(), running: new Set([claude]), now: NOW }),
        NOW,
      ).map((x) => x.title);
    expect(of([account("a", { health: { state: "exhausted", until: until(1) } })])).toEqual([
      "Claude is out",
    ]);
    expect(of([account("a", { state: "reauth_required" })])).toEqual([]);
    expect(of([account("a", { health: { state: "exhausted", until: until(1) } }), account("b")])).toEqual([]);
  });
});
