import { afterEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import {
  type Account,
  api,
  type Device,
  type DeviceRemoved,
  type DevicesReply,
  type HomesNearby,
  type JoinCode,
  type JoinCodeAsk,
  type LinkAttempt,
  type LinkEnded,
  type LinkStatus,
  type NoAddressWhy,
} from "../kit/api";
import { Toasts } from "../kit/base/toasts";
import { type CoreEvent, createEventHub } from "../kit/events";
import { homeLinkStatus } from "../kit/homeLink";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { endedText, MAX_BACKUP_BYTES, readBackup } from "../kit/pages/deviceLink";
import { DevicesPage } from "../kit/pages/devices";
import {
  codeEnd,
  codeProgress,
  coreMap,
  deviceState,
  devicesMode,
  laneOf,
  lentRows,
  linkAddress,
  linkCommand,
  mapCounts,
  onThisComputer,
  osName,
  pageAddress,
  pickStillThere,
  readLinkInput,
  sortedDevices,
  TIMELINE_SPANS_MS,
  timelineSpan,
} from "../kit/pages/devices.helpers";
import { DevicesMap, ports, rove, summaryText } from "../kit/pages/devicesMap";
import { PrivacyContext, PrivacyState, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, openInfo, restoreDom, settle } from "./fakeDom";

function parts(root: FakeNode, name: string): FakeNode[] {
  return [
    ...(root.attributes?.some((a) => a.name === "data-part" && a.value === name) ? [root] : []),
    ...root.childNodes.flatMap((child) => parts(child, name)),
  ];
}

const originalLocation = Object.getOwnPropertyDescriptor(globalThis, "location");
const originalHistory = Object.getOwnPropertyDescriptor(globalThis, "history");
const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  if (originalLocation) Object.defineProperty(globalThis, "location", originalLocation);
  else Reflect.deleteProperty(globalThis, "location");
  if (originalHistory) Object.defineProperty(globalThis, "history", originalHistory);
  else Reflect.deleteProperty(globalThis, "history");
  for (const u of unmounts.splice(0)) await u();
  restoreDom();
});

const LATER = new Date(Date.now() + 9 * 60_000).toISOString();
const EARLIER = new Date(Date.now() - 5 * 60_000).toISOString();

