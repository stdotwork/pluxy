import type { Host } from "../host";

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
  };
  observability: {
    logs: {
      "logging-to-file": boolean;
      "logs-max-total-size-mb": number;
      "request-log": boolean;
      "error-logs-max-files": number;
    };
    usage: { "usage-statistics-enabled": boolean };
  };
  token_count_estimate: boolean;
  "proxy-url": string;
  management_allow_remote: boolean;
  listen: string;
  listen_after_restart?: string;
  from_this_computer: boolean;
}

type Change<T> = { [K in keyof T]?: T[K] extends Record<string, unknown> ? Change<T[K]> : T[K] };

export type SettingsChange = Change<CoreSettings>;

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

export const settingsApi = (host: Host) => ({
  coreSettings: () => host.call<CoreSettings>("GET", "/settings"),
  routingStrategies: () => host.call<RoutingStrategies>("GET", "/routing/strategies"),
  changeCoreSettings: (change: SettingsChange) => host.call<CoreSettings>("PATCH", "/settings", change),
});
