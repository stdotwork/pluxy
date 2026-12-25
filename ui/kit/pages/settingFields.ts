import { isLoopbackHost } from "../loopback";
import { strings } from "../strings";
import { parseListen } from "./configAccess.rules";
import { numberText, RULES, type RuleDef, ruleWords, strategies } from "./routing.rules";

const t = strings("settingFields", {
  on: "on",
  off: "off",
  empty: "empty",
  automatic: "automatic",
  "usage.enabled": "Keep a record of requests",
  "usage.enabled.about":
    "Home, Usage and Requests are built from this record. While it is off, nothing new is counted.",
  "usage.keep_days": "Keep history for (days)",
  "usage.keep_days.about": "Older days are deleted. 0 keeps everything.",
  "usage.max_events": "Recent requests kept in memory",
  "usage.max_events.about": "How many requests the Requests page can list, up to 200000.",
  "usage.max_age_ms": "Keep recent requests for (hours)",
  "usage.max_age_ms.about":
    "Older requests leave the Requests page, up to 720 hours. Their totals stay in Usage.",
  "logs.to_file": "Write pluxy's log to a file",
  "logs.to_file.about":
    "pluxy notes what it does and what goes wrong. You read it under Requests, in pluxy's log.",
  "logs.max_total_size_mb": "Largest log size (MB)",
  "logs.max_total_size_mb.about": "Past this size the oldest log files are deleted. 0 means no limit.",
  "logs.request_log": "Log every request",
  "logs.request_log.about":
    "Also keeps requests that worked, with everything your tools and the AI service sent. Turn it on only to look into a problem: the files grow fast.",
  "logs.request_log.note":
    "While it is on, Failed requests lists none. Open a request's log from its trace ID.",
  "logs.error_logs_max_files": "Failed requests to keep",
  "logs.error_logs_max_files.about": "How many keep their full log, to see what went wrong. 0 keeps all.",
  "update.check": "Check for new pluxy versions every day",
  "update.check.about": "Shows here when a new version is out. It installs nothing until you press Update.",
  "packages.update_check": "Check for extension updates every day",
  "packages.update_check.about": "Also tells you when an extension was withdrawn by the people who made it.",
  "packages.auto_update": "Install verified extension updates by themselves",
  "packages.auto_update.about": "Other extensions still wait for you on the Extensions page.",
  "models.catalogue_refresh": "Keep model prices and limits up to date",
  "models.catalogue_refresh.about":
    "Reads them from models.dev once a day, to show what your usage would cost. Off: the list that came with this version.",
  management_allow_remote: "Let other computers manage pluxy",
  "management_allow_remote.about":
    "Lets you open this page from another computer or your phone, with the management key. Off: only on the computer pluxy runs on.",
  listen: "Address and port",
  "listen.about":
    "Where pluxy waits for your tools. 127.0.0.1 answers only this computer, 0.0.0.0 answers others too. The number after the colon is the port.",
  "tls.enable": "Use HTTPS",
  "tls.enable.about":
    "Encrypts what tools and browsers send to pluxy. Needs a certificate and its key, as files on the computer pluxy runs on.",
  "tls.cert": "Certificate file",
  "tls.cert.about": "Where the certificate is, on the computer pluxy runs on.",
  "tls.key": "Key file",
  "tls.key.about": "Where the certificate's private key is.",
  proxy_url: "Outbound proxy",
  "proxy_url.about": "Sends everything pluxy asks AI services through this proxy. Empty: straight out.",
  trusted_proxies: "Trusted proxies",
  "trusted_proxies.about":
    "Only when pluxy sits behind another server, such as nginx or Caddy: the addresses it may believe about who is asking. One per line, such as 10.0.0.0/8.",
  "cors.allowed_origins": "Web pages that may call pluxy",
  "cors.allowed_origins.about":
    "Only for a web app that calls pluxy from the browser. One address per line, such as https://app.example.com, or * for any page.",
  "routing.strategy": "How pluxy chooses an account",
  "routing.force_model_prefix": "Prefixed accounts answer only prefixed names",
  "routing.force_model_prefix.about":
    "With a prefix such as team, the account's models can be asked for only as team/model, not by the plain name.",
  token_count_estimate: "Estimate token counts",
  "token_count_estimate.about":
    "When a tool asks how long a text is and no account can count it, pluxy answers with its own estimate.",
  drop_policy: "Refuse a request pluxy cannot pass on whole",
  "drop_policy.about":
    "Some AI services have no place for a part of a request. On: pluxy refuses it. Off: it sends the rest and notes what was left out.",
  payload: "Changes to requests",
  "models.prices": "Your own model prices",
  "extensions.<id>.model_alias": "Model names",
  "extensions.<id>.excluded_models": "Hidden models",
});

export interface Field {
  key: string;
  kind: "switch" | "number" | "text" | "list";
  name: string;
  about: string;
  placeholder?: string;
  note?: string;
  disabled?: string;
  switchValues?: { on: unknown; off: unknown };
  perShown?: number;
  min?: number;
  max?: number;
  whole?: boolean;
  nullable?: boolean;
}

type Known = Omit<Field, "key" | "name" | "about" | "note" | "disabled">;

