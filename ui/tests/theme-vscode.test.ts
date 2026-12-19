import { describe, expect, test } from "bun:test";
import { readThemeTexts } from "../kit/theme/importFiles";
import { T3_COLOR_ROLES, type T3ColorRole } from "../kit/theme/t3";
import { parseThemeColor, themeContrastRatio, themeOklchToRgb } from "../kit/theme/t3palette";
import { parseTheme, parseThemeText } from "../kit/theme/validate";
import { convertVsCodeTheme, pairVsCodeThemes, type VsCodeThemeFile } from "../kit/theme/vscode";

const dusk = `// A theme written for these tests.
{
  "name": "Test Dusk",
  "type": "dark",
  "colors": {
    /* the page */
    "editor.background": "#101820",
    "editor.foreground": "#e0e0e0",
    "focusBorder": "#101820", // as dark as the page
    "button.background": "#4a90d9",
    "editorWidget.background": "#18222c",
    "panel.border": "#ffffff80",
    "sideBar.background": "#0b1117",
    "terminal.ansiRed": "#ff0000",
  },
  "tokenColors": [{ "scope": "comment", "settings": { "foreground": "#808080" } }],
}
`;

function accepted(text: string) {
  const r = parseThemeText(text);
  if (!r.ok) throw new Error(r.error);
  return r;
}

function converted(raw: Record<string, unknown>): VsCodeThemeFile {
  const r = convertVsCodeTheme(raw);
  if (!r.ok) throw new Error(r.error);
  return r.file;
}

const theme = (extra: Record<string, unknown>, colors: Record<string, string> = {}) =>
  converted({ name: "T", colors: { "editor.background": "#ffffff", ...colors }, ...extra });

function rgb(value: string | undefined) {
  const parsed = parseThemeColor(value);
  if (!parsed) throw new Error(`not a color: ${value}`);
  return themeOklchToRgb(parsed.color);
}

const contrast = (file: VsCodeThemeFile, first: T3ColorRole, second: T3ColorRole) =>
  themeContrastRatio(rgb(file.colors[first]), rgb(file.colors[second]));

