import type { UsageBucket, UsageGroup, UsageSummary } from "../api/usage";
import { clockRange } from "../time";
import { dayFrom, dayValue, type Filters, hereZone, PICKED, type Picked } from "./activity";

export const RANGES = ["day", "7d", "30d", "90d"] as const;
export type UsageRange = (typeof RANGES)[number];

export const MEASURES = ["requests", "tokens", "perUse", "inPlan", "failed"] as const;
export type Measure = (typeof MEASURES)[number];

export type Picks = Partial<Record<Picked, string>>;

export interface UsageView {
  range: UsageRange;
  day?: string;
  by: Picked;
  measure: Measure;
  picks: Picks;
}

const DAYS = { "7d": 7, "30d": 30, "90d": 90 } as const;
const COMPARED_BACK = { "7d": 7, "30d": 35, "90d": 91 } as const;
const USUAL = { range: "7d", measure: "requests" } as const;
const BY: readonly Picked[] = ["key", "account", "model", "provider", "device"];

const oneOf = <T extends string>(all: readonly T[], value: string | null): T | undefined =>
  all.find((x) => x === value);

export const usualBy = (picks: Picks): Picked => BY.find((by) => !picks[by]) ?? "key";

export function viewOf(query: URLSearchParams, now = new Date()): UsageView {
  const picks: Picks = {};
  for (const key of PICKED) {
    const value = query.get(key);
    if (value) picks[key] = value;
  }
  const day = dayFrom(query.get("day"), now);
  return {
    range: day ? "day" : (oneOf(RANGES, query.get("range")) ?? USUAL.range),
    day: day && dayValue(day) !== dayValue(now) ? dayValue(day) : undefined,
    by: oneOf(BY, query.get("by")) ?? usualBy(picks),
    measure: oneOf(MEASURES, query.get("show")) ?? USUAL.measure,
    picks,
  };
}

export function addressOf(view: UsageView): string {
  const q = new URLSearchParams();
  if (view.range === "day" && view.day) q.set("day", view.day);
  else if (view.range !== USUAL.range) q.set("range", view.range);
  if (view.by !== usualBy(view.picks)) q.set("by", view.by);
  if (view.measure !== USUAL.measure) q.set("show", view.measure);
  for (const key of PICKED) if (view.picks[key]) q.set(key, view.picks[key]);
  return q.toString();
}

export const readKey = (view: UsageView) => addressOf({ ...view, measure: USUAL.measure });

export function withPick(view: UsageView, by: Picked, value?: string): UsageView {
  const picks = { ...view.picks, [by]: value };
  return { ...view, picks, by: value && view.by === by ? usualBy(picks) : view.by };
}

const HOUR_MS = 3_600_000;
const ceilHour = (at: Date) => new Date(Math.ceil(at.getTime() / HOUR_MS) * HOUR_MS);
const nearHour = (at: Date) => new Date(Math.round(at.getTime() / HOUR_MS) * HOUR_MS);
export const iso = (at: Date) => at.toISOString().replace(".000Z", "Z");
export const midnight = (at: Date, days = 0) =>
  new Date(at.getFullYear(), at.getMonth(), at.getDate() + days);
export const daysBack = (at: Date, days: number) => {
  const d = new Date(at);
  d.setDate(d.getDate() - days);
  return d;
};

const nextHour = (at: Date) => (Math.floor(at.getTime() / HOUR_MS) + 1) * HOUR_MS;

export function hoursOf(start: Date, until: Date): Date[] {
  const starts = [start];
  for (let at = nextHour(start); at < until.getTime(); at += HOUR_MS) starts.push(new Date(at));
  return starts;
}

export const hourEnd = (at: Date) => new Date(Math.min(nextHour(at), midnight(at, 1).getTime()));

export const hourName = (at: Date) => clockRange(at, hourEnd(at));

export interface UsageSpan {
  asOf: Date;
  unit: "hour" | "day";
  since: Date;
  until?: Date;
  starts: Date[];
  back: number;
  before: { since: Date; until: Date };
}

