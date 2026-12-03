// Ported from T3 Code (https://github.com/pingdotgg/t3code),
// apps/web/src/vscodeThemeImport.ts at commit 9ba28790648466118cb9039516172d8586232f15
// (MIT License, Copyright (c) 2026 T3 Tools Inc.).

import { T3_RESERVED_IDS, type T3Appearance, type T3ColorRole, type T3RoleMap, themeIdFromName } from "./t3";
import {
  createVividThemeColors,
  linearChannelToSrgb,
  readableThemeColorOn,
  srgbChannelToLinear,
  themeColorToHex,
  themeContrastRatio,
  themeRelativeLuminance,
} from "./t3palette";

type Rgb = { r: number; g: number; b: number };
type Rgba = Rgb & { a: number };

export type VsCodeThemeFile = {
  version: 1;
  id?: string;
  name: string;
  appearance: T3Appearance;
  colors: T3RoleMap;
  variants?: Partial<Record<T3Appearance, T3RoleMap>>;
  pluxy: { id: string };
};

export type VsCodeConversion = { ok: true; file: VsCodeThemeFile } | { ok: false; error: string };

export type PairedVsCodeTheme = { file: VsCodeThemeFile; sources: number[] };

const NAME_MAX = 48;
const FALLBACK_NAME = "VS Code theme";
const STANDARD_ACCENT: Record<T3Appearance, string> = { light: "#1b4ed8", dark: "#346bf1" };
const STANDARD_INPUT: Record<T3Appearance, string> = { light: "#d4d4d8", dark: "#1e1e1e" };

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function isVsCodeThemeFile(value: unknown): value is Record<string, unknown> {
  if (!isRecord(value)) return false;
  if (value.version === 1) return false;
  const hasWorkbenchColors =
    isRecord(value.colors) && Object.keys(value.colors).some((key) => key.includes("."));
  return hasWorkbenchColors || Array.isArray(value.tokenColors);
}

const unit = (value: number) => Math.max(0, Math.min(1, value));

const cssFraction = (part: string) =>
  part.endsWith("%") ? Number.parseFloat(part) / 100 : Number.parseFloat(part);

function parseColorFunction(value: string): Rgba | null {
  const match = /^color\(\s*(display-p3|srgb)\s+([^)]+)\)$/i.exec(value);
  if (!match) return null;
  const space = (match[1] ?? "").toLowerCase();
  const [channelPart = "", alphaPart] = (match[2] ?? "").split("/");
  const [red, green, blue, ...rest] = channelPart.trim().split(/\s+/).map(cssFraction);
  if (red === undefined || green === undefined || blue === undefined || rest.length > 0) return null;
  const alpha = alphaPart === undefined ? 1 : cssFraction(alphaPart.trim());
  if (![red, green, blue, alpha].every(Number.isFinite)) return null;
  if (space === "srgb") return { r: red * 255, g: green * 255, b: blue * 255, a: unit(alpha) };

  const r = srgbChannelToLinear(red * 255);
  const g = srgbChannelToLinear(green * 255);
  const b = srgbChannelToLinear(blue * 255);
  return {
    r: linearChannelToSrgb(1.2249401762805 * r - 0.2249401762805 * g, false),
    g: linearChannelToSrgb(-0.042056961239 * r + 1.042056961239 * g, false),
    b: linearChannelToSrgb(-0.0196375547643 * r - 0.0786360655012 * g + 1.0982736202656 * b, false),
    a: unit(alpha),
  };
}

