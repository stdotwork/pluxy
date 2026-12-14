import type { ServedModel } from "../../ui/kit/api/system";
import { providerName } from "../../ui/kit/parts/account";
import { inHome } from "./environment";

export const MODELS = [
  "claude-opus-5-5",
  "claude-sonnet-5-5",
  "claude-haiku-5-5",
  "claude-fable-5-2",
] as const;
export const ROLES = ["opus", "sonnet", "haiku", "fable"] as const;
export type Role = (typeof ROLES)[number];
export const PACKAGE = "pluxy/claude-code";
export const CLIENT = "Claude Code";
export const WINDOW_DEFAULT = 200000;
export const WINDOW_1M = 1000000;

export interface ReadBack {
  state: "configured" | "not-configured" | "needs-update" | "refused";
  reason?: string;
  base_url?: string | null;
  key_set?: boolean;
  startup_model?: string | null;
  subagent_model?: string;
  max_context_tokens?: number | null;
  auto_compact_pct?: number | null;
  disable_auto_compact?: boolean;
  [k: string]: unknown;
}

export interface Form {
  models: Record<Role, string>;
  oneM: Record<Role, boolean>;
  startup: string;
  subagent: string;
  window: number;
  pct: number;
  disable: boolean;
}

export const fresh = (): Form => ({
  models: { opus: MODELS[0], sonnet: MODELS[1], haiku: MODELS[2], fable: "" },
  oneM: { opus: false, sonnet: false, haiku: false, fable: false },
  startup: "opus",
  subagent: "",
  window: WINDOW_DEFAULT,
  pct: 90,
  disable: false,
});

export function fromFile(r: ReadBack): Form {
  const f = fresh();
  if (r.state === "refused") return f;
  for (const role of ROLES) {
    const m = r[role];
    if (typeof m === "string" && m) f.models[role] = m;
    f.oneM[role] = (role !== "fable" || f.models.fable.trim() !== "") && r[`${role}_1m`] === true;
  }
  f.startup = r.startup_model ?? (r.state === "not-configured" ? "opus" : "");
  f.subagent = r.subagent_model ?? "";
  if (r.max_context_tokens) f.window = r.max_context_tokens;
  if (r.auto_compact_pct) f.pct = r.auto_compact_pct;
  f.disable = r.disable_auto_compact === true;
  return f;
}

const windowForOneM = (window: number, models: Record<Role, string>, oneM: Record<Role, boolean>): number => {
  const any = ROLES.some((r) => (r !== "fable" || models[r].trim() !== "") && oneM[r]);
  if (window === WINDOW_DEFAULT && any) return WINDOW_1M;
  if (window === WINDOW_1M && !any) return WINDOW_DEFAULT;
  return window;
};

export function withRoleModel(f: Form, role: Role, model: string): Form {
  const models = { ...f.models, [role]: model };
  if (role === "fable" && model.trim() === "" && f.oneM.fable) {
    const oneM = { ...f.oneM, fable: false };
    return { ...f, models, oneM, window: windowForOneM(f.window, models, oneM) };
  }
  return { ...f, models };
}

export function withRoleOneM(f: Form, role: Role, on: boolean): Form {
  if (role === "fable" && f.models.fable.trim() === "") return f;
  const oneM = { ...f.oneM, [role]: on };
  return { ...f, oneM, window: windowForOneM(f.window, f.models, oneM) };
}

const bare = (model: string) => model.trim().replace(/(\s*\[1m\])+$/i, "");

export function ready(f: Form): boolean {
  const fields = [...ROLES.map((r) => f.models[r]), f.startup, f.subagent];
  return (
    (["opus", "sonnet", "haiku"] as const).every((r) => bare(f.models[r]) !== "") &&
    fields.every((m) => m.trim() === "" || bare(m) !== "") &&
    Number.isInteger(f.window) &&
    f.window >= 100000 &&
    f.window <= 1000000 &&
    Number.isInteger(f.pct) &&
    f.pct >= 1 &&
    f.pct <= 100
  );
}

const NOT_CHAT = /embed|image|tts|whisper|moderation|dall-e|audio|realtime|transcribe/i;

