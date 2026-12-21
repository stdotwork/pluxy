import type { Account } from "../api/accounts";
import type { ClientKey } from "../api/config";
import type { QuotaLimit } from "../api/quota";
import type { SetupClient } from "../api/setup";
import type { UsageBucket, UsageGroup } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import type { MemberWindow, PoolMember } from "../base/pool";
import { type Pace, poolMaths } from "../base/pool";
import { type PlanLook, planAbout, planLook } from "../base/tiers";
import {
  accountCondition,
  accountName,
  backWhen,
  type Condition,
  conditionUnchecked,
  type Group,
  keyName,
  leftPercent,
  providerName,
  rowWindows,
  windowName,
} from "../parts/account";
import type { Windows } from "../parts/hooks";
import { isQuotaOnly } from "../parts/quotaOnly";
import { keptAside, statusWord } from "../parts/status";
import { failureGroupOf, failureWord } from "../states";
import { strings } from "../strings";
import { succeededPercent } from "./activity";
import { servingKind } from "./routing.helpers";

const t = strings("home.logic", {
  safeMode: "pluxy is in safe mode.",
  safeModeNote:
    "No provider runs in safe mode, so every request fails. Restart pluxy without safe mode to serve again.",
  needsYou: { one: "{count} account needs you.", other: "{count} accounts need you." },
  nothingServing: "Nothing is serving.",
  nothingServingNote: "Requests from your coding tools fail until an account serves again.",
  quotaOnly: "Your accounts only show their quota.",
  quotaOnlyNote:
    "pluxy sends no requests through them. To use one for requests, open it and choose Use for requests.",
  firstBack: " The first is back {when}.",
  outUntil: "{provider} is out. Back {when}.",
  outNoTime: "{provider} has nothing serving.",
  outMany: {
    one: "{first} and {count} other provider are out.",
    other: "{first} and {count} other providers are out.",
  },
  outNote: "Requests for {provider} fail until it is back. Your other providers keep serving.",
  outManyNote: "Requests for them fail until they are back. Your other providers keep serving.",
  nothingNeedsYou: "Nothing needs you.",
  everythingServing: "Everything is serving.",
  statusUnread: "Could not check which providers are running.",
  statusUnreadNote: "Accounts with a provider stay unchecked until pluxy's status is read.",
  mostFailed: "Accounts are serving, but most requests failed.",
  mostFailedNote: "Requests lists the failed requests, with the reason for each.",
  noAccounts: "pluxy has no accounts yet.",
  serving: "{count} serving",
  waiting: "{count} waiting",
  waitingUntil: "{count} waiting until {when}",
  waitingFirst: "{count} waiting, the first until {when}",
  needs: "{count} needs you",
  needsMany: "{count} need you",
  notChecked: "{count} not checked",
  keptAside: "{count} kept aside",
  quotaOnlyCount: "{count} quota only",
  turnedOff: "{count} turned off",
  lastRequest: "last request {when}",
  noRequestYet: "no requests yet",
  connected: "{names} {verb} connected to pluxy.",
  installed: "{names} {verb} installed but not connected to pluxy.",
  noTool: "No coding tool is connected to pluxy yet.",
  is: "is",
  are: "are",
  twoTools: "{first} and {second}",
  manyTools: { one: "{first} and {count} other tool", other: "{first} and {count} other tools" },
  fiveHour: "5-hour",
  daily: "Daily",
  weekly: "Weekly",
  monthly: "Monthly",
  api: "API",
});

export interface Counts {
  needs: number;
  waiting: number;
  serving: number;
  off: number;
  aside?: number;
  unchecked?: number;
  quotaOnly?: number;
  allQuotaOnly?: boolean;
  total: number;
}

export const noAccountsTitle = () => t("noAccounts");

export interface Grouped {
  groups: Record<Group, Account[]>;
  aside: Account[];
  unchecked: Account[];
  quotaOnly: Account[];
  counts: Counts;
  firstBack?: number;
  order: Map<string, number>;
}

