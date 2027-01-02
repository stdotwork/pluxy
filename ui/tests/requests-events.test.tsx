import { afterEach, beforeEach, expect, jest, setSystemTime, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Host, Method, Reply } from "../kit/host";
import { traceLogAddress } from "../kit/nav";
import { RequestsPage } from "../kit/pages/requests";
import { RUNNING_SETTLE_MS, useRunning } from "../kit/pages/requestsLive";
import { UsagePage } from "../kit/pages/usage";
import { PrivacyContext, PrivacyState, privacyMasks } from "../kit/privacy";
import { Shell } from "../kit/shell";
import { type Kit, KitContext, useKit } from "../kit/ui";
import { all, button, mountIn, restoreDom, settle } from "./fakeDom";
import { RefreshFrame } from "./refreshFrame";

const globals = ["location", "history"] as const;
const originals = globals.map((name) => [name, Object.getOwnPropertyDescriptor(globalThis, name)] as const);

beforeEach(() => {
  const place = { location: { hash: "#/requests" }, history: { state: null, replaceState() {} } };
  for (const name of globals)
    Object.defineProperty(globalThis, name, { configurable: true, value: place[name] });
});
afterEach(() => {
  for (const [name, original] of originals) {
    if (original) Object.defineProperty(globalThis, name, original);
    else Reflect.deleteProperty(globalThis, name);
  }
  restoreDom();
  if (jest.isFakeTimers()) {
    setSystemTime();
    jest.useRealTimers();
  }
});

const FOLLOWED = ["/client-keys", "/settings"];

type Answer = Reply<unknown>;
const ok = (body: unknown): Answer => ({ status: 200, body });

async function mountWith(
  tree: ComponentChildren,
  answers: (path: string) => Answer | Promise<Answer>,
  privacy = false,
  address?: string,
) {
  const reads: string[] = [];
  let send: (type: string, data?: unknown) => void = () => {};
  const host = {
    address,
    call: async (_method: Method, path: string) => {
      reads.push(path);
      return answers(path);
    },
    events: (_types: readonly string[], on: (event: CoreEvent) => void) => {
      send = (type, data) => on({ id: 1, type, at: "2026-12-01T10:00:00Z", data });
      return () => {};
    },
    signedIn: () => true,
    prefs: { get: () => null, set() {} },
    features: new Set(),
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    events: createEventHub(host),
    themes: {
      resolved: { layout: { nav: "sidebar", tabs: "top", list: "table" } },
      connect: () => () => {},
      subscribe: () => () => {},
    },
    unauthorized() {},
    toasts: { show() {}, dismiss() {} },
  } as unknown as Kit;
  const { root } = await mountIn(
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={privacyMasks(privacy)}>{tree}</PrivacyContext.Provider>
    </KitContext.Provider>,
  );
  await settle();
  const hear = async (type: string, data?: unknown) => {
    reads.length = 0;
    await act(async () => send(type, data));
    await settle();
  };
  const click = async (label: string) => {
    await act(async () => {
      button(root, label).dispatchEvent(new Event("click"));
    });
    await settle();
  };
  return { root, reads, hear, host, click };
}

const finished = {
  seq: 7,
  id: "trace-7",
  timestamp: "2026-12-01T10:00:00Z",
  model: "m",
  failed: false,
  latency_ms: 10,
  tokens: {},
};
const logging = (on: boolean) => ok({ logs: { request_log: on } });

function requestsAnswer(path: string): Answer {
  if (path === "/devices/traffic") return ok({ since: finished.timestamp, hours: 24, computers: [] });
  if (path === "/devices") return ok({ linking: { open: false }, devices: [], requests: [], accounts: [] });
  if (path === "/client-keys") return ok({ keys: [] });
  if (path === "/accounts") return ok({ accounts: [] });
  if (path === "/packages") return ok({ packages: [] });
  if (path === "/settings") return logging(false);
  if (path.startsWith("/usage/events"))
    return ok({ enabled: true, events: [finished], next: 0, more: false, lost: false });
  if (path.startsWith("/usage?")) return ok({ enabled: true, models: [], series: [] });
  return ok({});
}

function ReportShell() {
  const { host, themes } = useKit();
  const pages = [
    { id: "requests", title: "Requests", render: () => <RequestsPage /> },
    { id: "usage", title: "Usage", render: () => <UsagePage /> },
  ];
  return <Shell host={host} themes={themes} privacy={new PrivacyState(true, () => {})} pages={pages} />;
}

const hereId = "c".repeat(32);
async function reportsAt(hash: string, address?: string) {
  location.hash = hash;
  const home = { name: "Private home", core_id: "b".repeat(32), address: "https://desk.example:7589/" };
  const link = { state: "linked", name: "Private laptop", core_id: hereId, home, connection: "online" };
  const page = await mountWith(
    <ReportShell />,
    (path) => {
      if (path === "/link") return ok({ ...link, home: { ...home } });
      if (path === "/status") return ok({ extensions: [] });
      if (path === "/spending") return ok({ limits: [] });
      if (path === "/settings") return ok({ models: { prices: [] }, logs: { request_log: false } });
      if (path.startsWith("/usage/events"))
        return ok({ enabled: true, events: [], next: 0, more: false, lost: false });
      if (path.startsWith("/usage?")) return ok({ enabled: true, total_requests: 0, models: [], series: [] });
      return requestsAnswer(path);
    },
    false,
    address,
  );
  const shortcut = () => all(page.root, "a").find((a) => a.textContent.trim() === "See what home received");
  const attr = (name: string) => shortcut()?.attributes.find((a) => a.name === name)?.value;
  return { ...page, link, attr };
}

