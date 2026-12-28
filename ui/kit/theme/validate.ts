import {
  APPEARANCES,
  isLayoutValue,
  isToken,
  LAYOUT,
  LAYOUT_OPTIONS,
  type Layout,
  MAX_CSS_BYTES,
  MAX_THEME_BYTES,
  type T3ThemeData,
  THEME_VERSION,
  type Theme,
  type ThemeAppearance,
  TOKENS,
  type TokenName,
  tokenValueProblem,
} from "./contract";
import { stripJsonc } from "./jsonc";
import { readT3Roles, T3_ID_PATTERN, type T3Appearance, type T3RoleMap, themeIdFromName } from "./t3";
import {
  createVividThemeColors,
  parseThemeColor,
  themeOklchToRgb,
  themeRelativeLuminance,
} from "./t3palette";
import { convertVsCodeTheme, isVsCodeThemeFile, type VsCodeThemeFile } from "./vscode";

export type ThemeResult =
  { ok: true; theme: Theme; warnings: string[]; file?: VsCodeThemeFile } | { ok: false; error: string };

const ID_PART = /^[a-z0-9-]{1,64}$/;
const PLUXY_KNOWN_FIELDS = new Set([
  "theme_version",
  "id",
  "name",
  "description",
  "appearance",
  "tokens",
  "dark",
  "layout",
  "css",
  "canvas",
  "accent",
  "colors",
  "variants",
]);

const T3_KNOWN_FIELDS = new Set([
  "version",
  "id",
  "name",
  "description",
  "appearance",
  "canvas",
  "accent",
  "colors",
  "variants",
  "collection",
  "managed",
  "syntax",
  "author",
  "source",
  "sourceLicense",
  "tokens",
  "dark",
  "layout",
  "css",
  "pluxy",
]);

const PLUXY_EXTRA_FIELDS = new Set([
  "theme_version",
  "id",
  "appearance",
  "description",
  "tokens",
  "dark",
  "layout",
  "css",
]);

const bytes = (s: string) => new TextEncoder().encode(s).length;

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

export function validId(id: unknown): id is string {
  if (typeof id !== "string") return false;
  const parts = id.split("/");
  return parts.length === 2 && parts.every((p) => ID_PART.test(p));
}

export function cssProblem(css: string): string | undefined {
  if (bytes(css) > MAX_CSS_BYTES) return `is over ${MAX_CSS_BYTES / 1024} KiB`;
  if (/@import/i.test(css)) return "uses @import, which themes may not";
  return undefined;
}

function readTokens(
  field: string,
  raw: unknown,
  warnings: string[],
  base?: Theme["tokens"],
): Theme["tokens"] {
  const out: Partial<Record<TokenName, string>> = {};
  if (raw === undefined) return out;
  if (!isObject(raw)) {
    warnings.push(`${field} is not an object; ignored`);
    return out;
  }
  for (const [name, value] of Object.entries(raw)) {
    if (!isToken(name)) {
      warnings.push(`${field}: unknown token ${name}; ignored`);
      continue;
    }
    const problem = tokenValueProblem(name, value);
    if (problem) {
      warnings.push(`${field}: ${name} ${problem}; the default is kept`);
      continue;
    }
    out[name] = value as string;
  }
  const mid = Number(out["meter.mid-below"] ?? base?.["meter.mid-below"] ?? TOKENS["meter.mid-below"].light);
  const low = Number(out["meter.low-below"] ?? base?.["meter.low-below"] ?? TOKENS["meter.low-below"].light);
  if (low > mid) {
    warnings.push(
      `${field}: meter.low-below (${low}) is above meter.mid-below (${mid}); both keep their ${base ? "base values" : "defaults"}`,
    );
    delete out["meter.mid-below"];
    delete out["meter.low-below"];
  }
  return out;
}