export function spanOf(view: Pick<UsageView, "range" | "day">, now = new Date()): UsageSpan {
  if (view.range === "day") {
    const day = (view.day && dayFrom(view.day, now)) || midnight(now);
    const today = dayValue(day) === dayValue(now);
    const until = midnight(day, 1);
    return {
      asOf: now,
      unit: "hour",
      since: day,
      until: today ? undefined : until,
      starts: hoursOf(day, until),
      back: 1,
      before: { since: midnight(day, -1), until: today ? daysBack(now, 1) : day },
    };
  }
  const days = DAYS[view.range];
  const back = COMPARED_BACK[view.range];
  const first = midnight(now, 1 - days);
  return {
    asOf: now,
    unit: "day",
    since: first,
    starts: Array.from({ length: days }, (_, i) => midnight(first, i)),
    back,
    before: { since: midnight(first, -back), until: nearHour(daysBack(now, back)) },
  };
}

export function queriesOf(
  view: UsageView,
  span: UsageSpan,
  breakdown = true,
): { now: string; before: string } {
  const both = {
    ...(span.unit === "hour" ? { bucket: "1h" } : { bucket: "24h", day_basis: "local" }),
    zone: hereZone(),
    ...view.picks,
  };
  return {
    now: new URLSearchParams({
      since: iso(span.since),
      ...(span.until && { until: iso(span.until) }),
      ...both,
      ...(breakdown ? { split: view.by, flows: "true" } : { groups: "false" }),
      ...(breakdown && span.unit === "day" && { clock: "true" }),
    }).toString(),
    before: new URLSearchParams({
      since: iso(span.before.since),
      until: iso(span.before.until),
      ...both,
    }).toString(),
  };
}

export function computerByKey(u: UsageSummary): Map<string, string> {
  const seen = new Map<string, Set<string>>();
  for (const f of u.flows ?? [])
    if (f.key) seen.set(f.key, (seen.get(f.key) ?? new Set()).add(f.device ?? ""));
  return new Map(
    [...seen].flatMap(([key, devices]) => {
      const [only] = devices;
      return only && devices.size === 1 ? [[key, only] as const] : [];
    }),
  );
}

export const spanFilters = (view: UsageView, span: UsageSpan): Partial<Filters> => ({
  ...view.picks,
  ...(view.measure === "failed" && { failed: true }),
  since: iso(span.since),
  until: span.until && iso(span.until),
});

export function columnWindow(span: UsageSpan, column: number, basis?: UsageSummary["day_basis"]) {
  const start = span.starts[column] ?? span.since;
  if (span.unit === "hour") return { since: iso(start), until: iso(hourEnd(start)) };
  const end = midnight(start, 1);
  const local = basis === "local" || basis === "approximate";
  return { since: iso(local || !column ? start : ceilHour(start)), until: iso(local ? end : ceilHour(end)) };
}

export function columnFilters(
  view: UsageView,
  span: UsageSpan,
  column: number,
  basis?: UsageSummary["day_basis"],
) {
  return { ...spanFilters(view, span), ...columnWindow(span, column, basis) };
}

const OF_BUCKET: Record<Measure, (b: Omit<UsageBucket, "start">) => number> = {
  requests: (b) => b.requests,
  tokens: (b) => b.total_tokens,
  perUse: (b) => b.cost_usd ?? 0,
  inPlan: (b) => b.subscription_cost_usd ?? 0,
  failed: (b) => b.failure_count,
};

export const valueOfHour = (b: Omit<UsageBucket, "start">, measure: Measure) => OF_BUCKET[measure](b);

export type Counted = Pick<
  UsageGroup,
  "total_requests" | "failure_count" | "tokens" | "cost_usd" | "subscription_cost_usd"
>;

const OF_GROUP: Record<Measure, (g: Counted) => number> = {
  requests: (g) => g.total_requests,
  tokens: (g) => g.tokens?.total_tokens ?? 0,
  perUse: (g) => g.cost_usd ?? 0,
  inPlan: (g) => g.subscription_cost_usd ?? 0,
  failed: (g) => g.failure_count,
};

export const amountOf = (g: Counted, measure: Measure) => OF_GROUP[measure](g);

type PriceCounts = Pick<UsageGroup, "unpriced_requests" | "unpriced_subscription_requests">;

