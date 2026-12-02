import type { Account } from "../api";
import {
  accountCondition,
  accountName,
  type Condition,
  conditionUnchecked,
  conditionWord,
  type Group,
  providerName,
} from "../parts/account";
import { isQuotaOnly } from "../parts/quotaOnly";
import { strings } from "../strings";
import { groupTiers } from "./routing.helpers";

const t = strings("accounts.words", {
  accounts: { one: "{count} account", other: "{count} accounts" },
  providerAccounts: { one: "{count} {provider} account", other: "{count} {provider} accounts" },
  atProviders: { one: "at {count} provider", other: "at {count} providers" },
  needYou: { one: "{count} needs you", other: "{count} need you" },
  serving: "{count} serving",
  waiting: "{count} waiting",
  turnedOff: "{count} turned off",
  notChecked: "{count} not checked",
  quotaOnly: "{count} quota only",
  signInWith: "a sign-in with {provider}",
  apiKey: "an API key",
  inSettingsFile: "{kind}, set in pluxy's settings file",
  first: "First among {provider} accounts",
  backup: "Backup {count}",
  tooLong: "Use at most 64 characters.",
});

export const NAME_MAX = 64;

export function nameProblem(name: string): string | undefined {
  return [...name.trim()].length > NAME_MAX ? t("tooLong") : undefined;
}

const byName = (a: Account, b: Account) =>
  accountName(a).localeCompare(accountName(b)) || a.id.localeCompare(b.id);

export function groupAccounts(
  list: Account[],
  running?: ReadonlySet<string>,
  now = Date.now(),
): Record<Group, { account: Account; c: Condition }[]> {
  const groups: Record<Group, { account: Account; c: Condition }[]> = {
    needs: [],
    waiting: [],
    serving: [],
    off: [],
  };
  for (const account of list) {
    const c = accountCondition(account, running, now);
    groups[c.group].push({ account, c });
  }
  const soonest = (x: { account: Account; c: Condition }, y: { account: Account; c: Condition }) =>
    (x.c.until ?? Number.POSITIVE_INFINITY) - (y.c.until ?? Number.POSITIVE_INFINITY) ||
    byName(x.account, y.account);
  groups.needs.sort(soonest);
  groups.waiting.sort(soonest);
  groups.serving.sort((x, y) => byName(x.account, y.account));
  groups.off.sort((x, y) => byName(x.account, y.account));
  return groups;
}

export interface ProviderCount {
  extension: string;
  name: string;
  count: number;
}

export function providerCounts(list: Account[]): ProviderCount[] {
  const counts = new Map<string, number>();
  for (const a of list) {
    if (!a.extension) continue;
    counts.set(a.extension, (counts.get(a.extension) ?? 0) + 1);
  }
  return [...counts].map(([extension, count]) => ({
    extension,
    name: providerName(extension),
    count,
  }));
}

export type StateCounts = Record<Group | "unchecked", number>;

export function stateCounts(
  list: Account[],
  running?: ReadonlySet<string>,
  now = Date.now(),
  unchecked = false,
): StateCounts {
  const n: StateCounts = { needs: 0, waiting: 0, serving: 0, off: 0, unchecked: 0 };
  for (const a of list) {
    const c = accountCondition(a, running, now);
    n[unchecked && conditionUnchecked(a, c, running) ? "unchecked" : c.group]++;
  }
  return n;
}

export function countsLine(
  list: Account[],
  running?: ReadonlySet<string>,
  now = Date.now(),
  unchecked = false,
  provider?: string,
): string {
  const watched = list.filter((a) => {
    if (!isQuotaOnly(a)) return false;
    const c = accountCondition(a, running, now);
    return (
      (c.group === "serving" || c.group === "waiting") && !(unchecked && conditionUnchecked(a, c, running))
    );
  });
  const n = stateCounts(
    list.filter((a) => !watched.includes(a)),
    running,
    now,
    unchecked,
  );
  const providers = new Set(list.map((a) => a.extension).filter(Boolean)).size;
  const total = provider
    ? t("providerAccounts", { count: list.length, provider })
    : providers
      ? `${t("accounts", { count: list.length })} ${t("atProviders", { count: providers })}`
      : t("accounts", { count: list.length });
  return [
    total,
    n.needs ? t("needYou", { count: n.needs }) : "",
    n.serving ? t("serving", { count: n.serving }) : "",
    n.waiting ? t("waiting", { count: n.waiting }) : "",
    n.unchecked ? t("notChecked", { count: n.unchecked }) : "",
    watched.length ? t("quotaOnly", { count: watched.length }) : "",
    n.off ? t("turnedOff", { count: n.off }) : "",
  ]
    .filter(Boolean)
    .join(" · ");
}

export function matchesSearch(a: Account, c: Condition, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return [
    a.label,
    a.id,
    a.public_id,
    providerName(a.extension),
    a.extension,
    conditionWord(c),
    a.last_error?.message,
  ]
    .filter((s): s is string => !!s)
    .some((s) => s.toLowerCase().includes(q));
}

export type BatchAction = "turnOn" | "turnOff" | "clearCooldown" | "remove";

export function batchTargets(selected: Account[], action: BatchAction): Account[] {
  if (action !== "remove") return selected;
  return selected.filter((a) => a.source !== "config");
}

export function orderWord(a: Account, all: Account[]): string {
  const provider = providerName(a.extension);
  const tiers = groupTiers(all.filter((x) => x.extension === a.extension));
  const at = tiers.findIndex((tier) => tier.accounts.some((x) => x.id === a.id));
  return at <= 0 ? t("first", { provider }) : t("backup", { count: at });
}

export function signsInWith(a: Account): string {
  const kind =
    a.kind === "oauth"
      ? t("signInWith", { provider: providerName(a.extension) })
      : a.kind === "api_key"
        ? t("apiKey")
        : (a.kind ?? "");
  return a.source === "config" ? t("inSettingsFile", { kind }) : kind;
}
