import { expect, test } from "bun:test";
import type { ComputerTraffic, Device, DevicesReply, LinkStatus } from "../kit/api";
import {
  busiest,
  type Computer,
  devicesAddress,
  devicesHash,
  failures,
  joinedTo,
  machineKind,
  mapShape,
  networkOf,
  olderThan,
  passes,
  problemOf,
  shownNames,
  toolsOf,
  withRunning,
} from "../kit/pages/computers";
import { nextSpot } from "../kit/pages/devicesMap";
import { updateState } from "../kit/pages/deviceUpdates";
import { privacyMasks } from "../kit/privacy";

const link: LinkStatus = { state: "none", core_id: "c", name: "server" };
const reply = (devices: Device[]): DevicesReply => ({
  linking: { open: false },
  devices,
  requests: [],
  accounts: [],
  addresses: [],
  reachable: true,
});
const device = (id: string, more: Partial<Device> = {}): Device => ({
  id,
  name: id,
  match: "a-b-c",
  linked_at: "2026-12-01T00:00:00Z",
  online: true,
  ...more,
});
const traffic = (computer: string, uses: Record<string, number>): ComputerTraffic => ({
  computer,
  requests: Object.values(uses).reduce((a, b) => a + b, 0),
  hourly: [],
  uses: Object.entries(uses).map(([provider, requests]) => ({ provider, requests })),
  running: [],
});
const computer = (id: string, uses: Record<string, number>, more: Partial<Computer> = {}): Computer => ({
  id,
  name: id,
  shown: id,
  isHome: false,
  here: false,
  state: "online",
  outdated: false,
  traffic: traffic(id, uses),
  ...more,
});

test("hidden names that look the same get the start of the computer's ID, and shown names never do", () => {
  const computers = [
    { id: "here", name: "Marions-Phone" },
    { id: "a1b2c3d4e5", name: "Marions-iPhone" },
    { id: "0f1e2d3c4b", name: "Marions-Gramophone" },
    { id: "99887766aa", name: "studio" },
  ];
  expect([...shownNames(computers, privacyMasks(true)).values()]).toEqual([
    "Ma***ne",
    "Ma***ne · a1b2c3",
    "Ma***ne · 0f1e2d",
    "s***o",
  ]);
  expect([...shownNames(computers, privacyMasks(false)).values()]).toEqual(computers.map((c) => c.name));
});

test("your home comes first, then the computers that are online, by name with numbers in order", () => {
  const n = networkOf({
    link,
    version: "1.2.0",
    devices: reply([
      device("box-10"),
      device("attic", { online: false, last_seen: "2026-12-02T00:00:00Z" }),
      device("box-2", { version: "1.1.9" }),
      device("new", { online: false }),
    ]),
  });
  expect(n.computers.map((c) => [c.name, c.state, c.isHome, c.outdated])).toEqual([
    ["server", "online", true, false],
    ["box-2", "online", false, true],
    ["box-10", "online", false, false],
    ["attic", "offline", false, false],
    ["new", "never", false, false],
  ]);
});

test("a pluxy with no linked computer is not called a home", () => {
  expect(networkOf({ link, devices: reply([]) }).computers.map((c) => c.isHome)).toEqual([false]);
});

test("only a released version older than your home's counts as old", () => {
  expect(olderThan("1.9.0", "1.10.0")).toBe(true);
  expect(olderThan("1.10.0", "1.10.0")).toBe(false);
  expect(olderThan("2.0.0", "1.10.0")).toBe(false);
  expect(olderThan("dev", "1.10.0")).toBe(false);
  expect(olderThan("1.0.0", undefined)).toBe(false);
});

const drawn = (rows: Computer[], width: number, providers = ["x", "y"]) =>
  mapShape({ rows, providers, width, heights: rows.map(() => 76) });
const middleOf = (shape: ReturnType<typeof drawn>, i: number) => (shape.computers[i]?.y ?? 0) + 38;

test("your home anchors the centre of a wide map and comes first on smaller screens", () => {
  for (const width of [334, 700, 1108])
    for (const count of [3, 5, 9]) {
      const rows = Array.from({ length: count }, (_, i) => computer(`c${i}`, { x: i + 1 }));
      const shape = drawn(rows, width);
      const others = rows.slice(1).map((_, i) => middleOf(shape, i + 1));
      expect(others.filter((y) => y < middleOf(shape, 0)).length).toBe(width === 1108 ? (count - 1) / 2 : 0);
      expect(shape.cables.map((c) => c.computer)).toEqual(rows.slice(1).map((_, i) => i + 1));
      const inside = [...shape.computers, ...shape.providers].every(
        (at) => at.x >= 0 && at.x + at.width <= width,
      );
      expect(inside).toBe(true);
    }
});

