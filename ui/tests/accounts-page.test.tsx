import { afterEach, beforeEach, expect, jest, setSystemTime, test } from "bun:test";
import { act } from "preact/test-utils";
import { type Account, api } from "../kit/api";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Host, Method, Reply } from "../kit/host";
import { usageQuery } from "../kit/pages/accountPanel.helpers";
import { AccountsPage } from "../kit/pages/accounts";
import { AuthImport } from "../kit/pages/authImport";
import { forgetWindows } from "../kit/parts";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";
import { RefreshFrame } from "./refreshFrame";

const place = { hash: "#/accounts", replaced: [] as string[] };
const hadLocation = Object.getOwnPropertyDescriptor(globalThis, "location");
const hadHistory = Object.getOwnPropertyDescriptor(globalThis, "history");

beforeEach(() => {
  place.hash = "#/accounts";
  place.replaced.length = 0;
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
        place.replaced.push(url);
      },
    },
  });
});

afterEach(() => {
  for (const [name, had] of [
    ["location", hadLocation],
    ["history", hadHistory],
  ] as const) {
    if (had) Object.defineProperty(globalThis, name, had);
    else Reflect.deleteProperty(globalThis, name);
  }
  restoreDom();
  forgetWindows();
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
});

const account = (id: string, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  ...more,
});
const reply = (...items: Account[]): Reply<unknown> => ({ status: 200, body: { accounts: items } });
const hiccup: Reply<unknown> = { status: 502, error: { code: "bad_gateway", message: "core hiccup" } };

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

async function mount(
  replies: (Reply<unknown> | Promise<Reply<unknown>> | "pending")[],
  more: {
    events?: Host["events"];
    quota?: (path: string) => Reply<unknown> | Promise<Reply<unknown>>;
    status?: Reply<unknown>[];
    usage?: Reply<unknown>[];
    packages?: unknown[];
    get?: Record<string, unknown>;
    listLayout?: "table" | "cards";
    hideNames?: boolean;
    onSetLayout?: (option: string, value: string | undefined) => void;
  } = {},
) {
  const next = (list: Reply<unknown>[] | undefined) => (list && list.length > 1 ? list.shift() : list?.[0]);
  const calls: Call[] = [];
  let reads = 0;
  const host = {
    events: more.events,
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      calls.push({ method, path, body });
      if (method === "GET" && path === "/status")
        return (
          next(more.status) ?? {
            status: 200,
            body: { extensions: [{ id: "pluxy/claude" }, { id: "pluxy/gemini" }] },
          }
        );
      if (method === "GET" && path.startsWith("/usage?"))
        return next(more.usage) ?? { status: 200, body: { total_requests: 0, accounts: [], models: [] } };
      if (method === "GET" && path === "/accounts") {
        reads++;
        const next = replies.length > 1 ? replies.shift() : replies[0];
        if (!next) throw new Error("no accounts reply");
        return next === "pending" ? new Promise<Reply<unknown>>(() => {}) : next;
      }
      if (method === "GET" && path === "/packages")
        return { status: 200, body: { packages: more.packages ?? [] } };
      if (more.quota && path.includes("/quota")) return more.quota(path);
      if (method === "DELETE") return { status: 204 };
      if (more.get?.[path]) return { status: 200, body: more.get[path] };
      return { status: 200, body: {} };
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  } as unknown as Host;
  let currentList: "table" | "cards" = more.listLayout ?? "table";
  const listeners = new Set<() => void>();
  const themes = {
    get resolved() {
      return { layout: { tabs: "top", list: currentList } };
    },
    subscribe(fn: () => void) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    setLayout(option: string, value: string | undefined) {
      more.onSetLayout?.(option, value);
      if (option === "list" && (value === "table" || value === "cards")) {
        currentList = value;
        for (const fn of listeners) fn();
      }
    },
  };
  const kit = {
    host,
    events: createEventHub(host),
    api: api(host),
    themes,
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={privacyMasks(!!more.hideNames)}>
        {more.quota ? (
          <RefreshFrame>
            <AccountsPage />
          </RefreshFrame>
        ) : (
          <AccountsPage />
        )}
      </PrivacyContext.Provider>
    </KitContext.Provider>,
  );
  const changes = () => calls.filter((c) => c.method !== "GET").map((c) => `${c.method} ${c.path}`);
  const themeList = async (value: "table" | "cards") => {
    await act(async () => themes.setLayout("list", value));
    await settle();
  };
  return { ...page, calls, changes, reads: () => reads, themeList };
}

async function click(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
}

async function type(node: FakeNode, value: string) {
  node.value = value;
  await act(async () => {
    node.dispatchEvent(new Event("input"));
  });
}

async function advance(ms: number) {
  await act(async () => {
    jest.advanceTimersByTime(ms);
  });
  await settle();
}

const search = (root: FakeNode) =>
  all(root, "input").find((n) => n.attributes.some((a) => a.value === "search"));
const box = (root: FakeNode, name: string) => {
  const found = all(root, "input").find((n) =>
    n.attributes.some((a) => a.name === "aria-label" && a.value === `Select ${name}`),
  );
  if (!found) throw new Error(`no checkbox for ${name}`);
  return found;
};
const rowNames = (root: FakeNode) =>
  [...all(root, "a"), ...all(root, "span")]
    .filter((n) => attr(n, "class") === "al-name")
    .map((n) => n.textContent);
const headings = (root: FakeNode) => all(root, "h2").map((n) => n.textContent);
const attr = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const rows = (root: FakeNode) => all(root, "li").filter((n) => attr(n, "data-part") === "account-row");
const state = (row: FakeNode) => all(row, "span").find((n) => attr(n, "data-part") === "account-status");
const rowStates = (root: FakeNode) => rows(root).map((r) => [rowNames(r)[0], state(r)?.textContent]);
const shown = (node: FakeNode): string =>
  attr(node, "class") === "sr-only"
    ? ""
    : node.childNodes.length === 0
      ? (node.textContent ?? "")
      : node.childNodes.map(shown).join("");
const heard = (node: FakeNode): string =>
  attr(node, "aria-hidden") === "true"
    ? ""
    : node.childNodes.length === 0
      ? (node.textContent ?? "")
      : node.childNodes.map(heard).join("");
const facts = (root: FakeNode) => all(root, "fieldset").find((n) => attr(n, "data-part") === "account-facts");
const isCount = (n: FakeNode) => attr(n, "class") === "accounts-fact-n";
const factWords = (b: FakeNode) =>
  b.childNodes
    .filter((n) => !isCount(n))
    .map(shown)
    .join("");
const factCount = (b: FakeNode) => b.childNodes.find(isCount)?.textContent;
const factsText = (root: FakeNode) => {
  const f = facts(root);
  return (
    f &&
    all(f, "button")
      .map((b) => `${factWords(b)} ${factCount(b)}`)
      .join(" · ")
  );
};

