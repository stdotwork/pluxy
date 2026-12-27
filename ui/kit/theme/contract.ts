import type { T3Appearance, T3RoleMap } from "./t3";

export const THEME_VERSION = 0;

export const MAX_THEME_BYTES = 256 * 1024;
export const MAX_CSS_BYTES = 128 * 1024;

export interface TokenDef {
  light: string;
  dark?: string;
}

const TOP_TIER = {
  fg: {
    light: "color-mix(in srgb, var(--px-tier-hue) 72%, var(--px-color-text))",
    dark: "color-mix(in srgb, var(--px-tier-hue) 44%, var(--px-color-text))",
  },
  bg: {
    light:
      "linear-gradient(120deg, color-mix(in srgb, var(--px-tier-hue) 24%, transparent), color-mix(in srgb, var(--px-tier-hue-2) 20%, transparent))",
    dark: "linear-gradient(120deg, color-mix(in srgb, var(--px-tier-hue) 38%, transparent), color-mix(in srgb, var(--px-tier-hue-2) 30%, transparent))",
  },
  border: { light: "color-mix(in srgb, var(--px-tier-hue) 55%, transparent)" },
  weight: { light: "600" },
  ornament: {
    light:
      "linear-gradient(120deg, var(--px-tier-hue), color-mix(in srgb, var(--px-tier-hue) 30%, white) 45%, var(--px-tier-hue-2))",
    dark: "linear-gradient(120deg, var(--px-tier-hue), color-mix(in srgb, var(--px-tier-hue) 30%, white) 45%, var(--px-tier-hue-2))",
  },
  sheen: {
    light: "color-mix(in srgb, white 75%, transparent)",
    dark: "color-mix(in srgb, white 30%, transparent)",
  },
} as const satisfies Record<string, TokenDef>;

const TOP_TIER_200 = {
  fg: {
    light: "color-mix(in srgb, var(--px-tier-hue) 66%, var(--px-color-text))",
    dark: "color-mix(in srgb, var(--px-tier-hue) 44%, var(--px-color-text))",
  },
  bg: {
    light:
      "linear-gradient(135deg, color-mix(in srgb, var(--px-tier-hue) 19%, transparent), color-mix(in srgb, var(--px-tier-hue) 7%, transparent))",
    dark: "linear-gradient(135deg, color-mix(in srgb, var(--px-tier-hue) 30%, transparent), color-mix(in srgb, var(--px-tier-hue) 11%, transparent))",
  },
  border: { light: "color-mix(in srgb, var(--px-tier-hue) 44%, transparent)" },
  weight: { light: "600" },
  ornament: {
    light:
      "linear-gradient(120deg, var(--px-tier-hue), color-mix(in srgb, var(--px-tier-hue) 45%, white) 50%, var(--px-tier-hue))",
    dark: "linear-gradient(120deg, var(--px-tier-hue), color-mix(in srgb, var(--px-tier-hue) 55%, white) 50%, var(--px-tier-hue))",
  },
  sheen: {
    light: "color-mix(in srgb, white 60%, transparent)",
    dark: "color-mix(in srgb, white 24%, transparent)",
  },
} as const satisfies Record<string, TokenDef>;

const TOP_TIER_API = {
  fg: {
    light: "color-mix(in srgb, var(--px-tier-hue) 58%, var(--px-color-text))",
    dark: "color-mix(in srgb, var(--px-tier-hue) 44%, var(--px-color-text))",
  },
  bg: {
    light:
      "linear-gradient(135deg, color-mix(in srgb, var(--px-color-ok) 13%, transparent), color-mix(in srgb, var(--px-tier-hue) 11%, transparent))",
    dark: "linear-gradient(135deg, color-mix(in srgb, var(--px-color-ok) 20%, transparent), color-mix(in srgb, var(--px-tier-hue) 16%, transparent))",
  },
  border: { light: "color-mix(in srgb, var(--px-tier-hue) 40%, transparent)" },
  weight: { light: "600" },
  ornament: {
    light:
      "linear-gradient(120deg, var(--px-tier-hue), color-mix(in srgb, var(--px-color-ok) 70%, white) 50%, var(--px-tier-hue))",
    dark: "linear-gradient(120deg, var(--px-tier-hue), color-mix(in srgb, var(--px-color-ok) 70%, white) 50%, var(--px-tier-hue))",
  },
  sheen: {
    light: "color-mix(in srgb, white 55%, transparent)",
    dark: "color-mix(in srgb, white 22%, transparent)",
  },
} as const satisfies Record<string, TokenDef>;

export const TIER_LOOKS = ["accent", "metal", "ink"] as const;
export type TierLook = (typeof TIER_LOOKS)[number];

export function isTierLook(value: unknown): value is TierLook {
  return (TIER_LOOKS as readonly unknown[]).includes(value);
}

const TIER_PARTS = ["fg", "bg", "border", "weight", "ornament", "sheen"] as const;
type TierPart = (typeof TIER_PARTS)[number];
type TierSteps = "500" | "200" | "api" | "100" | "80" | "50" | "30" | "20" | "10" | "3" | "free";
type TierTokenName = `tier.${TierSteps}.${TierPart}`;
type LookStep = Partial<Record<TierPart, TokenDef>>;

const metal = (hue: string, darkHue: string) => ({ hue, darkHue });
const GOLD = metal("#b8860b", "#e8c25a");
const SILVER = metal("#7d8796", "#b9c2cf");
const BRONZE = metal("#a0612f", "#d0915e");
const CHAMPAGNE = metal("#c4a24a", "#f0d98a");
const ROSE = metal("#b4637a", "#e892a6");

const mix = (colour: string, share: number, base = "transparent") =>
  `color-mix(in srgb, ${colour} ${share}%, ${base})`;

