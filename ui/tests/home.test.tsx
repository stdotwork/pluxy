import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import { type Account, api, type UsageGroup } from "../kit/api";
import type { SetupClient } from "../kit/api/setup";
import type { UsageEvent } from "../kit/api/usageEvents";
import { poolMaths } from "../kit/base";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Host, Method, Reply } from "../kit/host";
import { EVENT_SETTLE_MS, FAILED_READ, HOME_POLL_MS, HomePage } from "../kit/pages/home";
import {
  byAccount,
  byTool,
  type Counts,
  comebacks,
  countsLine,
  dailyCounts,
  failureGroups,
  glanceOf,
  groupAccounts,
  outageOf,
  providersOf,
  toolLine,
  usageQuery,
  verdictOf,
  weekByProvider,
  windowGlance,
} from "../kit/pages/home.helpers";
import {
  applyInFlight,
  FINISHED_MEMORY_MAX,
  FINISHED_MEMORY_MS,
  inFlightChange,
  READ_MS,
  rememberFinished,
  withoutFinished,
} from "../kit/pages/homeInFlight";
import { layoutAsked } from "../kit/pages/homeLayout";
import type { Windows } from "../kit/parts/hooks";
import { forgetWindows } from "../kit/parts/hooks";
import { formatTime } from "../kit/time";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const counts = (c: Partial<Counts>): Counts => {
  const n = { needs: 0, waiting: 0, serving: 0, off: 0, ...c };
  return { ...n, total: n.needs + n.waiting + n.serving + n.off };
};

const account = (id: string, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  ...more,
});

const HOUR = 3_600_000;
const NOW = Date.parse("2026-12-01T03:00:00Z");

const read = (plan: string, fiveHourUsed: number, weeklyUsed?: number, resetsIn = 2 * HOUR): Windows => ({
  state: "read",
  plan,
  limits: [
    {
      id: "five_hour",
      window_seconds: 18_000,
      used_percent: fiveHourUsed,
      resets_at: Math.round((NOW + resetsIn) / 1000),
    },
    ...(weeklyUsed === undefined
      ? []
      : [
          {
            id: "weekly",
            window_seconds: 604_800,
            used_percent: weeklyUsed,
            resets_at: Math.round((NOW + 72 * HOUR) / 1000),
          },
        ]),
  ],
});

const claude = "pluxy/claude";
const codex = "pluxy/codex";
const running = new Set([claude, codex]);

const pool = () => {
  const accounts = [
    account("work", { label: "Work", extension: claude, kind: "oauth", priority: 10 }),
    account("home", { label: "Home", extension: claude, kind: "oauth", priority: 10 }),
    account("side", {
      label: "Side",
      extension: claude,
      kind: "oauth",
      priority: 10,
      health: { state: "exhausted", until: new Date(NOW + HOUR).toISOString() },
    }),
    account("team", { label: "Team", extension: claude, kind: "oauth", priority: 10, disabled: true }),
    account("claude-key", { label: "Claude key", extension: claude, kind: "api_key", priority: 0 }),
    account("main", { label: "Main", extension: codex, kind: "oauth" }),
    account("old", { label: "Old", extension: codex, kind: "oauth", state: "reauth_required" }),
  ];
  const windows = new Map<string, Windows>([
    ["work", read("Ultra", 38, 22)],
    ["home", read("Max", 81, 64)],
    ["side", read("Pro", 100, 7, HOUR)],
    ["claude-key", { state: "none", limits: [], plan: "API" }],
    ["main", read("Pro", 12, 40)],
  ]);
  return { accounts, windows };
};

describe("accounts in groups", () => {
  test("they fall in the kit's four groups, and the first waiting end is kept", () => {
    const now = Date.now();
    const back = new Date(now + HOUR).toISOString();
    const later = new Date(now + 2 * HOUR).toISOString();
    const g = groupAccounts(
      [
        account("a"),
        account("b", { disabled: true }),
        account("c", { state: "reauth_required" }),
        account("d", { health: { state: "exhausted", until: later } }),
        account("e", { health: { state: "exhausted", until: back } }),
      ],
      undefined,
      now,
    );
    expect(g.counts).toEqual({ needs: 1, waiting: 2, serving: 1, off: 1, total: 5 });
    expect(g.firstBack).toBe(Date.parse(back));
  });
});

describe("pools by provider and kind of access", () => {
  test("a provider's subscriptions and API keys are separate pools, the kind that serves first", () => {
    const { accounts, windows } = pool();
    const [c, x] = providersOf({ accounts, windows, running, now: NOW });
    expect(c?.name).toBe("Claude");
    expect(c?.pools.map((p) => [p.access, p.serves, p.members.length])).toEqual([
      ["subscription", true, 4],
      ["key", false, 1],
    ]);
    expect(x?.pools.map((p) => [p.access, p.serves])).toEqual([["subscription", true]]);
  });

  test("a turned-off account is counted but has no segment; one that needs a sign-in has one that says so", () => {
    const { accounts, windows } = pool();
    const [c, x] = providersOf({ accounts, windows, running, now: NOW });
    const subs = c?.pools[0];
    expect(subs?.off).toBe(1);
    expect(subs?.windows.map((w) => w.label)).toEqual(["5-hour", "Weekly"]);
    expect(subs?.windows[0]?.members.map((m) => m.name)).toEqual(["Work", "Home", "Side"]);
    const old = x?.pools[0]?.windows[0]?.members.find((m) => m.id === "old");
    expect(old?.usedPercent).toBeUndefined();
    expect(old?.note).toBe("Needs sign-in");
  });

  test("plans come from the quota reading, an API key without one reads API", () => {
    const { accounts, windows } = pool();
    const [c] = providersOf({ accounts, windows, running, now: NOW });
    const plans = c?.pools.flatMap((p) => p.members.map((m) => [m.account.id, m.plan?.name, m.plan?.step]));
    expect(plans).toEqual([
      ["work", "Ultra", "200"],
      ["home", "Max", "100"],
      ["side", "Pro", "20"],
      ["team", undefined, undefined],
      ["claude-key", "API", "api"],
    ]);
  });

  test("a provider is out when its serving kind has nothing serving, though a key of the other kind is fine", () => {
    const accounts = [
      account("s", {
        extension: claude,
        kind: "oauth",
        priority: 10,
        health: { state: "exhausted", until: new Date(NOW + HOUR).toISOString() },
      }),
      account("k", { extension: claude, kind: "api_key", priority: 0 }),
    ];
    const [c] = providersOf({ accounts, windows: new Map(), running, now: NOW });
    expect(c?.out).toBe(true);
    expect(c?.back).toBe(NOW + HOUR);
  });

  test("names come through the mask, in the pool's meters too", () => {
    const { accounts, windows } = pool();
    const [c] = providersOf({ accounts, windows, running, now: NOW, mask: (_, a) => `#${a.id}` });
    expect(c?.pools.flatMap((p) => p.members.map((m) => m.name))).toContain("#work");
    expect(c?.pools[0]?.windows[0]?.members.map((m) => m.name)).toEqual(["#work", "#home", "#side"]);
  });

  test("a provider whose accounts are all turned off is not out", () => {
    const [c] = providersOf({
      accounts: [account("t", { extension: claude, kind: "oauth", disabled: true })],
      windows: new Map(),
      running,
      now: NOW,
    });
    expect(c?.out).toBe(false);
  });

  test("a provider whose subscriptions are all turned off is out, though its API key is kept aside", () => {
    const providers = providersOf({
      accounts: [
        account("sub", { extension: claude, kind: "oauth", priority: 10, disabled: true }),
        account("key", { extension: claude, kind: "api_key", priority: 0 }),
      ],
      windows: new Map(),
      running,
      now: NOW,
    });
    expect(providers[0]?.out).toBe(true);
    const v = verdictOf({ counts: counts({ serving: 1, off: 1 }), providers, now: NOW });
    expect(v.headline).toBe("Claude has nothing serving.");
  });
});

