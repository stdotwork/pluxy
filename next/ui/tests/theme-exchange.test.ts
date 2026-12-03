import { describe, expect, test } from "bun:test";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { type Theme, TOKENS, type TokenName, tokenProperty } from "../kit/theme/contract";
import { DEFAULT_CHOICES, resolve } from "../kit/theme/engine";
import { exportTheme, exportThemeText, T3_RESERVED_IDS, t3IdFor } from "../kit/theme/exchange";
import { literalColour, literalColourText } from "../kit/theme/literal";
import { T3_COLOR_ROLES, T3_ROLE_TO_TOKEN } from "../kit/theme/t3";
import { createVividThemeColors, parseThemeColor, themeOklchToRgb } from "../kit/theme/t3palette";
import { parseTheme, parseThemeText } from "../kit/theme/validate";

const themesDir = join(import.meta.dir, "..", "themes");
const fixture = (name: string) => readFileSync(join(import.meta.dir, "fixtures", name), "utf8");
const builtIns = readdirSync(themesDir)
  .filter((f) => f.endsWith(".json"))
  .map((f) => JSON.parse(readFileSync(join(themesDir, f), "utf8")) as Record<string, unknown>);

function read(raw: unknown): Theme {
  const r = parseTheme(raw);
  if (!r.ok) throw new Error(r.error);
  return r.theme;
}

const T3_ID = /^[a-z0-9](?:[a-z0-9-]{0,47})$/;
const isObject = (v: unknown): v is Record<string, unknown> =>
  typeof v === "object" && v !== null && !Array.isArray(v);

