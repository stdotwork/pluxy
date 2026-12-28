import type { CodexModel } from "../../ui/kit/api/setup";

export const PACKAGE = "pluxy/codex-setup";
export const CLIENT = "Codex";

export interface Model {
  slug: string;
  upstream?: string;
  non_codex?: boolean;
  display_name: string;
  description: string;
  context_window: number | null;
  max_context_window: number | null;
  effective_context_window_percent: number | null;
  auto_compact_token_limit: number | null;
  reasoning: string[];
  default_reasoning: string;
  input_modalities: string[];
  visible: boolean;
  tool_search: boolean;
  system_prompt_chars?: number;
  system_prompt?: string;
  edited?: string[];
  entry?: Record<string, unknown>;
}

export interface Agents {
  enabled: boolean;
  max_threads: number | null;
  model: string;
  effort: string;
  interrupt: boolean;
}

export type ReadBack =
  | { state: "refused"; reason: string }
  | {
      state: "configured" | "not-configured" | "needs-update";
      key_set: boolean;
      provider: string | null;
      model: string | null;
      profile: string | null;
      agents: Agents;
      models: Model[];
      approval_model: string;
    };

export interface Form {
  model: string;
  approval: string;
  agents: Agents;
  models: Model[];
}

export const fresh = (): Form => ({
  model: "",
  approval: "",
  agents: { enabled: true, max_threads: null, model: "", effort: "", interrupt: true },
  models: [],
});

export function fromFile(r: ReadBack): Form {
  if (r.state === "refused") return fresh();
  return {
    model: r.model ?? "",
    approval: r.approval_model,
    agents: r.agents,
    models: r.models,
  };
}

const KEPT_TOGETHER = [
  ["display_name"],
  ["description"],
  ["visible"],
  ["tool_search"],
  ["input_modalities"],
  ["reasoning", "default_reasoning"],
  ["context_window", "max_context_window", "effective_context_window_percent", "auto_compact_token_limit"],
] as const;

function renewed(have: Model | undefined, found: Model): Model {
  if (!have) return { ...found, edited: [] };
  const kept = KEPT_TOGETHER.filter((fields) => !have.edited || fields.some((f) => have.edited?.includes(f)));
  const own = Object.fromEntries(kept.flat().map((f) => [f, have[f]]));
  return {
    ...found,
    ...own,
    edited: have.edited,
    ...(have.system_prompt ? { system_prompt: have.system_prompt } : {}),
  };
}

export function withAccountModels(form: Form, found: readonly Model[], account: readonly CodexModel[]): Form {
  const entries = new Map(account.filter((m) => !m.non_codex).map((m) => [m.slug, m.entry]));
  const have = new Map(form.models.map((m) => [m.slug, m]));
  const models = found.map((f) => {
    const entry = entries.get(f.slug);
    return { ...renewed(have.get(f.slug), f), ...(entry ? { entry } : {}) };
  });
  return {
    ...form,
    models: [...models, ...form.models.filter((h) => !found.some((f) => f.slug === h.slug))],
  };
}

export const connectInput = (form: Form, createFolder?: unknown) => ({
  ...(createFolder ? { create_folder: createFolder } : {}),
  model: form.model.trim(),
  approval_model: form.approval,
  agents: form.agents,
  models: form.models.map(({ edited: _edited, system_prompt_chars: _, system_prompt, ...m }) => ({
    ...m,
    ...(system_prompt?.trim() ? { system_prompt: system_prompt.trim() } : {}),
  })),
});
