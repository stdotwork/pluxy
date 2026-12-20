import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api, type ClientKey, type UsageEvent } from "../kit/api";
import type { CoreSettings } from "../kit/api/settings";
import type { CallOptions, Host, Method, Reply } from "../kit/host";
import { AccessPage } from "../kit/pages/access";
import { PrivacyState } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";
import { SETTINGS_SCHEMA } from "./settingsSchema";

const local = { id: "key-1", label: "Claude Code", masked: "sk…01" };
const other = { id: "key-2", label: "Codex", masked: "sk…02" };
const home: ClientKey = { id: "key-3", label: "Home tools", masked: "sk…03", source: "home" };
const latest = "2026-12-20T08:00:00.000Z";

const unmounts: Array<() => Promise<void>> = [];
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
});

async function openAccess(older?: string) {
  let keys: ClientKey[] = [local, other, home];
  let etag = '"first"';
  const value = crypto.randomUUID();
  const writes: { method: Method; path: string; match?: string }[] = [];
  const copied: string[] = [];
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: { clipboard: { writeText: async (text: string) => copied.push(text) } },
  });
  const events: UsageEvent[] = [
    {
      seq: 2,
      timestamp: "2026-12-20T07:00:00.000Z",
      model: "test/model",
      key_id: local.id,
      failed: false,
      latency_ms: 20,
      tokens: { input_tokens: 1, output_tokens: 1, total_tokens: 2 },
    },
    {
      seq: 1,
      timestamp: latest,
      model: "test/model",
      key_id: local.id,
      failed: false,
      latency_ms: 20,
      tokens: { input_tokens: 1, output_tokens: 1, total_tokens: 2 },
    },
  ];
  const settings = {
    from_this_computer: true,
    management_allow_remote: false,
  } satisfies Partial<CoreSettings>;
  const respond = (method: Method, path: string, options?: CallOptions): Reply<unknown> => {
    if (method !== "GET") writes.push({ method, path, match: options?.ifMatch });
    if (path === "/settings/schema") return { status: 200, body: SETTINGS_SCHEMA };
    if (path === "/settings") return { status: 200, body: settings };
    if (path === "/config") return { status: 200, body: { format: "json", hash: "config", content: "{}" } };
    if (path === "/status") return { status: 200, body: { extensions: [] } };
    if (path === "/client-keys") return { status: 200, body: { keys }, etag };
    if (path === "/usage/events?before=0&limit=200") {
      return { status: 200, body: { enabled: true, events, next: 1, lost: false, more: !!older } };
    }
    if (older && path === "/usage/events?before=0&limit=1&key_id=key-2") {
      const event = { ...events[0], timestamp: older, key_id: other.id };
      return { status: 200, body: { enabled: true, events: [event], next: 0, lost: false, more: false } };
    }
    if (method === "POST" && path === "/client-keys/key-1/reveal") {
      return { status: 200, body: { key: local, value } };
    }
    if (method === "DELETE" && path === "/client-keys/key-1") {
      if (options?.ifMatch !== etag) return { status: 412, error: { code: "conflict", message: "Changed" } };
      keys = keys.filter((key) => key.id !== local.id);
      etag = '"removed"';
      return { status: 204 };
    }
    return { status: 404, error: { code: "not_found", message: "No such endpoint" } };
  };
  const host: Host = {
    call<T>(method: Method, path: string, _body?: unknown, options?: CallOptions) {
      return Promise.resolve(respond(method, path, options) as Reply<T>);
    },
    features: new Set(),
    prefs: { get: () => null, set: () => {} },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
  };
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } } },
    privacy: new PrivacyState(false, () => {}),
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      <AccessPage />
    </KitContext.Provider>,
  );
  unmounts.push(page.unmount);
  return {
    ...page,
    copied,
    writes,
    value,
    renameElsewhere() {
      keys = keys.map((key) => (key.id === local.id ? { ...key, label: "Renamed elsewhere" } : key));
      etag = '"renamed"';
    },
  };
}

const attr = (node: FakeNode, key: string) => node.attributes.find((a) => a.name === key)?.value;

const namedButton = (root: FakeNode, name: string) => {
  const found = all(root, "button").find((node) => attr(node, "aria-label") === name);
  if (!found) throw new Error(`Missing button ${name}`);
  return found;
};

async function press(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
}

test("client keys stay masked before and after copying and show the latest recorded use", async () => {
  const page = await openAccess();
  expect(page.text()).toContain(local.masked);
  expect(page.text()).toContain("Last recorded use");
  expect(all(page.root, "time").map((node) => attr(node, "dateTime"))).toEqual([latest]);
  expect(page.text()).not.toContain(page.value);
  expect(page.writes).toEqual([]);

  await press(namedButton(page.root, "Copy key for Claude Code"));
  expect(page.writes).toEqual([{ method: "POST", path: "/client-keys/key-1/reveal" }]);
  expect(page.copied).toEqual([page.value]);
  expect(page.text()).toContain("Copied");
  expect(page.text()).not.toContain(page.value);
});

test("revoke waits for confirmation, sends the list version, and protects the only local key", async () => {
  const page = await openAccess();
  const start = () => press(namedButton(page.root, "Revoke key for Claude Code"));
  await start();
  await press(button(page.root, "Cancel"));
  expect(page.writes).toEqual([]);

  await start();
  await press(button(page.root, "Yes, revoke key"));
  expect(page.writes).toEqual([{ method: "DELETE", path: "/client-keys/key-1", match: '"first"' }]);
  expect(page.text()).not.toContain(local.masked);
  expect(namedButton(page.root, "Revoke key for Codex").disabled).toBe(true);
  expect(page.text()).toContain("Add another key before revoking this one.");
});

test("a key renamed after appearing on the page is kept and listed with its new label", async () => {
  const page = await openAccess();
  await press(namedButton(page.root, "Revoke key for Claude Code"));
  page.renameElsewhere();
  await press(button(page.root, "Yes, revoke key"));
  expect(page.writes).toEqual([{ method: "DELETE", path: "/client-keys/key-1", match: '"first"' }]);
  expect(page.text()).toContain("The key list changed.");
  expect(page.text()).toContain("Renamed elsewhere");
  expect(page.text()).toContain(local.masked);
});

test("a key outside the latest page of requests still shows its last recorded use", async () => {
  const earlier = "2026-11-21T08:00:00.000Z";
  const page = await openAccess(earlier);
  expect(all(page.root, "time").map((node) => attr(node, "dateTime"))).toEqual([latest, earlier]);
  expect(page.text()).toContain("Recent use unavailable");
  expect(page.text()).toContain("You can also revoke a key here.");
});
