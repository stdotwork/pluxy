import type { CoreSettings } from "../kit/api/settings";

export function settingsFixture(): CoreSettings {
  return {
    routing: {
      strategy: "round-robin",
      session_affinity: { enabled: false, ttl_ms: 3_600_000 },
      force_model_prefix: false,
      max_attempts: 0,
      max_accounts: 0,
      max_wait_ms: 0,
      request_retry: null,
      disable_cooling: false,
      transient_error_cooldown_ms: 0,
      quota_response_mode: "retryable",
      nonstream_keepalive_ms: 15000,
      pause_provider_after: 5,
      max_provider_attempts: 3,
      quota_refresh_ms: 1_800_000,
      explain: true,
    },
    logs: { to_file: false, max_total_size_mb: 0, request_log: false, error_logs_max_files: 10 },
    usage: { enabled: true, max_events: 10000, max_age_ms: 86_400_000, keep_days: 90 },
    models: { catalogue_refresh: true, prices: {} },
    packages: { update_check: false, auto_update: false },
    update: { check: true },
    drop_policy: "report",
    token_count_estimate: true,
    proxy_url: "",
    trusted_proxies: [],
    cors: { allowed_origins: [] },
    tools: { env: {} },
    extensions: {},
    management_allow_remote: false,
    listen: "127.0.0.1:8317",
    tls: { enable: false, cert: "", key: "" },
    from_this_computer: true,
  };
}