function readLayout(raw: unknown, warnings: string[]): Partial<Layout> {
  const out: Partial<Layout> = {};
  if (raw === undefined) return out;
  if (!isObject(raw)) {
    warnings.push("layout is not an object; ignored");
    return out;
  }
  for (const [option, value] of Object.entries(raw)) {
    if (!(LAYOUT_OPTIONS as string[]).includes(option)) {
      warnings.push(`layout: unknown option ${option}; ignored`);
      continue;
    }
    const o = option as keyof Layout;
    if (!isLayoutValue(o, value)) {
      warnings.push(`layout: ${option} has no value ${JSON.stringify(value)}; using ${LAYOUT[o][0]}`);
      continue;
    }
    (out as Record<string, string>)[o] = value;
  }
  return out;
}

function inferPluxyBaseAppearance(raw: Record<string, unknown>): T3Appearance {
  if (isObject(raw.variants)) {
    const hasLight = isObject(raw.variants.light);
    const hasDark = isObject(raw.variants.dark);
    if (hasDark && !hasLight) return "light";
    if (hasLight && !hasDark) return "dark";
  }
  const parsed =
    parseThemeColor(raw.canvas) ?? (isObject(raw.colors) ? parseThemeColor(raw.colors.canvas) : null);
  if (parsed) {
    return themeRelativeLuminance(themeOklchToRgb(parsed.color)) < 0.179 ? "dark" : "light";
  }
  return "light";
}

function readT3Data(
  raw: Record<string, unknown>,
  baseAppearance: T3Appearance,
  warnings: string[],
  allowedAppearance: ThemeAppearance,
): T3ThemeData | undefined {
  const hasAnyT3Field =
    raw.canvas !== undefined ||
    raw.accent !== undefined ||
    raw.colors !== undefined ||
    raw.variants !== undefined;
  if (!hasAnyT3Field) return undefined;

  let generated: T3RoleMap | undefined;
  if (raw.canvas !== undefined && raw.accent !== undefined) {
    const canvasParsed = parseThemeColor(raw.canvas);
    const accentParsed = parseThemeColor(raw.accent);
    if (canvasParsed && accentParsed) {
      generated = createVividThemeColors(baseAppearance, raw.canvas as string, raw.accent as string);
    } else {
      warnings.push("canvas and accent must use hex, rgb() or oklch(); generated palette skipped");
    }
  } else if (raw.canvas !== undefined || raw.accent !== undefined) {
    warnings.push(
      raw.canvas !== undefined
        ? "canvas requires accent to generate a palette; ignored"
        : "accent requires canvas to generate a palette; ignored",
    );
  }

  let colors: T3RoleMap | undefined;
  if (raw.colors !== undefined) {
    colors = readT3Roles("colors", raw.colors, warnings);
    if (isObject(raw.colors) && Object.keys(raw.colors).length === 0)
      warnings.push("colors has no roles; ignored");
  }

  const variants: Partial<Record<T3Appearance, T3RoleMap>> = {};
  if (raw.variants !== undefined) {
    if (!isObject(raw.variants)) {
      warnings.push("variants is not an object; ignored");
    } else {
      for (const [key, value] of Object.entries(raw.variants)) {
        if (key !== "light" && key !== "dark") {
          warnings.push(`variants: unknown appearance ${key}; ignored`);
          continue;
        }
        if (key === baseAppearance) {
          warnings.push(`variants: ${key} repeats the file's appearance; ignored`);
          continue;
        }
        if (allowedAppearance !== "both" && key !== allowedAppearance) {
          warnings.push(`variants.${key} is ignored in a ${allowedAppearance} theme`);
          continue;
        }
        if (!isObject(value)) {
          warnings.push(`variants.${key} is not an object; ignored`);
          continue;
        }
        variants[key] = readT3Roles(`variants.${key}`, value, warnings);
      }
    }
  }

  const data: T3ThemeData = { appearance: baseAppearance };
  if (generated) data.generated = generated;
  if (colors) data.colors = colors;
  if (Object.keys(variants).length > 0) data.variants = variants;
  return data;
}

