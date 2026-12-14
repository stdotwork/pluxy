import type { ServedModel } from "../../ui/kit/api/system";
import * as claude from "../src/claudeCodeForm";
import * as codex from "../src/codexForm";

export interface Case {
  name: string;
  tool: "codex" | "claude-code";
  served: ServedModel[];
  settings: Record<string, unknown>;
  imported?: codex.Model[];
  create_folder?: string;
  model: string;
  import_input?: unknown;
  input: unknown;
}

export function connectInputFor(c: Case): { input: unknown; import_input?: unknown } {
  if (c.tool === "codex") {
    const settings = c.settings as codex.ReadBack;
    let f = codex.withImported(codex.fromFile(settings), c.imported ?? []);
    if (c.model) f = { ...f, model: c.model };
    return { import_input: codex.importInput(c.served), input: codex.connectInput(f, c.create_folder) };
  }
  let f = claude.fromFile(c.settings as claude.ReadBack);
  const served = c.served.map((m) => m.id);
  const own = c.served.filter((m) => m.extension === "pluxy/claude").map((m) => m.id);
  if (c.settings.state === "not-configured" || c.settings.state === "needs-update") {
    f = claude.withServedModels(f, served, own);
  }
  if (c.settings.state !== "not-configured") {
    f = claude.withUnservedReplaced(f, served, own).form;
  }
  if (c.model) f = { ...f, startup: c.model };
  return { input: claude.connectInput(f, c.create_folder) };
}