describe("a provider at a glance", () => {
  test("the serving kind is the main pool, the other kind is kept aside, and the week joins by provider", () => {
    const { accounts, windows } = pool();
    const [c, x] = providersOf({ accounts, windows, running, now: NOW });
    if (!c || !x) throw new Error("no providers");
    const week = weekByProvider([
      { name: claude, total_requests: 40, success_count: 37, failure_count: 3, success_rate: 92.5 },
    ]);
    const g = glanceOf(c, NOW, week);
    expect(g.main.map((p) => p.access)).toEqual(["subscription"]);
    expect(g.aside.map((p) => p.access)).toEqual(["key"]);
    expect([g.serving, g.counted, g.live, g.state]).toEqual([2, 4, true, "ok"]);
    expect(g.week).toEqual({ requests: 40, failed: 3 });
    expect(glanceOf(x, NOW, week).week).toBeUndefined();
  });

  test("a window says what the pool has left, how many accounts reported, and the first refill", () => {
    const { accounts, windows } = pool();
    const [c, x] = providersOf({ accounts, windows, running, now: NOW });
    const five = c?.pools[0]?.windows[0];
    if (!five) throw new Error("no window");
    const g = windowGlance(five, NOW);
    expect(g.left).toBe(poolMaths(five.members, NOW).left);
    expect([g.read, g.members.length, g.resetsAt]).toEqual([3, 3, NOW + HOUR]);
    expect(g.refill).toEqual({ at: NOW + HOUR, gain: 33 });
    const codexFive = x?.pools[0]?.windows[0];
    if (!codexFive) throw new Error("no window");
    expect(windowGlance(codexFive, NOW).read).toBe(1);
  });

  test("an account that is out is named with its return, beside the accounts carrying the work", () => {
    const { accounts, windows } = pool();
    const [c, x] = providersOf({ accounts, windows, running, now: NOW });
    if (!c || !x) throw new Error("no providers");
    const out = outageOf(glanceOf(c, NOW));
    expect(out?.waiting.map((m) => [m.name, m.condition.kind, m.condition.until])).toEqual([
      ["Side", "exhausted", NOW + HOUR],
    ]);
    expect(out?.carriers.map((m) => m.name)).toEqual(["Work", "Home"]);
    expect(out?.back).toBeUndefined();
    expect(outageOf(glanceOf(x, NOW))).toBeUndefined();
    const side = c.pools[0]?.windows[0]?.members.find((m) => m.id === "side");
    expect([side?.exhausted, side?.note]).toEqual([true, "Limit used up"]);
  });

  test("with every serving account out, nothing carries the provider until the first is back", () => {
    const exhausted = (id: string, label: string, back: number) =>
      account(id, {
        label,
        extension: claude,
        kind: "oauth",
        health: { state: "exhausted", until: new Date(NOW + back).toISOString() },
      });
    const [c] = providersOf({
      accounts: [
        exhausted("late", "Late", 3 * HOUR),
        exhausted("soon", "Soon", HOUR),
        account("key", { extension: claude, kind: "api_key" }),
      ],
      windows: new Map(),
      running,
      now: NOW,
    });
    if (!c) throw new Error("no provider");
    const out = outageOf(glanceOf(c, NOW));
    expect(out?.waiting.map((m) => m.name)).toEqual(["Soon", "Late"]);
    expect(out?.carriers).toEqual([]);
    expect(out?.back).toBe(NOW + HOUR);
  });

  test("a provider with a window at a fifth or less left is low, one with every account off is off", () => {
    const low = providersOf({
      accounts: [account("a", { extension: claude, kind: "oauth" })],
      windows: new Map([["a", read("Pro", 85)]]),
      running,
      now: NOW,
    });
    expect(low[0] && glanceOf(low[0], NOW).state).toBe("low");
    const off = providersOf({
      accounts: [account("t", { extension: claude, kind: "oauth", disabled: true })],
      windows: new Map(),
      running,
      now: NOW,
    });
    expect(off[0] && glanceOf(off[0], NOW).state).toBe("off");
  });

  test("the week's hourly steps add up by local day, today last", () => {
    const today = new Date(NOW);
    const at = (daysBack: number, hour: number) =>
      new Date(today.getFullYear(), today.getMonth(), today.getDate() - daysBack, hour).toISOString();
    const bucket = (start: string, requests: number, failed = 0) => ({
      start,
      requests,
      failure_count: failed,
      total_tokens: 0,
    });
    const days = dailyCounts(
      [bucket(at(0, 1), 4, 1), bucket(at(0, 0), 2), bucket(at(6, 23), 5), bucket(at(9, 3), 9)],
      NOW,
    );
    expect(days).toHaveLength(7);
    expect(days.map((d) => d.requests)).toEqual([5, 0, 0, 0, 0, 0, 6]);
    expect(days[6]?.failed).toBe(1);
  });

  test("the layout is asked for in the address, and only a known one counts", () => {
    expect(layoutAsked("#/home?home=b")).toBe("b");
    expect(layoutAsked("#/home?view=x&home=c")).toBe("c");
    expect(layoutAsked("#/home?home=z")).toBeUndefined();
    expect(layoutAsked("#/home")).toBeUndefined();
  });
});

describe("the status line", () => {
  test("nothing serving comes first, then a provider that is out, then accounts that need the person", () => {
    const { accounts, windows } = pool();
    const providers = providersOf({ accounts, windows, running, now: NOW });
    const out = providers.map((p) => ({ ...p, out: p.name === "Claude", back: NOW + HOUR }));
    expect(verdictOf({ counts: counts({ waiting: 1 }), now: NOW }).kind).toBe("nothing-serving");
    const v = verdictOf({ counts: counts({ serving: 3, needs: 1 }), providers: out, now: NOW });
    expect(v.kind).toBe("provider-out");
    expect(v.headline).toBe(`Claude is out. Back at ${formatTime(NOW + HOUR, "clock")}.`);
    expect(v.tone).toBe("warn");
    expect(verdictOf({ counts: counts({ serving: 3, needs: 1 }), providers, now: NOW }).headline).toBe(
      "1 account needs you.",
    );
    expect(verdictOf({ counts: counts({ serving: 2, waiting: 1 }), providers, now: NOW })).toMatchObject({
      kind: "waiting",
      tone: "good",
    });
  });

  test("most requests failing is said even when every account serves", () => {
    const v = verdictOf({ counts: counts({ serving: 2 }), week: { total: 3, failed: 2 } });
    expect(v.kind).toBe("most-failed");
  });

  test("the facts line leaves out what the headline already says and ends with the last request", () => {
    const c = counts({ serving: 7, waiting: 1, needs: 1, off: 1 });
    expect(countsLine({ counts: c, last: "2 min ago", verdict: "needs-you" })).toBe(
      "7 serving · 1 waiting · 1 turned off · last request 2 min ago",
    );
    expect(countsLine({ counts: c, verdict: "provider-out", back: "7:29 PM" })).toBe(
      "7 serving · 1 waiting until 7:29 PM · 1 needs you · 1 turned off · no requests yet",
    );
  });
});

describe("what comes back when", () => {
  test("a reset further away than its window is not believed, so it gives no pace or time", () => {
    const far = read("Pro", 40);
    const limit = far.limits[0];
    if (limit) limit.resets_at = Math.round((NOW + 400 * 86_400_000) / 1000);
    const [c] = providersOf({
      accounts: [account("a", { extension: claude, kind: "oauth" })],
      windows: new Map([["a", far]]),
      running,
      now: NOW,
    });
    const member = c?.pools[0]?.windows[0]?.members[0];
    expect(member?.usedPercent).toBe(40);
    expect(member?.resetsAt).toBeUndefined();
    expect(poolMaths(member ? [member] : [], NOW).pace).toBeUndefined();
    expect(comebacks(c ? [c] : [], NOW)).toEqual([]);
  });

  test("each step's gain is the pool's, so the first agrees with the meter's refill line", () => {
    const { accounts, windows } = pool();
    const providers = providersOf({ accounts, windows, running, now: NOW });
    const items = comebacks(providers, NOW);
    const first = items[0];
    expect(first).toMatchObject({ what: "back", names: ["Side"], provider: "Claude", window: "5-hour" });
    const meter = providers[0]?.pools[0]?.windows[0];
    const refill = meter && poolMaths(meter.members, NOW).nextRefill;
    expect(Math.round(first?.gain ?? 0)).toBe(refill?.gain ?? -1);
    const fiveHour = items.find(
      (i) => i.what === "reset" && i.provider === "Claude" && i.window === "5-hour",
    );
    expect(fiveHour?.names).toEqual(["Work", "Home"]);
    expect(Math.round(fiveHour?.gain ?? 0)).toBe(Math.round((38 + 81) / 3));
  });

  test("an account out of quota that reports one window is not made up in the other, and is back once", () => {
    const until = NOW + HOUR;
    const out = read("Pro", 100, undefined, HOUR);
    const providers = providersOf({
      accounts: [
        account("x", {
          label: "X",
          extension: codex,
          kind: "oauth",
          health: { state: "exhausted", until: new Date(until).toISOString() },
        }),
        account("y", { label: "Y", extension: codex, kind: "oauth" }),
      ],
      windows: new Map([
        ["x", out],
        ["y", read("Pro", 40, 20)],
      ]),
      running,
      now: NOW,
    });
    const weekly = providers[0]?.pools[0]?.windows.find((w) => w.seconds === 604_800);
    expect(weekly?.members.find((m) => m.id === "x")?.usedPercent).toBeUndefined();
    const backs = comebacks(providers, NOW).filter((i) => i.what === "back");
    expect(backs.map((i) => i.names)).toEqual([["X"]]);
  });

  test("they come in time order, and accounts of a kind that does not serve are left out", () => {
    const { accounts, windows } = pool();
    const items = comebacks(providersOf({ accounts, windows, running, now: NOW }), NOW);
    expect(items.map((i) => i.at)).toEqual([...items.map((i) => i.at)].sort((a, b) => a - b));
    expect(items.flatMap((i) => i.names)).not.toContain("Claude key");
  });
});

