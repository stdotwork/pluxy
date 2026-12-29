import type { Account } from "../api/accounts";
import type {
  Device,
  DeviceAccount,
  DevicesReply,
  HomeAddress,
  JoinCode,
  LentAccount,
  LinkHome,
  LinkStatus,
  NetworkNote,
  NoAddressWhy,
} from "../api/devices";
import { isEveryHost, isLoopbackHost } from "../loopback";
import { accountName } from "../parts/account";
import { strings } from "../strings";

const t = strings("deviceSharing", {
  selected: "{count} of {total} set to receive it",
});

export function homeAccountId(a: DeviceAccount) {
  return a.source === "home" ? (a.home_account_id ?? a.id) : undefined;
}

export function selectsAccount(device: Device, id: string | undefined): boolean {
  return !device.limited_to || (id !== undefined && device.limited_to.includes(id));
}

export function recipientSummary(devices: readonly Device[], id: string): string {
  return t("selected", { count: devices.filter((d) => selectsAccount(d, id)).length, total: devices.length });
}

export function isHome(devices: DevicesReply): boolean {
  return (
    devices.linking.open ||
    devices.devices.length > 0 ||
    devices.requests.length > 0 ||
    (devices.codes ?? []).length > 0
  );
}

export function onThisComputer(reachedAt: string | undefined): boolean {
  if (!reachedAt || !URL.canParse(reachedAt)) return true;
  return isLoopbackHost(new URL(reachedAt).hostname);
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

export function withPort(address: string): string {
  if (!URL.canParse(address)) return address;
  const u = new URL(address);
  return u.protocol === "http:" && u.port === "" ? `${u.origin}:80` : address;
}

export function pageAddress(reachedAt: string | undefined): string | undefined {
  const page = linkAddress(reachedAt, { addresses: [] });
  return page.kind === "reached" ? withPort(page.address) : undefined;
}

export const linkCommand = (address: string) => `pluxy link ${withPort(address)}`;
export const joinCommand = (code: string) => `pluxy link ${code}`;

export interface LinkInput {
  address: string;
  joins: boolean;
}

export function readLinkInput(typed: string): LinkInput {
  const address = typed.trim().replace(/^\S*pluxy(?:\.exe)?\s+link\s+/i, "");
  return { address, joins: address.startsWith("pxj_") };
}

export const linkingNow = (link: LinkStatus): boolean =>
  link.state === "none" && link.attempt !== undefined && !link.attempt.ended_at;

export type CodeEnd = "used" | "expired" | "revoked" | "other";

export function codeEnd(message: string | undefined): CodeEnd {
  if (message?.includes("every computer")) return "used";
  if (message?.includes("ran out")) return "expired";
  if (message?.includes("was revoked")) return "revoked";
  return "other";
}

export interface CodeProgress {
  live: boolean;
  joined: number;
  arrived: Device[];
}

const newSince = (before: readonly Device[]) => (d: Device) =>
  !before.some((was) => was.id === d.id && was.linked_at === d.linked_at);

export const approvedSince = (devices: readonly Device[], before: readonly Device[]): Device[] =>
  devices.filter((d) => !d.code && newSince(before)(d));

export function codeProgress(
  code: JoinCode,
  reply: Pick<DevicesReply, "devices" | "codes">,
  before: readonly Device[],
  wasListed: boolean,
): CodeProgress {
  const listed = reply.codes?.find((c) => c.id === code.id);
  const joined = Math.max(listed?.joined ?? 0, reply.devices.filter((d) => d.code === code.id).length);
  return {
    live: listed !== undefined || (!wasListed && joined < code.computers),
    joined,
    arrived: reply.devices.filter((d) => (d.code ? d.code === code.id : newSince(before)(d))),
  };
}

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

export function sharingRows(lent: readonly LentAccount[] = [], accounts: readonly Account[] = []) {
  const offered = new Map(lent.map((row) => [row.id, row]));
  for (const { id, source } of accounts) {
    if (source === "login" && !offered.has(id)) offered.set(id, { id, lent: false });
  }
  const accessRows = lentRows([...offered.values()], accounts);
  const accountRows = accessRows.filter(({ account }) => account?.source === "login" && !account.disabled);
  return { accessRows, accountRows };
}

export const homeName = (home: LinkHome | undefined): string => home?.name || home?.address || "";

export type DeviceState = "online" | "offline" | "never";

export function deviceState(d: Pick<Device, "online" | "last_seen">): DeviceState {
  if (d.online) return "online";
  return d.last_seen ? "offline" : "never";
}