export function groupAccounts(
  list: Account[],
  running?: ReadonlySet<string>,
  now = Date.now(),
  statusFailed = false,
): Grouped {
  const groups: Record<Group, Account[]> = { needs: [], waiting: [], serving: [], off: [] };
  const aside: Account[] = [];
  const unchecked: Account[] = [];
  const quotaOnly: Account[] = [];
  const byExt = new Map<string, Account[]>();
  for (const a of list) {
    const ext = a.extension ?? "";
    byExt.set(ext, [...(byExt.get(ext) ?? []), a]);
  }
  const servingByExt = new Map<string, string | null | undefined>();
  for (const [ext, accounts] of byExt) servingByExt.set(ext, servingKind(accounts));
  let firstBack: number | undefined;
  const order = new Map<string, number>();
  for (const [i, a] of list.entries()) {
    order.set(a.id, i);
    const c = accountCondition(a, running, now);
    if (statusFailed && conditionUnchecked(a, c, running)) {
      unchecked.push(a);
      continue;
    }
    if (isQuotaOnly(a) && (c.group === "serving" || c.group === "waiting")) {
      quotaOnly.push(a);
      continue;
    }
    if (c.group === "serving" && keptAside(a, servingByExt.get(a.extension ?? ""))) {
      aside.push(a);
      continue;
    }
    groups[c.group].push(a);
    if (c.group === "waiting" && c.until !== undefined && c.until > now)
      firstBack = firstBack === undefined ? c.until : Math.min(firstBack, c.until);
  }
  const counts: Counts = {
    needs: groups.needs.length,
    waiting: groups.waiting.length,
    serving: groups.serving.length,
    off: groups.off.length,
    ...(aside.length > 0 ? { aside: aside.length } : {}),
    ...(unchecked.length > 0 ? { unchecked: unchecked.length } : {}),
    ...(quotaOnly.length > 0 ? { quotaOnly: quotaOnly.length } : {}),
    ...(list.length > 0 && list.every(isQuotaOnly) ? { allQuotaOnly: true } : {}),
    total: list.length,
  };
  return { groups, aside, unchecked, quotaOnly, counts, firstBack, order };
}

export type Access = "subscription" | "key" | "other";

export const accessOf = (kind?: string): Access =>
  kind === "oauth" ? "subscription" : kind === "api_key" ? "key" : "other";

export interface Member {
  account: Account;
  name: string;
  condition: Condition;
  unchecked: boolean;
  windows?: Windows;
  plan?: PlanLook;
}

export interface PoolWindow {
  seconds: number;
  label: string;
  members: PoolMember[];
}

export interface Pool {
  access: Access;
  serves: boolean;
  quotaOnly: boolean;
  members: Member[];
  serving: number;
  off: number;
  windows: PoolWindow[];
  back?: number;
}

export interface Provider {
  extension: string;
  name: string;
  pools: Pool[];
  out: boolean;
  back?: number;
}

const HOUR = 3600;
const DAY = 86400;

export function windowLabel(seconds: number, fallback?: QuotaLimit): string {
  if (seconds === 5 * HOUR) return t("fiveHour");
  if (seconds === DAY) return t("daily");
  if (seconds === 7 * DAY) return t("weekly");
  if (seconds >= 28 * DAY && seconds <= 31 * DAY) return t("monthly");
  return fallback ? windowName(fallback) : t("fiveHour");
}

export function planOf(a: Account, w?: Windows): PlanLook | undefined {
  const plan = w?.plan;
  if (plan) return planLook({ provider: a.extension ?? "", plan, tier: w?.tier });
  if (accessOf(a.kind) === "key")
    return { name: t("api"), step: "api", about: planAbout({ plan: t("api"), price: "api" }) };
  return undefined;
}

function memberOf(
  a: Account,
  windows: ReadonlyMap<string, Windows>,
  running: ReadonlySet<string> | undefined,
  now: number,
  statusFailed: boolean,
  mask: (name: string, a: Account) => string,
): Member {
  const condition = accountCondition(a, running, now);
  const w = windows.get(a.id);
  return {
    account: a,
    name: mask(accountName(a), a),
    condition,
    unchecked: statusFailed && conditionUnchecked(a, condition, running),
    windows: w,
    plan: planOf(a, w),
  };
}

const readLimits = (m: Member) => (m.windows?.state === "read" ? rowWindows(m.windows.limits) : []);

