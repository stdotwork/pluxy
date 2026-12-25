import type { Host } from "../host";
import type { ChainStep } from "./chains";

export interface RouteVia {
  alias?: string;
  prefix?: string;
  unlisted?: boolean;
}

export interface RouteQuota {
  label?: string;
  left_percent: number;
  resets_at?: string;
  read_at: string;
}

export interface RouteExtension {
  state: string;
  until?: string;
  why?: string;
}

export interface RouteRank {
  reset?: string;
  window_seconds?: number;
  full_until?: string;
}

export interface RouteStep {
  id: string;
  name?: string;
  step?: number;
  account: string;
  provider: string;
  model: string;
  priority: number;
  pick: string;
  via?: RouteVia;
  check?: boolean;
  rank?: RouteRank;
  quota?: RouteQuota;
  extension?: RouteExtension;
}

export interface RouteLeftOut {
  id: string;
  name?: string;
  step?: number;
  account: string;
  provider?: string;
  model?: string;
  state: string;
  until?: string;
  reason: string;
  why?: string;
  rule?: string;
}

export interface ProviderOff {
  provider: string;
  state: string;
  accounts: string[];
}

export interface RouteBound {
  id: string;
  name?: string;
  account: string;
  model: string;
  expires: string;
}

export interface RouteKey {
  id?: string;
  label?: string;
  tool?: string;
  ends_at?: string;
  ended?: boolean;
}

export interface RoutePlan {
  model: string;
  key?: RouteKey;
  account?: string;
  session?: string;
  virtual?: string;
  fallback?: boolean;
  chain?: ChainStep[];
  strategy: string;
  decided_by?: string;
  affinity: boolean;
  bound?: RouteBound;
  tries_at_most?: number;
  order: RouteStep[];
  left_out: RouteLeftOut[];
  providers_off?: ProviderOff[];
}

export const routeApi = (host: Host) => ({
  route: (model: string, account?: string, session?: string, key?: string) => {
    const query = new URLSearchParams({ model });
    if (account) query.set("account", account);
    if (session) query.set("session", session);
    if (key) query.set("key", key);
    return host.call<unknown>("GET", `/route?${query}`);
  },
});

const isRow = (row: unknown) =>
  typeof row === "object" && row !== null && "id" in row && typeof row.id === "string";

export function isRoutePlan(body: unknown): body is RoutePlan {
  if (typeof body !== "object" || body === null) return false;
  return (
    "model" in body &&
    typeof body.model === "string" &&
    "order" in body &&
    Array.isArray(body.order) &&
    body.order.every(isRow) &&
    "left_out" in body &&
    Array.isArray(body.left_out) &&
    body.left_out.every(isRow)
  );
}
