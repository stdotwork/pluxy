import type { Account, AccountChange, AccountModel, AccountModelAlias, AccountModelEntry } from "../api";

export interface ModelDraft {
  name: string;
  alias: string;
  display_name: string;
  force_mapping: boolean;
}

export interface AliasDraft {
  name: string;
  alias: string;
  display_name: string;
  fork: boolean;
  force_mapping: boolean;
}

export interface ServedName {
  name: string;
  members: string[];
  inReplies: boolean;
  displayNames: string[];
}

export interface SettingsDraft {
  prefix: string;
  proxyUrl: string;
  priority: string;
  weight: string;
  disableCooling: boolean;
  spendPaidUsage: boolean;
  maxConcurrency: string;
  retry: "inherit" | "custom";
  retryCount: string;
  models: ModelDraft[];
  excluded: string[];
  headers: string;
  aliases: AliasDraft[];
  settings: string;
  apiKey: string;
}

export type InvalidField =
  | "conflict"
  | "priority"
  | "weight"
  | "maxConcurrency"
  | "retryCount"
  | "models"
  | "modelsRepeated"
  | "aliases"
  | "headersJson"
  | "headersObject"
  | "headersValue"
  | "settings"
  | "settingsNumber"
  | "apiKey";

export function modelRow(m: string | AccountModelEntry): ModelDraft {
  return typeof m === "string"
    ? { name: m, alias: "", display_name: "", force_mapping: false }
    : {
        name: m.name,
        alias: m.alias ?? "",
        display_name: m.display_name ?? "",
        force_mapping: !!m.force_mapping,
      };
}

export function clientNames(models: readonly AccountModel[]): { name: string; members: string[] }[] {
  const byName = new Map<string, string[]>();
  for (const m of models) {
    const names = m.names?.length ? m.names : [m.id];
    for (const name of names) {
      const members = byName.get(name) ?? [];
      if (!members.includes(m.id)) members.push(m.id);
      byName.set(name, members);
    }
  }
  return [...byName].map(([name, members]) => ({ name, members }));
}

export function servedNames(rows: readonly ModelDraft[]): ServedName[] {
  const byName = new Map<string, ServedName>();
  for (const r of rows) {
    const upstream = r.name.trim();
    if (!upstream) continue;
    const name = r.alias.trim() || upstream;
    const served = byName.get(name) ?? { name, members: [], inReplies: false, displayNames: [] };
    if (!served.members.includes(upstream)) served.members.push(upstream);
    served.inReplies ||= r.force_mapping;
    const display = r.display_name.trim();
    if (display && !served.displayNames.includes(display)) served.displayNames.push(display);
    byName.set(name, served);
  }
  return [...byName.values()];
}

export function repeatedModel(rows: readonly ModelDraft[]): { model: string; name: string } | undefined {
  const seen = new Set<string>();
  for (const r of rows) {
    const model = r.name.trim();
    if (!model) continue;
    const name = r.alias.trim() || model;
    const key = JSON.stringify([name, model]);
    if (seen.has(key)) return { model, name };
    seen.add(key);
  }
  return undefined;
}

export function displayedInteger(n: number): string {
  return Number.isSafeInteger(n) ? String(n) : `≈${n}`;
}

export function draftOf(a: Account): SettingsDraft {
  return {
    prefix: a.prefix ?? "",
    proxyUrl: a.proxy_url ?? "",
    priority: a.priority ? displayedInteger(a.priority) : "",
    weight: a.weight === undefined ? "" : displayedInteger(a.weight),
    disableCooling: a.disable_cooling ?? false,
    spendPaidUsage: a.spend_paid_usage ?? false,
    maxConcurrency: a.max_concurrency ? displayedInteger(a.max_concurrency) : "",
    retry: a.request_retry === undefined ? "inherit" : "custom",
    retryCount: a.request_retry === undefined ? "" : displayedInteger(a.request_retry),
    models: (a.models ?? []).map(modelRow),
    excluded: [...(a.excluded_models ?? [])],
    headers: a.headers && Object.keys(a.headers).length ? JSON.stringify(a.headers, null, 2) : "",
    aliases: (a.model_alias ?? []).map((r) => ({
      name: r.name,
      alias: r.alias,
      display_name: r.display_name ?? "",
      fork: r.fork ?? false,
      force_mapping: r.force_mapping ?? false,
    })),
    settings: a.settings ? JSON.stringify(a.settings, null, 2) : "",
    apiKey: "",
  };
}

