import type { Account } from "../api/accounts";
import type {
  ComputerRequest,
  ComputersRunning,
  ComputersTraffic,
  ComputerTraffic,
  Device,
  DevicesReply,
  HomeComputer,
  HomeComputers,
  LinkStatus,
  MissingProvider,
} from "../api/devices";
import type { UsageGroup } from "../api/usage";
import { providerName } from "../parts/account";
import { type Privacy, privacyMasks } from "../privacy";
import { deviceState, homeName, isHome, type LentRow, lentRows, osName } from "./devices.helpers";

export const HERE = "here";
export const HOME = "home";
export const MOST_ON_MAP = 8;

export type ComputerState = "online" | "offline" | "never" | "connecting" | "unknown";

export type ComputerProblem =
  | { kind: "missing"; providers: string[]; details?: MissingProvider[] }
  | { kind: "adding"; providers: string[]; details: MissingProvider[] }
  | { kind: "noAccounts" }
  | { kind: "failures"; count: number }
  | { kind: "health"; count: number };

export interface Computer {
  id: string;
  name: string;
  shown: string;
  isHome: boolean;
  here: boolean;
  state: ComputerState;
  since?: string;
  version?: string;
  os?: string;
  problem?: ComputerProblem;
  outdated: boolean;
  traffic?: ComputerTraffic;
  device?: Device;
}

export interface ProviderNode {
  id: string;
  accounts: LentRow[];
}

export interface Network {
  computers: Computer[];
  providers: ProviderNode[];
}

const release = (version: string | undefined): number[] | undefined =>
  /^v?(\d+)\.(\d+)\.(\d+)$/
    .exec(version ?? "")
    ?.slice(1)
    .map(Number);

export function olderThan(version: string | undefined, than: string | undefined): boolean {
  const [a, b] = [release(version), release(than)];
  if (!a || !b) return false;
  for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return (a[i] ?? 0) < (b[i] ?? 0);
  return false;
}

const ADDING = new Set(["queued", "installing"]);

function lacking(details: MissingProvider[]): ComputerProblem {
  const kind = details.every((p) => ADDING.has(p.state)) ? "adding" : "missing";
  return { kind, providers: details.map((p) => p.id), details };
}

const PASSES: readonly string[] = ["ok", "ready", "exhausted", "cooling"];

export function faultsOf(d: Device) {
  const s = d.status;
  return (
    (s?.accounts.filter((a) => !a.disabled && !PASSES.includes(a.state)).length ?? 0) +
    (s?.packages.filter((p) => p.error || ["crashed", "quarantined", "failed"].includes(p.state)).length ??
      0) +
    (s?.tools?.filter((t) => t.state === "needs-update").length ?? 0)
  );
}

export function problemOf(d: Device, traffic?: ComputerTraffic): ComputerProblem | undefined {
  if (d.online && d.providers?.length) return lacking(d.providers);
  if (d.missing_providers?.length) return { kind: "missing", providers: d.missing_providers };
  if (d.limited_to?.length === 0) return { kind: "noAccounts" };
  if (d.online) {
    const faults = faultsOf(d);
    if (faults) return { kind: "health", count: faults };
    const count = traffic?.uses.reduce((n, u) => n + (u.failed ?? 0), 0) ?? 0;
    if (count) return { kind: "failures", count };
  }
  return undefined;
}

export function shownNames(
  computers: readonly { id: string; name: string }[],
  p: Privacy,
): Map<string, string> {
  const shown = computers.map((c) => ({ id: c.id, name: p.id(c.name) }));
  const alike = (name: string) => shown.filter((c) => c.name === name).length > 1;
  return new Map(
    shown.map(({ id, name }) => [
      id,
      p.on && id !== HERE && id !== HOME && alike(name) ? `${name} · ${id.slice(0, 6)}` : name,
    ]),
  );
}

export const groupNames = (groups: readonly UsageGroup[] | undefined, p: Privacy): Map<string, string> =>
  shownNames(
    (groups ?? []).map((g) => ({ id: g.name, name: g.label || g.name })),
    p,
  );

type Unshown = Omit<Computer, "shown">;