test("empty Usage opens only this computer at home, keeping the period and measure", async () => {
  const page = await reportsAt(
    "#/usage?range=30d&show=tokens&by=model&key=private&account=work&model=m&provider=p",
  );
  expect(page.attr("href")).toBe(
    `https://desk.example:7589/panel/#/usage?range=30d&show=tokens&device=${hereId}`,
  );
  expect(page.reads.filter((r) => r === "/link")).toHaveLength(1);
  expect(page.root.textContent).toContain("History saved here");
  expect(page.root.textContent).toContain("Same period and measure.");
  expect(page.root.textContent).toContain("Other filters stay here");
});

test("a remote panel never sends the viewer to their own localhost for a report", async () => {
  const page = await reportsAt("#/usage", "https://laptop.example");
  page.link.home.address = "http://127.0.0.1:7589";
  await page.hear("link.changed");
  expect(page.attr("href")).toBeUndefined();
  expect(page.root.textContent).toContain("Home history can’t be opened from here.");
  expect(page.root.textContent).not.toContain("Reports can arrive later");
  expect(page.root.textContent).toContain("Check link in Devices");
});

test("Requests leaves searches and filters here and follows the current link", async () => {
  const page = await reportsAt(
    "#/requests?q=private%40example.org&trace=secret&key=tool&failed=1&when=today",
  );
  expect(page.attr("href")).toBe(`https://desk.example:7589/panel/#/requests?device=${hereId}`);
  expect(page.attr("target")).toBe("_blank");
  expect(page.attr("rel")).toContain("noreferrer");
  expect(page.root.textContent).toContain("Search and filters stay here.");
  for (const [connection, address] of [
    ["offline", "desk.example:7589"],
    ["connecting", "desk.example:7589"],
    ["online", ""],
    ["online", "https://user@desk.example:7589"],
    ["online", "https://desk.example:7589/?q=private"],
  ] as const) {
    page.link.connection = connection;
    page.link.home.address = address;
    await page.hear("link.changed");
    expect(page.attr("href")).toBeUndefined();
    expect(page.root.textContent).toContain(
      connection === "online" ? "Home history can’t be opened from here." : "Reports can arrive later.",
    );
    expect(
      all(page.root, "a").some(
        (a) =>
          a.textContent === "Check link in Devices" &&
          a.attributes.some((x) => x.name === "href" && x.value === "#/devices"),
      ),
    ).toBe(true);
  }
  page.link.home.address = "new.example:7589";
  page.link.core_id = "d".repeat(32);
  await page.hear("link.changed");
  expect(page.attr("href")).toBe(`http://new.example:7589/panel/#/requests?device=${"d".repeat(32)}`);
  page.link.state = "none";
  await page.hear("link.changed");
  expect(page.attr("href")).toBeUndefined();
  expect(page.root.textContent).not.toContain("History saved here");
});

test("a refused spreadsheet save shows neither a saved count nor a warning about names in the file", async () => {
  const { root, host, click } = await mountWith(
    <RequestsPage />,
    (path) => {
      if (!path.startsWith("/usage/events")) return requestsAnswer(path);
      const query = new URL(path, "http://localhost").searchParams;
      const top = (Number(query.get("before")) || 10002) - 1;
      const events = Array.from({ length: Math.min(top, Number(query.get("limit"))) }, (_, i) => ({
        ...finished,
        seq: top - i,
        id: `trace-${top - i}`,
      }));
      const next = events.at(-1)?.seq ?? 0;
      return ok({ enabled: true, events, next, more: next > 1, lost: false });
    },
    true,
  );
  host.saveFile = async (name) => `/downloads/${name}`;
  await click("Save as spreadsheet");
  expect(root.textContent).toContain("pluxy keeps more.");
  expect(root.textContent).toContain("Names are hidden on screen only.");
  host.saveFile = () => Promise.reject("disk full");
  await click("Save as spreadsheet");
  expect(root.textContent).toContain("Not saved: disk full");
  expect(root.textContent).not.toContain("pluxy keeps more.");
  expect(root.textContent).not.toContain("Names are hidden on screen only.");
});

test("Requests reads the key names and settings again on a change, and when its stream opens again", async () => {
  const page = await mountWith(<RequestsPage />, requestsAnswer);
  const followed = () => page.reads.filter((path) => FOLLOWED.includes(path)).sort();
  expect(followed()).toEqual(FOLLOWED);
  await page.hear("config.changed");
  expect(followed()).toEqual(FOLLOWED);
  await page.hear("ready");
  expect(followed()).toEqual(FOLLOWED);
});

test("a local computer filter names this computer and keeps following only its requests", async () => {
  const here = "c".repeat(32);
  location.hash = `#/requests?device=${here}&provider=test%2Flocal`;
  const page = await mountWith(<RequestsPage />, (path) =>
    path === "/link" ? ok({ core_id: here, state: "none", name: "server" }) : requestsAnswer(path),
  );
  expect(page.root.textContent).toContain("This computer");
  expect(page.root.textContent).not.toContain(here);
  const next = { ...finished, provider: "test/local" };
  await page.hear("request.finished", { ...next, seq: 8, model: "elsewhere", device: "d" });
  await page.hear("request.finished", { ...next, seq: 9, model: "local-model" });
  expect(page.root.textContent).toContain("local-model");
  expect(page.root.textContent).not.toContain("elsewhere");
});

for (const hidden of [false, true]) {
  test(`request details identify the serving computer and distinguish keys sharing a label (hidden: ${hidden})`, async () => {
    location.hash = "#/requests?seq=7";
    const source = { id: "abcdef1234567890abcdef12", masked: "sk****76", label: "Claude Code" };
    const keys = [{ id: "1234567890abcdef12345678", masked: "sk****48", label: source.label }, source];
    const page = await mountWith(
      <RequestsPage />,
      (path) => {
        if (path === "/link") return ok({ core_id: "c".repeat(32), state: "none", name: "Studio server" });
        if (path === "/client-keys") return ok({ keys });
        if (path.startsWith("/usage/events")) {
          const event = { ...finished, key_id: source.id, label: source.label };
          return ok({ enabled: true, events: [event], next: 0, more: false, lost: false });
        }
        return requestsAnswer(path);
      },
      hidden,
    );
    const pane = all(page.root, "aside")[0]?.textContent;
    expect(pane).toContain(hidden ? "St***er" : "Studio server");
    expect(pane).toContain(hidden ? "Cl***de" : "Claude Code");
    expect(pane).toContain("abcdef");
    expect(pane).not.toContain("123456");
    if (hidden) {
      expect(page.root.textContent).not.toContain("Claude Code");
      expect(page.root.textContent).not.toContain("Studio server");
    }
    await page.click("Tool or key");
    const options = all(page.root, "div").filter((el) =>
      el.attributes.some((a) => a.name === "role" && a.value === "option"),
    );
    expect(options.map((el) => el.textContent)).toEqual(
      expect.arrayContaining([expect.stringContaining("123456"), expect.stringContaining("abcdef")]),
    );
  });
}

