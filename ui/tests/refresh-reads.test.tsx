import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { type Account, api } from "../kit/api";
import type { Host, Method, Reply } from "../kit/host";
import { ConfigPage } from "../kit/pages/config";
import { LogsPage } from "../kit/pages/logs";
import { useToolsState } from "../kit/pages/tools";
import { useTurns } from "../kit/pages/turns";
import { UsagePage } from "../kit/pages/usage";
import {
  forgetWindows,
  PROVIDER_LATE_IN_A_ROW,
  quotaMiss,
  useWindows,
  WINDOWS_AT_ONCE,
  WINDOWS_PER_VIEW,
  WINDOWS_WAIT_MS,
  type Windows,
} from "../kit/parts/hooks";
import {
  createNewestRead,
  createRefreshHub,
  REFRESH_WAIT_MS,
  RefreshContext,
  type RefreshHub,
  usePageRefresh,
  useRefreshSource,
} from "../kit/refresh";
import { type Kit, KitContext, useLoad } from "../kit/ui";
import { all, mountIn, restoreDom, settle } from "./fakeDom";

const unmounts: (() => Promise<void>)[] = [];
beforeEach(() => {
  forgetWindows();
  Object.defineProperty(globalThis, "location", {
    configurable: true,
    writable: true,
    value: { hash: "#/settings/config-file", href: "http://panel/#/settings/config-file" },
  });
});
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
});

type Answer = (
  path: string,
  method: Method,
  signal?: AbortSignal,
) => Reply<unknown> | Promise<Reply<unknown>>;

const down: Reply<unknown> = { status: 500, error: { code: "internal", message: "down" } };

async function mountPage(answer: Answer, page: ComponentChildren) {
  const calls: string[] = [];
  const host = {
    call: async (method: Method, path: string, _body?: unknown, opts?: { signal?: AbortSignal }) => {
      calls.push(path);
      return answer(path, method, opts?.signal);
    },
  } as unknown as Host;
  const hub = createRefreshHub();
  const kit = { api: api(host), host, unauthorized: () => {} } as unknown as Kit;
  const m = await mountIn(
    <KitContext.Provider value={kit}>
      <RefreshContext.Provider value={hub}>{page}</RefreshContext.Provider>
    </KitContext.Provider>,
  );
  unmounts.push(m.unmount);
  const phase = () => {
    const state = hub.state();
    return state.offered ? state.phase : "none";
  };
  const refresh = async () => {
    await act(async () => void hub.refresh());
    await settle();
  };
  return { ...m, hub, calls, phase, refresh };
}

const accounts = (count: number): Account[] =>
  Array.from(
    { length: count },
    (_, i) => ({ id: `a${i}`, extension: "pluxy/claude", kind: "oauth" }) as Account,
  );

const quota = (used: number, fetchedAt = new Date().toISOString()): Reply<unknown> => ({
  status: 200,
  body: {
    quota: { limits: [{ id: "five", window_seconds: 18000, used_percent: used }] },
    fetched_at: fetchedAt,
  },
});

function windowsPage(list: Account[]) {
  let seen = new Map<string, Windows>();
  const Probe = () => {
    usePageRefresh();
    seen = useWindows(list);
    return <p>{seen.size}</p>;
  };
  return {
    page: <Probe />,
    window: (id: string) => seen.get(id),
    used: (id: string) => seen.get(id)?.limits[0]?.used_percent,
  };
}

test("Refresh reads the quota of every account, past the ones a page reads by itself", async () => {
  const list = accounts(WINDOWS_PER_VIEW + 16);
  const last = `a${list.length - 1}`;
  let used = 10;
  const probe = windowsPage(list);
  const page = await mountPage(() => quota(used), probe.page);
  await settle();
  expect(page.calls).toHaveLength(WINDOWS_PER_VIEW);
  expect(probe.used(last)).toBeUndefined();
  page.calls.length = 0;
  used = 60;
  await page.refresh();
  while (page.phase() === "running") await settle();
  expect(new Set(page.calls).size).toBe(list.length);
  expect(page.calls).toHaveLength(list.length);
  expect(page.phase()).toBe("done");
  expect(list.map((a) => probe.used(a.id))).toEqual(list.map(() => 60));
});