function deviceComputer(
  d: Device,
  homeVersion: string | undefined,
  traffic: ComputerTraffic | undefined,
): Unshown {
  const state = deviceState(d);
  return {
    id: d.id,
    name: d.name,
    isHome: false,
    here: false,
    state,
    since: state === "online" ? d.since : state === "offline" ? d.last_seen : d.linked_at,
    version: d.version,
    os: osName(d.os),
    problem: problemOf(d, traffic),
    outdated: olderThan(d.version, homeVersion),
    traffic,
    device: d,
  };
}

function siblingComputer(c: HomeComputer, homeVersion: string | undefined, away: boolean): Unshown {
  const state = away ? "unknown" : deviceState(c);
  return {
    id: c.id,
    name: c.name,
    isHome: false,
    here: false,
    state,
    since: state === "online" ? c.since : state === "offline" ? c.last_seen : undefined,
    version: c.version,
    os: osName(c.os),
    outdated: olderThan(c.version, homeVersion),
    traffic: away ? undefined : c.traffic,
  };
}

const onlineThenName = (a: Unshown, b: Unshown) =>
  Number(b.state === "online") - Number(a.state === "online") ||
  a.name.localeCompare(b.name, undefined, { numeric: true }) ||
  a.id.localeCompare(b.id);

export interface NetworkInput {
  link: LinkStatus;
  devices: DevicesReply;
  traffic?: ComputersTraffic;
  siblings?: HomeComputers;
  accounts?: readonly Account[];
  version?: string;
}

export function networkOf(input: NetworkInput, p: Privacy = privacyMasks(false)): Network {
  const { link, devices, version } = input;
  const traffic = new Map((input.traffic?.computers ?? []).map((c) => [c.computer, c]));
  const linked = link.state === "linked";
  const here: Unshown = {
    id: HERE,
    name: link.name,
    isHome: !linked && isHome(devices),
    here: true,
    state: "online",
    version,
    os: osName(link.os),
    problem: linked && link.providers?.length ? lacking(link.providers) : undefined,
    outdated: linked && olderThan(version, link.home?.version),
    traffic: traffic.get(""),
  };
  const told = linked ? (input.siblings?.computers ?? []) : [];
  const away = link.connection !== "online" || input.siblings?.why === "away";
  const toldHome = told.find((c) => c.home);
  const others = [
    ...devices.devices.map((d) => deviceComputer(d, version, traffic.get(d.id))),
    ...told.filter((c) => !c.home).map((c) => siblingComputer(c, link.home?.version, away)),
  ].sort(onlineThenName);
  const home: Unshown | undefined = linked
    ? {
        id: HOME,
        name: homeName(link.home),
        isHome: true,
        here: false,
        state: link.connection ?? "unknown",
        since: link.since,
        version: link.home?.version,
        os: osName(toldHome?.os),
        outdated: false,
        traffic: toldHome && !away ? toldHome.traffic : undefined,
      }
    : undefined;
  const all = home ? [home, here, ...others] : [here, ...others];
  const names = shownNames(all, p);
  const computers = all.map((c): Computer => ({ ...c, shown: names.get(c.id) ?? "" }));
  return { computers, providers: providerNodes(input, computers) };
}

export const isOwnRow = (row: LentRow): boolean => row.account?.source !== "home";

function providerNodes(input: NetworkInput, computers: readonly Computer[]): ProviderNode[] {
  const rows = lentRows(
    (input.accounts ?? []).map(
      (a) => input.devices.accounts.find((l) => l.id === a.id) ?? { id: a.id, lent: false },
    ),
    input.accounts,
  );
  const nodes = new Map<string, LentRow[]>();
  const add = (id: string | undefined, row?: LentRow) => {
    if (!id) return;
    const list = nodes.get(id) ?? [];
    if (row) list.push(row);
    nodes.set(id, list);
  };
  for (const row of rows) if (!row.account?.disabled) add(row.extension, row);
  for (const c of computers) for (const f of flowsOf(c)) add(f.provider);
  const used = new Map<string, number>();
  for (const c of computers)
    for (const f of flowsOf(c)) used.set(f.provider, (used.get(f.provider) ?? 0) + f.requests);
  return [...nodes]
    .map(([id, accounts]) => ({ id, accounts }))
    .sort(
      (a, b) =>
        (used.get(b.id) ?? 0) - (used.get(a.id) ?? 0) || providerName(a.id).localeCompare(providerName(b.id)),
    );
}

