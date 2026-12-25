import type { Account, ActiveRequest } from "../api";
import type { ClientKey } from "../api/config";
import type { Device, LentAccount } from "../api/devices";
import type { SetupClient } from "../api/setup";
import type { UsageFlow, UsageGroup } from "../api/usage";
import { toolSlug } from "../charts/colours";
import { keyName } from "../parts/account";
import type { ProviderGlance } from "./home.helpers";

export const TOOLS_SHOWN = 6;
export const COMPUTERS_SHOWN = 5;
export const PROVIDERS_SHOWN = 7;

export const HERE = "here";
export const OTHER_TOOLS = "other";
export const MORE = "more";

export type Carried = Pick<ActiveRequest, "key_id" | "provider"> & { device?: string; label?: string };

interface Work {
  requests: number;
  running: number;
}

export interface MapTool extends Work {
  id: string;
  name?: string;
  labelled: boolean;
  keys: string[];
  client?: string;
}

export interface MapComputer extends Work {
  id: string;
  name?: string;
  online: boolean;
}

export interface MapProvider extends Work {
  extension: string;
  glance?: ProviderGlance;
}

export interface MapStrand extends Work {
  tool?: string;
  computer: string;
  provider?: string;
}

export interface Side<T> {
  shown: T[];
  rest: T[];
}

export interface HomeMap {
  tools: Side<MapTool>;
  computers: Side<MapComputer>;
  providers: Side<MapProvider>;
  strands: MapStrand[];
}

export interface MapInput {
  flows: readonly UsageFlow[];
  keyGroups: readonly UsageGroup[];
  deviceGroups: readonly UsageGroup[];
  keys?: ClientKey[];
  clients: readonly SetupClient[];
  devices: readonly Pick<Device, "id" | "name" | "online">[];
  glances: readonly ProviderGlance[];
  running: readonly Carried[];
  lent?: readonly string[];
}

const busiest =
  <T extends Work>(name: (x: T) => string | undefined) =>
  (a: T, b: T) =>
    b.requests - a.requests ||
    Number(!name(a)) - Number(!name(b)) ||
    (name(a) ?? "").localeCompare(name(b) ?? "");

export function shortened<T>(list: readonly T[], most: number): Side<T> {
  if (list.length <= most) return { shown: [...list], rest: [] };
  return { shown: list.slice(0, most - 1), rest: list.slice(most - 1) };
}

const kept = <T, V>(map: Map<T, V>, key: T, make: () => V): V => {
  const had = map.get(key);
  if (had !== undefined) return had;
  const made = make();
  map.set(key, made);
  return made;
};

const connected = (c: SetupClient) => c.state === "configured" || c.state === "needs-update";

export function homeMap(input: MapInput): HomeMap {
  const labels = new Map(input.keyGroups.map((g) => [g.name, g.label]));
  const tools = new Map<string, MapTool>();
  const toolOf = (keyId: string | undefined, label?: string): MapTool => {
    const key = input.keys?.find((k) => k.id === keyId);
    const named = label?.trim() || (keyId && labels.get(keyId)?.trim()) || key?.label?.trim();
    const name = named || keyName(keyId, input.keys);
    const id = (name && toolSlug(name)) || OTHER_TOOLS;
    const tool = kept(tools, id, () => ({
      id,
      name,
      labelled: !!named,
      keys: [],
      requests: 0,
      running: 0,
    }));
    if (keyId && !tool.keys.includes(keyId)) tool.keys.push(keyId);
    return tool;
  };

  const computers = new Map<string, MapComputer>();
  const addComputer = (id: string, online: boolean, name?: string) =>
    kept(computers, id, () => ({ id, name, online, requests: 0, running: 0 }));
  addComputer(HERE, true);
  for (const d of input.devices) addComputer(d.id, d.online, d.name);
  for (const g of input.deviceGroups) addComputer(g.name, false, g.label);

  const providers = new Map<string, MapProvider>();
  const providerOf = (extension: string, glance?: ProviderGlance) =>
    kept(providers, extension, () => ({ extension, glance, requests: 0, running: 0 }));
  for (const glance of input.glances) providerOf(glance.provider.extension, glance);

  const raw: MapStrand[] = [];
  const carry = (at: Carried, requests: number, running: number) => {
    const tool = toolOf(at.key_id, at.label);
    const computer = addComputer(at.device || HERE, false);
    const provider = at.provider ? providerOf(at.provider) : undefined;
    for (const x of [tool, computer, provider]) {
      if (!x) continue;
      x.requests += requests;
      x.running += running;
    }
    raw.push({ tool: tool.id, computer: computer.id, provider: at.provider || undefined, requests, running });
  };
  for (const f of input.flows)
    carry({ key_id: f.key, provider: f.provider, device: f.device }, f.requests, 0);
  for (const r of input.running) carry(r, 0, 1);

  for (const client of input.clients.filter(connected)) {
    const id = [toolSlug(client.name), client.id].find((x) => tools.has(x)) ?? toolSlug(client.name);
    const tool = kept(tools, id, () => ({
      id,
      name: client.name,
      labelled: true,
      keys: [],
      requests: 0,
      running: 0,
    }));
    tool.client = client.id;
    if (tool.keys.length === 0) raw.push({ tool: id, computer: HERE, requests: 0, running: 0 });
  }
  for (const extension of providers.keys())
    if (!raw.some((s) => s.provider === extension))
      raw.push({ computer: HERE, provider: extension, requests: 0, running: 0 });

  for (const d of input.devices.filter((x) => x.online))
    for (const extension of input.lent ?? [])
      if (providers.has(extension) && !raw.some((s) => s.computer === d.id && s.provider === extension))
        raw.push({ computer: d.id, provider: extension, requests: 0, running: 0 });

  const sides = {
    tools: shortened([...tools.values()].sort(busiest((x) => x.name)), TOOLS_SHOWN),
    computers: shortened(
      [...computers.values()].sort(
        (a, b) =>
          Number(b.id === HERE) - Number(a.id === HERE) ||
          Number(b.online) - Number(a.online) ||
          busiest<MapComputer>((x) => x.name)(a, b),
      ),
      COMPUTERS_SHOWN,
    ),
    providers: shortened(
      [...providers.values()].sort(busiest((x) => x.glance?.provider.name ?? x.extension)),
      PROVIDERS_SHOWN,
    ),
  };
  const folded = {
    tools: new Set(sides.tools.rest.map((x) => x.id)),
    computers: new Set(sides.computers.rest.map((x) => x.id)),
    providers: new Set(sides.providers.rest.map((x) => x.extension)),
  };
  const place = (side: ReadonlySet<string>, id: string) => (side.has(id) ? MORE : id);
  const strands = new Map<string, MapStrand>();
  for (const s of raw) {
    const tool = s.tool && place(folded.tools, s.tool);
    const computer = place(folded.computers, s.computer);
    const provider = s.provider && place(folded.providers, s.provider);
    const strand = kept(strands, JSON.stringify([tool, computer, provider]), () => ({
      tool,
      computer,
      provider,
      requests: 0,
      running: 0,
    }));
    strand.requests += s.requests;
    strand.running += s.running;
  }
  return { ...sides, strands: [...strands.values()] };
}

export const lentServices = (lending: readonly LentAccount[], accounts: readonly Account[]): string[] => {
  const lent = new Set(lending.filter((x) => x.lent).map((x) => x.id));
  return [...new Set(accounts.flatMap((a) => (a.extension && lent.has(a.id) ? [a.extension] : [])))];
};