describe("the last seven days", () => {
  const zone = process.env.TZ;
  beforeAll(() => {
    process.env.TZ = "Australia/Sydney";
  });
  afterAll(() => {
    if (zone === undefined) Reflect.deleteProperty(process.env, "TZ");
    else process.env.TZ = zone;
  });

  test("the query asks for a rolling 7 days in hourly steps", () => {
    const query = new URLSearchParams(usageQuery(new Date("2026-11-25T03:30:00Z")));
    expect(query.get("since")).toBe("7d");
    expect(query.get("bucket")).toBe("1h");
  });

  const group = (name: string, requests: number, failed = 0): UsageGroup => ({
    name,
    total_requests: requests,
    success_count: requests - failed,
    failure_count: failed,
    success_rate: 1,
  });

  test("tools are the client keys by their labels, and say nothing until one has a label", () => {
    const groups = [group("k1", 9), group("k2", 3)];
    const named = byTool(groups, [
      { id: "k1", masked: "sk-…a1", label: "Claude Code" },
      { id: "k2", masked: "sk-…b2" },
    ]);
    expect(named.named).toBe(true);
    expect(named.shares.map((s) => [s.name, s.requests, s.href])).toEqual([
      ["Claude Code", 9, "#/requests?key=k1"],
      ["Key sk-…b2", 3, "#/requests?key=k2"],
    ]);
    expect(byTool(groups, [{ id: "k1", masked: "sk-…a1" }]).named).toBe(false);
  });

  test("accounts are named as on Accounts, with their provider", () => {
    const shares = byAccount([group("work", 4)], [account("work", { label: "Work", extension: claude })]);
    expect(shares).toEqual([
      {
        id: "work",
        name: "Work",
        requests: 4,
        failed: 0,
        extension: claude,
        href: "#/requests?account=work",
      },
    ]);
  });

  test("failures are grouped by reason and model, the largest group first", () => {
    const event = (model: string, status: number, code: string, at: string): UsageEvent => ({
      seq: 0,
      timestamp: at,
      model,
      failed: true,
      status,
      error_code: code,
      account: "work",
      latency_ms: 1,
      tokens: {},
    });
    const groups = failureGroups([
      event("a", 429, "rate_limit", "2026-12-01T01:00:00Z"),
      event("b", 404, "not_found", "2026-12-01T02:00:00Z"),
      event("a", 429, "rate_limit", "2026-12-01T00:00:00Z"),
      { ...event("a", 200, "", "2026-12-01T00:00:00Z"), failed: false },
    ]);
    expect(groups.map((g) => [g.model, g.count, g.href])).toEqual([
      ["a", 2, "#/requests?failed=1&reason=rate_limit&model=a"],
      ["b", 1, "#/requests?failed=1&reason=not_found&model=b"],
    ]);
  });
});

describe("the line about coding tools", () => {
  const client = (name: string, more: Partial<SetupClient> = {}): SetupClient => ({
    id: name.toLowerCase().replace(/\W+/g, "-"),
    name,
    installed: true,
    config: "",
    state: "not-configured",
    ...more,
  });

  test("says which are connected, then which are only installed, else that none is", () => {
    expect(toolLine([client("Claude Code", { state: "configured" })]).text).toBe(
      "Claude Code is connected to pluxy.",
    );
    expect(toolLine([client("Claude Code")])).toMatchObject({ state: "installed", link: "connect" });
    expect(toolLine([client("Claude Code", { installed: false })])).toMatchObject({
      state: "none",
      link: "connectTool",
    });
    expect(toolLine([client("Claude Code", { state: "configured" }), client("Codex")]).text).toBe(
      "Claude Code is connected to pluxy.",
    );
  });
});

const place = { hash: "#/home" };
const hadLocation = Object.getOwnPropertyDescriptor(globalThis, "location");
const hadHistory = Object.getOwnPropertyDescriptor(globalThis, "history");

beforeEach(() => {
  place.hash = "#/home";
  Object.defineProperty(globalThis, "location", {
    configurable: true,
    value: {
      get hash() {
        return place.hash;
      },
    },
  });
  Object.defineProperty(globalThis, "history", {
    configurable: true,
    value: {
      state: null,
      replaceState(_state: unknown, _title: string, url: string) {
        place.hash = url;
      },
    },
  });
});

afterEach(() => {
  restoreDom();
  forgetWindows();
  for (const [name, had] of [
    ["location", hadLocation],
    ["history", hadHistory],
  ] as const) {
    if (had) Object.defineProperty(globalThis, name, had);
    else Reflect.deleteProperty(globalThis, name);
  }
});

const hiccup: Reply<unknown> = { status: 502, error: { code: "bad_gateway", message: "core hiccup" } };
const down: Reply<unknown> = { status: 0 };
const ok = (body: unknown): Reply<unknown> => ({ status: 200, body });
const statusBody = {
  safe_mode: false,
  extensions: [{ id: claude }, { id: codex }],
  desired: { revision: 1 },
  active: { revision: 1, at: "" },
};
const usageBody = (requests: number, more: Record<string, unknown> = {}) => ({
  enabled: true,
  total_requests: requests,
  success_count: requests,
  failure_count: 0,
  models: [],
  providers: [],
  accounts: [],
  keys: [],
  bucket_seconds: 3600,
  series: [],
  ...more,
});
const noEvents = ok({ events: [], next: 0, more: false, lost: false });

interface Round {
  accounts: Reply<unknown>;
  status: Reply<unknown>;
  usage: Reply<unknown> | Promise<Reply<unknown>>;
  events: Reply<unknown> | Promise<Reply<unknown>>;
}

async function mount(
  rounds: Round[],
  once: {
    keys?: unknown[];
    clients?: unknown[];
    prefs?: Map<string, string>;
    patch?: Reply<unknown>;
    slot?: Reply<unknown>;
    quota?: Reply<unknown>;
    packages?: unknown[];
    unauthorized?: () => void;
    settings?: () => Reply<unknown>;
    inflight?: Reply<unknown> | ((signal?: AbortSignal) => Promise<Reply<unknown>>);
  } = {},
) {
  let round = -1;
  const calls: string[] = [];
  const stream: { on?: (event: CoreEvent) => void } = {};
  const prefs = once.prefs ?? new Map<string, string>();
  const host = {
    call: async (
      method: Method,
      path: string,
      _body?: unknown,
      options?: { signal?: AbortSignal },
    ): Promise<Reply<unknown>> => {
      calls.push(`${method} ${path}`);
      if (method === "GET" && path === "/accounts") round++;
      const now = rounds[Math.min(round, rounds.length - 1)];
      if (method === "GET" && path === "/accounts") return now?.accounts ?? hiccup;
      if (method === "GET" && path === "/status") return now?.status ?? hiccup;
      if (method === "GET" && path === "/requests")
        return typeof once.inflight === "function"
          ? once.inflight(options?.signal)
          : (once.inflight ?? hiccup);
      if (method === "GET" && path.startsWith("/usage/events")) return now?.events ?? hiccup;
      if (method === "GET" && path.startsWith("/usage")) return now?.usage ?? hiccup;
      if (/\/quota(\?|$)/.test(path)) return once.quota ?? { status: 422 };
      if (method === "GET" && path.startsWith("/pieces?"))
        return (
          once.slot ??
          ok({
            slot: "home.card",
            pieces: [],
            suggestions: [
              {
                id: "pluxy/secret-guard",
                title: "Secret guard",
                summary: "Removes API keys from your requests before they leave this computer.",
                registry: "bundled",
                version: "0.1.0",
                sha256: "ab".repeat(32),
                tier: "bundled",
                permissions: [],
              },
            ],
            registries_read: 1,
          })
        );
      if (method === "PATCH") return once.patch ?? ok({});
      if (method === "POST" && path === "/setup/clients/claude-code/connect")
        return ok({ files: [], client: { id: "claude-code", name: "Claude Code" } });
      if (path === "/login-methods") return ok({ extensions: [{ extension: claude, methods: [] }] });
      if (path === "/client-keys") return once.keys ? ok({ keys: once.keys }) : hiccup;
      if (path === "/packages") return once.packages ? ok({ packages: once.packages }) : hiccup;
      if (path === "/settings") return once.settings ? once.settings() : hiccup;
      return ok({
        found: { clients: once.clients ?? [] },
        picks: ["claude", "codex", "gemini", "openai-compatible", "xai", "antigravity"].map((id) => ({
          id: `pluxy/${id}`,
          kind: "provider",
          title: id,
          summary: id,
          installed: false,
          suggested: false,
        })),
      });
    },
    signedIn: () => true,
    prefs: {
      get: (name: string) => prefs.get(name) ?? null,
      set: (name: string, value: string | null) => {
        if (value === null) prefs.delete(name);
        else prefs.set(name, value);
      },
    },
    features: new Set(),
    address: "http://127.0.0.1:8318",
    events: (_types: string[], on: (event: CoreEvent) => void) => {
      stream.on = on;
      return () => {
        stream.on = undefined;
      };
    },
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: once.unauthorized ?? (() => {}),
    extensionsChanged: () => {},
    events: createEventHub(host),
  } as unknown as Kit;
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      <HomePage />
    </KitContext.Provider>,
  );
  await settle();
  return {
    ...page,
    calls,
    prefs,
    emit: async (event: Omit<CoreEvent, "id" | "at">) => {
      await act(async () => {
        stream.on?.({ id: 1, at: "2026-12-01T03:00:01Z", ...event });
      });
      await settle();
    },
    click: async (node: FakeNode, type = "click") => {
      await act(async () => {
        node.dispatchEvent(new Event(type));
      });
      await settle();
    },
  };
}

const list = (...accounts: Account[]) => ok({ accounts });
const good: Round = {
  accounts: list(
    account("work-1", { extension: claude, kind: "oauth" }),
    account("work-2", { extension: claude, kind: "oauth" }),
  ),
  status: ok(statusBody),
  usage: ok(usageBody(5)),
  events: noEvents,
};
const count = (text: string, part: string) => text.split(part).length - 1;
const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;
function parts(root: FakeNode, name: string, by: "data-part" | "class" = "data-part"): FakeNode[] {
  const own =
    by === "class" ? (attr(root, "class") ?? "").split(" ").includes(name) : attr(root, by) === name;
  return [...(own ? [root] : []), ...root.childNodes.flatMap((c) => parts(c, name, by))];
}