const none: LinkStatus = { state: "none", core_id: "c".repeat(32), name: "server" };
const noHomes: HomesNearby = { homes: [], online: 0, checked: 0, unanswered: 0, complete: true };
const standalone = (): DevicesReply => ({
  linking: { open: false },
  devices: [],
  requests: [],
  accounts: [],
  codes: [],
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

const JOIN = "pxj_AbCdEf0123456789";

const codeOf = (more: Partial<JoinCode> = {}): JoinCode => ({
  id: "9f1c22aa",
  created_at: EARLIER,
  expires_at: LATER,
  computers: 1,
  joined: 0,
  ...more,
});

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(opts: {
  devices: DevicesReply;
  link?: LinkStatus;
  address?: string;
  removed?: DeviceRemoved;
  accounts?: Account[];
  linkError?: { status: number; code: string; message: string };
  homeAnswers?: Promise<void>;
  codeError?: { status: number; code: string; message: string };
  homeTold?: boolean;
  nearby?: HomesNearby | (() => Promise<Reply<HomesNearby>>);
  view?: string | null;
  hash?: string;
}) {
  Object.defineProperty(globalThis, "location", { configurable: true, value: { hash: opts.hash ?? "" } });
  Object.defineProperty(globalThis, "history", {
    configurable: true,
    value: {
      replaceState: (_: unknown, __: string, url: string) => {
        location.hash = url;
      },
    },
  });
  const calls: Call[] = [];
  let made = 0;
  const prefs = new Map<string, string>();
  const view = opts.view === undefined ? "list" : opts.view;
  if (view !== null) prefs.set("devices-view", view);
  const state = { devices: opts.devices, link: opts.link ?? none };
  const stream: { on?: (e: CoreEvent) => void } = {};
  const reply = <T,>(status: number, body?: unknown) => ({ status, body }) as Reply<T>;
  const host: Host = {
    call: async <T,>(method: Method, path: string, body?: unknown) => {
      calls.push({ method, path, body });
      if (method === "GET" && path === "/devices") return reply<T>(200, state.devices);
      if (method === "GET" && path === "/link") return reply<T>(200, state.link);
      if (method === "GET" && path === "/link/homes") {
        if (typeof opts.nearby === "function") return (await opts.nearby()) as Reply<T>;
        return reply<T>(200, opts.nearby ?? noHomes);
      }
      if (method === "GET" && path === "/accounts") return reply<T>(200, { accounts: opts.accounts ?? [] });
      if (method === "POST" && path === "/devices/linking") {
        state.devices = { ...state.devices, linking: { open: true, until: LATER } };
        return reply<T>(200, state.devices.linking);
      }
      if (method === "DELETE" && path === "/devices/linking") {
        const codes_revoked = state.devices.codes?.length || undefined;
        state.devices = { ...state.devices, linking: { open: false }, requests: [], codes: [] };
        return reply<T>(200, { ...state.devices.linking, codes_revoked });
      }
      if (method === "POST" && path === "/devices/codes") {
        if (opts.codeError) {
          const e = opts.codeError;
          return { status: e.status, error: { code: e.code, message: e.message } } as Reply<T>;
        }
        const id = `made${++made}`;
        const code = codeOf({ id, computers: (body as JoinCodeAsk).computers ?? 1 });
        state.devices = { ...state.devices, codes: [...(state.devices.codes ?? []), code] };
        return reply<T>(200, { code, join: `${JOIN}${made}` });
      }
      if (method === "DELETE" && path.startsWith("/devices/codes/")) {
        const id = path.slice("/devices/codes/".length);
        state.devices = { ...state.devices, codes: state.devices.codes?.filter((c) => c.id !== id) };
        return reply<T>(204);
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
        if (opts.homeAnswers) await opts.homeAnswers;
        if (opts.linkError) {
          const e = opts.linkError;
          return { status: e.status, error: { code: e.code, message: e.message } } as Reply<T>;
        }
        if (state.link.state === "linked" || (body as { address: string }).address.startsWith("pxj_")) {
          state.link = { ...linked, match: "", name: state.link.name };
          return reply<T>(200, state.link);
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
    prefs: {
      get: (name) => prefs.get(name) ?? null,
      set: (name, value) => {
        if (value === null) prefs.delete(name);
        else prefs.set(name, value);
      },
    },
    features: new Set<Feature>(),
    address: opts.address ?? "http://192.168.1.20:7589",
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
  const mountTree = async (tree: ComponentChildren) => {
    const m = await mountIn(<KitContext.Provider value={kit}>{tree}</KitContext.Provider>);
    unmounts.push(m.unmount);
    return m;
  };
  const mount = () => mountTree(<DevicesPage />);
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
  const settleAfter = async (fn: () => Promise<void>) => {
    await act(fn);
    await settle();
  };
  return {
    calls,
    state,
    prefs,
    mount,
    mountTree,
    emit,
    click,
    reads,
    toasts,
    type,
    submit,
    settle: settleAfter,
  };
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
  for (const everywhere of ["http://0.0.0.0:7589", "http://[::]:7589"])
    expect(linkAddress(everywhere, closedHome("needs_https"))).toEqual({
      kind: "closed",
      why: "needs_https",
    });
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

const posts = (w: { calls: Call[] }, path: string) =>
  w.calls.filter((c) => c.method === "POST" && c.path === path).map((c) => c.body);
const add = (root: FakeNode) => button(root, "Add a computer");
const inDialog = (root: FakeNode) => parts(root, "dialog")[0]?.textContent ?? "";

test("standalone offers both choices; adding a computer shows one command with a join code", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  expect(m.text()).toContain("Let your other computers link to this pluxy");
  expect(m.text()).toContain("Link this pluxy to your home");
  await w.click(add(m.root));
  expect(posts(w, "/devices/codes")).toEqual([{ address: "http://192.168.1.20:7589" }]);
  expect(posts(w, "/devices/linking")).toHaveLength(1);
  const dialog = inDialog(m.root);
  expect(dialog).toContain(`pluxy link ${JOIN}1`);
  expect(dialog).toContain("This join code links one computer and ends in 9m.");
  expect(dialog).toContain("pluxy cannot show it again");
  expect(dialog).toContain("That computer needs pluxy first.");
  expect(parts(parts(m.root, "dialog")[0] as FakeNode, "copy-button").length).toBeGreaterThan(0);
  expect(
    all(m.root, "input").some((i) => i.attributes.some((a) => a.name === "type" && a.value === "number")),
  ).toBe(false);
});

test("a join code is gone from the page once the dialog closes, and is kept nowhere", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(add(m.root));
  expect(m.text()).toContain(JOIN);
  await w.click(button(m.root, "Done"));
  expect(m.text()).not.toContain(JOIN);
  expect(m.text()).toContain("Join code for one computer");
  expect(m.text()).toContain("Not used yet");
  expect([...w.prefs.values()].join()).not.toContain(JOIN);
  expect(location.hash).not.toContain(JOIN);
  await w.click(add(m.root));
  expect(m.text()).not.toContain(`${JOIN}1`);
  expect(m.text()).toContain(`${JOIN}2`);
});

test("the dialog says which computer linked with the code, and can add another", async () => {
  const w = world({ devices: { ...standalone(), devices: [laptop] } });
  const m = await w.mount();
  await w.click(add(m.root));
  expect(inDialog(m.root)).toContain(JOIN);
  w.state.devices = {
    ...w.state.devices,
    codes: [],
    devices: [laptop, { ...laptop, id: "f".repeat(32), name: "desk", match: "", code: "made1" }],
  };
  await w.emit("devices.changed");
  expect(inDialog(m.root)).toContain("desk is linked.");
  expect(m.text()).not.toContain(JOIN);
  await w.click(button(m.root, "Add another"));
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}2`);
});

test("a code for several computers takes how many and how long, and counts who joined", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(add(m.root));
  await w.click(button(m.root, "Several computers"));
  expect(m.text()).not.toContain(JOIN);
  const form = all(m.root, "form").find((f) => f.textContent.includes("Computers")) as FakeNode;
  const [count] = all(form, "input");
  for (const wrong of ["0", "1001", "2.5", ""]) {
    await w.type(count as FakeNode, wrong);
    await w.submit(form);
    expect(m.text()).toContain("Give a number from 1 to 1000.");
  }
  await w.type(count as FakeNode, "3");
  const day = all(form, "input").find((i) => i.value === "86400") as FakeNode;
  await act(async () => {
    day.dispatchEvent(new Event("change"));
  });
  await w.submit(form);
  expect(posts(w, "/devices/codes")[1]).toEqual({
    computers: 3,
    seconds: 86400,
    address: "http://192.168.1.20:7589",
  });
  expect(inDialog(m.root)).toContain("This join code links 3 computers and ends in 9m. 0 joined.");
  const progress = (joined: number) => ({
    ...w.state.devices,
    codes: [codeOf({ id: "made2", computers: 3, joined })],
  });
  w.state.devices = progress(2);
  await w.emit("devices.changed");
  expect(inDialog(m.root)).toContain("2 joined.");
  w.state.devices = { ...w.state.devices, codes: [], devices: [{ ...laptop, code: "made2" }] };
  await w.emit("devices.changed");
  expect(inDialog(m.root)).toContain("This join code has ended.");
  expect(m.text()).not.toContain(JOIN);
});

test("a code that ends unused while the dialog is open is said so, with a way to make another", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(add(m.root));
  w.state.devices = { ...w.state.devices, codes: [] };
  await w.emit("devices.changed");
  expect(inDialog(m.root)).toContain("This join code has ended. No computer joined.");
  expect(m.text()).not.toContain(JOIN);
  await w.click(button(m.root, "Make another"));
  expect(inDialog(m.root)).toContain(`${JOIN}2`);
});

test("a computer that asks without a code shows in the open dialog as soon as it asks", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(add(m.root));
  await settle();
  expect(inDialog(m.root)).toContain("pluxy link http://100.100.7.7:7589");
  w.state.devices = { ...w.state.devices, requests: [request] };
  await w.emit("device.asked");
  expect(inDialog(m.root)).toContain("prairie-dune-quill");
  await w.click(button(parts(m.root, "dialog")[0] as FakeNode, "Approve"));
  expect(inDialog(m.root)).toContain("desk is linked.");
});

test("a computer another code links leaves the command for one computer on screen", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(add(m.root));
  w.state.devices = { ...w.state.devices, devices: [{ ...laptop, name: "rollout-7", code: "0ther0ne" }] };
  await w.emit("devices.changed");
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}1`);
  expect(inDialog(m.root)).not.toContain("is linked.");
});

test("an approval says the unused code still works, and Add another shows its command again", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(add(m.root));
  const dialog = () => parts(m.root, "dialog")[0] as FakeNode;
  expect(inDialog(m.root)).not.toContain("still works");
  w.state.devices = { ...w.state.devices, requests: [request] };
  await w.emit("device.asked");
  await w.click(button(dialog(), "Approve"));
  expect(inDialog(m.root)).toContain("desk is linked.");
  expect(inDialog(m.root)).toContain("one computer you made here still works, and ends in 9m.");
  await w.click(button(dialog(), "Add another"));
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}1`);
  expect(inDialog(m.root)).not.toContain("still works");
  expect(posts(w, "/devices/codes")).toHaveLength(1);
});

test("a code for several computers revokes the first one only when asked", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(add(m.root));
  await w.click(button(m.root, "Several computers"));
  expect(inDialog(m.root)).not.toContain("still works");
  await w.submit(all(parts(m.root, "dialog")[0] as FakeNode, "form")[0] as FakeNode);
  const revoked = () => w.calls.filter((c) => c.method === "DELETE").map((c) => c.path);
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}2`);
  expect(inDialog(m.root)).toContain("one computer you made here still works");
  expect(revoked()).toEqual([]);
  const spare = parts(m.root, "spare-code")[0] as FakeNode;
  await w.click(button(spare, "Revoke"));
  await w.click(button(spare, "Yes, revoke"));
  expect(revoked()).toEqual(["/devices/codes/made1"]);
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}2`);
  expect(inDialog(m.root)).not.toContain("still works");
});

test("while the home is asked, the link form says so and Cancel waits for the answer", async () => {
  let answer = () => {};
  const homeAnswers = new Promise<void>((resolve) => {
    answer = resolve;
  });
  const w = world({
    devices: standalone(),
    homeAnswers,
    linkError: { status: 502, code: "home_unreachable", message: "no answer" },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  const form = all(m.root, "form")[0] as FakeNode;
  await w.type(all(form, "input")[0] as FakeNode, JOIN);
  await w.submit(form);
  expect(button(m.root, "Cancel").disabled).toBe(true);
  expect(m.text()).toContain("Linking… This cannot be cancelled until your home answers");
  await w.settle(async () => answer());
  expect(button(m.root, "Cancel").disabled).toBe(false);
  expect(m.text()).not.toContain("Linking…");
  expect(m.text()).toContain("Your home did not answer at any address in this join code.");
  expect((all(form, "input")[0] as FakeNode).value).toBe(JOIN);
});

const underWay = (more: Partial<LinkAttempt> = {}): LinkStatus => ({
  ...none,
  attempt: { started_at: EARLIER, ...more },
});

const refused = "the pluxy at http://192.168.1.20:7589 is not taking link requests";

test("the page opened while core links says so, offers no second try, and then shows the result", async () => {
  const w = world({
    devices: standalone(),
    link: underWay({ join_code: true }),
    hash: "#/settings/devices?link",
  });
  const m = await w.mount();
  expect(m.text()).toContain("Linking with a join code, started 5m ago. Your home has not answered yet.");
  expect(m.text()).toContain("This cannot be cancelled until your home answers");
  expect(m.text()).not.toContain("Not linked");
  expect(all(m.root, "form")).toHaveLength(0);
  const offers = () => all(m.root, "button").map((b) => b.textContent);
  expect(offers()).not.toContain("Link to a home");
  expect(offers()).not.toContain("Add a computer");
  expect(m.text()).toContain("Not while this pluxy is linking to a home.");
  w.state.link = underWay({ address: "http://192.168.1.20:7589" });
  await w.emit("link.changed");
  expect(m.text()).toContain("Linking to http://192.168.1.20:7589, started 5m ago.");
  w.state.link = underWay();
  await w.emit("link.changed");
  expect(m.text()).toContain(
    "Linking to the address you gave, started 5m ago. Your home has not answered yet.",
  );
  expect(m.text()).not.toContain("join code, started");

  w.state.link = underWay({ ended_at: EARLIER, code: "link_closed", error: refused });
  await w.emit("link.changed");
  expect(m.text()).toContain("Linking failed 5m ago: That pluxy is not taking link requests now.");
  expect(m.text()).not.toContain(refused);
  expect(m.text()).toContain("Not linked");
  expect(offers()).toContain("Add a computer");
  await w.click(button(m.root, "Link to a home"));
  expect(all(m.root, "form")).toHaveLength(1);

  w.state.link = linked;
  await w.emit("link.changed");
  expect(m.text()).toContain("Online since 5m ago");
});

test("a failed try is explained plainly, with only a technical reason kept in Details and masked", async () => {
  const at = "http://192.168.1.20:7589";
  const dial =
    "the home cannot be reached: Get http://sam:pw@192.168.1.20:7589: dial tcp: refused for sam@example.com";
  const cases: [Partial<LinkAttempt>, string, string?][] = [
    [
      { code: "asker_left", error: "the page or command that started it closed" },
      "Linking failed 5m ago: The page or command that started it closed before your home answered. Link again, with the same join code if you used one.",
    ],
    [{ code: "code_ended", error: "this code ran out" }, "Linking failed 5m ago: This join code ran out."],
    [
      { code: "invalid_request", error: "the home does not know this join code: copy all of it" },
      "Linking failed 5m ago: the home does not know this join code: copy all of it",
    ],
    [
      { code: "home_refused", error: "the home says: 16 requests wait already" },
      "Linking failed 5m ago: the home says: 16 requests wait already",
    ],
    [
      { join_code: true, code: "home_unreachable", error: dial },
      "Linking failed 5m ago: Your home did not answer at any address in this join code.",
      "dial tcp: refused",
    ],
    [
      { code: "home_unreachable", error: "the home cannot be reached: no computer has that name" },
      "Linking failed 5m ago: Nothing answered at that address.",
      "no computer has that name",
    ],
    [
      { address: at, code: "home_unreachable", error: dial },
      `Linking to ${at} failed 5m ago: Nothing answered at that address.`,
      "dial tcp: refused",
    ],
    [
      { address: at, code: "home_refused", error: `${at} did not answer as a pluxy home: HTTP 404` },
      `Linking to ${at} failed 5m ago: What answered at that address is not a pluxy home.`,
      "HTTP 404",
    ],
    [
      { address: at, code: "invalid_request", error: "plain http carries the link's token" },
      `Linking to ${at} failed 5m ago: That address is not on your home network.`,
      "carries the link's token",
    ],
    [
      { code: "internal", error: "open /srv/pluxy/state/home-link.json: permission denied" },
      "Linking failed 5m ago: A problem in this pluxy stopped the link.",
      "permission denied",
    ],
  ];
  for (const [attempt, says, reason] of cases) {
    const w = world({
      devices: standalone(),
      link: underWay({ ended_at: EARLIER, ...attempt }),
    });
    const m = await w.mountTree(
      <PrivacyContext.Provider value={privacyMasks(true)}>
        <DevicesPage />
      </PrivacyContext.Provider>,
    );
    expect(m.text()).toContain(says);
    if (reason) {
      expect(lookDetails(m.root)).toContain(reason);
      expect(m.text().replace(lookDetails(m.root), "")).not.toContain(reason);
    } else expect(all(m.root, "details")).toHaveLength(0);
    expect(m.text()).not.toContain("sam@example.com");
    expect(m.text()).not.toContain("sam:pw");
    await m.unmount();
  }
});

test("a form that asked keeps its fields while core says it is linking, and says a failure once", async () => {
  let answer = () => {};
  const homeAnswers = new Promise<void>((resolve) => {
    answer = resolve;
  });
  const linkError = { status: 409, code: "link_closed", message: refused };
  const w = world({ devices: standalone(), homeAnswers, linkError });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  const form = all(m.root, "form")[0] as FakeNode;
  await w.type(all(form, "input")[0] as FakeNode, "192.168.1.20");
  await w.submit(form);
  w.state.link = underWay({ address: "http://192.168.1.20:7589" });
  await w.emit("link.changed");
  expect((all(m.root, "input")[0] as FakeNode).value).toBe("192.168.1.20");
  expect(button(m.root, "Cancel").disabled).toBe(true);
  expect(m.text()).toContain("Asking your home…");
  expect(m.text()).not.toContain("has not answered yet");

  w.state.link = underWay({ ended_at: EARLIER, error: refused });
  await w.settle(async () => answer());
  await w.emit("link.changed");
  expect(m.text()).toContain("That pluxy is not taking link requests now.");
  expect(m.text()).not.toContain("Linking failed");
  await w.click(button(m.root, "Cancel"));
  expect(m.text()).not.toContain("Linking failed");
  expect(button(m.root, "Link to a home")).toBeDefined();
});

test("a join code that cannot be made says why, and can be tried again", async () => {
  const w = world({
    devices: standalone(),
    codeError: { status: 409, code: "conflict", message: "there are 100 join codes already" },
  });
  const m = await w.mount();
  await w.click(add(m.root));
  expect(inDialog(m.root)).toContain("there are 100 join codes already");
  await w.click(button(m.root, "Try again"));
  expect(posts(w, "/devices/codes")).toHaveLength(2);
  expect(posts(w, "/devices/linking")).toHaveLength(0);
});

test("a pluxy no other computer reaches makes no code until it has an address that leads here", async () => {
  const w = world({
    devices: { ...standalone(), ...closedHome("loopback") },
    address: "http://127.0.0.1:7589",
  });
  const m = await w.mount();
  await w.click(add(m.root));
  expect(inDialog(m.root)).toContain("only listens on this computer");
  expect(posts(w, "/devices/codes")).toHaveLength(0);
  const form = all(parts(m.root, "dialog")[0] as FakeNode, "form")[0] as FakeNode;
  await w.submit(form);
  expect(inDialog(m.root)).toContain("Give the address other computers reach this pluxy at.");
  await w.type(all(form, "input")[0] as FakeNode, " https://pluxy.example.com ");
  await w.submit(form);
  expect(posts(w, "/devices/codes")).toEqual([{ address: "https://pluxy.example.com" }]);
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}1`);
});

