import type { Host } from "../host";

export interface UsageTokens {
  input_tokens?: number;
  output_tokens?: number;
  reasoning_tokens?: number;
  cached_tokens?: number;
  cache_creation_tokens?: number;
  total_tokens?: number;
}

export interface UsageEvent {
  seq: number;
  id?: string;
  timestamp: string;
  endpoint?: string;
  stream?: boolean;
  model: string;
  upstream_model?: string;
  served_model?: string;
  provider?: string;
  account?: string;
  account_name?: string;
  key_id?: string;
  label?: string;
  package?: string;
  device?: string;
  device_name?: string;
  failed: boolean;
  reply_note?: "empty" | "reasoning_only";
  status?: number;
  error_code?: string;
  error?: string;
  chain_step?: number;
  chain_model?: string;
  why?: string;
  pinned_account?: string;
  attempts?: number;
  tried?: UsageTried[];
  left_out?: UsageLeftOut[];
  latency_ms: number;
  ttft_ms?: number;
  account_kind?: string;
  paid_extra?: boolean;
  service_tier?: string;
  cost_reason?: string;
  tokens: UsageTokens;
  cost_usd?: number;
  cost_missing?: "no_price" | "no_tokens";
  cost_source?: "upstream";
  cost_estimated?: boolean;
  price?: AppliedPrice;
}

export interface PriceRates {
  input: number;
  output: number;
  cache_read?: number;
  cache_write?: number;
  cache_write_1h?: number;
  reasoning?: number;
}

export interface AppliedPrice extends PriceRates {
  model: string;
  source: string;
  above_tokens?: number;
  multiplier?: number;
  tools_usd?: number;
  media_usd?: number;
}

export interface UsageTried {
  account: string;
  provider: string;
  model?: string;
  result: string;
  start_ms?: number;
  took_ms?: number;
}

export interface UsageLeftOut {
  account: string;
  provider?: string;
  model?: string;
  state: string;
  until?: string;
}

export interface UsageEventsReply {
  enabled?: boolean;
  trace?: string;
  events: UsageEvent[];
  next: number;
  more: boolean;
  lost: boolean;
}

export type UsageFilters = Partial<
  Record<
    | "trace"
    | "since"
    | "until"
    | "weekday"
    | "hour"
    | "hour_basis"
    | "zone"
    | "model"
    | "provider"
    | "account"
    | "key_id"
    | "device"
    | "failed"
    | "error_code"
    | "min_wait_ms",
    string
  >
>;

const filtered = (filters: UsageFilters, query: URLSearchParams) => {
  for (const [key, value] of Object.entries(filters)) if (value?.trim()) query.set(key, value.trim());
  return query;
};

export const usageEventsApi = (host: Host) => ({
  usageEventsBefore: (filters: UsageFilters, before: number, limit: number, signal?: AbortSignal) => {
    const query = filtered(filters, new URLSearchParams({ before: String(before), limit: String(limit) }));
    return host.call<UsageEventsReply>("GET", `/usage/events?${query}`, undefined, signal && { signal });
  },
});
