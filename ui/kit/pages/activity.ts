import { useCallback, useEffect, useState } from "preact/hooks";
import { type Account, problem } from "../api";
import type { UsageGroup, UsageSummary } from "../api/usage";
import type { UsageEvent, UsageEventsReply, UsageFilters, UsageLeftOut } from "../api/usageEvents";
import { csvField } from "../csv";
import type { Reply } from "../host";
import { splitHash } from "../nav";
import { backWhen } from "../parts/account";
import { coveredByPlan } from "../parts/cost";
import { type FailureGroup, failureGroupCodes, failureWord, isFailureGroup, stateText } from "../states";
import { strings } from "../strings";
import { dateText, daysFrom, formatRange, formatTime, hourRange } from "../time";

const t = strings("activity", {
  windowDay: "{day}, {hours}",
  windowSpan: "{from} to {to}",
  windowSince: "since {from}",
  windowUntil: "before {to}",
  windowUTC: "{hours} UTC",
  hourFrom: "1 hour from {starts}",
  hourDuring: "1 hour starting during {hours}",
  windowBoth: "{hours}, {days}",
  after: { one: "after {count} other", other: "after {count} others" },
  fallbackNote: "fallback (step {step})",
  succeededAfter: {
    one: "{account} succeeded after {count} other account failed.",
    other: "{account} succeeded after {count} other accounts failed.",
  },
  fallback: "{asked} did not work, so pluxy used its fallback {model} (step {step}).",
  fallbackUnnamed: "{asked} did not work, so pluxy used its fallback (step {step}).",
  failedOne: "{account} failed: {word}.",
  failedEvery: "Every account pluxy tried failed.",
  noAccount: "No account could take it.",
  noAccountBack: "No account could take it. {account} is back first, {when}.",
  paused:
    "pluxy paused this AI service after it kept failing, so it sent the request to none of its accounts.",
  noServe: "No account serves {model}.",
  remoteModel:
    "This model was unavailable on that computer when the request ran. Open Tools → Models there to see what’s available now.",
  attempts: { one: "1 attempt", other: "{count} attempts" },
  status: "HTTP {code}",
  keyRefused: "pluxy did not accept the key this request came with.",
  couldNotSend: "pluxy could not send it to any account: {word}.",
  coolingBack: "paused, back {when}",
  coolingNoTime: "paused",
  exhaustedBack: "limit used up, back {when}",
  exhaustedNoTime: "limit used up",
  paidUsageBack: "plan limit used up and paid extra usage not enabled, back {when}",
  paidUsageNoTime: "plan limit used up and paid extra usage not enabled",
  pausedBack: "its AI service is paused, back {when}",
  pausedNoTime: "its AI service is paused",
  needsSignIn: "needs sign-in",
  closed: "closed by provider",
  off: "turned off",
  busy: "busy with other requests",
  skipped: "not reached before the request gave up",
  otherPool: "not used, because pluxy moves between a subscription and an API key only in a fallback",
  notTried: "not tried",
  backupNote: "backup",
  whyPinned: "The request asked for {account} by name.",
  whySession: "{account} answered this conversation's last request, so pluxy kept the conversation there.",
  whyOnly: "{account} is the only account that serves {model}.",
  whyFirst: "{account} comes first in its provider's account order.",
  whyBackup:
    "{account} is a backup in its provider's account order: no account above it could take the request then.",
  whyOnlyFree: "No other account that goes first could take it then, so pluxy used {account}.",
  whyRoundRobin: "The accounts that go first take turns, and {account} was next.",
  whyWeighted: "The accounts that go first share requests by weight, and {account} was next.",
  whyFillFirst:
    "pluxy uses one account until it runs out, then the next, and {account} was the first that could take it.",
  whyLeastActive: "Of the accounts that go first, {account} had the fewest requests running.",
  whySoonestReset:
    "Of the accounts that go first, pluxy picks the one with the most to spare before its limit resets, and {account} was next.",
  decisionTry: "{account}: {word}",
  decisionNone: "Tried {tried}. No account answered.",
  decisionThen: "Tried {tried}. Then {account} answered in {time}.",
  decisionAnswered: "{account} answered in {time}.",
  detourLater: "5th try or later",
  detourFallback: "fallback {step}",
  detourBackup: "via backup",
  hotspotSome: "{count} of the {total} failed requests asked for {model}.",
  hotspotAll: "All {total} failed requests asked for {model}.",
  figRequestsOne: "1 request",
  figRequests: "{count} requests",
  figSucceeded: "{percent} succeeded",
  figTokens: "{tokens} tokens",
  figCached: "{tokens} tokens, {cached} from cache",
  figTime: "{time} avg time",
  today: "Today",
  yesterday: "Yesterday",
  csvTime: "Time",
  csvModel: "Model",
  csvProvider: "Provider",
  csvAccount: "Account",
  csvAccountName: "Account name",
  csvKey: "Client key",
  csvFailed: "Failed",
  csvStatus: "Status",
  csvLatency: "Latency",
  csvTokens: "Tokens",
  csvTrace: "Trace ID",
  csvFirstToken: "First token",
  csvCost: "Cost (USD)",
  csvSubscriptionCost: "Subscription at API prices (USD)",
});