test("Refresh of many accounts goes on while they answer, though all together take longer than one may", async () => {
  jest.useFakeTimers();
  let slow = false;
  const probe = windowsPage(accounts(30));
  const page = await mountPage(
    () => (slow ? new Promise((done) => setTimeout(() => done(quota(60)), 4_000)) : quota(10)),
    probe.page,
  );
  slow = true;
  await page.refresh();
  for (let waited = 0; waited < 36_000; waited += 4_000) {
    await act(async () => void jest.advanceTimersByTime(4_000));
    await settle();
  }
  expect(36_000).toBeGreaterThan(REFRESH_WAIT_MS);
  expect(page.phase()).toBe("running");
  await act(async () => void jest.advanceTimersByTime(4_000));
  await settle();
  expect(page.phase()).toBe("done");
});

test("Refresh waits for a quota read that was already on its way, and fails when that fails", async () => {
  const slow = Promise.withResolvers<Reply<unknown>>();
  const probe = windowsPage(accounts(1));
  const page = await mountPage(() => slow.promise, probe.page);
  await page.refresh();
  expect(page.calls).toHaveLength(1);
  expect(page.phase()).toBe("running");
  slow.resolve(down);
  await settle();
  expect(page.phase()).toBe("failed");
});

const unreadOf = (hub: RefreshHub) => {
  const state = hub.state();
  return state.offered ? state.unread.map((u) => [u.what, u.account?.id].filter(Boolean).join(" ")) : [];
};

test("a quota read that fails keeps its numbers, says when they are from, and names its account", async () => {
  const list = accounts(3);
  const probe = windowsPage(list);
  let fetchedAt = "2025-07-10T09:15:00.000Z";
  let broken = false;
  const page = await mountPage(
    (path) => (broken && path.includes("/a1/") ? down : quota(10, fetchedAt)),
    probe.page,
  );
  await settle();
  broken = true;
  await page.refresh();
  expect(unreadOf(page.hub)).toEqual(["quota a1"]);
  expect(quotaMiss(probe.window("a1"))).toEqual({ readAt: Date.parse(fetchedAt), error: "down" });
  expect(probe.used("a1")).toBe(10);
  expect(list.map((a) => quotaMiss(probe.window(a.id)) !== undefined)).toEqual([false, true, false]);
  broken = false;
  await page.refresh();
  expect(unreadOf(page.hub)).toEqual(["quota a1"]);
  expect(quotaMiss(probe.window("a1"))?.readAt).toBe(Date.parse(fetchedAt));
  fetchedAt = "2025-07-10T09:16:00.000Z";
  await page.refresh();
  expect(unreadOf(page.hub)).toEqual([]);
  expect(quotaMiss(probe.window("a1"))).toBeUndefined();
});

const idOf = (path: string) => /accounts\/(\w+)\/quota/.exec(path)?.[1];

async function hangingPage(list: Account[], stops = true) {
  jest.useFakeTimers();
  const hung = new Set<string>();
  const probe = windowsPage(list);
  const open = { now: 0, most: 0 };
  const page = await mountPage((path, _method, signal) => {
    const id = idOf(path);
    if (!hung.has(id ?? "pluxy")) return id ? quota(60) : { status: 200, body: {} };
    open.most = Math.max(open.most, ++open.now);
    return new Promise((_, stopped) => {
      if (!stops) return;
      signal?.addEventListener("abort", () => {
        open.now--;
        stopped(new Error("aborted"));
      });
    });
  }, probe.page);
  await settle();
  page.calls.length = 0;
  const pass = async (ms: number) => {
    await act(async () => void jest.advanceTimersByTime(ms));
    for (let i = 0; i < 5; i++) await settle();
  };
  const marked = () => list.filter((a) => quotaMiss(probe.window(a.id))).map((a) => a.id);
  const asked = () => page.calls.map(idOf).filter((id) => id !== undefined);
  return { page, hung, pass, marked, asked, open };
}