function t3Refusal(file: unknown): string | undefined {
  if (!isObject(file)) return "not an object";
  if (file.version !== 1) return "version is not 1";
  if (typeof file.name !== "string" || file.name.trim().length === 0 || file.name.trim().length > 48)
    return "name is not 1 to 48 characters";
  if (file.appearance !== "light" && file.appearance !== "dark") return "appearance is not light or dark";
  if (!isObject(file.colors)) return "colors is not an object";
  const id = file.id ?? "";
  if (typeof id !== "string" || !T3_ID.test(id) || T3_RESERVED_IDS.has(id)) return `id ${String(id)}`;
  const colourSets: [string, unknown][] = [["colors", file.colors]];
  if (file.variants !== undefined) {
    if (!isObject(file.variants)) return "variants is not an object";
    for (const [key, value] of Object.entries(file.variants)) {
      if (key !== "light" && key !== "dark") return `variant ${key}`;
      if (key === file.appearance) return "a variant repeats the appearance";
      colourSets.push([`variants.${key}`, value]);
    }
  }
  for (const [where, set] of colourSets) {
    if (!isObject(set) || Object.keys(set).length === 0) return `${where} has no roles`;
    for (const [role, value] of Object.entries(set)) {
      if (!(T3_COLOR_ROLES as readonly string[]).includes(role)) return `${where}.${role} is not a role`;
      if (typeof value !== "string" || !parseThemeColor(value))
        return `${where}.${role} is not a literal colour`;
      if (/var\(|color-mix\(/i.test(value)) return `${where}.${role} is not a literal colour`;
    }
  }
  if (file.css !== undefined && (typeof file.css !== "string" || file.css.length > 100_000)) return "css";
  return undefined;
}

function literalOf(tokens: Record<TokenName, string>, name: TokenName): string | undefined {
  const byProperty = new Map(Object.entries(tokens).map(([n, v]) => [tokenProperty(n), v]));
  return literalColourText(tokens[name], (p) => byProperty.get(p));
}

const rgb = (value: string | undefined) => {
  const parsed = value === undefined ? null : parseThemeColor(value);
  if (!parsed) throw new Error(`not a colour: ${value}`);
  return { ...themeOklchToRgb(parsed.color, false), a: parsed.alpha };
};

function expectSameColour(actual: string | undefined, expected: string | undefined) {
  const a = rgb(actual);
  const e = rgb(expected);
  expect(Math.abs(a.r - e.r)).toBeLessThan(1);
  expect(Math.abs(a.g - e.g)).toBeLessThan(1);
  expect(Math.abs(a.b - e.b)).toBeLessThan(1);
  expect(Math.abs(a.a - e.a)).toBeLessThan(0.01);
}

describe("literal colours", () => {
  const values: Record<string, string> = {
    "--px-a": "#ff0000",
    "--px-b": "var(--px-a)",
    "--px-c": "color-mix(in srgb, var(--px-a) 25%, #0000ff)",
    "--px-loop": "var(--px-loop)",
  };
  const lookup = (p: string) => values[p];

  test("follows variables and mixes in sRGB the way CSS does", () => {
    expect(literalColour("var(--px-b)", lookup)).toEqual({ r: 255, g: 0, b: 0, a: 1 });
    const mixed = literalColour("var(--px-c)", lookup);
    expect(mixed?.r).toBeCloseTo(63.75);
    expect(mixed?.b).toBeCloseTo(191.25);
    expect(mixed?.a).toBe(1);
  });

  test("a mix with transparent keeps the colour and scales the alpha", () => {
    const c = literalColour("color-mix(in srgb, #336699 8%, transparent)", lookup);
    expect(c?.r).toBeCloseTo(0x33);
    expect(c?.g).toBeCloseTo(0x66);
    expect(c?.b).toBeCloseTo(0x99);
    expect(c?.a).toBeCloseTo(0.08);
  });

  test("percentages that add to less than 100 lower the alpha", () => {
    expect(literalColour("color-mix(in srgb, black 20%, white 30%)", lookup)?.a).toBeCloseTo(0.5);
  });

  test("named colours, oklch and rgb() parse", () => {
    expect(literalColour("white", lookup)).toEqual({ r: 255, g: 255, b: 255, a: 1 });
    expect(literalColour("rgb(0 0 0 / 0.5)", lookup)?.a).toBeCloseTo(0.5);
    expectSameColour(literalColourText("oklch(0.6 0.1 200)", lookup), "oklch(0.6 0.1 200)");
  });

  test("what is not a colour has no literal, and a loop ends", () => {
    expect(literalColour("linear-gradient(red, blue)", lookup)).toBeUndefined();
    expect(literalColour("var(--px-missing)", lookup)).toBeUndefined();
    expect(literalColour("var(--px-loop)", lookup)).toBeUndefined();
    expect(literalColour("color-mix(in oklch, red, blue)", lookup)).toBeUndefined();
  });
});

describe("every T3 Code colour role paints a pluxy token", () => {
  test("each of the 61 roles has its own token", () => {
    expect(T3_COLOR_ROLES).toHaveLength(61);
    const tokens = T3_COLOR_ROLES.map((role) => T3_ROLE_TO_TOKEN[role]);
    expect(new Set(tokens).size).toBe(61);
    for (const token of tokens) expect(Object.hasOwn(TOKENS, token)).toBe(true);
  });

  test("a T3 Code file that sets a role sees it on the token that role paints", () => {
    const theme = read({
      name: "Roles",
      appearance: "dark",
      colors: { toolbar: "#102030", terminalBackground: "#010203", searchMatchActiveBackground: "#aabbcc" },
    });
    const r = resolve(
      theme,
      { ...DEFAULT_CHOICES, appearance: "dark" },
      { systemDark: true, reducedMotion: false },
    );
    expect(r.tokens["color.toolbar"]).toBe("#102030");
    expect(r.tokens["color.terminal-background"]).toBe("#010203");
    expect(r.tokens["color.search-match-active-background"]).toBe("#aabbcc");
  });
});

describe("export", () => {
  for (const raw of builtIns) {
    test(`${String(raw.id)} exports a file T3 Code accepts, with pluxy's extras under one key`, () => {
      const theme = read(raw);
      const file = exportTheme(theme);
      expect(t3Refusal(file)).toBeUndefined();
      expect(
        Object.keys(file).filter(
          (k) => !["version", "id", "name", "appearance", "colors", "variants", "css"].includes(k),
        ),
      ).toEqual(["pluxy"]);
      expect(file.pluxy.id).toBe(String(raw.id));
      expect(file.pluxy.theme_version).toBe(0);
      expect(file.pluxy.appearance).toBe(theme.appearance);
      expect(Object.keys(file.colors)).toEqual([...T3_COLOR_ROLES]);
      if (theme.appearance === "both") {
        expect(file.appearance).toBe("light");
        expect(Object.keys(file.variants?.dark ?? {})).toEqual([...T3_COLOR_ROLES]);
      } else {
        expect(file.appearance).toBe(theme.appearance);
        expect(file.variants).toBeUndefined();
      }
    });

    test(`${String(raw.id)} exported and read back resolves to the same tokens`, () => {
      const theme = read(raw);
      const again = read(JSON.parse(exportThemeText(theme)));
      expect(again.id).toBe(theme.id);
      expect(again.appearance).toBe(theme.appearance);
      expect(again.layout).toEqual(theme.layout);
      expect(again.css).toBe(theme.css);
      for (const appearance of ["light", "dark"] as const) {
        const env = { systemDark: appearance === "dark", reducedMotion: false };
        const before = resolve(theme, { ...DEFAULT_CHOICES, appearance }, env).tokens;
        const after = resolve(again, { ...DEFAULT_CHOICES, appearance }, env).tokens;
        for (const name of Object.keys(TOKENS) as TokenName[]) {
          if (before[name] === after[name]) continue;
          expectSameColour(literalOf(after, name), literalOf(before, name));
        }
      }
    });
  }

  test("the default theme's colours are the literal values of its tokens", () => {
    const file = exportTheme(read(builtIns.find((b) => b.id === "pluxy/default")));
    expectSameColour(file.colors.canvas, "#fcfcfc");
    expectSameColour(file.colors.text, "#18181b");
    expectSameColour(file.variants?.dark?.canvas, "#111113");
    expectSameColour(file.colors.muted, "rgb(24 24 27 / 0.07)");
  });

  test("a T3 Code theme keeps its own colours through an export", () => {
    const nightfall = JSON.parse(fixture("t3-docs-nightfall.json")) as {
      canvas: string;
      accent: string;
      colors: Record<string, string>;
    };
    const file = exportTheme(read(nightfall));
    expect(t3Refusal(file)).toBeUndefined();
    expect(file.appearance).toBe("dark");
    expect(file.id).toBe("nightfall");
    expect(file.pluxy.id).toBe("t3/nightfall");
    const generated = createVividThemeColors("dark", nightfall.canvas, nightfall.accent);
    for (const role of T3_COLOR_ROLES) {
      expectSameColour(file.colors[role], nightfall.colors[role] ?? generated[role]);
    }
  });

  test("an ID T3 Code reserves is moved aside, and a long name is cut to 48", () => {
    expect(t3IdFor("someone/grove")).toBe("pluxy-grove");
    expect(t3IdFor("someone/dark")).toBe("pluxy-dark");
    expect(t3IdFor("someone/sunset")).toBe("sunset");
    const long = exportTheme(read({ theme_version: 0, id: "me/long", name: "A".repeat(64) }));
    expect(long.name).toHaveLength(48);
    expect(t3Refusal(long)).toBeUndefined();
  });

  test("custom CSS too long for T3 Code stays under the pluxy key", () => {
    const css = `a{color:inherit}${" ".repeat(100_001)}`;
    const file = exportTheme(read({ theme_version: 0, id: "me/big", name: "Big", css }));
    expect(file.css).toBeUndefined();
    expect(file.pluxy.css).toBe(css);
    expect(t3Refusal(file)).toBeUndefined();
    expect(
      read(JSON.parse(exportThemeText(read({ theme_version: 0, id: "me/big", name: "Big", css })))).css,
    ).toBe(css);
  });
});

describe("import", () => {
  test("a T3 Code export file still imports as a T3 Code theme", () => {
    const r = parseThemeText(fixture("t3-grove-exported.json"));
    if (!r.ok) throw new Error(r.error);
    expect(r.theme.id).toBe("t3/grove");
    expect(r.theme.t3?.appearance).toBe("light");
    expect(r.warnings).toEqual([]);
  });

  test("syntax colors and gallery credits in a T3 Code file are accepted without warnings", () => {
    const r = parseTheme({
      version: 1,
      id: "gallery",
      name: "Gallery",
      appearance: "dark",
      author: "someone",
      description: "From the gallery",
      source: "https://example.com/theme",
      sourceLicense: "MIT",
      colors: { canvas: "#000000" },
      syntax: { dark: { comment: { color: "#808080", font_style: "italic" } } },
    });
    if (!r.ok) throw new Error(r.error);
    expect(r.warnings).toEqual([]);
    expect(r.theme.id).toBe("t3/gallery");
  });

  test("today's pluxy files still import", () => {
    for (const raw of builtIns) {
      const r = parseTheme(raw);
      expect(r.ok).toBe(true);
      if (r.ok) expect(r.warnings).toEqual([]);
    }
  });

  test("a T3 file with a pluxy key takes its ID, appearance, tokens and layout from it", () => {
    const r = parseTheme({
      version: 1,
      name: "Mine",
      appearance: "light",
      colors: { canvas: "#ffffff" },
      variants: { dark: { canvas: "#000000" } },
      pluxy: {
        theme_version: 0,
        id: "me/mine",
        appearance: "both",
        description: "Mine",
        tokens: { "tier.hue": "#7c3aed" },
        dark: { "tier.hue": "#a78bfa" },
        layout: { nav: "rail" },
      },
    });
    if (!r.ok) throw new Error(r.error);
    expect(r.warnings).toEqual([]);
    expect(r.theme).toMatchObject({
      id: "me/mine",
      appearance: "both",
      description: "Mine",
      tokens: { "tier.hue": "#7c3aed" },
      dark: { "tier.hue": "#a78bfa" },
      layout: { nav: "rail" },
    });
  });

  test("a pluxy key from a newer pluxy is refused, and a broken one is named", () => {
    const base = { version: 1, name: "X", appearance: "dark", colors: { canvas: "#000000" } };
    expect(parseTheme({ ...base, pluxy: { theme_version: 9 } })).toEqual({
      ok: false,
      error: "pluxy.theme_version 9 is newer than this UI supports (0)",
    });
    const odd = parseTheme({ ...base, pluxy: { id: "nope", what: 1, tokens: { "no.such": "1" } } });
    if (!odd.ok) throw new Error(odd.error);
    expect(odd.theme.id).toBe("t3/x");
    expect(odd.warnings).toEqual([
      "pluxy: unknown field what; ignored",
      "pluxy.id is not publisher/name; the T3 Code id is used",
      "pluxy.tokens: unknown token no.such; ignored",
    ]);
    const notObject = parseTheme({ ...base, pluxy: 3 });
    expect(notObject.ok && notObject.warnings).toEqual(["pluxy is not an object; ignored"]);
  });
});
