import { afterEach, beforeEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Host, Method, Reply } from "../kit/host";
import { traceLogAddress } from "../kit/nav";
import { RequestsPage } from "../kit/pages/requests";
import { RUNNING_SETTLE_MS, useRunning } from "../kit/pages/requestsLive";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, mountIn, restoreDom, settle } from "./fakeDom";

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
});

const FOLLOWED = ["/client-keys", "/settings"];

type Answer = Reply<unknown>;
const ok = (body: unknown): Answer => ({ status: 200, body });

async function mountWith(
  tree: ComponentChildren,
  answers: (path: string) => Answer | Promise<Answer>,
  privacy = false,
) {
  const reads: string[] = [];
  let send: (type: string, data?: unknown) => void = () => {};
  const host = {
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
    themes: { resolved: { layout: { tabs: "top", list: "table" } }, subscribe: () => () => {} },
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
  return { root, reads, hear, host };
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
  if (path === "/client-keys") return ok({ keys: [] });
  if (path === "/accounts") return ok({ accounts: [] });
  if (path === "/packages") return ok({ packages: [] });
  if (path === "/settings") return logging(false);
  if (path.startsWith("/usage/events"))
    return ok({ enabled: true, events: [finished], next: 0, more: false, lost: false });
  if (path.startsWith("/usage?")) return ok({ enabled: true, models: [], series: [] });
  return ok({});
}

test("a refused spreadsheet save shows neither a saved count nor a warning about names in the file", async () => {
  const { root, host } = await mountWith(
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
  const save = async () => {
    await act(async () => {
      button(root, "Save as spreadsheet").dispatchEvent(new Event("click"));
    });
    await settle();
  };
  host.saveFile = async (name) => `/downloads/${name}`;
  await save();
  expect(root.textContent).toContain("pluxy keeps more.");
  expect(root.textContent).toContain("Names are hidden on screen only.");
  host.saveFile = () => Promise.reject("disk full");
  await save();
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
  expect(links()).toHaveLength(0);
  settings = logging(true);
  await page.hear("ready");
  old.resolve(logging(false));
  await settle();
  expect(links()).toHaveLength(1);
});

test("requests that finish at once are not asked about, and one still running is", async () => {
  let reads = 0;
  const Running = () => <p>{useRunning(true).requests.map((r) => r.id)}</p>;
  const page = await mountWith(<Running />, () => {
    reads++;
    return ok({ requests: reads > 1 ? [{ id: "slow", started_at: "2026-12-01T10:00:00Z" }] : [] });
  });
  const first = reads;
  await page.hear("request.started", { id: "quick", started_at: "2026-12-01T10:00:00Z" });
  await page.hear("request.finished", { id: "quick" });
  await act(() => Bun.sleep(RUNNING_SETTLE_MS + 50));
  await settle();
  expect(reads).toBe(first);
  await page.hear("request.started", { id: "slow", started_at: "2026-12-01T10:00:00Z" });
  await act(() => Bun.sleep(RUNNING_SETTLE_MS + 50));
  await settle();
  expect(reads).toBe(first + 1);
  expect(page.root.textContent).toBe("slow");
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
  const page = await mountWith(<RequestsPage />, (path) => {
    if (!path.startsWith("/usage/events")) return requestsAnswer(path);
    const query = new URL(path, "http://localhost").searchParams;
    expect(query.get("device")).toBe(device);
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
  const loadGap = async () => {
    await act(async () => {
      button(page.root, "Show missing requests").dispatchEvent(new Event("click"));
    });
    await settle();
  };
  await loadGap();
  expect(page.root.textContent).toContain("model-8");
  expect(page.root.textContent.match(/Original/g)).toHaveLength(1);
  expect(page.root.textContent).toContain("every matching request");

  rows.unshift(...Array.from({ length: 51 }, (_, i) => row(110 - i)));
  await page.hear("ready");
  rows.length = 50;
  await loadGap();
  expect(page.root.textContent).not.toContain("Show missing requests");
  expect(page.root.textContent).not.toContain("Original");
  expect(page.root.textContent).toContain("model-110");
  rows.length = 0;
  await page.hear("ready");
  expect(page.root.textContent).toContain("No requests match");
});
