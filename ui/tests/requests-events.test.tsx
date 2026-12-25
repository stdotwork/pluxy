import { afterEach, beforeEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Host, Method, Reply } from "../kit/host";
import { RequestsPage } from "../kit/pages/requests";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { mountIn, restoreDom, settle } from "./fakeDom";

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

async function openRequests(answersAtOnce = true) {
  const reads: string[] = [];
  let send: (type: string) => void = () => {};
  const bodies: Record<string, unknown> = {
    "/client-keys": { keys: [] },
    "/accounts": { accounts: [] },
    "/packages": { packages: [] },
    "/settings": { logs: { request_log: true } },
  };
  const host = {
    call: async (_method: Method, path: string): Promise<Reply<unknown>> => {
      const followed = FOLLOWED.includes(path);
      if (followed) reads.push(path);
      if (followed && !answersAtOnce) await new Promise(() => {});
      if (path.startsWith("/usage/events"))
        return { status: 200, body: { enabled: true, events: [], next: 0, more: false, lost: false } };
      return { status: 200, body: bodies[path] ?? {} };
    },
    events: (_types: readonly string[], on: (event: CoreEvent) => void) => {
      send = (type) => on({ id: 1, type, at: "2026-12-01T10:00:00Z" });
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
  await mountIn(
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={privacyMasks(false)}>
        <RequestsPage />
      </PrivacyContext.Provider>
    </KitContext.Provider>,
  );
  await settle();
  const hear = async (type: string) => {
    reads.length = 0;
    await act(async () => send(type));
    await settle();
    return [...reads].sort();
  };
  return { reads, hear };
}

test("Requests reads the key names and settings again on a change, and when its stream opens again", async () => {
  const { reads, hear } = await openRequests();
  expect([...reads].sort()).toEqual(FOLLOWED);
  expect(await hear("config.changed")).toEqual(FOLLOWED);
  expect(await hear("ready")).toEqual(FOLLOWED);
});

test("a stream that opens during the first read does not start a second one", async () => {
  const { reads, hear } = await openRequests(false);
  expect([...reads].sort()).toEqual(FOLLOWED);
  expect(await hear("ready")).toEqual([]);
});