function poolWindows(members: Member[], now: number): PoolWindow[] {
  const seen = new Map<number, { count: number; sample: QuotaLimit }>();
  for (const m of members) {
    for (const l of readLimits(m)) {
      const s = l.window_seconds ?? 0;
      const had = seen.get(s);
      seen.set(s, { count: (had?.count ?? 0) + 1, sample: had?.sample ?? l });
    }
  }
  const picked = [...seen.entries()]
    .sort((a, b) => b[1].count - a[1].count || a[0] - b[0])
    .slice(0, 2)
    .sort((a, b) => a[0] - b[0]);
  const shown = members.filter((m) => m.condition.group !== "off");
  return picked.map(([seconds, { sample }]) => ({
    seconds,
    label: windowLabel(seconds, sample),
    members: shown.map((m) => poolMember(m, seconds, now)),
  }));
}

export function believableReset(l: QuotaLimit, now: number): number | undefined {
  if (!l.resets_at) return undefined;
  const at = l.resets_at * 1000;
  const window = (l.window_seconds ?? 0) * 1000;
  return window > 0 && at - now > window * 1.05 ? undefined : at;
}

function poolMember(m: Member, seconds: number, now: number): PoolMember {
  const limits = readLimits(m);
  const limit = limits.find((l) => l.window_seconds === seconds);
  const out = m.condition.group === "needs" || m.unchecked;
  const left = limit && !out ? leftPercent(limit) : undefined;
  const member: PoolMember = {
    id: m.account.id,
    name: m.name,
    windows: limits.map(
      (l): MemberWindow => ({
        label: windowLabel(l.window_seconds ?? 0, l),
        reading: {
          usedPercent: leftPercent(l) === undefined ? undefined : 100 - (leftPercent(l) ?? 0),
          resetsAt: believableReset(l, now),
          windowMs: (l.window_seconds ?? 0) * 1000,
        },
      }),
    ),
  };
  if (m.plan) member.plan = m.plan;
  if (m.condition.kind === "exhausted") member.exhausted = true;
  if (left !== undefined) member.usedPercent = 100 - left;
  const resetsAt = limit && !out ? believableReset(limit, now) : undefined;
  if (resetsAt !== undefined) {
    member.resetsAt = resetsAt;
    member.windowMs = seconds * 1000;
  }
  if (out || m.condition.group === "waiting") member.note = statusWord(m.account, m.condition);
  if (
    m.condition.group === "waiting" &&
    limit !== undefined &&
    left === undefined &&
    m.condition.until &&
    m.condition.until > now
  ) {
    member.usedPercent = 100;
    member.resetsAt = m.condition.until;
  }
  return member;
}

function soonest(members: Member[], now: number): number | undefined {
  let back: number | undefined;
  for (const m of members) {
    const until = m.condition.until;
    if (m.condition.group === "waiting" && until !== undefined && until > now)
      back = Math.min(back ?? until, until);
  }
  return back;
}

export function providersOf(input: {
  accounts: Account[];
  windows: ReadonlyMap<string, Windows>;
  running?: ReadonlySet<string>;
  now: number;
  statusFailed?: boolean;
  mask?: (name: string, a: Account) => string;
}): Provider[] {
  const { now } = input;
  const by = new Map<string, Account[]>();
  for (const a of input.accounts) {
    const key = a.extension ?? "";
    by.set(key, [...(by.get(key) ?? []), a]);
  }
  return [...by].map(([extension, list]) => {
    const kind = servingKind(list);
    const byAccess = new Map<Access, Member[]>();
    const watched: Member[] = [];
    for (const a of list) {
      const access = accessOf(a.kind);
      const m = memberOf(
        a,
        input.windows,
        input.running,
        now,
        input.statusFailed ?? false,
        input.mask ?? ((name) => name),
      );
      if (isQuotaOnly(a)) watched.push(m);
      else byAccess.set(access, [...(byAccess.get(access) ?? []), m]);
    }
    const serves = kind === null || kind === undefined ? undefined : accessOf(kind);
    const pools: Pool[] = [...byAccess]
      .map(([access, members]) => ({
        access,
        serves: serves === undefined || serves === access,
        quotaOnly: false,
        members,
        serving: members.filter((m) => m.condition.group === "serving" && !m.unchecked).length,
        off: members.filter((m) => m.condition.group === "off").length,
        windows: poolWindows(members, now),
        back: soonest(members, now),
      }))
      .sort((a, b) => Number(b.serves) - Number(a.serves));
    if (watched.length > 0)
      pools.push({
        access: accessOf(watched[0]?.account.kind),
        serves: false,
        quotaOnly: true,
        members: watched,
        serving: 0,
        off: watched.filter((m) => m.condition.group === "off").length,
        windows: poolWindows(watched, now),
      });
    const main = pools.filter((p) => p.serves);
    const live = main.flatMap((p) => p.members).filter((m) => m.condition.group !== "off" && !m.unchecked);
    const asideLive = pools.some(
      (p) => !p.serves && !p.quotaOnly && p.members.some((m) => m.condition.group !== "off"),
    );
    const out = (live.length > 0 || (main.length > 0 && asideLive)) && main.every((p) => p.serving === 0);
    return {
      extension,
      name: providerName(extension || undefined),
      pools,
      out,
      back: out ? soonest(live, now) : undefined,
    };
  });
}