function readSharedOptionalFields(raw: Record<string, unknown>, theme: Theme, warnings: string[]) {
  if (raw.description !== undefined) {
    if (typeof raw.description === "string" && raw.description.length <= 200)
      theme.description = raw.description;
    else warnings.push("description must be up to 200 characters; ignored");
  }
  if (raw.dark !== undefined) {
    if (theme.appearance === "light") warnings.push("dark is ignored in a light theme");
    else theme.dark = readTokens("dark", raw.dark, warnings, theme.tokens);
  }
  if (raw.css !== undefined) {
    if (typeof raw.css !== "string") warnings.push("css is not a string; ignored");
    else {
      const problem = cssProblem(raw.css);
      if (problem) warnings.push(`css ${problem}; custom CSS dropped`);
      else theme.css = raw.css;
    }
  }
}

export function parseThemeText(text: string): ThemeResult {
  if (bytes(text) > MAX_THEME_BYTES)
    return { ok: false, error: `the file is over ${MAX_THEME_BYTES / 1024} KiB` };
  let raw: unknown;
  try {
    raw = JSON.parse(text);
  } catch {
    raw = readVsCodeJsonc(text);
    if (raw === undefined) return { ok: false, error: "the file is not JSON" };
  }
  return parseTheme(raw);
}

function readVsCodeJsonc(text: string): Record<string, unknown> | undefined {
  try {
    const raw: unknown = JSON.parse(stripJsonc(text));
    return isVsCodeThemeFile(raw) && raw.theme_version === undefined ? raw : undefined;
  } catch {
    return undefined;
  }
}

function parseVsCodeTheme(raw: Record<string, unknown>): ThemeResult {
  const converted = convertVsCodeTheme(raw);
  if (!converted.ok) return converted;
  const read = parseT3Theme(converted.file);
  return read.ok ? { ...read, file: converted.file } : read;
}

export function parseTheme(raw: unknown): ThemeResult {
  if (!isObject(raw)) return { ok: false, error: "the file is not a JSON object" };
  const version = raw.theme_version;
  if (version === undefined) {
    return isVsCodeThemeFile(raw) ? parseVsCodeTheme(raw) : parseT3Theme(raw);
  }
  if (typeof version !== "number" || !Number.isInteger(version) || version < 0) {
    return { ok: false, error: "theme_version must be a whole number" };
  }
  if (version > THEME_VERSION) {
    return { ok: false, error: `theme_version ${version} is newer than this UI supports (${THEME_VERSION})` };
  }
  if (!validId(raw.id)) {
    return { ok: false, error: "id must be publisher/name, each part 1 to 64 of a-z, 0-9 and -" };
  }
  if (typeof raw.name !== "string" || raw.name.length < 1 || raw.name.length > 64) {
    return { ok: false, error: "name must be 1 to 64 characters" };
  }

  const warnings: string[] = [];
  for (const field of Object.keys(raw)) {
    if (!PLUXY_KNOWN_FIELDS.has(field)) warnings.push(`unknown field ${field}; ignored`);
  }
  let appearance: ThemeAppearance = "both";
  if (raw.appearance !== undefined) {
    if ((APPEARANCES as readonly unknown[]).includes(raw.appearance))
      appearance = raw.appearance as ThemeAppearance;
    else warnings.push(`appearance has no value ${JSON.stringify(raw.appearance)}; using both`);
  }
  const theme: Theme = {
    id: raw.id,
    name: raw.name,
    appearance,
    tokens: readTokens("tokens", raw.tokens, warnings),
    layout: readLayout(raw.layout, warnings),
  };
  readSharedOptionalFields(raw, theme, warnings);
  const baseT3Appearance: T3Appearance = appearance === "both" ? inferPluxyBaseAppearance(raw) : appearance;
  const t3 = readT3Data(raw, baseT3Appearance, warnings, appearance);
  if (t3) theme.t3 = t3;
  return { ok: true, theme, warnings };
}