export interface Filters {
  failed: boolean;
  slow: boolean;
  reason?: FailureGroup;
  provider: string;
  account: string;
  model: string;
  key: string;
  device: string;
  within?: Within;
  since?: string;
  until?: string;
  at?: WeekHour;
}

export const WITHIN = ["today", "7d", "30d"] as const;
export type Within = (typeof WITHIN)[number];

export const SLOW_MS = 20_000;

export interface WeekHour {
  weekday: number;
  hour: number;
  basis?: "utc" | "bucket";
}

export const NO_FILTERS: Filters = {
  failed: false,
  slow: false,
  provider: "",
  account: "",
  model: "",
  key: "",
  device: "",
};

export const PICKED = ["provider", "account", "model", "key", "device"] as const;
export type Picked = (typeof PICKED)[number];

const HOUR_MS = 3_600_000;
const WEEK_HOUR = /^([0-6])-(\d|1\d|2[0-3])(Z|-bucket)?$/;

const weekHourOf = (value: string | null): WeekHour | undefined => {
  const found = WEEK_HOUR.exec(value ?? "");
  if (!found) return;
  const basis = found[3] === "Z" ? "utc" : found[3] === "-bucket" ? "bucket" : undefined;
  return { weekday: Number(found[1]), hour: Number(found[2]), basis };
};

const momentOf = (value: string | null): string | undefined =>
  value && !Number.isNaN(Date.parse(value)) ? value : undefined;

const WINDOW = ["within", "since", "until", "at"] as const;
export const NO_WINDOW: Pick<Filters, (typeof WINDOW)[number]> = {
  within: undefined,
  since: undefined,
  until: undefined,
  at: undefined,
};

export function filtersOf(query: URLSearchParams): Filters {
  const failed = query.get("failed");
  const reason = query.get("reason") ?? "";
  const known = isFailureGroup(reason) ? reason : undefined;
  return {
    failed: known !== undefined || failed === "1" || failed === "true",
    reason: known,
    slow: query.get("slow") === "1",
    within: WITHIN.find((w) => w === query.get("when")),
    provider: query.get("provider") ?? "",
    account: query.get("account") ?? "",
    model: query.get("model") ?? "",
    key: query.get("key") ?? "",
    device: query.get("device") ?? "",
    since: momentOf(query.get("since")),
    until: momentOf(query.get("until")),
    at: weekHourOf(query.get("at")),
  };
}

export function queryOf(f: Filters): string {
  const q = new URLSearchParams();
  if (f.failed) q.set("failed", "1");
  if (f.failed && f.reason) q.set("reason", f.reason);
  if (f.slow) q.set("slow", "1");
  if (f.within) q.set("when", f.within);
  for (const key of PICKED) if (f[key]) q.set(key, f[key]);
  if (f.since) q.set("since", f.since);
  if (f.until) q.set("until", f.until);
  if (f.at) {
    const suffix = f.at.basis === "utc" ? "Z" : f.at.basis === "bucket" ? "-bucket" : "";
    q.set("at", `${f.at.weekday}-${f.at.hour}${suffix}`);
  }
  return q.toString();
}

export const hasWindow = (f: Filters) => WINDOW.some((k) => f[k] !== undefined);
export const hasFilters = (f: Filters) =>
  f.failed || f.slow || PICKED.some((k) => f[k] !== "") || hasWindow(f);

export const requestsHref = (by: Partial<Filters>): string => {
  const query = queryOf({ ...NO_FILTERS, ...by });
  return query ? `#/requests?${query}` : "#/requests";
};

