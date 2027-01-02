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
import type { UsageEvent } from "../api/usageEvents";
import { providerName } from "../parts/account";
import { type Privacy, privacyMasks } from "../privacy";
import { strings } from "../strings";
import { parseTime } from "../time";
import { deviceState, homeName, isHome, type LentRow, lentRows, osName } from "./devices.helpers";

export const HERE = "here";
export const HOME = "home";
export const MOST_ON_MAP = 8;

export type ComputerState = "online" | "offline" | "never" | "connecting" | "unknown";

export type ComputerProblem =
  | { kind: "missing"; providers: string[]; details?: MissingProvider[] }
  | { kind: "adding"; providers: string[]; details: MissingProvider[] }
  | { kind: "noAccounts" }
  | { kind: "health"; count: number; area: "account" | "extension" | "tool" };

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
  routing?: ReturnType<typeof routingReport>;
  outdated: boolean;
  traffic?: ComputerTraffic;
  trafficSince?: string;
  device?: Device;
}

export interface ProviderNode {
  id: string;
  accounts: LentRow[];
  disabled: LentRow[];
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

export function reportTiming(d: Device, source: "status" | "providers" = "status") {
  if (!d.online) return "offline";
  if (source === "status" && d.status?.current !== undefined)
    return d.status.current ? "current" : "previous";
  const since = parseTime(d.since);
  const reported = parseTime(source === "providers" ? d.missing_reported_at : d.status?.reported_at);
  if (!since || !reported) return "unknown";
  return reported < since ? "previous" : "current";
}

const routing = strings("computerRouting", {
  failed: "Routing change failed",
  rejected: "Routing change rejected",
  incompatible: "Incompatible routing",
});

export function routingReport(d: Device) {
  const s = d.status;
  if (!s || reportTiming(d) !== "current") return;
  const state = s.routing_current === false ? "waiting" : s.routing_state;
  if (state === "applying" && !s.routing_current) return { state: "wasApplying" } as const;
  if (state === "waiting" || state === "applying") return { state, pending: true } as const;
  if (state === "failed" || state === "rejected" || state === "incompatible")
    return { state, issue: routing(state) };
  if (state === "applied") return { state: s.routing_current === true ? "applied" : "earlier" } as const;
  if (s.routing_current) return { state: "unreported" } as const;
}

export function needsUpdate(c: Computer) {
  if (c.state === "unknown") return false;
  const latest = c.device?.update?.latest;
  return latest ? olderThan(c.version, latest) : c.outdated;
}

export function reportFaults(d: Device) {
  const s = d.status;
  const accounts = s?.accounts.filter((a) => !a.disabled && !PASSES.includes(a.state)).length ?? 0;
  const extensions =
    s?.packages.filter((p) => p.error || ["crashed", "quarantined", "failed"].includes(p.state)).length ?? 0;
  const tools = s?.tools?.filter((t) => t.state === "needs-update").length ?? 0;
  return { accounts, extensions, tools };
}

export function failures(c: Pick<Computer, "traffic">): number {
  return c.traffic?.uses.reduce((n, u) => n + (u.failed ?? 0), 0) ?? 0;
}

export function problemOf(d: Device): ComputerProblem | undefined {
  if (d.online && d.providers?.length) return lacking(d.providers);
  if (d.missing_providers?.length) return { kind: "missing", providers: d.missing_providers };
  if (d.limited_to?.length === 0) return { kind: "noAccounts" };
  if (d.online && reportTiming(d) !== "previous") {
    const { accounts, extensions, tools } = reportFaults(d);
    const count = accounts + extensions + tools;
    if (count) return { kind: "health", count, area: tools ? "tool" : extensions ? "extension" : "account" };
  }
  return undefined;
}

export function shownNames(
  computers: readonly { id: string; name: string }[],
  p: Privacy,
): Map<string, string> {
  const shown = new Map(computers.map((c) => [c.id, p.id(c.name)]));
  return p.on ? distinguish(shown) : shown;
}

function distinguish(shown: Map<string, string>, maskImported = false) {
  const counts = new Map<string, number>();
  for (const name of shown.values()) counts.set(name, (counts.get(name) ?? 0) + 1);
  const used = new Set(counts.keys());
  let serial = 0;
  for (const [id, name] of shown) {
    if (id === HERE || id === HOME || (counts.get(name) ?? 0) < 2) continue;
    // Imported history may contain a name in place of a core ID.
    const suffix = maskImported && !/^[0-9a-f]{32}$/.test(id) ? ++serial : id.slice(0, 6);
    let label = `${name} · ${suffix}`;
    while (used.has(label)) label = `${name} · ${suffix} (${++serial})`;
    used.add(label);
    shown.set(id, label);
  }
  return shown;
}

const activity = strings("activity.computers", {
  unlinked: "{name} (not linked)",
});

export function activityComputerNames(
  devices: readonly Device[] | undefined,
  groups: readonly UsageGroup[] | undefined,
  p: Privacy,
  history?: { homeId?: string; before?: readonly UsageGroup[]; events?: readonly UsageEvent[] },
) {
  // A name can be reused after unlinking. Only the current device list can
  // identify which computer still owns it, even when history says otherwise.
  const names = new Map<string, string>();
  for (const d of devices ?? []) names.set(d.id, p.id(d.name));
  function recorded(id: string, label?: string) {
    if (!id || names.has(id)) return;
    const name = p.id(label || id);
    const gone = devices && history?.homeId && history.homeId !== id;
    names.set(id, gone ? activity("unlinked", { name }) : name);
  }
  for (const g of groups ?? []) recorded(g.name, g.label);
  for (const g of history?.before ?? []) recorded(g.name, g.label);
  for (const e of history?.events ?? []) if (e.device && e.device_name) recorded(e.device, e.device_name);
  return history || p.on ? distinguish(names, p.on) : names;
}

type Unshown = Omit<Computer, "shown">;

function deviceComputer(d: Device, input: NetworkInput, traffic: ComputerTraffic | undefined): Unshown {
  const state = input.staleDevices ? "unknown" : deviceState(d);
  return {
    id: d.id,
    name: d.name,
    isHome: false,
    here: false,
    state,
    since: state === "online" ? d.since : state === "offline" ? d.last_seen : d.linked_at,
    version: d.version,
    os: osName(d.os),
    problem: input.staleDevices ? undefined : problemOf(d),
    routing: input.staleDevices ? undefined : routingReport(d),
    outdated: olderThan(d.version, input.version),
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

let numericNames: Intl.Collator | undefined;

function onlineThenName(a: Unshown, b: Unshown) {
  numericNames ??= new Intl.Collator(undefined, { numeric: true });
  return (
    Number(b.state === "online") - Number(a.state === "online") ||
    numericNames.compare(a.name, b.name) ||
    a.id.localeCompare(b.id)
  );
}

export interface NetworkInput {
  staleDevices?: boolean;
  link: LinkStatus;
  devices: DevicesReply;
  traffic?: ComputersTraffic;
  siblings?: HomeComputers;
  accounts?: readonly Account[];
  version?: string;
}

export function networkOf(input: NetworkInput, p: Privacy = privacyMasks(false)): Network {
  const { link, devices, version } = input;
  const traffic = new Map(
    (input.traffic?.computers ?? []).map((c) => [
      c.computer,
      input.staleDevices && c.running.length ? { ...c, running: [] } : c,
    ]),
  );
  const linked = link.state === "linked";
  const here: Unshown = {
    id: HERE,
    name: link.name,
    isHome: !linked && isHome(devices),
    here: true,
    state: input.staleDevices ? "unknown" : "online",
    version,
    os: osName(link.os),
    problem: !input.staleDevices && linked && link.providers?.length ? lacking(link.providers) : undefined,
    outdated: linked && olderThan(version, link.home?.version),
    traffic: traffic.get(""),
  };
  const told = linked ? (input.siblings?.computers ?? []) : [];
  const away = link.connection !== "online" || input.siblings?.why === "away";
  const toldHome = told.find((c) => c.home);
  const others = [
    ...devices.devices.map((d) => deviceComputer(d, input, traffic.get(d.id))),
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
  const computers = all.map(
    (c): Computer => ({
      ...c,
      shown: names.get(c.id) ?? "",
      trafficSince: (c.here || c.device ? input.traffic : input.siblings)?.since,
    }),
  );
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
  for (const row of rows) add(row.extension, row);
  for (const c of computers) for (const f of flowsOf(c)) add(f.provider);
  const used = new Map<string, number>();
  for (const c of computers)
    for (const f of flowsOf(c)) used.set(f.provider, (used.get(f.provider) ?? 0) + f.requests);
  return [...nodes]
    .map(([id, rows]) => ({
      id,
      accounts: rows.filter((row) => !row.account?.disabled),
      disabled: rows.filter((row) => row.account?.disabled),
    }))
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
  "old",
  "routing",
  "failed",
  "running",
] as const;
export type ComputerFilter = (typeof COMPUTER_FILTERS)[number];

export function passes(c: Computer, filter: ComputerFilter, find = "", privacy?: Privacy): boolean {
  const query = find.trim().toLowerCase();
  const group = privacy ? privacy.id(c.device?.group) : c.device?.group;
  if (
    query &&
    !c.shown.toLowerCase().includes(query) &&
    !group?.toLowerCase().includes(query) &&
    !c.version?.toLowerCase().includes(query)
  )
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
    case "running":
      return !!c.traffic?.running.length;
    case "failed":
      return failures(c) > 0;
    case "routing":
      return !!c.routing?.pending;
    case "old":
      return needsUpdate(c);
    case "attention":
      return !!c.routing?.issue || (c.problem !== undefined && c.problem.kind !== "adding") || needsUpdate(c);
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

export function busiest(computers: readonly Computer[], picked?: string, focused?: string): MapGroup {
  if (computers.length <= MOST_ON_MAP) return { shown: [...computers], rest: [] };
  const rank = (c: Computer) => {
    if (c.isHome || c.here) return 5;
    if (passes(c, "attention")) return 4;
    if (c.state === "offline" || c.state === "never") return 3;
    if (passes(c, "running")) return 2;
    if (passes(c, "failed") || c.problem) return 1;
    return 0;
  };
  const ranked = computers.map((c) => {
    const priority = rank(c);
    return { c, priority, keep: c.id === picked || c.id === focused ? 6 : priority };
  });
  const best = [...ranked].sort(
    (a, b) => b.keep - a.keep || (b.c.traffic?.requests ?? 0) - (a.c.traffic?.requests ?? 0),
  );
  const kept = new Set(best.slice(0, MOST_ON_MAP - 1));
  const shown = ranked
    .filter((row) => kept.has(row))
    .sort((a, b) => Math.max(2, b.priority) - Math.max(2, a.priority));
  return { shown: shown.map(({ c }) => c), rest: ranked.filter((row) => !kept.has(row)).map(({ c }) => c) };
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
  providers: (MapPlace & { minHeight: number })[];
  cables: { computer: number; path: string }[];
  joins: { computer: number; provider: string; path: string }[];
  flows: MapFlow[];
}

const HOME_WIDTH = 204;
const ROW_GAP = 10;
const SERVICE_GAP = 12;
const SERVICE_FLOW_MOST = 58;
const FLOW_LEAST = 3;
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

function seats(count: number): number[] {
  const others = Array.from({ length: Math.max(0, count - 1) }, (_, i) => i + 1);
  const above = Math.floor(others.length / 2);
  return count === 0 ? [] : [...others.slice(0, above), 0, ...others.slice(above)];
}

export function mapShape(input: {
  rows: readonly MapRow[];
  providers: readonly string[];
  width: number;
  heights: readonly number[];
  serviceHeights?: readonly number[];
  computerCount?: number;
}): MapShape {
  const { rows, providers, width, heights } = input;
  const size = mapSize(width);
  const count = input.computerCount ?? rows.length;
  const wide = size === "wide" && count > 1;
  const narrow = size === "narrow";
  const service = narrow ? 80 : size === "medium" ? 192 : 238;
  const to = width - service;
  const indent = wide ? Math.round(width * 0.29) : count === 1 ? 0 : narrow ? 14 : 26;
  const from = narrow
    ? to - Math.max(32, Math.round(width * 0.15))
    : Math.min(indent + 352, Math.round(width * (wide ? 0.61 : 0.5)));
  const heightOf = (i: number) => heights[i] ?? 68;
  const order = wide ? seats(rows.length) : rows.map((_, i) => i);

  const tops: number[] = [];
  let y = 0;
  for (const i of order) {
    const slot = wide && i === 0 ? 48 : heightOf(i);
    tops[i] = y + (slot - heightOf(i)) / 2;
    y += slot + ROW_GAP;
  }

  const flows = rows.map((c) => flowsOf(c).filter((f) => providers.includes(f.provider)));
  const most = (of: number[]) => Math.max(1, ...of);
  const sent = flows.map((list) => sum(list.map((f) => f.requests)));
  const scale = Math.min(
    (narrow ? 12 : 18) / most(sent),
    SERVICE_FLOW_MOST /
      most(providers.map((p) => sum(flows.flat().flatMap((f) => (f.provider === p ? f.requests : []))))),
  );
  const routes = rows.map((row, computer) =>
    providers.flatMap((provider, index) => {
      const flow = flows[computer]?.find((f) => f.provider === provider);
      if (!flow && !row.joined?.includes(provider)) return [];
      const width = flow ? round(Math.max(FLOW_LEAST, flow.requests * scale)) : 1.5;
      return [{ computer, provider, index, width, flow }];
    }),
  );
  const incoming = providers.map((_, index) =>
    order.flatMap((i) => routes[i]?.filter((route) => route.index === index) ?? []),
  );
  const minimums = incoming.map((list) =>
    Math.ceil(Math.max(64, 12 + sum(list.map((f) => f.width + FLOW_GAP)))),
  );
  const serviceHeights = minimums.map((h, p) => Math.max(h, input.serviceHeights?.[p] ?? 0));

  const top = Math.min(...tops, 0);
  const bottoms = tops.map((at, i) => at + heightOf(i));
  const bottom = Math.max(...bottoms, 0);
  const services = sum(serviceHeights) + SERVICE_GAP * Math.max(0, providers.length - 1);
  const height = Math.ceil(Math.max(bottom - top, services));
  const down = (height - (bottom - top)) / 2 - top;
  const middle = (i: number) => (tops[i] ?? 0) + down + heightOf(i) / 2;
  const computers = rows.map((_, i): MapPlace => {
    const y = round((tops[i] ?? 0) + down);
    if (wide && i === 0) return { x: 0, y, width: HOME_WIDTH };
    const x = i === 0 ? 0 : indent;
    return { x, y, width: from - x };
  });

  const lastComputer = Math.max(...bottoms.slice(0, count), 0);
  let serviceTop = Math.max(0, (height - services - (bottom - lastComputer)) / 2);
  const places = serviceHeights.map((h, p) => {
    const at = { x: to, y: round(serviceTop), width: service, minHeight: minimums[p] ?? 0 };
    serviceTop += h + SERVICE_GAP;
    return at;
  });
  const serviceMiddle = (p: number) => (places[p]?.y ?? 0) + (serviceHeights[p] ?? 0) / 2;
  const ends = incoming.map((list, p) => {
    const at = stacked(
      list.map((f) => f.width),
      serviceMiddle(p),
    );
    return new Map(list.map((f, j) => [f.computer, at[j] ?? 0]));
  });
  const curve = (computer: number, y0: number, y1: number) => {
    const bend = round((from + to) / 2);
    return `M${wide && computer === 0 ? HOME_WIDTH : from} ${round(y0)} H${from} C${bend} ${round(y0)} ${bend} ${round(y1)} ${to} ${round(y1)}`;
  };
  const drawn: MapFlow[] = [];
  const joins: MapShape["joins"] = [];
  for (const [computer, list] of routes.entries()) {
    const starts = stacked(
      list.map((route) => route.width),
      middle(computer),
    );
    for (const [i, { index, provider, width, flow }] of list.entries()) {
      const end = ends[index]?.get(computer) ?? 0;
      const path = curve(computer, starts[i] ?? 0, end);
      if (flow) drawn.push({ ...flow, computer, width, path });
      else joins.push({ computer, provider, path });
    }
  }

  const cables = rows.slice(1, count).map((_, i) => {
    const computer = i + 1;
    const end = round(middle(computer));
    const direction = end < middle(0) ? -1 : 1;
    const x = wide ? HOME_WIDTH / 2 : 2;
    const start = round(middle(0) + direction * Math.min(heightOf(0) / 2 - 10, Math.abs(end - middle(0))));
    const r = Math.min(wide ? 22 : 9, Math.abs(end - start));
    return {
      computer,
      path: `M${wide ? x : 14} ${start} H${x} V${end - direction * r} Q${x} ${end} ${x + r} ${end} H${indent}`,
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
  view: "map" | "list" | "sharing";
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
  return { view: view === "sharing" || view === "list" ? view : "map", pick: id, filter, find };
}

export function devicesHash(a: Partial<DevicesAddress>): string {
  const q = new URLSearchParams();
  if (a.view === "sharing") q.set("view", "sharing");
  else {
    if (a.filter && a.filter !== "all") q.set("show", a.filter);
    if (a.view === "list" && !q.size) q.set("view", "list");
    if (a.view === "map" && q.size) q.set("view", "map");
  }
  const query = q.toString();
  return `#/devices${a.pick ? `/${encodeURIComponent(a.pick)}` : ""}${query ? `?${query}` : ""}`;
}

const PROVIDER_PICK = "provider:";
export const providerPick = (id: string) => `${PROVIDER_PICK}${id}`;
export const pickedProvider = (pick: string | undefined): string | undefined =>
  pick?.startsWith(PROVIDER_PICK) ? pick.slice(PROVIDER_PICK.length) : undefined;