test("a linked request uses the current, distinct computer name even with names hidden", async () => {
  location.hash = "#/requests?seq=7";
  const desk = { id: "a".repeat(32), name: "Studio-A", online: true };
  const devices = [desk, { ...desk, id: "b".repeat(32), name: "Storage-A" }];
  const page = await mountWith(
    <RequestsPage />,
    (path) => {
      if (path === "/devices") return ok({ linking: { open: false }, devices, requests: [], accounts: [] });
      if (path.startsWith("/usage/events")) {
        const event = { ...finished, device: desk.id, device_name: "Before rename" };
        return ok({ enabled: true, events: [event], next: 0, more: false, lost: false });
      }
      return requestsAnswer(path);
    },
    true,
  );
  expect(all(page.root, "aside")[0]?.textContent).toContain("Ran on S***A · aaaaaa");
  expect(page.root.textContent).not.toContain("Studio-A");
});

test("an open request follows a computer rename and a refresh without losing its local filter", async () => {
  const here = "c".repeat(32);
  location.hash = `#/requests?seq=7&device=${here}`;
  let name = "Studio";
  const page = await mountWith(
    <RefreshFrame>
      <RequestsPage />
    </RefreshFrame>,
    (path) => {
      if (path !== "/link") return requestsAnswer(path);
      return name ? ok({ core_id: here, state: "none", name }) : unavailable;
    },
  );
  const pane = () => all(page.root, "aside")[0]?.textContent;
  expect(pane()).toContain("Ran on Studio");
  name = "Desk";
  await page.hear("link.changed");
  expect(pane()).toContain("Ran on Desk");
  name = "Laptop";
  await page.click("Refresh");
  expect(pane()).toContain("Ran on Laptop");
  name = "";
  await page.hear("link.changed");
  expect(pane()).toContain("Ran on this pluxy server");
  expect(page.root.textContent).toContain("This computer");
  expect(page.root.textContent).not.toContain(here);
});

test("a setting changed during the first read shows once the stream opens, whatever the first read says", async () => {
  location.hash = "#/requests?seq=7";
  const old = Promise.withResolvers<Answer>();
  let settings: Answer | Promise<Answer> = old.promise;
  const page = await mountWith(<RequestsPage />, (path) =>
    path === "/settings" ? settings : requestsAnswer(path),
  );
  const links = () =>
    all(page.root, "a").filter((a) =>
      a.attributes.some((x) => x.name === "href" && x.value === traceLogAddress("trace-7")),
    );
  expect(page.root.textContent).toContain("trace-7");
  expect(links().map((a) => a.textContent)).toEqual(["Check for a log"]);
  settings = logging(true);
  await page.hear("ready");
  old.resolve(logging(false));
  await settle();
  expect(links().map((a) => a.textContent)).toEqual(["Check for a log", "trace-7"]);
});

async function advance(ms: number) {
  await act(async () => {
    jest.advanceTimersByTime(ms);
  });
  await settle();
}

test("a quick request skips its own read and stays gone if the next read still lists it", async () => {
  jest.useFakeTimers();
  const started_at = new Date().toISOString();
  const quick = { id: "quick", started_at };
  const slow = { id: "slow", started_at };
  let reads = 0;
  const Running = () => <p>{useRunning(true).requests.map((r) => r.id)}</p>;
  const page = await mountWith(<Running />, () => {
    reads++;
    return ok({ requests: reads > 1 ? [quick, slow] : [] });
  });
  const first = reads;
  await page.hear("request.started", quick);
  await page.hear("request.finished", { id: quick.id });
  await advance(RUNNING_SETTLE_MS);
  expect(reads).toBe(first);
  expect(page.root.textContent).toBe("");
  await page.hear("request.started", slow);
  await advance(RUNNING_SETTLE_MS);
  expect(reads).toBe(first + 1);
  expect(page.root.textContent).toBe("slow");
});

test("a slow running snapshot cannot restore a request that finished during the read", async () => {
  jest.useFakeTimers();
  const pending = Promise.withResolvers<Answer>();
  const page = await mountWith(<RequestsPage />, (path) =>
    path === "/requests" ? pending.promise : requestsAnswer(path),
  );
  expect(page.reads).toContain("/requests");
  const started_at = new Date().toISOString();
  await page.hear("request.finished", { id: "done" });
  await page.hear("request.started", { id: "new", model: "new-model", started_at });
  await advance(11_000);
  pending.resolve(
    ok({
      requests: [
        { id: "done", model: "finished-model", started_at },
        { id: "live", model: "live-model", started_at },
      ],
    }),
  );
  await settle();
  expect(page.root.textContent).toContain("live-model");
  expect(page.root.textContent).toContain("new-model");
  expect(page.root.textContent).not.toContain("finished-model");
  await page.hear("request.finished", { id: "live" });
  expect(page.root.textContent).not.toContain("live-model");
});