test("while the first read is still running, the page says it is loading and counts nothing", async () => {
  const page = await mount(["pending"]);
  expect(page.text()).toContain("Loading accounts…");
  expect(page.text()).not.toContain("0 accounts");
  expect(page.text()).not.toContain("Which accounts do you pay for?");
});

test("when the first read fails, the page says so with core's error under Details, and no empty state", async () => {
  const page = await mount([hiccup]);
  expect(page.text()).toContain("Could not read the accounts.");
  expect(page.text()).toContain("core hiccup");
  expect(page.text()).toContain("Try again");
  expect(page.text()).not.toContain("Loading");
  expect(page.text()).not.toContain("Which accounts do you pay for?");
});

test("a failed reload keeps the rows under the stale notice", async () => {
  jest.useFakeTimers();
  const page = await mount([reply(account("work-01"), account("work-02")), hiccup]);
  expect(rowNames(page.root)).toEqual(["work-01", "work-02"]);
  await advance(10_000);
  expect(page.text()).toContain("Could not refresh.");
  expect(rowNames(page.root)).toEqual(["work-01", "work-02"]);
});

test("Accounts on an empty linked computer offers to check sharing or add an account", async () => {
  const page = await mount([reply()], {
    get: { "/link": { state: "linked", core_id: "desk", name: "Desk", connection: "online" } },
  });
  expect(page.text()).toContain("On your home, open Devices");
  expect(page.text()).not.toContain("Which accounts do you pay for?");
  const links = all(page.root, "a").filter((a) => attr(a, "href") === "#/add-account");
  expect(links.length).toBeGreaterThan(0);
  for (const link of links) expect(link.textContent).toBe("Add an account");
  expect(all(page.root, "a").map((a) => attr(a, "href"))).toContain("#/setup?link");
});

test("when core has no accounts, the page says what an account is and offers to add one", async () => {
  const page = await mount([reply()]);
  expect(page.text()).toContain("Which accounts do you pay for?");
  expect(page.text()).toContain(
    "Add a subscription or an API key. pluxy pools your accounts and moves on when one runs out.",
  );
  expect(rows(page.root)).toHaveLength(0);
  expect(
    all(page.root, "a").some((a) =>
      a.attributes.some((x) => x.name === "href" && x.value === "#/add-account"),
    ),
  ).toBe(true);
});

test("installed AI services with no account are links to sign in, and buttons while there is no account at all", async () => {
  const pkg = (id: string, more: Record<string, unknown> = {}) => ({
    id,
    enabled: true,
    kinds: ["provider"],
    ...more,
  });
  const packages = [
    pkg("pluxy/claude"),
    pkg("pluxy/antigravity"),
    pkg("pluxy/codex"),
    pkg("pluxy/gemini", { enabled: false }),
  ];
  const page = await mount([reply(account("work"))], { packages });
  const box = all(page.root, "div").find((n) => attr(n, "data-part") === "not-signed-in");
  if (!box) throw new Error("no sign-in links");
  expect(box.textContent).toBe("Not signed inChatGPT (Codex)Antigravity");
  expect(all(box, "a").map((a) => [attr(a, "aria-label"), attr(a, "href")])).toEqual([
    ["Sign in to ChatGPT (Codex)", "#/add-account?provider=pluxy%2Fcodex"],
    ["Sign in to Antigravity", "#/add-account?provider=pluxy%2Fantigravity"],
  ]);

  const empty = await mount([reply()], { packages });
  const none = all(empty.root, "section").find((n) => attr(n, "data-part") === "not-signed-in");
  expect(none && all(none, "a").map((a) => attr(a, "aria-label"))).toEqual([
    "Sign in to Claude",
    "Sign in to ChatGPT (Codex)",
    "Sign in to Antigravity",
  ]);
});

test("one section per AI service, the serving rows first, and the facts line leaves out zeros", async () => {
  const soon = new Date(Date.now() + 5 * 60_000).toISOString();
  const page = await mount([
    reply(
      account("zeta"),
      account("alpha"),
      account("signed-out", { state: "reauth_required" }),
      account("cooling", { cooldowns: [{ scope: "account", kind: "rate_limit", until: soon }] }),
    ),
  ]);
  expect(headings(page.root)).toEqual(["Claude"]);
  expect(rowNames(page.root)).toEqual(["zeta", "alpha", "cooling", "signed-out"]);
  expect(factsText(page.root)).toBe("All 4 · Needs you 1 · Ready 2 · Waiting 1");
  expect(page.text()).not.toContain("turned off");
  expect(button(page.root, "Select")).toBeDefined();
  expect(search(page.root)).toBeUndefined();
});

test("each AI service gets its own section, with its own way to add an account, and the facts line counts them", async () => {
  const page = await mount([
    reply(
      account("claude-bad", { extension: "pluxy/claude", state: "reauth_required" }),
      account("claude-ok", { extension: "pluxy/claude" }),
      account("gemini-ok", { extension: "pluxy/gemini" }),
    ),
  ]);
  expect(headings(page.root)).toEqual(["Claude", "Gemini"]);
  expect(factsText(page.root)).toBe("All 3 · Needs you 1 · Ready 2");
  const f = facts(page.root);
  expect(f && all(f, "button").map(heard)).toEqual(["All3", "Needs you1", "Ready2"]);
  const sections = all(page.root, "section").filter((n) => attr(n, "data-part") === "account-provider");
  expect(sections.map((n) => rowNames(n))).toEqual([["claude-ok", "claude-bad"], ["gemini-ok"]]);
  const adds = all(page.root, "a")
    .filter((n) => attr(n, "aria-label")?.startsWith("Add another "))
    .map((n) => [attr(n, "aria-label"), attr(n, "href")]);
  expect(adds).toEqual([
    ["Add another Claude account", "#/add-account?provider=pluxy%2Fclaude"],
    ["Add another Gemini account", "#/add-account?provider=pluxy%2Fgemini"],
  ]);
});

test("the accounts that share the work come first, then the ones kept aside, then those that only show quota, each saying so", async () => {
  const page = await mount([
    reply(
      account("watch", { kind: "oauth", quota_only: true }),
      account("key-1", { kind: "api_key" }),
      account("sub-1", { kind: "oauth" }),
      account("sub-2", { kind: "oauth" }),
    ),
  ]);
  expect(rowStates(page.root)).toEqual([
    ["sub-1", "Ready"],
    ["sub-2", "Ready"],
    ["key-1", "Kept aside"],
    ["watch", "Quota only"],
  ]);
  const aside = rows(page.root).find((r) => attr(r, "data-status") === "kept_aside");
  expect(aside && attr(state(aside) as FakeNode, "title")).toBe(
    "Claude requests use your subscriptions. It is used only if you add it to a fallback in Order & fallbacks: a list of what to try once your subscriptions are out.",
  );
  expect(page.text()).not.toContain("Claude requests use your subscriptions");
  expect(factsText(page.root)).toBe("All 4 · Ready 2 · Kept aside 1 · Quota only 1");
});