export type VerdictKind =
  | "safe-mode"
  | "no-accounts"
  | "nothing-serving"
  | "provider-out"
  | "needs-you"
  | "unchecked"
  | "most-failed"
  | "waiting"
  | "quota-only"
  | "serving";

export type VerdictTone = "good" | "warn" | "bad" | "muted";

export interface Verdict {
  kind: VerdictKind;
  tone: VerdictTone;
  headline: string;
  note?: string;
}

export function verdictOf(input: {
  status?: { safe_mode: boolean };
  counts: Counts;
  firstBack?: number;
  providers?: Provider[];
  week?: { total: number; failed: number };
  now?: number;
}): Verdict {
  const { status, counts, firstBack, week } = input;
  const now = input.now ?? Date.now();
  if (status?.safe_mode)
    return { kind: "safe-mode", tone: "bad", headline: t("safeMode"), note: t("safeModeNote") };
  if (counts.total === 0) return { kind: "no-accounts", tone: "muted", headline: t("noAccounts") };
  if ((counts.unchecked ?? 0) > 0)
    return { kind: "unchecked", tone: "muted", headline: t("statusUnread"), note: t("statusUnreadNote") };
  if (counts.allQuotaOnly) {
    if (counts.needs > 0)
      return { kind: "needs-you", tone: "warn", headline: t("needsYou", { count: counts.needs }) };
    return { kind: "quota-only", tone: "muted", headline: t("quotaOnly"), note: t("quotaOnlyNote") };
  }
  if (counts.serving === 0) {
    const back =
      firstBack !== undefined && firstBack > now ? t("firstBack", { when: backWhen(firstBack, now) }) : "";
    return {
      kind: "nothing-serving",
      tone: "bad",
      headline: t("nothingServing"),
      note: t("nothingServingNote") + back,
    };
  }
  const out = (input.providers ?? []).filter((p) => p.out);
  const first = out[0];
  if (first) {
    if (out.length > 1)
      return {
        kind: "provider-out",
        tone: "warn",
        headline: t("outMany", { first: first.name, count: out.length - 1 }),
        note: t("outManyNote"),
      };
    return {
      kind: "provider-out",
      tone: "warn",
      headline:
        first.back !== undefined
          ? t("outUntil", { provider: first.name, when: backWhen(first.back, now) })
          : t("outNoTime", { provider: first.name }),
      note: t("outNote", { provider: first.name }),
    };
  }
  if (counts.needs > 0)
    return { kind: "needs-you", tone: "warn", headline: t("needsYou", { count: counts.needs }) };
  if (week && week.total > 0 && week.failed * 2 > week.total)
    return { kind: "most-failed", tone: "warn", headline: t("mostFailed"), note: t("mostFailedNote") };
  if (counts.waiting > 0) return { kind: "waiting", tone: "good", headline: t("nothingNeedsYou") };
  return { kind: "serving", tone: "good", headline: t("everythingServing") };
}

