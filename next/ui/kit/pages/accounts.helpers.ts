import type { Account, Chain, Package } from "../api";
import type { PoolMember } from "../base/meter";
import { poolMaths } from "../base/pool";
import type { PlanLook } from "../base/tiers";
import { clockText } from "../base/when";
import { accountName, providerName } from "../parts/account";
import type { LineWindow, WindowsState } from "../parts/accountLine";
import type { Windows } from "../parts/hooks";
import { isQuotaOnly } from "../parts/quotaOnly";
import { type AccountStatus, accountStatus, type StatusGroup } from "../parts/status";
import { strings } from "../strings";
import { type Access, providersOf } from "./home.helpers";
import { groupTiers, servingKind } from "./routing.helpers";

const t = strings("accounts.words", {
  signInWith: "a sign-in with {provider}",
  apiKey: "an API key",
  inSettingsFile: "{kind}, set in pluxy's settings file",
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
  asideHint: "{provider} requests use your {serving}. These take requests only through a fallback you build.",
  asideHintOne:
    "{provider} requests use your {serving}. It takes requests only through a fallback you build.",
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

export interface Section {
  extension: string;
  name: string;
  servingKind?: string | null;
  summary: string;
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
    return {
      extension: p.extension,
      name: p.name,
      servingKind: kind,
      summary: summaryOf(
        groups.find((g) => g.key === "main"),
        now,
      ),
      groups,
    };
  });
}

function summaryOf(main: PoolGroup | undefined, now: number): string {
  if (!main) return "";
  const first = main.lines[0]?.windows[0];
  const members = main.lines
    .map((l) => l.windows.find((w) => w.seconds === first?.seconds)?.member)
    .filter((m): m is PoolMember => m !== undefined && m.usedPercent !== undefined);
  const left = first ? poolMaths(members, now).left : undefined;
  if (first && left !== undefined) {
    const window = first.label.toLowerCase();
    return members.length > 1
      ? t("pooledLeft", { left, window, count: members.length })
      : t("pooledLeftOne", { left, window });
  }
  const serving = main.lines.filter((l) => l.status.group === "serving").length;
  return t("servingOf", { serving, total: main.lines.length });
}

export type GroupCounts = Record<StatusGroup, number>;

export function statusCounts(lines: readonly Line[]): GroupCounts {
  const n: GroupCounts = { needs: 0, waiting: 0, serving: 0, aside: 0, off: 0, unchecked: 0 };
  for (const l of lines) n[l.status.group]++;
  return n;
}

export function factsLine(lines: readonly Line[], services: number, now: number): string[] {
  const n = statusCounts(lines);
  const aside = lines.filter((l) => l.status.kind === "kept_aside").length;
  const quota = n.aside - aside;
  const backs = lines
    .filter((l) => l.status.group === "waiting" && l.status.until !== undefined && l.status.until > now)
    .map((l) => l.status.until as number);
  const first = backs.length > 0 ? Math.min(...backs) : undefined;
  const waiting =
    n.waiting === 0
      ? ""
      : first === undefined
        ? t("waiting", { count: n.waiting })
        : t(n.waiting === 1 ? "waitingUntil" : "waitingFirst", {
            count: n.waiting,
            clock: clockText(first, now),
          });
  const total = t("accounts", { count: lines.length });
  return [
    services > 0 ? `${total} ${t("services", { count: services })}` : total,
    n.needs ? t("needYou", { count: n.needs }) : "",
    n.serving ? t("serving", { count: n.serving }) : "",
    waiting,
    n.unchecked ? t("notChecked", { count: n.unchecked }) : "",
    aside ? t("aside", { count: aside }) : "",
    quota ? t("quotaOnly", { count: quota }) : "",
    n.off ? t("turnedOff", { count: n.off }) : "",
  ].filter(Boolean);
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