test("the row of the account that just answered says In use, the one core would pick after it Next, in core's order", async () => {
  const step = (id: string, reset: string) => ({
    id,
    account: id,
    provider: "pluxy/claude",
    model: "opus",
    priority: 0,
    pick: "soonest-reset",
    rank: { reset },
  });
  const page = await mount([reply(account("a"), account("b"), account("c"))], {
    usage: [
      {
        status: 200,
        body: {
          total_requests: 1,
          accounts: [],
          models: [{ name: "opus", total_requests: 1, success_count: 1, failure_count: 0, success_rate: 1 }],
        },
      },
    ],
    get: {
      "/route?model=opus": {
        model: "opus",
        strategy: "soonest-reset",
        affinity: false,
        order: [step("c", "10:00"), step("b", "11:00"), step("a", "12:00")],
        left_out: [],
      },
      "/usage/events?before=0&limit=50&since=60s": {
        events: [
          {
            seq: 1,
            timestamp: new Date().toISOString(),
            account: "c",
            failed: false,
            latency_ms: 1,
            tokens: {},
          },
        ],
        next: 0,
        more: false,
        lost: false,
      },
    },
  });
  expect(rowStates(page.root)).toEqual([
    ["c", "In use"],
    ["b", "Next"],
    ["a", "Ready"],
  ]);
  const next = rows(page.root)[1];
  expect(next && attr(state(next) as FakeNode, "title")).toBe("Next for opus");
});

test("Find an account matches a public ID and a provider's name, and says when nothing matches", async () => {
  const page = await mount([
    reply(
      ...["a1", "a2", "a3", "a4", "a5"].map((id) => account(id)),
      account("feed", { public_id: "acc_feedbeef" }),
      account("gem", { extension: "pluxy/gemini" }),
    ),
  ]);
  const input = search(page.root);
  if (!input) throw new Error("no search box above 6 accounts");
  await type(input, "acc_feed");
  expect(rowNames(page.root)).toEqual(["feed"]);
  await type(input, "Gemini");
  expect(rowNames(page.root)).toEqual(["gem"]);
  await type(input, "nothing-like-it");
  expect(page.text()).toContain('No account matches "nothing-like-it".');
  await click(button(page.root, "Clear search"));
  expect(rowNames(page.root)).toHaveLength(7);
});

test("search combines visible tags, service, name and state on the same account", async () => {
  const list = reply(
    account("backup", { tags: ["Atlas", "night shift"], source: "home" }),
    account("spare", { tags: ["Atlas"], disabled: true }),
    account("other", { tags: ["Atlas"], extension: "pluxy/gemini" }),
    ...["a1", "a2", "a3", "a4"].map((id) => account(id)),
  );
  const page = await mount([list]);
  const input = search(page.root);
  if (!input) throw new Error("missing search");
  await type(input, "  atLas    Claude ");
  expect(rowNames(page.root)).toEqual(["backup", "spare"]);
  expect(page.text()).toContain("2 of 6 shown");
  await type(input, "shift claude ATL ready back");
  expect(rowNames(page.root)).toEqual(["backup"]);
  await type(input, "atlas spare ready");
  expect(rows(page.root)).toHaveLength(0);
  await page.unmount();

  const hidden = await mount([list], { hideNames: true });
  const masked = search(hidden.root);
  if (!masked) throw new Error("missing search");
  await type(masked, "atlas");
  expect(rows(hidden.root)).toHaveLength(0);
  await type(masked, "Claude");
  expect(rows(hidden.root)).toHaveLength(6);
});

test("Select's Remove… skips accounts set in the settings file and says so; Turn off reaches them", async () => {
  const page = await mount([
    reply(account("mine"), account("from-file", { source: "config" }), account("other")),
  ]);
  await click(button(page.root, "Select"));
  await act(async () => {
    for (const name of ["mine", "from-file"]) {
      const b = box(page.root, name);
      b.checked = true;
      b.dispatchEvent(new Event("change"));
    }
  });
  expect(page.text()).toContain("2 selected");
  await click(button(page.root, "Turn off"));
  expect(page.changes()).toEqual(["PATCH /accounts/mine", "PATCH /accounts/from-file"]);
  expect(page.calls.find((c) => c.method === "PATCH")?.body).toEqual({ disabled: true });
  expect(page.text()).not.toContain("Skipped");

  await click(button(page.root, "Remove…"));
  expect(page.text()).toContain("Remove mine?");
  expect(page.text()).toContain("pluxy deletes its saved sign-in. To use it again, add it again.");
  expect(page.changes()).toEqual(["PATCH /accounts/mine", "PATCH /accounts/from-file"]);
  await click(button(page.root, "Remove"));
  expect(page.changes()).toEqual([
    "PATCH /accounts/mine",
    "PATCH /accounts/from-file",
    "DELETE /accounts/mine",
  ]);
  expect(page.text()).toContain("Skipped 1 account set in pluxy's settings file.");

  await click(button(page.root, "Turn on"));
  expect(page.changes().slice(3)).toEqual(["PATCH /accounts/from-file"]);
});

test("Remove explains both skipped sources and leaves their accounts selected", async () => {
  const page = await mount([
    reply(account("mine"), account("file", { source: "config" }), account("lent", { source: "home" })),
  ]);
  await click(button(page.root, "Select"));
  await click(button(page.root, "Select all"));
  await click(button(page.root, "Remove…"));
  expect(page.text()).toContain("Remove mine?");
  await click(button(page.root, "Remove"));
  expect(page.changes()).toEqual(["DELETE /accounts/mine"]);
  expect(page.text()).toContain("Skipped 1 account set in pluxy's settings file.");
  expect(page.text()).toContain("Skipped 1 account lent by your home.");
  expect(page.text()).toContain("2 selected");
});

test("Remove on home accounts explains why they stay without asking to delete anything", async () => {
  const page = await mount([reply(account("a", { source: "home" }), account("b", { source: "home" }))]);
  await click(button(page.root, "Select"));
  await click(button(page.root, "Select all"));
  await click(button(page.root, "Remove…"));
  expect(page.text()).toContain("Skipped 2 accounts lent by your home.");
  expect(page.text()).not.toContain("settings file");
  expect(page.text()).not.toContain("Remove 2 accounts?");
  expect(page.changes()).toEqual([]);
});

test("without events the list is read every 10 seconds, but not while Select is on", async () => {
  jest.useFakeTimers();
  const page = await mount([reply(account("a"), account("b"))]);
  expect(page.reads()).toBe(1);
  await advance(10_000);
  expect(page.reads()).toBe(2);
  await click(button(page.root, "Select"));
  await advance(30_000);
  expect(page.reads()).toBe(2);
  await click(button(page.root, "Done"));
  expect(page.reads()).toBe(3);
  await advance(10_000);
  expect(page.reads()).toBe(4);
});

