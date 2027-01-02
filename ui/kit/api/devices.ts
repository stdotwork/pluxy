import type { EventSignal } from "../events";
import type { Host } from "../host";
import type { Gate } from "./packages";
import { one } from "./path";

export interface Linking {
  open: boolean;
  until?: string;
}

export interface DeviceUpdate {
  allowed: boolean;
  state: string;
  latest?: string;
}

export interface Device {
  group?: string;
  access_revision?: string;
  client_key_ids?: string[];
  update?: DeviceUpdate;
  id: string;
  name: string;
  os?: string;
  version?: string;
  match: string;
  code?: string;
  linked_at: string;
  online: boolean;
  since?: string;
  last_seen?: string;
  address?: string;
  missing_providers?: string[];
  missing_reported_at?: string;
  providers?: MissingProvider[];
  limited_to?: string[];
  held_back?: { accounts?: number; keys?: number };
  requests?: DeviceRequests;
  status?: DeviceStatus;
}

export const PROVIDER_STATES = [
  "queued",
  "installing",
  "failed",
  "needs_ok",
  "needs_update",
  "unavailable",
  "off",
  "not_running",
] as const;
export type ProviderState = (typeof PROVIDER_STATES)[number];

export interface MissingProvider {
  id: string;
  title?: string;
  state: ProviderState | (string & {});
  why?: string;
  retry_at?: string;
  gate?: Gate;
}

export interface ProviderConsent {
  id: string;
  sha256: string;
}

type RoutingState = "unknown" | "applying" | "applied" | "rejected" | "incompatible" | "failed";

export interface DeviceStatus {
  current?: boolean;
  routing_state?: RoutingState;
  routing_current?: boolean;
  tools?: { id: string; name: string; state: string }[];
  reported_at: string;
  accounts: DeviceAccount[];
  more_accounts?: number;
  packages: DevicePackage[];
  more_packages?: number;
}

export interface DeviceAccount {
  id: string;
  home_account_id?: string;
  name: string;
  label?: string;
  extension?: string;
  source: string;
  state: string;
  reason?: string;
  disabled?: boolean;
  quota_only?: boolean;
}

export interface DevicePackage {
  id: string;
  version?: string;
  state: string;
  error?: string;
}

export interface DeviceRequests {
  last_hour: number;
  today: number;
}

export interface LinkRequest {
  id: string;
  core_id: string;
  name: string;
  os?: string;
  version?: string;
  match: string;
  address?: string;
  replaces?: string;
  limited_to?: string[] | null;
  asked_at: string;
  expires_at: string;
}

export interface LentAccount {
  id: string;
  lent: boolean;
  why?: string;
}

export type AddressKind = "tailnet" | "home" | "other";
export type NoAddressWhy = "loopback" | "needs_https" | "no_address";

export interface HomeAddress {
  url: string;
  kind: AddressKind;
}

export interface JoinCode {
  id: string;
  created_at: string;
  expires_at: string;
  computers: number;
  joined: number;
  limited_to?: string[];
}

export interface JoinCodeAsk {
  computers?: number;
  seconds?: number;
  address?: string;
  limited_to?: string[];
}

export interface JoinCodeMade {
  code: JoinCode;
  join: string;
}

export interface ApprovalGroup {
  name: string;
  revision: string;
  limited_to: string[] | null;
  client_key_ids: string[] | null;
}

export interface DevicesReply {
  group_revisions?: Record<string, string>;
  group_access_revisions?: boolean;
  approval_groups?: ApprovalGroup[];
  renewal_pause?: string;
  linking: Linking;
  devices: Device[];
  requests: LinkRequest[];
  codes?: JoinCode[];
  accounts: LentAccount[];
  addresses: HomeAddress[];
  reachable: boolean;
  why?: NoAddressWhy;
  note?: NetworkNote;
  sign_ins_folder?: string;
}

export interface LentKey {
  id: string;
  extension?: string;
  name?: string;
  why?: string;
}

export interface DeviceRemoved {
  device: Device;
  keys?: LentKey[];
}

