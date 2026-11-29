import { hasControl, hasSpaceOrControl, length, trimText } from "./textRules";

export const PACKAGE = "pluxy/grok-setup";
export const CLIENT = "Grok Build";
export const WINDOW = 200000;
export const MODELS_MAX = 256;

export interface Entry {
  model: string;
  name: string | null;
  context_window: number | null;
}

export interface ReadBack {
  state: "configured" | "not-configured" | "needs-update" | "refused";
  reason?: string;
  base_url?: string | null;
  key_set?: boolean;
  default?: string | null;
  model?: string | null;
  models?: Entry[];
  legacy?: number;
}

export interface Row {
  model: string;
  name: string;
  window: number;
  on: boolean;
}

export function rowsOf(r: ReadBack): Row[] {
  if (r.state === "refused") return [];
  return (r.models ?? []).map((m) => ({
    model: m.model,
    name: m.name ?? m.model,
    window: m.context_window ?? WINDOW,
    on: true,
  }));
}

export const modelOf = (r: ReadBack): string => (r.state === "refused" ? "" : (r.model ?? ""));

export function withServed(rows: Row[], served: { id: string; display_name?: string }[]): Row[] {
  return [
    ...rows,
    ...served
      .filter((m) => !rows.some((r) => r.model === m.id))
      .map((m) => ({ model: m.id, name: m.display_name || m.id, window: WINDOW, on: true })),
  ];
}

export const WINDOW_MAX = 100000000;

const TEXT_MAX = 240;

export type Held = "none" | "too-many" | "window" | "text" | "twice" | "model";

const idOk = (id: string) => id !== "" && length(id) <= TEXT_MAX && !hasSpaceOrControl(id);
const nameOk = (name: string) => length(name) <= TEXT_MAX && !hasControl(name);

export function heldOf(rows: Row[], model: string): Held[] {
  const on = rows.filter((r) => r.on);
  if (on.length === 0) return ["none"];
  const held: Held[] = [];
  if (on.length > MODELS_MAX) held.push("too-many");
  if (!on.every((r) => Number.isInteger(r.window) && r.window >= 1 && r.window <= WINDOW_MAX))
    held.push("window");
  const ids = on.map((r) => trimText(r.model));
  if (!on.every((r, i) => idOk(ids[i] as string) && nameOk(trimText(r.name)))) held.push("text");
  if (new Set(ids).size < ids.length) held.push("twice");
  if (!ids.includes(trimText(model))) held.push("model");
  return held;
}