async function followingAccounts(first?: Promise<Reply<unknown>>) {
  jest.useFakeTimers();
  let send: ((event: CoreEvent) => void) | undefined;
  let disconnect: (() => void) | undefined;
  const page = await mount(
    first
      ? [first, reply(account("after"))]
      : [reply(account("a", { no_quota: "unsupported" }), account("b", { disabled: true }))],
    {
      events(_types, on, ended) {
        send = on;
        disconnect = ended;
        return () => {
          send = undefined;
        };
      },
    },
  );
  const emit = async (type: string, lost?: number) => {
    await act(async () => send?.({ type, id: 1, at: new Date().toISOString(), lost }));
    await settle();
  };
  await emit("ready");
  const paths = () =>
    page.calls
      .splice(0)
      .map((c) => c.path)
      .filter((path) => path !== "/requests")
      .sort();
  paths();
  return { ...page, emit, paths, disconnect: () => disconnect?.() };
}

const weekPath = `/usage?${usageQuery()}&bucket=1h`;
const fullList = ["/accounts", "/chains", "/packages", "/status", weekPath];

test("a quiet stream leaves the list alone, but silent changes still get a fresh snapshot", async () => {
  const page = await followingAccounts();
  for (let poll = 0; poll < 3; poll++) await advance(10_000);
  expect(page.paths()).toEqual([]);
  for (let poll = 0; poll < 3; poll++) await advance(10_000);
  expect(page.paths()).toEqual(fullList);
});

test("traffic refreshes counts and account state once per burst without reading the setup", async () => {
  const page = await followingAccounts();
  await page.emit("request.finished");
  await page.emit("quota.updated");
  await page.emit("request.finished");
  await advance(10_000);
  expect(page.paths()).toEqual(["/accounts", weekPath]);
  await page.emit("account.changed");
  await advance(10_000);
  expect(page.paths()).toEqual(["/accounts"]);
  await page.emit("package.changed");
  await advance(10_000);
  expect(page.paths()).toEqual(["/accounts", "/packages", "/status"]);
  await page.emit("config.changed");
  await advance(10_000);
  expect(page.paths()).toContain("/chains");
});

test("lost events, reconnecting and returning to Accounts catch up even before the next poll", async () => {
  const page = await followingAccounts();
  await page.emit("request.finished", 3);
  expect(page.paths()).toEqual(fullList);
  await act(async () => page.disconnect());
  await advance(10_000);
  expect(page.paths()).toEqual(fullList);
  await page.emit("ready");
  expect(page.paths()).toEqual(fullList);
  page.document.visibilityState = "hidden";
  page.document.dispatch("visibilitychange");
  await page.emit("account.changed");
  await advance(61_000);
  expect(page.paths()).toEqual([]);
  page.document.visibilityState = "visible";
  page.document.dispatch("visibilitychange");
  await settle();
  expect(page.paths()).toEqual(fullList);
  await click(button(page.root, "Select"));
  await page.emit("package.changed");
  await advance(10_000);
  expect(page.paths()).toEqual([]);
  await click(button(page.root, "Done"));
  expect(page.paths()).toEqual(fullList);
});

test("a reconnect during the first read catches up as soon as the stale reply arrives", async () => {
  const first = Promise.withResolvers<Reply<unknown>>();
  const page = await followingAccounts(first.promise);
  await act(async () => page.disconnect());
  await advance(1_000);
  await page.emit("ready");
  expect(page.reads()).toBe(1);
  await act(async () => first.resolve(reply(account("before"))));
  await settle();
  expect(rowNames(page.root)).toEqual(["after"]);
  expect(page.reads()).toBe(2);
});

test("a stalled snapshot times out and a later round can recover", async () => {
  jest.useFakeTimers();
  const page = await mount(["pending", reply(account("back"))]);
  await advance(15_000);
  expect(page.text()).toContain("Could not read the accounts.");
  await advance(5_000);
  expect(rowNames(page.root)).toEqual(["back"]);
});

test("once the test's document is gone, nothing the page started still runs", async () => {
  jest.useFakeTimers();
  await mount([reply(account("a"), account("b"))]);
  restoreDom();
  expect(() => jest.advanceTimersByTime(120_000)).not.toThrow();
});

test("when the status cannot be read, no account reads Ready: they are Not checked, and the page says why", async () => {
  const page = await mount([reply(account("a"), account("b", { disabled: true }))], { status: [hiccup] });
  expect(rows(page.root).map((n) => attr(n, "data-status"))).toEqual(["unchecked", "off"]);
  expect(page.text()).not.toContain("Ready");
  expect(page.text()).toContain("Not checked");
  expect(factsText(page.root)).toBe("All 2 · Not checked 1 · Turned off 1");
  expect(page.text()).toContain("Could not check which AI services are running.");
  expect(all(page.root, "button").filter((b) => b.textContent === "Try again")).toHaveLength(1);
});

test("a status read that fails over one read before keeps the groups, under the stale notice", async () => {
  jest.useFakeTimers();
  const ok = { status: 200, body: { extensions: [{ id: "pluxy/claude" }] } };
  const page = await mount([reply(account("a"))], { status: [ok, hiccup] });
  expect(rowNames(page.root)).toEqual(["a"]);
  expect(rows(page.root).map((n) => attr(n, "data-status"))).toEqual(["serving"]);
  expect(page.text()).not.toContain("Could not refresh");
  await advance(10_000);
  expect(rowNames(page.root)).toEqual(["a"]);
  expect(rows(page.root).map((n) => attr(n, "data-status"))).toEqual(["serving"]);
  expect(page.text()).toContain("Could not refresh. Showing what pluxy said at");
});

test("a week that was read gives every wide row its count, 0 too; one not read gives none, and says so", async () => {
  const week = {
    status: 200,
    body: { total_requests: 3, accounts: [{ name: "a", total_requests: 3 }], models: [] },
  };
  const read = await mount([reply(account("a"), account("b"))], { usage: [week] });
  expect(read.text()).toContain("3 requests this week");
  expect(read.text()).toContain("No requests this week");
  await read.unmount();
  const failed = await mount([reply(account("a"), account("b"))], { usage: [hiccup] });
  expect(failed.text()).not.toMatch(/requests? this week/);
  expect(failed.text()).toContain("Could not read this week's requests.");
});

test("an account pluxy cannot read sits in a section with no add link, says it can't be read, and offers its one fix", async () => {
  const page = await mount([reply(account("x", { extension: undefined, health: { state: "broken" } }))]);
  expect(rowNames(page.root)).toEqual(["x"]);
  expect(rows(page.root).map((n) => attr(n, "data-status"))).toEqual(["unreadable"]);
  expect(page.text()).toContain("Cannot be read");
  expect(facts(page.root)).toBeUndefined();
  expect(all(page.root, "a").some((n) => attr(n, "aria-label")?.startsWith("Add another "))).toBe(false);
  expect(all(page.root, "a").some((n) => attr(n, "aria-label") === "See what to do: x")).toBe(true);
});

