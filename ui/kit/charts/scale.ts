export function niceTop(max: number, ticks = 2, whole = true): number {
  if (!(max > 0)) return whole ? ticks : 1;
  const raw = max / ticks;
  const size = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 1.5, 2, 2.5, 3, 4, 5, 10]
    .map((n) => n * size)
    .find((n) => n >= raw && (!whole || Number.isInteger(n)));
  return (step ?? Math.ceil(raw)) * ticks;
}

export const heatLevel = (value: number, top: number): number =>
  value <= 0 || top <= 0 ? 0 : Math.min(4, Math.max(1, Math.ceil(Math.sqrt(value / top) * 4)));

export function changeOf(now: number, before: number): number | undefined {
  return before > 0 ? (now - before) / before : undefined;
}

export interface Box {
  x: number;
  y: number;
  width: number;
  height: number;
}

export function stackedY(heights: readonly number[], gap: number, total: number): number[] {
  const used = heights.reduce((sum, h) => sum + h, 0) + gap * Math.max(0, heights.length - 1);
  let y = (total - used) / 2;
  return heights.map((h) => {
    const at = y;
    y += h + gap;
    return at;
  });
}

export function portsOn(box: Pick<Box, "y" | "height">, count: number, apart = 14): number[] {
  const room = Math.max(0, box.height - 16);
  const step = count > 1 ? Math.min(apart, room / (count - 1)) : 0;
  const first = box.y + box.height / 2 - (step * (count - 1)) / 2;
  return Array.from({ length: count }, (_, i) => first + i * step);
}

export function curve(from: { x: number; y: number }, to: { x: number; y: number }): string {
  const n = (v: number) => v.toFixed(1);
  const mid = (from.x + to.x) / 2;
  return `M${n(from.x)},${n(from.y)}C${n(mid)},${n(from.y)} ${n(mid)},${n(to.y)} ${n(to.x)},${n(to.y)}`;
}

const OUT = 9;

export function bracket(from: Box, to: Box): string {
  const start = from.y + from.height / 2;
  const end = to.y + to.height / 2;
  const r = Math.min(OUT, Math.abs(end - start) / 2) * Math.sign(end - start);
  const x = from.x - OUT;
  return `M${from.x},${start}Q${x},${start} ${x},${start + r}V${end - r}Q${x},${end} ${to.x},${end}`;
}

export function columnPath(x: number, width: number, top: number, bottom: number, radius: number): string {
  const r = Math.max(0, Math.min(radius, width / 2, bottom - top));
  return `M${x},${bottom}V${top + r}q0,-${r} ${r},-${r}h${width - 2 * r}q${r},0 ${r},${r}V${bottom}Z`;
}