test("a request that started during an old read of what is running appears once the stream opens", async () => {
  const old = Promise.withResolvers<Answer>();
  let now: Answer | Promise<Answer> = old.promise;
  const Running = () => <p>{useRunning(true).requests.map((r) => r.id)}</p>;
  const page = await mountWith(<Running />, () => now);
  now = ok({ requests: [{ id: "started-meanwhile", started_at: "2026-12-01T10:00:00Z" }] });
  await page.hear("ready");
  old.resolve(ok({ requests: [] }));
  await settle();
  expect(page.root.textContent).toBe("started-meanwhile");
});

const unavailable: Answer = { status: 503, body: { error: { code: "internal", message: "down" } } };

async function linkedRequests(online = true) {
  jest.useFakeTimers();
  const started_at = new Date().toISOString();
  const desk = {
    id: "d".repeat(32),
    name: "desk",
    online: true,
    match: "one-two-three",
    linked_at: started_at,
  };
  const local = { id: "local", model: "local-model", started_at };
  const remote = { id: "remote", model: "remote-model", started_at };
  const day = { requests: 0, hourly: Array(24).fill(0), uses: [] };
  const state = {
    devices: [{ ...desk, online }],
    running: [remote],
    failed: "",
    trafficReady: Promise.resolve(),
  };
  const page = await mountWith(
    <RefreshFrame>
      <RequestsPage />
    </RefreshFrame>,
    (path) => {
      if (path === state.failed) return unavailable;
      if (path === "/link") return ok({ core_id: "c".repeat(32), state: "none", name: "server" });
      if (path === "/requests") return ok({ requests: [local] });
      if (path === "/devices")
        return ok({ linking: { open: false }, devices: state.devices, requests: [], accounts: [] });
      if (path === "/devices/traffic")
        return state.trafficReady.then(() =>
          ok({
            since: started_at,
            hours: 24,
            computers: [
              { ...day, computer: "", running: [local] },
              { ...day, computer: desk.id, name: desk.name, running: state.running },
            ],
          }),
        );
      return requestsAnswer(path);
    },
  );
  const text = () => page.root.textContent;
  if (online) expect(text()).toContain("remote-model");
  else expect(text()).not.toContain("remote-model");
  expect(text()).toContain("local-model");
  return { ...page, text, state, desk, remote };
}

test("Requests offers this computer and follows linked computers before their first request", async () => {
  const page = await linkedRequests();
  await page.click("Computer");
  const choices = () =>
    all(page.root, "div")
      .filter((el) => el.attributes.some((a) => a.name === "role" && a.value === "option"))
      .map((el) => el.textContent);
  expect(choices()).toEqual(["This computer", "desk"]);
  page.state.devices = [{ ...page.desk, name: "studio" }];
  await page.hear("devices.changed");
  expect(choices()).toEqual(["This computer", "studio"]);
});

function labNetwork(path: string) {
  if (path === "/link") return ok({ core_id: "c".repeat(32), state: "none", name: "server" });
  if (path === "/devices")
    return ok({
      linking: { open: false },
      devices: [{ id: "b".repeat(32), name: "Lab", online: true }],
      requests: [],
      accounts: [],
    });
  return requestsAnswer(path);
}

test("Requests distinguishes a reused computer name and drops the link status when a read fails", async () => {
  location.hash = "#/requests?seq=7";
  const old = "a".repeat(32);
  const current = "b".repeat(32);
  let failed = "";
  const page = await mountWith(<RequestsPage />, (path) => {
    if (path === failed) return { status: 503 };
    if (path.startsWith("/usage?"))
      return ok({
        enabled: true,
        models: [],
        series: [],
        devices: [
          { name: old, label: "Lab", total_requests: 1 },
          { name: current, label: "Travel", total_requests: 1 },
        ],
      });
    if (path.startsWith("/usage/events"))
      return ok({
        enabled: true,
        next: 0,
        more: false,
        lost: false,
        events: [{ ...finished, device: old, device_name: "Lab" }],
      });
    return labNetwork(path);
  });
  await page.click("Computer");
  const choices = () =>
    all(page.root, "div")
      .filter((el) => el.attributes.some((a) => a.name === "role" && a.value === "option"))
      .map((el) => el.textContent.replace(/1 in 30 days$/, ""));
  expect(choices()).toEqual(["This computer", "Lab", "Lab (not linked)"]);
  const pane = all(page.root, "aside")[0];
  expect(pane?.textContent).toContain("Ran on Lab (not linked)");
  expect(page.root.textContent).not.toContain("Travel");
  failed = "/link";
  await page.hear("link.changed");
  expect(choices()).toEqual(["This computer", "Lab · aaaaaa", "Lab · bbbbbb"]);
  expect(pane?.textContent).not.toContain("not linked");
  failed = "/devices";
  await page.hear("link.changed");
  await page.hear("devices.changed");
  expect(page.root.textContent).not.toContain("not linked");
});

test("Usage identifies an unlinked computer from the previous period after its name is reused", async () => {
  const old = "a".repeat(32);
  location.hash = `#/usage?device=${old}`;
  const page = await mountWith(<UsagePage />, (path) => {
    if (path === "/spending") return ok({ limits: [] });
    if (path === "/settings") return ok({ models: { prices: [] } });
    if (path.startsWith("/usage?")) {
      const previous = path.includes("until=");
      return ok({
        enabled: true,
        total_requests: previous ? 1 : 0,
        models: [],
        series: [],
        devices: previous ? [{ name: old, label: "Lab", total_requests: 1 }] : [],
      });
    }
    return labNetwork(path);
  });
  expect(page.root.textContent).toContain("Computer is Lab (not linked)");
  expect(page.root.textContent).not.toContain("View computer");
});