test("the add action and folded computers do not get a home link of their own", () => {
  const shape = mapShape({
    rows: [{}, {}, { traffic: traffic("others", { x: 3 }) }, {}],
    computerCount: 2,
    providers: ["x"],
    width: 334,
    heights: [],
  });
  expect(shape.cables.map((c) => c.computer)).toEqual([1]);
  expect(shape.providers[0]?.y).toBeLessThan(shape.computers[1]?.y ?? 0);
  expect(shape.flows.map((f) => [f.computer, f.requests])).toEqual([[2, 3]]);
});

test("no two computers on the map cover each other", () => {
  const rows = Array.from({ length: 8 }, (_, i) => computer(`c${i}`, {}));
  for (const width of [334, 700]) {
    const tops = drawn(rows, width)
      .computers.map((c) => c.y)
      .sort((a, b) => a - b);
    for (const [i, y] of tops.slice(1).entries()) expect(y - (tops[i] ?? 0)).toBeGreaterThanOrEqual(76);
  }
});

test("a line is thicker the more requests went along it", () => {
  const shape = drawn(
    [computer("home", { x: 5 }), computer("a", { x: 90, y: 30 }), computer("b", { x: 1 })],
    1108,
  );
  const width = (at: number, provider: string) =>
    shape.flows.find((f) => f.computer === at && f.provider === provider)?.width ?? 0;
  expect(width(1, "x")).toBeCloseTo(width(1, "y") * 3, 0);
  expect(width(2, "x")).toBeGreaterThan(0);
  expect(width(2, "x")).toBeLessThan(width(1, "y"));
});

test("a quiet computer is still joined to the services it may use, and only to those", () => {
  const nodes = ["x", "y", "z"].map((id) => ({
    id,
    accounts: [{ id: `acc-${id}`, name: id, extension: id, lent: id !== "z" }],
    disabled: [],
  }));
  const to = (more: Partial<Computer>) => joinedTo(computer("a", {}, more), nodes);
  expect(to({ device: device("a") })).toEqual(["x", "y"]);
  expect(to({ device: device("a", { limited_to: ["acc-y"] }) })).toEqual(["y"]);
  expect(to({ device: device("a"), problem: { kind: "missing", providers: ["x"] } })).toEqual(["y"]);
  expect(to({ here: true })).toEqual(["x", "y", "z"]);
  expect(to({ device: device("a"), state: "offline" })).toEqual([]);
  const shape = mapShape({
    rows: [{}, { joined: ["x", "y"], traffic: traffic("a", { x: 1 }) }],
    providers: ["x", "y"],
    width: 1108,
    heights: [],
  });
  expect(shape.joins.map((j) => [j.computer, j.provider])).toEqual([[1, "y"]]);
});

test("a machine looks like what its name says, and otherwise like most of its system", () => {
  const kinds = { "Marions-MacBook-Pro": "laptop", "work-laptop": "laptop", "office-pc": "desktop" };
  const servers = {
    "attic-nas": "server",
    "hetzner-vps": "server",
    "build-server-2": "server",
    pi: "server",
  };
  for (const [name, kind] of Object.entries({ ...kinds, ...servers }))
    expect(machineKind({ name })).toBe(kind as "laptop");
  expect(machineKind({ name: "anna", os: "macOS" })).toBe("laptop");
  expect(machineKind({ name: "pine", os: "Linux" })).toBe("desktop");
});

test("the map keeps your home, the open computer, those with a problem and then the busiest", () => {
  const many = Array.from({ length: 12 }, (_, i) => computer(`c${i}`, { x: i }));
  many[0] = computer("c0", {}, { isHome: true, here: true });
  many[1] = computer("c1", {}, { problem: { kind: "noAccounts" } });
  const { shown, rest } = busiest(many, "c2");
  expect(shown.map((c) => c.id)).toEqual(["c0", "c1", "c2", "c8", "c9", "c10", "c11"]);
  expect(rest.length).toBe(5);
  expect(busiest(many.slice(0, 8)).rest).toEqual([]);
});