const spanWord = (from: string | undefined, to: string | undefined, now: number): string | undefined => {
  const [since, until] = [from && Date.parse(from), to && Date.parse(to)];
  if (since && until) {
    const day = formatTime(since, "day");
    if (until - since === HOUR_MS) return t("windowDay", { day, hours: hourRange(since) });
    const nextDay = daysFrom(until, since);
    if (nextDay <= 1 && until - since > 22 * HOUR_MS) return day;
    return nextDay === 0
      ? t("windowDay", { day, hours: formatRange(since, until) })
      : t("windowSpan", { from: dateText(since, now), to: dateText(until - 1, now) });
  }
  if (since) return t("windowSince", { from: dateText(since, now) });
  return until ? t("windowUntil", { to: dateText(until, now) }) : undefined;
};

export function weekOffsets(from: number, to: number): number[] {
  const day = 24 * HOUR_MS;
  if (!(to >= from && to - from <= 366 * day)) return [];
  const at = new Date(from);
  const offsets = new Set([at.getTimezoneOffset()]);
  for (let time = to; time > from; time -= day) {
    at.setTime(time);
    offsets.add(at.getTimezoneOffset());
  }
  return [...offsets];
}

export function bucketHourName(hour: number, offsets: number[]): string {
  const minutes = [...new Set(offsets.map((offset) => ((-offset % 60) + 60) % 60))].sort((a, b) => a - b);
  if (!minutes.length) return t("hourDuring", { hours: hourRange(new Date(2026, 1, 1, hour)) });
  const starts = minutes.map((minute) => formatTime(new Date(2026, 1, 1, hour, minute), "clock"));
  return t("hourFrom", { starts: new Intl.ListFormat(undefined, { type: "disjunction" }).format(starts) });
}

function weekHourName(at: WeekHour, since: string | undefined, end: number): string {
  const offsets = at.basis ? weekOffsets(Date.parse(since ?? ""), end) : [0];
  if (at.basis === "bucket") {
    const day = formatTime(new Date(2026, 1, 1 + at.weekday), "weekday");
    return t("windowDay", { day, hours: bucketHourName(at.hour, offsets) });
  }
  const offset = offsets.length === 1 ? offsets[0] : undefined;
  const start = new Date(2026, 1, 1 + at.weekday, at.hour, -(offset ?? 0));
  const hours = t("windowDay", { day: formatTime(start, "weekday"), hours: hourRange(start) });
  return offset === undefined ? t("windowUTC", { hours }) : hours;
}

export function windowName(f: Filters, now = Date.now()): string | undefined {
  const days = spanWord(f.since, f.until, now);
  if (!f.at) return days;
  const hours = weekHourName(f.at, f.since, f.until ? Date.parse(f.until) - 1 : now);
  return days ? t("windowBoth", { hours, days }) : hours;
}

export const hereZone = (): string => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";

export interface Wanted {
  trace: string;
  seq?: number;
}

export function wantedOf(query: URLSearchParams): Wanted | undefined {
  const trace = query.get("trace") ?? "";
  const seq = Number(query.get("seq"));
  if (Number.isSafeInteger(seq) && seq > 0) return { trace, seq };
  return trace ? { trace } : undefined;
}

export function withRequest(query: string, event?: Pick<UsageEvent, "id" | "seq">): string {
  const q = new URLSearchParams(query);
  q.delete("trace");
  q.delete("seq");
  if (event?.id) q.set("trace", event.id);
  if (event) q.set("seq", String(event.seq));
  return q.toString();
}

export const isWanted = (e: UsageEvent, wanted: Wanted): boolean =>
  (wanted.seq === undefined || e.seq === wanted.seq) && (!wanted.trace || e.id === wanted.trace);

export const searchOf = (query: URLSearchParams): string => query.get("q") ?? "";

export function withSearch(query: string, search: string): string {
  const q = new URLSearchParams(query);
  if (search.trim() !== "") q.set("q", search);
  else q.delete("q");
  return q.toString();
}