export interface Flow {
  failed: number;
  provider: string;
  requests: number;
  running: ComputerRequest[];
}

export function flowsOf(c: Pick<Computer, "traffic">): Flow[] {
  const flows = new Map<string, Flow>();
  const at = (provider: string) => {
    const known = flows.get(provider) ?? { provider, requests: 0, failed: 0, running: [] };
    flows.set(provider, known);
    return known;
  };
  for (const u of c.traffic?.uses ?? []) {
    if (!u.provider) continue;
    const flow = at(u.provider);
    flow.requests += u.requests;
    flow.failed += u.failed ?? 0;
  }
  for (const r of c.traffic?.running ?? []) if (r.provider) at(r.provider).running.push(r);
  return [...flows.values()];
}

export interface ToolUse {
  failed: number;
  label: string;
  requests: number;
  running: number;
  providers: string[];
}

export function toolsOf(c: Pick<Computer, "traffic">): ToolUse[] {
  const tools = new Map<string, ToolUse>();
  const at = (label: string | undefined, provider: string | undefined) => {
    const name = label?.trim() ?? "";
    const tool = tools.get(name) ?? { label: name, requests: 0, failed: 0, running: 0, providers: [] };
    if (provider && !tool.providers.includes(provider)) tool.providers.push(provider);
    tools.set(name, tool);
    return tool;
  };
  for (const u of c.traffic?.uses ?? []) {
    const tool = at(u.label, u.provider);
    tool.requests += u.requests;
    tool.failed += u.failed ?? 0;
  }
  for (const r of c.traffic?.running ?? []) at(r.label, r.provider).running++;
  return [...tools.values()].sort((a, b) => b.requests - a.requests || a.label.localeCompare(b.label));
}

export function withRunning(traffic: ComputersTraffic, change: ComputersRunning): ComputersTraffic {
  return {
    ...traffic,
    computers: traffic.computers.map((c) =>
      c.computer === change.computer ? { ...c, running: change.running } : c,
    ),
  };
}

export const COMPUTER_FILTERS = [
  "all",
  "online",
  "offline",
  "connecting",
  "unknown",
  "never",
  "attention",
] as const;
export type ComputerFilter = (typeof COMPUTER_FILTERS)[number];

export function passes(c: Computer, filter: ComputerFilter, find = ""): boolean {
  const query = find.trim().toLowerCase();
  if (query && !c.name.toLowerCase().includes(query) && !c.device?.group?.toLowerCase().includes(query))
    return false;
  switch (filter) {
    case "all":
      return true;
    case "online":
    case "offline":
    case "connecting":
    case "unknown":
    case "never":
      return c.state === filter;
    case "attention":
      return (c.problem !== undefined && c.problem.kind !== "adding") || c.outdated;
    default: {
      const _exhaustive: never = filter;
      return _exhaustive;
    }
  }
}

export interface MapGroup {
  shown: Computer[];
  rest: Computer[];
}

export function busiest(computers: readonly Computer[], picked?: string): MapGroup {
  if (computers.length <= MOST_ON_MAP) return { shown: [...computers], rest: [] };
  const rank = (c: Computer) =>
    c.isHome || c.here || c.id === picked
      ? Number.POSITIVE_INFINITY
      : c.problem
        ? Number.MAX_SAFE_INTEGER
        : (c.traffic?.requests ?? 0);
  const kept = new Set([...computers].sort((a, b) => rank(b) - rank(a)).slice(0, MOST_ON_MAP - 1));
  return { shown: computers.filter((c) => kept.has(c)), rest: computers.filter((c) => !kept.has(c)) };
}

export function groupTraffic(computers: readonly Computer[]): ComputerTraffic {
  const all = computers.flatMap((c) => c.traffic ?? []);
  return {
    computer: "",
    requests: all.reduce((sum, t) => sum + t.requests, 0),
    hourly: Array.from({ length: all[0]?.hourly.length ?? 0 }, (_, i) =>
      all.reduce((sum, t) => sum + (t.hourly[i] ?? 0), 0),
    ),
    uses: all.flatMap((t) => t.uses),
    running: all.flatMap((t) => t.running),
  };
}

