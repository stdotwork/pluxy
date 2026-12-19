import { parseThemeColor, themeOklchToRgb, toCanonicalThemeColor } from "./t3palette";

export interface Rgba {
  r: number;
  g: number;
  b: number;
  a: number;
}

const NAMED: Readonly<Record<string, Rgba>> = {
  transparent: { r: 0, g: 0, b: 0, a: 0 },
  black: { r: 0, g: 0, b: 0, a: 1 },
  white: { r: 255, g: 255, b: 255, a: 1 },
};

const MAX_DEPTH = 24;

export type Lookup = (property: string) => string | undefined;

function splitTopLevel(text: string): string[] {
  const parts: string[] = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (c === "(") depth++;
    else if (c === ")") depth--;
    else if (c === "," && depth === 0) {
      parts.push(text.slice(start, i).trim());
      start = i + 1;
    }
  }
  parts.push(text.slice(start).trim());
  return parts;
}

function weighted(part: string): { colour: string; percent?: number } {
  const lead = /^(\d+(?:\.\d+)?)%\s+(.+)$/s.exec(part);
  if (lead) return { colour: lead[2] ?? "", percent: Number(lead[1]) };
  const trail = /^(.+?)\s+(\d+(?:\.\d+)?)%$/s.exec(part);
  if (trail) return { colour: trail[1] ?? "", percent: Number(trail[2]) };
  return { colour: part };
}

function mix(one: Rgba, p1: number, two: Rgba, p2: number): Rgba {
  const sum = p1 + p2;
  const keep = sum < 100 ? sum / 100 : 1;
  const w1 = p1 / sum;
  const w2 = p2 / sum;
  const a = one.a * w1 + two.a * w2;
  if (a === 0) return { r: 0, g: 0, b: 0, a: 0 };
  const channel = (c1: number, c2: number) => (c1 * one.a * w1 + c2 * two.a * w2) / a;
  return { r: channel(one.r, two.r), g: channel(one.g, two.g), b: channel(one.b, two.b), a: a * keep };
}

function colourMix(body: string, lookup: Lookup, depth: number): Rgba | undefined {
  const [space, first, second, ...rest] = splitTopLevel(body);
  if (space?.toLowerCase() !== "in srgb" || first === undefined || second === undefined || rest.length > 0)
    return undefined;
  const a = weighted(first);
  const b = weighted(second);
  const one = evaluate(a.colour, lookup, depth + 1);
  const two = evaluate(b.colour, lookup, depth + 1);
  if (!one || !two) return undefined;
  const p1 = a.percent ?? (b.percent === undefined ? 50 : 100 - b.percent);
  const p2 = b.percent ?? 100 - p1;
  if (p1 < 0 || p2 < 0 || p1 + p2 <= 0) return undefined;
  return mix(one, p1, two, p2);
}

function evaluate(value: string, lookup: Lookup, depth: number): Rgba | undefined {
  if (depth > MAX_DEPTH) return undefined;
  const input = value.trim();
  const named = NAMED[input.toLowerCase()];
  if (named) return named;
  const variable = /^var\(\s*(--[\w-]+)\s*(?:,(.*))?\)$/s.exec(input);
  if (variable) {
    const found = lookup(variable[1] ?? "");
    if (found !== undefined) return evaluate(found, lookup, depth + 1);
    return variable[2] === undefined ? undefined : evaluate(variable[2], lookup, depth + 1);
  }
  const mixed = /^color-mix\((.*)\)$/is.exec(input);
  if (mixed) return colourMix(mixed[1] ?? "", lookup, depth);
  const parsed = parseThemeColor(input);
  if (!parsed) return undefined;
  const rgb = themeOklchToRgb(parsed.color, false);
  return { ...rgb, a: parsed.alpha };
}

export function literalColour(value: string, lookup: Lookup): Rgba | undefined {
  return evaluate(value, lookup, 0);
}

export function literalColourText(value: string, lookup: Lookup): string | undefined {
  const c = literalColour(value, lookup);
  if (!c) return undefined;
  const channel = (n: number) => Math.min(255, Math.max(0, n)).toFixed(3);
  const alpha = Math.min(1, Math.max(0, c.a));
  return (
    toCanonicalThemeColor(`rgb(${channel(c.r)} ${channel(c.g)} ${channel(c.b)} / ${alpha.toFixed(4)})`) ??
    undefined
  );
}
