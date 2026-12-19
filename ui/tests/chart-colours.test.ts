import { expect, test } from "bun:test";
import { TOKENS, type TokenDef } from "../kit/theme/contract";

const linear = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);

function oklab(hex: string): [number, number, number] {
  const [r, g, b] = [1, 3, 5].map((i) => linear(Number.parseInt(hex.slice(i, i + 2), 16) / 255)) as [
    number,
    number,
    number,
  ];
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return [
    0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
    0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s,
  ];
}

const distance = (a: string, b: string) => {
  const [x, y] = [oklab(a), oklab(b)];
  return 100 * Math.hypot(x[0] - y[0], x[1] - y[1], x[2] - y[2]);
};

const SERIES = [1, 2, 3, 4, 5, 6] as const;

function colourOf(name: keyof typeof TOKENS, appearance: "light" | "dark"): string {
  const def: TokenDef = TOKENS[name];
  const value = (appearance === "dark" ? def.dark : undefined) ?? def.light;
  const ref = /^var\(--px-color-([a-z0-9-]+)\)$/.exec(value)?.[1];
  const token = `color.${ref}`;
  return ref !== undefined && token in TOKENS ? colourOf(token as keyof typeof TOKENS, appearance) : value;
}

const far = (appearance: string, a: string, b: string) => ({
  appearance,
  pair: `${a} ${b}`,
  far: distance(a, b) >= 15,
});

test("neighbouring chart colours are told apart in light and dark", () => {
  for (const appearance of ["light", "dark"] as const) {
    const colours = SERIES.map((n) => colourOf(`color.chart-${n}`, appearance));
    for (let i = 1; i < colours.length; i++) {
      const [a, b] = [colours[i - 1] ?? "", colours[i] ?? ""];
      expect(far(appearance, a, b)).toEqual({ appearance, pair: `${a} ${b}`, far: true });
    }
  }
});

test("the third chart colour is told apart from every other series", () => {
  for (const appearance of ["light", "dark"] as const) {
    const third = colourOf("color.chart-3", appearance);
    for (const n of SERIES.filter((s) => s !== 3)) {
      const other = colourOf(`color.chart-${n}`, appearance);
      expect(far(appearance, third, other)).toEqual({ appearance, pair: `${third} ${other}`, far: true });
    }
  }
});
