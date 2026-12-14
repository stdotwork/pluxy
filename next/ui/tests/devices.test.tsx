import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import {
  type Account,
  api,
  type DeviceRemoved,
  type DevicesReply,
  type LinkStatus,
  type NoAddressWhy,
} from "../kit/api";
import { Toasts } from "../kit/base/toasts";
import { type CoreEvent, createEventHub } from "../kit/events";
import { homeLinkStatus } from "../kit/homeLink";
import type { Feature, Host, Method, NearbyHome, Reply } from "../kit/host";
import { endedText } from "../kit/pages/deviceLink";
import { DevicesPage } from "../kit/pages/devices";
import {
  devicesMode,
  lentRows,
  linkAddress,
  linkCommand,
  osName,
  sortedDevices,
} from "../kit/pages/devices.helpers";
import { PrivacyState } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const u of unmounts.splice(0)) await u();
  restoreDom();
});

const LATER = new Date(Date.now() + 9 * 60_000).toISOString();
const EARLIER = new Date(Date.now() - 5 * 60_000).toISOString();

const none: LinkStatus = { state: "none", core_id: "c".repeat(32), name: "server" };
const standalone = (): DevicesReply => ({
  linking: { open: false },
  devices: [],
  requests: [],
  accounts: [],
  addresses: [
    { url: "http://100.100.7.7:7589", kind: "tailnet" },
    { url: "http://192.168.1.20:7589", kind: "home" },
  ],
  reachable: true,
});
const closedHome = (why: NoAddressWhy): Pick<DevicesReply, "addresses" | "reachable" | "why"> => ({
  addresses: [],
  reachable: false,
  why,
});

const laptop = {
  id: "d".repeat(32),
  name: "work laptop",
  os: "darwin",
  version: "1.4.0",
  match: "amber-otter-maple",
  linked_at: EARLIER,
  online: true,
  since: EARLIER,
  last_seen: EARLIER,
  address: "192.168.1.30",
};

const server = {
  core_id: "b".repeat(32),
  name: "server",
  address: "http://192.168.1.20:7589",
  version: "1.4.0",
};

const linked: LinkStatus = {
  state: "linked",
  core_id: "c".repeat(32),
  name: "laptop",
  home: server,
  match: "amber-otter-maple",
  linked_at: EARLIER,
  connection: "online",
  since: EARLIER,
};