describe("the page", () => {
  const flight = (id: string, more: Record<string, unknown> = {}) => ({
    id,
    started_at: "2026-12-01T03:00:00Z",
    endpoint: "/v1/chat/completions",
    model: "claude-sonnet",
    ...more,
  });

  test("In flight now counts the requests being served, by tool and by account", async () => {
    const page = await mount([good], {
      keys: [{ id: "k1", label: "Zed", masked: "sk-****1234" }],
      inflight: ok({
        requests: [
          flight("t1", { key_id: "k1", account: "work-1", account_name: "Work" }),
          flight("t2", { key_id: "k1", account: "work-1", account_name: "Work" }),
          flight("t3", { account: "work-2" }),
          flight("t4"),
        ],
      }),
    });
    const box = parts(page.root, "home-inflight")[0];
    expect(box).toBeDefined();
    if (!box) return;
    expect(box.textContent).toContain("In flight now");
    expect(box.textContent).toContain("4 requests being served");
    expect(box.textContent).toContain("Zed (2)");
    expect(box.textContent).toContain("Not from a tool (2)");
    expect(box.textContent).toContain("work-1 (2)");
    expect(box.textContent).toContain("work-2 (1)");
    expect(box.textContent).toContain("No account yet (1)");
    expect(page.calls.filter((c) => c === "GET /requests")).toHaveLength(1);
  });

  test("one request reads in the singular, and none says Nothing in flight", async () => {
    const one = await mount([good], { inflight: ok({ requests: [flight("t1")] }) });
    expect(parts(one.root, "home-inflight")[0]?.textContent).toContain("1 request being served");
    await one.unmount();
    const none = await mount([good], { inflight: ok({ requests: [] }) });
    const box = parts(none.root, "home-inflight")[0];
    expect(box?.textContent).toContain("Nothing in flight");
    expect(box?.textContent).not.toContain("being served");
  });

  test("In flight now counts a request the moment it starts and drops it the moment it ends", async () => {
    const page = await mount([good], { inflight: ok({ requests: [flight("t1")] }) });
    const box = () => parts(page.root, "home-inflight")[0]?.textContent ?? "";
    expect(box()).toContain("1 request being served");
    const reads = () => page.calls.filter((c) => c === "GET /requests").length;
    const before = reads();
    await page.emit({
      type: "request.started",
      data: {
        id: "t2",
        started_at: "2026-12-01T03:00:01Z",
        endpoint: "/v1/messages",
        stream: true,
        model: "m",
      },
    });
    expect(box()).toContain("2 requests being served");
    await page.emit({ type: "request.finished", data: { id: "t2", model: "m", failed: false } });
    expect(box()).toContain("1 request being served");
    await page.emit({ type: "request.finished", data: { id: "t1", model: "claude-sonnet", failed: false } });
    expect(box()).toContain("Nothing in flight");
    expect(reads()).toBe(before);
  });

  test("In flight now reads the requests again when the event stream starts over", async () => {
    const page = await mount([good], { inflight: ok({ requests: [] }) });
    const reads = () => page.calls.filter((c) => c === "GET /requests").length;
    const before = reads();
    await page.emit({ type: "ready" });
    await new Promise((resolve) => setTimeout(resolve, 600));
    await settle();
    expect(reads()).toBe(before + 1);
  });

  test("In flight now does not count a finished request that a later read still lists", async () => {
    const page = await mount([good], { inflight: ok({ requests: [flight("t1")] }) });
    const box = () => parts(page.root, "home-inflight")[0]?.textContent ?? "";
    expect(box()).toContain("1 request being served");
    await page.emit({ type: "request.finished", data: { id: "t1", model: "m", failed: false } });
    expect(box()).toContain("Nothing in flight");
    await new Promise((resolve) => setTimeout(resolve, 600));
    await settle();
    expect(page.calls.filter((c) => c === "GET /requests")).toHaveLength(2);
    expect(box()).toContain("Nothing in flight");
  });

  test("In flight now counts the next turn of a WebSocket, which shares the finished turn's id", async () => {
    const page = await mount([good], { inflight: ok({ requests: [flight("ws1")] }) });
    const box = () => parts(page.root, "home-inflight")[0]?.textContent ?? "";
    await page.emit({ type: "request.finished", data: { id: "ws1", model: "m", failed: false } });
    await page.emit({
      type: "request.started",
      data: { id: "ws1", started_at: "2026-12-01T03:00:02Z", model: "m", key_id: "k1" },
    });
    await new Promise((resolve) => setTimeout(resolve, 600));
    await settle();
    expect(page.calls.filter((c) => c === "GET /requests")).toHaveLength(2);
    expect(box()).toContain("1 request being served");
  });

  test("In flight now applies the events that arrive while the requests are being read", async () => {
    let answer: (reply: Reply<unknown>) => void = () => {};
    const held = new Promise<Reply<unknown>>((resolve) => {
      answer = resolve;
    });
    const page = await mount([good], {
      keys: [{ id: "k2", label: "Zed", masked: "sk-****1234" }],
      inflight: () => held,
    });
    const box = () => parts(page.root, "home-inflight")[0]?.textContent ?? "";
    expect(parts(page.root, "home-inflight")).toHaveLength(0);
    await page.emit({
      type: "request.started",
      data: { id: "t2", started_at: "2026-12-01T03:00:01Z", model: "m", key_id: "k2" },
    });
    await page.emit({ type: "request.finished", data: { id: "t1", model: "m", failed: false } });
    await act(async () => {
      answer(ok({ requests: [flight("t1")] }));
    });
    await settle();
    expect(box()).toContain("1 request being served");
    expect(box()).toContain("Tools: Zed (1)");
    expect(box()).not.toContain("Not from a tool");
  });

  test("In flight now reads again after a read that never answered", async () => {
    jest.useFakeTimers();
    try {
      let reads = 0;
      const page = await mount([good], {
        inflight: () => {
          reads++;
          return reads === 1
            ? new Promise<Reply<unknown>>(() => {})
            : Promise.resolve(ok({ requests: [flight("t9")] }));
        },
      });
      expect(parts(page.root, "home-inflight")).toHaveLength(0);
      await act(async () => {
        jest.advanceTimersByTime(READ_MS);
      });
      await settle();
      await page.emit({ type: "request.finished", data: { id: "t0", model: "m", failed: false } });
      await act(async () => {
        jest.advanceTimersByTime(600);
      });
      await settle();
      expect(reads).toBe(2);
      expect(parts(page.root, "home-inflight")[0]?.textContent).toContain("1 request being served");
    } finally {
      jest.useRealTimers();
    }
  });

  test("In flight now cancels a read of the requests that core did not answer in time", async () => {
    jest.useFakeTimers();
    try {
      const signals: (AbortSignal | undefined)[] = [];
      await mount([good], {
        inflight: (signal) => {
          signals.push(signal);
          return new Promise<Reply<unknown>>(() => {});
        },
      });
      expect(signals[0]?.aborted).toBe(false);
      await act(async () => {
        jest.advanceTimersByTime(READ_MS);
      });
      await settle();
      expect(signals[0]?.aborted).toBe(true);
    } finally {
      jest.useRealTimers();
    }
  });

  test("leaving Home cancels a read of the requests that is still waiting", async () => {
    const signals: (AbortSignal | undefined)[] = [];
    const page = await mount([good], {
      inflight: (signal) => {
        signals.push(signal);
        return new Promise<Reply<unknown>>(() => {});
      },
    });
    expect(signals[0]?.aborted).toBe(false);
    await page.unmount();
    expect(signals[0]?.aborted).toBe(true);
  });

  test("In flight now says nothing when the requests cannot be read, instead of claiming none", async () => {
    const page = await mount([good], { inflight: hiccup });
    expect(parts(page.root, "home-inflight")).toHaveLength(0);
    expect(page.text()).not.toContain("Nothing in flight");
  });

  test("an installed AI service with no account is listed under Not signed in yet, with a Sign in button", async () => {
    const pkg = (id: string, more: Record<string, unknown> = {}) => ({
      id,
      enabled: true,
      kinds: ["provider"],
      ...more,
    });
    const page = await mount([good], {
      packages: [
        pkg(claude),
        pkg("pluxy/xai"),
        pkg("pluxy/codex"),
        pkg("pluxy/gemini", { enabled: false }),
        pkg("pluxy/secret-guard", { kinds: ["guard"] }),
      ],
    });
    const box = parts(page.root, "not-signed-in")[0];
    expect(box).toBeDefined();
    if (!box) return;
    expect(parts(box, "not-signed-in-row", "class").map((n) => attr(n, "data-extension"))).toEqual([
      "pluxy/codex",
      "pluxy/xai",
    ]);
    expect(all(box, "a").map((a) => [attr(a, "aria-label"), attr(a, "href")])).toEqual([
      ["Sign in to ChatGPT (Codex)", "#/add-account?provider=pluxy%2Fcodex"],
      ["Sign in to Grok (xAI)", "#/add-account?provider=pluxy%2Fxai"],
    ]);
    expect(box.textContent).toContain("Not signed in yet");
  });

  test("coding tools set up for another address than pluxy's are named on Home, with Update tools", async () => {
    let stale = [
      { id: "claude-code", name: "Claude Code", can_connect: true, connected_by_pluxy: true },
      { id: "opencode", name: "OpenCode", can_connect: false },
    ];
    const page = await mount([good], {
      settings: () => ok({ listen: "127.0.0.1:39139", stale_clients: stale }),
    });
    expect(page.text()).toContain("These tools are not set up for 127.0.0.1:39139: Claude Code, OpenCode.");
    expect(page.text()).toContain("Update these by hand in Tools: OpenCode.");
    const update = button(page.root, "Update tools");
    expect(update).toBeDefined();
    if (!update) return;
    stale = stale.filter((c) => c.id !== "claude-code");
    await page.click(update);
    expect(page.calls).toContain("POST /setup/clients/claude-code/connect");
    expect(page.calls.filter((c) => c === "GET /settings")).toHaveLength(2);
    expect(page.text()).toContain("Updated Claude Code. Start each tool again if it is open.");
    expect(page.text()).toContain("These tools are not set up for 127.0.0.1:39139: OpenCode.");
  });

  test("with every installed AI service signed in, Home lists none as not signed in", async () => {
    const page = await mount([good], { packages: [{ id: claude, enabled: true, kinds: ["provider"] }] });
    expect(parts(page.root, "not-signed-in")).toHaveLength(0);
  });

  test("says it is checking before the first reply, and counts nothing", async () => {
    const pending = {
      call: () => new Promise(() => {}),
      address: undefined,
      features: new Set(),
      prefs: { get: () => null, set: () => {} },
    };
    const page = await mountIn(
      <KitContext.Provider
        value={
          {
            host: pending,
            api: api(pending as unknown as Host),
            themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
            unauthorized: () => {},
          } as unknown as Kit
        }
      >
        <HomePage />
      </KitContext.Provider>,
    );
    expect(page.text()).toContain("Checking pluxy…");
    expect(page.text()).not.toContain("no accounts");
  });

  test("a slow usage summary leaves accounts and status usable until the week arrives", async () => {
    const usage = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([{ ...good, usage: usage.promise }]);
    expect(page.text()).toContain("Everything is serving.");
    expect(page.text()).toContain("work-1");
    expect(page.text()).not.toContain("no requests yet");
    expect(page.text()).not.toContain("No requests in 7 days");
    expect(page.text()).toContain("Loading usage");
    const byAccount = all(page.root, "input")[1];
    if (!byAccount) throw new Error("no account view");
    await page.click(byAccount, "change");
    expect(parts(page.root, "home-account")).toHaveLength(2);
    expect(page.text()).not.toContain("No requests in 7 days");
    await act(async () => {
      usage.resolve(ok(usageBody(5, { success_count: 1, failure_count: 4 })));
    });
    await settle();
    expect(page.text()).not.toContain("Loading usage");
    expect(page.text()).toContain("4 failed in 7 days");
  });

  test("a failed read of request details offers a retry before reporting missing details", async () => {
    const usage = ok(usageBody(5, { success_count: 3, failure_count: 2 }));
    const page = await mount([
      { ...good, usage, events: hiccup },
      { ...good, usage },
    ]);
    const week = () => parts(page.root, "home-activity")[0]?.textContent ?? "";
    expect(week()).not.toContain("no longer keeps");
    expect(week()).toContain("2 failed in 7 days");
    expect(week()).toContain("Could not read request details.");
    expect(page.text()).not.toContain("no requests yet");
    await page.click(button(page.root, "Try again"));
    expect(week()).toContain("2 failed in 7 days. pluxy no longer keeps their details.");
    expect(week()).not.toContain("Could not read request details.");
  });

  function failureDetails(model = "server-error", ...more: string[]) {
    const failure = {
      seq: 1,
      timestamp: new Date().toISOString(),
      model,
      failed: true,
      status: 502,
      error_code: "upstream",
      latency_ms: 1,
      tokens: {},
    };
    const events = [failure, ...more.map((name, i) => ({ ...failure, model: name, seq: i + 2 }))];
    return ok({ enabled: true, events, next: 0, more: false, lost: false });
  }

  const oneFailure = ok(usageBody(5, { success_count: 4, failure_count: 1 }));

  test("new failure reasons wait for a successful weekly summary after a failed refresh", async () => {
    const events = failureDetails("first-new-model", "second-new-model");
    const usage = ok(usageBody(5, { success_count: 3, failure_count: 2 }));
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, usage: hiccup, events },
      { ...good, usage, events },
    ]);
    const week = () => parts(page.root, "home-activity")[0]?.textContent ?? "";
    expect(week()).toContain("server-error");
    await page.click(button(page.root, "Refresh"));
    expect(week()).toContain("80%");
    expect(week()).not.toContain("first-new-model");
    expect(week()).not.toContain("second-new-model");
    expect(week()).toContain("Could not read the last 7 days.");
    await page.click(button(page.root, "Try again"));
    expect(week()).toContain("60%");
    expect(week()).toContain("first-new-model");
    expect(week()).toContain("second-new-model");
    expect(week()).toContain("All 2 failed requests");
  });

  test("a new week with no failures drops old reasons while details are still pending", async () => {
    const events = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, events: events.promise },
    ]);
    expect(page.text()).toContain("server-error");
    await page.click(button(page.root, "Refresh"));
    expect(page.text()).toContain("100%");
    expect(page.text()).not.toContain("server-error");
    expect(page.text()).not.toContain("All 0 failed requests");
    expect(page.text()).toContain("No request failed.");
    await act(async () => {
      events.resolve(noEvents);
    });
    await settle();
    expect(page.text()).toContain("No request failed.");
  });

  test("a failed detail refresh cannot restore old reasons when no request failed", async () => {
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, events: hiccup },
      { ...good, usage: oneFailure, events: failureDetails("retry-model") },
    ]);
    expect(page.text()).toContain("server-error");
    await page.click(button(page.root, "Refresh"));
    expect(page.text()).not.toContain("server-error");
    expect(page.text()).toContain("No request failed.");
    expect(count(page.text(), "Try again")).toBe(1);
    await page.click(button(page.root, "Try again"));
    expect(page.text()).toContain("retry-model");
    expect(page.text()).not.toContain("Could not refresh.");
  });

  test("new failure totals do not present old reasons as the latest ones", async () => {
    const events = Promise.withResolvers<Reply<unknown>>();
    const usage = ok(usageBody(5, { success_count: 3, failure_count: 2 }));
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, usage, events: events.promise },
    ]);
    await page.click(button(page.root, "Refresh"));
    expect(page.text()).toContain("60%");
    expect(page.text()).not.toContain("server-error");
    expect(page.text()).toContain("Loading request details");
    expect(page.text()).not.toContain("pluxy keeps the details");
    await act(async () => {
      events.resolve(failureDetails("latest-model"));
    });
    await settle();
    expect(page.text()).toContain("latest-model");
    expect(page.text()).toContain("2 failed in 7 days. pluxy keeps the details of the last one, above.");
  });

  test("empty details arriving before the summary do not imply that old failures expired", async () => {
    const usage = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, usage: usage.promise },
    ]);
    await page.click(button(page.root, "Refresh"));
    expect(page.text()).not.toContain("no longer keeps");
    await act(async () => {
      usage.resolve(ok(usageBody(5)));
    });
    await settle();
    expect(page.text()).toContain("No request failed.");
  });

  test("the week shows its totals while request details load and keeps the reasons on a failed refresh", async () => {
    const events = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([
      { ...good, usage: oneFailure, events: events.promise },
      { ...good, usage: oneFailure, events: hiccup },
    ]);
    expect(page.text()).toContain("80%");
    expect(page.text()).toContain("Loading request details");
    expect(page.text()).not.toContain("no longer keeps");
    expect(page.text()).not.toContain("no requests yet");
    await act(async () => {
      events.resolve(failureDetails());
    });
    await settle();
    expect(page.text()).toContain("server-error");
    expect(page.text()).not.toContain("Loading request details");
    await page.click(button(page.root, "Refresh"));
    expect(page.text()).toContain("server-error");
    expect(page.text()).toContain("Showing earlier request details.");
    expect(page.text()).not.toContain("The 1 failed request");
    expect(count(page.text(), "Could not refresh.")).toBe(1);
    expect(count(page.text(), "Try again")).toBe(1);
  });

  test("a previous empty read says nothing about the details of a new failure", async () => {
    const events = Promise.withResolvers<Reply<unknown>>();
    const usage = ok(usageBody(6, { success_count: 5, failure_count: 1 }));
    const page = await mount([good, { ...good, usage, events: events.promise }]);
    await page.click(button(page.root, "Refresh"));
    expect(page.text()).not.toContain("no longer keeps");
    expect(page.text()).toContain("Loading request details");
    await act(async () => {
      events.resolve(hiccup);
    });
    await settle();
    expect(page.text()).not.toContain("no longer keeps");
    expect(page.text()).toContain("Could not read request details.");
    expect(count(page.text(), "Try again")).toBe(1);
  });

  test("a hung summary times out, a retry recovers and a late reply cannot replace it", async () => {
    jest.useFakeTimers();
    try {
      const usage = Promise.withResolvers<Reply<unknown>>();
      const page = await mount([
        { ...good, usage: usage.promise },
        good,
        { ...good, usage: ok(usageBody(9)) },
      ]);
      await page.click(button(page.root, "Refresh"));
      const reads = () => page.calls.filter((c) => c.startsWith("GET /usage?"));
      expect(reads()).toHaveLength(1);
      await act(async () => {
        jest.advanceTimersByTime(READ_MS);
      });
      await settle();
      expect(page.text()).toContain("Could not read the last 7 days.");
      await page.click(button(page.root, "Try again"));
      expect(reads()).toHaveLength(2);
      expect(page.text()).toContain("5requests");
      await act(async () => {
        usage.resolve(ok(usageBody(1)));
      });
      await settle();
      expect(page.text()).toContain("5requests");
      await act(async () => {
        jest.advanceTimersByTime(HOME_POLL_MS - READ_MS);
      });
      await settle();
      expect(reads()).toHaveLength(3);
      expect(page.text()).toContain("9requests");
    } finally {
      jest.useRealTimers();
    }
  });

  test("a refused read signs out once even when another read is still waiting", async () => {
    let refusals = 0;
    const usage = new Promise<Reply<unknown>>(() => {});
    await mount([{ ...good, usage, events: { status: 401 } }], {
      unauthorized: () => refusals++,
    });
    expect(refusals).toBe(1);
  });

  test("a first load that fails in every read is one pane, never a notice for each", async () => {
    const page = await mount([{ accounts: hiccup, status: hiccup, usage: hiccup, events: hiccup }]);
    expect(count(page.text(), "pluxy could not list its accounts.")).toBe(1);
    expect(page.text()).toContain("core hiccup");
    expect(page.text()).not.toContain("Could not refresh");
  });

  test("a core that does not answer says so", async () => {
    const page = await mount([{ accounts: down, status: down, usage: down, events: down }]);
    expect(page.text()).toContain("Cannot reach pluxy.");
  });

  test("reads failing in one refresh give one stale notice, and the quota stays", async () => {
    const page = await mount([good, { accounts: hiccup, status: hiccup, usage: hiccup, events: hiccup }]);
    expect(page.text()).toContain("work-1");
    await page.click(button(page.root, "Refresh"));
    expect(count(page.text(), "Could not refresh.")).toBe(1);
    expect(page.text()).toContain("work-1");
    expect(page.text()).toContain("Everything is serving.");
  });

  test("Refresh asks for each account's quota with an age core can serve from, and never re-asks an account that has none", async () => {
    forgetWindows();
    const accounts = list(
      account("work-1", { extension: claude, kind: "oauth" }),
      account("claude-key", { extension: claude, kind: "api_key" }),
    );
    const none = await mount([{ ...good, accounts }]);
    const reads = (calls: string[]) => calls.filter((c) => /\/quota(\?|$)/.test(c));
    expect(reads(none.calls).sort()).toEqual([
      "GET /accounts/claude-key/quota?max_age=120s",
      "GET /accounts/work-1/quota?max_age=120s",
    ]);
    await none.click(button(none.root, "Refresh"));
    expect(reads(none.calls)).toHaveLength(2);
    forgetWindows();

    const read = await mount([{ ...good, accounts }], {
      quota: ok({
        fetched_at: new Date(NOW).toISOString(),
        quota: { plan: "Pro", limits: [{ id: "five_hour", window_seconds: 18000, used_percent: 10 }] },
      }),
    });
    expect(reads(read.calls)).toHaveLength(2);
    await read.click(button(read.root, "Refresh"));
    expect(reads(read.calls)).toHaveLength(4);
    expect(reads(read.calls).every((c) => c.endsWith("?max_age=120s"))).toBe(true);
    forgetWindows();
  });

  test("with no accounts it asks one question and offers the kinds of account and guided setup, nothing else", async () => {
    const page = await mount([{ ...good, accounts: list() }], {
      clients: [
        { id: "claude-code", name: "Claude Code", installed: true, config: "", state: "not-configured" },
      ],
    });
    const text = page.text();
    expect(text).toContain("Which AI account should pluxy use?");
    expect(text).toContain("Guided setup");
    expect(text).toContain("Found on this computer: Claude Code. Setup can connect it to pluxy.");
    const kinds = parts(page.root, "home-kind", "class");
    expect(kinds.map((k) => attr(k, "href"))).toEqual([
      "#/add-account?provider=pluxy%2Fclaude",
      "#/add-account?provider=pluxy%2Fcodex",
      "#/add-account?provider=pluxy%2Fantigravity",
      "#/add-account?provider=pluxy%2Fxai",
      "#/add-account",
    ]);
    expect(text).not.toContain("Point a tool at pluxy");
    expect(parts(page.root, "home-quota")).toHaveLength(0);
    expect(parts(page.root, "segmented")).toHaveLength(0);
    expect(text).not.toContain("Last 7 days");
  });

  test("with accounts it leads with the status, then quota, then extension cards, then the week, and does not repeat Tools' connection card", async () => {
    const page = await mount([good]);
    const text = page.text();
    expect(text).toContain("Everything is serving.");
    expect(text).toContain("2 serving · no requests yet");
    const order = ["home-status", "home-quota", "slot", "home-activity"].map((p) =>
      text.indexOf(parts(page.root, p)[0]?.textContent ?? "missing"),
    );
    expect(order).toEqual([...order].sort((a, b) => a - b));
    expect(text).not.toContain("Point a tool at pluxy");
    expect(parts(page.root, "connection-card")).toHaveLength(0);
    expect(text).not.toContain("Latest requests");
  });

  test("the view switch shows quota by account, and is kept for next time", async () => {
    const page = await mount([good]);
    expect(attr(parts(page.root, "home-quota")[0] as FakeNode, "data-view")).toBe("provider");
    const radios = all(parts(page.root, "segmented")[0] as FakeNode, "input");
    await page.click(radios[1] as FakeNode, "change");
    expect(attr(parts(page.root, "home-quota")[0] as FakeNode, "data-view")).toBe("account");
    expect(parts(page.root, "home-account").map((c) => all(c, "span")[0]?.textContent)).toEqual([
      "work-1",
      "work-2",
    ]);
    expect(page.prefs.get("home-view")).toBe("account");
    await page.unmount();
    const again = await mount([good], { prefs: page.prefs });
    expect(attr(parts(again.root, "home-quota")[0] as FakeNode, "data-view")).toBe("account");
  });

  test("a quota-only account's credit balance shows on its card, beside any windows it reports", async () => {
    forgetWindows();
    const ollama = "pluxy/ollama-quota";
    const quota = (limits: Windows["limits"]) => ({
      quota: { limits },
      fetched_at: new Date().toISOString(),
    });
    const balance = { id: "purchased_credit", label: "Purchased credit", unit: "usd", remaining: 7.25 };
    const included = { id: "included_credit", label: "Included credit", unit: "usd", remaining: 3.2 };
    const weekly = { id: "weekly", window_seconds: 604_800, used_percent: 45 };
    const accounts = list(
      account("balance-only", {
        extension: ollama,
        kind: "api_key",
        quota_only: true,
        quota: quota([balance]),
      }),
      account("both", {
        extension: ollama,
        kind: "api_key",
        quota_only: true,
        quota: quota([included, balance, weekly]),
      }),
    );
    const page = await mount([
      {
        ...good,
        accounts,
        status: ok({ ...statusBody, extensions: [...statusBody.extensions, { id: ollama }] }),
      },
    ]);
    const balances = parts(page.root, "home-balance").map((b) => b.textContent);
    expect(balances).toEqual([
      "Purchased credit$7.25 left",
      "Included credit$3.20 left",
      "Purchased credit$7.25 left",
    ]);
  });

  test("by time, quota is called full only when every reading says so", async () => {
    const byTime = async (usedPercent?: number, extra: Account[] = []) => {
      forgetWindows();
      const quota =
        usedPercent === undefined
          ? undefined
          : {
              quota: { limits: [{ id: "five_hour", window_seconds: 18_000, used_percent: usedPercent }] },
              fetched_at: new Date().toISOString(),
            };
      const page = await mount(
        [
          {
            ...good,
            accounts: list(account("work-1", { extension: claude, kind: "oauth", quota }), ...extra),
          },
        ],
        { prefs: new Map([["home-view", "time"]]) },
      );
      const text = page.text();
      await page.unmount();
      return text;
    };
    const unknown = account("work-2", { extension: claude, kind: "oauth" });
    const mixed = await byTime(0, [unknown]);
    expect(mixed).not.toContain("every account has its full quota");
    expect(mixed).toContain("100% left across 1 of 2 accounts");
    expect(mixed).toContain("Some quota readings are unavailable.");
    const separate = await byTime(0, [{ ...unknown, extension: codex }]);
    expect(separate).not.toContain("every account has its full quota");
    expect(separate).toContain("Some quota readings are unavailable.");
    const partly = await byTime(40);
    expect(partly).toContain("60% left");
    expect(partly).toContain("No account has said when its quota resets.");
    expect(await byTime(0)).toContain("Nothing to come back: every account has its full quota.");
    expect(await byTime()).toContain("No account reports its quota, so pluxy cannot say when it comes back.");
  });

  test("an account that needs the person is listed once with its one fix; Turn on turns it on", async () => {
    const accounts = list(
      account("ok", { extension: claude, kind: "oauth" }),
      account("gone", { label: "Gone", extension: claude, kind: "oauth", state: "reauth_required" }),
      account("closed", { label: "Closed", extension: codex, kind: "oauth", health: { state: "banned" } }),
      account("spare", { extension: codex, kind: "oauth" }),
    );
    const page = await mount([{ ...good, accounts }]);
    const band = parts(page.root, "needs-band")[0];
    if (!band) throw new Error("no needs list");
    expect(page.text()).toContain("2 accounts need you.");
    const fixes = [...all(band, "a"), ...all(band, "button")].filter(
      (n) => attr(n, "data-part") === "button",
    );
    expect(fixes.map((f) => [f.textContent, attr(f, "href"), attr(f, "aria-label")])).toEqual([
      ["Sign in again", "#/accounts/gone/sign-in", "Sign in again: Gone"],
      ["Turn on", undefined, "Turn on: Closed"],
    ]);
    await page.click(button(band, "Turn on"));
    expect(page.calls).toContain("PATCH /accounts/closed");
    await page.unmount();
    const refused = await mount([{ ...good, accounts }], {
      patch: { status: 409 },
    });
    const refusedBand = parts(refused.root, "needs-band")[0] as FakeNode;
    await refused.click(button(refusedBand, "Turn on"));
    expect(refusedBand.textContent).toContain("pluxy returned HTTP 409");
  });

  test("past three accounts that need the person, Home links to Accounts showing only those", async () => {
    const accounts = list(
      account("ok", { extension: claude, kind: "oauth" }),
      ...["n1", "n2", "n3", "n4", "n5"].map((id) =>
        account(id, { extension: claude, kind: "oauth", state: "reauth_required" }),
      ),
    );
    const page = await mount([{ ...good, accounts }]);
    const band = parts(page.root, "needs-band")[0];
    if (!band) throw new Error("no needs list");
    const more = all(band, "a").find((n) => n.textContent === "2 more on Accounts");
    expect(more && attr(more, "href")).toBe("#/accounts?show=needs");
  });

  test("the week names tools by their keys, links every failed request and says when reasons are partial", async () => {
    const usage = ok(
      usageBody(10, {
        success_count: 8,
        failure_count: 2,
        keys: [{ name: "k1", total_requests: 10, success_count: 8, failure_count: 2, success_rate: 0.8 }],
        accounts: [
          { name: "work-1", total_requests: 10, success_count: 8, failure_count: 2, success_rate: 0.8 },
        ],
      }),
    );
    const events = ok({
      events: [
        {
          seq: 1,
          timestamp: new Date().toISOString(),
          model: "m",
          failed: true,
          status: 429,
          error_code: "rate_limit",
          account: "work-1",
          latency_ms: 1,
          tokens: {},
        },
      ],
      next: 0,
      more: false,
      lost: false,
    });
    const page = await mount([{ ...good, usage, events }], {
      keys: [{ id: "k1", masked: "sk-…a1", label: "Claude Code" }],
    });
    const week = parts(page.root, "home-activity")[0];
    if (!week) throw new Error("no week");
    expect(week.textContent).toContain("Claude Code2 failed10");
    expect(week.textContent).toContain("80%");
    const lastOne = all(week, "a").find((a) => a.textContent === "The last one");
    expect(lastOne && attr(lastOne, "href")).toBe("#/requests?failed=1");
    expect(week.textContent).toContain("2 failed in 7 days. pluxy keeps the details of the last one, above.");
    expect(week.textContent).not.toContain("All 2 failed requests");
    expect(page.text()).toContain("last request");
    await page.unmount();
    const gone = await mount([{ ...good, usage, events: noEvents }]);
    const text = parts(gone.root, "home-activity")[0]?.textContent ?? "";
    expect(text).toContain("2 failed in 7 days. pluxy no longer keeps their details.");
    expect(text).not.toContain("No request failed.");
  });

  test("the week's accounts past the first four are one others row with their requests", async () => {
    const group = (name: string, n: number) => ({
      name,
      total_requests: n,
      success_count: n,
      failure_count: 0,
      success_rate: 1,
    });
    const usage = ok(
      usageBody(21, {
        accounts: [group("a", 6), group("b", 5), group("c", 4), group("d", 3), group("e", 2), group("f", 1)],
      }),
    );
    const page = await mount([{ ...good, usage }]);
    const others = parts(page.root, "ha-share", "class").find((n) => attr(n, "data-others") !== undefined);
    expect(others?.textContent).toBe("2 others3");
    expect(all(others as FakeNode, "a")[0] && attr(all(others as FakeNode, "a")[0] as FakeNode, "href")).toBe(
      "#/accounts",
    );
  });

  test("when Home read only its limit of failures, it says the reasons are from those and links them all", async () => {
    const failure = (seq: number) => ({
      seq,
      timestamp: new Date().toISOString(),
      model: "m",
      failed: true,
      status: 429,
      error_code: "rate_limit",
      account: "work-1",
      latency_ms: 1,
      tokens: {},
    });
    const usage = ok(usageBody(600, { success_count: 100, failure_count: 500 }));
    const events = ok({
      events: Array.from({ length: FAILED_READ }, (_, i) => failure(i + 1)),
      next: 0,
      more: true,
      lost: false,
    });
    const page = await mount([{ ...good, usage, events }]);
    const week = parts(page.root, "home-activity")[0]?.textContent ?? "";
    expect(week).toContain(`500 failed in 7 days. The reasons above are from the latest ${FAILED_READ}.`);
    expect(week).toContain("All 500 failed requests");
    expect(week).not.toContain("pluxy keeps the details");
  });

  test("a kind that does not serve is kept aside, named by both kinds, with a way to Routing", async () => {
    const accounts = list(
      account("sub", { extension: claude, kind: "oauth", priority: 10 }),
      account("key-1", { extension: claude, kind: "api_key", priority: 0 }),
      account("key-2", { extension: claude, kind: "api_key", priority: 0 }),
    );
    const page = await mount([{ ...good, accounts }]);
    const aside = parts(page.root, "home-standby")[0];
    expect(aside?.textContent).toContain(
      "Kept aside: Claude requests use your subscriptions, never these keys.",
    );
    expect(page.text()).toContain("1 serving · 2 kept aside");
    expect(all(aside as FakeNode, "a").map((a) => attr(a, "href"))).toEqual(["#/settings/routing"]);
    const chip = all(aside as FakeNode, "button")[0] as FakeNode;
    const tip = all(aside as FakeNode, "span").find((s) => attr(s, "role") === "tooltip");
    expect(chip.textContent).toBe("Kept aside");
    expect(attr(chip, "aria-describedby")).toBe(tip && attr(tip, "id"));
    expect(tip?.textContent).toBe("Kept aside: Claude requests use your subscriptions, never these keys.");
    await page.unmount();
    const byAccount = await mount([{ ...good, accounts }], { prefs: new Map([["home-view", "account"]]) });
    expect(byAccount.text()).toContain("Kept aside: requests use your subscriptions.");
  });

  test("by account, an exhausted account still shows its other quota windows alongside its state", async () => {
    const accounts = list(
      account("side-pro", {
        label: "Side project",
        extension: claude,
        kind: "oauth",
        priority: 10,
        health: { state: "exhausted", until: new Date(Date.now() + HOUR).toISOString() },
      }),
    );
    const quota = ok({
      fetched_at: new Date().toISOString(),
      quota: {
        plan: "Pro",
        limits: [
          {
            id: "five_hour",
            label: "5-hour limit",
            used_percent: 100,
            window_seconds: 5 * 3600,
            resets_at: Math.floor(Date.now() / 1000) + 3600,
          },
          {
            id: "weekly",
            label: "Weekly limit",
            used_percent: 7,
            window_seconds: 7 * 86400,
            resets_at: Math.floor(Date.now() / 1000) + 3 * 86400,
          },
        ],
      },
    });
    const page = await mount([{ ...good, accounts }], { quota, prefs: new Map([["home-view", "account"]]) });
    const text = page.text();
    expect(text).toContain("Limit used up");
    expect(text).toContain("0% left");
    expect(text).toContain("93% left");
  });

  test("with the record off it says so, with a link to the setting", async () => {
    const page = await mount([{ ...good, usage: ok({ ...usageBody(0), enabled: false }) }]);
    expect(page.text()).toContain("pluxy is not keeping a record of requests");
    const link = all(page.root, "a").find((a) => a.textContent === "Turn it on in Settings");
    expect(link && attr(link, "href")).toBe("#/settings/logging");
  });

  test("the extension suggestions can be hidden, and stay hidden", async () => {
    const page = await mount([good]);
    expect(parts(page.root, "slot-suggestion")).toHaveLength(1);
    expect(page.calls).toContain("GET /pieces?slot=home.card");
    await page.click(button(page.root, "Hide suggestions"));
    expect(parts(page.root, "slot-suggestion")).toHaveLength(0);
    expect(parts(page.root, "slot-hidden")).toHaveLength(1);
    expect(page.prefs.get("extension-suggestions")).toBe("hidden");
    await page.unmount();
    const again = await mount([good], { prefs: page.prefs });
    expect(parts(again.root, "slot")).toHaveLength(0);
  });
});

