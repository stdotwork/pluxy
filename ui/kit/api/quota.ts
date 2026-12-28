import type { Host } from "../host";
import { one } from "./path";

export interface QuotaLimit {
  id: string;
  label?: string;
  used_percent?: number;
  used?: number;
  limit?: number;
  remaining?: number;
  unit?: string;
  unlimited?: boolean;
  resets_at?: number;
  window_seconds?: number;
  models?: string[];
  feature?: boolean;
  paid?: boolean;
  note?: string;
}

export interface QuotaReset {
  id: string;
  label?: string;
  left?: number;
  expires_at?: number;
  usable: boolean;
  reason?: string;
  clears?: string[];
}

export interface Quota {
  plan?: string;
  plan_tier?: string;
  plan_ends_at?: number;
  limits: QuotaLimit[];
  resets?: QuotaReset[];
}

export interface QuotaReply {
  fresh_for_ms?: number;
  estimated_depletion?: Record<string, number>;
  quota: Quota;
  fetched_at: string;
}

export interface QuotaHistory {
  account: string;
  readings: QuotaReply[];
}

export const quotaApi = (host: Host) => ({
  quota: (id: string, maxAgeSeconds?: number, signal?: AbortSignal) =>
    host.call<QuotaReply>(
      "GET",
      `/accounts/${one(id)}/quota${maxAgeSeconds ? `?max_age=${maxAgeSeconds}s` : ""}`,
      undefined,
      signal && { signal },
    ),
  quotaHistory: (id: string, since: string) =>
    host.call<QuotaHistory>("GET", `/accounts/${one(id)}/quota/history?since=${since}`),
});
