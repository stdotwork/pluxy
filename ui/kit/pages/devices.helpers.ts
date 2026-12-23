import type { Account } from "../api/accounts";
import type {
  Connection,
  Device,
  DevicesReply,
  HomeAddress,
  LentAccount,
  LinkHome,
  LinkRequest,
  LinkStatus,
  NetworkNote,
  NoAddressWhy,
} from "../api/devices";
import { isEveryHost, isLoopbackHost } from "../loopback";
import { accountName } from "../parts/account";

export type DevicesMode = { kind: "standalone" } | { kind: "home" } | { kind: "device"; link: LinkStatus };

export function isHome(devices: DevicesReply): boolean {
  return devices.linking.open || devices.devices.length > 0 || devices.requests.length > 0;
}

export function devicesMode(devices: DevicesReply, link: LinkStatus): DevicesMode {
  if (link.state !== "none") return { kind: "device", link };
  if (isHome(devices)) return { kind: "home" };
  return { kind: "standalone" };
}

export type LinkAddress =
  | { kind: "listed"; addresses: HomeAddress[] }
  | { kind: "reached"; address: string }
  | { kind: "closed"; why: NoAddressWhy; note?: NetworkNote };

export function linkAddress(
  reachedAt: string | undefined,
  devices: Pick<DevicesReply, "addresses" | "why" | "note">,
): LinkAddress {
  if (devices.addresses.length > 0) return { kind: "listed", addresses: devices.addresses };
  if (reachedAt) {
    try {
      const u = new URL(reachedAt);
      if (!isLoopbackHost(u.hostname) && !isEveryHost(u.hostname))
        return { kind: "reached", address: u.origin };
    } catch {}
  }
  return { kind: "closed", why: devices.why ?? "no_address", note: devices.note };
}

export const linkCommand = (address: string) => `pluxy link ${address}`;

const OS_NAMES: Record<string, string> = {
  linux: "Linux",
  darwin: "macOS",
  windows: "Windows",
  freebsd: "FreeBSD",
};

export function osName(os: string | undefined): string | undefined {
  if (!os) return undefined;
  return OS_NAMES[os] ?? os;
}

export const matchWords = (match: string): string[] => match.split("-").filter(Boolean);

export function sortedDevices(devices: readonly Device[]): Device[] {
  return [...devices].sort(
    (a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id),
  );
}

export interface LentRow {
  id: string;
  name: string;
  extension?: string;
  account?: Account;
  lent: boolean;
  why?: string;
}

export function lentRows(lent: readonly LentAccount[], accounts: readonly Account[] | undefined): LentRow[] {
  const byId = new Map((accounts ?? []).map((a) => [a.id, a]));
  return lent.map((l) => {
    const a = byId.get(l.id);
    return {
      id: l.id,
      name: a ? accountName(a) : l.id,
      extension: a?.extension,
      account: a,
      lent: l.lent,
      why: l.why,
    };
  });
}

export type ConnectionTone = "good" | "warn" | "bad";

export function connectionTone(connection: Connection | undefined): ConnectionTone {
  if (connection === "online") return "good";
  if (connection === "connecting") return "warn";
  return "bad";
}

export const homeName = (home: LinkHome | undefined): string => home?.name || home?.address || "";

export const DEVICES_LOOKS = ["graph", "timeline", "cards", "list"] as const;
export type DevicesLook = (typeof DEVICES_LOOKS)[number];
export const isDevicesLook = (v: unknown): v is DevicesLook =>
  (DEVICES_LOOKS as readonly unknown[]).includes(v);

export type DeviceState = "online" | "offline" | "never";

export function deviceState(d: Pick<Device, "online" | "last_seen">): DeviceState {
  if (d.online) return "online";
  return d.last_seen ? "offline" : "never";
}

export interface MapDevice {
  device: Device;
  state: DeviceState;
  missing: string[];
  usable: LentRow[];
  blocked: LentRow[];
  requests?: number;
}

export interface CoreMap {
  home: { name: string; lent: LentRow[]; notLent: LentRow[] };
  devices: MapDevice[];
  asking: LinkRequest[];
}