test("join codes still good are listed with a way to revoke, and closing linking says it ends them", async () => {
  const codes = [codeOf(), codeOf({ id: "77aa77aa", computers: 5, joined: 2 })];
  const w = world({ devices: { ...standalone(), linking: { open: true, until: LATER }, codes } });
  const m = await w.mount();
  expect(m.text()).toContain("Join code for one computer");
  expect(m.text()).toContain("Join code for 5 computers");
  expect(m.text()).toContain("2 joined");
  await w.click(button(m.root, "Revoke"));
  expect(m.text()).toContain("Those it linked stay linked.");
  await w.click(button(m.root, "Yes, revoke"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/devices/codes/9f1c22aa")).toBe(true);
  expect(m.text()).not.toContain("Join code for one computer");
  await w.click(button(m.root, "Stop and end the join code"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/devices/linking")).toBe(true);
  expect(m.text()).toContain("Let your other computers link to this pluxy");
});

test("a home whose core makes no join codes takes link requests instead", async () => {
  const w = world({ devices: { ...standalone(), codes: undefined } });
  const m = await w.mount();
  await w.click(add(m.root));
  expect(posts(w, "/devices/codes")).toHaveLength(0);
  expect(posts(w, "/devices/linking")).toHaveLength(1);
  expect(m.text()).toContain("Taking link requests");
  expect(m.text()).toContain("pluxy link http://100.100.7.7:7589");
  expect(m.text()).toContain("Closes in 9m");
  await w.click(button(m.root, "Stop"));
  expect(m.text()).toContain("Let your other computers link to this pluxy");
});

test("a home with only a join code out is a home, not a pluxy that is not linked", () => {
  expect(devicesMode({ ...standalone(), codes: [codeOf()] }, none).kind).toBe("home");
});

test("the join code a device used is in its details, not in its row", async () => {
  const joined = { ...laptop, match: "", code: "9f1c22aa" };
  const list = world({ devices: { ...standalone(), devices: [joined] } });
  expect((await list.mount()).text()).not.toContain("9f1c22aa");
  const w = world({ devices: { ...standalone(), devices: [joined] }, view: "cards" });
  const m = await w.mount();
  expect(m.text()).not.toContain("9f1c22aa");
  await w.click(nodeOf(m.root, `device:${joined.id}`));
  expect(m.text()).toContain("Join code 9f1c22aa");
});

test("a pasted command, address or join code is read the same way", () => {
  expect(readLinkInput(" pxj_abc ")).toEqual({ address: "pxj_abc", joins: true });
  expect(readLinkInput("pluxy link pxj_abc")).toEqual({ address: "pxj_abc", joins: true });
  expect(readLinkInput("./pluxy link http://home.lab:7589")).toEqual({
    address: "http://home.lab:7589",
    joins: false,
  });
  expect(readLinkInput("home.lab")).toEqual({ address: "home.lab", joins: false });
});

test("the page's own address goes with its port, since a bare http address means pluxy's port", () => {
  expect(pageAddress("http://home.lab")).toBe("http://home.lab:80");
  expect(pageAddress("https://home.lab")).toBe("https://home.lab");
  expect(pageAddress("http://127.0.0.1:7589")).toBeUndefined();
  expect(pageAddress(undefined)).toBeUndefined();
  expect(linkCommand("http://home.lab")).toBe("pluxy link http://home.lab:80");
});

test("a code is live until it was listed and is gone, or everyone it was for joined", () => {
  const code = codeOf({ computers: 2 });
  const none = { devices: [], codes: [] };
  expect(codeProgress(code, none, [], false).live).toBe(true);
  expect(codeProgress(code, none, [], true).live).toBe(false);
  expect(codeProgress(code, { devices: [], codes: [{ ...code, joined: 1 }] }, [], true)).toEqual({
    live: true,
    joined: 1,
    arrived: [],
  });
  const relinked = { ...laptop, linked_at: LATER };
  expect(codeProgress(code, { devices: [relinked], codes: [code] }, [laptop], true).arrived).toEqual([
    relinked,
  ]);
  expect(codeProgress(code, { devices: [laptop], codes: [code] }, [laptop], true).arrived).toEqual([]);
  const joined = { ...laptop, code: code.id };
  const elsewhere = { ...relinked, code: "0ther0ne" };
  expect(codeProgress(code, { devices: [joined, elsewhere], codes: [code] }, [], true)).toEqual({
    live: true,
    joined: 1,
    arrived: [joined],
  });
});

test("the other addresses can be chosen, and the command follows the choice", async () => {
  const w = world({ devices: { ...standalone(), linking: { open: true, until: LATER } } });
  const m = await w.mount();
  expect(m.text()).toContain("Tailnet 100.100.7.7:7589");
  expect(m.text()).toContain("Home network 192.168.1.20:7589");
  const other = all(m.root, "input").find((i) => i.value === "http://192.168.1.20:7589");
  expect(other).toBeDefined();
  await act(async () => {
    (other as FakeNode).dispatchEvent(new Event("change"));
  });
  await settle();
  expect(m.text()).toContain("pluxy link http://192.168.1.20:7589");
  expect(m.text()).not.toContain("pluxy link http://100.100.7.7:7589");
});

test("address tabs name the port unless it is the scheme's default, so two addresses differing in port read apart", async () => {
  const addresses: DevicesReply["addresses"] = [
    { url: "http://homebox.tail.lab:80", kind: "tailnet" },
    { url: "http://homebox.tail.lab:37369", kind: "tailnet" },
    { url: "https://homebox.tail.lab:443", kind: "tailnet" },
    { url: "https://homebox.tail.lab:8443", kind: "other" },
  ];
  const w = world({ devices: { ...standalone(), addresses, linking: { open: true, until: LATER } } });
  const m = await w.mount();
  const labels = all(m.root, "label")
    .map((l) => l.textContent)
    .slice(0, addresses.length);
  expect(labels).toEqual([
    "Tailnet homebox.tail.lab",
    "Tailnet homebox.tail.lab:37369",
    "Tailnet homebox.tail.lab",
    "Other homebox.tail.lab:8443",
  ]);
  expect(m.text()).toContain("pluxy link http://homebox.tail.lab:80");
});

test("a home that only listens on this computer warns and points to Network and Remote access, and a core behind a proxy keeps the address the page reached", async () => {
  const w = world({
    devices: { ...standalone(), ...closedHome("loopback"), linking: { open: true, until: LATER } },
    address: "http://127.0.0.1:7589",
  });
  const m = await w.mount();
  expect(m.text()).toContain("only listens on this computer");
  expect(m.text()).not.toContain("pluxy link http");
  const hrefOf = (name: string) =>
    all(m.root, "a")
      .find((a) => a.textContent === name)
      ?.attributes.find((a) => a.name === "href")?.value;
  expect(hrefOf("Open to other computers")).toBe("#/settings/network");
  expect(hrefOf("Remote access")).toBe("#/settings/remote");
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
  expect(m.text()).toContain("Approve only if desk shows the same three words:prairie-dune-quill");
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
  expect(m.text()).toContain("If it should be online, run pluxy link status on attic to see why it is not.");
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
  expect(text).toContain("work laptop cannot use your ChatGPT (Codex), Other accounts yet");
  expect(text).toContain("run this on work laptop:");
  const commands = all(m.root, "code").map((c) => c.textContent);
  expect(commands).toEqual(["pluxy ext install pluxy/codex", "pluxy ext install acme/other"]);
  expect(text.split("cannot use your").length).toBe(2);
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
  expect(text).toContain("work laptop cannot use your ChatGPT (Codex) accounts yet");
  expect(text).toContain("attic could not use your Other accounts 5m ago");
  expect(text).toContain("run this on work laptop:pluxy ext install pluxy/codex");
  expect(text).toContain("run this on attic:pluxy ext install acme/other");
  expect(text.split("run this on").length).toBe(3);
});

test("a device row shows what the device last reported: its accounts, where each came from, and its packages", async () => {
  const reporting = {
    ...laptop,
    status: {
      reported_at: EARLIER,
      accounts: [
        { id: "own", name: "own", label: "Personal", extension: "pluxy/codex", source: "login", state: "ok" },
        {
          id: "work",
          name: "work",
          extension: "pluxy/claude",
          source: "home",
          state: "cooldown",
          reason: "rate limited",
        },
        { id: "old", name: "old", source: "config", state: "ok", disabled: true },
      ],
      more_accounts: 2,
      packages: [{ id: "pluxy/codex", version: "1.2.0", state: "running" }],
    },
  };
  const quiet = { ...laptop, id: "f".repeat(32), name: "attic" };
  const w = world({ devices: { ...standalone(), devices: [reporting, quiet] } });
  const m = await w.mount();
  const text = m.text();
  expect(text).toContain("Reported 5m ago: 5 accounts and 1 package");
  expect(text.split("Reported").length).toBe(2);
  const accounts = parts(m.root, "device-report-account").map((n) => n.textContent);
  expect(accounts).toHaveLength(3);
  expect(accounts[0]).toContain("Personal");
  expect(accounts[0]).toContain("its own");
  expect(accounts[1]).toContain("lent by this pluxy");
  expect(accounts[1]).toContain("cooldown: rate limited");
  expect(accounts[2]).toContain("turned off");
  expect(text).toContain("and 2 more");
  expect(parts(m.root, "device-report-package").map((n) => n.textContent)).toEqual([
    "pluxy/codex1.2.0 · running",
  ]);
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
  expect(m.text()).toContain("Paste a join code or address.");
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

test("a join code links at once, also when the whole command is pasted", async () => {
  const w = world({ devices: standalone(), link: { ...none, name: "laptop" } });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  await w.type(all(m.root, "input")[0] as FakeNode, `pluxy link ${JOIN}`);
  await w.submit(all(m.root, "form")[0] as FakeNode);
  expect(posts(w, "/link")).toEqual([{ address: JOIN, name: undefined }]);
  expect(m.text()).toContain("Your home");
  expect(m.text()).not.toContain(JOIN);
});

test("a join code that ended says how, and what to do on the home", async () => {
  const core = (why: string) => `this join code ${why}: make another on the home with pluxy device add`;
  expect(codeEnd(core("linked every computer it was made for"))).toBe("used");
  for (const [message, says] of [
    [core("linked every computer it was made for"), "This join code is used up."],
    [core("ran out"), "This join code ran out."],
    [core("was revoked"), "This join code was revoked."],
    ["the home takes no join codes now", "This join code no longer works."],
  ] as const) {
    const w = world({ devices: standalone(), linkError: { status: 409, code: "code_ended", message } });
    const m = await w.mount();
    await w.click(button(m.root, "Link to a home"));
    await w.type(all(m.root, "input")[0] as FakeNode, JOIN);
    await w.submit(all(m.root, "form")[0] as FakeNode);
    expect(m.text()).toContain(`${says} On your home, choose Add a computer for a new one.`);
    expect(m.text()).not.toContain("pluxy device add");
  }
});

test("a join code whose addresses do not answer says so, with what core tried folded under it", async () => {
  const tried = "none of the addresses in the join code (http://192.168.1.20:7589: connection refused)";
  const w = world({
    devices: standalone(),
    linkError: { status: 502, code: "home_unreachable", message: tried },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  await w.type(all(m.root, "input")[0] as FakeNode, JOIN);
  await w.submit(all(m.root, "form")[0] as FakeNode);
  expect(m.text()).toContain("Your home did not answer at any address in this join code.");
  expect(all(m.root, "details").some((d) => d.textContent === `Details${tried}`)).toBe(true);
});

test("while the home cannot be reached, its new address can be given, also between two tries", async () => {
  const w = world({ devices: standalone(), link: { ...linked, connection: "offline" } });
  const m = await w.mount();
  expect(m.text()).toContain("Did your home move? Give its new address");
  w.state.link = { ...w.state.link, connection: "connecting" };
  await w.emit("link.changed");
  expect(m.text()).toContain("Did your home move? Give its new address");
  const form = () => all(m.root, "form").find((f) => f.textContent.includes("Use this address")) as FakeNode;
  await w.submit(form());
  expect(m.text()).toContain("Give your home's new address.");
  await w.type(all(form(), "input")[0] as FakeNode, "http://192.168.1.99:7589");
  await w.submit(form());
  expect(posts(w, "/link")).toEqual([{ address: "http://192.168.1.99:7589", name: undefined }]);
  expect(m.text()).not.toContain("Did your home move?");
});

test("a device online with its home shows no address field, and lists the addresses it knows in its details", async () => {
  const w = world({
    devices: standalone(),
    link: {
      ...linked,
      addresses: [
        { url: "http://192.168.1.20:7589", kind: "home", in_use: true },
        { url: "http://100.100.7.7:7589", kind: "tailnet", error: "connection refused" },
        { url: "https://pluxy.example.com", given: true },
      ],
    },
  });
  const m = await w.mount();
  expect(m.text()).not.toContain("Did your home move?");
  const details = all(m.root, "details").find((d) => d.textContent.includes("Addresses of your home"));
  expect(all(details as FakeNode, "li").map((n) => n.textContent)).toEqual([
    "http://192.168.1.20:7589in use · Home network",
    "http://100.100.7.7:7589Tailnet · connection refused",
    "https://pluxy.example.comgiven by you",
  ]);
});

test("a home that takes no requests, or that nothing answers at, is said in plain words", async () => {
  for (const [code, says] of [
    ["link_closed", "That pluxy is not taking link requests now."],
    ["home_unreachable", "Nothing answered at that address."],
    ["invalid_request", "That address is not on your home network."],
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

const homeButton = (root: FakeNode, name: string) => {
  const found = all(root, "button").find((b) => b.textContent.startsWith(name) && b.textContent !== name);
  if (!found) throw new Error(`no found home ${name}`);
  return found;
};

const found = (homes: HomesNearby["homes"], more: Partial<HomesNearby> = {}): HomesNearby => ({
  homes,
  online: 3,
  checked: 3,
  unanswered: 0,
  complete: true,
  ...more,
});

const tailscaleHome = (name: string, machine: string, address: string, link: "open" | "closed") => ({
  core_id: `${name.length}`.padStart(32, "a"),
  duplicate_id: false,
  name,
  machine,
  address,
  link,
  method: "tailscale",
  method_label: "Tailscale",
});

const homesFound = found([
  tailscaleHome("server", "server", "https://server.tail1234.ts.net", "open"),
  tailscaleHome("Attic home", "attic", "http://100.90.1.9:7589", "closed"),
]);

test("the link form asks core for the homes on the machines its networks see, and shows each one's machine, method and whether it takes link requests", async () => {
  const w = world({ devices: standalone(), nearby: homesFound });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  expect(w.calls.filter((c) => c.method === "GET" && c.path === "/link/homes")).toHaveLength(1);
  expect(m.text()).toContain("Nearby homes");
  expect(m.text()).toContain("serverfound through TailscaleTaking link requests");
  expect(m.text()).toContain("Attic homeon atticfound through TailscaleNot taking link requests now");
  expect(m.text()).not.toContain("tailnet");
  await w.click(homeButton(m.root, "server"));
  expect(all(m.root, "input")[0]?.value).toBe("https://server.tail1234.ts.net");
  expect(m.text()).not.toContain("is not taking link requests now");
  await w.submit(all(m.root, "form")[0] as FakeNode);
  expect(w.calls.find((c) => c.method === "POST" && c.path === "/link")?.body).toEqual({
    address: "https://server.tail1234.ts.net",
  });
});

test("a home on a machine its network method gives no name is shown by its own name only", async () => {
  const w = world({
    devices: standalone(),
    nearby: found([tailscaleHome("server", "", "http://100.90.1.3:7589", "open")]),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  expect(m.text()).toContain("serverfound through TailscaleTaking link requests");
  expect(m.text()).not.toContain("on found");
});

test("picking a home that takes no link requests says what to do on it", async () => {
  const w = world({ devices: standalone(), nearby: homesFound });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  await w.click(homeButton(m.root, "Attic home"));
  expect(all(m.root, "input")[0]?.value).toBe("http://100.90.1.9:7589");
  expect(m.text()).toContain(
    "Attic home is not taking link requests now. On it, open Settings, Devices and choose Add a computer, then ask here.",
  );
});

test("looking again after a home opens drops the warning that it takes no link requests", async () => {
  let open = false;
  const w = world({
    devices: standalone(),
    nearby: async () => ({
      status: 200,
      body: found([tailscaleHome("server", "server", "http://100.90.1.3:7589", open ? "open" : "closed")]),
    }),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  await w.click(homeButton(m.root, "server"));
  expect(m.text()).toContain("server is not taking link requests now.");
  open = true;
  await w.click(button(m.root, "Look again"));
  expect(m.text()).toContain("serverfound through TailscaleTaking link requests");
  expect(m.text()).not.toContain("server is not taking link requests now.");
});

test("while it looks it says so, and with none found or no network to look on it says why and offers to look again", async () => {
  let answer: (v: Reply<HomesNearby>) => void = () => {};
  let asked = 0;
  const w = world({
    devices: standalone(),
    nearby: () => {
      asked++;
      return new Promise<Reply<HomesNearby>>((resolve) => (answer = resolve));
    },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  expect(m.text()).toContain("Looking for nearby homes…");
  expect(attr(button(m.root, "Look again"), "aria-busy")).toBe("true");
  await w.settle(async () => answer({ status: 200, body: found([]) }));
  expect(m.text()).toContain("No home found. On your home, choose Add a computer, then look again.");
  await w.click(button(m.root, "Look again"));
  expect(asked).toBe(2);
  await w.settle(async () =>
    answer({
      status: 200,
      body: found([], {
        online: 0,
        checked: 0,
        note: {
          code: "no_network",
          message:
            "pluxy finds homes on the other machines Tailscale sees, and Tailscale does not work here: Tailscale is turned off on this computer.",
          fix: "turn Tailscale on",
        },
      }),
    }),
  );
  expect(nearbyStatus(m.root).textContent).toBe(
    "pluxy cannot look for homes from this computer. A join code or address still works.",
  );
  expect(lookDetails(m.root)).toContain(
    "Tailscale does not work here: Tailscale is turned off on this computer. To fix: turn Tailscale on.",
  );
});

test("the code or address comes first, and a look that never ends holds up neither it nor linking", async () => {
  const w = world({ devices: standalone(), nearby: () => new Promise<Reply<HomesNearby>>(() => {}) });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  const form = all(m.root, "form")[0] as FakeNode;
  const text = form.textContent;
  expect(text.indexOf("Join code or address")).toBe(0);
  expect(text.indexOf("Nearby homes")).toBeGreaterThan(text.indexOf("Ask to link"));
  await w.type(all(form, "input")[0] as FakeNode, `pluxy link ${JOIN}`);
  await w.submit(form);
  expect(w.calls.find((c) => c.method === "POST" && c.path === "/link")?.body).toEqual({ address: JOIN });
  expect(m.text()).toContain("Your home");
});

test("picking another home drops what the last try said", async () => {
  const w = world({
    devices: standalone(),
    nearby: homesFound,
    linkError: { status: 502, code: "home_unreachable", message: "dial tcp: connection refused" },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  await w.click(homeButton(m.root, "server"));
  await w.submit(all(m.root, "form")[0] as FakeNode);
  expect(m.text()).toContain("Nothing answered at that address.");
  expect(lookDetails(m.root)).toContain("dial tcp: connection refused");
  await w.click(homeButton(m.root, "Attic home"));
  expect(m.text()).not.toContain("Nothing answered at that address.");
  expect(m.text()).toContain("Attic home is not taking link requests now.");
});

test("a look that ran out of time says how far it got, and a refused look says why", async () => {
  const w = world({
    devices: standalone(),
    nearby: found([], { online: 120, checked: 100, complete: false }),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  expect(nearbyStatus(m.root).textContent).toBe(
    "pluxy looked at 100 of 120 computers. If your home is not here, use its join code or address.",
  );
  expect(m.text()).not.toContain("No home found");
  await m.unmount();

  const refused = world({
    devices: standalone(),
    nearby: async () => ({
      status: 409,
      error: { code: "conflict", message: "this pluxy is already linked to a home" },
    }),
  });
  const n = await refused.mount();
  await refused.click(button(n.root, "Link to a home"));
  expect(nearbyStatus(n.root).textContent).toBe(
    "pluxy could not look for homes. A join code or address still works.",
  );
  expect(lookDetails(n.root)).toContain("this pluxy is already linked to a home");
});

test("a look some machines did not answer in time says so instead of saying no home runs on them", async () => {
  let reply = found([], { unanswered: 3, complete: false });
  const w = world({ devices: standalone(), nearby: async () => ({ status: 200, body: reply }) });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  expect(nearbyStatus(m.root).textContent).toBe(
    "None of the 3 computers online answered. Look again, or use a join code or address.",
  );
  reply = found([tailscaleHome("server", "server", "http://100.90.1.3:7589", "open")], {
    unanswered: 1,
    complete: false,
  });
  await w.click(button(m.root, "Look again"));
  expect(m.text()).toContain("serverfound through TailscaleTaking link requests");
  expect(nearbyStatus(m.root).textContent).toContain(
    "1 of 3 computers did not answer. If it is your home, look again.",
  );
  expect(m.text()).not.toContain("pluxy looked at");
  expect(m.text()).not.toContain("None of the");
});

test("a look that tried only https says it can miss a home, and why in its details", async () => {
  const w = world({
    devices: standalone(),
    nearby: found([], {
      note: {
        code: "https_only",
        message:
          "pluxy tried only https at 3 machines, not plain http, because Tailscale here runs in userspace networking, so a home that serves plain http is not found",
        fix: "run Tailscale with its own network interface, or give the home's https:// address",
      },
    }),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  expect(nearbyStatus(m.root).textContent).toBe(
    "No home found, but this search can miss one. A join code or address still works.",
  );
  const text = lookDetails(m.root);
  expect(text).toContain("because Tailscale here runs in userspace networking");
  expect(text).toContain(
    "To fix: run Tailscale with its own network interface, or give the home's https:// address.",
  );
});

test("a home whose addresses need https says Tailscale's userspace networking is why when core says so", async () => {
  const w = world({
    devices: {
      ...standalone(),
      ...closedHome("needs_https"),
      note: {
        code: "userspace_networking",
        message:
          "Tailscale here runs in userspace networking: it passes the tailnet's connections on only to 127.0.0.1",
        fix: "make core listen on 127.0.0.1 or on every address",
      },
      linking: { open: true, until: LATER },
    },
    address: "http://127.0.0.1:7589",
  });
  const m = await w.mount();
  expect(m.text()).toContain(
    "not on a home network, so a device links to them over plain http only through a network that encrypts them",
  );
  expect(m.text()).toContain("Tailscale here runs in userspace networking");
  expect(m.text()).toContain("To fix: make core listen on 127.0.0.1 or on every address.");
  expect(m.text()).not.toContain("or a tailnet");
});

test("the Devices page opens the link form at once when its address asks for it, then drops the ask so a reload does not open it again", async () => {
  const w = world({ devices: standalone(), nearby: homesFound, hash: "#/settings/devices?link" });
  const m = await w.mount();
  expect(m.text()).toContain("Nearby homes");
  expect(m.text()).toContain("Ask to link");
  expect(location.hash).toBe("#/settings/devices");
  await m.unmount();

  const reloaded = world({ devices: standalone(), nearby: homesFound, hash: location.hash });
  const n = await reloaded.mount();
  expect(n.text()).not.toContain("Ask to link");
});

const lookDetails = (root: FakeNode) => {
  const [details, ...more] = all(root, "details").filter((d) => d.textContent.startsWith("Details"));
  if (!details || more.length > 0) throw new Error("not one Details");
  expect(attr(details, "open")).toBeFalsy();
  return details.textContent;
};

const nearbyStatus = (root: FakeNode) => {
  const status = all(root, "div").find((d) => attr(d, "data-part") === "nearby-status");
  if (!status) throw new Error("no nearby status");
  return status;
};

test("what the look finds is said in a polite live region: looking, the homes found, or none", async () => {
  let answer: (v: Reply<HomesNearby>) => void = () => {};
  const w = world({
    devices: standalone(),
    nearby: () => new Promise<Reply<HomesNearby>>((resolve) => (answer = resolve)),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  const status = nearbyStatus(m.root);
  expect(attr(status, "role")).toBe("status");
  expect(attr(status, "aria-live")).toBe("polite");
  expect(status.textContent).toBe("Looking for nearby homes…");
  await w.settle(async () => answer({ status: 200, body: homesFound }));
  expect(nearbyStatus(m.root)).toBe(status);
  expect(status.textContent).toBe("Found 2 homes.");
  await w.click(button(m.root, "Look again"));
  await w.settle(async () => answer({ status: 200, body: found([]) }));
  expect(status.textContent).toBe("No home found. On your home, choose Add a computer, then look again.");
});

test("two machines that claim to be the same home are both listed, each saying to check which is yours", async () => {
  const copy = { ...tailscaleHome("server", "server", "http://100.90.1.3:7589", "open"), duplicate_id: true };
  const w = world({
    devices: standalone(),
    nearby: found([copy, { ...copy, machine: "intruder", address: "http://100.90.1.66:7589" }]),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to a home"));
  const rows = all(m.root, "button").filter((b) => attr(b, "data-part") === "nearby-home");
  expect(rows.map((r) => r.textContent)).toEqual([
    "serverfound through TailscaleAnother machine claims to be this same home: check which one is yours.Taking link requests",
    "serveron intruderfound through TailscaleAnother machine claims to be this same home: check which one is yours.Taking link requests",
  ]);
  await w.click(rows[1] as FakeNode);
  expect(all(m.root, "input")[0]?.value).toBe("http://100.90.1.66:7589");
});

test("a linked device shows its home, the connection and when it linked, and Unlink asks first", async () => {
  const w = world({ devices: standalone(), link: linked });
  const m = await w.mount();
  expect(m.text()).toContain("Your home");
  expect(m.text()).toContain("server");
  expect(m.text()).toContain("Online");
  expect(m.text()).toContain("At http://192.168.1.20:7589");
  expect(m.text()).toContain("Linked 5m ago");
  expect(m.text()).not.toContain("pluxy keeps trying to reconnect");
  expect(m.text()).not.toContain("Let your other computers link");
  await w.click(button(m.root, "Unlink"));
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  await w.click(button(m.root, "Yes, unlink"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/link")).toBe(true);
  expect(m.text()).toContain("Let your other computers link");
  expect(m.text()).not.toContain("could not be reached");
});

test("a linked device counts the accounts it uses from its home, and opens the home while it answers", async () => {
  const lent: Account = { ...codexAccount, source: "home" };
  const w = world({ devices: standalone(), link: linked, accounts: [lent, { ...codexAccount, id: "own" }] });
  const m = await w.mount();
  const links = () => all(m.root, "a").map((a) => [a.textContent, attr(a, "href")]);
  expect(links()).toEqual([
    ["Uses 1 account from your home", "#/accounts"],
    ["Open your home", "http://192.168.1.20:7589/panel/"],
  ]);
  w.state.link = { ...linked, connection: "offline" };
  await w.emit("link.changed");
  expect(links()).toEqual([["Uses 1 account from your home", "#/accounts"]]);
});

test("the page says this computer only when it was reached on this computer", async () => {
  expect(onThisComputer("http://127.0.0.1:7589")).toBe(true);
  expect(onThisComputer("http://localhost:7589")).toBe(true);
  expect(onThisComputer(undefined)).toBe(true);
  expect(onThisComputer("http://192.168.1.20:7589")).toBe(false);
  expect(onThisComputer("https://pluxy.example.com")).toBe(false);
  for (const [address, word] of [
    ["http://127.0.0.1:7589", "This computer"],
    ["http://192.168.1.20:7589", "This pluxy"],
  ] as const) {
    const home = world({ devices: { ...standalone(), devices: [laptop] }, view: null, address });
    expect(nodeOf((await home.mount()).root, "home").textContent).toContain(`Home · ${word}`);
    const device = world({ devices: standalone(), link: linked, address });
    expect((await device.mount()).text()).toContain(`${word}laptop`);
    const alone = world({ devices: standalone(), address });
    expect((await alone.mount()).text()).toContain(`${word}server`);
  }
});

test("a home shows Linking only while it takes requests or a join code is out", async () => {
  const w = world({ devices: { ...standalone(), devices: [laptop] } });
  const m = await w.mount();
  expect(m.text()).not.toContain("Linking");
  expect(add(m.root)).toBeDefined();
  w.state.devices = { ...w.state.devices, linking: { open: true, until: LATER } };
  await w.emit("devices.changed");
  expect(m.text()).toContain("LinkingTaking link requests");
  w.state.devices = { ...w.state.devices, linking: { open: false }, codes: [codeOf()] };
  await w.emit("devices.changed");
  expect(m.text()).toContain("LinkingJoin code for one computer");
});

test("a device that never connected says so the same way in the list and on the map", async () => {
  const w = world({ devices: { ...standalone(), devices: [neverBox] } });
  const m = await w.mount();
  expect(m.text()).toContain("Not connected yet");
  expect(m.text()).not.toContain("Offline");
});

test("reconnect guidance clears when a device gets back online", async () => {
  const w = world({ devices: standalone(), link: { ...linked, connection: "connecting" } });
  const m = await w.mount();
  expect(m.text()).toContain("pluxy keeps trying to reconnect");
  w.state.link = linked;
  await w.emit("link.changed");
  expect(m.text()).toContain("Online");
  expect(m.text()).not.toContain("pluxy keeps trying to reconnect");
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
  expect(m.text()).toContain("pluxy keeps trying to reconnect");
  expect(m.text()).toContain("Your home needs to be online to renew shared sign-ins.");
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
    failure: { text: "This pluxy could not finish the link.", details: "disk full" },
  });
});

test("a request that failed after the home had it is explained plainly, its technical reason folded and masked", async () => {
  const cases: [string | undefined, string, string?][] = [
    [
      "link: saving /srv/sam@example.com/state/home-link.json: permission denied",
      "Your home approved it, but this pluxy could not save the link. Check that its disk has space and that pluxy may write to its folder, then ask again.",
      "permission denied",
    ],
    [
      "the home's approval names another pluxy than the one asked",
      "This pluxy could not finish the link.",
      "names another pluxy",
    ],
    [
      "http://sam:pw@192.168.1.20:7589/v0/link/requests/1?wait=1 did not answer as a pluxy home: HTTP 502",
      "Its address no longer answers as a pluxy home. Check that pluxy runs there, then ask again.",
      "HTTP 502",
    ],
    [
      "http://192.168.1.20:7589/v0/link answered with more than 1048576 bytes, which no pluxy home sends",
      "Its address no longer answers as a pluxy home.",
      "1048576 bytes",
    ],
    [
      "the home says: this home cannot read its devices file; its owner has to fix it",
      "the home says: this home cannot read its devices file; its owner has to fix it",
    ],
    [undefined, "This pluxy could not finish the link."],
  ];
  for (const [message, says, reason] of cases) {
    const ended: LinkEnded = { why: "failed", at: EARLIER, home: server, message };
    const w = world({ devices: standalone(), link: { ...none, ended } });
    const m = await w.mountTree(
      <PrivacyContext.Provider value={privacyMasks(true)}>
        <DevicesPage />
      </PrivacyContext.Provider>,
    );
    expect(m.text()).toContain(`Linking to server failed 5m ago: ${says}`);
    if (reason) {
      expect(lookDetails(m.root)).toContain(reason);
      expect(m.text().replace(lookDetails(m.root), "")).not.toContain(reason);
    } else expect(all(m.root, "details")).toHaveLength(0);
    expect(m.text()).not.toContain("sam@example.com");
    expect(m.text()).not.toContain("sam:pw");
    await m.unmount();
  }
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
  expect(homeLinkStatus(underWay())).toMatchObject({ state: "unknown", word: "Linking to a home" });
  expect(homeLinkStatus(underWay({ ended_at: EARLIER, error: refused }))).toBeUndefined();
  expect(homeLinkStatus(linked)).toEqual({
    state: "running",
    word: "Device of server",
    where: "Online",
    address: "http://192.168.1.20:7589",
    href: "#/settings/devices",
    home: { name: "server", panel: "http://192.168.1.20:7589/panel/" },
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

const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;
const nodes = (root: FakeNode) => all(root, "button").filter((b) => attr(b, "data-node") !== undefined);
const nodeOf = (root: FakeNode, key: string) => {
  const found = nodes(root).find((b) => attr(b, "data-node") === key);
  if (!found) throw new Error(`no map node ${key}`);
  return found;
};
const region = (root: FakeNode) => all(root, "section").find((s) => attr(s, "class") === "dmap-details");
const chooseView = async (root: FakeNode, value: string) => {
  const input = all(root, "input").find((i) => i.value === value);
  if (!input) throw new Error(`no view ${value}`);
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
  await settle();
};

const deviceN = (i: number, over: Partial<Device> = {}): Device => ({
  ...laptop,
  id: i.toString(16).padStart(32, "0"),
  name: `box-${String(i).padStart(2, "0")}`,
  ...over,
});
const offlineBox = deviceN(90, { name: "attic", online: false, since: undefined, last_seen: EARLIER });
const neverBox = {
  ...deviceN(91, { name: "garage", online: false, since: undefined }),
  last_seen: undefined,
};
const lackingBox = deviceN(92, { name: "studio", missing_providers: ["pluxy/codex"] });
const lentCodex = {
  accounts: [{ id: "acc-1", lent: true }],
};
const codexAccount: Account = {
  id: "acc-1",
  source: "login",
  state: "ok",
  refreshable: true,
  label: "Work Codex",
  extension: "pluxy/codex",
};

const MAP_VIEWS = ["graph", "timeline", "cards"] as const;

test("deviceState and coreMap say what each device is, what it can use, and keep requests oldest first", () => {
  expect(deviceState({ online: true, last_seen: EARLIER })).toBe("online");
  expect(deviceState({ online: false, last_seen: EARLIER })).toBe("offline");
  expect(deviceState({ online: false })).toBe("never");
  const later = { ...request, id: "req2", name: "late", asked_at: new Date().toISOString() };
  const map = coreMap(
    "server",
    {
      devices: [offlineBox, lackingBox, laptop],
      requests: [later, request],
      accounts: [
        { id: "acc-1", lent: true },
        { id: "acc-2", lent: false, why: "no" },
      ],
    },
    [codexAccount],
  );
  expect(map.home.name).toBe("server");
  expect(map.home.lent.map((r) => r.id)).toEqual(["acc-1"]);
  expect(map.home.notLent.map((r) => r.id)).toEqual(["acc-2"]);
  expect(map.devices.map((d) => [d.device.name, d.state])).toEqual([
    ["studio", "online"],
    ["work laptop", "online"],
    ["attic", "offline"],
  ]);
  const studio = map.devices[0];
  expect(studio?.blocked.map((r) => r.id)).toEqual(["acc-1"]);
  expect(studio?.usable).toEqual([]);
  expect(map.devices[1]?.usable.map((r) => r.id)).toEqual(["acc-1"]);
  expect(map.devices.every((d) => d.requests === undefined)).toBe(true);
  expect(map.asking.map((r) => r.id)).toEqual(["req1", "req2"]);
  expect(mapCounts(map)).toEqual({ online: 2, offline: 1, never: 0, lacking: 1 });
  expect(summaryText(map)).toBe(
    "server is the home. 3 devices: 2 online, 1 offline, 1 lacks a provider. 2 ask to link.",
  );
  expect(summaryText(coreMap("", { devices: [], requests: [], accounts: [] }, []))).toBe(
    "This pluxy is the home. No device is linked yet.",
  );
});

test("the timeline picks the shortest span that holds every device, and places each lane on it", () => {
  const now = Date.parse("2026-12-15T12:00:00Z");
  const at = (minutes: number) => new Date(now - minutes * 60_000).toISOString();
  const one = (d: Device) => coreMap("h", { devices: [d], requests: [], accounts: [] }, []);
  const online = { ...laptop, since: at(15) };
  expect(timelineSpan(one(online), now)).toBe(TIMELINE_SPANS_MS[0]);
  expect(timelineSpan(one({ ...offlineBox, last_seen: at(120) }), now)).toBe(TIMELINE_SPANS_MS[1]);
  expect(timelineSpan(one({ ...offlineBox, last_seen: at(60 * 30) }), now)).toBe(TIMELINE_SPANS_MS[3]);
  expect(timelineSpan(one({ ...offlineBox, last_seen: at(60 * 24 * 30) }), now)).toBe(TIMELINE_SPANS_MS[3]);
  const hour = TIMELINE_SPANS_MS[0];
  const [d] = one(online).devices;
  expect(d && laneOf(d, now, hour)).toEqual({ kind: "online", from: 0.75, clipped: false });
  const [old] = one({ ...laptop, since: at(90) }).devices;
  expect(old && laneOf(old, now, hour)).toEqual({ kind: "online", from: 0, clipped: true });
  const [gone] = one({ ...offlineBox, last_seen: at(30) }).devices;
  expect(gone && laneOf(gone, now, hour)).toEqual({ kind: "offline", seen: 0.5, clipped: false });
  const [fresh] = one({ ...neverBox, linked_at: at(6) }).devices;
  expect(fresh && laneOf(fresh, now, hour)).toEqual({ kind: "never", from: 0.9, clipped: false });
});

test("a choice still on the map stays picked, and arrow keys move along the nodes", () => {
  const map = coreMap("h", { devices: [laptop], requests: [request], accounts: [] }, []);
  expect(pickStillThere(map, { kind: "home" })).toEqual({ kind: "home" });
  expect(pickStillThere(map, { kind: "device", id: laptop.id })).toEqual({ kind: "device", id: laptop.id });
  expect(pickStillThere(map, { kind: "device", id: "gone" })).toBeUndefined();
  expect(pickStillThere(map, { kind: "request", id: "req1" })).toEqual({ kind: "request", id: "req1" });
  expect(pickStillThere(map, { kind: "request", id: "gone" })).toBeUndefined();
  const keys = ["home", "device:a", "request:b"];
  expect(rove(keys, "home", "ArrowDown")).toBe("device:a");
  expect(rove(keys, "device:a", "ArrowRight")).toBe("request:b");
  expect(rove(keys, "request:b", "ArrowDown")).toBe("request:b");
  expect(rove(keys, "device:a", "ArrowUp")).toBe("home");
  expect(rove(keys, "home", "ArrowLeft")).toBe("home");
  expect(rove(keys, "device:a", "End")).toBe("request:b");
  expect(rove(keys, "request:b", "Home")).toBe("home");
  expect(rove(keys, "home", "a")).toBeUndefined();
  expect(rove([], "home", "ArrowDown")).toBeUndefined();
});

test("a home with no saved choice shows the map, and the choice is kept for the next visit", async () => {
  const w = world({ devices: { ...standalone(), devices: [laptop] }, view: null });
  const m = await w.mount();
  expect(all(m.root, "div").some((d) => attr(d, "data-view") === "graph")).toBe(true);
  expect(all(m.root, "input").find((i) => i.value === "graph")?.checked).toBe(true);
  await chooseView(m.root, "timeline");
  expect(w.prefs.get("devices-view")).toBe("timeline");
  expect(all(m.root, "div").some((d) => attr(d, "data-view") === "timeline")).toBe(true);
  await chooseView(m.root, "list");
  expect(w.prefs.get("devices-view")).toBe("list");
  expect(all(m.root, "div").some((d) => attr(d, "data-part") === "devices-map")).toBe(false);
  expect(button(m.root, "Remove")).toBeDefined();
  await chooseView(m.root, "graph");
  expect(w.prefs.has("devices-view")).toBe(false);
  const again = world({ devices: { ...standalone(), devices: [laptop] }, view: "cards" });
  const n = await again.mount();
  expect(all(n.root, "div").some((d) => attr(d, "data-view") === "cards")).toBe(true);
  const bad = world({ devices: { ...standalone(), devices: [laptop] }, view: "sideways" });
  const b = await bad.mount();
  expect(all(b.root, "div").some((d) => attr(d, "data-view") === "graph")).toBe(true);
});

for (const view of MAP_VIEWS) {
  test(`${view}: a home with no device yet shows itself and where the next device goes`, async () => {
    const w = world({ devices: { ...standalone(), linking: { open: true, until: LATER } }, view });
    const m = await w.mount();
    expect(nodes(m.root).map((b) => attr(b, "data-node"))).toEqual(["home"]);
    expect(m.text()).toContain("server");
    expect(m.text()).toContain("Lends no account yet");
    expect(m.text()).toContain(view === "timeline" ? "No device is linked yet" : "Your next device");
    expect(m.text()).toContain("server is the home. No device is linked yet.");
  });

  test(`${view}: a waiting request shows its phrase, and opening it offers Approve`, async () => {
    const w = world({
      devices: { ...standalone(), linking: { open: true, until: LATER }, requests: [request] },
      view,
    });
    const m = await w.mount();
    const node = nodeOf(m.root, "request:req1");
    expect(node.textContent).toContain("desk");
    expect(node.textContent).toContain("Asks to link");
    expect(node.textContent).toContain("prairie-dune-quill");
    expect(attr(node, "aria-expanded")).toBe("false");
    await w.click(node);
    expect(attr(node, "aria-expanded")).toBe("true");
    const details = region(m.root);
    expect(attr(details as FakeNode, "aria-label")).toBe("Details: desk");
    const approves = all(details as FakeNode, "button").filter((b) => b.textContent === "Approve");
    expect(approves.length).toBe(1);
    await w.click(approves[0] as FakeNode);
    expect(w.calls.some((c) => c.method === "POST" && c.path === "/devices/requests/req1/approve")).toBe(
      true,
    );
  });

  test(`${view}: online, offline and never connected devices each say so`, async () => {
    const w = world({ devices: { ...standalone(), devices: [offlineBox, laptop, neverBox] }, view });
    const m = await w.mount();
    expect(nodes(m.root).map((b) => attr(b, "data-node"))).toEqual([
      "home",
      `device:${laptop.id}`,
      `device:${offlineBox.id}`,
      `device:${neverBox.id}`,
    ]);
    const online = nodeOf(m.root, `device:${laptop.id}`).textContent;
    expect(online).toContain("Online");
    expect(online).toContain("Connected 5m ago");
    const offline = nodeOf(m.root, `device:${offlineBox.id}`).textContent;
    expect(offline).toContain("Offline");
    expect(offline).toContain("Last seen 5m ago");
    expect(nodeOf(m.root, `device:${neverBox.id}`).textContent).toContain("Not connected yet");
    expect(m.text()).toContain("3 devices: 1 online, 1 offline, 1 not connected yet.");
  });

  test(`${view}: a device that lacks a provider says which, and its details keep the list's actions`, async () => {
    const w = world({
      devices: { ...standalone(), devices: [lackingBox, laptop], ...lentCodex },
      accounts: [codexAccount],
      view,
    });
    const m = await w.mount();
    const node = nodeOf(m.root, `device:${lackingBox.id}`);
    expect(node.textContent).toContain("ChatGPT (Codex)");
    expect(nodeOf(m.root, `device:${laptop.id}`).textContent).not.toContain("ChatGPT (Codex)");
    await w.click(node);
    const details = region(m.root) as FakeNode;
    expect(details.textContent).toContain("studio cannot use your ChatGPT (Codex) accounts yet");
    expect(details.textContent).toContain("run this on studio:pluxy ext install pluxy/codex");
    expect(details.textContent).toContain("Accounts it cannot use yet");
    expect(details.textContent).toContain("Work Codex");
    expect(details.textContent).toContain("Request counts unavailable");
    await w.click(button(details, "Remove"));
    await w.click(button(m.root, "Yes, remove"));
    expect(w.calls.some((c) => c.method === "DELETE" && c.path === `/devices/${lackingBox.id}`)).toBe(true);
  });

  for (const count of [1, 3, 12]) {
    test(`${view}: ${count} devices each get a node, and the home one more`, async () => {
      const list = Array.from({ length: count }, (_, i) => deviceN(i + 1, { online: i % 3 !== 2 }));
      const w = world({ devices: { ...standalone(), devices: list }, view });
      const m = await w.mount();
      expect(nodes(m.root).length).toBe(count + 1);
      expect(nodes(m.root).filter((b) => attr(b, "tabIndex") === "0").length).toBe(1);
      for (const d of list) expect(m.text()).toContain(d.name);
    });
  }

  test(`${view}: the home's node opens the accounts it lends, and a second click closes it`, async () => {
    const w = world({
      devices: {
        ...standalone(),
        devices: [laptop],
        accounts: [
          { id: "acc-1", lent: true },
          { id: "acc-2", lent: false, why: "its provider cannot lend accounts" },
        ],
      },
      accounts: [codexAccount],
      view,
    });
    const m = await w.mount();
    const home = nodeOf(m.root, "home");
    expect(home.textContent).toContain("Lends 1 account");
    await w.click(home);
    const details = region(m.root) as FakeNode;
    expect(attr(details, "aria-label")).toBe("Details: server");
    expect(details.textContent).toContain("Accounts it lends");
    expect(details.textContent).toContain("Work Codex");
    expect(details.textContent).toContain("Not lent");
    expect(details.textContent).toContain("acc-2");
    await w.click(home);
    expect(region(m.root)).toBeUndefined();
  });

  test(`${view}: devices.changed redraws the map`, async () => {
    const w = world({ devices: { ...standalone(), devices: [laptop] }, view });
    const m = await w.mount();
    expect(nodeOf(m.root, `device:${laptop.id}`).textContent).toContain("Online");
    w.state.devices = {
      ...w.state.devices,
      devices: [{ ...laptop, online: false, since: undefined }, neverBox],
    };
    await w.emit("devices.changed");
    expect(nodeOf(m.root, `device:${laptop.id}`).textContent).toContain("Offline");
    expect(nodeOf(m.root, `device:${neverBox.id}`).textContent).toContain("Not connected yet");
  });
}

test("a device's request count shows where the map keeps room for it, and never a made-up number", async () => {
  const w = world({ devices: standalone() });
  const map = coreMap("server", { devices: [laptop, offlineBox], requests: [], accounts: [] }, []);
  const counted = { ...map, devices: map.devices.map((d, i) => (i === 0 ? { ...d, requests: 42 } : d)) };
  for (const view of ["timeline", "cards"] as const) {
    const m = await w.mountTree(<DevicesMap map={counted} view={view} details={() => null} />);
    const slots = all(m.root, "span").filter((s) => attr(s, "data-part") === "device-usage");
    expect(slots.map((s) => s.textContent)).toEqual(["42 requests", "–Request counts unavailable"]);
  }
});

test("the timeline keeps a device's full name in a tooltip, beside the chip naming the providers it lacks", async () => {
  const w = world({ devices: standalone() });
  const long = deviceN(93, {
    name: "studio-workstation-in-the-basement-office-rack-04",
    missing_providers: ["pluxy/codex"],
  });
  const map = coreMap("server", { devices: [long], requests: [], accounts: [] }, []);
  const m = await w.mountTree(<DevicesMap map={map} view="timeline" details={() => null} />);
  const name = all(m.root, "span").find(
    (s) => attr(s, "class") === "dtl-name-text" && s.textContent === long.name,
  );
  expect(attr(name as FakeNode, "title")).toBe(long.name);
  const chip = all(m.root, "span").find((s) => attr(s, "class") === "dtl-lacks");
  expect(chip?.textContent).toContain("Lacks ChatGPT (Codex)");
});

for (const view of [...MAP_VIEWS, "list"]) {
  test(`${view}: device details show both request counts and open usage for that device`, async () => {
    const reported = { ...laptop, requests: { last_hour: 3, today: 12 } };
    const w = world({ devices: { ...standalone(), devices: [reported] }, view });
    const m = await w.mount();
    if (view !== "list") {
      const node = nodeOf(m.root, `device:${laptop.id}`);
      if (view === "cards") expect(node.textContent).toContain("3 requests");
      await w.click(node);
    }
    const row = view === "list" ? m.root : region(m.root);
    if (!row) throw new Error("missing device details");
    expect(row.textContent).toContain("3 requests in the last hour");
    expect(row.textContent).toContain("12 requests today");
    expect(m.text()).not.toContain("Today starts at midnight");
    await openInfo(m.root, "How requests are counted");
    expect(m.text()).toContain("Today starts at midnight on your home computer.");
    const links = all(row, "a").filter((a) => a.textContent === "View usage");
    expect(links.map((a) => attr(a, "href"))).toEqual([`#/usage?device=${laptop.id}`]);
  });
}

test("the list distinguishes zero requests from missing counts and follows updates", async () => {
  const w = world({ devices: { ...standalone(), devices: [laptop] } });
  const m = await w.mount();
  expect(m.text()).not.toContain("0 requests");
  expect(m.text()).not.toContain("View usage");
  w.state.devices.devices = [{ ...laptop, requests: { last_hour: 1, today: 0 } }];
  await w.emit("devices.changed");
  expect(m.text()).toContain("1 request in the last hour");
  expect(m.text()).toContain("0 requests today");
  expect(m.text()).toContain("View usage");
});

test("the home's wires leave from ports spread along its edge, centred, and never wider than the node", () => {
  expect(ports(0, 50)).toEqual([]);
  expect(ports(1, 50)).toEqual([50]);
  expect(ports(3, 50)).toEqual([45, 50, 55]);
  const many = ports(13, 100);
  expect(many[0]).toBe(72);
  expect(many[12]).toBe(128);
  expect(many[6]).toBe(100);
});

const backupFile = (name: string, body: string, size = body.length) => {
  let read = false;
  return {
    file: {
      name,
      size,
      webkitRelativePath: `backup/${name}`,
      text: async () => {
        read = true;
        return body;
      },
    },
    wasRead: () => read,
  };
};

test("a backup folder over the take-over cap is refused before any file is read", async () => {
  const a = backupFile("a.json", "{}", MAX_BACKUP_BYTES / 2 + 1);
  const b = backupFile("b.json", "{}", MAX_BACKUP_BYTES / 2);
  const read = await readBackup([a.file, b.file]);
  expect(read?.kind).toBe("refused");
  expect(read?.kind === "refused" && read.problem).toContain("more than 1 MiB");
  expect(a.wasRead() || b.wasRead()).toBe(false);
});

test("a backup folder under the cap whose request would be over it is refused", async () => {
  const body = `{"pad":"${"a".repeat(MAX_BACKUP_BYTES - 20)}"}`;
  const only = backupFile("only.json", body, body.length);
  const read = await readBackup([only.file]);
  expect(body.length).toBeLessThanOrEqual(MAX_BACKUP_BYTES);
  expect(read?.kind === "refused" && read.problem).toContain("more than 1 MiB");
});

test("a backup folder reads only its own .json files, and says when it has none", async () => {
  const work = backupFile("work.json", '{"id":"work"}');
  const notes = backupFile("notes.txt", "hello", MAX_BACKUP_BYTES * 2);
  const read = await readBackup([work.file, notes.file]);
  expect(read).toEqual({ kind: "read", folder: "backup", accounts: [{ id: "work" }] });
  expect(notes.wasRead()).toBe(false);
  expect(await readBackup([notes.file])).toEqual({ kind: "none", folder: "backup" });
});
