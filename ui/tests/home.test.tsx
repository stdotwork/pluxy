import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  jest,
  setSystemTime,
  test,
} from "bun:test";
import { act } from "preact/test-utils";
import { type Account, api } from "../kit/api";
import type { Package } from "../kit/api/packages";
import type { SetupClient } from "../kit/api/setup";
import type { UsageEvent } from "../kit/api/usageEvents";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Host, Method, Reply } from "../kit/host";
import { usageQuery } from "../kit/pages/accountPanel.helpers";
import { AccountsPage } from "../kit/pages/accounts";
import {
  COUNTS_AFTER_MS,
  EVENT_SETTLE_MS,
  HOME_POLL_MS,
  HomePage,
  homeMore,
  QUOTA_AFTER_MS,
} from "../kit/pages/home";
import {
  type Counts,
  failingTools,
  glanceOf,
  groupAccounts,
  providersOf,
  READ_MS,
  toolToConnect,
  verdictOf,
} from "../kit/pages/home.helpers";
import type { Windows } from "../kit/parts/hooks";
import { expireWindows, forgetWindows } from "../kit/parts/hooks";
import { accountStatus } from "../kit/parts/status";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { createRefreshHub, RefreshContext } from "../kit/refresh";
import { clockText, formatTime } from "../kit/time";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

beforeAll(() => homeMore.load());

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
    const [x, c] = providersOf({ accounts, windows, running, now: NOW });
    expect(c?.name).toBe("Claude");
    expect(c?.pools.map((p) => [p.access, p.serves, p.members.length])).toEqual([
      ["subscription", true, 4],
      ["key", false, 1],
    ]);
    expect(x?.pools.map((p) => [p.access, p.serves])).toEqual([["subscription", true]]);
  });

  test("a turned-off account is counted but has no segment; one that needs a sign-in has one that says so", () => {
    const { accounts, windows } = pool();
    const [x, c] = providersOf({ accounts, windows, running, now: NOW });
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
    const [, c] = providersOf({ accounts, windows, running, now: NOW });
    const plans = c?.pools.flatMap((p) => p.members.map((m) => [m.account.id, m.plan?.name, m.plan?.step]));
    expect(plans).toEqual([
      ["work", "Ultra", "200"],
      ["home", "Max", "100"],
      ["side", "Pro", "20"],
      ["team", undefined, undefined],
      ["claude-key", "API", "api"],
    ]);
  });

  test("a provider is out when its serving kind has no account ready, though a key of the other kind is fine", () => {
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
    const [, c] = providersOf({ accounts, windows, running, now: NOW, mask: (_, a) => `#${a.id}` });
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
    expect(v.headline).toBe("Claude has no account ready.");
  });
});

test("providers come in name order, whatever order core lists the accounts in", () => {
  const accounts = [
    account("c", { extension: claude, kind: "oauth" }),
    account("x", { extension: codex, kind: "oauth" }),
  ];
  const names = (list: Account[]) =>
    providersOf({ accounts: list, windows: new Map(), now: NOW }).map((p) => p.name);
  expect(names(accounts)).toEqual(["ChatGPT (Codex)", "Claude"]);
  expect(names([...accounts].reverse())).toEqual(["ChatGPT (Codex)", "Claude"]);
});

