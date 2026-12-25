import type { QuotaLimit, QuotaReply, UsageBucket } from "../api";
import type { HistoryPoint } from "../charts";
import { leftPercent } from "../parts/account";

const HOUR = 3_600_000;
export const DAY_MS = 24 * HOUR;
export const WEEK_MS = 7 * DAY_MS;
export const WEEK_BARS = 28;

export const historySpan = (limit: QuotaLimit): number =>
  (limit.window_seconds ?? 0) * 1000 <= DAY_MS ? DAY_MS : WEEK_MS;

export function limitHistory(
  readings: readonly QuotaReply[] | undefined,
  limit: QuotaLimit,
  now: number,
): HistoryPoint[] {
  if (!limit.window_seconds) return [];
  const from = now - historySpan(limit);
  const points: HistoryPoint[] = [];
  let before: HistoryPoint | undefined;
  for (const r of readings ?? []) {
    const at = Date.parse(r.fetched_at);
    const read = r.quota.limits.find((l) => l.id === limit.id);
    const value = read && leftPercent(read);
    if (value === undefined || Number.isNaN(at) || at > now) continue;
    if (at < from) before = { at: from, value };
    else points.push({ at, value });
  }
  if (before) points.unshift(before);
  return points.length > 1 ? points : [];
}

export function weekBars(series: readonly UsageBucket[], now: number, bars = WEEK_BARS): number[] {
  const from = now - WEEK_MS;
  const out = new Array<number>(bars).fill(0);
  for (const b of series) {
    const at = Math.floor(((Date.parse(b.start) - from) / WEEK_MS) * bars);
    const i = Math.max(0, Math.min(bars - 1, at));
    if (Number.isFinite(at)) out[i] = (out[i] ?? 0) + b.requests;
  }
  return out;
}