test("Requests keeps a former computer selectable with its name hidden", async () => {
  const id = "d".repeat(32);
  const link = Promise.withResolvers<Answer>();
  const page = await mountWith(
    <RequestsPage />,
    (path) => {
      if (path === "/link") return link.promise;
      if (path.startsWith("/usage?"))
        return ok({
          enabled: true,
          models: [],
          series: [],
          devices: [{ name: id, label: "Old laptop", total_requests: 5 }],
        });
      return requestsAnswer(path);
    },
    true,
  );
  await page.click("Computer");
  expect(page.root.textContent).toContain("O***p");
  expect(page.root.textContent).not.toContain("not linked");
  expect(page.root.textContent).not.toContain("Old laptop");
  expect(page.root.textContent).not.toContain(id);
  link.resolve(ok({ core_id: "c".repeat(32), state: "none", name: "server" }));
  await settle();
  expect(page.root.textContent).toContain("This computer");
  expect(page.root.textContent).toContain("O***p (not linked)");
});

test("Requests discovers a computer coming online without a live event stream", async () => {
  const page = await linkedRequests(false);
  page.state.devices = [page.desk];
  page.state.running = [{ ...page.remote, id: "new", model: "new-model" }];
  await advance(6_000);
  expect(page.text()).toContain("new-model");
  await page.hear("ready");
  page.reads.length = 0;
  await advance(30_000);
  expect(page.reads).not.toContain("/devices");
});

test("Requests retries a failed device read even with the event stream open", async () => {
  const page = await linkedRequests();
  page.state.failed = "/devices";
  await page.hear("ready");
  expect(page.text()).not.toContain("remote-model");
  page.state.failed = "";
  await advance(6_000);
  expect(page.text()).toContain("remote-model");
});

for (const path of ["/devices/traffic", "/devices"]) {
  test(`Requests hides stale linked work if ${path} fails and recovers on retry`, async () => {
    const page = await linkedRequests();
    page.state.failed = path;
    await page.click("Refresh");
    expect(page.text()).toContain("local-model");
    expect(page.text()).not.toContain("remote-model");
    page.state.failed = "";
    page.state.running = [{ ...page.remote, id: "new", model: "new-model" }];
    await page.click("Try again");
    expect(page.text()).toContain("new-model");
    expect(page.text()).not.toContain("remote-model");
  });
}

for (const lost of ["offline", "unlinked"]) {
  test(`Requests drops work from an ${lost} computer on the device change`, async () => {
    const page = await linkedRequests();
    page.state.devices = lost === "offline" ? [{ ...page.desk, online: false }] : [];
    await page.hear("devices.changed", {});
    expect(page.text()).toContain("local-model");
    expect(page.text()).not.toContain("remote-model");
  });
}

test("a reconnect waits for current work instead of replaying the last session", async () => {
  const page = await linkedRequests();
  page.state.devices = [{ ...page.desk, online: false }];
  await page.hear("devices.changed", {});
  page.state.running = [{ ...page.remote, id: "new", model: "new-model" }];
  const read = Promise.withResolvers<void>();
  page.state.trafficReady = read.promise;
  page.state.devices = [page.desk];
  await page.hear("devices.changed", {});
  expect(page.text()).not.toContain("remote-model");
  expect(page.text()).toContain("local-model");
  read.resolve();
  await settle();
  expect(page.text()).toContain("new-model");
});

function requestPage(rows: (typeof finished)[], query: URLSearchParams) {
  const before = Number(query.get("before"));
  const matching = rows.filter((r) => !before || r.seq < before);
  const events = matching.slice(0, Number(query.get("limit")));
  return ok({
    enabled: true,
    events,
    next: events.at(-1)?.seq,
    more: matching.length > events.length,
    lost: false,
  });
}

test("a filtered chart ignores other models and batches arrivals during a slow read", async () => {
  jest.useFakeTimers();
  location.hash = "#/requests?model=m";
  const slow = Promise.withResolvers<Answer>();
  const chartReads: string[] = [];
  const page = await mountWith(<RequestsPage />, (path) => {
    if (path.startsWith("/usage?") && new URL(path, "http://localhost").searchParams.get("model") === "m") {
      chartReads.push(path);
      if (chartReads.length === 2) return slow.promise;
    }
    return requestsAnswer(path);
  });
  expect(chartReads).toHaveLength(1);
  await page.hear("request.finished", { ...finished, seq: 8, model: "other" });
  await advance(2000);
  expect(chartReads).toHaveLength(1);
  await page.hear("request.finished", { ...finished, seq: 9 });
  await advance(2000);
  expect(chartReads).toHaveLength(2);
  for (const seq of [10, 11, 12]) {
    await page.hear("request.finished", { ...finished, seq });
    await advance(2000);
  }
  expect(chartReads).toHaveLength(2);
  slow.resolve(requestsAnswer("/usage?"));
  await settle();
  await advance(2000);
  expect(chartReads).toHaveLength(3);
});

test("Requests catches up once when queued usage arrives after the device reconnects", async () => {
  jest.useFakeTimers();
  const device = "d".repeat(32);
  const rows: Array<typeof finished & { device: string }> = [];
  let reads = 0;
  const page = await mountWith(<RequestsPage />, (path) => {
    if (!path.startsWith("/usage/events")) return requestsAnswer(path);
    reads++;
    return requestPage(rows, new URL(path, "http://localhost").searchParams);
  });
  await page.hear("ready");
  const before = reads;
  await page.hear("devices.changed", {});
  await advance(2000);
  expect(reads).toBe(before);
  expect(page.root.textContent).toContain("No recent requests");
  for (let i = 1; i <= 5; i++) {
    rows.unshift({ ...finished, device, seq: 7 + i, id: `trace-${7 + i}`, model: `queued-${i}` });
    await page.hear("devices.changed", { usage: true });
  }
  await advance(2000);
  expect(page.root.textContent).toContain("queued-5");
  expect(page.root.textContent).toContain("queued-1");
  expect(page.reads).not.toContain("/devices");
  expect(page.reads.filter((path) => path.startsWith("/usage?"))).toHaveLength(1);
  expect(reads).toBe(before + 1);
});