export function matchesSearch(
  event: UsageEvent,
  search: string,
  shown: { model: string; account?: string; source?: string; computer?: string },
  providerName: (extension: string) => string,
): boolean {
  const terms = search.toLowerCase().split(/\s+/).filter(Boolean);
  if (terms.length === 0) return true;
  const text = [
    event.id,
    shown.model,
    shown.account,
    shown.source,
    shown.computer,
    event.provider,
    event.provider ? providerName(event.provider) : undefined,
    event.endpoint,
    event.failed ? failureWord(event) : undefined,
    event.failed ? event.error_code : undefined,
    event.status,
  ]
    .filter((v) => v !== undefined && v !== "")
    .join("\n")
    .toLowerCase();
  return terms.every((term) => text.includes(term));
}

export function accountValue(value: string, accounts: Account[] | undefined): string {
  return accounts?.find((x) => x.id === value || x.public_id === value)?.id ?? value;
}

export function withinSince(within: Within, now = new Date()): string {
  const back = within === "today" ? 0 : within === "7d" ? 6 : 29;
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() - back).toISOString();
}

export function coreFilters(f: Filters, accounts?: Account[]): UsageFilters {
  return {
    since: f.within ? withinSince(f.within) : f.since,
    until: f.within ? undefined : f.until,
    weekday: f.at && String(f.at.weekday),
    hour: f.at && String(f.at.hour),
    zone: f.at && (f.at.basis === "utc" ? "UTC" : hereZone()),
    hour_basis: f.at?.basis === "bucket" ? "utc_hour" : undefined,
    model: f.model,
    provider: f.provider,
    account: f.account ? accountValue(f.account, accounts) : "",
    key_id: f.key,
    device: f.device,
    failed: f.failed ? "true" : "",
    min_wait_ms: f.slow ? String(SLOW_MS) : "",
    error_code: f.failed && f.reason ? failureGroupCodes(f.reason).join(",") : "",
  };
}

