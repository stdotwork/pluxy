import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import type { Account } from "../kit/api/accounts";
import type { SetupClient } from "../kit/api/setup";
import type { UsageBucket } from "../kit/api/usage";
import type { UsageEvent } from "../kit/api/usageEvents";
import { glanceOf, providersOf } from "../kit/pages/home.helpers";
import { accountTiles, unusedSoon } from "../kit/pages/homeAccounts";
import { HERE, homeMap, type MapInput, MORE, OTHER_TOOLS, TOOLS_SHOWN } from "../kit/pages/homeMap";
import { outProblems, toolProblems } from "../kit/pages/homeProblems";
import { daysAt, flowsQuery, surgeOf, trendOf, trendQuery } from "../kit/pages/homeToday";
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

describe("the map", () => {
  const glances = providersOf({
    accounts: [account("a"), account("b", { extension: codex })],
    windows: new Map(),
    running: new Set([claude, codex]),
    now: NOW,
  }).map(glanceOf);
  const flow = (
    key: string | undefined,
    provider: string | undefined,
    requests: number,
    device?: string,
  ) => ({
    key,
    provider,
    requests,
    device,
    failure_count: 0,
    total_tokens: 0,
  });
  const group = (name: string, label?: string) => ({
    name,
    label,
    total_requests: 1,
    success_count: 1,
    failure_count: 0,
    success_rate: 1,
  });
  const map = (more: Partial<MapInput>) =>
    homeMap({
      flows: [],
      keyGroups: [],
      deviceGroups: [],
      clients: [],
      devices: [],
      glances,
      running: [],
      ...more,
    });
  const client = (name: string, state: SetupClient["state"]): SetupClient => ({
    id: name.toLowerCase().replace(" ", "-"),
    name,
    installed: true,
    config: "",
    state,
  });

  test("one tool on two computers is one tool, and every request is on one strand", () => {
    const { tools, computers, providers, strands } = map({
      flows: [flow("k1", claude, 5), flow("k2", claude, 3, "lap"), flow("k2", codex, 2, "lap")],
      keyGroups: [group("k1", "Claude Code"), group("k2", "Claude Code")],
      devices: [{ id: "lap", name: "laptop", online: true }],
    });
    expect(tools.shown.map((x) => [x.id, x.keys, x.requests])).toEqual([["claude-code", ["k1", "k2"], 10]]);
    expect(computers.shown.map((x) => [x.id, x.requests])).toEqual([
      [HERE, 5],
      ["lap", 5],
    ]);
    expect(providers.shown.map((x) => [x.extension, x.requests])).toEqual([
      [claude, 8],
      [codex, 2],
    ]);
    expect(strands.map((s) => [s.tool, s.computer, s.provider, s.requests])).toEqual([
      ["claude-code", HERE, claude, 5],
      ["claude-code", "lap", claude, 3],
      ["claude-code", "lap", codex, 2],
    ]);
  });

  test("a connected tool and an unused AI service are there before their first request", () => {
    const { tools, providers, strands } = map({
      clients: [client("Codex", "configured"), client("Pi", "not-configured")],
    });
    expect(tools.shown.map((x) => [x.name, x.requests])).toEqual([["Codex", 0]]);
    expect(providers.shown).toHaveLength(2);
    expect(strands.map((s) => [s.tool, s.provider])).toEqual([
      ["codex", undefined],
      [undefined, codex],
      [undefined, claude],
    ]);
  });

  test("a computer that is online reaches every service lent to it, quietly until it sends something", () => {
    const { strands } = map({
      flows: [flow("k1", claude, 5, "lap")],
      devices: [
        { id: "lap", name: "laptop", online: true },
        { id: "box", name: "server", online: true },
        { id: "off", name: "old", online: false },
      ],
      lent: [claude, codex],
    });
    const of = (id: string) => strands.filter((s) => s.computer === id).map((s) => [s.provider, s.requests]);
    expect(of("lap")).toEqual([
      [claude, 5],
      [codex, 0],
    ]);
    expect(of("box")).toEqual([
      [claude, 0],
      [codex, 0],
    ]);
    expect(of("off")).toEqual([]);
  });

  test("requests with no known key stand together, and a running one counts before its account is chosen", () => {
    const { tools, strands } = map({
      flows: [flow(undefined, claude, 1), flow("gone", claude, 2)],
      running: [{ key_id: undefined, provider: undefined }],
    });
    expect(tools.shown.map((x) => [x.id, x.requests, x.running])).toEqual([[OTHER_TOOLS, 3, 1]]);
    expect(strands.map((s) => [s.provider, s.requests, s.running])).toEqual([
      [claude, 3, 0],
      [undefined, 0, 1],
      [codex, 0, 0],
    ]);
  });

  test("past the limit, the quietest tools share one node and no request is lost", () => {
    const keys = Array.from({ length: TOOLS_SHOWN + 3 }, (_, i) => `k${i}`);
    const { tools, strands } = map({
      flows: keys.map((k, i) => flow(k, claude, i + 1)),
      keyGroups: keys.map((k) => group(k, `Tool ${k}`)),
    });
    expect(tools.shown).toHaveLength(TOOLS_SHOWN - 1);
    expect(tools.rest).toHaveLength(4);
    expect(strands.find((s) => s.tool === MORE)?.requests).toBe(1 + 2 + 3 + 4);
    expect(strands.reduce((sum, s) => sum + s.requests, 0)).toBe(45);
  });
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

  test("a day starts at midnight where the person is, on a whole hour core can answer from", () => {
    expect(new URLSearchParams(flowsQuery(NOW)).get("since")).toBe("2026-12-09T13:00:00Z");
    expect(new URLSearchParams(trendQuery(NOW)).get("since")).toBe("2026-12-08T13:00:00Z");
    process.env.TZ = "Asia/Kolkata";
    expect(new URLSearchParams(flowsQuery(NOW)).get("since")).toBe("2026-12-09T18:00:00Z");
    process.env.TZ = "Australia/Sydney";
  });

  test("yesterday counts up to the same time of day, its last hour in part", () => {
    const { today, before } = daysAt(NOW);
    const trend = trendOf(
      [
        bucket(before, 4),
        bucket(before + 14 * HOUR, 10),
        bucket(before + 20 * HOUR, 100),
        bucket(today + 2 * HOUR, 7),
      ],
      "requests",
      NOW,
    );
    expect([trend.sum, trend.byNow, trend.beforeSum]).toEqual([7, 9, 114]);
    expect([trend.today.length, trend.before.length]).toEqual([15, 24]);
  });

  test("a tool that sends far more than by now yesterday is named, a small or steady one is not", () => {
    const { today, before } = daysAt(NOW);
    const split = (name: string, then: number, now: number) => ({
      name,
      series: [bucket(before, then), bucket(today, now)],
    });
    expect(surgeOf([split("steady", 100, 120), split("small", 1, 9), split("new", 0, 400)], NOW)).toBe(
      undefined,
    );
    expect(surgeOf([split("steady", 500, 520), split("runaway", 40, 250)], NOW)).toMatchObject({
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