test("search drops hidden selections from the count, confirmation and deletion", async () => {
  const others = ["c1", "c2", "c3", "c4", "c5"].map((id) => account(id));
  const page = await mount([reply(account("alpha"), account("beta"), ...others)]);
  await click(button(page.root, "Select"));
  await act(async () => {
    box(page.root, "alpha").checked = true;
    box(page.root, "alpha").dispatchEvent(new Event("change"));
    box(page.root, "beta").checked = true;
    box(page.root, "beta").dispatchEvent(new Event("change"));
  });
  const find = search(page.root);
  if (!find) throw new Error("no Find an account");
  await type(find, "alpha");
  expect(rowNames(page.root)).toEqual(["alpha"]);
  expect(page.text()).toContain("1 selected");
  await type(find, "");
  expect(box(page.root, "beta").checked).toBe(false);
  await type(find, "alpha");
  await click(button(page.root, "Remove…"));
  expect(page.text()).toContain("Remove alpha?");
  await click(button(page.root, "Remove"));
  expect(page.changes().sort()).toEqual(["DELETE /accounts/alpha"]);
});

test("the theme's list layout picks list or cards, and the page offers no List | Cards switch", async () => {
  const calls: [string, string | undefined][] = [];
  const view = (root: FakeNode) =>
    all(root, "div")
      .find((d) => d.attributes.some((a) => a.name === "data-view"))
      ?.attributes.find((a) => a.name === "data-view")?.value;
  const cards = await mount([reply(account("a"), account("b"))], {
    listLayout: "cards",
    onSetLayout: (opt, val) => calls.push([opt, val]),
  });
  expect(view(cards.root)).toBe("cards");
  expect(all(cards.root, "label").map((l) => l.textContent)).not.toContain("Cards");
  expect(all(cards.root, "label").map((l) => l.textContent)).not.toContain("List");
  expect(calls).toEqual([]);
  await cards.unmount();

  const list = await mount([reply(account("a"), account("b"))]);
  expect(view(list.root)).toBe("list");
});

test("the view keeps at most one filled primary button: the first repair when one exists, else Add an account", async () => {
  const primaries = (root: FakeNode) =>
    [...all(root, "a"), ...all(root, "button")].filter((el) =>
      el.attributes.some((a) => a.name === "data-variant" && a.value === "primary"),
    );

  const broken = await mount([
    reply(
      account("first-bad", { state: "reauth_required" }),
      account("second-bad", { state: "reauth_required" }),
      account("healthy"),
    ),
  ]);
  expect(primaries(broken.root).map((el) => el.textContent.trim())).toEqual(["Sign in again"]);
  await broken.unmount();

  const healthy = await mount([reply(account("ok-1"), account("ok-2"))]);
  expect(primaries(healthy.root).map((el) => el.textContent.trim())).toEqual(["Add an account"]);
});

for (const [listLayout, part] of [
  ["table", "account-row"],
  ["cards", "account-card"],
] as const)
  test(`${listLayout}: a serving account says which model is paused, and one with nothing paused says nothing`, async () => {
    const page = await mount(
      [
        reply(
          account("half", {
            cooldowns: [
              {
                scope: "model",
                model: "acme-large",
                kind: "quota",
                until: new Date(Date.now() + 3_600_000).toISOString(),
              },
            ],
          }),
          account("whole"),
        ),
      ],
      { listLayout },
    );
    const entries = all(page.root, "li").filter((n) => attr(n, "data-part") === part);
    const said = entries.map((entry) =>
      all(entry, "span")
        .filter((n) => attr(n, "class") === "al-sentence")
        .map(shown),
    );
    expect(entries.map((entry) => attr(entry, "data-status"))).toEqual(["serving", "serving"]);
    expect(said).toEqual([
      [expect.stringMatching(/^acme-large is paused until .+\. Its other models still work\.$/)],
      [],
    ]);
  });

test("a failed reload marks the page stale while keeping the rows", async () => {
  jest.useFakeTimers();
  const page = await mount([reply(account("work-01")), hiccup]);
  const rootDiv = () => all(page.root, "div").find((d) => d.attributes.some((a) => a.name === "data-view"));
  expect(rootDiv()?.attributes.some((a) => a.name === "data-stale")).toBe(false);
  await advance(10_000);
  expect(rootDiv()?.attributes.some((a) => a.name === "data-stale")).toBe(true);
  expect(rowNames(page.root)).toEqual(["work-01"]);
});

test("privacy mode masks Import files…' lines: the file's name, core's reasons and a caught error", async () => {
  const replies: (Reply<unknown> | Error)[] = [
    { status: 409, error: { code: "conflict", message: "account claude-alice-smith-example-com exists" } },
    { status: 200, body: { imported: [], skipped: ["claude-alice-smith-example-com: no token"] } },
    new Error("reading claude-alice.smith@example.com.json failed"),
  ];
  const host = {
    call: async (): Promise<Reply<unknown>> => {
      const next = replies.shift();
      if (next instanceof Error) throw next;
      return next as Reply<unknown>;
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  } as unknown as Host;
  const kit = { host, api: api(host), unauthorized: () => {} } as unknown as Kit;
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={privacyMasks(true)}>
        <AuthImport />
      </PrivacyContext.Provider>
    </KitContext.Provider>,
  );
  const input = all(page.root, "input").find((n) => n.attributes.some((a) => a.value === "file"));
  if (!input) throw new Error("no file input");
  const file = (name: string) => new File(["{}"], name, { type: "application/json" });
  const big = new File([new Uint8Array((1 << 20) + 1)], "claude-alice.smith@example.com-big.json");
  Object.defineProperty(input, "files", {
    configurable: true,
    value: [
      big,
      file("claude-alice.smith@example.com.json"),
      file("claude-alice.smith@example.com.json"),
      file("claude-alice.smith@example.com.json"),
    ],
  });
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
  await settle();
  const lines = all(page.root, "li").map((n) => n.textContent);
  expect(lines).toHaveLength(4);
  for (const line of lines) expect(line).not.toMatch(/alice/);
  expect(lines[0]).toContain("is larger than 1 MB.");
  expect(lines[1]).toContain("Not added: account");
});

test("Check now on an account out of quota reads its quota again and says it checked", async () => {
  const until = new Date(Date.now() + 3_600_000).toISOString();
  const page = await mount([reply(account("x", { health: { state: "exhausted", until } }))]);
  expect(rows(page.root).map((n) => attr(n, "data-status"))).toEqual(["exhausted"]);
  expect(page.text()).not.toContain("Checked just now");
  const check = all(page.root, "button").find((n) => attr(n, "aria-label") === "Check now: x");
  if (!check) throw new Error("no Check now button");
  await click(check);
  expect(page.calls.some((c) => c.method === "GET" && c.path === "/accounts/x/quota")).toBe(true);
  expect(page.text()).toContain("Checked just now");
});