const KNOWN = {
  "usage.enabled": { kind: "switch" },
  "usage.keep_days": { kind: "number" },
  "usage.max_events": { kind: "number", min: 1 },
  "usage.max_age_ms": { kind: "number", perShown: 3_600_000 },
  "logs.to_file": { kind: "switch" },
  "logs.max_total_size_mb": { kind: "number" },
  "logs.request_log": { kind: "switch" },
  "logs.error_logs_max_files": { kind: "number" },
  "update.check": { kind: "switch" },
  "packages.update_check": { kind: "switch" },
  "packages.auto_update": { kind: "switch" },
  "models.catalogue_refresh": { kind: "switch" },
  management_allow_remote: { kind: "switch" },
  listen: { kind: "text", placeholder: "127.0.0.1:7589" },
  "tls.enable": { kind: "switch" },
  "tls.cert": { kind: "text", placeholder: "/etc/pluxy/cert.pem" },
  "tls.key": { kind: "text", placeholder: "/etc/pluxy/key.pem" },
  proxy_url: { kind: "text", placeholder: "socks5://user:pass@host:1080" },
  trusted_proxies: { kind: "list" },
  "cors.allowed_origins": { kind: "list", placeholder: "https://app.example.com" },
  "routing.force_model_prefix": { kind: "switch" },
  token_count_estimate: { kind: "switch" },
  drop_policy: { kind: "switch", switchValues: { on: "reject", off: "report" } },
} satisfies Record<string, Known>;

export type SettingKey = keyof typeof KNOWN;

const isKnown = (key: string): key is SettingKey => Object.hasOwn(KNOWN, key);

export function settingField(key: SettingKey, more?: Pick<Field, "disabled">): Field {
  return {
    key,
    ...KNOWN[key],
    name: t(key),
    about: t(`${key}.about`),
    ...(key === "logs.request_log" ? { note: t("logs.request_log.note") } : {}),
    ...more,
  };
}

const RULE_SWITCH: Record<string, { on: unknown; off: unknown }> = {
  "routing.disable_cooling": { on: false, off: true },
  "routing.quota_response_mode": { on: "usage-limit", off: "retryable" },
};

export function ruleField(def: RuleDef): Field {
  const { key, kind, min, max, whole, nullable, perShown } = def;
  return {
    key,
    kind,
    min,
    max,
    whole,
    nullable,
    perShown,
    switchValues: RULE_SWITCH[key],
    ...ruleWords(key),
  };
}

export function fieldOf(key: string): Field | undefined {
  if (isKnown(key)) return settingField(key);
  const def = RULES.find((r) => r.key === key);
  return def && ruleField(def);
}

const ELSEWHERE = {
  "routing.strategy": "routing",
  payload: "models",
  "models.prices": "usage",
  "extensions.<id>.model_alias": "models",
  "extensions.<id>.excluded_models": "models",
} as const;

const isElsewhere = (key: string): key is keyof typeof ELSEWHERE => Object.hasOwn(ELSEWHERE, key);

const HOMES: readonly [prefix: string, address: string][] = [
  ["usage.", "settings/logging"],
  ["logs.", "settings/logging"],
  ["update.", "settings/updates"],
  ["packages.", "settings/updates"],
  ["models.", "settings/updates"],
  ["management_allow_remote", "settings/access"],
  ["listen", "settings/network"],
  ["tls.", "settings/network"],
  ["proxy_url", "settings/network"],
  ["trusted_proxies", "settings/network"],
  ["cors.", "settings/network"],
  ["routing.force_model_prefix", "models"],
  ["token_count_estimate", "models"],
  ["drop_policy", "models"],
  ["routing.session_affinity.enabled", "routing"],
  ["routing.", "routing-rules"],
];

export const CONFIG_FILE = "settings/config-file";

export const settingPlace = (key: string): string =>
  isElsewhere(key) ? ELSEWHERE[key] : (HOMES.find(([prefix]) => key.startsWith(prefix))?.[1] ?? CONFIG_FILE);

export const settingName = (key: string): string => fieldOf(key)?.name ?? (isElsewhere(key) ? t(key) : key);

export const DEFAULT_LISTEN = "127.0.0.1:7589";

export const defaultOf = (key: string, schemaDefault: unknown): unknown =>
  key === "listen" ? DEFAULT_LISTEN : schemaDefault;

export function sameValue(a: unknown, b: unknown): boolean {
  return JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
}

export function isDefault(key: string, value: unknown, schemaDefault: unknown): boolean {
  if (value === undefined) return true;
  if (key === "listen" && typeof value === "string") {
    const now = parseListen(value);
    const usual = parseListen(DEFAULT_LISTEN);
    if (now && usual) return now.port === usual.port && isLoopbackHost(now.host);
  }
  return sameValue(value, defaultOf(key, schemaDefault));
}

export function valueText(key: string, value: unknown): string {
  if (key === "routing.strategy")
    return strategies().find((s) => s.value === value)?.label ?? String(value ?? "");
  const field = fieldOf(key);
  if (field?.kind === "switch") return sameValue(value, field.switchValues?.on ?? true) ? t("on") : t("off");
  if (field?.kind === "number") return numberText(value, field.perShown) || t("automatic");
  if (Array.isArray(value)) return value.length ? value.map(String).join(", ") : t("empty");
  return value === undefined || value === null || value === ""
    ? t("empty")
    : String(value).replace(/:\/\/redacted(?::redacted)?@/i, "://");
}
