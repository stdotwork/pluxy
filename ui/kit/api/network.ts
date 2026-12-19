import type { Host } from "../host";
import type { HomeAddress } from "./devices";
import { one } from "./path";

export interface NetworkProblem {
  code: string;
  message: string;
  fix?: string;
}

export interface NetworkPeer {
  name: string;
  addresses: string[] | null;
  online: boolean;
  os?: string;
}

export type ShareState = "off" | "on" | "trouble";

export interface NetworkShare {
  state: ShareState;
  url?: string;
  target?: string;
  since?: string;
  checked_at?: string;
  problem?: NetworkProblem;
}

export interface LocalDetail {
  listen: string;
  scheme: string;
}

export interface TailscaleNode {
  name: string;
  dns_name?: string;
  ips: string[] | null;
  os?: string;
  online: boolean;
}

export interface TailscaleDetail {
  program?: string;
  version?: string;
  tailnet?: string;
  magic_dns: boolean;
  https: boolean;
  login_url?: string;
  self?: TailscaleNode;
}

export interface NetworkMethod {
  id: string;
  label: string;
  state: string;
  problem?: NetworkProblem;
  notes: NetworkProblem[] | null;
  addresses: HomeAddress[] | null;
  peers: NetworkPeer[] | null;
  share?: NetworkShare;
  detail?: unknown;
}

export interface NetworkStatus {
  methods: NetworkMethod[];
}

export const networkApi = (host: Host) => ({
  network: () => host.call<NetworkStatus>("GET", "/network"),
  share: (method: string) => host.call<NetworkMethod>("POST", `/network/${one(method)}/share`),
  unshare: (method: string) => host.call<NetworkMethod>("DELETE", `/network/${one(method)}/share`),
});
