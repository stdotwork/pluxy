import { answerWithin, type Host } from "../host";
import { strings } from "../strings";

export interface ModelAlias {
  name: string;
  alias: string;
  fork?: boolean;
  display_name?: string;
  force_mapping?: boolean;
}

export interface ModelNamesEntry {
  model_alias?: ModelAlias[];
  excluded_models?: string[];
}

export interface PayloadModel {
  name?: string;
  protocol?: string;
  headers?: Record<string, string>;
  "from-protocol"?: string;
  match?: Record<string, unknown>[];
  "not-match"?: Record<string, unknown>[];
  exist?: string[];
  "not-exist"?: string[];
}

export interface PayloadRule {
  models?: PayloadModel[];
  params?: Record<string, unknown>;
}

export interface PayloadFilterRule {
  models?: PayloadModel[];
  params?: string[];
}

export interface PayloadRules {
  default?: PayloadRule[];
  "default-raw"?: PayloadRule[];
  override?: PayloadRule[];
  "override-raw"?: PayloadRule[];
  filter?: PayloadFilterRule[];
}

export interface ModelPrice {
  input: number;
  output: number;
  cache_read?: number;
  cache_write?: number;
  cache_write_1h?: number;
  reasoning?: number;
}

export interface StaleClient {
  id: string;
  name: string;
  config?: string;
  can_connect?: boolean;
  connected_by_pluxy?: boolean;
  quota_source?: boolean;
}

export interface CoreSettings {
  routing: {
    strategy: string;
    session_affinity: { enabled: boolean; ttl_ms: number };
    force_model_prefix: boolean;
    max_attempts: number;
    max_accounts: number;
    max_wait_ms: number;
    request_retry: number | null;
    disable_cooling: boolean;
    transient_error_cooldown_ms: number;
    quota_response_mode: "retryable" | "usage-limit";
    timeouts?: {
      header_ms?: number;
      idle_ms?: number;
      total_ms?: number;
    };
    nonstream_keepalive_ms: number;
    pause_provider_after: number;
    max_provider_attempts: number;
    quota_refresh_ms: number;
    explain: boolean;
  };
  logs: {
    to_file: boolean;
    max_total_size_mb: number;
    request_log: boolean;
    error_logs_max_files: number;
  };
  usage: { enabled: boolean; max_events: number; max_age_ms: number; keep_days: number };
  models: { catalogue_refresh: boolean; prices: Record<string, ModelPrice> };
  packages: { update_check: boolean; auto_update: boolean };
  update: { check: boolean };
  drop_policy: "report" | "reject";
  token_count_estimate: boolean;
  proxy_url: string;
  trusted_proxies: string[];
  cors: { allowed_origins: string[] };
  tools: { env: Record<string, string> };
  extensions: Record<string, ModelNamesEntry>;
  payload?: PayloadRules;
  management_allow_remote: boolean;
  listen: string;
  listen_after_restart?: string;
  tls: { enable: boolean; cert: string; key: string };
  tls_after_restart?: { enable: boolean; cert: string; key: string };
  from_this_computer: boolean;
  can_restart?: boolean;
  stale_clients?: StaleClient[];
  hash?: string;
}

export interface SettingInfo {
  name: string;
  type: "boolean" | "integer" | "string" | "list" | "object";
  unit?: string;
  values?: string[];
  min?: number;
  max?: number;
  default: unknown;
  restart?: boolean;
  about: string;
  yaml?: string;
  home?: string;
}

export interface CoreSettingsSchema {
  settings: SettingInfo[];
}

type Change<T> = { [K in keyof T]?: T[K] extends Record<string, unknown> ? Change<T[K]> : T[K] };

export type SettingsChange = Change<Omit<CoreSettings, "hash">> & { base_hash?: string };

export interface RoutingStrategy {
  id: string;
  title: string;
  summary: string;
  package?: string;
  built_in?: boolean;
  selected?: boolean;
}

export interface RoutingStrategies {
  strategies: RoutingStrategy[];
  selected: string;
  in_use: string;
}

export const SETTINGS_ANSWER_MS = 30_000;

const t = strings("settingsApi", {
  readLate:
    "pluxy did not send its settings within {seconds} seconds; check that it is running, then try again",
  writeLate:
    "pluxy did not answer within {seconds} seconds, so the change may or may not have been saved; refresh to see what is saved, then try again",
});

const seconds = SETTINGS_ANSWER_MS / 1000;

export const settingsApi = (host: Host) => ({
  coreSettings: () =>
    answerWithin(host.call<CoreSettings>("GET", "/settings"), SETTINGS_ANSWER_MS, t("readLate", { seconds })),
  settingsSchema: () => host.call<CoreSettingsSchema>("GET", "/settings/schema"),
  routingStrategies: () => host.call<RoutingStrategies>("GET", "/routing/strategies"),
  changeCoreSettings: (change: SettingsChange) =>
    answerWithin(
      host.call<CoreSettings>("PATCH", "/settings", change),
      SETTINGS_ANSWER_MS,
      t("writeLate", { seconds }),
    ),
});