function preferred(names: readonly string[]): string | undefined {
  const chat = names.filter((m) => !NOT_CHAT.test(m));
  for (const word of ["claude-opus", "claude-sonnet", "claude"]) {
    const found = chat.find((m) => m.toLowerCase().includes(word));
    if (found) return found;
  }
  return bestModelName(chat);
}

export function bestServed(served: readonly string[], own: readonly string[] = []): string | undefined {
  return preferred(own) ?? preferred(served);
}

const TIERS: readonly Role[] = ["fable", "opus", "sonnet", "haiku"];
const DEFAULT_MODELS = fresh().models;

const isLetter = (code: number) => (code >= 97 && code <= 122) || (code >= 65 && code <= 90);
const isDigit = (code: number) => code >= 48 && code <= 57;

function hasAlphaWord(s: string, word: string): boolean {
  for (let i = 0; i < s.length; ) {
    const start = s.indexOf(word, i);
    if (start < 0) return false;
    const end = start + word.length;
    if (
      (start === 0 || !isLetter(s.charCodeAt(start - 1))) &&
      (end === s.length || !isLetter(s.charCodeAt(end)))
    ) {
      return true;
    }
    i = start + 1;
  }
  return false;
}

interface TierRank {
  version: number[];
  date: number;
  length: number;
}

function parseTierRank(id: string): TierRank {
  const lower = id.toLowerCase();
  const version: number[] = [];
  let date = 0;
  for (let i = 0; i < lower.length; ) {
    if (!isDigit(lower.charCodeAt(i))) {
      i++;
      continue;
    }
    let j = i;
    while (j < lower.length && isDigit(lower.charCodeAt(j))) j++;
    if (j < lower.length && isLetter(lower.charCodeAt(j))) {
      i = j;
      continue;
    }
    const seg = lower.slice(i, j);
    if (seg.length <= 9) {
      const n = Number(seg);
      if (seg.length === 8 && seg.startsWith("20")) {
        if (n > date) date = n;
      } else if (version.length < 3) {
        version.push(n);
      }
    }
    i = j;
  }
  return { version, date, length: id.length };
}

function betterTierRank(a: TierRank, b: TierRank): boolean {
  const n = Math.max(a.version.length, b.version.length);
  for (let i = 0; i < n; i++) {
    const av = a.version[i] ?? 0;
    const bv = b.version[i] ?? 0;
    if (av !== bv) return av > bv;
  }
  if ((a.date === 0) !== (b.date === 0)) return a.date === 0;
  if (a.date !== b.date) return a.date > b.date;
  return a.length < b.length;
}

const HIGH_TIER = ["fable", "opus", "pro", "max", "ultra", "large"];
const LOW_TIER = ["mini", "nano", "lite", "flash", "fast", "haiku", "small", "tiny", "micro", "air"];

function modelTier(id: string): number {
  const lower = id.toLowerCase();
  if (LOW_TIER.some((w) => hasAlphaWord(lower, w))) return 0;
  if (HIGH_TIER.some((w) => hasAlphaWord(lower, w))) return 2;
  return 1;
}

function bestModelName(names: readonly string[]): string | undefined {
  let best: string | undefined;
  let bestTier = -1;
  let bestRank: TierRank | undefined;
  for (const n of names) {
    const tier = modelTier(n);
    const rank = parseTierRank(n);
    if (!bestRank || tier > bestTier || (tier === bestTier && betterTierRank(rank, bestRank))) {
      best = n;
      bestTier = tier;
      bestRank = rank;
    }
  }
  return best;
}

function bestTierModel(role: Role, pool: readonly string[]): string | undefined {
  let best: string | undefined;
  let bestRank: TierRank | undefined;
  for (const id of pool) {
    const lower = id.toLowerCase();
    if (!lower.includes("claude") || !hasAlphaWord(lower, role)) continue;
    const rank = parseTierRank(id);
    if (!bestRank || betterTierRank(rank, bestRank)) {
      best = id;
      bestRank = rank;
    }
  }
  return best;
}