describe("the layouts", () => {
  test("Home opens in the cockpit, the preview switch changes the layout and keeps it", async () => {
    const page = await mount([good]);
    const home = parts(page.root, "home", "class")[0] as FakeNode;
    expect(attr(home, "data-layout")).toBe("a");
    expect(parts(page.root, "home-provider")).toHaveLength(1);
    const switcher = parts(page.root, "home-layouts")[0] as FakeNode;
    const radios = all(switcher, "input");
    expect(radios).toHaveLength(3);
    await page.click(radios[1] as FakeNode, "change");
    expect(attr(parts(page.root, "home", "class")[0] as FakeNode, "data-layout")).toBe("b");
    expect(page.prefs.get("home-layout")).toBe("b");
    await page.unmount();
    const again = await mount([good], { prefs: page.prefs });
    expect(attr(parts(again.root, "home", "class")[0] as FakeNode, "data-layout")).toBe("b");
    await again.unmount();
    place.hash = "#/home?home=c";
    const asked = await mount([good], { prefs: page.prefs });
    expect(attr(parts(asked.root, "home", "class")[0] as FakeNode, "data-layout")).toBe("c");
    expect(page.prefs.get("home-layout")).toBe("c");
    const radios2 = all(parts(asked.root, "home-layouts")[0] as FakeNode, "input");
    await asked.click(radios2[0] as FakeNode, "change");
    expect(place.hash).toBe("#/home?home=a");
    expect(page.prefs.has("home-layout")).toBe(false);
  });

  test("every layout keeps the status, the quota by provider with its windows, and the week", async () => {
    forgetWindows();
    const quota = ok({
      fetched_at: new Date().toISOString(),
      quota: {
        plan: "Max",
        limits: [
          {
            id: "five_hour",
            window_seconds: 18_000,
            used_percent: 40,
            resets_at: Math.floor(Date.now() / 1000) + 3600,
          },
          { id: "weekly", window_seconds: 604_800, used_percent: 10 },
        ],
      },
    });
    for (const layout of ["a", "b", "c"]) {
      forgetWindows();
      const page = await mount([good], { quota, prefs: new Map([["home-layout", layout]]) });
      const text = page.text();
      expect(text).toContain("Everything is serving.");
      expect(text).toContain("2 serving · no requests yet");
      const region = parts(page.root, "home-provider")[0];
      expect(region && attr(region, "aria-label")).toBe("Claude");
      expect(region?.textContent).toContain("2 of 2 serving");
      const windows = parts(page.root, "home-window").map((w) => w.textContent ?? "");
      expect(windows.some((w) => w.includes("5-hour") && w.includes("60%") && w.includes("left"))).toBe(true);
      expect(windows.some((w) => w.includes("Weekly") && w.includes("90%"))).toBe(true);
      expect(parts(page.root, "home-segment").length).toBeGreaterThanOrEqual(4);
      expect(parts(page.root, "home-activity")).toHaveLength(1);
      await page.unmount();
    }
  });
});

