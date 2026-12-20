import type { Account, Chain, Package } from "../api";
import type { PoolMember } from "../base/meter";
import { poolMaths } from "../base/pool";
import { type PlanLook, TIER_STEPS } from "../base/tiers";
import { accountName, providerName } from "../parts/account";
import type { LineWindow, WindowsState } from "../parts/accountLine";
import type { Windows } from "../parts/hooks";
import { isQuotaOnly } from "../parts/quotaOnly";
import { type AccountStatus, accountStatus } from "../parts/status";
import { strings } from "../strings";
import { clockText } from "../time";
import { type Access, providersOf } from "./home.helpers";
import { groupTiers, servingKind } from "./routing.helpers";

const t = strings("accounts.words", {
  signInWith: "a sign-in with {provider}",
  apiKey: "an API key",
  inSettingsFile: "{kind}, set in pluxy's settings file",
  fromHome: "{kind}, from your home",
  first: "First among {provider} accounts",
  backup: "Backup {count}",
  tooLong: "Use at most 64 characters.",
  accounts: { one: "{count} account", other: "{count} accounts" },
  services: { one: "across {count} AI service", other: "across {count} AI services" },
  needYou: { one: "{count} needs you", other: "{count} need you" },
  serving: "{count} serving",
  waiting: "{count} waiting",
  waitingUntil: "{count} waiting until {clock}",
  waitingFirst: "{count} waiting, the first until {clock}",
  notChecked: "{count} not checked",
  aside: "{count} kept aside",
  quotaOnly: "{count} quota only",
  turnedOff: "{count} turned off",
  subscriptions: { one: "Subscription", other: "Subscriptions" },
  keys: { one: "API key", other: "API keys" },
  others: { one: "Account", other: "Accounts" },
  pooled: "{kind} · pooled",
  keptAside: "{kind} · kept aside",
  quotaGroup: "Quota only",
  sharesWork: "pluxy shares {provider} requests between them and moves on when one runs out.",
  asideHint:
    "{provider} requests use your {serving}. These are used only if you add them to a fallback in Routing: a list of what to try once your {serving} are out.",
  asideHintOne:
    "{provider} requests use your {serving}. It is used only if you add it to a fallback in Routing: a list of what to try once your {serving} are out.",
  subscriptionsWord: "subscriptions",
  keysWord: "API keys",
  othersWord: "other accounts",
  quotaHint: "pluxy shows their quota and sends them no requests.",
  quotaHintOne: "pluxy shows its quota and sends it no requests.",
  servingOf: "{serving} of {total} serving",
  pooledLeft: "{left}% of {window} left across {count}",
  pooledLeftOne: "{left}% of {window} left",
});

export const NAME_MAX = 64;

export function nameProblem(name: string): string | undefined {
  return [...name.trim()].length > NAME_MAX ? t("tooLong") : undefined;
}

export type BatchAction = "turnOn" | "turnOff" | "clearCooldown" | "remove";

export function batchTargets(selected: Account[], action: BatchAction): Account[] {
  if (action !== "remove") return selected;
  return selected.filter((a) => a.source === "login");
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
  if (a.source === "config") return t("inSettingsFile", { kind });
  if (a.source === "home") return t("fromHome", { kind });
  return kind;
}

export interface Line {
  account: Account;
  name: string;
  status: AccountStatus;
  plan?: PlanLook;
  windows: LineWindow[];
  windowsState: WindowsState;
}

export type PoolKey = "main" | "aside" | "quota";

export interface PoolGroup {
  key: PoolKey;
  access: Access;
  title: string;
  hint?: string;
  lines: Line[];
}

export interface PoolLeft {
  left: number;
  window: string;
  count: number;
}

export interface Section {
  extension: string;
  name: string;
  servingKind?: string | null;
  summary: string;
  pool?: PoolLeft;
  plans: PlanLook[];
  serving: number;
  total: number;
  groups: PoolGroup[];
}

export interface SectionInput {
  accounts: Account[];
  windows: ReadonlyMap<string, Windows>;
  running?: ReadonlySet<string>;
  statusFailed: boolean;
  chains?: readonly Chain[];
  packages?: readonly Pick<Package, "id" | "enabled" | "kinds">[];
  now: number;
  mask: (name: string, a: Account) => string;
}

const kindWord = (access: Access, count: number) =>
  access === "subscription"
    ? t("subscriptions", { count })
    : access === "key"
      ? t("keys", { count })
      : t("others", { count });

const servingWord = (kind: string | null | undefined) =>
  kind === "oauth" ? t("subscriptionsWord") : kind === "api_key" ? t("keysWord") : t("othersWord");

const byOrder = (x: Line, y: Line) =>
  (y.account.priority ?? 0) - (x.account.priority ?? 0) ||
  accountName(x.account).localeCompare(accountName(y.account)) ||
  x.account.id.localeCompare(y.account.id);

