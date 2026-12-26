import { expect, test } from "bun:test";
import type { ComputerTraffic, Device, DevicesReply, LinkStatus } from "../kit/api";
import {
  busiest,
  type Computer,
  devicesAddress,
  devicesHash,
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

test("a line's width is in proportion to its requests, and the widest fits the row it leaves", () => {
  const shape = mapShape(
    [computer("a", { x: 400, y: 100 }), computer("b", { x: 100 }), computer("c", { y: 1 })],
    ["x", "y"],
    1000,
  );
  const width = (i: number, provider: string) =>
    shape.flows.find((f) => f.computer === i && f.provider === provider)?.width ?? 0;
  expect(width(0, "x") / width(1, "x")).toBeCloseTo(4, 1);
  expect(width(0, "y")).toBeCloseTo(width(1, "x"), 1);
  expect(width(0, "x") + width(0, "y")).toBeLessThan(shape.row);
  expect(width(2, "y")).toBeGreaterThanOrEqual(1.5);
  for (const p of shape.providers) expect(p.y + p.height).toBeLessThanOrEqual(shape.height);
});

test("a narrow map leaves room for the lines between the computers and the providers", () => {
  const shape = mapShape([computer("a", { x: 1 })], ["x"], 330);
  expect(shape.size).toBe("narrow");
  expect(shape.computerWidth + shape.providerWidth).toBeLessThan(330 - 50);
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
});

test("filters find what is offline and what needs a look", () => {
  const off = computer("attic", {}, { state: "offline" });
  const old = computer("desk", {}, { outdated: true });
  expect([off, old].filter((c) => passes(c, "offline"))).toEqual([off]);
  expect([off, old].filter((c) => passes(c, "attention"))).toEqual([old]);
  expect([off, old].filter((c) => passes(c, "all", " ATT"))).toEqual([off]);
});

test("the address holds the open computer and the filter, also from the old Settings address", () => {
  const at = { pick: "provider:pluxy/codex", filter: "offline" as const, find: "a b" };
  expect(devicesAddress(devicesHash(at))).toEqual(at);
  expect(devicesHash({ filter: "all", find: "" })).toBe("#/devices");
  expect(devicesAddress("#/settings/devices")).toEqual({ pick: undefined, filter: "all", find: "" });
  expect(devicesAddress("#/devices?show=nonsense").filter).toBe("all");
});

test("arrow keys move down a side and across to the nearest on the other", () => {
  const spots = [
    { id: "a", side: 0 as const, y: 10 },
    { id: "b", side: 0 as const, y: 90 },
    { id: "x", side: 1 as const, y: 20 },
    { id: "y", side: 1 as const, y: 80 },
  ];
  expect(nextSpot(spots, "a", "ArrowDown")).toBe("b");
  expect(nextSpot(spots, "b", "ArrowDown")).toBeUndefined();
  expect(nextSpot(spots, "b", "ArrowRight")).toBe("y");
  expect(nextSpot(spots, "x", "ArrowLeft")).toBe("a");
  expect(nextSpot(spots, "b", "Home")).toBe("a");
  expect(nextSpot(spots, "a", "x")).toBeUndefined();
});

test("only older computers that are online, ready and willing join Update all", () => {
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
  expect(problemOf(device("d"), day)).toEqual({ kind: "failures", count: 3 });
  expect(problemOf(device("d", { status }), day)).toEqual({ kind: "health", count: 1 });
  expect(problemOf(device("d", { status, online: false }), day)).toBeUndefined();
});