export function unpricedCount(group: PriceCounts | undefined, measure: Measure): number {
  const plan = group?.unpriced_subscription_requests ?? 0;
  if (measure === "inPlan") return plan;
  if (measure === "perUse") return Math.max(0, (group?.unpriced_requests ?? 0) - plan);
  return 0;
}

export const pricesIncomplete = (
  now: PriceCounts | undefined,
  before: PriceCounts | undefined,
  measure: Measure,
) => unpricedCount(now, measure) > 0 || unpricedCount(before, measure) > 0;

export function placed(series: readonly UsageBucket[], starts: readonly Date[], measure: Measure): number[] {
  return columnsOf(series, starts, OF_BUCKET[measure]);
}

function columnsOf(
  series: readonly UsageBucket[],
  starts: readonly Date[],
  value: (bucket: UsageBucket) => number,
) {
  const out = starts.map(() => 0);
  const last = starts.length - 1;
  for (const bucket of series) {
    const at = Date.parse(bucket.start);
    let i = last;
    while (i > 0 && (starts[i]?.getTime() ?? 0) > at) i--;
    if (i >= 0) out[i] = (out[i] ?? 0) + value(bucket);
  }
  return out;
}

export const SERIES_SHOWN = 7;

export interface ShownSeries {
  id: string;
  label?: string;
  provider?: string;
  values: number[];
  missing?: number[];
}

export interface UsageChartData {
  series: ShownSeries[];
  missing?: number[];
  rest?: { values: number[]; folded: number; missing?: number[] };
  before: number[];
  total: number;
}

const total = (values: readonly number[]) => values.reduce((sum, v) => sum + v, 0);

const cents = (v: number) => Math.round(v * 1e9) / 1e9;

export function chartOf(
  now: UsageSummary,
  before: UsageSummary | undefined,
  span: UsageSpan,
  measure: Measure,
): UsageChartData {
  const counts = (b: UsageBucket) => unpricedCount(b, measure);
  const detailed = unpricedCount(now, measure) > 0 && now.series.some(counts);
  const all = (now.split ?? [])
    .map((s) => ({
      id: s.name,
      label: s.label,
      provider: s.provider,
      values: placed(s.series, span.starts, measure),
      missing: detailed ? columnsOf(s.series, span.starts, counts) : undefined,
    }))
    .filter((s) => total(s.values) > 0 || s.missing?.some((count) => count > 0))
    .sort((a, b) => total(b.values) - total(a.values));
  const series = all.length <= SERIES_SHOWN + 1 ? all : all.slice(0, SERIES_SHOWN);
  const every = placed(now.series, span.starts, measure);
  const missing = detailed ? columnsOf(now.series, span.starts, counts) : undefined;
  const otherMissing = missing?.map((n, i) =>
    Math.max(0, n - series.reduce((sum, s) => sum + (s.missing?.[i] ?? 0), 0)),
  );
  const left = every.map((v, i) =>
    Math.max(0, cents(v - series.reduce((sum, s) => sum + (s.values[i] ?? 0), 0))),
  );
  const shift = span.starts.map((at) => daysBack(at, span.back));
  return {
    series,
    missing,
    rest:
      total(left) > 0 || otherMissing?.some((count) => count > 0)
        ? { values: left, folded: all.length - series.length, missing: otherMissing }
        : undefined,
    before: before && !pricesIncomplete(now, before, measure) ? placed(before.series, shift, measure) : [],
    total: total(every),
  };
}

const DAY_MS = 24 * HOUR_MS;

export const comparable = (now: UsageSummary, before: UsageSummary | undefined, span: UsageSpan): boolean =>
  !!before && !!now.kept_since && Date.parse(now.kept_since) <= span.before.since.getTime() + DAY_MS;

export interface Mover {
  by: Picked;
  id: string;
  label?: string;
  provider?: string;
  now: number;
  before: number;
}

export const groupsOf = (u: UsageSummary, by: Picked): readonly UsageGroup[] =>
  ({ key: u.keys, account: u.accounts, model: u.models, provider: u.providers, device: u.devices })[by] ?? [];

export const MOVERS_SHOWN = 6;

