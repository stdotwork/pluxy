import type { TierStep } from "./tiers";

export interface WindowReading {
  usedPercent?: number;
  resetsAt?: number;
  windowMs?: number;
  exhausted?: boolean;
}

export interface PoolInput extends WindowReading {
  id: string;
}

export interface MemberWindow {
  label: string;
  reading: WindowReading;
}

export interface PoolMember extends PoolInput {
  name: string;
  plan?: { name: string; step?: TierStep; about?: string };
  email?: string;
  windows?: MemberWindow[];
  note?: string;
}

export type Pace = "ahead" | "on" | "under";

export interface SegmentMaths {
  id: string;
  left?: number;
  refill: number;
  paceAt?: number;
}

export interface PoolMaths {
  segments: SegmentMaths[];
  left?: number;
  pace?: Pace;
  paceAt?: number;
  nextRefill?: { at: number; gain: number };
}

const PACE_SLACK = 5;
const MINUTE_MS = 60_000;
const MIN_PACE_ELAPSED_MS = 5 * MINUTE_MS;
const MIN_PACE_FRACTION = 0.02;
const SHORT_WINDOW_PACE_FRACTION = 0.1;

const clamp = (n: number, low: number, high: number) => Math.min(high, Math.max(low, n));

export function leftOf(reading: WindowReading): number | undefined {
  if (reading.usedPercent === undefined || !Number.isFinite(reading.usedPercent)) return undefined;
  return Math.round(100 - clamp(reading.usedPercent, 0, 100));
}

export function elapsedShare(reading: WindowReading, now: number): number | undefined {
  const { resetsAt, windowMs } = reading;
  if (resetsAt === undefined || windowMs === undefined || windowMs <= 0) return undefined;
  return clamp((windowMs - (resetsAt - now)) / windowMs, 0, 1);
}

export function paceOf(usedPercent: number, elapsed: number): Pace {
  const gap = usedPercent - elapsed * 100;
  if (gap > PACE_SLACK) return "ahead";
  if (gap < -PACE_SLACK) return "under";
  return "on";
}

export function paceKnownAfter(windowMs: number): number {
  return Math.min(
    Math.max(MIN_PACE_ELAPSED_MS, windowMs * MIN_PACE_FRACTION),
    windowMs * SHORT_WINDOW_PACE_FRACTION,
  );
}

function burnPerMs(reading: WindowReading, now: number): number {
  const { usedPercent, windowMs } = reading;
  const elapsed = elapsedShare(reading, now);
  if (usedPercent === undefined || windowMs === undefined || elapsed === undefined) return 0;
  const elapsedMs = elapsed * windowMs;
  return elapsedMs < paceKnownAfter(windowMs) ? 0 : clamp(usedPercent, 0, 100) / elapsedMs;
}

export function runsOutAt(readings: readonly WindowReading[], now: number): number | undefined {
  const known = readings.filter((r) => leftOf(r) !== undefined);
  const left = known.reduce((sum, r) => sum + (r.exhausted ? 0 : (leftOf(r) ?? 0)), 0);
  const burn = known.reduce((sum, r) => sum + burnPerMs(r, now), 0);
  const refills = known.flatMap((r) =>
    r.resetsAt !== undefined && r.resetsAt > now && leftOf(r) !== 100 ? [r.resetsAt] : [],
  );
  if (left <= 0 || burn <= 0 || refills.length === 0) return undefined;
  const at = now + left / burn;
  return at + MINUTE_MS <= Math.min(...refills) ? at : undefined;
}

export function segmentOf(member: PoolInput, now: number): SegmentMaths {
  const left = leftOf(member);
  const elapsed = elapsedShare(member, now);
  const refills = left !== undefined && member.resetsAt !== undefined && member.resetsAt > now;
  const segment: SegmentMaths = { id: member.id, refill: refills ? 100 - left : 0 };
  if (left !== undefined) segment.left = left;
  if (elapsed !== undefined) segment.paceAt = Math.round((1 - elapsed) * 100);
  return segment;
}

export function poolMaths(members: readonly PoolInput[], now: number): PoolMaths {
  const segments = members.map((m) => segmentOf(m, now));
  const known = segments.filter((s) => s.left !== undefined);
  const maths: PoolMaths = { segments };
  if (known.length === 0) return maths;
  const mean = known.reduce((sum, s) => sum + (s.left ?? 0), 0) / known.length;
  maths.left = mean === 0 ? 0 : Math.max(1, Math.round(mean));

  const timed = members.flatMap((m) => {
    const elapsed = elapsedShare(m, now);
    const left = leftOf(m);
    return elapsed === undefined || left === undefined
      ? []
      : [{ used: 100 - left, elapsed, hasQuota: left > 0 && !m.exhausted }];
  });
  if (timed.length > 0) {
    const used = timed.reduce((sum, t) => sum + t.used, 0) / timed.length;
    const elapsed = timed.reduce((sum, t) => sum + t.elapsed, 0) / timed.length;
    if (timed.some((t) => t.hasQuota)) maths.pace = paceOf(used, elapsed);
    maths.paceAt = Math.round((1 - elapsed) * 100);
  }

  let soonest: number | undefined;
  for (const [i, s] of segments.entries()) {
    const at = members[i]?.resetsAt;
    if (s.refill > 0 && at !== undefined && (soonest === undefined || at < soonest)) soonest = at;
  }
  if (soonest !== undefined) {
    const back = segments
      .filter((s, i) => s.refill > 0 && members[i]?.resetsAt === soonest)
      .reduce((sum, s) => sum + s.refill, 0);
    const gain = Math.round(back / known.length);
    if (gain > 0) maths.nextRefill = { at: soonest, gain };
  }
  return maths;
}