function parseT3Theme(raw: Record<string, unknown>): ThemeResult {
  const name = raw.name;
  const appearanceRaw = raw.appearance;
  const hasColorsOrSeeds = isObject(raw.colors) || (raw.canvas !== undefined && raw.accent !== undefined);
  const named = typeof name === "string" && name.trim().length > 0;

  if (named && (appearanceRaw === "light" || appearanceRaw === "dark") && !hasColorsOrSeeds) {
    return { ok: false, error: "a T3 Code theme file needs a colors object, or both canvas and accent" };
  }
  if (
    typeof name !== "string" ||
    name.trim().length === 0 ||
    (appearanceRaw !== "light" && appearanceRaw !== "dark") ||
    !hasColorsOrSeeds
  ) {
    return {
      ok: false,
      error:
        "the file is not a theme file. A pluxy theme file has “theme_version”; a T3 Code theme file has “name”, “appearance” (“light” or “dark”), and “colors” or both “canvas” and “accent”; a VS Code color theme file has “colors” with names such as “editor.background”",
    };
  }
  if (name.length > 64) {
    return { ok: false, error: "name must be 1 to 64 characters" };
  }
  if (raw.version !== undefined && raw.version !== 1) {
    return { ok: false, error: `unsupported T3 Code theme version ${JSON.stringify(raw.version)}` };
  }

  const warnings: string[] = [];
  for (const field of Object.keys(raw)) {
    if (!T3_KNOWN_FIELDS.has(field)) warnings.push(`unknown field ${field}; ignored`);
  }
  const extras = readPluxyExtras(raw.pluxy, warnings);
  if (extras && "error" in extras) return { ok: false, error: extras.error };

  let slug: string;
  if (typeof raw.id === "string" && T3_ID_PATTERN.test(raw.id)) {
    slug = raw.id;
  } else {
    if (raw.id !== undefined) warnings.push("id is not a valid T3 Code theme id; derived from name");
    slug = themeIdFromName(name);
  }

  const baseAppearance: T3Appearance = appearanceRaw;
  const t3 = readT3Data(raw, baseAppearance, warnings, "both");
  const otherAppearance: T3Appearance = baseAppearance === "light" ? "dark" : "light";
  const appearance: ThemeAppearance =
    extras?.appearance ?? (t3?.variants?.[otherAppearance] ? "both" : baseAppearance);

  const own = extras?.fields ?? raw;
  const prefix = extras ? "pluxy." : "";
  const theme: Theme = {
    id: extras?.id ?? `t3/${slug}`,
    name,
    appearance,
    tokens: readTokens(`${prefix}tokens`, own.tokens, warnings),
    layout: readLayout(own.layout, warnings),
  };
  if (t3) theme.t3 = t3;
  readSharedOptionalFields(
    { description: own.description, dark: own.dark, css: raw.css ?? extras?.fields.css },
    theme,
    warnings,
  );
  return { ok: true, theme, warnings };
}

type PluxyExtrasRead =
  { error: string } | { fields: Record<string, unknown>; id?: string; appearance?: ThemeAppearance };

function readPluxyExtras(raw: unknown, warnings: string[]): PluxyExtrasRead | undefined {
  if (raw === undefined) return undefined;
  if (!isObject(raw)) {
    warnings.push("pluxy is not an object; ignored");
    return undefined;
  }
  const version = raw.theme_version;
  if (version !== undefined) {
    if (typeof version !== "number" || !Number.isInteger(version) || version < 0)
      return { error: "pluxy.theme_version must be a whole number" };
    if (version > THEME_VERSION)
      return { error: `pluxy.theme_version ${version} is newer than this UI supports (${THEME_VERSION})` };
  }
  for (const field of Object.keys(raw)) {
    if (!PLUXY_EXTRA_FIELDS.has(field)) warnings.push(`pluxy: unknown field ${field}; ignored`);
  }
  const read: { fields: Record<string, unknown>; id?: string; appearance?: ThemeAppearance } = {
    fields: raw,
  };
  if (raw.id !== undefined) {
    if (validId(raw.id)) read.id = raw.id;
    else warnings.push("pluxy.id is not publisher/name; the T3 Code id is used");
  }
  if (raw.appearance !== undefined) {
    if ((APPEARANCES as readonly unknown[]).includes(raw.appearance))
      read.appearance = raw.appearance as ThemeAppearance;
    else warnings.push(`pluxy.appearance has no value ${JSON.stringify(raw.appearance)}; ignored`);
  }
  return read;
}
