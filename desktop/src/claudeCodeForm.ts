import type { ClaudeCodeModels, ClientModelChange } from "../../ui/kit/api/setup";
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
  windowDefault: number;
  pct: number;
  disable: boolean;
}

export const fresh = (): Form => ({
  models: { opus: MODELS[0], sonnet: MODELS[1], haiku: MODELS[2], fable: "" },
  oneM: { opus: false, sonnet: false, haiku: false, fable: false },
  startup: "opus",
  subagent: "",
  window: WINDOW_DEFAULT,
  windowDefault: WINDOW_DEFAULT,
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

const windowForOneM = (f: Form, models: Record<Role, string>, oneM: Record<Role, boolean>): number => {
  const any = ROLES.some((r) => (r !== "fable" || models[r].trim() !== "") && oneM[r]);
  if (f.window === f.windowDefault && any) return WINDOW_1M;
  if (f.window === WINDOW_1M && !any) return f.windowDefault;
  return f.window;
};

export function withRoleModel(f: Form, role: Role, model: string): Form {
  const models = { ...f.models, [role]: model };
  if (role === "fable" && model.trim() === "" && f.oneM.fable) {
    const oneM = { ...f.oneM, fable: false };
    return { ...f, models, oneM, window: windowForOneM(f, models, oneM) };
  }
  return { ...f, models };
}

export function withRoleOneM(f: Form, role: Role, on: boolean): Form {
  if (role === "fable" && f.models.fable.trim() === "") return f;
  const oneM = { ...f.oneM, [role]: on };
  return { ...f, oneM, window: windowForOneM(f, f.models, oneM) };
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

export type Replaced = ClientModelChange;

export const isRole = (name: string): name is Role => ROLES.some((r) => r === name);

export function withCoreModels(f: Form, core: ClaudeCodeModels, windowInFile = false): Form {
  const models = { ...f.models };
  let changed = false;
  for (const role of ROLES) {
    if (core.models[role] !== f.models[role].trim()) {
      models[role] = core.models[role];
      changed = true;
    }
  }
  const startup = core.startup_model === f.startup.trim() ? f.startup : core.startup_model;
  const subagent = core.subagent_model === f.subagent.trim() ? f.subagent : core.subagent_model;
  const windowDefault = core.max_context_tokens ?? f.windowDefault;
  const window = windowInFile ? f.window : windowDefault;
  if (
    !changed &&
    startup === f.startup &&
    subagent === f.subagent &&
    windowDefault === f.windowDefault &&
    window === f.window
  )
    return f;
  return { ...f, models, startup, subagent, window, windowDefault };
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