describe("VS Code color themes", () => {
  test("a file with comments and trailing commas lands as a theme with every role", () => {
    const r = accepted(dusk);
    expect(r.warnings).toEqual([]);
    expect(r.theme).toMatchObject({ id: "vscode/test-dusk", name: "Test Dusk", appearance: "dark" });
    expect(Object.keys(r.theme.t3?.colors ?? {}).sort()).toEqual([...T3_COLOR_ROLES].sort());
    expect(r.theme.t3?.colors).toMatchObject({
      canvas: "#101820",
      text: "#e0e0e0",
      sidebar: "#0b1117",
      surface: "#18222c",
      accent: "#4a90d9",
      focus: "#4a90d9",
      messageAction: "#4a90d9",
    });
    expect(Object.keys(r.file ?? {})).toEqual(["version", "name", "appearance", "colors", "pluxy"]);
  });

  test("the file to store reads back as the same theme, without warnings", () => {
    const first = accepted(dusk);
    const again = accepted(JSON.stringify(first.file));
    expect(again.warnings).toEqual([]);
    expect(again.theme).toEqual(first.theme);
  });

  test("a translucent color is flattened over its surface", () => {
    expect(accepted(dusk).theme.t3?.colors?.border).toBe("#888c90");
  });

  test("short hex, color(srgb) and color(display-p3) colors are read", () => {
    const short = converted({ colors: { "editor.background": "#123", "panel.border": "#fff8" } });
    expect(short.colors.canvas).toBe("#112233");
    expect(short.colors.border).toBe("#9098a0");
    const functions = theme(
      {},
      {
        "editor.background": "color(display-p3 0.5 0.5 0.5)",
        "panel.border": "color(srgb 100% 0 0)",
        "sideBar.background": "color(display-p3 0.2 0.4 0.6)",
      },
    );
    expect(functions.colors).toMatchObject({
      canvas: "#808080",
      border: "#ff0000",
      sidebar: "#1b689d",
    });
  });

  test("type decides light or dark, and the background does when type does not", () => {
    for (const [type, appearance] of [
      ["light", "light"],
      ["hc-light", "light"],
      ["dark", "dark"],
      ["hc-black", "dark"],
      ["HC-Black", "dark"],
      ["other", "light"],
      [undefined, "light"],
    ] as const) {
      expect(theme({ type }).appearance).toBe(appearance);
    }
    expect(theme({}, { "editor.background": "#101010" }).appearance).toBe("dark");
    expect(theme({ type: "dark" }, { "editor.background": "#ffffff" }).appearance).toBe("dark");
  });

  test("without a background it is refused, and editorPane.background stands in for it", () => {
    const r = parseThemeText('{ "name": "No background", "colors": { "editor.foreground": "#000000" } }');
    expect(r).toEqual({
      ok: false,
      error:
        "this VS Code theme has no “editor.background” color to build its colors from. Add one under “colors” and add the theme again",
    });
    expect(parseThemeText('{ "tokenColors": [] }').ok).toBe(false);
    const pane = converted({ colors: { "editorPane.background": "#222222" } });
    expect(pane.colors.canvas).toBe("#222222");
  });

  test("an accent that does not stand apart from the page or raised surfaces is passed over", () => {
    const raised = theme(
      {},
      { "editorWidget.background": "#2244aa", focusBorder: "#2244aa", "badge.background": "#aa2222" },
    );
    expect(raised.colors.accent).toBe("#aa2222");
    expect(theme({}).colors.accent).toBe("#1b4ed8");
    expect(theme({ type: "dark" }, { "editor.background": "#000000" }).colors.accent).toBe("#346bf1");
    expect(theme({ type: "light" }, { "editor.background": "#1b4ed8" }).colors.accent).toBe("#ffffff");
  });

  test("unreadable text colors give way to readable ones", () => {
    const file = theme(
      {},
      {
        "editor.foreground": "#fefefe",
        "sideBar.foreground": "#fdfdfd",
        "terminal.foreground": "#ffffff",
        "button.background": "#003366",
        "button.foreground": "#002244",
        "editorError.foreground": "#ffcccc",
        "editorWarning.foreground": "#ffffff",
      },
    );
    expect(contrast(file, "text", "canvas")).toBeGreaterThanOrEqual(4.5);
    expect(contrast(file, "sidebarForeground", "sidebar")).toBeGreaterThanOrEqual(4.5);
    expect(contrast(file, "terminalForeground", "terminalBackground")).toBeGreaterThanOrEqual(4.5);
    expect(contrast(file, "messageActionForeground", "messageAction")).toBeGreaterThanOrEqual(4.5);
    expect(contrast(file, "error", "canvas")).toBeGreaterThanOrEqual(4.5);
    expect(contrast(file, "warning", "canvas")).toBeGreaterThanOrEqual(4.5);
    const error = rgb(file.colors.error);
    expect(error.r).toBeGreaterThan(error.g);
  });

  test("the name is displayName, then name, humanized and cut at 48 without splitting a character", () => {
    expect(theme({ displayName: "Shown", name: "hidden" }).name).toBe("Shown");
    expect(theme({ name: "my_dark-theme.v2" }).name).toBe("My Dark Theme V2");
    expect(theme({ name: "Kept - as is" }).name).toBe("Kept - as is");
    expect(theme({ name: `${"a".repeat(47)}👩‍👩‍👧‍👦` }).name).toBe("a".repeat(47));
    expect(theme({ displayName: " ", name: undefined }).name).toBe("VS Code theme");
  });

  test("a name T3 Code reserves gets an id T3 Code takes, and keeps its pluxy id", () => {
    const file = theme({ name: "Ocean" });
    expect(file.id).toBe("ocean-vscode");
    const r = parseTheme(file);
    expect(r.ok && r.theme.id).toBe("vscode/ocean");
    expect(theme({ name: "Reef" }).id).toBeUndefined();
  });

  test("a pluxy or T3 Code file is not taken for a VS Code theme, and stays strict JSON", () => {
    const notJson = { ok: false, error: "the file is not JSON" } as const;
    expect(parseThemeText('{ "name": "N", "appearance": "dark", "colors": { "canvas": "#000" }, }')).toEqual(
      notJson,
    );
    expect(parseThemeText('// c\n{ "theme_version": 0, "id": "me/n", "name": "N" }')).toEqual(notJson);
    expect(parseThemeText('{ "theme_version": 0, "id": "me/n", "name": "N", "tokenColors": [], }')).toEqual(
      notJson,
    );
    expect(parseThemeText('{ "version": 1, "colors": { "editor.background": "#000" }, }')).toEqual(notJson);
    const t3 = accepted('{ "name": "N", "appearance": "dark", "colors": { "canvas": "#000000" } }');
    expect(t3.theme.id).toBe("t3/n");
    expect(t3.file).toBeUndefined();
  });
});