describe("an account that is out", () => {
  const outRound = (): Round => ({
    ...good,
    accounts: list(
      account("work-1", { label: "Work", extension: claude, kind: "oauth" }),
      account("side-pro", {
        label: "Side project",
        extension: claude,
        kind: "oauth",
        health: { state: "exhausted", until: new Date(Date.now() + 90 * 60_000).toISOString() },
      }),
    ),
  });
  const backRound = (): Round => ({
    ...good,
    accounts: list(
      account("work-1", { label: "Work", extension: claude, kind: "oauth" }),
      account("side-pro", { label: "Side project", extension: claude, kind: "oauth" }),
    ),
  });

  for (const layout of ["a", "b", "c"]) {
    test(`layout ${layout} names it as Out with when it is back and who carries the work, and clears it when core says it is back`, async () => {
      forgetWindows();
      const quota = ok({
        fetched_at: new Date().toISOString(),
        quota: {
          plan: "Pro",
          limits: [
            {
              id: "five_hour",
              window_seconds: 18_000,
              used_percent: 100,
              resets_at: Math.floor(Date.now() / 1000) + 90 * 60,
            },
          ],
        },
      });
      const page = await mount([outRound(), backRound()], {
        quota,
        prefs: new Map([["home-layout", layout]]),
      });
      const region = parts(page.root, "home-provider")[0] as FakeNode;
      expect(region.textContent).toContain("1 of 2 serving");
      const band = parts(region, "home-out");
      expect(band).toHaveLength(1);
      const rows = parts(band[0] as FakeNode, "home-out-account");
      expect(rows.map((r) => attr(r, "data-kind"))).toEqual(["exhausted"]);
      const row = rows[0]?.textContent ?? "";
      expect(row).toContain("Out");
      expect(row).toContain("Side project");
      expect(row).toMatch(/back \d{1,2}:\d{2}/);
      expect(row).toMatch(/ · in 1h 30m|in 1h 29m/);
      const link = all(band[0] as FakeNode, "a").find((a) => a.textContent === "Side project");
      expect(link && attr(link, "href")).toBe("#/accounts/side-pro");
      expect(parts(band[0] as FakeNode, "home-carry")[0]?.textContent).toBe("Work is carrying Claude");
      const marked = parts(region, "home-segment").filter((n) => attr(n, "data-exhausted") !== undefined);
      expect(marked.map((n) => attr(n, "aria-label")?.split(",")[0])).toEqual([
        "Side project: Limit used up",
      ]);
      await page.emit({ type: "account.changed", data: { id: "side-pro", state: "ok" } });
      await act(async () => {
        await new Promise((r) => setTimeout(r, EVENT_SETTLE_MS + 20));
      });
      await settle();
      const after = parts(page.root, "home-provider")[0] as FakeNode;
      expect(parts(after, "home-out")).toHaveLength(0);
      expect(after.textContent).toContain("2 of 2 serving");
      expect(page.calls.filter((c) => c === "GET /accounts")).toHaveLength(2);
      await page.unmount();
    });
  }

  test("with nothing serving a provider, the band says so and when the first is back", async () => {
    const until = Date.now() + 2 * HOUR;
    const accounts = list(
      account("side-pro", {
        label: "Side project",
        extension: claude,
        kind: "oauth",
        health: { state: "exhausted", until: new Date(until).toISOString() },
      }),
      account("other", { label: "Other", extension: codex, kind: "oauth" }),
    );
    const page = await mount([{ ...good, accounts }]);
    const claudeRegion = parts(page.root, "home-provider").find((r) => attr(r, "aria-label") === "Claude");
    const carry = parts(claudeRegion as FakeNode, "home-carry")[0]?.textContent ?? "";
    expect(carry).toBe(`Nothing is serving Claude until ${formatTime(until, "clock")}`);
  });
});