export function moversOf(
  now: UsageSummary,
  before: UsageSummary,
  measure: Measure,
  picks: Picks = {},
): Mover[] {
  const seen = new Set<string>();
  return BY.filter((by) => !picks[by])
    .flatMap((by) => {
      const then = new Map(groupsOf(before, by).map((g) => [g.name, g]));
      const names = new Map([...groupsOf(before, by), ...groupsOf(now, by)].map((g) => [g.name, g]));
      const current = new Map(groupsOf(now, by).map((g) => [g.name, g]));
      return [...names].flatMap<Mover>(([id, g]) => {
        const [a, b] = [current.get(id), then.get(id)];
        if (pricesIncomplete(a, b, measure)) return [];
        return {
          by,
          id,
          label: g.label,
          provider: by === "provider" ? id : g.provider,
          now: a ? amountOf(a, measure) : 0,
          before: b ? amountOf(b, measure) : 0,
        };
      });
    })
    .filter((m) => m.now !== m.before)
    .sort((a, b) => Math.abs(b.now - b.before) - Math.abs(a.now - a.before))
    .filter((m) => {
      const same = `${m.now}/${m.before}`;
      return seen.has(same) ? false : !!seen.add(same);
    })
    .slice(0, MOVERS_SHOWN);
}

export type Moved =
  | { kind: "same" }
  | { kind: "new" }
  | { kind: "percent"; up: boolean; percent: number }
  | { kind: "times"; times: number };

export function movedBy(now: number, before: number): Moved {
  if (now === before) return { kind: "same" };
  if (before <= 0) return { kind: "new" };
  const change = (now - before) / before;
  const percent = Math.round(Math.abs(change) * 100);
  if (percent < 1) return { kind: "same" };
  if (change >= 2) return { kind: "times", times: Number((now / before).toFixed(now / before < 10 ? 1 : 0)) };
  return { kind: "percent", up: change > 0, percent };
}

export const WEEKDAYS = [1, 2, 3, 4, 5, 6, 0] as const;

export function weekOf(u: UsageSummary, measure: Measure, value = valueOfHour): number[][] {
  const rows = WEEKDAYS.map(() => Array.from({ length: 24 }, () => 0));
  for (const c of u.clock ?? []) {
    const row = rows[(c.weekday + 6) % 7];
    if (row) row[c.hour] = value(c, measure);
  }
  return rows;
}

export interface Paid {
  group: UsageGroup;
  perUse: number;
  inPlan: number;
}

export const paidBy = (u: UsageSummary): Paid[] =>
  u.accounts
    .map((g) => ({
      group: g,
      perUse: g.cost_usd ?? 0,
      inPlan: g.subscription_cost_usd ?? 0,
    }))
    .filter((x) => x.perUse + x.inPlan > 0 || (x.group.unpriced_requests ?? 0) > 0)
    .sort((a, b) => b.perUse + b.inPlan - (a.perUse + a.inPlan));

export function yesterdayCosts(now = new Date(), picks: Picks = {}) {
  const day = dayValue(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1));
  return `#/usage?${addressOf({ range: "day", day, by: "model", measure: "perUse", picks })}`;
}

export function costDriver(u: UsageSummary, before?: UsageSummary) {
  if (!(u.cost_usd && u.cost_usd > 0)) return;
  const then = new Map(before?.models.map((g) => [g.name, g.cost_usd ?? 0]));
  const grew = before && u.cost_usd > (before.cost_usd ?? 0);
  const candidates = u.models
    .filter((g) => g.name && (g.cost_usd ?? 0) > 0)
    .map((g) => {
      const amount = g.cost_usd ?? 0;
      const increase = amount - (then.get(g.name) ?? 0);
      return { model: g.name, amount, increase: grew && increase > 0 ? increase : undefined };
    });
  const highest = candidates.sort((a, b) => (b.increase ?? 0) - (a.increase ?? 0) || b.amount - a.amount)[0];
  if (!highest) return;
  const peak = u.series.reduce(
    (best, b, i) => ((b.cost_usd ?? 0) > (u.series[best]?.cost_usd ?? 0) ? i : best),
    -1,
  );
  return { ...highest, peak };
}