export function countsLine(input: {
  counts: Counts;
  last?: string | null;
  verdict?: VerdictKind;
  back?: string;
}): string {
  const { counts, last, verdict, back } = input;
  const parts: string[] = [];
  if (counts.serving > 0) parts.push(t("serving", { count: counts.serving }));
  if (counts.waiting > 0)
    parts.push(
      back === undefined
        ? t("waiting", { count: counts.waiting })
        : t(counts.waiting === 1 ? "waitingUntil" : "waitingFirst", { count: counts.waiting, when: back }),
    );
  if (counts.needs > 0 && verdict !== "needs-you")
    parts.push(t(counts.needs === 1 ? "needs" : "needsMany", { count: counts.needs }));
  if (counts.unchecked && counts.unchecked > 0) parts.push(t("notChecked", { count: counts.unchecked }));
  if (counts.aside && counts.aside > 0) parts.push(t("keptAside", { count: counts.aside }));
  if (counts.quotaOnly && counts.quotaOnly > 0 && verdict !== "quota-only")
    parts.push(t("quotaOnlyCount", { count: counts.quotaOnly }));
  if (counts.off > 0) parts.push(t("turnedOff", { count: counts.off }));
  if (last !== null) parts.push(last === undefined ? t("noRequestYet") : t("lastRequest", { when: last }));
  return parts.join(" · ");
}

export interface Comeback {
  at: number;
  extension: string;
  provider: string;
  what: "back" | "reset";
  names: string[];
  window?: string;
  gain?: number;
}

const minuteOf = (ms: number) => Math.round(ms / 60_000);

export function comebacks(providers: Provider[], now: number): Comeback[] {
  const out = new Map<string, Comeback>();
  const add = (key: string, item: Comeback) => {
    const had = out.get(key);
    out.set(key, {
      ...item,
      at: Math.min(had?.at ?? item.at, item.at),
      names: [...(had?.names ?? []), ...item.names],
      gain: item.gain === undefined ? had?.gain : (had?.gain ?? 0) + item.gain,
    });
  };
  for (const p of providers) {
    for (const pool of p.pools) {
      if (!pool.serves && !pool.quotaOnly) continue;
      const own = pool.quotaOnly ? "quota-only" : pool.access;
      const back = new Map<string, number>();
      for (const m of pool.members) {
        const until = m.condition.until;
        if (m.condition.group === "waiting" && until !== undefined && until > now)
          back.set(m.account.id, until);
      }
      const covered = new Set<string>();
      for (const w of pool.windows) {
        const known = w.members.filter((x) => x.usedPercent !== undefined).length;
        for (const x of w.members) {
          if (
            x.usedPercent === undefined ||
            x.usedPercent <= 0 ||
            x.resetsAt === undefined ||
            x.resetsAt <= now
          )
            continue;
          const until = back.get(x.id);
          const returns = until !== undefined && minuteOf(until) === minuteOf(x.resetsAt);
          if (returns && covered.has(x.id)) continue;
          if (returns) covered.add(x.id);
          const what = returns ? "back" : "reset";
          add(`${what} ${p.extension} ${own} ${w.seconds} ${minuteOf(x.resetsAt)}`, {
            at: x.resetsAt,
            extension: p.extension,
            provider: p.name,
            what,
            names: [x.name],
            window: w.label,
            gain: known > 0 && !pool.quotaOnly ? x.usedPercent / known : undefined,
          });
        }
      }
      for (const m of pool.members) {
        const until = back.get(m.account.id);
        if (until === undefined || covered.has(m.account.id)) continue;
        add(`back ${p.extension} ${own} ${minuteOf(until)}`, {
          at: until,
          extension: p.extension,
          provider: p.name,
          what: "back",
          names: [m.name],
        });
      }
    }
  }
  return [...out.values()].sort((a, b) => a.at - b.at || a.provider.localeCompare(b.provider));
}

export interface Share {
  id: string;
  name: string;
  requests: number;
  failed: number;
  extension?: string;
  href: string;
}