test("when pluxy answers nothing at all, Refresh stops, and every account not read is named and marked", async () => {
  const list = accounts(8);
  const { page, hung, pass, marked, asked } = await hangingPage(list);
  for (const id of ["pluxy", ...list.map((a) => a.id)]) hung.add(id);
  await page.refresh();
  await pass(WINDOWS_WAIT_MS);
  expect(page.phase()).toBe("running");
  await pass(REFRESH_WAIT_MS - WINDOWS_WAIT_MS - 1);
  expect(page.phase()).toBe("failed");
  expect(asked()).toHaveLength(WINDOWS_AT_ONCE);
  expect(page.calls).toHaveLength(WINDOWS_AT_ONCE + 1);
  expect(unreadOf(page.hub).sort()).toEqual(list.map((a) => `quota ${a.id}`));
  expect(marked()).toHaveLength(list.length);
  hung.clear();
  await page.refresh();
  await pass(0);
  expect(page.phase()).toBe("done");
});

test("accounts that never answer do not keep Refresh from the others, and are asked last the next time", async () => {
  const list = accounts(14);
  const first = ["a0", "a1", "a2"];
  const { page, hung, pass, marked, asked, open } = await hangingPage(list);
  for (const id of first) hung.add(id);
  await page.refresh();
  await pass(WINDOWS_WAIT_MS);
  expect(page.phase()).toBe("failed");
  expect(asked()).toEqual(list.map((a) => a.id));
  expect(marked()).toEqual(first);
  expect(unreadOf(page.hub)).toEqual(first.map((id) => `quota ${id}`));
  page.calls.length = 0;
  await page.refresh();
  await pass(WINDOWS_WAIT_MS);
  expect(asked().slice(-3)).toEqual(first);
  expect(asked()).toHaveLength(list.length);
  expect(open.most).toBe(WINDOWS_AT_ONCE);
  hung.clear();
  await page.refresh();
  await pass(0);
  expect(page.phase()).toBe("done");
  expect(marked()).toEqual([]);
});

test("a host that cannot stop a request is not sent another for an account whose first is still out", async () => {
  const list = accounts(8);
  const { page, hung, pass, asked, open } = await hangingPage(list, false);
  hung.add("a0");
  for (let i = 0; i < 3; i++) {
    await page.refresh();
    await pass(WINDOWS_WAIT_MS);
    expect(page.phase()).toBe("failed");
  }
  expect(asked().filter((id) => id === "a0")).toHaveLength(1);
  expect(open.most).toBe(1);
});

test("one provider that never answers is given up after a few accounts, and the other is read", async () => {
  const list = accounts(60).map((a, i) => (i < 50 ? a : { ...a, extension: "pluxy/codex" }));
  const { page, hung, pass, marked, asked } = await hangingPage(list);
  for (const a of list.slice(0, 50)) hung.add(a.id);
  await page.refresh();
  for (let i = 0; i < 3; i++) await pass(WINDOWS_WAIT_MS);
  expect(page.phase()).toBe("failed");
  const late = asked().filter((id) => hung.has(id));
  expect(late.length).toBeLessThan(PROVIDER_LATE_IN_A_ROW + WINDOWS_AT_ONCE);
  expect(marked()).toEqual(list.slice(0, 50).map((a) => a.id));
  expect(asked().filter((id) => !hung.has(id))).toHaveLength(10);
});

test("when pluxy is gone, Refresh does not ask for the quota of every account", async () => {
  const list = accounts(20);
  const probe = windowsPage(list);
  let gone = false;
  const page = await mountPage(() => (gone ? { status: 0 } : quota(10)), probe.page);
  await settle();
  page.calls.length = 0;
  gone = true;
  await page.refresh();
  expect(page.calls.length).toBeLessThan(2 * WINDOWS_AT_ONCE);
  expect(unreadOf(page.hub)).toHaveLength(list.length);
});