test("quiet computers needing help and live requests stay on a busy map", () => {
  const n = networkOf({
    link,
    devices: reply([
      device("away", { online: false, last_seen: "2026-12-02T00:00:00Z" }),
      device("old", { version: "1.0.0", update: { allowed: true, state: "ready", latest: "1.1.0" } }),
      device("busy"),
      device("failed"),
      ...Array.from({ length: 8 }, (_, i) => device(`box${i}`)),
    ]),
    traffic: {
      hours: 24,
      since: "2026-12-01T00:00:00Z",
      computers: [
        ...Array.from({ length: 8 }, (_, i) => traffic(`box${i}`, { x: 100 })),
        { ...traffic("busy", {}), running: [{ id: "r", started_at: "2026-12-01T23:59:00Z" }] },
        { ...traffic("failed", { x: 1 }), uses: [{ provider: "x", requests: 1, failed: 1 }] },
      ],
    },
  });
  const shown = busiest(n.computers).shown.map((c) => c.id);
  expect(shown.slice(0, 3)).toEqual(["here", "old", "away"]);
  expect(shown).toEqual(expect.arrayContaining(["busy", "failed"]));
  const pinned = busiest(n.computers, "box6", "box7").shown.map((c) => c.id);
  expect(pinned).toEqual(expect.arrayContaining(["here", "box6", "box7"]));
  expect(n.computers.filter((c) => passes(c, "attention")).map((c) => c.id)).toEqual(["old"]);
});

test("the tools of a computer add up over its accounts, busiest first", () => {
  const uses = [
    { label: "Codex", provider: "x", requests: 2 },
    { label: "Claude Code", provider: "y", requests: 5 },
    { label: "Codex", provider: "y", requests: 9, failed: 2 },
  ];
  const running = [{ id: "r", started_at: "", label: "Claude Code", provider: "y" }];
  expect(toolsOf({ traffic: { ...traffic("a", {}), uses, running } })).toEqual([
    { label: "Codex", requests: 11, failed: 2, running: 0, providers: ["x", "y"] },
    { label: "Claude Code", requests: 5, failed: 0, running: 1, providers: ["y"] },
  ]);
});

test("what runs on one computer replaces only that computer's requests", () => {
  const day = { since: "", hours: 24, computers: [traffic("", {}), traffic("a", {})] };
  const now = withRunning(day, { computer: "a", running: [{ id: "r", started_at: "" }] });
  expect(now.computers.map((c) => c.running.length)).toEqual([0, 1]);
});

test("the list finds a group by name", () => {
  const c = computer("box", {}, { device: device("box", { group: "Build servers" }) });
  expect(passes(c, "all", "  BUILD ")).toBe(true);
  expect(passes(c, "all", "laptops")).toBe(false);
  const hidden = privacyMasks(true);
  const masked = { ...c, shown: hidden.id(c.name) };
  expect(passes(masked, "all", "Build", hidden)).toBe(false);
  expect(passes(masked, "all", "box", hidden)).toBe(false);
  expect(passes(masked, "all", "Bu***rs", hidden)).toBe(true);
});

test("filters find what is offline and what needs a look", () => {
  const off = computer("attic", {}, { state: "offline" });
  const old = computer("desk", {}, { outdated: true, version: "1.4.0" });
  const unknown = computer("work", {}, { state: "unknown" });
  const connecting = computer("laptop", {}, { state: "connecting" });
  const never = computer("new", {}, { state: "never" });
  const computers = [off, old, unknown, connecting, never];
  expect(computers.filter((c) => passes(c, "offline"))).toEqual([off]);
  expect(computers.filter((c) => passes(c, "unknown"))).toEqual([unknown]);
  expect(computers.filter((c) => passes(c, "connecting"))).toEqual([connecting]);
  expect(computers.filter((c) => passes(c, "never"))).toEqual([never]);
  expect([off, old].filter((c) => passes(c, "attention"))).toEqual([old]);
  expect(computers.filter((c) => passes(c, "old"))).toEqual([old]);
  expect(computers.filter((c) => passes(c, "all", " 1.4 "))).toEqual([old]);
  expect([off, old].filter((c) => passes(c, "all", " ATT"))).toEqual([off]);
});