export function coreMap(
  homeName: string,
  reply: Pick<DevicesReply, "devices" | "requests" | "accounts">,
  accounts: readonly Account[] | undefined,
): CoreMap {
  const rows = lentRows(reply.accounts, accounts);
  const lent = rows.filter((r) => r.lent);
  return {
    home: { name: homeName, lent, notLent: rows.filter((r) => !r.lent) },
    devices: sortedDevices(reply.devices).map((device) => {
      const missing = device.missing_providers ?? [];
      const blocked = lent.filter((r) => r.extension !== undefined && missing.includes(r.extension));
      return {
        device,
        state: deviceState(device),
        missing,
        usable: lent.filter((r) => !blocked.includes(r)),
        blocked,
        requests: device.requests?.last_hour,
      };
    }),
    asking: [...reply.requests].sort((a, b) => a.asked_at.localeCompare(b.asked_at)),
  };
}

export type MapPick = { kind: "home" } | { kind: "device"; id: string } | { kind: "request"; id: string };

export const pickKey = (p: MapPick): string => (p.kind === "home" ? "home" : `${p.kind}:${p.id}`);

export function pickStillThere(map: CoreMap, pick: MapPick | undefined): MapPick | undefined {
  if (!pick || pick.kind === "home") return pick;
  if (pick.kind === "device") return map.devices.some((d) => d.device.id === pick.id) ? pick : undefined;
  return map.asking.some((r) => r.id === pick.id) ? pick : undefined;
}

const HOUR_MS = 3_600_000;
const WEEK_MS = 7 * 24 * HOUR_MS;
export const TIMELINE_SPANS_MS = [HOUR_MS, 6 * HOUR_MS, 24 * HOUR_MS, WEEK_MS] as const;

const millis = (at: string | undefined): number | undefined => {
  if (!at) return undefined;
  const ms = Date.parse(at);
  return Number.isNaN(ms) ? undefined : ms;
};

function laneStart(d: MapDevice): number | undefined {
  if (d.state === "online") return millis(d.device.since) ?? millis(d.device.linked_at);
  if (d.state === "offline") return millis(d.device.last_seen);
  return millis(d.device.linked_at);
}

export function timelineSpan(map: CoreMap, now: number): number {
  const starts = [...map.devices.map(laneStart), ...map.asking.map((r) => millis(r.asked_at))].filter(
    (ms): ms is number => ms !== undefined,
  );
  const oldest = Math.max(0, ...starts.map((ms) => now - ms));
  return TIMELINE_SPANS_MS.find((span) => oldest <= span) ?? WEEK_MS;
}

export type Lane =
  | { kind: "online"; from: number; clipped: boolean }
  | { kind: "offline"; seen: number; clipped: boolean }
  | { kind: "never"; from: number; clipped: boolean }
  | { kind: "unknown" };

export function laneOf(d: MapDevice, now: number, span: number): Lane {
  const start = laneStart(d);
  if (start === undefined) return { kind: "unknown" };
  const at = (now - start) / span;
  const clipped = at > 1;
  const x = Math.min(1, Math.max(0, 1 - at));
  switch (d.state) {
    case "online":
      return { kind: "online", from: x, clipped };
    case "offline":
      return { kind: "offline", seen: x, clipped };
    case "never":
      return { kind: "never", from: x, clipped };
    default: {
      const _exhaustive: never = d.state;
      return _exhaustive;
    }
  }
}

export function askedAt(r: Pick<LinkRequest, "asked_at">, now: number, span: number): number {
  const ms = millis(r.asked_at) ?? now;
  return Math.min(1, Math.max(0, 1 - (now - ms) / span));
}

export interface MapCounts {
  online: number;
  offline: number;
  never: number;
  lacking: number;
}

export function mapCounts(map: CoreMap): MapCounts {
  return {
    online: map.devices.filter((d) => d.state === "online").length,
    offline: map.devices.filter((d) => d.state === "offline").length,
    never: map.devices.filter((d) => d.state === "never").length,
    lacking: map.devices.filter((d) => d.missing.length > 0).length,
  };
}
