import type { TierStep } from "./tiers";

export interface WindowReading {
  usedPercent?: number;
  resetsAt?: number;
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

export interface SegmentMaths {
  id: string;
  left?: number;
  refill: number;
}

export interface PoolMaths {
  segments: SegmentMaths[];
  left?: number;
  nextRefill?: { at: number; gain: number };
}

const clamp = (n: number, low: number, high: number) => Math.min(high, Math.max(low, n));

export function leftOf(reading: WindowReading): number | undefined {
  if (reading.usedPercent === undefined || !Number.isFinite(reading.usedPercent)) return undefined;
  return Math.round(100 - clamp(reading.usedPercent, 0, 100));
}

export function segmentOf(member: PoolInput, now: number): SegmentMaths {
  const left = leftOf(member);
  const refills = left !== undefined && member.resetsAt !== undefined && member.resetsAt > now;
  const segment: SegmentMaths = { id: member.id, refill: refills ? 100 - left : 0 };
  if (left !== undefined) segment.left = left;
  return segment;
}

export function poolMaths(members: readonly PoolInput[], now: number): PoolMaths {
  const segments = members.map((m) => segmentOf(m, now));
  const known = segments.filter((s) => s.left !== undefined);
  const maths: PoolMaths = { segments };
  if (known.length === 0) return maths;
  const mean = known.reduce((sum, s) => sum + (s.left ?? 0), 0) / known.length;
  maths.left = mean === 0 ? 0 : Math.max(1, Math.round(mean));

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