function windowsState(w: Windows | undefined): WindowsState {
  if (!w || w.state === "reading") return "reading";
  return w.state === "read" ? "read" : "none";
}

const RANK: Record<PoolKey, number> = { main: 0, aside: 1, quota: 2 };

export function sectionsOf(input: SectionInput): Section[] {
  const { now } = input;
  const providers = providersOf({
    accounts: input.accounts,
    windows: input.windows,
    running: input.running,
    now,
    statusFailed: input.statusFailed,
    mask: input.mask,
  });
  return providers.map((p) => {
    const list = input.accounts.filter((a) => (a.extension ?? "") === p.extension);
    const kind = servingKind(list);
    const groups: PoolGroup[] = [];
    for (const pool of p.pools) {
      const lines = pool.members.map((m): Line => {
        const limits = m.windows?.state === "read" ? m.windows.limits : undefined;
        const status = accountStatus(
          m.account,
          {
            now,
            running: input.running,
            unchecked: input.statusFailed,
            servingKind: kind,
            chains: input.chains,
            packages: input.packages,
          },
          limits,
        );
        return {
          account: m.account,
          name: m.name,
          status,
          plan: m.plan,
          windows: pool.windows.map((w) => ({
            seconds: w.seconds,
            label: w.label,
            member: w.members.find((x) => x.id === m.account.id),
          })),
          windowsState: windowsState(m.windows),
        };
      });
      const quota = lines.filter((l) => isQuotaOnly(l.account)).sort(byOrder);
      const rest = lines.filter((l) => !isQuotaOnly(l.account)).sort(byOrder);
      if (rest.length > 0) {
        const count = rest.length;
        const live = rest.filter((l) => l.status.group !== "off").length;
        const word = kindWord(pool.access, count);
        groups.push(
          pool.serves
            ? {
                key: "main",
                access: pool.access,
                title: count > 1 ? t("pooled", { kind: word }) : word,
                hint: live > 1 ? t("sharesWork", { provider: p.name }) : undefined,
                lines: rest,
              }
            : {
                key: "aside",
                access: pool.access,
                title: t("keptAside", { kind: word }),
                hint: t(count > 1 ? "asideHint" : "asideHintOne", {
                  provider: p.name,
                  serving: servingWord(kind),
                }),
                lines: rest,
              },
        );
      }
      if (quota.length > 0)
        groups.push({
          key: "quota",
          access: pool.access,
          title: t("quotaGroup"),
          hint: t(quota.length > 1 ? "quotaHint" : "quotaHintOne"),
          lines: quota,
        });
    }
    groups.sort((x, y) => RANK[x.key] - RANK[y.key]);
    const main = groups.find((g) => g.key === "main");
    const pool = poolLeftOf(main, now);
    const lines = groups.flatMap((g) => g.lines);
    return {
      extension: p.extension,
      name: p.name,
      servingKind: kind,
      summary: summaryOf(main, pool),
      pool,
      plans: plansOf(lines),
      serving: lines.filter((l) => l.status.group === "serving").length,
      total: lines.length,
      groups,
    };
  });
}

const tierRank = (plan: PlanLook) => (plan.step ? TIER_STEPS.indexOf(plan.step) : TIER_STEPS.length);

function plansOf(lines: readonly Line[]): PlanLook[] {
  const seen = new Map<string, PlanLook>();
  for (const l of lines) if (l.plan && !seen.has(l.plan.name)) seen.set(l.plan.name, l.plan);
  return [...seen.values()].sort((x, y) => tierRank(x) - tierRank(y));
}

function poolLeftOf(main: PoolGroup | undefined, now: number): PoolLeft | undefined {
  const first = main?.lines[0]?.windows[0];
  if (!main || !first) return undefined;
  const members = main.lines
    .map((l) => l.windows.find((w) => w.seconds === first.seconds)?.member)
    .filter((m): m is PoolMember => m !== undefined && m.usedPercent !== undefined);
  const left = poolMaths(members, now).left;
  return left === undefined ? undefined : { left, window: first.label.toLowerCase(), count: members.length };
}

function summaryOf(main: PoolGroup | undefined, pool: PoolLeft | undefined): string {
  if (!main) return "";
  if (pool) {
    return pool.count > 1
      ? t("pooledLeft", { left: pool.left, window: pool.window, count: pool.count })
      : t("pooledLeftOne", { left: pool.left, window: pool.window });
  }
  const serving = main.lines.filter((l) => l.status.group === "serving").length;
  return t("servingOf", { serving, total: main.lines.length });
}

export const SHOWS = ["needs", "serving", "waiting", "unchecked", "aside", "quota", "off"] as const;

export type Show = (typeof SHOWS)[number];

export const isShow = (value: unknown): value is Show => (SHOWS as readonly unknown[]).includes(value);

