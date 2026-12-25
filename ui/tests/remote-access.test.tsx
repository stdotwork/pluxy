import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api, type NetworkMethod, type NetworkStatus } from "../kit/api";
import { Toasts } from "../kit/base/toasts";
import { createEventHub } from "../kit/events";
import type { Host, Method, Reply } from "../kit/host";
import { buildNav } from "../kit/nav";
import { corePages } from "../kit/pages/core";
import { type RemoteAccessOptions, RemoteAccessPage } from "../kit/pages/remoteAccess";
import { PrivacyState } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const u of unmounts.splice(0)) await u();
  restoreDom();
});

const local = (listen: string): NetworkMethod => ({
  id: "local",
  label: "Local network",
  state: listen.startsWith("127.") ? "loopback" : "reachable",
  problem: listen.startsWith("127.")
    ? {
        code: "loopback",
        message: "core listens only on this computer",
        fix: "pluxy serve --listen 0.0.0.0:7589",
      }
    : undefined,
  notes: null,
  addresses: listen.startsWith("127.") ? null : [{ url: "http://192.168.1.20:7589", kind: "home" }],
  peers: null,
  detail: { listen, scheme: "http" },
});

const tailscale = (share: NetworkMethod["share"], state = "running"): NetworkMethod => ({
  id: "tailscale",
  label: "Tailscale",
  state,
  notes: null,
  addresses: share?.state === "on" ? [{ url: share.url ?? "", kind: "tailnet" }] : [],
  peers: [{ name: "laptop", addresses: ["100.64.0.2"], online: true, os: "macOS" }],
  share,
  detail: { tailnet: "lab.ts.net", magic_dns: true, https: true, self: { name: "homebox" } },
});

const SHARED = "https://homebox.lab.ts.net";

type Call = { method: Method; path: string };