const defaultPorts: Record<string, string> = {
  "http:": "80",
  "https:": "443",
  "socks5:": "1080",
  "socks5h:": "1080",
};

function origin(raw: string): string {
  const s = raw.trim();
  if (s === "") return "";
  try {
    const u = new URL(s);
    if (u.hostname === "") return s;
    return `${u.protocol}//${u.hostname.toLowerCase()}:${u.port || defaultPorts[u.protocol] || ""}`;
  } catch {
    return s;
  }
}

const addressKey = (name: string) => {
  const n = name.toLowerCase().replace(/[_\-. ]/g, "");
  return n === "proxyurl" || n.endsWith("baseurl");
};

function addresses(proxy: string | undefined, settings: Record<string, unknown> | null | undefined): string {
  const pairs: string[] = [];
  if (origin(proxy ?? "") !== "") pairs.push(`proxy_url=${origin(proxy ?? "")}`);
  for (const [name, value] of Object.entries(settings ?? {})) {
    if (addressKey(name) && typeof value === "string" && origin(value) !== "")
      pairs.push(`${name.toLowerCase()}=${origin(value)}`);
  }
  return pairs.sort().join("\n");
}

export function addressMoved(a: Account, d: SettingsDraft): boolean {
  const settings = settingsObject(d.settings);
  if (settings === undefined) return false;
  return addresses(d.proxyUrl, settings) !== addresses(a.proxy_url, a.settings);
}

export const asksForKeyAgain = (a: Account) => a.source === "login" && a.kind === "api_key";

export function draftChanged(a: Account, d: SettingsDraft): boolean {
  return JSON.stringify(d) !== JSON.stringify(draftOf(a));
}

function integer(text: string, saved: number | undefined, min?: number): number | null | undefined {
  if (saved !== undefined && !Number.isSafeInteger(saved) && text === displayedInteger(saved)) return saved;
  const s = text.trim();
  if (s === "") return null;
  if (!/^-?[0-9]+$/.test(s)) return undefined;
  const n = Number(s);
  return Number.isSafeInteger(n) && (min === undefined || n >= min) ? n : undefined;
}

function modelEntries(rows: readonly ModelDraft[]): AccountModelEntry[] | null | undefined {
  const out: AccountModelEntry[] = [];
  for (const r of rows) {
    const name = r.name.trim();
    const alias = r.alias.trim();
    const display = r.display_name.trim();
    if (!name && !alias && !display) continue;
    if (!name) return undefined;
    out.push({
      name,
      ...(alias ? { alias } : {}),
      ...(r.force_mapping ? { force_mapping: true } : {}),
      ...(display ? { display_name: display } : {}),
    });
  }
  return out.length ? out : null;
}

function aliasRules(rows: readonly AliasDraft[]): AccountModelAlias[] | null | undefined {
  const out: AccountModelAlias[] = [];
  for (const r of rows) {
    const name = r.name.trim();
    const alias = r.alias.trim();
    const display = r.display_name.trim();
    if (!name && !alias && !display) continue;
    if (!name || !alias) return undefined;
    out.push({
      name,
      alias,
      ...(r.fork ? { fork: true } : {}),
      ...(display ? { display_name: display } : {}),
      ...(r.force_mapping ? { force_mapping: true } : {}),
    });
  }
  return out.length ? out : null;
}

export function settingsObject(text: string): Record<string, unknown> | null | undefined {
  if (text.trim() === "") return null;
  try {
    const v: unknown = JSON.parse(text);
    return v !== null && typeof v === "object" && !Array.isArray(v)
      ? (v as Record<string, unknown>)
      : undefined;
  } catch {
    return undefined;
  }
}

const openAIHosts = new Set(["api.openai.com", "chatgpt.com"]);