export interface DeviceLimited {
  device: Device;
  keys?: LentKey[];
}

export interface ComputerRequest {
  id: string;
  started_at: string;
  model?: string;
  provider?: string;
  account?: string;
  key_id?: string;
  label?: string;
}

export interface ComputersRunning {
  computer: string;
  running: ComputerRequest[];
}

export interface ComputerUse {
  provider?: string;
  account?: string;
  key_id?: string;
  label?: string;
  requests: number;
  failed?: number;
}

export interface ComputerTraffic {
  computer: string;
  name?: string;
  requests: number;
  hourly: number[];
  uses: ComputerUse[];
  running: ComputerRequest[];
}

export interface ComputersTraffic {
  since: string;
  hours: number;
  computers: ComputerTraffic[];
}

export type LinkState = "none" | "waiting" | "linked";
export type Connection = "online" | "connecting" | "offline";
export type EndedWhy = "unlinked_by_home" | "unlinked" | "declined" | "expired" | "failed";

export interface LinkHome {
  core_id: string;
  name: string;
  address: string;
  version?: string;
}

export interface LinkEnded {
  why: EndedWhy;
  at: string;
  home?: LinkHome;
  message?: string;
  moved_to?: string;
}

export interface KnownAddress {
  url: string;
  kind?: AddressKind;
  given?: boolean;
  in_use?: boolean;
  error?: string;
}

export interface LinkAttempt {
  started_at: string;
  ended_at?: string;
  join_code?: boolean;
  address?: string;
  code?: string;
  error?: string;
}

export interface LinkStatus {
  usage_pending?: number;
  routing_sync?: {
    state: RoutingState;
    last_applied_at?: string;
  };
  switch_revision?: string;
  switch_with_code?: boolean;
  reconnect_revision?: string;
  update?: DeviceUpdate;
  state: LinkState;
  core_id: string;
  name: string;
  os?: string;
  home?: LinkHome;
  match?: string;
  expires_at?: string;
  linked_at?: string;
  connection?: Connection;
  since?: string;
  last_error?: string;
  addresses?: KnownAddress[];
  ended?: LinkEnded;
  attempt?: LinkAttempt;
  providers?: MissingProvider[];
  accounts_here?: AccountHere[];
}

export interface AccountHere {
  id: string;
  name: string;
  only_here: boolean;
  going?: boolean;
  not_moved?: string;
}

export interface HomeComputer {
  id: string;
  name: string;
  os?: string;
  version?: string;
  home?: boolean;
  online: boolean;
  since?: string;
  last_seen?: string;
  linked_at?: string;
  traffic: ComputerTraffic;
}

export interface HomeComputers {
  since: string;
  hours: number;
  computers: HomeComputer[];
  at?: string;
  why?: "away" | "limited" | "older_home";
}

export interface MoveHomeReply {
  home: LinkHome;
  sign_ins_travel: boolean;
  moved: boolean;
  sign_ins: string[];
  unlinked: string[];
}

export interface UnlinkReply extends LinkStatus {
  home_told: boolean;
}

export interface TakeOverReply {
  renewal_pause?: string;
  accounts: string[];
  moves_cancelled?: string[];
  unlinked: boolean;
  home_told: boolean;
}

export interface HomeNearby {
  core_id: string;
  name: string;
  machine: string;
  os?: string;
  address: string;
  link: "open" | "closed";
  method: string;
  method_label: string;
  duplicate_id: boolean;
}

export interface NetworkNote {
  code: string;
  message: string;
  fix?: string;
}

export interface HomesNote extends NetworkNote {
  code: "no_network" | "no_machines" | "https_only";
}

export interface HomesNearby {
  homes: HomeNearby[];
  online: number;
  checked: number;
  unanswered: number;
  complete: boolean;
  note?: HomesNote;
}

export const DEVICES_CHANGED = "devices.changed";
export const DEVICE_ASKED = "device.asked";
export const LINK_CHANGED = "link.changed";
export const COMPUTERS_RUNNING = "computers.running";

