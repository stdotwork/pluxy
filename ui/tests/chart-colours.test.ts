import { expect, test } from "bun:test";
import { COLOURS_PREF, ColourBook, SLOTS, toolSlug } from "../kit/charts/colours";
import { TOKENS, type TokenDef } from "../kit/theme/contract";

type Rgb = [number, number, number];

const linear = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);

const rgb = (hex: string) =>
  [1, 3, 5].map((i) => linear(Number.parseInt(hex.slice(i, i + 2), 16) / 255)) as Rgb;

function oklab([r, g, b]: Rgb): Rgb {
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return [
    0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
    0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s,
  ];
}

const SIGHT: Record<string, [Rgb, Rgb, Rgb]> = {
  protan: [
    [0.152286, 1.052583, -0.204868],
    [0.114503, 0.786281, 0.099216],
    [-0.003882, -0.048116, 1.051998],
  ],
  deutan: [
    [0.367322, 0.860646, -0.227968],
    [0.280085, 0.672501, 0.047413],
    [-0.01182, 0.04294, 0.968881],
  ],
};

const seenBy = (m: [Rgb, Rgb, Rgb], c: Rgb) =>
  m.map((w) => Math.min(1, Math.max(0, w[0] * c[0] + w[1] * c[1] + w[2] * c[2]))) as Rgb;

const distance = (a: Rgb, b: Rgb) => {
  const [x, y] = [oklab(a), oklab(b)];
  return 100 * Math.hypot(x[0] - y[0], x[1] - y[1], x[2] - y[2]);
};

type Appearance = "light" | "dark";
const SURFACE = { light: "#ffffff", dark: "#121215" } as const;
const slots = Array.from({ length: SLOTS }, (_, i) => i + 1);

function colourOf(name: string, appearance: Appearance): string {
  const def: TokenDef | undefined = Object.hasOwn(TOKENS, name)
    ? TOKENS[name as keyof typeof TOKENS]
    : undefined;
  const value = (appearance === "dark" ? def?.dark : undefined) ?? def?.light ?? "";
  const ref = /^var\(--px-color-([a-z0-9-]+)\)$/.exec(value)?.[1];
  return ref === undefined ? value : colourOf(`color.${ref}`, appearance);
}

test("every two chart colours are told apart, also by colour-blind people", () => {
  const close: string[] = [];
  for (const appearance of ["light", "dark"] as const) {
    const colours = slots.map((n) => colourOf(`color.chart-${n}`, appearance));
    for (const [i, a] of colours.entries())
      for (const b of colours.slice(i + 1)) {
        if (distance(rgb(a), rgb(b)) < 15) close.push(`${appearance} ${a} ${b}`);
        for (const [sight, m] of Object.entries(SIGHT))
          if (distance(seenBy(m, rgb(a)), seenBy(m, rgb(b))) < 8)
            close.push(`${appearance} ${sight} ${a} ${b}`);
      }
  }
  expect(close).toEqual([]);
});

test("every chart colour stands out from its card", () => {
  const luminance = ([r, g, b]: Rgb) => 0.2126 * r + 0.7152 * g + 0.0722 * b;
  const contrast = (a: string, b: string) => {
    const [hi, lo] = [luminance(rgb(a)), luminance(rgb(b))].sort((x, y) => y - x);
    return ((hi ?? 0) + 0.05) / ((lo ?? 0) + 0.05);
  };
  for (const appearance of ["light", "dark"] as const)
    for (const n of slots) {
      const colour = colourOf(`color.chart-${n}`, appearance);
      expect({ colour, ok: contrast(colour, SURFACE[appearance]) >= 3 }).toEqual({ colour, ok: true });
    }
});

const prefs = () => {
  const saved = new Map<string, string>();
  return {
    saved,
    get: (name: string) => saved.get(name) ?? null,
    set: (name: string, value: string | null) => {
      if (value === null) saved.delete(name);
      else saved.set(name, value);
    },
  };
};

test("a provider keeps its colour whoever ships it, and a tool whatever its label's case", () => {
  const book = new ColourBook();
  expect(book.slotOf("provider", "pluxy/claude")).toBe(book.slotOf("provider", "demo/claude"));
  expect(book.slotOf("tool", toolSlug("Claude Code"))).toBe(book.slotOf("tool", toolSlug("claude code ")));
});

test("computers get different colours, and keep them after a restart in any order", () => {
  const kept = prefs();
  const first = new ColourBook(kept);
  const ids = ["a", "b", "c", "d", "e"];
  const before = ids.map((id) => first.slotOf("computer", id));
  expect(new Set(before).size).toBe(ids.length);
  const again = new ColourBook(kept);
  expect([...ids].reverse().map((id) => again.slotOf("computer", id))).toEqual([...before].reverse());
});

test("a chart never shows two of its series in one colour while a colour is free", () => {
  const book = new ColourBook();
  const ids = Array.from({ length: SLOTS }, (_, i) => `model-${i * 7}`);
  for (const id of ["x", "y", "z", ...ids]) book.slotOf("model", id);
  expect(new Set(book.distinct("model", ids).values()).size).toBe(SLOTS);
});

test("saved colours that are not colours are ignored", () => {
  for (const saved of ["{", "[1]", '{"computer:a":99}', "null"]) {
    const kept = prefs();
    kept.saved.set(COLOURS_PREF, saved);
    const slot = new ColourBook(kept).slotOf("computer", "a");
    expect(slots).toContain(slot);
  }
});
