import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api, type ClientKey, type QuotaSourceTool } from "../kit/api";
import type { Host, Method, Reply } from "../kit/host";
import { OutsideTools } from "../kit/pages/outsideTools";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

afterEach(() => restoreDom());

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(tool: Partial<QuotaSourceTool> = {}) {
  const calls: Call[] = [];
  const keys: ClientKey[] = [];
  const t3: QuotaSourceTool = { id: "t3code", name: "T3 Code", installed: true, connected: false, ...tool };
  let made = 0;
  const answer = (call: Call): Reply<unknown> => {
    calls.push(call);
    const { method, path } = call;
    if (method === "GET" && path === "/setup/quota-source")
      return { status: 200, body: { url: "http://127.0.0.1:8317/v0/quota", tools: [{ ...t3 }] } };
    if (method === "POST" && path === "/setup/quota-source/t3code/connect") {
      made++;
      const key = { id: `q-${made}`, masked: "pq***aa", label: "T3 Code" };
      keys.push(key);
      t3.connected = true;
      t3.settings = "~/.t3/userdata/settings.json";
      return { status: 200, body: { tool: { ...t3, key }, change: "changed", key_made: true } };
    }
    if (method === "POST" && path === "/setup/quota-source/t3code/disconnect") {
      const removed = keys.splice(0).length > 0;
      t3.connected = false;
      return { status: 200, body: { tool: { ...t3 }, change: "removed", key_removed: removed } };
    }
    if (method === "GET" && path === "/quota-keys")
      return { status: 200, body: { keys: keys.map((k) => ({ ...k })) } };
    if (method === "POST" && path === "/quota-keys") {
      made++;
      const label = (call.body as { label?: string } | undefined)?.label;
      const key: ClientKey = { id: `q-${made}`, masked: `pq***${made}`, label };
      keys.push(key);
      return { status: 201, body: { key, value: `pq-secret-${made}` } };
    }
    if (method === "POST" && /^\/quota-keys\/[^/]+\/reveal$/.test(path)) {
      const key = keys.find((k) => k.id === path.split("/")[2]);
      return key
        ? { status: 200, body: { key, value: `pq-shown-${key.id}` } }
        : { status: 404, error: { code: "not_found", message: "no quota key" } };
    }
    if (method === "DELETE" && path.startsWith("/quota-keys/")) {
      const at = keys.findIndex((k) => k.id === path.split("/")[2]);
      if (at >= 0) keys.splice(at, 1);
      return { status: 204 };
    }
    return { status: 404, error: { code: "not_found", message: "no such call" } };
  };
  const host: Host = {
    call: async <T,>(method: Method, path: string, body?: unknown) =>
      answer({ method, path, body }) as Reply<T>,
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    address: "http://127.0.0.1:8317",
  };
  const kit = { host, api: api(host), unauthorized: () => {}, extensionsChanged: () => {} } as Kit;
  const mount = () =>
    mountIn(
      <KitContext.Provider value={kit}>
        <OutsideTools />
      </KitContext.Provider>,
    );
  return { calls, keys, mount };
}

const button = (root: FakeNode, label: string) => {
  const found = all(root, "button").find((b) => b.textContent.includes(label));
  if (!found) throw new Error(`no button ${label} in ${root.textContent.slice(0, 300)}`);
  return found;
};
const hasButton = (root: FakeNode, label: string) => all(root, "button").some((b) => b.textContent === label);
const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};

test("T3 Code connects in one click and disconnects", async () => {
  const w = world();
  const m = await w.mount();
  await settle();
  expect(m.root.textContent).toContain("T3 Code");
  expect(m.root.textContent).toContain("Installed on the computer pluxy runs on");
  expect(m.root.textContent).toContain("http://127.0.0.1:8317/v0/quota");
  await press(button(m.root, "Connect"));
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/setup/quota-source/t3code/connect")).toBe(
    true,
  );
  expect(m.root.textContent).toContain("Shows pluxy's quota");
  expect(m.root.textContent).toContain("Connected. T3 Code picks up the change by itself");
  expect(m.root.textContent).toContain("T3 Code");
  expect(w.keys.length).toBe(1);
  await press(button(m.root, "Disconnect"));
  expect(m.root.textContent).toContain("Disconnected. T3 Code no longer reads pluxy's quota");
  expect(m.root.textContent).toContain("Its quota key is removed.");
  expect(w.keys.length).toBe(0);
  await m.unmount();
});

test("T3 Code that is not installed offers no connect, and a key to paste instead", async () => {
  const w = world({ installed: false });
  const m = await w.mount();
  await settle();
  expect(m.root.textContent).toContain("Not found on the computer pluxy runs on");
  expect(hasButton(m.root, "Connect")).toBe(false);
  await press(button(m.root, "New quota key"));
  const input = all(m.root, "input")[0];
  if (!input) throw new Error("no name field");
  input.value = "T3 Code on my laptop";
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
  const form = all(m.root, "form")[0];
  if (!form) throw new Error("no form");
  await act(async () => {
    form.dispatchEvent(new Event("submit"));
  });
  await settle();
  expect(w.calls.find((c) => c.method === "POST" && c.path === "/quota-keys")?.body).toEqual({
    label: "T3 Code on my laptop",
  });
  expect(m.root.textContent).toContain("pq-secret-");
  expect(m.root.textContent).toContain("T3 Code on my laptop");
  await press(button(m.root, "Delete"));
  await press(button(m.root, "Yes, delete"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path.startsWith("/quota-keys/"))).toBe(true);
  expect(m.root.textContent).not.toContain("pq-secret-");
  await m.unmount();
});

test("a disconnect that removed no key does not say it did, and a settings problem shows", async () => {
  const w = world({ connected: true, problem: "settings.json is not a JSON object pluxy can change" });
  const m = await w.mount();
  await settle();
  expect(m.root.textContent).toContain("settings.json is not a JSON object pluxy can change");
  await press(button(m.root, "Disconnect"));
  expect(m.root.textContent).toContain("Disconnected. T3 Code no longer reads pluxy's quota.");
  expect(m.root.textContent).not.toContain("Its quota key is removed.");
  await m.unmount();
});

test("a quota key from the home says so and offers no Show key or Delete", async () => {
  const w = world();
  w.keys.push({ id: "q-home", masked: "pq***hh", label: "Home quota", source: "home" });
  const m = await w.mount();
  await settle();
  const row = all(m.root, "li").find((li) => li.textContent.includes("Home quota"));
  expect(row?.textContent).toContain("From your home");
  expect(row && all(row, "button")).toHaveLength(0);
  await m.unmount();
});
