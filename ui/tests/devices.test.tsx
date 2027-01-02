import { afterEach, expect, jest, spyOn, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { act } from "preact/test-utils";
import {
  type Account,
  api,
  type ComputersTraffic,
  type ComputerTraffic,
  type Device,
  type DeviceRemoved,
  type DevicesReply,
  type HomeComputer,
  type HomeComputers,
  type HomesNearby,
  type JoinCode,
  type JoinCodeAsk,
  type LentKey,
  type LinkAttempt,
  type LinkEnded,
  type LinkStatus,
  type NoAddressWhy,
} from "../kit/api";
import type { ClientKey } from "../kit/api/config";
import type { NetworkMethod } from "../kit/api/network";
import type { Gate } from "../kit/api/packages";
import { useDeviceSummary } from "../kit/attention";
import { Toasts } from "../kit/base/toasts";
import { type CoreEvent, createEventHub } from "../kit/events";
import { homeLinkStatus } from "../kit/homeLink";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { endedText } from "../kit/pages/deviceLink";
import { DevicesPage } from "../kit/pages/devices";
import {
  codeEnd,
  codeProgress,
  lentRows,
  linkAddress,
  linkCommand,
  onThisComputer,
  osName,
  pageAddress,
  readLinkInput,
} from "../kit/pages/devices.helpers";
import { MAX_BACKUP_BYTES, readBackup } from "../kit/pages/homeFlow";
import { PrivacyContext, PrivacyState, privacyMasks } from "../kit/privacy";
import { withSharedReads } from "../kit/sharedReads";
import { clockText } from "../kit/time";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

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
  if (jest.isFakeTimers()) jest.useRealTimers();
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
  limited_to: null,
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

const gateOf = (id: string): Gate => ({
  id,
  version: "1.0.0",
  source: { kind: "url", url: "https://acme.example/index.json" },
  tier: "unverified",
  notice: "",
  sha256: `sum-${id}`,
});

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
  update?: (path: string) => number | Promise<number>;
  devicesRead?: () => Promise<number> | undefined;
  accountsRead?: () => number;
  link?: LinkStatus;
  address?: string;
  removed?: DeviceRemoved;
  accounts?: Account[];
  safeMode?: boolean;
  linkError?: { status: number; code: string; message: string; reason?: string };
  homeAnswers?: Promise<void>;
  reconnect?: Promise<number>;
  linkOffline?: boolean;
  olderCodes?: boolean;
  codeError?: { status: number; code: string; message: string };
  homeTold?: boolean;
  nearby?: HomesNearby | (() => Promise<Reply<HomesNearby>>);
  hash?: string;
  traffic?: ComputersTraffic;
  recording?: boolean;
  taken?: string;
  keys?: ClientKey[];
  limitKeys?: LentKey[];
  groupChanges?: Device[];
  limitFailure?: number;
  tailscale?: NetworkMethod;
  shareError?: { code: string; message: string; fix?: string };
  listensLater?: boolean;
  siblings?: HomeComputers;
  unsafeMove?: boolean;
  takeover?: Promise<void>;
  takeoverError?: Reply<never>;
  unlink?: Promise<void>;
  switching?: Promise<void>;
}) {
  Object.defineProperty(globalThis, "location", { configurable: true, value: { hash: opts.hash ?? "" } });
  const navigate = (_: unknown, __: string, url: string) => {
    location.hash = url;
  };
  Object.defineProperty(globalThis, "history", {
    configurable: true,
    value: { replaceState: navigate, pushState: navigate },
  });
  const calls: Call[] = [];
  const linkReads: Promise<LinkStatus | undefined>[] = [];
  const trafficReads: Promise<ComputersTraffic | undefined>[] = [];
  let made = 0;
  const prefs = new Map<string, string>();
  const state = { devices: opts.devices, link: opts.link ?? none };
  const answer = {
    providerError: false,
    shareError: opts.shareError,
    linkError: opts.linkError,
    lostSwitchReply: false,
  };
  const stream: { on?: (e: CoreEvent) => void } = {};
  const reply = <T,>(status: number, body?: unknown) => ({ status, body }) as Reply<T>;
  const host: Host = {
    call: async <T,>(method: Method, path: string, body?: unknown) => {
      calls.push({ method, path, body });
      if (method === "GET" && path === "/client-keys" && opts.keys) return reply<T>(200, { keys: opts.keys });
      if (method === "GET" && path === "/devices") {
        const snapshot = state.devices;
        const read = opts.devicesRead?.();
        return reply<T>(read ? await read : 200, snapshot);
      }
      if (method === "PUT" && path === "/devices/group")
        return reply<T>(200, { changed: opts.groupChanges?.map((device) => ({ device })) ?? [] });
      if (method === "GET" && path === "/link") {
        const read = linkReads.shift();
        const link = read ? await read : state.link;
        return reply<T>(link ? 200 : 503, link);
      }
      if (method === "GET" && path === "/devices/traffic" && opts.traffic) {
        const read = trafficReads.shift();
        const traffic = read ? await read : opts.traffic;
        return reply<T>(traffic ? 200 : 503, traffic);
      }
      if (method === "GET" && path === "/link/computers" && opts.siblings)
        return reply<T>(200, opts.siblings);
      if (method === "POST" && path === "/home/keep") {
        delete state.devices.renewal_pause;
        return reply<T>(200, {});
      }
      if (method === "POST" && path === "/home/take-over") {
        await opts.takeover;
        if (opts.takeoverError) return opts.takeoverError;
        return reply<T>(200, { accounts: ["new"], unlinked: false, home_told: false });
      }
      if (method === "POST" && path === "/home/move") {
        const moved = !(body as { check: boolean }).check;
        const unlinked = moved ? state.devices.devices.map((d) => d.name) : [];
        if (moved) {
          state.devices = { ...state.devices, devices: [] };
          state.link = linked;
        }
        return reply<T>(200, {
          home: server,
          sign_ins_travel: !opts.unsafeMove,
          moved,
          sign_ins: ["a"],
          unlinked,
        });
      }
      if (method === "PATCH" && path.startsWith("/devices/")) {
        const change = body as { name?: string; limited_to?: string[] | null };
        if (change.name !== undefined && change.name === opts.taken)
          return { status: 409, error: { code: "conflict", message: "taken" } } as Reply<T>;
        if ("limited_to" in change && opts.limitFailure !== undefined) return reply<T>(opts.limitFailure);
        const next = (d: Device): Device =>
          change.name !== undefined
            ? { ...d, name: change.name }
            : {
                ...d,
                limited_to: change.limited_to ?? undefined,
                access_revision: d.access_revision && "updated",
              };
        state.devices = { ...state.devices, devices: state.devices.devices.map(next) };
        return reply<T>(200, { device: state.devices.devices[0], keys: opts.limitKeys });
      }
      if (method === "GET" && path === "/network" && opts.tailscale)
        return reply<T>(200, { methods: [opts.tailscale] });
      if (method === "GET" && path === "/settings")
        return reply<T>(200, {
          listen: "127.0.0.1:7589",
          hash: "h1",
          usage: { enabled: opts.recording ?? true },
        });
      if (method === "PATCH" && path === "/settings") {
        if (opts.listensLater) return reply<T>(200, { listen_after_restart: "0.0.0.0:7589" });
        state.devices = { ...state.devices, ...standalone(), why: undefined };
        return reply<T>(200, { listen: "0.0.0.0:7589" });
      }
      if (method === "POST" && path === "/network/tailscale/share") {
        if (answer.shareError) return { status: 409, error: answer.shareError } as Reply<T>;
        const addresses = [{ url: "https://server.tail1.ts.net", kind: "tailnet" as const }];
        state.devices = { ...state.devices, addresses, reachable: true, why: undefined };
        return reply<T>(200, opts.tailscale);
      }
      if (method === "GET" && path === "/link/homes") {
        if (typeof opts.nearby === "function") return (await opts.nearby()) as Reply<T>;
        return reply<T>(200, opts.nearby ?? noHomes);
      }
      if (method === "GET" && path === "/status" && opts.safeMode !== undefined)
        return reply<T>(200, { safe_mode: opts.safeMode, extensions: [{ id: "pluxy/codex" }] });
      if (method === "GET" && path === "/accounts")
        return reply<T>(opts.accountsRead?.() ?? 200, { accounts: [...(opts.accounts ?? [])] });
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
        const { computers = 1, limited_to } = body as JoinCodeAsk;
        const code = codeOf({ id, computers, ...(limited_to && !opts.olderCodes && { limited_to }) });
        state.devices = { ...state.devices, codes: [...(state.devices.codes ?? []), code] };
        return reply<T>(200, { code, join: `${JOIN}${made}` });
      }
      if (method === "DELETE" && path.startsWith("/devices/codes/")) {
        const id = path.slice("/devices/codes/".length);
        state.devices = { ...state.devices, codes: state.devices.codes?.filter((c) => c.id !== id) };
        return reply<T>(204);
      }
      if (method === "POST" && path.endsWith("/approve")) {
        const limit =
          body && typeof body === "object" && "limited_to" in body
            ? body.limited_to
            : state.devices.requests[0]?.limited_to;
        const device = { ...laptop, name: "desk", limited_to: Array.isArray(limit) ? limit : undefined };
        state.devices = { ...state.devices, requests: [], devices: [device] };
        return reply<T>(200, { device: state.devices.devices[0] });
      }
      if (method === "POST" && path.endsWith("/decline")) {
        state.devices = { ...state.devices, requests: [] };
        return reply<T>(204);
      }
      if (method === "POST" && path.startsWith("/link/reconnect/"))
        return reply<T>((await opts.reconnect) ?? 202);
      if (method === "POST" && (path === "/link" || path.startsWith("/link/switch/"))) {
        if (path !== "/link") {
          await opts.switching;
          if (path !== `/link/switch/${state.link.switch_revision}` || state.link.connection === "online")
            return { status: 409, error: { code: "conflict", message: "link changed" } };
        } else if (opts.homeAnswers) await opts.homeAnswers;
        if (opts.linkOffline) return reply<T>(0);
        if (answer.linkError) {
          const { status, code, message, reason } = answer.linkError;
          const error = { code, message };
          return { status, error, details: { error, reason } };
        }
        if (path !== "/link") {
          state.link = { ...linked, home: { ...server, core_id: "f".repeat(32), name: "studio" } };
          return answer.lostSwitchReply ? reply<T>(0) : reply<T>(200, state.link);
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
      if (method === "POST" && path.endsWith("/update") && opts.update)
        return reply<T>(await opts.update(path));
      if (method === "POST" && path.endsWith("/providers")) {
        if (answer.providerError)
          return { status: 409, error: { code: "conflict", message: "studio went offline" } } as Reply<T>;
        if (path !== "/link/providers") return reply<T>(202, { device: state.devices.devices[0] });
        const allow = (body as { allow?: { id: string }[] }).allow;
        const providers = (state.link.providers ?? []).filter((p) => !allow?.some((a) => a.id === p.id));
        state.link = {
          ...state.link,
          providers: providers.map((p) => (p.state === "needs_ok" ? { ...p, gate: gateOf(p.id) } : p)),
        };
        return reply<T>(202, state.link);
      }
      if (method === "DELETE" && (path === "/link" || path.startsWith("/link/switch/"))) {
        if (opts.unlink) await opts.unlink;
        if (path !== "/link" && path !== `/link/switch/${state.link.switch_revision}`)
          return { status: 409, error: { code: "conflict", message: "link changed" } };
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
  const events = createEventHub(host);
  const kit = {
    toasts,
    host,
    api: api(withSharedReads(host)),
    privacy: new PrivacyState(false, () => {}),
    unauthorized: () => {},
    extensionsChanged: () => {},
    events,
  } as Kit;
  const mountTree = async (tree: ComponentChildren) => {
    const m = await mountIn(<KitContext.Provider value={kit}>{tree}</KitContext.Provider>);
    unmounts.push(m.unmount);
    return m;
  };
  const mount = () => mountTree(<DevicesPage />);
  const emit = async (type: string, data?: unknown) => {
    await act(async () => {
      stream.on?.({ id: 1, at: new Date().toISOString(), type, data });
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
    api: kit.api,
    linkReads,
    trafficReads,
    events,
    calls,
    state,
    answer,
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

test("the Devices badge follows link requests without rereading the list for usage", async () => {
  const w = world({ devices: home(laptop) });
  function Badge() {
    const { asking } = useDeviceSummary(w.api, w.events, true);
    return <span>{asking}</span>;
  }
  const m = await w.mountTree(<Badge />);
  expect(m.text()).toBe("0");
  w.state.devices = { ...home(laptop), requests: [request] };
  await w.emit("device.asked");
  expect(m.text()).toBe("1");
  await w.emit("devices.changed", { usage: true });
  expect(w.reads("/devices")).toBe(2);
  w.state.devices = home(laptop);
  await w.emit("devices.changed", {});
  expect(m.text()).toBe("0");
});

test("one device change refreshes the badge and the page with a single current list", async () => {
  const first = Promise.withResolvers<number>();
  let hold = false;
  const w = world({
    devices: home(laptop),
    devicesRead: () => (hold ? first.promise : undefined),
  });
  function Frame() {
    const { asking } = useDeviceSummary(w.api, w.events, true);
    return (
      <>
        <span>{asking} waiting</span>
        <DevicesPage />
      </>
    );
  }
  const m = await w.mountTree(<Frame />);
  const initial = w.reads("/devices");
  hold = true;
  w.state.devices = home({ ...laptop, name: "old name" });
  await w.emit("devices.changed");
  expect(w.reads("/devices") - initial).toBe(1);
  hold = false;
  w.state.devices = { ...home({ ...laptop, name: "new name" }), requests: [request] };
  await w.emit("device.asked");
  expect(w.reads("/devices") - initial).toBe(2);
  expect(m.text()).toContain("1 waiting");
  expect(m.text()).toContain("new name");
  first.resolve(200);
  await settle();
  expect(m.text()).toContain("1 waiting");
  expect(m.text()).toContain("new name");
});

test("switching cores keeps a late link request off the current badge", async () => {
  const first = Promise.withResolvers<number>();
  const old = world({
    devices: { ...standalone(), requests: [request] },
    devicesRead: () => first.promise,
  });
  const next = world({ devices: standalone() });
  function Badge() {
    const [core, setCore] = useState(old);
    const { asking } = useDeviceSummary(core.api, core.events, true);
    return (
      <button type="button" onClick={() => setCore(next)}>
        {asking}
      </button>
    );
  }
  const m = await old.mountTree(<Badge />);
  await old.click(button(m.root, "0"));
  expect(next.reads("/devices")).toBe(1);
  first.resolve(200);
  await settle();
  expect(m.text()).toBe("0");
  next.state.devices = { ...standalone(), requests: [request] };
  await next.emit("device.asked");
  expect(m.text()).toBe("1");
});

for (const signedOut of [false, true]) {
  const after = signedOut ? "signing out" : "a newer answer";
  test(`the Devices badge ignores an older answer after ${after}`, async () => {
    const first = Promise.withResolvers<number>();
    const asking = { ...standalone(), requests: [request] };
    let hold = true;
    const w = world({
      devices: signedOut ? asking : standalone(),
      devicesRead: () => (hold ? first.promise : undefined),
    });
    const Badge = () => {
      const [active, setActive] = useState(true);
      const { asking: count } = useDeviceSummary(w.api, w.events, active);
      return (
        <button type="button" onClick={() => setActive(false)}>
          {count}
        </button>
      );
    };
    const m = await w.mountTree(<Badge />);
    expect(w.reads("/devices")).toBe(1);
    hold = false;
    w.state.devices = asking;
    if (signedOut) await w.click(button(m.root, "0"));
    else await w.emit("device.asked");
    expect(m.text()).toBe(signedOut ? "0" : "1");
    first.resolve(200);
    await settle();
    expect(m.text()).toBe(signedOut ? "0" : "1");
    expect(w.reads("/devices")).toBe(signedOut ? 1 : 2);
  });
}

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

test("operating systems read as people name them", () => {
  expect(osName("darwin")).toBe("macOS");
  expect(osName("linux")).toBe("Linux");
  expect(osName("plan9")).toBe("plan9");
  expect(osName(undefined)).toBeUndefined();
});

test("lent accounts are named from the account list, and fall back to their ID", () => {
  const rows = lentRows(
    [
      { id: "acc-1", lent: true },
      { id: "acc-2", lent: false, why: "it needs signing in again on your home" },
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
      why: "it needs signing in again on your home",
    },
  ]);
});

const posts = (w: { calls: Call[] }, path: string) =>
  w.calls.filter((c) => c.method === "POST" && c.path === path).map((c) => c.body);
const codeHelp = (root: FakeNode) =>
  all(root, "details").find((d) => d.textContent.startsWith("It does not work"))?.textContent;
const add = (root: FakeNode) => button(root, "Add a computer");
const closeSide = (root: FakeNode) =>
  all(parts(root, "devices-side")[0] as FakeNode, "button").find((b) =>
    b.attributes.some((a) => a.name === "aria-label" && a.value === "Close"),
  ) as FakeNode;
const inDialog = (root: FakeNode) =>
  (parts(root, "devices-side")[0] ?? parts(root, "dialog")[0])?.textContent ?? "";

test("standalone offers both choices; adding a computer shows one command with a join code", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  expect(m.text()).toContain("Add another computer");
  expect(m.text()).toContain("Use its accounts here");
  await w.click(add(m.root));
  expect(posts(w, "/devices/codes")).toEqual([{ address: "http://192.168.1.20:7589" }]);
  expect(posts(w, "/devices/linking")).toHaveLength(1);
  const dialog = inDialog(m.root);
  expect(dialog).toContain(`pluxy link ${JOIN}1`);
  expect(dialog).toContain("This join code links one computer and ends in 9m.");
  expect(codeHelp(m.root)).toContain(
    "This code expires in 9m or when one computer joins, whichever comes first.",
  );
  expect(dialog).toContain("pluxy cannot show it again");
  expect(dialog).toContain("on the same network as this one, or run Tailscale signed in to the same account");
  expect(dialog).toContain("It has no pluxy yet");
  expect(dialog).toContain("Waiting for it to join…");
  expect(parts(parts(m.root, "devices-side")[0] as FakeNode, "copy-button").length).toBeGreaterThan(0);
  expect(
    all(m.root, "input").some((i) => i.attributes.some((a) => a.name === "type" && a.value === "number")),
  ).toBe(false);
});

test("a join code is gone from the page once the dialog closes, and is kept nowhere", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(add(m.root));
  expect(m.text()).toContain(JOIN);
  await w.click(closeSide(m.root));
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
  expect(codeHelp(m.root)).toContain(
    "This code expires in 9m or when 3 computers have joined, whichever comes first.",
  );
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

test("a join code for chosen accounts says how many it gives, and lists it", async () => {
  const w = world({ devices: standalone(), accounts: [codexAccount, { ...codexAccount, id: "acc-2" }] });
  const m = await w.mount();
  await w.click(add(m.root));
  await w.click(button(m.root, "Only some accounts"));
  const dialog = () => parts(m.root, "devices-side")[0] as FakeNode;
  expect(ticks(dialog()).map((i) => i.checked)).toEqual([false, false]);
  await change(ticks(dialog())[0]);
  await change(radio(dialog(), "all"));
  await change(radio(dialog(), "chosen"));
  expect(ticks(dialog()).map((i) => i.checked)).toEqual([true, false]);
  await w.submit(all(dialog(), "form")[0] as FakeNode);
  expect(posts(w, "/devices/codes")[1]).toMatchObject({ computers: 1, limited_to: ["acc-1"] });
  expect(inDialog(m.root)).toContain("It gives one account only.");
  expect(w.calls.filter((c) => c.method === "DELETE").map((c) => c.path)).toEqual(["/devices/codes/made1"]);
  await w.click(closeSide(m.root));
  expect(m.text()).toContain("Only one account");
});

test("a home without sign-ins can exclude future accounts from a new join code", async () => {
  const w = world({ devices: standalone(), accounts: [] });
  const m = await w.mount();
  await w.click(add(m.root));
  await w.click(button(m.root, "Only some accounts"));
  const form = first(m.root, "form");
  expect(radio(form, "chosen")?.checked).toBe(true);
  expect(form.textContent).toContain("It gives no accounts.");
  await w.submit(form);
  expect(posts(w, "/devices/codes")[1]).toMatchObject({ computers: 1, limited_to: [] });
  expect(inDialog(m.root)).toContain("It gives no accounts.");
});

test("a code for several computers keeps the limit when the last account disappears", async () => {
  const opts = { devices: standalone(), accounts: [codexAccount] };
  const w = world(opts);
  const m = await w.mount();
  await w.click(add(m.root));
  await w.click(button(m.root, "Several computers"));
  const dialog = parts(m.root, "devices-side")[0];
  if (!dialog) throw new Error("missing Add a computer");
  expect(radio(dialog, "all")?.checked).toBe(true);
  await change(radio(dialog, "chosen"));
  expect(ticks(dialog).map((i) => i.checked)).toEqual([false]);
  await change(ticks(dialog)[0]);
  opts.accounts = [];
  await w.emit("account.changed");
  expect(ticks(dialog)).toHaveLength(0);
  expect(radio(dialog, "chosen")?.checked).toBe(true);
  expect(dialog.textContent).toContain("It gives no accounts.");
  opts.accounts = [{ ...codexAccount, label: "Travel" }];
  await w.emit("account.changed");
  expect(ticks(dialog).map((i) => i.checked)).toEqual([false]);
  await w.submit(first(dialog, "form"));
  expect(posts(w, "/devices/codes")[1]).toMatchObject({ computers: 2, limited_to: [] });
});

test("a pluxy that ignores the chosen accounts has its join code ended, and it is never shown", async () => {
  const w = world({ devices: standalone(), accounts: [codexAccount], olderCodes: true });
  const m = await w.mount();
  await w.click(add(m.root));
  await w.click(button(m.root, "Only some accounts"));
  await w.submit(all(parts(m.root, "devices-side")[0] as FakeNode, "form")[0] as FakeNode);
  expect(inDialog(m.root)).toContain("This pluxy is too old to make a join code for chosen accounts.");
  expect(m.text()).not.toContain(`${JOIN}2`);
  expect(w.calls.filter((c) => c.method === "DELETE").map((c) => c.path)).toEqual(["/devices/codes/made2"]);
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
  await w.click(button(parts(m.root, "devices-side")[0] as FakeNode, "Approve"));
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
  const dialog = () => parts(m.root, "devices-side")[0] as FakeNode;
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
  await w.submit(
    all((parts(m.root, "devices-side")[0] ?? parts(m.root, "dialog")[0]) as FakeNode, "form")[0] as FakeNode,
  );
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

test("while your home is asked, the link form says so and Cancel waits for the answer", async () => {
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
  await w.click(button(m.root, "Link to your home"));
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
    hash: "#/devices?link",
  });
  const m = await w.mount();
  expect(m.text()).toContain("Linking with a join code, started 5m ago. Your home has not answered yet.");
  expect(m.text()).toContain("This cannot be cancelled until your home answers");
  expect(all(m.root, "form")).toHaveLength(0);
  const offers = () => all(m.root, "button").map((b) => b.textContent);
  expect(offers()).not.toContain("Link to your home");
  expect(offers()).not.toContain("Add a computer");
  expect(m.text()).not.toContain("Add another computer");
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
  expect(offers()).toContain("Add a computer");
  await w.click(button(m.root, "Link to your home"));
  expect(all(m.root, "form")).toHaveLength(1);

  w.state.link = linked;
  await w.emit("link.changed");
  expect(m.text()).toContain("2 of 2 computers online");
});

test("a failed try is explained plainly, with only a technical reason kept in Details and masked", async () => {
  const at = "http://192.168.1.20:7589";
  const dial =
    "your home cannot be reached: Get http://sam:pw@192.168.1.20:7589: dial tcp: refused for sam@example.com";
  const cases: [Partial<LinkAttempt>, string, string?][] = [
    [
      { code: "asker_left", error: "the page or command that started it closed" },
      "Linking failed 5m ago: The page or command that started it closed before your home answered. Link again, with the same join code if you used one.",
    ],
    [{ code: "code_ended", error: "this code ran out" }, "Linking failed 5m ago: This join code ran out."],
    [
      { code: "invalid_request", error: "your home does not know this join code: copy all of it" },
      "Linking failed 5m ago: your home does not know this join code: copy all of it",
    ],
    [
      { code: "home_refused", error: "your home says: 16 requests wait already" },
      "Linking failed 5m ago: your home says: 16 requests wait already",
    ],
    [
      { join_code: true, code: "home_unreachable", error: dial },
      "Linking failed 5m ago: Your home did not answer at any address in this join code.",
      "dial tcp: refused",
    ],
    [
      { join_code: true, code: "home_blocked", error: "no answer came in time" },
      "Linking failed 5m ago: Your home does not answer, though this computer is on its network.",
      "no answer came in time",
    ],
    [
      { address: at, code: "home_elsewhere", error: "no answer came in time" },
      `Linking to ${at} failed 5m ago: This computer is not on your home's network.`,
      "no answer came in time",
    ],
    [
      { code: "home_unreachable", error: "your home cannot be reached: no computer has that name" },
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
      `Linking to ${at} failed 5m ago: That address is not on your local network.`,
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
    } else expect(all(m.root, "details").filter((d) => d.textContent.startsWith("Details"))).toHaveLength(0);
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
  await w.click(button(m.root, "Link to your home"));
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
  expect(button(m.root, "Link to your home")).toBeDefined();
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
  expect(inDialog(m.root)).toContain("Other computers cannot reach this pluxy yet.");
  expect(posts(w, "/devices/codes")).toHaveLength(0);
  const form = all(
    (parts(m.root, "devices-side")[0] ?? parts(m.root, "dialog")[0]) as FakeNode,
    "form",
  )[0] as FakeNode;
  await w.submit(form);
  expect(inDialog(m.root)).toContain("Give the address other computers reach this pluxy at.");
  await w.type(all(form, "input")[0] as FakeNode, " https://pluxy.example.com ");
  await w.submit(form);
  expect(posts(w, "/devices/codes")).toEqual([{ address: "https://pluxy.example.com" }]);
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}1`);
});

const tailscale = (state: string, detail = {}): NetworkMethod => ({
  id: "tailscale",
  label: "Tailscale",
  state,
  notes: [],
  addresses: [],
  peers: [],
  detail,
});
const closed = (): DevicesReply => ({ ...standalone(), ...closedHome("loopback") });
const atHere = "http://127.0.0.1:7589";

test("a pluxy nobody reaches opens to your local network from the same dialog, then makes the code", async () => {
  const w = world({ devices: closed(), address: atHere, tailscale: tailscale("not_installed") });
  const m = await w.mount();
  await w.click(add(m.root));
  expect(inDialog(m.root)).toContain("Install Tailscale on this computer and sign in.");
  await w.click(button(m.root, "Use your local network"));
  await settle();
  expect(w.calls.filter((c) => c.method === "PATCH").map((c) => c.body)).toEqual([
    { listen: "0.0.0.0:7589", base_hash: "h1" },
  ]);
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}1`);
});

test("a pluxy that listens on the network only after a restart says so", async () => {
  const w = world({ devices: closed(), address: atHere, listensLater: true });
  const m = await w.mount();
  await w.click(add(m.root));
  await w.click(button(m.root, "Use your local network"));
  expect(inDialog(m.root)).toContain("pluxy listens on the network once it restarts");
  expect(posts(w, "/devices/codes")).toHaveLength(0);
});

test("Tailscale shares it from the same dialog, and says what it lacks when it cannot", async () => {
  const w = world({
    devices: closed(),
    address: atHere,
    tailscale: tailscale("running"),
    shareError: { code: "https_off", message: "this tailnet has no certificates", fix: "turn on HTTPS" },
  });
  const m = await w.mount();
  await w.click(add(m.root));
  await w.click(button(m.root, "Share through Tailscale"));
  expect(inDialog(m.root)).toContain("this tailnet has no certificates To fix: turn on HTTPS.");
  w.answer.shareError = undefined;
  await w.click(button(m.root, "Share through Tailscale"));
  expect(inDialog(m.root)).toContain(`pluxy link ${JOIN}1`);
  expect(inDialog(m.root)).toContain("That computer has to run Tailscale, signed in to the same account");
});

test("signing in to Tailscale is one link", async () => {
  const w = world({
    devices: closed(),
    address: atHere,
    tailscale: tailscale("logged_out", { login_url: "https://login.tailscale.com/a/1" }),
  });
  const m = await w.mount();
  await w.click(add(m.root));
  const link = all(m.root, "a").find((a) => a.textContent === "Sign in to Tailscale") as FakeNode;
  expect(attr(link, "href")).toBe("https://login.tailscale.com/a/1");
});

test("a computer that joined distinguishes shared accounts from providers it still needs", async () => {
  const w = world({
    devices: { ...standalone(), accounts: [{ id: "acc-1", lent: true }] },
    accounts: [codexAccount],
  });
  const m = await w.mount();
  await w.click(add(m.root));
  const joined: Device = {
    ...laptop,
    code: "made1",
    missing_providers: ["pluxy/codex"],
    providers: [{ id: "pluxy/codex", state: "installing" }],
    status: {
      reported_at: EARLIER,
      packages: [],
      accounts: [{ id: "own", name: "Personal", source: "login", state: "active" }],
    },
  };
  w.state.devices = { ...w.state.devices, devices: [joined], codes: [] };
  await w.emit("devices.changed");
  const text = inDialog(m.root);
  expect(text).toContain("work laptop is linked.");
  expect(text).not.toContain("It can use one account");
  expect(text).toContain("This home shares one account");
  expect(text).toContain("One account was on it already and stays there: Personal.");
  expect(text).toContain("work laptop is adding the provider its accounts need.");
  expect(text).not.toContain("pluxy setup");
  const report = async (device: Device) => {
    w.state.devices = { ...w.state.devices, devices: [device] };
    await w.emit("devices.changed");
    return inDialog(m.root);
  };
  const blocked = await report({ ...joined, providers: [{ id: "pluxy/codex", state: "unavailable" }] });
  expect(blocked).toContain("open Extensions and choose Add");
  expect(blocked).not.toContain("pluxy setup");
  const offline = await report({ ...joined, online: false });
  expect(offline).toContain("when it is online again");
  expect(offline).not.toContain("Try again now");
  const waiting = await report({ ...laptop, code: joined.code, online: false });
  expect(waiting).not.toContain("pluxy setup");
  expect(waiting).toContain("Check again in Setup");
  const ready = await report({ ...laptop, code: joined.code });
  expect(ready).toContain("This home shares one account");
  expect(ready).toContain("pluxy setup");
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
  expect(m.text()).toContain("Add another computer");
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
  expect(m.text()).toContain("Add another computer");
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
  expect(m.text()).toContain("Local network 192.168.1.20:7589");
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

test("a home that only listens on this computer offers the ways in where it says so, and a core behind a proxy keeps the address the page reached", async () => {
  const w = world({
    devices: { ...standalone(), ...closedHome("loopback"), linking: { open: true, until: LATER } },
    address: "http://127.0.0.1:7589",
  });
  const m = await w.mount();
  expect(m.text()).toContain("Other computers cannot reach this pluxy yet.");
  expect(m.text()).not.toContain("pluxy link http");
  expect(button(m.root, "Use your local network")).toBeDefined();
  const proxied = world({
    devices: { ...standalone(), ...closedHome("loopback"), linking: { open: true, until: LATER } },
    address: "https://pluxy.example.com",
  });
  const p = await proxied.mount();
  expect(p.text()).toContain("pluxy link https://pluxy.example.com");
  expect(p.text()).not.toContain("Other computers cannot reach this pluxy yet.");
});

test("a home whose addresses a device would refuse over plain http says to use https", async () => {
  const w = world({
    devices: { ...standalone(), ...closedHome("needs_https"), linking: { open: true, until: LATER } },
    address: "http://127.0.0.1:7589",
  });
  const m = await w.mount();
  expect(m.text()).toContain("only over HTTPS");
  expect(m.text()).not.toContain("pluxy link http");
});

test("a waiting request shows its phrase and where it comes from, and Approve links it", async () => {
  let status = 200;
  const w = world({
    accountsRead: () => status,
    devicesRead: async () => status,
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
  expect(m.text()).toContain("2 of 2 computers online");
  expect(m.text()).toContain("desk is linked.");
  for (const event of ["account.changed", "devices.changed"]) {
    status = 503;
    await w.emit(event);
    status = 200;
    await w.emit(event);
    expect(m.text()).toContain("desk is linked.");
  }
  w.state.devices = standalone();
  await w.emit("devices.changed");
  expect(m.text()).not.toContain("desk is linked.");
  w.state.devices = home({ ...laptop, name: "desk", linked_at: new Date().toISOString() });
  await w.emit("devices.changed");
  expect(m.text()).not.toContain("desk is linked.");
});

const radio = (root: FakeNode, value: string) => all(root, "input").find((i) => i.value === value);
const ticks = (root: FakeNode) => all(root, "input").filter((i) => attr(i, "type") === "checkbox");
const change = async (input: FakeNode | undefined, checked = true) => {
  if (!input) throw new Error("nothing to change");
  Object.assign(input, { checked });
  await act(async () => void input.dispatchEvent(new Event("change")));
  await settle();
};

const asking = (devices: Partial<DevicesReply> = {}) => ({
  devices: {
    ...standalone(),
    linking: { open: true, until: LATER },
    requests: [request],
    ...devices,
  },
  accounts: [
    codexAccount,
    { ...codexAccount, id: "acc-2", label: "Spare" },
    { ...codexAccount, id: "acc-3", label: "In the config", source: "config" as const },
  ],
});
const approvals = (w: ReturnType<typeof world>) =>
  w.calls.filter((c) => c.path === "/devices/requests/req1/approve").map((c) => c.body);

test("a computer that asks gets every account, unless some are chosen before Approve", async () => {
  const plain = world(asking());
  const m = await plain.mount();
  expect(m.text()).toContain("Uses every account this home lends");
  await plain.click(button(m.root, "Approve"));
  expect(approvals(plain)).toEqual([undefined]);

  const w = world(asking());
  const chosen = await w.mount();
  await change(radio(chosen.root, "chosen"));
  expect(ticks(chosen.root).map((i) => i.checked)).toEqual([false, false]);
  expect(chosen.text()).toContain("Gets no accounts");
  await change(ticks(chosen.root)[0]);
  await change(radio(chosen.root, "all"));
  await change(radio(chosen.root, "chosen"));
  expect(ticks(chosen.root).map((i) => i.checked)).toEqual([true, false]);
  expect(approvals(w)).toEqual([]);
  await w.click(button(chosen.root, "Approve"));
  expect(approvals(w)).toEqual([{ limited_to: ["acc-1"] }]);
});

for (const adding of [false, true]) {
  for (const failed of ["devices", "accounts"]) {
    test(`a failed ${failed} refresh keeps the approval choice in ${adding ? "Add a computer" : "Devices"}`, async () => {
      let read = 200;
      const w = world({
        ...asking({ requests: [] }),
        devicesRead: async () => (failed === "devices" ? read : 200),
        accountsRead: () => (failed === "accounts" ? read : 200),
      });
      const m = await w.mount();
      if (adding) await w.click(add(m.root));
      w.state.devices = { ...w.state.devices, requests: [request] };
      await w.emit("device.asked");
      await change(radio(m.root, "chosen"));
      await change(ticks(m.root)[0]);
      read = 503;
      await w.emit(failed === "devices" ? "devices.changed" : "account.changed");
      expect(buttonWith(m.root, "Approve")).toBeUndefined();
      expect(buttonWith(m.root, "Decline")).toBeUndefined();
      expect(approvals(w)).toEqual([]);
      read = 200;
      await w.emit(failed === "devices" ? "devices.changed" : "account.changed");
      await w.click(button(m.root, "Approve"));
      expect(approvals(w)).toEqual([{ limited_to: ["acc-1"] }]);
    });
  }
}

test("opening and closing Add a computer keeps choices with their original request", async () => {
  const w = world(asking());
  const m = await w.mount();
  await change(radio(m.root, "chosen"));
  await change(ticks(m.root)[0]);
  await w.click(add(m.root));
  expect(ticks(m.root).map((x) => x.checked)).toEqual([true, false]);
  await w.click(closeSide(m.root));
  expect(ticks(m.root).map((x) => x.checked)).toEqual([true, false]);
  w.state.devices = { ...w.state.devices, requests: [{ ...request, id: "replacement" }] };
  await w.emit("devices.changed");
  expect(radio(m.root, "all")?.checked).toBe(true);
});

test("a computer that asks again shows the accounts it was given before, and keeps them", async () => {
  const back = { ...laptop, id: request.core_id, name: "desk", limited_to: ["acc-2"] };
  const replacement = {
    devices: [back],
    requests: [{ ...request, replaces: back.name, limited_to: ["acc-2"] }],
  };
  const w = world(asking(replacement));
  const m = await w.mount();
  expect(ticks(m.root).map((i) => i.checked)).toEqual([false, true]);
  await w.click(button(m.root, "Approve"));
  expect(approvals(w)).toEqual([undefined]);

  const freed = world(asking(replacement));
  const all = await freed.mount();
  await change(radio(all.root, "all"));
  await freed.click(button(all.root, "Approve"));
  expect(approvals(freed)).toEqual([{ limited_to: null }]);
});

test("switching an unrestricted replacement to Only chosen keeps its current accounts", async () => {
  const back = { ...laptop, id: request.core_id };
  const w = world(asking({ devices: [back], requests: [{ ...request, replaces: back.name }] }));
  const m = await w.mount();
  await change(radio(m.root, "chosen"));
  expect(ticks(m.root).map((i) => i.checked)).toEqual([true, true]);
  await change(ticks(m.root)[0], false);
  await w.click(button(m.root, "Approve"));
  expect(approvals(w)).toEqual([{ limited_to: ["acc-2"] }]);
});

test("approval shows the request’s own limit and keeps a deliberate choice across mode changes", async () => {
  const w = world(asking({ requests: [{ ...request, replaces: "studio", limited_to: ["acc-2"] }] }));
  const m = await w.mount();
  expect(ticks(m.root).map((i) => i.checked)).toEqual([false, true]);
  await change(ticks(m.root)[1], false);
  expect(m.text()).toContain("Gets no accounts");
  await change(radio(m.root, "all"));
  await change(radio(m.root, "chosen"));
  expect(ticks(m.root).map((i) => i.checked)).toEqual([false, false]);
  await w.click(button(m.root, "Approve"));
  expect(approvals(w)).toEqual([{ limited_to: [] }]);
  expect(m.text()).toContain("No accounts were chosen");
  expect(m.text()).not.toContain("pluxy setup");
  expect(m.text()).toContain("Accounts from home");
  expect(m.text()).toContain("Check again in Setup");
  expect(m.text()).not.toContain("Add an account to share");
});

test("approval drops a selected account removed while the request waits", async () => {
  const opts = asking();
  const w = world(opts);
  const m = await w.mount();
  await change(radio(m.root, "chosen"));
  await change(ticks(m.root)[1]);
  opts.accounts = opts.accounts.filter((a) => a.id !== "acc-2");
  await w.emit("account.changed");
  expect(ticks(m.root)).toHaveLength(1);
  expect(m.text()).toContain("Gets no accounts");
  await w.click(button(m.root, "Approve"));
  expect(approvals(w)).toEqual([{ limited_to: [] }]);
});

test("an account reusing a removed ID stays off even in a saved approval choice", async () => {
  const opts = asking();
  const w = world(opts);
  const m = await w.mount();
  await change(radio(m.root, "chosen"));
  await change(ticks(m.root)[0]);
  await change(ticks(m.root)[1]);
  await change(radio(m.root, "all"));
  opts.accounts = [codexAccount];
  await w.emit("account.changed");
  opts.accounts.push({ ...codexAccount, id: "acc-2", label: "Travel" });
  await w.emit("account.changed");
  await w.click(add(m.root));
  await change(radio(m.root, "chosen"));
  expect(ticks(m.root).map((i) => i.checked)).toEqual([true, false]);
  await w.click(button(m.root, "Approve"));
  expect(approvals(w)).toEqual([{ limited_to: ["acc-1"] }]);
});

test("approval distinguishes accounts with the same name", async () => {
  const w = world({
    ...asking({ requests: [{ ...request, limited_to: ["acc-2"] }] }),
    accounts: [codexAccount, { ...codexAccount, id: "acc-2" }],
  });
  const m = await w.mount();
  expect(m.text()).toContain("Work Codex (acc-1)");
  expect(m.text()).toContain("Gets only Work Codex (acc-2)");
});

test("before the first account exists, approval can exclude future accounts too", async () => {
  const w = world({ ...asking(), accounts: [] });
  const m = await w.mount();
  expect(m.text()).toContain("Uses every account this home lends");
  await change(radio(m.root, "chosen"));
  expect(m.text()).toContain("Gets no accounts");
  await w.click(button(m.root, "Approve"));
  expect(approvals(w)).toEqual([{ limited_to: [] }]);
});

test("an older home shows inherited access without promising a choice it may ignore", async () => {
  const back = { ...laptop, id: request.core_id, limited_to: ["acc-2"] };
  const w = world(
    asking({ devices: [back], requests: [{ ...request, replaces: back.name, limited_to: undefined }] }),
  );
  const m = await w.mount();
  expect(m.text()).toContain("Gets only Spare");
  expect(m.text()).toContain("Update pluxy");
  expect(radio(m.root, "chosen")).toBeUndefined();
  await w.click(button(m.root, "Approve"));
  expect(approvals(w)).toEqual([undefined]);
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

test("linking to a home asks with the address and name, then shows the phrase while it waits", async () => {
  const w = world({ devices: standalone(), link: { ...none, name: "laptop" } });
  const m = await w.mount();
  await w.click(button(m.root, "Link to your home"));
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

test("losing the connection while linking keeps the form and the code for a retry", async () => {
  const w = world({ devices: standalone(), linkOffline: true });
  const m = await w.mount();
  await w.click(button(m.root, "Link to your home"));
  const form = first(m.root, "form");
  await w.type(first(form, "input"), JOIN);
  await w.submit(form);
  expect(posts(w, "/link")).toEqual([{ address: JOIN }]);
  expect(m.text()).toContain("cannot reach pluxy");
  expect(m.text()).not.toContain("Linking…");
  expect(button(m.root, "Cancel").disabled).toBe(false);
  expect(first(first(m.root, "form"), "input").value).toBe(JOIN);
});

test("a join code links at once, also when the whole command is pasted", async () => {
  const w = world({ devices: standalone(), link: { ...none, name: "laptop" } });
  const m = await w.mount();
  await w.click(button(m.root, "Link to your home"));
  await w.type(all(m.root, "input")[0] as FakeNode, `pluxy link ${JOIN}`);
  await w.submit(all(m.root, "form")[0] as FakeNode);
  expect(posts(w, "/link")).toEqual([{ address: JOIN, name: undefined }]);
  expect(nodeOf(m.root, "home").textContent).toContain("Your home");
  expect(m.text()).not.toContain(JOIN);
});

test("a join code that ended says how, and what to do on your home", async () => {
  const core = (why: string) => `this join code ${why}: make another on your home with pluxy device add`;
  expect(codeEnd(core("linked every computer it was made for"))).toBe("used");
  for (const [message, says] of [
    [core("linked every computer it was made for"), "This join code is used up."],
    [core("ran out"), "This join code ran out."],
    [core("was revoked"), "This join code was revoked."],
    ["your home takes no join codes now", "This join code no longer works."],
  ] as const) {
    const w = world({ devices: standalone(), linkError: { status: 409, code: "code_ended", message } });
    const m = await w.mount();
    await w.click(button(m.root, "Link to your home"));
    await w.type(all(m.root, "input")[0] as FakeNode, JOIN);
    await w.submit(all(m.root, "form")[0] as FakeNode);
    expect(m.text()).toContain(`${says} On your home, choose Add a computer for a new one.`);
    expect(m.text()).not.toContain("pluxy device add");
  }
});

test("a join code whose addresses do not answer says so, with what core tried folded under it", async () => {
  const tried = "none of the addresses in the join code (a connection was refused)";
  const w = world({
    devices: standalone(),
    linkError: { status: 502, code: "home_unreachable", message: tried },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to your home"));
  await w.type(all(m.root, "input")[0] as FakeNode, JOIN);
  await w.submit(all(m.root, "form")[0] as FakeNode);
  expect(m.text()).toContain("Your home did not answer at any address in this join code.");
  expect(all(m.root, "details").some((d) => d.textContent === `Details${tried}`)).toBe(true);
});

test("while your home cannot be reached, its new address can be given, also between two tries", async () => {
  const w = world({ devices: standalone(), link: { ...linked, connection: "offline" } });
  const m = await w.mount();
  expect(m.text()).toContain("New home or new address");
  w.state.link = { ...w.state.link, connection: "connecting" };
  await w.emit("link.changed");
  expect(m.text()).toContain("New home or new address");
  const form = () => all(m.root, "form").find((f) => f.textContent.includes("Connect")) as FakeNode;
  await w.submit(form());
  expect(m.text()).toContain("Paste the join code or the address first.");
  await w.type(all(form(), "input")[0] as FakeNode, "http://192.168.1.99:7589");
  await w.submit(form());
  expect(posts(w, "/link")).toEqual([{ address: "http://192.168.1.99:7589", name: undefined }]);
  expect(m.text()).not.toContain("Paste the join code or the address first.");
});

test("a home that takes no requests, or that nothing answers at, is said in plain words", async () => {
  for (const [code, says] of [
    ["link_closed", "That pluxy is not taking link requests now."],
    ["home_unreachable", "Nothing answered at that address."],
    ["invalid_request", "That address is not on your local network."],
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
    await w.click(button(m.root, "Link to your home"));
    await w.type(all(m.root, "input")[0] as FakeNode, "example.com");
    await w.submit(all(m.root, "form")[0] as FakeNode);
    expect(m.text()).toContain(says);
    await m.unmount();
  }
});

const homeButton = (root: FakeNode, name: string) => {
  const found = all(root, "button").find(
    (b) => b.textContent.startsWith(name) && /Tailscale|NetBird/.test(b.textContent),
  );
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
  await w.click(button(m.root, "Link to your home"));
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
  await w.click(button(m.root, "Link to your home"));
  expect(m.text()).toContain("serverfound through TailscaleTaking link requests");
  expect(m.text()).not.toContain("on found");
});

test("picking a home that takes no link requests says what to do on it", async () => {
  const w = world({ devices: standalone(), nearby: homesFound });
  const m = await w.mount();
  await w.click(button(m.root, "Link to your home"));
  await w.click(homeButton(m.root, "Attic home"));
  expect(all(m.root, "input")[0]?.value).toBe("http://100.90.1.9:7589");
  expect(m.text()).toContain(
    "Attic home is not taking link requests now. On it, open Devices and choose Add a computer, then ask here.",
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
  await w.click(button(m.root, "Link to your home"));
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
  await w.click(button(m.root, "Link to your home"));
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
  await w.click(button(m.root, "Link to your home"));
  const form = all(m.root, "form")[0] as FakeNode;
  const text = form.textContent;
  expect(text.indexOf("Join code or address")).toBe(0);
  expect(text.indexOf("Nearby homes")).toBeGreaterThan(text.indexOf("Ask to link"));
  await w.type(all(form, "input")[0] as FakeNode, `pluxy link ${JOIN}`);
  await w.submit(form);
  expect(w.calls.find((c) => c.method === "POST" && c.path === "/link")?.body).toEqual({ address: JOIN });
  expect(nodeOf(m.root, "home").textContent).toContain("Your home");
});

test("picking another home drops what the last try said", async () => {
  const w = world({
    devices: standalone(),
    nearby: homesFound,
    linkError: { status: 502, code: "home_unreachable", message: "dial tcp: connection refused" },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to your home"));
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
  await w.click(button(m.root, "Link to your home"));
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
  await refused.click(button(n.root, "Link to your home"));
  expect(nearbyStatus(n.root).textContent).toBe(
    "pluxy could not look for homes. A join code or address still works.",
  );
  expect(lookDetails(n.root)).toContain("this pluxy is already linked to a home");
});

test("a look some machines did not answer in time says so instead of saying no home runs on them", async () => {
  let reply = found([], { unanswered: 3, complete: false });
  const w = world({ devices: standalone(), nearby: async () => ({ status: 200, body: reply }) });
  const m = await w.mount();
  await w.click(button(m.root, "Link to your home"));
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
        fix: "run Tailscale with its own network interface, or give your home's https:// address",
      },
    }),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Link to your home"));
  expect(nearbyStatus(m.root).textContent).toBe(
    "No home found, but this search can miss one. A join code or address still works.",
  );
  const text = lookDetails(m.root);
  expect(text).toContain("because Tailscale here runs in userspace networking");
  expect(text).toContain(
    "To fix: run Tailscale with its own network interface, or give your home's https:// address.",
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
  expect(m.text()).toContain("Tailscale here runs in userspace networking");
  expect(m.text()).toContain("To fix: make core listen on 127.0.0.1 or on every address.");
  expect(m.text()).not.toContain("or a tailnet");
});

test("the Devices page opens the link form at once when its address asks for it, then drops the ask so a reload does not open it again", async () => {
  const w = world({ devices: standalone(), nearby: homesFound, hash: "#/devices?link" });
  const m = await w.mount();
  expect(m.text()).toContain("Nearby homes");
  expect(m.text()).toContain("Ask to link");
  expect(location.hash).toBe("#/devices");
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
  await w.click(button(m.root, "Link to your home"));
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
  await w.click(button(m.root, "Link to your home"));
  const rows = all(m.root, "button").filter((b) => attr(b, "data-part") === "nearby-home");
  expect(rows.map((r) => r.textContent)).toEqual([
    "serverfound through TailscaleAnother machine claims to be this same home: check which one is yours.Taking link requests",
    "serveron intruderfound through TailscaleAnother machine claims to be this same home: check which one is yours.Taking link requests",
  ]);
  await w.click(rows[1] as FakeNode);
  expect(all(m.root, "input")[0]?.value).toBe("http://100.90.1.66:7589");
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

test("Reconnect now asks once for the saved home and waits for link status to show it online", async () => {
  jest.useFakeTimers();
  const retry = Promise.withResolvers<number>();
  const link: LinkStatus = { ...linked, connection: "offline", reconnect_revision: "first" };
  const w = world({ devices: standalone(), link, reconnect: retry.promise });
  const m = await w.mount();
  const reconnect = () => button(m.root, "Reconnect now");
  const writes = () => w.calls.filter((c) => c.method !== "GET");
  await w.emit("link.changed");
  expect(writes()).toEqual([]);
  await w.type(first(m.root, "input"), JOIN);
  await w.click(reconnect());
  expect(reconnect().disabled).toBe(true);
  expect(m.text()).toContain("Requesting a retry…");
  await w.click(reconnect());
  await w.settle(async () => retry.resolve(202));
  expect(m.text()).toContain("Retry requested");
  expect(m.text()).toContain("Cannot reach server");
  expect(first(m.root, "input").value).toBe(JOIN);
  expect(reconnect().disabled).toBe(true);
  await w.click(reconnect());
  expect(writes()).toEqual([{ method: "POST", path: "/link/reconnect/first", body: undefined }]);
  w.state.link = { ...link, connection: "connecting" };
  await w.emit("link.changed");
  expect(m.text()).toContain("Connecting…");
  await w.settle(async () => {
    jest.advanceTimersByTime(5000);
  });
  expect(reconnect().disabled).toBe(true);
  w.state.link = link;
  await w.emit("link.changed");
  expect(reconnect().disabled).toBe(false);
  w.state.link = linked;
  await w.emit("link.changed");
  expect(m.text()).not.toContain("Reconnect now");
  expect(m.text()).not.toContain("Cannot reach server");
});

test("returning to Devices keeps the pending retry, then only the remaining five seconds", async () => {
  jest.useFakeTimers();
  const retry = Promise.withResolvers<number>();
  const link: LinkStatus = { ...linked, connection: "offline", reconnect_revision: "first" };
  const w = world({ devices: standalone(), link, reconnect: retry.promise });
  let m = await w.mount();
  const reconnect = () => button(m.root, "Reconnect now");
  await w.click(reconnect());
  await m.unmount();
  jest.advanceTimersByTime(6000);
  m = await w.mount();
  expect(reconnect().disabled).toBe(true);
  expect(m.text()).toContain("Requesting a retry");
  await w.click(reconnect());
  await w.settle(async () => retry.resolve(202));
  expect(m.text()).toContain("Retry requested");
  await m.unmount();
  jest.advanceTimersByTime(3000);
  m = await w.mount();
  expect(reconnect().disabled).toBe(true);
  await w.click(reconnect());
  expect(posts(w, "/link/reconnect/first")).toHaveLength(1);
  await w.settle(async () => {
    jest.advanceTimersByTime(1999);
  });
  expect(reconnect().disabled).toBe(true);
  await w.settle(async () => {
    jest.advanceTimersByTime(1);
  });
  expect(reconnect().disabled).toBe(false);
});

test("an unanswered reconnect times out across visits and a late reply cannot restart the cooldown", async () => {
  jest.useFakeTimers();
  const retry = Promise.withResolvers<number>();
  const link: LinkStatus = { ...linked, connection: "offline", reconnect_revision: "lost" };
  const w = world({ devices: standalone(), link, reconnect: retry.promise });
  const first = await w.mount();
  await w.click(button(first.root, "Reconnect now"));
  await first.unmount();
  jest.advanceTimersByTime(14_999);
  const back = await w.mount();
  const reconnect = () => button(back.root, "Reconnect now");
  expect(reconnect().disabled).toBe(true);
  await w.settle(async () => {
    jest.advanceTimersByTime(1);
  });
  expect(reconnect().disabled).toBe(false);
  expect(back.text()).toContain("Couldn’t request a retry");
  await w.settle(async () => retry.resolve(202));
  expect(reconnect().disabled).toBe(false);
  await w.click(reconnect());
  expect(posts(w, "/link/reconnect/lost")).toHaveLength(2);
  expect(back.text()).toContain("Retry requested");
});

test("a retry accepted while away blocks only the same computer and revision", async () => {
  jest.useFakeTimers();
  const retry = Promise.withResolvers<number>();
  const link: LinkStatus = { ...linked, connection: "offline", reconnect_revision: "same" };
  const w = world({ devices: standalone(), link, reconnect: retry.promise });
  const first = await w.mount();
  await w.click(button(first.root, "Reconnect now"));
  await first.unmount();
  await w.settle(async () => retry.resolve(202));
  const other = world({ devices: standalone(), link: { ...link, core_id: "d".repeat(32) } });
  const second = await other.mount();
  expect(button(second.root, "Reconnect now").disabled).toBe(false);
  await second.unmount();
  const back = await w.mount();
  expect(button(back.root, "Reconnect now").disabled).toBe(true);
  expect(back.text()).toContain("Retry requested");
  w.state.link = linked;
  await w.emit("link.changed");
  expect(back.text()).not.toContain("Retry requested");
  w.state.link = { ...link, reconnect_revision: "next" };
  await w.emit("link.changed");
  expect(button(back.root, "Reconnect now").disabled).toBe(false);
});

test("a failed retry after returning to Devices explains the failure and allows another try", async () => {
  const retry = Promise.withResolvers<number>();
  const link: LinkStatus = { ...linked, connection: "offline", reconnect_revision: "same" };
  const w = world({ devices: standalone(), link, reconnect: retry.promise });
  const first = await w.mount();
  await w.click(button(first.root, "Reconnect now"));
  await first.unmount();
  const back = await w.mount();
  await w.settle(async () => retry.resolve(503));
  expect(back.text()).toContain("Couldn’t request a retry");
  expect(button(back.root, "Reconnect now").disabled).toBe(false);
});

test("reconnect feedback stays with its link and never falls back to linking or unlinking", async () => {
  const retry = Promise.withResolvers<number>();
  const link: LinkStatus = { ...linked, connection: "offline", reconnect_revision: "old" };
  const w = world({ devices: standalone(), link, reconnect: retry.promise });
  const m = await w.mount();
  await w.click(button(m.root, "Reconnect now"));
  w.state.link = {
    ...link,
    reconnect_revision: "new",
    home: { ...server, name: "studio" },
  };
  await w.emit("link.changed");
  await w.settle(async () => retry.resolve(409));
  expect(m.text()).toContain("Cannot reach studio");
  expect(m.text()).not.toContain("The connection changed");
  expect(button(m.root, "Reconnect now").disabled).toBe(false);
  await w.click(button(m.root, "Reconnect now"));
  expect(m.text()).toContain("The connection changed");
  w.state.link = none;
  await w.emit("link.changed");
  expect(m.text()).not.toContain("Reconnect now");
  expect(m.text()).not.toContain("The connection changed");
  expect(w.calls.filter((c) => c.method !== "GET").map((c) => c.path)).toEqual([
    "/link/reconnect/old",
    "/link/reconnect/new",
  ]);
});

test("an older core that supports switching homes shows automatic reconnect guidance only", async () => {
  const w = world({
    devices: standalone(),
    link: { ...linked, connection: "offline", switch_revision: "first" },
  });
  const m = await w.mount();
  expect(m.text()).toContain("pluxy keeps trying to reconnect");
  expect(m.text()).not.toContain("Reconnect now");
  w.state.link = linked;
  await w.emit("link.changed");
  expect(nodeOf(m.root, "home").textContent).not.toContain("Offline");
  expect(m.text()).not.toContain("pluxy keeps trying to reconnect");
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

test("a request that failed after your home had it is explained plainly, its technical reason folded and masked", async () => {
  const cases: [string | undefined, string, string?][] = [
    [
      "link: saving /srv/sam@example.com/state/home-link.json: permission denied",
      "Your home approved it, but this pluxy could not save the link. Check that its disk has space and that pluxy may write to its folder, then ask again.",
      "permission denied",
    ],
    [
      "your home's approval names another pluxy than the one asked",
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
      "your home says: this home cannot read its devices file; its owner has to fix it",
      "your home says: this home cannot read its devices file; its owner has to fix it",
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
    expect(m.text()).toContain(`Linking to s***r failed 5m ago: ${says}`);
    if (reason) {
      expect(lookDetails(m.root)).toContain(reason);
      expect(m.text().replace(lookDetails(m.root), "")).not.toContain(reason);
    } else expect(all(m.root, "details").filter((d) => d.textContent.startsWith("Details"))).toHaveLength(0);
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

test("while names are hidden the sidebar's words mask your home, and the switch still gets the real name", () => {
  const hidden = privacyMasks(true);
  expect(homeLinkStatus(linked, hidden)).toMatchObject({
    word: "Device of s***r",
    home: { name: "server" },
  });
  expect(homeLinkStatus({ ...none, state: "waiting", home: server }, hidden)?.word).toBe(
    "Asked s***r to link",
  );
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
    href: "#/devices",
    home: { id: "b".repeat(32), name: "server", panel: "http://192.168.1.20:7589/panel/" },
  });
  expect(homeLinkStatus({ ...linked, connection: undefined })?.state).toBe("unknown");
  for (const connection of [undefined, "connecting", "online"] as const)
    expect(homeLinkStatus({ ...linked, connection })?.trouble).toBeUndefined();
  const retrying = { ...linked, connection: "connecting", last_error: "server refused" } satisfies LinkStatus;
  expect(homeLinkStatus(retrying)?.trouble).toContain("Reconnecting to home");
  expect(homeLinkStatus(retrying)?.trouble).not.toContain("server");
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
const codexAccount: Account = {
  id: "acc-1",
  source: "login",
  state: "ok",
  refreshable: true,
  label: "Work Codex",
  extension: "pluxy/codex",
};

const trafficOf = (more: Partial<ComputerTraffic> = {}): ComputerTraffic => ({
  computer: laptop.id,
  requests: 30,
  hourly: [...new Array(23).fill(0), 30],
  uses: [
    { provider: "pluxy/codex", account: "acc-1", key_id: "k1", label: "Codex", requests: 20 },
    { provider: "pluxy/claude", account: "acc-2", key_id: "k2", label: "Claude Code", requests: 10 },
  ],
  running: [],
  ...more,
});
const dayOf = (...computers: ComputerTraffic[]): ComputersTraffic => ({
  since: EARLIER,
  hours: 24,
  computers: [
    trafficOf({ computer: "", requests: 0, uses: [], hourly: new Array(24).fill(0) }),
    ...computers,
  ],
});
const home = (...devices: Device[]): DevicesReply => ({
  ...standalone(),
  devices,
  accounts: [{ id: "acc-1", lent: true }],
});
const pane = (root: FakeNode) => {
  const found = parts(root, "detail")[0];
  if (!found) throw new Error("no details are open");
  return found;
};

const updating = (i: number, state = "failed", latest = "1.5.0") =>
  deviceN(i, { update: { allowed: true, state, latest } });

test("list updates keep the reviewed group even when another computer joins and one leaves", async () => {
  const one = { ...updating(1, "ready"), group: "Editing" };
  const second = { ...updating(2, "ready"), group: "Editing" };
  const other = { ...updating(3, "ready"), group: "Studio" };
  const sent: string[] = [];
  const reply = Promise.withResolvers<number>();
  const w = world({
    devices: home(one, second, other),
    hash: "#/devices?show=old&find=Editing",
    update: (path) => {
      sent.push(path);
      return reply.promise;
    },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Review updates (2)"));
  expect(sent).toEqual([]);
  const more = { ...updating(4, "ready"), group: "Editing" };
  w.state.devices = home(one, second, other, more);
  await w.emit("devices.changed");
  const review = first(m.root, "dialog");
  expect(review.textContent).toContain("Editing");
  expect(review.textContent).not.toMatch(/Studio|box-04/);
  await w.click(button(review, "Update 2 computers"));
  expect(sent).toEqual([`/devices/${one.id}/update`]);
  w.state.devices = home(one, { ...second, group: "Studio" }, other, more);
  await w.emit("devices.changed");
  await w.settle(async () => reply.resolve(202));
  expect(sent).toEqual([`/devices/${one.id}/update`]);
  const receipt = () => {
    expect(m.text().match(/Requested · box-01/g)).toHaveLength(1);
    expect(m.text().match(/Skipped · box-02/g)).toHaveLength(1);
    expect(m.text()).not.toContain("Update box-04");
  };
  receipt();
  w.state.devices = home(other, more);
  await w.emit("devices.changed");
  receipt();
  w.state.devices = home(other);
  await w.emit("devices.changed");
  expect(m.text()).toContain("No computer matches");
  receipt();
  await w.click(button(m.root, "Dismiss"));
  expect(m.text()).not.toMatch(/Requested ·|Skipped ·/);
  expect(sent).toEqual([`/devices/${one.id}/update`]);
});

test("dismissing a batch with a hidden unconfirmed request still requires checking its status", async () => {
  const a = updating(1, "ready");
  const b = updating(2, "ready");
  const w = world({
    devices: home(a, b),
    hash: "#/devices?view=list&find=box-01",
    update: (path) => (path.includes(a.id) ? 202 : 0),
  });
  const m = await w.mount();
  await change(radio(m.root, "map"));
  await w.click(button(m.root, "Review updates (2)"));
  await w.click(button(m.root, "Update 2 computers"));
  await change(radio(m.root, "list"));
  expect(m.text()).toContain("Not confirmed · box-02");
  expect(m.text()).not.toContain("Check status");
  await w.click(button(m.root, "Dismiss"));
  await change(radio(m.root, "map"));
  expect(m.text()).not.toContain("Update box-02");
  await w.click(button(m.root, "Check status"));
  expect(m.text()).toContain("Retry box-02");
  expect(w.calls.filter((c) => c.method === "POST")).toHaveLength(2);
});

test("a changed version during review requires a fresh review", async () => {
  const one = updating(1, "ready");
  const w = world({ devices: home(one, updating(2, "ready")), update: () => 202 });
  const m = await w.mount();
  await w.click(button(m.root, "Review updates (2)"));
  w.state.devices = home(one, updating(2, "ready", "1.6.0"));
  await w.emit("devices.changed");
  const review = first(m.root, "dialog");
  expect(review.textContent).toContain("Review the list again");
  expect(button(review, "Update 2 computers").disabled).toBe(true);
  await w.click(button(review, "Cancel"));
  await w.click(button(m.root, "Review updates (2)"));
  expect(first(m.root, "dialog").textContent).toContain("1.6.0");
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([]);
});

test("the reviewed computers stay selected when a saved List search hides one during dispatch", async () => {
  const a = updating(1, "ready");
  const b = updating(2, "ready");
  const firstReply = Promise.withResolvers<number>();
  const sent: string[] = [];
  const w = world({
    devices: home(a, b),
    hash: "#/devices?view=list&find=box-01",
    update: (path) => {
      sent.push(path);
      return sent.length === 1 ? firstReply.promise : 409;
    },
  });
  const m = await w.mount();
  expect(m.text()).toContain("Update box-01");
  await change(radio(m.root, "map"));
  await w.click(button(m.root, "Review updates (2)"));
  await w.click(button(m.root, "Update 2 computers"));
  expect(sent).toEqual([`/devices/${a.id}/update`]);
  await change(radio(m.root, "list"));
  expect(all(m.root, "button").filter((b) => attr(b, "data-computer"))).toHaveLength(1);
  await w.settle(async () => firstReply.resolve(409));
  expect(sent).toEqual([`/devices/${a.id}/update`, `/devices/${b.id}/update`]);
  await w.click(button(m.root, "Retry box-01"));
  expect(sent.slice(2)).toEqual([`/devices/${a.id}/update`]);
  await change(radio(m.root, "map"));
  await w.click(button(m.root, "Review retries (2)"));
  expect(first(m.root, "dialog").textContent).toContain("box-02");
});

test("update review keeps the masked list suffix even if the matching name is not eligible", async () => {
  const a = { ...updating(1, "ready"), id: "a".repeat(32), name: "MelbourneStudio01" };
  const other = deviceN(3, { id: "b".repeat(32), name: "MelbourneOffice01" });
  const w = world({ devices: home(a, updating(2, "ready"), other), hash: "#/devices?view=list" });
  function View() {
    const [hide, setHide] = useState(true);
    return (
      <PrivacyContext.Provider value={privacyMasks(hide)}>
        <button type="button" onClick={() => setHide(!hide)}>
          Toggle privacy
        </button>
        <DevicesPage />
      </PrivacyContext.Provider>
    );
  }
  const m = await w.mountTree(<View />);
  const suffix = "Me***01 · aaaaaa";
  expect(m.text()).toContain(suffix);
  await w.click(button(m.root, "Review updates (2)"));
  const review = first(m.root, "dialog");
  expect(review.textContent).toContain(suffix);
  expect(review.textContent).not.toContain("Melbourne");
  await w.click(button(m.root, "Toggle privacy"));
  expect(review.textContent).toContain(a.name);
  await w.click(button(m.root, "Toggle privacy"));
  expect(review.textContent).toContain(suffix);
  expect(review.textContent).not.toContain("Melbourne");
  w.state.devices = home({ ...a, online: false }, updating(2, "ready"), other);
  await w.emit("devices.changed");
  expect(review.textContent).toContain("Review the list again");
  expect(review.textContent).toContain(suffix);
});

test("retry reserves the whole batch before the first reply, including devices open in details", async () => {
  const one = updating(1);
  const two = updating(2);
  const delayed = Promise.withResolvers<number>();
  const sent: string[] = [];
  const w = world({
    devices: home(one, two),
    update: (path) => {
      sent.push(path);
      return path.includes(one.id) ? delayed.promise : 202;
    },
  });
  const m = await w.mount();
  await w.click(nodeOf(m.root, two.id));
  await w.click(button(m.root, "Review retries (2)"));
  await w.click(button(m.root, "Retry 2 updates"));
  const retry = button(pane(m.root), "Try again");
  await w.click(retry);
  expect(sent).toEqual([`/devices/${one.id}/update`]);
  await w.settle(async () => delayed.resolve(202));
  expect(sent).toEqual([`/devices/${one.id}/update`, `/devices/${two.id}/update`]);
  expect(pane(m.root).textContent).toContain("Requested · box-02");
  expect(pane(m.root).textContent).not.toContain("Try again");
});

test("a missing update reply needs a successful status check before another attempt", async () => {
  const one = updating(1);
  const sent: string[] = [];
  let read = 200;
  const w = world({
    devices: home(one),
    devicesRead: () => Promise.resolve(read),
    update: (path) => {
      sent.push(path);
      return sent.length === 1 ? 0 : 202;
    },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Retry box-01"));
  await w.click(nodeOf(m.root, one.id));
  expect(m.text()).toContain("Not confirmed · box-01");
  expect(m.text()).not.toContain("Not sent");
  expect(m.text()).not.toContain("Retry box-01");
  expect(pane(m.root).textContent).not.toContain("Try again");
  read = 0;
  await w.click(button(pane(m.root), "Check status"));
  expect(m.text()).toContain("Could not check");
  expect(pane(m.root).textContent).not.toContain("Try again");
  read = 200;
  await w.click(button(pane(m.root), "Check status"));
  expect(sent).toHaveLength(1);
  await w.click(button(pane(m.root), "Try again"));
  expect(sent).toHaveLength(2);
  expect(m.text()).toContain("Requested · box-01");
  expect(m.text()).not.toContain("Not confirmed");
});

test("a new failure after checking replaces the previous request result", async () => {
  const one = updating(1);
  const w = world({ devices: home(one), update: () => 202 });
  const m = await w.mount();
  await w.click(button(m.root, "Retry box-01"));
  expect(m.text()).toContain("Requested · box-01");
  w.state.devices = home(updating(1, "checking"));
  await w.emit("devices.changed");
  expect(m.text()).not.toContain("Requested");
  w.state.devices = home(one);
  await w.emit("devices.changed");
  expect(m.text()).toContain("Retry box-01");
});

test("a delayed lost reply does not offer a second attempt after installation starts", async () => {
  const delayed = Promise.withResolvers<number>();
  const w = world({ devices: home(updating(1)), update: () => delayed.promise });
  const m = await w.mount();
  await w.click(button(m.root, "Retry box-01"));
  w.state.devices = home(updating(1, "installing"));
  await w.emit("devices.changed");
  await w.settle(async () => delayed.resolve(0));
  expect(m.text()).toContain("Updating…");
  expect(m.text()).not.toContain("Retry box-01");
  expect(m.text()).not.toContain("Not confirmed");
  expect(w.calls.filter((c) => c.method === "POST")).toHaveLength(1);
});

test("a late preflight cannot override a newer refusal, even for queued retries", async () => {
  const delayed = Promise.withResolvers<number>();
  let hold = false;
  const one = updating(1);
  const two = updating(2);
  const sent: string[] = [];
  const w = world({
    devices: home(one, two),
    devicesRead: () => (hold ? delayed.promise : undefined),
    update: (path) => {
      sent.push(path);
      return 202;
    },
  });
  const m = await w.mount();
  hold = true;
  await w.click(button(m.root, "Review retries (2)"));
  await w.click(button(m.root, "Retry 2 updates"));
  hold = false;
  w.state.devices = home(updating(1, "refused", "1.6.0"), updating(2, "refused", "1.6.0"));
  await w.emit("devices.changed");
  expect(m.text()).toContain("could not verify");
  w.state.devices = home(one, two);
  await w.settle(async () => delayed.resolve(200));
  expect(sent).toEqual([]);
  expect(m.text()).not.toContain("Requested");
});

test("retry sends only the failures still eligible when each request goes out", async () => {
  const first = updating(1);
  const second = updating(2);
  const third = updating(3);
  const devices = home(
    first,
    second,
    third,
    updating(4, "ready"),
    updating(5, "refused"),
    updating(6, "restored"),
    updating(7, "checking"),
    updating(8, "installing"),
    updating(9, "restarting"),
    updating(10, "failed", "1.4.0"),
    { ...updating(11), online: false },
    deviceN(12, { update: { allowed: false, state: "failed", latest: "1.5.0" } }),
  );
  const sent: string[] = [];
  const w = world({
    devices,
    update: (path) => {
      sent.push(path);
      devices.devices[2] = updating(3, "failed", "1.6.0");
      return sent.length === 2 ? 409 : 202;
    },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Review retries (3)"));
  expect(sent).toEqual([]);
  await w.click(button(m.root, "Retry 3 updates"));
  const a = `/devices/${first.id}/update`;
  const b = `/devices/${second.id}/update`;
  expect(sent).toEqual([a, b]);
  expect(m.text()).toContain("Requested · box-01");
  expect(m.text()).toContain("Not sent · box-02");
  expect(m.text()).toContain("Skipped · box-03");
  await w.click(button(m.root, "Retry box-02"));
  expect(sent).toEqual([a, b, b]);
  expect(m.text()).toContain("Requested · box-02");
  expect(m.text()).not.toContain("Not sent");
});

test("retry after a batch update stays with the unsent requests and checks permission again", async () => {
  const ready = [1, 2, 3].map((i) => updating(i, "ready"));
  const w = world({
    devices: home(...ready, updating(4)),
    update: (path) => (path.includes(deviceN(1).id) ? 202 : 409),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Review updates (3)"));
  await w.click(button(m.root, "Update 3 computers"));
  w.state.devices = home(
    updating(1, "checking"),
    updating(2, "ready"),
    updating(3, "installing"),
    updating(4),
  );
  await w.emit("devices.changed");
  w.state.devices = home(
    deviceN(2, { update: { state: "ready", allowed: false, latest: "1.5.0" } }),
    updating(4),
  );
  await w.click(button(m.root, "Retry box-02"));
  await settle();
  expect(w.calls.filter((c) => c.method === "POST").map((c) => c.path)).toEqual(
    ready.map((d) => `/devices/${d.id}/update`),
  );
  expect(m.text()).toContain("Skipped · box-02");
  await w.click(button(m.root, "Dismiss"));
  expect(m.text()).toContain("Retry box-04");
});

test("one failed update can be retried in details, and a change since opening stops the request", async () => {
  const d = updating(1);
  const w = world({ devices: home(d), update: () => 202 });
  const m = await w.mount();
  await w.click(nodeOf(m.root, d.id));
  w.state.devices = home(updating(1, "refused"));
  await w.click(button(pane(m.root), "Try again"));
  await settle();
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([]);
  expect(pane(m.root).textContent).toContain("could not verify");
  expect(pane(m.root).textContent).not.toContain("Try again");
  w.state.devices = home(d);
  await w.emit("devices.changed");
  await w.click(button(pane(m.root), "Try again"));
  expect(w.calls.filter((c) => c.method === "POST").map((c) => c.path)).toEqual([`/devices/${d.id}/update`]);
  expect(pane(m.root).textContent).toContain("Requested · box-01");
});

test("the map shows your home, each computer under it with its state, and what it sent to each provider", async () => {
  const w = world({
    devices: home(laptop, offlineBox, neverBox),
    traffic: dayOf(trafficOf()),
    accounts: [codexAccount],
  });
  const m = await w.mount();
  expect(nodes(m.root).map((n) => attr(n, "aria-label"))).toEqual([
    "server, Online. 0 requests, 0 running now. Your home, This pluxy.",
    "work laptop, Online, All accounts. 30 requests, 0 running now.",
    "attic, Offline, All accounts",
    "garage, Not connected yet, All accounts",
    "ChatGPT (Codex): 1 account. 20 requests",
    "Claude: No account here. 10 requests",
  ]);
  expect(nodeOf(m.root, offlineBox.id).textContent).toContain("Offline, seen 5m ago");
  expect(m.text()).toContain("2 of 4 computers online");
  expect(m.text()).toContain("Recorded by this home");
  expect(m.text()).toContain("Some computers have no activity data");
  expect(m.text()).toContain("Offline computers may have more requests");
  expect(m.text()).toContain("30 requests since");
});

test("provider totals keep past requests when sharing stops and explain missing providers", async () => {
  const w = world({
    devices: home({ ...laptop, limited_to: [] }),
    accounts: [codexAccount],
    traffic: dayOf(
      trafficOf({
        uses: [
          { provider: "pluxy/codex", requests: 29 },
          { requests: 1, failed: 1 },
        ],
      }),
    ),
  });
  const m = await w.mount();
  expect(m.text()).toContain("30 requests since");
  expect(m.text()).toContain("1 request with no provider shown");
  expect(nodeOf(m.root, laptop.id).textContent).toContain("Gets no accounts");
  expect(nodeOf(m.root, "provider:pluxy/codex").textContent).toContain("29 requests");
  w.state.devices = home({ ...laptop, limited_to: [], online: false, last_seen: EARLIER });
  await w.emit("devices.changed");
  const offline = nodeOf(m.root, laptop.id);
  expect(offline.textContent).toContain("No accounts selected");
  expect(attr(offline, "aria-label")).toContain("Offline, No accounts selected");
});

test("a request a computer starts shows on the map at once, and is gone when it ends", async () => {
  const w = world({ devices: home(laptop), traffic: dayOf(trafficOf()), accounts: [codexAccount] });
  const m = await w.mount();
  const running = [
    { id: "r1", started_at: EARLIER, model: "gpt-5", provider: "pluxy/codex", label: "Codex" },
  ];
  const dots = () => all(m.root, "i").filter((s) => attr(s, "class") === "dnet-dot").length;
  expect(dots()).toBe(0);
  await w.emit("computers.running", { computer: laptop.id, running });
  expect(nodeOf(m.root, laptop.id).textContent).toContain("1 running");
  expect(dots()).toBe(1);
  expect(nodeOf(m.root, "provider:pluxy/codex").textContent).toContain("1 running");
  await w.click(button(m.root, "1 running now"));
  expect(location.hash).toBe(`#/devices/${laptop.id}`);
  expect(pane(m.root).textContent).toContain("gpt-5");
  await w.emit("computers.running", { computer: laptop.id, running: [] });
  expect(nodeOf(m.root, laptop.id).textContent).not.toContain("running");
  expect(pane(m.root).textContent).toContain("Nothing is running");
});

async function busyLaptop() {
  jest.useFakeTimers();
  const remote = { id: "there", started_at: EARLIER, model: "laptop-model", provider: "pluxy/codex" };
  const local = { ...remote, id: "here", model: "home-model" };
  const traffic = dayOf(trafficOf());
  const w = world({ devices: home(laptop), traffic, accounts: [codexAccount] });
  const m = await w.mount();
  await w.emit("computers.running", { computer: "", running: [local] });
  await w.emit("computers.running", { computer: laptop.id, running: [remote] });
  await w.click(nodeOf(m.root, laptop.id));
  const activity = () => attr(nodeOf(m.root, laptop.id), "aria-label");
  const provider = () => nodeOf(m.root, "provider:pluxy/codex").textContent;
  expect(pane(m.root).textContent).toContain("laptop-model");
  expect(m.text()).toContain("2 running now");
  expect(provider()).toContain("2 running");
  w.state.devices = home({ ...laptop, online: false, since: undefined });
  await w.emit("devices.changed", {});
  return { w, m, remote, local, activity, provider };
}

test("an offline laptop loses its running work but keeps its request history and the home's work", async () => {
  const { m, activity, provider } = await busyLaptop();
  expect(activity()).toContain("Offline");
  expect(activity()).toContain("30 requests");
  expect(activity()).toContain("0 running now");
  expect(pane(m.root).textContent).not.toContain("laptop-model");
  expect(pane(m.root).textContent).toContain("30 requests");
  expect(m.text()).toContain("1 running now");
  expect(nodeOf(m.root, "here").textContent).toContain("1 running");
  expect(provider()).toContain("1 running");
  expect(provider()).toContain("20 requests");
});

test("a returning laptop cannot replay the old running list before or after a new report", async () => {
  const { w, m, remote, local } = await busyLaptop();
  const fresh = Promise.withResolvers<ComputersTraffic>();
  w.trafficReads.push(fresh.promise);
  w.state.devices = home({ ...laptop, since: new Date().toISOString() });
  await w.emit("devices.changed", {});
  expect(pane(m.root).textContent).not.toContain("laptop-model");
  expect(m.text()).toContain("1 running now");
  fresh.resolve({
    ...dayOf(),
    computers: [
      trafficOf({ computer: "", running: [local], uses: [], requests: 0, hourly: Array(24).fill(0) }),
      trafficOf({ running: [{ ...remote, id: "another", model: "fresh-model" }] }),
    ],
  });
  await settle();
  expect(pane(m.root).textContent).not.toContain("laptop-model");
  expect(pane(m.root).textContent).toContain("fresh-model");
  expect(m.text()).toContain("2 running now");
});

test("Devices recounts a burst of queued usage delivered after reconnect without another request", async () => {
  jest.useFakeTimers();
  const w = world({ devices: home({ ...laptop, online: false }), traffic: dayOf(trafficOf()) });
  const m = await w.mount();
  await w.emit("ready");
  w.state.devices = home(laptop);
  await w.emit("devices.changed", {});
  expect(m.text()).toContain("30 requests since");
  const reads = w.reads("/devices/traffic");
  const status = w.reads("/devices");
  w.trafficReads.push(
    Promise.resolve(
      dayOf(
        trafficOf({
          requests: 35,
          hourly: [...Array(23).fill(0), 35],
          uses: [{ provider: "pluxy/codex", requests: 35 }],
        }),
      ),
    ),
  );
  for (let i = 0; i < 5; i++) await w.emit("devices.changed", { usage: true });
  await w.settle(async () => {
    jest.advanceTimersByTime(2000);
  });
  expect(m.text()).toContain("35 requests since");
  expect(w.reads("/devices")).toBe(status);
  expect(w.reads("/devices/traffic")).toBe(reads + 1);
});

test("queued usage during a slow traffic read waits for it before recounting once", async () => {
  jest.useFakeTimers();
  const w = world({ devices: home(laptop), traffic: dayOf(trafficOf()) });
  const m = await w.mount();
  await w.emit("ready");
  const first = w.reads("/devices/traffic");
  const pending = Promise.withResolvers<ComputersTraffic>();
  w.trafficReads.push(pending.promise, Promise.resolve(dayOf(trafficOf({ requests: 33 }))));
  const advance = () =>
    w.settle(async () => {
      jest.advanceTimersByTime(2000);
    });
  await w.emit("devices.changed", { usage: true });
  await advance();
  expect(w.reads("/devices/traffic")).toBe(first + 1);
  for (let i = 0; i < 3; i++) {
    await w.emit("devices.changed", { usage: true });
    await advance();
  }
  expect(w.reads("/devices/traffic")).toBe(first + 1);
  pending.resolve(dayOf(trafficOf({ requests: 31 })));
  await settle();
  await advance();
  expect(w.reads("/devices/traffic")).toBe(first + 2);
  expect(m.text()).toContain("33 requests since");
});

test("running requests open a live list when they span computers", async () => {
  const second = deviceN(2);
  const w = world({
    devices: home(laptop, second),
    traffic: dayOf(trafficOf(), trafficOf({ computer: second.id })),
  });
  const m = await w.mount();
  for (const computer of [laptop.id, second.id])
    await w.emit("computers.running", {
      computer,
      running: [{ id: "r", started_at: EARLIER, provider: "pluxy/codex" }],
    });
  await w.click(button(m.root, "2 running now"));
  expect(location.hash).toBe("#/devices?show=running");
  const rows = () =>
    all(m.root, "button")
      .filter((b) => attr(b, "class") === "dlist-row")
      .map((r) => attr(r, "data-computer"));
  expect(rows()).toEqual([second.id, laptop.id]);
  await w.emit("computers.running", { computer: second.id, running: [] });
  expect(rows()).toEqual([laptop.id]);
  await w.emit("computers.running", { computer: laptop.id, running: [] });
  expect(rows()).toEqual([]);
  expect(m.text()).toContain("Running now 0");
});

test("a failed traffic recount cannot bring back a finished request", async () => {
  jest.useFakeTimers();
  const running = [
    { id: "r1", started_at: EARLIER, model: "gpt-5", provider: "pluxy/codex", label: "Codex" },
  ];
  const w = world({ devices: home(laptop), traffic: dayOf(trafficOf({ running })) });
  const m = await w.mount();
  await w.emit("ready");
  const reads = w.reads("/devices/traffic");
  await w.click(nodeOf(m.root, laptop.id));
  expect(pane(m.root).textContent).toContain("gpt-5");
  w.trafficReads.push(Promise.resolve(undefined));
  await w.emit("computers.running", { computer: laptop.id, running: [] });
  expect(pane(m.root).textContent).toContain("Nothing is running");
  await w.settle(async () => {
    jest.advanceTimersByTime(2000);
  });
  expect(w.reads("/devices/traffic")).toBe(reads + 1);
  expect(pane(m.root).textContent).toContain("Nothing is running");
});

for (const late of [false, true]) {
  const scenario = late
    ? "an obsolete traffic read cannot restore a request after a newer recount"
    : "a request starting during a read stays live until a later recount";
  test(scenario, async () => {
    jest.useFakeTimers();
    const snapshot = dayOf(trafficOf());
    const w = world({ devices: home(laptop), traffic: snapshot });
    const first = Promise.withResolvers<ComputersTraffic>();
    w.trafficReads.push(first.promise);
    const m = await w.mount();
    jest.advanceTimersByTime(1);
    await w.emit("computers.running", {
      computer: laptop.id,
      running: [{ id: "r1", started_at: EARLIER, model: "gpt-5", provider: "pluxy/codex", label: "Codex" }],
    });
    if (!late) {
      first.resolve(snapshot);
      await settle();
      expect(nodeOf(m.root, laptop.id).textContent).toContain("1 running");
    }
    await w.settle(async () => {
      jest.advanceTimersByTime(2000);
    });
    expect(w.reads("/devices/traffic")).toBe(2);
    expect(nodeOf(m.root, laptop.id).textContent).not.toContain("running");
    if (late) {
      first.resolve(snapshot);
      await settle();
    }
    await w.click(nodeOf(m.root, laptop.id));
    expect(pane(m.root).textContent).toContain("Nothing is running");
  });
}

test("a request that starts in the same millisecond as the last count still shows on the map", async () => {
  const clock = spyOn(Date, "now").mockReturnValue(Date.now());
  try {
    const w = world({ devices: home(laptop), traffic: dayOf(trafficOf()), accounts: [codexAccount] });
    const m = await w.mount();
    await w.emit("computers.running", {
      computer: laptop.id,
      running: [{ id: "r1", started_at: EARLIER, model: "gpt-5", provider: "pluxy/codex", label: "Codex" }],
    });
    expect(nodeOf(m.root, laptop.id).textContent).toContain("1 running");
  } finally {
    clock.mockRestore();
  }
});

test("Hide names omits saved pairing words but keeps the words needed to approve a request", async () => {
  const saved = { ...laptop, match: "saved-match-fixture" };
  const pending = { ...request, match: "pending-match-fixture" };
  const w = world({ devices: { ...home(saved), requests: [pending] } });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  expect(m.text().includes(pending.match)).toBe(true);
  await w.click(nodeOf(m.root, saved.id));
  const details = pane(m.root);
  const exposesMatch = (node: FakeNode): boolean =>
    node.attributes.some((a) => a.value.includes(saved.match)) || node.childNodes.some(exposesMatch);
  expect(details.textContent.includes(saved.match)).toBe(false);
  expect(exposesMatch(details)).toBe(false);
  expect(all(details, "dt").map((t) => t.textContent)).toContain("Linked");
});

test("opening a computer keeps it in the address, and its details hold the everyday actions", async () => {
  const w = world({ devices: home(laptop), traffic: dayOf(trafficOf()), accounts: [codexAccount] });
  const m = await w.mount();
  await w.click(nodeOf(m.root, laptop.id));
  expect(location.hash).toBe(`#/devices/${laptop.id}`);
  const text = pane(m.root).textContent;
  for (const part of [
    "Online, connected 5m ago",
    "30 requests",
    "macOS",
    "1.4.0",
    "192.168.1.30",
    "amber-otter-maple",
  ])
    expect(text).toContain(part);
  expect(all(pane(m.root), "a").map((a) => attr(a, "href"))).toEqual([
    `#/requests?provider=pluxy%2Fcodex&device=${laptop.id}&since=${encodeURIComponent(EARLIER)}`,
    `#/requests?provider=pluxy%2Fclaude&device=${laptop.id}&since=${encodeURIComponent(EARLIER)}`,
    `#/requests?device=${laptop.id}`,
    `#/usage?device=${laptop.id}`,
  ]);
  await w.click(button(pane(m.root), "Unlink"));
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  await w.click(button(pane(m.root), "Yes, unlink"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === `/devices/${laptop.id}`)).toBe(true);
  expect(location.hash).toBe("#/devices");
  expect(parts(m.root, "detail")).toEqual([]);
});

test("a computer is renamed in its details, and a name another one has is said so", async () => {
  const w = world({
    devices: home(laptop),
    hash: `#/devices/${laptop.id}`,
    taken: "attic",
  });
  const m = await w.mount();
  const rename = async (name: string) => {
    const form = all(pane(m.root), "form")[0] as FakeNode;
    await w.type(all(form, "input")[0] as FakeNode, name);
    await w.submit(form);
  };
  const pencil = all(pane(m.root), "button").find((b) => attr(b, "aria-label") === "Rename work laptop");
  await w.click(pencil as FakeNode);
  await rename("attic");
  expect(pane(m.root).textContent).toContain("Another computer already has that name.");
  await rename(" Desk ");
  expect(w.calls.filter((c) => c.method === "PATCH").map((c) => c.body)).toEqual([
    { name: "attic" },
    { name: "Desk" },
  ]);
  expect(all(pane(m.root), "h2")[0]?.textContent).toBe("Desk");
});

test("review a computer’s account changes together and cancel without sharing anything", async () => {
  const other: Account = { ...codexAccount, id: "acc-2", label: "Spare" };
  const w = world({
    devices: { ...home(laptop), accounts: ["acc-1", "acc-2"].map((id) => ({ id, lent: true })) },
    accounts: [codexAccount, other],
    hash: `#/devices/${laptop.id}`,
    limitKeys: [{ id: "acc-2", name: "Spare" }],
  });
  const m = await w.mount();
  const boxes = () => ticks(pane(m.root));
  const text = () => pane(m.root).textContent;
  const spare = () => all(pane(m.root), "label").find((l) => l.textContent.includes("Spare"))?.textContent;
  const changes = () => w.calls.filter((c) => c.method === "PATCH").map((c) => c.body);
  expect(boxes().map((box) => box.checked)).toEqual([true, true]);
  expect(text()).toContain("2 of 2 selected");
  await change(boxes()[1], false);
  expect(nodeOf(m.root, laptop.id).textContent).toContain("All accounts");
  expect(spare()).toContain("Remove");
  expect(text()).toContain("New accounts will stay off");
  expect(changes()).toEqual([]);
  await w.click(button(pane(m.root), "Cancel"));
  expect(boxes()[1]?.checked).toBe(true);
  await change(radio(pane(m.root), "chosen"));
  expect(text()).toContain("New accounts will stay off");
  await change(boxes()[1], false);
  expect(changes()).toEqual([]);
  await w.click(button(pane(m.root), "Save access"));
  expect(text()).toContain("Saved at home");
  expect(nodeOf(m.root, laptop.id).textContent).toContain("Only one account");
  expect(text()).toContain("had keys that keep working there");
  await change(radio(pane(m.root), "all"));
  expect(spare()).toContain("Add");
  expect(text()).toContain("New accounts will be included");
  expect(changes()).toEqual([{ limited_to: ["acc-1"] }]);
  await change(radio(pane(m.root), "chosen"));
  expect(boxes()[1]?.checked).toBe(false);
  expect(text()).not.toContain("Save access");
  await change(radio(pane(m.root), "all"));
  await w.click(button(pane(m.root), "Save access"));
  await w.click(button(pane(m.root), "Review previous selection"));
  expect(boxes().map((box) => box.checked)).toEqual([true, false]);
  expect(spare()).toContain("Remove");
  expect(changes()).toEqual([{ limited_to: ["acc-1"] }, { limited_to: null }]);
});

test("a disabled account stays visible through removal and review of the previous selection", async () => {
  const d = { ...laptop, limited_to: ["acc-1", "spare"], access_revision: "original" };
  const w = world({
    devices: home(d),
    accounts: [codexAccount, { ...codexAccount, id: "spare", label: "Spare", disabled: true }],
    hash: `#/devices/${d.id}`,
  });
  const m = await w.mount();
  const text = () => pane(m.root).textContent;
  const boxes = () => ticks(pane(m.root));
  const writes = () => w.calls.filter((c) => c.method === "PATCH").map((c) => c.body);
  expect(text()).toContain("2 of 2 selected");
  expect(text()).toContain("Spare · Inactive");
  expect(text()).toContain("automatically");
  await change(boxes()[0], false);
  expect(text()).toContain("1 of 2 selected");
  expect(boxes()[1]?.checked).toBe(true);
  await change(boxes()[1], false);
  expect(text()).toContain("0 of 2 selected");
  expect(text()).toContain("This computer will get no accounts");
  await w.click(button(pane(m.root), "Save access"));
  expect(writes()).toEqual([{ limited_to: [], access_revision: "original" }]);
  await w.click(button(pane(m.root), "Review previous selection"));
  expect(boxes().map((b) => b.checked)).toEqual([true, true]);
  expect(text()).toContain("Spare · InactiveAdd");
  await change(boxes()[0], false);
  await w.click(button(pane(m.root), "Save access"));
  expect(writes().at(-1)).toEqual({ limited_to: ["spare"], access_revision: "updated" });
});

test("an unavailable ID can be removed explicitly, with no raw names in a private review", async () => {
  const d = { ...laptop, limited_to: ["dev", "prod", "former-account"] };
  const w = world({
    devices: {
      ...home(d),
      accounts: [
        { id: "dev", lent: true },
        { id: "prod", lent: false, why: "secret" },
      ],
    },
    accounts: ["dev", "prod"].map((id, i) => ({
      ...codexAccount,
      id,
      label: id.toUpperCase(),
      public_id: `acc_aabbcc0${i}`,
      kind: "api_key",
    })),
    hash: `#/devices/${d.id}`,
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  const text = () => pane(m.root).textContent;
  expect(text()).toContain("3 of 3 selected");
  for (const id of ["acc_aabbcc00", "acc_aabbcc01", "fo***nt"]) expect(text()).toContain(id);
  await change(ticks(pane(m.root))[2], false);
  await w.click(button(pane(m.root), "Save access"));
  expect(w.calls.find((c) => c.method === "PATCH")?.body).toEqual({ limited_to: ["dev", "prod"] });
  await w.click(button(pane(m.root), "Review previous selection"));
  expect(text()).toContain("fo***nt · InactiveAdd");
  for (const name of ["DEV", "PROD", "former-account", "secret"]) expect(text()).not.toContain(name);
});

test("private choices wait for distinct labels when account details are unavailable", async () => {
  const w = world({
    devices: { ...home(laptop), accounts: ["dev", "prod"].map((id) => ({ id, lent: true })) },
    accounts: [],
    hash: `#/devices/${laptop.id}`,
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  expect(ticks(pane(m.root)).map((box) => box.disabled)).toEqual([true, true]);
  expect(pane(m.root).textContent).toContain("Show names");
  expect(pane(m.root).textContent).not.toContain("prod");
});

test("a rejected access revision requires a fresh review even before the new state arrives", async () => {
  const d = { ...laptop, access_revision: "before" };
  const w = world({
    devices: home(d),
    accounts: [codexAccount],
    hash: `#/devices/${d.id}`,
    limitFailure: 409,
  });
  const m = await w.mount();
  await change(ticks(pane(m.root))[0], false);
  await w.click(button(pane(m.root), "Save access"));
  expect(pane(m.root).textContent).toContain("Account access changed");
  expect(button(pane(m.root), "Save access").disabled).toBe(true);
  await w.click(button(pane(m.root), "Cancel"));
  await change(ticks(pane(m.root))[0], false);
  w.state.devices = home({ ...d, access_revision: "after" });
  await w.emit("devices.changed");
  expect(button(pane(m.root), "Save access").disabled).toBe(true);
  expect(w.calls.filter((c) => c.method === "PATCH").map((c) => c.body)).toEqual([
    { limited_to: [], access_revision: "before" },
  ]);
});

test("the computer shows shared accounts while their labels are unavailable", async () => {
  const w = world({ devices: home(laptop), accounts: [], hash: `#/devices/${laptop.id}` });
  const m = await w.mount();
  expect(pane(m.root).textContent).toContain("acc-1");
  expect(ticks(pane(m.root))[0]?.checked).toBe(true);
});

test("an offline computer keeps its group until save and a newer choice blocks a stale edit", async () => {
  const d = { ...offlineBox, group: "Studio", limited_to: ["acc-1"] };
  const w = world({ devices: home(d), accounts: [codexAccount], hash: `#/devices/${d.id}` });
  const m = await w.mount();
  await change(ticks(pane(m.root))[0], false);
  expect(pane(m.root).textContent).toContain("when it reconnects");
  expect(pane(m.root).textContent).toContain("leaves Studio");
  w.state.devices = home(offlineBox);
  await w.emit("devices.changed");
  expect(button(pane(m.root), "Save access").disabled).toBe(true);
  await w.click(button(pane(m.root), "Cancel"));
  expect(radio(pane(m.root), "all")?.checked).toBe(true);
  expect(w.calls.some((c) => c.method === "PATCH")).toBe(false);
});

test("an offline computer says it is offline before what it lacks", async () => {
  const away = { ...lackingBox, online: false, providers: [{ id: "pluxy/codex", state: "needs_ok" }] };
  const w = world({ devices: home(away), accounts: [codexAccount] });
  const m = await w.mount();
  const node = nodeOf(m.root, away.id);
  expect(node.textContent).toContain("Offline");
  expect(node.textContent).not.toContain("Cannot use");
  await w.click(node);
  const said = pane(m.root).textContent;
  expect(said).toContain("pluxy link status");
  expect(said).not.toContain("pluxy link providers");
  expect(said).toContain("Last reported missing on studio");
  expect(said.indexOf("pluxy link status")).toBeLessThan(said.indexOf("when it is online again"));
});

test("a computer without a provider says so on the map, and its details say what to run there", async () => {
  const w = world({ devices: home(lackingBox), accounts: [codexAccount] });
  const m = await w.mount();
  expect(nodeOf(m.root, lackingBox.id).textContent).toContain("Online");
  expect(nodeOf(m.root, lackingBox.id).textContent).toContain("Cannot use ChatGPT (Codex)");
  await w.click(nodeOf(m.root, lackingBox.id));
  expect(pane(m.root).textContent).toContain("pluxy ext install pluxy/codex");
  expect(pane(m.root).textContent).not.toContain("Needs approval");
});

test("a computer adding its providers says which, and one that needs a person says where to act", async () => {
  const adding = { ...lackingBox, providers: [{ id: "pluxy/codex", state: "installing" }] };
  const w = world({ devices: home(adding), accounts: [codexAccount] });
  const m = await w.mount();
  expect(nodeOf(m.root, lackingBox.id).textContent).toContain("Adding ChatGPT (Codex)");
  await w.click(nodeOf(m.root, lackingBox.id));
  expect(pane(m.root).textContent).toContain("studio is adding the provider its accounts need.");
  expect(all(m.root, "button").some((b) => b.textContent === "Try again now")).toBe(false);

  w.state.devices = home({
    ...adding,
    missing_providers: ["pluxy/codex", "acme/chat"],
    providers: [
      { id: "pluxy/codex", state: "failed", why: "the disk is full" },
      { id: "acme/chat", state: "needs_ok", title: "Acme" },
    ],
  });
  await w.emit("devices.changed");
  const text = pane(m.root).textContent;
  expect(text).toContain("the disk is full");
  expect(text).toContain("Needs approval");
  expect(text).toContain("On studio, open Devices and choose “Look at them and install”");
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([]);
  expect(text).toContain("pluxy link providers");
  await w.click(button(pane(m.root), "Try again now"));
  expect(w.calls.filter((c) => c.method === "POST").map((c) => c.path)).toEqual([
    `/devices/${lackingBox.id}/providers`,
  ]);
  expect(pane(m.root).textContent).toContain("studio is trying again.");
  w.answer.providerError = true;
  await w.click(button(pane(m.root), "Try again now"));
  expect(pane(m.root).textContent).toContain("studio went offline");
  expect(pane(m.root).textContent).not.toContain("studio is trying again.");
});

test("on a linked computer one button shows each provider nobody vouches for, and installs those a person accepts", async () => {
  const w = world({
    devices: standalone(),
    link: {
      ...linked,
      providers: [
        { id: "acme/chat", state: "needs_ok" },
        { id: "beta/chat", state: "needs_ok" },
      ],
    },
  });
  const m = await w.mount();
  expect(m.text()).toContain("laptop needs these 2 providers");
  await w.click(button(m.root, "Look at them and install"));
  await w.click(button(m.root, "Cancel"));
  await w.click(button(m.root, "Install anyway"));
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([
    { method: "POST", path: "/link/providers", body: {} },
    {
      method: "POST",
      path: "/link/providers",
      body: { allow: [{ id: "beta/chat", sha256: "sum-beta/chat" }] },
    },
  ]);
  expect(m.text()).toContain("laptop needs this provider");
  expect(all(m.root, "button").some((b) => b.textContent === "Install anyway")).toBe(false);
});

test("a provider's details list who used it, and which accounts stay on your home and why", async () => {
  const w = world({
    devices: {
      ...home(laptop),
      accounts: [{ id: "acc-1", lent: false, why: "it needs a new sign-in here" }],
    },
    traffic: dayOf(trafficOf()),
    accounts: [codexAccount],
  });
  const m = await w.mount();
  await w.click(nodeOf(m.root, "provider:pluxy/codex"));
  expect(location.hash).toBe("#/devices/provider%3Apluxy%2Fcodex");
  expect(pane(m.root).textContent).toContain("work laptop20");
  expect(pane(m.root).textContent).toContain("Work CodexStays here: it needs a new sign-in here");
});

test("a turned-off account keeps its request history and links to the paused sharing choices", async () => {
  const w = world({
    devices: home(laptop),
    traffic: dayOf(trafficOf()),
    accounts: [{ ...codexAccount, disabled: true }],
  });
  const m = await w.mount();
  const provider = nodeOf(m.root, "provider:pluxy/codex");
  expect(attr(provider, "aria-label")).toBe("ChatGPT (Codex): 1 account turned off. 20 requests");
  expect(m.text()).not.toContain("Account access");
  await w.click(provider);
  expect(pane(m.root).textContent).toContain("work laptop20");
  expect(pane(m.root).textContent).toContain("Work CodexTurned off");
  expect(all(pane(m.root), "a").map((a) => attr(a, "href"))).toContain("#/accounts/acc-1");
  await w.click(button(pane(m.root), "View sharing"));
  expect(m.text()).toContain("Sharing is paused");
  expect(m.text()).toContain("Reported ready 0");
});

test("mixed provider accounts distinguish turned-off sign-ins from sharing choices", async () => {
  const w = world({
    devices: home(laptop),
    accounts: [codexAccount, { ...codexAccount, id: "other", label: "Spare", disabled: true }],
  });
  const m = await w.mount();
  const provider = nodeOf(m.root, "provider:pluxy/codex");
  expect(provider.textContent).toContain("1 of 2 turned off");
  await w.click(provider);
  expect(pane(m.root).textContent).toContain("Work Codex1 of 1 set to receive it");
  expect(pane(m.root).textContent).toContain("SpareTurned off");
  expect(all(pane(m.root), "button").filter((b) => b.textContent === "View sharing")).toHaveLength(2);
});

test("provider and account details count configured recipients, including offline computers", async () => {
  const studio = { ...codexAccount, id: "studio", label: "Studio" };
  const travel = { ...codexAccount, id: "travel", label: "Travel" };
  const accounts = [studio, travel, codexAccount];
  const w = world({
    devices: {
      ...home({ ...laptop, limited_to: ["travel"] }, { ...offlineBox, limited_to: ["travel", "acc-1"] }),
      accounts: accounts.map(({ id }) => ({ id, lent: true })),
    },
    accounts,
  });
  const m = await w.mount();
  await w.click(nodeOf(m.root, "provider:pluxy/codex"));
  expect(pane(m.root).textContent).toContain("Studio0 of 2 set to receive it");
  expect(pane(m.root).textContent).toContain("Travel2 of 2 set to receive it");
  expect(pane(m.root).textContent).toContain("Work Codex1 of 2 set to receive it");
  w.state.devices = home(laptop, offlineBox);
  await w.emit("devices.changed");
  expect(pane(m.root).textContent).toContain("Work Codex2 of 2 set to receive it");
});

test("private provider details keep counts without revealing names or an unshared account's reason", async () => {
  const w = world({
    devices: {
      ...home(laptop),
      accounts: [
        { id: "acc-1", lent: true },
        { id: "other", lent: false, why: "Sign in as somebody@example.com" },
      ],
    },
    accounts: [codexAccount, { ...codexAccount, id: "other", label: "Studio" }],
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  await w.click(nodeOf(m.root, "provider:pluxy/codex"));
  const text = pane(m.root).textContent;
  expect(text).toContain("1 of 1 set to receive it");
  expect(text).toContain("Stays here");
  for (const name of ["somebody@example.com", "Work Codex", "Studio", laptop.name])
    expect(text).not.toContain(name);
});

const requestLinks = (root: FakeNode) =>
  all(pane(root), "a").filter((a) => attr(a, "href")?.startsWith("#/requests?"));

test("a provider links to the computer's requests and failures since the start of the chart", async () => {
  const w = world({
    devices: home(laptop),
    traffic: dayOf(
      trafficOf({
        uses: [
          { provider: "pluxy/codex", key_id: "k1", requests: 8, failed: 1 },
          { provider: "pluxy/codex", key_id: "k2", requests: 12, failed: 2 },
          { provider: "pluxy/claude", requests: 10, failed: 4 },
        ],
      }),
    ),
  });
  const m = await w.mount();
  await w.click(nodeOf(m.root, laptop.id));
  const fromComputer = requestLinks(m.root).map((a) => attr(a, "href"));
  expect(fromComputer).toContain(
    `#/requests?failed=1&provider=pluxy%2Fcodex&device=${laptop.id}&since=${encodeURIComponent(EARLIER)}`,
  );
  expect(fromComputer).toContain(
    `#/requests?provider=pluxy%2Fclaude&device=${laptop.id}&since=${encodeURIComponent(EARLIER)}`,
  );
  await w.click(nodeOf(m.root, "provider:pluxy/codex"));
  const scope = `provider=pluxy%2Fcodex&device=${laptop.id}&since=${encodeURIComponent(EARLIER)}`;
  expect(requestLinks(m.root).map((a) => [a.textContent, attr(a, "href")])).toEqual([
    ["20 requests", `#/requests?${scope}`],
    ["3 failed", `#/requests?failed=1&${scope}`],
  ]);
  await w.click(button(pane(m.root), laptop.name));
  expect(location.hash).toBe(`#/devices/${laptop.id}`);
});

test("a provider keeps its counts without request links while recording is off", async () => {
  const w = world({ devices: home(laptop), traffic: dayOf(trafficOf()), recording: false });
  const m = await w.mount();
  await w.click(nodeOf(m.root, "provider:pluxy/codex"));
  expect(pane(m.root).textContent).toContain("20 requests");
  expect(requestLinks(m.root)).toEqual([]);
});

test("unlinking an offline computer distinguishes the home decision from the computer learning of it", async () => {
  const offline = { ...laptop, online: false };
  const w = world({
    devices: home(offline),
    hash: `#/devices/${offline.id}`,
    removed: { device: offline },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Unlink"));
  expect(m.text()).toContain("may keep using shared accounts");
  expect(m.text()).not.toContain("at once");
  await w.click(button(m.root, "Yes, unlink"));
  expect(m.text()).toContain("Unlinked work laptop here");
  expect(m.text()).toContain("until it contacts this home");
  expect(m.text()).not.toContain("was lent keys");
  await w.click(button(m.root, "Dismiss"));
  expect(m.text()).not.toContain("Unlinked work laptop here");
});

test("keys the removed computer was lent are listed to replace", async () => {
  const w = world({
    devices: home(laptop),
    hash: `#/devices/${laptop.id}`,
    removed: {
      device: laptop,
      keys: [
        { id: "acc-9", extension: "pluxy/claude", name: "Claude key", why: "an API key does not expire" },
      ],
    },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Unlink"));
  await w.click(button(m.root, "Yes, unlink"));
  expect(m.text()).toContain("was lent keys that keep working");
  expect(m.text()).toContain("Claude key");
  expect(m.text()).toContain("an API key does not expire");
  await w.click(button(m.root, "Dismiss"));
  expect(m.text()).not.toContain("Claude key");
});

test("even one linked computer can get a group with its own choice of tool keys", async () => {
  const alone = world({ devices: standalone() });
  expect((await alone.mount()).text()).not.toContain("New group");
  const small = world({ devices: home(deviceN(1)) });
  const m = await small.mount();
  await small.click(button(m.root, "New group"));
  expect(button(m.root, "Save group").disabled).toBeTruthy();
  expect(m.text()).not.toContain("Dissolve group");
  expect(m.text()).toContain("Accounts for this group");
  expect(m.text()).toContain("Tool keys from home");
  expect(m.text()).toContain("Only checked accounts");
});

test("group creation waits for fresh devices and only an existing group can be dissolved", async () => {
  let read = 200;
  const w = world({ devices: home(laptop, deviceN(2, { group: "Office" })), devicesRead: async () => read });
  const m = await w.mount();
  read = 503;
  await w.emit("devices.changed");
  expect(m.text()).not.toContain("New group");
  read = 200;
  await w.emit("devices.changed");
  expect(m.text()).toContain("New group");
  await w.click(button(m.root, "Office · 1"));
  await change(ticks(m.root)[0], false);
  expect(button(m.root, "Dissolve group").disabled).toBeFalsy();
});

test("group access changes identify offline members until they reconnect", async () => {
  const w = world({ devices: home(laptop, offlineBox, neverBox), accounts: [codexAccount] });
  const m = await w.mount();
  await w.click(button(m.root, "New group"));
  const labels = () => all(m.root, "label").map((label) => label.textContent);
  const review = () => parts(m.root, "group-changes")[0]?.textContent;
  expect(labels()).toContain("attic · Offline");
  expect(labels()).toContain("garage · Not connected yet");
  await change(ticks(m.root)[0]);
  expect(review()).not.toContain("Offline");
  await change(ticks(m.root)[1]);
  expect(review()).toContain("attic · Offline");
  expect(review()).toContain("Offline computers need to connect to receive changes.");
  w.state.devices = home(laptop, { ...offlineBox, online: true }, neverBox);
  await w.emit("devices.changed");
  expect(labels()).toContain("attic");
  expect(review()).toContain("attic");
  expect(review()).not.toContain("Offline");
});

test("group search stays clearable when another group takes the ninth computer", async () => {
  const boxes = Array.from({ length: 9 }, (_, i) => deviceN(i + 1));
  const w = world({ devices: home(...boxes), accounts: [codexAccount] });
  const m = await w.mount();
  await w.click(button(m.root, "New group"));
  const search = () =>
    all(m.root, "input").find((i) => attr(i, "aria-label") === "Find computers for this group");
  await change(ticks(m.root)[0]);
  const field = search();
  if (!field) throw new Error("missing computer search");
  await w.type(field, "02");
  await w.click(button(m.root, "Select all shown (1)"));
  w.state.devices = home(...boxes.slice(0, 8), deviceN(9, { group: "Other" }));
  await w.emit("devices.changed");
  expect(search()?.value).toBe("02");
  expect(m.text()).toContain("2 selected · 1 hidden by search");
  expect(m.text()).toContain("box-01, box-02");
  expect(m.text()).toContain("Accounts removedWork CodexFuture accountsOn → Off");
  await w.type(field, "");
  expect(ticks(m.root).length).toBe(9);
  await change(radio(m.root, "all"));
  expect(m.text()).not.toContain("Accounts removed");
  expect(m.text()).toContain("Keep current accounts and tool keys");
});

test("a computer joining a group needs another review if its own choices change", async () => {
  const member = deviceN(1, { group: "Studio", access_revision: "one" });
  const guest = deviceN(2, { access_revision: "two" });
  const devices = {
    ...home(member, guest),
    group_access_revisions: true,
    group_revisions: { Studio: "original" },
  };
  const w = world({ devices, accounts: [codexAccount] });
  const m = await w.mount();
  await w.click(button(m.root, "Studio · 1"));
  await change(ticks(m.root)[1]);
  const save = () => button(m.root, "Save group");
  expect(save().disabled).toBeFalsy();
  w.state.devices = {
    ...devices,
    devices: [member, { ...guest, access_revision: "new", limited_to: [] }],
  };
  await w.emit("devices.changed");
  expect(save().disabled).toBeTruthy();
  expect(m.text()).toContain("Access changed for box-02");
  expect(parts(m.root, "group-changes")).toHaveLength(0);
  await w.click(button(m.root, "Review changes"));
  expect(parts(m.root, "group-changes")[0]?.textContent).toContain("Accounts addedWork Codex");
  expect(save().disabled).toBeFalsy();
  expect(w.calls.filter((c) => c.method === "PUT")).toHaveLength(0);
  await w.click(save());
  expect(w.calls.filter((c) => c.method === "PUT").map((c) => c.body)).toEqual([
    {
      name: "Studio",
      devices: [member.id, guest.id],
      limited_to: null,
      all_client_keys: true,
      group_revision: "original",
      access_revisions: { [member.id]: "one", [guest.id]: "new" },
    },
  ]);
});

test("removing unavailable computers keeps the group draft and still checks other changes", async () => {
  const member = deviceN(1, { group: "Studio", access_revision: "one" });
  const leaving = deviceN(2, { group: "Studio", access_revision: "two" });
  const moved = deviceN(3, { access_revision: "three" });
  const joining = deviceN(4, { access_revision: "four" });
  const devices = {
    ...home(member, leaving, moved, joining, deviceN(5)),
    group_access_revisions: true,
    group_revisions: { Studio: "original" },
  };
  let status = 200;
  const w = world({ devices, accounts: [codexAccount], keys: [], devicesRead: async () => status });
  const m = await w.mount();
  const save = () => button(m.root, "Save group");
  const writes = () => w.calls.filter((c) => c.method === "PUT").map((c) => c.body);
  await w.click(button(m.root, "Studio · 2"));
  await change(ticks(m.root)[1], false);
  for (const n of [2, 3, 4]) await change(ticks(m.root)[n]);
  await change(radio(m.root, "chosen"));
  await change(all(m.root, "input").filter((i) => i.value === "chosen")[1]);

  w.state.devices = {
    ...devices,
    devices: [
      member,
      leaving,
      { ...moved, group: "Field" },
      { ...joining, access_revision: "new", limited_to: [] },
    ],
  };
  await w.emit("devices.changed");
  expect(m.text()).toContain("box-03 is now in Field");
  status = 503;
  await w.emit("devices.changed");
  expect(save().disabled).toBe(true);
  expect(m.text()).not.toContain("from draft");
  status = 200;
  await w.click(button(m.root, "Retry preview"));
  expect(save().disabled).toBe(true);
  const remove = button(m.root, "Remove 2 computers from draft");
  expect(m.text()).toContain("box-03 is now in Field");
  expect(m.text()).toContain("box-05 is no longer linked");
  await w.click(remove);
  expect(save().disabled).toBe(true);
  expect(m.text()).toContain("Access changed for box-04");
  expect(parts(m.root, "group-changes")).toHaveLength(0);
  await w.click(button(m.root, "Review changes"));
  const review = parts(m.root, "group-changes")[0]?.textContent;
  expect(review).toContain("Leaving · box-02");
  expect(review).toContain("Joining · box-04Accounts addedWork Codex");
  expect(writes()).toEqual([]);
  expect(save().disabled).toBeFalsy();
  await w.click(save());
  expect(writes()).toEqual([
    {
      name: "Studio",
      devices: [member.id, joining.id],
      limited_to: ["acc-1"],
      client_key_ids: [],
      group_revision: "original",
      access_revisions: { [member.id]: "one", [joining.id]: "new" },
    },
  ]);
});

test("group save distinguishes offline computers from saved choices", async () => {
  const member = deviceN(1, { group: "Studio" });
  const w = world({
    devices: home(member, { ...offlineBox, limited_to: [] }),
    groupChanges: [member, { ...offlineBox, group: "Studio" }],
  });
  const m = await w.mount();
  await w.click(button(m.root, "Studio · 1"));
  await change(ticks(m.root)[1]);
  await w.click(button(m.root, "Save group"));
  expect(m.text()).toContain("Saved Studio at home.");
  expect(m.text()).toContain("Offline computers may keep their previous access until they reconnect.");
});

test("an offline computer leaving the group keeps its access without waiting for delivery", async () => {
  const member = deviceN(1, { group: "Studio" });
  const w = world({
    devices: home(member, { ...offlineBox, group: "Studio" }),
    groupChanges: [member, offlineBox],
  });
  const m = await w.mount();
  await w.click(button(m.root, "Studio · 2"));
  await change(ticks(m.root)[1], false);
  expect(m.text()).toContain("Keep current accounts and tool keys");
  await w.click(button(m.root, "Save group"));
  expect(m.text()).toContain("Saved Studio.");
  expect(m.text()).not.toContain("until they reconnect");
});

test("a group save uses only revisions the home supports", async () => {
  const device = deviceN(1, { group: "Studio", access_revision: "one" });
  const w = world({ devices: { ...home(device), group_revisions: { Studio: "original" } } });
  const m = await w.mount();
  await w.click(button(m.root, "Studio · 1"));
  await w.click(button(m.root, "Save group"));
  expect(w.calls.find((c) => c.path === "/devices/group")?.body).toEqual({
    name: "Studio",
    devices: [device.id],
    limited_to: null,
    all_client_keys: true,
    group_revision: "original",
  });
});

test("group key changes follow configuration and reconnects without losing the draft", async () => {
  const build = { id: "one", label: "Build", masked: "b***" };
  const deploy = { id: "two", label: "Deploy", masked: "d***" };
  const extra = { id: "three", label: "Edit", masked: "e***" };
  const opts = {
    devices: home(deviceN(1, { group: "Studio" })),
    keys: [build, deploy],
  };
  const w = world(opts);
  const m = await w.mount();
  await w.click(button(m.root, "Studio · 1"));
  await change(all(m.root, "input").filter((i) => i.value === "chosen")[1]);
  await change(ticks(m.root)[2]);
  const review = () => parts(m.root, "group-changes")[0]?.textContent;
  expect(review()).toContain("Tool keys removedBuild");
  opts.keys = [build, deploy, extra];
  await w.emit("config.changed");
  expect(review()).toContain("Tool keys removedBuild · b***, Edit · e***");
  expect(ticks(m.root).map((box) => box.checked)).toEqual([true, false, true, false]);
  Reflect.deleteProperty(opts, "keys");
  await w.emit("config.changed");
  expect(m.text()).toContain("Couldn’t check which tool keys are active.");
  expect(m.text()).not.toContain("Deploy");
  expect(review()).not.toContain("Tool keys removed");
  opts.keys = [extra];
  await w.emit("ready");
  expect(review()).toContain("Tool keys removedEdit");
  expect(review()).toContain("Inactive keysRemoved key · two");
});

test("a pending approval updates the active tool keys of a returning computer", async () => {
  const opts = {
    ...asking({
      devices: [{ ...laptop, id: request.core_id, client_key_ids: ["one"] }],
      approval_groups: [{ name: "Studio", revision: "one", limited_to: null, client_key_ids: null }],
    }),
    keys: [{ id: "one", label: "Build", masked: "b***" }],
  };
  const w = world(opts);
  const m = await w.mount();
  expect(m.text()).toContain("Only Build · b***.");
  opts.keys = [];
  await w.emit("config.changed");
  expect(m.text()).toContain("Removed key · one");
  expect(m.text()).not.toContain("Only Build");
});

test("a failed group preview keeps the draft and requires a fresh account list before saving", async () => {
  const member = deviceN(1, { group: "North" });
  const guest = deviceN(2, { limited_to: ["acc-1"] });
  const accounts = [codexAccount];
  let status = 200;
  const w = world({
    devices: home(member, guest),
    devicesRead: async () => status,
    accounts,
  });
  const m = await w.mount();
  await w.click(button(m.root, "North · 1"));
  await change(ticks(m.root)[1]);
  const save = () => button(m.root, "Save group");
  const review = () => parts(m.root, "group-changes")[0]?.textContent;
  expect(review()).toContain("Joining · box-02");
  expect(save().disabled).toBeFalsy();
  accounts.push({ ...codexAccount, id: "key", kind: "api_key", label: "Studio" });
  w.state.devices = {
    ...w.state.devices,
    accounts: [...w.state.devices.accounts, { id: "key", lent: true }],
  };
  status = 503;
  await w.emit("account.changed");
  await w.emit("devices.changed");
  expect(save().disabled).toBeTruthy();
  expect(m.text()).not.toContain("Available now");
  expect(review()).toBeUndefined();
  expect(m.text()).toContain("Couldn’t refresh the access preview");
  await w.click(button(m.root, "Retry preview"));
  expect(save().disabled).toBeTruthy();
  status = 200;
  await w.click(button(m.root, "Retry preview"));
  expect(m.text()).toContain("Available nowWork Codex, Studio · API key");
  expect(review()).toContain("Joining · box-02Accounts addedStudio · API key");
  expect(save().disabled).toBeFalsy();
  expect(w.calls.filter((c) => c.method === "PUT")).toHaveLength(0);
});

test("retry waits for both current group preview reads, ignoring older replies", async () => {
  const member = deviceN(1, { group: "North" });
  const guest = deviceN(2, { limited_to: ["acc-1"] });
  const old = Promise.withResolvers<number>();
  const latest = Promise.withResolvers<number>();
  const accounts = [codexAccount];
  let delay: Promise<number> | undefined;
  let status = 200;
  const w = world({
    devices: home(member, guest),
    devicesRead: () => delay,
    accounts,
    accountsRead: () => status,
  });
  const m = await w.mount();
  await w.click(button(m.root, "North · 1"));
  await change(ticks(m.root)[1]);
  const save = () => button(m.root, "Save group");
  delay = old.promise;
  await w.emit("devices.changed");
  status = 503;
  await w.emit("account.changed");
  expect(save().disabled).toBeTruthy();
  accounts.push({ ...codexAccount, id: "key", kind: "api_key", label: "Studio" });
  w.state.devices = {
    ...w.state.devices,
    accounts: [...w.state.devices.accounts, { id: "key", lent: true }],
  };
  delay = latest.promise;
  status = 200;
  await w.click(button(m.root, "Retry preview"));
  expect(save().disabled).toBeTruthy();
  await w.settle(async () => old.resolve(200));
  expect(save().disabled).toBeTruthy();
  expect(m.text()).not.toContain("Available now");
  expect(parts(m.root, "group-changes")).toHaveLength(0);
  await w.settle(async () => latest.resolve(200));
  expect(parts(m.root, "group-changes")[0]?.textContent).toContain("Accounts addedStudio · API key");
  expect(save().disabled).toBeFalsy();
  expect(w.calls.filter((c) => c.method === "PUT")).toHaveLength(0);
});

test("a group with all accounts shows what the home lends without changing future access", async () => {
  const api: Account = { ...codexAccount, id: "key", label: "Studio", kind: "api_key" };
  const group = home({ ...laptop, group: "Work" });
  const w = world({
    devices: { ...group, accounts: [...group.accounts, { id: api.id, lent: true }] },
    accounts: [codexAccount, api],
  });
  const m = await w.mount();
  await w.click(button(m.root, "Work · 1"));
  expect(m.text()).toContain("Available nowWork Codex, Studio · API key");
  expect(m.text()).not.toContain("Changes on save");
  expect(ticks(m.root)).toHaveLength(1);
  w.state.devices = { ...group, accounts: [] };
  await w.emit("devices.changed");
  expect(m.text()).toContain("Available nowNo accounts");
  expect(m.text()).not.toContain("Changes on save");
});

test("a group shows inactive account choices and names each removal in the review", async () => {
  const d = { ...laptop, group: "Work", limited_to: ["acc-1", "old", "former"] };
  const w = world({
    devices: home(d),
    accounts: [codexAccount, { ...codexAccount, id: "old", label: "Old", disabled: true }],
  });
  const m = await w.mount();
  await w.click(button(m.root, "Work · 1"));
  expect(m.text()).toContain("Old · Inactive");
  expect(m.text()).toContain("former · Inactive");
  for (const id of ["Old", "former"]) {
    const label = all(m.root, "label").find((l) => l.textContent.includes(id));
    if (!label) throw new Error(id);
    await change(ticks(label)[0], false);
  }
  expect(parts(m.root, "group-changes")[0]?.textContent).toContain(
    "Accounts removedOld · Inactive, former · Inactive",
  );
  await change(radio(m.root, "all"));
  expect(m.text()).toContain("Available nowWork Codex");
  expect(m.text()).not.toContain("Available nowWork Codex, Old");
});

test("a group compares active choices and future additions, excluding computers that leave", async () => {
  const limits = { group: "Studio", limited_to: ["acc-1"], client_key_ids: ["old", "gone", "one"] };
  const w = world({
    devices: home(deviceN(1, limits), deviceN(2, limits), deviceN(3, { limited_to: [], client_key_ids: [] })),
    accounts: [codexAccount],
    keys: [
      { id: "old", label: "Former", masked: "o***", ended: true },
      { id: "one", label: "Build", masked: "b***" },
      { id: "two", label: "Deploy", masked: "d***" },
    ],
  });
  const m = await w.mount();
  await w.click(button(m.root, "Studio · 2"));
  expect(m.text()).not.toContain("Changes on save");
  await change(ticks(m.root)[1], false);
  await change(ticks(m.root)[2]);
  await change(radio(m.root, "all"));
  const review = () => parts(m.root, "group-changes")[0]?.textContent;
  expect(review()).toContain("box-01Future accountsOff → On");
  expect(review()).toContain("box-03Accounts addedWork CodexFuture accountsOff → OnTool keys addedBuild");
  expect(review()).toContain("box-02Keep current accounts and tool keys");
  expect(review()).toContain("Inactive keysExpired · Former");
  expect(m.text()).toContain("Removed key · gone");
  await change(all(m.root, "input").filter((i) => i.value === "all")[1]);
  expect(review()).toContain("Tool keys addedDeploy · d***Future tool keysOff → On");
  expect(review()).not.toContain("Former");
  expect(review()).not.toContain("gone");
  await change(ticks(m.root)[2], false);
  await change(ticks(m.root)[0], false);
  expect(review()).toContain("box-01, box-02Keep current accounts and tool keys");
  expect(review()).not.toContain("added");
});

test("private group choices keep their distinguishing names when a selected computer unlinks", async () => {
  const alpha = deviceN(1, { id: "123abc".padEnd(32, "0"), name: "Desk-Alpha", access_revision: "one" });
  const beta = deviceN(2, { id: "456def".padEnd(32, "0"), name: "Desk-Beta", access_revision: "two" });
  const devices = { ...home(alpha, beta), group_access_revisions: true };
  const w = world({ devices, accounts: [codexAccount] });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  const labels = () => all(m.root, "label").map((l) => l.textContent);
  const a = "D***a · 123abc";
  const b = "D***a · 456def";
  await w.click(button(m.root, "New group"));
  await change(ticks(m.root)[0]);
  await change(ticks(m.root)[1]);
  expect(labels()).toContain(a);
  expect(labels()).toContain(b);
  w.state.devices = { ...devices, devices: [{ ...beta, access_revision: "three", limited_to: [] }] };
  await w.emit("devices.changed");
  expect(m.text()).toContain(`${a} is no longer linked`);
  expect(labels()).toContain(b);
  expect(ticks(m.root)[0]?.checked).toBe(true);
  for (const raw of [alpha.name, beta.name, alpha.id, beta.id]) expect(m.text()).not.toContain(raw);
  await w.click(button(m.root, "Remove from draft"));
  expect(m.text()).not.toContain(a);
  expect(m.text()).toContain(`Access changed for ${b}`);
  await w.click(button(m.root, "Review changes"));
  expect(labels()).toContain(b);
  expect(parts(m.root, "group-changes")[0]?.textContent).toContain(`Joining · ${b}`);
  await w.click(button(m.root, "Cancel"));
  await w.click(button(m.root, "New group"));
  expect(labels()).toContain("D***a");
  expect(labels()).not.toContain(b);
});

test("group review masks names, groups long lists and warns if a selected computer moves", async () => {
  const accounts = Array.from({ length: 6 }, (_, i) => ({
    ...codexAccount,
    id: `acc-${i}`,
    label: `Workspace ${i}`,
  }));
  const w = world({
    devices: { ...home(laptop, offlineBox), accounts: accounts.map(({ id }) => ({ id, lent: true })) },
    accounts,
    keys: [{ id: "a", label: "Personal build", masked: "a***f" }],
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  expect(w.reads("/client-keys")).toBe(0);
  await w.click(button(m.root, "New group"));
  await change(ticks(m.root)[0]);
  await change(all(m.root, "input").filter((i) => i.value === "chosen")[1]);
  const review = () => parts(m.root, "group-changes")[0];
  expect(review()?.textContent).toContain("All 6");
  expect(review()?.textContent).toContain("Tool keys removed");
  for (const name of [laptop.name, "Workspace", "Personal build"])
    expect(review()?.textContent).not.toContain(name);
  await change(radio(m.root, "all"));
  expect(m.text()).toContain("Available nowAll 6");
  expect(m.text()).not.toContain("Workspace");
  await change(ticks(m.root)[1]);
  const name = all(m.root, "input").find((i) => attr(i, "type") === "text");
  if (!name) throw new Error("missing group name");
  await w.type(name, "Studio");
  expect(button(m.root, "Save group").disabled).toBeFalsy();
  w.state.devices = home({ ...laptop, group: "Other" });
  await w.emit("devices.changed");
  expect(review()).toBeUndefined();
  expect(m.text()).toContain("wo***op is now in O***r");
  expect(m.text()).toContain("a***c is no longer linked");
  for (const name of [laptop.name, offlineBox.name, "Other"]) expect(m.text()).not.toContain(name);
  await w.click(button(m.root, "Remove 2 computers from draft"));
  expect(m.text()).not.toContain("Remove 2 computers from draft");
  expect(m.text()).not.toContain("Dissolve group");
  expect(button(m.root, "Save group").disabled).toBe(true);
  expect(w.calls.some((c) => c.method === "PUT")).toBe(false);
});

test("past eight computers the map groups the quiet ones, and a list with filters in the address holds all", async () => {
  const boxes = Array.from({ length: 12 }, (_, i) => deviceN(i + 1, i === 4 ? { online: false } : {}));
  const w = world({ devices: home(...boxes, lackingBox) });
  const m = await w.mount();
  const rows = () => all(m.root, "button").filter((b) => attr(b, "class") === "dlist-row");
  expect(nodes(m.root).length).toBe(8);
  expect(nodeOf(m.root, "more").textContent).toContain("7 more computers");
  expect(nodeOf(m.root, "more").textContent).toContain("7 online");
  expect(nodeOf(m.root, deviceN(5).id).textContent).toContain("Offline");
  expect(nodeOf(m.root, lackingBox.id)).toBeDefined();
  await w.click(nodeOf(m.root, "more"));
  expect(rows().length).toBe(14);
  const offline = all(m.root, "input").find((i) => i.value === "offline") as FakeNode;
  await act(async () => void offline.dispatchEvent(new Event("change")));
  await settle();
  expect(location.hash).toBe("#/devices?show=offline");
  expect(rows().map((r) => r.textContent)).toEqual([expect.stringContaining("box-05")]);
});

test("a linked computer sees its home and itself, and its home's details open and unlink it", async () => {
  const lent: Account = { ...codexAccount, source: "home" };
  const w = world({
    devices: standalone(),
    accounts: [lent],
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
  expect(nodeOf(m.root, "home").textContent).toContain("serverYour home");
  expect(nodeOf(m.root, "here").textContent).toContain("laptopThis pluxy");
  expect(all(m.root, "button").some((b) => b.textContent === "Add a computer")).toBe(false);
  await w.click(nodeOf(m.root, "home"));
  expect(all(pane(m.root), "a").map((a) => attr(a, "href"))).toEqual(["http://192.168.1.20:7589/panel/"]);
  expect(all(pane(m.root), "li").map((n) => n.textContent)).toEqual([
    "http://192.168.1.20:7589in use · Local network",
    "http://100.100.7.7:7589Tailnet · connection refused",
    "https://pluxy.example.comgiven by you",
  ]);
  await w.click(button(pane(m.root), "Unlink"));
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  await w.click(button(pane(m.root), "Yes, unlink"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/link")).toBe(true);
  expect(m.text()).toContain("Use its accounts here");
  expect(m.text()).not.toContain("could not be reached");
});

async function liveHome(link: LinkStatus) {
  jest.useFakeTimers();
  const w = world({ devices: standalone(), link, hash: "#/devices/home" });
  const m = await w.mount();
  await w.emit("ready");
  const advance = (ms: number) =>
    w.settle(async () => {
      jest.advanceTimersByTime(ms);
    });
  return { w, m, advance, text: () => pane(m.root).textContent };
}

test("Home catches up with offline usage after a burst of requests", async () => {
  const link: LinkStatus = { ...linked, connection: "offline", usage_pending: 0 };
  const { w, text, advance } = await liveHome(link);
  expect(text()).toContain("None queued");
  const reads = w.reads("/link");
  const devices = w.reads("/devices");
  for (let i = 1; i <= 20; i++) {
    w.state.link = { ...link, usage_pending: i };
    await w.emit("request.finished", {});
  }
  await advance(2000);
  expect(text()).toContain("20 records awaiting confirmation");
  await advance(10000);
  expect(w.reads("/link")).toBe(reads + 1);
  expect(w.reads("/devices")).toBe(devices);
});

test("Home follows delayed confirmations after reconnect and stops when the queue drains", async () => {
  const { w, text, advance } = await liveHome({ ...linked, connection: "offline", usage_pending: 2 });
  w.state.link = { ...linked, usage_pending: 2 };
  await w.emit("link.changed");
  const reads = w.reads("/link");
  expect(text()).toContain("2 records awaiting confirmation");
  w.linkReads.push(Promise.resolve(undefined));
  await advance(2000);
  expect(text()).toContain("UsageUnknown");
  w.state.link = { ...linked, usage_pending: 1 };
  await advance(3000);
  expect(text()).toContain("1 record awaiting confirmation");
  w.state.link = { ...linked, usage_pending: 0 };
  await advance(6000);
  expect(text()).toContain("None queued");
  await advance(30000);
  expect(w.reads("/link")).toBe(reads + 3);
});

test("Home defers hidden changes and discards a late queue answer across a switch", async () => {
  const { w, m, text, advance } = await liveHome({ ...linked, usage_pending: 0 });
  const reads = w.reads("/link");
  const late = Promise.withResolvers<LinkStatus>();
  w.linkReads.push(late.promise);
  await w.emit("request.finished");
  m.document.visibilityState = "hidden";
  m.document.dispatch("visibilitychange");
  await advance(3000);
  expect(w.reads("/link")).toBe(reads);
  m.document.visibilityState = "visible";
  m.document.dispatch("visibilitychange");
  await advance(2000);
  expect(w.reads("/link")).toBe(reads + 1);
  w.state.link = { ...linked, linked_at: LATER, usage_pending: 0 };
  await w.emit("link.changed");
  await w.settle(async () => late.resolve({ ...linked, usage_pending: 8 }));
  expect(text()).toContain("None queued");
  await advance(3000);
  expect(w.reads("/link")).toBe(reads + 2);
  w.state.link = linked;
  await w.emit("link.changed");
  await w.emit("request.finished");
  await advance(3000);
  expect(text()).toContain("UsageUnknown");
  expect(w.reads("/link")).toBe(reads + 3);
});

test("Home coalesces completions during a slow read and drops work on unlink", async () => {
  const link: LinkStatus = { ...linked, connection: "offline", usage_pending: 0 };
  const { w, text, advance } = await liveHome(link);
  const reads = w.reads("/link");
  const slow = Promise.withResolvers<LinkStatus>();
  w.linkReads.push(slow.promise);
  await w.emit("request.finished");
  await advance(2000);
  w.state.link = { ...link, usage_pending: 3 };
  await w.emit("request.finished");
  await w.emit("request.finished");
  await advance(5000);
  expect(w.reads("/link")).toBe(reads + 1);
  await w.settle(async () => slow.resolve({ ...link, usage_pending: 1 }));
  await advance(2000);
  expect(text()).toContain("3 records awaiting confirmation");
  await w.emit("request.finished");
  w.state.link = none;
  await w.emit("link.changed");
  await w.emit("request.finished");
  await advance(3000);
  expect(w.reads("/link")).toBe(reads + 3);
});

test("Home separates local readiness, usage and routing from contact, even after a failed read", async () => {
  const last = "2026-05-02T03:04:05Z";
  let read = 200;
  const w = world({
    devices: standalone(),
    devicesRead: async () => read,
    link: { ...linked, usage_pending: 4, routing_sync: { state: "applying", last_applied_at: last } },
    accounts: [{ ...codexAccount, source: "home" }],
    safeMode: false,
    hash: "#/devices/home",
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  const text = () => pane(m.root).textContent;
  const times = () => all(pane(m.root), "time").map((n) => attr(n, "dateTime"));
  expect(text()).toContain("This pluxy · l***p");
  expect(text()).toContain("1 ready");
  expect(text()).toContain("4 records awaiting confirmation");
  expect(text()).toContain("Applying");
  expect(text()).toContain("Last applied this session");
  expect(times()).toContain(last);
  for (const state of ["rejected", "failed", "incompatible"] as const) {
    w.state.link = { ...linked, usage_pending: 1, routing_sync: { state, last_applied_at: last } };
    await w.emit("link.changed");
    expect(text()).toContain("1 record awaiting confirmation");
    expect(text()).toContain(state === "incompatible" ? "versions" : "Config file");
    expect(times()).toContain(last);
  }
  read = 503;
  await w.emit("link.changed");
  expect(text()).toContain("Unknown");
  expect(text()).not.toContain("Online");
  expect(text()).not.toContain("awaiting confirmation");
  expect(times()).not.toContain(last);
  read = 200;
  w.state.link = { ...linked, usage_pending: 0, routing_sync: { state: "applied", last_applied_at: last } };
  await w.emit("link.changed");
  expect(text()).toContain("None queued");
  expect(times()).toContain(last);
  expect(text()).not.toContain("versions");
  w.state.link = { ...linked, linked_at: LATER };
  await w.emit("link.changed");
  expect(times()).not.toContain(last);
  expect(text()).not.toContain("None queued");
  expect(text()).toContain("UsageUnknown");
  expect(text()).toContain("Home routingNot reported");
  w.state.link = { ...linked, routing_sync: { state: "applied" } };
  await w.emit("link.changed");
  expect(text()).toContain("Confirmed this session");
  expect(times()).not.toContain(last);
});

test("Home never counts a safe-mode account as ready or treats a missing time as a success", async () => {
  const w = world({
    devices: standalone(),
    link: { ...linked, routing_sync: { state: "unknown" } },
    accounts: [codexAccount],
    safeMode: true,
    hash: "#/devices/home",
  });
  const m = await w.mount();
  expect(pane(m.root).textContent).toContain("0 ready");
  expect(pane(m.root).textContent).not.toContain("Last applied");
});

test("a computer whose home is away says what still works, and an unlink your home did not hear", async () => {
  const w = world({
    devices: standalone(),
    link: { ...linked, connection: "offline", last_error: "your home cannot be reached: connection refused" },
    homeTold: false,
    hash: "#/devices/home",
  });
  const m = await w.mount();
  expect(m.text()).toContain("Cannot reach server");
  expect(m.text()).toContain("Existing sign-ins may work until they expire.");
  expect(m.text()).not.toContain("connection refused");
  expect(pane(m.root).textContent).toContain("Check that pluxy is running at home");
  await w.click(button(m.root, "Unlink"));
  await w.click(button(m.root, "Yes, unlink"));
  expect(m.text()).toContain("server could not be reached, so it still lists this pluxy");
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
    const alone = world({ devices: standalone(), address });
    expect(nodeOf((await alone.mount()).root, "here").textContent).toContain(`server${word}`);
  }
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

async function selectBackup(root: FakeNode, folder: string, body: Promise<string>) {
  const input = first(dialog(root), "input");
  const file = { name: "one.json", size: 20, webkitRelativePath: `${folder}/one.json`, text: () => body };
  await change(Object.assign(input, { files: [file] }));
}

test("a slow folder read cannot replace a newer restore preview or the sign-ins sent", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(button(m.root, "Restore the sign-ins"));
  const old = Promise.withResolvers<string>();
  await selectBackup(m.root, "old", old.promise);
  await selectBackup(m.root, "latest", Promise.resolve('{"id":"new"}'));
  expect(inDialog(m.root)).toContain("latest: 1 JSON file");
  await w.settle(async () => old.resolve('{"id":"old"}'));
  expect(inDialog(m.root)).toContain("latest: 1 JSON file");
  await w.click(button(dialog(m.root), "Make this pluxy your home"));
  expect(posts(w, "/home/take-over")).toEqual([{ accounts: [{ id: "new" }] }]);
});

test("restoring names a file it cannot read separately from broken JSON, without sending either", async () => {
  const w = world({ devices: standalone() });
  const m = await w.mount();
  await w.click(button(m.root, "Restore the sign-ins"));
  const gone = Promise.withResolvers<string>();
  await selectBackup(m.root, "copy", gone.promise);
  await w.settle(async () => gone.reject(new Error("private path")));
  expect(inDialog(m.root)).toContain("could not read one.json");
  expect(inDialog(m.root)).not.toContain("private path");
  await selectBackup(m.root, "copy", Promise.resolve('{"id":'));
  expect(inDialog(m.root)).toContain("one.json contains invalid JSON");
  expect(button(dialog(m.root), "Make this pluxy your home").disabled).toBe(true);
  expect(posts(w, "/home/take-over")).toEqual([]);
});

test("Hide names covers the backup folder, the rejected file and the server's account name", async () => {
  const w = world({
    devices: standalone(),
    takeoverError: {
      status: 400,
      error: { code: "invalid_request", message: "backup account private-account is invalid" },
      details: { backup_index: 0 },
    },
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  await w.click(button(m.root, "Restore the sign-ins"));
  await selectBackup(m.root, "my-private-copy", Promise.resolve("{}"));
  expect(inDialog(m.root)).not.toContain("my-private-copy");
  expect(inDialog(m.root)).toContain("groups and account sharing rules");
  expect(inDialog(m.root)).toContain("Review access before reconnecting each computer");
  expect(inDialog(m.root)).toContain("Restore this copy on one computer only");
  await w.click(button(dialog(m.root), "Make this pluxy your home"));
  expect(inDialog(m.root)).toContain("could not restore a sign-in from");
  expect(inDialog(m.root)).not.toContain("one.json");
  expect(inDialog(m.root)).not.toContain("private-account");
});

test("a rejection without a matching file keeps the reason without blaming a file", async () => {
  const w = world({
    devices: standalone(),
    takeoverError: {
      status: 400,
      error: { code: "invalid_request", message: "the backup holds an account twice" },
      details: { backup_index: -1 },
    },
  });
  const m = await w.mount();
  await w.click(button(m.root, "Restore the sign-ins"));
  await selectBackup(m.root, "copy", Promise.resolve("{}"));
  await w.click(button(dialog(m.root), "Make this pluxy your home"));
  expect(inDialog(m.root)).toContain("the backup holds an account twice");
  expect(inDialog(m.root)).not.toContain("one.json");
  expect(button(dialog(m.root), "Make this pluxy your home").disabled).toBe(true);
});

test("a restore that finishes after Cancel leaves a reopened dialog alone", async () => {
  const takeover = Promise.withResolvers<void>();
  const w = world({ devices: standalone(), takeover: takeover.promise });
  const m = await w.mount();
  await w.click(button(m.root, "Restore the sign-ins"));
  await selectBackup(m.root, "copy", Promise.resolve('{"id":"new"}'));
  await w.click(button(dialog(m.root), "Make this pluxy your home"));
  expect(posts(w, "/home/take-over")).toHaveLength(1);
  await w.click(button(dialog(m.root), "Cancel"));
  await w.click(button(m.root, "Restore the sign-ins"));
  await w.settle(async () => takeover.resolve());
  expect(inDialog(m.root)).toContain("Choose backup folder");
});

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
  expect(read).toEqual({ kind: "read", folder: "backup", names: ["work.json"], accounts: [{ id: "work" }] });
  expect(notes.wasRead()).toBe(false);
  expect(await readBackup([notes.file])).toEqual({ kind: "none", folder: "backup" });
});

const dialog = (root: FakeNode) => parts(root, "dialog")[0] as FakeNode;
const buttonWith = (root: FakeNode, text: string) =>
  all(root, "button").find((b) => b.textContent.includes(text)) as FakeNode;
const first = (root: FakeNode, tag: string) => all(root, tag)[0] as FakeNode;

const attic: HomeComputer = {
  id: "a".repeat(32),
  name: "attic",
  os: "linux",
  version: "1.4.0",
  online: true,
  since: EARLIER,
  traffic: {
    ...trafficOf({ requests: 7, uses: [{ provider: "pluxy/codex", label: "Codex", requests: 7 }] }),
    computer: "a".repeat(32),
  },
};
const told = (more: Partial<HomeComputers> = {}): HomeComputers => ({
  since: EARLIER,
  hours: 24,
  computers: [{ ...attic, id: server.core_id, name: "server", home: true, traffic: trafficOf() }, attic],
  ...more,
});

test("only this computer's provider counts open Requests when home reports the others", async () => {
  const w = world({
    devices: standalone(),
    link: linked,
    siblings: told(),
    accounts: [{ ...codexAccount, source: "home" }],
    traffic: { ...dayOf(), computers: [trafficOf({ computer: "" })] },
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  expect(m.text()).toContain("67 requests since");
  expect(m.text()).toContain("before linking");
  expect(m.text()).toContain("Other counts come from home");
  await w.click(nodeOf(m.root, "provider:pluxy/codex"));
  const links = requestLinks(m.root);
  expect(pane(m.root).textContent).toContain("from your home");
  expect(pane(m.root).textContent).not.toContain("set to receive it");
  expect(links.map((a) => attr(a, "href"))).toEqual([
    `#/requests?provider=pluxy%2Fcodex&device=${linked.core_id}&since=${encodeURIComponent(EARLIER)}`,
  ]);
  expect(links.map((a) => attr(a, "aria-label"))).toEqual(["20 requests from l***p to ChatGPT (Codex)"]);
  expect(pane(m.root).textContent).toContain("7 requests");
});

test("a linked computer sees its siblings with their traffic, and can change nothing on them", async () => {
  const w = world({ devices: standalone(), link: linked, siblings: told() });
  const m = await w.mount();
  expect(nodeOf(m.root, attic.id).textContent).toContain("attic");
  expect(m.text()).toContain("3 of 3 computers online");
  expect(m.text()).toContain("37 requests since");
  expect(m.text()).toContain("Activity on this computer is unavailable");
  expect(m.text()).not.toContain("before linking");
  await w.click(nodeOf(m.root, attic.id));
  expect(pane(m.root).textContent).toContain("7 requests");
  expect(pane(m.root).textContent).toContain("Only your home can change this computer");
  expect(all(pane(m.root), "button").map((b) => b.textContent)).not.toContain("Unlink");
  expect(all(pane(m.root), "a")).toEqual([]);
});

test("an unreadable sibling list after a home change cannot show the previous home's computers", async () => {
  const opts: Parameters<typeof world>[0] = { devices: standalone(), link: linked, siblings: told() };
  const w = world(opts);
  const m = await w.mount();
  expect(m.text()).toContain("attic");
  const reads = w.reads("/link/computers");
  w.state.link = { ...linked, usage_pending: 1 };
  await w.emit("link.changed");
  expect(w.reads("/link/computers")).toBe(reads);
  delete opts.siblings;
  w.state.link = { ...linked, home: { ...server, core_id: "a".repeat(32), name: "kitchen" } };
  await w.emit("link.changed");
  expect(m.text()).toContain("kitchen");
  expect(m.text()).not.toContain("attic");
});

test("while reconnecting, the list distinguishes the home link from computers it cannot report on", async () => {
  const away = world({
    devices: standalone(),
    link: { ...linked, connection: "connecting" },
    siblings: told({ why: "away", at: EARLIER }),
    traffic: dayOf(),
    hash: "#/devices?show=unknown",
  });
  const m = await away.mount();
  expect(m.text()).toContain("Last update from home 5m ago");
  expect(m.text()).toContain("Activity shows this computer only");
  expect(m.text()).not.toContain("Other counts come from home");
  expect(m.text()).toContain("1 unknown");
  expect(m.text()).toContain("Connecting 1");
  expect(m.text()).toContain("Offline 0");
  expect(m.text()).toContain("Unknown 1");
  expect(m.text()).toContain("0 requests since");
  const row = buttonWith(m.root, "attic");
  await away.click(row);
  expect(pane(m.root).textContent).toContain("Unknown");
  away.state.link = linked;
  await away.emit("link.changed");
  expect(m.text()).toContain("Unknown 1");
  expect(m.text()).not.toContain("Connecting 1");
});

test("a missing home connection status leaves both home and peers unknown, never offline", async () => {
  const w = world({
    devices: standalone(),
    link: { ...linked, connection: undefined },
    siblings: told(),
  });
  const m = await w.mount();
  expect(nodeOf(m.root, "home").textContent).toContain("Unknown");
  expect(m.text()).toContain("Activity unavailable");
  expect(m.text()).not.toContain("Activity shows this computer only");
  expect(nodeOf(m.root, attic.id).textContent).toContain("Unknown");
  expect(nodeOf(m.root, attic.id).textContent).not.toContain("7 requests");
  expect(m.text()).toContain("2 unknown");
});

test("a group of computers with unknown status does not report zero online", async () => {
  const siblings = Array.from({ length: 9 }, (_, i) => ({
    ...attic,
    id: deviceN(i + 1).id,
    name: `laptop-${i + 1}`,
  }));
  const w = world({
    devices: standalone(),
    link: { ...linked, connection: "offline" },
    siblings: told({ why: "away", computers: [...told().computers, ...siblings] }),
  });
  const m = await w.mount();
  const group = nodeOf(m.root, "more").textContent;
  expect(group).toContain("5 unknown");
  expect(group).not.toContain("0 online");
});

test("a linked computer with no accounts directs sharing to home, even with traffic on the map", async () => {
  const w = world({ devices: standalone(), link: linked, siblings: told(), accounts: [] });
  const m = await w.mount();
  expect(nodeOf(m.root, "provider:pluxy/codex").textContent).toContain("ChatGPT");
  expect(m.text()).toContain("On your home, open Devices");
  expect(all(m.root, "a").map((a) => attr(a, "href"))).toContain("#/setup?link");
  w.state.link = { ...linked, connection: "offline" };
  await w.emit("link.changed");
  expect(m.text()).not.toContain("On your home, open Devices");
  expect(m.text()).not.toContain("No provider yet");
  expect(m.text()).toContain("Check access in Setup");
  expect(m.text()).toContain("Check that pluxy is running on your home");
  w.state.link = { ...linked, connection: "connecting" };
  await w.emit("link.changed");
  expect(m.text()).toContain("Connecting to your home");
  expect(m.text()).not.toContain("Check that pluxy is running on your home");
});

test("a borrowed account turned off here stays inspectable without traffic or an access line", async () => {
  const w = world({
    devices: standalone(),
    link: linked,
    accounts: [{ ...codexAccount, source: "home", disabled: true }],
  });
  const m = await w.mount();
  expect(m.text()).not.toContain("No provider yet");
  expect(m.text()).not.toContain("No accounts from home");
  expect(m.text()).not.toContain("Account access");
  const provider = nodeOf(m.root, "provider:pluxy/codex");
  expect(provider.textContent).toContain("1 account turned off");
  await w.click(provider);
  expect(pane(m.root).textContent).toContain("Work CodexTurned off");
  expect(all(pane(m.root), "a").map((a) => attr(a, "href"))).toContain("#/accounts/acc-1");
});

test("an older or limiting home says why no other computers are shown", async () => {
  for (const [why, says] of [
    ["limited", "gives this computer only chosen accounts"],
    ["older_home", "Update pluxy on your home"],
  ] as const) {
    const w = world({ devices: standalone(), link: linked, siblings: told({ why, computers: [] }) });
    const m = await w.mount();
    expect(m.text()).toContain(says);
    expect(nodes(m.root).length).toBe(2);
  }
  const older = world({ devices: standalone(), link: linked });
  expect(nodes((await older.mount()).root).length).toBe(2);
});

test("a move counts the current computers and never offers the submitted code to them", async () => {
  const w = world({ devices: home(laptop), accounts: [codexAccount] });
  const m = await w.mount();
  await w.click(button(m.root, "Move your home"));
  expect(inDialog(m.root)).toContain("Several computers");
  expect(inDialog(m.root)).toContain("2 including this computer");
  w.state.devices = home(laptop, offlineBox);
  await w.emit("devices.changed");
  expect(inDialog(m.root)).toContain("3 including this computer");
  await w.type(first(dialog(m.root), "input"), `pluxy link ${JOIN}`);
  await w.submit(first(dialog(m.root), "form"));
  expect(w.calls.filter((c) => c.path === "/home/move").map((c) => c.body)).toEqual([
    { join: JOIN, check: true },
  ]);
  expect(inDialog(m.root)).toContain("2 computers will lose their links");
  expect(inDialog(m.root)).toContain("work laptop, attic");
  expect(inDialog(m.root)).toContain("one use");
  expect(inDialog(m.root)).not.toContain("paste the same code");
  await w.click(button(dialog(m.root), "Move your home to server"));
  expect(w.calls.filter((c) => c.path === "/home/move").at(-1)?.body).toEqual({ join: JOIN, check: false });
  expect(dialog(m.root).textContent).toContain("server is your home now");
  expect(inDialog(m.root)).not.toContain(JOIN);
  expect(inDialog(m.root)).toContain("work laptop, attic");
  expect(inDialog(m.root)).toContain("Add a computer");
  expect(inDialog(m.root)).toContain("Only some accounts");
  expect(inDialog(m.root)).toContain("Tools");
});

test("moving to the only linked computer does not tell the owner to reconnect it", async () => {
  const w = world({ devices: home({ ...laptop, id: server.core_id }), accounts: [codexAccount] });
  const m = await w.mount();
  await w.click(button(m.root, "Move your home"));
  await w.type(first(dialog(m.root), "input"), JOIN);
  await w.submit(first(dialog(m.root), "form"));
  expect(inDialog(m.root)).not.toContain(laptop.name);
  await w.click(button(dialog(m.root), "Move your home to server"));
  expect(inDialog(m.root)).toContain("server is your home now");
  expect(inDialog(m.root)).not.toContain("Add a computer");
  expect(inDialog(m.root)).not.toContain(JOIN);
});

test("a home that would send its sign-ins without encryption says so before anything moves", async () => {
  const w = world({ devices: standalone(), accounts: [codexAccount], unsafeMove: true });
  const m = await w.mount();
  await w.click(button(m.root, "Move your home"));
  await w.type(first(dialog(m.root), "input"), JOIN);
  await w.submit(first(dialog(m.root), "form"));
  expect(dialog(m.root).textContent).toContain("without encryption");
  expect(button(dialog(m.root), "Move without the sign-ins")).toBeDefined();
  expect(w.calls.filter((c) => c.path === "/home/move").length).toBe(1);
});

test("a linked computer becomes your home while the old one works: it lets go, then shows one code for all", async () => {
  const w = world({ devices: standalone(), link: linked, siblings: told(), hash: "#/devices/home" });
  const m = await w.mount();
  await w.click(button(m.root, "Make this pluxy your home"));
  await w.click(buttonWith(dialog(m.root), "It still works"));
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  await w.click(button(dialog(m.root), "Let go of server and make the code"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/link")).toBe(true);
  expect(w.calls.find((c) => c.path === "/devices/codes")?.body).toMatchObject({
    computers: 2,
    seconds: 43_200,
  });
  expect(inDialog(m.root)).toContain("On server, open Devices, then Move, back up or restore");
  expect(inDialog(m.root)).toContain("while it has uses left");
});

test("Back from a pending restore cannot open a join code when it finishes", async () => {
  const takeover = Promise.withResolvers<void>();
  const w = world({
    devices: standalone(),
    link: linked,
    siblings: told(),
    hash: "#/devices/home",
    takeover: takeover.promise,
  });
  const m = await w.mount();
  await w.click(button(m.root, "Make this pluxy your home"));
  await w.click(buttonWith(dialog(m.root), "I have a copy"));
  await selectBackup(m.root, "copy", Promise.resolve('{"id":"new"}'));
  await w.click(button(dialog(m.root), "Make this pluxy your home"));
  expect(posts(w, "/home/take-over")).toHaveLength(1);
  await w.click(button(dialog(m.root), "Back"));
  await w.settle(async () => takeover.resolve());
  expect(posts(w, "/devices/codes")).toHaveLength(0);
  expect(inDialog(m.root)).toContain("I have a copy");
});

test("dismissing the home dialog while letting go does not start a join code later", async () => {
  const unlink = Promise.withResolvers<void>();
  const w = world({
    devices: standalone(),
    link: linked,
    siblings: told(),
    hash: "#/devices/home",
    unlink: unlink.promise,
  });
  const m = await w.mount();
  await w.click(button(m.root, "Make this pluxy your home"));
  await w.click(buttonWith(dialog(m.root), "It still works"));
  await w.click(button(dialog(m.root), "Let go of server and make the code"));
  expect(w.calls.some((c) => c.method === "DELETE" && c.path === "/link")).toBe(true);
  await w.settle(async () => void dialog(m.root).dispatchEvent(new Event("cancel")));
  await w.settle(async () => unlink.resolve());
  expect(posts(w, "/devices/codes")).toHaveLength(0);
});

test("without a copy of a lost home, the accounts to sign in again to stay listed", async () => {
  const w = world({
    devices: standalone(),
    link: { ...linked, connection: "offline" },
    accounts: [{ ...codexAccount, source: "home" }],
    siblings: told({ why: "away" }),
  });
  const m = await w.mount();
  await w.click(button(m.root, "Make this pluxy your home"));
  await w.click(buttonWith(dialog(m.root), "I have no copy"));
  await w.click(button(dialog(m.root), "Make this pluxy your home"));
  await w.click(closeSide(m.root));
  expect(m.text()).toContain("Sign in again to finish");
  await w.click(button(m.root, "Dismiss"));
  expect(m.text()).not.toContain("Sign in again to finish");
});

test("a home unlink without a destination offers local use or a fresh link without assuming a move", async () => {
  const w = world({
    devices: standalone(),
    link: { ...none, ended: { why: "unlinked_by_home", at: EARLIER, home: server } },
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  expect(m.text()).toContain("s***r unlinked this pluxy");
  expect(m.text()).not.toContain("server");
  expect(m.text()).not.toContain("moved");
  expect(m.text()).toContain("local accounts or add one in Accounts");
  expect(m.text()).toContain("Local keys and request history stay here");
  expect(m.text()).toContain("In Tools, replace any keys from that home");
  expect(all(m.root, "a").some((a) => a.textContent === "Tools" && attr(a, "href") === "#/tools")).toBe(true);
  expect(all(m.root, "a").some((a) => a.textContent === "Accounts" && attr(a, "href") === "#/accounts")).toBe(
    true,
  );
  expect(m.text()).toContain("new join code on the home you want");
  expect(m.text()).toContain("Devices, then Add a computer");
  expect(m.text()).not.toContain("Join code or address");
  await w.click(button(m.root, "Link to your home"));
  expect(m.text()).toContain("Join code or address");
});

test("a device whose home moved is told where, with the field for the new code open", async () => {
  const w = world({
    devices: standalone(),
    link: { ...none, ended: { why: "unlinked_by_home", at: EARLIER, home: server, moved_to: "attic" } },
  });
  const m = await w.mount();
  expect(m.text()).toContain("Your home moved from server to attic");
  expect(m.text()).toContain("Join code or address");
  expect(m.text()).toContain("Add a computer");
  expect(m.text()).toContain("In Tools, replace any keys from your old home");
  expect(m.text()).toContain("Keys made here still work");
  expect(m.text()).not.toContain("your tools here work again");
});

test("a pluxy that became the home no longer says it was unlinked from the old one", async () => {
  const link: LinkStatus = { ...none, ended: { why: "unlinked", at: EARLIER, home: server } };
  const m = await world({ devices: home(laptop), link }).mount();
  expect(m.text()).not.toContain("was unlinked from");
});

const disconnected: LinkStatus = {
  ...linked,
  connection: "offline",
  switch_revision: "first",
  switch_with_code: true,
  usage_pending: 2,
};

async function tryNewHome(
  opts: { homeAnswers?: Promise<void>; switching?: Promise<void>; link?: LinkStatus; private?: boolean } = {},
) {
  const w = world({
    devices: standalone(),
    link: opts.link ?? disconnected,
    switching: opts.switching,
    linkError: { status: 409, code: "conflict", message: "already linked", reason: "already_linked" },
    homeAnswers: opts.homeAnswers,
  });
  const m = opts.private
    ? await w.mountTree(
        <PrivacyContext.Provider value={privacyMasks(true)}>
          <DevicesPage />
        </PrivacyContext.Provider>,
      )
    : await w.mount();
  const form = all(m.root, "form").find((f) => f.textContent.includes("New home"));
  if (!form) throw new Error("missing new home form");
  const input = first(form, "input");
  await w.type(input, JOIN);
  await w.submit(form);
  return { w, m, form, input };
}

test("a stale reconnect or an older core's conflict leaves the link alone and allows a retry", async () => {
  for (const message of ["this pluxy is not linked to a home", "already linked"]) {
    const { promise, resolve } = Promise.withResolvers<void>();
    const { w, m, form } = await tryNewHome({ homeAnswers: promise });
    w.answer.linkError = { status: 409, code: "conflict", message };
    await w.settle(async () => resolve());
    expect(m.text()).not.toContain("Switch to your new home");
    expect(m.text()).toContain(message);
    w.answer.linkError = undefined;
    await w.submit(form);
    expect(w.state.link.connection).toBe("online");
    expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  }
});

test("a switch needs both a revision and support for checking the new code before leaving", async () => {
  for (const link of [
    { ...disconnected, switch_revision: undefined },
    { ...disconnected, switch_with_code: undefined },
    { ...disconnected, switch_with_code: false },
  ]) {
    const { w, m } = await tryNewHome({ link });
    expect(m.text()).not.toContain("Switch to your new home");
    expect(m.text()).toContain("Update pluxy on this computer");
    expect(w.calls.filter((c) => c.method !== "GET").map((c) => c.path)).toEqual(["/link"]);
  }
});

test("an address conflict guides the user to a join code without offering to unlink", async () => {
  const { w, m, form, input } = await tryNewHome();
  w.answer.linkError = { status: 409, code: "conflict", message: "run pluxy unlink first" };
  await w.type(input, "http://192.168.1.99:7589");
  await w.submit(form);
  expect(m.text()).toContain("Add a computer");
  expect(m.text()).not.toContain("Switch to your new home");
  expect(m.text()).not.toContain("run pluxy unlink");
  expect(posts(w, "/link/switch/first")).toHaveLength(0);
});

test("a relink to the same home in the same second can refuse the switch after confirmation", async () => {
  const { promise, resolve } = Promise.withResolvers<void>();
  const { w, m } = await tryNewHome({ switching: promise });
  w.answer.linkError = undefined;
  await w.click(button(m.root, "Switch to your new home"));
  await w.click(button(m.root, "Switch to your new home"));
  expect(posts(w, "/link/switch/first")).toEqual([{ address: JOIN }]);
  w.state.link = { ...w.state.link, switch_revision: "second" };
  await w.settle(async () => resolve());
  await settle();
  expect(w.state.link.switch_revision).toBe("second");
  expect(posts(w, "/link")).toHaveLength(1);
  expect(m.text()).not.toContain("Switch to your new home");
});

test("confirming before the change event arrives cannot unlink a new or restored connection", async () => {
  for (const link of [
    { ...disconnected, connection: "online" },
    { ...disconnected, switch_revision: "second" },
    { ...disconnected, switch_revision: undefined },
    { ...disconnected, switch_with_code: undefined },
    { ...disconnected, linked_at: LATER },
    {
      ...disconnected,
      home: { ...server, core_id: "f".repeat(32), name: "studio" },
    },
  ] satisfies LinkStatus[]) {
    const { w, m } = await tryNewHome();
    w.state.link = link;
    await w.click(button(m.root, "Switch to your new home"));
    await settle();
    expect(w.calls.some((c) => c.method === "DELETE" || c.path.startsWith("/link/switch/"))).toBe(false);
    expect(posts(w, "/link")).toHaveLength(1);
    expect(m.text()).not.toContain("Switch to your new home");
    if (link.home?.name === "studio") expect(m.text()).toContain("Cannot reach studio");
  }
});

test("a late status check cannot act after the panel has changed homes", async () => {
  const { w, m } = await tryNewHome();
  const old = w.state.link;
  const { promise, resolve } = Promise.withResolvers<LinkStatus>();
  w.linkReads.push(promise);
  await w.click(button(m.root, "Switch to your new home"));
  w.state.link = { ...old, home: { ...server, core_id: "f".repeat(32), name: "studio" } };
  await w.emit("link.changed");
  expect(m.text()).toContain("Cannot reach studio");
  await w.settle(async () => resolve(old));
  expect(w.calls.some((c) => c.method === "DELETE" || c.path.startsWith("/link/switch/"))).toBe(false);
});

for (const replacement of ["http://192.168.1.99:7589", ""]) {
  test(`changing the new home to "${replacement}" cancels the switch question`, async () => {
    const { w, m, form, input } = await tryNewHome();
    expect(m.text()).toContain("Switch to your new home");
    await w.type(input, replacement);
    expect(m.text()).not.toContain("Switch to your new home");
    w.answer.linkError = undefined;
    await w.submit(form);
    expect(w.calls.some((c) => c.method === "DELETE" || c.path.startsWith("/link/switch/"))).toBe(false);
    expect(posts(w, "/link")).toEqual(
      replacement ? [{ address: JOIN }, { address: replacement }] : [{ address: JOIN }],
    );
  });
}

test("a late new home conflict cannot restore the question after an edit, even if undone", async () => {
  const { promise, resolve } = Promise.withResolvers<void>();
  const { w, m, form, input } = await tryNewHome({ homeAnswers: promise });
  await w.type(input, "");
  await w.type(input, JOIN);
  await w.submit(form);
  await w.settle(async () => resolve());
  expect(posts(w, "/link")).toHaveLength(1);
  expect(m.text()).not.toContain("Switch to your new home");
  await w.submit(form);
  expect(m.text()).toContain("Switch to your new home");
  expect(w.calls.some((c) => c.method === "DELETE" || c.path.startsWith("/link/switch/"))).toBe(false);
});

test("a switch question cannot unlink a different home connected elsewhere", async () => {
  const { w, m } = await tryNewHome();
  expect(m.text()).toContain("Switch to your new home");
  w.state.link = {
    ...linked,
    connection: "offline",
    home: { ...server, core_id: "f".repeat(32), name: "studio" },
  };
  await w.emit("link.changed");
  expect(m.text()).toContain("Cannot reach studio");
  expect(m.text()).not.toContain("Switch to your new home");
});

test("a used code leaves the old link intact and a fresh code needs a new confirmation", async () => {
  const { w, m, input, form } = await tryNewHome();
  w.answer.linkError = {
    status: 409,
    code: "code_ended",
    message: "this join code linked every computer it was made for",
  };
  await w.click(button(m.root, "Switch to your new home"));
  expect(w.state.link).toEqual(disconnected);
  expect(m.text()).toContain("This join code is used up.");
  expect(m.text()).toContain("On your new home, choose Add a computer");
  expect(m.text()).toContain("still linked");
  expect(m.text()).not.toContain("Switch to your new home");
  expect(input.value).toBe("");
  const fresh = "pxj_fresh";
  await w.type(input, fresh);
  w.answer.linkError = { status: 409, code: "conflict", message: "already linked", reason: "already_linked" };
  await w.submit(form);
  expect(m.text()).not.toContain("used up");
  w.answer.linkError = undefined;
  await w.click(button(m.root, "Switch to your new home"));
  expect(posts(w, "/link/switch/first")).toEqual([{ address: JOIN }, { address: fresh }]);
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  await settle();
  expect(m.text()).toContain("studio");
});

test("an unreachable new home keeps the code for a retry and distinguishes the old link", async () => {
  for (const code of ["home_unreachable", "home_not_running", "home_blocked", "home_off", "home_elsewhere"]) {
    const { w, m, input } = await tryNewHome();
    w.answer.linkError = { status: 502, code, message: "connection refused" };
    await w.click(button(m.root, "Switch to your new home"));
    expect(input.value).toBe(JOIN);
    expect(m.text()).toContain("still linked to your old home");
    expect(m.text()).toContain("try the code again");
    expect(m.text()).not.toContain("Switch to your new home");
  }
});

test("an uncertain switch result checks the link and offers no stale confirmation", async () => {
  const { w, m } = await tryNewHome();
  w.answer.linkError = { status: 0, code: "offline", message: "cannot reach pluxy" };
  await w.click(button(m.root, "Switch to your new home"));
  await settle();
  expect(m.text()).toContain("Check your current home before trying again");
  expect(m.text()).not.toContain("Switch to your new home");
  expect(m.text()).not.toContain("still linked");
  expect(posts(w, "/link/switch/first")).toHaveLength(1);
  expect(w.calls.filter((c) => c.path === "/link").at(-1)?.method).toBe("GET");
});

test("a lost switch reply reads back the current home without retrying the code", async () => {
  const { w, m } = await tryNewHome();
  w.answer.linkError = undefined;
  w.answer.lostSwitchReply = true;
  await w.click(button(m.root, "Switch to your new home"));
  const linkCalls = w.calls.filter((c) => c.path === "/link" || c.path.startsWith("/link/switch/"));
  expect(linkCalls.slice(-3).map((c) => [c.method, c.path])).toEqual([
    ["GET", "/link"],
    ["POST", "/link/switch/first"],
    ["GET", "/link"],
  ]);
  await settle();
  expect(m.text()).toContain("studio");
  expect(m.text()).not.toContain("still linked");
});

test("a switch in privacy mode hides the old home and the code and can be cancelled", async () => {
  const { w, m, form, input } = await tryNewHome({ private: true });
  expect(form.textContent).not.toContain("server");
  expect(form.textContent).not.toContain(JOIN);
  expect(attr(input, "type")).toBe("password");
  await w.click(button(form, "Cancel"));
  expect(input.value).toBe("");
  expect(m.text()).not.toContain("Switch to your new home");
  expect(w.calls.filter((c) => c.method !== "GET").map((c) => c.path)).toEqual(["/link"]);
});

test("Hide names covers a pasted code even in an invalid command or a line of instructions", async () => {
  const { w, input, form } = await tryNewHome({ private: true });
  for (const text of [`on the device, run: pluxy link ${JOIN}`, `pluxy link switch ${JOIN}`]) {
    await w.type(input, text);
    expect(attr(input, "type")).toBe("password");
    await w.submit(form);
  }
  expect(w.calls.filter((c) => c.method !== "GET").map((c) => c.path)).toEqual(["/link"]);
  await w.type(input, "192.168.1.20");
  expect(attr(input, "type")).toBe("text");
});

test("Hide names covers join codes on first link and when moving a home", async () => {
  for (const moving of [false, true]) {
    const w = world({ devices: moving ? home(laptop) : standalone(), accounts: [codexAccount] });
    const m = await w.mountTree(
      <PrivacyContext.Provider value={privacyMasks(true)}>
        <DevicesPage />
      </PrivacyContext.Provider>,
    );
    await w.click(button(m.root, moving ? "Move your home" : "Link to your home"));
    const input = first(moving ? dialog(m.root) : first(m.root, "form"), "input");
    await w.type(input, `pluxy link ${JOIN}`);
    expect(attr(input, "type")).toBe("password");
  }
});

test("a device reviews borrowed accounts, keys and retained usage before switching", async () => {
  const { w, m, form } = await tryNewHome();
  expect(form.textContent).toContain("server");
  expect(form.textContent).toContain("accounts and tool keys");
  expect(form.textContent).toContain("2 usage reports will stay on this computer");
  expect(form.textContent).toContain("Your new home won’t receive them");
  expect(form.textContent).toContain("Keys made here still work");
  expect(w.calls.some((c) => c.method === "DELETE")).toBe(false);
  w.answer.linkError = undefined;
  await w.click(button(m.root, "Switch to your new home"));
  expect(w.calls.filter((c) => c.method !== "GET").map((c) => [c.method, c.path])).toEqual([
    ["POST", "/link"],
    ["POST", "/link/switch/first"],
  ]);
  expect(posts(w, "/link/switch/first")).toEqual([{ address: JOIN }]);
  expect(w.state.link.connection).toBe("online");
});

test("a failed request offers a test only for an account actually lent by this home", async () => {
  for (const [source, extension, id, home_account_id, allowed] of [
    ["home", "pluxy/codex", "acc-1", undefined, true],
    ["login", "pluxy/codex", "acc-1", undefined, false],
    ["home", "pluxy/other", "acc-1", undefined, false],
    ["home", "pluxy/codex", "mine", "acc-1", true],
    ["home", "pluxy/codex", "acc-1", "other", false],
  ] as const) {
    const d = {
      ...laptop,
      limited_to: ["acc-1"],
      status: {
        reported_at: EARLIER,
        packages: [],
        accounts: [{ source, id, home_account_id, extension, name: "Work", state: "ok" }],
      },
    };
    const w = world({
      devices: home(d),
      traffic: dayOf(trafficOf({ uses: [{ requests: 1, failed: 1 }] })),
      accounts: [codexAccount],
    });
    const m = await w.mount();
    await w.click(nodeOf(m.root, laptop.id));
    expect(pane(m.root).textContent.includes("Test from home")).toBe(allowed);
    expect(
      all(pane(m.root), "a").some((a) => a.textContent === "Work" && attr(a, "href") === "#/accounts/acc-1"),
    ).toBe(allowed);
  }
});

test("sign-in help follows the account source and the current connection", async () => {
  const local = {
    id: "acc-1",
    extension: "pluxy/codex",
    name: "Work",
    state: "needs_login",
    source: "login",
  };
  const status = { reported_at: EARLIER, packages: [], accounts: [local] };
  const d = { ...laptop, status };
  const w = world({ devices: home(d), accounts: [codexAccount], hash: `#/devices/${d.id}` });
  const m = await w.mount();
  const detail = () => pane(m.root).textContent;
  const show = async (device: Device) => {
    w.state.devices = home(device);
    await w.emit("devices.changed");
  };
  expect(detail()).toContain("On work laptop, open Accounts");
  expect(all(pane(m.root), "a").some((a) => a.textContent === "Work")).toBe(false);
  for (const change of [{ online: false }, { since: LATER }, { since: undefined }]) {
    await show({ ...d, ...change });
    expect(detail()).not.toContain("open Accounts");
  }
  for (const change of [{ disabled: true }, { state: "ready" }, { source: "home" }]) {
    await show({ ...d, status: { ...status, accounts: [{ ...local, ...change }] } });
    expect(detail()).not.toContain("open Accounts");
  }
  await show({
    ...d,
    status: { ...status, accounts: [{ ...local, source: "config", state: "reauth_required" }] },
  });
  expect(detail()).toContain("settings file on work laptop");
  expect(w.calls.filter((c) => c.method === "POST")).toEqual([]);
});

test("a sign-in that needs attention at home opens its own sign-in flow", async () => {
  const d = {
    ...laptop,
    status: {
      reported_at: EARLIER,
      packages: [],
      accounts: [
        { source: "home", id: "acc-1", extension: "pluxy/codex", name: "Work", state: "needs_login" },
      ],
    },
  };
  const w = world({
    devices: home(d),
    accounts: [{ ...codexAccount, kind: "oauth", health: { state: "needs_login", action: "sign_in" } }],
  });
  const m = await w.mount();
  await w.click(nodeOf(m.root, laptop.id));
  expect(pane(m.root).textContent).not.toContain("Test from home");
  expect(pane(m.root).textContent).toContain("Managed at home");
  expect(all(pane(m.root), "a").some((a) => attr(a, "href") === "#/accounts/acc-1/sign-in")).toBe(true);

  w.state.devices = { ...home(d), accounts: [{ id: "acc-1", lent: false }] };
  await w.emit("devices.changed");
  const links = all(pane(m.root), "a");
  expect(links.some((a) => attr(a, "href") === "#/accounts/acc-1/sign-in")).toBe(false);
  expect(
    links.some((a) => a.textContent === "Check Accounts at home" && attr(a, "href") === "#/accounts"),
  ).toBe(true);
});

test("a returning home offers to move or to resume renewals after confirmation", async () => {
  const reason = "Is this still your home? Sign-in renewals are paused.";
  const w = world({
    devices: { ...standalone(), devices: [laptop], renewal_pause: reason },
    accounts: [codexAccount],
  });
  const m = await w.mount();
  expect(m.text()).toContain(reason);
  await w.click(button(m.root, "Use the new home"));
  expect(dialog(m.root).textContent).toContain("Join code from your new home");
  await w.click(button(dialog(m.root), "Cancel"));
  await w.click(button(m.root, "Keep this home"));
  expect(posts(w, "/home/keep")).toHaveLength(0);
  await w.click(button(m.root, "Yes, keep this home"));
  expect(posts(w, "/home/keep")).toHaveLength(1);
  expect(m.text()).not.toContain(reason);
});

test("reconnecting leaves the previous report readable until a new one confirms the fault", async () => {
  const since = "2026-12-20T00:00:00Z";
  const status = {
    reported_at: "2026-12-19T23:59:00Z",
    tools: [{ id: "codex", name: "Codex", state: "configured" }],
    accounts: [],
    packages: [{ id: "test/local", state: "crashed", error: "Extension stopped" }],
  };
  const d = { ...laptop, since, status };
  const w = world({ devices: home(d), hash: `#/devices/${d.id}?view=list` });
  const m = await w.mount();
  expect(pane(m.root).textContent).toContain("Before reconnect");
  expect(pane(m.root).textContent).toContain("Configured");
  expect(pane(m.root).textContent).not.toContain("Home routing");
  expect(pane(m.root).textContent).toContain("Extension stopped");
  expect(m.text()).toContain("Needs attention 0");
  w.state.devices = home({ ...d, status: { ...status, reported_at: since } });
  await w.emit("devices.changed");
  expect(pane(m.root).textContent).not.toContain("Before reconnect");
  expect(m.text()).toContain("Check extension");
  expect(m.text()).toContain("Needs attention 1");
  w.state.devices = home({ ...d, online: false, since: undefined });
  await w.emit("devices.changed");
  expect(pane(m.root).textContent).toContain("Before disconnect");
  expect(m.text()).toContain("Needs attention 0");
  w.state.devices = home({ ...d, since: undefined });
  await w.emit("devices.changed");
  expect(pane(m.root).textContent).toContain("Report timing unknown");
  expect(m.text()).toContain("Needs attention 1");
});

test("a same-second reconnect waits for this connection’s report before suggesting fixes", async () => {
  const status = {
    reported_at: laptop.since,
    current: false,
    accounts: [],
    packages: [],
    tools: [{ id: "codex", name: "Codex", state: "needs-update" }],
  };
  const d = { ...laptop, status };
  const w = world({ devices: home(d), hash: `#/devices/${d.id}?view=list` });
  const m = await w.mount();
  expect(pane(m.root).textContent).toContain("Before reconnect");
  expect(pane(m.root).textContent).toContain("Needed reconnecting");
  expect(m.text()).toContain("Needs attention 0");
  w.state.devices = home({ ...d, since: undefined, status: { ...status, current: true } });
  await w.emit("devices.changed");
  expect(pane(m.root).textContent).toContain("Reconnect in Tools on work laptop");
  expect(m.text()).toContain("Needs attention 1");
});

test("a previous success cannot confirm the latest home routing change", async () => {
  const status = { reported_at: laptop.since, accounts: [], packages: [], current: true };
  const previous: Device = {
    ...laptop,
    status: { ...status, routing_state: "applied", routing_current: false },
  };
  const w = world({ devices: home(previous), hash: `#/devices/${laptop.id}?view=list` });
  const m = await w.mount();
  const report = () => pane(m.root).textContent;
  expect(report()).not.toContain("Home routing applied");
  expect(report()).toContain("Waiting for a report on the latest home routing settings");
  w.state.devices = home({ ...laptop, status: { ...status, routing_state: "applied" } });
  await w.emit("devices.changed");
  expect(report()).toContain("This report can’t confirm the latest settings");
  expect(report()).not.toContain("Home routing applied");
  w.state.devices = home({ ...laptop, status: { ...status, routing_state: "applying" } });
  await w.emit("devices.changed");
  expect(m.text()).not.toContain("Routing pending");
  expect(report()).toContain("This computer was applying home routing");
  w.state.devices = home({
    ...laptop,
    status: { ...status, routing_current: true, routing_state: "unknown" },
  });
  await w.emit("devices.changed");
  expect(report()).toContain("No result reported for the latest home routing settings");
  expect(report()).not.toContain("Home routing applied");
});

test("Routing pending lists computers waiting or applying, separate from failures", async () => {
  const status = {
    reported_at: laptop.since,
    accounts: [],
    packages: [],
    current: true,
    routing_current: false,
  };
  const waiting = deviceN(1, { status: { ...status, routing_state: "failed" } });
  const applying = deviceN(2, { status: { ...status, routing_current: true, routing_state: "applying" } });
  const applied = deviceN(3, { status: { ...status, routing_current: true, routing_state: "applied" } });
  const fault = deviceN(4, { status: { ...status, routing_current: true, routing_state: "failed" } });
  const previous = deviceN(5, { status: { ...status, current: false } });
  const offline = { ...offlineBox, status };
  const w = world({
    devices: home(waiting, applying, applied, fault, previous, offline),
    hash: "#/devices?view=list",
  });
  const m = await w.mount();
  expect(m.text()).toContain("Routing pending 2");
  expect(m.text()).toContain("Needs attention 1");
  expect(m.text()).not.toContain("Home routing applied");
  await change(radio(m.root, "routing"));
  expect(location.hash).toBe("#/devices?show=routing");
  const rows = () => all(m.root, "button").filter((b) => attr(b, "data-computer"));
  expect(rows().map((r) => r.textContent)).toEqual([
    expect.stringMatching(/box-01.*Waiting for a routing report/),
    expect.stringMatching(/box-02.*Applying routing/),
  ]);
  const [, row] = rows();
  if (!row) throw new Error("missing computer applying routing");
  await w.click(row);
  expect(pane(m.root).textContent).toContain("Applying home routing");
  w.state.devices = home(
    { ...waiting, status: applied.status },
    { ...applying, status: applied.status },
    applied,
    fault,
    previous,
    offline,
  );
  await w.emit("devices.changed");
  expect(rows()).toHaveLength(0);
  expect(m.text()).toContain("Routing pending 0");
  expect(pane(m.root).textContent).toContain("Home routing applied");
});

test("home shows a routing failure while online and clears it on a new report", async () => {
  const status = { reported_at: laptop.since, accounts: [], packages: [], current: true };
  const d: Device = { ...laptop, status: { ...status, routing_state: "failed" } };
  let read = 200;
  const w = world({ devices: home(d), devicesRead: async () => read });
  const m = await w.mount();
  expect(nodeOf(m.root, d.id).textContent).toContain("Routing change failed");
  await w.click(nodeOf(m.root, d.id));
  const report = () => pane(m.root).textContent;
  expect(report()).toContain("Check the config file on work laptop");
  read = 503;
  await w.emit("devices.changed");
  expect(m.text()).not.toContain("Routing change failed");
  read = 200;
  for (const state of ["rejected", "incompatible", "applying", "applied"] as const) {
    w.state.devices = home({ ...d, status: { ...status, routing_current: true, routing_state: state } });
    await w.emit("devices.changed");
    expect(report()).toContain(
      {
        rejected: "Routing change rejected",
        incompatible: "Check pluxy versions",
        applying: "Applying home routing",
        applied: "Home routing applied",
      }[state],
    );
  }
  expect(nodeOf(m.root, d.id).textContent).not.toContain("Routing");
  w.state.devices = home({
    ...d,
    status: { ...status, current: false, routing_current: true, routing_state: "applied" },
  });
  await w.emit("devices.changed");
  expect(report()).not.toContain("Home routing applied");
});

test("the failure filter includes healthy and faulty computers and keeps their request links", async () => {
  const d = { ...laptop, limited_to: [] };
  const w = world({
    devices: home(d, offlineBox),
    traffic: dayOf(
      trafficOf({ uses: [{ requests: 30, failed: 1 }] }),
      trafficOf({ computer: offlineBox.id, uses: [{ requests: 30, failed: 2 }] }),
    ),
    hash: `#/devices/${d.id}?show=failed`,
  });
  const m = await w.mount();
  expect(m.text()).toContain("Needs attention 1");
  expect(m.text()).toContain("Computers with failures 2");
  const rows = () => all(m.root, "button").filter((b) => attr(b, "class") === "dlist-row");
  expect(rows().map((r) => r.textContent)).toEqual([
    expect.stringContaining("1 failed"),
    expect.stringContaining("2 failed"),
  ]);
  expect(rows()[0]?.textContent).toContain("Gets no accounts");
  expect(requestLinks(m.root).map((a) => attr(a, "href"))).toContain(
    `#/requests?failed=1&device=${d.id}&since=${encodeURIComponent(EARLIER)}`,
  );
  w.state.devices = home(laptop, offlineBox);
  await w.emit("devices.changed");
  expect(m.text()).toContain("Needs attention 0");
  expect(m.text()).toContain("Computers with failures 2");
});

test("a sibling's chart starts at the time home sent even when local history differs", async () => {
  const start = new Date(Date.now() - 2 * 3600000);
  const w = world({
    devices: standalone(),
    link: linked,
    traffic: dayOf(),
    siblings: told({
      since: start.toISOString(),
      hours: 3,
      computers: [{ ...attic, traffic: { ...attic.traffic, hourly: [0, 0, 7] } }],
    }),
  });
  const m = await w.mount();
  await w.click(nodeOf(m.root, attic.id));
  expect(pane(m.root).textContent).toContain(clockText(start, Date.now()));
  expect(m.text()).not.toContain("24 h");
});

test("a saved failure filter with a removed computer and no history can be cleared", async () => {
  const w = world({ devices: home(laptop), hash: "#/devices/gone?show=failed" });
  const m = await w.mount();
  expect(parts(m.root, "detail")).toEqual([]);
  expect(m.text()).toContain("Computers with failures —");
  expect(m.text()).toContain("Request history unavailable");
  await w.click(button(m.root, "Show all"));
  expect(location.hash).toBe("#/devices?view=list");
  expect(buttonWith(m.root, "work laptop")).toBeDefined();
});

test("Sharing compares reports across accounts and opens the chosen account without more reads", async () => {
  const design = { ...codexAccount, id: "second", label: "Design" };
  const accounts = [codexAccount, design];
  const reports = accounts.map(({ id, extension }) => ({
    id,
    extension,
    name: id,
    source: "home",
    state: "ok",
    quota_only: false,
  }));
  const status = { accounts: reports, packages: [], reported_at: EARLIER };
  const w = world({
    hash: "#/devices?view=sharing",
    accounts,
    devices: {
      ...home(
        deviceN(1, { status, limited_to: [codexAccount.id] }),
        deviceN(2, { status, limited_to: ["second"] }),
        deviceN(3, { status, online: false }),
        deviceN(4, { status: { ...status, more_accounts: 1 } }),
      ),
      accounts: accounts.map(({ id }) => ({ id, lent: true })),
    },
  });
  const m = await w.mount();
  const reads = w.calls.length;
  await w.click(button(m.root, "Compare accounts"));
  expect(w.calls).toHaveLength(reads);
  const row = (label: string) => {
    const found = all(m.root, "button").find((b) => b.textContent.startsWith(label));
    if (!found) throw new Error("missing account");
    return found;
  };
  expect(row("Work Codex").textContent).toContain("Reported ready 1 box-01");
  expect(row("Design").textContent).toContain("Reported ready 1 box-02");
  expect(row("Design").textContent).toContain("To check 2 box-04, box-03");
  expect(row("Design").textContent).not.toContain("box-01");
  accounts[1] = { ...design, quota_only: true };
  await w.emit("account.changed");
  expect(row("Design").textContent).toContain("Quota only");
  expect(row("Design").textContent).toContain("Reported ready 0");
  await w.click(row("Design"));
  expect(all(m.root, "a").map((a) => attr(a, "href"))).toContain("#/accounts/second");
  expect(m.text()).toContain("Reported ready 0");
  expect(w.calls.filter((c) => c.path === "/devices")).toHaveLength(1);
});

test("Sharing distinguishes a ready report from a previous connection, a partial report and a different account", async () => {
  const fromHome = {
    id: codexAccount.id,
    source: "home",
    name: "Work Codex",
    extension: codexAccount.extension,
    state: "ok",
    quota_only: false,
  };
  const status = { accounts: [fromHome], packages: [], reported_at: EARLIER };
  const w = world({
    hash: "#/devices?view=sharing",
    accounts: [{ ...codexAccount, only_for: ["codex"] }],
    devices: home(
      deviceN(1, { status }),
      deviceN(2, { status, since: LATER }),
      deviceN(3, { status, online: false }),
      deviceN(4, { status: { ...status, accounts: [], more_accounts: 2 } }),
      deviceN(5, { status: { ...status, accounts: [{ ...fromHome, source: "login" }] } }),
      deviceN(6, { status, held_back: { accounts: 1 } }),
      deviceN(7, {
        status: { ...status, current: true, reported_at: LATER },
        since: LATER,
        missing_providers: ["pluxy/codex"],
        missing_reported_at: EARLIER,
      }),
      deviceN(8, { status, limited_to: ["other"] }),
      deviceN(9, { status, limited_to: [] }),
      deviceN(10, { status: { ...status, accounts: [{ ...fromHome, disabled: true }] } }),
      deviceN(11, { status: { ...status, accounts: [{ ...fromHome, extension: "pluxy/claude" }] } }),
      deviceN(12),
      deviceN(13, {
        status: { ...status, accounts: [{ ...fromHome, id: "mine", home_account_id: codexAccount.id }] },
      }),
      deviceN(14, { status: { ...status, accounts: [{ ...fromHome, home_account_id: "other" }] } }),
    ),
  });
  const m = await w.mount();
  expect(m.text()).toContain("12 of 14 set to receive it");
  const row = (id: string) => all(m.root, "button").find((b) => b.textContent.includes(id))?.textContent;
  expect(row("box-02")).toContain("Before reconnect");
  expect(row("box-03")).toContain("Before disconnect");
  expect(row("box-04")).toContain("Partial report");
  expect(row("box-05")).toContain("No report for this account");
  expect(row("box-06")).toContain("Update pluxy");
  expect(row("box-07")).toContain("Provider unavailable");
  expect(row("box-07")).toContain("Before reconnect");
  expect(row("box-08")).toContain("Not selected");
  expect(row("box-09")).toContain("No accounts");
  expect(row("box-10")).toContain("Turned off");
  expect(row("box-11")).toContain("No report for this account");
  expect(row("box-12")).toContain("No report yet");
  expect(row("box-14")).toContain("No report for this account");
  await change(radio(m.root, "ready"));
  expect(m.text().match(/box-\d+/g)).toEqual(["box-01", "box-13"]);
  expect(location.hash).toBe("#/devices?view=sharing");
  expect(w.calls.filter((c) => c.path === "/devices")).toHaveLength(1);
});

test("Sharing opens usage for both the selected account and computer while the account is available", async () => {
  const accounts = [{ ...codexAccount, id: "work+studio", label: "Studio" }, codexAccount];
  const w = world({
    hash: "#/devices?view=sharing",
    accounts,
    devices: home(laptop),
    traffic: dayOf(),
  });
  const m = await w.mount();
  const row = all(m.root, "button").find((b) => attr(b, "data-computer") === laptop.id);
  if (!row) throw new Error("missing computer");
  await w.click(row);
  const usage = () => all(pane(m.root), "a").find((a) => a.textContent.includes("Usage for Studio"));
  const link = usage();
  if (!link) throw new Error("missing account usage link");
  expect(attr(link, "href")).toBe(`#/usage?account=work%2Bstudio&device=${laptop.id}`);
  accounts.shift();
  await w.emit("account.changed");
  expect(usage()).toBeUndefined();
});

test("a provider can open Sharing for an account even when the computer has sent no requests", async () => {
  const spare = { ...codexAccount, id: "spare", label: "Other" };
  const accounts = [codexAccount, spare];
  const w = world({
    devices: {
      ...home({ ...laptop, limited_to: [spare.id] }),
      accounts: [codexAccount, spare].map(({ id }) => ({ id, lent: true })),
    },
    accounts,
    traffic: dayOf(),
  });
  const m = await w.mount();
  await w.click(nodeOf(m.root, "provider:pluxy/codex"));
  expect(pane(m.root).textContent).toContain("Requests by computer");
  expect(pane(m.root).textContent).not.toContain(laptop.name);
  const other = all(pane(m.root), "li").find((li) => li.textContent.includes("Other"));
  if (!other) throw new Error("Missing second account");
  await w.click(button(other, "View sharing"));
  expect(location.hash).toBe("#/devices?view=sharing");
  expect(m.text()).toContain("1 of 1 set to receive it");
  expect(m.text()).toContain(laptop.name);
  expect(all(m.root, "a").map((a) => attr(a, "href"))).toContain("#/accounts/spare");

  accounts.pop();
  await w.emit("account.changed");
  expect(m.text()).toContain("The selected account is no longer available.");
  expect(m.text()).not.toContain("Open account");
  expect(m.text()).not.toContain("set to receive it");
  accounts.push(spare);
  await w.emit("account.changed");
  expect(all(m.root, "a").map((a) => attr(a, "href"))).toContain("#/accounts/spare");
});

test("Sharing keeps an unavailable account's selection separate from old reports and hides the reason in private", async () => {
  const why = "Sign in as somebody@example.com";
  const device = {
    ...laptop,
    group: "Private group",
    status: {
      reported_at: EARLIER,
      accounts: [
        {
          id: codexAccount.id,
          extension: codexAccount.extension,
          name: "Account",
          source: "home",
          state: "ok",
          quota_only: false,
        },
      ],
      packages: [],
    },
  };
  let status = 200;
  let accountStatus = 200;
  const w = world({
    hash: "#/devices?view=sharing",
    accounts: [codexAccount],
    devices: { ...home(device), accounts: [{ id: codexAccount.id, lent: false, why }] },
    devicesRead: async () => status,
    accountsRead: () => accountStatus,
  });
  const m = await w.mountTree(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <DevicesPage />
    </PrivacyContext.Provider>,
  );
  expect(m.text()).toContain("1 of 1 set to receive it");
  expect(m.text()).toContain("Not shared");
  expect(m.text()).toContain("Reported ready 0");
  for (const name of [why, device.group, device.name, codexAccount.label])
    if (name) expect(m.text()).not.toContain(name);
  w.state.devices = home(device);
  await w.emit("devices.changed");
  expect(m.text()).toContain("Reported ready 1");
  accountStatus = 503;
  await w.emit("account.changed");
  expect(m.text()).toContain("Reported ready 0");
  expect(m.text()).toContain("Previously · Ready");
  expect(m.text()).toContain("Online");
  status = 503;
  await w.emit("devices.changed");
  expect(m.text()).toContain("Unknown");
  accountStatus = 200;
  await w.emit("account.changed");
  expect(m.text()).toContain("Reported ready 0");
  expect(m.text()).toContain("Showing the last known choices and reports.");
  expect(m.text()).not.toContain("Online");
  expect(m.text()).toContain("Unknown");
  status = 200;
  await w.emit("devices.changed");
  expect(m.text()).toContain("Online");
  expect(m.text()).toContain("Reported ready 1");
});

test("Sharing includes turned-off accounts and flags a missing home decision", async () => {
  const w = world({
    devices: home(laptop),
    accounts: [{ ...codexAccount, disabled: true }],
    hash: "#/devices?view=sharing",
  });
  const m = await w.mount();
  expect(m.text()).toContain("Sharing is paused while this account is turned off.");
  expect(m.text()).toContain("To check 1");
  const unknown = world({
    devices: { ...home(laptop), accounts: [] },
    accounts: [codexAccount],
    hash: "#/devices?view=sharing",
  });
  const next = await unknown.mount();
  expect(next.text()).toContain("Your home hasn’t reported whether it can share this account.");
  expect(next.text()).toContain("To check 1");
});

test("Sharing follows quota-only changes without losing disabled, stale or problem reports", async () => {
  const accounts = [codexAccount];
  const fromHome = {
    id: codexAccount.id,
    source: "home",
    name: "Work Codex",
    extension: codexAccount.extension,
    state: "ok",
    quota_only: true,
  };
  const status = { accounts: [fromHome], packages: [], reported_at: EARLIER };
  const w = world({
    hash: "#/devices?view=sharing",
    accounts,
    devices: home(
      deviceN(1, { status: { ...status, accounts: [{ ...fromHome, quota_only: false }] } }),
      deviceN(2, { status: { ...status, accounts: [{ ...fromHome, disabled: true }] } }),
      deviceN(3, { status, online: false }),
      deviceN(4, { status: { ...status, accounts: [{ ...fromHome, state: "needs_login" }] } }),
      deviceN(5, { status, missing_providers: ["pluxy/codex"] }),
      deviceN(6, { status: { ...status, more_accounts: 2 } }),
      deviceN(7, { status: { ...status, accounts: [{ ...fromHome, quota_only: undefined }] } }),
      deviceN(8, { status: { ...status, current: false } }),
    ),
  });
  const m = await w.mount();
  const row = (name: string) => buttonWith(m.root, name).textContent;
  expect(m.text()).toContain("Reported ready 1");
  accounts[0] = { ...codexAccount, quota_only: true };
  await w.emit("account.changed");
  expect(m.text()).toContain("Reported ready 0");
  expect(row("box-01")).toContain("Previously · Ready");
  expect(row("box-02")).toContain("Turned off");
  expect(row("box-03")).toContain("Before disconnect");
  expect(row("box-03")).toContain("Quota only");
  expect(row("box-04")).toContain("Needs sign-in");
  expect(row("box-05")).toContain("Provider unavailable");
  expect(row("box-06")).toContain("Partial report");
  expect(row("box-07")).toContain("Health OK");
  expect(row("box-08")).toContain("Before reconnect");
  expect(row("box-08")).toContain("Quota only");
  await w.click(buttonWith(m.root, "box-03"));
  const report = () => all(pane(m.root), "li").find((li) => attr(li, "class") === "device-report-row");
  expect(report()?.textContent).toContain("Quota only");
  accounts[0] = codexAccount;
  await w.emit("account.changed");
  expect(m.text()).toContain("Reported ready 1");
  expect(row("box-01")).toContain("Ready");
  expect(report()?.textContent).toContain("Quota only");
  expect(row("box-03")).toContain("Quota only");
  expect(row("box-07")).toContain("Health OK");
});

test("when the home stops answering, Devices stops claiming that computers are online", async () => {
  let read = 200;
  const w = world({
    devices: {
      ...home(laptop, { ...laptop, id: "e".repeat(32), name: "office" }),
      linking: { open: true, until: LATER },
    },
    devicesRead: async () => read,
  });
  const m = await w.mount();
  expect(m.text()).toContain("3 of 3 computers online");
  expect(m.text()).toContain("Taking link requests");
  read = 503;
  await w.emit("devices.changed");
  expect(m.text()).not.toContain("3 of 3 computers online");
  expect(nodeOf(m.root, laptop.id).textContent).not.toContain("Online");
  expect(m.text()).not.toContain("Taking link requests");
  expect(m.text()).toContain("Connection status unavailable");
  expect(nodeOf(m.root, "here").textContent).toContain("Unknown");
  await change(radio(m.root, "list"));
  expect(buttonWith(m.root, "work laptop").textContent).toContain("Unknown");
  expect(m.text()).not.toContain("Online 0");
  await w.click(buttonWith(m.root, "work laptop"));
  const details = () => pane(m.root).textContent;
  expect(details()).toContain("Unknown");
  expect(details()).not.toContain("Wake work laptop");
  expect(details()).not.toContain("Unlink");
  read = 200;
  await w.emit("devices.changed");
  expect(details()).toContain("Online");
  expect(details()).toContain("Unlink");
  expect(m.text()).toContain("3 of 3 computers online");
  expect(m.text()).toContain("Taking link requests");
});

test("a failed refresh keeps request history filtered and pauses an access edit until recovery", async () => {
  let read = 200;
  const w = world({
    devices: home(laptop, offlineBox),
    devicesRead: async () => read,
    traffic: dayOf(
      trafficOf({ uses: [{ requests: 30, failed: 1 }] }),
      trafficOf({ computer: offlineBox.id }),
    ),
    accounts: [codexAccount],
    hash: `#/devices/${laptop.id}?show=failed`,
  });
  const m = await w.mount();
  await change(ticks(pane(m.root))[0], false);
  const save = () => button(pane(m.root), "Save access");
  expect(save().disabled).toBeFalsy();
  read = 503;
  await w.emit("devices.changed");
  expect(save().disabled).toBeTruthy();
  expect(m.text()).toContain("1 failed");
  expect(m.text()).not.toContain(offlineBox.name);
  read = 200;
  await w.emit("devices.changed");
  expect(save().disabled).toBeFalsy();
  expect(ticks(pane(m.root))[0]?.checked).toBe(false);
  expect(w.calls.some((c) => c.method === "PATCH")).toBe(false);
});