for (const action of ["Refresh", "reconnect", "Show older"]) {
  test(`Try again after ${action} repeats the failed read with the same filters`, async () => {
    location.hash = "#/requests?provider=test%2Flocal";
    const row = (seq: number) => ({
      ...finished,
      seq,
      provider: "test/local",
      id: `trace-${seq}`,
      model: seq === 1 ? "oldest" : `model-${seq}`,
    });
    const rows = Array.from({ length: 51 }, (_, i) => row(51 - i));
    let fail = false;
    const page = await mountWith(
      <RefreshFrame>
        <RequestsPage />
      </RefreshFrame>,
      (path) => {
        if (!path.startsWith("/usage/events")) return requestsAnswer(path);
        return fail ? unavailable : requestPage(rows, new URL(path, "http://localhost").searchParams);
      },
    );
    page.reads.length = 0;
    fail = true;
    if (action === "reconnect") await page.hear("ready");
    else await page.click(action);
    expect(page.root.textContent).toContain("model-51");
    expect(page.root.textContent).not.toContain("oldest");
    rows.unshift(row(52));
    fail = false;
    await page.click("Try again");
    const reads = page.reads.filter((path) => path.startsWith("/usage/events"));
    expect(reads).toHaveLength(2);
    expect(reads[1]).toBe(reads[0]);
    expect(reads[1]).toContain("provider=test%2Flocal");
    expect(page.root.textContent).toContain(action === "Show older" ? "oldest" : "model-52");
    expect(page.root.textContent).not.toContain("Try again");
  });
}

test("Nearby keeps the original request when more than a page arrived during a disconnect", async () => {
  const device = "d".repeat(32);
  location.hash = `#/requests?device=${device}&since=2026-12-01T09:55:00Z&until=2026-12-01T10:05:00Z`;
  Object.assign(history, {
    state: {
      requests: { view: "nearby", pushed: false, nearby: { seq: 7, at: Date.parse(finished.timestamp) } },
    },
  });
  const row = (seq: number) => ({ ...finished, seq, device, id: `trace-${seq}`, model: `model-${seq}` });
  const rows = [{ ...row(7), failed: true }, row(6)];
  let fail = false;
  const page = await mountWith(<RequestsPage />, (path) => {
    if (!path.startsWith("/usage/events")) return requestsAnswer(path);
    const query = new URL(path, "http://localhost").searchParams;
    expect(query.get("device")).toBe(device);
    return fail ? unavailable : requestPage(rows, query);
  });
  expect(page.root.textContent).toContain("Original");
  rows.unshift(...Array.from({ length: 51 }, (_, i) => row(58 - i)));
  await page.hear("ready");
  expect(page.root.textContent).toContain("Original");
  expect(page.root.textContent).toContain("model-6");
  expect(page.root.textContent).toContain("model-58");
  expect(page.root.textContent).not.toContain("model-8");
  expect(page.root.textContent).not.toContain("every matching request");
  expect(page.reads.filter((path) => path.startsWith("/usage/events"))).toHaveLength(1);
  await page.hear("request.finished", { ...row(59), device: "other", failed: true });
  expect(page.root.textContent).not.toContain("model-59");
  await page.hear("ready");
  fail = true;
  await page.click("Show missing requests");
  expect(page.root.textContent).toContain("Original");
  fail = false;
  await page.click("Try again");
  expect(page.root.textContent).toContain("model-8");
  expect(page.root.textContent.match(/Original/g)).toHaveLength(1);
  expect(page.root.textContent).toContain("every matching request");

  rows.unshift(...Array.from({ length: 51 }, (_, i) => row(110 - i)));
  fail = true;
  await page.hear("ready");
  fail = false;
  await page.click("Try again");
  expect(page.root.textContent).toContain("model-110");
  expect(page.root.textContent).toContain("Original");
  rows.length = 50;
  await page.click("Show missing requests");
  expect(page.root.textContent).not.toContain("Show missing requests");
  expect(page.root.textContent).not.toContain("Original");
  expect(page.root.textContent).toContain("model-110");
  rows.length = 0;
  await page.hear("ready");
  expect(page.root.textContent).toContain("No requests match");
});

const failed = (seq: number, error_code = "rate_limit") => ({
  ...finished,
  seq,
  id: `trace-${seq}`,
  model: `model-${seq}`,
  failed: true,
  status: 429,
  error_code,
});

const failures = (...events: ReturnType<typeof failed>[]) =>
  ok({ enabled: true, events, next: events.at(-1)?.seq ?? 0, more: false, lost: false });

const causeCounts = ({ root }: Awaited<ReturnType<typeof mountWith>>) =>
  all(root, "button").flatMap((b) =>
    b.attributes.filter((a) => a.name === "data-reason").map((a) => [a.value, b.firstChild?.textContent]),
  );

for (const asleep of [false, true]) {
  test(`Today replaces yesterday's requests and failure counts ${asleep ? "on return" : "at midnight"}`, async () => {
    jest.useFakeTimers();
    const midnight = new Date(2026, 11, 28);
    setSystemTime(midnight.getTime() - 2000);
    location.hash = "#/requests?when=today&failed=1";
    const old = { ...failed(7), timestamp: new Date(Date.now() - 10).toISOString() };
    const fresh = { ...failed(8, "quota"), timestamp: midnight.toISOString() };
    const starts: string[] = [];
    const page = await mountWith(<RequestsPage />, (path) => {
      if (!path.startsWith("/usage/events")) return requestsAnswer(path);
      const since = new URL(path, "http://localhost").searchParams.get("since") ?? "";
      starts.push(since);
      return failures(since === fresh.timestamp ? fresh : old);
    });
    expect(page.root.textContent).toContain("model-7");
    expect(causeCounts(page)).toEqual([["rate_limit", "1"]]);
    const doc = page.root.ownerDocument;
    if (asleep) {
      doc.visibilityState = "hidden";
      doc.dispatch("visibilitychange");
    }
    await advance(2000);
    if (asleep) {
      expect(starts).toHaveLength(1);
      doc.visibilityState = "visible";
      doc.dispatch("visibilitychange");
      await settle();
    }
    expect(page.root.textContent).toContain("model-8");
    expect(page.root.textContent).not.toContain("model-7");
    expect(causeCounts(page)).toEqual([["quota", "1"]]);
    await advance(3000);
    expect(starts).toEqual([new Date(2026, 11, 27).toISOString(), fresh.timestamp]);
  });
}

