import type { Host } from "../host";

export interface ServedModel {
  id: string;
  owned_by?: string;
  display_name?: string;
  description?: string;
  upstream: string;
  extension: string;
  accounts: string[];
  chat?: boolean;
  context_length?: number;
  max_output_tokens?: number;
  input_modalities?: string[];
  capabilities?: { vision?: boolean; reasoning?: boolean; reasoning_levels?: string[] };
}

export interface ModelGroup {
  extension: string;
  models: string[];
}

export function chatModelGroups(models: readonly ServedModel[] | undefined): ModelGroup[] {
  const groups = new Map<string, string[]>();
  for (const m of models ?? []) {
    if (m.chat === false) continue;
    groups.set(m.extension, [...(groups.get(m.extension) ?? []), m.id]);
  }
  return [...groups]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([extension, ids]) => ({ extension, models: ids }));
}

export const systemApi = (host: Host) => ({
  servedModels: () => host.call<{ models: ServedModel[] }>("GET", "/models"),
});