export function codexWebSocketsOn(settings: Record<string, unknown> | null): boolean {
  if (typeof settings?.websockets === "boolean") return settings.websockets;
  const base = settings?.base_url;
  if (typeof base !== "string" || base.trim() === "") return true;
  try {
    return openAIHosts.has(new URL(base.trim()).hostname.toLowerCase());
  } catch {
    return false;
  }
}

function headerMap(text: string): Record<string, string> | null | Extract<InvalidField, `headers${string}`> {
  if (text.trim() === "") return null;
  let v: unknown;
  try {
    v = JSON.parse(text);
  } catch {
    return "headersJson";
  }
  if (v === null || typeof v !== "object" || Array.isArray(v)) return "headersObject";
  const out = v as Record<string, unknown>;
  if (!Object.values(out).every((x) => typeof x === "string")) return "headersValue";
  return Object.keys(out).length ? (out as Record<string, string>) : null;
}

const headerList = (h: Record<string, string> | null | undefined) =>
  Object.entries(h ?? {}).sort(([x], [y]) => (x < y ? -1 : x > y ? 1 : 0));

function decimal(text: string): string | undefined {
  const m = /^-?([0-9]+)(?:\.([0-9]+))?(?:[eE]([+-]?[0-9]+))?$/.exec(text);
  if (!m) return undefined;
  const frac = m[2] ?? "";
  let digits = (m[1] + frac).replace(/^0+/, "");
  let exp = Number(m[3] ?? 0) - frac.length;
  if (digits === "") return "0";
  while (digits.endsWith("0")) {
    digits = digits.slice(0, -1);
    exp++;
  }
  return `${text.startsWith("-") ? "-" : ""}${digits}e${exp}`;
}

export function exactNumbers(text: string): boolean {
  const number = /-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?/y;
  for (let i = 0; i < text.length; i++) {
    const c = text.charAt(i);
    if (c === '"') {
      for (i++; i < text.length && text[i] !== '"'; i++) if (text[i] === "\\") i++;
    } else if (c === "-" || (c >= "0" && c <= "9")) {
      number.lastIndex = i;
      const tok = number.exec(text)?.[0];
      if (!tok) return false;
      const read = Number(tok);
      if (!Number.isFinite(read) || decimal(tok) !== decimal(String(read).replace("e+", "e"))) return false;
      i += tok.length - 1;
    }
  }
  return true;
}

const differs = (x: unknown, y: unknown) => JSON.stringify(x ?? null) !== JSON.stringify(y ?? null);

export function accountChange(
  a: Account,
  d: SettingsDraft,
  latest: Account = a,
):
  | { change: AccountChange; invalid?: undefined }
  | { invalid: InvalidField; about?: Record<string, string> } {
  const change: AccountChange = {};

  const prefix = d.prefix.trim() || null;
  if (differs(prefix, a.prefix)) change.prefix = prefix;

  const proxy = d.proxyUrl.trim() || null;
  if (differs(proxy, a.proxy_url)) change.proxy_url = proxy;

  const priority = integer(d.priority, a.priority);
  if (priority === undefined) return { invalid: "priority" };
  if (differs(priority || null, a.priority || null)) change.priority = priority;

  const weight = integer(d.weight, a.weight);
  if (weight === undefined) return { invalid: "weight" };
  if (differs(weight, a.weight)) change.weight = weight;

  if (d.disableCooling !== (a.disable_cooling ?? false)) change.disable_cooling = d.disableCooling;
  if (d.spendPaidUsage !== (a.spend_paid_usage ?? false)) change.spend_paid_usage = d.spendPaidUsage;

  const concurrency = integer(d.maxConcurrency, a.max_concurrency, 0);
  if (concurrency === undefined) return { invalid: "maxConcurrency" };
  if (differs(concurrency || null, a.max_concurrency || null)) change.max_concurrency = concurrency || null;

  let retry: number | null = null;
  if (d.retry === "custom") {
    const n = integer(d.retryCount, a.request_retry, 0);
    if (n === undefined || n === null) return { invalid: "retryCount" };
    retry = n;
  }
  if (differs(retry, a.request_retry)) change.request_retry = retry;

  const models = modelEntries(d.models);
  if (models === undefined) return { invalid: "models" };
  const repeated = repeatedModel(d.models);
  if (repeated) return { invalid: "modelsRepeated", about: repeated };
  if (differs(models, modelEntries((a.models ?? []).map(modelRow)))) change.models = models;

  const excluded = d.excluded.map((l) => l.trim()).filter((l) => l !== "");
  const excludedNext = excluded.length ? excluded : null;
  if (differs(excludedNext, a.excluded_models?.length ? a.excluded_models : null))
    change.excluded_models = excludedNext;

  if (d.headers !== draftOf(a).headers) {
    const headers = headerMap(d.headers);
    if (typeof headers === "string") return { invalid: headers };
    if (differs(headerList(headers), headerList(a.headers))) change.headers = headers;
  }

  const aliases = aliasRules(d.aliases);
  if (aliases === undefined) return { invalid: "aliases" };
  if (differs(aliases, aliasRules(draftOf(a).aliases))) change.model_alias = aliases;

  if (d.settings !== draftOf(a).settings) {
    const settings = settingsObject(d.settings);
    if (settings === undefined) return { invalid: "settings" };
    if (!exactNumbers(d.settings) || a.settings_inexact) return { invalid: "settingsNumber" };
    if (differs(settings, a.settings)) change.settings = settings;
  }

  if (addressMoved(a, d) && asksForKeyAgain(a)) {
    const key = d.apiKey.trim();
    if (key === "") return { invalid: "apiKey" };
    change.api_key = key;
  }
  if (!sameEditableAccount(a, latest) || (latest !== a && conflicts(a, latest, change)))
    return { invalid: "conflict" };
  if (a.settings_revision && Object.keys(change).length) change.settings_revision = a.settings_revision;
  return { change };
}