export function showOf(line: Line): Show {
  const { group, kind } = line.status;
  if (group !== "aside") return group;
  return kind === "quota_only" ? "quota" : "aside";
}

export interface Fact {
  text: string;
  count: number;
  show?: Show;
}

export function factsLine(input: {
  lines: readonly Line[];
  services: number;
  now: number;
  showing?: Show;
}): Fact[] {
  const { lines, services, now, showing } = input;
  const n: Record<Show, number> = {
    needs: 0,
    serving: 0,
    waiting: 0,
    unchecked: 0,
    aside: 0,
    quota: 0,
    off: 0,
  };
  for (const l of lines) n[showOf(l)]++;
  const backs = lines
    .filter((l) => l.status.group === "waiting" && l.status.until !== undefined && l.status.until > now)
    .map((l) => l.status.until as number);
  const first = backs.length > 0 ? Math.min(...backs) : undefined;
  const words: Record<Show, string> = {
    needs: t("needYou", { count: n.needs }),
    serving: t("serving", { count: n.serving }),
    waiting:
      first === undefined || n.waiting === 0
        ? t("waiting", { count: n.waiting })
        : t(n.waiting === 1 ? "waitingUntil" : "waitingFirst", {
            count: n.waiting,
            clock: clockText(first, now),
          }),
    unchecked: t("notChecked", { count: n.unchecked }),
    aside: t("aside", { count: n.aside }),
    quota: t("quotaOnly", { count: n.quota }),
    off: t("turnedOff", { count: n.off }),
  };
  const total = t("accounts", { count: lines.length });
  return [
    {
      text: services > 0 ? `${total} ${t("services", { count: services })}` : total,
      count: lines.length,
    },
    ...SHOWS.filter((show) => n[show] > 0 || show === showing).map((show) => ({
      text: words[show],
      count: n[show],
      show,
    })),
  ];
}

export const SORTS = ["order", "name", "needs"] as const;

export type Sort = (typeof SORTS)[number];

export const isSort = (value: unknown): value is Sort => (SORTS as readonly unknown[]).includes(value);

const NEED_RANK: Record<Show, number> = {
  needs: 0,
  waiting: 1,
  unchecked: 2,
  serving: 3,
  aside: 4,
  quota: 5,
  off: 6,
};

const byName = (x: Line, y: Line) => x.name.localeCompare(y.name) || x.account.id.localeCompare(y.account.id);

const byNeed = (x: Line, y: Line) => NEED_RANK[showOf(x)] - NEED_RANK[showOf(y)];

const sectionNeed = (s: Section) =>
  Math.min(...s.groups.flatMap((g) => g.lines.map((l) => NEED_RANK[showOf(l)])));

export function arrange(
  sections: readonly Section[],
  pick: { query: string; show?: Show; sort: Sort },
): Section[] {
  const kept = (l: Line) =>
    matchesSearch(l, pick.query) && (pick.show === undefined || showOf(l) === pick.show);
  const order = pick.sort === "name" ? byName : pick.sort === "needs" ? byNeed : undefined;
  const shown = sections
    .map((s) => ({
      ...s,
      groups: s.groups
        .map((g) => {
          const lines = g.lines.filter(kept);
          return { ...g, lines: order ? lines.sort(order) : lines };
        })
        .filter((g) => g.lines.length > 0),
    }))
    .filter((s) => s.groups.length > 0);
  return pick.sort === "needs" ? shown.sort((x, y) => sectionNeed(x) - sectionNeed(y)) : shown;
}

export interface Address {
  show?: Show;
  sort: Sort;
}

export function accountsAddress(hash: string): Address {
  const at = hash.indexOf("?");
  const q = new URLSearchParams(at < 0 ? "" : hash.slice(at + 1));
  const show = q.get("show");
  const sort = q.get("sort");
  return { show: isShow(show) ? show : undefined, sort: isSort(sort) ? sort : "order" };
}

export function accountsHash(a: Address): string {
  const q = new URLSearchParams();
  if (a.show) q.set("show", a.show);
  if (a.sort !== "order") q.set("sort", a.sort);
  const s = q.toString();
  return s ? `#/accounts?${s}` : "#/accounts";
}

export function matchesSearch(line: Line, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  const a = line.account;
  return [
    line.name,
    a.label,
    a.id,
    a.public_id,
    providerName(a.extension),
    a.extension,
    line.plan?.name,
    line.status.word,
  ]
    .filter((s): s is string => !!s)
    .some((s) => s.toLowerCase().includes(q));
}

export function linesOf(sections: readonly Section[]): Line[] {
  return sections.flatMap((s) => s.groups.flatMap((g) => g.lines));
}

export function firstNeeding(sections: readonly Section[]): Line | undefined {
  return linesOf(sections).find((l) => l.status.group === "needs" && l.status.fix?.primary);
}
