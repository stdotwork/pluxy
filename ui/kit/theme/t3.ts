import { type TokenName, tokenValueProblem } from "./contract";

export const T3_ROLE_TO_TOKEN = {
  canvas: "color.bg",
  chrome: "color.chrome",
  toolbar: "color.toolbar",
  toolbarForeground: "color.toolbar-foreground",
  toolbarBorder: "color.toolbar-border",
  toolbarControl: "color.toolbar-control",
  toolbarControlForeground: "color.toolbar-control-foreground",
  toolbarControlHover: "color.toolbar-control-hover",
  surface: "color.surface",
  surfaceRaised: "color.surface-raised",
  surfaceOverlay: "color.overlay",
  text: "color.text",
  textMuted: "color.text-subtle",
  border: "color.border",
  input: "color.input-border",
  focus: "color.focus",
  accent: "color.accent",
  accentForeground: "color.accent-text",
  secondary: "color.secondary",
  secondaryForeground: "color.secondary-foreground",
  muted: "color.muted",
  mutedForeground: "color.text-muted",
  placeholder: "color.placeholder",
  secondaryLabel: "color.secondary-label",
  iconMuted: "color.icon-muted",
  error: "color.error",
  errorForeground: "color.danger",
  errorSurface: "color.danger-surface",
  warning: "color.warning",
  warningForeground: "color.warn",
  warningSurface: "color.warn-surface",
  update: "color.update",
  updateForeground: "color.update-foreground",
  updateSurface: "color.update-surface",
  accentSurface: "color.selected",
  accentSurfaceForeground: "color.selected-text",
  messageSurface: "color.message-surface",
  messageForeground: "color.message-foreground",
  messageAction: "color.message-action",
  messageActionForeground: "color.message-action-foreground",
  messageActionHover: "color.message-action-hover",
  codeBackground: "color.code-bg",
  codeForeground: "color.code-text",
  searchMatchBackground: "color.search-match-background",
  searchMatchForeground: "color.search-match-foreground",
  searchMatchActiveBackground: "color.search-match-active-background",
  searchMatchActiveForeground: "color.search-match-active-foreground",
  sidebar: "color.nav",
  sidebarForeground: "color.nav-text",
  sidebarMutedForeground: "color.nav-muted",
  sidebarControlSurface: "color.nav-control",
  sidebarRowHover: "color.nav-hover",
  sidebarRowActive: "color.nav-active",
  sidebarRowSelected: "color.nav-selected",
  sidebarBorder: "color.nav-border",
  terminalBackground: "color.terminal-background",
  terminalForeground: "color.terminal-foreground",
  terminalCursor: "color.terminal-cursor",
  terminalSelection: "color.terminal-selection",
  terminalScrollbar: "color.terminal-scrollbar",
  terminalScrollbarHover: "color.terminal-scrollbar-hover",
} as const satisfies Record<string, TokenName>;

export type T3ColorRole = keyof typeof T3_ROLE_TO_TOKEN;
export type T3Appearance = "light" | "dark";
export type T3RoleMap = Partial<Record<T3ColorRole, string>>;

export function isT3ColorRole(name: string): name is T3ColorRole {
  return Object.hasOwn(T3_ROLE_TO_TOKEN, name);
}

export const T3_COLOR_ROLES: readonly T3ColorRole[] = Object.keys(T3_ROLE_TO_TOKEN).filter(isT3ColorRole);

function appThemeVariables(): Readonly<Record<T3ColorRole, string>> {
  const variables: Record<T3ColorRole, string> = { ...T3_ROLE_TO_TOKEN };
  for (const role of T3_COLOR_ROLES) {
    const suffix =
      role === "terminalSelection"
        ? "terminal-selection-background"
        : role.replace(/[A-Z]/g, (c) => `-${c.toLowerCase()}`);
    variables[role] = `--app-theme-${suffix}`;
  }
  return variables;
}

export const APP_THEME_VARIABLES = appThemeVariables();

export const T3_ID_PATTERN = /^[a-z0-9][a-z0-9-]{0,47}$/;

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

export function themeIdFromName(name: string): string {
  const label = name.trim().toLowerCase();
  const normalized = label
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48);
  if (normalized || !label) return normalized || "custom-theme";

  let hash = 2_166_136_261;
  for (let index = 0; index < label.length; index += 1) {
    hash ^= label.charCodeAt(index);
    hash = Math.imul(hash, 16_777_619);
  }
  return `theme-${(hash >>> 0).toString(36)}`;
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

export function readT3Roles(field: string, raw: unknown, warnings: string[]): T3RoleMap {
  const out: T3RoleMap = {};
  if (raw === undefined) return out;
  if (!isObject(raw)) {
    warnings.push(`${field} is not an object; ignored`);
    return out;
  }
  for (const [role, value] of Object.entries(raw)) {
    if (!isT3ColorRole(role)) {
      warnings.push(`${field}: unknown role ${role}; ignored`);
      continue;
    }
    const problem = tokenValueProblem(role, value);
    if (problem) {
      warnings.push(`${field}: ${role} ${problem}; ignored`);
      continue;
    }
    out[role] = value as string;
  }
  return out;
}
