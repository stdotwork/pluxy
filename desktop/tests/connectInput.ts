import type { ServedModel } from "../../ui/kit/api/system";
import * as codex from "../src/codexForm";

export interface Case {
  name: string;
  tool: string;
  served: ServedModel[];
  settings: Record<string, unknown>;
  imported?: codex.Model[];
  create_folder?: string;
  model: string;
  input: unknown;
}

export function connectInputFor(c: Case): unknown {
  const settings = c.settings as codex.ReadBack;
  let f = codex.withAccountModels(codex.fromFile(settings), c.imported ?? [], []);
  if (c.model) f = { ...f, model: c.model };
  return codex.connectInput(f, c.create_folder);
}