test("queued usage during a slow failed-requests read needs just one follow-up for the rows and counts", async () => {
  jest.useFakeTimers();
  location.hash = "#/requests?failed=1";
  let data: Answer | Promise<Answer> = failures(failed(7));
  let reads = 0;
  const page = await mountWith(<RequestsPage />, (path) => {
    if (!path.startsWith("/usage/events")) return requestsAnswer(path);
    reads++;
    return data;
  });
  await page.hear("ready");
  const first = reads;
  const pending = Promise.withResolvers<Answer>();
  data = pending.promise;
  await page.hear("devices.changed", { usage: true });
  await advance(2000);
  expect(reads).toBe(first + 1);
  data = failures(failed(9), failed(8), failed(7));
  for (let i = 0; i < 3; i++) {
    await page.hear("devices.changed", { usage: true });
    await advance(2000);
  }
  expect(reads).toBe(first + 1);
  pending.resolve(failures(failed(8), failed(7)));
  await settle();
  await advance(2000);
  expect(reads).toBe(first + 2);
  expect(page.root.textContent).toContain("model-9");
  expect(causeCounts(page)).toEqual([["rate_limit", "3"]]);
});

test("the local filter counts a failure that finished before this computer was identified", async () => {
  const here = "c".repeat(32);
  location.hash = `#/requests?device=${here}&failed=1`;
  const link = Promise.withResolvers<Answer>();
  const page = await mountWith(<RequestsPage />, (path) => {
    if (path === "/link") return link.promise;
    return path.startsWith("/usage/events") ? failures(failed(7)) : requestsAnswer(path);
  });
  await page.hear("ready");
  await page.hear("request.finished", { ...failed(8), device: "d".repeat(32) });
  await page.hear("request.finished", failed(9));
  link.resolve(ok({ core_id: here, state: "none", name: "server" }));
  await settle();
  expect(page.root.textContent).toContain("model-9");
  expect(page.root.textContent).not.toContain("model-8");
  expect(causeCounts(page)).toEqual([["rate_limit", "2"]]);
});

test("a pending cause count includes new failures once, even outside the selected reason", async () => {
  location.hash = "#/requests?reason=rate_limit&since=2026-12-01T09:55:00Z";
  const pending = Promise.withResolvers<Answer>();
  const page = await mountWith(<RequestsPage />, (path) => {
    if (!path.startsWith("/usage/events")) return requestsAnswer(path);
    return path.includes("error_code=") ? failures(failed(7)) : pending.promise;
  });
  await page.hear("request.finished", failed(8));
  await page.hear("request.finished", failed(9, "quota"));
  await page.hear("request.finished", { ...failed(10), timestamp: "2026-12-01T09:54:00Z" });
  pending.resolve(failures(failed(8), failed(7)));
  await settle();
  const rows = all(page.root, "tr")
    .map((row) => row.textContent)
    .join("");
  expect(rows).toContain("model-8");
  expect(rows).not.toContain("model-9");
  expect(causeCounts(page)).toEqual([
    ["rate_limit", "2"],
    ["quota", "1"],
  ]);
});

test("reconnecting during an old read keeps the requests that finished on either side of reconnect", async () => {
  location.hash = "#/requests?failed=1";
  const old = Promise.withResolvers<Answer>();
  let data = old.promise;
  const page = await mountWith(<RequestsPage />, (path) =>
    path.startsWith("/usage/events") ? data : requestsAnswer(path),
  );
  const fresh = Promise.withResolvers<Answer>();
  data = fresh.promise;
  await page.hear("ready");
  await page.hear("request.finished", failed(9));
  fresh.resolve(failures(failed(8), failed(7)));
  await settle();
  old.resolve(failures(failed(7)));
  await settle();
  expect(page.root.textContent).toContain("model-8");
  expect(page.root.textContent).toContain("model-9");
  expect(causeCounts(page)).toEqual([["rate_limit", "3"]]);
});

test("a live failure cannot hide a missed failure while catching up", async () => {
  location.hash = "#/requests?failed=1";
  let data: Answer | Promise<Answer> = failures(failed(7));
  const page = await mountWith(<RequestsPage />, (path) =>
    path.startsWith("/usage/events") ? data : requestsAnswer(path),
  );
  const pending = Promise.withResolvers<Answer>();
  data = pending.promise;
  await page.hear("ready");
  const reads = page.reads.filter((path) => path.startsWith("/usage/events"));
  await page.hear("request.finished", failed(9));
  pending.resolve(failures(failed(8), failed(7)));
  await settle();
  expect(page.root.textContent).toContain("model-8");
  expect(page.root.textContent).toContain("model-9");
  expect(causeCounts(page)).toEqual([["rate_limit", "3"]]);
  expect(reads).toEqual(["/usage/events?before=0&limit=1000&failed=true"]);
});

test("a late error cannot undo the next successful reconnect", async () => {
  location.hash = "#/requests?failed=1";
  let data: Answer | Promise<Answer> = failures(failed(7));
  const page = await mountWith(<RequestsPage />, (path) =>
    path.startsWith("/usage/events") ? data : requestsAnswer(path),
  );
  const old = Promise.withResolvers<Answer>();
  data = old.promise;
  await page.hear("ready");
  data = failures(failed(8), failed(7));
  await page.hear("ready");
  old.resolve(unavailable);
  await settle();
  expect(page.root.textContent).toContain("model-8");
  expect(page.root.textContent).not.toContain("Try again");
  expect(causeCounts(page)).toEqual([["rate_limit", "2"]]);
  data = unavailable;
  await page.hear("ready");
  expect(causeCounts(page)).toEqual([["rate_limit", "2"]]);
  data = failures(failed(9), failed(8), failed(7));
  await page.click("Try again");
  expect(page.root.textContent).toContain("model-9");
  expect(causeCounts(page)).toEqual([["rate_limit", "3"]]);
});

