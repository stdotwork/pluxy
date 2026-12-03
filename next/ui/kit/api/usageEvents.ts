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
  failed: boolean;
  status?: number;
  error_code?: string;
  chain_step?: number;
  why?: string;
  attempts?: number;
  tried?: UsageTried[];
  left_out?: UsageLeftOut[];
  latency_ms: number;
  ttft_ms?: number;
  account_kind?: string;
  tokens: UsageTokens;
  cost_usd?: number;
  cost_missing?: "no_price" | "no_tokens";
  price?: AppliedPrice;
}

export interface PriceRates {
  input: number;
  output: number;
  cache_read?: number;
  cache_write?: number;
  reasoning?: number;
}

export interface AppliedPrice extends PriceRates {
  model: string;
  source: string;
  above_tokens?: number;
}

export interface UsageTried {
  account: string;
  provider: string;
  model?: string;
  result: string;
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
  events: UsageEvent[];
  next: number;
  more: boolean;
  lost: boolean;
}

export type UsageFilters = Partial<
  Record<"since" | "model" | "provider" | "account" | "key_id" | "failed" | "error_code", string>
>;

const filtered = (filters: UsageFilters, query: URLSearchParams) => {
  for (const [key, value] of Object.entries(filters)) if (value?.trim()) query.set(key, value.trim());
  return query;
};

export const usageEventsApi = (host: Host) => ({
  usageEvents: (filters: UsageFilters, after: number) => {
    const query = filtered(filters, new URLSearchParams({ after: String(after), limit: "1000" }));
    return host.call<UsageEventsReply>("GET", `/usage/events?${query}`);
  },
  usageEventsBefore: (filters: UsageFilters, before: number, limit: number) => {
    const query = filtered(filters, new URLSearchParams({ before: String(before), limit: String(limit) }));
    return host.call<UsageEventsReply>("GET", `/usage/events?${query}`);
  },
});
