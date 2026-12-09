export type Point = readonly [number, number];

export type Range = "24h" | "7d" | "30d" | "all";

const HOUR = 3600;
const DAY = 24 * HOUR;

export const RANGE_SECONDS: Record<Exclude<Range, "all">, number> = {
  "24h": DAY,
  "7d": 7 * DAY,
  "30d": 30 * DAY,
};

export function rangesFor(first: number, end: number): Range[] {
  const span = end - first;
  if (span <= DAY) return [];
  if (span <= 7 * DAY) return ["24h", "7d"];
  if (span <= 30 * DAY) return ["24h", "7d", "30d"];
  return ["24h", "7d", "30d", "all"];
}

export function defaultRange(ranges: readonly Range[], newest: number, end: number): Range | undefined {
  const holds = (r: Range) => r === "all" || newest >= end - RANGE_SECONDS[r];
  if (ranges.includes("7d") && holds("7d")) return "7d";
  return ranges.find(holds) ?? ranges[0];
}

export function rangeStart(range: Range | undefined, first: number, end: number): number {
  return range === undefined || range === "all" ? first : end - RANGE_SECONDS[range];
}

const NEIGHBOURS = 3;
const GAP_FACTOR = 4;

export function segments(points: readonly Point[]): Point[][] {
  const steps = points.slice(1).map((p, i) => p[0] - (points[i]?.[0] ?? p[0]));
  const out: Point[][] = [];
  let run: Point[] = [];
  points.forEach((p, i) => {
    if (i > 0) {
      const step = steps[i - 1] ?? 0;
      const around = [
        ...steps.slice(Math.max(0, i - 1 - NEIGHBOURS), i - 1),
        ...steps.slice(i, i + NEIGHBOURS),
      ];
      if (around.length > 0 && step > GAP_FACTOR * Math.max(...around)) {
        out.push(run);
        run = [];
      }
    }
    run.push(p);
  });
  if (run.length > 0) out.push(run);
  return out;
}

export function valueAt(runs: readonly (readonly Point[])[], at: number): number | undefined {
  for (const run of runs) {
    const first = run[0];
    const last = run.at(-1);
    if (!first || !last || at < first[0] || at > last[0]) continue;
    let value = first[1];
    for (const p of run) {
      if (p[0] > at) break;
      value = p[1];
    }
    return value;
  }
  return undefined;
}

export interface Tick {
  at: number;
  style: "clock" | "weekday" | "date";
}

const startOfLocalDay = (seconds: number) => {
  const d = new Date(seconds * 1000);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime() / 1000;
};

const addLocalDays = (seconds: number, days: number) => {
  const d = new Date(seconds * 1000);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + days).getTime() / 1000;
};

export function ticks(from: number, to: number): Tick[] {
  const span = to - from;
  const out: Tick[] = [];
  if (span <= DAY) {
    const step = span > 12 * HOUR ? 6 : span > 4 * HOUR ? 3 : 1;
    const day = startOfLocalDay(from);
    for (let h = 0; ; h += step) {
      const d = new Date(day * 1000);
      const at = new Date(d.getFullYear(), d.getMonth(), d.getDate(), h).getTime() / 1000;
      if (at > to) break;
      if (at > from && out.at(-1)?.at !== at) out.push({ at, style: "clock" });
    }
    return out;
  }
  const every = span <= 7 * DAY ? 1 : 7 * Math.ceil(span / (30 * DAY));
  const style = every === 1 ? "weekday" : "date";
  const last = startOfLocalDay(to);
  for (let i = 0; ; i++) {
    const at = addLocalDays(last, -i * every);
    if (at <= from) break;
    out.unshift({ at, style });
  }
  return out;
}

export function times(series: readonly (readonly Point[])[], from: number, to: number): number[] {
  const seen = new Set<number>();
  for (const points of series) for (const [at] of points) if (at >= from && at <= to) seen.add(at);
  return [...seen].sort((a, b) => a - b);
}

export function nearest(sorted: readonly number[], at: number): number | undefined {
  let best: number | undefined;
  for (const t of sorted) if (best === undefined || Math.abs(t - at) < Math.abs(best - at)) best = t;
  return best;
}

export function envelope(run: readonly Point[], from: number, width: number): Point[] {
  if (width <= 0 || run.length <= 2) return [...run];
  const kept = new Set<Point>();
  let column: number | undefined;
  let low: Point | undefined;
  let high: Point | undefined;
  const close = () => {
    if (low) kept.add(low);
    if (high) kept.add(high);
  };
  for (const p of run) {
    const c = Math.floor((p[0] - from) / width);
    if (c !== column) {
      close();
      column = c;
      low = p;
      high = p;
      continue;
    }
    if (low && p[1] < low[1]) low = p;
    if (high && p[1] > high[1]) high = p;
  }
  close();
  const first = run[0];
  const last = run.at(-1);
  if (first) kept.add(first);
  if (last) kept.add(last);
  return run.filter((p) => kept.has(p));
}
