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
  reasoning?: number;
}

export interface CoreSettings {
  routing: {
    strategy: string;
    "session-affinity": boolean;
    "session-affinity-ttl": string;
    "force-model-prefix": boolean;
    retry: {
      "request-retry": number | null;
      "max-retry-credentials": number;
      "max-retry-interval": number;
    };
    cooldown: {
      "disable-cooling": boolean;
      "transient-error-cooldown-seconds": number;
      "quota-response-mode": "retryable" | "usage-limit";
    };
    timeouts?: {
      header_ms?: number;
      idle_ms?: number;
      total_ms?: number;
    };
    nonstream_keepalive_ms: number;
    pause_provider_after: number;
    max_provider_attempts: number;
  };
  observability: {
    logs: {
      "logging-to-file": boolean;
      "logs-max-total-size-mb": number;
      "request-log": boolean;
      "error-logs-max-files": number;
    };
    usage: { "usage-statistics-enabled": boolean; keep_days: number };
  };
  models: { catalogue_refresh: boolean; prices: Record<string, ModelPrice> };
  packages: { update_check: boolean; auto_update: boolean };
  token_count_estimate: boolean;
  "proxy-url": string;
  "trusted-proxies": string[];
  model_names: Record<string, ModelNamesEntry>;
  payload?: PayloadRules;
  management_allow_remote: boolean;
  listen: string;
  listen_after_restart?: string;
  tls: { enable: boolean; cert: string; key: string };
  tls_after_restart?: { enable: boolean; cert: string; key: string };
  from_this_computer: boolean;
  hash?: string;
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
  routingStrategies: () => host.call<RoutingStrategies>("GET", "/routing/strategies"),
  changeCoreSettings: (change: SettingsChange) =>
    answerWithin(
      host.call<CoreSettings>("PATCH", "/settings", change),
      SETTINGS_ANSWER_MS,
      t("writeLate", { seconds }),
    ),
});