function parseVsCodeColor(value: unknown): Rgba | null {
  if (typeof value !== "string") return null;
  const trimmed = value.trim();
  if (trimmed.startsWith("color(")) return parseColorFunction(trimmed);
  const hex = trimmed.replace(/^#/, "");
  if (!/^(?:[0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$/i.test(hex)) return null;
  const long = hex.length <= 4 ? [...hex].map((digit) => digit + digit).join("") : hex;
  const channel = (at: number) => Number.parseInt(long.slice(at, at + 2), 16);
  return { r: channel(0), g: channel(2), b: channel(4), a: long.length === 8 ? channel(6) / 255 : 1 };
}

function toHex(color: Rgb): string {
  const channel = (value: number) =>
    Math.max(0, Math.min(255, Math.round(value)))
      .toString(16)
      .padStart(2, "0");
  return `#${channel(color.r)}${channel(color.g)}${channel(color.b)}`;
}

function flattenOver(color: Rgba, base: Rgb): string {
  if (color.a >= 1) return toHex(color);
  return toHex({
    r: color.r * color.a + base.r * (1 - color.a),
    g: color.g * color.a + base.g * (1 - color.a),
    b: color.b * color.a + base.b * (1 - color.a),
  });
}

function hexToRgb(value: string): Rgb {
  return parseVsCodeColor(themeColorToHex(value) ?? value) ?? { r: 0, g: 0, b: 0 };
}

const contrast = (first: string, second: string) => themeContrastRatio(hexToRgb(first), hexToRgb(second));
const standsApart = (first: string, second: string) => contrast(first, second) >= 1.1;
const isDark = (color: Rgb) => themeRelativeLuminance(color) < 0.179;

function resolveAppearance(value: Record<string, unknown>, background: Rgb): T3Appearance {
  const type = typeof value.type === "string" ? value.type.toLowerCase() : null;
  if (type === "light" || type === "hc-light") return "light";
  if (type === "dark" || type === "hc-black") return "dark";
  return isDark(background) ? "dark" : "light";
}

function humanizeThemeName(raw: string): string {
  const trimmed = raw.trim();
  if (/\s/.test(trimmed) || !/[-_.]/.test(trimmed)) return trimmed;
  return trimmed
    .split(/[-_.]+/)
    .filter(Boolean)
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(" ");
}

const graphemes = new Intl.Segmenter(undefined, { granularity: "grapheme" });

function truncateThemeName(value: string): string {
  let end = 0;
  for (const { index, segment } of graphemes.segment(value)) {
    if (index + segment.length > NAME_MAX) return value.slice(0, end);
    end = index + segment.length;
  }
  return value;
}

function resolveName(value: Record<string, unknown>): string {
  for (const candidate of [value.displayName, value.name]) {
    if (typeof candidate !== "string") continue;
    const name = truncateThemeName(humanizeThemeName(candidate)).trim();
    if (name.length > 0) return name;
  }
  return FALLBACK_NAME;
}

function themeFile(
  name: string,
  appearance: T3Appearance,
  colors: T3RoleMap,
  variants?: VsCodeThemeFile["variants"],
): VsCodeThemeFile {
  const slug = themeIdFromName(name);
  return {
    version: 1,
    ...(T3_RESERVED_IDS.has(slug) ? { id: `${slug}-vscode` } : {}),
    name,
    appearance,
    colors,
    ...(variants ? { variants } : {}),
    pluxy: { id: `vscode/${slug}` },
  };
}

export function convertVsCodeTheme(value: Record<string, unknown>): VsCodeConversion {
  const colors = isRecord(value.colors) ? value.colors : {};

  const pick = (...keys: string[]): Rgba | null => {
    for (const key of keys) {
      const parsed = parseVsCodeColor(colors[key]);
      if (parsed) return parsed;
    }
    return null;
  };
  const solidOver = (base: Rgb, ...keys: string[]): string | null => {
    const parsed = pick(...keys);
    return parsed ? flattenOver(parsed, base) : null;
  };

  const backgroundColor = pick("editor.background", "editorPane.background");
  if (!backgroundColor) {
    return {
      ok: false,
      error:
        "this VS Code theme has no “editor.background” color to build its colors from. Add one under “colors” and add the theme again",
    };
  }
  const background = { r: backgroundColor.r, g: backgroundColor.g, b: backgroundColor.b };
  const appearance = resolveAppearance(value, background);
  const backgroundHex = toHex(background);
  const raisedHex = solidOver(background, "editorWidget.background", "dropdown.background");
  const showsOnSurfaces = (candidate: string) =>
    standsApart(candidate, backgroundHex) && (raisedHex === null || standsApart(candidate, raisedHex));

  let accent: { color: Rgba; hex: string } | undefined;
  for (const key of [
    "focusBorder",
    "button.background",
    "textLink.foreground",
    "activityBarBadge.background",
    "progressBar.background",
    "badge.background",
  ]) {
    const color = pick(key);
    if (!color) continue;
    const hex = flattenOver(color, background);
    if (!showsOnSurfaces(hex)) continue;
    accent = { color, hex };
    break;
  }
  if (!accent) {
    const standard = STANDARD_ACCENT[appearance];
    const hex = [standard, "#ffffff", "#000000"].find(showsOnSurfaces) ?? standard;
    accent = { color: { ...hexToRgb(hex), a: 1 }, hex };
  }
  const accentHex = accent.hex;

  const derived = createVividThemeColors(
    appearance,
    backgroundHex,
    flattenOver({ ...accent.color, a: 0.2 }, background),
  );
  const sidebarHex = solidOver(background, "sideBar.background", "activityBar.background") ?? derived.sidebar;
  const sidebar = hexToRgb(sidebarHex);
  const terminalHex =
    solidOver(background, "terminal.background", "panel.background") ?? derived.terminalBackground;
  const terminal = hexToRgb(terminalHex);

  const readableOn = (surface: string, fallback: string, ...keys: string[]): string => {
    const isReadable = (candidate: string) => contrast(candidate, surface) >= 4.5;
    const specified = solidOver(hexToRgb(surface), ...keys);
    if (specified && isReadable(specified)) return specified;
    if (isReadable(fallback)) return fallback;
    return isDark(hexToRgb(surface)) ? "#ffffff" : "#000000";
  };
  const readableStatus = (fallback: string, ...keys: string[]): string => {
    const specified = solidOver(background, ...keys);
    const base = specified && standsApart(specified, backgroundHex) ? specified : fallback;
    return readableThemeColorOn(base, backgroundHex, 4.5);
  };

  const surfaceRaisedHex = raisedHex ?? derived.surfaceRaised;
  const buttonHex = solidOver(background, "button.background");
  const actionHex =
    buttonHex && standsApart(buttonHex, backgroundHex) && standsApart(buttonHex, surfaceRaisedHex)
      ? buttonHex
      : accentHex;
  const showsAsInput = (candidate: string) =>
    standsApart(candidate, backgroundHex) && standsApart(candidate, actionHex);
  const inputHex =
    [solidOver(background, "input.background"), solidOver(background, "input.border")].find(
      (candidate) => candidate !== null && showsAsInput(candidate),
    ) ??
    [derived.input, derived.surfaceRaised, STANDARD_INPUT[appearance], "#000000", "#ffffff", "#808080"].find(
      showsAsInput,
    ) ??
    "#808080";
  const searchMatchBackground =
    solidOver(background, "editor.findMatchHighlightBackground") ?? derived.searchMatchBackground;
  const searchMatchActiveBackground =
    solidOver(background, "editor.findMatchBackground") ?? derived.searchMatchActiveBackground;

  const mapped: Partial<Record<T3ColorRole, string>> = {
    canvas: backgroundHex,
    text: readableOn(backgroundHex, derived.text, "editor.foreground", "foreground"),
    textMuted: readableOn(backgroundHex, derived.textMuted, "descriptionForeground", "disabledForeground"),
    surface: solidOver(background, "editorWidget.background") ?? derived.surface,
    surfaceRaised: surfaceRaisedHex,
    surfaceOverlay:
      solidOver(background, "menu.background", "quickInput.background", "dropdown.background") ??
      derived.surfaceOverlay,
    border: solidOver(background, "panel.border", "editorGroup.border", "contrastBorder") ?? derived.border,
    input: inputHex,
    placeholder: readableOn(surfaceRaisedHex, derived.placeholder, "input.placeholderForeground"),
    error: readableStatus(derived.error, "editorError.foreground", "errorForeground"),
    warning: readableStatus(derived.warning, "editorWarning.foreground"),
    accentSurface:
      solidOver(background, "list.activeSelectionBackground", "list.hoverBackground") ??
      derived.accentSurface,
    codeBackground: solidOver(background, "textCodeBlock.background") ?? derived.codeBackground,
    searchMatchBackground,
    searchMatchForeground: readableOn(
      searchMatchBackground,
      derived.searchMatchForeground,
      "editor.findMatchHighlightForeground",
      "editor.foreground",
      "foreground",
    ),
    searchMatchActiveBackground,
    searchMatchActiveForeground: readableOn(
      searchMatchActiveBackground,
      derived.searchMatchActiveForeground,
      "editor.findMatchForeground",
      "editor.foreground",
      "foreground",
    ),
    sidebar: sidebarHex,
    sidebarForeground: readableOn(sidebarHex, derived.sidebarForeground, "sideBar.foreground"),
    sidebarBorder: solidOver(sidebar, "sideBar.border") ?? derived.sidebarBorder,
    sidebarRowHover: solidOver(sidebar, "list.hoverBackground") ?? derived.sidebarRowHover,
    sidebarRowActive:
      solidOver(sidebar, "list.inactiveSelectionBackground", "list.hoverBackground") ??
      derived.sidebarRowActive,
    sidebarRowSelected: solidOver(sidebar, "list.activeSelectionBackground") ?? derived.sidebarRowSelected,
    terminalBackground: terminalHex,
    terminalForeground: readableOn(terminalHex, derived.terminalForeground, "terminal.foreground"),
    terminalCursor:
      solidOver(terminal, "terminalCursor.foreground", "editorCursor.foreground") ?? derived.terminalCursor,
    terminalSelection:
      solidOver(terminal, "terminal.selectionBackground", "editor.selectionBackground") ??
      derived.terminalSelection,
    terminalScrollbar: solidOver(terminal, "scrollbarSlider.background") ?? derived.terminalScrollbar,
    accent: accentHex,
    focus: accentHex,
    messageAction: actionHex,
    messageActionForeground: readableOn(actionHex, derived.messageActionForeground, "button.foreground"),
    accentForeground: readableOn(accentHex, derived.accentForeground, "button.foreground"),
  };

  return { ok: true, file: themeFile(resolveName(value), appearance, { ...derived, ...mapped }) };
}

const withoutAppearanceWord = (name: string) =>
  name
    .replace(/\b(?:light|dark)\b/gi, " ")
    .replace(/[([{]\s*[)\]}]/g, " ")
    .replace(/\s+/g, " ")
    .replace(/^[\s\-–—:·|]+|[\s\-–—:·|]+$/g, "")
    .trim();

type PairEntry = { file: VsCodeThemeFile; source: number; bare: boolean };

function sidePick(entries: readonly PairEntry[]): PairEntry | undefined {
  const named = entries.filter((e) => !e.bare);
  const pool = named.length > 0 ? named : entries;
  return pool.length === 1 ? pool[0] : undefined;
}

export function pairVsCodeThemes(files: readonly VsCodeThemeFile[]): PairedVsCodeTheme[] {
  const groups = new Map<string, Record<T3Appearance, PairEntry[]> & { order: number }>();
  const out: Array<PairedVsCodeTheme & { order: number }> = [];
  const alone = ({ file, source }: PairEntry, order: number) => out.push({ file, sources: [source], order });
  const named = new Set(
    files.flatMap((file) => {
      const key = withoutAppearanceWord(file.name);
      return key !== file.name ? [key] : [];
    }),
  );

  files.forEach((file, source) => {
    const key = withoutAppearanceWord(file.name);
    const entry = { file, source, bare: key === file.name };
    if (file.variants || !named.has(key) || !/[a-z0-9]/i.test(key)) {
      alone(entry, source);
      return;
    }
    const group = groups.get(key) ?? { light: [], dark: [], order: source };
    group[file.appearance].push(entry);
    groups.set(key, group);
  });

  for (const [key, group] of groups) {
    const light = sidePick(group.light);
    const dark = sidePick(group.dark);
    const paired = light && dark && (!light.bare || !dark.bare) ? [light, dark] : [];
    if (light && dark && paired.length > 0) {
      out.push({
        file: themeFile(key, "light", light.file.colors, { dark: dark.file.colors }),
        sources: [light.source, dark.source],
        order: group.order,
      });
    }
    for (const entry of [...group.light, ...group.dark])
      if (!paired.includes(entry)) alone(entry, group.order);
  }

  return out.sort((a, b) => a.order - b.order).map(({ file, sources }) => ({ file, sources }));
}