const metalTier = (
  m: { hue: string; darkHue: string },
  fill: number,
  line: number,
  shine: number,
): LookStep => ({
  fg: {
    light: mix(m.hue, 48, "var(--px-color-text)"),
    dark: mix(m.darkHue, 78, "var(--px-color-text)"),
  },
  bg: {
    light: `linear-gradient(135deg, ${mix(m.hue, fill)}, ${mix(m.hue, Math.round(fill * 0.4))})`,
    dark: `linear-gradient(135deg, ${mix(m.darkHue, fill + 4)}, ${mix(m.darkHue, Math.round(fill * 0.4) + 2)})`,
  },
  border: { light: mix(m.hue, line), dark: mix(m.darkHue, line - 5) },
  weight: { light: "600" },
  ornament: {
    light: `linear-gradient(120deg, ${m.hue}, ${mix(m.hue, 100 - shine, "white")} 50%, ${m.hue})`,
    dark: `linear-gradient(120deg, ${m.darkHue}, ${mix(m.darkHue, 100 - shine + 5, "white")} 50%, ${m.darkHue})`,
  },
  sheen: { light: mix("white", 75), dark: mix("white", 40) },
});

const metalTop = metalTier(GOLD, 26, 60, 65);
const metalSecond = metalTier(CHAMPAGNE, 20, 50, 50);
const metalApi = metalTier(ROSE, 18, 46, 55);

const METAL: Record<TierSteps, LookStep> = {
  "500": metalTop,
  "200": metalSecond,
  api: metalApi,
  "100": {
    fg: {
      light: mix(SILVER.hue, 50, "var(--px-color-text)"),
      dark: mix(SILVER.darkHue, 80, "var(--px-color-text)"),
    },
    bg: {
      light: `linear-gradient(135deg, ${mix(SILVER.hue, 24)}, ${mix(SILVER.hue, 8)})`,
      dark: `linear-gradient(135deg, ${mix(SILVER.darkHue, 26)}, ${mix(SILVER.darkHue, 10)})`,
    },
    border: { light: mix(SILVER.hue, 55), dark: mix(SILVER.darkHue, 45) },
    weight: { light: "600" },
    ornament: {
      light: `linear-gradient(120deg, ${SILVER.hue}, ${mix(SILVER.hue, 30, "white")} 50%, ${SILVER.hue})`,
      dark: `linear-gradient(120deg, ${SILVER.darkHue}, ${mix(SILVER.darkHue, 40, "white")} 50%, ${SILVER.darkHue})`,
    },
    sheen: { light: "transparent" },
  },
  "80": {
    fg: {
      light: mix(SILVER.hue, 60, "var(--px-color-text)"),
      dark: mix(SILVER.darkHue, 70, "var(--px-color-text)"),
    },
    bg: { light: mix(SILVER.hue, 14), dark: mix(SILVER.darkHue, 16) },
    border: { light: mix(SILVER.hue, 40), dark: mix(SILVER.darkHue, 32) },
    weight: { light: "500" },
    ornament: { light: "none" },
    sheen: { light: "transparent" },
  },
  "50": {
    fg: {
      light: mix(BRONZE.hue, 62, "var(--px-color-text)"),
      dark: mix(BRONZE.darkHue, 72, "var(--px-color-text)"),
    },
    bg: { light: mix(BRONZE.hue, 14), dark: mix(BRONZE.darkHue, 18) },
    border: { light: mix(BRONZE.hue, 40), dark: mix(BRONZE.darkHue, 34) },
    weight: { light: "500" },
    ornament: { light: "none" },
    sheen: { light: "transparent" },
  },
  "30": {
    fg: {
      light: mix(BRONZE.hue, 48, "var(--px-color-text)"),
      dark: mix(BRONZE.darkHue, 56, "var(--px-color-text)"),
    },
    bg: { light: mix(BRONZE.hue, 9), dark: mix(BRONZE.darkHue, 12) },
    border: { light: "transparent" },
    weight: { light: "500" },
    ornament: { light: "none" },
    sheen: { light: "transparent" },
  },
  "20": {
    fg: {
      light: mix(BRONZE.hue, 30, "var(--px-color-text)"),
      dark: mix(BRONZE.darkHue, 36, "var(--px-color-text)"),
    },
    bg: { light: mix(BRONZE.hue, 5), dark: mix(BRONZE.darkHue, 8) },
    border: { light: "transparent" },
    weight: { light: "500" },
    ornament: { light: "none" },
    sheen: { light: "transparent" },
  },
  "10": {
    fg: { light: mix("var(--px-color-text-muted)", 45, "var(--px-color-text)") },
    bg: { light: "transparent" },
    border: { light: mix("var(--px-color-text)", 16) },
    weight: { light: "500" },
    ornament: { light: "none" },
    sheen: { light: "transparent" },
  },
  "3": {
    fg: { light: "var(--px-color-text-muted)" },
    bg: { light: "transparent" },
    border: { light: mix("var(--px-color-text)", 10) },
    weight: { light: "500" },
    ornament: { light: "none" },
    sheen: { light: "transparent" },
  },
  free: {
    fg: { light: "var(--px-color-text-muted)" },
    bg: { light: "transparent" },
    border: { light: "transparent" },
    weight: { light: "500" },
    ornament: { light: "none" },
    sheen: { light: "transparent" },
  },
};

const inkStep = (fill: number, line: number, text: string, weight = "500"): LookStep => ({
  fg: { light: text },
  bg: { light: fill === 0 ? "transparent" : mix("var(--px-color-text)", fill) },
  border: { light: line === 0 ? "transparent" : mix("var(--px-color-text)", line) },
  weight: { light: weight },
  ornament: { light: "none" },
  sheen: { light: "transparent" },
});

const inkTop: LookStep = {
  fg: { light: "var(--px-color-bg)" },
  bg: { light: "var(--px-color-text)" },
  border: { light: "var(--px-color-text)" },
  weight: { light: "600" },
  ornament: { light: "none" },
  sheen: { light: mix("var(--px-color-bg)", 45), dark: mix("var(--px-color-bg)", 35) },
};