export function useAddressQuery(address: string): [URLSearchParams, (query: string) => void] {
  const read = () => {
    const { path, query } = splitHash(location.hash);
    return path === address ? new URLSearchParams(query) : undefined;
  };
  const [query, setQuery] = useState(() => read() ?? new URLSearchParams());
  useEffect(() => {
    const onHash = () => setQuery((shown) => read() ?? shown);
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, [address]);
  const write = useCallback(
    (next: string) => {
      history.replaceState(null, "", `#/${address}${next ? `?${next}` : ""}`);
      setQuery(new URLSearchParams(next));
    },
    [address],
  );
  return [query, write];
}

export interface Story {
  note?: string;
  lines: string[];
  rest: string[];
  leftOut: { account: string; text: string }[];
  reason?: { text: string; order: boolean };
  noServe?: boolean;
  given?: string;
  next?: { kind: "account"; account: string } | { kind: "signIn"; accounts: string[] } | { kind: "log" };
}

const backAt = (l: UsageLeftOut, now: number) => {
  const until = l.until ? Date.parse(l.until) : Number.NaN;
  return until > now ? until : undefined;
};

const LAST_IN_LINE: readonly string[] = ["disabled", "other_pool"];

const leftOutOrder = (now: number) => (a: UsageLeftOut, b: UsageLeftOut) =>
  LAST_IN_LINE.indexOf(a.state) - LAST_IN_LINE.indexOf(b.state) ||
  (backAt(a, now) ?? Number.MAX_VALUE) - (backAt(b, now) ?? Number.MAX_VALUE);

export function leftOutText(l: UsageLeftOut, now = Date.now()): string {
  const until = backAt(l, now);
  const back = until === undefined ? undefined : backWhen(until, now);
  switch (l.state) {
    case "cooling":
      return back ? t("coolingBack", { when: back }) : t("coolingNoTime");
    case "exhausted":
      return back ? t("exhaustedBack", { when: back }) : t("exhaustedNoTime");
    case "paid_usage":
      return back ? t("paidUsageBack", { when: back }) : t("paidUsageNoTime");
    case "paused":
      return back ? t("pausedBack", { when: back }) : t("pausedNoTime");
    case "needs_login":
      return t("needsSignIn");
    case "banned":
      return t("closed");
    case "disabled":
      return t("off");
    case "busy":
      return t("busy");
    case "skipped":
      return t("skipped");
    case "other_pool":
      return t("otherPool");
    case "ok":
      return t("notTried");
    default: {
      const word = stateText(l.state, "account");
      return word.charAt(0).toLowerCase() + word.slice(1);
    }
  }
}

function fallbackModel(e: UsageEvent): string | undefined {
  const last = e.tried?.[e.tried.length - 1]?.model;
  const used = last || e.served_model || e.upstream_model;
  return used && used !== e.model ? used : undefined;
}

function reasonOf(e: UsageEvent, account: string): Story["reason"] {
  const model = (e.chain_step ?? 0) > 1 ? (fallbackModel(e) ?? e.model) : e.model;
  const said = (text: string, order: boolean) => ({ text, order });
  switch (e.why) {
    case "pinned":
      return said(t("whyPinned", { account }), false);
    case "session":
      return said(t("whySession", { account }), false);
    case "only":
      return said(t("whyOnly", { account, model }), false);
    case "first":
      return said(t("whyFirst", { account }), true);
    case "backup":
      return said(t("whyBackup", { account }), true);
    case "only-free":
      return said(t("whyOnlyFree", { account }), true);
    case "round-robin":
      return said(t("whyRoundRobin", { account }), true);
    case "weighted":
      return said(t("whyWeighted", { account }), true);
    case "fill-first":
      return said(t("whyFillFirst", { account }), true);
    case "least-active":
      return said(t("whyLeastActive", { account }), true);
    case "soonest-reset":
      return said(t("whySoonestReset", { account }), true);
    default:
      return undefined;
  }
}

export function whyOf(e: UsageEvent, name: (account: string) => string, now = Date.now()): Story {
  const tried = e.tried ?? [];
  const step = e.chain_step ?? 0;
  const lines: string[] = [];
  const rest: string[] = [];
  const story: Story = { lines, rest, leftOut: [] };
  const notes: string[] = [];
  const say = (line: string) => {
    lines.push(line);
    rest.push(line);
  };
  if (step > 1) {
    const model = fallbackModel(e);
    say(
      model ? t("fallback", { asked: e.model, model, step }) : t("fallbackUnnamed", { asked: e.model, step }),
    );
    notes.push(t("fallbackNote", { step }));
  }
  if (!e.failed) {
    const others = tried.slice(0, -1).filter((x) => x.result !== "ok").length;
    const account = e.account ?? tried[tried.length - 1]?.account;
    if (others > 0) {
      lines.push(t("succeededAfter", { account: account ? name(account) : "", count: others }));
      notes.unshift(t("after", { count: others }));
    } else if (e.why === "backup") {
      notes.unshift(t("backupNote"));
    }
    if (account) story.reason = reasonOf(e, name(account));
    story.note = notes.join(", ") || undefined;
    return story;
  }
  story.note = notes.join(", ") || undefined;
  const paused = e.error_code === "provider_paused";
  const leftOut = [...(e.left_out ?? [])].sort(leftOutOrder(now));
  if (tried.length > 0 && e.error_code !== "cancelled") story.given = e.error;
  if (tried.length === 1) {
    const only = tried[0];
    if (only) {
      lines.push(t("failedOne", { account: name(only.account), word: failureWord(only.result, e.status) }));
    }
  } else if (tried.length > 1) {
    lines.push(t("failedEvery"));
  } else if (e.account || e.attempts) {
    const facts = [];
    if (e.attempts) facts.push(t("attempts", { count: e.attempts }));
    if (e.status) facts.push(t("status", { code: e.status }));
    if (facts.length) say(facts.join(" · "));
    if (e.error_code !== "cancelled") story.given = e.error;
  } else if (paused) {
    say(t("paused"));
  } else if (leftOut.length > 0) {
    const timed = leftOut.filter((l) => backAt(l, now) !== undefined);
    const until = timed[0] && backAt(timed[0], now);
    const someBack = leftOut.some((l) => l.until && backAt(l, now) === undefined);
    say(
      timed[0] && until !== undefined && timed.length > 1 && !someBack
        ? t("noAccountBack", { account: name(timed[0].account), when: backWhen(until, now) })
        : t("noAccount"),
    );
  } else if (e.error_code === "not_found") {
    if (onAnotherComputer(e)) say(t("remoteModel"));
    else {
      say(t("noServe", { model: e.model }));
      story.noServe = true;
    }
  } else if (e.error_code === "auth" || e.error_code === "permission") {
    say(t("keyRefused"));
  } else {
    say(t("couldNotSend", { word: failureWord(e) }));
    story.given = e.error;
  }
  if (paused && tried.length > 0) say(t("paused"));
  story.leftOut = leftOut.map((l) => ({ account: name(l.account), text: leftOutText(l, now) }));
  const last = tried[tried.length - 1];
  const signedOut = leftOut.filter((l) => l.state === "needs_login").map((l) => l.account);
  const account = e.account || last?.account;
  if (account && (last || e.attempts)) story.reason = reasonOf(e, name(account));
  if (last) story.next = { kind: "account", account: last.account };
  else if (signedOut.length > 0) story.next = { kind: "signIn", accounts: signedOut };
  else story.next = { kind: "log" };
  return story;
}

export const lower = (word: string) => word.charAt(0).toLowerCase() + word.slice(1);

export function decisionOf(
  e: Pick<UsageEvent, "failed" | "account" | "tried" | "status">,
  name: (account: string) => string,
  took: string,
): string | undefined {
  const tried = e.tried ?? [];
  const failedTries = tried.filter((x) => x.result !== "ok");
  const list = failedTries
    .map((x) => t("decisionTry", { account: name(x.account), word: lower(failureWord(x.result, e.status)) }))
    .join("; ");
  if (e.failed) return tried.length > 0 ? t("decisionNone", { tried: list }) : undefined;
  const winner = e.account ?? tried[tried.length - 1]?.account;
  if (!winner) return undefined;
  return failedTries.length > 0
    ? t("decisionThen", { tried: list, account: name(winner), time: took })
    : t("decisionAnswered", { account: name(winner), time: took });
}

const ORDINALS = ["2nd try", "3rd try", "4th try"];

export function detourOf(e: UsageEvent): string | undefined {
  if (e.failed) return undefined;
  const others = (e.tried ?? []).slice(0, -1).filter((x) => x.result !== "ok").length;
  if (others > 0) return ORDINALS[others - 1] ?? t("detourLater");
  if ((e.chain_step ?? 0) > 1) return t("detourFallback", { step: e.chain_step ?? 0 });
  if (e.why === "backup") return t("detourBackup");
  return undefined;
}

export const onAnotherComputer = (e: Pick<UsageEvent, "device" | "device_name">) =>
  !!(e.device || e.device_name);

export function traceMode(
  e: Pick<UsageEvent, "failed" | "device" | "device_name">,
  requestLog: boolean | undefined,
): "link" | "text" | "remote" {
  if (onAnotherComputer(e)) return "remote";
  return e.failed || requestLog === true ? "link" : "text";
}

export function dayHeading(time: string, now = Date.now()): string {
  const at = Date.parse(time);
  if (Number.isNaN(at)) return time;
  const days = daysFrom(at, now);
  if (days === 0) return t("today");
  if (days === -1) return t("yesterday");
  return formatTime(at, "longDay");
}

export function byDay(events: UsageEvent[], now = Date.now()): { day: string; events: UsageEvent[] }[] {
  const days: { day: string; events: UsageEvent[] }[] = [];
  for (const e of events) {
    const day = dayHeading(e.timestamp, now);
    const last = days[days.length - 1];
    if (last && last.day === day) last.events.push(e);
    else days.push({ day, events: [e] });
  }
  return days;
}

export const SAVE_LIMIT = 10_000;
export const SAVE_PAGE = 1000;

export type Newest = { events: UsageEvent[]; capped: boolean } | { error: string } | { unauthorized: true };

export async function readNewest(
  read: (before: number, limit: number) => Promise<Reply<UsageEventsReply>>,
  limit = SAVE_LIMIT,
  page = SAVE_PAGE,
): Promise<Newest> {
  const events: UsageEvent[] = [];
  let before = 0;
  for (;;) {
    const r = await read(before, Math.min(page, limit - events.length));
    if (r.status === 401) return { unauthorized: true };
    const why = problem(r);
    if (why !== undefined || !r.body) return { error: why ?? "" };
    events.push(...r.body.events);
    if (!r.body.more || r.body.events.length === 0) return { events, capped: false };
    if (events.length >= limit) return { events, capped: true };
    before = r.body.next;
  }
}

export function csvOf(events: UsageEvent[]): string {
  const rows: (string | number)[][] = [
    [
      t("csvTime"),
      t("csvModel"),
      t("csvProvider"),
      t("csvAccount"),
      t("csvAccountName"),
      t("csvKey"),
      t("csvFailed"),
      t("csvStatus"),
      t("csvLatency"),
      t("csvTokens"),
      t("csvTrace"),
      t("csvFirstToken"),
      t("csvCost"),
      t("csvSubscriptionCost"),
    ],
    ...events.map((e) => [
      e.timestamp,
      e.model,
      e.provider ?? "",
      e.account ?? "",
      e.account_name ?? "",
      e.key_id ?? "",
      String(e.failed),
      e.status ?? "",
      e.latency_ms,
      e.tokens?.total_tokens ?? "",
      e.id ?? "",
      e.ttft_ms ?? "",
      coveredByPlan(e) ? "" : (e.cost_usd ?? ""),
      coveredByPlan(e) ? (e.cost_usd ?? "") : "",
    ]),
  ];
  return `${rows.map((row) => row.map(csvField).join(",")).join("\r\n")}\r\n`;
}

export function csvName(now = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `pluxy-requests-${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}.csv`;
}

const two = (n: number) => String(n).padStart(2, "0");

export const dayValue = (day: Date): string =>
  `${day.getFullYear()}-${two(day.getMonth() + 1)}-${two(day.getDate())}`;

export function dayFrom(value: string | null, now = new Date()): Date | undefined {
  const [year, month, date] = (value ?? "").split("-").map(Number);
  if (!year || !month || !date) return undefined;
  const day = new Date(year, month - 1, date);
  return dayValue(day) === value && day <= now ? day : undefined;
}

export const FIND_PAGE = 1000;
export const FIND_PAGES = 10;

export type Found =
  { rows: UsageEvent[]; more: boolean; found: boolean } | { error: string } | { unauthorized: true };

export async function readDownTo(
  wanted: Wanted,
  show: number,
  read: (before: number, limit: number) => Promise<Reply<UsageEventsReply>>,
  older = 0,
): Promise<Found> {
  const all: UsageEvent[] = [];
  let before = 0;
  let more = false;
  const downTo = (at: number): Found => ({
    rows: all.slice(0, at + 1 + older),
    more: more || at + older < all.length - 1,
    found: true,
  });
  for (let page = 0; page < FIND_PAGES; page++) {
    const r = await read(before, FIND_PAGE);
    if (r.status === 401) return { unauthorized: true };
    const why = problem(r);
    if (why !== undefined || !r.body) return { error: why ?? "" };
    all.push(...r.body.events);
    more = r.body.more;
    const at = all.findIndex((e) => isWanted(e, wanted));
    if (at >= 0) return downTo(at);
    if (!more || r.body.events.length === 0) break;
    before = r.body.next;
  }
  const traced = wanted.trace ? all.findIndex((e) => e.id === wanted.trace) : -1;
  if (traced >= 0) return downTo(traced);
  return { rows: all.slice(0, show), more: more || all.length > show, found: false };
}

const compact = new Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 });
export const shortCount = (n: number) => compact.format(n);