test("Select works in Cards: each card has its box, and the choice survives the theme switching to List", async () => {
  const page = await mount([reply(account("a"), account("b"), account("c"))], { listLayout: "cards" });
  expect(all(page.root, "li").filter((n) => attr(n, "data-part") === "account-card")).toHaveLength(3);
  await click(button(page.root, "Select"));
  await act(async () => {
    for (const name of ["a", "c"]) {
      const b = box(page.root, name);
      b.checked = true;
      b.dispatchEvent(new Event("change"));
    }
  });
  await settle();
  expect(page.text()).toContain("2 selected");
  const picked = all(page.root, "li").filter((n) => attr(n, "data-selected") !== undefined);
  expect(picked.map((n) => attr(n, "data-part"))).toEqual(["account-card", "account-card"]);
  await click(button(page.root, "Turn off"));
  expect(page.changes()).toEqual(["PATCH /accounts/a", "PATCH /accounts/c"]);
  await page.themeList("table");
  expect(all(page.root, "li").filter((n) => attr(n, "data-part") === "account-card")).toHaveLength(0);
  expect(page.text()).toContain("2 selected");
  expect(box(page.root, "a").checked).toBe(true);
  expect(box(page.root, "b").checked).toBe(false);
});

const fact = (root: FakeNode, words: string, count: number) => {
  const found = all(root, "button").find(
    (n) =>
      attr(n, "data-part") === "account-fact" && factWords(n) === words && factCount(n) === String(count),
  );
  if (!found) throw new Error(`no fact button ${words} ${count}`);
  return found;
};

test("a count in the facts line shows only those accounts, keeps it in the address, and a second click shows all", async () => {
  const page = await mount([
    reply(
      account("fine"),
      account("signed-out", { state: "reauth_required" }),
      account("gem", { extension: "pluxy/gemini" }),
      account("gem-closed", { extension: "pluxy/gemini", health: { state: "banned" } }),
    ),
  ]);
  expect(rowNames(page.root)).toHaveLength(4);
  const needs = fact(page.root, "Needs you", 2);
  expect(attr(needs, "aria-pressed")).toBe("false");
  await click(needs);
  expect(rowNames(page.root)).toEqual(["signed-out", "gem-closed"]);
  expect(headings(page.root)).toEqual(["Claude", "Gemini"]);
  expect(attr(fact(page.root, "Needs you", 2), "aria-pressed")).toBe("true");
  expect(place.replaced.at(-1)).toBe("#/accounts?show=needs");
  await click(fact(page.root, "Ready", 2));
  expect(rowNames(page.root)).toEqual(["fine", "gem"]);
  await click(fact(page.root, "Ready", 2));
  expect(rowNames(page.root)).toHaveLength(4);
  expect(place.replaced.at(-1)).toBe("#/accounts");
});

test("opened from Home's needs list, the page shows those that need you, and says so when none is left", async () => {
  place.hash = "#/accounts?show=needs";
  jest.useFakeTimers();
  const page = await mount([
    reply(account("fine"), account("signed-out", { state: "reauth_required" })),
    reply(account("fine"), account("signed-out")),
  ]);
  expect(rowNames(page.root)).toEqual(["signed-out"]);
  await advance(10_000);
  expect(rowNames(page.root)).toEqual([]);
  expect(factsText(page.root)).toBe("All 2 · Needs you 0 · Ready 2");
  expect(page.text()).toContain("No account is in this list now.");
  await click(button(page.root, "Show all accounts"));
  expect(rowNames(page.root)).toEqual(["fine", "signed-out"]);
});

test("Sort orders each group by name or puts what needs you first, and the address keeps the choice", async () => {
  const page = await mount([
    reply(
      account("b-first", { priority: 9 }),
      account("a-off", { disabled: true, priority: 5 }),
      account("c-out", { state: "reauth_required" }),
    ),
  ]);
  const attr = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
  const sort = all(page.root, "button").find((b) => attr(b, "role") === "combobox");
  if (!sort) throw new Error("no Sort");
  expect(attr(sort, "aria-label")).toBe("Sort");
  const pick = async (label: string) => {
    await click(sort);
    expect(attr(sort, "aria-expanded")).toBe("true");
    const option = all(page.root, "div").find((d) => attr(d, "role") === "option" && d.textContent === label);
    if (!option) throw new Error(`no option ${label}`);
    await click(option);
    expect(attr(sort, "aria-expanded")).toBe("false");
    expect(sort.textContent).toContain(label);
  };
  expect(sort.textContent).toContain("Order pluxy uses");
  expect(rowNames(page.root)).toEqual(["b-first", "c-out", "a-off"]);
  await pick("Name");
  expect(rowNames(page.root)).toEqual(["a-off", "b-first", "c-out"]);
  expect(place.replaced.at(-1)).toBe("#/accounts?sort=name");
  await pick("Needs you first");
  expect(rowNames(page.root)).toEqual(["c-out", "b-first", "a-off"]);
  await pick("Order pluxy uses");
  expect(rowNames(page.root)).toEqual(["b-first", "c-out", "a-off"]);
  expect(place.replaced.at(-1)).toBe("#/accounts");
});

test("an account lent by your home is marked From your home in its row; the others are not", async () => {
  const page = await mount([reply(account("own"), account("lent", { source: "home" }))]);
  const marked = rows(page.root).filter((r) => r.textContent.includes("From your home"));
  expect(marked).toHaveLength(1);
  expect(marked[0]?.textContent).toContain("lent");
});

const EARLIER_MOVE = "2026-12-01T10:00:00Z";

test("an account with a move pending says it is not refreshed until your home confirms; the others do not", async () => {
  const page = await mount([
    reply(account("own"), account("moving", { moving: { home: "0".repeat(32), since: EARLIER_MOVE } })),
  ]);
  const marked = rows(page.root).filter((r) => r.textContent.includes("not refreshed until it confirms"));
  expect(marked).toHaveLength(1);
  expect(marked[0]?.textContent).toContain("moving");
});

test("an API key with a move pending says it waits for your home, not that it is not refreshed", async () => {
  const page = await mount([
    reply(account("key", { kind: "api_key", moving: { home: "0".repeat(32), since: EARLIER_MOVE } })),
  ]);
  const text = rows(page.root)[0]?.textContent ?? "";
  expect(text).toContain("Moving to your home: waiting for it to confirm");
  expect(text).not.toMatch(/refresh/i);
});

const pickFrom = async (root: FakeNode, name: string, item: string) => {
  const more = all(root, "button").find((b) => attr(b, "aria-label") === `More for ${name}`);
  if (!more) throw new Error(`no menu for ${name}`);
  await click(more);
  const found = all(root, "button").find((b) => attr(b, "role") === "menuitem" && b.textContent === item);
  if (!found) throw new Error(`no ${item} for ${name}`);
  await click(found);
};

test("safe mode pauses providers without offering to install them", async () => {
  const accounts = reply(account("a"), account("b"), account("off", { disabled: true }));
  const status = { status: 200, body: { extensions: [], safe_mode: true } };
  const page = await mount([accounts], { status: [status] });
  expect(rows(page.root).map((r) => state(r)?.textContent)).toEqual([
    "Paused in safe mode",
    "Paused in safe mode",
    "Turned off",
  ]);
  expect(page.text()).toContain("without -safe-mode");
  expect(page.text()).not.toContain("Install Claude");
  expect(page.text()).not.toContain("Not installed");
});

