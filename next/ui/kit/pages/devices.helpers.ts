import type { Account } from "../api/accounts";
import type {
  Connection,
  Device,
  DevicesReply,
  HomeAddress,
  LentAccount,
  LinkHome,
  LinkStatus,
  NoAddressWhy,
} from "../api/devices";
import { isLoopbackHost } from "../loopback";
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
  | { kind: "closed"; why: NoAddressWhy };

export function linkAddress(
  reachedAt: string | undefined,
  devices: Pick<DevicesReply, "addresses" | "why">,
): LinkAddress {
  if (devices.addresses.length > 0) return { kind: "listed", addresses: devices.addresses };
  if (reachedAt) {
    try {
      const u = new URL(reachedAt);
      if (!isLoopbackHost(u.hostname)) return { kind: "reached", address: u.origin };
    } catch {}
  }
  return { kind: "closed", why: devices.why ?? "no_address" };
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
