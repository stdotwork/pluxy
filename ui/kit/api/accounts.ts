import type { Host } from "../host";
import { one } from "./path";
import type { QuotaReply } from "./quota";

export interface AccountError {
  code: string;
  message: string;
  status?: number;
  provider_code?: string;
  scope?: string;
}

export interface Account {
  id: string;
  public_id?: string;
  source: "config" | "login" | "home";
  extension?: string;
  kind?: string;
  state: string;
  disabled?: boolean;
  disabled_until?: string;
  pause_revision?: string;
  reason?: string;
  name?: string;
  label?: string;
  tags?: string[];
  version?: number;
  sign_in?: string;
  expires_at?: number;
  serves_until?: string;
  moving?: { home: string; since: string };
  refreshable: boolean;
  renewal_error?: { code: string; message: string };
  created_at?: string;
  updated_at?: string;
  priority?: number;
  weight?: number;
  quota_only?: boolean;
  only_for?: string[];
  not_for?: string[];
  gone_keys?: string[];
  disable_cooling?: boolean;
  spend_paid_usage?: boolean;
  max_concurrency?: number;
  request_retry?: number;
  prefix?: string;
  proxy_url?: string;
  headers?: Record<string, string>;
  models?: (string | AccountModelEntry)[];
  excluded_models?: string[];
  model_alias?: AccountModelAlias[];
  endpoint?: string;
  settings?: Record<string, unknown>;
  settings_revision?: string;
  settings_identity?: string;
  settings_inexact?: boolean;
  edit_in_file?: string;
  check?: { state: string; detail?: string; error?: AccountError; at?: string };
  cooldown_until?: string;
  cooldowns?: AccountCooldown[];
  last_error?: AccountError;
  last_error_at?: string;
  active_requests?: number;
  health?: AccountHealth;
  quota?: QuotaReply;
  no_quota?: string;
}

export interface AccountFailures {
  count: number;
  since: string;
  last: string;
  code?: string;
  status?: number;
  said?: string;
}

export interface AccountHealth {
  state: string;
  until?: string;
  why?: string;
  source?: string;
  next_check?: string;
  failures?: AccountFailures;
  action?: string;
  model?: string;
}

const LEFT_OUT = ["banned", "exhausted", "needs_login", "waiting_for_home", "broken", "no_provider"] as const;
export type LeftOut = (typeof LEFT_OUT)[number];

export function leftOut(a: Account): LeftOut | undefined {
  if (a.disabled) return undefined;
  return LEFT_OUT.find((state) => state === a.health?.state);
}

export function runningExtensions(status?: {
  extensions: { id: string }[];
}): ReadonlySet<string> | undefined {
  return status && new Set(status.extensions.map((e) => e.id));
}

export function providerMissing(a: Account, running?: ReadonlySet<string>): boolean {
  return !a.disabled && !!running && !!a.extension && !running.has(a.extension);
}

export interface AccountModelEntry {
  name: string;
  alias?: string;
  force_mapping?: boolean;
  display_name?: string;
}

export interface AccountModelAlias {
  name: string;
  alias: string;
  fork?: boolean;
  display_name?: string;
  force_mapping?: boolean;
}

export interface AccountChange {
  settings_revision?: string;
  add_tag?: string;
  remove_tag?: string;
  disabled?: boolean;
  label?: string | null;
  prefix?: string | null;
  proxy_url?: string | null;
  headers?: Record<string, string> | null;
  priority?: number | null;
  weight?: number | null;
  quota_only?: boolean | null;
  only_for?: string[] | null;
  not_for?: string[] | null;
  disable_cooling?: boolean | null;
  spend_paid_usage?: boolean | null;
  max_concurrency?: number | null;
  request_retry?: number | null;
  models?: AccountModelEntry[] | null;
  excluded_models?: string[] | null;
  model_alias?: AccountModelAlias[] | null;
  settings?: Record<string, unknown> | null;
  api_key?: string;
}

export interface AccountCooldown {
  scope: string;
  model?: string;
  kind: string;
  until: string;
  backoff_level?: number;
  error?: AccountError;
}

export interface AccountModel {
  price?: import("./usageEvents").AppliedPrice;
  price_missing?: string;
  price_tiers?: (import("./usageEvents").PriceRates & { above_tokens: number })[];
  id: string;
  names: string[] | null;
  excluded?: boolean;
}

export interface AccountTestResult {
  ok: boolean;
  model: string;
  served_model?: string;
  latency_ms: number;
  reply?: string;
  finish_reason?: string;
  error?: AccountError;
}

export interface UseResetReply {
  outcome: "used" | "already_used" | "not_needed" | "unavailable";
  message?: string;
  request_id: string;
  quota: QuotaReply | null;
}

export interface AuthImport {
  imported: { id: string; extension: string; ignored?: string[] }[];
  skipped: string[];
}

export const accountsApi = (host: Host) => ({
  accounts: (signal?: AbortSignal) =>
    host.call<{ accounts: Account[] }>("GET", "/accounts", undefined, signal && { signal }),
  account: (id: string) => host.call<{ account: Account }>("GET", `/accounts/${one(id)}`),
  setDisabled: (id: string, disabled: boolean, until?: Date | string, revision?: string) =>
    host.call<{ account: Account }>("PATCH", `/accounts/${one(id)}`, {
      disabled,
      ...(revision && { pause_revision: revision }),
      ...(until && { disabled_until: until instanceof Date ? until.toISOString() : until }),
    }),
  setAccount: (id: string, change: AccountChange) =>
    host.call<{ account: Account }>("PATCH", `/accounts/${one(id)}`, change),
  refresh: (id: string) => host.call<{ account: Account }>("POST", `/accounts/${one(id)}/refresh`),
  moveToHome: (id: string) =>
    host.call<{ account: string; home: { name?: string; address?: string } }>(
      "POST",
      `/accounts/${one(id)}/move-to-home`,
    ),
  accountModels: (id: string) => host.call<{ models: AccountModel[] }>("GET", `/accounts/${one(id)}/models`),
  testAccount: (id: string, model?: string) =>
    host.call<{ result: AccountTestResult }>("POST", `/accounts/${one(id)}/test`, { model }),
  resetCooldown: (id: string) =>
    host.call<{ cleared: number; account: Account }>("POST", `/accounts/${one(id)}/cooldown/reset`),
  useReset: (id: string, reset: string, requestId?: string) =>
    host.call<UseResetReply>("POST", `/accounts/${one(id)}/resets/use`, {
      reset,
      request_id: requestId,
    }),
  removeAccount: (id: string) => host.call<void>("DELETE", `/accounts/${one(id)}`),
  importAuthFile: (name: string, content: string, onlyHere?: boolean) =>
    host.call<AuthImport>("POST", "/accounts/import", {
      name,
      content,
      ...(onlyHere && { only_here: true }),
    }),
});