test("accounts whose service is not installed share one message and one button, and their rows repeat neither", async () => {
  const health = { state: "no_provider", action: "install_extension" } as Account["health"];
  const page = await mount([
    reply(account("a", { health }), account("b", { health }), account("c", { health })),
  ]);
  const text = page.text();
  expect(text.split("This computer does not have Claude")).toHaveLength(2);
  expect(all(page.root, "button").filter((b) => b.textContent === "Install Claude")).toHaveLength(1);
  expect(rows(page.root).map((r) => state(r)?.textContent)).toEqual([
    "Not installed",
    "Not installed",
    "Not installed",
  ]);
  await click(button(page.root, "Install Claude"));
  expect(page.changes()).toHaveLength(1);
});

test("the only account can get its first tag from the row menu", async () => {
  const page = await mount([reply(account("main"))]);
  await pickFrom(page.root, "main", "Tags…");
  expect(page.text()).toContain("Tag one account");
  expect(page.changes()).toEqual([]);
});

test("a row's menu puts the account first without opening it", async () => {
  const page = await mount([
    reply(account("a", { priority: 5 }), account("b", { priority: 5 }), account("c", { priority: 1 })),
  ]);
  await pickFrom(page.root, "c", "Use first");
  const patch = page.calls.find((c) => c.method === "PATCH");
  expect(patch?.path).toBe("/accounts/c");
  expect(patch?.body).toEqual({ priority: 6 });
});

test("the pause menu and Remove show how many computers would have no other account from home", async () => {
  const page = await mount([reply(account("main"), account("backup", { only_for: ["codex"] }))], {
    get: {
      "/devices": {
        accounts: [
          { id: "main", lent: true },
          { id: "backup", lent: true },
          { id: "expired", lent: false },
        ],
        devices: [
          { id: "a", name: "Laptop", limited_to: ["main", "expired"], online: false },
          { id: "b", name: "Desk", online: true },
          { id: "c", name: "Studio", limited_to: [], online: true },
          { id: "d", name: "Old", held_back: { accounts: 1 }, online: true },
          {
            id: "e",
            name: "Restricted only",
            limited_to: ["backup"],
            held_back: { accounts: 1 },
            online: true,
          },
        ],
      },
    },
  });
  const reads = () => page.calls.filter((c) => c.path === "/devices").length;
  const open = async (label: string) => {
    const trigger = all(page.root, "button").find((b) => attr(b, "aria-label") === label);
    if (!trigger) throw new Error(label);
    await click(trigger);
  };
  expect(reads()).toBe(0);
  await open("Turn off main");
  const warning =
    "2 computers have no other account from home. Offline computers may keep access until they reconnect or it expires.";
  expect(page.text()).toContain(warning);
  expect(reads()).toBe(1);
  await open("Turn off main");
  await open("More for backup");
  expect(page.text()).not.toContain("other account from home.");
  await open("More for backup");
  await open("More for main");
  expect(page.text()).toContain(warning);
  await click(button(page.root, "Remove…"));
  expect(page.text()).toContain("Remove main?");
  expect(page.text()).toContain(warning);
  expect(page.changes()).toEqual([]);
});

test("a batch counts each computer once, even with local sign-ins, and ignores unshared accounts", async () => {
  const page = await mount([reply(account("one"), account("two"))], {
    get: {
      "/devices": {
        accounts: [
          { id: "one", lent: true },
          { id: "two", lent: true },
        ],
        devices: [
          { id: "a", name: "Desk", online: true, status: { accounts: [{ id: "local", source: "login" }] } },
          { id: "b", name: "Travel", limited_to: ["one"], online: true },
          { id: "c", name: "Spare", limited_to: ["other"], online: false },
        ],
      },
    },
  });
  await click(button(page.root, "Select"));
  await click(button(page.root, "Select all"));
  expect(page.text()).toContain("2 computers have no other account from home.");
  expect(page.text()).not.toContain("Offline computers");
  await click(button(page.root, "Remove…"));
  expect(page.text().split("2 computers have no other account from home.")).toHaveLength(2);
  expect(page.changes()).toEqual([]);
});

test("Turn on skips missing and replaced pauses, and still works without revision support", async () => {
  const old = account("older", { disabled: true });
  const kept = account("kept", { disabled: true, pause_revision: "original" });
  const replaced = account("replaced", { disabled: true, pause_revision: "first" });
  const gone = account("gone", { disabled: true, pause_revision: "gone" });
  const page = await mount([
    reply(kept, gone, old, replaced),
    reply(kept, old, { ...replaced, pause_revision: "second" }),
  ]);
  await click(button(page.root, "Select"));
  await click(button(page.root, "Select all"));
  const bar = all(page.root, "div").find((n) => attr(n, "data-part") === "batch");
  if (!bar) throw new Error("missing batch toolbar");
  await click(button(bar, "Turn on"));
  const changed = page.calls.filter((c) => c.method === "PATCH");
  expect(changed).toHaveLength(2);
  expect(changed.find((c) => c.path === "/accounts/kept")?.body).toEqual({
    disabled: false,
    pause_revision: "original",
  });
  expect(changed.find((c) => c.path === "/accounts/older")?.body).toEqual({ disabled: false });
});

for (const open of [false, true]) {
  test(`a pause menu ${open ? "left open across" : "opened after"} midnight offers the next midnight`, async () => {
    const midnight = new Date(2026, 10, 12);
    setSystemTime(midnight.getTime() - 1_000);
    try {
      const page = await mount([reply(account("a"), account("b", { pause_revision: "shown" }))]);
      if (open) {
        const trigger = all(page.root, "button").find((b) => attr(b, "aria-label") === "Turn off b");
        if (!trigger) throw new Error("no Turn off b");
        await click(trigger);
      }
      setSystemTime(midnight.getTime() + 1_000);
      if (open) await click(button(page.root, "Until tomorrow"));
      else await pickFrom(page.root, "b", "Turn off until tomorrow");
      const change = page.calls.find((c) => c.method === "PATCH");
      expect(change?.path).toBe("/accounts/b");
      expect(change?.body).toEqual({
        disabled: true,
        disabled_until: new Date(2026, 10, 13).toISOString(),
        pause_revision: "shown",
      });
    } finally {
      setSystemTime();
    }
  });
}