test("what Refresh could not read is no longer named once the page reads it by itself", async () => {
  let reply = down;
  let reload = () => {};
  const Probe = () => {
    usePageRefresh();
    const status = useLoad("status", async () => reply);
    useLoad("keys", async () => down);
    reload = status.reload;
    return null;
  };
  const page = await mountPage(() => down, <Probe />);
  await page.refresh();
  expect(unreadOf(page.hub)).toEqual(["status", "keys"]);
  reply = { status: 200, body: {} };
  await act(async () => reload());
  await settle();
  expect(unreadOf(page.hub)).toEqual(["keys"]);
  expect(page.phase()).toBe("failed");
});

test("an answer to an earlier read does not count as the Refresh asked for after it", async () => {
  const first = Promise.withResolvers<Reply<unknown>>();
  let asked = 0;
  const Probe = () => {
    usePageRefresh();
    const load = useLoad(
      "status",
      async (): Promise<Reply<unknown>> => (asked++ === 0 ? first.promise : down),
    );
    return <p>{load.phase}</p>;
  };
  const page = await mountPage(() => down, <Probe />);
  await act(async () => {
    first.resolve({ status: 200, body: {} });
    await page.refresh();
  });
  await settle();
  expect(asked).toBe(2);
  expect(page.phase()).toBe("failed");
});

test("a log read on its way does not stand in for the Refresh, whose own read fails", async () => {
  const first = Promise.withResolvers<Reply<unknown>>();
  let asked = 0;
  const page = await mountPage(
    (path) => {
      if (!path.startsWith("/logs")) return { status: 200, body: { accounts: [] } };
      return asked++ === 0 ? first.promise : down;
    },
    <LogsPage />,
  );
  await page.refresh();
  expect(page.phase()).toBe("running");
  await act(async () =>
    first.resolve({ status: 200, body: { lines: [], "line-count": 0, "latest-timestamp": 1 } }),
  );
  await settle();
  expect(asked).toBe(2);
  expect(page.phase()).toBe("failed");
});

const plan = (model: string) => ({
  model,
  strategy: "round-robin",
  order: [{ id: "a0", account: "a0", provider: "pluxy/claude", model, priority: 0, pick: "first" }],
  left_out: [],
});

const usedModels = (name: string) =>
  [{ name, success_count: 1, total_requests: 1 }] as unknown as Parameters<typeof useTurns>[0];

test("the turn order is read by Refresh, and stays when pluxy does not answer", async () => {
  let route: Reply<unknown> = { status: 200, body: plan("sonnet") };
  let turns = 0;
  const models = usedModels("sonnet");
  const list = accounts(1);
  const Probe = () => {
    usePageRefresh();
    turns = useTurns(models, list).size;
    return null;
  };
  const page = await mountPage(() => route, <Probe />);
  expect(turns).toBe(1);
  route = down;
  await page.refresh();
  expect(page.phase()).toBe("failed");
  expect(turns).toBe(1);
});

test("a model no account serves any more leaves the turn order without failing the Refresh", async () => {
  let route: Reply<unknown> = { status: 200, body: plan("sonnet") };
  let turns = 0;
  const models = usedModels("sonnet");
  const list = accounts(1);
  const Probe = () => {
    usePageRefresh();
    turns = useTurns(models, list).size;
    return null;
  };
  const page = await mountPage(() => route, <Probe />);
  expect(turns).toBe(1);
  route = { status: 404, error: { code: "model_not_found", message: "no such model" } };
  await page.refresh();
  expect(page.phase()).toBe("done");
  expect(turns).toBe(0);
});

const leaving: [string, () => ComponentChildren][] = [
  [
    "the turn order",
    () => {
      const models = usedModels("sonnet");
      const list = accounts(1);
      const Probe = () => {
        useTurns(models, list);
        return null;
      };
      return <Probe />;
    },
  ],
  ["the usage", () => <UsagePage />],
];
for (const [what, probe] of leaving)
  test(`leaving a page while it reads ${what} throws nothing`, async () => {
    const thrown: unknown[] = [];
    const note = (reason: unknown) => thrown.push(reason);
    process.on("unhandledRejection", note);
    const slow = Promise.withResolvers<Reply<unknown>>();
    const page = await mountPage(() => slow.promise, probe());
    expect(page.calls.length).toBeGreaterThan(0);
    await page.unmount();
    unmounts.pop();
    slow.resolve(down);
    await new Promise((done) => setTimeout(done));
    process.off("unhandledRejection", note);
    expect(thrown).toEqual([]);
  });