describe("in-flight changes", () => {
  const event = (type: string, data: unknown) => ({
    kind: "event" as const,
    event: { id: 1, type, at: "", data },
  });

  test("request.started becomes a listed request, once", () => {
    const change = inFlightChange(
      event("request.started", {
        id: "t1",
        started_at: "2026-12-01T03:00:00Z",
        model: "m",
        key_id: "k1",
        label: "Zed",
      }),
    );
    expect(change).toEqual({
      kind: "started",
      request: {
        id: "t1",
        started_at: "2026-12-01T03:00:00Z",
        model: "m",
        key_id: "k1",
        endpoint: undefined,
        stream: undefined,
      },
    });
    if (!change) return;
    const once = applyInFlight([], change);
    expect(once.map((r) => r.id)).toEqual(["t1"]);
    expect(applyInFlight(once, change)).toBe(once);
  });

  test("request.finished drops the request with its id, and leaves others alone", () => {
    const listed = [
      { id: "t1", started_at: "" },
      { id: "t2", started_at: "" },
    ];
    const change = inFlightChange(event("request.finished", { id: "t1", failed: true }));
    expect(change).toEqual({ kind: "finished", id: "t1" });
    if (!change) return;
    expect(applyInFlight(listed, change).map((r) => r.id)).toEqual(["t2"]);
    expect(applyInFlight(listed, { kind: "finished", id: "nope" })).toBe(listed);
  });

  test("events without an id, of other types, or with wrong fields change nothing", () => {
    expect(inFlightChange({ kind: "resync" })).toBeUndefined();
    expect(inFlightChange(event("request.finished", { model: "m" }))).toBeUndefined();
    expect(inFlightChange(event("request.started", { id: "t1" }))).toBeUndefined();
    expect(
      inFlightChange(event("request.started", { id: "t1", started_at: "x", stream: "yes" })),
    ).toBeUndefined();
    expect(inFlightChange(event("account.changed", { id: "t1" }))).toBeUndefined();
  });
});