const inkSecond: LookStep = {
  fg: { light: "var(--px-color-bg)" },
  bg: { light: mix("var(--px-color-text)", 88, "var(--px-color-bg)") },
  border: { light: mix("var(--px-color-text)", 88, "var(--px-color-bg)") },
  weight: { light: "600" },
  ornament: { light: "none" },
  sheen: { light: mix("var(--px-color-bg)", 35), dark: mix("var(--px-color-bg)", 28) },
};

const inkApi: LookStep = {
  fg: { light: "var(--px-color-text)" },
  bg: { light: mix("var(--px-color-text)", 8) },
  border: { light: "var(--px-color-text)" },
  weight: { light: "600" },
  ornament: { light: "none" },
  sheen: { light: mix("var(--px-color-text)", 18), dark: mix("var(--px-color-text)", 14) },
};

const INK: Record<TierSteps, LookStep> = {
  "500": inkTop,
  "200": inkSecond,
  api: inkApi,
  "100": {
    fg: { light: "var(--px-color-bg)" },
    bg: { light: mix("var(--px-color-text)", 72, "var(--px-color-bg)") },
    border: { light: "transparent" },
    weight: { light: "600" },
    ornament: { light: "none" },
    sheen: { light: "transparent" },
  },
  "80": inkStep(18, 34, "var(--px-color-text)", "600"),
  "50": inkStep(12, 24, "var(--px-color-text)"),
  "30": inkStep(9, 0, "var(--px-color-text)"),
  "20": inkStep(6, 0, mix("var(--px-color-text-muted)", 30, "var(--px-color-text)")),
  "10": inkStep(0, 18, mix("var(--px-color-text-muted)", 45, "var(--px-color-text)")),
  "3": inkStep(0, 10, "var(--px-color-text-muted)"),
  free: inkStep(0, 0, "var(--px-color-text-muted)"),
};

function lookTokens(look: Record<TierSteps, LookStep>): Partial<Record<TokenName, TokenDef>> {
  const out: Partial<Record<TokenName, TokenDef>> = {};
  for (const [step, parts] of Object.entries(look) as [TierSteps, LookStep][]) {
    for (const [part, def] of Object.entries(parts) as [TierPart, TokenDef][]) {
      const name: TierTokenName = `tier.${step}.${part}`;
      if (isToken(name)) out[name] = def;
    }
  }
  return out;
}

