import type { ServedModel } from "../../ui/kit/api/system";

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
      remote_compaction: boolean;
      agents: Agents;
      models: Model[];
      approval_model: string;
      catalog_by: "url" | "file";
    };

export const byUrl = (r: ReadBack | undefined): boolean => r?.state !== "refused" && r?.catalog_by === "url";

export interface Form {
  model: string;
  approval: string;
  compaction: boolean;
  agents: Agents;
  models: Model[];
}

export const fresh = (): Form => ({
  model: "",
  approval: "",
  compaction: false,
  agents: { enabled: true, max_threads: null, model: "", effort: "", interrupt: true },
  models: [],
});

export function fromFile(r: ReadBack): Form {
  if (r.state === "refused") return fresh();
  return {
    model: r.model ?? "",
    approval: r.approval_model,
    compaction: r.remote_compaction,
    agents: r.agents,
    models: r.models,
  };
}

export const importInput = (served: readonly ServedModel[]) => ({
  models: served.map((m) => ({
    slug: m.id,
    upstream: m.upstream || m.id,
    display_name: m.display_name ?? "",
    non_codex: m.extension !== "pluxy/codex",
  })),
});

export const withImported = (form: Form, found: readonly Model[]): Form => ({
  ...form,
  models: [...form.models, ...found.filter((f) => !form.models.some((h) => h.slug === f.slug))],
});

export const connectInputByUrl = (form: Form, createFolder?: unknown) => ({
  ...(createFolder ? { create_folder: createFolder } : {}),
  catalog: "url",
  model: form.model.trim(),
  remote_compaction: form.compaction,
  agents: form.agents,
});

export const connectInput = (form: Form, createFolder?: unknown) => ({
  ...(createFolder ? { create_folder: createFolder } : {}),
  model: form.model.trim(),
  approval_model: form.approval,
  remote_compaction: form.compaction,
  agents: form.agents,
  models: form.models.map(({ system_prompt_chars: _, system_prompt, ...m }) => ({
    ...m,
    ...(system_prompt?.trim() ? { system_prompt: system_prompt.trim() } : {}),
  })),
});