export type MapSize = "wide" | "medium" | "narrow";

export interface MapRow extends Pick<Computer, "traffic"> {
  joined?: readonly string[];
}

export interface MapFlow extends Flow {
  computer: number;
  width: number;
  path: string;
}

export interface MapPlace {
  x: number;
  y: number;
  width: number;
}

export interface MapShape {
  size: MapSize;
  height: number;
  computers: MapPlace[];
  providers: (MapPlace & { height: number })[];
  cables: { computer: number; path: string }[];
  joins: { computer: number; provider: string; path: string }[];
  flows: MapFlow[];
}

interface MapSizes {
  indent: number;
  computer: (width: number) => number;
  machine: number;
  homeMachine: number;
  service: number;
  serviceHeight: number;
}

export const MAP_SIZES: Record<MapSize, MapSizes> = {
  wide: { indent: 240, computer: () => 324, machine: 96, homeMachine: 174, service: 224, serviceHeight: 54 },
  medium: {
    indent: 16,
    computer: (w) => Math.min(340, Math.round(w * 0.46)),
    machine: 96,
    homeMachine: 132,
    service: 196,
    serviceHeight: 54,
  },
  narrow: {
    indent: 12,
    computer: (w) => w - 118,
    machine: 72,
    homeMachine: 90,
    service: 78,
    serviceHeight: 62,
  },
};
export const MACHINE_RATIO = 64 / 96;
export const MAP_PAD = 6;
const HOME_WIDTH = 232;
const HOME_SLOT = 72;
const CABLE_LEAST = 14;
const ARC = 44;
const ROW_GAP = 8;
const SERVICE_GAP = 12;
const SCREEN_MIDDLE = 0.42;
const MACHINE_FLOW_MOST = 0.42;
const SERVICE_FLOW_MOST = 96;
const FLOW_LEAST = 2;
const FLOW_GAP = 2;

export const mapSize = (width: number): MapSize =>
  width >= 900 ? "wide" : width >= 540 ? "medium" : "narrow";

const round = (n: number) => Math.round(n * 10) / 10;
const sum = (list: readonly number[]) => list.reduce((total, n) => total + n, 0);

function stacked(widths: readonly number[], middle: number): number[] {
  let y = middle - (sum(widths) + FLOW_GAP * Math.max(0, widths.length - 1)) / 2;
  return widths.map((w) => {
    const at = y + w / 2;
    y += w + FLOW_GAP;
    return at;
  });
}

export function seats(count: number): number[] {
  const others = Array.from({ length: Math.max(0, count - 1) }, (_, i) => i + 1);
  const above = Math.floor(others.length / 2);
  return count === 0 ? [] : [...others.slice(0, above), 0, ...others.slice(above)];
}