export function succeededPercent(success: number, total: number): string {
  return `${Math.floor((success * 1000) / total) / 10}%`;
}

export function figuresOf(s: UsageSummary, time: (ms: number) => string): string {
  if (s.total_requests === 0) return "";
  const parts = [
    s.total_requests === 1
      ? t("figRequestsOne")
      : t("figRequests", { count: s.total_requests.toLocaleString() }),
    t("figSucceeded", { percent: succeededPercent(s.success_count, s.total_requests) }),
  ];
  const tokens = s.tokens?.total_tokens ?? 0;
  const cached = s.tokens?.cached_tokens ?? 0;
  if (tokens > 0) {
    parts.push(
      cached > 0
        ? t("figCached", { tokens: shortCount(tokens), cached: shortCount(cached) })
        : t("figTokens", { tokens: shortCount(tokens) }),
    );
  }
  if (s.average_latency_ms) parts.push(t("figTime", { time: time(s.average_latency_ms) }));
  return parts.join(" · ");
}

export function hotspotOf(
  s: Pick<UsageSummary, "failure_count" | "models">,
): { model: string; text: string } | undefined {
  const total = s.failure_count;
  if (total < 3) return undefined;
  const top = [...s.models].sort((a: UsageGroup, b: UsageGroup) => b.failure_count - a.failure_count)[0];
  if (!top || top.failure_count * 2 < total) return undefined;
  return {
    model: top.name,
    text:
      top.failure_count === total
        ? t("hotspotAll", { total, model: top.name })
        : t("hotspotSome", { count: top.failure_count, total, model: top.name }),
  };
}