describe("finished requests that a read may still list", () => {
  const listed = (...ids: string[]) => ids.map((id) => ({ id, started_at: "" }));

  test("a remembered id is dropped from a reply, others stay", () => {
    const recent = new Map<string, number>();
    rememberFinished(recent, "t1", 1_000);
    const reply = listed("t1", "t2");
    expect(withoutFinished(reply, recent, 1_001).map((r) => r.id)).toEqual(["t2"]);
    const clean = listed("t2");
    expect(withoutFinished(clean, recent, 1_001)).toBe(clean);
  });

  test("an id is forgotten after a few seconds", () => {
    const recent = new Map<string, number>();
    rememberFinished(recent, "t1", 1_000);
    expect(withoutFinished(listed("t1"), recent, 1_000 + FINISHED_MEMORY_MS - 1)).toHaveLength(0);
    expect(withoutFinished(listed("t1"), recent, 1_000 + FINISHED_MEMORY_MS)).toHaveLength(1);
    expect(recent.size).toBe(0);
  });

  test("the memory holds a bounded number of ids, keeping the newest", () => {
    const recent = new Map<string, number>();
    for (let i = 0; i < FINISHED_MEMORY_MAX + 50; i++) rememberFinished(recent, `t${i}`, 1_000);
    expect(recent.size).toBe(FINISHED_MEMORY_MAX);
    expect(recent.has("t0")).toBe(false);
    expect(recent.has(`t${FINISHED_MEMORY_MAX + 49}`)).toBe(true);
  });
});
