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
  tokens?: UsageTokenTotals;
}

export interface UsageBucket {
  start: string;
  requests: number;
  failure_count: number;
  total_tokens: number;
}

export interface UsageSummary extends Omit<UsageGroup, "name" | "provider"> {
  enabled: boolean;
  models: UsageGroup[];
  providers: UsageGroup[];
  accounts: UsageGroup[];
  keys: UsageGroup[];
  bucket_seconds: number;
  series: UsageBucket[];
  write_errors?: number;
  dropped?: number;
  oldest?: string;
}

export const usageApi = (host: Host) => ({
  usage: (query: string) => host.call<UsageSummary>("GET", `/usage?${query}`),
});
