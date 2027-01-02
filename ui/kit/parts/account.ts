import { type Account, type AccountCooldown, leftOut, providerMissing } from "../api/accounts";
import type { ClientKey } from "../api/config";
import type { Package } from "../api/packages";
import type { QuotaLimit } from "../api/quota";
import type { UsageEvent } from "../api/usageEvents";
import { isLocalUrl } from "../loopback";
import { packageName } from "../nav";
import { stateText } from "../states";
import { strings } from "../strings";
import { clockText, daysFrom, formatTime } from "../time";
import { providerTitle } from "./providers";

const t = strings("parts.account", {
  paidPerUse: "Paid per use",
  runsLocally: "Runs locally",
  noProvider: "No provider",
  at: "at {time}",
  fiveHourLimit: "5-hour limit",
  dailyLimit: "Daily limit",
  weeklyLimit: "Weekly limit",
  monthlyLimit: "Monthly limit",
  hoursLimit: "{count}-hour limit",
  daysLimit: "{count}-day limit",
  minutesLimit: "{count}-minute limit",
  keyMasked: "Key {masked}",
});

export type Group = "needs" | "waiting" | "serving" | "off";

export type ConditionKind =
  | "serving"
  | "cooling"
  | "exhausted"
  | "needs_login"
  | "waiting_for_home"
  | "banned"
  | "broken"
  | "no_provider"
  | "off";

export interface Condition {
  kind: ConditionKind;
  group: Group;
  until?: number;
  block?: { kind: string; code?: string; scope: string };
  resting: { model: string; until: number; said?: string }[];
}

const ms = (time?: string) => {
  const n = time ? Date.parse(time) : Number.NaN;
  return Number.isNaN(n) ? undefined : n;
};

function lastBlock(blocks: AccountCooldown[], now: number) {
  let last: { c: AccountCooldown; until: number } | undefined;
  for (const c of blocks) {
    const until = ms(c.until) ?? 0;
    if (c.scope !== "model" && until > now && (!last || until > last.until)) last = { c, until };
  }
  return last;
}

export function accountCondition(a: Account, running?: ReadonlySet<string>, now = Date.now()): Condition {
  if (a.disabled) return { kind: "off", group: "off", resting: [] };
  const out = leftOut(a);
  if (out === "broken") return { kind: "broken", group: "needs", resting: [] };
  if (out === "needs_login" || a.state === "reauth_required")
    return { kind: "needs_login", group: "needs", resting: [] };
  if (out === "banned" || a.state === "on_hold") return { kind: "banned", group: "needs", resting: [] };
  if (out === "no_provider" || providerMissing(a, running))
    return { kind: "no_provider", group: "needs", resting: [] };
  if (out === "waiting_for_home") return { kind: "waiting_for_home", group: "waiting", resting: [] };
  const blocks = a.cooldowns ?? [];
  const block = lastBlock(blocks, now);
  const oneModel =
    out === "exhausted" &&
    a.health?.action !== "allow_paid_usage" &&
    a.cooldowns !== undefined &&
    !block &&
    blocks.some((c) => c.scope === "model" && (ms(c.until) ?? 0) > now);
  if ((out === "exhausted" && !oneModel) || block?.c.kind === "quota") {
    return { kind: "exhausted", group: "waiting", until: ms(a.health?.until) ?? block?.until, resting: [] };
  }
  const resting = blocks
    .filter((c) => c.scope === "model" && c.model && (ms(c.until) ?? 0) > now)
    .map((c) => ({
      model: c.model ?? "",
      until: ms(c.until) ?? 0,
      ...(c.error && ["permission", "not_found"].includes(c.error.code) && { said: c.error.message }),
    }));
  if (block) {
    return {
      kind: "cooling",
      group: "waiting",
      until: block.until,
      block: { kind: block.c.kind, code: block.c.error?.code, scope: block.c.scope },
      resting,
    };
  }
  const until = ms(a.health?.until) ?? ms(a.cooldown_until);
  if (a.cooldowns === undefined && a.health?.state === "cooling" && until !== undefined && until > now) {
    return { kind: "cooling", group: "waiting", until, resting };
  }
  return { kind: "serving", group: "serving", resting };
}

const STATE: Record<ConditionKind, string> = {
  serving: "active",
  cooling: "cooling",
  exhausted: "exhausted",
  needs_login: "needs_login",
  waiting_for_home: "waiting_for_home",
  banned: "banned",
  broken: "broken",
  no_provider: "no_provider",
  off: "disabled",
};

export const conditionState = (c: Condition) => STATE[c.kind];

export const conditionWord = (c: Condition) => stateText(conditionState(c), "account");

export const conditionUnchecked = (a: Account, c: Condition, running?: ReadonlySet<string>) =>
  running === undefined && !!a.extension && (c.group === "serving" || c.group === "waiting");

export function backWhen(time: number, now = Date.now()): string {
  return daysFrom(time, now) <= 0 ? t("at", { time: formatTime(time, "clock") }) : clockText(time, now);
}

export function providerName(extension: string | undefined): string {
  if (!extension) return t("noProvider");
  return providerTitle(extension);
}

export const accountHref = (id: string, under?: string) =>
  `#/accounts/${encodeURIComponent(id)}${under ? `/${under}` : ""}`;

export type Billing = "paid" | "local";

export const billingOf = (a: Pick<Account, "kind" | "endpoint">): Billing | undefined =>
  a.kind !== "api_key" && a.kind !== "service_account"
    ? undefined
    : isLocalUrl(a.endpoint)
      ? "local"
      : "paid";