export function byTool(
  groups: UsageGroup[],
  keys: ClientKey[] | undefined,
  mask: (label: string) => string = (l) => l,
): { shares: Share[]; named: boolean } {
  const shares = groups.map((g) => ({
    id: g.name,
    name: keyName(g.name, keys, undefined, mask) ?? g.name,
    requests: g.total_requests,
    failed: g.failure_count,
    href: `#/requests?key=${encodeURIComponent(g.name)}`,
  }));
  const named = groups.some((g) => !!keys?.find((k) => k.id === g.name)?.label?.trim());
  return { shares, named };
}

export function byAccount(groups: UsageGroup[], accounts: Account[]): Share[] {
  return groups.map((g) => {
    const a = accounts.find((x) => x.id === g.name || x.public_id === g.name);
    return {
      id: g.name,
      name: a ? accountName(a) : g.label?.trim() || g.name,
      requests: g.total_requests,
      failed: g.failure_count,
      extension: a?.extension ?? g.provider,
      href: `#/requests?account=${encodeURIComponent(a?.id ?? g.name)}`,
    };
  });
}

export interface FailureGroup {
  word: string;
  model?: string;
  count: number;
  at: number;
  href: string;
}

export function failureGroups(events: UsageEvent[]): FailureGroup[] {
  const out = new Map<string, FailureGroup>();
  for (const e of events) {
    if (!e.failed) continue;
    const word = failureWord(e);
    const model = e.model || undefined;
    const key = `${word}\n${model ?? ""}`;
    const at = Date.parse(e.timestamp);
    const had = out.get(key);
    const q = new URLSearchParams({ failed: "1" });
    const reason = failureGroupOf(e.error_code);
    if (reason) q.set("reason", reason);
    if (model) q.set("model", model);
    out.set(key, {
      word,
      model,
      count: (had?.count ?? 0) + 1,
      at: Math.max(had?.at ?? 0, Number.isNaN(at) ? 0 : at),
      href: `#/requests?${q}`,
    });
  }
  return [...out.values()].sort((a, b) => b.count - a.count || b.at - a.at);
}

export const READ_MS = 15_000;

export const DAYS = 7;

export const weekStart = (_now?: Date) => `${DAYS}d`;

export const usageQuery = (_now?: Date) => `since=${weekStart()}&bucket=1h`;

export function successPercent(success: number, total: number): string | undefined {
  if (total <= 0) return undefined;
  return succeededPercent(success, total);
}

export interface ToolLine {
  text: string;
  link?: "connect" | "connectTool";
  state: "connected" | "installed" | "none";
}

function names(tools: SetupClient[]): string {
  const first = tools[0]?.name ?? "";
  if (tools.length === 1) return first;
  if (tools.length === 2) return t("twoTools", { first, second: tools[1]?.name ?? "" });
  return t("manyTools", { first, count: tools.length - 1 });
}

export function toolLine(clients: SetupClient[]): ToolLine {
  const known = clients.filter((c) => c.state !== "unchecked");
  const connected = known.filter((c) => c.state === "configured");
  if (connected.length > 0) {
    return {
      state: "connected",
      text: t("connected", { names: names(connected), verb: connected.length === 1 ? t("is") : t("are") }),
    };
  }
  const installed = known.filter((c) => c.installed);
  if (installed.length > 0) {
    return {
      state: "installed",
      link: "connect",
      text: t("installed", { names: names(installed), verb: installed.length === 1 ? t("is") : t("are") }),
    };
  }
  return { state: "none", link: "connectTool", text: t("noTool") };
}

export interface Read<T> {
  phase: "loading" | "ready" | "failed";
  data?: T;
  error?: string;
  status?: number;
  at?: number;
}

export function staleOf(reads: Read<unknown>[]): { at?: number; error?: string } | undefined {
  const stale = reads.filter((r) => r.phase === "failed" && r.data !== undefined);
  if (stale.length === 0) return undefined;
  const times = stale.map((r) => r.at).filter((n): n is number => n !== undefined);
  return { at: times.length > 0 ? Math.min(...times) : undefined, error: stale[0]?.error };
}

export interface WindowGlance {
  seconds: number;
  label: string;
  members: PoolMember[];
  left?: number;
  read: number;
  pace?: Pace;
  refill?: { at: number; gain: number };
  resetsAt?: number;
}

export type ProviderState = "out" | "low" | "ok" | "off" | "watch";

