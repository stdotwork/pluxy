import type { Host } from "../host";

export interface UsageTokenTotals {
  input_tokens: number;
  output_tokens: number;
  reasoning_tokens: number;
  cached_tokens: number;
  cache_creation_tokens: number;
  total_tokens: number;
}

export interface UsageGroup {
  name: string;
  label?: string;
  provider?: string;
  total_requests: number;
  success_count: number;
  failure_count: number;
  success_rate: number;
  average_latency_ms?: number;
  average_ttft_ms?: number;
  ttft_requests?: number;
  tokens?: UsageTokenTotals;
  cost_usd?: number;
  subscription_cost_usd?: number;
  unpriced_requests?: number;
  unpriced_subscription_requests?: number;
}

export interface UsageBucket
  extends Pick<UsageGroup, "unpriced_requests" | "unpriced_subscription_requests"> {
  start: string;
  requests: number;
  failure_count: number;
  total_tokens: number;
  cost_usd?: number;
  subscription_cost_usd?: number;
}

export type UsageDimension = "model" | "provider" | "account" | "key" | "device";

export interface UsageSplit {
  name: string;
  label?: string;
  provider?: string;
  series: UsageBucket[];
}

export interface UsageFlow {
  device?: string;
  key?: string;
  provider?: string;
  requests: number;
  failure_count: number;
  total_tokens: number;
}

export interface UsageClockHour
  extends Pick<UsageGroup, "unpriced_requests" | "unpriced_subscription_requests"> {
  weekday: number;
  hour: number;
  requests: number;
  failure_count: number;
  total_tokens: number;
  cost_usd: number;
  subscription_cost_usd: number;
}

export interface UsageSummary extends Omit<UsageGroup, "name" | "provider"> {
  enabled: boolean;
  models: UsageGroup[];
  providers: UsageGroup[];
  accounts: UsageGroup[];
  keys: UsageGroup[];
  devices?: UsageGroup[];
  bucket_seconds: number;
  series: UsageBucket[];
  split?: UsageSplit[];
  flows?: UsageFlow[];
  clock?: UsageClockHour[];
  day_basis?: "local" | "approximate";
  clock_basis?: "utc_hour";
  write_errors?: number;
  dropped?: number;
  oldest?: string;
  kept_since?: string;
}

export const usageApi = (host: Host) => ({
  usage: (query: string) => host.call<UsageSummary>("GET", `/usage?${query}`),
});