test("a row turns its account off, and Remove asks about that account alone", async () => {
  const page = await mount([reply(account("a"), account("b"))]);
  const off = all(page.root, "button").find((b) => attr(b, "aria-label") === "Turn off b");
  if (!off) throw new Error("no Turn off b");
  await click(off);
  const pick = async (label: string) =>
    click(
      all(page.root, "button").find(
        (b) => attr(b, "role") === "menuitem" && b.textContent === label,
      ) as FakeNode,
    );
  await pick("Until tomorrow");
  expect(page.changes()).toEqual(["PATCH /accounts/b"]);
  const body = page.calls.find((c) => c.method === "PATCH")?.body as { disabled_until: string };
  const back = new Date(body.disabled_until);
  expect([back > new Date(), back.getHours(), back.getMinutes()]).toEqual([true, 0, 0]);
  await pickFrom(page.root, "a", "Remove…");
  expect(page.text()).toContain("Remove a?");
  await click(button(page.root, "Remove"));
  expect(page.changes()).toEqual(["PATCH /accounts/b", "DELETE /accounts/a"]);
});

test("Test all shows a plain result on every row it asked, and leaves out those that are off", async () => {
  const page = await mount([
    reply(
      account("a", { extension: "pluxy/gemini", kind: "api_key" }),
      account("b", { extension: "pluxy/gemini", kind: "api_key" }),
      account("c", { extension: "pluxy/gemini", kind: "api_key", disabled: true }),
    ),
  ]);
  await click(button(page.root, "Test all"));
  await settle();
  expect(page.changes().sort()).toEqual(["POST /accounts/a/test", "POST /accounts/b/test"]);
  expect(page.text().split("pluxy sent back no result. Test it again.")).toHaveLength(3);
});

test("testing a filtered list sends no requests to hidden accounts", async () => {
  const page = await mount([
    reply(
      ...["work1", "work2", "home", "a", "b", "c", "d"].map((id) =>
        account(id, { extension: "pluxy/gemini", kind: "api_key" }),
      ),
    ),
  ]);
  const input = search(page.root);
  if (!input) throw new Error("missing search");
  await type(input, "work");
  expect(rowNames(page.root)).toEqual(["work1", "work2"]);
  await click(button(page.root, "Test shown"));
  await settle();
  expect(page.changes().sort()).toEqual(["POST /accounts/work1/test", "POST /accounts/work2/test"]);
});

test("Oldest quota first uses the time core read each quota, not when the page opened", async () => {
  place.hash = "#/accounts?sort=oldest";
  const reading = (minutes: number) => ({
    fetched_at: new Date(Date.now() - minutes * 60_000).toISOString(),
    quota: { limits: [{ id: "5h", window_seconds: 18000, used_percent: 75 }] },
  });
  const page = await mount(
    [
      reply(
        account("newer", { priority: 10 }),
        account("older"),
        account("none", { no_quota: "unsupported" }),
      ),
    ],
    {
      get: {
        "/accounts/newer/quota?max_age=120s": reading(1),
        "/accounts/older/quota?max_age=120s": reading(7),
      },
    },
  );
  expect(rowNames(page.root)).toEqual(["older", "newer", "none"]);
  expect(rows(page.root)[0]?.textContent).toContain("Read 7m ago");
  expect(rows(page.root)[2]?.textContent).not.toContain("Check quota");
});

test("Least quota left compares each account's lowest window and puts unknown limits last", async () => {
  place.hash = "#/accounts?sort=least";
  const reading = (short: number, week: number) => ({
    fetched_at: new Date().toISOString(),
    quota: {
      limits: [
        { id: "5h", window_seconds: 18000, used_percent: short },
        { id: "week", window_seconds: 604800, used_percent: week },
      ],
    },
  });
  const page = await mount(
    [reply(account("new", { priority: 10 }), account("low"), account("none", { no_quota: "unsupported" }))],
    {
      get: {
        "/accounts/new/quota?max_age=120s": reading(70, 25),
        "/accounts/low/quota?max_age=120s": reading(20, 99),
      },
    },
  );
  expect(rowNames(page.root)).toEqual(["low", "new", "none"]);
});

async function sharedAccounts(stale?: Promise<Reply<unknown>>) {
  jest.useFakeTimers();
  let id = "travel";
  let send: ((event: CoreEvent) => void) | undefined;
  const list = () => reply(account(id, { source: "home", kind: "oauth" }));
  const replies: (Reply<unknown> | Promise<Reply<unknown>>)[] = [list()];
  const page = await mount(replies, {
    events(_types, on) {
      send = on;
      return () => {};
    },
    quota(path) {
      if (stale && !path.includes(`/${id}/`)) return stale;
      return path.includes(`/${id}/`)
        ? {
            status: 200,
            body: {
              fetched_at: new Date().toISOString(),
              quota: { limits: [{ id: "5h", window_seconds: 18000, used_percent: 40 }] },
            },
          }
        : { status: 404, error: { code: "not_found", message: "missing" } };
    },
  });
  const emit = async (type: string, data: unknown = {}) => {
    await act(async () => send?.({ id: 1, type, at: new Date().toISOString(), data }));
    await settle();
  };
  await emit("ready");
  await advance(1_000);
  expect(rowNames(page.root)).toEqual(["travel"]);
  page.calls.length = 0;
  id = "studio";
  replies[0] = list();
  return { ...page, emit, replies, list };
}

for (const reconnect of [true, false]) {
  test(`Accounts replaces the old home selection once ${reconnect ? "on reconnect" : "while online"}`, async () => {
    const page = await sharedAccounts();
    if (reconnect) {
      await page.emit("link.changed");
      await page.emit("link.changed");
    }
    await page.emit("account.changed", { id: "travel", old_state: "ok", state: "none" });
    await page.emit("account.changed", { id: "studio", old_state: "none", state: "ok" });
    await advance(1_000);
    expect(rowNames(page.root)).toEqual(["studio"]);
    await advance(10_000);
    expect(page.calls.filter((c) => c.path === "/accounts")).toHaveLength(1);
  });
}

test("a refresh after home switches accounts leaves no stale quota warning", async () => {
  const page = await sharedAccounts();
  await click(button(page.root, "Refresh"));
  await advance(1_000);
  expect(rowNames(page.root)).toEqual(["studio"]);
  expect(page.text()).toContain("Page refreshed");
  expect(page.calls.some((c) => c.path.startsWith("/accounts/travel/quota"))).toBe(false);
});

for (const oldQuotaFirst of [true, false]) {
  test(`a removed account's quota failure is cleared when it arrives ${oldQuotaFirst ? "before" : "after"} the delayed list`, async () => {
    const stale = Promise.withResolvers<Reply<unknown>>();
    const page = await sharedAccounts(stale.promise);
    const slow = Promise.withResolvers<Reply<unknown>>();
    page.replies[0] = slow.promise;
    await click(button(page.root, "Refresh"));
    await advance(1_500);
    expect(page.calls.some((c) => c.path.startsWith("/accounts/travel/quota"))).toBe(true);
    const removed = { status: 404, error: { code: "not_found", message: "missing" } };
    if (oldQuotaFirst) {
      stale.resolve(removed);
      await settle();
    }
    slow.resolve(page.list());
    await settle();
    expect(rowNames(page.root)).toEqual(["studio"]);
    if (!oldQuotaFirst) {
      stale.resolve(removed);
      await settle();
    }
    expect(page.text()).not.toContain("Could not refresh quota");
  });
}
