import type { UsageBucket, UsageSplit } from "../api/usage";
import { daysBack, hourEnd, hoursOf, iso, type Measure, midnight, placed } from "./usageView";

export function homeQueries(now: Date) {
  const day = midnight(now);
  return {
    day: day.getTime(),
    today: `since=${iso(day)}&bucket=1h&split=key&flows=true`,
    yesterday: `since=${iso(midnight(day, -1))}&until=${iso(day)}&bucket=1h&split=key`,
  };
}

export function daysAt(now: Date) {
  const day = midnight(now);
  const before = hoursOf(midnight(day, -1), day);
  const cutoff = daysBack(now, 1).getTime();
  const fractions = before.map((start) => {
    const duration = hourEnd(start).getTime() - start.getTime();
    return Math.min(1, Math.max(0, (cutoff - start.getTime()) / duration));
  });
  const comparison = hoursOf(day, midnight(day, 1)).map((at) => daysBack(at, 1));
  return { today: hoursOf(day, new Date(now.getTime() + 1)), before, fractions, comparison };
}

type Days = ReturnType<typeof daysAt>;

export interface Trend {
  today: number[];
  before: number[];
  sum: number;
  byNow: number;
  beforeSum: number;
}

export function trendOf(
  series: readonly UsageBucket[],
  previous: readonly UsageBucket[],
  measure: Measure,
  days: Days,
): Trend {
  const today = placed(series, days.today, measure);
  const before = placed(previous, days.before, measure);
  const byNow = before.reduce((sum, v, i) => sum + v * (days.fractions[i] ?? 0), 0);
  const total = (list: number[]) => list.reduce((sum, v) => sum + v, 0);
  return {
    today,
    before: placed(previous, days.comparison, measure),
    sum: total(today),
    byNow,
    beforeSum: total(before),
  };
}

export interface Surge {
  key: string;
  label?: string;
  requests: number;
  times: number;
}

const SURGE_FROM = 50;
const SURGE_TIMES = 3;

export function surgeOf(
  split: readonly UsageSplit[],
  previous: readonly UsageSplit[],
  days: Days,
): Surge | undefined {
  return split
    .flatMap((s) => {
      const { sum, byNow } = trendOf(
        s.series,
        previous.find((p) => p.name === s.name)?.series ?? [],
        "requests",
        days,
      );
      const times = byNow >= 1 ? sum / byNow : 0;
      return sum >= SURGE_FROM && times >= SURGE_TIMES
        ? [{ key: s.name, label: s.label, requests: sum, times: Math.floor(times) }]
        : [];
    })
    .sort((a, b) => b.requests - a.requests)[0];
}
