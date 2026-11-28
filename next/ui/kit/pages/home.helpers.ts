import type { Account } from "../api/accounts";
import type { SetupClient } from "../api/setup";
import type { UsageBucket, UsageGroup } from "../api/usage";
import {
  accountCondition,
  backWhen,
  conditionUnchecked,
  type Group,
  leftPercent,
  rowWindows,
} from "../parts/account";
import type { Windows } from "../parts/hooks";
import { strings } from "../strings";

const t = strings("home.logic", {
  safeMode: "pluxy is in safe mode.",
  safeModeNote:
    "No provider runs in safe mode, so every request fails. Restart pluxy without safe mode to serve again.",
  needsYou: { one: "{count} account needs you.", other: "{count} accounts need you." },
  nothingServing: "Nothing is serving.",
  nothingServingNote: "Requests from your coding tools fail until an account serves again.",
  firstBack: " The first is back {when}.",
  nothingNeedsYou: "Nothing needs you.",
  everythingServing: "Everything is serving.",
  statusUnread: "Could not check which providers are running.",
  statusUnreadNote: "Accounts with a provider stay unchecked until pluxy's status is read.",
  mostFailed: "Accounts are serving, but most requests failed.",
  mostFailedNote: "Activity lists the failed requests, with the reason for each.",
  noAccounts: "pluxy has no accounts yet.",
  waiting: "{count} waiting",
  serving: "{count} serving",
  notChecked: "{count} not checked",
  turnedOff: "{count} turned off",
  requests: {
    one: "{n} request in 7 days, {percent} succeeded",
    other: "{n} requests in 7 days, {percent} succeeded",
  },
  hotspot: "{count} of the {total} failed requests asked for {model}.",
  hotspotAll: "All {total} failed requests asked for {model}.",
  connected: "{names} {verb} connected to pluxy.",
  installed: "{names} {verb} installed but not connected to pluxy.",
  noTool: "No coding tool is connected to pluxy yet.",
  is: "is",
  are: "are",
  twoTools: "{first} and {second}",
  manyTools: { one: "{first} and {count} other tool", other: "{first} and {count} other tools" },
  today: "Today",
  chart: "{total} requests in the last 7 days, {failed} failed",
  chartOne: "1 request in the last 7 days, {failed} failed",
  day: "{day}: {total} requests, {failed} failed",
  dayOne: "{day}: 1 request, {failed} failed",
});

export interface Counts {
  needs: number;
  waiting: number;
  serving: number;
  off: number;
  unchecked?: number;
  total: number;
}

export const noAccountsTitle = () => t("noAccounts");

export interface Grouped {
  groups: Record<Group, Account[]>;
  unchecked: Account[];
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
  const unchecked: Account[] = [];
  let firstBack: number | undefined;
  const order = new Map<string, number>();
  for (const [i, a] of list.entries()) {
    order.set(a.id, i);
    const c = accountCondition(a, running, now);
    if (statusFailed && conditionUnchecked(a, c, running)) {
      unchecked.push(a);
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
    ...(unchecked.length > 0 ? { unchecked: unchecked.length } : {}),
    total: list.length,
  };
  return { groups, unchecked, counts, firstBack, order };
}

export function leastLeft(w?: Windows): number | undefined {
  if (w?.state !== "read") return undefined;
  const left = rowWindows(w.limits)
    .map(leftPercent)
    .filter((n): n is number => n !== undefined);
  return left.length > 0 ? Math.min(...left) : undefined;
}

export interface ProviderGroup {
  extension: string;
  accounts: Account[];
  serving: number;
  unchecked: number;
}

export function providerGroups(
  grouped: Grouped,
  windows: ReadonlyMap<string, Windows>,
  running?: ReadonlySet<string>,
  now = Date.now(),
): ProviderGroup[] {
  const waiting = [...grouped.groups.waiting].sort((x, y) => {
    const ux = accountCondition(x, running, now).until ?? Number.POSITIVE_INFINITY;
    const uy = accountCondition(y, running, now).until ?? Number.POSITIVE_INFINITY;
    return ux - uy;
  });
  const ordered = [
    ...waiting,
    ...servingOrder(grouped.groups.serving, windows),
    ...grouped.unchecked,
    ...grouped.groups.off,
  ];
  const out = new Map<string, ProviderGroup>();
  for (const a of ordered) {
    const key = a.extension ?? "";
    const g = out.get(key) ?? { extension: key, accounts: [], serving: 0, unchecked: 0 };
    g.accounts.push(a);
    if (grouped.groups.serving.includes(a)) g.serving++;
    if (grouped.unchecked.includes(a)) g.unchecked++;
    out.set(key, g);
  }
  const first = new Map<string, number>();
  const all = [
    ...grouped.groups.needs,
    ...grouped.groups.waiting,
    ...grouped.groups.serving,
    ...grouped.unchecked,
    ...grouped.groups.off,
  ];
  for (const a of all) {
    const key = a.extension ?? "";
    if (!first.has(key)) first.set(key, grouped.order.get(a.id) ?? 0);
  }
  return [...out.values()].sort((x, y) => (first.get(x.extension) ?? 0) - (first.get(y.extension) ?? 0));
}

export function servingOrder(list: Account[], windows: ReadonlyMap<string, Windows>): Account[] {
  const rank = (a: Account) => leastLeft(windows.get(a.id)) ?? Number.POSITIVE_INFINITY;
  return list
    .map((a, i) => ({ a, i }))
    .sort((x, y) => rank(x.a) - rank(y.a) || x.i - y.i)
    .map((x) => x.a);
}

export type VerdictKind =
  | "safe-mode"
  | "no-accounts"
  | "needs-you"
  | "unchecked"
  | "nothing-serving"
  | "nothing-needs-you"
  | "most-failed"
  | "serving";

export interface Verdict {
  kind: VerdictKind;
  headline: string;
  note?: string;
}

export function verdictOf(
  status: { safe_mode: boolean } | undefined,
  counts: Counts,
  firstBack?: number,
  now = Date.now(),
  week?: { total: number; failed: number },
): Verdict {
  if (status?.safe_mode) return { kind: "safe-mode", headline: t("safeMode"), note: t("safeModeNote") };
  if (counts.total === 0) return { kind: "no-accounts", headline: t("noAccounts") };
  if (counts.needs > 0) return { kind: "needs-you", headline: t("needsYou", { count: counts.needs }) };
  if ((counts.unchecked ?? 0) > 0)
    return { kind: "unchecked", headline: t("statusUnread"), note: t("statusUnreadNote") };
  if (counts.serving === 0) {
    const back =
      firstBack !== undefined && firstBack > now ? t("firstBack", { when: backWhen(firstBack, now) }) : "";
    return { kind: "nothing-serving", headline: t("nothingServing"), note: t("nothingServingNote") + back };
  }
  if (week && week.total > 0 && week.failed * 2 > week.total)
    return { kind: "most-failed", headline: t("mostFailed"), note: t("mostFailedNote") };
  if (counts.waiting > 0) return { kind: "nothing-needs-you", headline: t("nothingNeedsYou") };
  return { kind: "serving", headline: t("everythingServing") };
}

export interface Day {
  start: number;
  total: number;
  failed: number;
  succeeded: number;
}

export const DAYS = 7;

export function localMidnight(now: Date, daysBack: number): Date {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() - daysBack);
}