test("the address holds the open computer and the filter, also from the old Settings address", () => {
  const at = { view: "map", pick: "provider:pluxy/codex", filter: "offline", find: "a b" } as const;
  expect(devicesAddress(devicesHash(at))).toEqual({ ...at, find: "" });
  expect(devicesHash({ view: "list", find: "a b" })).toBe("#/devices?view=list");
  expect(devicesHash({ filter: "all", find: "" })).toBe("#/devices");
  expect(devicesAddress("#/settings/devices")).toEqual({
    view: "map",
    pick: undefined,
    filter: "all",
    find: "",
  });
  expect(devicesAddress("#/devices?show=offline").view).toBe("list");
  expect(devicesAddress("#/devices?find=desk")).toMatchObject({ view: "list", find: "desk" });
  expect(devicesAddress(devicesHash({ view: "list" })).view).toBe("list");
  expect(devicesAddress("#/devices?show=nonsense").filter).toBe("all");
});

test("arrow keys move up and down among the computers as they stand, and across to the nearest service", () => {
  const spots = [
    { id: "home", side: 0 as const, y: 100 },
    { id: "laptop", side: 0 as const, y: 10 },
    { id: "attic", side: 0 as const, y: 200 },
    { id: "provider:x", side: 1 as const, y: 20 },
    { id: "provider:y", side: 1 as const, y: 190 },
  ];
  expect(nextSpot(spots, "home", "ArrowUp")).toBe("laptop");
  expect(nextSpot(spots, "home", "ArrowDown")).toBe("attic");
  expect(nextSpot(spots, "attic", "ArrowRight")).toBe("provider:y");
  expect(nextSpot(spots, "provider:x", "ArrowLeft")).toBe("laptop");
  expect(nextSpot(spots, "home", "Home")).toBe("laptop");
  expect(nextSpot(spots, "laptop", "ArrowUp")).toBeUndefined();
  expect(nextSpot(spots, "home", "x")).toBeUndefined();
});

test("only older computers that are online, ready and willing can update from home", () => {
  const state = (state: string, allowed = true, online = true, version = "1.0.0") =>
    updateState(
      computer(
        "d",
        {},
        { version, device: device("d", { online, version, update: { allowed, state, latest: "1.2.0" } }) },
      ),
    );
  expect(state("ready")).toBe("ready");
  expect(state("ready", false)).toBe("disabled");
  expect(state("ready", true, false)).toBe("offline");
  expect(state("ready", true, true, "1.2.0")).toBeUndefined();
  expect(state("ready", true, true, "dev")).toBeUndefined();
  expect(state("installing")).toBe("working");
  expect(state("refused")).toBe("refused");
  expect(state("restored")).toBe("restored");
  expect(state("unknown")).toBe("local");
  expect(updateState(computer("sibling", {}, { outdated: true }))).toBeUndefined();
  expect(updateState(computer("older", {}, { outdated: true, device: device("older") }))).toBe("local");
});

test("an account waiting for its limit is no fault of the computer that borrows it; one signed out is", () => {
  const status = (state: string) => ({
    reported_at: "",
    accounts: [{ id: "a", name: "a", source: "home", state }],
    packages: [],
  });
  for (const state of ["ok", "exhausted", "cooling"])
    expect(problemOf(device("d", { status: status(state) }))).toBeUndefined();
  expect(problemOf(device("d", { status: status("needs_login") }))).toEqual({
    kind: "health",
    count: 1,
    area: "account",
  });
});

test("device attention distinguishes last report faults from past request failures", () => {
  const status = {
    reported_at: "",
    accounts: [],
    packages: [],
    tools: [{ id: "codex", name: "Codex", state: "needs-update" }],
  };
  const day = {
    ...traffic("d", {}),
    uses: [
      { requests: 3, failed: 2 },
      { requests: 1, failed: 1 },
    ],
  };
  for (const d of [device("d"), device("d", { status }), device("d", { status, online: false })]) {
    const n = networkOf({
      link,
      devices: reply([d]),
      traffic: { since: d.linked_at, hours: 24, computers: [{ ...day, requests: 4 }] },
    });
    expect(n.computers.filter((c) => passes(c, "failed")).map(failures)).toEqual([3]);
    expect(n.computers.filter((c) => passes(c, "attention")).map((c) => c.id)).toEqual(
      d.online && d.status ? ["d"] : [],
    );
  }
});