const request = {
  id: "req1",
  core_id: "e".repeat(32),
  name: "desk",
  os: "linux",
  version: "1.4.0",
  match: "prairie-dune-quill",
  address: "192.168.1.31",
  asked_at: EARLIER,
  expires_at: LATER,
};

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(opts: {
  devices: DevicesReply;
  link?: LinkStatus;
  address?: string;
  sharing?: boolean;
  removed?: DeviceRemoved;
  accounts?: Account[];
  linkError?: { status: number; code: string; message: string };
  homeTold?: boolean;
  nearby?: NearbyHome[];
}) {
  const calls: Call[] = [];
  const state = { devices: opts.devices, link: opts.link ?? none };
  const stream: { on?: (e: CoreEvent) => void } = {};
  const reply = <T,>(status: number, body?: unknown) => ({ status, body }) as Reply<T>;
  const host: Host = {
    call: async <T,>(method: Method, path: string, body?: unknown) => {
      calls.push({ method, path, body });
      if (method === "GET" && path === "/devices") return reply<T>(200, state.devices);
      if (method === "GET" && path === "/link") return reply<T>(200, state.link);
      if (method === "GET" && path === "/accounts") return reply<T>(200, { accounts: opts.accounts ?? [] });
      if (method === "POST" && path === "/devices/linking") {
        state.devices = { ...state.devices, linking: { open: true, until: LATER } };
        return reply<T>(200, state.devices.linking);
      }
      if (method === "DELETE" && path === "/devices/linking") {
        state.devices = { ...state.devices, linking: { open: false }, requests: [] };
        return reply<T>(200, state.devices.linking);
      }
      if (method === "POST" && path.endsWith("/approve")) {
        state.devices = { ...state.devices, requests: [], devices: [{ ...laptop, name: "desk" }] };
        return reply<T>(200, { device: state.devices.devices[0] });
      }
      if (method === "POST" && path.endsWith("/decline")) {
        state.devices = { ...state.devices, requests: [] };
        return reply<T>(204);
      }
      if (method === "POST" && path === "/link") {
        if (opts.linkError) {
          const e = opts.linkError;
          return { status: e.status, error: { code: e.code, message: e.message } } as Reply<T>;
        }
        state.link = {
          ...state.link,
          state: "waiting",
          home: server,
          match: "amber-otter-maple",
          expires_at: LATER,
        };
        return reply<T>(202, state.link);
      }
      if (method === "DELETE" && path === "/link") {
        const was = state.link;
        state.link = {
          state: "none",
          core_id: was.core_id,
          name: was.name,
          ended: { why: "unlinked", at: new Date().toISOString(), home: server, message: "unlinked here" },
        };
        return reply<T>(200, { ...state.link, home_told: opts.homeTold ?? true });
      }
      if (method === "DELETE" && path.startsWith("/devices/")) {
        state.devices = { ...state.devices, devices: [] };
        return reply<T>(200, opts.removed ?? { device: laptop });
      }
      return { status: 404, error: { code: "not_found", message: "no such call" } } as Reply<T>;
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set<Feature>(opts.sharing ? ["sharing"] : []),
    address: opts.address ?? "http://192.168.1.20:7589",
    homesNearby: opts.nearby ? async () => opts.nearby ?? [] : undefined,
    events: (_types, on) => {
      stream.on = on;
      return () => {
        stream.on = undefined;
      };
    },
  };
  const toasts = new Toasts({ set: () => 0, clear: () => {}, now: () => 0 });
  const kit = {
    toasts,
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
        <DevicesPage />
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  const emit = async (type: string) => {
    await act(async () => {
      stream.on?.({ id: 1, at: new Date().toISOString(), type });
    });
    await settle();
  };
  const click = async (node: FakeNode) => {
    await act(async () => {
      node.dispatchEvent(new Event("click"));
    });
    await settle();
  };
  const reads = (path: string) => calls.filter((c) => c.method === "GET" && c.path === path).length;
  const type = async (node: FakeNode, value: string) => {
    node.value = value;
    await act(async () => {
      node.dispatchEvent(new Event("input"));
    });
  };
  const submit = async (node: FakeNode) => {
    await act(async () => {
      node.dispatchEvent(new Event("submit"));
    });
    await settle();
  };
  return { calls, state, mount, emit, click, reads, toasts, type, submit };
}

test("a pluxy is a device once it asked a home, a home once it takes requests or has devices, else standalone", () => {
  expect(devicesMode(standalone(), none).kind).toBe("standalone");
  expect(devicesMode({ ...standalone(), linking: { open: true, until: LATER } }, none).kind).toBe("home");
  expect(devicesMode({ ...standalone(), devices: [laptop] }, none).kind).toBe("home");
  expect(devicesMode({ ...standalone(), requests: [request] }, none).kind).toBe("home");
  expect(devicesMode(standalone(), { ...none, state: "waiting" }).kind).toBe("device");
  expect(devicesMode(standalone(), { ...none, state: "linked" }).kind).toBe("device");
});

test("the command takes the best address core lists, and the browser's address only when core lists none", () => {
  const listed = standalone();
  expect(linkAddress("http://127.0.0.1:7589", listed)).toEqual({
    kind: "listed",
    addresses: listed.addresses,
  });
  expect(linkAddress("http://192.168.1.20:7589", listed).kind).toBe("listed");
  const none = closedHome("loopback");
  expect(linkAddress("https://pluxy.example.com/", none)).toEqual({
    kind: "reached",
    address: "https://pluxy.example.com",
  });
  expect(linkAddress("http://127.0.0.1:7589", none)).toEqual({ kind: "closed", why: "loopback" });
  expect(linkAddress("http://localhost:7589", closedHome("needs_https"))).toEqual({
    kind: "closed",
    why: "needs_https",
  });
  expect(linkAddress(undefined, { addresses: [] })).toEqual({ kind: "closed", why: "no_address" });
  expect(linkCommand("http://192.168.1.20:7589")).toBe("pluxy link http://192.168.1.20:7589");
});

test("operating systems read as people name them, devices online first", () => {
  expect(osName("darwin")).toBe("macOS");
  expect(osName("linux")).toBe("Linux");
  expect(osName("plan9")).toBe("plan9");
  expect(osName(undefined)).toBeUndefined();
  const off = { ...laptop, id: "a".repeat(32), name: "attic", online: false };
  expect(sortedDevices([off, laptop]).map((d) => d.name)).toEqual(["work laptop", "attic"]);
});

test("lent accounts are named from the account list, and fall back to their ID", () => {
  const rows = lentRows(
    [
      { id: "acc-1", lent: true },
      { id: "acc-2", lent: false, why: "it needs signing in again on the home" },
    ],
    [
      {
        id: "acc-1",
        source: "login",
        state: "ok",
        refreshable: true,
        label: "Work Claude",
        extension: "pluxy/claude",
      },
    ],
  );
  expect(rows).toEqual([
    {
      id: "acc-1",
      name: "Work Claude",
      extension: "pluxy/claude",
      account: expect.objectContaining({ id: "acc-1" }),
      lent: true,
      why: undefined,
    },
    {
      id: "acc-2",
      name: "acc-2",
      extension: undefined,
      account: undefined,
      lent: false,
      why: "it needs signing in again on the home",
    },
  ]);
});

test("standalone offers both choices; letting a device link shows the command with the best address", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  expect(m.text()).toContain("Let your other computers link to this pluxy");
  expect(m.text()).toContain("Link this pluxy to your home");
  await w.click(button(m.root, "Let a device link"));
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/devices/linking")).toBe(true);
  expect(m.text()).toContain("Taking link requests");
  expect(m.text()).toContain("pluxy link http://100.100.7.7:7589");
  expect(m.text()).toContain("Closes in 9m");
  await w.click(button(m.root, "Stop"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/devices/linking")).toBe(true);
  expect(m.text()).toContain("Let your other computers link to this pluxy");
});

test("the other addresses can be chosen, and the command follows the choice", async () => {
  const w = world({ devices: { ...standalone(), linking: { open: true, until: LATER } } });
  const m = await w.mount();
  expect(m.text()).toContain("Tailnet 100.100.7.7");
  expect(m.text()).toContain("Home network 192.168.1.20");
  const other = all(m.root, "input").find((i) => i.value === "http://192.168.1.20:7589");
  expect(other).toBeDefined();
  await act(async () => {
    (other as FakeNode).dispatchEvent(new Event("change"));
  });
  await settle();
  expect(m.text()).toContain("pluxy link http://192.168.1.20:7589");
  expect(m.text()).not.toContain("pluxy link http://100.100.7.7:7589");
});

test("a home that only listens on this computer warns, and points to Network and Sharing", async () => {
  const w = world({
    devices: { ...standalone(), ...closedHome("loopback"), linking: { open: true, until: LATER } },
    address: "http://127.0.0.1:7589",
    sharing: true,
  });
  const m = await w.mount();
  expect(m.text()).toContain("only listens on this computer");
  expect(m.text()).not.toContain("pluxy link http");
  const hrefOf = (name: string) =>
    all(m.root, "a")
      .find((a) => a.textContent === name)
      ?.attributes.find((a) => a.name === "href")?.value;
  expect(hrefOf("Open to other computers")).toBe("#/settings/network");
  expect(hrefOf("Sharing")).toBe("#/settings/sharing");
});

test("the web panel offers no Sharing link, and a core behind a proxy keeps the address the page reached", async () => {
  const w = world({
    devices: { ...standalone(), ...closedHome("loopback"), linking: { open: true, until: LATER } },
    address: "http://127.0.0.1:7589",
  });
  const m = await w.mount();
  expect(all(m.root, "a").some((a) => a.textContent === "Sharing")).toBe(false);
  expect(m.text()).toContain("Turn on Open to other computers, then come back here.");
  const proxied = world({
    devices: { ...standalone(), ...closedHome("loopback"), linking: { open: true, until: LATER } },
    address: "https://pluxy.example.com",
  });
  const p = await proxied.mount();
  expect(p.text()).toContain("pluxy link https://pluxy.example.com");
  expect(p.text()).not.toContain("only listens on this computer");
});

test("a home whose addresses a device would refuse over plain http says to use https", async () => {
  const w = world({
    devices: { ...standalone(), ...closedHome("needs_https"), linking: { open: true, until: LATER } },
    address: "http://127.0.0.1:7589",
  });
  const m = await w.mount();
  expect(m.text()).toContain("only over https");
  expect(m.text()).not.toContain("pluxy link http");
});

test("a waiting request shows its phrase and where it comes from, and Approve links it", async () => {
  const w = world({
    devices: {
      ...standalone(),
      linking: { open: true, until: LATER },
      requests: [{ ...request, replaces: "old desk" }],
    },
  });
  const m = await w.mount();
  expect(m.text()).toContain("prairie-dune-quill");
  expect(m.text()).toContain("Check that your device shows the same three words");
  expect(m.text()).toContain("from 192.168.1.31");
  expect(m.text()).toContain("Linux");
  expect(m.text()).toContain("Approving it unlinks old desk");
  await w.click(button(m.root, "Approve"));
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/devices/requests/req1/approve")).toBe(true);
  expect(m.text()).not.toContain("prairie-dune-quill");
  expect(m.text()).toContain("Online");
});

test("Decline turns a request down", async () => {
  const w = world({
    devices: { ...standalone(), linking: { open: true, until: LATER }, requests: [request] },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Decline"));
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/devices/requests/req1/decline")).toBe(true);
  expect(m.text()).not.toContain("prairie-dune-quill");
});

test("devices.changed and link.changed read the page again", async () => {
  const w = world({ devices: { ...standalone(), linking: { open: true, until: LATER } } });
  const m = await w.mount();
  expect(m.text()).not.toContain("prairie-dune-quill");
  const before = w.reads("/devices");
  w.state.devices = { ...w.state.devices, requests: [request] };
  await w.emit("devices.changed");
  expect(w.reads("/devices")).toBe(before + 1);
  expect(m.text()).toContain("prairie-dune-quill");
  await w.emit("link.changed");
  expect(w.reads("/devices")).toBe(before + 2);
  await w.emit("account.changed");
  expect(w.reads("/devices")).toBe(before + 2);
});

test("a device row says whether it is online, and Remove asks first", async () => {
  const offline = { ...laptop, id: "f".repeat(32), name: "attic", online: false, since: undefined };
  const w = world({ devices: { ...standalone(), devices: [laptop, offline] } });
  const m = await w.mount();
  expect(m.text()).toContain("work laptop");
  expect(m.text()).toContain("Online");
  expect(m.text()).toContain("Connected 5m ago");
  expect(m.text()).toContain("macOS");
  expect(m.text()).toContain("pluxy 1.4.0");
  expect(m.text()).toContain("Offline");
  expect(m.text()).toContain("Last seen 5m ago");
  const removes = all(m.root, "button").filter((b) => b.textContent === "Remove");
  expect(removes.length).toBe(2);
  await w.click(removes[0] as FakeNode);
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  expect(m.text()).toContain("Unlink work laptop?");
  await w.click(button(m.root, "Yes, remove"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === `/devices/${laptop.id}`)).toBe(true);
  expect(w.toasts.list.map((n) => ("title" in n ? n.title : ""))).toEqual(["work laptop is unlinked."]);
});

test("a device row lists the providers it lacks and what to do", async () => {
  const lacking = { ...laptop, missing_providers: ["pluxy/codex", "acme/other"] };
  const fine = { ...laptop, id: "f".repeat(32), name: "attic" };
  const w = world({ devices: { ...standalone(), devices: [lacking, fine] } });
  const m = await w.mount();
  const text = m.text();
  expect(text).toContain("Missing on this device: pluxy/codex, acme/other");
  expect(text).toContain("installs a provider by itself");
  expect(text).toContain("pluxy ext install <id> on work laptop");
  expect(text.split("Missing on this device").length).toBe(2);
});

test("a device row lists the providers it lacks, an offline one as last reported", async () => {
  const lacking = { ...laptop, missing_providers: ["pluxy/codex"], missing_reported_at: EARLIER };
  const attic = {
    ...laptop,
    id: "f".repeat(32),
    name: "attic",
    online: false,
    since: undefined,
    missing_providers: ["acme/other"],
    missing_reported_at: EARLIER,
  };
  const fine = { ...laptop, id: "a".repeat(32), name: "den" };
  const w = world({ devices: { ...standalone(), devices: [lacking, attic, fine] } });
  const m = await w.mount();
  const text = m.text();
  expect(text).toContain("Missing on this device: pluxy/codex");
  expect(text).toContain("Missing as last reported 5m ago: acme/other");
  expect(text).toContain("pluxy ext install <id> on work laptop");
  expect(text).toContain("pluxy ext install <id> on attic");
  expect(text.split("Missing").length).toBe(3);
});

test("keys the removed device was lent are listed to replace", async () => {
  const w = world({
    devices: { ...standalone(), devices: [laptop] },
    removed: {
      device: laptop,
      keys: [
        { id: "acc-9", extension: "pluxy/claude", name: "Claude key", why: "an API key does not expire" },
      ],
    },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Remove"));
  await w.click(button(m.root, "Yes, remove"));
  expect(m.text()).toContain("was lent keys that keep working");
  expect(m.text()).toContain("Claude key");
  expect(m.text()).toContain("an API key does not expire");
  await w.click(button(m.root, "Dismiss"));
  expect(m.text()).not.toContain("Claude key");
});

test("the accounts a home lends show lent or the reason they are not", async () => {
  const w = world({
    devices: {
      ...standalone(),
      devices: [laptop],
      accounts: [
        { id: "acc-1", lent: true },
        { id: "acc-2", lent: false, why: "its provider cannot lend accounts" },
      ],
    },
    accounts: [{ id: "acc-1", source: "login", state: "ok", refreshable: true, label: "Work Claude" }],
  });
  const m = await w.mount();
  expect(m.text()).toContain("Accounts your devices use");
  expect(m.text()).toContain("Work Claude");
  expect(m.text()).toContain("Lent");
  expect(m.text()).toContain("Not lent");
  expect(m.text()).toContain("its provider cannot lend accounts");
});

test("a home with devices and no accounts says there is nothing to lend yet", async () => {
  const w = world({ devices: { ...standalone(), devices: [laptop] } });
  const m = await w.mount();
  expect(m.text()).toContain("This pluxy has no accounts to lend yet.");
});

test("linking to a home asks with the address and name, then shows the phrase while it waits", async () => {
  const w = world({ devices: standalone(), link: { ...none, name: "laptop" } });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  const [address, name] = all(m.root, "input");
  await w.submit(all(m.root, "form")[0] as FakeNode);
  expect(m.text()).toContain("Give your home's address.");
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/link")).toBe(false);
  expect(name?.attributes.find((a) => a.name === "placeholder")?.value).toBe("laptop");
  await w.type(address as FakeNode, " 192.168.1.20 ");
  await w.type(name as FakeNode, "work laptop");
  await w.submit(all(m.root, "form")[0] as FakeNode);
  expect(w.calls.find((c) => c.method === "POST" && c.path === "/link")?.body).toEqual({
    address: "192.168.1.20",
    name: "work laptop",
  });
  expect(m.text()).toContain("amber-otter-maple");
  expect(m.text()).toContain("Waiting for server to approve");
  expect(m.text()).toContain("pluxy device approve amber-otter-maple");
  await w.click(button(m.root, "Cancel request"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/link")).toBe(true);
  expect(m.text()).toContain("This pluxy was unlinked from server");
});

test("a home that takes no requests, or that nothing answers at, is said in plain words", async () => {
  for (const [code, says] of [
    ["link_closed", "That pluxy is not taking link requests now."],
    ["home_unreachable", "Nothing answered at that address."],
    ["invalid_request", "plain http goes only to this computer"],
  ] as const) {
    const w = world({
      devices: standalone(),
      linkError: {
        status: code === "home_unreachable" ? 502 : 400,
        code,
        message: "plain http goes only to this computer",
      },
    });
    const m = await w.mount();
    await w.click(button(m.root, "Link to a home"));
    await w.type(all(m.root, "input")[0] as FakeNode, "example.com");
    await w.submit(all(m.root, "form")[0] as FakeNode);
    expect(m.text()).toContain(says);
    await m.unmount();
  }
});

test("the app offers the pluxy machines it finds on the tailnet as the address", async () => {
  const w = world({
    devices: standalone(),
    nearby: [{ name: "server", address: "https://server.tail1234.ts.net" }],
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  await w.click(button(m.root, "Look on Tailscale"));
  await w.click(button(m.root, "server"));
  expect(all(m.root, "input")[0]?.value).toBe("https://server.tail1234.ts.net");
});

test("the panel offers no tailnet lookup", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  expect(m.text()).not.toContain("Look on Tailscale");
});

test("a linked device shows its home, the connection and when it linked, and Unlink asks first", async () => {
  const w = world({ devices: standalone(), link: linked });
  const m = await w.mount();
  expect(m.text()).toContain("Your home");
  expect(m.text()).toContain("server");
  expect(m.text()).toContain("Online");
  expect(m.text()).toContain("At http://192.168.1.20:7589");
  expect(m.text()).toContain("Linked 5m ago");
  expect(m.text()).not.toContain("Let your other computers link");
  await w.click(button(m.root, "Unlink"));
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  await w.click(button(m.root, "Yes, unlink"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/link")).toBe(true);
  expect(m.text()).toContain("Let your other computers link");
  expect(m.text()).not.toContain("could not be reached");
});

test("an offline device says the last error, and an unlink the home did not hear says so", async () => {
  const w = world({
    devices: standalone(),
    link: { ...linked, connection: "offline", last_error: "the home cannot be reached: connection refused" },
    homeTold: false,
  });
  const m = await w.mount();
  expect(m.text()).toContain("Offline");
  expect(m.text()).toContain("Last error: the home cannot be reached: connection refused");
  await w.click(button(m.root, "Unlink"));
  await w.click(button(m.root, "Yes, unlink"));
  expect(m.text()).toContain("server could not be reached, so it still lists this pluxy");
});

test("why the last link ended is said on a standalone pluxy", () => {
  const at = EARLIER;
  const cases = [
    [{ why: "unlinked_by_home", at, home: server }, "endedUnlinkedByHome"],
    [{ why: "unlinked", at, home: server, message: "the link request was withdrawn here" }, "endedWithdrawn"],
    [{ why: "unlinked", at, home: server, message: "unlinked here" }, "endedUnlinked"],
    [{ why: "declined", at, home: server }, "endedDeclined"],
    [{ why: "expired", at, home: server }, "endedExpired"],
    [{ why: "failed", at, home: server, message: "disk full" }, "endedFailed"],
  ] as const;
  for (const [ended, key] of cases) expect(endedText(ended).key).toBe(key);
  expect(endedText({ why: "failed", at, message: "disk full" })).toEqual({
    home: "",
    key: "endedFailed",
    message: "disk full",
  });
});

test("a standalone pluxy that a home declined shows it", async () => {
  const w = world({
    devices: standalone(),
    link: { ...none, ended: { why: "declined", at: EARLIER, home: server } },
  });
  const m = await w.mount();
  expect(m.text()).toContain("server declined the link request 5m ago.");
});

test("the sidebar says this pluxy is a device of its home, with the connection", () => {
  expect(homeLinkStatus(none)).toBeUndefined();
  expect(homeLinkStatus(undefined)).toBeUndefined();
  expect(homeLinkStatus(linked)).toEqual({
    state: "running",
    word: "Device of server",
    where: "Online",
    address: "http://192.168.1.20:7589",
    href: "#/settings/devices",
  });
  expect(homeLinkStatus({ ...linked, connection: "connecting" })?.state).toBe("unknown");
  expect(homeLinkStatus({ ...linked, connection: "offline" })).toMatchObject({
    state: "down",
    where: "Offline",
  });
  expect(homeLinkStatus({ ...none, state: "waiting", home: server })).toMatchObject({
    word: "Asked server to link",
    where: "Approve it there",
  });
});