test("a read that a newer one replaced ends as the newer one does", async () => {
  const newest = createNewestRead();
  const [first, second] = [Promise.withResolvers<void>(), Promise.withResolvers<void>()];
  const read = (done: Promise<void>, ok: boolean) => async (isNewest: () => boolean) => {
    await done;
    return isNewest() && ok;
  };
  const old = newest.start(read(first.promise, true));
  const next = newest.start(read(second.promise, false));
  first.resolve();
  second.resolve();
  expect(await Promise.all([old, next])).toEqual([false, false]);
  const left = newest.start(read(Promise.resolve(), true));
  newest.drop();
  expect(await left).toBe(true);
  const dropped = newest.start(read(Promise.resolve(), true));
  newest.drop();
  const after = newest.start(read(Promise.resolve(), false));
  expect(await Promise.all([dropped, after])).toEqual([false, false]);
});

const file = (content: string): Reply<unknown> => ({
  status: 200,
  body: { path: "/home/me/config.json", format: "json", content, hash: content },
});
const status: Reply<unknown> = {
  status: 200,
  body: { desired: { revision: 1 }, active: { revision: 1 }, extensions: [] },
};

async function configPage(config: () => Reply<unknown> | Promise<Reply<unknown>>, state = () => status) {
  const page = await mountPage(
    (path) => {
      if (path === "/config") return config();
      if (path === "/status") return state();
      return { status: 200, body: { entries: [], accounts: [] } };
    },
    <ConfigPage />,
  );
  const editor = () => all(page.root, "textarea")[0];
  const type = async (text: string) => {
    const box = editor();
    if (!box) throw new Error("no editor");
    await act(async () => {
      Object.assign(box, { value: text });
      box.dispatchEvent(new Event("input"));
    });
  };
  const text = () => (editor() as unknown as { value: string }).value;
  return { ...page, type, text };
}

test("edits typed into the config file while Refresh reads it stay", async () => {
  const slow = Promise.withResolvers<Reply<unknown>>();
  let reads = 0;
  const page = await configPage(() => (reads++ === 0 ? file("{}\n") : slow.promise));
  await page.refresh();
  expect(page.phase()).toBe("running");
  await page.type('{ "mine": 1 }\n');
  slow.resolve(file('{ "theirs": 1 }\n'));
  await settle();
  expect(page.text()).toBe('{ "mine": 1 }\n');
  expect(page.phase()).toBe("failed");
});

test("Refresh of the config file fails when pluxy does not say whether the file is in use", async () => {
  let state = status;
  const page = await configPage(
    () => file("{}\n"),
    () => state,
  );
  state = down;
  await page.refresh();
  expect(page.phase()).toBe("failed");
});

test("a look for coding tools that just started is the one Refresh waits for", async () => {
  const slow = Promise.withResolvers<Reply<unknown>>();
  let scanned: string | undefined;
  const Probe = () => {
    usePageRefresh();
    const tools = useToolsState();
    useRefreshSource("setup", async () => (await tools.rescan()) !== undefined);
    return null;
  };
  const page = await mountPage(
    (path) => {
      if (path === "/setup/scan") return slow.promise;
      if (path === "/setup")
        return { status: 200, body: { scanning: false, scanned_at: scanned, found: { clients: [] } } };
      return { status: 200, body: { accounts: [] } };
    },
    <Probe />,
  );
  await page.refresh();
  expect(page.phase()).toBe("running");
  scanned = "2026-12-25T00:00:00Z";
  slow.resolve({ status: 200, body: {} });
  for (let i = 0; i < 6; i++) await settle();
  expect(page.calls.filter((path) => path === "/setup/scan")).toHaveLength(1);
  expect(page.phase()).toBe("done");
});