export function deviceUsageArrived(signal: EventSignal): boolean {
  if (signal.kind !== "event" || signal.event.type !== DEVICES_CHANGED) return false;
  const { data } = signal.event;
  return typeof data === "object" && data !== null && "usage" in data && data.usage === true;
}

export const devicesApi = (host: Host) => ({
  devices: () => host.call<DevicesReply>("GET", "/devices"),
  openLinking: (seconds?: number) =>
    host.call<Linking>("POST", "/devices/linking", seconds === undefined ? {} : { seconds }),
  closeLinking: () => host.call<Linking>("DELETE", "/devices/linking"),
  makeJoinCode: (ask: JoinCodeAsk) => host.call<JoinCodeMade>("POST", "/devices/codes", ask),
  revokeJoinCode: (id: string) => host.call<undefined>("DELETE", `/devices/codes/${one(id)}`),
  approveRequest: (id: string, choice?: string[] | null | { group_revision: string }) =>
    host.call<{ device: Device }>(
      "POST",
      `/devices/requests/${one(id)}/approve`,
      choice === null || Array.isArray(choice) ? { limited_to: choice } : choice,
    ),
  declineRequest: (id: string) => host.call<undefined>("POST", `/devices/requests/${one(id)}/decline`),
  homeComputers: () => host.call<HomeComputers>("GET", "/link/computers"),
  keepHome: () => host.call("POST", "/home/keep"),
  moveHome: (join: string, check: boolean) => host.call<MoveHomeReply>("POST", "/home/move", { join, check }),
  computersTraffic: () => host.call<ComputersTraffic>("GET", "/devices/traffic"),
  renameDevice: (id: string, name: string) =>
    host.call<{ device: Device }>("PATCH", `/devices/${one(id)}`, { name }),
  limitDevice: (id: string, accounts: string[] | null, access_revision?: string) =>
    host.call<DeviceLimited>("PATCH", `/devices/${one(id)}`, {
      limited_to: accounts,
      ...(access_revision !== undefined && { access_revision }),
    }),
  removeDevice: (id: string) => host.call<DeviceRemoved>("DELETE", `/devices/${one(id)}`),
  saveDeviceGroup: (
    name: string,
    devices: string[],
    limited_to: string[] | null,
    clientKeys: string[] | null,
    group_revision?: string,
    access_revisions?: Record<string, string>,
  ) =>
    host.call<{ changed: DeviceLimited[] }>("PUT", "/devices/group", {
      name,
      ...(group_revision !== undefined && { group_revision }),
      ...(access_revisions && { access_revisions }),
      devices,
      limited_to,
      ...(devices.length
        ? clientKeys === null
          ? { all_client_keys: true }
          : { client_key_ids: clientKeys }
        : {}),
    }),
  updateDevice: (id: string) => host.call<undefined>("POST", `/devices/${one(id)}/update`),
  allowDeviceUpdates: (home_id: string, allow: boolean) =>
    host.call<LinkStatus>("PUT", "/link/updates", { home_id, allow }),
  installOnDevice: (id: string) => host.call<{ device: Device }>("POST", `/devices/${one(id)}/providers`),
  installHere: (allow?: ProviderConsent[]) =>
    host.call<LinkStatus>("POST", "/link/providers", allow ? { allow } : {}),
  linkStatus: () => host.call<LinkStatus>("GET", "/link"),
  reconnectHome: (revision: string, signal?: AbortSignal) =>
    host.call<undefined>("POST", `/link/reconnect/${one(revision)}`, undefined, { signal }),
  homesNearby: () => host.call<HomesNearby>("GET", "/link/homes"),
  linkToHome: (address: string, name?: string) =>
    host.call<LinkStatus>("POST", "/link", name ? { address, name } : { address }),
  unlink: () => host.call<UnlinkReply>("DELETE", "/link"),
  switchHome: (revision: string, address: string, name?: string) =>
    host.call<LinkStatus>("POST", `/link/switch/${one(revision)}`, name ? { address, name } : { address }),
  takeOver: (accounts: unknown[]) => host.call<TakeOverReply>("POST", "/home/take-over", { accounts }),
});