const half = (name: string, type: "light" | "dark", background: string) =>
  converted({ name, type, colors: { "editor.background": background } });

describe("light and dark pairs", () => {
  test("names that differ only by light and dark become one theme with both", () => {
    const light = half("Reef Light", "light", "#fafafa");
    const dark = half("Reef Dark", "dark", "#111111");
    const [pair, ...rest] = pairVsCodeThemes([dark, light]);
    expect(rest).toEqual([]);
    expect(pair?.sources).toEqual([1, 0]);
    expect(pair?.file).toEqual({
      version: 1,
      name: "Reef",
      appearance: "light",
      colors: light.colors,
      variants: { dark: dark.colors },
      pluxy: { id: "vscode/reef" },
    });
    const r = parseTheme(pair?.file);
    if (!r.ok) throw new Error(r.error);
    expect(r.warnings).toEqual([]);
    expect(r.theme).toMatchObject({ id: "vscode/reef", appearance: "both" });
    expect(r.theme.t3?.variants?.dark?.canvas).toBe("#111111");
  });

  test("a theme pairs with its Light or Dark namesake, and a bracketed word leaves no empty brackets", () => {
    const [owl, ...restOwl] = pairVsCodeThemes([
      half("Night Owl", "dark", "#011627"),
      half("Night Owl Light", "light", "#fbfbfb"),
    ]);
    expect(restOwl).toEqual([]);
    expect(owl?.sources).toEqual([1, 0]);
    expect(owl?.file.name).toBe("Night Owl");
    const [sol] = pairVsCodeThemes([
      half("Solarized (light)", "light", "#fdf6e3"),
      half("Solarized (dark)", "dark", "#002b36"),
    ]);
    expect(sol?.sources).toEqual([0, 1]);
    expect(sol?.file.name).toBe("Solarized");
    expect(sol?.file.pluxy.id).toBe("vscode/solarized");
  });

  test("themes without one clear partner stay as they are, in order", () => {
    const files = [
      half("Reef", "dark", "#111111"),
      half("Reef", "light", "#fafafa"),
      half("Kelp Dark", "dark", "#111111"),
      half("Kelp Dark", "dark", "#222222"),
      half("Kelp Light", "light", "#fafafa"),
      half("Dark", "dark", "#111111"),
      half("Light", "light", "#fafafa"),
    ];
    const out = pairVsCodeThemes(files);
    expect(out.map((p) => p.sources)).toEqual([[0], [1], [4], [2], [3], [5], [6]]);
    for (const p of out) expect(p.file).toBe(files[p.sources[0] ?? -1] as VsCodeThemeFile);
  });

  test("the texts of several chosen files give the themes to store", () => {
    const vsCode = (name: string, type: string, background: string) =>
      `{ "name": "${name}", "type": "${type}", "colors": { "editor.background": "${background}", }, } // c`;
    const { themes, failures } = readThemeTexts([
      vsCode("Reef Dark", "dark", "#111111"),
      "not a theme",
      '{ "name": "Plain", "appearance": "dark", "colors": { "canvas": "#000000" } }',
      vsCode("Reef Light", "light", "#fafafa"),
      vsCode("Solo", "dark", "#000000"),
    ]);
    expect(failures).toEqual([{ source: 1, error: "the file is not JSON" }]);
    expect(themes.map((t) => [t.id, t.name, t.sources, t.warnings])).toEqual([
      ["vscode/reef", "Reef", [3, 0], []],
      ["t3/plain", "Plain", [2], []],
      ["vscode/solo", "Solo", [4], []],
    ]);
    for (const t of themes) {
      const again = accepted(JSON.stringify(t.file));
      expect(again.theme.id).toBe(t.id);
    }
  });
});

describe("a bare name beside its light and dark namesakes", () => {
  test("the two named halves pair, and the bare one stays a theme of its own", () => {
    for (const [bare, light, dark, key] of [
      ["Monokai", "Monokai Light", "Monokai Dark", "Monokai"],
      ["GitHub", "GitHub - Light", "GitHub - Dark", "GitHub"],
    ] as const) {
      const out = pairVsCodeThemes([
        half(bare, "dark", "#111111"),
        half(light, "light", "#fafafa"),
        half(dark, "dark", "#222222"),
      ]);
      expect(out.map((p) => p.sources)).toEqual([[1, 2], [0]]);
      expect(out[0]?.file.name).toBe(key);
      expect(out[0]?.file.variants?.dark?.canvas).toBe("#222222");
      expect(out[1]?.file.name).toBe(bare);
    }
  });
});