test("Failed shows 50 rows and counts only the newest 1,000 failures as more arrive", async () => {
  location.hash = "#/requests?failed=1";
  const rows = Array.from({ length: 1000 }, (_, i) => failed(1000 - i));
  const page = await mountWith(<RequestsPage />, (path) =>
    path.startsWith("/usage/events")
      ? requestPage(rows, new URL(path, "http://localhost").searchParams)
      : requestsAnswer(path),
  );
  expect(page.root.textContent).toContain("model-951");
  expect(page.root.textContent).not.toContain("model-950");
  await page.hear("request.finished", failed(1001, "quota"));
  expect(causeCounts(page)).toEqual([
    ["rate_limit", "999"],
    ["quota", "1"],
  ]);
  await page.click("Show older");
  expect(page.root.textContent).toContain("model-950");
});

const trace = "20261201100000-0123456789abcdef";
const traced = { ...finished, id: trace, model: "on-this-trace" };

test("a trace link shows just the matching turns, even as other requests finish", async () => {
  location.hash = `#/requests?trace=${trace}`;
  const page = await mountWith(<RequestsPage />, (path) => {
    if (!path.startsWith("/usage/events")) return requestsAnswer(path);
    const before = new URL(path, "http://localhost").searchParams.get("before");
    const events = before === "0" ? [traced] : [{ ...traced, seq: 6, model: "older-turn" }];
    return ok({ enabled: true, trace, events, next: events[0]?.seq, more: before === "0", lost: false });
  });
  const reads = () => page.reads.filter((path) => path.startsWith("/usage/events"));
  expect(reads()).toEqual([`/usage/events?before=0&limit=100&trace=${trace}`]);
  expect(page.root.textContent).toContain("on-this-trace");
  await page.hear("request.finished", { ...finished, seq: 8, model: "unrelated" });
  expect(page.root.textContent).not.toContain("unrelated");
  await page.click("Show older");
  expect(reads()).toEqual([`/usage/events?before=7&limit=100&trace=${trace}`]);
  expect(page.root.textContent).toContain("older-turn");
  expect(page.root.textContent).not.toContain("Show older");
});

test("an older core still opens a direct trace link beyond one page without showing unrelated requests", async () => {
  location.hash = `#/requests?trace=${trace}`;
  const page = await mountWith(<RequestsPage />, (path) => {
    if (!path.startsWith("/usage/events")) return requestsAnswer(path);
    const first = new URL(path, "http://localhost").searchParams.get("before") === "0";
    const events = first ? [{ ...finished, seq: 8, model: "unrelated" }] : [traced];
    return ok({ enabled: true, events, next: first ? 8 : 7, more: first, lost: false });
  });
  expect(page.root.textContent).toContain("on-this-trace");
  expect(page.root.textContent).not.toContain("unrelated");
  expect(page.root.textContent).toContain("Update pluxy");
});

for (const reply of [
  { trace: finished.id, events: [traced] },
  { trace, events: [traced, { ...finished, model: "unrelated" }] },
]) {
  test(`a mismatched trace response is a failure, even with a matching row (${reply.trace})`, async () => {
    location.hash = `#/requests?trace=${trace}`;
    const page = await mountWith(<RequestsPage />, (path) =>
      path.startsWith("/usage/events")
        ? ok({ enabled: true, ...reply, next: 7, more: false, lost: false })
        : requestsAnswer(path),
    );
    expect(page.root.textContent).toContain("Try again");
    expect(page.root.textContent).not.toContain("on-this-trace");
    expect(page.root.textContent).not.toContain("unrelated");
  });
}

test("restoring an older turn keeps newer matches and bounds the read to two pages", async () => {
  location.hash = `#/requests?trace=${trace}&turn=7`;
  const page = await mountWith(<RequestsPage />, (path) => {
    if (!path.startsWith("/usage/events")) return requestsAnswer(path);
    const before = new URL(path, "http://localhost").searchParams.get("before");
    const events = before === "0" ? [{ ...traced, seq: 15, model: "newest-turn" }] : [traced];
    return ok({ enabled: true, trace, events, next: events[0]?.seq, more: before === "0", lost: false });
  });
  expect(page.root.textContent).toContain("newest-turn");
  expect(page.root.textContent).toContain("on-this-trace");
  expect(page.root.textContent).toContain("Show missing requests");
  expect(page.reads.filter((path) => path.startsWith("/usage/events"))).toHaveLength(2);
});

test("a pasted trace on an older core offers an update without treating unfiltered rows as matches", async () => {
  location.hash = `#/requests?trace=${trace}`;
  Object.assign(history, {
    state: { requests: { view: "results", pushed: false, fromSearch: "search" } },
  });
  const page = await mountWith(<RequestsPage />, (path) =>
    path.startsWith("/usage/events")
      ? ok({ enabled: true, events: [traced], next: 7, more: true, lost: false })
      : requestsAnswer(path),
  );
  expect(page.root.textContent).toContain("Update pluxy");
  expect(page.root.textContent).not.toContain("on-this-trace");
  expect(page.root.textContent).not.toContain("Request not found");
  expect(page.reads.filter((path) => path.startsWith("/usage/events"))).toHaveLength(1);
});

test("a disabled history does not expose requests in a trace response", async () => {
  location.hash = `#/requests?trace=${trace}`;
  const page = await mountWith(<RequestsPage />, (path) =>
    path.startsWith("/usage/events")
      ? ok({ enabled: false, events: [traced], next: 7, more: false, lost: false })
      : requestsAnswer(path),
  );
  expect(page.root.textContent).toContain("pluxy is not keeping a record of requests.");
  expect(page.root.textContent).not.toContain("on-this-trace");
});