export interface ProviderGlance {
  provider: Provider;
  main: Pool[];
  aside: Pool[];
  watched: Pool[];
  serving: number;
  counted: number;
  live: boolean;
  state: ProviderState;
  week?: { requests: number; failed: number };
}

export const LOW_LEFT = 20;

export function windowGlance(w: PoolWindow, now: number): WindowGlance {
  const maths = poolMaths(w.members, now);
  const read = maths.segments.filter((x) => x.left !== undefined).length;
  let resetsAt: number | undefined;
  for (const m of w.members)
    if (m.usedPercent !== undefined && m.resetsAt !== undefined && m.resetsAt > now)
      resetsAt = Math.min(resetsAt ?? m.resetsAt, m.resetsAt);
  const glance: WindowGlance = { seconds: w.seconds, label: w.label, members: w.members, read };
  if (maths.left !== undefined) glance.left = maths.left;
  if (maths.pace) glance.pace = maths.pace;
  if (maths.nextRefill && w.members.length > 1) glance.refill = maths.nextRefill;
  if (resetsAt !== undefined) glance.resetsAt = resetsAt;
  return glance;
}

export function glanceOf(
  provider: Provider,
  now: number,
  week?: ReadonlyMap<string, { requests: number; failed: number }>,
): ProviderGlance {
  const main = provider.pools.filter((x) => x.serves);
  const aside = provider.pools.filter((x) => !x.serves && !x.quotaOnly);
  const watched = provider.pools.filter((x) => x.quotaOnly);
  const counted = main.flatMap((x) => x.members);
  const live = counted.some((m) => m.condition.group !== "off");
  const lefts = main.flatMap((x) => x.windows.map((w) => poolMaths(w.members, now).left));
  const state: ProviderState = provider.out
    ? "out"
    : main.length === 0 && watched.length > 0
      ? "watch"
      : !live
        ? "off"
        : lefts.some((l) => l !== undefined && l <= LOW_LEFT)
          ? "low"
          : "ok";
  const glance: ProviderGlance = {
    provider,
    main,
    aside,
    watched,
    serving: main.reduce((n, x) => n + x.serving, 0),
    counted: counted.length,
    live,
    state,
  };
  const used = week?.get(provider.extension);
  if (used) glance.week = used;
  return glance;
}

export interface Outage {
  waiting: Member[];
  carriers: Member[];
  back?: number;
}

const untilOf = (m: Member) => m.condition.until ?? Number.POSITIVE_INFINITY;

export function outageOf(g: ProviderGlance): Outage | undefined {
  const members = g.main.flatMap((x) => x.members).filter((m) => !m.unchecked);
  const waiting = members
    .filter((m) => m.condition.group === "waiting")
    .sort((a, b) => untilOf(a) - untilOf(b));
  if (waiting.length === 0) return undefined;
  const carriers = members.filter((m) => m.condition.group === "serving");
  const outage: Outage = { waiting, carriers };
  if (g.provider.back !== undefined) outage.back = g.provider.back;
  return outage;
}

export function weekByProvider(groups: UsageGroup[]): Map<string, { requests: number; failed: number }> {
  const out = new Map<string, { requests: number; failed: number }>();
  for (const g of groups) {
    const had = out.get(g.name);
    out.set(g.name, {
      requests: (had?.requests ?? 0) + g.total_requests,
      failed: (had?.failed ?? 0) + g.failure_count,
    });
  }
  return out;
}

export interface DayCount {
  day: number;
  requests: number;
  failed: number;
}

export function dailyCounts(series: UsageBucket[], now: number, days = DAYS): DayCount[] {
  const today = new Date(now);
  const out: DayCount[] = Array.from({ length: days }, (_, i) => ({
    day: new Date(today.getFullYear(), today.getMonth(), today.getDate() - (days - 1 - i)).getTime(),
    requests: 0,
    failed: 0,
  }));
  for (const b of series) {
    const at = Date.parse(b.start);
    if (Number.isNaN(at)) continue;
    let slot: DayCount | undefined;
    for (const d of out) if (d.day <= at) slot = d;
    if (!slot) continue;
    slot.requests += b.requests;
    slot.failed += b.failure_count;
  }
  return out;
}