export function mapShape(input: {
  rows: readonly MapRow[];
  providers: readonly string[];
  width: number;
  heights: readonly number[];
}): MapShape {
  const { rows, providers, width, heights } = input;
  const size = mapSize(width);
  const s = MAP_SIZES[size];
  const wide = size === "wide";
  const machineHeight = (i: number) => (i === 0 ? s.homeMachine : s.machine) * MACHINE_RATIO;
  const heightOf = (i: number) => heights[i] ?? machineHeight(i) + MAP_PAD * 2;
  const order = seats(rows.length);

  const tops: number[] = [];
  let y = 0;
  for (const i of order) {
    if (wide && i === 0) {
      const slot = rows.length > 1 ? HOME_SLOT : 0;
      tops[0] = y + slot / 2 - MAP_PAD - machineHeight(0) * SCREEN_MIDDLE;
      y += slot + (slot ? ROW_GAP : 0);
      const next = order[order.indexOf(0) + 1];
      if (next !== undefined) y = Math.max(y, tops[0] + heightOf(0) + CABLE_LEAST + MAP_PAD - heightOf(next));
    } else {
      tops[i] = y;
      y += heightOf(i) + ROW_GAP;
    }
  }

  const flows = rows.map((c) => flowsOf(c).filter((f) => providers.includes(f.provider)));
  const most = (of: number[]) => Math.max(1, ...of);
  const sent = flows.map((list) => sum(list.map((f) => f.requests)));
  const scale = Math.min(
    (machineHeight(0) * MACHINE_FLOW_MOST) / most(sent.slice(0, 1)),
    (machineHeight(1) * MACHINE_FLOW_MOST) / most(sent.slice(1)),
    SERVICE_FLOW_MOST /
      most(providers.map((p) => sum(flows.flat().flatMap((f) => (f.provider === p ? f.requests : []))))),
  );
  const thick = (f: Flow) => round(Math.max(FLOW_LEAST, f.requests * scale));
  const incoming = providers.map((p) =>
    order.flatMap((computer) => {
      const flow = flows[computer]?.find((f) => f.provider === p);
      return flow ? [{ computer, width: thick(flow) }] : [];
    }),
  );
  const serviceHeights = incoming.map((list) =>
    Math.round(Math.max(s.serviceHeight, 12 + sum(list.map((f) => f.width + FLOW_GAP)))),
  );

  const top = Math.min(...tops, 0);
  const bottom = Math.max(...tops.map((at, i) => at + heightOf(i)), 0);
  const services = sum(serviceHeights) + SERVICE_GAP * Math.max(0, providers.length - 1);
  const height = Math.ceil(Math.max(bottom - top, services));
  const down = (height - (bottom - top)) / 2 - top;
  const middle = (i: number) => (tops[i] ?? 0) + down + heightOf(i) / 2;
  const reach = Math.max(1, ...rows.map((_, i) => Math.abs(middle(i) - middle(0)))) * 1.15;
  const computers = rows.map((_, i): MapPlace => {
    const at = round((tops[i] ?? 0) + down);
    if (wide && i === 0) return { x: 0, y: at, width: HOME_WIDTH };
    const arc = wide ? ARC * Math.sqrt(1 - ((middle(i) - middle(0)) / reach) ** 2) : 0;
    return { x: round(s.indent + arc), y: at, width: s.computer(width) };
  });

  const from = Math.max(
    ...computers.map((c, i) => (wide && i === 0 && rows.length > 1 ? 0 : c.x + c.width)),
    0,
  );
  const to = width - s.service;
  const machineAt = (i: number) => {
    const c = computers[i] ?? { x: 0, y: 0, width: 0 };
    const w = i === 0 ? s.homeMachine : s.machine;
    const left = wide && i === 0 ? c.x + (c.width - w) / 2 : c.x + c.width - MAP_PAD - w;
    const base = wide && i === 0 ? c.y + MAP_PAD + machineHeight(0) : c.y + heightOf(i) - MAP_PAD;
    return { x: left + w / 2, base, screen: base - machineHeight(i) * (1 - SCREEN_MIDDLE) };
  };

  let serviceTop = (height - services) / 2;
  const places = serviceHeights.map((h) => {
    const at = { x: to, y: round(serviceTop), width: s.service, height: h };
    serviceTop += h + SERVICE_GAP;
    return at;
  });
  const serviceMiddle = (p: number) => (places[p]?.y ?? 0) + (places[p]?.height ?? 0) / 2;
  const ends = incoming.map((list, p) => {
    const at = stacked(
      list.map((f) => f.width),
      serviceMiddle(p),
    );
    return new Map(list.map((f, j) => [f.computer, at[j] ?? 0]));
  });
  const curve = (computer: number, y0: number, y1: number) => {
    const bend = round(from + (to - from) / 2);
    return `M${round(machineAt(computer).x)} ${round(y0)} H${from} C${bend} ${round(y0)} ${bend} ${round(y1)} ${to} ${round(y1)}`;
  };
  const drawn = flows.flatMap((list, computer) => {
    const ordered = [...list].sort((a, b) => providers.indexOf(a.provider) - providers.indexOf(b.provider));
    const starts = stacked(ordered.map(thick), machineAt(computer).screen);
    return ordered.map((f, j): MapFlow => {
      const end = ends[providers.indexOf(f.provider)]?.get(computer) ?? 0;
      return { ...f, computer, width: thick(f), path: curve(computer, starts[j] ?? 0, end) };
    });
  });
  const joins = rows.flatMap((row, computer) =>
    (row.joined ?? []).flatMap((provider) => {
      const p = providers.indexOf(provider);
      if (p < 0 || flows[computer]?.some((f) => f.provider === provider)) return [];
      return [{ computer, provider, path: curve(computer, machineAt(computer).screen, serviceMiddle(p)) }];
    }),
  );

  const home = machineAt(0);
  const cables = rows.slice(1).map((_, i) => {
    const computer = i + 1;
    const end = machineAt(computer);
    const up = end.base < home.base;
    const turn = (r: number) => round(end.base + (up ? r : -r));
    if (wide) {
      const start = up ? home.screen : (computers[0]?.y ?? 0) + heightOf(0);
      const r = round(Math.min(32, Math.max(0, Math.abs(end.base - start))));
      const x = round(home.x);
      return {
        computer,
        path: `M${x} ${round(start)} V${turn(r)} Q${x} ${round(end.base)} ${x + r} ${round(end.base)} H${round(end.x)}`,
      };
    }
    const r = 10;
    const leave = round(home.base + (up ? -r : r));
    return {
      computer,
      path: `M${round(home.x)} ${round(home.base)} H${r + 1} Q1 ${round(home.base)} 1 ${leave} V${turn(r)} Q1 ${round(end.base)} ${r + 1} ${round(end.base)} H${round(end.x)}`,
    };
  });
  return { size, height, computers, providers: places, cables, joins, flows: drawn };
}

