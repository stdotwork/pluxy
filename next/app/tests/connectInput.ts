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
    if (codex.byUrl(settings)) return { input: codex.connectInputByUrl(f, c.create_folder) };
    return { import_input: codex.importInput(c.served), input: codex.connectInput(f, c.create_folder) };
  }
  let f = claude.fromFile(c.settings as claude.ReadBack);
  if (c.settings.state === "not-configured") {
    f = claude.withServedModels(
      f,
      c.served.map((m) => m.id),
    );
  }
  if (c.model) for (const r of ["opus", "sonnet", "haiku"] as const) f = claude.withRoleModel(f, r, c.model);
  return { input: claude.connectInput(f, c.create_folder) };
}