export const TOKENS = {
  "color.bg": { light: "#f9f9fa", dark: "#0f0f12" },
  "color.chrome": {
    light: "color-mix(in srgb, var(--px-color-bg) 96.5%, black)",
    dark: "color-mix(in srgb, var(--px-color-bg) 53%, black)",
  },
  "color.surface": { light: "#ffffff", dark: "#17171b" },
  "color.surface-raised": { light: "#f4f4f5", dark: "#212126" },
  "color.text": { light: "#18181b", dark: "#f5f5f5" },
  "color.text-muted": { light: "#65656f", dark: "#a1a1aa" },
  "color.secondary-label": { light: "var(--px-color-text-muted)" },
  "color.border": { light: "#e4e4e7", dark: "rgb(255 255 255 / 0.08)" },
  "color.accent": { light: "#2558e8", dark: "#4f7bff" },
  "color.accent-text": { light: "#ffffff", dark: "#0a0d1a" },
  "color.brand-ink": { light: "#111010", dark: "#f2ead8" },
  "color.brand-accent": { light: "#b88422", dark: "#e2a83b" },
  "color.message-action": {
    light: "var(--px-color-accent)",
    dark: "color-mix(in srgb, var(--px-color-accent) 85%, black)",
  },
  "color.message-action-foreground": { light: "var(--px-color-accent-text)", dark: "#ffffff" },
  "color.message-action-hover": { light: "color-mix(in srgb, var(--px-color-message-action) 88%, black)" },
  "color.ok": { light: "#15803d", dark: "#4ade80" },
  "color.warn": { light: "#b45309", dark: "#fbbf24" },
  "color.danger": { light: "#c42b31", dark: "#ff7a7e" },
  "color.success": { light: "#14923f", dark: "#2fbf6a" },
  "color.success-surface": {
    light: "color-mix(in srgb, var(--px-color-success) 8%, var(--px-color-bg))",
    dark: "color-mix(in srgb, var(--px-color-success) 16%, var(--px-color-bg))",
  },
  "color.warning": { light: "#c26a06", dark: "#f5b42a" },
  "color.error": { light: "#e5484d", dark: "#f2555a" },
  "color.info": { light: "#3b82f6", dark: "#60a5fa" },
  "color.info-foreground": { light: "#1d4ed8", dark: "#93c5fd" },
  "color.info-surface": {
    light: "color-mix(in srgb, var(--px-color-info) 8%, var(--px-color-bg))",
    dark: "color-mix(in srgb, var(--px-color-info) 16%, var(--px-color-bg))",
  },
  "color.update": { light: "var(--px-color-info)" },
  "color.update-foreground": { light: "var(--px-color-info-foreground)" },
  "color.update-surface": { light: "var(--px-color-info-surface)" },
  "color.focus": { light: "var(--px-color-accent)" },
  "color.meter-track": {
    light: "color-mix(in srgb, var(--px-color-text) 8%, var(--px-color-surface))",
  },
  "color.meter-fill": { light: "var(--px-color-success)" },
  "color.meter-mid": { light: "var(--px-color-warning)" },
  "color.meter-low": { light: "var(--px-color-error)" },
  "color.meter-unknown": {
    light: "color-mix(in srgb, var(--px-color-text) 22%, var(--px-color-surface))",
  },
  "color.chart-success": {
    light: "color-mix(in srgb, var(--px-color-text) 62%, var(--px-color-surface))",
  },
  "color.chart-failure": { light: "var(--px-color-error)" },
  "color.chart-1": { light: "#d66333", dark: "#c5562f" },
  "color.chart-2": { light: "#4340b5", dark: "#6472fe" },
  "color.chart-3": { light: "#930e65", dark: "#fb5db6" },
  "color.chart-4": { light: "var(--px-color-text)" },
  "color.chart-5": { light: "#139b80", dark: "#0c9e83" },
  "color.chart-6": { light: "#b95fc8", dark: "#ac34c0" },
  "color.chart-7": { light: "#1c8efc", dark: "#62befd" },
  "color.chart-8": { light: "#4e5b06", dark: "#a8c33c" },
  "color.chart-other": { light: "color-mix(in srgb, var(--px-color-text) 32%, var(--px-color-surface))" },
  "color.chart-heat": { light: "var(--px-color-accent)" },
  "color.provider-claude": { light: "#d97757", dark: "#e08a6d" },
  "color.provider-codex": { light: "#5b5ff5", dark: "#8b93ff" },
  "color.provider-gemini": { light: "#3186ff", dark: "#5b9dff" },
  "color.provider-antigravity": { light: "#1a8f7a", dark: "#35c9ae" },
  "color.provider-xai": { light: "#52525b", dark: "#a1a1aa" },
  "color.provider-kimi": { light: "#1783ff", dark: "#4ea1ff" },
  "color.diff-add": { light: "var(--px-color-ok)" },
  "color.diff-remove": { light: "var(--px-color-danger)" },
  "color.nav": { light: "var(--px-color-chrome)" },
  "color.nav-text": { light: "var(--px-color-text)" },
  "color.nav-muted": { light: "var(--px-color-text-muted)" },
  "color.nav-hover": { light: "color-mix(in srgb, var(--px-color-text) 5%, var(--px-color-nav))" },
  "color.nav-active": { light: "color-mix(in srgb, var(--px-color-text) 9%, var(--px-color-nav))" },
  "color.nav-selected": {
    light: "var(--px-color-surface)",
    dark: "color-mix(in srgb, var(--px-color-text) 7%, transparent)",
  },
  "color.nav-indicator": { light: "var(--px-tone-info-text)" },
  "color.nav-border": { light: "var(--px-color-border)" },
  "color.overlay": { light: "var(--px-color-surface)" },
  "color.card": { light: "var(--px-color-surface)" },
  "color.card-border": { light: "var(--px-color-border)" },
  "color.input-border": {
    light: "color-mix(in srgb, var(--px-color-text) 47%, var(--px-color-surface))",
    dark: "color-mix(in srgb, var(--px-color-text) 40%, transparent)",
  },
  "color.input-border-side": { light: "var(--px-color-control-border)" },
  "color.control-border": {
    light: "color-mix(in srgb, var(--px-color-text) 18%, var(--px-color-surface))",
    dark: "color-mix(in srgb, var(--px-color-text) 11%, transparent)",
  },
  "color.input-fill": {
    light: "var(--px-color-surface)",
    dark: "color-mix(in srgb, var(--px-color-text) 3.5%, transparent)",
  },
  "color.row-hover": {
    light: "color-mix(in srgb, var(--px-color-text) 4%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 4.5%, transparent)",
  },
  "color.row-selected": {
    light: "color-mix(in srgb, var(--px-color-text) 6.5%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 7.5%, transparent)",
  },
  "color.segment-track": {
    light: "color-mix(in srgb, var(--px-color-text) 5%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 5.5%, transparent)",
  },
  "color.segment-on": {
    light: "var(--px-color-surface)",
    dark: "color-mix(in srgb, var(--px-color-text) 11%, transparent)",
  },
  "color.switch-off": {
    light: "color-mix(in srgb, var(--px-color-text) 50%, var(--px-color-surface))",
    dark: "color-mix(in srgb, var(--px-color-text) 40%, transparent)",
  },
  "color.switch-thumb": { light: "var(--px-color-surface)", dark: "var(--px-color-text)" },
  "color.focus-ring": { light: "color-mix(in srgb, var(--px-color-focus) 24%, transparent)" },
  "color.skeleton": {
    light: "color-mix(in srgb, var(--px-color-text) 7%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 8%, transparent)",
  },
  "color.scrollbar": {
    light: "color-mix(in srgb, var(--px-color-text) 18%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 22%, transparent)",
  },
  "color.scrollbar-hover": {
    light: "color-mix(in srgb, var(--px-color-text) 30%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 36%, transparent)",
  },
  "color.placeholder": { light: "var(--px-color-text-muted)" },
  "color.selected": { light: "var(--px-color-surface-raised)" },
  "color.selected-text": { light: "var(--px-color-text)" },
  "color.danger-surface": {
    light: "color-mix(in srgb, var(--px-color-error) 8%, var(--px-color-bg))",
    dark: "color-mix(in srgb, var(--px-color-error) 16%, var(--px-color-bg))",
  },
  "color.warn-surface": {
    light: "color-mix(in srgb, var(--px-color-warning) 8%, var(--px-color-bg))",
    dark: "color-mix(in srgb, var(--px-color-warning) 16%, var(--px-color-bg))",
  },
  "color.code-bg": { light: "var(--px-color-surface-raised)" },
  "color.code-text": { light: "var(--px-color-text)" },
  "color.code-key": { light: "color-mix(in srgb, var(--px-color-accent) 72%, var(--px-color-text))" },
  "color.code-string": { light: "color-mix(in srgb, var(--px-color-ok) 82%, var(--px-color-text))" },
  "color.code-number": { light: "color-mix(in srgb, var(--px-color-warning) 72%, var(--px-color-text))" },
  "color.code-literal": {
    light: "color-mix(in srgb, #a855f7 72%, var(--px-color-text))",
    dark: "color-mix(in srgb, #b875f8 72%, var(--px-color-text))",
  },
  "color.code-punctuation": { light: "var(--px-color-text-muted)" },
  "color.code-comment": { light: "var(--px-color-text-muted)" },
  "color.code-gutter": { light: "var(--px-color-text-muted)" },
  "color.code-secret": { light: "var(--px-color-text)" },
  "color.code-secret-bg": {
    light: "color-mix(in srgb, var(--px-color-text) 7%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 9%, transparent)",
  },
  "color.code-secret-edge": {
    light: "color-mix(in srgb, var(--px-color-text) 16%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 18%, transparent)",
  },
  "color.search-match-background": { light: "#ffde8b", dark: "#8c6c1f" },
  "color.search-match-foreground": { light: "#21180a", dark: "#f5f5f5" },
  "color.search-match-active-background": { light: "oklch(0.774202 0.151946 74.331)" },
  "color.search-match-active-foreground": { light: "oklch(0.216164 0.028283 77.423)" },
  "color.text-subtle": { light: "var(--px-color-text-muted)", dark: "#8b8b95" },
  "color.icon-muted": { light: "var(--px-color-text-muted)" },
  "color.secondary": { light: "var(--px-color-input-fill)" },
  "color.secondary-foreground": { light: "var(--px-color-text)" },
  "color.muted": {
    light: "color-mix(in srgb, var(--px-color-text) 7%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 9%, transparent)",
  },
  "color.message-surface": {
    light: "color-mix(in srgb, var(--px-color-text) 6%, var(--px-color-bg))",
    dark: "color-mix(in srgb, var(--px-color-text) 9%, var(--px-color-bg))",
  },
  "color.message-foreground": { light: "var(--px-color-text)" },
  "color.nav-control": { light: "color-mix(in srgb, var(--px-color-text) 2.5%, var(--px-color-nav))" },
  "color.toolbar": { light: "var(--px-color-bg)" },
  "color.toolbar-foreground": { light: "var(--px-color-text)" },
  "color.toolbar-border": { light: "color-mix(in srgb, var(--px-color-border) 60%, transparent)" },
  "color.toolbar-control": { light: "var(--px-color-secondary)" },
  "color.toolbar-control-foreground": { light: "var(--px-color-text)" },
  "color.toolbar-control-hover": {
    light: "color-mix(in srgb, var(--px-color-text) 10%, var(--px-color-surface))",
    dark: "color-mix(in srgb, var(--px-color-text) 14%, var(--px-color-surface))",
  },
  "color.terminal-background": {
    light: "color-mix(in srgb, var(--px-color-text) 3%, var(--px-color-bg))",
    dark: "color-mix(in srgb, var(--px-color-bg) 60%, black)",
  },
  "color.terminal-foreground": { light: "var(--px-color-text)" },
  "color.terminal-cursor": { light: "var(--px-color-accent)" },
  "color.terminal-selection": {
    light: "color-mix(in srgb, var(--px-color-accent) 22%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-accent) 32%, transparent)",
  },
  "color.terminal-scrollbar": { light: "color-mix(in srgb, var(--px-color-text) 18%, transparent)" },
  "color.terminal-scrollbar-hover": { light: "color-mix(in srgb, var(--px-color-text) 30%, transparent)" },
  "tone.good": { light: "var(--px-color-success)" },
  "tone.good-text": { light: "color-mix(in srgb, var(--px-color-ok) 85%, var(--px-color-text))" },
  "tone.good-surface": {
    light: "color-mix(in srgb, var(--px-tone-good) 8%, transparent)",
    dark: "color-mix(in srgb, var(--px-tone-good) 16%, transparent)",
  },
  "tone.warn": { light: "var(--px-color-warning)" },
  "tone.warn-text": { light: "color-mix(in srgb, var(--px-color-warn) 85%, var(--px-color-text))" },
  "tone.warn-surface": {
    light: "color-mix(in srgb, var(--px-tone-warn) 8%, transparent)",
    dark: "color-mix(in srgb, var(--px-tone-warn) 16%, transparent)",
  },
  "tone.bad": { light: "var(--px-color-error)" },
  "tone.bad-text": { light: "color-mix(in srgb, var(--px-color-danger) 85%, var(--px-color-text))" },
  "tone.bad-surface": {
    light: "color-mix(in srgb, var(--px-tone-bad) 8%, transparent)",
    dark: "color-mix(in srgb, var(--px-tone-bad) 16%, transparent)",
  },
  "tone.info": { light: "var(--px-color-info)" },
  "tone.info-text": {
    light: "color-mix(in srgb, var(--px-color-info-foreground) 85%, var(--px-color-text))",
  },
  "tone.info-surface": {
    light: "color-mix(in srgb, var(--px-tone-info) 8%, transparent)",
    dark: "color-mix(in srgb, var(--px-tone-info) 16%, transparent)",
  },
  "tone.muted": { light: "var(--px-color-text-muted)" },
  "tone.muted-text": { light: "color-mix(in srgb, var(--px-color-text-muted) 85%, var(--px-color-text))" },
  "tone.muted-surface": {
    light: "color-mix(in srgb, var(--px-tone-muted) 8%, transparent)",
    dark: "color-mix(in srgb, var(--px-tone-muted) 16%, transparent)",
  },
  "tier.look": { light: "accent" },
  "tier.hue": { light: "#6d4ae8", dark: "#9b85ff" },
  "tier.hue-2": { light: "#d4488f", dark: "#f08ac0" },
  "tier.500.fg": TOP_TIER.fg,
  "tier.500.bg": TOP_TIER.bg,
  "tier.500.border": TOP_TIER.border,
  "tier.500.weight": TOP_TIER.weight,
  "tier.500.ornament": TOP_TIER.ornament,
  "tier.500.sheen": TOP_TIER.sheen,
  "tier.200.fg": TOP_TIER_200.fg,
  "tier.200.bg": TOP_TIER_200.bg,
  "tier.200.border": TOP_TIER_200.border,
  "tier.200.weight": TOP_TIER_200.weight,
  "tier.200.ornament": TOP_TIER_200.ornament,
  "tier.200.sheen": TOP_TIER_200.sheen,
  "tier.api.fg": TOP_TIER_API.fg,
  "tier.api.bg": TOP_TIER_API.bg,
  "tier.api.border": TOP_TIER_API.border,
  "tier.api.weight": TOP_TIER_API.weight,
  "tier.api.ornament": TOP_TIER_API.ornament,
  "tier.api.sheen": TOP_TIER_API.sheen,
  "tier.100.fg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 64%, var(--px-color-text))",
    dark: "color-mix(in srgb, var(--px-tier-hue) 50%, var(--px-color-text))",
  },
  "tier.100.bg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 12%, transparent)",
    dark: "color-mix(in srgb, var(--px-tier-hue) 20%, transparent)",
  },
  "tier.100.border": { light: "color-mix(in srgb, var(--px-tier-hue) 34%, transparent)" },
  "tier.100.weight": { light: "600" },
  "tier.100.ornament": { light: "none" },
  "tier.80.fg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 56%, var(--px-color-text))",
    dark: "color-mix(in srgb, var(--px-tier-hue) 44%, var(--px-color-text))",
  },
  "tier.80.bg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 9%, transparent)",
    dark: "color-mix(in srgb, var(--px-tier-hue) 15%, transparent)",
  },
  "tier.80.border": { light: "color-mix(in srgb, var(--px-tier-hue) 25%, transparent)" },
  "tier.80.weight": { light: "500" },
  "tier.80.ornament": { light: "none" },
  "tier.50.fg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 46%, var(--px-color-text))",
    dark: "color-mix(in srgb, var(--px-tier-hue) 38%, var(--px-color-text))",
  },
  "tier.50.bg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 7%, transparent)",
    dark: "color-mix(in srgb, var(--px-tier-hue) 11%, transparent)",
  },
  "tier.50.border": { light: "color-mix(in srgb, var(--px-tier-hue) 16%, transparent)" },
  "tier.50.weight": { light: "500" },
  "tier.50.ornament": { light: "none" },
  "tier.30.fg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 36%, var(--px-color-text))",
    dark: "color-mix(in srgb, var(--px-tier-hue) 30%, var(--px-color-text))",
  },
  "tier.30.bg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 6%, transparent)",
    dark: "color-mix(in srgb, var(--px-tier-hue) 9%, transparent)",
  },
  "tier.30.border": { light: "transparent" },
  "tier.30.weight": { light: "500" },
  "tier.30.ornament": { light: "none" },
  "tier.20.fg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 24%, var(--px-color-text))",
    dark: "color-mix(in srgb, var(--px-tier-hue) 20%, var(--px-color-text))",
  },
  "tier.20.bg": {
    light: "color-mix(in srgb, var(--px-tier-hue) 4%, transparent)",
    dark: "color-mix(in srgb, var(--px-tier-hue) 6%, transparent)",
  },
  "tier.20.border": { light: "transparent" },
  "tier.20.weight": { light: "500" },
  "tier.20.ornament": { light: "none" },
  "tier.10.fg": { light: "color-mix(in srgb, var(--px-color-text-muted) 45%, var(--px-color-text))" },
  "tier.10.bg": { light: "transparent" },
  "tier.10.border": { light: "color-mix(in srgb, var(--px-color-text) 20%, transparent)" },
  "tier.10.weight": { light: "500" },
  "tier.10.ornament": { light: "none" },
  "tier.3.fg": { light: "var(--px-color-text-muted)" },
  "tier.3.bg": { light: "transparent" },
  "tier.3.border": { light: "color-mix(in srgb, var(--px-color-text) 12%, transparent)" },
  "tier.3.weight": { light: "500" },
  "tier.3.ornament": { light: "none" },
  "tier.free.fg": { light: "var(--px-color-text-muted)" },
  "tier.free.bg": { light: "transparent" },
  "tier.free.border": { light: "transparent" },
  "tier.free.weight": { light: "500" },
  "tier.free.ornament": { light: "none" },
  "quota.track": { light: "var(--px-color-muted)" },
  "quota.fill-strength": { light: "85%" },
  "quota.bar-strength": { light: "100%" },
  "quota.refill-strength": { light: "30%" },
  "quota.hatch": { light: "0px" },
  "quota.pace": { light: "var(--px-color-text)" },
  "quota.fallback": { light: "var(--px-color-text-muted)" },
  "glass.opacity": { light: "80%" },
  "glass.blur": { light: "12px", dark: "16px" },
  "glass.saturation": { light: "1.14", dark: "1.08" },
  "glass.border": {
    light: "color-mix(in srgb, var(--px-color-text) 10%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-text) 9%, transparent)",
  },
  "glass.backdrop": {
    light: "color-mix(in srgb, var(--px-color-bg) 60%, transparent)",
    dark: "color-mix(in srgb, var(--px-color-bg) 64%, transparent)",
  },
  "font.body": {
    light: '-apple-system, BlinkMacSystemFont, "Inter Variable", "Segoe UI", system-ui, sans-serif',
  },
  "font.mono": {
    light:
      '"JetBrains Mono Variable", "JetBrains Mono", "Cascadia Code", "SF Mono", ui-monospace, "DejaVu Sans Mono", Menlo, Consolas, monospace',
  },
  "font.features": { light: "normal" },
  "font.size-display": { light: "28px" },
  "font.size": { light: "14px" },
  "font.size-small": { light: "12px" },
  "font.size-label": { light: "11px" },
  "font.size-title": { light: "15px" },
  "font.size-heading": { light: "15px" },
  "font.size-page": { light: "20px" },
  "font.size-mono": { light: "13px" },
  "font.line-height": { light: "1.43" },
  "font.weight-medium": { light: "500" },
  "font.weight-strong": { light: "600" },
  "space.unit": { light: "4px" },
  density: { light: "1" },
  "size.nav": { light: "232px" },
  "size.rail": { light: "48px" },
  "size.header": { light: "60px" },
  "size.topics": { light: "180px" },
  "size.row": { light: "32px" },
  "size.row-tall": { light: "40px" },
  "size.control": { light: "28px" },
  "size.control-main": { light: "32px" },
  "size.width-wide": { light: "1200px" },
  "size.width-narrow": { light: "880px" },
  "size.width-reading": { light: "720px" },
  "size.detail": { light: "380px" },
  "size.card-padding": { light: "16px" },
  "size.frame-gap": { light: "8px" },
  "shape.radius": { light: "8px" },
  "shape.border": { light: "1px" },
  "shape.icon-stroke": { light: "1.75" },
  "shape.radius-chip": { light: "calc(var(--px-shape-radius) * 0.625)" },
  "shape.radius-card": { light: "calc(var(--px-shape-radius) * 1.5)" },
  "shape.radius-dialog": { light: "calc(var(--px-shape-radius) * 2)" },
  "shape.radius-pill": { light: "999px" },
  "size.row-two-line": { light: "36px" },
  "size.control-large": { light: "36px" },
  "size.popover": { light: "288px" },
  "size.toast": { light: "360px" },
  "size.dialog": { light: "512px" },
  "size.scrollbar": { light: "8px" },
  "shadow.raised": { light: "0 1px 2px rgb(0 0 0 / 0.04)", dark: "none" },
  "shadow.card": { light: "0 1px 2px rgb(24 24 27 / 0.05)", dark: "inset 0 1px rgb(255 255 255 / 0.03)" },
  "shadow.control-edge": {
    light: "0 1px rgb(0 0 0 / 0.04)",
    dark: "inset 0 1px rgb(255 255 255 / 0.06)",
  },
  "shadow.primary": {
    light:
      "inset 0 1px rgb(255 255 255 / 0.16), 0 1px 2px color-mix(in srgb, var(--px-color-message-action) 24%, transparent)",
  },
  "shadow.segment-on": {
    light: "0 1px 2px rgb(0 0 0 / 0.08), 0 0 0 0.5px rgb(0 0 0 / 0.04)",
    dark: "inset 0 1px rgb(255 255 255 / 0.05)",
  },
  "shadow.switch-thumb": { light: "0 1px 2px rgb(0 0 0 / 0.16)", dark: "none" },
  "shadow.toast": { light: "0 20px 25px -5px rgb(0 0 0 / 0.12), 0 8px 10px -6px rgb(0 0 0 / 0.1)" },
  "shadow.panel": {
    light: "0 0 0 1px rgb(0 0 0 / 0.04), 0 1px 2px rgb(0 0 0 / 0.04), 0 8px 24px -12px rgb(0 0 0 / 0.1)",
    dark: "0 0 0 1px rgb(255 255 255 / 0.04), 0 12px 32px -16px rgb(0 0 0 / 0.7)",
  },
  "shadow.overlay": {
    light: "0 16px 40px -18px rgb(0 0 0 / 0.55)",
    dark: "0 16px 40px -18px rgb(0 0 0 / 0.8)",
  },
  "shadow.dialog": {
    light: "0 24px 64px -24px rgb(0 0 0 / 0.65)",
    dark: "inset 0 1px rgb(255 255 255 / 0.04), 0 24px 72px -20px rgb(0 0 0 / 0.9)",
  },
  "shadow.control": { light: "0 1px 0 rgb(0 0 0 / 0.04)", dark: "inset 0 1px rgb(255 255 255 / 0.06)" },
  "shadow.control-highlight": { light: "inset 0 1px rgb(255 255 255 / 0.16)" },
  "shadow.control-pressed": { light: "inset 0 1px rgb(0 0 0 / 0.08)" },
  "motion.duration": { light: "150ms" },
  "motion.duration-menu": { light: "180ms" },
  "motion.duration-slow": { light: "240ms" },
  "motion.easing": { light: "cubic-bezier(0.2, 0, 0, 1)" },
  "motion.easing-drawer": { light: "cubic-bezier(0.32, 0.72, 0, 1)" },
  "motion.press-scale": { light: "0.97" },
  "grain.opacity": { light: "0" },
  "meter.mid-below": { light: "20" },
  "meter.low-below": { light: "5" },
} as const satisfies Record<string, TokenDef>;