function fillTiers(
  f: Form,
  served: readonly string[],
  own: readonly string[],
  open: (role: Role) => boolean,
): Form {
  const best = bestServed(served, own);
  if (!best) return f;
  const ownChat = own.filter((m) => !NOT_CHAT.test(m));
  const pool = ownChat.length > 0 ? ownChat : served.filter((m) => !NOT_CHAT.test(m));
  const named = TIERS.filter((r) => f.models[r].trim() !== "");
  const models = { ...f.models };
  const live: Role[] = [];
  let changed = false;
  for (const role of named) {
    if (!open(role)) {
      if (served.includes(bare(f.models[role]))) live.push(role);
      continue;
    }
    const picked = bestTierModel(role, pool);
    if (picked) {
      if (picked !== models[role]) {
        models[role] = picked;
        changed = true;
      }
      live.push(role);
    }
  }
  const gap = (a: Role, b: Role) => Math.abs(TIERS.indexOf(a) - TIERS.indexOf(b));
  for (const role of named) {
    if (live.includes(role) || !open(role)) continue;
    const near = live.reduce<Role | undefined>(
      (n, r) => (!n || gap(r, role) < gap(n, role) ? r : n),
      undefined,
    );
    models[role] = near ? bare(models[near]) : best;
    changed = true;
  }
  return changed ? { ...f, models } : f;
}

export function withServedModels(f: Form, served: readonly string[], own: readonly string[] = []): Form {
  return fillTiers(f, served, own, (role) => f.models[role].trim() === DEFAULT_MODELS[role]);
}

export const ALIASES = ["best", "opus", "sonnet", "haiku", "fable", "opusplan"];

export interface Replaced {
  what: Role | "startup" | "subagent";
  from: string;
  to: string;
}

const serves = (served: readonly string[], model: string) => {
  const b = bare(model);
  return b === "" || served.includes(b) || ALIASES.includes(b.toLowerCase());
};

const suffix = (model: string) => model.trim().slice(bare(model).length);

export function withUnservedReplaced(
  f: Form,
  served: readonly string[],
  own: readonly string[] = [],
): { form: Form; replaced: Replaced[] } {
  if (!served.some((m) => !NOT_CHAT.test(m))) return { form: f, replaced: [] };
  const filled = fillTiers(f, served, own, (role) => !serves(served, f.models[role]));
  const models = { ...filled.models };
  const replaced: Replaced[] = [];
  for (const role of ROLES) {
    if (models[role] !== f.models[role]) {
      models[role] += suffix(f.models[role]);
      replaced.push({ what: role, from: f.models[role], to: models[role] });
    }
  }
  const instead = (model: string) => {
    const lower = bare(model).toLowerCase();
    const tier = TIERS.find((r) => hasAlphaWord(lower, r));
    return (tier ?? bestServed(served, own) ?? "") + suffix(model);
  };
  const keep = (what: "startup" | "subagent", model: string) => {
    if (serves(served, model)) return model;
    const to = instead(model);
    replaced.push({ what, from: model, to });
    return to;
  };
  const startup = keep("startup", f.startup);
  const subagent = keep("subagent", f.subagent);
  if (replaced.length === 0) return { form: f, replaced };
  return { form: { ...f, models, startup, subagent }, replaced };
}

export interface PickerRow {
  model: string;
  label: string;
  provider: string;
}

const PICKER_MAX = 256;
const MODEL_MAX = 240;

const discovered = (id: string) => /claude|anthropic/i.test(id);
const pickable = (id: string) => id !== "" && [...id].length <= MODEL_MAX && !/[\s\p{Cc}]/u.test(id);

export const pickerRows = (models: readonly ServedModel[]): PickerRow[] =>
  models
    .filter((m) => m.chat !== false && pickable(m.id) && !discovered(m.id))
    .slice(0, PICKER_MAX)
    .map((m) => ({ model: m.id, label: m.display_name || m.id, provider: providerName(m.extension) }));

export const connectInput = (f: Form, createFolder?: unknown, picker?: PickerRow[]) => ({
  ...(createFolder ? { create_folder: createFolder } : {}),
  ...(picker ? { picker } : {}),
  ...Object.fromEntries(
    ROLES.flatMap((r) => [
      [r, f.models[r].trim()],
      [`${r}_1m`, (r !== "fable" || f.models[r].trim() !== "") && f.oneM[r]],
    ]),
  ),
  startup_model: f.startup.trim(),
  subagent_model: f.subagent.trim(),
  max_context_tokens: f.window,
  auto_compact_pct: f.pct,
  disable_auto_compact: f.disable,
});

export const settingsNote = (home?: string) => inHome(home ?? "~", ".claude/settings.json");
