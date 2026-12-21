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
  READ_MS,
  toolLine,
  usageQuery,
  verdictOf,
  weekByProvider,
  windowGlance,
} from "../kit/pages/home.helpers";
import type { Windows } from "../kit/parts/hooks";
import { expireWindows, forgetWindows } from "../kit/parts/hooks";
import { clockText, formatTime } from "../kit/time";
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
  } = {},
) {
  let round = -1;
  const calls: string[] = [];
  const stream: { on?: (event: CoreEvent) => void } = {};
  const prefs = once.prefs ?? new Map<string, string>();
  const host = {
    call: async (method: Method, path: string, _body?: unknown): Promise<Reply<unknown>> => {
      calls.push(`${method} ${path}`);
      if (method === "GET" && path === "/accounts") round++;
      const now = rounds[Math.min(round, rounds.length - 1)];
      if (method === "GET" && path === "/accounts") return now?.accounts ?? hiccup;
      if (method === "GET" && path === "/status") return now?.status ?? hiccup;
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
    refresh: async () => {
      await act(async () => {
        stream.on?.({ id: 1, at: "2026-12-01T03:00:01Z", type: "account.changed", data: {} });
      });
      await act(async () => {
        if (jest.isFakeTimers()) jest.advanceTimersByTime(EVENT_SETTLE_MS);
        else await new Promise((r) => setTimeout(r, EVENT_SETTLE_MS + 20));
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
const weekOf = (root: FakeNode) => parts(root, "home-activity")[0];
const reasons = (root: FakeNode) => {
  const week = weekOf(root);
  return week ? all(week, "a").flatMap((a) => (attr(a, "title") ? [attr(a, "title")] : [])) : [];
};
const allFailed = (root: FakeNode) => {
  const week = weekOf(root);
  const link = week && all(week, "a").find((a) => attr(a, "data-all") !== undefined);
  return link && [link.textContent, attr(link, "href")];
};
const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;
function parts(root: FakeNode, name: string, by: "data-part" | "class" = "data-part"): FakeNode[] {
  const own =
    by === "class" ? (attr(root, "class") ?? "").split(" ").includes(name) : attr(root, by) === name;
  return [...(own ? [root] : []), ...root.childNodes.flatMap((c) => parts(c, name, by))];
}

describe("the page", () => {
  test("an installed AI service with no account is a row in the quota list, with a Sign in button", async () => {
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
    const quota = parts(page.root, "home-quota")[0];
    expect(quota).toBeDefined();
    if (!quota) return;
    const unsigned = parts(quota, "not-signed-in-row");
    expect(unsigned.map((n) => attr(n, "data-extension"))).toEqual(["pluxy/codex", "pluxy/xai"]);
    expect(unsigned.map((n) => n.textContent)).toEqual([
      "ChatGPT (Codex)No accountSign in",
      "Grok (xAI)No accountSign in",
    ]);
    expect(unsigned.flatMap((n) => all(n, "a")).map((a) => [attr(a, "aria-label"), attr(a, "href")])).toEqual(
      [
        ["Sign in to ChatGPT (Codex)", "#/add-account?provider=pluxy%2Fcodex"],
        ["Sign in to Grok (xAI)", "#/add-account?provider=pluxy%2Fxai"],
      ],
    );
    expect(parts(quota, "home-provider").map((n) => attr(n, "data-provider"))).toEqual([claude]);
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
    expect(parts(page.root, "home-provider")).toHaveLength(1);
    expect(parts(page.root, "not-signed-in-row")).toHaveLength(0);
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

  test("a slow usage summary leaves the quota usable until the week arrives", async () => {
    const usage = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([{ ...good, usage: usage.promise }]);
    const week = () => weekOf(page.root)?.textContent ?? "";
    expect(parts(page.root, "home-provider").map((n) => attr(n, "data-provider"))).toEqual([claude]);
    expect(parts(page.root, "home-provider")[0]?.textContent).toContain("2 accounts");
    expect(week()).toContain("Loading…");
    expect(week()).not.toContain("No requests yet.");
    await act(async () => {
      usage.resolve(ok(usageBody(5, { success_count: 1, failure_count: 4 })));
    });
    await settle();
    expect(week()).not.toContain("Loading…");
    expect(week()).toContain("Went through20%");
    expect(allFailed(page.root)).toEqual(["All failed requests4", "#/requests?failed=1"]);
  });

  test("when the failed requests cannot be read, the week still counts and links them, and the next read gives their reasons", async () => {
    const usage = ok(usageBody(5, { success_count: 3, failure_count: 2 }));
    const page = await mount([
      { ...good, usage, events: hiccup },
      { ...good, usage, events: failureDetails() },
    ]);
    expect(reasons(page.root)).toEqual([]);
    expect(allFailed(page.root)).toEqual(["All failed requests2", "#/requests?failed=1"]);
    expect(page.text()).not.toContain("No requests yet.");
    await page.refresh();
    expect(reasons(page.root)).toEqual(["server-error"]);
    expect(allFailed(page.root)).toEqual(["All failed requests2", "#/requests?failed=1"]);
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
    const week = () => weekOf(page.root)?.textContent ?? "";
    expect(reasons(page.root)).toEqual(["server-error"]);
    await page.refresh();
    expect(week()).toContain("80%");
    expect(reasons(page.root)).not.toContain("first-new-model");
    expect(reasons(page.root)).not.toContain("second-new-model");
    expect(count(page.text(), "Could not refresh.")).toBe(1);
    await page.click(button(page.root, "Try again"));
    expect(week()).toContain("60%");
    expect(reasons(page.root)).toEqual(["first-new-model", "second-new-model"]);
    expect(allFailed(page.root)).toEqual(["All failed requests2", "#/requests?failed=1"]);
  });

  test("a new week with no failures drops old reasons while details are still pending", async () => {
    const events = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, events: events.promise },
    ]);
    const week = () => weekOf(page.root)?.textContent ?? "";
    expect(reasons(page.root)).toEqual(["server-error"]);
    await page.refresh();
    expect(week()).toContain("100%");
    expect(reasons(page.root)).toEqual([]);
    expect(allFailed(page.root)).toBeUndefined();
    expect(week()).toContain("FailedNone");
    await act(async () => {
      events.resolve(noEvents);
    });
    await settle();
    expect(week()).toContain("FailedNone");
  });

  test("a failed detail refresh cannot restore old reasons when no request failed", async () => {
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, events: hiccup },
      { ...good, usage: oneFailure, events: failureDetails("retry-model") },
    ]);
    expect(reasons(page.root)).toEqual(["server-error"]);
    await page.refresh();
    expect(reasons(page.root)).toEqual([]);
    expect(weekOf(page.root)?.textContent).toContain("FailedNone");
    expect(count(page.text(), "Try again")).toBe(1);
    await page.click(button(page.root, "Try again"));
    expect(reasons(page.root)).toEqual(["retry-model"]);
    expect(page.text()).not.toContain("Could not refresh.");
  });

  test("new failure totals do not present old reasons as the latest ones", async () => {
    const events = Promise.withResolvers<Reply<unknown>>();
    const usage = ok(usageBody(5, { success_count: 3, failure_count: 2 }));
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, usage, events: events.promise },
    ]);
    await page.refresh();
    expect(page.text()).toContain("60%");
    expect(reasons(page.root)).toEqual([]);
    expect(allFailed(page.root)).toEqual(["All failed requests2", "#/requests?failed=1"]);
    await act(async () => {
      events.resolve(failureDetails("latest-model"));
    });
    await settle();
    expect(reasons(page.root)).toEqual(["latest-model"]);
  });

  test("empty details arriving before the summary do not drop the failures the week still counts", async () => {
    const usage = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([
      { ...good, usage: oneFailure, events: failureDetails() },
      { ...good, usage: usage.promise },
    ]);
    await page.refresh();
    expect(allFailed(page.root)).toEqual(["All failed requests1", "#/requests?failed=1"]);
    await act(async () => {
      usage.resolve(ok(usageBody(5)));
    });
    await settle();
    expect(weekOf(page.root)?.textContent).toContain("FailedNone");
  });

  test("the week shows its totals while request details load and keeps the reasons on a failed refresh", async () => {
    const events = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([
      { ...good, usage: oneFailure, events: events.promise },
      { ...good, usage: oneFailure, events: hiccup },
    ]);
    expect(page.text()).toContain("80%");
    expect(reasons(page.root)).toEqual([]);
    expect(allFailed(page.root)).toEqual(["All failed requests1", "#/requests?failed=1"]);
    await act(async () => {
      events.resolve(failureDetails());
    });
    await settle();
    expect(reasons(page.root)).toEqual(["server-error"]);
    await page.refresh();
    expect(reasons(page.root)).toEqual(["server-error"]);
    expect(count(page.text(), "Could not refresh.")).toBe(1);
    expect(count(page.text(), "Try again")).toBe(1);
  });

  test("a previous empty read gives no reasons for a new failure, and a failed read of them is one notice", async () => {
    const events = Promise.withResolvers<Reply<unknown>>();
    const usage = ok(usageBody(6, { success_count: 5, failure_count: 1 }));
    const page = await mount([good, { ...good, usage, events: events.promise }]);
    await page.refresh();
    expect(reasons(page.root)).toEqual([]);
    expect(allFailed(page.root)).toEqual(["All failed requests1", "#/requests?failed=1"]);
    await act(async () => {
      events.resolve(hiccup);
    });
    await settle();
    expect(reasons(page.root)).toEqual([]);
    expect(count(page.text(), "Could not refresh.")).toBe(1);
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
      const reads = () => page.calls.filter((c) => c.startsWith("GET /usage?"));
      expect(reads()).toHaveLength(1);
      await act(async () => {
        jest.advanceTimersByTime(READ_MS);
      });
      await settle();
      expect(page.text()).toContain("Could not read the last 7 days.");
      await page.click(button(page.root, "Try again"));
      expect(reads()).toHaveLength(2);
      expect(page.text()).toContain("Requests5");
      await act(async () => {
        usage.resolve(ok(usageBody(1)));
      });
      await settle();
      expect(page.text()).toContain("Requests5");
      await act(async () => {
        jest.advanceTimersByTime(HOME_POLL_MS - READ_MS);
      });
      await settle();
      expect(reads()).toHaveLength(3);
      expect(page.text()).toContain("Requests9");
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
    const claudeRow = () => parts(page.root, "home-provider")[0]?.textContent ?? "";
    expect(claudeRow()).toContain("Claude2 accounts");
    await page.refresh();
    expect(count(page.text(), "Could not refresh.")).toBe(1);
    expect(claudeRow()).toContain("Claude2 accounts");
  });

  test("Refresh from the command palette asks for each account's quota with an age core can serve from, and never re-asks an account that has none", async () => {
    forgetWindows();
    const accounts = list(
      account("work-1", { extension: claude, kind: "oauth" }),
      account("claude-key", { extension: claude, kind: "api_key" }),
    );
    const reads = (calls: string[]) => calls.filter((c) => /\/quota(\?|$)/.test(c));
    const none = await mount([{ ...good, accounts }]);
    expect(reads(none.calls).sort()).toEqual([
      "GET /accounts/claude-key/quota?max_age=120s",
      "GET /accounts/work-1/quota?max_age=120s",
    ]);
    await none.unmount();
    expireWindows();
    const noneAgain = await mount([{ ...good, accounts }]);
    expect(reads(noneAgain.calls)).toHaveLength(0);
    await noneAgain.unmount();
    forgetWindows();

    const quota = ok({
      fetched_at: new Date(NOW).toISOString(),
      quota: { plan: "Pro", limits: [{ id: "five_hour", window_seconds: 18000, used_percent: 10 }] },
    });
    const read = await mount([{ ...good, accounts }], { quota });
    expect(reads(read.calls)).toHaveLength(2);
    await read.unmount();
    expireWindows();
    const readAgain = await mount([{ ...good, accounts }], { quota });
    expect(reads(readAgain.calls)).toHaveLength(2);
    expect(reads(readAgain.calls).every((c) => c.endsWith("?max_age=120s"))).toBe(true);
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

  test("with accounts it shows quota, then extension cards, then the last 7 days, with no status line or view switch when all is well", async () => {
    const page = await mount([good]);
    const text = page.text();
    expect(parts(page.root, "home-status")).toHaveLength(0);
    expect(text).not.toContain("Everything is serving.");
    const order = ["home-quota", "slot", "home-activity"].map((p) =>
      text.indexOf(parts(page.root, p)[0]?.textContent ?? "missing"),
    );
    expect(order).toEqual([...order].sort((a, b) => a - b));
    expect(attr(parts(page.root, "home-activity")[0] as FakeNode, "aria-label")).toBe("Last 7 days");
    expect(parts(page.root, "segmented")).toHaveLength(0);
    expect(all(page.root, "input")).toHaveLength(0);
    expect(text).not.toContain("Point a tool at pluxy");
    expect(parts(page.root, "connection-card")).toHaveLength(0);
    expect(text).not.toContain("Latest requests");
  });

  test("a serious state is one notice above the quota: safe mode, nothing serving, most requests failing", async () => {
    const status = (page: Awaited<ReturnType<typeof mount>>) => {
      const box = parts(page.root, "home-status")[0];
      return box && [attr(box, "data-verdict"), attr(box, "data-tone")];
    };
    const safe = await mount([{ ...good, status: ok({ ...statusBody, safe_mode: true }) }]);
    expect(status(safe)).toEqual(["safe-mode", "bad"]);
    const text = safe.text();
    expect(text.indexOf(parts(safe.root, "home-status")[0]?.textContent ?? "missing")).toBeLessThan(
      text.indexOf(parts(safe.root, "home-quota")[0]?.textContent ?? "missing"),
    );
    await safe.unmount();
    const off = await mount([
      { ...good, accounts: list(account("work-1", { extension: claude, kind: "oauth", disabled: true })) },
    ]);
    expect(status(off)).toEqual(["nothing-serving", "bad"]);
    await off.unmount();
    const failing = await mount([
      { ...good, usage: ok(usageBody(10, { success_count: 2, failure_count: 8 })) },
    ]);
    expect(status(failing)).toEqual(["most-failed", "warn"]);
    await failing.unmount();
    const needs = await mount([
      {
        ...good,
        accounts: list(
          account("work-1", { extension: claude, kind: "oauth" }),
          account("gone", { extension: claude, kind: "oauth", state: "reauth_required" }),
        ),
      },
    ]);
    expect(status(needs)).toBeUndefined();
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
    expect(all(band, "li")).toHaveLength(2);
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

  test("the week names tools by their keys and links every failed request, by reason and all of them", async () => {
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
    const week = weekOf(page.root);
    if (!week) throw new Error("no week");
    expect(week.textContent).toContain("Claude Code2 failed10");
    expect(week.textContent).toContain("80%");
    const tool = all(week, "a").find((a) => a.textContent === "Claude Code2 failed10");
    expect(tool && attr(tool, "href")).toBe("#/requests?key=k1");
    const reason = all(week, "a").find((a) => attr(a, "title") === "m");
    expect(reason && attr(reason, "href")).toBe("#/requests?failed=1&reason=rate_limit&model=m");
    expect(allFailed(page.root)).toEqual(["All failed requests2", "#/requests?failed=1"]);
    await page.unmount();
    const gone = await mount([{ ...good, usage, events: noEvents }]);
    expect(reasons(gone.root)).toEqual([]);
    expect(allFailed(gone.root)).toEqual(["All failed requests2", "#/requests?failed=1"]);
    expect(weekOf(gone.root)?.textContent).not.toContain("None");
  });

  test("the week's tools past the first four are one others row with their requests", async () => {
    const group = (name: string, n: number) => ({
      name,
      total_requests: n,
      success_count: n,
      failure_count: 0,
      success_rate: 1,
    });
    const usage = ok(
      usageBody(21, {
        keys: [group("a", 6), group("b", 5), group("c", 4), group("d", 3), group("e", 2), group("f", 1)],
      }),
    );
    const page = await mount([{ ...good, usage }]);
    const rows = all(weekOf(page.root) as FakeNode, "a").filter((a) => attr(a, "class") === "ha-row");
    const others = rows.find((a) => a.textContent === "2 others3");
    expect(others && attr(others, "href")).toBe("#/usage");
    expect(rows.map((a) => a.textContent).slice(0, 5)).toEqual(["a6", "b5", "c4", "d3", "2 others3"]);
  });

  test("when Home read only its limit of failures, it gives their reasons and links all of them", async () => {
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
    const reason = all(weekOf(page.root) as FakeNode, "a").find((a) => attr(a, "title") === "m");
    expect(reason?.textContent).toMatch(new RegExp(`${FAILED_READ}$`));
    expect(allFailed(page.root)).toEqual(["All failed requests500", "#/requests?failed=1"]);
  });

  test("keys kept aside are left out of a provider's row: it counts and measures the accounts that serve", async () => {
    forgetWindows();
    const accounts = list(
      account("sub", { extension: claude, kind: "oauth", priority: 10 }),
      account("key-1", { extension: claude, kind: "api_key", priority: 0 }),
      account("key-2", { extension: claude, kind: "api_key", priority: 0 }),
    );
    const page = await mount([{ ...good, accounts }]);
    const rows = parts(page.root, "home-provider");
    expect(rows.map((r) => attr(r, "data-provider"))).toEqual([claude]);
    expect(rows[0]?.textContent).toContain("Claude1 account");
    expect(page.text()).not.toContain("Kept aside");
  });

  test("with the record off it says so, with a link to the setting", async () => {
    const page = await mount([{ ...good, usage: ok({ ...usageBody(0), enabled: false }) }]);
    expect(page.text()).toContain("pluxy is not keeping a record of requests");
    const link = all(page.root, "a").find((a) => a.textContent === "Turn it on");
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

  test("a provider with one account out counts it as not serving, and counts it again when core says it is back", async () => {
    forgetWindows();
    const page = await mount([outRound(), backRound()]);
    const row = () => parts(page.root, "home-provider")[0] as FakeNode;
    expect(attr(row(), "data-state")).not.toBe("out");
    expect(row().textContent).toContain("1 of 2 serving");
    expect(page.text()).not.toContain("Side project");
    await page.emit({ type: "account.changed", data: { id: "side-pro", state: "ok" } });
    await act(async () => {
      await new Promise((r) => setTimeout(r, EVENT_SETTLE_MS + 20));
    });
    await settle();
    expect(row().textContent).toContain("2 accounts");
    expect(page.calls.filter((c) => c === "GET /accounts")).toHaveLength(2);
  });

  test("with nothing serving a provider, its row says it is out and until when", async () => {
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
    const claudeRow = parts(page.root, "home-provider").find((r) => attr(r, "data-provider") === claude);
    expect(claudeRow && attr(claudeRow, "data-state")).toBe("out");
    const meter = claudeRow && parts(claudeRow, "meter")[0];
    expect(meter && attr(meter, "data-tone")).toBe("danger");
    expect(meter?.textContent).toContain(`Out until ${clockText(until, Date.now())}`);
    expect(
      parts(page.root, "home-provider").find((r) => attr(r, "data-provider") === codex)?.textContent,
    ).toContain("1 account");
  });
});