const stepTokens = (): Partial<Record<TokenName, TokenDef>> =>
  Object.fromEntries(Object.entries(TOKENS).filter(([name]) => /^tier\.[^.]+\.[a-z]+$/.test(name)));

export const TIER_LOOK_TOKENS: Readonly<Record<TierLook, Partial<Record<TokenName, TokenDef>>>> = {
  accent: stepTokens(),
  metal: lookTokens(METAL),
  ink: lookTokens(INK),
};

export const DURATION_TOKENS = ["motion.duration", "motion.duration-menu", "motion.duration-slow"] as const;

const PERCENT_TOKENS: ReadonlySet<string> = new Set(["meter.mid-below", "meter.low-below"]);

export type TokenName = keyof typeof TOKENS;

export function isToken(name: string): name is TokenName {
  return Object.hasOwn(TOKENS, name);
}

export function tokenProperty(name: string): string {
  return `--px-${name.replaceAll(".", "-")}`;
}

export const PARTS = [
  "shell",
  "nav",
  "nav-idle",
  "brand",
  "core-switcher",
  "core-switcher-menu",
  "places",
  "nav-item",
  "nav-badge",
  "sidebar-resize",
  "icon",
  "status",
  "page-title",
  "header-actions",
  "page-refresh",
  "refresh-notice",
  "quota-missed",
  "refreshed-at",
  "privacy-toggle",
  "nav-group",
  "settings",
  "settings-backdrop",
  "settings-link",
  "settings-result",
  "flow-frame",
  "main",
  "list",
  "list-frame",
  "item",
  "detail",
  "card",
  "settings-column",
  "settings-section",
  "setting-card",
  "button",
  "badge",
  "field",
  "meter",
  "tabs",
  "tab",
  "tab-panel",
  "code",
  "code-editor",
  "history-row",
  "diff",
  "diff-line",
  "dialog",
  "log",
  "log-line",
  "select",
  "batch",
  "upload-results",
  "key-notice",
  "version-notice",
  "key-value",
  "method",
  "flow",
  "device-code",
  "tier",
  "fallback",
  "fallback-editor",
  "route-picture",
  "route-result",
  "route-step",
  "route-stop",
  "route-left",
  "model-group",
  "model-row",
  "model-accounts",
  "model-rename",
  "model-pools",
  "hidden-models",
  "hidden-models-total",
  "hidden-models-pick",
  "account-tools",
  "account-test-hint",
  "account-models",
  "account-test-result",
  "account-test-reply",
  "account-sign-in",
  "account-settings",
  "account-edit",
  "account-edit-row",
  "account-edit-discard",
  "focus",
  "focus-brand",
  "focus-card",
  "signin-where",
  "first-launch",
  "first-choice",
  "setup-focus",
  "setup-flow",
  "setup-rail",
  "setup-later",
  "back-to-setup",
  "setup-step",
  "setup-foot",
  "setup-found-sign-in",
  "setup-provider",
  "setup-link",
  "setup-pool",
  "setup-pooled",
  "setup-start",
  "setup-switch",
  "setup-switch-across",
  "setup-switch-card",
  "setup-switch-every",
  "setup-switch-steps",
  "setup-connect-all",
  "setup-map",
  "setup-proof",
  "account-page",
  "account-opening",
  "account-more",
  "auth-import",
  "round-notice",
  "method-group",
  "provider-tiles",
  "provider-tile",
  "more-options",
  "login-details",
  "paste-redirect",
  "account-added",
  "account-row",
  "account-state-mark",
  "request-row",
  "setting-row",
  "setting-changed",
  "setting-restart",
  "tool-row",
  "state-pane",
  "plan-pill",
  "limits",
  "provider-mark",
  "connection-card",
  "needs-band",
  "home-status",
  "home-now",
  "home-today",
  "home-figure",
  "home-quota",
  "home-provider",
  "home-account",
  "home-requests",
  "home-request",
  "activity",
  "activity-filters",
  "usage-chip",
  "usage-breakdown",
  "usage-movers",
  "usage-paid",
  "usage-week",
  "usage-day",
  "requests-table",
  "requests-split",
  "request-run",
  "request-story",
  "request-timeline",
  "result-mark",
  "filter-menu",
  "filter-button",
  "filter-chip",
  "usage-panel",
  "usage-tiles",
  "tool-steps",
  "tool-key",
  "tools-scope",
  "tools-another",
  "search",
  "command-backdrop",
  "command",
  "command-input",
  "command-list",
  "command-group",
  "command-item",
  "command-shortcut",
  "command-alias",
  "command-loading",
  "command-empty",
  "state-chip",
  "popover",
  "toast-stack",
  "toast",
  "toast-source",
  "toast-value",
  "empty",
  "page-header",
  "page-crumbs",
  "header-view",
  "content",
  "page-scope",
  "view-tabs",
  "view-tab",
  "segmented",
  "segment",
  "select-list",
  "select-option",
  "group",
  "group-row",
  "skeleton",
  "tabbar",
  "tabbar-more",
  "nav-sheet",
  "nav-sheet-backdrop",
  "skeleton-rows",
  "section-heading",
  "card-header",
  "hero",
  "copy-button",
  "menu-button",
  "menu",
  "menu-item",
  "control-row",
  "toggle-row",
  "key-row",
  "sparkline",
  "chart-bars",
  "chart-flow",
  "chart-heatmap",
  "chart-numbers",
  "chart-ring",
  "chart-spark",
] as const;

