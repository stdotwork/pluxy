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
  | { kind: "noAccounts" };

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

export function problemOf(d: Device): ComputerProblem | undefined {
  if (d.online && d.providers?.length) return lacking(d.providers);
  if (d.missing_providers?.length) return { kind: "missing", providers: d.missing_providers };
  if (d.limited_to?.length === 0) return { kind: "noAccounts" };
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
    problem: problemOf(d),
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
        state: link.connection ?? "offline",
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
  provider: string;
  requests: number;
  running: ComputerRequest[];
}

export function flowsOf(c: Pick<Computer, "traffic">): Flow[] {
  const flows = new Map<string, Flow>();
  const at = (provider: string) => {
    const known = flows.get(provider) ?? { provider, requests: 0, running: [] };
    flows.set(provider, known);
    return known;
  };
  for (const u of c.traffic?.uses ?? []) if (u.provider) at(u.provider).requests += u.requests;
  for (const r of c.traffic?.running ?? []) if (r.provider) at(r.provider).running.push(r);
  return [...flows.values()];
}

export interface ToolUse {
  label: string;
  requests: number;
  running: number;
  providers: string[];
}

export function toolsOf(c: Pick<Computer, "traffic">): ToolUse[] {
  const tools = new Map<string, ToolUse>();
  const at = (label: string | undefined, provider: string | undefined) => {
    const name = label?.trim() ?? "";
    const tool = tools.get(name) ?? { label: name, requests: 0, running: 0, providers: [] };
    if (provider && !tool.providers.includes(provider)) tool.providers.push(provider);
    tools.set(name, tool);
    return tool;
  };
  for (const u of c.traffic?.uses ?? []) at(u.label, u.provider).requests += u.requests;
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

export const COMPUTER_FILTERS = ["all", "online", "offline", "attention"] as const;
export type ComputerFilter = (typeof COMPUTER_FILTERS)[number];

export function passes(c: Computer, filter: ComputerFilter, find = ""): boolean {
  if (find && !c.name.toLowerCase().includes(find.trim().toLowerCase())) return false;
  switch (filter) {
    case "all":
      return true;
    case "online":
      return c.state === "online";
    case "offline":
      return c.state !== "online";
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

export interface MapShape {
  height: number;
  rows: number[];
  branches: { path: string; index: number }[];
}

export const MAP_GAP = 8;
export const MAP_INDENT = 28;
const TRUNK = 14;
const TURN = 8;

export function mapShape(heights: readonly number[]): MapShape {
  let height = -MAP_GAP;
  const rows = heights.map((h) => {
    const top = height + MAP_GAP;
    height = top + h;
    return top;
  });
  const first = heights[0] ?? 0;
  const branches = rows.slice(1).map((top, i) => {
    const middle = top + (heights[i + 1] ?? 0) / 2;
    return {
      index: i + 1,
      path: `M${MAP_INDENT} ${middle} H${TRUNK + TURN} Q${TRUNK} ${middle} ${TRUNK} ${middle - TURN} V${first}`,
    };
  });
  return { height: Math.max(0, height), rows, branches };
}

export interface DevicesAddress {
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
  return { pick: id, filter, find: q.get("find") ?? "" };
}

export function devicesHash(a: Partial<DevicesAddress>): string {
  const q = new URLSearchParams();
  if (a.filter && a.filter !== "all") q.set("show", a.filter);
  if (a.find) q.set("find", a.find);
  const query = q.toString();
  return `#/devices${a.pick ? `/${encodeURIComponent(a.pick)}` : ""}${query ? `?${query}` : ""}`;
}

const PROVIDER_PICK = "provider:";
export const providerPick = (id: string) => `${PROVIDER_PICK}${id}`;
export const pickedProvider = (pick: string | undefined): string | undefined =>
  pick?.startsWith(PROVIDER_PICK) ? pick.slice(PROVIDER_PICK.length) : undefined;