export function joinedTo(c: Computer, providers: readonly ProviderNode[]): string[] {
  if (c.state !== "online") return [];
  const lacks = c.problem && "providers" in c.problem ? c.problem.providers : [];
  const mayUse = (row: LentRow): boolean => {
    if (c.here) return true;
    if (!c.device || !row.lent) return false;
    return c.device.limited_to === undefined || c.device.limited_to.includes(row.id);
  };
  return providers.filter((n) => !lacks.includes(n.id) && n.accounts.some(mayUse)).map((n) => n.id);
}

export type MachineKind = "laptop" | "desktop" | "server";

const MACHINE_WORDS: readonly [MachineKind, RegExp][] = [
  ["laptop", /laptop|macbook|notebook|chromebook|thinkpad|ideapad|zenbook/i],
  ["desktop", /desktop|workstation|tower|imac|mac.?mini|mac.?studio|(^|[^a-z])pc([^a-z]|$)/i],
  ["server", /server|proxmox|homelab|raspberry|(^|[^a-z])(vps|nas|srv|pi|cloud|rack)([^a-z]|$)/i],
];

export const machineKind = (c: Pick<Computer, "name" | "os">): MachineKind =>
  MACHINE_WORDS.find(([, words]) => words.test(c.name))?.[0] ?? (c.os === "macOS" ? "laptop" : "desktop");

export interface DevicesAddress {
  view: "map" | "list";
  pick?: string;
  filter: ComputerFilter;
  find: string;
}

export function devicesAddress(hash: string): DevicesAddress {
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?");
  const pick = /^(?:settings\/)?devices\/(.+)$/.exec(path)?.[1];
  const q = new URLSearchParams(query);
  const filter = COMPUTER_FILTERS.find((f) => f === q.get("show")) ?? "all";
  let id: string | undefined;
  try {
    id = pick && decodeURIComponent(pick);
  } catch {}
  const find = q.get("find") ?? "";
  const view = q.get("view") ?? (find || filter !== "all" ? "list" : "map");
  return { view: view === "list" ? "list" : "map", pick: id, filter, find };
}

export function devicesHash(a: Partial<DevicesAddress>): string {
  const q = new URLSearchParams();
  if (a.filter && a.filter !== "all") q.set("show", a.filter);
  if (a.find) q.set("find", a.find);
  if (a.view === "list" && !q.size) q.set("view", "list");
  if (a.view === "map" && q.size) q.set("view", "map");
  const query = q.toString();
  return `#/devices${a.pick ? `/${encodeURIComponent(a.pick)}` : ""}${query ? `?${query}` : ""}`;
}

const PROVIDER_PICK = "provider:";
export const providerPick = (id: string) => `${PROVIDER_PICK}${id}`;
export const pickedProvider = (pick: string | undefined): string | undefined =>
  pick?.startsWith(PROVIDER_PICK) ? pick.slice(PROVIDER_PICK.length) : undefined;