export const billingWord = (billing: Billing) => t(billing === "local" ? "runsLocally" : "paidPerUse");

const serviceHost = (endpoint?: string) => {
  try {
    return endpoint ? new URL(endpoint).host : undefined;
  } catch {
    return undefined;
  }
};

export const accountName = (a: Pick<Account, "id" | "name" | "label" | "endpoint">) => {
  const name = a.name?.trim();
  return a.label?.trim() || (name !== a.id && name) || serviceHost(a.endpoint) || a.id;
};

export function keyName(
  keyId: string | undefined,
  keys?: ClientKey[],
  label?: string,
  mask: (label: string) => string = (l) => l,
): string | undefined {
  const key = keyId ? keys?.find((k) => k.id === keyId) : undefined;
  const named = label?.trim() || key?.label?.trim();
  if (named) return mask(named);
  if (key) return t("keyMasked", { masked: key.masked.replace(/\*+/, "…") });
  return undefined;
}

export function packageTitle(id: string, packages?: readonly Pick<Package, "id" | "title">[]): string {
  return packages?.find((p) => p.id === id)?.title?.trim() || packageName(id);
}

export function requestKeyName(
  id: string | undefined,
  keys: ClientKey[] | undefined,
  label: string | undefined,
  mask: (name: string) => string = (name) => name,
) {
  const name = keyName(id, keys, label, mask);
  if (!id || !name) return name;
  if (!keys?.some((k) => k.id !== id && k.label && mask(k.label.trim()) === name)) return name;
  let length = 6;
  while (length < id.length && keys.some((k) => k.id !== id && k.id.startsWith(id.slice(0, length))))
    length++;
  return `${name} · ${id.slice(0, length)}`;
}

export type RequestSource = { kind: "package"; id: string; name: string } | { kind: "key"; name: string };

export function requestSource(args: {
  event: Pick<UsageEvent, "key_id" | "label" | "package">;
  keys?: ClientKey[];
  packages?: readonly Pick<Package, "id" | "title">[];
  mask?: (label: string) => string;
}): RequestSource | undefined {
  const { event, keys, packages, mask } = args;
  if (event.package)
    return { kind: "package", id: event.package, name: packageTitle(event.package, packages) };
  const name = requestKeyName(event.key_id, keys, event.label, mask);
  return name === undefined ? undefined : { kind: "key", name };
}

const HOUR = 3600;
const DAY = 86400;

const isWindow = (l: QuotaLimit) => !l.feature && !l.models?.length && (l.window_seconds ?? 0) > 0;

const isGroupWindow = (l: QuotaLimit) => !l.feature && !!l.models?.length && (l.window_seconds ?? 0) > 0;

export const showsModelGroups = (limits: QuotaLimit[]) =>
  limits.some(isGroupWindow) && !limits.some(isWindow);

function tightestGroupWindows(limits: QuotaLimit[]): QuotaLimit[] {
  const tightest = new Map<number, QuotaLimit>();
  for (const l of limits.filter(isGroupWindow)) {
    const seconds = l.window_seconds ?? 0;
    const had = tightest.get(seconds);
    const left = leftPercent(l);
    if (left === undefined) continue;
    if (had === undefined || left < (leftPercent(had) ?? 100)) tightest.set(seconds, l);
  }
  return [...tightest].map(([seconds, l]) => ({
    ...l,
    id: `window_${seconds}`,
    label: undefined,
    models: undefined,
  }));
}

export function rowWindows(limits: QuotaLimit[]): QuotaLimit[] {
  const plain = limits.filter(isWindow);
  return (plain.length > 0 ? plain : tightestGroupWindows(limits))
    .sort((a, b) => (a.window_seconds ?? 0) - (b.window_seconds ?? 0))
    .slice(0, 2);
}

const month = (s: number) => s >= 28 * DAY && s <= 31 * DAY;

export function windowName(l: QuotaLimit): string {
  if ((l.feature || l.models?.length) && l.label?.trim()) return l.label.trim();
  const s = l.window_seconds ?? 0;
  if (s === 5 * HOUR) return t("fiveHourLimit");
  if (s === DAY) return t("dailyLimit");
  if (s === 7 * DAY) return t("weeklyLimit");
  if (month(s)) return t("monthlyLimit");
  if (s > 0 && s % DAY === 0) return t("daysLimit", { count: s / DAY });
  if (s > 0 && s % HOUR === 0) return t("hoursLimit", { count: s / HOUR });
  if (s > 0 && s % 60 === 0) return t("minutesLimit", { count: s / 60 });
  return l.label || l.id;
}

export function leftPercent(l: QuotaLimit): number | undefined {
  if (l.unlimited) return undefined;
  let used = l.used_percent;
  if (used === undefined && l.limit !== undefined && l.limit > 0) {
    if (l.used !== undefined) used = (l.used / l.limit) * 100;
    else if (l.remaining !== undefined) used = ((l.limit - l.remaining) / l.limit) * 100;
  }
  if (used === undefined || Number.isNaN(used)) return undefined;
  const left = Math.max(0, Math.min(100, 100 - used));
  return left === 0 ? 0 : Math.max(1, Math.round(left));
}

const LONGEST_RESET_MS = 366 * DAY * 1000;

export function resetsIn(l: QuotaLimit, now = Date.now()): number | undefined {
  if (!l.resets_at) return undefined;
  const left = l.resets_at * 1000 - now;
  return left > 0 && left <= LONGEST_RESET_MS ? left : undefined;
}

export const resetPassed = (l: QuotaLimit, now = Date.now()) => !!l.resets_at && l.resets_at * 1000 <= now;