export const usageQuery = (now: Date) =>
  `since=${encodeURIComponent(localMidnight(now, DAYS - 1).toISOString())}&bucket=1h`;

export function localDays(series: UsageBucket[], now: Date): Day[] {
  const days: Day[] = Array.from({ length: DAYS }, (_, i) => ({
    start: localMidnight(now, DAYS - 1 - i).getTime(),
    total: 0,
    failed: 0,
    succeeded: 0,
  }));
  for (const b of series) {
    const at = new Date(b.start);
    if (Number.isNaN(at.getTime())) continue;
    const day = days.find((d, i) => {
      const next = days[i + 1];
      return at.getTime() >= d.start && (next === undefined || at.getTime() < next.start);
    });
    if (!day) continue;
    day.total += b.requests;
    day.failed += b.failure_count;
    day.succeeded += b.requests - b.failure_count;
  }
  return days;
}

export function weekTotals(days: Day[]): { total: number; failed: number; succeeded: number } {
  return days.reduce(
    (sum, d) => ({
      total: sum.total + d.total,
      failed: sum.failed + d.failed,
      succeeded: sum.succeeded + d.succeeded,
    }),
    { total: 0, failed: 0, succeeded: 0 },
  );
}

export function successPercent(success: number, total: number): string | undefined {
  if (total <= 0) return undefined;
  return `${Math.floor((success * 1000) / total) / 10}%`;
}

const WEEKDAY = (d: Date) => d.toLocaleDateString("en-GB", { weekday: "short" });
const MONTH = (d: Date) => d.toLocaleDateString("en-GB", { month: "short" });

export function dayLabel(d: Day, now: Date): string {
  return d.start === localMidnight(now, 0).getTime() ? t("today") : WEEKDAY(new Date(d.start));
}

export function dayDate(d: Day): string {
  const at = new Date(d.start);
  return `${WEEKDAY(at)} ${at.getDate()} ${MONTH(at)}`;
}

export function dayText(d: Day): string {
  return d.total === 1
    ? t("dayOne", { day: dayDate(d), failed: d.failed })
    : t("day", { day: dayDate(d), total: d.total.toLocaleString(), failed: d.failed.toLocaleString() });
}

export function chartName(totals: { total: number; failed: number }): string {
  return totals.total === 1
    ? t("chartOne", { failed: totals.failed })
    : t("chart", { total: totals.total.toLocaleString(), failed: totals.failed.toLocaleString() });
}

export function countsLine(counts: Counts, week?: { total: number; succeeded: number }): string {
  const parts: string[] = [];
  if (counts.waiting > 0) parts.push(t("waiting", { count: counts.waiting }));
  if (counts.serving > 0) parts.push(t("serving", { count: counts.serving }));
  if (counts.unchecked && counts.unchecked > 0) parts.push(t("notChecked", { count: counts.unchecked }));
  if (counts.off > 0) parts.push(t("turnedOff", { count: counts.off }));
  if (week && week.total > 0) {
    parts.push(
      t("requests", {
        count: week.total,
        n: week.total.toLocaleString(),
        percent: successPercent(week.succeeded, week.total) ?? "",
      }),
    );
  }
  return parts.join(" · ");
}

export interface Hotspot {
  model: string;
  failed: number;
  total: number;
  text: string;
}

export const HOTSPOT_MIN_FAILED = 3;

export function hotspotOf(models: UsageGroup[], failed: number): Hotspot | undefined {
  if (failed < HOTSPOT_MIN_FAILED) return undefined;
  const worst = [...models].sort((a, b) => b.failure_count - a.failure_count)[0];
  if (!worst || worst.failure_count * 2 <= failed) return undefined;
  const text =
    worst.failure_count >= failed
      ? t("hotspotAll", { total: failed.toLocaleString(), model: worst.name })
      : t("hotspot", {
          count: worst.failure_count.toLocaleString(),
          total: failed.toLocaleString(),
          model: worst.name,
        });
  return { model: worst.name, failed: worst.failure_count, total: failed, text };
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