export const SLOTS = ["button", "input", "switch", "select-trigger", "dialog-popup", "sidebar"] as const;

export const LAYOUT = {
  frame: ["inset", "flat"],
  nav: ["sidebar", "rail", "top"],
  list: ["table", "cards"],
  detail: ["side", "below"],
  width: ["wide", "full", "narrow"],
  tabs: ["top", "side"],
} as const;

export type LayoutOption = keyof typeof LAYOUT;
export type Layout = { [K in LayoutOption]: (typeof LAYOUT)[K][number] };

export const LAYOUT_OPTIONS = Object.keys(LAYOUT) as LayoutOption[];

export const DEFAULT_LAYOUT: Layout = {
  frame: "inset",
  nav: "sidebar",
  list: "table",
  detail: "side",
  width: "wide",
  tabs: "top",
};

export function isLayoutValue<K extends LayoutOption>(option: K, value: unknown): value is Layout[K] {
  return (LAYOUT[option] as readonly unknown[]).includes(value);
}

const FORBIDDEN_IN_VALUE = /[;{}<>\\@]|\/\*|url\(/i;

export function tokenValueProblem(name: string, value: unknown): string | undefined {
  if (typeof value !== "string") return "is not a string";
  if (value.length < 1 || value.length > 200) return "must be 1 to 200 characters";
  const forbidden = FORBIDDEN_IN_VALUE.exec(value);
  if (forbidden) return `contains ${JSON.stringify(forbidden[0])}, which a token value may not contain`;
  if (name === "density") {
    const n = Number(value);
    if (!Number.isFinite(n) || n < 0.5 || n > 2) return "must be a number from 0.5 to 2";
  }
  if (name === "tier.look" && !isTierLook(value)) return `must be one of ${TIER_LOOKS.join(", ")}`;
  if (PERCENT_TOKENS.has(name)) {
    const n = Number(value);
    if (value.trim() === "" || !Number.isFinite(n) || n < 0 || n > 100)
      return "must be a number from 0 to 100";
  }
  return undefined;
}

export const APPEARANCES = ["both", "light", "dark"] as const;
export type ThemeAppearance = (typeof APPEARANCES)[number];

export interface T3ThemeData {
  appearance: T3Appearance;
  generated?: T3RoleMap;
  colors?: T3RoleMap;
  variants?: Partial<Record<T3Appearance, T3RoleMap>>;
}

export interface Theme {
  id: string;
  name: string;
  description?: string;
  appearance: ThemeAppearance;
  tokens: Partial<Record<TokenName, string>>;
  dark?: Partial<Record<TokenName, string>>;
  layout: Partial<Layout>;
  css?: string;
  t3?: T3ThemeData;
}
