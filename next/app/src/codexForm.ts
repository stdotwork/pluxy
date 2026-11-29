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
    };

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