function world(
  start: NetworkStatus,
  fail?: { status: number; code: string; message: string; fix?: string },
  options?: RemoteAccessOptions,
) {
  const calls: Call[] = [];
  const state = { status: start };
  const reply = <T,>(status: number, body?: unknown) => ({ status, body }) as Reply<T>;
  const setTailscale = (m: NetworkMethod) => {
    state.status = { methods: state.status.methods.map((x) => (x.id === m.id ? m : x)) };
    return m;
  };
  const host: Host = {
    call: async <T,>(method: Method, path: string) => {
      calls.push({ method, path });
      if (method === "GET" && path === "/network") return reply<T>(200, state.status);
      if (path === "/network/tailscale/share") {
        if (fail) return { status: fail.status, error: fail } as Reply<T>;
        const on = method === "POST";
        return reply<T>(
          200,
          setTailscale(
            tailscale(on ? { state: "on", url: SHARED, target: "http://127.0.0.1:7589" } : { state: "off" }),
          ),
        );
      }
      return { status: 404, error: { code: "not_found", message: "no such call" } } as Reply<T>;
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    address: "http://127.0.0.1:7589",
    events: () => () => {},
  };
  const kit = {
    toasts: new Toasts({ set: () => 0, clear: () => {}, now: () => 0 }),
    host,
    api: api(host),
    privacy: new PrivacyState(false, () => {}),
    unauthorized: () => {},
    extensionsChanged: () => {},
    events: createEventHub(host),
  } as Kit;
  const mount = async () => {
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <RemoteAccessPage options={options} />
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  return { calls, state, mount };
}

const shareSwitch = (root: FakeNode) =>
  all(root, "input").find((i) =>
    i.attributes.some((a) => a.name === "role" && a.value === "switch"),
  ) as FakeNode;

const flip = async (input: FakeNode, checked: boolean) => {
  await act(async () => {
    input.checked = checked;
    input.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await settle();
};

const press = async (root: FakeNode, label: string) => {
  const b = all(root, "button").find((n) => n.textContent === label);
  if (!b) throw new Error(`no button labelled ${label}`);
  await act(async () => {
    b.dispatchEvent(new Event("click", { bubbles: true }));
  });
  await settle();
};

test("shows how other computers reach pluxy, and shares it on the tailnet", async () => {
  const w = world({ methods: [local("127.0.0.1:7589"), tailscale({ state: "off" })] });
  const m = await w.mount();
  expect(m.text()).toContain("pluxy listens on 127.0.0.1:7589 over http.");
  expect(m.text()).not.toContain("firewall");
  expect(m.text()).toContain("To fix: pluxy serve --listen 0.0.0.0:7589");
  expect(m.text()).toContain("On tailnet lab.ts.net as homebox.");
  expect(m.text()).toContain("Not shared");
  expect(m.text()).toContain("1 of 1 online");
  expect(m.text()).toContain("laptop");
  await flip(shareSwitch(m.root), true);
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/network/tailscale/share")).toBe(true);
  expect(m.text()).toContain(`Shared at ${SHARED}.`);
  expect(m.text()).toContain("Shared on tailnet");
  expect(shareSwitch(m.root).checked).toBe(true);
});

test("asks before it stops sharing, and keeps sharing when told to", async () => {
  const w = world({
    methods: [
      local("127.0.0.1:7589"),
      tailscale({ state: "on", url: SHARED, target: "http://127.0.0.1:7589" }),
    ],
  });
  const m = await w.mount();
  await flip(shareSwitch(m.root), false);
  const dialog = all(m.root, "dialog")[0] as FakeNode;
  expect(dialog.textContent).toContain(`Devices linked to this pluxy through ${SHARED} go offline`);
  await press(dialog, "Keep sharing");
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  expect(shareSwitch(m.root).checked).toBe(true);
  await flip(shareSwitch(m.root), false);
  await press(all(m.root, "dialog")[0] as FakeNode, "Stop sharing");
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/network/tailscale/share")).toBe(true);
  expect(m.text()).not.toContain(`Shared at ${SHARED}`);
});

test("shows a broken share and keeps the stop control available while Tailscale is down", async () => {
  const method = tailscale({ state: "trouble", url: SHARED }, "not_running");
  const w = world({ methods: [method] });
  const m = await w.mount();
  expect(m.text()).toContain("Share needs attention");
  expect(m.text()).toContain(`Shared at ${SHARED}, but the share does not work now.`);
  expect(shareSwitch(m.root).checked).toBe(true);
  await flip(shareSwitch(m.root), false);
  await press(all(m.root, "dialog")[0] as FakeNode, "Stop sharing");
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(true);
});

test("says what fixes a share Tailscale refuses, and reads the network again", async () => {
  const w = world(
    { methods: [local("127.0.0.1:7589"), tailscale({ state: "off" })] },
    {
      status: 409,
      code: "magic_dns_off",
      message: "MagicDNS is off on this tailnet",
      fix: "turn on MagicDNS in the Tailscale admin console",
    },
  );
  const m = await w.mount();
  const reads = () => w.calls.filter((c) => c.method === "GET").length;
  const before = reads();
  await flip(shareSwitch(m.root), true);
  expect(m.text()).toContain("MagicDNS is off on this tailnet");
  expect(m.text()).toContain("To fix: turn on MagicDNS in the Tailscale admin console");
  expect(reads()).toBeGreaterThan(before);
});

test("offers a local address to try even when Tailscale cannot share", async () => {
  const w = world({ methods: [local("0.0.0.0:7589"), tailscale({ state: "off" }, "not_running")] });
  const m = await w.mount();
  expect(m.text()).not.toContain("Other computers on your network can reach pluxy.");
  expect(m.text()).toContain("http://192.168.1.20:7589");
  expect(m.text()).toContain("From another computer on your network, try an address from the list.");
  expect(m.text()).toContain("A firewall or your network settings may block the connection.");
  expect(m.text()).toContain("Tailscale has to run on this computer first.");
});

test("Remote access lives under Settings", () => {
  expect(buildNav(corePages()).sections.find((s) => s.id === "remote")?.address).toBe("settings/remote");
});

test("the app's own Tailscale setup shows in the Tailscale group, in place of the sign-in link", async () => {
  const signedOut = tailscale({ state: "off" }, "logged_out");
  signedOut.detail = { login_url: "https://login.tailscale.com/a/abc" };
  const refreshes: (() => void)[] = [];
  const w = world({ methods: [local("127.0.0.1:7589"), signedOut] }, undefined, {
    tailscaleSetup: (refresh) => {
      refreshes.push(refresh);
      return <p>app setup row</p>;
    },
  });
  const m = await w.mount();
  expect(m.text()).toContain("app setup row");
  expect(all(m.root, "a").some((a) => a.textContent === "Sign in to Tailscale")).toBe(false);
  const reads = () => w.calls.filter((c) => c.method === "GET").length;
  const before = reads();
  await act(async () => refreshes[refreshes.length - 1]?.());
  await settle();
  expect(reads()).toBeGreaterThan(before);
});

test("the web panel, with no app setup, links to Tailscale's sign-in page", async () => {
  const signedOut = tailscale({ state: "off" }, "logged_out");
  signedOut.detail = { login_url: "https://login.tailscale.com/a/abc" };
  const w = world({ methods: [local("127.0.0.1:7589"), signedOut] });
  const m = await w.mount();
  const link = all(m.root, "a").find((a) => a.textContent === "Sign in to Tailscale");
  expect(link?.attributes.find((a) => a.name === "href")?.value).toBe("https://login.tailscale.com/a/abc");
});