describe("a provider at a glance", () => {
  test("it counts the accounts of the kind that serves, without the ones turned off or kept aside", () => {
    const { accounts, windows } = pool();
    const [, c] = providersOf({ accounts, windows, running, now: NOW });
    if (!c) throw new Error("no providers");
    const g = glanceOf(c);
    expect(g.pools.map((p) => p.access)).toEqual(["subscription"]);
    expect([g.serving, g.counted, g.state]).toEqual([2, 3, "ok"]);
    expect(g.members.map((m) => m.account.id).sort()).toEqual(["home", "side", "work"]);
  });

  test("an account that is out is marked used up in its window", () => {
    const { accounts, windows } = pool();
    const [, c] = providersOf({ accounts, windows, running, now: NOW });
    if (!c) throw new Error("no providers");
    const side = c.pools[0]?.windows[0]?.members.find((m) => m.id === "side");
    expect([side?.exhausted, side?.note]).toEqual([true, "Limit used up"]);
  });

  test("a provider with every account off is off", () => {
    const off = providersOf({
      accounts: [account("t", { extension: claude, kind: "oauth", disabled: true })],
      windows: new Map(),
      running,
      now: NOW,
    });
    expect(off[0] && glanceOf(off[0]).state).toBe("off");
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
});

describe("tools whose requests fail now", () => {
  const MINUTE = 60_000;
  const sent = (ago: number, more: Partial<UsageEvent> = {}): UsageEvent => ({
    seq: 1000 - ago,
    id: `r${ago}`,
    timestamp: new Date(NOW - ago * MINUTE).toISOString(),
    model: "sonnet",
    key_id: "cc",
    failed: false,
    latency_ms: 1,
    tokens: {},
    ...more,
  });
  const failed = (ago: number, more: Partial<UsageEvent> = {}) =>
    sent(ago, { failed: true, status: 503, error_code: "unavailable", ...more });
  const found = (...events: UsageEvent[]) =>
    failingTools(events, NOW).map((f) => [f.newest.key_id, f.newest.model, f.count]);

  test("two failures in a row name the tool, and its next answer ends it", () => {
    expect(found(failed(1), failed(2), sent(3))).toEqual([["cc", "sonnet", 2]]);
    expect(found(failed(1), sent(2))).toEqual([]);
    expect(found(sent(0), failed(1), failed(2), failed(3))).toEqual([]);
  });

  test("a week of old failures says nothing once requests are answered", () => {
    const old = Array.from({ length: 30 }, (_, i) => failed(5 + i));
    expect(found(sent(1), ...old)).toEqual([]);
  });

  test("another tool, model or computer that works does not hide the one that fails", () => {
    const works = [sent(0, { key_id: "codex" }), sent(0, { model: "haiku" }), sent(0, { device: "laptop" })];
    expect(found(...works, failed(1), failed(2))).toEqual([["cc", "sonnet", 2]]);
  });

  test("cancelled requests, extensions' own requests and failures over an hour old do not count", () => {
    expect(found(failed(1, { error_code: "cancelled" }), failed(2))).toEqual([]);
    expect(found(failed(1, { package: "a/b" }), failed(2, { package: "a/b" }))).toEqual([]);
    expect(found(failed(61), failed(62))).toEqual([]);
  });

  test("the reason is the newest failure an account gave, not pluxy's own refusal while it waits", () => {
    const refused = { error_code: "rate_limit", status: 429, left_out: [{ account: "a", state: "cooling" }] };
    const down = failed(3, { tried: [{ account: "a", provider: "p", result: "unavailable" }] });
    const [tool] = failingTools([failed(1, refused), failed(2, refused), down], NOW);
    expect(tool?.newest.id).toBe("r1");
    expect(tool?.cause.id).toBe("r3");
    expect(tool?.count).toBe(3);
  });
});

describe("quota readings", () => {
  test("a reset further away than its window is not believed, so it gives no time", () => {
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
  });

  test("an account out of quota that reports one window is not made up in the other", () => {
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

  test("Accounts starts seven local dates at midnight, even across daylight saving", () => {
    const query = new URLSearchParams(
      usageQuery({ now: new Date("2026-10-07T00:30:00+11:00"), hourly: true }),
    );
    expect(query.get("since")).toBe("2026-09-30T14:00:00Z");
    expect(query.get("bucket")).toBe("1h");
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

  test("offers to connect the one tool that is installed, else any tool, and nothing once one is connected", () => {
    expect(toolToConnect([client("Claude Code"), client("Codex", { installed: false })])).toEqual({
      name: "Claude Code",
    });
    expect(toolToConnect([client("Claude Code"), client("Codex")])).toEqual({ name: undefined });
    expect(toolToConnect([client("Claude Code", { installed: false })])).toEqual({ name: undefined });
    expect(toolToConnect([client("Claude Code", { state: "configured" }), client("Codex")])).toBeUndefined();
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
  if (jest.isFakeTimers()) jest.useRealTimers();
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
const alone = {
  linking: { open: false },
  devices: [],
  requests: [],
  accounts: [],
  addresses: [],
  reachable: false,
};
const desk = { id: "d1", name: "desk", online: true, os: "linux", linked_at: "", version: "1.4.0" };
const asked = {
  id: "req1",
  core_id: "d1",
  name: "desk",
  os: "linux",
  version: "1.4.0",
  match: "prairie-dune-quill",
  expires_at: "2099-01-01T00:00:00Z",
};
const noEvents = ok({ events: [], next: 0, more: false, lost: false });

interface Round {
  accounts: Reply<unknown> | Promise<Reply<unknown>>;
  status: Reply<unknown>;
  usage: Reply<unknown> | Promise<Reply<unknown>>;
  events: Reply<unknown> | Promise<Reply<unknown>>;
}

async function advance(ms: number) {
  await act(async () => void jest.advanceTimersByTime(ms));
  await settle();
}

async function mount(
  rounds: Round[],
  once: {
    keys?: unknown[];
    clients?: unknown[];
    prefs?: Map<string, string>;
    patch?: Reply<unknown>;
    slot?: Reply<unknown>;
    quota?: Reply<unknown> | Promise<Reply<unknown>>;
    outages?: () => Reply<unknown> | Promise<Reply<unknown>>;
    packages?: unknown[];
    unauthorized?: () => void;
    settings?: () => Reply<unknown>;
    setup?: () => Reply<unknown>;
    devicesRead?: () => Reply<unknown>;
    devices?: (calls: readonly string[]) => unknown;
    traffic?: unknown;
    yesterday?: Reply<unknown>;
    link?: () => Reply<unknown>;
  } = {},
  Page = HomePage,
) {
  let round = -1;
  const calls: string[] = [];
  const approvals: unknown[] = [];
  const stream: { on?: (event: CoreEvent) => void } = {};
  const prefs = once.prefs ?? new Map<string, string>();
  const host = {
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      calls.push(`${method} ${path}`);
      if (method === "GET" && path === "/accounts") round++;
      const now = rounds[Math.min(round, rounds.length - 1)];
      if (method === "GET" && path === "/accounts") return now?.accounts ?? hiccup;
      if (path === "/outages") return once.outages?.() ?? ok({ outages: [] });
      if (method === "GET" && path === "/status") return now?.status ?? hiccup;
      if (method === "GET" && path.startsWith("/usage/events")) return now?.events ?? hiccup;
      if (path.startsWith("/usage?") && path.includes("until=") && once.yesterday) return once.yesterday;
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
      if (method === "GET" && path === "/devices")
        return once.devicesRead?.() ?? ok(once.devices?.(calls) ?? alone);
      if (path === "/link") return once.link?.() ?? ok({ name: "Studio", core_id: "studio", state: "none" });
      if (path === "/devices/traffic") return once.traffic ? ok(once.traffic) : hiccup;
      if (path === "/devices/requests/req1/approve") {
        approvals.push(body);
        return ok({ device: desk });
      }
      if (method === "PATCH") return once.patch ?? ok({});
      if (method === "POST" && path === "/setup/clients/claude-code/connect")
        return ok({ files: [], client: { id: "claude-code", name: "Claude Code" } });
      if (path === "/login-methods") return ok({ extensions: [{ extension: claude, methods: [] }] });
      if (path === "/client-keys") return once.keys ? ok({ keys: once.keys }) : hiccup;
      if (path === "/packages") return once.packages ? ok({ packages: once.packages }) : hiccup;
      if (path === "/setup" && once.setup) return once.setup();
      if (path === "/settings") return once.settings ? once.settings() : hiccup;
      return ok({
        found: { clients: once.clients ?? [], imports: [] },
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
    themes: { resolved: { layout: { tabs: "top", list: "table" } }, subscribe: () => () => {} },
    unauthorized: once.unauthorized ?? (() => {}),
    extensionsChanged: () => {},
    events: createEventHub(host),
  } as unknown as Kit;
  const hub = createRefreshHub();
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      <RefreshContext.Provider value={hub}>
        <Page />
      </RefreshContext.Provider>
    </KitContext.Provider>,
  );
  await settle();
  return {
    ...page,
    hub,
    calls,
    approvals,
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
const requestsOf = (root: FakeNode) => parts(root, "home-requests")[0]?.textContent ?? "";
const failedOf = (root: FakeNode) => parts(root, "home-failed")[0];
const modelOf = (link: FakeNode) =>
  all(link, "span").find((span) => attr(span, "class") === "hr-model")?.textContent;
const _reasons = (root: FakeNode) => {
  const failed = failedOf(root);
  return failed ? all(failed, "a").flatMap((a) => modelOf(a) ?? []) : [];
};
const _allFailed = (root: FakeNode) => {
  const failed = failedOf(root);
  const link = failed && all(failed, "a")[0];
  return link && [link.textContent, attr(link, "href")];
};
const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;
function parts(root: FakeNode, name: string, by: "data-part" | "class" = "data-part"): FakeNode[] {
  const own =
    by === "class" ? (attr(root, "class") ?? "").split(" ").includes(name) : attr(root, by) === name;
  return [...(own ? [root] : []), ...root.childNodes.flatMap((c) => parts(c, name, by))];
}

describe("the page", () => {
  test("installed AI services with no account are links to sign in, under the accounts", async () => {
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
    const unsigned = parts(quota, "not-signed-in").flatMap((n) => all(n, "a"));
    expect(unsigned.map((a) => [a.textContent, attr(a, "aria-label"), attr(a, "href")])).toEqual([
      ["ChatGPT (Codex)", "Sign in to ChatGPT (Codex)", "#/add-account?provider=pluxy%2Fcodex"],
      ["Grok (xAI)", "Sign in to Grok (xAI)", "#/add-account?provider=pluxy%2Fxai"],
    ]);
    expect(parts(page.root, "home-provider").map((n) => attr(n, "data-provider"))).toEqual([claude]);
  });

  test("Check again distinguishes a failed recheck from settings that are still unreadable", async () => {
    const tool = {
      id: "codex",
      name: "Codex",
      installed: true,
      connected_by_pluxy: true,
      config: "~/.codex/config.toml",
      state: "refused",
    };
    const setup = ok({ found: { clients: [tool], imports: [] }, picks: [] });
    let answer = setup;
    const page = await mount([good], { setup: () => answer });
    answer = hiccup;
    await page.click(button(page.root, "Check again"));
    expect(page.text()).not.toContain("Still not readable.");
    expect(page.text()).toContain("Could not check the settings.");
    answer = setup;
    await page.click(button(page.root, "Check again"));
    expect(page.text()).toContain("Still not readable.");
    expect(page.text()).not.toContain("Could not check the settings.");
    answer = ok({ found: { clients: [{ ...tool, state: "not-configured" }], imports: [] }, picks: [] });
    await page.click(button(page.root, "Check again"));
    expect(page.text()).toContain("Connect again");
    expect(page.text()).not.toContain("Still not readable.");
  });

  test("coding tools set up for another address than pluxy's are named on Overview, with Update tools", async () => {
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

  test("Home says when pluxy cannot save, such as on a full disk", async () => {
    const trouble = "pluxy cannot save in /home/me/.local/share/pluxy: no space left on device";
    const page = await mount([{ ...good, status: ok({ ...statusBody, trouble: [trouble] }) }]);
    expect(page.text()).toContain(trouble);
  });

  test("a request running on a linked computer shows on Home, with where it runs", async () => {
    const running = [
      { id: "t1", started_at: new Date().toISOString(), provider: claude, label: "Claude Code" },
    ];
    const day = { requests: 0, hourly: [], uses: [] };
    const page = await mount([good], {
      devices: () => ({ linking: { open: false }, devices: [desk], requests: [], accounts: [] }),
      traffic: {
        since: "2026-12-26T00:00:00Z",
        hours: 24,
        computers: [
          { ...day, computer: "", running: [] },
          { ...day, computer: desk.id, name: desk.name, running },
        ],
      },
    });
    expect(page.text()).toContain("1 request running");
    expect(page.text()).toContain("On desk");
  });

  test("Overview compares reported requests and links straight to each computer", async () => {
    const computers = [
      desk,
      { ...desk, id: "d2", name: "Travel", online: false, last_seen: "2026-12-01T01:00:00Z" },
    ];
    const day = { hourly: Array(24).fill(0), uses: [], running: [] };
    const page = await mount([good], {
      devices: () => ({ linking: { open: false }, devices: computers, requests: [], accounts: [] }),
      traffic: {
        since: "2026-12-01T00:00:00Z",
        hours: 24,
        computers: [
          { ...day, computer: "", requests: 2 },
          { ...day, computer: "d1", requests: 5 },
          { ...day, computer: "d2", requests: 1 },
        ],
      },
    });
    const row = (id: string) =>
      all(page.root, "a").find((a) => attr(a, "href") === `#/devices/${id}`)?.textContent;
    expect(row("here")).toContain("Studio");
    expect(row("here")).toContain("This computer is your home");
    const reported = (device: string) =>
      all(page.root, "a").find(
        (a) => attr(a, "href") === `#/requests?device=${device}&since=2026-12-01T00%3A00%3A00Z`,
      )?.textContent;
    expect(reported("d1")).toContain("5 requests");
    expect(reported("studio")).toContain("2 requests");
    expect(row("d2")).toContain("Offline");
    expect(page.text()).toContain("Offline usage may arrive later.");
    expect(reported("d2")).toContain("1 request");
    expect(page.calls.filter((c) => c === "GET /devices/traffic")).toHaveLength(1);
    expect(page.calls).not.toContain("GET /link/computers");
  });

  test("quiet computers needing help stay visible ahead of busy ones, with a separate link for all issues", async () => {
    const busy = Array.from({ length: 6 }, (_, i) => ({ ...desk, id: `busy-${i}`, name: `Desktop ${i}` }));
    const laptop = { ...desk, id: "lap", name: "Laptop", providers: [{ id: codex, state: "needs_ok" }] };
    const guest = { ...desk, id: "guest", name: "Guest", online: false };
    const study = {
      ...desk,
      id: "study",
      name: "Study",
      since: "2026-12-01T00:00:00Z",
      status: {
        reported_at: "2026-12-01T01:00:00Z",
        accounts: [{ id: "work", state: "needs_login" }],
        packages: [],
      },
    };
    const page = await mount([good], {
      devices: () => ({ ...alone, devices: [...busy, laptop, guest, study] }),
      traffic: {
        since: "2026-12-01T00:00:00Z",
        hours: 24,
        computers: busy.map((d) => ({
          computer: d.id,
          requests: 20,
          running: [],
          uses: [],
          hourly: [...Array(23).fill(0), 20],
        })),
      },
    });
    const link = (href: string) => all(page.root, "a").find((a) => attr(a, "href") === href)?.textContent;
    expect(link("#/devices/lap")).toContain("Online");
    expect(link("#/devices/lap")).toContain("Provider needs approval");
    expect(link("#/devices/study")).toContain("Account needs sign-in");
    expect(link("#/devices/guest")).toContain("Not connected yet");
    expect(link("#/devices?show=attention")).toContain("2 need attention");
    expect(link("#/devices?show=never")).toContain("1 not connected yet");
    expect(link("#/devices?show=offline")).toBeUndefined();
    expect(link("#/devices?view=list")).toContain("All 10 computers");
    expect(page.text()).toContain("9 of 10 online");
    expect(page.calls).not.toContain("GET /link/computers");
  });

  test("Overview links to routing failures only for computers that reported on this connection", async () => {
    const since = "2026-12-01T01:00:00Z";
    const status = { reported_at: since, accounts: [], packages: [], routing_state: "failed" };
    const devices = [
      { ...desk, id: "lap", since, status: { ...status, current: true } },
      { ...desk, id: "study", since, status: { ...status, current: false } },
    ];
    const page = await mount([good], { devices: () => ({ ...alone, devices }) });
    const link = (href: string) => all(page.root, "a").find((a) => attr(a, "href") === href)?.textContent;
    expect(link("#/devices/lap")).toContain("Routing change failed");
    expect(link("#/devices/study")).not.toContain("Routing change failed");
    expect(link("#/devices?show=attention")).toContain("1 needs attention");
  });

  test("provider installation and old account reports are not calls for help", async () => {
    const installing = { ...desk, providers: [{ id: codex, state: "installing" }] };
    const previous = {
      ...desk,
      id: "lap",
      since: "2026-12-01T01:00:00Z",
      status: {
        reported_at: "2026-12-01T00:00:00Z",
        accounts: [{ id: "work", state: "needs_login" }],
        packages: [],
      },
    };
    const page = await mount([good], { devices: () => ({ ...alone, devices: [installing, previous] }) });
    expect(page.text()).toContain("Adding provider");
    expect(page.text()).not.toContain("Account needs sign-in");
    expect(all(page.root, "a").some((a) => attr(a, "href") === "#/devices?show=attention")).toBe(false);
  });

  test("Overview keeps the suffix for a masked name shared with a computer outside the first six", async () => {
    const devices = [
      { ...desk, id: "1abcde", name: "Marions-Pine", providers: [{ id: codex, state: "needs_ok" }] },
      ...Array.from({ length: 4 }, (_, i) => ({ ...desk, id: `quiet${i}`, name: `Desktop ${i}` })),
      { ...desk, id: "2abcde", name: "Marions-Alpine" },
    ];
    const page = await mount([good], { devices: () => ({ ...alone, devices }) }, () => (
      <PrivacyContext.Provider value={privacyMasks(true)}>
        <HomePage />
      </PrivacyContext.Provider>
    ));
    const link = (id: string) => all(page.root, "a").find((a) => attr(a, "href") === `#/devices/${id}`);
    expect(link("2abcde")).toBeUndefined();
    expect(link("1abcde")?.textContent).toContain("Ma***ne · 1abcde");
  });

  test("a large home keeps running computers in view and leaves offline activity in the past", async () => {
    const devices = [
      desk,
      { ...desk, id: "d2", name: "Kitchen", online: false, last_seen: "2026-12-01T01:00:00Z" },
      ...Array.from({ length: 4 }, (_, i) => ({ ...desk, id: `quiet${i}`, name: `Desktop ${i}` })),
      { ...desk, id: "d3", name: "Laptop" },
    ];
    const running = [{ id: "t1", started_at: new Date().toISOString(), provider: claude }];
    const page = await mount([good], {
      devices: () => ({ linking: { open: false }, devices, requests: [], accounts: [] }),
      traffic: {
        since: "2026-12-01T00:00:00Z",
        hours: 24,
        computers: devices.map((d, i) => ({
          computer: d.id,
          name: d.name,
          running: d.online ? [] : running,
          requests: 10 - i,
          hourly: [...Array(23).fill(0), 10 - i],
          uses: [],
        })),
      },
    });
    const links = () => all(page.root, "a").filter((a) => attr(a, "href")?.startsWith("#/devices/"));
    expect(links()).toHaveLength(6);
    expect(links().some((a) => a.textContent.includes("Laptop"))).toBe(false);
    expect(links().some((a) => a.textContent.includes("Kitchen"))).toBe(true);
    expect(links().find((a) => a.textContent.includes("Studio"))?.textContent).toContain("No usage report");
    expect(
      all(page.root, "a").find((a) => attr(a, "href") === "#/devices?show=offline")?.textContent,
    ).toContain("1 offline");
    expect(page.text()).not.toContain("On Kitchen");
    expect(page.text()).not.toContain("1 request running");
    expect(all(page.root, "a").find((a) => attr(a, "href") === "#/devices?view=list")?.textContent).toContain(
      "All 8 computers",
    );
    await page.emit({ type: "computers.running", data: { computer: "d3", running } });
    expect(links().find((a) => attr(a, "href") === "#/devices/d3")?.textContent).toContain("1 running");
    expect(page.text()).toContain("On Laptop");
  });

  test("empty Overview checks the link and missing providers before suggesting sharing", async () => {
    const linked = { state: "linked", core_id: "lap", name: "Laptop", connection: "online" };
    let reply = ok({ ...linked, providers: [{ id: codex, state: "needs_ok" }] });
    const page = await mount([{ ...good, accounts: list() }], { link: () => reply });
    expect(page.text()).toContain("Check providers in Devices");
    expect(page.text()).not.toContain("No accounts from home");
    reply = ok(linked);
    await page.emit({ type: "link.changed" });
    expect(page.text()).toContain("No accounts from home");
    expect(page.text()).not.toContain("No accounts from home yet");
    reply = hiccup;
    await page.emit({ type: "link.changed" });
    expect(page.text()).not.toContain("No accounts from home");
    expect(page.text()).toContain("Check access in Setup");
    expect(page.text()).toContain("Connection status unavailable");
    expect(page.text()).not.toContain("Check that pluxy is running on your home");
  });

  test("a linked Overview follows loss of home and never presents a cached link as online", async () => {
    const linked = {
      state: "linked",
      core_id: "lap",
      name: "Laptop",
      home: { core_id: "studio", name: "Studio", address: "https://studio.test" },
    };
    let reply = ok({ ...linked, connection: "online", providers: [{ id: codex, state: "needs_ok" }] });
    const page = await mount([good], { link: () => reply });
    const home = () => all(page.root, "a").find((a) => attr(a, "href") === "#/devices/home")?.textContent;
    const here = () => all(page.root, "a").find((a) => attr(a, "href") === "#/devices/here")?.textContent;
    expect(here()).toContain("Laptop");
    expect(here()).toContain("This computer is linked");
    expect(here()).toContain("Provider needs approval");
    expect(page.text()).toContain("2 accounts ready here");
    expect(home()).toContain("Studio");
    expect(home()).toContain("Online");
    reply = hiccup;
    await page.emit({ type: "link.changed", data: {} });
    expect(home()).not.toContain("Online");
    expect(home()).toContain("Unknown");
    expect(here()).not.toContain("Provider needs approval");
    reply = ok({ ...linked, connection: "offline" });
    await page.emit({ type: "link.changed", data: {} });
    const check = all(page.root, "a").find((a) => a.textContent.includes("Check connection"));
    expect(check && attr(check, "href")).toBe("#/devices");
    expect(check?.textContent).toContain("Unreachable");
    expect(check?.textContent).toContain("Retrying");
    expect(page.text()).toContain("Requests go straight to providers.");
    expect(check?.textContent).toContain("Existing sign-ins may work until they expire.");
    reply = ok({ ...linked, connection: "connecting" });
    await page.emit({ type: "link.changed", data: {} });
    expect(home()).toContain("Connecting");
    expect(home()).not.toContain("Unreachable");
    reply = ok({ ...linked, connection: "online" });
    await page.emit({ type: "link.changed", data: {} });
    expect(home()).toContain("Online");
    expect(home()).not.toContain("expire");
    expect(page.calls).not.toContain("GET /link/computers");
  });

  const pending = { ...alone, requests: [{ ...asked, limited_to: null }] };
  const chooseFirst = async (page: Awaited<ReturnType<typeof mount>>, count: number) => {
    const input = all(page.root, "input").find((i) => i.value === "chosen");
    if (!input) throw new Error("missing Only chosen");
    input.checked = true;
    await page.click(input, "change");
    const ticks = all(page.root, "input").filter((i) => attr(i, "type") === "checkbox");
    expect(ticks).toHaveLength(count);
    expect(ticks.some((tick) => tick.checked)).toBe(false);
    const first = ticks[0];
    if (!first) throw new Error("missing first account");
    first.checked = true;
    await page.click(first, "change");
  };

  test("Overview offers local sign-ins for the first computer before a lending report exists", async () => {
    const accounts = list(
      account("work", { extension: claude }),
      account("personal", { extension: codex }),
      account("off", { extension: codex, disabled: true }),
      account("fixed", { extension: codex, source: "config" }),
      account("borrowed", { extension: codex, source: "home" }),
    );
    const page = await mount([{ ...good, accounts }], { devices: () => pending });
    await chooseFirst(page, 2);
    await page.click(button(page.root, "Approve"));
    expect(page.approvals).toEqual([{ limited_to: ["work"] }]);
  });

  test("Overview keeps Only chosen when the last account goes and a different one arrives", async () => {
    jest.useFakeTimers();
    const rounds = [list(account("first")), list(), hiccup, list(), list(account("next"))];
    const page = await mount(
      rounds.map((accounts) => ({ ...good, accounts })),
      {
        devices: () => ({ ...pending, accounts: [{ id: "first", lent: true }] }),
      },
    );
    await chooseFirst(page, 1);
    await page.refresh();
    expect(page.text()).toContain("Gets no accounts");
    await page.refresh();
    expect(page.text()).not.toContain(asked.match);
    await page.refresh();
    expect(page.text()).toContain("Gets no accounts");
    await page.refresh();
    expect(page.text()).toContain("next");
    await page.click(button(page.root, "Approve"));
    expect(page.approvals).toEqual([{ limited_to: [] }]);
  });

  for (const failed of ["devices", "accounts"]) {
    test(`Overview restores one chosen sign-in after a failed ${failed} read`, async () => {
      const devices = { ...pending, accounts: ["work-1", "work-2"].map((id) => ({ id, lent: true })) };
      let offline = false;
      const page = await mount([good, failed === "accounts" ? { ...good, accounts: hiccup } : good, good], {
        devicesRead: () => (offline && failed === "devices" ? hiccup : ok(devices)),
      });
      await chooseFirst(page, 2);
      offline = true;
      await act(async () => void page.hub.refresh());
      await settle();
      expect(parts(page.root, "link-requests")).toHaveLength(0);
      offline = false;
      await act(async () => void page.hub.refresh());
      await settle();
      await page.click(button(page.root, "Approve"));
      expect(page.approvals).toEqual([{ limited_to: ["work-1"] }]);
    });
  }

  test("Home keeps the approval confirmation through failed reads until Done", async () => {
    jest.useFakeTimers();
    let response = ok(pending);
    const page = await mount([good, { ...good, accounts: hiccup }, good], {
      devicesRead: () => response,
    });
    const card = () => parts(page.root, "link-requests")[0]?.textContent ?? "";
    const press = async (name: string) => {
      const [requests] = parts(page.root, "link-requests");
      const button = requests && all(requests, "button").find((b) => b.textContent === name);
      if (!button) throw new Error(`no ${name}`);
      await page.click(button);
    };
    expect(card()).toContain("desk wants to link to this pluxy");
    expect(card()).toContain("prairie-dune-quill");
    const linked = ok({ ...alone, devices: [desk], accounts: [{ id: "work-1", lent: true }] });
    response = linked;
    await press("Approve");
    expect(page.calls).toContain("POST /devices/requests/req1/approve");
    expect(card()).not.toContain("prairie-dune-quill");
    expect(card()).toContain("desk is linked.");
    await page.refresh();
    await page.refresh();
    expect(card()).toContain("desk is linked.");
    response = hiccup;
    await page.emit({ type: "devices.changed", data: {} });
    response = linked;
    await page.emit({ type: "devices.changed", data: {} });
    expect(card()).toContain("This home shares one account");
    expect(card()).toContain("pluxy setup");
    await press("Done");
    expect(card()).toBe("");
  });

  for (const unlinked of [true, false]) {
    test(`Home clears approval when the laptop ${unlinked ? "unlinks" : "asks to replace its link"}`, async () => {
      let changed = false;
      const again = {
        ...asked,
        id: "req2",
        match: "lake-oak-meadow",
        replaces: unlinked ? undefined : desk.name,
      };
      const page = await mount([good], {
        devices: (calls) => {
          if (!calls.includes("POST /devices/requests/req1/approve")) return { ...alone, requests: [asked] };
          const declined = calls.includes("POST /devices/requests/req2/decline");
          return {
            ...alone,
            devices: changed && unlinked ? [] : [desk],
            requests: changed && !declined ? [again] : [],
            accounts: [{ id: "work-1", lent: true }],
          };
        },
      });
      await page.click(button(page.root, "Approve"));
      expect(page.text()).toContain("desk is linked.");
      changed = true;
      await act(async () => void page.hub.refresh());
      await settle();
      expect(page.text()).toContain(again.match);
      expect(page.text()).not.toContain("desk is linked.");
      await page.click(button(page.root, "Decline"));
      expect(page.text()).not.toContain(again.match);
      expect(page.text()).not.toContain("desk is linked.");
    });
  }

  test("with every installed AI service signed in, Overview lists none as not signed in", async () => {
    const page = await mount([good], { packages: [{ id: claude, enabled: true, kinds: ["provider"] }] });
    expect(parts(page.root, "home-provider")).toHaveLength(1);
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

  const summary = (requests: number, failed = 0) =>
    ok(
      usageBody(requests, {
        success_count: requests - failed,
        failure_count: failed,
        series: [
          {
            start: new Date(Math.floor(Date.now() / HOUR) * HOUR).toISOString(),
            requests,
            failure_count: failed,
            total_tokens: requests * 1000,
          },
        ],
      }),
    );
  const figure = (root: FakeNode, measure: string) => {
    const link = parts(root, "home-figure").find((n) => attr(n, "data-measure") === measure);
    return link && [parts(link, "ht-value", "class")[0]?.textContent, attr(link, "href")];
  };

  test("Overview compares plan costs even when yesterday's API price was missing", async () => {
    const day = (daysAgo: number) => {
      const at = new Date();
      at.setDate(at.getDate() - daysAgo);
      at.setHours(0, 0, 0, 0);
      return ok(
        usageBody(2, {
          unpriced_requests: daysAgo,
          series: [
            {
              start: at.toISOString(),
              requests: 2,
              cost_usd: daysAgo ? 0 : 4,
              subscription_cost_usd: 1,
              total_tokens: 5,
              failure_count: 0,
            },
          ],
        }),
      );
    };
    const page = await mount([{ ...good, usage: day(0) }], { yesterday: day(1) });
    const cost = (id: string) => parts(page.root, "home-figure").find((n) => attr(n, "data-measure") === id);
    expect(cost("perUse")?.textContent).toContain("Yesterday’s prices are incomplete");
    expect(cost("inPlan")?.textContent).toContain("yesterday");
  });

  for (const [kind, measure, plan] of [
    ["oauth", "perUse", 0],
    ["api_key", "inPlan", 1],
  ] as const) {
    test(`Overview keeps an unpriced ${measure} total after that account is gone`, async () => {
      const usage = ok(usageBody(1, { unpriced_requests: 1, unpriced_subscription_requests: plan }));
      const accounts = list(account("remaining", { extension: claude, kind }));
      const { root } = await mount([{ ...good, accounts, usage }]);
      const cost = parts(root, "home-figure").find((n) => attr(n, "data-measure") === measure);
      expect(cost?.textContent).toContain("Not known");
      expect(cost?.textContent).toContain("1 request has no known price.");
    });
  }

  test("an unavailable status and one lapsed sign-in do not prove the provider is down", async () => {
    const page = await mount([
      {
        ...good,
        accounts: list(
          account("active", { extension: claude }),
          account("lapsed", { extension: claude, state: "reauth_required" }),
        ),
        status: hiccup,
      },
    ]);
    expect(parts(page.root, "home-provider")[0]?.textContent).toContain("Not checked");
    expect(page.text()).not.toContain("None ready");
    expect(parts(page.root, "home-need")[0]?.textContent).toContain("lapsed");
  });

  for (const [zone, first] of [
    ["Asia/Kolkata", 30],
    ["Asia/Kathmandu", 45],
  ] as const) {
    test(`the first hourly total and its request links agree in ${zone}`, async () => {
      const previous = process.env.TZ;
      try {
        process.env.TZ = zone;
        const start = new Date(2026, 11, 27, 0, first);
        setSystemTime(new Date(2026, 11, 27, 0, 10));
        const early = await mount([{ ...good, usage: summary(1) }]);
        expect(figure(early.root, "requests")).toEqual(["1", "#/requests?when=today"]);
        expect(
          parts(early.root, "ch-column", "class").some((col) =>
            attr(col, "aria-label")?.includes(formatTime(start, "clock")),
          ),
        ).toBe(true);
        await early.unmount();
        setSystemTime(new Date(2026, 11, 27, 0, 50));
        const later = await mount([{ ...good, usage: summary(3, 1) }]);
        expect(figure(later.root, "requests")).toEqual(["3", "#/requests?when=today"]);
        expect(figure(later.root, "failed")).toEqual(["1", "#/requests?failed=1&when=today"]);
        expect(later.calls.filter((c) => c.startsWith("GET /usage?"))).toHaveLength(2);
      } finally {
        setSystemTime();
        if (previous === undefined) Reflect.deleteProperty(process.env, "TZ");
        else process.env.TZ = previous;
      }
    });
  }

  test("midnight hides stale totals, even if yesterday's reads finish late", async () => {
    jest.useFakeTimers();
    const zone = process.env.TZ;
    try {
      process.env.TZ = "Asia/Kolkata";
      setSystemTime(new Date(2026, 11, 27, 23, 59, 58));
      const old = Promise.withResolvers<Reply<unknown>>();
      const fresh = Promise.withResolvers<Reply<unknown>>();
      const stale = summary(7);
      const next = { ...good, usage: old.promise };
      const page = await mount([{ ...good, usage: summary(6) }, next]);
      const count = () => figure(page.root, "requests")?.[0];
      expect(count()).toBe("6");
      await page.refresh();
      next.usage = fresh.promise;
      await advance(2000);
      expect(count()).toBeUndefined();
      await act(async () => old.resolve(stale));
      await settle();
      expect(count()).toBeUndefined();
      const newReads = page.calls.filter(
        (q) => q.startsWith("GET /usage?") && q.includes("2026-12-27T18:30:00Z"),
      );
      expect(newReads).toHaveLength(2);
      await act(async () => fresh.resolve(summary(1)));
      await settle();
      expect(count()).toBe("1");
      const firstHour = new Date(2026, 11, 28, 0, 30);
      expect(
        parts(page.root, "ch-column", "class").some((col) =>
          attr(col, "aria-label")?.includes(formatTime(firstHour, "clock")),
        ),
      ).toBe(true);
    } finally {
      setSystemTime();
      jest.useRealTimers();
      if (zone === undefined) delete process.env.TZ;
      else process.env.TZ = zone;
    }
  });

  test("a slow usage summary holds back neither the accounts nor the requests", async () => {
    const usage = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([{ ...good, usage: usage.promise, events: eventsOf(request(9)) }]);
    expect(parts(page.root, "home-provider")[0]?.textContent).toContain("Claude2 ready");
    expect(requestsOf(page.root)).toContain("opus");
    expect(figure(page.root, "requests")).toBeUndefined();
    await act(async () => {
      usage.resolve(summary(5, 4));
    });
    await settle();
    expect(figure(page.root, "requests")).toEqual(["5", "#/requests?when=today"]);
    expect(figure(page.root, "failed")).toEqual(["4", "#/requests?failed=1&when=today"]);
  });

  test("a hung summary times out, the next read recovers and a late reply cannot replace it", async () => {
    jest.useFakeTimers();
    try {
      const usage = Promise.withResolvers<Reply<unknown>>();
      const page = await mount([
        { ...good, usage: usage.promise },
        { ...good, usage: summary(5) },
        { ...good, usage: summary(9) },
      ]);
      const requests = () => figure(page.root, "requests")?.[0];
      await advance(READ_MS);
      expect(requests()).toBeUndefined();
      await advance(HOME_POLL_MS - READ_MS);
      expect(requests()).toBe("5");
      await act(async () => {
        usage.resolve(summary(1));
      });
      await settle();
      expect(requests()).toBe("5");
      await advance(HOME_POLL_MS);
      expect(requests()).toBe("9");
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
    expect(claudeRow()).toContain("Claude2 ready");
    await page.refresh();
    expect(count(page.text(), "Could not refresh.")).toBe(1);
    expect(claudeRow()).toContain("Claude2 ready");
  });

  const reported = (used: number) => ({
    fetched_at: new Date(Date.now() - 10_000).toISOString(),
    quota: { limits: [{ id: "five_hour", window_seconds: 18_000, used_percent: used }] },
  });

  for (const previous of ["known", "unsupported", "pending"]) {
    test(`Overview reads a re-added account after its previous quota was ${previous}`, async () => {
      jest.useFakeTimers();
      const pending = Promise.withResolvers<Reply<unknown>>();
      const work = account("work", { extension: claude, kind: "oauth" });
      const old = {
        ...work,
        quota: previous === "known" ? reported(10) : undefined,
        no_quota: previous === "unsupported" ? "No limits" : undefined,
      };
      const other = account("other", { extension: claude, kind: "oauth" });
      let replaced = false;
      const page = await mount(
        [
          { ...good, accounts: list(old, { ...other, quota: reported(40) }) },
          { ...good, accounts: list(other) },
          { ...good, accounts: list(work, other) },
        ],
        {
          get quota() {
            return replaced ? ok(reported(70)) : pending.promise;
          },
        },
      );
      const calls = () => page.calls.filter((c) => c.includes("/quota?"));
      expect(calls()).toHaveLength(previous === "pending" ? 1 : 0);
      await page.refresh();
      expect(page.text()).not.toContain("90% left");
      expect(page.text()).toContain("60% left");
      page.calls.length = 0;
      replaced = true;
      await page.refresh();
      await settle();
      expect(page.text()).toContain("30% left");
      pending.resolve(ok(reported(10)));
      await settle();
      await page.refresh();
      expect(page.text()).toContain("30% left");
      expect(page.text()).toContain("60% left");
      expect(calls()).toEqual(["GET /accounts/work/quota?max_age=120s"]);
    });
  }

  test("a refresh skips a queued quota read when the account disappears", async () => {
    jest.useFakeTimers();
    const pending = Promise.withResolvers<Reply<unknown>>();
    const make = (id: string) => account(id, { extension: claude, kind: "oauth", quota: reported(10) });
    const others = ["a", "b", "c"].map(make);
    const all = list(...others, make("work"));
    const page = await mount(
      [
        { ...good, accounts: all },
        { ...good, accounts: all },
        { ...good, accounts: list(...others) },
      ],
      { quota: pending.promise, settings: () => ok({}), packages: [], keys: [], traffic: { computers: [] } },
    );
    const reads = () => page.calls.filter((c) => c.includes("/quota?"));
    await act(async () => void page.hub.refresh());
    await settle();
    expect(reads()).toHaveLength(3);
    expect(reads().some((c) => c.includes("/work/"))).toBe(false);
    await page.refresh();
    expect(page.text()).not.toContain("work");
    pending.resolve(ok(reported(70)));
    await settle();
    expect(reads()).toHaveLength(3);
    expect(page.hub.state()).toMatchObject({ phase: "done" });
  });

  test("a hidden account, an unavailable list and a page change keep a current reading", async () => {
    jest.useFakeTimers();
    const work = account("work", { extension: claude, kind: "oauth" });
    const page = await mount([
      { ...good, accounts: list({ ...work, quota: reported(10) }) },
      { ...good, accounts: list({ ...work, disabled: true }) },
      { ...good, accounts: hiccup },
      { ...good, accounts: ok({}) },
      { ...good, accounts: list(work) },
    ]);
    await page.refresh();
    expect(page.text()).not.toContain("90% left");
    await page.refresh();
    await page.refresh();
    await page.refresh();
    expect(page.text()).toContain("90% left");
    expect(page.calls.some((c) => c.includes("/quota?"))).toBe(false);
    await page.unmount();
    const again = await mount([{ ...good, accounts: list(work) }]);
    expect(again.text()).toContain("90% left");
    expect(again.calls.some((c) => c.includes("/quota?"))).toBe(false);
  });

  for (const previous of ["known", "unsupported", "pending"]) {
    test(`Overview reads the new provider's quota once when the old reading was ${previous}`, async () => {
      jest.useFakeTimers();
      const delayed = Promise.withResolvers<Reply<unknown>>();
      const original = account("work", {
        extension: claude,
        kind: "oauth",
        no_quota: previous === "unsupported" ? "No limits" : undefined,
        quota: previous === "known" ? reported(10) : undefined,
      });
      const replacement = account("work", { extension: codex, kind: "oauth" });
      let serving = false;
      const page = await mount(
        [
          { ...good, accounts: list(original) },
          { ...good, accounts: list(replacement) },
        ],
        {
          get quota() {
            return serving ? ok(reported(70)) : delayed.promise;
          },
        },
      );
      const reads = () => page.calls.filter((c) => c.includes("/quota?"));
      expect(reads()).toHaveLength(previous === "pending" ? 1 : 0);
      if (previous === "known") expect(page.text()).toContain("90% left");
      serving = true;
      page.calls.length = 0;
      await page.refresh();
      await settle();
      expect(page.text()).toContain("ChatGPT (Codex)");
      expect(page.text()).not.toContain("90% left");
      expect(page.text()).toContain("30% left");
      delayed.resolve(ok(reported(10)));
      await settle();
      await page.refresh();
      expect(page.text()).toContain("30% left");
      expect(reads()).toEqual(["GET /accounts/work/quota?max_age=120s"]);
      await act(async () => void page.hub.refresh());
      await settle();
      expect(reads()).toHaveLength(2);
    });
  }

  test("Refresh waits for a replacement provider's first quota even when the old provider had none", async () => {
    jest.useFakeTimers();
    const pending = Promise.withResolvers<Reply<unknown>>();
    const old = account("work", { extension: claude, kind: "oauth", no_quota: "No limits" });
    const next = account("work", { extension: codex, kind: "oauth" });
    const page = await mount(
      [
        { ...good, accounts: list(old) },
        { ...good, accounts: list(next) },
      ],
      { quota: pending.promise, settings: () => ok({}), packages: [], keys: [], traffic: { computers: [] } },
    );
    await act(async () => void page.hub.refresh());
    await settle();
    expect(page.hub.state()).toMatchObject({ phase: "running" });
    pending.resolve(ok(reported(70)));
    await settle();
    expect(page.text()).toContain("30% left");
    expect(page.hub.state()).toMatchObject({ phase: "done" });
    expect(page.calls.filter((c) => c.includes("/quota?"))).toEqual([
      "GET /accounts/work/quota?max_age=120s",
    ]);
  });

  test("Refresh waits for the new provider even when the old quota read was pending", async () => {
    const old = Promise.withResolvers<Reply<unknown>>();
    const next = Promise.withResolvers<Reply<unknown>>();
    let changed = false;
    const page = await mount(
      [
        {
          ...good,
          status: ok({ ...statusBody, extensions: [{ id: claude }] }),
          accounts: list(account("work", { extension: claude, kind: "oauth" })),
        },
        {
          ...good,
          status: ok({ ...statusBody, extensions: [{ id: codex }] }),
          accounts: list(account("work", { extension: codex, kind: "oauth" })),
        },
      ],
      {
        get quota() {
          return changed ? next.promise : old.promise;
        },
        settings: () => ok({}),
        packages: [],
        keys: [],
        traffic: { computers: [] },
      },
    );
    const reads = () => page.calls.filter((c) => c.includes("/quota?"));
    expect(reads()).toHaveLength(1);
    changed = true;
    await act(async () => void page.hub.refresh());
    await settle();
    old.resolve(down);
    await settle();
    expect(page.hub.state()).toMatchObject({ phase: "running" });
    next.resolve(hiccup);
    await settle();
    expect(reads()).toHaveLength(2);
    expect(page.hub.state()).toMatchObject({
      phase: "failed",
      unread: [{ what: "quota", account: { id: "work" } }],
    });
  });

  for (const disabled of [true, false]) {
    test(`Refresh skips quota after the account is ${disabled ? "replaced by a disabled account" : "removed"}`, async () => {
      const old = account("work", { extension: claude, kind: "oauth", quota: reported(10) });
      const replacement = disabled
        ? list(account("work", { extension: codex, kind: "oauth", disabled: true }))
        : list();
      const page = await mount(
        [
          { ...good, accounts: list(old) },
          { ...good, accounts: replacement },
        ],
        { quota: hiccup, settings: () => ok({}), packages: [], keys: [], traffic: { computers: [] } },
      );
      await act(async () => void page.hub.refresh());
      await settle();
      expect(page.calls.some((c) => c.includes("/quota?"))).toBe(false);
      expect(page.hub.state()).toMatchObject({ phase: "done" });
    });
  }

  test("a delayed Check now cannot overwrite another provider's limits", async () => {
    jest.useFakeTimers();
    const check = Promise.withResolvers<Reply<unknown>>();
    const old = account("work", {
      extension: claude,
      kind: "oauth",
      health: { state: "exhausted", until: new Date(Date.now() + HOUR).toISOString() },
      quota: reported(100),
    });
    place.hash = "#/accounts?pick=work";
    const first = await mount([{ ...good, accounts: list(old) }], { quota: check.promise }, AccountsPage);
    await first.click(button(first.root, "Check now"));
    expect(first.calls).toContain("GET /accounts/work/quota");
    await first.unmount();

    place.hash = "#/home";
    const replacement = account("work", { extension: codex, kind: "oauth", quota: reported(70) });
    const page = await mount([{ ...good, accounts: list(replacement) }]);
    expect(page.text()).toContain("30% left");
    check.resolve(ok(reported(10)));
    await settle();
    await page.refresh();
    expect(page.text()).toContain("30% left");
    expect(page.text()).not.toContain("90% left");
  });

  test("Refresh keeps a Check now failure that arrives before the account list, then retries it", async () => {
    jest.useFakeTimers();
    const check = Promise.withResolvers<Reply<unknown>>();
    const pending = Promise.withResolvers<Reply<unknown>>();
    const quota = {
      fetched_at: new Date(Date.now() - 25_000).toISOString(),
      fresh_for_ms: 95_000,
      quota: { limits: [{ id: "five_hour", window_seconds: 18_000, used_percent: 100 }] },
    };
    const accounts = list(
      account("work", {
        extension: claude,
        kind: "oauth",
        health: { state: "exhausted", until: new Date(Date.now() + HOUR).toISOString() },
        quota,
      }),
    );
    place.hash = "#/accounts?pick=work";
    const first = await mount([{ ...good, accounts }], { quota: check.promise }, AccountsPage);
    await first.click(button(first.root, "Check now"));
    expect(first.calls).toContain("GET /accounts/work/quota");
    await first.unmount();

    place.hash = "#/home";
    const page = await mount(
      [
        { ...good, accounts },
        { ...good, accounts: pending.promise },
        { ...good, accounts },
      ],
      {
        quota: ok(reported(100)),
        settings: () => ok({}),
        packages: [],
        keys: [],
        traffic: { computers: [] },
      },
    );
    await act(async () => void page.hub.refresh());
    await advance(50);
    check.resolve(hiccup);
    await settle();
    await advance(50);
    pending.resolve(accounts);
    await settle();
    expect(page.text()).toContain("Not refreshed");
    expect(page.hub.state()).toMatchObject({
      phase: "failed",
      unread: [{ what: "quota", account: { id: "work" } }],
    });
    expect(page.calls.some((c) => c.includes("/quota?"))).toBe(false);

    await act(async () => void page.hub.refresh());
    await settle();
    expect(page.calls).toContain("GET /accounts/work/quota?max_age=120s");
    expect(page.hub.state()).toMatchObject({ phase: "done" });
    expect(page.text()).not.toContain("Not refreshed");
  });

  test("With core ahead, Refresh reuses only fresh readings from the same provider", async () => {
    const work = (id: string, used: number, fresh?: number) =>
      account(id, {
        extension: claude,
        kind: "oauth",
        quota: {
          fetched_at: new Date(Date.now() + 35_000).toISOString(),
          fresh_for_ms: fresh,
          quota: { limits: [{ id: "five_hour", window_seconds: 18_000, used_percent: used }] },
        },
      });
    const page = await mount(
      [
        {
          ...good,
          accounts: list(work("one", 20, 90_000), work("two", 20, 90_000), work("three", 20, 90_000)),
        },
        {
          ...good,
          accounts: list(work("one", 70, 90_000), work("two", 20), {
            ...work("three", 20, 90_000),
            extension: codex,
          }),
        },
        { ...good, accounts: hiccup },
      ],
      { quota: hiccup, settings: () => ok({}), packages: [], keys: [], traffic: { computers: [] } },
    );
    const reads = () => page.calls.filter((c) => c.includes("/quota?"));
    expect(reads()).toHaveLength(0);
    await act(async () => void page.hub.refresh());
    await settle();
    expect(reads().sort()).toEqual([
      "GET /accounts/three/quota?max_age=120s",
      "GET /accounts/two/quota?max_age=120s",
    ]);
    expect(page.text()).toContain("30% left");
    expect(page.hub.state()).toMatchObject({
      phase: "failed",
      unread: expect.arrayContaining([
        { what: "quota", account: { id: "two", name: "two" } },
        { what: "quota", account: { id: "three", name: "three" } },
      ]),
    });
    page.calls.length = 0;
    await act(async () => void page.hub.refresh());
    await settle();
    expect(reads().sort()).toEqual([
      "GET /accounts/one/quota?max_age=120s",
      "GET /accounts/three/quota?max_age=120s",
      "GET /accounts/two/quota?max_age=120s",
    ]);
  });

  test("a quota reading that expires while the list travels gets a separate check", async () => {
    jest.useFakeTimers();
    const quota = {
      fetched_at: new Date(Date.now() - 119_800).toISOString(),
      fresh_for_ms: 200,
      quota: { limits: [{ id: "five_hour", window_seconds: 18_000, used_percent: 20 }] },
    };
    const accounts = list(account("slow", { extension: claude, kind: "oauth", quota }));
    const pending = Promise.withResolvers<Reply<unknown>>();
    const page = await mount(
      [
        { ...good, accounts },
        { ...good, accounts: pending.promise },
      ],
      { quota: hiccup, settings: () => ok({}), packages: [], keys: [], traffic: { computers: [] } },
    );
    await act(async () => void page.hub.refresh());
    await advance(200);
    expect(page.calls.some((c) => c.includes("/quota?"))).toBe(false);
    pending.resolve(accounts);
    await settle();
    expect(page.calls.filter((c) => c.includes("/quota?"))).toEqual([
      "GET /accounts/slow/quota?max_age=120s",
    ]);
    expect(page.hub.state()).toMatchObject({
      phase: "failed",
      unread: [{ what: "quota", account: { id: "slow" } }],
    });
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

  test("a failed refresh marks last known setup steps until a successful retry", async () => {
    let setup = ok({ found: { clients: [], imports: [] }, picks: [] });
    const page = await mount([good], {
      prefs: new Map([["setup-later", "http://127.0.0.1:8318"]]),
      setup: () => setup,
    });
    const card = () => parts(page.root, "setup-later")[0];
    expect(card()?.textContent).toContain("1 step left.");
    setup = hiccup;
    await act(async () => void page.hub.refresh());
    await settle();
    expect(card()?.textContent).toContain("last known");
    expect(card()?.textContent).toContain("1 step left.");
    setup = ok({
      found: {
        clients: [
          { id: "claude-code", name: "Claude Code", installed: true, state: "configured", config: "" },
        ],
        imports: [],
      },
      picks: [],
    });
    await page.click(button(page.root, "Try again"));
    expect(card()?.textContent).toBeUndefined();
    const state = page.hub.state();
    expect(state.offered && state.unread.map((u) => u.what)).not.toContain("setup");
  });

  for (const linked of [false, true]) {
    test(`the setup reminder follows the last ${linked ? "shared" : "local"} account on Overview`, async () => {
      jest.useFakeTimers();
      try {
        const one = list(account("work", { extension: claude, kind: "oauth" }));
        const round = { ...good, accounts: linked ? one : list() };
        const shared = ok({
          state: "linked",
          core_id: "lap",
          name: "Laptop",
          connection: "online",
          home: { core_id: "studio", name: "Studio", address: "https://studio.test" },
        });
        const page = await mount([round], {
          prefs: new Map([["setup-later", "http://127.0.0.1:8318"]]),
          link: linked ? () => shared : undefined,
        });
        const progress = () => parts(page.root, "setup-later")[0]?.textContent;
        const reads = (path: string) => page.calls.filter((c) => c === `GET /${path}`).length;
        const before = ["accounts", "status", "setup", "models"].map(reads);
        expect(progress()).toContain(linked ? "1 step left." : "2 steps left.");
        for (const active of [!linked, linked]) {
          round.accounts = active ? one : list();
          for (let i = 0; i < 5; i++) await page.emit({ type: "account.changed" });
          await page.refresh();
          expect(page.text().includes("Which AI account should pluxy use?")).toBe(!active && !linked);
          expect(page.text().includes("No accounts from home")).toBe(!active && linked);
          if (linked && !active) {
            const links = all(page.root, "a").map((a) => attr(a, "href"));
            expect(links).toContain("#/setup?link");
            expect(links).toContain("#/add-account");
            expect(page.text()).toContain("On your home, open Devices");
          }
          expect(progress()).toContain(active ? "1 step left." : "2 steps left.");
          expect(progress()).toContain(active ? "Accounts (done)" : "Accounts (to do)");
          expect(progress()).toContain("Coding tools (to do)");
        }
        const extra = ["accounts", "status", "setup", "models"].map((p, i) => reads(p) - (before[i] ?? 0));
        expect(extra).toEqual([2, 2, 0, 0]);
      } finally {
        jest.useRealTimers();
      }
    });
  }

  test("with no accounts it offers sign-in, guided setup and accounts from another computer", async () => {
    const page = await mount([{ ...good, accounts: list() }], {
      clients: [
        { id: "claude-code", name: "Claude Code", installed: true, config: "", state: "not-configured" },
      ],
    });
    const text = page.text();
    expect(text).toContain("Which AI account should pluxy use?");
    expect(text).toContain("Guided setup");
    expect(all(page.root, "a").filter((a) => attr(a, "href") === "#/devices?link")).toHaveLength(1);
    expect(text).toContain("Claude CodeFound here");
    const kinds = parts(page.root, "home-start");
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

  test("the invitation disappears when this computer becomes a home or starts linking", async () => {
    let open = false;
    const local = { name: "Studio", core_id: "studio", state: "none" };
    let link = ok(local);
    const page = await mount([{ ...good, accounts: list() }], {
      devices: () => ({ ...alone, linking: { open } }),
      link: () => link,
    });
    const offered = () => all(page.root, "a").some((a) => attr(a, "href") === "#/devices?link");
    expect(offered()).toBe(true);
    open = true;
    await page.emit({ type: "devices.changed", data: {} });
    expect(offered()).toBe(false);
    open = false;
    await page.emit({ type: "devices.changed", data: {} });
    expect(offered()).toBe(true);
    const home = { core_id: "desk", name: "Desk", address: "https://desk.test" };
    for (const reply of [
      hiccup,
      ok({ ...local, attempt: { started_at: "2026-12-01T03:00:00Z" } }),
      ok({ ...local, state: "waiting", home }),
      ok({ ...local, state: "linked", home, connection: "online" }),
    ]) {
      link = reply;
      await page.emit({ type: "link.changed", data: {} });
      expect(offered()).toBe(false);
    }
  });

  test("with accounts it says how things stand, then today, what is left, the requests and extension cards", async () => {
    const page = await mount([good]);
    const text = page.text();
    expect(parts(page.root, "home-status")).toHaveLength(0);
    expect(text).toContain("Every account is ready.");
    const order = ["home-now", "home-today", "home-quota", "home-requests", "slot"].map((p) =>
      text.indexOf(parts(page.root, p)[0]?.textContent ?? "missing"),
    );
    expect(order).not.toContain(-1);
    expect(order).toEqual([...order].sort((a, b) => a - b));
    expect(parts(page.root, "segmented")).toHaveLength(0);
    expect(all(page.root, "input")).toHaveLength(0);
    expect(text).not.toContain("Point a tool at pluxy");
    expect(parts(page.root, "connection-card")).toHaveLength(0);
  });

  test("a serious state is one notice above the quota: safe mode, nothing serving", async () => {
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
    const badWeek = await mount([
      { ...good, usage: ok(usageBody(10, { success_count: 2, failure_count: 8 })) },
    ]);
    expect(status(badWeek)).toBeUndefined();
    await badWeek.unmount();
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

  test("an account that needs the person is listed once with its one fix; Turn back on turns it on", async () => {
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
      ["Turn back on", undefined, "Turn back on: Closed"],
    ]);
    await page.click(button(band, "Turn back on"));
    expect(page.calls).toContain("PATCH /accounts/closed");
    await page.unmount();
    const refused = await mount([{ ...good, accounts }], {
      patch: { status: 409 },
    });
    const refusedBand = parts(refused.root, "needs-band")[0] as FakeNode;
    await refused.click(button(refusedBand, "Turn back on"));
    expect(refusedBand.textContent).toContain("pluxy returned HTTP 409");
  });

  test("Home says what an account needs in the words Accounts uses", async () => {
    const failures = { count: 3, since: "", last: "", code: "auth", status: 401 };
    const refusedKey = account("key", {
      extension: claude,
      kind: "api_key",
      health: { state: "needs_login", failures },
    });
    const said = async (a: Account, packages: Package[] = [], more: Partial<Round> = {}) => {
      const page = await mount([{ ...good, accounts: list(a), ...more }], { packages });
      const band = parts(page.root, "needs-band")[0];
      if (!band) throw new Error("no needs list");
      const fix = [...all(band, "a"), ...all(band, "button")].find((n) => attr(n, "data-part") === "button");
      const text = parts(band, "home-need-why", "class")[0]?.textContent;
      await page.unmount();
      return [text, fix?.textContent, fix && attr(fix, "href")];
    };
    expect(await said(refusedKey)).toEqual([
      "Claude no longer accepts its key. It was refused 3 times in a row. pluxy tries it again when a request needs it.",
      "Enter a new key",
      "#/accounts/key/sign-in",
    ]);

    const off: Package = { id: claude, enabled: false } as Package;
    const stopped = { status: ok({ ...statusBody, extensions: [{ id: codex }] }) };
    const cases: [Account, Package[]?, Partial<Round>?][] = [
      [account("file", { extension: claude, source: "config", health: { state: "needs_login" } })],
      [account("lent", { extension: claude, source: "home", health: { state: "needs_login" } })],
      [account("gone", { extension: claude, kind: "oauth", state: "reauth_required" })],
      [account("held", { extension: claude, kind: "oauth", state: "on_hold" })],
      [account("shut", { extension: claude, kind: "oauth", health: { state: "banned" } })],
      [account("torn", { extension: claude, kind: "oauth", health: { state: "broken" } })],
      [account("down", { extension: claude, kind: "oauth" }), [], stopped],
      [account("down", { extension: claude, kind: "oauth" }), [off], stopped],
    ];
    for (const [a, packages, more] of cases) {
      const s = accountStatus(a, { now: Date.now(), running: more ? new Set([codex]) : running, packages });
      expect(await said(a, packages, more)).toEqual([
        s.sentence,
        s.fix?.label,
        s.fix?.kind === "link" ? s.fix.href : undefined,
      ]);
    }
  });

  test("Home turns on an AI service that was turned off, then reads whether it runs", async () => {
    const page = await mount(
      [
        {
          ...good,
          accounts: list(account("down", { extension: claude, kind: "oauth" })),
          status: ok({ ...statusBody, extensions: [{ id: codex }] }),
        },
        good,
      ],
      { packages: [{ id: claude, enabled: false }] },
    );
    const packageReads = () => page.calls.filter((c) => c === "GET /packages").length;
    const before = packageReads();
    await page.click(button(parts(page.root, "needs-band")[0] as FakeNode, "Turn on Claude"));
    expect(page.calls).toContain(`POST /packages/${claude}/enable`);
    expect(packageReads()).toBe(before + 1);
    expect(parts(page.root, "needs-band")).toHaveLength(0);
  });

  test("accounts with one cause are one line with a count and one way to all of them", async () => {
    const gone = ["n1", "n2", "n3", "n4", "n5"].map((id) =>
      account(id, { extension: claude, kind: "oauth", state: "reauth_required" }),
    );
    const page = await mount([
      { ...good, accounts: list(account("ok", { extension: claude, kind: "oauth" }), ...gone) },
    ]);
    const band = parts(page.root, "needs-band")[0];
    if (!band) throw new Error("no needs list");
    expect(all(band, "li")).toHaveLength(1);
    expect(band.textContent).toContain(
      "5 Claude accountsClaude ended these sign-ins. Sign in to each one again.n1, n2, n3, n4 and 1 more",
    );
    const see = all(band, "a").find((n) => n.textContent === "See the accounts");
    expect(see && attr(see, "href")).toBe("#/accounts?show=needs");
  });

  test("an AI service that does not run is one line, whatever number of accounts and tools it stops", async () => {
    const page = await mount(
      [
        {
          ...good,
          accounts: list(
            account("a", { extension: claude, kind: "oauth" }),
            account("b", { extension: claude, kind: "oauth" }),
            account("c", { extension: codex, kind: "oauth" }),
          ),
          status: ok({ ...statusBody, extensions: [{ id: codex }] }),
          events: eventsOf(
            ...[9, 8].map((seq) =>
              request(seq, { timestamp: new Date().toISOString(), failed: true, error_code: "unavailable" }),
            ),
          ),
        },
      ],
      { packages: [{ id: claude, enabled: false }] },
    );
    const shown = parts(page.root, "shared-problem");
    expect(shown).toHaveLength(1);
    expect(parts(page.root, "needs-band")).toHaveLength(0);
    const [problem] = shown;
    if (!problem) throw new Error("no shared problem");
    expect(problem.textContent).toContain("Claude turned off2 accounts can't be used while it is off.");
    await page.click(button(problem, "Turn on Claude"));
    expect(page.calls).toContain(`POST /packages/${claude}/enable`);
  });

  const request = (seq: number, more: Partial<UsageEvent> = {}): UsageEvent => ({
    seq,
    id: `r${seq}`,
    timestamp: new Date(Date.now() - (100 - seq) * 1000).toISOString(),
    model: "opus",
    key_id: "k1",
    account: "work-1",
    provider: claude,
    failed: false,
    latency_ms: 1,
    tokens: {},
    ...more,
  });
  const eventsOf = (...events: UsageEvent[]) =>
    ok({ enabled: true, events, next: 0, more: false, lost: false });
  const requestRows = (root: FakeNode) =>
    parts(root, "home-request").map((r) => [r.textContent, attr(r, "href")]);

  test("the first request message retires after another request", async () => {
    const page = await mount([{ ...good, usage: summary(0) }]);
    await page.emit({ type: "request.finished", data: request(1) });
    expect(page.text()).toContain("Your first request went through. work-1 answered it.");
    await page.emit({ type: "request.finished", data: request(2, { failed: true, status: 500 }) });
    expect(page.text()).not.toContain("Your first request");
    await page.emit({ type: "request.finished", data: request(3, { account: "work-2" }) });
    expect(page.text()).not.toContain("Your first request");
  });

  test("a failure followed by success does not claim the first request succeeded", async () => {
    const page = await mount([{ ...good, usage: summary(0) }]);
    await page.emit({ type: "request.finished", data: request(1, { failed: true, status: 500 }) });
    await page.emit({ type: "request.finished", data: request(2) });
    expect(page.text()).not.toContain("Your first request");
  });

  test("a batch after a quiet start does not credit the newest as the first request", async () => {
    const page = await mount([
      { ...good, usage: summary(0) },
      { ...good, usage: summary(2), events: eventsOf(request(2), request(1)) },
    ]);
    await page.refresh();
    expect(page.text()).not.toContain("Your first request");
  });

  test("requests that repeat are one row with their count, and a failed one says why", async () => {
    const page = await mount(
      [
        {
          ...good,
          events: eventsOf(
            request(9),
            request(8),
            request(7, { model: "haiku", account: "work-2" }),
            request(6),
            request(5, { failed: true, error_code: "rate_limit", status: 429 }),
          ),
        },
      ],
      { keys: [{ id: "k1", masked: "sk-…a1", label: "Claude Code" }] },
    );
    const at = (seq: number) => clockText(Date.parse(request(seq).timestamp), Date.now());
    expect(requestRows(page.root)).toEqual([
      [`Claude Codeopus ×3work-1${at(9)}`, "#/requests?trace=r9"],
      [`Claude Codehaikuwork-2${at(7)}`, "#/requests?trace=r7"],
      [`Claude CodeopusRate limited${at(5)}`, "#/requests?trace=r5"],
    ]);
  });

  test("Overview distinguishes local and remote requests when computers are linked", async () => {
    const page = await mount(
      [{ ...good, events: eventsOf(request(10), request(9, { device: desk.id, device_name: desk.name })) }],
      {
        devices: () => ({ linking: { open: false }, devices: [desk], requests: [], accounts: [] }),
      },
    );
    expect(requestsOf(page.root)).toContain("On Studio");
    expect(requestsOf(page.root)).toContain("On desk");
  });

  test("a request without a tool label still names the computer that handled it", async () => {
    const page = await mount([
      { ...good, events: eventsOf(request(9, { device: desk.id, device_name: desk.name })) },
    ]);
    expect(requestsOf(page.root)).toContain("desk");
  });

  test("a finished request joins the list at once", async () => {
    const page = await mount([{ ...good, events: eventsOf(request(8)) }]);
    expect(requestRows(page.root)).toHaveLength(1);
    await page.emit({ type: "request.finished", data: request(9, { model: "haiku" }) });
    expect(requestRows(page.root).map(([text]) => text?.startsWith("haiku"))).toEqual([true, false]);
  });

  test("a device reporting usage refreshes Today, Latest requests and Computers together", async () => {
    jest.useFakeTimers();
    try {
      const round = { ...good, usage: summary(4, 1), events: eventsOf(request(4)) };
      const page = await mount([round]);
      const calls = (path: string) => page.calls.filter((c) => c.startsWith(`GET /${path}`)).length;
      await page.emit({ type: "ready" });
      expect(calls("status")).toBe(2);
      page.calls.length = 0;
      await page.emit({ type: "devices.changed", data: {} });
      await advance(COUNTS_AFTER_MS);
      expect(calls("usage?")).toBe(0);
      expect(calls("usage/events")).toBe(0);
      expect(page.calls.filter((c) => c === "GET /devices")).toHaveLength(1);
      round.usage = summary(7, 2);
      round.events = eventsOf(request(7, { device: desk.id, device_name: desk.name }));
      for (let i = 0; i < 5; i++) await page.emit({ type: "devices.changed", data: { usage: true } });
      await advance(2_000);
      expect(figure(page.root, "requests")?.[0]).toBe("7");
      expect(figure(page.root, "failed")?.[0]).toBe("2");
      expect(requestRows(page.root)[0]?.[1]).toBe("#/requests?trace=r7");
      expect(calls("devices/traffic")).toBe(1);
      expect(page.calls.filter((c) => c === "GET /devices")).toHaveLength(1);
      expect(calls("usage?")).toBe(2);
      expect(calls("usage/events")).toBe(1);
      expect(calls("status")).toBe(0);
      await page.emit({ type: "request.finished", data: request(8) });
      await page.emit({ type: "devices.changed", data: { usage: true } });
      round.usage = summary(9, 2);
      round.events = eventsOf(request(9, { device: desk.id, device_name: desk.name }), request(8));
      await advance(2_000);
      expect(calls("usage?")).toBe(2);
      await advance(COUNTS_AFTER_MS);
      expect(calls("usage?")).toBe(4);
      expect(calls("usage/events")).toBe(2);
      expect(figure(page.root, "requests")?.[0]).toBe("9");
      expect(requestRows(page.root)[0]?.[1]).toBe("#/requests?trace=r9");
    } finally {
      jest.useRealTimers();
    }
  });

  test("an ongoing outage updates during continuous failures and clears on recovery", async () => {
    jest.useFakeTimers();
    const since = new Date().toISOString();
    const outage = (failed_requests: number) =>
      ok({
        outages: [
          {
            provider: claude,
            since,
            last_failed: since,
            next_try: since,
            accounts: ["work-1"],
            failed_requests,
            others_work: true,
          },
        ],
      });
    const first = Promise.withResolvers<Reply<unknown>>();
    let reply: Reply<unknown> | Promise<Reply<unknown>> = first.promise;
    const page = await mount([good], { outages: () => reply });
    const line = () => parts(page.root, "home-outage")[0]?.textContent;
    const reads = () => page.calls.filter((c) => c === "GET /outages").length;
    await page.emit({ type: "request.finished", data: request(2, { failed: true, status: 503 }) });
    reply = outage(2);
    first.resolve(outage(1));
    await settle();
    await advance(QUOTA_AFTER_MS);
    expect(line()).toContain("2 requests failed");
    const slow = Promise.withResolvers<Reply<unknown>>();
    reply = slow.promise;
    for (let i = 3; i <= 14; i++) {
      await page.emit({ type: "request.finished", data: request(i, { failed: true, status: 503 }) });
      await advance(250);
    }
    expect(reads()).toBe(3);
    reply = outage(14);
    slow.resolve(outage(6));
    await settle();
    expect(line()).toContain("14 requests failed");
    expect(reads()).toBe(4);
    await page.emit({ type: "request.finished", data: request(15) });
    reply = ok({ outages: [] });
    await page.emit({ type: "outage.changed", data: { over: true, answered: true, provider: claude } });
    await advance(0);
    expect(line()).toBeUndefined();
    await page.emit({ type: "request.finished", data: request(16) });
    await advance(QUOTA_AFTER_MS);
    expect(reads()).toBe(5);
  });

  test("a tool failing now is named above the accounts, and its next answer clears it without a reload", async () => {
    const now = (seq: number, more: Partial<UsageEvent> = {}) =>
      request(seq, { timestamp: new Date().toISOString(), ...more });
    const down = { failed: true, error_code: "unavailable", status: 503 };
    const page = await mount([{ ...good, events: eventsOf(now(9, down), now(8, down), now(7)) }], {
      keys: [{ id: "k1", masked: "sk-…a1", label: "Claude Code" }],
    });
    const [line] = parts(page.root, "home-failing");
    if (!line) throw new Error("no line for the failing tool");
    expect(line.textContent).toContain(
      "Claude CodeIts last 2 requests for opus failed: provider unavailable",
    );
    expect(all(line, "a").map((a) => [a.textContent, attr(a, "href"), attr(a, "aria-label")])).toEqual([
      ["See why", "#/requests?trace=r9", "See why Claude Code fails"],
    ]);
    const text = page.text();
    expect(text.indexOf("See why")).toBeLessThan(text.indexOf("All accounts"));
    await page.emit({ type: "request.finished", data: now(10) });
    expect(parts(page.root, "home-failing")).toHaveLength(0);
    expect(parts(page.root, "needs-band")).toHaveLength(0);
  });

  test("the account that just answered is in use", async () => {
    const page = await mount([{ ...good, events: eventsOf(request(99)) }]);
    expect(parts(page.root, "home-account").map((n) => n.textContent)).toEqual([
      "work-1In useQuota not known",
      "work-2Quota not known",
    ]);
  });

  test("a running request says what it waits on, then who answers it", async () => {
    const page = await mount([good], { keys: [{ id: "k1", masked: "sk-…a1", label: "Claude Code" }] });
    const started = (id: string, more: Record<string, unknown>) =>
      page.emit({
        type: "request.started",
        data: {
          id,
          started_at: new Date(Date.now() - 40_000).toISOString(),
          model: "opus",
          key_id: "k1",
          ...more,
        },
      });
    await started("t1", {});
    await started("t2", { provider: codex, account: "c", attempts: 2 });
    await started("t3", { provider: claude, account: "work-1", replying: true });
    await started("t4", {
      provider: claude,
      account: "work-1",
      replying: true,
      progress_at: new Date().toISOString(),
    });
    expect(parts(page.root, "home-request").map((r) => r.textContent)).toEqual([
      "Claude CodeopusChoosing an account40 s",
      "Claude CodeopusWaiting on ChatGPT (Codex), try 240 s",
      "Claude Codeopuswork-1 went quiet 40 s ago40 s",
      "Claude Codeopuswork-1 is replying40 s",
    ]);
    expect(page.text()).toContain("4 requests running");
    expect(parts(page.root, "home-account").map((n) => attr(n, "data-running") === "")).toEqual([
      true,
      false,
    ]);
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
    expect(rows[0]?.textContent).toContain("ClaudeReady");
    const kept = parts(page.root, "home-account").map((n) => attr(n, "data-group"));
    expect(kept).toEqual(["serving", "aside", "aside"]);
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
    expect(row().textContent).toContain("1 of 2 ready");
    expect(page.text()).toContain("Side projectLimit used upback ");
    await page.emit({ type: "account.changed", data: { id: "side-pro", state: "ok" } });
    await act(async () => {
      await new Promise((r) => setTimeout(r, EVENT_SETTLE_MS + 20));
    });
    await settle();
    expect(row().textContent).toContain("Claude2 ready");
    expect(page.calls.filter((c) => c === "GET /accounts")).toHaveLength(2);
  });

  test("with few accounts, each shows every window and when it resets", async () => {
    forgetWindows();
    const quota = ok({
      account: "work-1",
      fetched_at: new Date().toISOString(),
      quota: {
        limits: [
          {
            id: "5h",
            used_percent: 80,
            window_seconds: 5 * 3600,
            resets_at: Math.floor((Date.now() + 2.5 * HOUR) / 1000),
          },
          {
            id: "weekly",
            used_percent: 20,
            window_seconds: 7 * 86_400,
            resets_at: Math.floor((Date.now() + 3.2 * 24 * HOUR) / 1000),
          },
        ],
      },
    });
    const accounts = list(account("work-1", { extension: claude, kind: "oauth" }));
    const page = await mount([{ ...good, accounts }], { quota });
    const seat = parts(page.root, "home-account")[0]?.textContent;
    expect(seat).toContain(`20% left5-hour resets ${formatTime(Date.now() + 2.5 * HOUR, "clock")}`);
    expect(seat).toContain("80% leftWeekly resets ");
  });

  test("a provider's row opens that provider's accounts", async () => {
    const page = await mount([good]);
    const row = parts(page.root, "home-provider")[0] as FakeNode;
    expect(attr(row, "href")).toBe(`#/accounts?provider=${encodeURIComponent(claude)}`);
  });

  test("slow accounts appear during continuous quota changes, then catch up once", async () => {
    jest.useFakeTimers();
    const first = Promise.withResolvers<Reply<unknown>>();
    const next = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([
      { ...good, accounts: first.promise },
      { ...good, accounts: next.promise },
    ]);
    const row = () => parts(page.root, "home-provider")[0]?.textContent;
    const reads = () => page.calls.filter((c) => c === "GET /accounts").length;
    for (let i = 0; i < 3; i++) {
      await page.emit({ type: "quota.updated", data: {} });
      await advance(QUOTA_AFTER_MS);
    }
    expect(page.text()).toContain("Checking pluxy…");
    expect(reads()).toBe(1);
    first.resolve(outRound().accounts);
    await settle();
    expect(row()).toContain("1 of 2 ready");
    expect(reads()).toBe(2);
    next.resolve(backRound().accounts);
    await advance(QUOTA_AFTER_MS);
    expect(row()).toContain("Claude2 ready");
    expect(reads()).toBe(2);
  });

  test("Refresh waits for a fresh account list, reports failure and catches up after lost events", async () => {
    jest.useFakeTimers();
    const slow = Promise.withResolvers<Reply<unknown>>();
    const page = await mount(
      [outRound(), { ...good, accounts: slow.promise }, { ...good, accounts: hiccup }, backRound()],
      { settings: () => ok({}), packages: [], keys: [], traffic: { computers: [] } },
    );
    await page.emit({ type: "quota.updated", data: {} });
    await advance(QUOTA_AFTER_MS);
    await page.emit({ type: "quota.updated", data: {} });
    await act(async () => void page.hub.refresh());
    await advance(QUOTA_AFTER_MS);
    expect(page.hub.state()).toMatchObject({ phase: "running" });
    slow.resolve(outRound().accounts);
    await settle();
    expect(page.hub.state()).toMatchObject({
      phase: "failed",
      unread: [{ what: "accounts" }],
    });
    expect(parts(page.root, "home-provider")[0]?.textContent).toContain("1 of 2 ready");
    await page.emit({ type: "quota.updated", lost: 1 });
    await advance(QUOTA_AFTER_MS);
    expect(parts(page.root, "home-provider")[0]?.textContent).toContain("Claude2 ready");
    expect(page.calls.filter((c) => c === "GET /accounts")).toHaveLength(4);
    expect(page.hub.state()).toMatchObject({ phase: "idle", unread: [] });
  });

  test("returning to Overview catches up on quota changes missed in a hidden tab", async () => {
    jest.useFakeTimers();
    const page = await mount([outRound(), backRound()]);
    page.document.visibilityState = "hidden";
    page.document.dispatch("visibilitychange");
    await page.emit({ type: "quota.updated", data: {} });
    await advance(QUOTA_AFTER_MS);
    expect(page.calls.filter((c) => c === "GET /accounts")).toHaveLength(1);
    page.document.visibilityState = "visible";
    page.document.dispatch("visibilitychange");
    await settle();
    expect(parts(page.root, "home-provider")[0]?.textContent).toContain("Claude2 ready");
    page.document.visibilityState = "hidden";
    page.document.dispatch("visibilitychange");
    await page.emit({ type: "quota.updated", data: {} });
    await advance(HOME_POLL_MS);
    page.document.visibilityState = "visible";
    page.document.dispatch("visibilitychange");
    await settle();
    expect(page.calls.filter((c) => c === "GET /accounts")).toHaveLength(3);
  });

  test("leaving Overview drops queued reads even when the previous reply arrives late", async () => {
    jest.useFakeTimers();
    const slow = Promise.withResolvers<Reply<unknown>>();
    const page = await mount([{ ...good, accounts: slow.promise }]);
    await page.emit({ type: "quota.updated", data: {} });
    await advance(QUOTA_AFTER_MS);
    await page.emit({ type: "outage.changed", data: {} });
    await page.unmount();
    const calls = page.calls.length;
    slow.resolve(good.accounts);
    await advance(HOME_POLL_MS);
    expect(page.calls).toHaveLength(calls);
    expect(page.calls.filter((c) => c === "GET /accounts")).toHaveLength(1);
  });

  test("a new quota reading reads the accounts again, and a finished request the week's counts, each once a burst", async () => {
    jest.useFakeTimers();
    try {
      const page = await mount([good]);
      const calls = (part: string) => page.calls.filter((c) => c.startsWith(part)).length;
      const before = {
        accounts: calls("GET /accounts"),
        week: calls("GET /usage?"),
        status: calls("GET /status"),
      };
      for (let i = 0; i < 5; i++) {
        await page.emit({ type: "quota.updated", data: {} });
        await page.emit({ type: "request.finished", data: {} });
      }
      expect(calls("GET /accounts")).toBe(before.accounts);
      await act(async () => {
        jest.advanceTimersByTime(QUOTA_AFTER_MS);
      });
      expect(calls("GET /accounts")).toBe(before.accounts + 1);
      expect(calls("GET /usage?")).toBe(before.week);
      await act(async () => {
        jest.advanceTimersByTime(COUNTS_AFTER_MS - QUOTA_AFTER_MS);
      });
      expect(calls("GET /usage?")).toBe(before.week + 2);
      expect(calls("GET /accounts")).toBe(before.accounts + 1);
      expect(calls("GET /status")).toBe(before.status);
    } finally {
      jest.useRealTimers();
    }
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
    expect(claudeRow?.textContent).toContain(`ClaudeOut until ${clockText(until, Date.now())}`);
    expect(
      parts(page.root, "home-provider").find((r) => attr(r, "data-provider") === codex)?.textContent,
    ).toContain("Ready");
  });
});
