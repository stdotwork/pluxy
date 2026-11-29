import {
  type Layout,
  THEME_VERSION,
  type Theme,
  type ThemeAppearance,
  type TokenName,
  tokenProperty,
} from "./contract";
import { DEFAULT_CHOICES, resolve } from "./engine";
import { literalColourText } from "./literal";
import { T3_COLOR_ROLES, T3_ROLE_TO_TOKEN, type T3Appearance, type T3RoleMap, themeIdFromName } from "./t3";

export const T3_FILE_VERSION = 1;
export const T3_NAME_MAX = 48;
export const T3_CSS_MAX = 100_000;

export const T3_RESERVED_IDS: ReadonlySet<string> = new Set([
  "system",
  "light",
  "dark",
  "t3-chat",
  "grove",
  "ocean",
  "ember",
  "iris",
  "t3-chat-dark",
  "t3-grove",
  "t3-ocean",
  "t3-ember",
  "t3-iris",
]);

export interface PluxyExtras {
  theme_version: number;
  id: string;
  appearance: ThemeAppearance;
  description?: string;
  tokens?: Partial<Record<TokenName, string>>;
  dark?: Partial<Record<TokenName, string>>;
  layout?: Partial<Layout>;
  css?: string;
}

export interface ExportedTheme {
  version: typeof T3_FILE_VERSION;
  id: string;
  name: string;
  appearance: T3Appearance;
  colors: T3RoleMap;
  variants?: Partial<Record<T3Appearance, T3RoleMap>>;
  css?: string;
  pluxy: PluxyExtras;
}

export function roleColours(theme: Theme, appearance: T3Appearance): T3RoleMap {
  const resolved = resolve(
    theme,
    { ...DEFAULT_CHOICES, appearance },
    { systemDark: appearance === "dark", reducedMotion: false },
  );
  const byProperty = new Map<string, string>(
    Object.entries(resolved.tokens).map(([name, value]) => [tokenProperty(name), value]),
  );
  const lookup = (property: string) => byProperty.get(property) ?? resolved.variables[property];
  const colors: T3RoleMap = {};
  for (const role of T3_COLOR_ROLES) {
    const value = literalColourText(resolved.tokens[T3_ROLE_TO_TOKEN[role]], lookup);
    if (value !== undefined) colors[role] = value;
  }
  return colors;
}

export function t3IdFor(themeId: string): string {
  const slug = themeIdFromName(themeId.slice(themeId.lastIndexOf("/") + 1));
  return T3_RESERVED_IDS.has(slug) ? `pluxy-${slug}`.slice(0, T3_NAME_MAX) : slug;
}

function baseAppearance(theme: Theme): T3Appearance {
  if (theme.appearance !== "both") return theme.appearance;
  return theme.t3?.appearance ?? "light";
}

const filled = <T extends object>(o: T | undefined): o is T => o !== undefined && Object.keys(o).length > 0;

export function exportTheme(theme: Theme): ExportedTheme {
  const appearance = baseAppearance(theme);
  const other: T3Appearance = appearance === "light" ? "dark" : "light";
  const css = theme.css;
  const cssFits = css !== undefined && css.length <= T3_CSS_MAX;
  const pluxy: PluxyExtras = { theme_version: THEME_VERSION, id: theme.id, appearance: theme.appearance };
  if (theme.description !== undefined) pluxy.description = theme.description;
  if (filled(theme.tokens)) pluxy.tokens = theme.tokens;
  if (filled(theme.dark)) pluxy.dark = theme.dark;
  if (filled(theme.layout)) pluxy.layout = theme.layout;
  if (css !== undefined && !cssFits) pluxy.css = css;
  return {
    version: T3_FILE_VERSION,
    id: t3IdFor(theme.id),
    name: theme.name.trim().slice(0, T3_NAME_MAX).trim() || t3IdFor(theme.id),
    appearance,
    colors: roleColours(theme, appearance),
    ...(theme.appearance === "both" ? { variants: { [other]: roleColours(theme, other) } } : {}),
    ...(cssFits ? { css } : {}),
    pluxy,
  };
}

export function exportThemeText(theme: Theme): string {
  return `${JSON.stringify(exportTheme(theme), null, 2)}\n`;
}