export function sameEditableAccount(opened: Account, latest: Account): boolean {
  return (
    opened.id === latest.id &&
    opened.public_id === latest.public_id &&
    opened.sign_in === latest.sign_in &&
    opened.settings_identity === latest.settings_identity &&
    opened.created_at === latest.created_at &&
    opened.source === latest.source &&
    opened.extension === latest.extension &&
    opened.kind === latest.kind &&
    !latest.edit_in_file &&
    !latest.moving &&
    latest.source !== "home"
  );
}

function conflicts(opened: Account, latest: Account, change: AccountChange): boolean {
  if (change.settings !== undefined && latest.settings_inexact) return true;
  if (
    change.api_key !== undefined &&
    addresses(opened.proxy_url, opened.settings) !== addresses(latest.proxy_url, latest.settings)
  )
    return true;
  const before = new Map<string, unknown>(Object.entries(opened));
  const now = new Map<string, unknown>(Object.entries(latest));
  return Object.keys(change).some((key) => JSON.stringify(before.get(key)) !== JSON.stringify(now.get(key)));
}

export type ReviewField = Exclude<keyof SettingsDraft, "apiKey" | "retryCount" | "spendPaidUsage">;
export type Decisions = Partial<Record<ReviewField, "saved" | "mine">>;

export function reviewDraft(
  opened: Account,
  latest: Account,
  draft: SettingsDraft,
  change: AccountChange,
  decisions: Decisions,
) {
  const next = draftOf(latest);
  const changed: ReviewField[] = [];
  const both: ReviewField[] = [];
  const merge = <K extends ReviewField>(key: K, field: keyof Account & keyof AccountChange) => {
    const edited = change[field] !== undefined;
    if (differs(opened[field], latest[field])) {
      if (!edited || !differs(change[field], latest[field])) {
        changed.push(key);
        return;
      }
      both.push(key);
      if (decisions[key] !== "mine") return;
    }
    if (edited) {
      next[key] = draft[key];
      if (key === "retry") next.retryCount = draft.retryCount;
    }
  };
  merge("prefix", "prefix");
  merge("proxyUrl", "proxy_url");
  merge("priority", "priority");
  merge("weight", "weight");
  merge("disableCooling", "disable_cooling");
  merge("maxConcurrency", "max_concurrency");
  merge("retry", "request_retry");
  merge("models", "models");
  merge("excluded", "excluded_models");
  merge("headers", "headers");
  merge("aliases", "model_alias");
  merge("settings", "settings");
  return { next, changed, both };
}
