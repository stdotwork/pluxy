// The Claude Code page's form logic (claudeCode.tsx), apart from the page so its unit tests need no
// webview: the form from what the settings file holds, and whether the form can be applied.

import { inHome } from "./environment";

/** Claude Code's own models (its documentation's alias table): the form's models before a file is
 * read. */
export const MODELS = [
  "claude-opus-5-5",
  "claude-sonnet-5-5",
  "claude-haiku-5-5",
  "claude-fable-5-2",
] as const;
export const ROLES = ["opus", "sonnet", "haiku", "fable"] as const;
export type Role = (typeof ROLES)[number];
export const PACKAGE = "pluxy/claude-code";
/** The client label the tool's recipe gives its launches, which the launcher keys recent folders by. */
export const CLIENT = "Claude Code";
export const WINDOW_DEFAULT = 200000;
export const WINDOW_1M = 1000000;

/** What the tool's preview reads back of the settings file; `refused` (with `reason`) for a file
 * Claude Code would not take, which apply and clear refuse and Restore Backup still reaches. */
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

/** The form from what the file holds. A file pluxy has set up keeps an empty startup model empty;
 * only a file never set up starts from Opus. */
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

/** model without trailing `[1m]` suffixes. */
const bare = (model: string) => model.trim().replace(/(\s*\[1m\])+$/i, "");

/** Whether the form can be applied: Opus, Sonnet and Haiku name models, no field is only `[1m]`,
 * and the window and percentage are whole numbers in Claude Code's ranges. */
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

/** Names that are no coding model: the best match for Claude Code is never one of these. */
const NOT_CHAT = /embed|image|tts|whisper|moderation|dall-e|audio|realtime|transcribe/i;

/**
 * The model Claude Code's three models should start with when its own names are not served: a
 * served Claude model if there is one (Opus first), else the first served model that is a chat
 * model. Undefined when pluxy serves none.
 */
export function bestServed(served: readonly string[]): string | undefined {
  const chat = served.filter((m) => !NOT_CHAT.test(m));
  for (const word of ["claude-opus", "claude-sonnet", "claude"]) {
    const found = chat.find((m) => m.toLowerCase().includes(word));
    if (found) return found;
  }
  return chat[0];
}

/**
 * The form of a settings file pluxy has not set up, for the models pluxy serves: Claude Code's own
 * model names are served by an account of Claude's, and by no account of another service, so a
 * form whose Opus, Sonnet and Haiku name none that is served starts with the best served model in
 * each. A role that names a served model keeps it. Returns f itself when nothing changes.
 */
export function withServedModels(f: Form, served: readonly string[]): Form {
  const best = bestServed(served);
  if (!best) return f;
  const roles = ["opus", "sonnet", "haiku"] as const;
  if (roles.some((r) => served.includes(bare(f.models[r])))) return f;
  return { ...f, models: { ...f.models, opus: best, sonnet: best, haiku: best } };
}

/** Where Claude Code keeps its user settings: in the home of the selected WSL user, else `~`. */
export const settingsNote = (home?: string) => inHome(home ?? "~", ".claude/settings.json");
