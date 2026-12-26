import type { UsageBucket, UsageSplit } from "../api/usage";

const HOUR_MS = 3_600_000;

export interface Days {
  today: number;
  before: number;
}

const wholeHour = (at: Date) => Math.floor(at.getTime() / HOUR_MS) * HOUR_MS;

export function daysAt(now: number): Days {
  const day = new Date(now);
  day.setHours(0, 0, 0, 0);
  const before = new Date(day);
  before.setDate(before.getDate() - 1);
  return { today: wholeHour(day), before: wholeHour(before) };
}

const sinceOf = (at: number) => new Date(at).toISOString().replace(".000Z", "Z");

export const trendQuery = (now: number) => `since=${sinceOf(daysAt(now).before)}&bucket=1h&split=key`;
export const flowsQuery = (now: number) => `since=${sinceOf(daysAt(now).today)}&flows=true`;

export type Measure = "requests" | "tokens" | "perUse" | "inPlan" | "failed";

const MEASURES: Record<Measure, (b: UsageBucket) => number> = {
  requests: (b) => b.requests,
  tokens: (b) => b.total_tokens,
  perUse: (b) => b.cost_usd ?? 0,
  inPlan: (b) => b.subscription_cost_usd ?? 0,
  failed: (b) => b.failure_count,
};

export interface Trend {
  today: number[];
  before: number[];
  sum: number;
  byNow: number;
  beforeSum: number;
}

export function trendOf(series: readonly UsageBucket[], measure: Measure, now: number): Trend {
  const days = daysAt(now);
  const elapsed = now - days.today;
  const size = Math.round((days.today - days.before) / HOUR_MS);
  const today = Array.from({ length: Math.max(1, Math.ceil(elapsed / HOUR_MS)) }, () => 0);
  const before = Array.from({ length: size }, () => 0);
  let byNow = 0;
  for (const bucket of series) {
    const at = Date.parse(bucket.start);
    const value = MEASURES[measure](bucket);
    const [list, from] = at >= days.today ? [today, days.today] : [before, days.before];
    const hour = Math.floor((at - from) / HOUR_MS);
    if (hour < 0 || hour >= list.length) continue;
    list[hour] = (list[hour] ?? 0) + value;
    if (list === before) byNow += value * Math.min(1, Math.max(0, elapsed / HOUR_MS - hour));
  }
  const total = (list: number[]) => list.reduce((sum, v) => sum + v, 0);
  return { today, before, sum: total(today), byNow, beforeSum: total(before) };
}

export interface Surge {
  key: string;
  label?: string;
  requests: number;
  times: number;
}

const SURGE_FROM = 50;
const SURGE_TIMES = 3;

export function surgeOf(split: readonly UsageSplit[], now: number): Surge | undefined {
  return split
    .flatMap((s) => {
      const { sum, byNow } = trendOf(s.series, "requests", now);
      const times = byNow >= 1 ? sum / byNow : 0;
      return sum >= SURGE_FROM && times >= SURGE_TIMES
        ? [{ key: s.name, label: s.label, requests: sum, times: Math.floor(times) }]
        : [];
    })
    .sort((a, b) => b.requests - a.requests)[0];
}
